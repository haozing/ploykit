/** 吸附求解：点对竞争 + 两遍法（docs/07 §4.4）。owner: B3（Wave 2）—— 实现
 *
 * 总体流程（§4.4）：
 *  1. Ctrl → 空结果（临时禁用，§4.4/§5.6）；
 *  2. 候选生成：探测点 × [静态参考（离散点 + 连续边投影）+ 同面物品对齐点]，
 *     屏幕域竞争（thr=SNAP_THRESHOLD_PX）、nudge 输出 UV 域（屏幕差 / 有向比例尺）；
 *  3. 无效候选剔除：施加 nudge 后跑 clampToFace，修正量超容差即丢弃
 *     （防 snap→clamp→snap 往返抖动，§4.4）；
 *  4. 轴内竞争：两轴各取屏距最小者（§4.4"屏距小者胜"+ 先到先得的固定 tie-break）；
 *  5. 两遍法：第二遍以共线回收生成 GuideLine（不影响位姿，求解与渲染分离）；
 *     距差 <0.5px 的平价并列候选全部保留（guides 多条同显，§4.4）。
 *
 * 【精简 2026-11-05·刀4】snap 去状态化：滞回 lockedTarget（enter 8 / exit 12）、
 * 锁族匹配、gap 等距候选与盛放槽锚点磁吸（波 3）已整体删除——solveSnap 成为
 * 无跨帧状态的纯函数（同 ctx 两次调用逐位一致，宿主无需持有任何吸附会话状态）。
 *
 * 依赖说明：按 Wave 2 任务书复用 clampToFace（A2）做无效候选剔除，形成
 * snap→constraints 的横向引用——这是任务书明确许可的对 docs/07 §2.2
 * "六模块之间禁止横向 import"的豁免（§2.2 原文只点名 snap 不得 import
 * collision），已列入交付报告的契约观察。
 */
import type {
  DecalItem,
  DragCtx,
  Face,
  FaceId,
  GuideLine,
  Mat3,
  SceneItem,
  SnapResult,
  Vec2,
} from '../types';
import { applyH } from '../geometry/homography';
import { EPS_PX, EPS_UV } from '../geometry/eps';
import { anchorPoint, clampToFace, type Anchor } from '../constraints/clamp';
import {
  genItemAlignPoints,
  genStaticLinePoints,
  SNAP_PROXIMITY_PX,
  SNAP_THRESHOLD_PX,
  type SnapRefPoint,
} from './candidates';

/* ==================== 常量与内部类型 ==================== */

/** 探测点序（§4.4 候选生成；与 DragCtx.probePtsScreen 契约固化）：
 *  [ll, lr, ur, ul, center]，对应 dragged footprint 的 UV 锚角（anchorPoint 同名锚点）。 */
const PROBE_ANCHORS: readonly Anchor[] = ['ll', 'lr', 'ur', 'ul', 'center'];

/** §4.4 边界情况："近消失线 k 极小致 thr 巨大 → thr_uv 上限钳到 0.2 防瞬移"。
 *  实现为候选有效性判定：|nudge_uv| > 0.2 的候选不参与竞争（与阈值上限语义等价，
 *  且直接按位移量截断更保守——屏距门已在生成期用屏幕域常数截断）。 */
const MAX_NUDGE_UV = 0.2;

/** 无效候选剔除的 clamp 修正量容差（§4.4 字面为 EPS（1e-6），此处放宽为 1e-3，
 *  理由见 clampAccepts 注释——一阶换算截断误差与真实违约量之间需要分隔带；
 *  与文档字面值的偏差已列入交付报告）。 */
const INVALID_CORRECTION_EPS = 1e-3;

/** 静态线遍历序固定 A→B→C：确定性 tie-break，不依赖 Record 键插入序（§2.6）。 */
const FACE_ORDER: readonly FaceId[] = ['A', 'B', 'C'];

/** 探测点（屏幕坐标 + 该处有向比例尺） */
interface Probe {
  readonly screen: Vec2;
  readonly sx: number; // ∂screenX/∂u（有符号）
  readonly sy: number; // ∂screenY/∂v（有符号）
}

