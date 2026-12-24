/**
 * ComponentDeclaration@1 -> NodeDefinition.
 *
 * `compileComponentDeclaration` is a pure function: the same declaration and
 * the same algorithm set always produce the same definition and the same
 * `declarationHash`. It validates the declaration against a closed grammar and
 * returns an ordinary `NodeDefinition` whose `template` resolves the two
 * permitted expressions against the viewport the compiler hands it.
 *
 * What this module does NOT do, on purpose:
 *   - evaluate anything (no `eval`, no `new Function`, no template strings);
 *   - define its own motion or layout algorithm;
 *   - keep its own list of motion preset names (it reads the target Algorithm
 *     Set's `selections.motion`, which core already validated).
 */

import { createHash } from 'node:crypto';

import { stableStringify, isPlainObject } from 'semantic-node-compiler';
import type { ChildIntent, MotionPresetName, NodeIntent, TimelineIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';
import {
  DECLARATION_PRIMITIVES,
  MAX_DECLARATION_CHILDREN,
  MAX_DECLARATION_INPUT_PROPERTIES,
  MAX_DECLARATION_MOTIONS,
  MAX_DECLARATION_PATH_POINTS,
  MAX_DECLARATION_STRING_LENGTH,
  type ComponentDeclaration,
} from './types.js';
import {
  DeclarationRuntimeError,
  declarationError,
  type DeclarationDiagnostic,
} from './diagnostics.js';
import {
  assertFrameInside,
  isInputKey,
  parseLength,
  parseText,
  resolveLength,
  type ParsedText,
} from './expressions.js';

export { DECLARATION_DIAGNOSTIC_CODES } from './diagnostics.js';
export type { DeclarationDiagnostic, DeclarationDiagnosticCode } from './diagnostics.js';
export * from './types.js';

/** The declaration spec version this interpreter implements. */
export const DECLARATION_SPEC_VERSION = '1' as const;

/** Keys allowed on the declaration root. */
const ROOT_KEYS = ['specVersion', 'name', 'version', 'description', 'component', 'inputs', 'template'] as const;

/** Keys allowed on the template. */
const TEMPLATE_KEYS = ['layout', 'children', 'motions', 'timeline'] as const;

/** Keys allowed on a layout. */
const LAYOUT_KEYS = ['mode', 'padding'] as const;

/** Keys allowed on a timeline. Mirrors the Intent v5 timeline fields a declaration needs. */
const TIMELINE_KEYS = ['end', 'windows', 'instants', 'quantize'] as const;

/** Keys allowed per primitive. Anything else is a forbidden style key. */
const CHILD_KEYS: Record<(typeof DECLARATION_PRIMITIVES)[number], readonly string[]> = {
  rect: ['id', 'type', 'role', 'frame', 'fill', 'radius'],
  ellipse: ['id', 'type', 'role', 'frame', 'fill'],
  text: ['id', 'type', 'role', 'frame', 'text', 'textStyle', 'align', 'fill'],
  path: ['id', 'type', 'role', 'points', 'closed', 'fill'],
  image: ['id', 'type', 'role', 'frame', 'asset', 'fit'],
  video: ['id', 'type', 'role', 'frame', 'asset', 'fit'],
  shape: ['id', 'type', 'role', 'frame', 'shape', 'inputs'],
};

/** Keys allowed on a motion. */
const MOTION_KEYS = ['id', 'preset', 'target'] as const;

/** Closed input-schema vocabulary (mirrors core's `InputPropertySchema`). */
const INPUT_SCHEMA_KEYS = [
  'type', 'required', 'enum', 'minimum', 'maximum', 'maxLength', 'description',
  'items', 'minItems', 'maxItems', 'properties', 'additionalProperties',
] as const;
const INPUT_TYPES = ['string', 'number', 'boolean', 'array', 'object'] as const;
const MAX_INPUT_SCHEMA_DEPTH = 8;
const MAX_INPUT_SCHEMA_NODES = 256;
const MAX_INPUT_OBJECT_PROPERTIES = 64;
const MAX_INPUT_ARRAY_ITEMS = 256;

/** Closed Catalog v2 metadata vocabulary (mirrors core's component language). */
const COMPONENT_KEYS = ['category', 'slots', 'variants', 'constraints'] as const;
const COMPONENT_CATEGORIES = [
  'narrative', 'media', 'diagram', 'data', 'education', 'product', 'brand', 'news', 'speaker', 'music',
] as const;
const COMPONENT_TONES = ['default', 'accent', 'muted', 'success', 'warning', 'danger'] as const;
const COMPONENT_DENSITIES = ['compact', 'normal', 'comfortable'] as const;
const COMPONENT_ORIENTATIONS = ['auto', 'horizontal', 'vertical'] as const;
const COMPONENT_VARIANT_KEYS = ['tones', 'densities', 'orientations', 'states'] as const;
const COMPONENT_CONSTRAINT_KEYS = ['minViewport', 'maxInputItems', 'emptyInput', 'overflow'] as const;
const COMPONENT_SLOT_KEYS = ['required', 'accepts'] as const;
const SLOT_NAME_PATTERN = /^[a-z][a-z0-9-]*$/u;
const STATE_PATTERN = /^[a-z][a-z0-9-]*$/u;

const ROLES = ['title', 'label', 'data', 'decoration', 'background'] as const;
const TEXT_STYLES = ['display', 'title', 'body', 'label', 'caption'] as const;
const ALIGNS = ['left', 'center', 'right'] as const;
const FITS = ['contain', 'cover', 'fill'] as const;
const RADIUS_TOKENS = ['none', 'card', 'pill'] as const;
const SPACING_TOKENS = ['tight', 'normal', 'loose'] as const;
const QUANTIZE = ['round', 'floor', 'ceil', 'error'] as const;

/** Identity: lower-case kebab-case, no `@` (core forbids it in names/versions). */
const NAME_PATTERN = /^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/u;
/** Versions are digits, optionally dotted, with no `@`. */
const VERSION_PATTERN = /^\d+(?:\.\d+)*$/u;
/** Paint: a core color token or a strict `#rrggbb` literal. */
const PAINT_TOKENS = ['text', 'stroke', 'accent', 'surface', 'background', 'muted'] as const;
const HEX_COLOR = /^#[0-9a-fA-F]{6}$/u;
/** A public temporal reference: `start`, a frame number, or `a.b` / `a.b.c`. */
const TEMPORAL_REF = /^(?:start|[a-z][a-z0-9-]*(?:\.[a-z][a-z0-9-]*){1,2})$/u;

export interface CompileComponentDeclarationOptions {
  /**
   * The Algorithm Set the definition will be compiled against. Only
   * `selections.motion` is read, to decide which motion presets a declaration
   * may name. Supply the real set; do not hand-build a substitute.
   */
  algorithmSet: { selections: { motion: Readonly<Record<string, string>> } };
}

export interface CompiledComponentDeclaration {
  readonly ok: true;
  readonly definition: NodeDefinition;
  /** `sha256(stableStringify(declaration))`. */
  readonly declarationHash: string;
  /** Always empty on success; present so callers can read one shape. */
  readonly diagnostics: [];
}

export interface RejectedComponentDeclaration {
  readonly ok: false;
  readonly definition: undefined;
  readonly declarationHash: string;
  readonly errors: DeclarationDiagnostic[];
  readonly diagnostics: DeclarationDiagnostic[];
}

export type CompileComponentDeclarationResult =
  | CompiledComponentDeclaration
  | RejectedComponentDeclaration;

class Validator {
  readonly errors: DeclarationDiagnostic[] = [];
  /** `(code, path)` already reported: one problem is reported once. */
  readonly #seen = new Set<string>();

  add(code: DeclarationDiagnostic['code'], path: string, message: string, detail?: string, ref?: string): void {
    // Several checks can reach the same field (the whole-tree string budget
    // and the field's own validator both see a too-long string). Report the
    // first finding per (code, path) so an Agent reads one clear message.
    const key = `${code}|${path}`;
    if (this.#seen.has(key)) return;
    this.#seen.add(key);
    this.errors.push(declarationError(code, path, message, detail, ref));
  }

  /** Rejects a string longer than the budget. Returns `undefined` when invalid. */
  boundedString(value: unknown, path: string): string | undefined {
    if (typeof value !== 'string') {
      this.add('DECLARATION_FIELD_INVALID', path, 'Expected a string.');
      return undefined;
    }
    if (value.length > MAX_DECLARATION_STRING_LENGTH) {
      this.add(
        'DECLARATION_BUDGET_EXCEEDED',
        path,
        `String is ${value.length} characters; the limit is ${MAX_DECLARATION_STRING_LENGTH}.`,
      );
      return undefined;
    }
    return value;
  }

  enum<T extends string>(value: unknown, path: string, allowed: readonly T[]): T | undefined {
    if (typeof value !== 'string' || !(allowed as readonly string[]).includes(value)) {
      this.add('DECLARATION_FIELD_INVALID', path, `Expected one of: ${allowed.join(', ')}.`, `Received ${JSON.stringify(value) ?? String(value)}.`);
      return undefined;
    }
    return value as T;
  }

  paint(value: unknown, path: string): void {
    if (typeof value !== 'string') {
      this.add('DECLARATION_FIELD_INVALID', path, 'Expected a paint string.');
      return;
    }
    if (value.length > MAX_DECLARATION_STRING_LENGTH) {
      this.add('DECLARATION_BUDGET_EXCEEDED', path, `Paint is ${value.length} characters; the limit is ${MAX_DECLARATION_STRING_LENGTH}.`);
      return;
    }
    if (value.startsWith('#')) {
      if (!HEX_COLOR.test(value)) this.add('DECLARATION_FIELD_INVALID', path, `"${value}" is not a #rrggbb color.`);
      return;
    }
    if (!(PAINT_TOKENS as readonly string[]).includes(value)) {
      this.add('DECLARATION_FIELD_INVALID', path, `Unsupported paint "${value}".`, `Allowed tokens: ${PAINT_TOKENS.join(', ')}; or a #rrggbb literal.`);
    }
  }

  object(value: unknown, path: string, allowed: readonly string[]): Record<string, unknown> | undefined {
    if (!isPlainObject(value)) {
      this.add('DECLARATION_FIELD_INVALID', path, 'Expected an object.');
      return undefined;
    }
    for (const key of Object.keys(value)) {
      if (!allowed.includes(key)) {
        this.add('DECLARATION_UNKNOWN_FIELD', `${path}.${key}`, `Unknown field "${key}".`, `Allowed fields: ${allowed.join(', ')}.`);
      }
    }
    return value;
  }

  role(value: unknown, path: string): void {
    if (value === undefined) return;
    this.enum(value, path, ROLES);
  }
}

/**
 * Walks every string in a value and reports the first that exceeds the budget.
 * The whole declaration is bounded, not only the strings the grammar names.
 */
function isUnsafeKey(key: string): boolean {
  return key === 'prototype' || Object.prototype.hasOwnProperty.call(Object.prototype, key);
}

function checkStringBudget(value: unknown, path: string, add: Validator['add']): void {
  if (typeof value === 'string') {
    if (value.length > MAX_DECLARATION_STRING_LENGTH) {
      add('DECLARATION_BUDGET_EXCEEDED', path, `String is ${value.length} characters; the limit is ${MAX_DECLARATION_STRING_LENGTH}.`);
    }
    return;
  }
  if (Array.isArray(value)) {
    value.forEach((item, index) => checkStringBudget(item, `${path}[${index}]`, add));
    return;
  }
  if (isPlainObject(value)) {
    for (const [key, child] of Object.entries(value)) {
      // Keys are strings too; bound them so a giant key cannot slip through.
      if (key.length > MAX_DECLARATION_STRING_LENGTH) {
        add('DECLARATION_BUDGET_EXCEEDED', path, `Object key is ${key.length} characters; the limit is ${MAX_DECLARATION_STRING_LENGTH}.`);
      }
      checkStringBudget(child, `${path}.${key}`, add);
    }
  }
}

/**
 * `sha256(stableStringify(declaration))`. Object key order and whitespace do
 * not affect the hash. A declaration that is not JSON-safe has no hash, so
 * this returns `undefined` rather than throwing.
 */
export function declarationHash(declaration: unknown): string | undefined {
  let canonical: string;
  try {
    canonical = stableStringify(declaration as Parameters<typeof stableStringify>[0]);
  } catch {
    return undefined;
  }
  return createHash('sha256').update(canonical, 'utf8').digest('hex');
}

/**
 * Compiles a declaration into a `NodeDefinition`.
 *
 * Pure and total: it never throws for bad input, it returns `ok:false` with
 * stable diagnostics. The returned `template` is the only place a declaration
 * is *resolved*, and it only does integer arithmetic and string lookup.
 */
export function compileComponentDeclaration(
  declaration: unknown,
  options: CompileComponentDeclarationOptions,
): CompileComponentDeclarationResult {
  const hash = declarationHash(declaration);
  const validator = new Validator();

  if (!isPlainObject(declaration)) {
    validator.add('DECLARATION_INVALID', '$', 'A component declaration must be a JSON object.');
    return reject(validator, hash);
  }

  checkStringBudget(declaration, '$', validator.add.bind(validator));

  const root = validator.object(declaration, '$', ROOT_KEYS);
  if (root === undefined) return reject(validator, hash);

  // --- specVersion ---------------------------------------------------------
  if (root.specVersion !== DECLARATION_SPEC_VERSION) {
    validator.add(
      'DECLARATION_SPEC_VERSION_UNSUPPORTED',
      '$.specVersion',
      `Unsupported declaration specVersion ${JSON.stringify(root.specVersion) ?? String(root.specVersion)}.`,
      `This interpreter implements ComponentDeclaration@${DECLARATION_SPEC_VERSION}.`,
    );
  }

  // --- identity -----------------------------------------------------------
  const name = validator.boundedString(root.name, '$.name');
  if (name !== undefined && !NAME_PATTERN.test(name)) {
    validator.add('DECLARATION_NAME_INVALID', '$.name', `Name "${name}" is not lower-case kebab-case.`, 'Names may not contain "@" and must start with a letter.');
  }
  const version = validator.boundedString(root.version, '$.version');
  if (version !== undefined && !VERSION_PATTERN.test(version)) {
    validator.add('DECLARATION_NAME_INVALID', '$.version', `Version "${version}" is not a dotted integer.`, 'Versions may not contain "@".');
  }
  if (root.description !== undefined) validator.boundedString(root.description, '$.description');

  // --- component metadata --------------------------------------------------
  if (root.component !== undefined) validateComponentMetadata(root.component, validator);

  // --- inputs -------------------------------------------------------------
  const declaredInputs = new Set<string>();
  const declaredInputTypes = new Map<string, string>();
  const inputs = validator.object(root.inputs, '$.inputs', ['properties', 'additionalProperties']);
  if (inputs !== undefined) {
    if (inputs.additionalProperties !== false) {
      validator.add('DECLARATION_FIELD_INVALID', '$.inputs.additionalProperties', 'Inputs must declare additionalProperties:false.');
    }
    const properties = inputs.properties;
    if (!isPlainObject(properties)) {
      validator.add('DECLARATION_FIELD_INVALID', '$.inputs.properties', 'Expected an object of input schemas.');
    } else {
      const keys = Object.keys(properties);
      if (keys.length > MAX_DECLARATION_INPUT_PROPERTIES) {
        validator.add(
          'DECLARATION_BUDGET_EXCEEDED',
          '$.inputs.properties',
          `The declaration names ${keys.length} inputs; the limit is ${MAX_DECLARATION_INPUT_PROPERTIES}.`,
        );
      }
      const budget = { nodes: 0 };
      for (const key of keys) {
        if (!isInputKey(key) || isUnsafeKey(key)) {
          validator.add('DECLARATION_FIELD_INVALID', `$.inputs.properties.${key}`, `Input key "${key}" is not a lower-case identifier.`);
          continue;
        }
        declaredInputs.add(key);
        if (isPlainObject(properties[key]) && typeof properties[key].type === 'string') {
          declaredInputTypes.set(key, properties[key].type as string);
        }
        validateInputSchema(properties[key], `$.inputs.properties.${key}`, 1, budget, validator);
      }
    }
  }

  // --- template -----------------------------------------------------------
  const template = validator.object(root.template, '$.template', TEMPLATE_KEYS);
  const childIds = new Set<string>();
  if (template !== undefined) {
    validateLayout(template.layout, validator);
    const children = template.children;
    if (!Array.isArray(children)) {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.children', 'Expected an array of children.');
    } else {
      if (children.length > MAX_DECLARATION_CHILDREN) {
        validator.add(
          'DECLARATION_BUDGET_EXCEEDED',
          '$.template.children',
          `The template declares ${children.length} children; the limit is ${MAX_DECLARATION_CHILDREN}.`,
        );
      }
      children.forEach((child, index) => {
        const id = validateChild(child, `$.template.children[${index}]`, declaredInputs, validator, declaredInputTypes);
        if (id === undefined) return;
        if (childIds.has(id)) {
          validator.add('DECLARATION_DUPLICATE_ID', `$.template.children[${index}].id`, `Duplicate child id "${id}".`, undefined, id);
          return;
        }
        childIds.add(id);
      });
    }

    const motions = template.motions ?? [];
    if (!Array.isArray(motions)) {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.motions', 'Expected an array of motions.');
    } else {
      if (motions.length > MAX_DECLARATION_MOTIONS) {
        validator.add(
          'DECLARATION_BUDGET_EXCEEDED',
          '$.template.motions',
          `The template declares ${motions.length} motions; the limit is ${MAX_DECLARATION_MOTIONS}.`,
        );
      }
      validateMotions(motions, childIds, options.algorithmSet.selections.motion, validator);
    }

    if (isPlainObject(template.timeline)) {
      validateTimeline(template.timeline, childIds, validator);
    } else {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline', 'Expected a timeline object.');
    }
  }

  if (validator.errors.length > 0) return reject(validator, hash);

  return {
    ok: true,
    definition: buildDefinition(declaration as unknown as ComponentDeclaration),
    declarationHash: hash ?? '',
    diagnostics: [],
  };
}

function reject(validator: Validator, hash: string | undefined): RejectedComponentDeclaration {
  return {
    ok: false,
    definition: undefined,
    declarationHash: hash ?? '',
    errors: validator.errors,
    diagnostics: validator.errors,
  };
}

function validateLayout(layout: unknown, validator: Validator): void {
  if (layout === undefined) return;
  const value = validator.object(layout, '$.template.layout', LAYOUT_KEYS);
  if (value === undefined) return;
  if (value.mode !== 'free') {
    validator.add('DECLARATION_FIELD_INVALID', '$.template.layout.mode', 'A declaration composes in "free" layout only.', `Received ${JSON.stringify(value.mode) ?? String(value.mode)}.`);
  }
  if (value.padding !== undefined) {
    if (typeof value.padding === 'string') validator.enum(value.padding, '$.template.layout.padding', SPACING_TOKENS);
    else if (typeof value.padding !== 'number' || !Number.isSafeInteger(value.padding) || value.padding < 0) {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.layout.padding', 'Padding must be a non-negative integer or a spacing token.');
    }
  }
}

/**
 * Validates one recursive input schema against the closed subset core's
 * registry enforces at registration time, so `compileComponentDeclaration`
 * never accepts a definition the registry would reject later.
 */
function validateInputSchema(
  schema: unknown,
  path: string,
  depth: number,
  budget: { nodes: number },
  validator: Validator,
): void {
  if (!isPlainObject(schema)) {
    validator.add(
      'DECLARATION_FIELD_INVALID',
      path,
      'Each input property must be a schema object; null is not a schema.',
    );
    return;
  }
  budget.nodes += 1;
  if (budget.nodes > MAX_INPUT_SCHEMA_NODES) {
    validator.add(
      'DECLARATION_BUDGET_EXCEEDED',
      path,
      `The input schema declares more than ${MAX_INPUT_SCHEMA_NODES} nodes.`,
    );
    return;
  }
  if (depth > MAX_INPUT_SCHEMA_DEPTH) {
    validator.add(
      'DECLARATION_BUDGET_EXCEEDED',
      path,
      `Input schema nesting exceeds depth ${MAX_INPUT_SCHEMA_DEPTH}.`,
    );
    return;
  }
  validator.object(schema, path, INPUT_SCHEMA_KEYS);
  const type = schema.type;
  if (typeof type !== 'string' || !(INPUT_TYPES as readonly string[]).includes(type)) {
    validator.add(
      'DECLARATION_FIELD_INVALID',
      `${path}.type`,
      `Input schema type must be one of: ${INPUT_TYPES.join(', ')}.`,
      `Received ${JSON.stringify(type) ?? String(type)}.`,
    );
    return;
  }
  if (schema.required !== undefined && typeof schema.required !== 'boolean') {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.required`, 'required must be a boolean.');
  }
  if (schema.description !== undefined) {
    validator.boundedString(schema.description, `${path}.description`);
  }
  if (schema.enum !== undefined) {
    if (!Array.isArray(schema.enum)
      || schema.enum.length === 0
      || !schema.enum.every((value) => typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean')) {
      validator.add('DECLARATION_FIELD_INVALID', `${path}.enum`, 'enum must be a non-empty array of strings, numbers or booleans.');
    }
  }
  for (const key of ['minimum', 'maximum'] as const) {
    const value = schema[key];
    if (value !== undefined && (typeof value !== 'number' || !Number.isFinite(value))) {
      validator.add('DECLARATION_FIELD_INVALID', `${path}.${key}`, `${key} must be a finite number.`);
    }
  }
  if (schema.maxLength !== undefined
    && (typeof schema.maxLength !== 'number' || !Number.isSafeInteger(schema.maxLength) || schema.maxLength < 0)) {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.maxLength`, 'maxLength must be a non-negative integer.');
  }
  if (type === 'object') {
    if (!isPlainObject(schema.properties)) {
      validator.add(
        'DECLARATION_FIELD_INVALID',
        `${path}.properties`,
        'An object input schema must declare properties.',
      );
    } else {
      const entries = Object.entries(schema.properties);
      if (entries.length > MAX_INPUT_OBJECT_PROPERTIES) {
        validator.add(
          'DECLARATION_BUDGET_EXCEEDED',
          `${path}.properties`,
          `An object input schema may declare at most ${MAX_INPUT_OBJECT_PROPERTIES} properties.`,
        );
      }
      for (const [key, child] of entries) {
        if (isUnsafeKey(key)) {
          validator.add('DECLARATION_FIELD_INVALID', `${path}.properties.${key}`, `Property name "${key}" is reserved.`);
          continue;
        }
        validateInputSchema(child, `${path}.properties.${key}`, depth + 1, budget, validator);
      }
    }
    if (schema.additionalProperties !== false) {
      validator.add(
        'DECLARATION_FIELD_INVALID',
        `${path}.additionalProperties`,
        'An object input schema must declare additionalProperties:false.',
      );
    }
  }
  if (type === 'array') {
    if (schema.items === undefined) {
      validator.add('DECLARATION_FIELD_INVALID', `${path}.items`, 'An array input schema must declare items.');
    } else {
      validateInputSchema(schema.items, `${path}.items`, depth + 1, budget, validator);
    }
    if (typeof schema.maxItems !== 'number' || !Number.isSafeInteger(schema.maxItems) || schema.maxItems < 1) {
      validator.add('DECLARATION_FIELD_INVALID', `${path}.maxItems`, 'An array input schema must declare 1 <= maxItems <= 256.');
    } else if (schema.maxItems > MAX_INPUT_ARRAY_ITEMS) {
      validator.add(
        'DECLARATION_BUDGET_EXCEEDED',
        `${path}.maxItems`,
        `An array input schema may declare at most ${MAX_INPUT_ARRAY_ITEMS} items.`,
      );
    }
    if (schema.minItems !== undefined) {
      if (typeof schema.minItems !== 'number'
        || !Number.isSafeInteger(schema.minItems)
        || schema.minItems < 0
        || (typeof schema.maxItems === 'number' && schema.minItems > schema.maxItems)) {
        validator.add('DECLARATION_FIELD_INVALID', `${path}.minItems`, 'minItems must be an integer between 0 and maxItems.');
      }
    }
  }
}

/** Validates Catalog v2 component metadata against core's closed vocabulary. */
function validateComponentMetadata(metadata: unknown, validator: Validator): void {
  const component = validator.object(metadata, '$.component', COMPONENT_KEYS);
  if (component === undefined) return;
  validator.enum(component.category, '$.component.category', COMPONENT_CATEGORIES);

  if (component.variants === undefined) {
    validator.add('DECLARATION_FIELD_INVALID', '$.component.variants', 'Component metadata must declare variants.');
  } else {
    const variants = validator.object(component.variants, '$.component.variants', COMPONENT_VARIANT_KEYS);
    if (variants !== undefined) {
      const checkList = (name: string, allowed: readonly string[] | undefined): void => {
        const values = variants[name];
        if (values === undefined) return;
        const path = `$.component.variants.${name}`;
        if (!Array.isArray(values)) {
          validator.add('DECLARATION_FIELD_INVALID', path, `${name} must be an array.`);
          return;
        }
        const seen = new Set<string>();
        values.forEach((value, index) => {
          const itemPath = `${path}[${index}]`;
          if (typeof value !== 'string' || (allowed !== undefined && !allowed.includes(value))) {
            validator.add(
              'DECLARATION_FIELD_INVALID',
              itemPath,
              allowed !== undefined
                ? `Unsupported value ${JSON.stringify(value) ?? String(value)}; allowed: ${allowed.join(', ')}.`
                : `Unsupported value ${JSON.stringify(value) ?? String(value)}.`,
            );
            return;
          }
          if (seen.has(value)) {
            validator.add('DECLARATION_FIELD_INVALID', itemPath, `Duplicate value "${value}".`);
            return;
          }
          seen.add(value);
        });
      };
      checkList('tones', COMPONENT_TONES);
      checkList('densities', COMPONENT_DENSITIES);
      checkList('orientations', COMPONENT_ORIENTATIONS);
      if (variants.states !== undefined) {
        if (!Array.isArray(variants.states)) {
          validator.add('DECLARATION_FIELD_INVALID', '$.component.variants.states', 'states must be an array.');
        } else {
          if (variants.states.length > 16) {
            validator.add('DECLARATION_FIELD_INVALID', '$.component.variants.states', 'states is limited to 16 entries.');
          }
          const seen = new Set<string>();
          variants.states.forEach((state, index) => {
            const path = `$.component.variants.states[${index}]`;
            if (typeof state !== 'string' || !STATE_PATTERN.test(state)) {
              validator.add('DECLARATION_FIELD_INVALID', path, `Unsupported state ${JSON.stringify(state) ?? String(state)}; expected lower-case kebab-case.`);
              return;
            }
            if (seen.has(state)) {
              validator.add('DECLARATION_FIELD_INVALID', path, `Duplicate state "${state}".`);
              return;
            }
            seen.add(state);
          });
        }
      }
    }
  }

  if (component.slots !== undefined) {
    if (!isPlainObject(component.slots)) {
      validator.add('DECLARATION_FIELD_INVALID', '$.component.slots', 'slots must be an object map.');
    } else {
      for (const [name, slot] of Object.entries(component.slots)) {
        const path = `$.component.slots.${name}`;
        if (!SLOT_NAME_PATTERN.test(name) || isUnsafeKey(name)) {
          validator.add('DECLARATION_FIELD_INVALID', path, `Slot name "${name}" must be lower-case kebab-case.`);
          continue;
        }
        const value = validator.object(slot, path, COMPONENT_SLOT_KEYS);
        if (value === undefined) continue;
        if (value.accepts !== 'node') {
          validator.add('DECLARATION_FIELD_INVALID', `${path}.accepts`, 'A slot must declare accepts:"node".');
        }
        if (value.required !== undefined && typeof value.required !== 'boolean') {
          validator.add('DECLARATION_FIELD_INVALID', `${path}.required`, 'slot.required must be a boolean.');
        }
      }
    }
  }

  if (component.constraints === undefined) {
    validator.add('DECLARATION_FIELD_INVALID', '$.component.constraints', 'Component metadata must declare constraints.');
  } else {
    const constraints = validator.object(component.constraints, '$.component.constraints', COMPONENT_CONSTRAINT_KEYS);
    if (constraints !== undefined) {
      if (constraints.minViewport !== undefined) {
        const viewport = isPlainObject(constraints.minViewport)
          ? validator.object(constraints.minViewport, '$.component.constraints.minViewport', ['width', 'height'])
          : undefined;
        if (viewport === undefined) {
          validator.add('DECLARATION_FIELD_INVALID', '$.component.constraints.minViewport', 'minViewport must be { width, height }.');
        } else {
          for (const axis of ['width', 'height'] as const) {
            const value = viewport[axis];
            if (typeof value !== 'number' || !Number.isSafeInteger(value) || value <= 0) {
              validator.add('DECLARATION_FIELD_INVALID', `$.component.constraints.minViewport.${axis}`, `${axis} must be a positive integer.`);
            }
          }
        }
      }
      if (constraints.maxInputItems !== undefined
        && (typeof constraints.maxInputItems !== 'number'
          || !Number.isSafeInteger(constraints.maxInputItems)
          || constraints.maxInputItems < 1
          || constraints.maxInputItems > MAX_INPUT_ARRAY_ITEMS)) {
        validator.add('DECLARATION_FIELD_INVALID', '$.component.constraints.maxInputItems', 'maxInputItems must be an integer in 1..256.');
      }
      if (constraints.emptyInput !== undefined) {
        validator.enum(constraints.emptyInput, '$.component.constraints.emptyInput', ['reject', 'empty-state']);
      }
      if (constraints.overflow !== undefined) {
        validator.enum(constraints.overflow, '$.component.constraints.overflow', ['reflow', 'ellipsis', 'reject']);
      }
    }
  }
}

/** Validates one child; returns its id when the child is well-formed enough to reference. */
function validateChild(
  child: unknown,
  path: string,
  declaredInputs: ReadonlySet<string>,
  validator: Validator,
  inputTypes?: ReadonlyMap<string, string>,
): string | undefined {
  if (!isPlainObject(child)) {
    validator.add('DECLARATION_FIELD_INVALID', path, 'Expected a child object.');
    return undefined;
  }
  const type = child.type;
  if (typeof type !== 'string' || !(DECLARATION_PRIMITIVES as readonly string[]).includes(type)) {
    validator.add('DECLARATION_PRIMITIVE_UNSUPPORTED', `${path}.type`, `Primitive ${JSON.stringify(type) ?? String(type)} is not allowed in a declaration.`, `Allowed: ${DECLARATION_PRIMITIVES.join(', ')}.`);
    return undefined;
  }
  const primitive = type as (typeof DECLARATION_PRIMITIVES)[number];
  const allowed = CHILD_KEYS[primitive];
  // A key outside the whitelist is a forbidden style key. This is the gate that
  // keeps `filter`, `opacity`, `fontFamily`, `stroke`, ... out of a declaration.
  for (const key of Object.keys(child)) {
    if (!allowed.includes(key)) {
      validator.add(
        'DECLARATION_STYLE_KEY_FORBIDDEN',
        `${path}.${key}`,
        `Style key "${key}" is not declarable.`,
        `Declarable keys for ${primitive}: ${allowed.join(', ')}. Use textStyle / fill tokens instead.`,
      );
    }
  }

  const id = validator.boundedString(child.id, `${path}.id`);
  if (id !== undefined && !NAME_PATTERN.test(id)) {
    validator.add('DECLARATION_NAME_INVALID', `${path}.id`, `Child id "${id}" is not lower-case kebab-case.`);
  }
  validator.role(child.role, `${path}.role`);

  if (primitive === 'path') {
    validatePath(child, path, validator);
    return id;
  }

  if (child.frame === undefined) {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.frame`, 'A declaration child requires an explicit frame.');
  } else {
    validateFrame(child.frame, path, validator);
  }

  switch (primitive) {
    case 'rect':
    case 'ellipse':
      if (child.fill !== undefined) validator.paint(child.fill, `${path}.fill`);
      if (primitive === 'rect' && child.radius !== undefined) {
        if (typeof child.radius === 'string') validator.enum(child.radius, `${path}.radius`, RADIUS_TOKENS);
        else if (typeof child.radius !== 'number' || !Number.isSafeInteger(child.radius) || child.radius < 0) {
          validator.add('DECLARATION_FIELD_INVALID', `${path}.radius`, 'Radius must be a non-negative integer or a radius token.');
        }
      }
      break;
    case 'text': {
      validateText(child.text, path, declaredInputs, validator, inputTypes);
      if (child.textStyle !== undefined) validator.enum(child.textStyle, `${path}.textStyle`, TEXT_STYLES);
      if (child.align !== undefined) validator.enum(child.align, `${path}.align`, ALIGNS);
      if (child.fill !== undefined) validator.paint(child.fill, `${path}.fill`);
      break;
    }
    case 'image':
    case 'video': {
      const asset = validator.boundedString(child.asset, `${path}.asset`);
      if (asset !== undefined && asset.length === 0) {
        validator.add('DECLARATION_FIELD_INVALID', `${path}.asset`, 'Asset id cannot be empty.');
      }
      if (child.fit !== undefined) validator.enum(child.fit, `${path}.fit`, FITS);
      break;
    }
    case 'shape': {
      const shape = validator.boundedString(child.shape, `${path}.shape`);
      if (shape !== undefined && shape.length === 0) {
        validator.add('DECLARATION_FIELD_INVALID', `${path}.shape`, 'Shape name cannot be empty.');
      }
      if (child.inputs !== undefined && !isPlainObject(child.inputs)) {
        validator.add('DECLARATION_FIELD_INVALID', `${path}.inputs`, 'Shape inputs must be a JSON object.');
      }
      break;
    }
    default:
      break;
  }
  return id;
}

function validateFrame(frame: unknown, path: string, validator: Validator): void {
  const value = validator.object(frame, `${path}.frame`, ['x', 'y', 'width', 'height']);
  if (value === undefined) return;
  for (const axis of ['x', 'y', 'width', 'height'] as const) {
    const raw = value[axis];
    if (raw === undefined) {
      validator.add('DECLARATION_FIELD_INVALID', `${path}.frame.${axis}`, `Frame is missing "${axis}".`);
      continue;
    }
    if (parseLength(raw) === undefined) {
      validator.add(
        'DECLARATION_EXPRESSION_INVALID',
        `${path}.frame.${axis}`,
        `Unsupported length expression ${JSON.stringify(raw) ?? String(raw)}.`,
        'Allowed: an integer, or "vw" / "vh" optionally followed by "+<integer>" or "-<integer>", e.g. "vw-48".',
      );
    }
  }
}

function validatePath(
  child: Record<string, unknown>,
  path: string,
  validator: Validator,
): void {
  const points = child.points;
  if (!Array.isArray(points)) {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.points`, 'A path requires an array of points.');
    return;
  }
  if (points.length < 2) {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.points`, 'A path needs at least two points.');
  }
  if (points.length > MAX_DECLARATION_PATH_POINTS) {
    validator.add('DECLARATION_BUDGET_EXCEEDED', `${path}.points`, `A path may declare at most ${MAX_DECLARATION_PATH_POINTS} points.`);
  }
  points.forEach((point, index) => {
    const pointPath = `${path}.points[${index}]`;
    if (!isPlainObject(point)) {
      validator.add('DECLARATION_FIELD_INVALID', pointPath, 'Expected a point object with x and y.');
      return;
    }
    for (const key of Object.keys(point)) {
      if (key !== 'x' && key !== 'y') {
        validator.add('DECLARATION_UNKNOWN_FIELD', `${pointPath}.${key}`, `Unknown field "${key}".`, 'A point has x and y only.');
      }
    }
    for (const axis of ['x', 'y'] as const) {
      const raw = point[axis];
      if (raw === undefined || parseLength(raw) === undefined) {
        validator.add(
          'DECLARATION_EXPRESSION_INVALID',
          `${pointPath}.${axis}`,
          `Unsupported length expression ${JSON.stringify(raw) ?? String(raw)}.`,
          'Allowed: an integer, or "vw" / "vh" optionally followed by "+<integer>" or "-<integer>".',
        );
      }
    }
  });
  if (child.closed !== undefined && typeof child.closed !== 'boolean') {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.closed`, 'Expected a boolean.');
  }
  if (child.fill !== undefined) validator.paint(child.fill, `${path}.fill`);
}

