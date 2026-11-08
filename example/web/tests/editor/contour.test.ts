/**
 * contour 单测（alpha 轮廓矢量化纯模块：traceAlphaContours / simplifyPolyline /
 * contoursToSvgPath，工厂 CutContour 矢量刀线的地基）。
 *
 * 全部用手工构造的 Uint8ClampedArray 掩码（RGBA 只填 alpha 字节），不引
 * mock-dom / canvas——被测模块零 DOM，node 环境直接跑。断言绑定模块契约：
 * 像素角点坐标（0..w / 0..h）、外轮廓鞋带面积为正 / 内孔为负、闭合轮廓
 * 首尾点相同，不绑实现内部变量名。各用例注释给出几何算式。
 */
import { describe, expect, it } from 'vitest';
import {
  contoursToSvgPath,
  simplifyPolyline,
  traceAlphaContours,
  type MaskLike,
  type Point,
} from '../../src/editor/contour';

/** 以 alpha 生成函数构造 RGBA 掩码（RGB 恒 0，被测模块只读 alpha 通道）。 */
function maskFromAlpha(w: number, h: number, alpha: (x: number, y: number) => number): MaskLike {
  const data = new Uint8ClampedArray(w * h * 4);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) data[(y * w + x) * 4 + 3] = alpha(x, y);
  }
  return { width: w, height: h, data };
}

/** 鞋带公式有向面积。屏幕坐标系（y 向下）下模块契约为：外轮廓 > 0、内孔 < 0。 */
function shoelaceArea(pts: readonly Point[]): number {
  let sum = 0;
  for (let i = 0; i < pts.length; i++) {
    const a = pts[i]!;
    const b = pts[(i + 1) % pts.length]!;
    sum += a.x * b.y - b.x * a.y;
  }
  return sum / 2;
}

/** 轮廓里是否存在 ≈(x,y) 的角点（x、y 各自偏差 ≤ tol，默认 0.5）。 */
function hasPointNear(pts: readonly Point[], x: number, y: number, tol = 0.5): boolean {
  return pts.some((p) => Math.abs(p.x - x) <= tol && Math.abs(p.y - y) <= tol);
}

/** 全部轮廓点在 x / y 方向的包围盒 [minX, maxX, minY, maxY]。 */
function bbox(contours: readonly (readonly Point[])[]): [number, number, number, number] {
  let minX = Infinity;
  let maxX = -Infinity;
  let minY = Infinity;
  let maxY = -Infinity;
  for (const c of contours) {
    for (const p of c) {
      minX = Math.min(minX, p.x);
      maxX = Math.max(maxX, p.x);
      minY = Math.min(minY, p.y);
      maxY = Math.max(maxY, p.y);
    }
  }
  return [minX, maxX, minY, maxY];
}

describe('traceAlphaContours：实心方块', () => {
  it('10×10 全前景 → 恰 1 条轮廓，含四角 (0,0)/(10,0)/(10,10)/(0,10)，无孔', () => {
    const contours = traceAlphaContours(maskFromAlpha(10, 10, () => 255));
    expect(contours).toHaveLength(1);
    const c = contours[0]!;
    // 裂缝边界贴着像素外沿：角点全落在像素角点网格上
    expect(hasPointNear(c, 0, 0)).toBe(true);
    expect(hasPointNear(c, 10, 0)).toBe(true);
    expect(hasPointNear(c, 10, 10)).toBe(true);
    expect(hasPointNear(c, 0, 10)).toBe(true);
    // 无孔 ⇒ 唯一轮廓是外轮廓 ⇒ 面积 = 10×10 = 100，符号为正（外轮廓契约）
    expect(shoelaceArea(c)).toBeCloseTo(100, 5);
    expect(shoelaceArea(c)).toBeGreaterThan(0);
    expect(bbox(contours)).toEqual([0, 10, 0, 10]);
  });
});