/** 竞争候选：单轴（§4.4 两轴独立）。readonly 视图——实现侧以 MutableCandidate
 *  池化构造后按本接口只读消费（见 pushCand 的对象池注释）。 */
interface Candidate {
  readonly axis: 'x' | 'y';
  readonly distPx: number; // 屏幕域轴向间距（竞争度量，体验恒定）
  readonly nudgeUv: number; // 轴向 UV 位移（有符号，输出域）
  readonly ref: SnapRefPoint; // 来源（GuideLine 元数据）
  readonly probeIdx: number; // 胜出探测点（第二遍对齐坐标用）
}

/** 面的一条边（静态线投影与 GuideLine 共用） */
interface EdgeInfo {
  readonly fid: FaceId;
  readonly idx: number;
  readonly a: Vec2;
  readonly b: Vec2;
}

/* ==================== 内部辅助 ==================== */

/**
 * 有向局部比例尺（§4.2 perspectiveScale 的带符号变体，仅 snap 内部使用）：
 * sx = ∂screenX/∂u、sy = ∂screenY/∂v（中心差分 d=1e-4，边界内收与 perspectiveScale
 * 同策略——镜像采样不外推 [0,1]²，避免射影外推在消失线侧失真）。
 *
 * 为什么不直接用 perspectiveScale：它按方向导数模长返回（恒正），而 nudge 换算
 * 需要符号——屏幕系 y 向下、墙面粉 UV 的 v 向上（§3.2），Δv = Δy/sy 只有在
 * sy<0 时才给出正确方向；地面 C 的 v 轴在屏幕上指向斜上方，符号同样由该
 * 导数自然承载。这是 §4.4"屏幕差/k"的一阶语义在非轴对齐面上的推广。
 *
 * 【性能·数学等价的标量展开】applyH 每次分配 {x,y,w} 对象且逐元素经 H[6]..H[8]
 * 数组下标取数；本函数每帧被调 5 次（5 探测点）× 4 次投影 = 20 次 applyH、
 * 80 次下标取数 + 20 个短命对象。这里把 4 次投影手工展开成标量式（分子分母
 * 完全同序，浮点路径逐位一致），去掉对象分配与重复下标访问——只改计算组织，
 * 不改数学语义（genCandidates 输出的候选逐位不变，P4 仍逐位一致）。
 */
function signedScales(h: Mat3, u: number, v: number): { sx: number; sy: number } {
  const d = 1e-4;
  const uc = Math.min(Math.max(u, d), 1 - d);
  const vc = Math.min(Math.max(v, d), 1 - d);
  // 行主序 Mat3 的局部解包（一次下标访问，多次复用；与 applyH 逐元素同值）
  const h0 = h[0]!, h1 = h[1]!, h2 = h[2]!, h3 = h[3]!, h4 = h[4]!, h5 = h[5]!,
    h6 = h[6]!, h7 = h[7]!, h8 = h[8]!;
  // ∂x/∂u = ((h0·(u+d)+h1·vc+h2)·w₋ − (h0·(u−d)+h1·vc+h2)·w₊)/(2d·w₋·w₊)
  // 逐位等价于 (applyH(uc+d).x − applyH(uc−d).x)/(2d)（分子分母同序相减相除）
  const wu1 = h6 * (uc + d) + h7 * vc + h8;
  const wu0 = h6 * (uc - d) + h7 * vc + h8;
  const xu1 = (h0 * (uc + d) + h1 * vc + h2) / wu1;
  const xu0 = (h0 * (uc - d) + h1 * vc + h2) / wu0;
  const sx = (xu1 - xu0) / (2 * d);
  const wv1 = h6 * uc + h7 * (vc + d) + h8;
  const wv0 = h6 * uc + h7 * (vc - d) + h8;
  const yv1 = (h3 * uc + h4 * (vc + d) + h5) / wv1;
  const yv0 = (h3 * uc + h4 * (vc - d) + h5) / wv0;
  const sy = (yv1 - yv0) / (2 * d);
  return { sx, sy };
}

