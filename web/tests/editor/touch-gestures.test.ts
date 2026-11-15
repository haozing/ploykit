/**
 * 触屏手势纯逻辑单测（【2026-11-09 触屏 P0】：touch-gestures.ts）。
 *
 * 断言绑定模块契约而非实现：
 *  ① pinch 视口数学——距离比→zoom（clamp 边界）、锚定不动点（基线锚点始终
 *     落在当前双指中点上，zoomAnchorPan 语义）、双指整体平移→pan 增量、
 *     近距阈值跳过（d<10px 不动 zoom 但 pan 仍跟中点）；
 *  ② 状态机转移——单指→双指（onSessionStart 收尾信号）→一指抬起不回单指
 *     态（余指游走零派发）→全指抬起才清会话；会话重开（余指+新指重武装基
 *     线）；多余指 ignored；未在册指针（四角钮起手回流）的 move/up 裁决；
 *     cancelAll 全会话清；
 *  ③ 双 tap 判定边界（300ms/40px 窗）；
 *  ④ 超采样量化（两档 + backing 面积预算三级降档）。
 * 全部纯量构造，零 DOM（同 zoom-view.test.ts 约定）。
 */
import { describe, expect, it, vi } from 'vitest';
import {
  DOUBLE_TAP_DIST_PX,
  DOUBLE_TAP_MS,
  MAX_BACKING_AREA,
  PINCH_MIN_DIST_PX,
  armPinchBaseline,
  createTouchTracker,
  isDoubleTap,
  pinchViewportAt,
  quantizeSupersample,
  type PinchBaseline,
  type TouchTrackerHooks,
} from '../../src/editor/touch-gestures';
import { composeZoomView, computeView, type ViewTransform } from '../../src/editor/renderer';

/** 设计坐标 → CSS 像素（渲染变换正向，测试内独立实现互证语义） */
function designToCss(p: { x: number; y: number }, v: ViewTransform): { x: number; y: number } {
  return { x: p.x * v.scale + v.offsetX, y: p.y * v.scale + v.offsetY };
}

const pt = (x: number, y: number) => ({ x, y });

/* ==================== pinch 视口数学 ==================== */

