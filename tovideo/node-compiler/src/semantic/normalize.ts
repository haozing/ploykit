import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import type {
  ChildIntent,
  GroupIntent,
  GroupLayoutIntent,
  NodeIntent,
  NodePublicationIntent,
  PrimitiveElementIntent,
  RelationIntent,
  RelationLabelIntent,
  TextIntent,
} from '../contract/intent.js';
import type {
  ElementContent,
  ElementStyle,
  NodeSpec,
  RelationLabelSpec,
  SpecElement,
  SpecGroup,
  SpecGroupLayout,
  SpecInstance,
  SpecLayout,
  SpecMotion,
  SpecRelation,
} from '../contract/node.js';
import type { RelationRenderSpec } from '../contract/relation-render.js';
import type { JsonObject } from '../contract/json.js';
import type { SpatialFrame } from '../contract/spatial.js';
import type { MotionMood, StyleRef } from '../contract/style.js';
import { DEFAULT_GROUP_LAYOUT, DEFAULT_LAYOUT } from '../contract/style.js';
import type {
  InstantIntent,
  TemporalRef,
  TimelineEndIntent,
  WindowDuration,
  WindowIntent,
} from '../contract/temporal.js';
import { NODE_SPEC_VERSION } from '../contract/version.js';
import type { NodeDefinition, NodeDefinitionRegistry } from '../scene/definitions.js';
import type { EventAlias, IntentIndex } from './references.js';
import { leafIdsOf } from './tree.js';

export interface NormalizeInput {
  intent: NodeIntent;
  index: IntentIndex;
  definition: NodeDefinition;
  definitions: NodeDefinitionRegistry;
  style: StyleRef;
  motionMood: MotionMood;
  /** Fallback definition name for slot contents that name none. */
  defaultDefinition?: string;
  /** Agent-provided slot contents, keyed by placeholder name. */
  slotContents?: Record<string, NodeIntent>;
}

export interface NormalizeResult {
  spec: NodeSpec;
  diagnostics: Diagnostic[];
}

function aliasRef(alias: EventAlias, boundary: 'start' | 'end'): string {
  if (alias.kind === 'instant') return alias.id;
  if (alias.kind === 'instance') {
    return `instance.${alias.id}.${alias.event ?? 'enter'}.${boundary}`;
  }
  return `${alias.id}.${boundary}`;
}

/**
 * Translates a public timing reference into a timeline reference.
 * `a.enter` + boundary `end` becomes `motion.<id>.end`; a bare window/instant
 * name stays as-is.
 */
function translateRef(ref: string, index: IntentIndex, boundary: 'start' | 'end'): TemporalRef {
  if (ref === 'start') return ref;
  if (index.windowIds.has(ref) || index.instantIds.has(ref)) return ref;

  const bareAlias = index.eventAliases.get(ref);
  if (bareAlias) return aliasRef(bareAlias, boundary);

  for (const suffix of ['.start', '.end'] as const) {
    if (!ref.endsWith(suffix)) continue;
    const base = ref.slice(0, -suffix.length);
    const explicitBoundary = suffix === '.start' ? 'start' : 'end';
    const alias = index.eventAliases.get(base);
    if (alias) return aliasRef(alias, explicitBoundary);
    if (index.windowIds.has(base) || index.instantIds.has(base)) return ref;
  }
  return ref;
}

function translateDeep(ref: TemporalRef, index: IntentIndex, boundary: 'start' | 'end'): TemporalRef {
  if (typeof ref === 'number') return ref;
  if (typeof ref === 'string') return translateRef(ref, index, boundary);
  if ('op' in ref) {
    return { op: ref.op, refs: ref.refs.map((item) => translateDeep(item, index, boundary)) };
  }
  return {
    base: translateDeep(ref.base, index, boundary),
    ...(ref.offsetFrames !== undefined ? { offsetFrames: ref.offsetFrames } : {}),
  };
}

