import type { ElementKind, NodeIntent } from '../contract/intent.js';
import type { InputPropertySchema, NodeInputSchema } from '../contract/inputs.js';
import type { MeasuredText } from '../contract/measurements.js';
import type { NodeComponentMetadata } from '../contract/component.js';
import { COMPONENT_CATEGORIES, COMPONENT_DENSITIES, COMPONENT_ORIENTATIONS, COMPONENT_TONES } from '../contract/component.js';
import { ANCHOR_PATTERN, EVENT_PATTERN, isPublicEventName } from '../contract/boundary.js';
import { cloneAndFreeze } from '../contract/freeze.js';
import { barChartDefinition, sparklineDefinition } from './charts.js';
import { isUnsafeKey, isPlainObject, type JsonObject } from '../contract/json.js';
import type { MotionPresetName } from '../contract/motion.js';
import type { Paint, TextStyleName, TextStyleRole } from '../contract/style.js';
import type { RelationKind } from '../contract/vocabulary.js';

// Public input DTOs live in contract/ so semantics can reference them without
// importing scene/. Re-exported here to keep existing imports stable.
export type {
  InputItemsSchema,
  InputPropertySchema,
  InputPropertyType,
  NodeInputSchema,
} from '../contract/inputs.js';

export class SceneError extends Error {
  override readonly name = 'SceneError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

/**
 * A definition template turns public inputs plus the allocated viewport into a
 * complete child intent. It runs in the compiler, never inside the parent's
 * solver, so the child stays a black box.
 *
 * `measurements` is the measurement feedback channel: when the compiler retries
 * an expansion whose first attempt produced `TEXT_TRUNCATED`, it passes the
 * snapshot of the failed attempt (keyed by the element ids the first attempt
 * emitted). A template can then size fixed frames from real metrics —
 * `naturalWidth + wrapSlack` for a single line, `height` for a text block —
 * instead of estimating. It is absent on the first attempt.
 *
 * `textStyles` is the role table the text will be laid out with (the style's
 * roles at the context's type scale), present on every pass. A template that
 * estimates a frame before it can measure, or that fits a ladder of role
 * pairs, sizes against these numbers — never against sizes it assumes for one
 * style. A measurement is known to be for role R when its `fontSize` equals
 * `textStyles[R].fontSize`. Absent when the compiler could not resolve the
 * style yet; a template then falls back to its own reference sizes.
 */
export type DefinitionTemplate = (input: {
  instanceId: string;
  inputs: JsonObject;
  viewport: { width: number; height: number };
  measurements?: Readonly<Record<string, MeasuredText>>;
  textStyles?: Readonly<Record<TextStyleName, TextStyleRole>>;
}) => NodeIntent;

/**
 * A component definition: public inputs, accepted child kinds, declared public
 * anchors/events and a version. It is NOT one of the four algorithm registries.
 */
export interface NodeDefinition {
  name: string;
  version: string;
  description?: string;
  /**
   * Catalog v2 metadata: category, slots, semantic variants and constraints.
   * Optional for legacy/internal definitions; every public component should
   * declare it (conformance enforces this for new packs).
   */
  component?: NodeComponentMetadata;
  accepts: {
    elements: ElementKind[];
    relations: RelationKind[];
    motions: MotionPresetName[];
    instances: boolean;
    /** v4 container children; omitted means false. */
    groups?: boolean;
  };
  inputs: NodeInputSchema;
  boundary: {
    anchors: string[];
    /** Dynamic point names such as `item.*`, published per instance. */
    anchorPatterns?: string[];
    events: string[];
    /** Dynamic event namespaces such as `reveal.*`, resolved by the template. */
    eventPatterns?: string[];
  };
  /** Present when the definition can be used as a black-box node instance. */
  template?: DefinitionTemplate;
  /**
   * Ask the compiler to re-expand this template with the measured text snapshot
   * even when the first pass did not truncate. Migrated fixed-frame components
   * set this so they can size frames from real metrics instead of estimates.
   */
  measurementFeedback?: boolean;
  /**
   * The artifact is a beat-locked loop: it only makes sense at the tempo it
   * was compiled against (a badge bouncing on every beat), so the host
   * refuses to embed it under another tempo segment. Ordinary components
   * (titles, charts, cards) declare nothing and are reusable at any tempo —
   * only a declaration here makes segment identity mandatory. Carried on the
   * compiled artifact's manifest as `beatLocked`.
   */
  beatLocked?: boolean;
}

/** Anchors a definition may publicly expose: the five standard names plus
 * point names / namespaces declared by the component language. */
const ALLOWED_BOUNDARY_ANCHORS: readonly string[] = ['left', 'right', 'top', 'bottom', 'center'];
const NAMED_ANCHOR = /^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)*$/u;

