/**
 * 触屏手势纯逻辑（【2026-11-09 触屏 P0】事件/手势层，设计与证据见当日触屏审计）。
 *
 * 本文件只放**可单测的纯逻辑**，DOM/事件接线在 main.ts 事件绑定区：
 *  1. 双指 pinch-pan：createTouchTracker 状态机 + pinchViewportAt 视口数学；
 *  2. 双 tap 判定（isDoubleTap）；
 *  3. 超采样量化（quantizeSupersample——main.ts applyViewport 消费）。
 *
 * pinch 铁律：双指会话只操作视图（zoomK/panX/panY），**零引擎感知**——
 * ViewTransform 是渲染/输入/覆盖层三侧唯一视图真源（renderer.ts 头注），
 * 改 view 值即三侧自动生效，runPipeline 不跑、场景/吸附/参考线不动。
 *
 * 状态机（审计定稿的防抖设计）：
 *   单指（宿主单指管线照常）→ 第二指落下=双指会话开始（宿主先收尾在途
 *   单指会话）→ 任一指抬起**不回单指态**（余指游走只吞不派，防"抬一指瞬间
 *   余指被误判成新起拖拽"的状态抖动）→ 全指抬起才清会话。会话期（latch
 *   后未全清）新的单指 down 不进单指管线；再凑满两指则重开会话（基线从
 *   当前视图重新武装——视口数学无状态，逐帧从基线直算，跳帧零漂移）。
 *   pointercancel/leave = 全会话清。
 */
import { clampZoom, type ViewTransform } from './renderer';

/* ==================== pinch 视口数学（纯函数） ==================== */

/** 触屏点位（画布 CSS 像素域——与 zoomAnchorPan 的 pointerCss 同域） */
export interface TouchPt {
  x: number;
  y: number;
}

/** 两指距离低于此值跳过 zoom 计算（除零/近距抖动），CSS px */
export const PINCH_MIN_DIST_PX = 10;

/** pinch 会话基线：会话武装瞬间的锚定快照（数学全程无状态，逐帧从基线直算） */
export interface PinchBaseline {
  /** 会话起点 zoom（距离比的基准） */
  zoom0: number;
  /** 起始双指中点对应的设计坐标锚点（zoomAnchorPan 的"锚"语义：起始中点
   *  所指的设计点在整段会话中始终跟随双指中点） */
  anchor: TouchPt;
  /** 起始两指距离（下限 PINCH_MIN_DIST_PX——基线过近会让比值爆炸） */
  dist0: number;
}

/** 双指 pinch 期间的视图快照来源（宿主闭包实时读：fit 随 resize、view/zoom 随视口） */
export interface PinchViewSource {
  /** fit 基底 */
  readonly fit: ViewTransform;
  /** 当前合成视图（= fit × zoom + pan） */
  readonly view: ViewTransform;
  /** 当前 zoomK */
  readonly zoom: number;
}

function midpoint(a: TouchPt, b: TouchPt): TouchPt {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
}

function dist(a: TouchPt, b: TouchPt): number {
  return Math.hypot(b.x - a.x, b.y - a.y);
}

/** 武装会话基线：两指齐活瞬间，由当前视图把中点反解成设计坐标锚点 */
export function armPinchBaseline(a: TouchPt, b: TouchPt, src: PinchViewSource): PinchBaseline {
  const mid = midpoint(a, b);
  return {
    zoom0: src.zoom,
    anchor: {
      x: (mid.x - src.view.offsetX) / src.view.scale,
      y: (mid.y - src.view.offsetY) / src.view.scale,
    },
    dist0: Math.max(dist(a, b), PINCH_MIN_DIST_PX),
  };
}

/**
 * 双指 → 新视口（无状态纯函数：每帧从会话基线直接计算，跳帧/丢事件零漂移）。
 *  - zoom = clampZoom(zoom0 × d/d0)（距离比）；d < PINCH_MIN_DIST_PX 时跳过
 *    zoom 计算（沿用 currentZoom 除抖），pan 仍随中点更新；
 *  - pan：zoomAnchorPan 同式锚定——基线锚点（起始中点所指的设计点）在 zoom
 *    变化后落在**当前中点**上（zoom-to-cursor 的"锚" + 中点位移，标准 pinch 手感）。
 */
