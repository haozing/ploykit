import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import { matchesEventPattern } from '../contract/boundary.js';
import type { ChildIntent, MotionIntent, NodeIntent, PlacementIntent } from '../contract/intent.js';
import type { MotionPresetName } from '../contract/motion.js';
import type { NodeDefinitionRegistry } from '../scene/definitions.js';
import type { TreeIndex, WalkEntry } from './tree.js';
import { indexTree } from './tree.js';

export interface EventAlias {
  kind: 'window' | 'instant' | 'instance';
  id: string;
  /** Named public event for kind `instance`; defaults to `enter`. */
  event?: string;
}

export interface EventAlias {
  kind: 'window' | 'instant' | 'instance';
  id: string;
}

export interface MotionBinding {
  index: number;
  id: string;
  preset: MotionPresetName;
  targets: string[];
  /** Window id this motion's timing budget lives in. */
  windowId: string;
  /** Event aliases this motion publishes, e.g. `a.enter` or `flow.draw`. */
  eventKeys: { key: string; targetIndex: number }[];
  intent: MotionIntent;
}

export interface IntentIndex {
  childIds: Set<string>;
  relationIds: Set<string>;
  windowIds: Set<string>;
  instantIds: Set<string>;
  motions: MotionBinding[];
  /**
   * Maps public event keys (`a.enter`) to the window/instant that publishes
   * them. Built before reference checking so `a.enter.end` resolves.
   */
  eventAliases: Map<string, EventAlias>;
  /** Pre-order tree of every container; groups are not scene nodes. */
  tree: TreeIndex;
}

export interface ReferenceResult {
  diagnostics: Diagnostic[];
  index: IntentIndex;
}

function eventNameForMotion(motion: MotionIntent): string {
  return motion.preset === 'draw' ? 'draw' : 'enter';
}

function motionWindowId(id: string): string {
  return `motion.${id}`;
}

function isGroup(entry: WalkEntry): boolean {
  return entry.child.type === 'group';
}

function hasPlace(child: ChildIntent): boolean {
  return 'place' in child && child.place !== undefined;
}

function flowEntryIds(index: TreeIndex, containerId: string | null): string[] {
  const order = index.childOrderOf[containerId ?? ''] ?? [];
  const ids: string[] = [];
  for (const id of order) {
    const entry = index.byId.get(id);
    if (entry === undefined) continue;
    if (entry.child.type === 'path') continue;
    if (hasPlace(entry.child)) continue;
    ids.push(id);
  }
  return ids;
}

function placementDiagnostic(
  code: string,
  path: string,
  message: string,
  ref?: string,
): Diagnostic {
  return diagnostic({
    code,
    phase: 'layout',
    path,
    message,
    ...(ref !== undefined ? { ref } : {}),
  });
}

/**
 * `place.between` is flow-only and must reference two adjacent flow items in
 * the item's own container, both resolved earlier in pre-order. Everything
 * else is an ambiguity the compiler refuses to guess through.
 */
