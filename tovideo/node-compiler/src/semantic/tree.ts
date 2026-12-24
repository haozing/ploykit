import type { ChildIntent, GroupIntent, NodeIntent } from '../contract/intent.js';
import { defineOwn, isPlainObject } from '../contract/json.js';

/**
 * Maximum number of nested group levels. A top-level group is level 1; a
 * group at level 9 is rejected. Matches `MAX_NODE_DEPTH` so layout and
 * black-box nesting have one order of magnitude.
 */
export const MAX_GROUP_DEPTH = 8;

/**
 * Maximum number of children across every container in one intent. Groups
 * multiply the linear child list, so the whole tree gets one explicit cap.
 */
export const MAX_INTENT_CHILDREN = 512;

/** One child encountered in pre-order, with the container it belongs to. */
export interface WalkEntry {
  child: ChildIntent;
  /** Exact JSON path, e.g. `$.children[0].children[1]`. */
  path: string;
  /** Owning group id; null for a top-level child. */
  parentId: string | null;
  /** Index inside its own container. */
  index: number;
  /** Container level: top-level children are depth 1. */
  depth: number;
  /** Monotonic pre-order index; drives "resolved earlier" checks. */
  preOrder: number;
}

export interface DuplicateId {
  id: string;
  /** Every path that declared the id, in pre-order. */
  paths: string[];
}

export interface TreeIndex {
  entries: WalkEntry[];
  /** First declaration wins; duplicates are reported separately. */
  byId: Map<string, WalkEntry>;
  parentOf: Record<string, string | null>;
  /** Container id (`''` for the root) -> child ids in declaration order. */
  childOrderOf: Record<string, string[]>;
  duplicateIds: DuplicateId[];
  /** Number of children across all containers. */
  total: number;
  maxDepth: number;
}

function childrenOf(intent: NodeIntent): unknown[] {
  return Array.isArray(intent.children) ? (intent.children as unknown[]) : [];
}

function isGroupLike(value: unknown): value is GroupIntent {
  return isPlainObject(value) && value.type === 'group';
}

function idOf(value: unknown): string | undefined {
  if (!isPlainObject(value)) return undefined;
  const id = value.id;
  return typeof id === 'string' ? id : undefined;
}

/**
 * Walks the intent in pre-order without validating it. Malformed children are
 * still yielded (validation reports them) but recursion only continues into a
 * group-like object whose `children` is an array.
 */
export function walkChildren(intent: NodeIntent): WalkEntry[] {
  const entries: WalkEntry[] = [];
  let preOrder = 0;

  const visit = (children: unknown[], parentId: string | null, depth: number, prefix: string): void => {
    children.forEach((raw, index) => {
      const path = `${prefix}[${index}]`;
      entries.push({
        child: raw as ChildIntent,
        path,
        parentId,
        index,
        depth,
        preOrder: preOrder += 1,
      });
      if (isGroupLike(raw) && Array.isArray(raw.children)) {
        visit(raw.children, idOf(raw) ?? null, depth + 1, `${path}.children`);
      }
    });
  };

  visit(childrenOf(intent), null, 1, '$.children');
  return entries;
}

/** Builds the flat id/order/parent index every later semantic stage uses. */
export function indexTree(intent: NodeIntent): TreeIndex {
  const entries = walkChildren(intent);
  const byId = new Map<string, WalkEntry>();
  // Null-prototype maps: ids come from untrusted intents and may collide with
  // Object.prototype names (`constructor`, `__proto__`, ...).
  const parentOf = Object.create(null) as Record<string, string | null>;
  const childOrderOf = Object.create(null) as Record<string, string[]>;
  defineOwn(childOrderOf, '', []);
  const duplicatePaths = new Map<string, string[]>();
  let maxDepth = 0;

  for (const entry of entries) {
    maxDepth = Math.max(maxDepth, entry.depth);
    const id = idOf(entry.child);
    if (id === undefined) continue;

    const existing = byId.get(id);
    if (existing !== undefined) {
      const paths = duplicatePaths.get(id) ?? [existing.path];
      paths.push(entry.path);
      duplicatePaths.set(id, paths);
    } else {
      byId.set(id, entry);
      defineOwn(parentOf, id, entry.parentId);
    }

    const containerKey = entry.parentId ?? '';
    let order = childOrderOf[containerKey];
    if (order === undefined) {
      order = [];
      defineOwn(childOrderOf, containerKey, order);
    }
    order.push(id);
  }

  return {
    entries,
    byId,
    parentOf,
    childOrderOf,
    duplicateIds: [...duplicatePaths.entries()].map(([id, paths]) => ({ id, paths })),
    total: entries.length,
    maxDepth,
  };
}

function hasAncestor(index: TreeIndex, entry: WalkEntry, groupId: string): boolean {
  let parent = entry.parentId;
  while (parent !== null) {
    if (parent === groupId) return true;
    parent = index.parentOf[parent] ?? null;
  }
  return false;
}

/**
 * Non-group descendant ids of a group, in pre-order. Used to expand a group
 * motion target into per-leaf targets without introducing a group scene node.
 */
export function leafIdsOf(index: TreeIndex, groupId: string): string[] {
  const ids: string[] = [];
  for (const entry of index.entries) {
    if (!isPlainObject(entry.child) || entry.child.type === 'group') continue;
    if (!hasAncestor(index, entry, groupId)) continue;
    const id = idOf(entry.child);
    if (id !== undefined) ids.push(id);
  }
  return ids;
}
