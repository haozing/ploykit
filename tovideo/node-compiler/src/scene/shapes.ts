import type { Outcome } from '../contract/diagnostics.js';
import type { JsonObject } from '../contract/json.js';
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
    if (typeof definition.resolveGeometry !== 'function') {
      throw new ShapeRegistryError('INVALID_SHAPE_DEFINITION', `Shape ${definition.name}@${definition.version} has no resolveGeometry().`);
    }
    const key = `${definition.name}@${definition.version}`;
    if (this.#definitions.has(key)) {
      throw new ShapeRegistryError('DUPLICATE_SHAPE_DEFINITION', `${key} is already registered.`);
    }
    this.#definitions.set(key, definition);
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

export function validateShapeInputs(
  definition: ShapeDefinition,
  inputs: JsonObject,
): string | undefined {
  const properties = definition.inputs.properties;
  for (const key of Object.keys(inputs)) {
    if (properties[key] === undefined) return `Unknown input "${key}" for shape "${definition.name}".`;
  }
  for (const [key, schema] of Object.entries(properties)) {
    const value = inputs[key];
    if (value === undefined) {
      if (schema.required === true) return `Shape "${definition.name}" requires input "${key}".`;
      continue;
    }
    if (schema.type === 'string' && typeof value !== 'string') return `Input "${key}" must be a string.`;
    if (schema.type === 'number' && (typeof value !== 'number' || !Number.isFinite(value))) {
      return `Input "${key}" must be a finite number.`;
    }
    if (schema.type === 'boolean' && typeof value !== 'boolean') return `Input "${key}" must be a boolean.`;
    if (schema.type === 'array' && !Array.isArray(value)) return `Input "${key}" must be an array.`;
  }
  return undefined;
}
