/** A1 单应核心测试（docs/07 §4.1/§4.9 测试要点 1-6；fast-check 固定 seed 保证可复现） */
import { describe, expect, it } from 'vitest';
import fc from 'fast-check';
import type { Mat3, Quad, Vec2 } from '../../../src/editor/constraints/types';
import { FaceGeometryError } from '../../../src/editor/constraints/types';
import { applyH, computeHomography, solveAffine } from '../../../src/editor/constraints/geometry/homography';
import { SEVEN_POINTS } from '../fixtures/scene7';

/* ---------------- 确定性随机生成器（§2.6：fuzz 用固定 seed，可复现回归） ---------------- */

/** 可逆仿射基：a,d∈[0.8,1.2]、b,c∈[−0.4,0.4] ⇒ |det| ≥ 0.8·0.8−0.4·0.4 = 0.48 > 0 */
interface Affine {
  a: number; b: number; c: number; d: number; // 2×2 线性部分
  tx: number; ty: number;                     // 平移
  k: number;                                  // 整体尺度（模拟像素量级）
}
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

const UNIT_SQUARE: readonly { x: number; y: number }[] = [
  { x: 0, y: 0 }, { x: 1, y: 0 }, { x: 1, y: 1 }, { x: 0, y: 1 },
];

/** 单位方四角各加 ≤0.12 的抖动后再仿射。
 *  保持凸性的理由：单位方任一角到"相邻两角连线"的距离为 √2/2≈0.707，
 *  而抖动最大位移 0.12·√2≈0.17 ≪ 0.707，且仿射保持凸性 ⇒ 结果必为严格凸四边形。 */
const arbJitter = fc.array(
  fc.record({
    dx: fc.double({ min: -0.12, max: 0.12, noNaN: true }),
    dy: fc.double({ min: -0.12, max: 0.12, noNaN: true }),
  }),
  { minLength: 4, maxLength: 4 },
);

const makeQuad = (m: Affine, jitter?: readonly { dx: number; dy: number }[]): Quad => {
  const p = (i: number): Vec2 => {
    const base = UNIT_SQUARE[i]!;
    return applyAffine(m, base.x + (jitter?.[i]?.dx ?? 0), base.y + (jitter?.[i]?.dy ?? 0));
  };
  return [p(0), p(1), p(2), p(3)];
};

/** 随机凸四边形（抖动单位方的仿射像）：一般（射影）四边形对 */
const arbConvexQuad: fc.Arbitrary<Quad> = fc.record({ m: arbAffine, j: arbJitter }).map(
  ({ m, j }) => makeQuad(m, j),
);

/** 随机平行四边形（单位方的仿射像，无抖动）：仿射特例判定用（§4.1 等距特化路径）。
 *  src 与 dst 均为平行四边形时，其间的真实映射恰为仿射（H[6]=H[7]=0）。 */
const arbParallelogram: fc.Arbitrary<Quad> = arbAffine.map((m) => makeQuad(m));

/** 四角的重心凸组合（权重和为 1）必落在凸四边形内，用作 round-trip 内点 */
const bary = (q: Quad, w: readonly [number, number, number, number]): Vec2 => ({
  x: q[0]!.x * w[0] + q[1]!.x * w[1] + q[2]!.x * w[2] + q[3]!.x * w[3],
  y: q[0]!.y * w[0] + q[1]!.y * w[1] + q[2]!.y * w[2] + q[3]!.y * w[3],
});

/** scene7 §3.2 归属表的三面 quad（真实屏幕量级坐标，y 向下，呈顺时针） */
const FACE_A: Quad = [
  SEVEN_POINTS.pOuterLeftBottom, SEVEN_POINTS.pInnerBottom,
  SEVEN_POINTS.pInnerTop, SEVEN_POINTS.pOuterLeftTop,
];
const FACE_C: Quad = [
  SEVEN_POINTS.pNearCenter, SEVEN_POINTS.pOuterRightBottom,
  SEVEN_POINTS.pInnerBottom, SEVEN_POINTS.pOuterLeftBottom,
];
const UNIT_QUAD: Quad = [{ x: 0, y: 0 }, { x: 1, y: 0 }, { x: 1, y: 1 }, { x: 0, y: 1 }];

const SEED = 20261103; // 固定 seed：同输入同输出、失败可复现（§2.6）

/* ---------------- 测试要点落成 ---------------- */

