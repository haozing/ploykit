/**
 * 浮动工具条 DOM 覆盖层（【2026-11-09 触屏 P1 三件套】选中态可见命令入口）。
 *
 * 动机（触屏 P0 之后的原生体验补齐）：移动端没有 Delete/F/[/] 键——删除/
 * 翻转/置顶/置底此前只能靠左侧面板 io-row 或不可见的快捷键触达；本层把
 * 五个命令做成"选中即浮现"的横排小钮，命令入口从"隐藏手势"变"可见按钮"。
 * 机制照 overlay-buttons.ts 范本（场景归 canvas、UI 控件归 DOM）：真 SVG
 * 图标（cute-icons 同族）+ pointerdown 即发意图回调 + 手势期壳经 setPassive
 * 关 pointer-events 让路画布。
 *
 * 职责分工：几何真源在壳（main.ts）——壳每帧从 render packet 的目标物四角
 * （renderer.handleCornersOf，含手势预览透传）算 AABB 顶边中点锚点传本层；
 * 本层只管 stage 像素摆位（setView 映射 + clamp 不越界）与观感。吸附开关
 * 视觉态（aria-pressed）由壳经 setSnap 同步——开关变量真源在壳，引擎
 * solveSnap 照旧消费 PipelineContext.options.snapEnabled（铁律 2：解算在
 * 引擎，壳只传开关）。
 *
 * 可见性契约（壳侧裁决，本层只认 update(null|layout)）：单选显示，无选择/
 * 多选/pinch 会话传 null 隐藏；物品拖拽与四角手势期间保持可见但 setPassive
 * （与四角钮同款让路）。
 *
 * 【2026-11-11 触屏 coarse 让位】(a) ANCHOR_GAP_DPX 触屏加大到 24 设计 px
 * （手机画布 scale≈0.29 时原 8 设计 px 仅 ≈2.3 CSS px——工具条贴死物品顶边，
 * 指腹直接盖住物品本体）；(b) 删除钮从最左移到条尾（误触即破坏且撤销入口
 * 远在状态栏，拉开指距降误触）；(c) 条内钮距的 coarse 放宽在 editor-page.css
 * （gap 12→16，中心距 48 达 Android 48dp 基线；条宽变化由首显量宽自适应）。
 * coarse 判定 matchMedia 一次性（模块加载时）——混合设备插拔不跟随，跨端
 * 切换由刷新兜底。
 */
import { cuteIcon } from './cute-icons';
import type { Vec2 } from './constraints';

/** 工具条按钮意图（回调键与 data-kind 同名） */
export type OverlayActionKind = 'delete' | 'flip' | 'top' | 'bottom' | 'snap';

export interface OverlayActionsCallbacks {
  /** 🗑 删除（Delete 键 / 面板 btn-delete 同入口 main.onDelete） */
  onDelete(): void;
  /** ⇋ 翻转（F 键 / 面板 btn-flip 同入口 main.onFlip） */
  onFlip(): void;
  /** 📌 置顶（] 键 / 面板 btn-layer-top 同入口 main.onSetZBias(false)） */
  onTop(): void;
  /** 📉 置底（[ 键 / 面板 btn-layer-bottom 同入口 main.onSetZBias(true)） */
  onBottom(): void;
  /** 🧲 吸附开关 toggle（壳翻转变量 + setSnap 同步视觉） */
  onToggleSnap(): void;
}

export interface OverlayActionsHandle {
  /** 每帧调用：null=隐藏（无选择/多选/pinch 会话）；否则按锚点摆位（跟手） */
  update(layout: { readonly anchor: Vec2 } | null): void;
  /** 物品手势/拖拽进行中置 true：本层 pointer-events 全关，把指针让给画布 */
  setPassive(passive: boolean): void;
  /** 视图映射刷新（与 overlay-buttons 同款：画布在 host 内偏移 + letterbox + scale） */
  setView(map: { offX: number; offY: number; scale: number }): void;
  /** 吸附开关视觉同步（aria-pressed + on/off 态类） */
  setSnap(on: boolean): void;
}

/** 按钮文案（无障碍 + title；快捷键标注与 main.ts 键盘接线一一对应） */
const LABEL: Record<OverlayActionKind, string> = {
  delete: '删除选中物品（Delete）',
  flip: '水平镜像翻转（F）',
  top: '置于顶层（]）',
  bottom: '置于底层（[）',
  snap: '磁铁吸附：拖拽时对齐中心/边缘参考线（点按开关）',
};

const ICON: Record<OverlayActionKind, string> = {
  delete: cuteIcon('trash'),
  flip: cuteIcon('flip'),
  top: cuteIcon('pin-top'),
  bottom: cuteIcon('pin-bottom'),
  snap: cuteIcon('magnet'),
};

/** 按钮顺序（2026-11-11 触屏审计：翻转/置顶/置底高频整理钮居前，吸附随后；
 *  删除压尾——原在最左时误触即破坏（撤销入口远在状态栏），移到条尾拉开指距） */
const KINDS: readonly OverlayActionKind[] = ['flip', 'top', 'bottom', 'snap', 'delete'];

/** 一次性判定粗指针（触屏）主输入：模块加载时求值。node 测试环境无 window /
 *  老浏览器无 matchMedia 均安全回落桌面档（typeof 守卫，不抛错） */
const COARSE_POINTER =
  typeof window !== 'undefined' &&
  typeof window.matchMedia === 'function' &&
  window.matchMedia('(pointer: coarse)').matches;

/** 锚点（设计域 AABB 顶边中点，含旋钮行让位）→ 工具条底边中心（stage px）的
 *  额外间距（设计 px × scale；给四角钮腿行/物品顶边留呼吸位）。
 *  桌面 8；coarse 触屏 24——手机 scale≈0.29 时 8 设计 px 仅 ≈2.3 CSS px
 *  （条贴死物品顶边、指腹盖物品），24×0.29 ≈ 7px 仍保守不顶飞工具条。 */
