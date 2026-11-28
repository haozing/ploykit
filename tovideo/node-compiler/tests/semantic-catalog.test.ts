import { describe, expect, it } from 'vitest';

import type { MotionPresetName } from '../src/contract/vocabulary.js';
import { RegistryError } from '../src/registry/contracts.js';
import type { MotionPreset } from '../src/registry/contracts.js';
import { MotionPresetRegistry } from '../src/registry/motion.js';
import { AlgorithmRegistrySet } from '../src/registry/algorithm-set.js';
import { buildSemanticCatalog } from '../src/registry/semantic-catalog.js';
import { createFadeInPreset } from '../src/algorithms.js';
import { freeformDefinition, NodeDefinitionRegistry } from '../src/scene/definitions.js';
import type { SemanticDeclaration } from '../src/contract/semantics.js';
import { BASE_CONTEXT, layoutRegistrationMetadata, makeCompiler, registrationMetadata } from './helpers.js';

const STUDIO_DEFAULT = 'studio-default@4';

function emptySelections() {
  return { layout: {}, relation: {}, temporal: {}, motion: {}, style: {} };
}

function fakePreset(name: string): MotionPreset {
  return {
    name: name as MotionPresetName,
    version: 'v1',
    estimate: () => ({ minFrames: 1, desiredFrames: 6, maxFrames: 12 }),
    compile: () => ({ ok: true, value: { tracks: [], diagnostics: [] }, diagnostics: [] }),
    capabilities: () => [],
  };
}