function elementStyleFrom(child: ChildIntent): ElementStyle {
  if (child.type === 'path') {
    return {
      ...(child.fill !== undefined ? { fill: child.fill } : {}),
      ...(child.stroke !== undefined ? { stroke: child.stroke } : {}),
      ...(child.strokeWidth !== undefined ? { strokeWidth: child.strokeWidth } : {}),
    };
  }
  const style: ElementStyle = {};
  if ('fill' in child && child.fill !== undefined) style.fill = child.fill;
  if ('stroke' in child && child.stroke !== undefined) style.stroke = child.stroke;
  if ('strokeWidth' in child && child.strokeWidth !== undefined) style.strokeWidth = child.strokeWidth;
  if (child.type === 'rect' && child.radius !== undefined) style.radius = child.radius;
  if (child.type === 'text') {
    if (child.textStyle !== undefined) style.textStyle = child.textStyle;
    if (child.align !== undefined) style.align = child.align;
  }
  return style;
}

function elementContentFrom(child: ChildIntent): ElementContent | undefined {
  switch (child.type) {
    case 'text':
      return { type: 'text', text: child.text };
    case 'image':
      return { type: 'image', asset: child.asset, fit: child.fit ?? 'contain' };
    case 'video':
      return { type: 'video', asset: child.asset, fit: child.fit ?? 'contain' };
    case 'shape':
      return { type: 'shape', shape: child.shape, inputs: child.inputs ?? {} };
    case 'path':
      return { type: 'path', points: child.points.map((point) => ({ x: point.x, y: point.y })), closed: child.closed ?? false };
    default:
      return undefined;
  }
}

function normalizedLayout(intent: NodeIntent): SpecLayout {
  const requested = intent.layout;
  if (requested === undefined) {
    return { ...DEFAULT_LAYOUT };
  }
  return {
    mode: requested.mode,
    direction: requested.direction ?? DEFAULT_LAYOUT.direction,
    gap: requested.gap ?? DEFAULT_LAYOUT.gap,
    padding: requested.padding ?? DEFAULT_LAYOUT.padding,
    align: requested.align ?? DEFAULT_LAYOUT.align,
    justify: requested.justify ?? DEFAULT_LAYOUT.justify,
  };
}

function normalizedGroupLayout(requested: GroupLayoutIntent | undefined): SpecGroupLayout {
  return {
    mode: 'flow',
    direction: requested?.direction ?? DEFAULT_GROUP_LAYOUT.direction,
    gap: requested?.gap ?? DEFAULT_GROUP_LAYOUT.gap,
    padding: requested?.padding ?? DEFAULT_GROUP_LAYOUT.padding,
    align: requested?.align ?? DEFAULT_GROUP_LAYOUT.align,
    justify: requested?.justify ?? DEFAULT_GROUP_LAYOUT.justify,
  };
}

function copiedPlace(child: ChildIntent): SpecElement['place'] {
  if (!('place' in child) || child.place === undefined) return undefined;
  const place = child.place;
  return {
    ...place,
    ...(place.offset !== undefined ? { offset: { ...place.offset } } : {}),
    ...(place.between !== undefined ? { between: [place.between[0], place.between[1]] as [string, string] } : {}),
  };
}

function copiedFrame(child: ChildIntent): SpatialFrame | undefined {
  if (!('frame' in child) || child.frame === undefined) return undefined;
  return { x: child.frame.x, y: child.frame.y, width: child.frame.width, height: child.frame.height };
}

function normalizeElement(child: PrimitiveElementIntent, diagnostics: Diagnostic[], path: string): SpecElement | undefined {
  const role = child.role ?? 'data';
  const style = elementStyleFrom(child);
  const content = elementContentFrom(child);

  if (child.type === 'path') {
    return {
      id: child.id,
      kind: 'path',
      role,
      size: 'auto',
      ...(content !== undefined ? { content } : {}),
      style,
    };
  }

  const size = child.size ?? 'auto';
  const place = copiedPlace(child);
  const frame = copiedFrame(child);

  if (child.type === 'text') {
    const text = child as TextIntent;
    if (text.text.trim().length === 0) {
      diagnostics.push(diagnostic({
        code: 'TEXT_EMPTY',
        phase: 'intent',
        path: `${path}.text`,
        message: 'Text content is empty.',
        severity: 'warning',
      }));
    }
  }

  return {
    id: child.id,
    kind: child.type,
    role,
    size,
    ...(place !== undefined ? { place } : {}),
    ...(frame !== undefined ? { frame } : {}),
    ...(content !== undefined ? { content } : {}),
    style,
    ...(child.span !== undefined ? { span: child.span } : {}),
  };
}