export function pinchViewportAt(
  baseline: PinchBaseline,
  a: TouchPt,
  b: TouchPt,
  fit: ViewTransform,
  currentZoom: number,
): { zoom: number; panX: number; panY: number } {
  const m = midpoint(a, b);
  const d = dist(a, b);
  const zoom =
    d < PINCH_MIN_DIST_PX ? currentZoom : clampZoom(baseline.zoom0 * (d / baseline.dist0));
  const s = fit.scale * zoom;
  return {
    zoom,
    panX: m.x - baseline.anchor.x * s - fit.offsetX,
    panY: m.y - baseline.anchor.y * s - fit.offsetY,
  };
}

/* ==================== 双指会话状态机（纯逻辑，无 DOM） ==================== */

/** pointerdown 进追踪器的裁决 */
export type TouchDownResult =
  /** 单指在册：宿主照常走单指管线（onPointerDown） */
  | 'single'
  /** 本次 down 凑满两指（会话开始/重开）：宿主**不**走单指管线（onSessionStart
   *  钩子已同步发过——在途单指会话在那里收尾） */
  | 'pinch-start'
  /** 会话期多余指（第三指及以后）：忽略（视口只认前两指） */
  | 'ignored';

/** pointerup 离开追踪器的裁决 */
export type TouchUpResult =
  /** 纯单指波次的全指抬起（从未双指）：宿主照常走单指 up（含双 tap 判定） */
  | 'single-end'
  /** 会话仍在途（余指游走/仍有指在册）：宿主吞掉，不进单指管线 */
  | 'ongoing'
  /** 双指会话的全指收尾：宿主清触屏会话态，不进单指管线 */
  | 'session-end';

export interface TouchTrackerHooks {
  /** 双指齐活（含"余指+新指"的重开）：宿主先收尾在途单指会话（拖拽=有位移
   *  就地提交/四角手势=提交 pending/panDrag=清——pointerleave 同款语义），
   *  收尾幂等（重开时通常无事可做）。 */
  onSessionStart(): void;
  /** 全指抬起/全会话取消：宿主清触屏会话态（丢弃未应用的 pending 视口等） */
  onSessionEnd(): void;
  /** 两指位置更新 → 新视口（宿主 rAF 合帧后应用到 zoomK/panX/panY） */
  onViewport(v: { zoom: number; panX: number; panY: number }): void;
}

export interface TouchTracker {
  down(id: number, p: TouchPt): TouchDownResult;
  move(id: number, p: TouchPt): void;
  up(id: number): TouchUpResult;
  /** pointercancel/leave：全会话清（曾开会话则发 onSessionEnd） */
  cancelAll(): void;
  /** 双指会话激活且未全清（期间一切触屏 move/up 由会话吞掉，不回单指态） */
  isLatched(): boolean;
  /** 有触点在册 */
  isActive(): boolean;
}

/**
 * 双指追踪器：pointerId → {x,y} 在册表 + 会话锁存（latch）。
 * 只认宿主喂进来的 touch 指针（canvas pointerdown 先经此处仲裁）；四角钮
 * 起手的指针不在册（其 down 到不了 canvas），move 回流 canvas 时 no-op、
 * up 视无会话交还宿主单指管线（手势由 onPointerUp 正常收口）。
 */
export function createTouchTracker(
  hooks: TouchTrackerHooks,
  viewSource: () => PinchViewSource,
): TouchTracker {
  const pts = new Map<number, TouchPt>();
  let latched = false; // 双指会话曾激活（全指抬起才复位——防状态抖动的锁存）
  let baseline: PinchBaseline | null = null;

  return {
    down(id, p) {
      const prev = pts.size;
      if (prev === 0) latched = false; // 新触点波次：锁存复位
      pts.set(id, p);
      if (prev < 2 && pts.size >= 2) {
        // 凑满两指（首进或余指+新指重开）：武装基线 + 通知宿主收尾在途单指会话
        latched = true;
        const it = pts.values();
        const a = it.next().value!;
        const b = it.next().value!;
        baseline = armPinchBaseline(a, b, viewSource());
        hooks.onSessionStart();
        return 'pinch-start';
      }
      // 未满两指：无锁存=首指（宿主单指管线）；已锁存=会话期多余指
      return latched ? 'ignored' : 'single';
    },
    move(id, p) {
      if (!pts.has(id)) return; // 未在册指针（四角钮起手等）：不管
      pts.set(id, p);
      if (!latched || baseline === null || pts.size < 2) return;
      // 视口只认前两指（插入序）：多余指的 move 仅更新在册位，不触发重算
      const ids = pts.keys();
      const k1 = ids.next().value!;
      const k2 = ids.next().value!;
      if (id !== k1 && id !== k2) return;
      const a = pts.get(k1)!;
      const b = pts.get(k2)!;
      const src = viewSource();
      hooks.onViewport(pinchViewportAt(baseline, a, b, src.fit, src.zoom));
    },
    up(id) {
      if (!pts.has(id)) {
        // 未在册指针的 up：会话期归会话（吞）；无会话视作单指波次交还宿主
        return latched ? 'ongoing' : 'single-end';
      }
      pts.delete(id);
      if (pts.size > 0) return 'ongoing'; // 还有指在册：不回单指态（防抖锁存）
      const was = latched;
      latched = false;
      baseline = null;
      if (was) hooks.onSessionEnd();
      return was ? 'session-end' : 'single-end';
    },
    cancelAll() {
      const was = latched;
      pts.clear();
      latched = false;
      baseline = null;
      if (was) hooks.onSessionEnd();
    },
    isLatched() {
      return latched;
    },
    isActive() {
      return pts.size > 0;
    },
  };
}

