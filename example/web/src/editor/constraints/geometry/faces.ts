/** 7 点→三面派生与命中（docs/07 §3.2/§4.1/§4.9）。owner: B1（Wave 2） */
import { FaceGeometryError } from '../types';
import type { Face, FaceId, FaceKind, Mat3, Quad, Scene, SceneGeometry, Vec2 } from '../types';
import { applyH, computeHomography, solveAffine } from './homography';
import { assertValidQuad, orient2d } from './orient';
import { closestOnSegment, dist } from './vec2';
import { EPS_UV } from './eps';

/* ==================== 常量（§4.1/§4.9 阈值，文档唯一权威） ==================== */

/** UV 单位方：quad 契约规定四点按 UV 角 (0,0)(1,0)(1,1)(0,1) 对应（§3.1），
 *  故 H/H⁻¹ 求解的一端恒为此常量。 */
const UNIT_SQUARE: Quad = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];

/** §4.1 判据③：单位方四角 |w| 下限——四角处分母不变号且远离 0（面不跨消失线）。
 *  为什么需要它：J 元素含 1/w²（§4.2），|w|<0.05 时比例尺与命中反解急剧失真。 */
const MIN_CORNER_W = 0.05;

/** §4.1 等距特化路径：透视解出 |h[6]|,|h[7]| 均小于此值 → 尝试降级仿射。
 *  数学依据：单位方（平行四边形）到 dst 的映射是仿射 ⇔ dst 亦为平行四边形，
 *  此时 h[6]=h[7]=0；数值上以 1e-7 为"视为 0"的阈值（与 §4.1 原文一致）。 */
const AFFINE_HINT_EPS = 1e-7;

/** 降级前的 4 角重投影残差阈值（§4.1：残差 > 1e-6 则回退真单应）。
 *  为什么不直接信 h[6],h[7]≈0：近平行四边形（真透视但极弱）也可能解出
 *  |h[6]|,|h[7]|<1e-7 的噪声解，用"仿射能否无残差表达 dst"做二次裁决。 */
const AFFINE_RESIDUAL_EPS = 1e-6;

/** hitTestFace 候选分母下限（§4.1 伪代码 EPS_W 的取值）：w≤0 时反解出的
 *  (u,v) 是消失线另一侧的镜像坐标，语义无效，必须排除。 */
const EPS_W = 1e-12;

/** §4.9 面命中滞回阈值：进入新面 0.5px / 退出旧面 2px（不对称防边界闪烁）。 */
const FACE_ENTER_PX = 0.5;
const FACE_EXIT_PX = 2;

/** 固定遍历序（确定性 tie-break，见 hitTestFace）：不依赖 Record 键插入序。 */
const FACE_ORDER: readonly FaceId[] = ['A', 'B', 'C'];

/* ==================== deriveFaces（§3.2 归属表 + §4.1 构造性判据） ==================== */

/** 单面派生规格（§3.2 归属表的代码化） */
interface FaceSpec {
  readonly id: FaceId;
  readonly kind: FaceKind;
  readonly faceDepth: number;
  readonly quad: Quad;
}

/**
 * 7 点 → {A,B,C} 三面（docs/07 §3.2 归属表 + §4.1 映射构造）：
 * - quad 四点严格按 §3.2 表的 UV 角序 (0,0)(1,0)(1,1)(0,1)；
 * - faceDepth：A/B=0（墙层）、C=2（地面层），层间隙保证"墙→挂画→地面物"总绘制序（§4.8）；
 * - 每面先 assertValidQuad（判据①凸性/②共线）再求 H——A1 约定：凸性/共线
 *   校验必须在 DLT 之前，否则奇异方程组的行为不可预期；
 * - perspective：h=computeHomography(单位方→quad)、hInv 换源重解（§4.1：
 *   不做 3×3 求逆，把源/目标对调再走一次 DLT，条件数优于显式求逆）；
 *   判据③用真单应的 w 检查（若先降级再检查，仿射 w≡1 恒过会漏掉极端透视）；
 *   解出 |h[6]|,|h[7]|<1e-7 时先做 4 角仿射残差校验，通过才整体降级仿射；
 * - isometric：直接 solveAffine（6 参数快速路径），判据③照走——仿射
 *   w≡1≥0.05 恒过，保留调用以统一两模式的校验面（§4.1 等距特化路径）。
 *
 * quadVersion 恒 1：本函数是纯派生（无跨调用状态），版本管理归调用方——
 * 宿主在 7 点几何变更时 bump 自持版本戳并重新 deriveFaces 使旧缓存失效（§3.5）。
 */