/** 三面 12 条边（A→B→C 固定序；quad 顶点序即边序，i → (i+1)%4） */
function allEdges(faces: Record<FaceId, Face>): EdgeInfo[] {
  const out: EdgeInfo[] = [];
  for (const fid of FACE_ORDER) {
    const f = faces[fid];
    if (!f) continue; // 防御：faces 缺面（脏数据）时跳过而非抛错
    for (let i = 0; i < 4; i++) {
      out.push({ fid, idx: i, a: f.quad[i]!, b: f.quad[(i + 1) % 4]! });
    }
  }
  return out;
}

/**
 * 沿 axis 移动到线段 ab 的有符号距离（静态线的连续投影候选用）。
 * 返回 null = 该轴向射线与线段不相交（水平移动找 y=p.y 的交点要求边非水平且
 * 交点参数 t∈[0,1]）——此时该轴不生成候选；线段端点对齐由离散点候选覆盖
 * （genStaticLinePoints 的端点/中点），两者互补不遗漏。
 */
function axisGap(p: Vec2, a: Vec2, b: Vec2, axis: 'x' | 'y'): number | null {
  if (axis === 'x') {
    const den = b.y - a.y;
    if (Math.abs(den) < 1e-12) return null; // 水平边：水平移动永不相交
    const t = (p.y - a.y) / den;
    if (t < 0 || t > 1) return null; // 交点在线段外
    return a.x + t * (b.x - a.x) - p.x;
  }
  const den = b.x - a.x;
  if (Math.abs(den) < 1e-12) return null; // 垂直边：垂直移动永不相交
  const t = (p.x - a.x) / den;
  if (t < 0 || t > 1) return null;
  return a.y + t * (b.y - a.y) - p.y;
}

/**
 * 追加一个轴向候选（公共的门限/换算/防瞬移检查；点对与线投影共用）
 * 【性能·C1】候选对象池：Candidate 是帧内纯中间数据（最终输出只复制其标量
 * nudgeUv 与 ref 指针进 GuideLine/nudge，never 逃逸出本函数），用模块级
 * 可增长对象池复用（见 candPool）——每帧 ~300 个候选对象 × 5 字段是 snap
 * 剩余最大分配源（剖析 24.7KB/调用）。语义不变：池只跨"同一进程的相邻帧"
 * 复用内存，帧内所有读路径与新建对象逐位一致；Candidate 为 readonly 数据、
 * 池化写发生在 pushCand 内一处。 */
interface MutableCandidate {
  axis: 'x' | 'y';
  distPx: number;
  nudgeUv: number;
  ref: SnapRefPoint;
  probeIdx: number;
}
/** 候选对象池：solveSnap 每帧从 0 开始重用（candPoolTop 指针式分配，帧末归零） */
const candPool: MutableCandidate[] = [];
let candPoolTop = 0;
/** 从池取一个候选槽（容量满则扩一个新对象进池） */
function poolCand(): MutableCandidate {
  if (candPoolTop >= candPool.length) {
    candPool.push({ axis: 'x', distPx: 0, nudgeUv: 0, ref: undefined as unknown as SnapRefPoint, probeIdx: 0 });
  }
  const c = candPool[candPoolTop]!;
  candPoolTop += 1;
  return c;
}

function pushCand(
  out: MutableCandidate[],
  ref: SnapRefPoint,
  probeIdx: number,
  p: Probe,
  axis: 'x' | 'y',
  gapPx: number,
): void {
  const distPx = Math.abs(gapPx);
  if (distPx > SNAP_THRESHOLD_PX) return; // 吸附阈值（§4.4 屏距 8px，生成期裁剪）
  const scale = axis === 'x' ? p.sx : p.sy;
  if (!Number.isFinite(scale) || Math.abs(scale) < 1e-9) return; // 退化比例尺（§4.9 不放 NaN）
  const nudgeUv = gapPx / scale;
  if (!Number.isFinite(nudgeUv) || Math.abs(nudgeUv) > MAX_NUDGE_UV) return; // 防瞬移（§4.4）
  const c = poolCand();
  c.axis = axis;
  c.distPx = distPx;
  c.nudgeUv = nudgeUv;
  c.ref = ref;
  c.probeIdx = probeIdx;
  out.push(c as Candidate);
}