function checkBetween(
  entry: WalkEntry,
  between: PlacementIntent['between'],
  tree: TreeIndex,
  diagnostics: Diagnostic[],
): void {
  if (between === undefined) return;
  const [firstId, secondId] = between;
  const endpoints = [
    { id: firstId, index: 0 },
    { id: secondId, index: 1 },
  ] as const;

  for (const endpoint of endpoints) {
    const target = tree.byId.get(endpoint.id);
    if (target === undefined) {
      diagnostics.push(placementDiagnostic(
        'UNKNOWN_REFERENCE',
        `${entry.path}.place.between[${endpoint.index}]`,
        `between reference "${endpoint.id}" does not exist.`,
        endpoint.id,
      ));
      continue;
    }
    if (target.preOrder >= entry.preOrder) {
      diagnostics.push(placementDiagnostic(
        'PLACEMENT_ORDER_INVALID',
        `${entry.path}.place.between[${endpoint.index}]`,
        `between reference "${endpoint.id}" must be declared before "${(entry.child as { id: string }).id}".`,
        endpoint.id,
      ));
    }
    if ((target.parentId ?? '') !== (entry.parentId ?? '')) {
      diagnostics.push(placementDiagnostic(
        'PLACE_BETWEEN_CROSS_CONTAINER',
        `${entry.path}.place.between[${endpoint.index}]`,
        `between reference "${endpoint.id}" is not a sibling in the same container.`,
        endpoint.id,
      ));
    }
    if (target.child.type === 'path' || hasPlace(target.child)) {
      diagnostics.push(placementDiagnostic(
        'PLACE_BETWEEN_ENDPOINT_NOT_FLOW',
        `${entry.path}.place.between[${endpoint.index}]`,
        `between reference "${endpoint.id}" is not a flow item.`,
        endpoint.id,
      ));
    }
  }

  const first = tree.byId.get(firstId);
  const second = tree.byId.get(secondId);
  if (first === undefined || second === undefined) return;
  if (first.child.type === 'path' || second.child.type === 'path') return;
  if (hasPlace(first.child) || hasPlace(second.child)) return;
  if ((first.parentId ?? '') !== (entry.parentId ?? '') || (second.parentId ?? '') !== (entry.parentId ?? '')) return;

  const flow = flowEntryIds(tree, entry.parentId);
  const firstIndex = flow.indexOf(firstId);
  const secondIndex = flow.indexOf(secondId);
  if (firstIndex < 0 || secondIndex < 0) return;
  if (Math.abs(firstIndex - secondIndex) !== 1) {
    diagnostics.push(placementDiagnostic(
      'PLACE_BETWEEN_NOT_ADJACENT',
      `${entry.path}.place.between`,
      'between references two flow siblings that are not adjacent; another child occupies the gap.',
    ));
  }
}

/**
 * Validates node-local references and builds the event alias table. It never
 * looks outside this node: cross-node references are a boundary violation.
 */
