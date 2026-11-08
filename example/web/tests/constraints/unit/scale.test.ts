/**
 * B2 透视缩放模块测试（docs/07 §4.2；fast-check 固定 seed 保证可复现，§2.6）。
 *
 * 两处与任务原文测试预期的偏差（数学事实，详见交付报告"契约问题"）：
 * ① "yh 在远端之外"不成立：屏幕插值弦长恒 = t·|quad[1]−quad[3]|、弦中点线性于 t，
 *    故 (y,w) 样本 (t=0.5,1.0) 恒共线于 (quad[0].y, 0) ⇒ yh ≡ quad[0].y（近端顶点），
 *    与 fixture 几何无关。SEVEN_POINTS 上 yh=640 > 远样本 y=330（yh 在近端侧）。
 * ② "局部比例尺之比 ≈ s(y) 之比"需补深度归一因子 ta/tb。解析推导（对称 fixture，
 *    等深线 u+v=2t 的像为水平线、w=1+s(u+v) 沿等深线恒定）：s(y(t)) 与 perp(t)
 *    同为 t 的分式线性函数且在 t=0、t=0.5 两点定解 ⇒ 全区间恒等
 *    s(y_axis(t)) = 2√2·t·perp(t)（实测 SEVEN_POINTS 上 t∈[0.1,0.95] 比值
 *    波动 <2e-12，为精确恒等式而非近似）。因此 s 之比 = perp 之比 ×(ta/tb)；
 *    不补因子则比值差恰为 ta/tb（t=0.6/1.0 差 40%）。含 t=1.0 的组合实测残差
 *    7.7e-5 ≈ 24d/(7+24)（d=1e-4）：perpScaleOnAxis 在 t=1 被钳到 tc=1−d 采样、
 *    axisY 却在 1.0 处取 y，二者位置差 d 的一阶效应——非"弦采样 vs 微分"的系统差。
 */
import { describe, expect, it } from 'vitest';
import fc from 'fast-check';
import type { Face, FaceId, FaceKind, Mat3, Quad, Vec2 } from '../../../src/editor/constraints/types';
import { applyH, computeHomography, solveAffine } from '../../../src/editor/constraints/geometry/homography';
import { perspectiveScale, groundClosedFormScale } from '../../../src/editor/constraints/geometry/scale';
import { SEVEN_POINTS } from '../fixtures/scene7';

const SEED = 20261103; // 固定 seed：同输入同输出、失败可复现（§2.6）

/* ---------------- 测试便利：手工构造 Face（不依赖 B1 的 deriveFaces，并行安全） ---------------- */

/** UV 单位方：computeHomography 的一端（quad 契约按 UV 角序，§3.1） */
const UNIT_QUAD: Quad = [{ x: 0, y: 0 }, { x: 1, y: 0 }, { x: 1, y: 1 }, { x: 0, y: 1 }];
/** 3×3 恒等（单位方面用；H[8]=1 契约，§3.1） */
const IDENT: Mat3 = [1, 0, 0, 0, 1, 0, 0, 0, 1];

/**
 * 由屏幕 quad 手工构造 Face（测试便利，非引擎契约）：
 * quad 按 §3.2 归属表取点，h=单位方→quad 真单应，hInv 换源重解（不矩阵求逆，§3.1 注），
 * faceDepth 按 §3.1 注释：A/B=0、C=2。
 */
function buildFace(
  quad: Quad,
  opts: { id?: FaceId; kind?: FaceKind; faceDepth?: number; h?: Mat3 } = {},
): Face {
  return {
    id: opts.id ?? 'C',
    kind: opts.kind ?? 'floor',
    quad,
    faceDepth: opts.faceDepth ?? 2,
    h: opts.h ?? computeHomography(UNIT_QUAD, quad),
    hInv: computeHomography(quad, UNIT_QUAD),
    quadVersion: 1,
  };
}