export function deriveFaces(
  geometry: SceneGeometry,
  mode: 'perspective' | 'isometric',
): Record<FaceId, Face> {
  const p = geometry.points;
  // §3.2 归属表（唯一权威；处理序固定 A→B→C，退化时先报先处理的面）：
  // A∩B 共享内竖边、A∩C 共享左墙地交线、B∩C 共享右墙地交线，三边汇聚 pInnerBottom。
  const specs: readonly FaceSpec[] = [
    {
      id: 'A',
      kind: 'wall',
      faceDepth: 0,
      quad: [p.pOuterLeftBottom, p.pInnerBottom, p.pInnerTop, p.pOuterLeftTop],
    },
    {
      id: 'B',
      kind: 'wall',
      faceDepth: 0,
      quad: [p.pInnerBottom, p.pOuterRightBottom, p.pOuterRightTop, p.pInnerTop],
    },
    {
      id: 'C',
      kind: 'floor',
      faceDepth: 2,
      quad: [p.pNearCenter, p.pOuterRightBottom, p.pInnerBottom, p.pOuterLeftBottom],
    },
  ];
  const faces = {} as Record<FaceId, Face>;
  for (const spec of specs) {
    faces[spec.id] = buildFace(spec, mode);
  }
  return faces;
}

/** 单面构造：校验 → 求 H/H⁻¹ → 判据③ → （仅透视）仿射自动降级 */
function buildFace(spec: FaceSpec, mode: 'perspective' | 'isometric'): Face {
  // 判据①②（§4.1/§4.9 构造性校验，一次而非帧内）：凸性 + 任三点不共线。
  // 直接使用 A1 的 orient.ts 封装（robust-predicates 符号约定与 README 相反，
  // 一律经 orient2d 使用，禁止直接 import robust-predicates）。
  assertValidQuad(spec.quad);

  let h: Mat3;
  let hInv: Mat3;
  if (mode === 'perspective') {
    h = computeHomography(UNIT_SQUARE, spec.quad);
    hInv = computeHomography(spec.quad, UNIT_SQUARE);
    // 判据③必须在降级前用真单应检查：仿射 w≡1 恒过，顺序颠倒会漏掉极端透视。
    assertCornersAwayFromVanishingLine(h, spec.id);
    // 自动降级（§4.1 等距特化路径）：|h[6]|,|h[7]| 均视为 0 时若 quad 仿射可表达
    // （4 角残差 ≤1e-6）则 h 与 hInv 成对换为 solveAffine 结果——必须成对换源，
    // 混搭（h 仿射 + hInv 单应）会破坏 UV↔屏幕双向一致。残差超差则保留真单应
    // （§4.1"回退真单应并告警"；core 零副作用，告警职责在宿主，此处不降级即语义）。
    if (Math.abs(h[6]!) < AFFINE_HINT_EPS && Math.abs(h[7]!) < AFFINE_HINT_EPS) {
      const affineH = tryAffine(UNIT_SQUARE, spec.quad);
      const affineHInv = affineH !== null ? tryAffine(spec.quad, UNIT_SQUARE) : null;
      if (affineH !== null && affineHInv !== null) {
        h = affineH;
        hInv = affineHInv;
      }
    }
  } else {
    // isometric：仿射无除法（w≡1），命中测试免 w>0 判定的风险面更小（§4.1）。
    // 错误面统一：solveAffine 对非仿射可表达的 quad 抛普通 Error（A1 契约），
    // 此处包装为 FaceGeometryError 并补面 id——deriveFaces 对外只抛一种
    // 构造性错误类型（stub 契约：违例抛 FaceGeometryError），宿主无需双 catch。
    h = affineOrGeometryError(UNIT_SQUARE, spec.quad, spec.id);
    hInv = affineOrGeometryError(spec.quad, UNIT_SQUARE, spec.id);
    // 判据③：仿射下 applyH 的 w 恒为 1 ≥ 0.05，恒过；保留调用使两模式校验面一致，
    // 也让未来若改用带透视分母的"仿射+轻微透视"实现时此判据自动生效。
    assertCornersAwayFromVanishingLine(h, spec.id);
  }

  return {
    id: spec.id,
    kind: spec.kind,
    quad: spec.quad,
    faceDepth: spec.faceDepth,
    h,
    hInv,
    quadVersion: 1,
  };
}

