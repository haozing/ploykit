import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from '../src/index.js';
import {
  createDefaultDefinitionRegistry,
  NodeDefinitionRegistry,
  type NodeDefinition,
} from '../src/algorithms.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';

/**
 * Task 4 (component-system plan): Catalog v2 publishes component metadata
 * (category, slots, variants, constraints) and the declared public boundary.
 * Metadata is definition-side only; Artifact v9 is untouched.
 */

function compilerWith(definition: NodeDefinition) {
  const definitions = createDefaultDefinitionRegistry();
  definitions.register(definition);
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

function componentDefinition(): NodeDefinition {
  return {
    name: 'catalog-card',
    version: '2',
    description: 'Catalog v2 fixture.',
    component: {
      category: 'data',
      slots: { media: { required: true, accepts: 'node' } },
      variants: {
        tones: ['default', 'accent'],
        densities: ['compact', 'normal'],
        orientations: ['auto', 'vertical'],
        states: ['empty', 'ready'],
      },
      constraints: {
        minViewport: { width: 320, height: 180 },
        maxInputItems: 12,
        emptyInput: 'empty-state',
        overflow: 'reject',
      },
    },
    accepts: { elements: ['rect', 'text'], relations: [], motions: [], instances: false },
    inputs: { properties: {}, additionalProperties: false },
    boundary: {
      anchors: ['center', 'target'],
      anchorPatterns: ['item.*'],
      events: ['enter', 'reveal.correction'],
    },
  };
}

describe('catalog v2: component metadata', () => {
  it('publishes metadata and declared boundary for a definition', () => {
    const catalog = compilerWith(componentDefinition()).describeCapabilities('studio-default@4');
    expect(catalog.catalogVersion).toBe('2');
    const entry = catalog.entries.find((item) => item.family === 'definition' && item.name === 'catalog-card');
    expect(entry?.component).toEqual(componentDefinition().component);
    expect(entry?.boundary).toEqual({
      anchors: ['center', 'target'],
      anchorPatterns: ['item.*'],
      events: ['enter', 'reveal.correction'],
    });
    expect(JSON.parse(JSON.stringify(catalog))).toEqual(catalog);
    expect(Object.isFrozen(entry?.component)).toBe(true);
  });

  it('rejects invalid component metadata at registration', () => {
    const cases: Array<[string, (definition: NodeDefinition) => void, RegExp]> = [
      ['category', (definition) => { (definition.component as any).category = 'unknown'; }, /category/u],
      ['duplicate tone', (definition) => { (definition.component as any).variants.tones = ['accent', 'accent']; }, /duplicate/u],
      ['slot name', (definition) => { (definition.component as any).slots = { 'Bad Slot': { accepts: 'node' } }; }, /kebab-case/u],
      ['slot accepts', (definition) => { (definition.component as any).slots = { media: { accepts: 'text' } }; }, /accepts:"node"/u],
      ['minViewport', (definition) => { (definition.component as any).constraints.minViewport = { width: 0, height: 180 }; }, /positive integer/u],
      ['maxInputItems', (definition) => { (definition.component as any).constraints.maxInputItems = 300; }, /1\.\.256/u],
      ['state name', (definition) => { (definition.component as any).variants.states = ['Bad State']; }, /unsupported state/u],
    ];
    for (const [name, mutate, message] of cases) {
      const definition = componentDefinition();
      mutate(definition);
      const registry = new NodeDefinitionRegistry();
      expect(() => registry.register(definition), name).toThrow(message);
    }
  });
});
