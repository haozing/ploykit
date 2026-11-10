/**
 * 输入事件适配（docs/07 §2.1 宿主适配层：指针/键盘事件 → PointerFrame 纯数据）。
 *
 * 只做 I/O 归一：屏幕坐标换算（设计坐标系 letterbox 逆变换）+ 修饰键快照。
 * 不做命中判定（引擎 hitTest* 负责）、不做任何位姿计算（铁律 2）。
 */
import type { PointerFrame, Vec2 } from './constraints';
import type { ViewTransform } from './renderer';

export interface Modifiers {
  readonly alt: boolean;
  readonly shift: boolean;
  readonly ctrl: boolean;
}

/** 当前修饰键快照（keydown/keyup 维护；PointerFrame 组装时读取） */
export function readModifiers(e: KeyboardEvent | MouseEvent): Modifiers {
  return { alt: e.altKey, shift: e.shiftKey, ctrl: e.ctrlKey || e.metaKey };
}

/**
 * 组装 PointerFrame（引擎管线唯一输入形状，§3.6）。
 *
 * grid（E1/V1 网格吸附数据通道，契约冻结于 PointerFrame.grid）：壳层"网格吸附"
 * UI 开启时传 { gridUv: 步长 }，关闭传 null（缺省=引擎视为无网格行为，向后兼容）。
 * 壳只负责把 UI 设置塞进帧里，网格解算全在引擎 solveGridSnap（铁律 2：壳零位姿计算）。
 */
export function makeFrame(
  pointer: Vec2,
  m: Modifiers,
): PointerFrame {
  // 【2026-11-05 网格吸附删除】grid 字段已从 PointerFrame 契约移除
  return { pointer, modifiers: { alt: m.alt, shift: m.shift, ctrl: m.ctrl } };
}

/**
 * 画布事件坐标 → 设计坐标（当前文档画布 letterbox 逆变换；view 真源随文档画布）。
 * 【2026-11-06 拖拽灵敏度】rect 由调用方缓存传入（resize/启动期刷新一次）——
 * 旧实现每个指针事件都 getBoundingClientRect（强制布局读取），高频拖拽时
 * 每帧多次布局读取是延迟源之一。
 * rect 已含 CSS 缩放；再除视图 scale 加回偏移即设计坐标。
 */
export function eventToDesign(e: MouseEvent, rect: DOMRect, view: ViewTransform): Vec2 {
  // 画布 CSS 尺寸与 rect 一致（canvas 铺满 stage）；物理像素 DPR 由渲染层处理
  const x = (e.clientX - rect.left - view.offsetX) / view.scale;
  const y = (e.clientY - rect.top - view.offsetY) / view.scale;
  return { x, y };
}