/**
 * §4.1 判据③：单位方 4 角经 H 的齐次分母 |w| 最小值 ≥ 0.05。
 * w=h[6]·u+h[7]·v+1 在四角处的值——四角均远离 0 保证面不跨消失线、
 * 且面内任意点 |w| ≥ 0.05 − |h[6]|−|h[7]| 的线性下界仍在可用域（§4.2 的 1/w²）。
 */
function assertCornersAwayFromVanishingLine(h: Mat3, faceId: FaceId): void {
  let minAbsW = Infinity;
  for (const corner of UNIT_SQUARE) {
    const r = applyH(h, corner.x, corner.y);
    if (Math.abs(r.w) < minAbsW) minAbsW = Math.abs(r.w);
  }
  if (!(minAbsW >= MIN_CORNER_W)) {
    // !(≥) 而非 <：NaN 输入也判失败（§4.9 绝不放 NaN 进管线）
    throw new FaceGeometryError(
      `面 ${faceId} 跨越消失线（判据③）：单位方四角 |w| 最小值 ${minAbsW} < ${MIN_CORNER_W}，` +
        `面几何过于极端（如远边/近边宽度过小），docs/07 §4.1`,
    );
  }
}

/** isometric 分支的 solveAffine 包装：把普通 Error 统一为 FaceGeometryError（见 buildFace 注释） */
function affineOrGeometryError(src: Quad, dst: Quad, faceId: FaceId): Mat3 {
  try {
    return solveAffine(src, dst);
  } catch (e) {
    throw new FaceGeometryError(
      `面 ${faceId} 等距模式要求 quad 仿射可表达：${(e as Error).message}，docs/07 §4.1`,
    );
  }
}

/**
 * 尝试解仿射并做 4 角重投影残差校验：dst 仿射不可表达（solveAffine 抛错，
 * 即第 4 点残差 > 1e-6）或任一角残差超差 → 返回 null（调用方保留真单应）。
 */
function tryAffine(src: Quad, dst: Quad): Mat3 | null {
  let affine: Mat3;
  try {
    affine = solveAffine(src, dst);
  } catch {
    return null; // dst 非仿射可表达：保留真单应（§4.1 回退条款）
  }
  for (let i = 0; i < 4; i++) {
    const m = applyH(affine, src[i]!.x, src[i]!.y);
    // !(≤)：NaN 也判超差（防御，§4.9）
    if (!(Math.hypot(m.x - dst[i]!.x, m.y - dst[i]!.y) <= AFFINE_RESIDUAL_EPS)) {
      return null;
    }
  }
  return affine;
}

/* ==================== hitTestFace（§4.1 命中测试） ==================== */

