import type { Outcome } from '../contract/diagnostics.js';
import { cloneAndFreeze } from '../contract/freeze.js';
import type { JsonObject } from '../contract/json.js';
import { isPlainObject } from '../contract/json.js';
import type { NodeInputSchema } from '../contract/inputs.js';
import type { SpatialFrame, SpatialPath, SpatialPoint } from '../contract/spatial.js';

/**
 * A registered shape is a pure geometry function. It receives the frame the
 * layout already allocated and returns node-local paths plus named anchors. It
 * never decides screen coordinates, colour, sizing policy or motion.
 */
export interface ShapeDefinition {
  name: string;
  version: string;
  description: string;
  inputs: NodeInputSchema;
  anchors: string[];
  resolveGeometry(input: {
    frame: SpatialFrame;
    inputs: JsonObject;
    seed: number;
  }): Outcome<{ paths: SpatialPath[]; anchors: Record<string, SpatialPoint> }>;
}

export class ShapeRegistryError extends Error {
  override readonly name = 'ShapeRegistryError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

export class ShapeDefinitionRegistry {
  readonly #definitions = new Map<string, ShapeDefinition>();
  readonly #latest = new Map<string, string>();
  #sealed = false;

  seal(): void {
    this.#sealed = true;
  }

  isSealed(): boolean {
    return this.#sealed;
  }

  register(definition: ShapeDefinition): void {
    if (this.#sealed) {
      throw new ShapeRegistryError('SHAPES_FROZEN', 'Shape definitions are sealed.');
    }
    if (definition.name.trim().length === 0 || definition.version.trim().length === 0) {
      throw new ShapeRegistryError('INVALID_SHAPE_DEFINITION', 'Shape name and version must be non-empty.');
    }
    if (definition.name.includes('@') || definition.version.includes('@')) {
      throw new ShapeRegistryError('INVALID_SHAPE_DEFINITION', 'Shape names and versions cannot contain "@".');
    }
    if (typeof definition.resolveGeometry !== 'function') {
      throw new ShapeRegistryError('INVALID_SHAPE_DEFINITION', `Shape ${definition.name}@${definition.version} has no resolveGeometry().`);
    }
    if (!isPlainObject(definition.inputs) || !isPlainObject(definition.inputs.properties)) {
      throw new ShapeRegistryError('INVALID_SHAPE_DEFINITION', `Shape ${definition.name}@${definition.version} must declare inputs.properties.`);
    }
    const key = `${definition.name}@${definition.version}`;
    if (this.#definitions.has(key)) {
      throw new ShapeRegistryError('DUPLICATE_SHAPE_DEFINITION', `${key} is already registered.`);
    }
    // Like NodeDefinitionRegistry, the registry owns a frozen copy: mutating
    // the caller's object after seal() must not change compiled geometry.
    this.#definitions.set(key, cloneAndFreeze(definition));
    this.#latest.set(definition.name, definition.version);
  }

  has(name: string, version?: string): boolean {
    const resolved = version ?? this.#latest.get(name);
    return resolved !== undefined && this.#definitions.has(`${name}@${resolved}`);
  }

  get(name: string, version?: string): ShapeDefinition {
    const resolved = version ?? this.#latest.get(name);
    if (resolved === undefined) {
      throw new ShapeRegistryError('SHAPE_NOT_FOUND', `Shape "${name}" is not registered.`);
    }
    const definition = this.#definitions.get(`${name}@${resolved}`);
    if (definition === undefined) {
      throw new ShapeRegistryError('SHAPE_NOT_FOUND', `Shape "${name}@${resolved}" is not registered.`);
    }
    return definition;
  }

  entries(): ShapeDefinition[] {
    return [...this.#definitions.entries()]
      .sort(([left], [right]) => (left < right ? -1 : left > right ? 1 : 0))
      .map(([, definition]) => definition);
  }
}

function validateShapeValue(
  value: unknown,
  schema: NodeInputSchema['properties'][string],
  path: string,
): string | undefined {
  if (schema.type === 'string') {
    if (typeof value !== 'string') return `Input "${path}" must be a string.`;
    if (schema.maxLength !== undefined && value.length > schema.maxLength) {
      return `Input "${path}" exceeds maxLength ${schema.maxLength}.`;
    }
  } else if (schema.type === 'number') {
    if (typeof value !== 'number' || !Number.isFinite(value)) return `Input "${path}" must be a finite number.`;
    if (schema.minimum !== undefined && value < schema.minimum) return `Input "${path}" must be >= ${schema.minimum}.`;
    if (schema.maximum !== undefined && value > schema.maximum) return `Input "${path}" must be <= ${schema.maximum}.`;
  } else if (schema.type === 'boolean') {
    if (typeof value !== 'boolean') return `Input "${path}" must be a boolean.`;
  } else if (schema.type === 'array') {
    if (!Array.isArray(value)) return `Input "${path}" must be an array.`;
    if (schema.minItems !== undefined && value.length < schema.minItems) {
      return `Input "${path}" requires at least ${schema.minItems} items.`;
    }
    if (schema.maxItems !== undefined && value.length > schema.maxItems) {
      return `Input "${path}" allows at most ${schema.maxItems} items.`;
    }
    if (schema.items !== undefined) {
      for (const [index, item] of value.entries()) {
        const issue = validateShapeValue(item, schema.items, `${path}[${index}]`);
        if (issue !== undefined) return issue;
      }
    }
  } else if (schema.type === 'object') {
    if (!isPlainObject(value)) return `Input "${path}" must be an object.`;
    const properties = schema.properties ?? {};
    if (schema.additionalProperties !== true) {
      for (const key of Object.keys(value)) {
        if (!Object.hasOwn(properties, key)) return `Input "${path}" does not accept field "${key}".`;
      }
    }
    for (const [key, property] of Object.entries(properties)) {
      const field = Object.hasOwn(value, key) ? value[key] : undefined;
      if (field === undefined) {
        if (property.required === true) return `Shape input "${path}.${key}" is required.`;
        continue;
      }
      const issue = validateShapeValue(field, property, `${path}.${key}`);
      if (issue !== undefined) return issue;
    }
  }
  if (schema.enum !== undefined && !schema.enum.includes(value as string | number | boolean)) {
    return `Input "${path}" is not one of the declared enum values.`;
  }
  return undefined;
}

export function validateShapeInputs(
  definition: ShapeDefinition,
  inputs: JsonObject,
): string | undefined {
  const properties = definition.inputs.properties;
  for (const key of Object.keys(inputs)) {
    if (!Object.hasOwn(properties, key)) return `Unknown input "${key}" for shape "${definition.name}".`;
  }
  for (const [key, schema] of Object.entries(properties)) {
    const value = Object.hasOwn(inputs, key) ? inputs[key] : undefined;
    if (value === undefined) {
      if (schema.required === true) return `Shape "${definition.name}" requires input "${key}".`;
      continue;
    }
    const issue = validateShapeValue(value, schema, key);
    if (issue !== undefined) return issue;
  }
  return undefined;
}
