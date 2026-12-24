import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import type { NodeIntent } from '../contract/intent.js';
import { POINT_ANCHOR_NAMES } from '../contract/boundary.js';
import { assertJsonSafe, isPlainObject, isUnsafeKey, JsonSafetyError } from '../contract/json.js';
import { isRational } from '../contract/rational.js';
import type { SemanticCapabilityCatalog, SemanticFamily } from '../contract/semantics.js';
import { semanticNames } from '../contract/semantics.js';
import { SUPPORTED_INTENT_SPEC_VERSIONS } from '../contract/version.js';
import {
  ALIGNS,
  COLOR_TOKENS,
  CROSSING_POLICIES,
  CROSS_ALIGNS,
  ELEMENT_ROLES,
  FITS,
  FLOW_DIRECTIONS,
  LAYOUT_MODES,
  MAIN_JUSTIFIES,
  MARKER_MODES,
  MOTION_MOODS,
  MOTION_PRESETS,
  BETWEEN_ALIGNS,
  PLACEMENT_ANCHORS,
  QUANTIZATIONS,
  RADIUS_TOKENS,
  RELATION_KINDS,
  SIZE_SCALES,
  SPACING_SCALES,
  STROKE_PATTERNS,
  STROKE_TOKENS,
  TEXT_STYLES,
} from '../contract/vocabulary.js';
import { indexTree, MAX_GROUP_DEPTH, MAX_INTENT_CHILDREN } from './tree.js';

type Obj = Record<string, unknown>;

interface NumberRules {
  min?: number;
  max?: number;
  integer?: boolean;
  positive?: boolean;
}

interface StringRules {
  nonEmpty?: boolean;
  values?: readonly string[];
}

const MAX_STROKE_WIDTH = 64;
const MAX_RADIUS = 4096;
const MAX_SPACING = 4096;
const MAX_SIZE = 16384;
const MAX_RELATION_LABEL_CHARS = 32;
const HEX_COLOR = /^#[0-9a-fA-F]{6}$/u;
const RESERVED_ID_PREFIXES = ['@', '$'] as const;
const LABEL_ALIGNS = ['start', 'center', 'end'] as const;
const LABEL_SIDES = ['above', 'below', 'auto'] as const;
const GROUP_MODES = ['flow'] as const;

class Validation {
  readonly diagnostics: Diagnostic[] = [];
  readonly #semantics: SemanticCapabilityCatalog | undefined;
  /** True only while validating a trusted DefinitionTemplate expansion. */
  readonly allowSlots: boolean;
  /** True only while validating a trusted DefinitionTemplate expansion. */
  readonly allowPublish: boolean;
  /** Root intent spec version; set once the version field is validated. */
  specVersion: string | undefined;

  constructor(semantics?: SemanticCapabilityCatalog, options: { allowSlots?: boolean; allowPublish?: boolean } = {}) {
    this.#semantics = semantics;
    this.allowSlots = options.allowSlots === true;
    this.allowPublish = options.allowPublish === true;
  }

  error(code: string, path: string, message: string, detail?: string): void {
    this.diagnostics.push(diagnostic({ code, phase: 'intent', path, message, ...(detail !== undefined ? { detail } : {}) }));
  }

