/** 边界钳制（docs/07 §4.3）。owner: A2 —— 契约 stub 已替换为实现（签名不变） */
import type { AnchorClamp, Face, Vec2 } from '../types';
import { clampNum, dot } from '../geometry/vec2';
import { EPS_UV } from '../geometry/eps';

export type Anchor = 'll' | 'lr' | 'ul' | 'ur' | 'center';

/**
 * 物品 footprint 锚角坐标（(u,v)=左下角锚点，w/h 宽高；§4.3）。
 * 为什么独立成公共函数：AnchorClamp 的"特定角不越线"语义（§3.1）需要按锚点名
 * 取 footprint 上的对应角，clampToFace 与未来扩展（如高度带 AnchorClamp 对）共用同一定义。
 */
export function anchorPoint(it: { u: number; v: number; w: number; h: number }, a: Anchor): Vec2 {
  switch (a) {
    case 'll': return { x: it.u, y: it.v };
    case 'lr': return { x: it.u + it.w, y: it.v };
    case 'ul': return { x: it.u, y: it.v + it.h };
    case 'ur': return { x: it.u + it.w, y: it.v + it.h };
    case 'center': return { x: it.u + it.w / 2, y: it.v + it.h / 2 };
    default: {
      // 穷尽性守卫：Anchor 联合新增成员时在此编译报错，防止静默漏分支（为什么不用裸 default 返回：吞掉契约漂移）
      const exhaustive: never = a;
      return exhaustive;
    }
  }
}

/* ---------------- 旋转 footprint（§3.1 rotationDeg / §4.3 / §4.5） ---------------- */

/**
 * 旋转约定（E3 全链路唯一权威定义，faces.ts 命中与 aabb.ts 组凸包内联同式、
 * 以 tests/unit/clamp.test.ts 的 oracle 属性锁定三处逐位一致）：
 * - 旋转在 **UV 参数平面内**进行（ADR-1：UV 域已归一化，旋转不读面 quad/H）；
 * - 坐标朝向按 §3.2 惯例 u 向右、v 向上；**rotationDeg 顺时针为正**——
 *   R(θ)·(x,y) = (x·cosθ + y·sinθ, −x·sinθ + y·cosθ)（θ = 度→弧度）。
 *   自检：局部 +u 轴 (1,0) 经 θ=90° → (0,−1)（指向 v 负方向 = 顺时针）。
 * - 旋转中心 = **锚点 (u,v)**（§3.1"绕锚点"）——锚点是旋转不动点，这保证
 *   旋转编辑不改变物品的位姿真源参考（depthKey/近缘以锚点度量，§4.8，见 depth.ts）。
 *
 * 返回：旋转后四角的 UV 轴对齐外接矩形（同 {u,v,w,h} 形状，(u,v) 仍为其左下角）。
 * 四角 = 锚点 + R(θ)·[(0,0),(w,0),(w,h),(0,h)]；外接矩形锚 = 原锚点 + (umin,vmin) 平移。
 * rotationDeg = 0 时输出逐位等于输入（cos0=1/sin0=0 精确，w·1+w 加 0 均无舍入）。
 *
 * 【性能·C1】纯标量数学（4 次 min/max + 2 次三角），零容器分配；调用方按需复用。
 * 非有限 rotationDeg 不在此防御（NaN 传播是纯函数语义），防御归 clampToFace/validateRequired。
 */
export function rotFootprintAabb(it: {
  u: number; v: number; w: number; h: number; rotationDeg: number;
}): { u: number; v: number; w: number; h: number } {
  const rad = (it.rotationDeg * Math.PI) / 180;
  const c = Math.cos(rad);
  const s = Math.sin(rad);
  // 四局部角的旋转标量展开（与上式同序；局部角 (0,0) 旋转仍为 (0,0)，不参与 min/max 之外的运算）
  const wc = it.w * c;            // (w,0) 的 x
  const wns = -it.w * s;          // (w,0) 的 y
  const wcHS = wc + it.h * s;     // (w,h) 的 x
  const wnsHC = wns + it.h * c;   // (w,h) 的 y
  const hs = it.h * s;            // (0,h) 的 x
  const hc = it.h * c;            // (0,h) 的 y
  const umin = Math.min(0, wc, wcHS, hs);
  const umax = Math.max(0, wc, wcHS, hs);
  const vmin = Math.min(0, wns, wnsHC, hc);
  const vmax = Math.max(0, wns, wnsHC, hc);
  return { u: it.u + umin, v: it.v + vmin, w: umax - umin, h: vmax - vmin };
}

