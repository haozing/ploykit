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
  clampViewPan,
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
  const base = computeView(1600, 900); // 【2026-11-15 fit 钳制 ≤1】容器 1600×900 > 画布 1280×720：scale=1（不再 1.25 上采样）、offset=(160,90)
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

describe('computeView fit 钳制 ≤1（2026-11-15 壳图清晰度升级批）', () => {
  it('大屏容器不放大：4K 宽度 scale 钳 1、画布居中四周留白（壳图源 1152 不上采样）', () => {
    const v = computeView(2560, 1440); // 4K 一半：2560/1280=2、1440/720=2 → 钳 1
    expect(v.scale).toBe(1);
    expect(v.offsetX).toBe((2560 - 1280) / 2);
    expect(v.offsetY).toBe((1440 - 720) / 2);
  });
  it('4K 整屏（3840×2160）同样钳 1', () => {
    const v = computeView(3840, 2160);
    expect(v.scale).toBe(1);
    expect(v.offsetX).toBe((3840 - 1280) / 2);
    expect(v.offsetY).toBe((2160 - 720) / 2);
  });
  it('小于画布的容器：contain 缩放原语义不变（钳制只作用于 >1 段）', () => {
    const v = computeView(640, 480); // min(0.5, 2/3) = 0.5
    expect(v.scale).toBe(0.5);
    expect(v.offsetX).toBe(0);
    expect(v.offsetY).toBe((480 - 720 * 0.5) / 2);
  });
  it('非正比大容器：钳 1 后仍居中（短边贴满、长边留白）', () => {
    const v = computeView(1920, 800); // 1920/1280=1.5、800/720≈1.111 → 钳 1
    expect(v.scale).toBe(1);
    expect(v.offsetX).toBe((1920 - 1280) / 2);
    expect(v.offsetY).toBe((800 - 720) / 2);
  });
  it('用户手动 zoom>1 放大看细节不受钳制影响（composeZoomView 基底×zoom）', () => {
    const base = computeView(2560, 1440); // fit 基底 scale=1
    const v = composeZoomView(base, 2, 0, 0); // 手动 200%
    expect(v.scale).toBe(2);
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

/* 【2026-11-13 二次修正】clampViewPan = **防丢宽松边界**（不是"恒覆盖视口"）。
 * 首版要求内容恒覆盖视口，导致放大后 pan 被钳死拖不动（用户真机反馈）；现改为
 * 只保证内容留 1/4 在视口内可抓回，放大后能自由拖到任意区域看更大范围。
 * 测试基底用 1280×720（与 preset.DEFAULT_CANVAS 同构）。 */
describe('clampViewPan（宽松边界，允许放大后自由平移）', () => {
  it('zoom=1：pan 被夹在小范围内（100% 视图平移无实义，但不硬钳到 0）', () => {
    const base = computeView(1280, 720); // scale=1、offset=0，内容=视口
    // keepX = max(64, 320) = 320、keepY = max(64, 180) = 180
    // 内容左缘允许 [−(1280−320), 1280−320] = [−960, 960]
    const r = clampViewPan(base, 1, 999, -999, 1280, 720);
    expect(r.panX).toBe(960);
    expect(r.panY).toBe(-(720 - 180));
    // 小位移原样保留（1x 轻微拖动是允许的，只是没有信息增益）
    const small = clampViewPan(base, 1, 12, -8, 1280, 720);
    expect(small.panX).toBe(12);
    expect(small.panY).toBe(-8);
  });
  it('zoom>1：可在内容范围内自由平移（这是"看更大范围"的核心）', () => {
    const base = computeView(1280, 720);
    const zoom = 2; // 内容 2560×1440 > 视口 1280×720
    // 覆盖范围内任意 pan 原样保留
    for (const pan of [-100, -60, 0, 55]) {
      const inside = clampViewPan(base, zoom, pan, pan, 1280, 720);
      expect(inside.panX).toBe(pan);
      expect(inside.panY).toBe(pan);
    }
    // 典型放大后拖拽：向右拖 300 ⇒ 内容右移、左缘露出画布外空间
    const dragged = clampViewPan(base, zoom, 300, 200, 1280, 720);
    expect(dragged.panX).toBe(300);
    expect(dragged.panY).toBe(200);
  });
  it('极限外拖：只留存 1/4 视口可抓回（内容不会整体丢失）', () => {
    const base = computeView(1280, 720);
    const zoom = 2; // 内容 2560×1440；keepX = max(64, 320) = 320、keepY = max(64, 180) = 180
    // 向右猛拖：内容左缘最大到 cw − keepX = 960 ⇒ panX = 960（而非 0）
    const farRight = clampViewPan(base, zoom, 99999, 99999, 1280, 720);
    expect(farRight.panX).toBe(960);
    expect(farRight.panY).toBe(540);
    // 向左猛拖：内容右缘最小到 keepX ⇒ 左缘 = −(2560−320) = −2240 ⇒ panX = −2240
    const farLeft = clampViewPan(base, zoom, -99999, -99999, 1280, 720);
    expect(farLeft.panX).toBe(-(2560 - 320));
    expect(farLeft.panY).toBe(-(1440 - 180));
  });
  it('zoom<1（内容小于视口）：pan 钳到居中', () => {
    const base = computeView(1280, 720);
    const r = clampViewPan(base, 0.5, 123, -456, 1280, 720); // 内容 640×360
    expect(r.panX).toBe((1280 - 640) / 2);
    expect(r.panY).toBe((720 - 360) / 2);
  });
  it('防丢性质（性质测试）：钳后内容始终与视口相交', () => {
    const base = computeView(1280, 720);
    for (const zoom of [0.25, 0.8, 1, 1.7, 4]) {
      for (const pan of [-9999, -3000, -100, 0, 55, 2500, 9999]) {
        const r = clampViewPan(base, zoom, pan, -pan, 1280, 720);
        const v = composeZoomView(base, zoom, r.panX, r.panY);
        const w = 1280 * v.scale;
        const h = 720 * v.scale;
        if (w >= 1280) {
          // 内容必须与视口 [0,1280] 相交
          expect(v.offsetX).toBeLessThan(1280);
          expect(v.offsetX + w).toBeGreaterThan(0);
        } else {
          expect(Math.abs(v.offsetX - (1280 - w) / 2)).toBeLessThan(1e-9);
        }
        if (h >= 720) {
          expect(v.offsetY).toBeLessThan(720);
          expect(v.offsetY + h).toBeGreaterThan(0);
        } else {
          expect(Math.abs(v.offsetY - (720 - h) / 2)).toBeLessThan(1e-9);
        }
      }
    }
  });
});
