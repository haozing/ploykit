/** A1 精确方向判定与面四边形构造性校验测试（docs/07 §4.1/§4.9 测试要点 5/7 + 确定性） */
import { describe, expect, it } from 'vitest';
import fc from 'fast-check';
import type { Quad, Vec2 } from '../../../src/editor/constraints/types';
import { FaceGeometryError } from '../../../src/editor/constraints/types';
import { assertValidQuad, orient2d } from '../../../src/editor/constraints/geometry/orient';
import { SEVEN_POINTS } from '../fixtures/scene7';

const v = (x: number, y: number): Vec2 => ({ x, y });

const SEED = 20261103; // 与 homography.test 相同固定 seed 策略（§2.6 可复现）

/* ---------------- orient2d（§4.9 robust 谓词封装） ---------------- */

describe('orient2d', () => {
  it('要点7 精确共线：整数坐标三点（叉积在 double 中亦精确）→ 恰为 0', () => {
    // 用 === 0 断言而非 toBe(0)：robust 谓词的 0 可能带符号（−0/+0），
    // Object.is 会把 −0 与 +0 视为不同；判据语义只关心"恰好为零"
    expect(orient2d(v(0, 0), v(3, 7), v(9, 21)) === 0).toBe(true);       // 3×21 − 7×9 = 0
    expect(orient2d(v(-5, -2), v(10, 4), v(-15, -6)) === 0).toBe(true);  // 斜率同为 2/5
    // 大整数（乘积 ~1.9e13 < 2^53，仍精确）：(1.9e13) − (1.9e13) 型对消
    expect(orient2d(v(0, 0), v(1234567, 7654321), v(2469134, 15308642)) === 0).toBe(true);
  });

  it('要点7 符号约定：CCW 左转 > 0、CW 右转 < 0（屏幕系 y 向下为目视顺时针，符号只看代数）', () => {
    expect(orient2d(v(0, 0), v(1, 0), v(0, 1))).toBeGreaterThan(0);
    expect(orient2d(v(0, 0), v(0, 1), v(1, 0))).toBeLessThan(0);
  });

  it('要点7 非退化输入与朴素叉积符号一致（整数坐标 fuzz 1000 组：naive 在整数下亦精确）', () => {
    fc.assert(
      fc.property(
        fc.integer({ min: -1000, max: 1000 }),
        fc.integer({ min: -1000, max: 1000 }),
        fc.integer({ min: -1000, max: 1000 }),
        fc.integer({ min: -1000, max: 1000 }),
        fc.integer({ min: -1000, max: 1000 }),
        fc.integer({ min: -1000, max: 1000 }),
        (ax, ay, bx, by, cx, cy) => {
          const naive = (bx - ax) * (cy - ay) - (by - ay) * (cx - ax);
          fc.pre(Math.abs(naive) >= 1); // 排除精确共线（|naive| 为整数，≥1 即非退化）
          expect(Math.sign(orient2d(v(ax, ay), v(bx, by), v(cx, cy)))).toBe(Math.sign(naive));
        },
      ),
      { numRuns: 1000, seed: SEED },
    );
  });

  it('要点7 补充：naive 叉积会翻符号的近共线场景，robust 仍给出正确符号（精确 0）', () => {
    // 三点均在直线 y=x 上（坐标为 double 中的精确值）⇒ 真值恰为 0；
    // naive: 0.1×0.3 − 0.1×0.3 此例恰好不翻符号，但 robust 在任意近共线输入下
    // 符号均有保证（§4.9：方向判号不用 EPS）。0 可能带 ±0 符号，用 === 0 断言。
    expect(orient2d(v(0, 0), v(0.1, 0.1), v(0.3, 0.3)) === 0).toBe(true);
    // 旋向相反的构型
    expect(orient2d(v(0.3, 0.3), v(0.1, 0.1), v(0, 0)) === 0).toBe(true);
  });

  it('要点6 确定性：同输入两次调用逐位一致（Object.is）', () => {
    const a = v(0.123456789, -98.765);
    const b = v(1.0000000001, 3.3333333);
    const c = v(-7.7e-8, 0.5);
    for (let i = 0; i < 100; i++) {
      expect(Object.is(orient2d(a, b, c), orient2d(a, b, c))).toBe(true);
    }
  });
});

/* ---------------- assertValidQuad（§4.1 判据①②/测试要点 5） ---------------- */