/**
 * Validates a text value and, when it is an input expression, that the input
 * key it reads is one the schema declares. A literal needs no input.
 */
function validateText(
  value: unknown,
  path: string,
  declaredInputs: ReadonlySet<string>,
  validator: Validator,
  inputTypes?: ReadonlyMap<string, string>,
): void {
  if (typeof value !== 'string') {
    validator.add('DECLARATION_FIELD_INVALID', `${path}.text`, 'Expected a string.');
    return;
  }
  const parsed = parseText(value);
  if (parsed === undefined) {
    validator.add(
      'DECLARATION_TEXT_EXPRESSION_INVALID',
      `${path}.text`,
      `Unsupported text expression ${JSON.stringify(value)}.`,
      'Allowed: a literal, "$inputs.<key>", or "$inputs.<key> ?? \\"\\"".',
    );
    return;
  }
  if (parsed.kind === 'input' && !declaredInputs.has(parsed.key)) {
    validator.add(
      'DECLARATION_INPUT_UNKNOWN',
      `${path}.text`,
      `Text expression reads input "${parsed.key}", which the schema does not declare.`,
      `Declared inputs: ${[...declaredInputs].join(', ') || '(none)'}.`,
      parsed.key,
    );
    return;
  }
  if (parsed.kind === 'input') {
    const declaredType = inputTypes?.get(parsed.key);
    if (declaredType !== undefined && declaredType !== 'string') {
      validator.add(
        'DECLARATION_TEXT_EXPRESSION_INVALID',
        `${path}.text`,
        `Text expression reads input "${parsed.key}", which is declared as ${declaredType}, not string.`,
        'A text expression may only bind a string input; declare the input as type "string".',
        parsed.key,
      );
    }
  }
}