/**
 * 绕"视觉中心"旋转的等价锚点换算（宿主 rotate 手柄 UX 用）：
 * 旋转约定（rotFootprintAabb 头注）以**锚点 (u,v) 为不动点**，物品的视觉中心
 * （旋转矩形对角线中点）= 锚点 + R(θ)·(w/2, h/2) 随 θ 摆动——直接把 rotationDeg
 * 从 θ0 改到 θ1 会让物品绕左下角扫动（手柄在顶边中点，用户观感"绕错轴"）。
 * 本函数返回"中心不动"的等价锚点：anchor(θ1) = center(θ0) − R(θ1)·(w/2, h/2)，
 * 其中 center(θ0) = anchor(θ0) + R(θ0)·(w/2, h/2)。θ1=θ0 时逐位返回原锚点
 * （差值展开形式，见实现）。
 * 消费方：壳层旋转手势预览（渲染即最终位姿，松手零跳变）与
 * rotateItemAroundCenter（run.ts，拒绝式校验后整体落位）。
 */
export function centeredRotationAnchor(
  it: { u: number; v: number; w: number; h: number; rotationDeg: number },
  newRotationDeg: number,
): { u: number; v: number } {
  const rad0 = (it.rotationDeg * Math.PI) / 180;
  const rad1 = (newRotationDeg * Math.PI) / 180;
  const c0 = Math.cos(rad0);
  const s0 = Math.sin(rad0);
  const c1 = Math.cos(rad1);
  const s1 = Math.sin(rad1);
  const hw = it.w / 2;
  const hh = it.h / 2;
  // 差值形式（anchor(θ1) − anchor(θ0) = R(θ0)·(hw,hh) − R(θ1)·(hw,hh) 展开）：
  // 同角时 (c0−c1)=(s0−s1)=0 逐位精确（Math.cos 同输入同输出）→ 恒返回原锚点，
  // 避免 u+hw−hw 的浮点回差（回写真源会让"点了旋转柄没拖"也产出位姿 diff）。
  const dc = c0 - c1;
  const ds = s0 - s1;
  return { u: it.u + hw * dc + hh * ds, v: it.v - hw * ds + hh * dc };
}

/* ---------------- 内部辅助（不进跨模块契约） ---------------- */

/**
 * 半平面与区间交互的迭代轮数上限（§4.3 顺序③：区间钳制先行、半平面后行；
 * 半平面修正可能把另一轴推出界 → 区间复核 → 若仍违例再迭代，最多 4 轮防振荡）。
 * 为什么是 4：单轮 = 半平面投影 + 区间拉回，是两类凸集的交替投影，正常输入 1~2 轮收敛；
 * 4 轮只兜底病态几何（如掠射角半平面），仍不收敛即按"clamp 一票否决"保守回退（见 clampToFace）。
 */
const MAX_HALFPLANE_ROUNDS = 4;

/** 位姿是否满足面内区间（交集域 [loU,hiU]×[loV,hiV]，EPS 贴边容忍；§4.3 ①、§4.9 EPS 政策表）。
 *  E3：域界由调用方按"原锚点区间 ∩ 旋转 AABB 区间"传入（θ=0 时即原区间）。 */
function insideFaceBox(u: number, v: number, loU: number, hiU: number, loV: number, hiV: number): boolean {
  return u >= loU - EPS_UV && u <= hiU + EPS_UV && v >= loV - EPS_UV && v <= hiV + EPS_UV;
}

/** 位姿是否满足全部 AnchorClamp 半平面（dot(n,anchor)+c ≥ −EPS 为合法；§4.3 ②） */
function allHalfPlanesSatisfied(
  u: number,
  v: number,
  w: number,
  h: number,
  extra: readonly AnchorClamp[],
): boolean {
  for (const c of extra) {
    if (dot(c.n, anchorPoint({ u, v, w, h }, c.anchor)) + c.c < -EPS_UV) return false;
  }
  return true;
}

