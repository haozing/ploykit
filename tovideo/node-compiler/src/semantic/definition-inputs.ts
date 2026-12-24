import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import type { JsonObject, JsonValue } from '../contract/json.js';
import type { InputPropertySchema } from '../contract/inputs.js';
import type { NodeDefinition } from '../scene/definitions.js';

/**
 * Maximum nesting depth of a runtime input value. The registry bounds the
 * declared schema to the same depth, so this is a defensive gate against
 * handcrafted JSON that bypasses the schema via open objects.
 */
const MAX_INPUT_DEPTH = 8;

function typeOf(value: JsonValue): 'string' | 'number' | 'boolean' | 'null' | 'array' | 'object' {
  if (value === null) return 'null';
  if (Array.isArray(value)) return 'array';
  return typeof value as 'string' | 'number' | 'boolean' | 'object';
}

/**
 * True when a declaration needs the v6 structured language: objects, arrays of
 * objects, or nested arrays. Scalar arrays stay available under v5.
 */
function usesStructuredSchema(schema: InputPropertySchema): boolean {
  if (schema.type === 'object') return true;
  if (schema.type !== 'array' || schema.items === undefined) return false;
  if (schema.items.type === 'object' || schema.items.type === 'array') return true;
  return usesStructuredSchema(schema.items);
}

function validateProperty(
  value: JsonValue,
  schema: InputPropertySchema,
  path: string,
  depth: number,
  diagnostics: Diagnostic[],
): void {
  if (depth > MAX_INPUT_DEPTH) {
    diagnostics.push(diagnostic({
      code: 'DEFINITION_INPUT_TYPE',
      phase: 'definition',
      path,
      message: 'Input value is nested too deeply.',
      detail: `Maximum nesting depth is ${MAX_INPUT_DEPTH}.`,
    }));
    return;
  }

  const actual = typeOf(value);
  if (actual !== schema.type) {
    diagnostics.push(diagnostic({
      code: 'DEFINITION_INPUT_TYPE',
      phase: 'definition',
      path,
      message: `Expected a ${schema.type}.`,
      detail: `Received ${actual}.`,
    }));
    return;
  }

  if (schema.enum !== undefined && (actual === 'string' || actual === 'number' || actual === 'boolean')) {
    if (!schema.enum.includes(value as string | number | boolean)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_ENUM',
        phase: 'definition',
        path,
        message: 'Value is not one of the declared enum values.',
        detail: `Allowed: ${schema.enum.join(', ')}.`,
      }));
    }
  }

  if (actual === 'number') {
    const number = value as number;
    if (!Number.isFinite(number)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_TYPE',
        phase: 'definition',
        path,
        message: 'Input number must be finite.',
      }));
    }
    if (schema.minimum !== undefined && number < schema.minimum) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_RANGE',
        phase: 'definition',
        path,
        message: `Input number must be >= ${schema.minimum}.`,
      }));
    }
    if (schema.maximum !== undefined && number > schema.maximum) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_RANGE',
        phase: 'definition',
        path,
        message: `Input number must be <= ${schema.maximum}.`,
      }));
    }
    return;
  }

  if (actual === 'string') {
    const text = value as string;
    if (schema.maxLength !== undefined && text.length > schema.maxLength) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_RANGE',
        phase: 'definition',
        path,
        message: `Input string must be at most ${schema.maxLength} characters.`,
        detail: `Received ${text.length} characters.`,
      }));
    }
    return;
  }

  if (actual === 'array') {
    const array = value as JsonValue[];
    const minItems = schema.minItems ?? 0;
    const maxItems = schema.maxItems;
    if (array.length < minItems || (maxItems !== undefined && array.length > maxItems)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_ARITY',
        phase: 'definition',
        path,
        message: 'Input array has an unsupported number of items.',
        detail: maxItems !== undefined
          ? `Expected ${minItems}..${maxItems} items, received ${array.length}.`
          : `Expected at least ${minItems} items, received ${array.length}.`,
      }));
    }
    const items = schema.items;
    if (items === undefined) return;
    for (const [index, item] of array.entries()) {
      validateProperty(item, items, `${path}[${index}]`, depth + 1, diagnostics);
    }
    return;
  }

  if (actual === 'object') {
    const object = value as JsonObject;
    const properties = schema.properties ?? {};
    if (schema.additionalProperties !== true) {
      for (const key of Object.keys(object)) {
        if (!Object.hasOwn(properties, key)) {
          diagnostics.push(diagnostic({
            code: 'DEFINITION_UNKNOWN_INPUT',
            phase: 'definition',
            path: `${path}.${key}`,
            message: `Input object does not accept field "${key}".`,
            detail: `Declared fields: ${Object.keys(properties).join(', ') || '(none)'}.`,
          }));
        }
      }
    }
    for (const [key, property] of Object.entries(properties)) {
      const field = Object.hasOwn(object, key) ? object[key] : undefined;
      if (field === undefined) {
        if (property.required) {
          diagnostics.push(diagnostic({
            code: 'DEFINITION_MISSING_INPUT',
            phase: 'definition',
            path: `${path}.${key}`,
            message: `Missing required field "${key}".`,
          }));
        }
        continue;
      }
      validateProperty(field, property, `${path}.${key}`, depth + 1, diagnostics);
    }
  }
}

/**
 * Validates only the small JSON-Schema subset a node definition may declare.
 * No arbitrary schema features, no functions, no remote references.
 *
 * Structured objects/arrays are a v6 language surface: a v5 intent naming a
 * definition that declares them fails with `DEFINITION_INPUT_VERSION` instead
 * of silently extending the closed v5 language.
 */
export function validateDefinitionInputs(
  inputs: JsonObject | undefined,
  definition: NodeDefinition,
  path = '$.inputs',
  options: { specVersion?: string } = {},
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const values = inputs ?? {};
  const schema = definition.inputs;
  const specVersion = options.specVersion ?? '5';

  for (const key of Object.keys(values)) {
    if (!Object.hasOwn(schema.properties, key) && !schema.additionalProperties) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_UNKNOWN_INPUT',
        phase: 'definition',
        path: `${path}.${key}`,
        message: `Node definition "${definition.name}" does not accept input "${key}".`,
        detail: `Declared inputs: ${Object.keys(schema.properties).join(', ') || '(none)'}.`,
      }));
    }
  }

  for (const [key, property] of Object.entries(schema.properties)) {
    const value = Object.hasOwn(values, key) ? values[key] : undefined;
    if (value === undefined) {
      if (property.required) {
        diagnostics.push(diagnostic({
          code: 'DEFINITION_MISSING_INPUT',
          phase: 'definition',
          path: `${path}.${key}`,
          message: `Missing required input "${key}".`,
        }));
      }
      continue;
    }
    if (usesStructuredSchema(property) && specVersion !== '6') {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_INPUT_VERSION',
        phase: 'definition',
        path: `${path}.${key}`,
        message: `Input "${key}" uses structured objects, which require intent specVersion "6".`,
        detail: `Intent specVersion: "${specVersion}".`,
      }));
      continue;
    }
    validateProperty(value, property, `${path}.${key}`, 1, diagnostics);
  }

  return diagnostics;
}