function validateMotions(
  motions: unknown[],
  childIds: ReadonlySet<string>,
  selectedMotions: Readonly<Record<string, string>>,
  validator: Validator,
): void {
  const motionIds = new Set<string>();
  motions.forEach((raw, index) => {
    const path = `$.template.motions[${index}]`;
    if (!isPlainObject(raw)) {
      validator.add('DECLARATION_FIELD_INVALID', path, 'Expected a motion object.');
      return;
    }
    validator.object(raw, path, MOTION_KEYS);
    const preset = validator.boundedString(raw.preset, `${path}.preset`);
    if (preset !== undefined && !Object.prototype.hasOwnProperty.call(selectedMotions, preset)) {
      validator.add(
        'DECLARATION_MOTION_PRESET_UNKNOWN',
        `${path}.preset`,
        `Motion preset "${preset}" is not selected by the target Algorithm Set.`,
        `Selected motions: ${Object.keys(selectedMotions).sort().join(', ') || '(none)'}.`,
        preset,
      );
    }
    const target = raw.target;
    const targets = typeof target === 'string' ? [target] : Array.isArray(target) ? target : undefined;
    if (targets === undefined) {
      validator.add('DECLARATION_FIELD_INVALID', `${path}.target`, 'Target must be a string or an array of strings.');
    } else {
      if (targets.length === 0) {
        validator.add('DECLARATION_FIELD_INVALID', `${path}.target`, 'Target list cannot be empty.');
      }
      targets.forEach((item, targetIndex) => {
        if (typeof item !== 'string') {
          validator.add('DECLARATION_FIELD_INVALID', `${path}.target[${targetIndex}]`, 'Expected a target id.');
          return;
        }
        if (!childIds.has(item)) {
          validator.add(
            'DECLARATION_MOTION_TARGET_UNKNOWN',
            `${path}.target[${targetIndex}]`,
            `Motion target "${item}" does not exist in the template.`,
            `Children: ${[...childIds].join(', ') || '(none)'}.`,
            item,
          );
        }
      });
    }
    if (raw.id !== undefined) {
      const id = validator.boundedString(raw.id, `${path}.id`);
      if (id !== undefined) {
        if (motionIds.has(id)) {
          validator.add('DECLARATION_DUPLICATE_ID', `${path}.id`, `Duplicate motion id "${id}".`, undefined, id);
        }
        if (childIds.has(id)) {
          validator.add('DECLARATION_DUPLICATE_ID', `${path}.id`, `Motion id "${id}" collides with a child id.`, undefined, id);
        }
        motionIds.add(id);
      }
    }
  });
}

