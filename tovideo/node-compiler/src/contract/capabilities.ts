import type { Capability } from './vocabulary.js';

export type { Capability } from './vocabulary.js';
export { CAPABILITIES } from './vocabulary.js';

/**
 * Capabilities a node or backend needs (required) plus optional enhancements
 * (optional). The two lists are disjoint: a capability that is required is
 * never repeated in optional.
 */
export interface CapabilitySet {
  readonly required: Capability[];
  readonly optional: Capability[];
}

export function capabilitySet(required: readonly Capability[] = [], optional: readonly Capability[] = []): CapabilitySet {
  const requiredUnique = unique(required);
  const requiredSet = new Set(requiredUnique);
  return { required: requiredUnique, optional: unique(optional).filter((item) => !requiredSet.has(item)) };
}

function unique(values: readonly Capability[]): Capability[] {
  return [...new Set(values)];
}

export function unionCapabilities(...sets: readonly CapabilitySet[]): CapabilitySet {
  const required: Capability[] = [];
  const optional: Capability[] = [];
  for (const set of sets) {
    required.push(...set.required);
    optional.push(...set.optional);
  }
  return capabilitySet(required, optional);
}

export function missingCapabilities(required: readonly Capability[], supported: readonly Capability[]): Capability[] {
  const available = new Set(supported);
  return required.filter((capability) => !available.has(capability));
}
