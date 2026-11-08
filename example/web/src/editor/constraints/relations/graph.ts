/** 单向约束传播图（docs/07 §4.6/§5.5）。owner: A5
 *  【精简 2026-11-05·刀3】组合（connector）边已整删——传播图只剩 placement 盛放边。
 *  【精简 2026-11-05·盛放拆除】placement 边（唯一边来源）随盛放机制整体拆除
 *  （用户裁决：人工放置不需要盛放——"杯子放桌上"由用户手动拖+置顶层级覆盖）：
 *  - buildPropagationGraph 简化为**恒空图**（节点=items 出现序、零边、无环）；
 *  - propagate 简化为**恒等实现**（恒返回空更新表——无边即无下游可传播）；
 *  - removeSubtree 简化为**单件删除**（物品删除=单件删除，无盛放后代闭包）。
 *  文件与调用点保留（run.ts 管线⑥结构不动）；types.ts 的 PropagationGraph
 *  edges 契约形状（恒空数组）保留。 */
import type { PropagationGraph, Scene, SceneItem } from '../types';

/* ==================== buildPropagationGraph ==================== */

/**
 * 构建传播图（仅拓扑变更时调用，每帧不重建，§4.6）：
 * 盛放拆除后无任何边来源 → 恒空图：topoOrder = items 出现序（零入度全集）、
 * edges 恒空、error 恒 null（零边不可能成环，环检测随边来源一并退役）。
 * 确定性：同输入同输出（§2.6）。
 */
export function buildPropagationGraph(
  scene: Scene,
): PropagationGraph & { error: { cycle: readonly string[] } | null } {
  return { topoOrder: scene.items.map((it) => it.id), edges: [], error: null };
}

/* ==================== propagate ==================== */

/**
 * 拓扑序单向传播（管线阶段⑥）：盛放拆除后传播图恒空 → 无下游可点亮脏标记，
 * 恒返回空更新表（调用方写回为无操作）。签名保持 §3.6 三参契约不变（run.ts
 * 调用点不动）；返回 ReadonlyMap<string, SceneItem> 与历史形状一致（空表）。
 */
export function propagate(
  _g: PropagationGraph,
  _scene: Scene,
  _movedIds: readonly string[],
): ReadonlyMap<string, SceneItem> {
  return new Map<string, SceneItem>();
}

/* ==================== removeSubtree ==================== */

/**
 * 原子删除（OQ-3 决策 (b)：引擎只保证原子性与数据返回，UI/回收站面板归宿主）：
 * 盛放拆除后删除传播语义消失——物品删除=单件删除，removed 恒为 [rootId]。
 * 返回移除后的新 Scene 与被移除物品列表（reason='user-delete' 由宿主入 RecycleBin）。
 */
export function removeSubtree(
  scene: Scene,
  rootId: string,
): { scene: Scene; removed: readonly SceneItem[] } {
  if (!scene.items.some((it) => it.id === rootId)) {
    // fail-fast：删除不存在的物品是调用方 bug；抛错且不产生任何中间态（事务性，§5.5）
    throw new Error(`removeSubtree: rootId '${rootId}' 不在 scene.items 中`);
  }
  // 原子移除：一次性构造全新 Scene（浅共享其余字段——本函数对它们只读不改，
  // 不可变性由"不写入"保证）。removed 按原 items 序（宿主按此序入回收站可还原
  // 删除时的视觉顺序）。
  const removed = scene.items.filter((it) => it.id === rootId);
  const next: Scene = {
    ...scene, // recycleBin 不动：入站/恢复归宿主（OQ-3(b)，保持内核纯净）
    items: scene.items.filter((it) => it.id !== rootId),
  };
  return { scene: next, removed };
}
