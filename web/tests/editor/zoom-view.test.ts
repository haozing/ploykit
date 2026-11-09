/**
 * 滚轮缩放视图纯函数单测（2026-11-09：renderer.ts 的 clampZoom/composeZoomView/
 * zoomAnchorPan + input.ts eventToDesign 在 zoom 视图下的往返）。
 *
 * 断言绑定模块契约而非实现：① clamp 边界与恒等；② compose 数学（基底×zoom+pan）；
 * ③ 锚定不动点性质——zoomAnchorPan 反解的 pan 使鼠标所指设计点缩放后屏幕位置
 * 不动（zoom-to-cursor 的定义）；④ zoom 视图下 eventToDesign 与渲染变换互逆
 * （指针交互随 zoom 精确的数学保证）。全部纯量构造，零 DOM。
 */
import { describe, expect, it } from 'vitest';
import {
  ZOOM_MAX,
  ZOOM_MIN,
  clampZoom,
  composeZoomView,
  computeView,
  zoomAnchorPan,
  type ViewTransform,
} from '../../src/editor/renderer';
import { eventToDesign } from '../../src/editor/input';

/** 构造 MouseEvent 替身（eventToDesign 只读 clientX/clientY——契约字段）。 */
function fakeEvent(clientX: number, clientY: number): MouseEvent {
  return { clientX, clientY } as unknown as MouseEvent;
}

/** 设计坐标 → CSS 像素（渲染变换的正向，测试内独立实现以互证 renderer 语义）。 */
function designToCss(p: { x: number; y: number }, v: ViewTransform): { x: number; y: number } {
  return { x: p.x * v.scale + v.offsetX, y: p.y * v.scale + v.offsetY };
}

describe('clampZoom', () => {
  it('范围内恒等', () => {
    expect(clampZoom(1)).toBe(1);
    expect(clampZoom(2.5)).toBe(2.5);
  });
  it('越界钳到边界', () => {
    expect(clampZoom(0.01)).toBe(ZOOM_MIN);
    expect(clampZoom(100)).toBe(ZOOM_MAX);
  });
});

describe('composeZoomView', () => {
  const base = computeView(1600, 900); // 16:9 容器：scale=1.25、offset=0
  it('zoom=1 pan=0 时等于基底', () => {
    expect(composeZoomView(base, 1, 0, 0)).toEqual(base);
  });
  it('数学：scale=基底×zoom，offset=基底+pan', () => {
    const v = composeZoomView(base, 2, 30, -50);
    expect(v.scale).toBeCloseTo(base.scale * 2);
    expect(v.offsetX).toBe(base.offsetX + 30);
    expect(v.offsetY).toBe(base.offsetY - 50);
  });
});

describe('zoomAnchorPan（zoom-to-cursor 不动点）', () => {
  const base = computeView(1600, 900);
  it('锚定设计点缩放后屏幕位置不动（定义性质）', () => {
    // 已有用户视口：zoom 1.5 + 随意 pan；鼠标悬在画布中部偏右
    const cur = composeZoomView(base, 1.5, 120, -80);
    const pointerCss = { x: 700, y: 300 };
    for (const next of [0.3, 1, 2, 4]) {
      const { panX, panY } = zoomAnchorPan(base, cur, pointerCss, next);
      const nextView = composeZoomView(base, next, panX, panY);
      // 正向映射：锚定设计点在新视图下的 CSS 位置 == 鼠标位置
      const anchorDesign = {
        x: (pointerCss.x - cur.offsetX) / cur.scale,
        y: (pointerCss.y - cur.offsetY) / cur.scale,
      };
      expect(designToCss(anchorDesign, nextView)).toEqual(pointerCss);
    }
  });
  it('连续两次锚定 = 一次锚定到终值（滚轮连续步进的合成性质）', () => {
    const v1 = composeZoomView(base, 1, 0, 0);
    const p = { x: 500, y: 200 };
    const a1 = zoomAnchorPan(base, v1, p, 1.5);
    const v2 = composeZoomView(base, 1.5, a1.panX, a1.panY);
    const a2 = zoomAnchorPan(base, v2, p, 2);
    const direct = zoomAnchorPan(base, v1, p, 2);
    expect(a2.panX).toBeCloseTo(direct.panX, 9);
    expect(a2.panY).toBeCloseTo(direct.panY, 9);
  });
});

describe('eventToDesign × zoom 视图（指针交互精确性）', () => {
  it('渲染正向与输入逆变换互逆（任意 zoom/pan 下往返闭合）', () => {
    const base = computeView(1200, 700); // 非 16:9 容器：letterbox 带偏移
    const rect = { left: 40, top: 25 } as DOMRect;
    const view = composeZoomView(base, 2.75, -130, 95);
    for (const design of [
      { x: 0, y: 0 },
      { x: 640, y: 360 },
      { x: 1280, y: 720 },
      { x: 333.3, y: 640.7 },
    ]) {
      const css = designToCss(design, view);
      const back = eventToDesign(
        fakeEvent(rect.left + css.x, rect.top + css.y),
        rect,
        view,
      );
      expect(back.x).toBeCloseTo(design.x, 9);
      expect(back.y).toBeCloseTo(design.y, 9);
    }
  });
});
