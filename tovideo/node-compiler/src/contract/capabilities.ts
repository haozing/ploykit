import type { Capability } from './vocabulary.js';

export type { Capability } from './vocabulary.js';
export { CAPABILITIES } from './vocabulary.js';

export interface CapabilitySet {
  readonly required: Capability[];
  readonly optional: Capability[];
}

export function capabilitySet(required: readonly Capability[] = [], optional: readonly Capability[] = []): CapabilitySet {
  return { required: unique(required), optional: unique(optional) };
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
