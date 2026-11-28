import { describe, expect, it } from 'vitest';

import { sampleCubicBezier, type CubicBezier } from '../src/algorithms.js';

/** The plan's reference curve: a symmetric arch between two level endpoints. */
const ARCH: CubicBezier = {
  start: { x: 0, y: 0 },
  control1: { x: 30, y: -20 },
  control2: { x: 70, y: -20 },
  end: { x: 100, y: 0 },
};

const SAMPLE: CubicBezier = {
  start: { x: 0, y: 0 },
  control1: { x: 0, y: 100 },
  control2: { x: 100, y: 100 },
  end: { x: 100, y: 0 },
};

describe('geometry: cubic bezier sampling', () => {
  it('24 段采样 25 点，首尾精确等于端点，中点符合解析值', () => {
    const path = sampleCubicBezier(ARCH, 24);
    expect(path.points).toHaveLength(25);
    expect(path.points[0]).toEqual({ x: 0, y: 0 });
    expect(path.points[24]).toEqual({ x: 100, y: 0 });
    // t = 0.5 for the symmetric curve: (50, -15).
    const middle = path.points[12];
    expect(middle?.x).toBeCloseTo(50, 9);
    expect(middle?.y).toBeCloseTo(-15, 9);
  });

  it('1 段与 2 段采样保持端点精确和线性 t 位置', () => {
    const single = sampleCubicBezier(SAMPLE, 1);
    expect(single.points).toHaveLength(2);
    expect(single.points[0]).toEqual(SAMPLE.start);
    expect(single.points[1]).toEqual(SAMPLE.end);

    const halves = sampleCubicBezier(SAMPLE, 2);
    expect(halves.points).toHaveLength(3);
    expect(halves.points[0]).toEqual(SAMPLE.start);
    expect(halves.points[1]?.x).toBeCloseTo(50, 9);
    expect(halves.points[1]?.y).toBeCloseTo(75, 9);
    expect(halves.points[2]).toEqual(SAMPLE.end);
  });

  it('接受负坐标且保持端点精确', () => {
    const shifted: CubicBezier = {
      start: { x: -200, y: -100 },
      control1: { x: -170, y: -120 },
      control2: { x: -130, y: -120 },
      end: { x: -100, y: -100 },
    };
    const path = sampleCubicBezier(shifted, 24);
    expect(path.points).toHaveLength(25);
    expect(path.points[0]).toEqual({ x: -200, y: -100 });
    expect(path.points[24]).toEqual({ x: -100, y: -100 });
    expect(path.points[12]?.x).toBeCloseTo(-150, 9);
    expect(path.points[12]?.y).toBeCloseTo(-115, 9);
  });

  it('零长度曲线返回 segments+1 个相同点且不含 NaN', () => {
    const still: CubicBezier = {
      start: { x: 10, y: 20 },
      control1: { x: 10, y: 20 },
      control2: { x: 10, y: 20 },
      end: { x: 10, y: 20 },
    };
    const path = sampleCubicBezier(still, 24);
    expect(path.points).toHaveLength(25);
    for (const point of path.points) {
      expect(point).toEqual({ x: 10, y: 20 });
    }
  });

  it('拒绝非正整数的 segments', () => {
    for (const segments of [0, -1, 1.5, Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY]) {
      expect(() => sampleCubicBezier(ARCH, segments)).toThrow(/positive integer/u);
    }
  });

  it('拒绝非有限坐标', () => {
    const coordinates: Array<[keyof CubicBezier, 'x' | 'y']> = [
      ['start', 'x'],
      ['control1', 'y'],
      ['control2', 'x'],
      ['end', 'y'],
    ];
    for (const [key, axis] of coordinates) {
      for (const bad of [Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY]) {
        const curve: CubicBezier = {
          start: { x: 0, y: 0 },
          control1: { x: 30, y: -20 },
          control2: { x: 70, y: -20 },
          end: { x: 100, y: 0 },
        };
        curve[key] = { ...curve[key], [axis]: bad };
        expect(() => sampleCubicBezier(curve, 24)).toThrow(/finite/u);
      }
    }
  });

  it('同一输入逐字节确定', () => {
    const first = sampleCubicBezier(SAMPLE, 24);
    const second = sampleCubicBezier(SAMPLE, 24);
    expect(second).toEqual(first);
    expect(JSON.stringify(second)).toBe(JSON.stringify(first));
  });
});