function validateTimeline(
  timeline: Record<string, unknown>,
  childIds: ReadonlySet<string>,
  validator: Validator,
): void {
  const value = validator.object(timeline, '$.template.timeline', TIMELINE_KEYS);
  if (value === undefined) return;
  const ref = (raw: unknown, path: string): void => {
    if (typeof raw === 'number') {
      if (!Number.isSafeInteger(raw) || raw < 0) validator.add('DECLARATION_FIELD_INVALID', path, 'A frame reference must be a non-negative integer.');
      return;
    }
    if (typeof raw !== 'string' || !TEMPORAL_REF.test(raw)) {
      validator.add('DECLARATION_FIELD_INVALID', path, `Unsupported temporal reference ${JSON.stringify(raw) ?? String(raw)}.`);
      return;
    }
    // `child.event` must name a real child. (`start` and bare frames need no child.)
    const base = raw.split('.')[0];
    if (base !== undefined && base !== 'start' && !/^\d+$/u.test(base) && !childIds.has(base)) {
      validator.add('DECLARATION_MOTION_TARGET_UNKNOWN', path, `Temporal reference "${raw}" names no child in the template.`, undefined, base);
    }
  };

  if (value.end !== undefined) {
    const end = value.end;
    if (typeof end === 'number') {
      if (!Number.isSafeInteger(end) || end < 1) validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline.end', 'end must be an integer >= 1.');
    } else if (isPlainObject(end)) {
      validator.object(end, '$.template.timeline.end', ['op', 'refs']);
      if (end.op !== 'latest' && end.op !== 'earliest') {
        validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline.end.op', 'Expected "latest" or "earliest".');
      }
      if (Array.isArray(end.refs)) end.refs.forEach((item, index) => ref(item, `$.template.timeline.end.refs[${index}]`));
      else validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline.end.refs', 'Expected an array of references.');
    } else {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline.end', 'end must be an integer or {op, refs}.');
    }
  }
  if (value.windows !== undefined) {
    if (!Array.isArray(value.windows)) {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline.windows', 'Expected an array of windows.');
    } else {
      value.windows.forEach((raw, index) => {
        const path = `$.template.timeline.windows[${index}]`;
        if (!isPlainObject(raw)) {
          validator.add('DECLARATION_FIELD_INVALID', path, 'Expected a window object.');
          return;
        }
        validator.object(raw, path, ['id', 'from', 'until', 'for']);
        const id = validator.boundedString(raw.id, `${path}.id`);
        if (id !== undefined && childIds.has(id)) {
          validator.add('DECLARATION_DUPLICATE_ID', `${path}.id`, `Window id "${id}" collides with a child id.`, undefined, id);
        }
        if (raw.from !== undefined) ref(raw.from, `${path}.from`);
        if (raw.until !== undefined) ref(raw.until, `${path}.until`);
        const present = ['from', 'until', 'for'].filter((key) => raw[key] !== undefined);
        if (present.length !== 2) {
          validator.add('DECLARATION_FIELD_INVALID', path, 'A window must specify exactly two of from/until/for.');
        }
        if (raw.for !== undefined) {
          const duration = validator.object(raw.for, `${path}.for`, ['frames', 'seconds']);
          if (duration !== undefined) {
            const keys = Object.keys(duration).filter((key) => duration[key] !== undefined);
            if (keys.length !== 1) {
              validator.add('DECLARATION_FIELD_INVALID', `${path}.for`, 'Duration must specify exactly one of frames/seconds.');
            }
            if (duration.frames !== undefined && (!Number.isSafeInteger(duration.frames) || (duration.frames as number) < 0)) {
              validator.add('DECLARATION_FIELD_INVALID', `${path}.for.frames`, 'frames must be a non-negative integer.');
            }
            if (duration.seconds !== undefined) {
              const seconds = isPlainObject(duration.seconds) ? validator.object(duration.seconds, `${path}.for.seconds`, ['numerator', 'denominator']) : undefined;
              if (seconds === undefined) {
                validator.add('DECLARATION_FIELD_INVALID', `${path}.for.seconds`, 'seconds must be {numerator, denominator}.');
              } else {
                for (const axis of ['numerator', 'denominator'] as const) {
                  const part = seconds[axis];
                  if (!Number.isSafeInteger(part) || (part as number) < 0) {
                    validator.add('DECLARATION_FIELD_INVALID', `${path}.for.seconds.${axis}`, `${axis} must be a non-negative integer.`);
                  }
                }
              }
            }
          }
        }
      });
    }
  }
  if (value.instants !== undefined) {
    if (!Array.isArray(value.instants)) {
      validator.add('DECLARATION_FIELD_INVALID', '$.template.timeline.instants', 'Expected an array of instants.');
    } else {
      value.instants.forEach((raw, index) => {
        const path = `$.template.timeline.instants[${index}]`;
        if (!isPlainObject(raw)) {
          validator.add('DECLARATION_FIELD_INVALID', path, 'Expected an instant object.');
          return;
        }
        validator.object(raw, path, ['id', 'at']);
        const id = validator.boundedString(raw.id, `${path}.id`);
        if (id !== undefined && childIds.has(id)) {
          validator.add('DECLARATION_DUPLICATE_ID', `${path}.id`, `Instant id "${id}" collides with a child id.`, undefined, id);
        }
        if (raw.at === undefined) validator.add('DECLARATION_FIELD_INVALID', `${path}.at`, 'An instant requires "at".');
        else ref(raw.at, `${path}.at`);
      });
    }
  }
  if (value.quantize !== undefined) validator.enum(value.quantize, '$.template.timeline.quantize', QUANTIZE);
}