/**
 * 面内钳制（required，一票否决、管线最后执行；§4.3）。
 *
 * 关于 Face 参数：本模块只用其 id/kind 语义（供调用方错误信息与未来扩展），
 * 不读取 quad/H/H⁻¹——因为约束全部在面内 UV 参数系计算（ADR-1：UV 域已归一化，
 * u,v∈[0,1]² 与 7 点面几何完全解耦），quadVersion 变更不影响本函数结果（确定性）。
 *
 * 顺序语义（§4.3 固定）：
 *  ① 区间钳制含半宽：u∈[0,1−w]、v∈[0,1−h]；若 w>1−EPS 或 h>1−EPS（区间为空）
 *     返回 null = required 拒绝信号（管线整帧拒绝；centerOversize 已随刀1 删）；
 *  ② 依次施加每个 AnchorClamp：锚点 p=anchorPoint，d=dot(n,p)+c，d<−EPS 则整体位移
 *     Δ=(−d)·n 沿法线投回合法侧（物品刚体平移、形状不变）；
 *  ③ 半平面修正可能把另一轴推出界——每轮后做区间复核；若仍违例（EPS 容差）迭代应用，
 *     最多 MAX_HALFPLANE_ROUNDS 轮（防振荡）；仍违例则返回"该次（末轮）半平面前结果"：
 *     它经过区间复核、是区间合法的最近位姿——§4.3"clamp 一票否决"语义：
 *     宁可保持上一合法（面内包含是最硬的 required 不变量，§2.6 fuzz 断言 u,v∈[0,1]），
 *     不输出越界值；半平面在交集为空（物品大到无可行位姿）时让步。
 *
 * 旋转语义（E3/V1，§3.1 rotationDeg"绕锚点"）：rotationDeg 非 0/undefined 时，
 * ①与③的区间域取 **旋转 AABB ∩ 原锚点区间** 的交集（两域逐轴取更紧界）：
 * - 旋转 AABB（rotFootprintAabb）：保证旋转后四角全部在面内（§4.3"四角必须全部落在面内"）；
 * - 原锚点区间 [0,1−w]×[0,1−h]：required 不变量③（validateRequired.checkInsideFace）
 *   按位姿真源锚点判定（契约冻结，不读 rotationDeg）——clamp 只按旋转 AABB 钳会产出
 *   "clamp 合法、required 判违例→整帧回滚"的自相矛盾（死锁），故必须同时满足。
 * 两域交集下锚点仍是逐轴独立钳制（沿边滑动语义不变）；返回值仍为**锚点**。
 * 区间为空判定同样按交集：旋转 AABB 域空（rotAabb.w>1−EPS 或 rotAabb.h>1−EPS）
 * 或原域空 → null。rotationDeg=0/undefined：逐位走原路径（rotFootprintAabb 在
 * θ=0 时返回输入本身，交集域与原域相同——统一走交集代码路径即可逐位一致，
 * 无需分支，见实现）。
 *
 * 防御性拒绝（非契约语义、保守扩展）：u/v/w/h/rotationDeg 非有限或 w/h ≤ 0 时返回 null。
 * 为什么：§4.9 约定这类输入由构造性校验在上游拦截、绝不放 NaN 进管线，此处兜底
 * 是为了不让 NaN/负尺寸经 clampNum 静默产出 NaN 位姿（required 级"拒绝"优于"污染"）。
 */