/**
 * A definition may only publish anchors/events the protocol knows about, and
 * every v1 node must publish its root `enter` so parents can sequence on it.
 */
function assertBoundaryDeclaration(definition: NodeDefinition): void {
  const boundary: unknown = definition.boundary;
  if (
    boundary === null
    || typeof boundary !== 'object'
    || !Array.isArray((boundary as { anchors?: unknown }).anchors)
    || !Array.isArray((boundary as { events?: unknown }).events)
  ) {
    throw new SceneError(
      'INVALID_DEFINITION_BOUNDARY',
      `Node definition ${definition.name}@${definition.version} must declare boundary.anchors and boundary.events arrays.`,
    );
  }
  const { anchors, events } = boundary as { anchors: unknown[]; events: unknown[] };
  const anchorPatterns = (boundary as { anchorPatterns?: unknown }).anchorPatterns;
  const eventPatterns = (boundary as { eventPatterns?: unknown }).eventPatterns;
  const seenAnchors = new Set<string>();
  for (const anchor of anchors) {
    if (typeof anchor !== 'string' || isUnsafeKey(anchor) || !(ALLOWED_BOUNDARY_ANCHORS.includes(anchor) || NAMED_ANCHOR.test(anchor))) {
      throw new SceneError(
        'INVALID_DEFINITION_BOUNDARY',
        `Node definition ${definition.name}@${definition.version} declares unsupported boundary anchor "${String(anchor)}". Allowed: standard names or kebab-case point names.`,
      );
    }
    if (seenAnchors.has(anchor)) {
      throw new SceneError('INVALID_DEFINITION_BOUNDARY', `Node definition ${definition.name}@${definition.version} declares duplicate anchor "${anchor}".`);
    }
    seenAnchors.add(anchor);
  }
  if (anchorPatterns !== undefined) {
    if (!Array.isArray(anchorPatterns)) {
      throw new SceneError('INVALID_DEFINITION_BOUNDARY', `Node definition ${definition.name}@${definition.version} boundary.anchorPatterns must be an array.`);
    }
    for (const pattern of anchorPatterns) {
      if (typeof pattern !== 'string' || !ANCHOR_PATTERN.test(pattern) || isUnsafeKey(pattern.slice(0, -2))) {
        throw new SceneError('INVALID_DEFINITION_BOUNDARY', `Node definition ${definition.name}@${definition.version} declares unsupported anchor pattern "${String(pattern)}".`);
      }
    }
  }
  const seenEvents = new Set<string>();
  for (const event of events) {
    if (typeof event !== 'string' || !isPublicEventName(event)) {
      throw new SceneError(
        'INVALID_DEFINITION_BOUNDARY',
        `Node definition ${definition.name}@${definition.version} declares unsupported boundary event "${String(event)}". Allowed: enter, exit, emphasis, complete, step.<name>, reveal.<name>, state.<name>, series.<name>.`,
      );
    }
    if (seenEvents.has(event)) {
      throw new SceneError('INVALID_DEFINITION_BOUNDARY', `Node definition ${definition.name}@${definition.version} declares duplicate event "${event}".`);
    }
    seenEvents.add(event);
  }
  if (eventPatterns !== undefined) {
    if (!Array.isArray(eventPatterns)) {
      throw new SceneError('INVALID_DEFINITION_BOUNDARY', `Node definition ${definition.name}@${definition.version} boundary.eventPatterns must be an array.`);
    }
    for (const pattern of eventPatterns) {
      if (typeof pattern !== 'string' || !EVENT_PATTERN.test(pattern)) {
        throw new SceneError('INVALID_DEFINITION_BOUNDARY', `Node definition ${definition.name}@${definition.version} declares unsupported event pattern "${String(pattern)}".`);
      }
    }
  }
  if (!events.includes('enter')) {
    throw new SceneError(
      'INVALID_DEFINITION_BOUNDARY',
      `Node definition ${definition.name}@${definition.version} must declare the "enter" event.`,
    );
  }
}