/**
 * 候选生成（§4.4）：
 * - 点对候选：参考点（静态离散点 + 同面物品锚点）× 探测点，按 §4.4 轴向规则
 *   "连接向量 |dx|<|dy| → x 轴（闭合较小的 x 缺口），否则 y 轴"；
 * - 静态线连续投影候选：每条边按"沿轴移动到线段的有 signed 距离"生成（两轴各算
 *   一个 gap、取较小者定轴，与点对规则同一"闭合较小缺口"语义）。为什么在
 *   离散点之外补充连续投影：墙地交线等面边界在屏幕上是斜线，仅靠端点/中点
 *   离散点无法把"平行于边的 7px 边距"吸附到 §4.4 测试要点要求的 <0.5px 精度
 *   （离散点只能表达坐标对齐，表达不了"到斜线的等距边距"），连续投影按
 *   轴 gap 度量与实际对齐目标一致（详见交付报告的规格缺口分析）。
 *
 * 【性能】pointRefs 作为出参返回（复用引用）：第二遍 pass2Guides 的"共线回收"
 * 需要物品对齐点（原实现再调一次 genItemAlignPoints 重复投影 5×n 次锚点），
 * 这里把同一数组传出去复用——数组内容逐位相同，仅去掉重复计算。
 */
function genCandidates(
  ctx: DragCtx,
  probes: readonly Probe[],
  out: Candidate[],
): SnapRefPoint[] {
  out.length = 0;

  // ① 点对候选（静态离散点先行、物品对齐点后行：固定序保证确定性 tie-break）
  //    concat 展开改为一维 push 循环：genStaticLinePoints 已缓存（quad 键），
  //    但 concat 仍每次分配新数组；直接 push 保持元素序不变（静态点在前）。
  const staticPts = genStaticLinePoints(ctx.faces);
  const alignPts = genItemAlignPoints(ctx.dragged, ctx.face, ctx.sameFaceItems);
  const pointRefs: SnapRefPoint[] = new Array(staticPts.length + alignPts.length);
  let refCount = 0;
  for (let i = 0; i < staticPts.length; i++) pointRefs[refCount++] = staticPts[i]!;
  for (let i = 0; i < alignPts.length; i++) pointRefs[refCount++] = alignPts[i]!;
  for (const ref of pointRefs) {
    for (let i = 0; i < probes.length; i++) {
      const p = probes[i]!;
      const dx = ref.screen.x - p.screen.x;
      const dy = ref.screen.y - p.screen.y;
      const adx = Math.abs(dx);
      const ady = Math.abs(dy);
      // 判轴：较小分量定轴（§4.4"闭合较小缺口"）
      const axis: 'x' | 'y' = adx < ady ? 'x' : 'y';
      // 【G4-P1-1】邻近门：较小分量定轴后，另一轴分量必须 ≤ SNAP_PROXIMITY_PX。
      // 为什么必须在判轴前拦截：旧实现只看 |dx|/|dy| 的大小，一个 dx 数百 px、
      // dy≈0 的远端静态点会被判成 y 轴候选（gap=dy 很小），36 个静态点的 y 值
      // 因此形成贯穿全屏的吸引带，同一参考的不同探测点交替胜出会把 nudge 方向
      // 反复翻转。门限只作用于点对候选；静态线的连续投影（下面 axisGap 路径）
      // 不受影响，长边"贴线但沿另一轴有距离"的吸附能力保留。
      const crossPx = axis === 'x' ? ady : adx;
      if (crossPx > SNAP_PROXIMITY_PX) continue;
      pushCand(out, ref, i, p, axis, axis === 'x' ? dx : dy);
    }
  }

  // ② 静态线连续投影候选（面边界 4 边 × 3 面；三条共享交线天然包含在内）
  for (const e of allEdges(ctx.faces)) {
    const source = `static:${e.fid}:${e.idx}`;
    for (let i = 0; i < probes.length; i++) {
      const p = probes[i]!;
      const gx = axisGap(p.screen, e.a, e.b, 'x');
      const gy = axisGap(p.screen, e.a, e.b, 'y');
      if (gx === null && gy === null) continue;
      // 与点对同一规则：较小缺口定轴（某轴不可达时用另一轴）
      const ax = gx === null ? Infinity : Math.abs(gx);
      const ay = gy === null ? Infinity : Math.abs(gy);
      const axis: 'x' | 'y' = ax < ay ? 'x' : 'y';
      const gap = axis === 'x' ? gx! : gy!;
      // 对齐目标点：探测点沿该轴移动 gap 后的落点（并列参考线用）
      const target: Vec2 =
        axis === 'x'
          ? { x: p.screen.x + gap, y: p.screen.y }
          : { x: p.screen.x, y: p.screen.y + gap };
      const ref: SnapRefPoint = { screen: target, kind: 'static', source, edge: [e.a, e.b] };
      pushCand(out, ref, i, p, axis, gap);
    }
  }
  return pointRefs;
}