  /**
   * Semantic values vary by Algorithm Set. Structural keywords keep their
   * static meaning. When a family has no selected implementation, families
   * backed by an algorithm stage (`motion`, `relation`) fall back to the
   * protocol vocabulary so the capability layer can report the missing
   * selection; words owned by an existing resolver (`size`, `placement`) stay
   * strict, because no later stage reports them.
   */
  private allowedValues(
    family: SemanticFamily,
    fallback: readonly string[],
    fallbackWhenEmpty: boolean,
  ): readonly string[] {
    if (this.#semantics === undefined) return fallback;
    const names = semanticNames(this.#semantics, family);
    if (names.length > 0) return names;
    return fallbackWhenEmpty ? fallback : [];
  }

  /** Validate a value that belongs to a catalog-published semantic family. */
  semanticString(
    value: unknown,
    path: string,
    family: SemanticFamily,
    fallback: readonly string[],
    fallbackWhenEmpty = true,
  ): string | undefined {
    if (typeof value !== 'string') {
      this.error('INTENT_TYPE', path, 'Expected a string.');
      return undefined;
    }
    const allowed = this.allowedValues(family, fallback, fallbackWhenEmpty);
    if (!allowed.includes(value)) {
      this.error(
        'INTENT_SEMANTIC_UNKNOWN',
        path,
        `Semantic ${family} value "${value}" is not published by the selected Algorithm Set.`,
        `Allowed ${family}: ${allowed.join(', ')}.`,
      );
      return undefined;
    }
    return value;
  }

  object(value: unknown, path: string, allowed: readonly string[]): Obj | undefined {
    if (!isPlainObject(value)) {
      this.error('INTENT_TYPE', path, 'Expected an object.');
      return undefined;
    }
    for (const key of Object.keys(value)) {
      if (!allowed.includes(key)) {
        this.error('INTENT_UNKNOWN_FIELD', `${path}.${key}`, `Unknown field "${key}".`, `Allowed fields: ${allowed.join(', ')}.`);
      }
    }
    return value;
  }

  array(value: unknown, path: string): unknown[] | undefined {
    if (!Array.isArray(value)) {
      this.error('INTENT_TYPE', path, 'Expected an array.');
      return undefined;
    }
    return value;
  }

  required(object: Obj, key: string, path: string): unknown {
    if (!Object.hasOwn(object, key) || object[key] === undefined) {
      this.error('INTENT_REQUIRED', `${path}.${key}`, `Missing required field "${key}".`);
      return undefined;
    }
    return object[key];
  }

  string(value: unknown, path: string, rules: StringRules = {}): string | undefined {
    if (typeof value !== 'string') {
      this.error('INTENT_TYPE', path, 'Expected a string.');
      return undefined;
    }
    if (rules.nonEmpty && value.trim().length === 0) {
      this.error('INTENT_EMPTY', path, 'String cannot be empty.');
      return undefined;
    }
    if (rules.values && !rules.values.includes(value)) {
      this.error('INTENT_ENUM', path, `Unsupported value "${value}".`, `Allowed: ${rules.values.join(', ')}.`);
      return undefined;
    }
    return value;
  }

  number(value: unknown, path: string, rules: NumberRules = {}): number | undefined {
    if (typeof value !== 'number' || !Number.isFinite(value)) {
      this.error('INTENT_TYPE', path, 'Expected a finite number.');
      return undefined;
    }
    if (rules.integer && !Number.isSafeInteger(value)) {
      this.error('INTENT_TYPE', path, 'Expected a safe integer.');
      return undefined;
    }
    if (rules.positive && value <= 0) {
      this.error('INTENT_RANGE', path, 'Expected a positive number.');
      return undefined;
    }
    if (rules.min !== undefined && value < rules.min) {
      this.error('INTENT_RANGE', path, `Value must be >= ${rules.min}.`);
      return undefined;
    }
    if (rules.max !== undefined && value > rules.max) {
      this.error('INTENT_RANGE', path, `Value must be <= ${rules.max}.`);
      return undefined;
    }
    return value;
  }

  boolean(value: unknown, path: string): boolean | undefined {
    if (typeof value !== 'boolean') {
      this.error('INTENT_TYPE', path, 'Expected a boolean.');
      return undefined;
    }
    return value;
  }

  /**
   * A paint is a closed token or a strict #rrggbb literal. Arbitrary CSS,
   * url(...), var(...) and expression syntax never pass this gate.
   */
  paint(value: unknown, path: string): void {
    if (typeof value !== 'string') {
      this.error('INTENT_TYPE', path, 'Expected a paint string.');
      return;
    }
    if (value.startsWith('#')) {
      if (!HEX_COLOR.test(value)) {
        this.error('INTENT_PAINT_INVALID', path, `"${value}" is not a #rrggbb color.`);
      }
      return;
    }
    if (!(COLOR_TOKENS as readonly string[]).includes(value)) {
      this.error('INTENT_PAINT_INVALID', path, `Unsupported paint "${value}".`, `Allowed tokens: ${COLOR_TOKENS.join(', ')}; or a #rrggbb literal.`);
    }
  }

  fixedFrame(value: unknown, path: string): void {
    const frame = this.object(value, path, ['x', 'y', 'width', 'height']);
    if (!frame) return;
    this.number(this.required(frame, 'x', path), `${path}.x`);
    this.number(this.required(frame, 'y', path), `${path}.y`);
    this.number(this.required(frame, 'width', path), `${path}.width`, { positive: true, max: MAX_SIZE });
    this.number(this.required(frame, 'height', path), `${path}.height`, { positive: true, max: MAX_SIZE });
  }

  sizeIntent(value: unknown, path: string): void {
    if (typeof value === 'string') {
      // `auto` and `fill` are protocol keywords, not catalog semantics: they
      // describe intrinsic content / available space independent of a layout.
      if (value === 'auto' || value === 'fill') return;
      this.semanticString(value, path, 'size', SIZE_SCALES, false);
      return;
    }
    const size = this.object(value, path, ['width', 'height']);
    if (!size) return;
    for (const axis of ['width', 'height'] as const) {
      const raw = size[axis];
      if (raw === undefined) continue;
      const axisPath = `${path}.${axis}`;
      if (typeof raw === 'string') {
        if (raw === 'auto' || raw === 'fill') continue;
        this.semanticString(raw, axisPath, 'size', SIZE_SCALES, false);
      } else {
        this.number(raw, axisPath, { positive: true, max: MAX_SIZE });
      }
    }
  }

  /** A spacing value is an explicit number or a closed semantic scale. */
  spacing(value: unknown, path: string): void {
    if (typeof value === 'string') {
      this.string(value, path, { values: SPACING_SCALES });
      return;
    }
    this.number(value, path, { min: 0, max: MAX_SPACING });
  }

  /** A radius is an explicit number or a closed semantic role. */
  radius(value: unknown, path: string): void {
    if (typeof value === 'string') {
      this.string(value, path, { values: RADIUS_TOKENS });
      return;
    }
    this.number(value, path, { min: 0, max: MAX_RADIUS });
  }

  /** A stroke weight is an explicit number or a closed semantic role. */
  strokeWidth(value: unknown, path: string): void {
    if (typeof value === 'string') {
      this.string(value, path, { values: STROKE_TOKENS });
      return;
    }
    this.number(value, path, { positive: true, max: MAX_STROKE_WIDTH });
  }

  id(value: unknown, path: string): void {
    const id = this.string(value, path, { nonEmpty: true });
    if (id === undefined) return;
    if (RESERVED_ID_PREFIXES.some((prefix) => id.startsWith(prefix))) {
      this.error(
        'INTENT_ID_RESERVED',
        path,
        `Id "${id}" uses a reserved prefix.`,
        `Ids may not start with ${RESERVED_ID_PREFIXES.map((prefix) => `"${prefix}"`).join(' or ')}.`,
      );
      return;
    }
    if (isUnsafeKey(id)) {
      this.error(
        'INTENT_ID_RESERVED',
        path,
        `Id "${id}" collides with an object prototype property and cannot be used.`,
        'Ids may not be "__proto__", "prototype", "constructor" or an Object.prototype member.',
      );
    }
  }

  placement(value: unknown, path: string, mode: string): void {
    const place = this.object(value, path, ['at', 'within', 'near', 'side', 'inset', 'offset', 'between']);
    if (!place) return;
    const hasBetween = 'between' in place && place.between !== undefined;
    const hasNear = 'near' in place && place.near !== undefined;
    if (hasNear && ('within' in place && place.within !== undefined)) {
      this.error('PLACE_TARGET_AMBIGUOUS', path, 'place cannot use within and near at the same time.');
    }
    if (hasNear && hasBetween) {
      this.error('PLACE_TARGET_AMBIGUOUS', path, 'place cannot use between and near at the same time.');
    }
    if (hasNear && 'at' in place && place.at !== undefined) {
      this.error('PLACE_TARGET_AMBIGUOUS', path, 'place cannot use at and near at the same time.');
    }
    if ('side' in place && place.side !== undefined && !hasNear) {
      this.error('PLACE_SIDE_REQUIRES_NEAR', `${path}.side`, 'place.side is only meaningful together with place.near.');
    }
    if ('at' in place && place.at !== undefined) {
      if (hasBetween) {
        if (!(BETWEEN_ALIGNS as readonly string[]).includes(String(place.at))) {
          this.error(
            'PLACE_BETWEEN_ANCHOR_INVALID',
            `${path}.at`,
            'between only supports at: center, start or end.',
            `Received "${String(place.at)}".`,
          );
        }
      } else {
        this.semanticString(place.at, `${path}.at`, 'placement', PLACEMENT_ANCHORS, false);
      }
    }
    if ('within' in place && place.within !== undefined) {
      this.string(place.within, `${path}.within`, { nonEmpty: true });
    }
    if ('near' in place && place.near !== undefined) {
      this.string(place.near, `${path}.near`, { nonEmpty: true });
    }
    if ('side' in place && place.side !== undefined) {
      this.string(place.side, `${path}.side`, { values: ['above', 'below', 'left', 'right', 'auto'] });
    }
    if ('inset' in place && place.inset !== undefined) {
      this.number(place.inset, `${path}.inset`, { min: 0, max: MAX_SPACING });
    }
    if ('offset' in place && place.offset !== undefined) {
      const offset = this.object(place.offset, `${path}.offset`, ['x', 'y']);
      if (offset) {
        if ('x' in offset && offset.x !== undefined) this.number(offset.x, `${path}.offset.x`);
        if ('y' in offset && offset.y !== undefined) this.number(offset.y, `${path}.offset.y`);
      }
    }
    if (hasBetween) {
      if (mode !== 'flow') {
        this.error('PLACE_BETWEEN_REQUIRES_FLOW', `${path}.between`, 'between is only available in flow layout.');
      }
      if (place.within !== undefined) {
        this.error('PLACE_TARGET_AMBIGUOUS', path, 'place cannot use within and between at the same time.');
      }
      const refs = this.array(place.between, `${path}.between`);
      if (refs) {
        if (refs.length !== 2) {
          this.error('PLACE_BETWEEN_INVALID', `${path}.between`, 'between requires exactly two sibling references.');
        }
        const ids: (string | undefined)[] = [];
        refs.forEach((item, index) => {
          ids.push(this.string(item, `${path}.between[${index}]`, { nonEmpty: true }));
        });
        const [first, second] = ids;
        if (first !== undefined && second !== undefined && first === second) {
          this.error('PLACE_BETWEEN_INVALID', `${path}.between`, 'between must reference two different siblings.');
        }
      }
    }
  }

  temporalRef(value: unknown, path: string, depth = 0): void {
    if (depth > 32) {
      this.error('TEMPORAL_REF_TOO_DEEP', path, 'Temporal reference nesting is too deep.');
      return;
    }
    if (typeof value === 'number') {
      this.number(value, path, { integer: true, min: 0 });
      return;
    }
    if (typeof value === 'string') {
      if (value.length === 0) {
        this.error('INTENT_EMPTY', path, 'Temporal reference cannot be empty.');
        return;
      }
      if (value !== 'start' && !/^[^\s.]+(?:\.[^\s.]+)*$/u.test(value)) {
        this.error('INVALID_TEMPORAL_REF', path, `Unsupported temporal reference "${value}".`);
      }
      return;
    }
    if (isPlainObject(value)) {
      if ('op' in value) {
        const ref = this.object(value, path, ['op', 'refs']);
        if (!ref) return;
        this.string(this.required(ref, 'op', path), `${path}.op`, { values: ['latest', 'earliest'] });
        const refs = this.array(this.required(ref, 'refs', path), `${path}.refs`);
        if (refs) {
          if (refs.length === 0) this.error('INTENT_EMPTY', `${path}.refs`, 'At least one reference is required.');
          refs.forEach((item, index) => this.temporalRef(item, `${path}.refs[${index}]`, depth + 1));
        }
        return;
      }
      if ('base' in value) {
        const ref = this.object(value, path, ['base', 'offsetFrames']);
        if (!ref) return;
        this.temporalRef(this.required(ref, 'base', path), `${path}.base`, depth + 1);
        if ('offsetFrames' in ref && ref.offsetFrames !== undefined) {
          this.number(ref.offsetFrames, `${path}.offsetFrames`, { integer: true });
        }
        return;
      }
      this.error('INVALID_TEMPORAL_REF', path, 'Temporal object must use {op, refs} or {base, offsetFrames}.');
      return;
    }
    this.error('INVALID_TEMPORAL_REF', path, 'Temporal reference must be a frame, a name, or a restricted object.');
  }

  duration(value: unknown, path: string): void {
    const duration = this.object(value, path, ['frames', 'seconds', 'extent', 'motion']);
    if (!duration) return;
    const keys = Object.keys(duration).filter((key) => duration[key] !== undefined);
    if (keys.length !== 1) {
      this.error('INVALID_DURATION', path, 'Duration must specify exactly one of frames/seconds/extent/motion.');
      return;
    }
    if ('frames' in duration && duration.frames !== undefined) {
      this.number(duration.frames, `${path}.frames`, { integer: true, min: 0 });
    }
    if ('seconds' in duration && duration.seconds !== undefined) {
      const seconds = this.object(duration.seconds, `${path}.seconds`, ['numerator', 'denominator']);
      if (seconds) {
        this.number(this.required(seconds, 'numerator', `${path}.seconds`), `${path}.seconds.numerator`, { integer: true, min: 0 });
        this.number(this.required(seconds, 'denominator', `${path}.seconds`), `${path}.seconds.denominator`, { integer: true, positive: true });
        if (!isRational(duration.seconds)) this.error('INVALID_RATIONAL', `${path}.seconds`, 'Seconds must be a valid rational.');
      }
    }
    if ('extent' in duration && duration.extent !== undefined) {
      this.string(duration.extent, `${path}.extent`, { nonEmpty: true });
    }
    if ('motion' in duration && duration.motion !== undefined) {
      this.string(duration.motion, `${path}.motion`, { nonEmpty: true });
    }
  }

  layout(value: unknown, path: string): void {
    const layout = this.object(value, path, ['mode', 'direction', 'gap', 'padding', 'align', 'justify']);
    if (!layout) return;
    const mode = this.string(this.required(layout, 'mode', path), `${path}.mode`, { values: LAYOUT_MODES });
    if (mode !== undefined && mode !== 'flow') {
      for (const key of ['direction', 'align', 'justify'] as const) {
        if (layout[key] !== undefined) {
          this.error('LAYOUT_FIELD_NOT_APPLICABLE', `${path}.${key}`, `"${key}" only applies to flow layout.`);
        }
      }
    }
    if ('direction' in layout && layout.direction !== undefined) {
      this.string(layout.direction, `${path}.direction`, { values: FLOW_DIRECTIONS });
    }
    if ('align' in layout && layout.align !== undefined) {
      this.string(layout.align, `${path}.align`, { values: CROSS_ALIGNS });
    }
    if ('justify' in layout && layout.justify !== undefined) {
      this.string(layout.justify, `${path}.justify`, { values: MAIN_JUSTIFIES });
    }
    for (const key of ['gap', 'padding'] as const) {
      if (layout[key] !== undefined) {
        this.spacing(layout[key], `${path}.${key}`);
      }
    }
  }

  /** Group layout: flow-only, same numeric spacing vocabulary as the root. */
  groupLayout(value: unknown, path: string): void {
    const layout = this.object(value, path, ['mode', 'direction', 'gap', 'padding', 'align', 'justify']);
    if (!layout) return;
    if ('mode' in layout && layout.mode !== undefined) {
      if (typeof layout.mode !== 'string' || !(GROUP_MODES as readonly string[]).includes(layout.mode)) {
        this.error('GROUP_MODE_UNSUPPORTED', `${path}.mode`, 'A group only supports mode "flow" in v4.');
      }
    }
    if ('direction' in layout && layout.direction !== undefined) {
      this.string(layout.direction, `${path}.direction`, { values: FLOW_DIRECTIONS });
    }
    if ('align' in layout && layout.align !== undefined) {
      this.string(layout.align, `${path}.align`, { values: CROSS_ALIGNS });
    }
    if ('justify' in layout && layout.justify !== undefined) {
      this.string(layout.justify, `${path}.justify`, { values: MAIN_JUSTIFIES });
    }
    for (const key of ['gap', 'padding'] as const) {
      if (layout[key] !== undefined) {
        this.spacing(layout[key], `${path}.${key}`);
      }
    }
  }
}

function validateChild(validation: Validation, value: unknown, path: string, mode: string, inGroup = false): void {
  const common = ['id', 'type', 'role'];
  if (!isPlainObject(value)) {
    validation.error('INTENT_TYPE', path, 'Expected a child object.');
    return;
  }
  const type = value.type;
  if (typeof type !== 'string') {
    validation.error('INTENT_REQUIRED', `${path}.type`, 'Child requires a string "type".');
    return;
  }

  const layoutFields = ['size', 'place', 'frame', 'span'];
  const allowed: Record<string, string[]> = {
    rect: [...common, ...layoutFields, 'fill', 'stroke', 'strokeWidth', 'radius'],
    ellipse: [...common, ...layoutFields, 'fill', 'stroke', 'strokeWidth'],
    text: [...common, ...layoutFields, 'text', 'textStyle', 'align', 'fill'],
    image: [...common, ...layoutFields, 'asset', 'fit'],
    video: [...common, ...layoutFields, 'asset', 'fit'],
    shape: [...common, ...layoutFields, 'shape', 'inputs'],
    path: [...common, 'points', 'closed', 'stroke', 'strokeWidth', 'fill'],
    'node-instance': [...common, ...layoutFields, 'definition', 'inputs', 'slots', 'windowOffset', 'style'],
    group: [...common, ...layoutFields, 'layout', 'children'],
  };
  if (type === 'slot' && validation.allowSlots) {
    allowed.slot = [...common, ...layoutFields, 'name'];
  }
  const keys = Object.hasOwn(allowed, type) ? allowed[type] : undefined;
  if (keys === undefined) {
    validation.error('UNSUPPORTED_CHILD_KIND', `${path}.type`, `Unsupported child type "${type}".`);
    return;
  }
  const child = validation.object(value, path, keys);
  if (!child) return;
  if ('span' in child && child.span !== undefined) {
    validation.string(child.span, `${path}.span`, { values: ['single', 'double', 'full'] });
  }
  validation.id(validation.required(child, 'id', path), `${path}.id`);
  if ('role' in child && child.role !== undefined) {
    validation.string(child.role, `${path}.role`, { values: ELEMENT_ROLES });
  }

  // Layout escape hatch and semantic placement are mutually exclusive.
  if (type === 'path') {
    if (inGroup) {
      validation.error(
        'PATH_IN_GROUP_UNSUPPORTED',
        path,
        'A path is node-local self-positioned geometry and cannot live inside a group.',
      );
    }
    if ('size' in child || 'place' in child || 'frame' in child) {
      validation.error('PATH_LAYOUT_FORBIDDEN', path, 'A path is self-positioned geometry and cannot use size/place/frame.');
    }
  } else if (mode === 'free') {
    if ('place' in child && child.place !== undefined) {
      validation.error('LAYOUT_FIELD_NOT_APPLICABLE', `${path}.place`, 'place is not available in free layout; use frame.');
    }
    if ('size' in child && child.size !== undefined) {
      validation.error('LAYOUT_FIELD_NOT_APPLICABLE', `${path}.size`, 'size is not available in free layout; use frame.');
    }
    if (!('frame' in child) || child.frame === undefined) {
      validation.error('LAYOUT_FRAME_REQUIRED', `${path}.frame`, 'free layout requires an explicit frame for every element.');
    } else {
      validation.fixedFrame(child.frame, `${path}.frame`);
    }
  } else {
    if ('frame' in child && child.frame !== undefined) {
      validation.error('LAYOUT_FRAME_NOT_ALLOWED', `${path}.frame`, 'frame is only available in free layout; use size/place.');
    }
    if ('size' in child && child.size !== undefined) validation.sizeIntent(child.size, `${path}.size`);
    if ('place' in child && child.place !== undefined) validation.placement(child.place, `${path}.place`, mode);
  }

  switch (type) {
    case 'rect':
    case 'ellipse':
      if ('fill' in child && child.fill !== undefined) validation.paint(child.fill, `${path}.fill`);
      if ('stroke' in child && child.stroke !== undefined) validation.paint(child.stroke, `${path}.stroke`);
      if ('strokeWidth' in child && child.strokeWidth !== undefined) {
        validation.strokeWidth(child.strokeWidth, `${path}.strokeWidth`);
      }
      if (type === 'rect' && 'radius' in child && child.radius !== undefined) {
        validation.radius(child.radius, `${path}.radius`);
      }
      break;
    case 'text': {
      const text = validation.required(child, 'text', path);
      if (typeof text !== 'string') validation.error('INTENT_TYPE', `${path}.text`, 'Expected a string.');
      if ('textStyle' in child && child.textStyle !== undefined) {
        validation.string(child.textStyle, `${path}.textStyle`, { values: TEXT_STYLES });
      }
      if ('align' in child && child.align !== undefined) {
        validation.string(child.align, `${path}.align`, { values: ALIGNS });
      }
      if ('fill' in child && child.fill !== undefined) validation.paint(child.fill, `${path}.fill`);
      break;
    }
    case 'image':
      validation.string(validation.required(child, 'asset', path), `${path}.asset`, { nonEmpty: true });
      if ('fit' in child && child.fit !== undefined) validation.string(child.fit, `${path}.fit`, { values: FITS });
      break;
    case 'video':
      validation.string(validation.required(child, 'asset', path), `${path}.asset`, { nonEmpty: true });
      if ('fit' in child && child.fit !== undefined) validation.string(child.fit, `${path}.fit`, { values: FITS });
      break;
    case 'shape': {
      validation.string(validation.required(child, 'shape', path), `${path}.shape`, { nonEmpty: true });
      if ('inputs' in child && child.inputs !== undefined && !isPlainObject(child.inputs)) {
        validation.error('INTENT_TYPE', `${path}.inputs`, 'Shape inputs must be a JSON object.');
      }
      break;
    }
    case 'path': {
      const points = validation.array(validation.required(child, 'points', path), `${path}.points`);
      if (points) {
        if (points.length < 2) validation.error('INTENT_RANGE', `${path}.points`, 'A path needs at least two points.');
        points.forEach((point, index) => {
          const item = validation.object(point, `${path}.points[${index}]`, ['x', 'y']);
          if (!item) return;
          validation.number(validation.required(item, 'x', `${path}.points[${index}]`), `${path}.points[${index}].x`);
          validation.number(validation.required(item, 'y', `${path}.points[${index}]`), `${path}.points[${index}].y`);
        });
      }
      if ('closed' in child && child.closed !== undefined) validation.boolean(child.closed, `${path}.closed`);
      if ('stroke' in child && child.stroke !== undefined) validation.paint(child.stroke, `${path}.stroke`);
      if ('strokeWidth' in child && child.strokeWidth !== undefined) {
        validation.strokeWidth(child.strokeWidth, `${path}.strokeWidth`);
      }
      if ('fill' in child && child.fill !== undefined) validation.paint(child.fill, `${path}.fill`);
      break;
    }
    case 'node-instance':
      validation.string(validation.required(child, 'definition', path), `${path}.definition`, { nonEmpty: true });
      if ('inputs' in child && child.inputs !== undefined) {
        if (!isPlainObject(child.inputs)) validation.error('INTENT_TYPE', `${path}.inputs`, 'Expected an object.');
      }
      if ('slots' in child && child.slots !== undefined) {
        if (!isPlainObject(child.slots)) {
          validation.error('INTENT_TYPE', `${path}.slots`, 'Expected an object of NodeIntent roots.');
        } else {
          if (validation.specVersion !== '6') {
            validation.error(
              'SLOT_REQUIRES_V6',
              `${path}.slots`,
              'Black-box slots require intent specVersion "6".',
              `Intent specVersion: "${validation.specVersion ?? '(missing)'}".`,
            );
          }
          for (const [name, content] of Object.entries(child.slots)) {
            if (isUnsafeKey(name)) {
              validation.error(
                'INTENT_ID_RESERVED',
                `${path}.slots.${name}`,
                `Slot name "${name}" collides with an object prototype property and cannot be used.`,
                'Slot names may not be "__proto__", "prototype", "constructor" or an Object.prototype member.',
              );
            }
            if (!isPlainObject(content)) {
              validation.error('INTENT_TYPE', `${path}.slots.${name}`, 'Expected a NodeIntent root object.');
            }
          }
          const slotNames = Object.keys(child.slots);
          if (slotNames.length > 16) {
            validation.error(
              'INTENT_TOO_LARGE',
              `${path}.slots`,
              `The instance declares ${slotNames.length} slots; the limit is 16.`,
            );
          }
        }
      }
      if ('windowOffset' in child && child.windowOffset !== undefined) {
        validation.number(child.windowOffset, `${path}.windowOffset`, { integer: true, min: 0 });
      }
      if ('style' in child && child.style !== undefined) {
        validation.string(child.style, `${path}.style`, { nonEmpty: true });
      }
      break;
    case 'slot': {
      const slotName = validation.string(validation.required(child, 'name', path), `${path}.name`, { nonEmpty: true });
      if (slotName !== undefined && isUnsafeKey(slotName)) {
        validation.error(
          'INTENT_ID_RESERVED',
          `${path}.name`,
          `Slot name "${slotName}" collides with an object prototype property and cannot be used.`,
          'Slot names may not be "__proto__", "prototype", "constructor" or an Object.prototype member.',
        );
      }
      break;
    }
    case 'group': {
      if ('layout' in child && child.layout !== undefined) {
        validation.groupLayout(child.layout, `${path}.layout`);
      }
      const children = validation.array(validation.required(child, 'children', path), `${path}.children`);
      children?.forEach((item, index) => {
        validateChild(validation, item, `${path}.children[${index}]`, 'flow', true);
      });
      break;
    }
    default:
      break;
  }
}

function validateRelationLabel(validation: Validation, value: unknown, path: string): void {
  const label = validation.object(value, path, ['text', 'textStyle', 'align', 'side']);
  if (!label) return;
  const rawText = validation.required(label, 'text', path);
  if (typeof rawText !== 'string') {
    validation.error('INTENT_TYPE', `${path}.text`, 'Expected a string.');
  } else if (rawText.trim().length === 0) {
    validation.error('RELATION_LABEL_INVALID', `${path}.text`, 'A relation label cannot be empty.');
  } else {
    const codePoints = Array.from(rawText).length;
    if (codePoints > MAX_RELATION_LABEL_CHARS) {
      validation.error(
        'RELATION_LABEL_INVALID',
        `${path}.text`,
        `A relation label may be at most ${MAX_RELATION_LABEL_CHARS} characters.`,
        `Received ${codePoints}.`,
      );
    }
    if (/[\r\n]/u.test(rawText)) {
      validation.error('RELATION_LABEL_INVALID', `${path}.text`, 'A relation label must be a single line.');
    }
  }
  if ('textStyle' in label && label.textStyle !== undefined) {
    validation.string(label.textStyle, `${path}.textStyle`, { values: TEXT_STYLES });
  }
  if ('align' in label && label.align !== undefined) {
    validation.string(label.align, `${path}.align`, { values: LABEL_ALIGNS });
  }
  if ('side' in label && label.side !== undefined) {
    validation.string(label.side, `${path}.side`, { values: LABEL_SIDES });
  }
}

function validateRelation(validation: Validation, value: unknown, path: string, _mode: string): void {
  const relation = validation.object(value, path, ['id', 'type', 'algorithm', 'from', 'to', 'target', 'text', 'preferred', 'shape', 'avoid', 'avoidFrames', 'stroke', 'strokeWidth', 'render', 'label']);
  if (!relation) return;
  validation.id(validation.required(relation, 'id', path), `${path}.id`);
  const kind = validation.semanticString(validation.required(relation, 'type', path), `${path}.type`, 'relation', RELATION_KINDS);
  if ('algorithm' in relation && relation.algorithm !== undefined) {
    validation.string(relation.algorithm, `${path}.algorithm`, { nonEmpty: true });
  }

  for (const side of ['from', 'to', 'target'] as const) {
    if (!(side in relation) || relation[side] === undefined) continue;
    const endpoint = validation.object(relation[side], `${path}.${side}`, ['ref', 'anchor']);
    if (!endpoint) continue;
    validation.string(validation.required(endpoint, 'ref', `${path}.${side}`), `${path}.${side}.ref`, { nonEmpty: true });
    if ('anchor' in endpoint && endpoint.anchor !== undefined) {
      const anchor = validation.string(endpoint.anchor, `${path}.${side}.anchor`, { nonEmpty: true });
      if (anchor !== undefined && anchor !== 'auto'
        && (isUnsafeKey(anchor) || !/^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)*$/u.test(anchor))) {
        validation.error('INTENT_ENUM', `${path}.${side}.anchor`, `Unsupported anchor name "${anchor}".`, 'Use a standard anchor or a declared kebab-case public name.');
      }
    }
  }
  if (kind === 'connect' || kind === 'compare-bracket') {
    if (relation.from === undefined) validation.error('INTENT_REQUIRED', `${path}.from`, 'This relation kind requires from/to endpoints.');
    if (relation.to === undefined) validation.error('INTENT_REQUIRED', `${path}.to`, 'This relation kind requires from/to endpoints.');
  } else if (relation.target === undefined) {
    validation.error('INTENT_REQUIRED', `${path}.target`, 'This relation kind requires a target endpoint.');
  }
  if ('text' in relation && relation.text !== undefined) {
    validation.string(relation.text, `${path}.text`, { nonEmpty: true });
  }
  if ('preferred' in relation && relation.preferred !== undefined) {
    validation.string(relation.preferred, `${path}.preferred`, { values: ['above', 'below', 'left', 'right'] });
  }
  if ('shape' in relation && relation.shape !== undefined) {
    validation.string(relation.shape, `${path}.shape`, { values: ['rect', 'ellipse'] });
  }

  if ('avoid' in relation && relation.avoid !== undefined) {
    validation.string(relation.avoid, `${path}.avoid`, { values: ['important-content', 'none'] });
  }
  if ('avoidFrames' in relation && relation.avoidFrames !== undefined) {
    // Optional obstacle hint in node coordinates. It never positions content,
    // so it is legal in every layout mode.
    const frames = validation.array(relation.avoidFrames, `${path}.avoidFrames`);
    frames?.forEach((frame, index) => validation.fixedFrame(frame, `${path}.avoidFrames[${index}]`));
  }
  if ('stroke' in relation && relation.stroke !== undefined) validation.paint(relation.stroke, `${path}.stroke`);
  if ('strokeWidth' in relation && relation.strokeWidth !== undefined) {
    validation.strokeWidth(relation.strokeWidth, `${path}.strokeWidth`);
  }
  if ('label' in relation && relation.label !== undefined) {
    validateRelationLabel(validation, relation.label, `${path}.label`);
  }
  if ('render' in relation && relation.render !== undefined) {
    validateRelationRender(validation, relation.render, `${path}.render`);
  }
}

/** Closed render policy: unknown fields and unknown enum values are errors. */
function validateRelationRender(validation: Validation, value: unknown, path: string): void {
  const render = validation.object(value, path, ['strokePattern', 'markerEnd', 'crossing']);
  if (!render) return;
  if ('strokePattern' in render && render.strokePattern !== undefined) {
    validation.string(render.strokePattern, `${path}.strokePattern`, { values: STROKE_PATTERNS });
  }
  if ('markerEnd' in render && render.markerEnd !== undefined) {
    validation.string(render.markerEnd, `${path}.markerEnd`, { values: MARKER_MODES });
  }
  if ('crossing' in render && render.crossing !== undefined) {
    validation.string(render.crossing, `${path}.crossing`, { values: CROSSING_POLICIES });
  }
}

function validateMotion(validation: Validation, value: unknown, path: string): void {
  const motion = validation.object(value, path, ['id', 'preset', 'target', 'after', 'with', 'window', 'duration', 'minFrames', 'maxFrames']);
  if (!motion) return;
  if ('id' in motion && motion.id !== undefined) validation.id(motion.id, `${path}.id`);
  validation.semanticString(validation.required(motion, 'preset', path), `${path}.preset`, 'motion', MOTION_PRESETS);

  const target = validation.required(motion, 'target', path);
  if (typeof target === 'string') {
    validation.string(target, `${path}.target`, { nonEmpty: true });
  } else if (Array.isArray(target)) {
    if (target.length === 0) validation.error('INTENT_EMPTY', `${path}.target`, 'Target list cannot be empty.');
    target.forEach((item, index) => validation.string(item, `${path}.target[${index}]`, { nonEmpty: true }));
  } else {
    validation.error('INTENT_TYPE', `${path}.target`, 'Target must be a string or an array of strings.');
  }

  for (const key of ['after', 'with'] as const) {
    if (!(key in motion) || motion[key] === undefined) continue;
    const refs = validation.array(motion[key], `${path}.${key}`);
    if (refs) {
      if (refs.length === 0) validation.error('INTENT_EMPTY', `${path}.${key}`, 'Reference list cannot be empty.');
      refs.forEach((item, index) => validation.string(item, `${path}.${key}[${index}]`, { nonEmpty: true }));
    }
  }
  if (motion.after !== undefined && motion.with !== undefined) {
    validation.error('MOTION_AMBIGUOUS_TIMING', path, 'A motion may use after or with, not both.');
  }
  if ('window' in motion && motion.window !== undefined) validation.string(motion.window, `${path}.window`, { nonEmpty: true });
  if ('duration' in motion && motion.duration !== undefined) validation.duration(motion.duration, `${path}.duration`);
  if ('minFrames' in motion && motion.minFrames !== undefined) {
    validation.number(motion.minFrames, `${path}.minFrames`, { integer: true, min: 0 });
  }
  if ('maxFrames' in motion && motion.maxFrames !== undefined) {
    validation.number(motion.maxFrames, `${path}.maxFrames`, { integer: true, min: 0 });
  }
  if (typeof motion.minFrames === 'number' && typeof motion.maxFrames === 'number' && motion.maxFrames < motion.minFrames) {
    validation.error('INTENT_RANGE', `${path}.maxFrames`, 'maxFrames must be >= minFrames.');
  }
}

function validateTimeline(validation: Validation, value: unknown, path: string): void {
  const timeline = validation.object(value, path, ['windows', 'instants', 'extents', 'end', 'quantize']);
  if (!timeline) return;

  if ('windows' in timeline && timeline.windows !== undefined) {
    const windows = validation.array(timeline.windows, `${path}.windows`);
    windows?.forEach((item, index) => {
      const windowPath = `${path}.windows[${index}]`;
      const window = validation.object(item, windowPath, ['id', 'from', 'until', 'for']);
      if (!window) return;
      validation.id(validation.required(window, 'id', windowPath), `${windowPath}.id`);
      const present = (['from', 'until', 'for'] as const).filter((key) => window[key] !== undefined);
      if (present.length !== 2) {
        validation.error('TEMPORAL_WINDOW_ARITY', windowPath, 'A window must specify exactly two of from/until/for.');
      }
      if ('from' in window && window.from !== undefined) validation.temporalRef(window.from, `${windowPath}.from`);
      if ('until' in window && window.until !== undefined) validation.temporalRef(window.until, `${windowPath}.until`);
      if ('for' in window && window.for !== undefined) validation.duration(window.for, `${windowPath}.for`);
    });
  }

  if ('instants' in timeline && timeline.instants !== undefined) {
    const instants = validation.array(timeline.instants, `${path}.instants`);
    instants?.forEach((item, index) => {
      const instantPath = `${path}.instants[${index}]`;
      const instant = validation.object(item, instantPath, ['id', 'at']);
      if (!instant) return;
      validation.id(validation.required(instant, 'id', instantPath), `${instantPath}.id`);
      validation.temporalRef(validation.required(instant, 'at', instantPath), `${instantPath}.at`);
    });
  }

  if ('extents' in timeline && timeline.extents !== undefined) {
    const extents = validation.array(timeline.extents, `${path}.extents`);
    extents?.forEach((item, index) => {
      const extentPath = `${path}.extents[${index}]`;
      const extent = validation.object(item, extentPath, ['id', 'frameRate', 'frameCount']);
      if (!extent) return;
      validation.id(validation.required(extent, 'id', extentPath), `${extentPath}.id`);
      const rate = validation.object(validation.required(extent, 'frameRate', extentPath), `${extentPath}.frameRate`, ['numerator', 'denominator']);
      if (rate) {
        validation.number(validation.required(rate, 'numerator', `${extentPath}.frameRate`), `${extentPath}.frameRate.numerator`, { integer: true, positive: true });
        validation.number(validation.required(rate, 'denominator', `${extentPath}.frameRate`), `${extentPath}.frameRate.denominator`, { integer: true, positive: true });
      }
      validation.number(validation.required(extent, 'frameCount', extentPath), `${extentPath}.frameCount`, { integer: true, min: 0 });
    });
  }

  if ('end' in timeline && timeline.end !== undefined) {
    const end = timeline.end;
    if (typeof end === 'number') {
      validation.number(end, `${path}.end`, { integer: true, min: 1 });
    } else {
      const spec = validation.object(end, `${path}.end`, ['op', 'refs']);
      if (spec) {
        validation.string(validation.required(spec, 'op', `${path}.end`), `${path}.end.op`, { values: ['latest', 'earliest'] });
        const refs = validation.array(validation.required(spec, 'refs', `${path}.end`), `${path}.end.refs`);
        if (refs) {
          if (refs.length === 0) validation.error('INTENT_EMPTY', `${path}.end.refs`, 'At least one reference is required.');
          refs.forEach((item, index) => validation.temporalRef(item, `${path}.end.refs[${index}]`));
        }
      }
    }
  }

  if ('quantize' in timeline && timeline.quantize !== undefined) {
    validation.string(timeline.quantize, `${path}.quantize`, { values: QUANTIZATIONS });
  }
}

/**
 * Structural validation only. It answers "can this intent be understood?",
 * never "is this visually feasible?" — spatial conflicts belong to the solver.
 *
 * When a catalog is supplied, semantic values (motion presets, relation kinds,
 * size scales, placement anchors) are validated against the selected Algorithm
 * Set. Field names and shapes remain strictly closed.
 */
export function validateIntent(
  intent: unknown,
  semantics?: SemanticCapabilityCatalog,
  options: { allowSlots?: boolean; allowPublish?: boolean } = {},
): Diagnostic[] {
  const validation = new Validation(semantics, options);
  const root = validation.object(intent, '$', [
    'specVersion', 'nodeId', 'definition', 'inputs', 'layout', 'children', 'relations', 'timeline', 'motions', 'style', 'motionMood',
    ...(validation.allowPublish ? ['publish'] : []),
  ]);
  if (!root) return validation.diagnostics;

  const version = validation.required(root, 'specVersion', '$');
  const supported = SUPPORTED_INTENT_SPEC_VERSIONS as readonly string[];
  if (typeof version === 'string') {
    validation.specVersion = version;
  }
  if (typeof version === 'string' && !supported.includes(version)) {
    validation.error('INTENT_UNSUPPORTED_VERSION', '$.specVersion', `Unsupported intent spec version "${version}".`, `Supported: ${SUPPORTED_INTENT_SPEC_VERSIONS.join(', ')}.`);
  } else if (typeof version !== 'string') {
    validation.error('INTENT_TYPE', '$.specVersion', 'Expected a string.');
  }

  validation.id(validation.required(root, 'nodeId', '$'), '$.nodeId');
  if ('definition' in root && root.definition !== undefined) validation.string(root.definition, '$.definition', { nonEmpty: true });
  if ('style' in root && root.style !== undefined) validation.string(root.style, '$.style', { nonEmpty: true });
  if ('motionMood' in root && root.motionMood !== undefined) {
    validation.string(root.motionMood, '$.motionMood', { values: MOTION_MOODS });
  }
  if (validation.allowPublish && 'publish' in root && root.publish !== undefined) {
    const publish = validation.object(root.publish, '$.publish', ['anchors']);
    if (publish && 'anchors' in publish && publish.anchors !== undefined) {
      if (!isPlainObject(publish.anchors)) {
        validation.error('INTENT_TYPE', '$.publish.anchors', 'Expected an object of point anchors.');
      } else {
        const names = Object.keys(publish.anchors);
        if (names.length > 32) {
          validation.error('INTENT_TOO_LARGE', '$.publish.anchors', `The publication declares ${names.length} anchors; the limit is 32.`);
        }
        for (const [name, target] of Object.entries(publish.anchors)) {
          if (isUnsafeKey(name) || !/^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)*$/u.test(name)) {
            validation.error('INTENT_ENUM', `$.publish.anchors.${name}`, `Unsupported public anchor name "${name}".`, 'Use kebab-case names or namespace.kebab names.');
          }
          const entry = validation.object(target, `$.publish.anchors.${name}`, ['ref', 'at']);
          if (!entry) continue;
          validation.string(validation.required(entry, 'ref', `$.publish.anchors.${name}`), `$.publish.anchors.${name}.ref`, { nonEmpty: true });
          if ('at' in entry && entry.at !== undefined) {
            validation.string(entry.at, `$.publish.anchors.${name}.at`, { values: POINT_ANCHOR_NAMES });
          }
        }
      }
    }
  }