export function validateReferences(
  intent: NodeIntent,
  definitions?: NodeDefinitionRegistry,
): ReferenceResult {
  const diagnostics: Diagnostic[] = [];
  const relationIds = new Set<string>();
  const windowIds = new Set<string>();
  const instantIds = new Set<string>();
  const tree = indexTree(intent);

  const duplicate = (code: string, path: string, message: string): void => {
    diagnostics.push(diagnostic({ code, phase: 'intent', path, message }));
  };

  for (const duplicated of tree.duplicateIds) {
    for (const duplicatePath of duplicated.paths.slice(1)) {
      duplicate('DUPLICATE_ID', `${duplicatePath}.id`, `Duplicate child id "${duplicated.id}".`);
    }
  }

  // Placement targets must be resolved before the child: pre-order guarantees
  // ancestors come first (a group frame exists before its children) and every
  // descendant comes later.
  for (const entry of tree.entries) {
    const place = 'place' in entry.child ? entry.child.place : undefined;
    if (place === undefined) continue;
    if (place.within !== undefined) {
      const target = tree.byId.get(place.within);
      if (target === undefined) {
        diagnostics.push(diagnostic({
          code: 'PLACEMENT_REF_UNKNOWN',
          phase: 'layout',
          path: `${entry.path}.place.within`,
          message: `Placement target "${place.within}" does not exist.`,
          ref: place.within,
        }));
      } else if (target.preOrder >= entry.preOrder) {
        diagnostics.push(diagnostic({
          code: 'PLACEMENT_ORDER_INVALID',
          phase: 'layout',
          path: `${entry.path}.place.within`,
          message: `Placement target "${place.within}" must be declared before "${(entry.child as { id: string }).id}".`,
          ref: place.within,
        }));
      }
    }
    if (place.near !== undefined) {
      const target = tree.byId.get(place.near);
      if (target === undefined) {
        diagnostics.push(diagnostic({
          code: 'PLACEMENT_REF_UNKNOWN',
          phase: 'layout',
          path: `${entry.path}.place.near`,
          message: `Placement target "${place.near}" does not exist.`,
          ref: place.near,
        }));
      } else if (target.preOrder >= entry.preOrder || target.parentId !== entry.parentId) {
        diagnostics.push(diagnostic({
          code: 'PLACEMENT_ORDER_INVALID',
          phase: 'layout',
          path: `${entry.path}.place.near`,
          message: `Near target "${place.near}" must be an earlier sibling in the same container.`,
          ref: place.near,
        }));
      }
    }
    checkBetween(entry, place.between, tree, diagnostics);
  }

  for (const [index, relation] of (intent.relations ?? []).entries()) {
    if (relationIds.has(relation.id)) duplicate('DUPLICATE_ID', `$.relations[${index}].id`, `Duplicate relation id "${relation.id}".`);
    if (tree.byId.has(relation.id)) duplicate('DUPLICATE_ID', `$.relations[${index}].id`, `Relation id "${relation.id}" collides with a child id.`);
    relationIds.add(relation.id);
  }

  const motionBindings: MotionBinding[] = [];
  const seenMotionIds = new Set<string>();
  const instanceIds = new Set<string>();
  const groupIds = new Set<string>();
  for (const entry of tree.entries) {
    if (entry.child.type === 'node-instance') instanceIds.add(entry.child.id);
    if (isGroup(entry)) groupIds.add((entry.child as { id: string }).id);
  }
  for (const [index, motion] of (intent.motions ?? []).entries()) {
    const id = motion.id ?? `motion-${index + 1}`;
    if (seenMotionIds.has(id)) duplicate('DUPLICATE_ID', `$.motions[${index}].id`, `Duplicate motion id "${id}".`);
    seenMotionIds.add(id);
    const targets = typeof motion.target === 'string' ? [motion.target] : motion.target;
    // A parent-level fade-in on an instance or a group is a container opacity
    // request. Instances publish their own `enter`; groups publish no event at
    // all, so neither may shadow or invent one here.
    const eventKeys = targets
      .map((target, targetIndex) => ({ target, targetIndex }))
      .filter(({ target }) => !((instanceIds.has(target) || groupIds.has(target)) && motion.preset === 'fade-in'))
      .map(({ target, targetIndex }) => ({
        key: `${target}.${eventNameForMotion(motion)}`,
        targetIndex,
      }));
    motionBindings.push({
      index,
      id,
      preset: motion.preset,
      targets,
      windowId: motion.window ?? motionWindowId(id),
      eventKeys,
      intent: motion,
    });
  }

  for (const [index, window] of (intent.timeline?.windows ?? []).entries()) {
    if (windowIds.has(window.id) || instantIds.has(window.id)) {
      duplicate('DUPLICATE_TEMPORAL_ID', `$.timeline.windows[${index}].id`, `Duplicate temporal id "${window.id}".`);
    }
    windowIds.add(window.id);
  }
  for (const [index, instant] of (intent.timeline?.instants ?? []).entries()) {
    if (windowIds.has(instant.id) || instantIds.has(instant.id)) {
      duplicate('DUPLICATE_TEMPORAL_ID', `$.timeline.instants[${index}].id`, `Duplicate temporal id "${instant.id}".`);
    }
    instantIds.add(instant.id);
  }

  const eventAliases = new Map<string, EventAlias>();
  for (const binding of motionBindings) {
    if (binding.intent.window !== undefined) {
      if (!windowIds.has(binding.intent.window)) {
        diagnostics.push(diagnostic({
          code: 'UNKNOWN_REFERENCE',
          phase: 'intent',
          path: `$.motions[${binding.index}].window`,
          message: `Motion window "${binding.intent.window}" is not declared in the timeline.`,
        }));
      }
    }
    for (const { key: eventKey, targetIndex } of binding.eventKeys) {
      const existing = eventAliases.get(eventKey);
      if (existing) {
        duplicate('DUPLICATE_EVENT', `$.motions[${binding.index}].target[${targetIndex}]`, `Event "${eventKey}" is published by more than one motion.`);
        continue;
      }
      eventAliases.set(eventKey, { kind: 'window', id: binding.windowId });
    }
    for (const [targetIndex, target] of binding.targets.entries()) {
      if (!tree.byId.has(target) && !relationIds.has(target)) {
        diagnostics.push(diagnostic({
          code: 'UNKNOWN_REFERENCE',
          phase: 'intent',
          path: `$.motions[${binding.index}].target[${targetIndex}]`,
          message: `Motion target "${target}" does not exist.`,
          ref: target,
        }));
      }
    }
  }

  // Every non-container child gets a default instantaneous `enter` event at
  // frame 0 so `after(a.enter)` is meaningful without an entrance motion.
  // Groups intentionally publish no event: a group is not a scene object.
  for (const entry of tree.entries) {
    if (entry.child.type === 'node-instance' || entry.child.type === 'group') continue;
    const child = entry.child as { id: string };
    const eventKey = `${child.id}.enter`;
    if (eventAliases.has(eventKey)) continue;
    const instantId = `event.${child.id}.enter`;
    instantIds.add(instantId);
    eventAliases.set(eventKey, { kind: 'instant', id: instantId });
  }

  // Instances publish every event their definition declares, taken from the
  // child artifact boundary and shifted by the instance frame offset after
  // child compile.
  const instancePatterns: Array<{ id: string; patterns: readonly string[] }> = [];
  for (const entry of tree.entries) {
    if (entry.child.type !== 'node-instance') continue;
    const child = entry.child as { id: string; definition: string };
    let events: readonly string[] = ['enter'];
    let patterns: readonly string[] = [];
    try {
      const definition = definitions?.get(child.definition);
      if (definition !== undefined) {
        events = definition.boundary.events;
        patterns = definition.boundary.eventPatterns ?? [];
      }
    } catch {
      // The definition-missing diagnostic is produced elsewhere; keep the
      // anchor event available for reference checking.
    }
    for (const event of events) {
      const eventKey = `${child.id}.${event}`;
      if (eventAliases.has(eventKey)) continue;
      eventAliases.set(eventKey, { kind: 'instance', id: child.id, event });
    }
    for (const pattern of patterns) {
      const eventKey = `${child.id}.${pattern}`;
      if (!eventAliases.has(eventKey)) {
        eventAliases.set(eventKey, { kind: 'instance', id: child.id, event: pattern });
      }
    }
    if (patterns.length > 0) instancePatterns.push({ id: child.id, patterns });
  }

  const resolveEventAlias = (name: string): EventAlias | undefined => {
    const direct = eventAliases.get(name);
    if (direct !== undefined) return direct;
    for (const { id, patterns } of instancePatterns) {
      const prefix = `${id}.`;
      if (!name.startsWith(prefix)) continue;
      const event = name.slice(prefix.length);
      for (const pattern of patterns) {
        if (!matchesEventPattern(pattern, event)) continue;
        const alias: EventAlias = { kind: 'instance', id, event };
        eventAliases.set(name, alias);
        return alias;
      }
    }
    return undefined;
  };

  const isKnownBase = (name: string): boolean => windowIds.has(name)
    || instantIds.has(name)
    || resolveEventAlias(name) !== undefined;

  const checkRef = (ref: unknown, path: string, depth = 0): void => {
    if (depth > 32) return;
    if (typeof ref === 'number') return;
    if (typeof ref === 'string') {
      if (ref === 'start') return;
      if (isKnownBase(ref)) return;
      for (const suffix of ['.start', '.end']) {
        if (ref.endsWith(suffix)) {
          const base = ref.slice(0, -suffix.length);
          if (isKnownBase(base)) return;
        }
      }
      diagnostics.push(diagnostic({
        code: 'UNKNOWN_REFERENCE',
        phase: 'intent',
        path,
        message: `Unknown temporal reference "${ref}".`,
        ref,
      }));
      return;
    }
    if (ref !== null && typeof ref === 'object') {
      const value = ref as Record<string, unknown>;
      if (Array.isArray(value.refs)) {
        value.refs.forEach((item, index) => checkRef(item, `${path}.refs[${index}]`, depth + 1));
        return;
      }
      if ('base' in value) checkRef(value.base, `${path}.base`, depth + 1);
    }
  };

  for (const [index, relation] of (intent.relations ?? []).entries()) {
    for (const side of ['from', 'to', 'target'] as const) {
      const endpoint = relation[side];
      if (endpoint === undefined) continue;
      if (!tree.byId.has(endpoint.ref)) {
        diagnostics.push(diagnostic({
          code: 'UNKNOWN_REFERENCE',
          phase: 'intent',
          path: `$.relations[${index}].${side}.ref`,
          message: `Relation endpoint "${endpoint.ref}" does not exist.`,
          ref: endpoint.ref,
        }));
      }
    }
  }

  for (const binding of motionBindings) {
    for (const key of ['after', 'with'] as const) {
      const refs = binding.intent[key] ?? [];
      refs.forEach((ref, refIndex) => checkRef(ref, `$.motions[${binding.index}].${key}[${refIndex}]`));
    }
    if (binding.intent.window !== undefined) {
      if (binding.intent.after !== undefined || binding.intent.with !== undefined || binding.intent.duration !== undefined) {
        diagnostics.push(diagnostic({
          code: 'MOTION_AMBIGUOUS_TIMING',
          phase: 'intent',
          path: `$.motions[${binding.index}]`,
          message: 'A motion with an explicit window cannot also declare after/with/duration.',
        }));
      }
    }
    if (binding.preset === 'draw') {
      for (const [targetIndex, target] of binding.targets.entries()) {
        if (!relationIds.has(target)) {
          diagnostics.push(diagnostic({
            code: 'MOTION_TARGET_KIND',
            phase: 'intent',
            path: `$.motions[${binding.index}].target[${targetIndex}]`,
            message: `The draw preset targets relations, but "${target}" is not a relation.`,
            ref: target,
          }));
        }
      }
    }
    if (binding.preset === 'fade-in') {
      for (const [targetIndex, target] of binding.targets.entries()) {
        if (!tree.byId.has(target)) {
          diagnostics.push(diagnostic({
            code: 'MOTION_TARGET_KIND',
            phase: 'intent',
            path: `$.motions[${binding.index}].target[${targetIndex}]`,
            message: `The fade-in preset targets elements, but "${target}" is not an element.`,
            ref: target,
          }));
        }
      }
    }
  }

  for (const [index, window] of (intent.timeline?.windows ?? []).entries()) {
    for (const key of ['from', 'until'] as const) {
      const ref = window[key];
      if (ref !== undefined) checkRef(ref, `$.timeline.windows[${index}].${key}`);
    }
    if (window.for !== undefined && typeof window.for === 'object') {
      if ('motion' in window.for && !seenMotionIds.has(window.for.motion)) {
        diagnostics.push(diagnostic({
          code: 'UNKNOWN_REFERENCE',
          phase: 'intent',
          path: `$.timeline.windows[${index}].for.motion`,
          message: `Unknown motion "${window.for.motion}".`,
          ref: window.for.motion,
        }));
      }
      if ('extent' in window.for) {
        const declared = new Set((intent.timeline?.extents ?? []).map((extent) => extent.id));
        if (!declared.has(window.for.extent)) {
          diagnostics.push(diagnostic({
            code: 'UNKNOWN_REFERENCE',
            phase: 'intent',
            path: `$.timeline.windows[${index}].for.extent`,
            message: `Unknown extent "${window.for.extent}".`,
            ref: window.for.extent,
          }));
        }
      }
    }
  }
  for (const [index, instant] of (intent.timeline?.instants ?? []).entries()) {
    checkRef(instant.at, `$.timeline.instants[${index}].at`);
  }
  if (intent.timeline?.end !== undefined && typeof intent.timeline.end === 'object') {
    intent.timeline.end.refs.forEach((ref, index) => checkRef(ref, `$.timeline.end.refs[${index}]`));
  }

  return {
    diagnostics,
    index: {
      childIds: new Set(tree.byId.keys()),
      relationIds,
      windowIds,
      instantIds,
      motions: motionBindings,
      eventAliases,
      tree,
    },
  };
}