const ANCHOR_GAP_DPX = COARSE_POINTER ? 24 : 8;
/** clamp 边距（stage px）：不贴 host 边缘 */
const BAR_MARGIN = 4;

/**
 * 纯函数（单测覆盖）：四角屏幕 AABB 顶边中点（设计域）。avoidTopY 非空时 =
 * 工具条底边不得低于该设计 y（旋钮行下缘 c.y−半径）——贴纸顶到画布顶、旋钮
 * 行被 clamp 落到腿行下方时（c.y > minY）取 min 自然回落到物品顶边，无需分支。
 */
export function actionsAnchorOf(
  corners: readonly [Vec2, Vec2, Vec2, Vec2],
  avoidTopY: number | null,
): Vec2 {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  for (const q of corners) {
    if (q.x < minX) minX = q.x;
    if (q.x > maxX) maxX = q.x;
    if (q.y < minY) minY = q.y;
  }
  const topY = avoidTopY !== null ? Math.min(minY, avoidTopY) : minY;
  return { x: (minX + maxX) / 2, y: topY };
}

/**
 * 纯函数（单测覆盖）：stage 像素摆位。工具条以（cx, bottomY）为"底边中心"
 * 意图位（横排悬在锚点上方），整体 clamp 进 host 视域（margin 边距）不越界
 * ——缩放/平移后锚点可能在视域外，clamp 保证工具条永远可见可点。
 */
export function clampedBarOrigin(
  cx: number,
  bottomY: number,
  barW: number,
  barH: number,
  hostW: number,
  hostH: number,
  margin = BAR_MARGIN,
): Vec2 {
  const left = Math.min(Math.max(cx - barW / 2, margin), Math.max(margin, hostW - barW - margin));
  const top = Math.min(Math.max(bottomY - barH, margin), Math.max(margin, hostH - barH - margin));
  return { x: left, y: top };
}

/**
 * 建层并挂到 host（#stage，position:relative）。按钮按下即发意图回调；
 * 选择/手势守卫全在壳侧回调里做（本层不认识选择语义，与 overlay-buttons 同纪律）。
 */
export function createOverlayActions(
  host: HTMLElement,
  cb: OverlayActionsCallbacks,
): OverlayActionsHandle {
  const root = document.createElement('div');
  root.className = 'oa-layer';
  root.style.display = 'none'; // 初始隐藏：首次 update(null/non-null) 才接管显隐
  const bar = document.createElement('div');
  bar.className = 'oa-bar';
  bar.setAttribute('role', 'toolbar');
  bar.setAttribute('aria-label', '选中物品操作条');
  const btns = new Map<OverlayActionKind, HTMLButtonElement>();
  for (const kind of KINDS) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'oa' + (kind === 'snap' ? ' oa-snap' : '');
    b.dataset.kind = kind;
    b.setAttribute('aria-label', LABEL[kind]);
    b.title = LABEL[kind];
    if (kind === 'snap') {
      // 吸附开关：开态由壳 setSnap 同步（初始 true 与壳变量一致）
      b.setAttribute('aria-pressed', 'true');
      b.classList.add('is-on');
    }
    b.innerHTML = `<span class="oa-inner">${ICON[kind]}</span>`;
    b.addEventListener('pointerdown', (e) => {
      // 纯点按语义（无拖拽跟随）：截流指针即可，move/up 不回流 canvas 也无妨
      e.preventDefault();
      e.stopPropagation();
      if (kind === 'delete') cb.onDelete();
      else if (kind === 'flip') cb.onFlip();
      else if (kind === 'top') cb.onTop();
      else if (kind === 'bottom') cb.onBottom();
      else cb.onToggleSnap();
    });
    btns.set(kind, b);
    bar.appendChild(b);
  }
  root.appendChild(bar);
  host.appendChild(root);

  let shown = false;
  let passive = false;
  let view = { offX: 0, offY: 0, scale: 1 };
  /** 工具条盒尺寸缓存（stage px）：按钮/间距全为固定 CSS 尺寸，显示期恒定
   *  （coarse 热区走伪元素不占布局）——首次显示量一次，之后零布局读 */
  let barSize: { w: number; h: number } | null = null;
  return {
    setView(map) {
      view = map;
    },
    setPassive(p) {
      if (p === passive) return;
      passive = p;
      root.classList.toggle('is-passive', p);
    },
    setSnap(on) {
      const b = btns.get('snap');
      if (b === undefined) return;
      b.setAttribute('aria-pressed', on ? 'true' : 'false');
      b.classList.toggle('is-on', on);
    },
    update(layout) {
      if (layout === null) {
        if (shown) {
          shown = false;
          root.style.display = 'none';
        }
        return;
      }
      if (!shown) {
        shown = true;
        root.style.display = 'block';
        // 首显后量一次盒尺寸（display:none 期 offset 读取为 0，必须先显示）
        barSize = { w: bar.offsetWidth, h: bar.offsetHeight };
      }
      const size = barSize ?? { w: bar.offsetWidth, h: bar.offsetHeight };
      // 设计域锚点 → stage px：底边中心 = 锚点上方 ANCHOR_GAP（设计 px × scale）
      const cx = view.offX + layout.anchor.x * view.scale;
      const bottomY = view.offY + layout.anchor.y * view.scale - ANCHOR_GAP_DPX * view.scale;
      const o = clampedBarOrigin(cx, bottomY, size.w, size.h, host.clientWidth, host.clientHeight);
      bar.style.left = `${o.x}px`;
      bar.style.top = `${o.y}px`;
    },
  };
}