describe('traceAlphaContours：带孔方块', () => {
  it('20×20 外框、中心 6×6 挖空 → 2 条轮廓且绕向相反（外正 / 孔负）', () => {
    // 孔像素 x,y ∈ 7..12（6×6），裂缝围出 7..13 的孔轮廓
    const mask = maskFromAlpha(20, 20, (x, y) =>
      x >= 7 && x <= 12 && y >= 7 && y <= 12 ? 0 : 255,
    );
    const contours = traceAlphaContours(mask);
    expect(contours).toHaveLength(2);
    const areas = contours.map(shoelaceArea);
    // 面积符号一正一负（外轮廓与孔绕向恒反相，这是 filled/hole 判定契约）
    expect(Math.sign(areas[0]!) * Math.sign(areas[1]!)).toBe(-1);
    // 外轮廓（|面积|大者 = 20×20 = 400）为正，孔（6×6 = 36）为负
    const outer = Math.abs(areas[0]!) > Math.abs(areas[1]!) ? areas[0]! : areas[1]!;
    const hole = outer === areas[0] ? areas[1]! : areas[0]!;
    expect(outer).toBeCloseTo(400, 5);
    expect(outer).toBeGreaterThan(0);
    expect(hole).toBeCloseTo(-36, 5);
    expect(hole).toBeLessThan(0);
  });
});

describe('traceAlphaContours：分离前景', () => {
  it('两块互不接触的前景 → 恰 2 条互不相连的轮廓', () => {
    // 块 A：x 2..7、y 2..7；块 B：x 20..25、y 2..7（间隔 12px 空白）
    const mask = maskFromAlpha(32, 12, (x, y) => {
      const inA = x >= 2 && x <= 7 && y >= 2 && y <= 7;
      const inB = x >= 20 && x <= 25 && y >= 2 && y <= 7;
      return inA || inB ? 255 : 0;
    });
    const contours = traceAlphaContours(mask);
    expect(contours).toHaveLength(2);
    // 每块都是 6×6 方块 ⇒ |面积| 各 36，符号均为正（都是外轮廓）
    for (const c of contours) expect(Math.abs(shoelaceArea(c))).toBeCloseTo(36, 5);
    expect(shoelaceArea(contours[0]!)).toBeGreaterThan(0);
    expect(shoelaceArea(contours[1]!)).toBeGreaterThan(0);
    // 两条轮廓不共享任何顶点（互不相连，没有裂缝拼接）
    const pts0 = new Set(contours[0]!.map((p) => `${p.x},${p.y}`));
    for (const p of contours[1]!) expect(pts0.has(`${p.x},${p.y}`)).toBe(false);
  });
});

describe('traceAlphaContours + simplifyPolyline：阶梯斜边', () => {
  it('5 级台阶：简化前点数 ≥ 台阶数；epsilon=2 后显著减少且仍 ≥4', () => {
    // 高 18、台阶步长 3：边界 x(y) = 3·⌊y/3⌋ ∈ {0,3,6,9,12,15}，
    // y=3/6/9/12/15 处各下坠一级 → 恰 5 级台阶的直角三角形
    const mask = maskFromAlpha(18, 18, (x, y) => (x >= 3 * Math.floor(y / 3) ? 255 : 0));
    const contours = traceAlphaContours(mask); // 默认不简化：原始裂缝折线
    expect(contours).toHaveLength(1);
    const raw = contours[0]!;
    expect(raw.length).toBeGreaterThanOrEqual(5); // ≥ 台阶数
    const simplified = simplifyPolyline(raw, 2);
    expect(simplified.length).toBeGreaterThanOrEqual(4); // 至少保留整体外形
    expect(simplified.length).toBeLessThan(raw.length / 2); // 显著减少（< 一半）
  });
});

describe('traceAlphaContours：圆盘', () => {
  it('半径 30 圆盘 → 1 条轮廓，包围盒 ≈ 直径 ±1px，点数 > 20', () => {
    // 64×64、圆心 (32,32)、r=30：x 范围 2..62，裂缝包围盒 2..63 → 边长 61 ≈ 60±1
    const mask = maskFromAlpha(64, 64, (x, y) => {
      const dx = x - 32;
      const dy = y - 32;
      return dx * dx + dy * dy <= 30 * 30 ? 255 : 0;
    });
    const contours = traceAlphaContours(mask);
    expect(contours).toHaveLength(1);
    const [minX, maxX, minY, maxY] = bbox(contours);
    expect(Math.abs(maxX - minX - 60)).toBeLessThanOrEqual(1);
    expect(Math.abs(maxY - minY - 60)).toBeLessThanOrEqual(1);
    expect(contours[0]!.length).toBeGreaterThan(20);
  });
});