const MAX_INPUT_SCHEMA_DEPTH = 8;
const MAX_INPUT_SCHEMA_NODES = 256;
const MAX_OBJECT_PROPERTIES = 64;
const MAX_ARRAY_ITEMS = 256;

/** Closed-vocabulary validation for Catalog v2 component metadata. */
function assertComponentMetadata(definition: NodeDefinition): void {
  const metadata = definition.component;
  if (metadata === undefined) return;
  const label = `Node definition ${definition.name}@${definition.version} component`;
  const fail = (message: string): never => {
    throw new SceneError('INVALID_DEFINITION_COMPONENT', `${label}: ${message}`);
  };
  if (!(COMPONENT_CATEGORIES as readonly string[]).includes(metadata.category)) {
    fail(`category "${String(metadata.category)}" is not published by the component language.`);
  }
  if (metadata.variants === undefined || typeof metadata.variants !== 'object' || metadata.variants === null) {
    fail('must declare variants.');
  }
  const variants = metadata.variants;
  const checkList = (name: string, values: unknown, allowed: readonly string[]): void => {
    if (values === undefined) return;
    if (!Array.isArray(values)) fail(`variants.${name} must be an array.`);
    const seen = new Set<string>();
    for (const value of values as unknown[]) {
      if (typeof value !== 'string' || !allowed.includes(value)) {
        fail(`variants.${name} contains unsupported value "${String(value)}".`);
        continue;
      }
      if (seen.has(value)) fail(`variants.${name} contains duplicate value "${value}".`);
      seen.add(value);
    }
  };
  checkList('tones', variants.tones, COMPONENT_TONES);
  checkList('densities', variants.densities, COMPONENT_DENSITIES);
  checkList('orientations', variants.orientations, COMPONENT_ORIENTATIONS);
  if (variants.states !== undefined) {
    if (!Array.isArray(variants.states)) fail('variants.states must be an array.');
    if (variants.states.length > 16) fail('variants.states is limited to 16 entries.');
    const seen = new Set<string>();
    for (const state of variants.states) {
      if (typeof state !== 'string' || !/^[a-z][a-z0-9-]*$/u.test(state)) {
        fail(`variants.states contains unsupported state "${String(state)}".`);
      }
      if (seen.has(state)) fail(`variants.states contains duplicate state "${state}".`);
      seen.add(state);
    }
  }
  if (metadata.slots !== undefined) {
    if (typeof metadata.slots !== 'object' || metadata.slots === null || Array.isArray(metadata.slots)) {
      fail('slots must be an object map.');
    }
    for (const [name, slot] of Object.entries(metadata.slots)) {
      if (!/^[a-z][a-z0-9-]*$/u.test(name)) fail(`slot name "${name}" is not kebab-case.`);
      if (isUnsafeKey(name)) fail(`slot name "${name}" is reserved.`);
      if (slot === null || typeof slot !== 'object') fail(`slot "${name}" must be an object.`);
      if ((slot as { accepts?: unknown }).accepts !== 'node') fail(`slot "${name}" must declare accepts:"node".`);
      if ('required' in slot && typeof (slot as { required?: unknown }).required !== 'boolean') {
        fail(`slot "${name}".required must be boolean.`);
      }
    }
  }
  if (metadata.constraints === undefined || typeof metadata.constraints !== 'object' || metadata.constraints === null) {
    fail('must declare constraints.');
  }
  const constraints = metadata.constraints;
  if (constraints.minViewport !== undefined) {
    const { width, height } = constraints.minViewport as { width?: unknown; height?: unknown };
    for (const [axis, value] of [['width', width], ['height', height]] as const) {
      if (typeof value !== 'number' || !Number.isSafeInteger(value) || value <= 0) {
        fail(`constraints.minViewport.${axis} must be a positive integer.`);
      }
    }
  }
  if (constraints.maxInputItems !== undefined) {
    if (typeof constraints.maxInputItems !== 'number' || !Number.isSafeInteger(constraints.maxInputItems)
      || constraints.maxInputItems < 1 || constraints.maxInputItems > 256) {
      fail('constraints.maxInputItems must be an integer in 1..256.');
    }
  }
  if (constraints.emptyInput !== undefined && !['reject', 'empty-state'].includes(constraints.emptyInput)) {
    fail('constraints.emptyInput must be reject|empty-state.');
  }
  if (constraints.overflow !== undefined && !['reflow', 'ellipsis', 'reject'].includes(constraints.overflow)) {
    fail('constraints.overflow must be reflow|ellipsis|reject.');
  }
}