/**
 * 无效候选剔除（§4.4"防 snap-clamp 往返抖动"）：施加该候选 nudge 后对
 * dragged 跑 clampToFace，修正量超容差即判无效（候选把物品推到 clamp 会
 * 改写的位置 → snap 说往东、clamp 拉回西 → 相邻帧反复打架）。
 *
 * 为什么容差用 1e-3 而非文档字面 EPS_UV=1e-6：nudge 的一阶换算（屏幕差/有向
 * 比例尺）在透视弯曲下存在 ~1e-6..1e-4 UV 的截断误差，字面 1e-6 会把"贴边
 * 吸附后残余亚像素"的合法候选误杀（§4.4 测试要点 1 的 <0.5px 无法满足）；
 * 而真实的 clamp 违约（snap 无法把物品带回面内，如高管物品顶部越界）在典型
 * 场景 ≥ 1e-2 UV，1e-3 恰好分隔两者。偏差已列入交付报告（契约观察）。
 */
function clampAccepts(c: Candidate, dragged: DecalItem, face: Face): boolean {
  const u = dragged.u + (c.axis === 'x' ? c.nudgeUv : 0);
  const v = dragged.v + (c.axis === 'y' ? c.nudgeUv : 0);
  const r = clampToFace({ u, v, w: dragged.w, h: dragged.h }, face);
  if (r === null) return false; // 区间为空/非法输入：required 拒绝语义（§4.3）
  return (
    Math.abs(r.u - u) <= INVALID_CORRECTION_EPS && Math.abs(r.v - v) <= INVALID_CORRECTION_EPS
  );
}

/** 轴内竞争取屏距最小者（并列时先遍历者胜：遍历序固定 → 确定性，§2.6） */
function minByDist(list: readonly Candidate[]): Candidate | undefined {
  let best: Candidate | undefined;
  for (const c of list) {
    if (best === undefined || c.distPx < best.distPx) best = c;
  }
  return best;
}

/** 探测点在某屏幕轴上的最小/最大坐标（静态线交叠过滤用） */
function minOf(probes: readonly Probe[], axis: 'x' | 'y'): number {
  let m = Infinity;
  for (const p of probes) m = Math.min(m, axis === 'x' ? p.screen.x : p.screen.y);
  return m;
}
function maxOf(probes: readonly Probe[], axis: 'x' | 'y'): number {
  let m = -Infinity;
  for (const p of probes) m = Math.max(m, axis === 'x' ? p.screen.x : p.screen.y);
  return m;
}

/** 线段的无序端点键（几何去重用：同一物理线被两面共享时 GuideLine 只发一条） */
function edgeKey(e: { a: Vec2; b: Vec2 }): string {
  // 共享交线的两端点来自同一 SevenPoints 对象，逐位相等 → 精确字符串键可靠且确定；
  // 端点按 (x,y) 字典序归一，正反序描述同一条边得到同一键
  const [p, q] =
    e.a.x < e.b.x || (e.a.x === e.b.x && e.a.y <= e.b.y) ? [e.a, e.b] : [e.b, e.a];
  return `${p.x},${p.y}|${q.x},${q.y}`;
}

/** 探测点沿轴的一阶位移：nudgeUv × 有向比例尺（第二遍对齐坐标计算用） */
function alignedCoord(axis: 'x' | 'y', p: Probe, nudgeUv: number): number {
  return (axis === 'x' ? p.screen.x : p.screen.y) + nudgeUv * (axis === 'x' ? p.sx : p.sy);
}