/* ==================== 双 tap 判定（纯函数） ==================== */

/** 双 tap 时间窗（ms）：两次 up 间隔 ≤ 此值才算 */
export const DOUBLE_TAP_MS = 300;
/** 双 tap 位移窗（CSS px）：两次 up 的屏幕位移 ≤ 此值才算（client 域——
 *  双 tap 是"同一处点两下"的物理意图，与 zoom 无关） */
export const DOUBLE_TAP_DIST_PX = 40;

/** 双 tap 判定：与上次 up 间隔 ≤300ms 且位移 ≤40px */
export function isDoubleTap(
  prev: { t: number; x: number; y: number },
  now: number,
  x: number,
  y: number,
): boolean {
  return (
    now - prev.t <= DOUBLE_TAP_MS && Math.hypot(x - prev.x, y - prev.y) <= DOUBLE_TAP_DIST_PX
  );
}

/* ==================== 超采样量化（main.ts applyViewport 消费） ==================== */

/**
 * 物理缓冲像素面积预算（px²）。iOS Safari 单 canvas 面积上限 16,777,216
 * （4096×4096）——超限整个缓冲失效（画布空白/异常），取 12M 留安全余量。
 * 4K 桌面 zoom 场景（画布 CSS ≈1900×1070 × 2 档超采样 ≈ 8.1M）不受影响；
 * 高 dpr 手机横屏（如 800×450 CSS × dpr3 × ss2 ≈ 13.0M）会越限——降档保护。
 */
export const MAX_BACKING_AREA = 12_000_000;

/**
 * 超采样量化：连续浮点 ss=min(zoom,2) 改两档（zoom>1.25 ? 2 : 1）——旧实现
 * 在 1<zoom<2 区间每个滚轮/pinch 事件都重设 canvas.width（重设=清缓冲重
 * 分配 + renderer shellBlitCache 重建，纯浪费），量化后一次 zoom 会话至多
 * 两次重设。1<zoom≤1.25 区间轻微模糊（1.25× 上采样）可接受——位图贴纸源
 * 分辨率有限，2× 封顶本来就没有更多细节可捞。
 * 面积预算三级降档：ss=2 越限 → 降 ss=1；仍越限 → dpr 等效缩放（按面积比
 * 平方根），保证缓冲永不越 iOS 上限（清晰度换存活）。
 * 返回 { ss, dpr }：ss∈{1,2}；dpr=渲染用等效设备像素比（≤入参 dpr）。
 */
export function quantizeSupersample(
  zoom: number,
  cssW: number,
  cssH: number,
  dpr: number,
): { ss: number; dpr: number } {
  const ss = zoom > 1.25 ? 2 : 1;
  const areaAt = (s: number, d: number): number =>
    Math.round(cssW * d * s) * Math.round(cssH * d * s);
  if (areaAt(ss, dpr) <= MAX_BACKING_AREA) return { ss, dpr };
  if (areaAt(1, dpr) <= MAX_BACKING_AREA) return { ss: 1, dpr };
  // ss=1 仍越限：dpr 等效缩放（k=面积比平方根；取整余量 <1px/边，对 12M
  // 预算可忽略，且距 iOS 16.77M 上限仍有 4.7M 余量）
  const k = Math.sqrt(MAX_BACKING_AREA / areaAt(1, dpr));
  return { ss: 1, dpr: dpr * k };
}