/**
 * Bounds the recursive v6 input language at registration time: closed objects,
 * a shared node budget, a nesting depth and bounded arrays. Scalar arrays keep
 * their previous rules.
 */
function assertInputSchema(
  definition: NodeDefinition,
  path: string,
  schema: InputPropertySchema,
  depth: number,
  budget: { nodes: number },
): void {
  const label = `Node definition ${definition.name}@${definition.version} input "${path}"`;
  budget.nodes += 1;
  if (budget.nodes > MAX_INPUT_SCHEMA_NODES) {
    throw new SceneError('INVALID_DEFINITION', `${label}: total input schema nodes exceed ${MAX_INPUT_SCHEMA_NODES}.`);
  }
  if (depth > MAX_INPUT_SCHEMA_DEPTH) {
    throw new SceneError('INVALID_DEFINITION', `${label}: nesting depth exceeds ${MAX_INPUT_SCHEMA_DEPTH}.`);
  }
  if (!isPlainObject(schema)) {
    throw new SceneError('INVALID_DEFINITION', `${label}: input schema must be an object.`);
  }
  if (!['string', 'number', 'boolean', 'array', 'object'].includes(schema.type as string)) {
    throw new SceneError('INVALID_DEFINITION', `${label}: unsupported input type "${String(schema.type)}".`);
  }
  if (schema.required !== undefined && typeof schema.required !== 'boolean') {
    throw new SceneError('INVALID_DEFINITION', `${label}: required must be a boolean.`);
  }
  if (schema.minimum !== undefined && (typeof schema.minimum !== 'number' || !Number.isFinite(schema.minimum))) {
    throw new SceneError('INVALID_DEFINITION', `${label}: minimum must be a finite number.`);
  }
  if (schema.maximum !== undefined && (typeof schema.maximum !== 'number' || !Number.isFinite(schema.maximum))) {
    throw new SceneError('INVALID_DEFINITION', `${label}: maximum must be a finite number.`);
  }
  if (schema.minimum !== undefined && schema.maximum !== undefined && schema.minimum > schema.maximum) {
    throw new SceneError('INVALID_DEFINITION', `${label}: minimum cannot exceed maximum.`);
  }
  if (schema.maxLength !== undefined && (!Number.isSafeInteger(schema.maxLength) || schema.maxLength < 0)) {
    throw new SceneError('INVALID_DEFINITION', `${label}: maxLength must be a non-negative safe integer.`);
  }
  if (schema.enum !== undefined) {
    const scalarTypes = new Set(['string', 'number', 'boolean']);
    if (!Array.isArray(schema.enum) || schema.enum.length === 0 || !scalarTypes.has(schema.type)) {
      throw new SceneError('INVALID_DEFINITION', `${label}: enum requires a non-empty scalar list.`);
    }
    for (const item of schema.enum) {
      if (typeof item !== schema.type) {
        throw new SceneError('INVALID_DEFINITION', `${label}: enum values must match type "${schema.type}".`);
      }
    }
  }
  if (schema.type === 'object') {
    if (schema.properties === undefined || schema.properties === null || Array.isArray(schema.properties)) {
      throw new SceneError('INVALID_DEFINITION', `${label}: objects must declare properties and additionalProperties:false.`);
    }
    if (schema.additionalProperties !== false) {
      throw new SceneError('INVALID_DEFINITION', `${label}: objects must declare additionalProperties:false.`);
    }
    const entries = Object.entries(schema.properties);
    if (entries.length > MAX_OBJECT_PROPERTIES) {
      throw new SceneError('INVALID_DEFINITION', `${label}: objects may declare at most ${MAX_OBJECT_PROPERTIES} properties.`);
    }
    for (const [key, child] of entries) {
      if (isUnsafeKey(key)) {
        throw new SceneError('INVALID_DEFINITION', `${label}: property name "${key}" is reserved.`);
      }
      assertInputSchema(definition, `${path}.${key}`, child, depth + 1, budget);
    }
    return;
  }
  if (schema.type === 'array') {
    if (schema.items === undefined) {
      throw new SceneError('INVALID_DEFINITION', `${label}: arrays must declare items.`);
    }
    if (!Number.isSafeInteger(schema.maxItems) || (schema.maxItems as number) < 1 || (schema.maxItems as number) > MAX_ARRAY_ITEMS) {
      throw new SceneError('INVALID_DEFINITION', `${label}: must declare 1 <= maxItems <= ${MAX_ARRAY_ITEMS}.`);
    }
    if (schema.minItems !== undefined
      && (!Number.isSafeInteger(schema.minItems) || schema.minItems < 0 || schema.minItems > (schema.maxItems as number))) {
      throw new SceneError('INVALID_DEFINITION', `${label}: has an invalid minItems.`);
    }
    assertInputSchema(definition, `${path}[]`, schema.items, depth + 1, budget);
  }
}