/**
 * 面内分母符号（"正面"基准符号）。
 * 为什么需要：hInv 以 H[8]=1 归一化（§3.1 Mat3 契约），归一化除数是未归一化
 * 解在屏幕原点 (0,0) 处的值——而原点不一定与 quad 同在 hInv 消失线的一侧。
 * 实例（SEVEN_POINTS 的 C 面）：其菱形两对对边的交点（消失点）≈(±1463,149)，
 * 消失线为 y≈149 的水平线，横在原点与地面 quad（y∈[260,640]）之间 ⇒ 归一化
 * 后 C 面内部 w<0，若按字面"w>EPS_W"判定将全数落选。§4.1 伪代码 EPS_W 的
 * 本意是"与面同侧（未跨消失线）"，故取 quad 质心（凸性保证在面内，且 quad
 * 的像有界 ⇒ 面内 w 恒非零不变号）的 w 符号作正面基准。
 * 这也天然排除消失线另一侧的镜像点：其 (u,v) 反解值与重投影误差均"合法"，
 * 唯有 w 符号可辨（单应为对合的双射，正负两侧像互为镜像）。
 */
function faceWSign(f: Face): 1 | -1 {
  const cx = (f.quad[0]!.x + f.quad[1]!.x + f.quad[2]!.x + f.quad[3]!.x) / 4;
  const cy = (f.quad[0]!.y + f.quad[1]!.y + f.quad[2]!.y + f.quad[3]!.y) / 4;
  // 面内 w 理论上非零（quad 像有界）；若病态输入得 0，按 +1 处理使候选全落选（保守）
  const w = applyH(f.hInv, cx, cy).w;
  return w >= 0 ? 1 : -1;
}

/**
 * 面命中（§4.1 伪代码落成）：逐面 applyH(hInv, p) 得 (u,v,w)；
 * w 与面内基准符号同侧（|w|>1e-12）且 u,v ∈ [−EPS_UV, 1+EPS_UV] 为候选；
 * 候选中重投影误差（applyH(h, u, v) 回投距离）最小者胜；无候选返回 null。
 *
 * 确定性 tie-break：按固定 FACE_ORDER（A→B→C）遍历且仅在 err 严格更小时
 * 替换——两候选误差逐位相等时先遍历者（A 优先于 B 优先于 C）胜。三面交界
 * 点（如 pInnerBottom 三面误差同为 ~1e-10）依赖此规则给出稳定结果，宿主
 * 跨帧 UI 不因遍历顺序漂移而闪烁（§2.6 确定性要求）。
 */
export function hitTestFace(p: Vec2, faces: Record<FaceId, Face>): FaceId | null {
  let bestId: FaceId | null = null;
  let bestErr = Infinity;
  for (const id of FACE_ORDER) {
    const f = faces[id];
    if (!f) continue; // 防御：faces 缺面（脏数据）时跳过而非抛错
    const wSign = faceWSign(f);
    const r = applyH(f.hInv, p.x, p.y);
    // 与面内同号且 |w|>EPS_W：未跨该面消失线（见 faceWSign 注释）
    if (!(r.w * wSign > EPS_W)) continue;
    if (!Number.isFinite(r.x) || !Number.isFinite(r.y)) continue; // §4.9 不放 NaN
    if (r.x < -EPS_UV || r.x > 1 + EPS_UV || r.y < -EPS_UV || r.y > 1 + EPS_UV) {
      continue; // UV 区间含入容差（§4.9 EPS 政策表：UV 区间判定 1e-6）
    }
    const back = applyH(f.h, r.x, r.y); // 重投影回屏幕
    if (!Number.isFinite(back.x) || !Number.isFinite(back.y)) continue;
    const err = Math.hypot(back.x - p.x, back.y - p.y);
    if (err < bestErr) {
      bestErr = err;
      bestId = id;
    }
  }
  return bestId;
}

/* ==================== hitTestItem（§4.1/§5.1 阶段 0：物品拾取） ==================== */