export function clampToFace(
  it: { u: number; v: number; w: number; h: number },
  f: Face,
  extra?: readonly AnchorClamp[],
  /** E3/V1 旋转扩展（集成者裁决，签名向后兼容）：面内旋转角（度，绕锚点，顺时针为正）。
   *  非 0 时①③的钳制域取旋转 footprint 的 UV 外接矩形 ∩ 原锚点区间（E3 实现
   *  rotFootprintAabb 导出），保证旋转后四角仍在面内且 required 区间不变量成立；
   *  0/undefined 时行为与原实现逐位一致。 */
  rotationDeg?: number,
): { u: number; v: number } | null {
  // 防御：非有限字段 / 非正尺寸 → 拒绝（见函数注释；正常输入由 §4.9 构造性校验保证）
  if (
    !Number.isFinite(it.u) || !Number.isFinite(it.v) ||
    !Number.isFinite(it.w) || !Number.isFinite(it.h) ||
    (rotationDeg !== undefined && !Number.isFinite(rotationDeg)) ||
    it.w <= 0 || it.h <= 0
  ) {
    return null;
  }
  // 旋转域（E3）：θ=0 时 rotFootprintAabb 输出 == 输入（逐位），交 concentrated 界即原界，
  // 下方全部路径与原实现逐位一致（铁律 2：缺省旋转零行为漂移，无 if 分支）
  const rot = rotFootprintAabb({ u: it.u, v: it.v, w: it.w, h: it.h, rotationDeg: rotationDeg ?? 0 });
  // ① 区间为空（物品宽/高大于面）：任一域 w/h > 1−EPS → required 拒绝信号。
  //    为什么用 1−EPS 而非 1：剩余可行区间宽度 < EPS 时无有效活动余地，
  //    按任务契约（stub 注释）视为空区间交由上层拒绝/降级。
  //    旋转域：旋转外接矩形比原矩形大（θ≠0 时 w′≥w 恒成立），单独判。
  if (it.w > 1 - EPS_UV || it.h > 1 - EPS_UV ||
      rot.w > 1 - EPS_UV || rot.h > 1 - EPS_UV) {
    return null;
  }

  // ① 区间钳制含半宽，取两域交集的更紧界（§4.3 分轴独立 → 沿边滑动语义不变）：
  //    原锚点域 [0, 1−w]；旋转 AABB 域 [−umin, 1−rot.w−umin]（AABB 锚 (rot.u,rot.v)
  //    随原锚点 (it.u,it.v) 一比一平移——rot.u = it.u + umin，故钳 rot 域的 u 等价于
  //    钳原锚点 u，两域同轴无耦合，交集界直接逐轴合并）。θ=0 时 umin=0、rot.w=w
  //    （逐位：x·1=x、x−0=x），下式逐位退化为 clampNum(u, 0, 1−w)（原式，铁律 2）。
  const loU = Math.max(0, -(rot.u - it.u));
  const hiU = Math.min(1 - it.w, 1 - rot.w - (rot.u - it.u));
  const loV = Math.max(0, -(rot.v - it.v));
  const hiV = Math.min(1 - it.h, 1 - rot.h - (rot.v - it.v));
  let u = clampNum(it.u, loU, hiU);
  let v = clampNum(it.v, loV, hiV);

  // 无半平面时区间钳制即终值（O(1)，无迭代路径，保持确定性）
  if (extra === undefined || extra.length === 0) {
    return { u, v };
  }

  // ②③ 半平面 + 区间复核迭代
  let fallbackU = u; // "该次半平面前结果"（区间合法）：迭代耗尽仍违例时的保守回退
  let fallbackV = v;
  for (let round = 0; round < MAX_HALFPLANE_ROUNDS; round++) {
    const beforeU = u; // 本轮半平面前位姿（经上一轮/基线区间复核，区间合法）
    const beforeV = v;

    // ② 依次施加每个 AnchorClamp：d<−EPS 则整体位移。
    /* 【G3-P1-2 修复·开源审计】法向归一化：有符号距离 d = dot(n,p)+c 的量纲是
     * |n| 倍——原式 Δ=(−d)·n 仅在 |n|=1 时恰好落到边界；|n|=2 过冲一倍。
     * 实测同一约束（u≥0.5）|n|=1 解 u=0.5、|n|=2 解 u=0.9（同等约束不同解，
     * 违反"约束语义与参数化无关"）。改为精确投影 Δ = −(d/|n|²)·n：
     * 对 |n|=1 逐位等价（/1 精确），单位法向路径行为不变（铁律 2）。 */
    for (const c of extra) {
      const p = anchorPoint({ u, v, w: it.w, h: it.h }, c.anchor);
      const d = dot(c.n, p) + c.c;
      if (d < -EPS_UV) {
        const n2 = c.n.x * c.n.x + c.n.y * c.n.y;
        if (n2 > 1e-18) { // 零向量法向防御（退化输入）：跳过，由 allHalfPlanesSatisfied 兜底
          u += (-d / n2) * c.n.x;
          v += (-d / n2) * c.n.y;
        }
      }
    }

    // ③ 区间复核：半平面位移可能把另一轴推出面内区间（交集域），拉回。
    //    θ=0 时 loU/hiU/loV/hiV 与原式 clampNum(u,0,1−w) 逐位同值（见①注释）。
    u = clampNum(u, loU, hiU);
    v = clampNum(v, loV, hiV);

    // 收敛判定：区间（交集域）与全部半平面均满足（EPS 容差）→ 即为结果
    if (insideFaceBox(u, v, loU, hiU, loV, hiV) && allHalfPlanesSatisfied(u, v, it.w, it.h, extra)) {
      return { u, v };
    }

    // 未收敛：记录本轮半平面前结果为保守回退点，进入下一轮
    fallbackU = beforeU;
    fallbackV = beforeV;
  }

  // 迭代耗尽仍违例（区间∩半平面为空、或掠射角几何收敛慢于轮次上限）：
  // 返回末轮半平面前结果——区间合法（每轮入口都经区间复核），
  // 半平面可能未满足，但不输出越出面的位姿（§4.3"宁可保持上一合法"）。
  return { u: fallbackU, v: fallbackV };
}