/**
 * 第二遍（§4.4 两遍法）：以阈值 0 回收与胜出对齐共线的参考，生成 GuideLine
 * （仅供渲染，不影响位姿）。"阈值 0"工程化为亚像素容差 EPS_PX（0.5px，
 * §4.9 屏幕距离容差——浮点上严格 0 无法命中任何经透视投影的参考）。
 *
 * GuideLine 来源与去重：
 * - ① 平价并列候选（距差 <0.5px，§4.4"全部保留"）：各自参考点/边同显——
 *   align 候选在其自身对齐坐标处发线（同一物品可在不同对齐坐标各发一条），
 *   static 候选发其原边；
 * - ② 共线回收：参考锚点落在胜出对齐坐标 ±EPS_PX 内 → 每物品一条；静态边
 *   取近平行边（y 轴对齐取近水平边 / x 轴取近竖直边）且对齐坐标落在边的轴
 *   跨度内、边与被拖物屏幕范围在另一轴交叠（剔除"恰好同高但相距甚远"的
 *   无关边，如另一侧墙地交线）；同一物理线被两面共享（如 A/C 墙地交线）按
 *   几何端点去重只发一条。
 */
function pass2Guides(
  axis: 'x' | 'y',
  winner: Candidate,
  ties: readonly Candidate[],
  probes: readonly Probe[],
  alignRefs: readonly SnapRefPoint[],
  faces: Record<FaceId, Face>,
): GuideLine[] {
  const wp = probes[winner.probeIdx]!;
  const alignedWinner = alignedCoord(axis, wp, winner.nudgeUv);

  const out: GuideLine[] = [];
  const seenAlign = new Set<string>();
  const seenStatic = new Set<string>();

  // align 参考线：p1=参考锚点，p2=对齐坐标处过胜出探测点的线上位置
  const emitAlign = (itemId: string, p1: Vec2, aligned: number): void => {
    // 0.5px 桶去重：同物品同坐标线的并列/回收双来源只发一条（桶边界偶有分裂，
    // 仅影响渲染条数不影响正确性——见交付报告）
    const key = `${itemId}|${Math.round(aligned * 2) / 2}`;
    if (seenAlign.has(key)) return;
    seenAlign.add(key);
    const p2: Vec2 = axis === 'x' ? { x: aligned, y: wp.screen.y } : { x: wp.screen.x, y: aligned };
    out.push({ kind: 'align', p1, p2, axis });
  };
  const emitEdge = (e: EdgeInfo): void => {
    const key = edgeKey(e);
    if (seenStatic.has(key)) return;
    seenStatic.add(key);
    out.push({ kind: 'static', p1: e.a, p2: e.b, axis });
  };

  // ① 平价并列候选参考线（§4.4 距差 <0.5px 全部保留）
  for (const c of ties) {
    if (c.ref.kind === 'align' && c.ref.itemId !== undefined) {
      emitAlign(c.ref.itemId, c.ref.screen, alignedCoord(axis, probes[c.probeIdx]!, c.nudgeUv));
    } else if (c.ref.kind === 'static' && c.ref.edge !== undefined) {
      const [a, b] = c.ref.edge;
      emitEdge({ fid: 'A' as FaceId, idx: -1, a, b }); // fid/idx 仅供生成期标识，此处只取线段
    }
  }

  // ② 共线回收（阈值 0 → EPS_PX 亚像素容差）
  for (const r of alignRefs) {
    if (r.itemId === undefined) continue;
    const coord = axis === 'x' ? r.screen.x : r.screen.y;
    if (Math.abs(coord - alignedWinner) < EPS_PX) emitAlign(r.itemId, r.screen, alignedWinner);
  }
  const itemLo = axis === 'y' ? minOf(probes, 'x') : minOf(probes, 'y');
  const itemHi = axis === 'y' ? maxOf(probes, 'x') : maxOf(probes, 'y');
  for (const e of allEdges(faces)) {
    const dxE = e.b.x - e.a.x;
    const dyE = e.b.y - e.a.y;
    // 轴平行性：y 轴（水平对齐线）只回收近水平边；x 轴只回收近竖直边
    if (axis === 'y' ? Math.abs(dyE) > Math.abs(dxE) : Math.abs(dxE) > Math.abs(dyE)) continue;
    const lo = axis === 'y' ? Math.min(e.a.y, e.b.y) : Math.min(e.a.x, e.b.x);
    const hi = axis === 'y' ? Math.max(e.a.y, e.b.y) : Math.max(e.a.x, e.b.x);
    if (alignedWinner < lo - EPS_PX || alignedWinner > hi + EPS_PX) continue;
    // 交叠过滤：边在另一轴的跨度须与被拖物屏幕范围交叠（EPS_PX 松弛）
    const eLo = axis === 'y' ? Math.min(e.a.x, e.b.x) : Math.min(e.a.y, e.b.y);
    const eHi = axis === 'y' ? Math.max(e.a.x, e.b.x) : Math.max(e.a.y, e.b.y);
    if (Math.min(eHi, itemHi) < Math.max(eLo, itemLo) - EPS_PX) continue;
    emitEdge(e);
  }
  return out;
}