export class NodeDefinitionRegistry {
  readonly #definitions = new Map<string, NodeDefinition>();
  readonly #latest = new Map<string, string>();
  #sealed = false;

  /**
   * Freezes the registry so later registrations cannot silently change what an
   * already-created compiler resolves. Sealing is idempotent.
   */
  seal(): void {
    this.#sealed = true;
  }

  isSealed(): boolean {
    return this.#sealed;
  }

  register(definition: NodeDefinition): void {
    if (this.#sealed) {
      throw new SceneError('DEFINITIONS_FROZEN', 'Node definitions are sealed; create a new compiler to register more.');
    }
    if (definition.name.trim().length === 0) {
      throw new SceneError('INVALID_DEFINITION', 'Node definition name cannot be empty.');
    }
    if (definition.version.trim().length === 0) {
      throw new SceneError('INVALID_DEFINITION', 'Node definition version cannot be empty.');
    }
    if (definition.name.includes('@') || definition.version.includes('@')) {
      throw new SceneError('INVALID_DEFINITION', 'Node definition names and versions cannot contain "@".');
    }
    assertBoundaryDeclaration(definition);
    assertComponentMetadata(definition);
    if (!isPlainObject(definition.inputs) || !isPlainObject(definition.inputs.properties)) {
      throw new SceneError('INVALID_DEFINITION', `Node definition ${definition.name}@${definition.version} must declare inputs.properties.`);
    }
    if (definition.inputs.additionalProperties !== false) {
      throw new SceneError('INVALID_DEFINITION', `Node definition ${definition.name}@${definition.version} must declare additionalProperties:false.`);
    }
    const budget = { nodes: 0 };
    for (const [name, property] of Object.entries(definition.inputs.properties)) {
      if (isUnsafeKey(name)) {
        throw new SceneError('INVALID_DEFINITION', `Node definition ${definition.name}@${definition.version} declares reserved input property name "${name}".`);
      }
      assertInputSchema(definition, name, property, 1, budget);
    }
    const key = `${definition.name}@${definition.version}`;
    if (this.#definitions.has(key)) {
      throw new SceneError('DUPLICATE_DEFINITION', `Node definition ${key} is already registered.`);
    }
    // Registries own their definitions: copy first, then freeze the copy. The
    // caller's object can no longer mutate a compiled artifact's inputs.
    this.#definitions.set(key, cloneAndFreeze(definition));
    this.#latest.set(definition.name, definition.version);
  }