function normalizeGroup(group: GroupIntent, childIds: string[]): SpecGroup {
  const place = copiedPlace(group);
  const frame = copiedFrame(group);
  return {
    id: group.id,
    role: group.role ?? 'decoration',
    size: group.size ?? 'auto',
    ...(place !== undefined ? { place } : {}),
    ...(frame !== undefined ? { frame } : {}),
    layout: normalizedGroupLayout(group.layout),
    ...(group.span !== undefined ? { span: group.span } : {}),
    childIds: [...childIds],
  };
}

function normalizeLabel(label: RelationLabelIntent | undefined): RelationLabelSpec | undefined {
  if (label === undefined) return undefined;
  return {
    text: label.text,
    textStyle: label.textStyle ?? 'label',
    align: label.align ?? 'center',
    side: label.side ?? 'auto',
  };
}

function normalizeRelationRender(render: RelationIntent['render']): RelationRenderSpec {
  return {
    strokePattern: render?.strokePattern ?? 'solid',
    markerEnd: render?.markerEnd ?? 'none',
    crossing: render?.crossing ?? 'avoid',
  };
}

function normalizeRelation(relation: RelationIntent): SpecRelation {
  const anchor = (value: string | undefined): string => value ?? 'auto';
  const explicitLabel = normalizeLabel(relation.label);
  const label = explicitLabel ?? (relation.text !== undefined
    ? { text: relation.text, textStyle: 'label' as const, align: 'start' as const, side: 'auto' as const }
    : undefined);
  const source = relation.from ?? relation.target ?? { ref: '' };
  const destination = relation.to ?? relation.target ?? relation.from ?? { ref: '' };
  return {
    id: relation.id,
    kind: relation.type,
    algorithm: relation.algorithm ?? relation.type,
    from: { ref: source.ref, anchor: anchor(source.anchor) },
    to: { ref: destination.ref, anchor: anchor(destination.anchor) },
    ...(relation.target !== undefined
      ? { target: { ref: relation.target.ref, anchor: anchor(relation.target.anchor) } }
      : {}),
    ...(relation.text !== undefined ? { text: relation.text } : {}),
    ...(relation.preferred !== undefined ? { preferred: relation.preferred } : {}),
    ...(relation.shape !== undefined ? { shape: relation.shape } : {}),
    avoidImportant: (relation.avoid ?? 'important-content') === 'important-content',
    avoidFrames: (relation.avoidFrames ?? []).map((frame) => ({
      x: frame.x,
      y: frame.y,
      width: frame.width,
      height: frame.height,
    })),
    style: {
      ...(relation.stroke !== undefined ? { stroke: relation.stroke } : {}),
      ...(relation.strokeWidth !== undefined ? { strokeWidth: relation.strokeWidth } : {}),
    },
    render: normalizeRelationRender(relation.render),
    ...(label !== undefined ? { label } : {}),
  };
}

/**
 * Checks every child in every container against the root definition. Group
 * containers are a separate acceptance switch: an element-only component
 * cannot silently become a layout region.
 */