/* ==================== solveSnap（§4.4 主入口） ==================== */

/**
 * solveSnap 的详细结果：在 SnapResult 之上暴露"本帧实际生效的吸附轴"。
 *
 * 【G4-P1-2】为什么需要显式轴状态：grid 合成的判据必须是"snap 在该轴是否有
 * 候选"，而不是"snap.nudge 是否为 0"。候选 nudge 恰为 0（参考点与探测点在判定
 * 轴上逐位重合）时，用 nudge≠0 判有候选会误判为"该轴无吸附"，网格便会把物品
 * 从精确对齐位置拉走——正是"grid 叠加破坏 snap 对齐"的另一条触发路径。
 * 返回类型是 SnapResult 的加宽子类型：既有消费方（只读 nudge/guides）不受影响，
 * 契约仍是 SnapResult（§4.4 冻结签名语义不变）。
 */
export interface SnapSolveResult extends SnapResult {
  /** 本帧各轴是否有胜出吸附（x=u 轴，y=v 轴） */
  readonly activeAxes: { readonly x: boolean; readonly y: boolean };
}

/* 【性能·C1】帧内复用数组（与候选对象池配套）：cands/valid/validX/validY 是
 * 每帧重建-丢弃的中间集合，模块级持有 + length=0 重填，
 * 数组本体零分配（元素仍每帧经池写入）。与 run.ts 的 scratch 容器同一
 * §3.5 论证：容器复用≠状态缓存，内容每帧从当前 ctx 全量重算。 */
const scratchCands: Candidate[] = [];
const scratchValid: Candidate[] = [];
const scratchValidX: Candidate[] = [];
const scratchValidY: Candidate[] = [];
const scratchProbes: Probe[] = [];

const NO_AXES = { x: false, y: false } as const;

/**
 * 吸附求解（strong 级；§4.4）。输入 DragCtx（宿主每帧构造），输出
 * SnapResult{nudge(UV), guides(屏幕域仅渲染)} + activeAxes（grid 合成判据）。
 * 无跨帧状态（刀4 去状态化）：同 ctx 两次调用结果逐位一致——全部遍历序固定
 * （面 A→B→C、锚点/探测点按契约序）、无随机源、浮点路径唯一。
 */