describe('armPinchBaseline / pinchViewportAt（距离比→视口数学）', () => {
  /** 16:9 恰合容器：fit scale=1、offset=0（隔离 letterbox 干扰） */
  const fit = computeView(1280, 720);
  const srcView = composeZoomView(fit, 1, 0, 0);

  /** 快捷武装：view=fit×(1,0,0)，两点 (100,100)/(100+d0,100) */
  const arm = (d0: number, zoom = 1, view: ViewTransform = srcView): PinchBaseline =>
    armPinchBaseline(pt(100, 100), pt(100 + d0, 100), { fit, view, zoom });

  it('基线：锚点=中点经当前视图逆变换的设计坐标；dist0 取实际距离', () => {
    const b = arm(200); // 中点 (200,100)
    expect(b.anchor).toEqual(pt(200, 100)); // scale=1、offset=0 → 原样
    expect(b.dist0).toBe(200);
    expect(b.zoom0).toBe(1);
  });

  it('基线：dist0 下限 PINCH_MIN_DIST_PX（两指贴落在阈值内不炸比值）', () => {
    expect(arm(4).dist0).toBe(PINCH_MIN_DIST_PX);
  });

  it('距离比 → zoom：d 翻倍 zoom 翻倍（zoom0=1、d0=200、d=400 → 2）', () => {
    const v = pinchViewportAt(arm(200), pt(100, 100), pt(500, 100), fit, 1);
    expect(v.zoom).toBeCloseTo(2);
  });

  it('zoom 从会话起点 zoom0 起算（半距=减半）并 clamp 到 [0.25,4]', () => {
    const b = arm(200, 2); // 起点 zoom=2
    expect(pinchViewportAt(b, pt(100, 100), pt(200, 100), fit, 2).zoom).toBeCloseTo(1);
    expect(pinchViewportAt(arm(100), pt(0, 0), pt(1600, 0), fit, 1).zoom).toBe(4); // 16× → 顶
    expect(pinchViewportAt(arm(100), pt(0, 0), pt(10, 0), fit, 1).zoom).toBe(0.25); // 0.1× → 底
  });

  it('锚定不动点：基线锚点经合成视图后恒等于当前双指中点（含 clamp 场景）', () => {
    const b = arm(200); // 锚 (200,100)
    for (const [a2, b2] of [
      [pt(100, 100), pt(500, 100)], // 拉开 2× → zoom 2
      [pt(150, 80), pt(250, 120)], // 捏近+移动
      [pt(0, 0), pt(1600, 200)], // 撞 clamp 顶
    ] as const) {
      const v = pinchViewportAt(b, a2, b2, fit, 1);
      const composed = composeZoomView(fit, v.zoom, v.panX, v.panY);
      const mid = pt((a2.x + b2.x) / 2, (a2.y + b2.y) / 2);
      expect(designToCss(b.anchor, composed)).toEqual({ x: expect.closeTo(mid.x, 1e-9), y: expect.closeTo(mid.y, 1e-9) });
    }
  });

  it('双指整体平移（等距）：pan 增量恰等于中点位移', () => {
    const b = arm(200); // 初始 pan (0,0)、中点 (200,100)
    const v = pinchViewportAt(b, pt(130, 140), pt(330, 140), fit, 1); // 中点 (230,140)，d 仍 200
    expect(v.zoom).toBeCloseTo(1);
    expect(v.panX).toBeCloseTo(30);
    expect(v.panY).toBeCloseTo(40);
  });

  it('阈值跳过：d<PINCH_MIN_DIST_PX 不动 zoom（沿用当前值），pan 仍锚定中点', () => {
    const b = arm(200);
    const v = pinchViewportAt(b, pt(200, 300), pt(205, 300), fit, 1.7); // d=5 < 10
    expect(v.zoom).toBe(1.7); // 未按 5/200 缩
    const composed = composeZoomView(fit, v.zoom, v.panX, v.panY);
    expect(designToCss(b.anchor, composed).x).toBeCloseTo(202.5); // 当前中点
  });

  it('letterbox 基底（scale≠1、offset≠0）下锚定性质仍成立', () => {
    // 容器 1600×1000：【2026-11-15 fit 钳制 ≤1】scale=min(1,1.25,1.39)=1、
    // offsetX=(1600−1280)/2=160、offsetY=(1000−720)/2=140（钳制前 scale=1.25/offsetY=50）
    const fitLb = computeView(1600, 1000);
    const zoomStart = 1.5;
    const panStart = { panX: 120, panY: -80 };
    const view0 = composeZoomView(fitLb, zoomStart, panStart.panX, panStart.panY);
    const b = armPinchBaseline(pt(300, 200), pt(500, 300), { fit: fitLb, view: view0, zoom: zoomStart });
    const v = pinchViewportAt(b, pt(200, 150), pt(700, 400), fitLb, zoomStart); // d 200→500
    expect(v.zoom).toBeCloseTo(zoomStart * 2.5);
    const composed = composeZoomView(fitLb, v.zoom, v.panX, v.panY);
    expect(designToCss(b.anchor, composed)).toEqual({ x: expect.closeTo(450, 1e-9), y: expect.closeTo(275, 1e-9) });
  });
});

/* ==================== 双指会话状态机 ==================== */