  let mode = 'flow';
  if ('layout' in root && root.layout !== undefined) {
    validation.layout(root.layout, '$.layout');
    if (isPlainObject(root.layout) && typeof root.layout.mode === 'string') mode = root.layout.mode;
  }

  if ('inputs' in root && root.inputs !== undefined) {
    if (!isPlainObject(root.inputs)) {
      validation.error('INTENT_TYPE', '$.inputs', 'Expected an object.');
    } else {
      try {
        assertJsonSafe(root.inputs, '$.inputs');
      } catch (error) {
        if (error instanceof JsonSafetyError) {
          validation.error('INTENT_NON_SERIALIZABLE', error.path, error.message);
        } else {
          throw error;
        }
      }
    }
  }

  if ('children' in root && root.children !== undefined) {
    const children = validation.array(root.children, '$.children');
    children?.forEach((child, index) => validateChild(validation, child, `$.children[${index}]`, mode));
  }
  if ('relations' in root && root.relations !== undefined) {
    const relations = validation.array(root.relations, '$.relations');
    relations?.forEach((relation, index) => validateRelation(validation, relation, `$.relations[${index}]`, mode));
  }

  // Tree-wide invariants: ids are one flat namespace, groups are bounded, and
  // a group is never a relation endpoint (it has a frame but is not drawable).
  const tree = indexTree(root as unknown as NodeIntent);
  for (const duplicate of tree.duplicateIds) {
    for (const duplicatePath of duplicate.paths.slice(1)) {
      validation.error('DUPLICATE_ID', `${duplicatePath}.id`, `Duplicate child id "${duplicate.id}".`);
    }
  }
  if (tree.total > MAX_INTENT_CHILDREN) {
    validation.error(
      'INTENT_TOO_LARGE',
      '$.children',
      `The intent declares ${tree.total} children across all containers; the limit is ${MAX_INTENT_CHILDREN}.`,
    );
  }
  for (const entry of tree.entries) {
    if (isPlainObject(entry.child) && entry.child.type === 'group' && entry.depth > MAX_GROUP_DEPTH) {
      validation.error(
        'GROUP_DEPTH_EXCEEDED',
        entry.path,
        `Group nesting exceeds the maximum depth of ${MAX_GROUP_DEPTH}.`,
      );
    }
  }
  if (Array.isArray(root.relations)) {
    root.relations.forEach((rawRelation, index) => {
      if (!isPlainObject(rawRelation)) return;
      for (const side of ['from', 'to', 'target'] as const) {
        const endpoint = rawRelation[side];
        if (!isPlainObject(endpoint) || typeof endpoint.ref !== 'string') continue;
        if (tree.byId.get(endpoint.ref)?.child.type === 'group') {
          validation.error(
            'RELATION_ENDPOINT_GROUP',
            `$.relations[${index}].${side}.ref`,
            `Relation endpoint "${endpoint.ref}" is a group; connect its children instead.`,
          );
        }
      }
    });
  }
  if ('motions' in root && root.motions !== undefined) {
    const motions = validation.array(root.motions, '$.motions');
    motions?.forEach((motion, index) => validateMotion(validation, motion, `$.motions[${index}]`));
  }
  if ('timeline' in root && root.timeline !== undefined) {
    validateTimeline(validation, root.timeline, '$.timeline');
  }

  return validation.diagnostics;
}
