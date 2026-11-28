import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
  createDefaultShapeRegistry,
} from 'semantic-node-compiler/algorithms';

import type { PackRegistrationContext } from './pack.js';

export interface TestPackContextOverrides {
  algorithms?: PackRegistrationContext['algorithms'];
  definitions?: PackRegistrationContext['definitions'];
  shapes?: PackRegistrationContext['shapes'];
  algorithmSetVersion?: string;
  baseAlgorithmSetVersion?: string;
}

/**
 * A fresh, unsealed context with the core defaults. Tests and pack examples use
 * this instead of reaching into core internals; every call returns new
 * registries so a failed composition cannot leak into the next case.
 */
export function createTestPackContext(
  overrides: TestPackContextOverrides = {},
): PackRegistrationContext {
  return {
    algorithms: overrides.algorithms ?? createDefaultAlgorithmRegistrySet(),
    definitions: overrides.definitions ?? createDefaultDefinitionRegistry(),
    shapes: overrides.shapes ?? createDefaultShapeRegistry(),
    ...(overrides.algorithmSetVersion !== undefined
      ? { algorithmSetVersion: overrides.algorithmSetVersion }
      : {}),
    ...(overrides.baseAlgorithmSetVersion !== undefined
      ? { baseAlgorithmSetVersion: overrides.baseAlgorithmSetVersion }
      : {}),
  };
}
