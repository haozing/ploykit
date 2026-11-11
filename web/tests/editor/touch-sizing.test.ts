/**
 * 触屏最小可拖尺寸纯函数单测（2026-11-13：手指下限随 view.scale 反解）。
 * 断言绑定语义而非实现：手指屏宽恒定 44 CSS px、页面缩放后屏幕尺寸守恒、
 * 深放大不退回数学点、退化面回落绝对下限。
 */
import { describe, expect, it } from 'vitest';
import {
  ABSOLUTE_MIN_DESIGN_PX,
  ABSOLUTE_MIN_SIZE_UV,
  FINGER_MIN_CSS_PX,
  faceDesignWidth,
  minDecalSizeUv,
  minItemDesignPx,
} from '../../src/editor/touch-sizing';

describe('minItemDesignPx（设计域下限随视图反解）', () => {
  it('screen 尺寸守恒：minDesignPx × viewScale ≥ 手指屏宽', () => {
    for (const scale of [0.1, 0.29, 0.5, 1, 2, 3.9]) {
      const px = minItemDesignPx(scale);
      expect(px * scale).toBeGreaterThanOrEqual(FINGER_MIN_CSS_PX - 1e-9);
    }
  });

  it('缩小视图（scale 变小）时下限变大；放大视图时下限变小', () => {
    expect(minItemDesignPx(0.2)).toBeGreaterThan(minItemDesignPx(1));
    expect(minItemDesignPx(1)).toBeGreaterThan(minItemDesignPx(3));
  });

  it('深放大时不低于设计域绝对下限（不退回数学点）', () => {
    // scale=20 → 44/20 = 2.2 < 8 ⇒ 钳到绝对下限
    expect(minItemDesignPx(20)).toBe(ABSOLUTE_MIN_DESIGN_PX);
    expect(minItemDesignPx(4)).toBe(ABSOLUTE_MIN_DESIGN_PX > FINGER_MIN_CSS_PX / 4
      ? ABSOLUTE_MIN_DESIGN_PX
      : FINGER_MIN_CSS_PX / 4);
  });

  it('非法 scale 回落绝对下限（防御）', () => {
    for (const bad of [0, -1, Number.NaN, Number.POSITIVE_INFINITY]) {
      expect(minItemDesignPx(bad)).toBe(ABSOLUTE_MIN_DESIGN_PX);
    }
  });
});

describe('faceDesignWidth（quad 上下边均值）', () => {
  it('矩形面：宽 = 边长', () => {
    const quad = [
      { x: 0, y: 0 },
      { x: 200, y: 0 },
      { x: 200, y: 100 },
      { x: 0, y: 100 },
    ];
    expect(faceDesignWidth(quad)).toBeCloseTo(200);
  });

  it('透视梯形：取上下边均值', () => {
    const quad = [
      { x: 0, y: 0 },
      { x: 300, y: 0 }, // 上边 300
      { x: 200, y: 100 },
      { x: 100, y: 100 }, // 下边 100
    ];
    expect(faceDesignWidth(quad)).toBeCloseTo(200);
  });

  it('退化面/异常输入返回 0（调用方回落绝对下限）', () => {
    expect(faceDesignWidth([])).toBe(0);
    expect(faceDesignWidth([{ x: 0, y: 0 }])).toBe(0);
    const zero = [
      { x: 0, y: 0 },
      { x: 0, y: 0 },
      { x: 0, y: 0 },
      { x: 0, y: 0 },
    ];
    expect(faceDesignWidth(zero)).toBe(0);
  });
});

describe('minDecalSizeUv（UV 域下限）', () => {
  it('屏幕守恒：minUv × 面宽 × viewScale ≥ 手指屏宽', () => {
    const faceW = 900;
    for (const scale of [0.29, 1, 2]) {
      const uv = minDecalSizeUv(faceW, scale);
      expect(uv * faceW * scale).toBeGreaterThanOrEqual(FINGER_MIN_CSS_PX - 1e-9);
    }
  });

  it('面宽未知时回落 UV 绝对下限', () => {
    expect(minDecalSizeUv(0, 1)).toBe(ABSOLUTE_MIN_SIZE_UV);
    expect(minDecalSizeUv(Number.NaN, 1)).toBe(ABSOLUTE_MIN_SIZE_UV);
  });

  it('结果钳在 (0,1]：手指下限超过整面时用 1（交引擎拒绝）', () => {
    // 面只有 10 设计 px 宽、scale=0.5 ⇒ 需 88 设计 px > 面宽 ⇒ 钳到 1
    expect(minDecalSizeUv(10, 0.5)).toBe(1);
  });
});
