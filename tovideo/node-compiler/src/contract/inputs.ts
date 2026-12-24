/**
 * Public input schema DTOs for Node Definitions.
 *
 * These are pure data contracts: they describe what an Agent may pass to a
 * registered definition. They live in `contract/` so that `semantics.ts` can
 * reference them without importing `scene/`; `scene/definitions.ts` re-exports
 * them for existing callers.
 */

export type InputPropertyType = 'string' | 'number' | 'boolean' | 'array' | 'object';

/**
 * Recursive item/field schema. Scalars behave as before; arrays may contain
 * scalars, nested arrays or closed objects. The registry enforces depth, node
 * count, property count and array bounds — the type alone is not a budget.
 */
export type InputItemsSchema = InputPropertySchema;

export interface InputPropertySchema {
  type: InputPropertyType;
  required?: boolean;
  enum?: (string | number | boolean)[];
  minimum?: number;
  maximum?: number;
  /** Maximum string length (properties and scalar array items). */
  maxLength?: number;
  description?: string;
  /** Required when `type` is `array`. */
  items?: InputItemsSchema;
  minItems?: number;
  /** Required for arrays and capped at 256 by the registry. */
  maxItems?: number;
  /** Required when `type` is `object`; every entry is a recursive field. */
  properties?: Record<string, InputPropertySchema>;
  /** Objects are closed: the registry requires exactly `false`. */
  additionalProperties?: boolean;
}

export interface NodeInputSchema {
  properties: Record<string, InputPropertySchema>;
  additionalProperties: boolean;
}