/**
 * Builds the definition from a validated declaration.
 *
 * The declaration is copied into a canonical JSON clone that the definition's
 * closure owns, so a caller mutating its object after this call cannot change
 * what a later compile resolves. (Core deep-freezes the whole definition again
 * when it is registered.)
 */
function buildDefinition(declaration: ComponentDeclaration): NodeDefinition {
  const owned = canonicalClone(declaration);
  const template = owned.template;
  const children = template.children;
  const motions = template.motions ?? [];

  return {
    name: owned.name,
    version: owned.version,
    ...(owned.description !== undefined ? { description: owned.description } : {}),
    ...(owned.component !== undefined ? { component: owned.component } : {}),
    accepts: {
      elements: [...new Set(children.map((child) => child.type))],
      relations: [],
      // A declaration composes primitives only; it never nests other nodes.
      // The protocol's `MotionPresetName` union lists the built-in presets, but a
      // pack may register more (music-visual's beat loops). Every name here has
      // already been checked against the target Algorithm Set's motion
      // selection, so it is a real preset; the cast is the same one the packs
      // themselves use (`motionPresetName` in music-visual-pack).
      motions: [...new Set(motions.map((motion) => motion.preset))] as MotionPresetName[],
      instances: false,
    },
    inputs: owned.inputs,
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter', 'complete'],
    },
    template: ({ instanceId, inputs, viewport }: {
      instanceId: string;
      inputs: Record<string, unknown>;
      viewport: { width: number; height: number };
    }): NodeIntent => {
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: {
          mode: 'free',
          ...(template.layout?.padding !== undefined ? { padding: template.layout.padding } : {}),
        },
        children: children.map((child) => expandChild(child, inputs, viewport)),
        ...(motions.length > 0
          ? {
            motions: motions.map((motion, index) => ({
              id: motion.id ?? `declaration-motion-${index + 1}`,
              preset: motion.preset as MotionPresetName,
              target: motion.target,
            })),
          }
          : {}),
        // The declaration timeline is a validated subset of the core timeline
        // language; core re-validates it when it compiles the expanded intent.
        timeline: template.timeline as TimelineIntent,
      };
    },
  };
}