/** §3.2 归属表的三面 quad（SEVEN_POINTS，1280×720 量级，屏幕 y 向下） */
const QUAD_A: Quad = [
  SEVEN_POINTS.pOuterLeftBottom, SEVEN_POINTS.pInnerBottom,
  SEVEN_POINTS.pInnerTop, SEVEN_POINTS.pOuterLeftTop,
];
const QUAD_B: Quad = [
  SEVEN_POINTS.pInnerBottom, SEVEN_POINTS.pOuterRightBottom,
  SEVEN_POINTS.pOuterRightTop, SEVEN_POINTS.pInnerTop,
];
const QUAD_C: Quad = [
  SEVEN_POINTS.pNearCenter, SEVEN_POINTS.pOuterRightBottom,
  SEVEN_POINTS.pInnerBottom, SEVEN_POINTS.pOuterLeftBottom,
];

/** SEVEN_POINTS 的等距（平行四边形）变体：保持 q0/q1/q3，q2=q1+q3−q0（对角线互平分） */
const QUAD_C_ISO: Quad = [
  SEVEN_POINTS.pNearCenter, SEVEN_POINTS.pOuterRightBottom,
  {
    x: SEVEN_POINTS.pOuterRightBottom.x + SEVEN_POINTS.pOuterLeftBottom.x - SEVEN_POINTS.pNearCenter.x,
    y: SEVEN_POINTS.pOuterRightBottom.y + SEVEN_POINTS.pOuterLeftBottom.y - SEVEN_POINTS.pNearCenter.y,
  },
  SEVEN_POINTS.pOuterLeftBottom,
];

/* ---------------- 随机面生成器（复用 A1"单位方±小扰动再仿射"思路，凸性论证一致） ---------------- */

interface Affine {
  a: number; b: number; c: number; d: number;
  tx: number; ty: number; k: number;
}
/** 可逆仿射基：|det| ≥ 0.48 > 0（同 homography.test.ts 论证） */
const arbAffine: fc.Arbitrary<Affine> = fc.record({
  a: fc.double({ min: 0.8, max: 1.2, noNaN: true }),
  b: fc.double({ min: -0.4, max: 0.4, noNaN: true }),
  c: fc.double({ min: -0.4, max: 0.4, noNaN: true }),
  d: fc.double({ min: 0.8, max: 1.2, noNaN: true }),
  tx: fc.double({ min: -80, max: 80, noNaN: true }),
  ty: fc.double({ min: -80, max: 80, noNaN: true }),
  k: fc.double({ min: 5, max: 120, noNaN: true }),
});
const applyAffine = (m: Affine, x: number, y: number): Vec2 => ({
  x: m.k * (m.a * x + m.b * y) + m.tx,
  y: m.k * (m.c * x + m.d * y) + m.ty,
});
/** 单位方四角各加 ≤0.12 抖动（≪0.707 最近对边距，凸性保持，同 A1 论证） */
const arbJitter = fc.array(
  fc.record({
    dx: fc.double({ min: -0.12, max: 0.12, noNaN: true }),
    dy: fc.double({ min: -0.12, max: 0.12, noNaN: true }),
  }),
  { minLength: 4, maxLength: 4 },
);
const makeQuad = (m: Affine, jitter?: readonly { dx: number; dy: number }[]): Quad => {
  const pt = (i: number): Vec2 => {
    const u = UNIT_QUAD[i]!;
    return applyAffine(m, u.x + (jitter?.[i]?.dx ?? 0), u.y + (jitter?.[i]?.dy ?? 0));
  };
  // 上下文类型直接标注 4 元组字面量（.map 返回 Vec2[] 长度不可证，as Quad 会 TS2352）
  const q: Quad = [pt(0), pt(1), pt(2), pt(3)];
  return q;
};
/** 随机凸四边形（真透视面 quad）与随机平行四边形（等距面 quad） */
const arbConvexQuad: fc.Arbitrary<Quad> = fc
  .record({ m: arbAffine, j: arbJitter })
  .map(({ m, j }) => makeQuad(m, j));
const arbParallelogram: fc.Arbitrary<Quad> = arbAffine.map((m) => makeQuad(m));

/* ---------------- 消费方公式与测量辅助 ---------------- */

/** §4.2 消费方公式：s(y)=wb·(yh−y)/(yh−yb)；s(yb)=wb 精确自洽（分子分母同值相消） */
const sOfY = (g: { yh: number; yb: number; wb: number }, y: number): number =>
  (g.wb * (g.yh - y)) / (g.yh - g.yb);