describe('createTouchTracker（单指→双指→单指抬起不回退）', () => {
  const fit = computeView(1280, 720);

  function makeTracker(zoom = 1) {
    const hooks: TouchTrackerHooks = {
      onSessionStart: vi.fn(),
      onSessionEnd: vi.fn(),
      onViewport: vi.fn(),
    };
    const tracker = createTouchTracker(hooks, () => ({
      fit,
      view: composeZoomView(fit, zoom, 0, 0),
      zoom,
    }));
    return { hooks, tracker };
  }

  it('纯单指波次：down=single、up=single-end，零会话钩子', () => {
    const { hooks, tracker } = makeTracker();
    expect(tracker.down(1, pt(100, 100))).toBe('single');
    expect(tracker.isActive()).toBe(true);
    expect(tracker.isLatched()).toBe(false);
    expect(tracker.up(1)).toBe('single-end');
    expect(hooks.onSessionStart).not.toHaveBeenCalled();
    expect(hooks.onSessionEnd).not.toHaveBeenCalled();
    expect(hooks.onViewport).not.toHaveBeenCalled();
  });

  it('单指→双指：第二指 down=pinch-start 并发 onSessionStart；move 发视口（距离比）', () => {
    const { hooks, tracker } = makeTracker();
    tracker.down(1, pt(100, 100));
    expect(tracker.down(2, pt(300, 100))).toBe('pinch-start');
    expect(hooks.onSessionStart).toHaveBeenCalledTimes(1);
    tracker.move(1, pt(100, 100));
    tracker.move(2, pt(500, 100)); // d 200→400 → zoom 2（zoom0=1）
    expect(hooks.onViewport).toHaveBeenCalledTimes(2);
    const last = vi.mocked(hooks.onViewport).mock.calls.at(-1)![0]!;
    expect(last.zoom).toBeCloseTo(2);
    expect(tracker.isLatched()).toBe(true);
  });

  it('一指抬起不回单指态：up=ongoing，余指 move 零派发（防状态抖动）', () => {
    const { hooks, tracker } = makeTracker();
    tracker.down(1, pt(100, 100));
    tracker.down(2, pt(300, 100));
    tracker.move(2, pt(400, 100));
    hooks.onViewport.mockClear();
    expect(tracker.up(1)).toBe('ongoing');
    tracker.move(2, pt(600, 100)); // 余指游走：只吞不派
    expect(hooks.onViewport).not.toHaveBeenCalled();
    expect(tracker.isLatched()).toBe(true);
    // 会话期新的单指 down 不进单指管线：余指在册时新指凑满两指=重开会话
    expect(tracker.down(3, pt(200, 300))).toBe('pinch-start');
    expect(hooks.onSessionStart).toHaveBeenCalledTimes(2); // 重开也通知（宿主收尾幂等）
  });

  it('全指抬起才清会话：末指 up=session-end + onSessionEnd', () => {
    const { hooks, tracker } = makeTracker();
    tracker.down(1, pt(100, 100));
    tracker.down(2, pt(300, 100));
    tracker.up(1);
    expect(tracker.up(2)).toBe('session-end');
    expect(hooks.onSessionEnd).toHaveBeenCalledTimes(1);
    expect(tracker.isLatched()).toBe(false);
    expect(tracker.isActive()).toBe(false);
  });

  it('重开会话基线重武装：视口从当前 zoom 起算（非旧基线）', () => {
    const zoom = 1.5; // 会话重开时宿主视口已变
    const hooks: TouchTrackerHooks = { onSessionStart: vi.fn(), onSessionEnd: vi.fn(), onViewport: vi.fn() };
    const tracker = createTouchTracker(hooks, () => ({ fit, view: composeZoomView(fit, zoom, 0, 0), zoom }));
    tracker.down(1, pt(100, 100));
    tracker.down(2, pt(300, 100));
    tracker.up(1);
    tracker.down(3, pt(100, 100)); // 重开：余指 2 在 (300,100)、新指 3 在 (100,100)，d0=200、zoom0=1.5
    tracker.move(3, pt(700, 100)); // 指距 200→400 → 1.5×2=3（新基线起算，非首会话的 zoom0=1.5×旧比值）
    const last = vi.mocked(hooks.onViewport).mock.calls.at(-1)![0]!;
    expect(last.zoom).toBeCloseTo(3);
  });

  it('第三指 ignored；视口只认前两指', () => {
    const { hooks, tracker } = makeTracker();
    tracker.down(1, pt(100, 100));
    tracker.down(2, pt(300, 100));
    expect(tracker.down(3, pt(640, 360))).toBe('ignored');
    hooks.onViewport.mockClear();
    tracker.move(3, pt(0, 0)); // 第三指乱舞：更新在册位但不参与视口
    tracker.move(2, pt(300, 100));
    expect(hooks.onViewport).toHaveBeenCalledTimes(1);
    const v = vi.mocked(hooks.onViewport).mock.calls[0]![0]!;
    expect(v.zoom).toBeCloseTo(1); // 前两指距离未变
  });

  it('未在册指针（四角钮起手、释放捕获后回流）：move 零派发；up 无会话=single-end 交还宿主', () => {
    const { hooks, tracker } = makeTracker();
    tracker.move(9, pt(100, 100)); // 未在册 move：no-op
    expect(hooks.onViewport).not.toHaveBeenCalled();
    expect(tracker.up(9)).toBe('single-end'); // 钮起手指在 canvas 上抬起 → 宿主 onPointerUp 收口手势
  });

  it('未在册指针的 up 在会话期=ongoing（会话独占管线）', () => {
    const { tracker } = makeTracker();
    tracker.down(1, pt(100, 100));
    tracker.down(2, pt(300, 100));
    expect(tracker.up(9)).toBe('ongoing');
  });

  it('cancelAll：全会话清（曾开会话发 onSessionEnd），未开会话静默', () => {
    const { hooks, tracker } = makeTracker();
    tracker.cancelAll(); // 未开会话：静默
    expect(hooks.onSessionEnd).not.toHaveBeenCalled();
    tracker.down(1, pt(100, 100));
    tracker.down(2, pt(300, 100));
    tracker.cancelAll();
    expect(hooks.onSessionEnd).toHaveBeenCalledTimes(1);
    expect(tracker.isLatched()).toBe(false);
    expect(tracker.isActive()).toBe(false);
    // 清空后单指波次语义完整恢复
    expect(tracker.down(1, pt(0, 0))).toBe('single');
    expect(tracker.up(1)).toBe('single-end');
  });
});