function acceptanceDiagnostics(intent: NodeIntent, index: IntentIndex, definition: NodeDefinition): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  for (const entry of index.tree.entries) {
    const child = entry.child;
    if (child.type === 'slot') continue; // trusted template placeholder
    if (child.type === 'node-instance') {
      if (!definition.accepts.instances) {
        diagnostics.push(diagnostic({
          code: 'DEFINITION_INSTANCES_NOT_ACCEPTED',
          phase: 'definition',
          path: entry.path,
          message: `Node definition "${definition.name}" does not accept nested node instances.`,
          detail: 'Nested node instances require accepts.instances to be true on the enclosing definition.',
        }));
      }
      continue;
    }
    if (child.type === 'group') {
      if (definition.accepts.groups !== true) {
        diagnostics.push(diagnostic({
          code: 'DEFINITION_CHILD_NOT_ACCEPTED',
          phase: 'definition',
          path: `${entry.path}.type`,
          message: `Node definition "${definition.name}" does not accept group containers.`,
          detail: 'Group children require accepts.groups: true on the enclosing definition.',
        }));
      }
      continue;
    }
    if (!definition.accepts.elements.includes(child.type)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_CHILD_NOT_ACCEPTED',
        phase: 'definition',
        path: `${entry.path}.type`,
        message: `Node definition "${definition.name}" does not accept ${child.type} elements.`,
        detail: `Accepted: ${definition.accepts.elements.join(', ')}.`,
      }));
    }
  }
  for (const [index, relation] of (intent.relations ?? []).entries()) {
    if (!definition.accepts.relations.includes(relation.type)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_RELATION_NOT_ACCEPTED',
        phase: 'definition',
        path: `$.relations[${index}].type`,
        message: `Node definition "${definition.name}" does not accept ${relation.type} relations.`,
      }));
    }
  }
  for (const [index, motion] of (intent.motions ?? []).entries()) {
    if (!definition.accepts.motions.includes(motion.preset)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_MOTION_NOT_ACCEPTED',
        phase: 'definition',
        path: `$.motions[${index}].preset`,
        message: `Node definition "${definition.name}" does not accept the ${motion.preset} preset.`,
        detail: `Accepted: ${definition.accepts.motions.join(', ')}.`,
      }));
    }
  }
  return diagnostics;
}

/**
 * Applies restricted defaults, resolves semantic names to algorithm names and
 * turns public timing sugar (`after` / `with`) into explicit timeline windows.
 */