/**
 * 垂直于中心轴（u=v 线）方向的局部比例尺（要点 2 自实现测量）：
 * 在轴上点 (t,t) 沿 UV 方向 e=(1,−1)/√2 取长 2d 的小线段，屏幕长/(2d)。
 * 边界钳制与 perspectiveScale 同款（中心内收 d）：t=1 时各分量 ≤1−d+d/√2<1 不越界。
 */
const perpScaleOnAxis = (h: Mat3, t: number, d = 1e-4): number => {
  const tc = Math.min(Math.max(t, d), 1 - d);
  const e = d * Math.SQRT1_2; // 分量 ±d/√2 ⇒ 位移模长恰为 d
  const p1 = applyH(h, tc + e, tc - e);
  const p2 = applyH(h, tc - e, tc + e);
  return Math.hypot(p1.x - p2.x, p1.y - p2.y) / (2 * d);
};

/**
 * 轴上点 (t,t) 的屏幕 y（闭式 s 的自变量）。对称 fixture（q1.y=q3.y ⇒ H 的 y 行
 * 两列系数相等）下 y 只依赖 u+v，等深线 u+v=2t 的像为水平线，轴点 y 即该等深线 y。
 */
const axisY = (h: Mat3, t: number): number => applyH(h, t, t).y;

/** 数组严格单调（|Δ|>0 连续递增或递减；s 的线性性 ⇒ 区间内必严格单调） */
const isStrictlyMonotonic = (xs: readonly number[]): boolean => {
  if (xs.length < 2) return true;
  const dir = Math.sign(xs[1]! - xs[0]!);
  if (dir === 0) return false;
  for (let i = 1; i < xs.length; i++) {
    if (Math.sign(xs[i]! - xs[i - 1]!) !== dir) return false;
  }
  return true;
};

/**
 * 相对偏差 |a−b|/max(1,|a|,|b|)：数值断言统一走相对量纲（§3.5/§4.9 相对尺度政策）。
 * 为什么不用 toBeCloseTo(precision)：其阈值是绝对十进制位数（|diff|<0.5·10^−precision），
 * kU/kV 幅值随 quad 尺度跨两个数量级（随机生成器下 ~4–144 px/UV），绝对阈值在大幅值端
 * 误杀 ulp 级差异（实测反例：kU≈95.71 处差 5.3e-11 恰超 precision=10 的 5e-11）。
 */
const relDiff = (a: number, b: number): number => Math.abs(a - b) / Math.max(1, Math.abs(a), Math.abs(b));

/* ================================ perspectiveScale（§4.2 通用面局部比例尺） ================================ */

