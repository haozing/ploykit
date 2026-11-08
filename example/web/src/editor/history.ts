/**
 * undo/redo 命令栈（docs/07 §5.5"undo 选型=命令模式归壳"+ OQ-5）。
 *
 * 选型说明：§5.5 建议"命令模式以逻辑操作为粒度"，但命令对象若各自实现
 * do/undo 逆操作，盛放传播/批量/跨面等"一因多果"的逆操作极易与引擎演进
 * 脱同步。任务书 D 明确折中：**宿主持栈存 scene 快照序列**（serializeScene
 * 的 scene 深拷贝）——"一次提交型操作 = 一条命令 = 一份操作前快照"，undo
 * = 弹栈恢复。这保留命令模式的"逻辑操作粒度"（入栈点在操作语义边界，见
 * main.ts 各提交点），又让逆操作天然正确（恢复快照即恢复一切派生量）。
 * 位姿计算纪律不破：栈内容是引擎 serializeScene 的产物，壳不自算任何 u,v。
 *
 * OQ-5（一次拖拽=一条命令）：拖拽过程不 push；pointerup 落位成功才 push 一次
 * ——入栈时机在 main.ts 拖拽状态机的 Dropped 边上，本模块只管栈语义。
 */

import { serializeScene, type Scene, type SceneDocument } from './constraints';

/** 栈深上限（任务书 D：50；超深丢最旧） */
export const HISTORY_DEPTH = 50;

/**
 * 历史栈：undoStack[i] = 第 i 次提交型操作"之前"的 scene 深拷贝；
 * redoStack[i] = undo 时被顶出的"之后"状态（重做恢复用）。
 * 快照取 serializeScene(s).scene 的深拷贝（JSON 往返）——与引擎序列化
 * 同一形状，天然剔除缓存字段，且与 loadScene 闭环互证。
 */
export interface History {
  readonly undoStack: readonly Scene[];
  readonly redoStack: readonly Scene[];
  /** 可撤销步数 = undoStack.length；可重做步数 = redoStack.length */
}

/** 空历史（初始态：无任何提交型操作发生过） */
export function emptyHistory(): History {
  return { undoStack: [], redoStack: [] };
}

/** scene 深拷贝（serializeScene → JSON 往返；宿主侧唯一允许的"快照"动作） */
function deepCopyScene(scene: Scene): Scene {
  const doc: SceneDocument = serializeScene(scene);
  return JSON.parse(JSON.stringify(doc.scene)) as Scene;
}

/**
 * 提交型操作入栈（操作发生前调用）：push 当前 scene 快照，清空 redoStack
 * （新操作使重做分支失效，§5.5 命令模式标准语义）；超深丢最旧。
 */
export function pushHistory(h: History, sceneBefore: Scene): History {
  const undoStack = [...h.undoStack, deepCopyScene(sceneBefore)];
  if (undoStack.length > HISTORY_DEPTH) undoStack.shift();
  return { undoStack, redoStack: [] }; // redo 清空：分支已废弃
}

/** 是否可撤销/可重做（状态栏步数显示用） */
export function canUndo(h: History): boolean {
  return h.undoStack.length > 0;
}
export function canRedo(h: History): boolean {
  return h.redoStack.length > 0;
}

/**
 * undo：弹出最近一次操作前快照作为恢复目标；当前 scene 压入 redoStack。
 * 返回 null 表示栈空（不可撤销）。注意恢复方（main.ts）负责静止帧管线校验
 * （铁律：一切 scene 替换都要过引擎断言）。
 */
export function undoHistory(h: History, current: Scene): { history: History; restore: Scene } | null {
  if (h.undoStack.length === 0) return null;
  const undoStack = [...h.undoStack];
  const restore = undoStack.pop()!;
  const redoStack = [...h.redoStack, deepCopyScene(current)];
  return { history: { undoStack, redoStack }, restore };
}

/**
 * redo：弹出 redoStack 栈顶作为恢复目标；当前 scene 压回 undoStack。
 * 返回 null 表示无可重做。
 */
export function redoHistory(h: History, current: Scene): { history: History; restore: Scene } | null {
  if (h.redoStack.length === 0) return null;
  const redoStack = [...h.redoStack];
  const restore = redoStack.pop()!;
  const undoStack = [...h.undoStack, deepCopyScene(current)];
  return { history: { undoStack, redoStack }, restore };
}