describe('assertValidQuad', () => {
  /** 与 homography.test 同式的凸四边形生成器（单位方抖动 ≤0.12 + 可逆仿射 ⇒ 严格凸） */
  const arbConvexQuad: fc.Arbitrary<Quad> = fc
    .record({
      m: fc.record({
        a: fc.double({ min: 0.8, max: 1.2, noNaN: true }),
        b: fc.double({ min: -0.4, max: 0.4, noNaN: true }),
        c: fc.double({ min: -0.4, max: 0.4, noNaN: true }),
        d: fc.double({ min: 0.8, max: 1.2, noNaN: true }),
        tx: fc.double({ min: -80, max: 80, noNaN: true }),
        ty: fc.double({ min: -80, max: 80, noNaN: true }),
        k: fc.double({ min: 5, max: 120, noNaN: true }),
      }),
      j: fc.array(
        fc.record({
          dx: fc.double({ min: -0.12, max: 0.12, noNaN: true }),
          dy: fc.double({ min: -0.12, max: 0.12, noNaN: true }),
        }),
        { minLength: 4, maxLength: 4 },
      ),
    })
    .map(({ m, j }) => {
      const base = [{ x: 0, y: 0 }, { x: 1, y: 0 }, { x: 1, y: 1 }, { x: 0, y: 1 }];
      const p = (i: number): Vec2 => {
        const b = base[i]!;
        return {
          x: m.k * (m.a * (b.x + j[i]!.dx) + m.b * (b.y + j[i]!.dy)) + m.tx,
          y: m.k * (m.c * (b.x + j[i]!.dx) + m.d * (b.y + j[i]!.dy)) + m.ty,
        };
      };
      return [p(0), p(1), p(2), p(3)];
    });

  it('要点5 凸四边形通过（固定样例 + fuzz 200 组随机凸四边形）', () => {
    expect(() => assertValidQuad([v(0, 0), v(1, 0), v(1, 1), v(0, 1)])).not.toThrow();
    expect(() => assertValidQuad([v(0, 0), v(0, 1), v(1, 1), v(1, 0)])).not.toThrow(); // 旋向不限
    // scene7 §3.2 三面：A、B 墙与 C 菱形（真实 7 点几何）
    expect(() =>
      assertValidQuad([
        SEVEN_POINTS.pOuterLeftBottom, SEVEN_POINTS.pInnerBottom,
        SEVEN_POINTS.pInnerTop, SEVEN_POINTS.pOuterLeftTop,
      ]),
    ).not.toThrow();
    expect(() =>
      assertValidQuad([
        SEVEN_POINTS.pInnerBottom, SEVEN_POINTS.pOuterRightBottom,
        SEVEN_POINTS.pOuterRightTop, SEVEN_POINTS.pInnerTop,
      ]),
    ).not.toThrow();
    expect(() =>
      assertValidQuad([
        SEVEN_POINTS.pNearCenter, SEVEN_POINTS.pOuterRightBottom,
        SEVEN_POINTS.pInnerBottom, SEVEN_POINTS.pOuterLeftBottom,
      ]),
    ).not.toThrow();
    fc.assert(
      fc.property(arbConvexQuad, (q) => {
        expect(() => assertValidQuad(q)).not.toThrow();
      }),
      { numRuns: 200, seed: SEED },
    );
  });

  it('要点5 凹四边形 → 抛 FaceGeometryError，消息含判据名"凸性"', () => {
    // (0.5,0.5) 被 (0,0)-(2,0)-(0,2) 三角形"吃进"形成凹角
    const concave: Quad = [v(0, 0), v(2, 0), v(0.5, 0.5), v(0, 2)];
    expect(() => assertValidQuad(concave)).toThrowError(FaceGeometryError);
    expect(() => assertValidQuad(concave)).toThrowError(/凸性/);
  });

  it('要点5 三点精确共线（orient2d=0）→ 抛 FaceGeometryError（凸性判据先命中）', () => {
    const flat: Quad = [v(0, 0), v(1, 0), v(2, 0), v(0, 1)];
    expect(() => assertValidQuad(flat)).toThrowError(FaceGeometryError);
    expect(() => assertValidQuad(flat)).toThrowError(/凸性/);
  });

  it('要点5 三点近共线（扰动 1e-12 量级）→ 抛 FaceGeometryError，消息含判据名"共线"', () => {
    // 凸性判据通过（四组叉积全同号），但 (0,0),(1,0),(2,1e-12) 的 |orient2d|=1e-12
    // < 1e-9×对角线²（对角线 ≈ (2+√2)/2 ≈ 1.707 ⇒ 阈值 ≈ 2.9e-9）
    const nearCollinear: Quad = [v(0, 0), v(1, 0), v(2, 1e-12), v(0, 1)];
    expect(() => assertValidQuad(nearCollinear)).toThrowError(FaceGeometryError);
    expect(() => assertValidQuad(nearCollinear)).toThrowError(/共线/);
  });

  it('要点5 补充：退化极端输入（四点全共线 / 四点重合）均被拦截', () => {
    expect(() => assertValidQuad([v(0, 0), v(1, 1), v(2, 2), v(3, 3)])).toThrowError(FaceGeometryError);
    expect(() => assertValidQuad([v(5, 5), v(5, 5), v(5, 5), v(5, 5)])).toThrowError(FaceGeometryError);
  });

  it('要点6 确定性：同输入两次调用行为逐位一致（合法通过、违例抛同消息错误）', () => {
    const good: Quad = [v(0, 0), v(1, 0), v(1, 1), v(0, 1)];
    expect(() => assertValidQuad(good)).not.toThrow();
    expect(() => assertValidQuad(good)).not.toThrow();
    const bad: Quad = [v(0, 0), v(2, 0), v(0.5, 0.5), v(0, 2)];
    const errs: FaceGeometryError[] = [];
    for (let i = 0; i < 2; i++) {
      try {
        assertValidQuad(bad);
      } catch (e) {
        errs.push(e as FaceGeometryError);
      }
    }
    expect(errs).toHaveLength(2);
    expect(Object.is(errs[0]!.message, errs[1]!.message)).toBe(true);
  });

  it('错误类型：FaceGeometryError 且 name 正确（§3.1 契约）', () => {
    const concave: Quad = [v(0, 0), v(2, 0), v(0.5, 0.5), v(0, 2)];
    try {
      assertValidQuad(concave);
      expect.unreachable('应抛 FaceGeometryError');
    } catch (e) {
      expect(e).toBeInstanceOf(FaceGeometryError);
      expect((e as Error).name).toBe('FaceGeometryError');
    }
  });
});