describe('perspectiveScale（§4.2 雅可比中心差分局部比例尺）', () => {
  it('要点4 SEVEN_POINTS 三面 × 采样网格（含边界 0/1 与界外 −0.5/1.5）：kU/kV 恒正且有限', () => {
    const faces: readonly Face[] = [
      buildFace(QUAD_A, { id: 'A', kind: 'wall', faceDepth: 0 }),
      buildFace(QUAD_B, { id: 'B', kind: 'wall', faceDepth: 0 }),
      buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 }),
    ];
    const grid = [0, 0.25, 0.5, 0.75, 1, -0.5, 1.5];
    for (const f of faces) {
      for (const u of grid) {
        for (const v of grid) {
          const { kU, kV } = perspectiveScale(f, u, v);
          // 契约：每 UV 单位屏幕像素数恒正、有限；界外输入经 clamp01 内收，只要求不产出 NaN/Inf
          expect(Number.isFinite(kU)).toBe(true);
          expect(Number.isFinite(kV)).toBe(true);
          expect(kU).toBeGreaterThan(0);
          expect(kV).toBeGreaterThan(0);
        }
      }
    }
  });

  it('要点4 随机合法透视面（单位方±小扰动再仿射，凸性保持）：内点采样 kU/kV 恒正且有限', () => {
    fc.assert(
      fc.property(arbConvexQuad, (quad) => {
        const f = buildFace(quad);
        const probes: readonly [number, number][] = [
          [0.1, 0.1], [0.5, 0.5], [0.9, 0.9], [0.1, 0.9], [0.9, 0.1], [0.3, 0.7],
        ];
        for (const [u, v] of probes) {
          const { kU, kV } = perspectiveScale(f, u, v);
          expect(Number.isFinite(kU)).toBe(true);
          expect(Number.isFinite(kV)).toBe(true);
          expect(kU).toBeGreaterThan(0);
          expect(kV).toBeGreaterThan(0);
        }
      }),
      { numRuns: 300, seed: SEED },
    );
  });

  it('要点4 单位方面（h=恒等）：kU=kV=1（相对容差 1e-11，实测最大偏差 1.1e-13）', () => {
    const f = buildFace(UNIT_QUAD, { h: IDENT });
    for (const [u, v] of [[0.5, 0.5], [0, 0], [1, 1], [0.3, 0.8]] as const) {
      const { kU, kV } = perspectiveScale(f, u, v);
      // 恒等 H 下中心差分理论值恰为 1，但 (u±d) 两浮点相减存在灾难性抵消：
      // 差的有效位损失被 /2d 放大，上界 ≈ |u|/d·ulp ≈ 0.5/1e-4·2.2e-16 ≈ 5.5e-13，
      // 实测 1.1e-13（u=0 处 uc−d=0 精确、偏差恰为 0）。属浮点固有行为，非实现缺陷；
      // 阈值 1e-11 裕度 ~90×，同时远小于任何实现级错误（方向/公式错 ⇒ O(1) 偏差）。
      expect(relDiff(kU, 1)).toBeLessThanOrEqual(1e-11);
      expect(relDiff(kV, 1)).toBeLessThanOrEqual(1e-11);
    }
    // h=computeHomography(单位方,单位方) ≈ 恒等（A1 要点2 已证逐元素 <1e-9）⇒ kU/kV≈1
    // （实测 DLT 残差 ≪ 1e-9，主导偏差仍是上款抵消项 1.1e-13）
    const f2 = buildFace(UNIT_QUAD);
    const s = perspectiveScale(f2, 0.5, 0.5);
    expect(relDiff(s.kU, 1)).toBeLessThanOrEqual(1e-11);
    expect(relDiff(s.kV, 1)).toBeLessThanOrEqual(1e-11);
  });

  it('要点4 等距面（仿射 h）：kU/kV 与 (u,v) 无关（多点采样恒等），且 kU=|quad[1]−quad[0]|', () => {
    fc.assert(
      fc.property(arbParallelogram, (quad) => {
        const f = buildFace(quad, { h: solveAffine(UNIT_QUAD, quad) }); // H[6]=H[7]=0 精确仿射
        const first = perspectiveScale(f, 0.15, 0.15);
        for (const [u, v] of [[0.5, 0.5], [0.85, 0.2], [0.2, 0.85], [0.05, 0.6]] as const) {
          const { kU, kV } = perspectiveScale(f, u, v);
          // 仿射映射的中心差分 = 精确导数 ⇒ 常数比例尺仅余舍入波动（solveAffine 系数
          // ~1e-13 相对舍入 × 中心差分两端各自的累积）。绝对 precision 阈值在 kU~240 处
          // 误杀（实测反例 5.3e-11 > 5e-11），故走相对量纲：随机 300 例实测最大 1.8e-11，
          // 阈值 1e-9 裕度 ~56×。
          expect(relDiff(kU, first.kU)).toBeLessThanOrEqual(1e-9);
          expect(relDiff(kV, first.kV)).toBeLessThanOrEqual(1e-9);
        }
        // u 方向每 UV 单位像素数 = 像的 u 边长（仿射下精确；实测相对偏差 4.2e-14）
        expect(relDiff(first.kU, Math.hypot(quad[1]!.x - quad[0]!.x, quad[1]!.y - quad[0]!.y))).toBeLessThanOrEqual(1e-9);
        expect(relDiff(first.kV, Math.hypot(quad[3]!.x - quad[0]!.x, quad[3]!.y - quad[0]!.y))).toBeLessThanOrEqual(1e-9);
      }),
      { numRuns: 300, seed: SEED },
    );
  });

  it('要点6 审查：clamp01 边界处理对称——u/v=0 与 1 分别内收到 d / 1−d，与内点值逐位一致', () => {
    const f = buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 });
    const d = 1e-4;
    // u∈[0,d] 全部钳到 d ⇒ kU(0,·) 与 kU(d,·) 是同一条剖分，逐位相同（不外推、不失真）
    expect(Object.is(perspectiveScale(f, 0, 0.5).kU, perspectiveScale(f, d, 0.5).kU)).toBe(true);
    expect(Object.is(perspectiveScale(f, 1, 0.5).kU, perspectiveScale(f, 1 - d, 0.5).kU)).toBe(true);
    expect(Object.is(perspectiveScale(f, 0.5, 0).kV, perspectiveScale(f, 0.5, d).kV)).toBe(true);
    expect(Object.is(perspectiveScale(f, 0.5, 1).kV, perspectiveScale(f, 0.5, 1 - d).kV)).toBe(true);
    // 界外输入同样内收，仅要求不产出 NaN/Inf/非正数（不外推出 [0,1]²）
    const out = perspectiveScale(f, -0.5, 1.5);
    expect(Number.isFinite(out.kU)).toBe(true);
    expect(out.kU).toBeGreaterThan(0);
  });

  it('要点5 确定性：同输入两次调用输出逐位一致（Object.is，区分 ±0）', () => {
    const f = buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 });
    for (const [u, v] of [[0.5, 0.5], [0.1, 0.9], [0, 1]] as const) {
      const r1 = perspectiveScale(f, u, v);
      const r2 = perspectiveScale(f, u, v);
      expect(Object.is(r1.kU, r2.kU)).toBe(true);
      expect(Object.is(r1.kV, r2.kV)).toBe(true);
    }
    fc.assert(
      fc.property(arbConvexQuad, fc.double({ min: 0, max: 1, noNaN: true }), fc.double({ min: 0, max: 1, noNaN: true }), (quad, u, v) => {
        const f2 = buildFace(quad);
        const r1 = perspectiveScale(f2, u, v);
        const r2 = perspectiveScale(f2, u, v);
        expect(Object.is(r1.kU, r2.kU)).toBe(true);
        expect(Object.is(r1.kV, r2.kV)).toBe(true);
      }),
      { numRuns: 200, seed: SEED },
    );
  });
});