/**
 * 物品拾取：drawOrder 为绘制序（远→近，数组尾 = 最近），从尾向前遍历，
 * 首个命中的物品返回其 id（§5.1 阶段 0；近者先被测试 = 遮挡正确性）。
 *
 * 命中判定（§4.1）：物品所在面 screenToUv（applyH(hInv,·)）得 (u,v)，落在
 * [item.u−EPS_UV, item.u+w+EPS_UV] × [item.v−EPS_UV, item.v+h+EPS_UV] 即命中。
 * 【自由贴纸模式 2026-11-05】billboard（自由贴纸）改为屏幕域矩形判定——由
 * x/y/wPx/aspectPx/anchorX/anchorY/liftPx 直接换算显示矩形（无面、不投影），
 * 与 run.ts 投影分支同式（见分支内注释）。
 * faceId 无效（faces 中无该面，如脏数据/换面中间态）的物品跳过——与
 * depth.computeDrawOrder 的防御策略一致。
 *
 * 附加 w 同侧（与 hitTestFace 的 faceWSign 同一语义）与有限性检查：指针在
 * 该面消失线另一侧时反解 (u,v) 为镜像/NaN，区间判定会误判（NaN 比较为
 * false 可漏，镜像值可能撞进区间），显式排除。wSign 按 faceId 缓存——同面
 * 物品复用一次质心投影（§2.5 命中阶段性能预算 0.08ms/100 物品）。
 *
 * 旋转命中（E3/V1，§4.1/§3.6）：rotationDeg≠0 的物品命中区间改为**旋转外接矩形**
 * （[rotAabb.u, rotAabb.u+w′]×[rotAabb.v, rotAabb.v+h′]）——MVP 近似：精确命中
 * 须对旋转矩形做点在凸四边形内判定（4 次叉积），外接矩形是其保守超集（角部
 * 空隙会误中，不会漏中），拾取语义"宁多选勿漏选"可接受，报告列明。
 * 旋转数学与 constraints/clamp.ts 的 rotFootprintAabb（E3 全链路唯一权威定义：
 * UV 平面内绕锚点、顺时针为正）逐位同式——此处内联而非 import：§2.2 依赖纪律
 * geometry 为最底层、不得反向依赖 constraints，逐位一致性由 tests/unit/clamp.test.ts
 * 的 rotFootprintAabb oracle 属性锁定（三处同式：clamp/collision/faces）。
 * rotationDeg=0（缺省）路径逐位不变（rotAabb 退化为原区间，见实现）。
 */