describe('traceAlphaContours：退化掩码', () => {
  it('全 0 → 无轮廓', () => {
    expect(traceAlphaContours(maskFromAlpha(8, 8, () => 0))).toEqual([]);
  });

  it('全 255 → 恰 1 条矩形外轮廓', () => {
    const contours = traceAlphaContours(maskFromAlpha(8, 8, () => 255));
    expect(contours).toHaveLength(1);
    const c = contours[0]!;
    expect(hasPointNear(c, 0, 0)).toBe(true);
    expect(hasPointNear(c, 8, 0)).toBe(true);
    expect(hasPointNear(c, 8, 8)).toBe(true);
    expect(hasPointNear(c, 0, 8)).toBe(true);
    expect(shoelaceArea(c)).toBeCloseTo(64, 5);
  });
});

describe('contoursToSvgPath', () => {
  const square: Point[] = [
    { x: 0, y: 0 },
    { x: 10, y: 0 },
    { x: 10, y: 10 },
    { x: 0, y: 10 },
    { x: 0, y: 0 }, // 显式闭合标记点：输出中由 Z 顶替，不再重复
  ];

  it('单条轮廓：M 开头、Z 闭合、首尾重复点不重复输出', () => {
    const path = contoursToSvgPath([square]);
    expect(path.startsWith('M')).toBe(true);
    expect(path.endsWith('Z')).toBe(true);
    expect(path).not.toMatch(/NaN|undefined/);
    expect(path).toBe('M 0,0 L 10,0 L 10,10 L 0,10 Z');
  });

  it('两条轮廓拼接合法：两组 M…Z，单空格分隔', () => {
    const dot: Point[] = [
      { x: 1, y: 1 },
      { x: 2, y: 1 },
      { x: 2, y: 2 },
      { x: 1, y: 2 },
    ];
    const path = contoursToSvgPath([square, dot]);
    expect((path.match(/M /g) ?? []).length).toBe(2);
    expect((path.match(/Z/g) ?? []).length).toBe(2);
    expect(path).toBe('M 0,0 L 10,0 L 10,10 L 0,10 Z M 1,1 L 2,1 L 2,2 L 1,2 Z');
  });

  it('precision 生效：默认 2 位小数 + 去尾零；precision=0 取整', () => {
    const pts: Point[] = [
      { x: 1.234, y: 5.678 },
      { x: 10, y: 0.5 },
    ];
    expect(contoursToSvgPath([pts])).toBe('M 1.23,5.68 L 10,0.5 Z'); // 0.50 → 0.5（去尾零）
    expect(contoursToSvgPath([pts], { precision: 0 })).toBe('M 1,6 L 10,1 Z');
  });

  it('相邻点去重：按 precision 取整后坐标相同的相邻点只输出一次', () => {
    const pts: Point[] = [
      { x: 0, y: 0 },
      { x: 5, y: 0 },
      { x: 5.001, y: 0.002 }, // 2 位精度下与 (5,0) 重合
      { x: 5, y: 5 },
    ];
    expect(contoursToSvgPath([pts])).toBe('M 0,0 L 5,0 L 5,5 Z');
  });

  it('空序列 / 空轮廓 → 空串', () => {
    expect(contoursToSvgPath([])).toBe('');
    expect(contoursToSvgPath([[]])).toBe('');
  });
});

describe('simplifyPolyline：共线吸收', () => {
  it('epsilon=0 吸收轴对齐共线点', () => {
    expect(
      simplifyPolyline(
        [
          { x: 0, y: 0 },
          { x: 1, y: 0 },
          { x: 2, y: 0 },
          { x: 3, y: 0 },
        ],
        0,
      ),
    ).toEqual([
      { x: 0, y: 0 },
      { x: 3, y: 0 },
    ]);
  });

  it('epsilon=0 吸收斜向共线点（整数叉积恰为 0，不受浮点噪声影响）', () => {
    expect(
      simplifyPolyline(
        [
          { x: 0, y: 0 },
          { x: 1, y: 1 },
          { x: 2, y: 2 },
          { x: 3, y: 3 },
        ],
        0,
      ),
    ).toEqual([
      { x: 0, y: 0 },
      { x: 3, y: 3 },
    ]);
  });

  it('闭合输入保持首尾点相同，且中间共线点被吸收', () => {
    expect(
      simplifyPolyline(
        [
          { x: 0, y: 0 },
          { x: 2, y: 0 },
          { x: 4, y: 0 },
          { x: 4, y: 4 },
          { x: 0, y: 0 },
        ],
        0,
      ),
    ).toEqual([
      { x: 0, y: 0 },
      { x: 4, y: 0 },
      { x: 4, y: 4 },
      { x: 0, y: 0 },
    ]);
  });
});