/** A deep JSON copy with sorted keys. Rejects (throws) only on non-JSON input. */
function canonicalClone<T>(value: T): T {
  return JSON.parse(stableStringify(value as unknown as Parameters<typeof stableStringify>[0])) as T;
}

type DeclarationAnyChild = ComponentDeclaration['template']['children'][number];
type Viewport = { width: number; height: number };

/**
 * Resolves one child's expressions against the viewport. Every value written
 * here is either copied from the owned declaration or the result of integer
 * arithmetic / a string lookup; nothing is evaluated. Each primitive builds a
 * typed Intent v5 child, so the expanded intent is an ordinary one.
 */
function expandChild(
  child: DeclarationAnyChild,
  inputs: Record<string, unknown>,
  viewport: Viewport,
): ChildIntent {
  const id = child.id;
  const role = child.role;
  const common = { id, ...(role !== undefined ? { role } : {}) };

  if (child.type === 'path') {
    return {
      ...common,
      type: 'path',
      points: child.points.map((point) => ({
        x: resolveAxis(point.x, 'x', viewport, id),
        y: resolveAxis(point.y, 'y', viewport, id),
      })),
      ...(child.closed !== undefined ? { closed: child.closed } : {}),
      ...(child.fill !== undefined ? { fill: child.fill } : {}),
    };
  }

  const frame = {
    x: resolveAxis(child.frame.x, 'x', viewport, id),
    y: resolveAxis(child.frame.y, 'y', viewport, id),
    width: resolveAxis(child.frame.width, 'width', viewport, id),
    height: resolveAxis(child.frame.height, 'height', viewport, id),
  };
  assertFrameInside(frame, viewport, id);
  const framed = { ...common, frame };

  switch (child.type) {
    case 'rect':
      return {
        ...framed,
        type: 'rect',
        ...(child.fill !== undefined ? { fill: child.fill } : {}),
        ...(child.radius !== undefined ? { radius: child.radius } : {}),
      };
    case 'ellipse':
      return { ...framed, type: 'ellipse', ...(child.fill !== undefined ? { fill: child.fill } : {}) };
    case 'text':
      return {
        ...framed,
        type: 'text',
        text: resolveText(child.text, inputs),
        ...(child.textStyle !== undefined ? { textStyle: child.textStyle } : {}),
        ...(child.align !== undefined ? { align: child.align } : {}),
        ...(child.fill !== undefined ? { fill: child.fill } : {}),
      };
    case 'image':
    case 'video':
      return {
        ...framed,
        type: child.type,
        asset: child.asset,
        ...(child.fit !== undefined ? { fit: child.fit } : {}),
      };
    case 'shape':
      return {
        ...framed,
        type: 'shape',
        shape: child.shape,
        ...(child.inputs !== undefined ? { inputs: child.inputs } : {}),
      };
    default:
      // Exhaustive over the declaration primitives; unreachable at runtime.
      return assertNever(child);
  }
}

