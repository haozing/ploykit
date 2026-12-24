import type { NodeExtensionPack } from 'node-pack-sdk';

import { createExplainerDefinitions } from './registry.js';

const DECLARED_DEFINITIONS = createExplainerDefinitions();

/**
 * The generic explainer pack. It owns the domain node definitions that used to
 * live in `node-compiler/src/scene/explainer/`; it contributes no algorithms and
 * therefore cannot change the baseline Algorithm Set.
 */
export const explainerPack: NodeExtensionPack = {
  manifest: {
    name: 'explainer',
    version: '5',
    description: 'Generic narrative, media, data and diagram node definitions.',
    requiredProtocol: { intent: '5', artifact: '9' },
    provides: DECLARED_DEFINITIONS.map((definition) => ({
      family: 'definition' as const,
      name: definition.name,
      summary: definition.description ?? `Node definition ${definition.name}@${definition.version}.`,
    })),
  },
  register(context) {
    for (const definition of createExplainerDefinitions()) {
      context.definitions.register(definition);
    }
  },
};