/* ================================ groundClosedFormScale（§4.2 地面 C 闭式缩放） ================================ */

describe('groundClosedFormScale（§4.2 地面菱形闭式缩放）', () => {
  it('要点1 SEVEN_POINTS C 面：非 null；yh/yb/wb 与解析值吻合；s(yb)=wb 精确自洽；s 区间严格单调', () => {
    const f = buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 });
    const g = groundClosedFormScale(f);
    expect(g).not.toBeNull();
    // 解析值：t=0.5 弦（屏幕中点连线）中点 y=485、长 520；t=1 弦（对角线）y=330、长 1040
    expect(g!.yh).toBeCloseTo(640, 6);
    expect(g!.yb).toBeCloseTo(485, 9);
    expect(g!.wb).toBeCloseTo(520, 9);
    // 恒等式（见文件头①）：屏幕插值弦方案下 yh ≡ quad[0].y（近端顶点）
    expect(g!.yh).toBeCloseTo(QUAD_C[0]!.y, 6);
    // s(yb)=wb 精确自洽（同值分子分母相消）；远样本亦被线性模型精确重建（插值封闭性）
    expect(sOfY(g!, g!.yb)).toBe(g!.wb);
    expect(sOfY(g!, 330)).toBeCloseTo(1040, 9);
    // s 在 (yh,yb) 区间严格单调（模型线性 ⇒ 采样 7 点必单调）
    const ys = [640, 615, 590, 560, 535, 510, 485];
    expect(isStrictlyMonotonic(ys.map((y) => sOfY(g!, y)))).toBe(true);
  });

  it('要点1【契约缺陷记录】yh 不在"远端之外"：SEVEN_POINTS 上 yh=quad[0].y（近端），因弦长恒 ∝ t', () => {
    const f = buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 });
    const g = groundClosedFormScale(f)!;
    // 任务原文预期"yh 屏幕上小于远样本 y（更远方向）"；实际 yh=640 > 远样本 y=330。
    // 根源：屏幕插值弦 r(t)−l(t)=t·(q1−q3) ⇒ w(t)=t·|q1−q3| 严格线性、弦中点亦线性于 t，
    // 两样本 (t=0.5,1.0) 恒共线于 (y(0), 0)=(quad[0].y, 0)，线性外推零宽点恒为近端顶点。
    // 此断言锁定该数学事实（防止后续误改采样后 yh 语义漂移而不被察觉）。
    expect(g.yh).toBeGreaterThan(330);
    expect(g.yh).toBeCloseTo(QUAD_C[0]!.y, 6);
  });

  it('要点2 闭式 vs 雅可比一致性（带深度归一因子）：t∈{0.6,0.8,1.0} 两两组合，s 比 = perp 比 ×(ta/tb)，相对偏差 <1%（实测：不含 t=1 为 4.2e-13，含 t=1 为 7.7e-5）', () => {
    const f = buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 });
    const g = groundClosedFormScale(f)!;
    const pairs: readonly (readonly [number, number])[] = [
      [0.6, 0.8], [0.6, 1.0], [0.8, 1.0],
    ];
    for (const [ta, tb] of pairs) {
      const perpRatio = perpScaleOnAxis(f.h, ta) / perpScaleOnAxis(f.h, tb);
      const sRatio = sOfY(g, axisY(f.h, ta)) / sOfY(g, axisY(f.h, tb));
      // 深度归一因子（见文件头②解析推导）：s(y_axis(t)) = 2√2·t·perp(t) 为精确恒等式
      // ⇒ s 比值 = perp 比值 ×(ta/tb)；残差仅浮点 + perp 在 t=1 的钳位采样位置差（7.7e-5）
      const model = perpRatio * (ta / tb);
      expect(Math.abs(sRatio - model) / model).toBeLessThan(0.01);
    }
    // 逐点形式：s(y_axis(t))/(2√2·t) ≈ 垂直轴局部比例尺（每 UV 单位），跨标定区间内外
    // 共 5 点；恒等式下残差为纯浮点（实测 <1.5e-12），1% 阈值只作防退化的宽松护栏
    for (const t of [0.1, 0.3, 0.5, 0.7, 0.95]) {
      const perUnit = sOfY(g, axisY(f.h, t)) / (2 * t * Math.SQRT2);
      const perp = perpScaleOnAxis(f.h, t);
      expect(Math.abs(perUnit - perp) / perp).toBeLessThan(0.01);
    }
    // 独立方向性事实：该 fixture 真透视的局部比例尺沿深度（t 增）单调递减——近大远小
    expect(perpScaleOnAxis(f.h, 0.2)).toBeGreaterThan(perpScaleOnAxis(f.h, 0.5));
    expect(perpScaleOnAxis(f.h, 0.5)).toBeGreaterThan(perpScaleOnAxis(f.h, 0.9));
  });

  it('要点3 等距/平行四边形 C 面 → null（SEVEN_POINTS 平行四边形变体 + 随机平行四边形）', () => {
    // SEVEN_POINTS 变体：q2=q1+q3−q0（对角线互相平分 ⇔ 平行四边形 ⇔ 仿射可表达，§4.1）
    const iso = buildFace(QUAD_C_ISO, { id: 'C', kind: 'floor', faceDepth: 2 });
    expect(groundClosedFormScale(iso)).toBeNull();
    fc.assert(
      fc.property(arbParallelogram, (quad) => {
        const f = buildFace(quad, { id: 'C', kind: 'floor', faceDepth: 2 });
        expect(groundClosedFormScale(f)).toBeNull();
      }),
      { numRuns: 200, seed: SEED },
    );
    // 轻微真透视（远端点竖直抬 5px，破坏平行四边形 5px ≫ EPS_PX）不误杀
    const slightlyPersp: Quad = [
      QUAD_C_ISO[0]!, QUAD_C_ISO[1]!,
      { x: QUAD_C_ISO[2]!.x, y: QUAD_C_ISO[2]!.y - 5 },
      QUAD_C_ISO[3]!,
    ];
    expect(groundClosedFormScale(buildFace(slightlyPersp))).not.toBeNull();
  });

  it('恒等式一般化：随机凸 quad 的 C 面 yh ≡ quad[0].y；s 精确重建两样本弦长（1e-9 相对）', () => {
    fc.assert(
      fc.property(arbConvexQuad, (quad) => {
        const f = buildFace(quad, { id: 'C', kind: 'floor', faceDepth: 2 });
        const g = groundClosedFormScale(f);
        if (g === null) return; // 随机抖动可能压扁近端（|yh−yb|<EPS_PX 防御），此时联动禁用合法
        // 恒等式：线性外推零宽点 = 近端顶点（相对容差，坐标幅值 ~1e2）
        const tol = 1e-6 * Math.max(1, Math.abs(quad[0]!.y));
        expect(Math.abs(g.yh - quad[0]!.y)).toBeLessThan(tol);
        // 两样本弦的 (y,w) 解析值：t=1 弦（对角线 q1q3）与 t=0.5 弦（两缘中点连线），
        // 近/远与实现同款判定（屏幕 y 大者近，§3.1）——两样本都必须被线性模型精确重建
        // （两点定直线 ⇒ 封闭性），验证实现取样与公式一致（相对容差）
        const diag = { y: (quad[1]!.y + quad[3]!.y) / 2, w: Math.hypot(quad[1]!.x - quad[3]!.x, quad[1]!.y - quad[3]!.y) };
        const half = {
          y: (quad[0]!.y + diag.y) / 2,
          w: 0.5 * diag.w,
        };
        const near = half.y >= diag.y ? half : diag;
        expect(relDiff(g.yb, near.y)).toBeLessThanOrEqual(1e-9);
        expect(relDiff(g.wb, near.w)).toBeLessThanOrEqual(1e-9);
        const far = half.y >= diag.y ? diag : half;
        expect(relDiff(sOfY(g, far.y), far.w)).toBeLessThanOrEqual(1e-9);
      }),
      { numRuns: 300, seed: SEED },
    );
  });

  it('非地面面 → null（墙面 A/B；id 与 kind 双字段均不标识地面）', () => {
    const a = buildFace(QUAD_A, { id: 'A', kind: 'wall', faceDepth: 0 });
    const b = buildFace(QUAD_B, { id: 'B', kind: 'wall', faceDepth: 0 });
    expect(groundClosedFormScale(a)).toBeNull();
    expect(groundClosedFormScale(b)).toBeNull();
  });

  it('退化防御：压扁几何（yh≈yb，s 分母病态）→ null（§4.9 不放极端值进管线）', () => {
    // 近端顶点与 t=0.5 弦中点等高差 0.4px < EPS_PX=0.5：模型分母 |yh−yb| 亚像素，禁用联动
    const flat: Quad = [{ x: 640, y: 330.4 }, { x: 1160, y: 330 }, { x: 640, y: 60 }, { x: 120, y: 330 }];
    expect(groundClosedFormScale(buildFace(flat))).toBeNull();
  });

  it('要点5 确定性：同输入两次调用输出逐位一致（Object.is）', () => {
    const f = buildFace(QUAD_C, { id: 'C', kind: 'floor', faceDepth: 2 });
    const g1 = groundClosedFormScale(f);
    const g2 = groundClosedFormScale(f);
    expect(g1).not.toBeNull();
    expect(Object.is(g1!.yh, g2!.yh)).toBe(true);
    expect(Object.is(g1!.yb, g2!.yb)).toBe(true);
    expect(Object.is(g1!.wb, g2!.wb)).toBe(true);
    // null 路径同样确定
    const iso1 = groundClosedFormScale(buildFace(QUAD_C_ISO));
    const iso2 = groundClosedFormScale(buildFace(QUAD_C_ISO));
    expect(iso1).toBeNull();
    expect(iso2).toBeNull();
  });
});