describe('semantic catalog: selected extensions', () => {
  it('publishes only semantics from the selected sealed extension set', () => {
    const compiler = makeCompiler();
    const catalog = compiler.describeCapabilities(STUDIO_DEFAULT);
    expect(catalog.catalogVersion).toBe('2');
    expect(catalog.algorithmSetVersion).toBe(STUDIO_DEFAULT);
    expect(catalog.entries).toContainEqual(expect.objectContaining({
      family: 'motion',
      name: 'flash-in',
      implementation: { name: 'flash-in', version: 'v1' },
    }));
    // A real JSON round trip must be deep-equal: no functions, classes or
    // undefined may hide in the catalog.
    expect(JSON.parse(JSON.stringify(catalog))).toEqual(catalog);
  });

  it('does not publish an implementation version the Algorithm Set did not select', () => {
    const catalog = makeCompiler().describeCapabilities(STUDIO_DEFAULT);
    const layoutVersions = catalog.entries
      .filter((entry) => entry.family === 'layout' && entry.name === 'flow-overlay')
      .map((entry) => entry.implementation.version);
    expect(layoutVersions).toEqual(['v2']);
  });

  it('publishes definition entries generated from name, description, inputs and accepts', () => {
    const catalog = makeCompiler().describeCapabilities(STUDIO_DEFAULT);
    const card = catalog.entries.find((entry) => entry.family === 'definition' && entry.name === 'card');
    expect(card).toMatchObject({ implementation: { name: 'card', version: '1' } });
    expect(card?.inputSchema?.properties.title?.required).toBe(true);
    expect(card?.targets).toEqual(expect.arrayContaining(['element:rect', 'element:text', 'motion:fade-in']));
  });

  it('makes every registered definition version discoverable even without selections', () => {
    const definitions = new NodeDefinitionRegistry();
    definitions.register({ ...freeformDefinition(), name: 'widget', version: '1' });
    definitions.register({ ...freeformDefinition(), name: 'widget', version: '2' });
    const algorithms = new AlgorithmRegistrySet();
    algorithms.defineSet({ version: 'empty@1', selections: emptySelections() });
    const catalog = buildSemanticCatalog({ algorithms, definitions });
    const versions = catalog.entries
      .filter((entry) => entry.family === 'definition' && entry.name === 'widget')
      .map((entry) => entry.implementation.version)
      .sort();
    expect(versions).toEqual(['1', '2']);
  });

  it('keeps the published catalog stable and immutable after sealing', () => {
    const compiler = makeCompiler();
    const catalog = compiler.describeCapabilities(STUDIO_DEFAULT);
    expect(Object.isFrozen(catalog)).toBe(true);
    expect(() => {
      (catalog.entries as unknown[]).push({});
    }).toThrow(TypeError);
    expect(compiler.describeCapabilities(STUDIO_DEFAULT)).toEqual(catalog);
    expect(makeCompiler().describeCapabilities(STUDIO_DEFAULT)).toEqual(catalog);
  });

  it('rejects an unknown Algorithm Set with ALGORITHM_SET_NOT_FOUND', () => {
    const compiler = makeCompiler();
    let caught: unknown;
    try {
      compiler.describeCapabilities('missing@1');
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(RegistryError);
    expect((caught as RegistryError).code).toBe('ALGORITHM_SET_NOT_FOUND');
  });
});

describe('semantic catalog: declaration registration', () => {
  it('rejects an implementation without its primary semantic declaration', () => {
    const registry = new MotionPresetRegistry();
    expect(() => registry.register('fade-in', 'v1', createFadeInPreset()))
      .toThrow('SEMANTIC_DECLARATION_MISSING');
    let caught: unknown;
    try {
      registry.register('fade-in', 'v1', createFadeInPreset());
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(RegistryError);
    expect((caught as RegistryError).code).toBe('SEMANTIC_DECLARATION_MISSING');
  });

  it('rejects a declaration whose primary name does not match the registration', () => {
    const registry = new MotionPresetRegistry();
    expect(() => registry.register('fade-in', 'v1', createFadeInPreset(), registrationMetadata('motion', 'draw')))
      .toThrow('SEMANTIC_DECLARATION_MISSING');
  });

  it('rejects the same family and name declared twice in one registration', () => {
    const registry = new MotionPresetRegistry();
    const duplicate: SemanticDeclaration[] = [
      { family: 'motion', name: 'fade-in', summary: 'first declaration' },
      { family: 'motion', name: 'fade-in', summary: 'second declaration' },
    ];
    expect(() => registry.register('fade-in', 'v1', createFadeInPreset(), { semantics: duplicate }))
      .toThrow('SEMANTIC_CONFLICT');
  });

  it('allows the same name in different families', () => {
    const popIn = fakePreset('pop-in');
    const algorithms = new AlgorithmRegistrySet();
    algorithms.motion.register('pop-in', 'v1', popIn, {
      semantics: [
        { family: 'motion', name: 'pop-in', summary: 'Entrance pulse with a short overshoot.' },
        { family: 'style', name: 'pop-in', summary: 'A style name that happens to match a motion.' },
      ],
    });
    algorithms.defineSet({
      version: 'pop@1',
      selections: { ...emptySelections(), motion: { 'pop-in': 'v1' } },
    });
    const definitions = new NodeDefinitionRegistry();
    const catalog = buildSemanticCatalog({ algorithms, definitions });
    expect(catalog.entries).toContainEqual(expect.objectContaining({
      family: 'motion',
      name: 'pop-in',
      implementation: { name: 'pop-in', version: 'v1' },
    }));
    expect(catalog.entries).toContainEqual(expect.objectContaining({
      family: 'style',
      name: 'pop-in',
      implementation: { name: 'pop-in', version: 'v1' },
    }));
  });

  it('rejects two selected implementations claiming the same family and name', () => {
    const popIn = fakePreset('pop-in');
    const zoomIn = fakePreset('zoom-in');
    const algorithms = new AlgorithmRegistrySet();
    algorithms.motion.register('pop-in', 'v1', popIn, {
      semantics: [
        { family: 'motion', name: 'pop-in', summary: 'Entrance pulse.' },
        { family: 'style', name: 'brand', summary: 'Brand style declared by pop-in.' },
      ],
    });
    algorithms.motion.register('zoom-in', 'v1', zoomIn, {
      semantics: [
        { family: 'motion', name: 'zoom-in', summary: 'Zoom entrance.' },
        { family: 'style', name: 'brand', summary: 'Brand style declared by zoom-in.' },
      ],
    });
    algorithms.defineSet({
      version: 'conflict@1',
      selections: { ...emptySelections(), motion: { 'pop-in': 'v1', 'zoom-in': 'v1' } },
    });
    expect(() => buildSemanticCatalog({ algorithms, definitions: new NodeDefinitionRegistry() }))
      .toThrow('SEMANTIC_CONFLICT');
  });

  it('accepts declarations at registration through the family registries', () => {
    const algorithms = new AlgorithmRegistrySet();
    algorithms.layout.register('flow-overlay', 'v1', () => ({
      ok: false,
      diagnostics: [],
      errors: [],
    }), layoutRegistrationMetadata('flow-overlay'));
    expect(algorithms.layout.entries()).toContainEqual(expect.objectContaining({
      name: 'flow-overlay',
      version: 'v1',
      metadata: { semantics: expect.any(Array) },
    }));
  });
});

describe('semantic catalog: runtime semantic validation', () => {
  it('rejects a motion preset outside the selected catalog', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'foreign-motion',
      children: [{ id: 'a', type: 'rect', size: { height: 40 } }],
      motions: [{ preset: 'morph-zoom', target: 'a' }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const failure = result.errors.find((item) => item.code === 'INTENT_SEMANTIC_UNKNOWN');
    expect(failure?.path).toBe('$.motions[0].preset');
  });

  it('rejects a size word outside the selected catalog', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'foreign-size',
      children: [{ id: 'a', type: 'rect', size: 'huge' }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const failure = result.errors.find((item) => item.code === 'INTENT_SEMANTIC_UNKNOWN');
    expect(failure?.path).toBe('$.children[0].size');
  });

  it('rejects a relation kind outside the selected catalog', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'foreign-relation',
      children: [{ id: 'a', type: 'rect' }, { id: 'b', type: 'rect' }],
      relations: [{ id: 'r', type: 'bogus-relation', from: { ref: 'a' }, to: { ref: 'b' } }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const failure = result.errors.find((item) => item.code === 'INTENT_SEMANTIC_UNKNOWN');
    expect(failure?.path).toBe('$.relations[0].type');
  });

  it('keeps free layout and explicit frames as structural escape hatches', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'free-escape',
      layout: { mode: 'free' },
      children: [{ id: 'a', type: 'rect', frame: { x: 10, y: 10, width: 100, height: 50 } }],
      motions: [{ preset: 'fade-in', target: 'a' }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
  });
});