export function normalizeIntent(input: NormalizeInput): NormalizeResult {
  const { intent, index, definition, definitions, style, motionMood } = input;
  const diagnostics: Diagnostic[] = acceptanceDiagnostics(intent, index, definition);
  const usedSlots = new Set<string>();

  const elements: SpecElement[] = [];
  const instances: SpecInstance[] = [];
  const groups: SpecGroup[] = [];
  for (const entry of index.tree.entries) {
    const child = entry.child;
    if (child.type === 'group') {
      groups.push(normalizeGroup(child, index.tree.childOrderOf[child.id] ?? []));
      continue;
    }
    if (child.type === 'slot') {
      const content = input.slotContents?.[child.name];
      if (content === undefined) {
        diagnostics.push(diagnostic({
          code: 'SLOT_MISSING',
          phase: 'definition',
          path: entry.path,
          message: `Slot "${child.name}" has no content.`,
          detail: 'Provide it in the parent node-instance slots map.',
        }));
        continue;
      }
      usedSlots.add(child.name);
      let contentDefinition;
      try {
        contentDefinition = definitions.get(content.definition ?? input.defaultDefinition ?? 'freeform');
      } catch {
        diagnostics.push(diagnostic({
          code: 'DEFINITION_NOT_FOUND',
          phase: 'definition',
          path: entry.path,
          message: `Slot "${child.name}" content names an unregistered definition.`,
          detail: `Definition: "${content.definition ?? input.defaultDefinition ?? 'freeform'}".`,
        }));
        continue;
      }
      const size = child.size ?? 'auto';
      const place = copiedPlace(child);
      const frame = copiedFrame(child);
      const instance: SpecInstance = {
        id: child.id,
        definition: { name: contentDefinition.name, version: contentDefinition.version },
        size,
        ...(place !== undefined ? { place } : {}),
        ...(frame !== undefined ? { frame } : {}),
        frameOffset: 0,
        ...(child.span !== undefined ? { span: child.span } : {}),
        inputs: content.inputs ?? {},
        slot: { name: child.name, intent: content },
      };
      instances.push(instance);
      continue;
    }
    if (child.type === 'node-instance') {
      let childDefinition;
      try {
        childDefinition = definitions.get(child.definition);
      } catch (error) {
        diagnostics.push(diagnostic({
          code: 'DEFINITION_NOT_FOUND',
          phase: 'definition',
          path: `${entry.path}.definition`,
          message: `Node definition "${child.definition}" is not registered.`,
          detail: error instanceof Error ? error.message : String(error),
        }));
        continue;
      }
      const size = child.size ?? 'auto';
      const place = copiedPlace(child);
      const frame = copiedFrame(child);
      const instance: SpecInstance = {
        id: child.id,
        definition: { name: childDefinition.name, version: childDefinition.version },
        size,
        ...(place !== undefined ? { place } : {}),
        ...(frame !== undefined ? { frame } : {}),
        frameOffset: child.windowOffset ?? 0,
        ...(child.span !== undefined ? { span: child.span } : {}),
        inputs: child.inputs ?? {},
        ...(child.slots !== undefined ? { slots: child.slots } : {}),
        ...(child.style !== undefined ? { style: { name: child.style } } : {}),
      };
      instances.push(instance);
      continue;
    }
    const element = normalizeElement(child, diagnostics, entry.path);
    if (element) elements.push(element);
  }

  for (const name of Object.keys(input.slotContents ?? {})) {
    if (usedSlots.has(name)) continue;
    diagnostics.push(diagnostic({
      code: 'SLOT_UNUSED',
      phase: 'definition',
      path: `$.slots.${name}`,
      message: `Slot content "${name}" is not used by the definition template.`,
      detail: `Used slots: ${[...usedSlots].join(', ') || '(none)'}.`,
    }));
  }

  const relations = (intent.relations ?? []).map((relation) => normalizeRelation(relation));

  const windows: WindowIntent[] = (intent.timeline?.windows ?? []).map((window) => {
    const next: WindowIntent = { id: window.id };
    if (window.from !== undefined) next.from = translateDeep(window.from, index, 'start');
    if (window.until !== undefined) next.until = translateDeep(window.until, index, 'end');
    if (window.for !== undefined) next.for = window.for;
    return next;
  });
  const windowIds = new Set(windows.map((window) => window.id));

  const instants: InstantIntent[] = (intent.timeline?.instants ?? []).map((instant) => ({
    id: instant.id,
    at: translateDeep(instant.at, index, 'start'),
  }));
  const instantIds = new Set(instants.map((instant) => instant.id));

  // Publish default instantaneous `enter` events for elements that have none.
  for (const alias of index.eventAliases.values()) {
    if (alias.kind !== 'instant') continue;
    if (instantIds.has(alias.id)) continue;
    instants.push({ id: alias.id, at: 0 });
    instantIds.add(alias.id);
  }

  // Instance public-event placeholders: filled by the compiler after the child
  // is compiled, before the temporal DAG resolves.
  for (const instance of instances) {
    const events = new Set<string>(['enter']);
    try {
      const definition = input.definitions.get(
        instance.definition.name,
        instance.definition.version,
      );
      for (const event of definition.boundary.events) events.add(event);
      for (const pattern of definition.boundary.eventPatterns ?? []) events.add(pattern);
    } catch {
      // A missing definition is diagnosed during semantic compilation; keep
      // the mandatory enter placeholder so the error path stays stable.
    }
    // Pattern-matched references discovered during reference checking also
    // need a placeholder so the child-compile fill can populate them.
    for (const alias of index.eventAliases.values()) {
      if (alias.kind !== 'instance' || alias.id !== instance.id) continue;
      if (alias.event !== undefined) events.add(alias.event);
    }
    for (const event of events) {
      for (const boundary of ['start', 'end'] as const) {
        const id = `instance.${instance.id}.${event}.${boundary}`;
        if (instantIds.has(id)) {
          diagnostics.push(diagnostic({
            code: 'DUPLICATE_TEMPORAL_ID',
            phase: 'intent',
            path: `$.children.${instance.id}`,
            message: `Reserved instance event id "${id}" collides with a declared instant.`,
          }));
          continue;
        }
        instants.push({ id, at: 0 });
        instantIds.add(id);
      }
    }
  }

  /**
   * A group is a layout container, not a scene object. Animating it means
   * animating every drawable descendant, exactly once, in pre-order.
   */
  const expandTargets = (targets: readonly string[]): string[] => {
    const expanded: string[] = [];
    const push = (target: string): void => {
      if (!expanded.includes(target)) expanded.push(target);
    };
    for (const target of targets) {
      const entry = index.tree.byId.get(target);
      if (entry?.child.type === 'group') {
        for (const leaf of leafIdsOf(index.tree, target)) push(leaf);
        continue;
      }
      push(target);
    }
    return expanded;
  };

  const motions: SpecMotion[] = [];
  for (const binding of index.motions) {
    const { intent: motion } = binding;
    const targets = expandTargets(binding.targets);
    const duration: WindowDuration | undefined = motion.duration;
    if (motion.window !== undefined) {
      motions.push({
        id: binding.id,
        preset: binding.preset,
        targets,
        window: motion.window,
        ...(motion.minFrames !== undefined ? { minFrames: motion.minFrames } : {}),
        ...(motion.maxFrames !== undefined ? { maxFrames: motion.maxFrames } : {}),
      });
      continue;
    }

    let from: TemporalRef = 0;
    if (motion.after !== undefined) {
      from = motion.after.length === 1
        ? translateRef(motion.after[0] as string, index, 'end')
        : { op: 'latest', refs: motion.after.map((ref) => translateRef(ref, index, 'end')) };
    } else if (motion.with !== undefined) {
      from = motion.with.length === 1
        ? translateRef(motion.with[0] as string, index, 'start')
        : { op: 'latest', refs: motion.with.map((ref) => translateRef(ref, index, 'start')) };
    }

    if (windowIds.has(binding.windowId)) {
      diagnostics.push(diagnostic({
        code: 'DUPLICATE_TEMPORAL_ID',
        phase: 'intent',
        path: `$.motions[${binding.index}]`,
        message: `Synthetic motion window "${binding.windowId}" collides with a declared window.`,
      }));
      continue;
    }
    windows.push({ id: binding.windowId, from, for: duration ?? { motion: binding.id } });
    windowIds.add(binding.windowId);

    motions.push({
      id: binding.id,
      preset: binding.preset,
      targets,
      window: binding.windowId,
      ...(motion.minFrames !== undefined ? { minFrames: motion.minFrames } : {}),
      ...(motion.maxFrames !== undefined ? { maxFrames: motion.maxFrames } : {}),
    });
  }

  let end: TimelineEndIntent | undefined;
  if (intent.timeline?.end !== undefined) {
    const raw = intent.timeline.end;
    end = typeof raw === 'number' ? raw : { op: raw.op, refs: raw.refs.map((ref) => translateDeep(ref, index, 'end')) };
  }

  const inputs: JsonObject = intent.inputs ?? {};

  const publication: NodePublicationIntent | undefined = intent.publish === undefined
    ? undefined
    : {
      ...(intent.publish.anchors !== undefined
        ? { anchors: Object.fromEntries(Object.entries(intent.publish.anchors).map(([name, target]) => [name, { ...target }])) }
        : {}),
    };

  const spec: NodeSpec = {
    specVersion: NODE_SPEC_VERSION,
    intentSpecVersion: intent.specVersion,
    nodeId: intent.nodeId,
    definition: { name: definition.name, version: definition.version },
    inputs,
    ...(publication !== undefined ? { publication } : {}),
    layout: normalizedLayout(intent),
    childOrder: [...(index.tree.childOrderOf[''] ?? [])],
    elements,
    relations,
    instances,
    groups,
    parentOf: { ...index.tree.parentOf },
    motions,
    timeline: {
      windows,
      instants,
      extents: (intent.timeline?.extents ?? []).map((extent) => ({
        id: extent.id,
        frameRate: { ...extent.frameRate },
        frameCount: extent.frameCount,
      })),
      ...(end !== undefined ? { end } : {}),
      quantize: intent.timeline?.quantize ?? 'round',
    },
    style,
    motionMood,
  };

  return { spec, diagnostics };
}