/* ==================== 双 tap 判定 ==================== */

describe('isDoubleTap（300ms / 40px 窗）', () => {
  const prev = { t: 1000, x: 640, y: 360 };
  it('窗内（间隔与位移都在界上）→ true', () => {
    expect(isDoubleTap(prev, 1300, 680, 360)).toBe(true); // 恰 300ms、40px
  });
  it('间隔超窗 → false', () => {
    expect(isDoubleTap(prev, 1300.001, 640, 360)).toBe(false);
    expect(isDoubleTap(prev, 1500, 640, 360)).toBe(false);
  });
  it('位移超窗 → false', () => {
    expect(isDoubleTap(prev, 1100, 640 + DOUBLE_TAP_DIST_PX + 0.001, 360)).toBe(false);
  });
  it('常量契约：窗值与设计定稿一致', () => {
    expect(DOUBLE_TAP_MS).toBe(300);
    expect(DOUBLE_TAP_DIST_PX).toBe(40);
  });
});

/* ==================== 超采样量化 ==================== */

describe('quantizeSupersample（两档 + 面积预算）', () => {
  it('两档量化：zoom≤1.25 → 1；zoom>1.25 → 2（预算内 dpr 原样）', () => {
    expect(quantizeSupersample(1, 1280, 720, 2)).toEqual({ ss: 1, dpr: 2 });
    expect(quantizeSupersample(1.25, 1280, 720, 1)).toEqual({ ss: 1, dpr: 1 });
    expect(quantizeSupersample(1.250001, 1280, 720, 1)).toEqual({ ss: 2, dpr: 1 });
    expect(quantizeSupersample(4, 1280, 720, 1)).toEqual({ ss: 2, dpr: 1 });
  });

  it('大画布高 dpr：ss=2 越限（1280×720 CSS × dpr2 × ss2 = 14.7M）→ 降 ss=1', () => {
    // zoom>1.25 想上 2 档，但 5120×2880=14.7M 超 12M 预算 → ss 降 1（3.7M）
    expect(quantizeSupersample(2, 1280, 720, 2)).toEqual({ ss: 1, dpr: 2 });
  });

  it('4K 桌面 zoom 场景（≈1900×1070 × dpr × ss2 ≈ 8.1M）不降档', () => {
    expect(quantizeSupersample(3, 1900, 1070, 1)).toEqual({ ss: 2, dpr: 1 });
    expect(quantizeSupersample(3, 950, 535, 2)).toEqual({ ss: 2, dpr: 2 }); // 同面积
  });

  it('ss=2 越限 → 降 ss=1（dpr 保住）', () => {
    // 800×450 × dpr3 × ss2 = 4800×2700 = 12.96M > 12M；ss1 = 3.24M ≤ 12M
    expect(quantizeSupersample(2, 800, 450, 3)).toEqual({ ss: 1, dpr: 3 });
  });

  it('ss=1 仍越限 → dpr 等效缩放，backing 面积回到预算内（舍入容差内）', () => {
    // 2200×1400 × dpr4 × ss1 = 8800×5600 = 49.28M ≫ 12M
    const q = quantizeSupersample(1.5, 2200, 1400, 4);
    expect(q.ss).toBe(1);
    expect(q.dpr).toBeLessThan(4);
    const area = Math.round(2200 * q.dpr) * Math.round(1400 * q.dpr);
    expect(area).toBeLessThanOrEqual(MAX_BACKING_AREA + 2 * (2200 + 1400)); // <1px/边舍入余量
    expect(area).toBeGreaterThan(MAX_BACKING_AREA * 0.99); // 不过度缩
  });

  it('zoom 量化值离散：两档间无数值（1<zoom<2 区间不再逐事件重设缓冲）', () => {
    const seen = new Set([1, 1.1, 1.24, 1.25, 1.26, 1.5, 2, 3].map((z) => quantizeSupersample(z, 1280, 720, 1).ss));
    expect([...seen].sort()).toEqual([1, 2]);
  });
});