describe('computeHomography（§4.1 DLT 真单应）', () => {
  it('要点1 round-trip：1000 组随机凸四边形对，‖H⁻¹(H(p)) − p‖ < 1e-9（4 角 + 内点）', () => {
    fc.assert(
      fc.property(arbConvexQuad, arbConvexQuad, (src, dst) => {
        const H = computeHomography(src, dst);
        const Hinv = computeHomography(dst, src);
        const inner: readonly Vec2[] = [
          bary(src, [0.25, 0.25, 0.25, 0.25]),
          bary(src, [0.6, 0.1, 0.2, 0.1]),
          bary(src, [0.05, 0.5, 0.05, 0.4]),
        ];
        for (const p of [...src, ...inner]) {
          const fwd = applyH(H, p.x, p.y);
          expect(Number.isFinite(fwd.x)).toBe(true);
          expect(Number.isFinite(fwd.y)).toBe(true);
          const back = applyH(Hinv, fwd.x, fwd.y);
          const err = Math.hypot(back.x - p.x, back.y - p.y);
          expect(err).toBeLessThan(1e-9);
        }
      }),
      { numRuns: 1000, seed: SEED },
    );
  });

  it('要点1 补充：scene7 真实量级（1280×720）三面 quad 的 round-trip 与角点重投影', () => {
    const H = computeHomography(UNIT_QUAD, FACE_C);
    const Hinv = computeHomography(FACE_C, UNIT_QUAD);
    for (let i = 0; i < 4; i++) {
      const c = FACE_C[i]!;
      const uv = applyH(Hinv, c.x, c.y); // 屏幕角 → UV：应恰为单位方四角
      expect(uv.x).toBeCloseTo(UNIT_QUAD[i]!.x, 9);
      expect(uv.y).toBeCloseTo(UNIT_QUAD[i]!.y, 9);
      const back = applyH(H, uv.x, uv.y); // 再投回屏幕：round-trip
      expect(Math.hypot(back.x - c.x, back.y - c.y)).toBeLessThan(1e-9);
    }
  });

  it('要点2 恒等：computeHomography(q, q) ≈ I（逐元素 |Δ| < 1e-9，H[8] 恒为 1）', () => {
    fc.assert(
      fc.property(arbConvexQuad, (q) => {
        const H = computeHomography(q, q);
        expect(H[8]).toBe(1); // H[8]=1 契约（§3.1）应为精确值（实现里最后除以自身）
        const I: Mat3 = [1, 0, 0, 0, 1, 0, 0, 0, 1];
        for (let i = 0; i < 9; i++) {
          expect(Math.abs(H[i]! - I[i]!)).toBeLessThan(1e-9);
        }
      }),
      { numRuns: 1000, seed: SEED },
    );
  });

  it('要点3 仿射特例：平行四边形对解出 |H[6]|,|H[7]| < 1e-7，且 solveAffine 与 computeHomography 逐元素一致（1e-9）', () => {
    fc.assert(
      fc.property(arbParallelogram, arbParallelogram, (src, dst) => {
        const H = computeHomography(src, dst);
        expect(Math.abs(H[6]!)).toBeLessThan(1e-7);
        expect(Math.abs(H[7]!)).toBeLessThan(1e-7);
        const A = solveAffine(src, dst);
        for (let i = 0; i < 9; i++) {
          expect(Math.abs(H[i]! - A[i]!)).toBeLessThan(1e-9);
        }
      }),
      { numRuns: 1000, seed: SEED },
    );
  });

  it('要点6 确定性：同输入两次调用输出逐位一致（Object.is，区分 ±0）', () => {
    fc.assert(
      fc.property(arbConvexQuad, arbConvexQuad, (src, dst) => {
        const H1 = computeHomography(src, dst);
        const H2 = computeHomography(src, dst);
        for (let i = 0; i < 9; i++) expect(Object.is(H1[i], H2[i])).toBe(true);
      }),
      { numRuns: 200, seed: SEED },
    );
    // 真实场景几何（Face A，1280×720 量级）逐位一致
    const H1 = computeHomography(UNIT_QUAD, FACE_A);
    const H2 = computeHomography(UNIT_QUAD, FACE_A);
    for (let i = 0; i < 9; i++) expect(Object.is(H1[i], H2[i])).toBe(true);
  });
});

