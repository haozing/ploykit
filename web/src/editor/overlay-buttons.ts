/**
 * 四角按钮 DOM 覆盖层（【2026-11-08 无框交互 v3：canvas→DOM】）。
 *
 * 为什么搬出 canvas（用户裁决"按钮太丑/生硬"）：小样按钮的可爱来自
 * ① 真 SVG 浏览器原生渲染（设备像素级锐利，canvas 是设计域 0.78 倍缩放
 * 渲染、线条细 27% 且发糊）；② 腿部晃动/入场弹跳等 CSS 动效（canvas 静态
 * 圆点再精致也是死的）；③ DOM 圆角/阴影/:hover 全走浏览器原生控件管线。
 * 场景归 canvas，UI 控件归 DOM（货架/导出坞同族）——架构上也更干净。
 *
 * 职责：只管摆位与观感。点位来自 renderer.overlayButtonsOf（几何契约不变，
 * 单测覆盖）；视图映射（画布在 stage 内偏移 + letterbox + scale）由壳在
 * resize() 时经 setView 注入；每帧经 update 摆位（跟手不跳变）。
 * 事件语义：pointerdown 只发 onAction 意图（scale-l/r=腿缩放、rot-ccw/cw=
 * 步进旋转），不捕获指针——后续 move/up 仍由 canvas 接管（手势期间壳经
 * setPassive 关掉本层 pointer-events，防止按钮截流指针）。触屏指针的浏览器
 * 隐式捕获在 pointerdown 内即时释放（见下），保证 move/up 能回流 canvas。
 */
import { cuteIcon } from './cute-icons';
import type { OverlayButton, OverlayLayout } from './renderer';

/** 按钮文案（无障碍 + title） */
const LABEL: Record<OverlayButton['kind'], string> = {
  'scale-l': 'Drag outward to enlarge, inward to shrink (left leg)',
  'scale-r': 'Drag outward to enlarge, inward to shrink (right leg)',
  'rot-ccw': 'Rotate left one step (hold to keep rotating)',
  'rot-cw': 'Rotate right one step (hold to keep rotating)',
};

export interface OverlayButtonsHandle {
  /** 每帧调用：null=隐藏（未选中/无目标）；否则按设计坐标摆位（跟手） */
  update(layout: OverlayLayout | null): void;
  /** 手势/拖拽进行中置 true：本层 pointer-events 全关，把指针让给画布 */
  setPassive(passive: boolean): void;
  /** 视图映射刷新（resize 时调用；画布在 host 内的偏移 + letterbox + scale） */
  setView(map: { offX: number; offY: number; scale: number }): void;
}

/**
 * 建层并挂到 host（#stage，position:relative）。按钮按下即发意图回调；
 * Shift 多选等守卫在壳侧 onAction 里做（本层不认识选择语义）。
 */
export function createOverlayButtons(
  host: HTMLElement,
  onAction: (kind: OverlayButton['kind']) => void,
): OverlayButtonsHandle {
  const root = document.createElement('div');
  root.className = 'ob-layer';
  root.style.display = 'none'; // 初始隐藏：首次 update(null/non-null) 才接管显隐
  root.setAttribute('aria-label', 'Selected sticker controls');
  const kinds: readonly OverlayButton['kind'][] = ['scale-l', 'scale-r', 'rot-ccw', 'rot-cw'];
  const btns = new Map<OverlayButton['kind'], HTMLButtonElement>();
  for (const kind of kinds) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'ob ' + (kind.startsWith('scale') ? 'ob-scale' : 'ob-rot');
    b.dataset.kind = kind;
    b.setAttribute('aria-label', LABEL[kind]);
    b.title = LABEL[kind];
    b.innerHTML = `<span class="ob-inner">${cuteIcon(kind)}</span>`;
    b.addEventListener('pointerdown', (e) => {
      // 不捕获指针：手势的 move/up 仍走 canvas 事件流（setPassive 配合让路）
      e.preventDefault();
      e.stopPropagation();
      /* 【2026-11-09 触屏 P0】释放触屏隐式捕获：浏览器对 touch 指针默认隐式
       * capture 到按下目标（pointer events 规范 direct manipulation）——move/up
       * 被困在按钮上，canvas 手势零效果（触屏审计实测坐实）。释放后事件按
       * 命中回流：手势期 setPassive 已关本层 pointer-events，命中即 canvas，
       * 手势 move/up 回到画布事件流。桌面鼠标无隐式捕获，零变化。 */
      if (e.pointerType === 'touch' && e.target instanceof Element) {
        if (e.target.hasPointerCapture(e.pointerId)) {
          e.target.releasePointerCapture(e.pointerId);
        }
      }
      onAction(kind);
    });
    btns.set(kind, b);
    root.appendChild(b);
  }
  host.appendChild(root);

  let shown = false;
  let passive = false;
  let view = { offX: 0, offY: 0, scale: 1 };
  return {
    setView(map) {
      view = map;
    },
    setPassive(p) {
      if (p === passive) return;
      passive = p;
      root.classList.toggle('is-passive', p);
    },
    update(layout) {
      if (layout === null) {
        if (shown) {
          shown = false;
          root.style.display = 'none';
          root.classList.remove('is-shown'); // 摘掉弹跳动画类（下次出现重播）
        }
        return;
      }
      if (!shown) {
        shown = true;
        root.style.display = 'block';
        void root.offsetWidth; // 重排后再挂动画类，保证弹跳每次出现都重播
        root.classList.add('is-shown');
      }
      for (const b of layout.buttons) {
        const el = btns.get(b.kind);
        if (el === undefined) continue;
        el.style.left = `${view.offX + b.c.x * view.scale}px`;
        el.style.top = `${view.offY + b.c.y * view.scale}px`;
      }
    },
  };
}