export function hitTestItem(
  p: Vec2,
  scene: Scene,
  drawOrder: readonly string[],
  faces: Record<FaceId, Face>,
): string | null {
  // 索引化一次 O(n)，避免每个 drawOrder 元素线性扫 items（n=物品数）
  const byId = new Map<string, (typeof scene.items)[number]>();
  for (const item of scene.items) byId.set(item.id, item);
  const wSignCache = new Map<FaceId, 1 | -1>();
  for (let i = drawOrder.length - 1; i >= 0; i--) {
    const item = byId.get(drawOrder[i]!);
    if (!item) continue; // drawOrder 含已删/未知 id：跳过
    if (item.renderMode === 'billboard') {
      /* 【自由贴纸模式 2026-11-05】billboard（自由贴纸）命中在屏幕域矩形——
       * 位姿真源 x/y/wPx 直接换算（与 run.ts buildRenderPacket billboard 分支
       * 同式：着地点=(x, y−liftPx)、宽=wPx、高=宽/aspectPx、矩形左上=
       * 着地点 − anchorXeff×宽 − anchorY×高）。无 faceId——不查 faces、不做
       * UV 反解（类型判别联合静态保证 billboard 无 faceId/u/v 域）。
       * 【K 2026-11-05 旋转+翻转精确命中】rotationDeg≠0 或 flipX 时把指针逆
       * 变换回图片局部像素空间再查 [0,w]×[0,h]（精确，含旋转+翻转组合）：
       * 正向 = 着地点 g + R(θ)·S(±1,1)·(局部像素 − 锚点像素)（canvas 同约定：
       * rotate(θ) 顺时针、scale(-1,1) 镜像；锚点像素取翻转语义
       * anchorXeff = flipX ? 1−anchorX : anchorX），逆变换按反序施加
       * （逆旋转 R(−θ) → 逆镜像 ×(−1) → 加回锚点像素）。
       * 缺省（rotation=0 且未翻转）路径逐位不变（轴对齐矩形 ±0.5px 容差原样）。 */
      const widthPx = item.wPx;
      const aspect = item.aspectPx ?? 1;
      const heightPx = widthPx / (aspect > 0 ? aspect : 1);
      const anx = Math.min(Math.max(item.anchorX ?? 0.5, 0), 1);
      const any = Math.min(Math.max(item.anchorY ?? 1, 0), 1);
      const gy = item.y - (item.liftPx ?? 0);
      const rot = item.rotationDeg ?? 0;
      const flipped = item.flipX === true;
      if (rot === 0 && !flipped) {
        const tlx = item.x - anx * widthPx;
        const tly = gy - any * heightPx;
        if (
          p.x >= tlx - 0.5 && p.x <= tlx + widthPx + 0.5 &&
          p.y >= tly - 0.5 && p.y <= tly + heightPx + 0.5
        ) {
          return item.id;
        }
        continue;
      }
      const axEff = flipped ? 1 - anx : anx; // 翻转后着地像素 = (1−anchorX, anchorY)
      const rx = p.x - item.x;
      const ry = p.y - gy;
      let lx: number;
      let ly: number;
      if (rot !== 0) {
        const rad = (rot * Math.PI) / 180;
        const c = Math.cos(rad);
        const s = Math.sin(rad);
        const mx = rx * c + ry * s;      // 逆旋转 R(−θ)：[c,−s;s,c]⁻¹ = 转置
        const my = -rx * s + ry * c;
        lx = (flipped ? -mx : mx) + axEff * widthPx;
        ly = my + any * heightPx;
      } else {
        lx = (flipped ? -rx : rx) + axEff * widthPx;
        ly = ry + any * heightPx;
      }
      if (
        lx >= -0.5 && lx <= widthPx + 0.5 &&
        ly >= -0.5 && ly <= heightPx + 0.5
      ) {
        return item.id;
      }
      continue;
    }
    const f = faces[item.faceId];
    if (!f) continue; // faceId 无效：跳过（§5.9 契约，防御脏数据）
    let wSign = wSignCache.get(item.faceId);
    if (wSign === undefined) {
      wSign = faceWSign(f);
      wSignCache.set(item.faceId, wSign);
    }
    const r = applyH(f.hInv, p.x, p.y);
    if (!(r.w * wSign > EPS_W)) continue;
    if (!Number.isFinite(r.x) || !Number.isFinite(r.y)) continue;
    // 命中区间（E3 旋转升级）：θ=0 时 umin=vmin=0、umax=w、vmax=h（逐位：
    // x·1=x、Math.min(0,x) 对正数取 0），下式退化为原区间判定（铁律 2）；
    // θ≠0 时取旋转 footprint 外接矩形（同式权威定义见 clamp.rotFootprintAabb）。
    let hu0 = item.u - EPS_UV;
    let hu1 = item.u + item.w + EPS_UV;
    let hv0 = item.v - EPS_UV;
    let hv1 = item.v + item.h + EPS_UV;
    if ((item.rotationDeg ?? 0) !== 0) { // G1-P2-5：缺字段旧档判空，防 NaN 分支
      const rad = (item.rotationDeg * Math.PI) / 180;
      const c = Math.cos(rad);
      const s = Math.sin(rad);
      const wc = item.w * c;
      const wns = -item.w * s;
      const wcHS = wc + item.h * s;
      const wnsHC = wns + item.h * c;
      const hs = item.h * s;
      const hc = item.h * c;
      hu0 = item.u + Math.min(0, wc, wcHS, hs) - EPS_UV;
      hu1 = item.u + Math.max(0, wc, wcHS, hs) + EPS_UV;
      hv0 = item.v + Math.min(0, wns, wnsHC, hc) - EPS_UV;
      hv1 = item.v + Math.max(0, wns, wnsHC, hc) + EPS_UV;
    }
    if (r.x >= hu0 && r.x <= hu1 && r.y >= hv0 && r.y <= hv1) {
      return item.id;
    }
  }
  return null;
}