function assertNever(value: never): never {
  throw new Error(`Unexpected declaration primitive: ${String((value as { type?: unknown }).type)}`);
}

/** Resolves one frame/point axis. Unparseable only if the declaration was never validated. */
function resolveAxis(
  raw: unknown,
  axis: 'x' | 'y' | 'width' | 'height',
  viewport: Viewport,
  ref: string,
): number {
  const parsed = parseLength(raw);
  if (parsed === undefined) {
    throw new DeclarationRuntimeError(
      'DECLARATION_EXPRESSION_INVALID',
      `Length expression ${JSON.stringify(raw) ?? String(raw)} for "${ref}.${axis}" is not valid.`,
      ref,
    );
  }
  return resolveLength(parsed, axis, viewport, ref);
}

/** Resolves a text value to the string the expanded intent carries. */
function resolveText(raw: string, inputs: Record<string, unknown>): string {
  const parsed: ParsedText | undefined = parseText(raw);
  if (parsed === undefined || parsed.kind === 'literal') {
    return parsed?.value ?? '';
  }
  const value = inputs[parsed.key];
  if (typeof value === 'string') return value;
  // Core validates input types before the template runs, so a non-string here
  // is an omitted optional input. Fall back to the documented empty string.
  return parsed.fallback ?? '';
}