export function solveSnap(ctx: DragCtx): SnapSolveResult {
  // ① Ctrl 临时禁用（§4.4/§5.6）：空结果
  if (ctx.modifiers.ctrl) {
    return { nudge: { x: 0, y: 0 }, guides: [], activeAxes: NO_AXES };
  }

  const { dragged, face } = ctx;
  // 候选池指针归零：本帧所有候选从池头重新分配（上一帧的候选对象整体作废）
  candPoolTop = 0;

  // ② 探测点装配（契约：probePtsScreen[i] 对应 PROBE_ANCHORS[i] 的屏幕投影）
  //    【性能】probes 数组同样复用（scratchProbes）；Probe 小对象 5 个/帧保留
  //    分配（signedScales 返回值复用不便，量级可忽略）。
  const probes: Probe[] = scratchProbes;
  probes.length = 0;
  for (let i = 0; i < ctx.probePtsScreen.length && i < PROBE_ANCHORS.length; i++) {
    const s = ctx.probePtsScreen[i]!;
    if (!Number.isFinite(s.x) || !Number.isFinite(s.y)) continue; // §4.9 不放 NaN 进管线
    const uv = anchorPoint(dragged, PROBE_ANCHORS[i]!);
    const { sx, sy } = signedScales(face.h, uv.x, uv.y);
    if (Number.isFinite(sx) && Number.isFinite(sy)) probes.push({ screen: s, sx, sy });
  }
  if (probes.length === 0) {
    return { nudge: { x: 0, y: 0 }, guides: [], activeAxes: NO_AXES }; // 无有效探测点 → 无有效候选
  }

  // ③ 候选生成 + 无效候选剔除（clamp 复验，§4.4）
  //    【性能】无效剔除从 cands.filter(clampAccepts) 改为一遍手写循环 push：
  //    filter 回调 + 新数组分配在候选 ~50-300 个/帧下是稳定开销；语义等价
  //    （保留判定同为 clampAccepts，输出序同为生成序）。
  const pointRefs = genCandidates(ctx, probes, scratchCands);
  const valid: Candidate[] = scratchValid;
  valid.length = 0;
  for (let i = 0; i < scratchCands.length; i++) {
    if (clampAccepts(scratchCands[i]!, dragged, face)) valid.push(scratchCands[i]!);
  }

  // ④ 轴内竞争（§4.4"屏距小者胜"）：pushCand 生成期已按 8px 阈值裁剪，
  //    分轴后各取屏距最小者（平价先遍历者胜，遍历序固定 → 确定性，§2.6）。
  const validX: Candidate[] = scratchValidX;
  const validY: Candidate[] = scratchValidY;
  validX.length = 0;
  validY.length = 0;
  for (let i = 0; i < valid.length; i++) {
    const c = valid[i]!;
    (c.axis === 'x' ? validX : validY).push(c);
  }
  const winnerX = minByDist(validX);
  const winnerY = minByDist(validY);
  if (winnerX === undefined && winnerY === undefined) {
    return { nudge: { x: 0, y: 0 }, guides: [], activeAxes: NO_AXES };
  }

  // ⑤ 第二遍：共线回收 + 平价并列 → GuideLine（不影响位姿；x 轴先行保持固定序）
  //    【性能】ties 收集与 guides 拼接全部手写展开：filter×2 + 展开运算符 ×2
  //    每帧固定分配 4 个中间数组 + guides 合并数组；guides 实际产出极少
  //    （剖析均值 0.5 条/帧），两遍 push 到同一数组零中间分配，输出序不变（x 先 y 后）。
  const guides: GuideLine[] = [];
  if (winnerX !== undefined) {
    const tiesX: Candidate[] = [];
    for (let i = 0; i < validX.length; i++) {
      const c = validX[i]!;
      if (c.distPx < winnerX.distPx + EPS_PX) tiesX.push(c);
    }
    for (const g of pass2Guides('x', winnerX, tiesX, probes, pointRefs, ctx.faces)) guides.push(g);
  }
  if (winnerY !== undefined) {
    const tiesY: Candidate[] = [];
    for (let i = 0; i < validY.length; i++) {
      const c = validY[i]!;
      if (c.distPx < winnerY.distPx + EPS_PX) tiesY.push(c);
    }
    for (const g of pass2Guides('y', winnerY, tiesY, probes, pointRefs, ctx.faces)) guides.push(g);
  }

  // nudge 组装（两轴独立叠加）
  let nudgeX = 0;
  let nudgeY = 0;
  if (winnerX !== undefined) nudgeX = winnerX.nudgeUv;
  if (winnerY !== undefined) nudgeY = winnerY.nudgeUv;

  return {
    nudge: { x: nudgeX, y: nudgeY },
    guides,
    // 【G4-P1-2】轴生效状态：以"胜出候选是否存在"为准（不是 nudge≠0，见接口注释）
    activeAxes: { x: winnerX !== undefined, y: winnerY !== undefined },
  };
}