/* ==================== hitTestFaceStable（§4.9 面命中滞回） ==================== */

/**
 * 带滞回的面命中（§4.9：enter 0.5px / exit 2px），供宿主跨帧持有 lastFaceId
 * 调用，防止指针沿面边界/交线微动时命中面高频切换（UI 闪烁、吸附抖动源）。
 *
 * 语义（Schmitt 触发器式双阈值）：
 * 1. exit 保持：lastFaceId 有效且指针距该面 quad 边界的有符号距离（内正外负，
 *    点到四边最近距离）> −2px——即指针最多刚离开该面 2px 以内——保持 lastFaceId；
 * 2. 否则取 hitTestFace 结果，切换到"新面"须指针深入其边界 ≥0.5px
 *    （enter 门槛：距新面边界 ≥0.5px 才切换）；不足 0.5px 时维持 lastFaceId
 *    （含 lastFaceId=null 时返回 null——首帧须真正进入面 0.5px 才"进入"）；
 * 3. 指针距所有面都远（无候选且旧面已释放）→ null。
 */
export function hitTestFaceStable(
  p: Vec2,
  faces: Record<FaceId, Face>,
  lastFaceId: FaceId | null,
): FaceId | null {
  // 入口归一：运行时脏 lastFaceId（faces 中无该面）视同 null——否则会在
  // "不切换"分支把脏值原样回传给宿主
  const last = lastFaceId !== null ? faces[lastFaceId] : undefined;
  const lastId: FaceId | null = last ? last.id : null;
  // ① exit 滞回：旧面 2px 缓冲带内保持
  if (last && signedDistToQuadBoundary(p, last.quad) > -FACE_EXIT_PX) {
    return lastId;
  }
  // ② 常规命中 + enter 滞回
  const hit = hitTestFace(p, faces);
  if (hit === null) return null;
  if (hit === lastId) return hit; // 仍是旧面：无"切换"可言（EPS_UV 含入的边界带）
  // 切换门槛：指针须深入新面 ≥0.5px；不足则不切换（维持 lastId，可能为 null）
  return signedDistToQuadBoundary(p, faces[hit]!.quad) >= FACE_ENTER_PX ? hit : lastId;
}

/**
 * 点到凸四边形边界的有符号距离（px）：在内为正、在外为负，绝对值 = 点到
 * 四条边线段的最近距离（点到每边取 closestOnSegment 再取 min）。
 *
 * 内外判定用 orient2d 精确符号（§4.9：方向判号不用 EPS——符号翻转即改变
 * 行为的判定必须走 robust 谓词）：凸 quad 的旋向由首三元组 orient 符号给出，
 * p 与四条有向边全部同侧 ⇔ 在内。quad 凸性由 deriveFaces 的 assertValidQuad
 * 上游保证；若传入非凸 quad 结果未定义（防御：sign 为 0 时按"在外"处理）。
 */
function signedDistToQuadBoundary(p: Vec2, quad: Quad): number {
  const first = orient2d(quad[0]!, quad[1]!, quad[2]!);
  if (first === 0) return -minEdgeDist(p, quad); // 病态输入保守按在外
  const sign = Math.sign(first);
  let inside = true;
  for (let i = 0; i < 4; i++) {
    const a = quad[i]!;
    const b = quad[(i + 1) % 4]!;
    const o = orient2d(a, b, p);
    if (o === 0 || Math.sign(o) !== sign) {
      inside = false; // 任一边异侧（或恰在边线上）即在外；边线上 d=±0 对阈值判定无差
      break;
    }
  }
  const d = minEdgeDist(p, quad);
  return inside ? d : -d;
}

/** 点到 quad 四条边线段的最近距离 */
function minEdgeDist(p: Vec2, quad: Quad): number {
  let min = Infinity;
  for (let i = 0; i < 4; i++) {
    const d = dist(closestOnSegment(p, quad[i]!, quad[(i + 1) % 4]!), p);
    if (d < min) min = d;
  }
  return min;
}