describe('computeHomography 防御性退化检查（§4.1/§4.9：构造性校验归调用方，求解层兜底不放垃圾进管线）', () => {
  // 注：三点"近"共线（扰动 1e-12）数学上仍存在唯一 H（无非精确共线），
  // 拦截它是 orient.assertValidQuad 判据②的职责（见 orient.test.ts 要点5）；
  // 这里只验证"精确退化"输入在求解层被显式拒绝而非产出 NaN/Inf。
  it('src 精确三点共线 → 8×8 方程组奇异，抛 FaceGeometryError', () => {
    const collinear: Quad = [
      { x: 0, y: 0 }, { x: 1, y: 0 }, { x: 2, y: 0 }, { x: 0, y: 1 },
    ];
    expect(() => computeHomography(collinear, collinear)).toThrowError(FaceGeometryError);
    expect(() => computeHomography(collinear, UNIT_QUAD)).toThrowError(FaceGeometryError);
  });

  it('四点重合 → Hartley 归一化退化（平均距离 0），抛 FaceGeometryError', () => {
    const same: Quad = [{ x: 3, y: 4 }, { x: 3, y: 4 }, { x: 3, y: 4 }, { x: 3, y: 4 }];
    expect(() => computeHomography(same, UNIT_QUAD)).toThrowError(FaceGeometryError);
  });
});

describe('solveAffine（§4.1 等距特化 6 参数）', () => {
  it('要点3 合法仿射：返回 H[6]=H[7]=0、H[8]=1，四角全部映射命中', () => {
    fc.assert(
      fc.property(arbParallelogram, arbParallelogram, (src, dst) => {
        const H = solveAffine(src, dst);
        expect(H[6]).toBe(0);
        expect(H[7]).toBe(0);
        expect(H[8]).toBe(1);
        for (let i = 0; i < 4; i++) {
          const m = applyH(H, src[i]!.x, src[i]!.y);
          expect(Math.hypot(m.x - dst[i]!.x, m.y - dst[i]!.y)).toBeLessThan(1e-9);
        }
      }),
      { numRuns: 1000, seed: SEED },
    );
  });

  it('要点4 第 4 点非仿射一致（构造非仿射 dst 第 4 点，残差 10px）→ 抛 Error 且消息含判据', () => {
    const src: Quad = UNIT_QUAD;
    // 前 3 点决定仿射 (10,20)→(110,20)→(110,120)，平行四边形第 4 点应为 (20,120)；
    // 挪到 (20,130) ⇒ 残差 10 ≫ 1e-6
    const dst: Quad = [
      { x: 10, y: 20 }, { x: 110, y: 20 }, { x: 110, y: 120 }, { x: 20, y: 130 },
    ];
    expect(() => solveAffine(src, dst)).toThrowError(/一致性残差/);
  });

  it('要点4 边界：残差恰在 1e-6 邻域内（略小通过 / 明显超差抛错）', () => {
    const src: Quad = UNIT_QUAD;
    const base: Quad = [{ x: 0, y: 0 }, { x: 10, y: 0 }, { x: 10, y: 10 }, { x: 0, y: 10 }];
    // 第 4 点偏移 5e-7 < 1e-6：应通过
    const okDst: Quad = [base[0]!, base[1]!, base[2]!, { x: 0, y: 10 + 5e-7 }];
    expect(() => solveAffine(src, okDst)).not.toThrow();
    // 第 4 点偏移 1e-4 > 1e-6：应抛
    const badDst: Quad = [base[0]!, base[1]!, base[2]!, { x: 0, y: 10 + 1e-4 }];
    expect(() => solveAffine(src, badDst)).toThrowError(/一致性残差/);
  });

  it('src 前三点共线 → 3×3 方程奇异，抛 FaceGeometryError（求解层兜底）', () => {
    const collinearSrc: Quad = [
      { x: 0, y: 0 }, { x: 1, y: 1 }, { x: 2, y: 2 }, { x: 0, y: 1 },
    ];
    const okDst: Quad = [{ x: 0, y: 0 }, { x: 10, y: 0 }, { x: 10, y: 10 }, { x: 0, y: 10 }];
    expect(() => solveAffine(collinearSrc, okDst)).toThrowError(FaceGeometryError);
  });

  it('要点6 确定性：同输入两次调用逐位一致', () => {
    fc.assert(
      fc.property(arbParallelogram, arbParallelogram, (src, dst) => {
        const A1 = solveAffine(src, dst);
        const A2 = solveAffine(src, dst);
        for (let i = 0; i < 9; i++) expect(Object.is(A1[i], A2[i])).toBe(true);
      }),
      { numRuns: 200, seed: SEED },
    );
  });
});