  has(name: string, version?: string): boolean {
    if (version !== undefined) return this.#definitions.has(`${name}@${version}`);
    return this.#latest.has(name);
  }

  /**
   * Resolves a definition by name. Registration order is explicit and owned by
   * the composition root, so "latest" is deterministic.
   */
  get(name: string, version?: string): NodeDefinition {
    const resolvedVersion = version ?? this.#latest.get(name);
    if (resolvedVersion === undefined) {
      throw new SceneError('DEFINITION_NOT_FOUND', `Node definition "${name}" is not registered.`);
    }
    const definition = this.#definitions.get(`${name}@${resolvedVersion}`);
    if (!definition) {
      throw new SceneError('DEFINITION_NOT_FOUND', `Node definition ${name}@${resolvedVersion} is not registered.`);
    }
    return definition;
  }

  entries(): NodeDefinition[] {
    return [...this.#definitions.values()];
  }
}

/** The open-ended definition used by the first compiler milestone. */
export function freeformDefinition(): NodeDefinition {
  return {
    name: 'freeform',
    version: '1',
    description: 'Open node that accepts primitive elements, connect relations and basic entrance motions.',
    accepts: {
      elements: ['rect', 'ellipse', 'text', 'image', 'video', 'shape', 'path'],
      relations: ['connect', 'callout', 'highlight-region', 'compare-bracket'],
      motions: [
        'fade-in', 'fade-out', 'draw', 'flash-in', 'slide-in', 'slide-out',
        'pop-in', 'pop-out', 'typewriter', 'word-reveal', 'stagger-in',
        'pulse', 'move-to', 'zoom-to',
      ],
      // The open node is the composition root: black-box children are allowed.
      instances: true,
      groups: true,
    },
    inputs: {
      properties: {},
      additionalProperties: false,
    },
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter'],
    },
  };
}

/**
 * A small composable component used by tests and the composition demo. The
 * template is a pure function of public inputs and the allocated viewport; a
 * different frame size recompiles the child instead of visually stretching it.
 */
export function cardDefinition(): NodeDefinition {
  return {
    name: 'card',
    version: '1',
    description: 'Titled card with a panel and a title line. Useful as a black-box child.',
    accepts: {
      elements: ['rect', 'text'],
      relations: [],
      motions: ['fade-in'],
      instances: false,
    },
    inputs: {
      properties: {
        title: { type: 'string', required: true },
        accent: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter'],
    },
    template: ({ instanceId, inputs, viewport }) => {
      const title = typeof inputs.title === 'string' ? inputs.title : '';
      const accent = (typeof inputs.accent === 'string' ? inputs.accent : '#1f1f1f') as Paint;
      return {
        specVersion: '5',
        nodeId: instanceId,
        // A component template is an explicit pixel composition: it receives
        // its viewport from the parent and fills it exactly.
        layout: { mode: 'free' },
        children: [
          {
            id: 'panel',
            type: 'rect',
            frame: { x: 0, y: 0, width: viewport.width, height: viewport.height },
            fill: '#ffffff',
            stroke: accent,
            strokeWidth: 2,
            radius: 12,
            role: 'decoration',
          },
          {
            id: 'title',
            type: 'text',
            text: title,
            frame: { x: 16, y: 16, width: Math.max(1, viewport.width - 32), height: Math.max(1, viewport.height - 32) },
            textStyle: 'title',
            role: 'title',
          },
        ],
        motions: [{ id: 'in', preset: 'fade-in', target: ['panel', 'title'] }],
        timeline: { end: 24 },
      };
    },
  };
}

/** Default component registry: the open `freeform` node plus the `card` demo. */
export function createDefaultDefinitionRegistry(): NodeDefinitionRegistry {
  const definitions = new NodeDefinitionRegistry();
  definitions.register(freeformDefinition());
  definitions.register(cardDefinition());
  definitions.register(barChartDefinition());
  definitions.register(sparklineDefinition());
  return definitions;
}