/**
 * 尺寸极值 + 纵横比锁（短边收敛闭式；§4.3 顺序①：resize 手势先施加本函数，
 * 再用最终 w,h 做区间与半平面钳制）。非法 limits（min>max、任一 ≤0、非有限）返回 null。
 *
 * 为什么 lockAspect 用闭式而非迭代：保持传入 w:h 比 r=w/h 时，w 的可行区间是
 * [minW,maxW] ∩ [r·minH, r·maxH]（h=w/r 代入 h 界限即得），一次区间钳制同时满足
 * 全部四条界限——受约束更紧的一轴（"短边"）自然决定结果，无需逼近。
 * 区间为空 = 该比例在界限内无解 → 返回 null（resize 拒绝式语义，§5.6：
 * "resize/rotate 采用拒绝式：不合法则不生效"）。
 */
export function applyResizeLimits(
  w: number,
  h: number,
  limits: { minW: number; maxW: number; minH: number; maxH: number; lockAspect?: boolean },
): { w: number; h: number } | null {
  const { minW, maxW, minH, maxH } = limits;
  const lockAspect = limits.lockAspect ?? false;

  // limits 非法：非有限 / ≤0 / min>max → null（契约语义）
  if (
    !Number.isFinite(minW) || !Number.isFinite(maxW) ||
    !Number.isFinite(minH) || !Number.isFinite(maxH) ||
    minW <= 0 || maxW <= 0 || minH <= 0 || maxH <= 0 ||
    minW > maxW || minH > maxH
  ) {
    return null;
  }
  // 输入非有限或非正：无法定义有意义的比例/钳制 → 拒绝（§4.9 兜底，同 clampToFace 防御）
  if (!Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) {
    return null;
  }

  if (!lockAspect) {
    // 各轴独立钳 min/max（§4.3 顺序①）
    return { w: clampNum(w, minW, maxW), h: clampNum(h, minH, maxH) };
  }

  // lockAspect：保持传入 w:h 比，按短边收敛（闭式）
  const r = w / h;
  const lo = Math.max(minW, r * minH); // w 下界 = max(自身下界, h 下界换算)
  const hi = Math.min(maxW, r * maxH); // w 上界 = min(自身上界, h 上界换算)
  if (lo > hi) {
    // 比例与界限矛盾（如 r=1 但 [minW,maxW]∩[minH,maxH]=∅）：拒绝式返回 null
    return null;
  }
  const wOut = clampNum(w, lo, hi);
  // h 显式再钳一次：纯为消除 (r·maxH)/r 的 1ulp 往返舍入，保证界限严格成立
  // （对比例的扰动 ~1e-16 量级，远小于测试/下游的 EPS 容差）
  const hOut = clampNum(wOut / r, minH, maxH);
  return { w: wOut, h: hOut };
}


/* 【精简 2026-11-05·刀3】clampToSlot（槽域三态裁决）已整删——"放上即抬升"语义下
 *  盛放子物不再被钳进槽 rect（面域 clampToFace 照旧管辖），槽 rect 只承担传播
 *  锚点与渲染抬升语义。 */
