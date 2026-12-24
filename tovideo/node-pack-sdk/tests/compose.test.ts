import { describe, expect, it } from 'vitest';

import { DEFAULT_ALGORITHM_SET_VERSION } from 'semantic-node-compiler';
import {
  AlgorithmRegistrySet,
  type AlgorithmSelections,
  type MotionPreset,
} from 'semantic-node-compiler/algorithms';

import { composeNodePacks, composeNodePacksWithReport } from '../src/index.js';
import { createTestPackContext } from '../src/testing.js';
import {
  declaration,
  registerDefinition,
  testMotionPreset,
  testPack,
} from './helpers.js';

function cloneSelections(selections: AlgorithmSelections): AlgorithmSelections {
  return {
    layout: { ...selections.layout },
    relation: { ...selections.relation },
    temporal: { ...selections.temporal },
    motion: { ...selections.motion },
    style: { ...selections.style },
  };
}

describe('composeNodePacks: explicit order', () => {
  it('registers packs in caller order and records provenance', () => {
    const context = createTestPackContext();
    const editorial = testPack('editorial-diagram', {
      provides: [declaration('definition', 'comparison-split')],
      register: registerDefinition('comparison-split'),
    });
    const agent = testPack('agent-explainer', {
      provides: [declaration('definition', 'agent-character')],
      register: registerDefinition('agent-character'),
    });

    const report = composeNodePacksWithReport([editorial, agent], context);

    expect(report.packOrder).toEqual(['editorial-diagram', 'agent-explainer']);
    expect(report.manifests.map((manifest) => manifest.name)).toEqual([
      'editorial-diagram',
      'agent-explainer',
    ]);
    expect(report.algorithmSetVersion).toBe('node-packs@1');
    expect(context.definitions.has('comparison-split')).toBe(true);
    expect(context.definitions.has('agent-character')).toBe(true);
    expect(context.definitions.isSealed()).toBe(false);
    expect(context.algorithms.isSealed()).toBe(false);
    expect(Object.isFrozen(report)).toBe(true);
    expect(Object.isFrozen(report.packOrder)).toBe(true);
  });

  it('composeNodePacks returns manifests only, still in caller order', () => {
    const context = createTestPackContext();
    const first = testPack('first', {
      provides: [declaration('definition', 'first-def')],
      register: registerDefinition('first-def'),
    });
    const second = testPack('second', {
      provides: [declaration('definition', 'second-def')],
      register: registerDefinition('second-def'),
    });

    const manifests = composeNodePacks([second, first], context);

    expect(manifests.map((manifest) => manifest.name)).toEqual(['second', 'first']);
    expect(Object.isFrozen(manifests)).toBe(true);
  });

  it('rejects duplicate pack names before any registration happens', () => {
    const context = createTestPackContext();
    const pack = testPack('same-name', {
      provides: [declaration('definition', 'same-def')],
      register: registerDefinition('same-def'),
    });
    const twin = testPack('same-name', {
      provides: [declaration('definition', 'twin-def')],
      register: registerDefinition('twin-def'),
    });

    expect(() => composeNodePacks([pack, pack], context)).toThrow('PACK_DUPLICATE');
    expect(() => composeNodePacks([pack, twin], context)).toThrow('PACK_DUPLICATE');
    expect(context.definitions.has('same-def')).toBe(false);
    expect(context.definitions.has('twin-def')).toBe(false);
  });
});

describe('composeNodePacks: registry sealing', () => {
  it('refuses to write into already sealed registries', () => {
    const context = createTestPackContext();
    context.definitions.seal();

    expect(() => composeNodePacks([], context)).toThrow('PACK_REGISTRY_SEALED');

    const algorithmContext = createTestPackContext();
    algorithmContext.algorithms.seal();
    expect(() => composeNodePacks([], algorithmContext)).toThrow('PACK_REGISTRY_SEALED');
  });

  it('refuses to compose again after the caller seals the world', () => {
    const context = createTestPackContext();
    composeNodePacks([], context);
    context.algorithms.seal();

    expect(() => composeNodePacks([], context)).toThrow('PACK_REGISTRY_SEALED');
  });
});

describe('composeNodePacks: Algorithm Sets', () => {
  it('refuses to compose without the baseline Algorithm Set', () => {
    const context = createTestPackContext({ algorithms: new AlgorithmRegistrySet() });

    expect(() => composeNodePacks([], context)).toThrow('PACK_BASE_SET_NOT_FOUND');
  });

  it('merges baseline selections with pack increments and leaves the baseline intact', () => {
    const context = createTestPackContext();
    // The core registry already ships fade-in@v2; packs must stay independent
    // of the evolving baseline, so this fixture uses a private version.
    const preset: MotionPreset = testMotionPreset('fade-in', 'v2-sdk-fixture');
    const motionPack = testPack('motion-pack', {
      provides: [declaration('motion', 'fade-in')],
      register(registerContext) {
        registerContext.algorithms.motion.register('fade-in', 'v2-sdk-fixture', preset, {
          semantics: [declaration('motion', 'fade-in')],
        });
      },
      algorithms: { motion: { 'fade-in': 'v2-sdk-fixture' } },
    });

    const report = composeNodePacksWithReport([motionPack], context);
    const composed = context.algorithms.getSet(report.algorithmSetVersion);
    const baseline = context.algorithms.getSet(DEFAULT_ALGORITHM_SET_VERSION);

    expect(composed.version).toBe('node-packs@1');
    expect(composed.selections.layout['flow-overlay']).toBe('v2');
    expect(composed.selections.relation.connect).toBe('v1');
    expect(composed.selections.style.default).toBe('1');
    expect(composed.selections.motion['fade-in']).toBe('v2-sdk-fixture');
    expect(composed.selections.motion.draw).toBe('v1');

    expect(baseline.selections.motion['fade-in']).toBe('v1');
    expect(context.algorithms.motion.has('fade-in', 'v2-sdk-fixture')).toBe(true);
    expect(context.algorithms.setVersions()).toEqual(['node-packs@1', 'studio-default@4', 'studio-default@5', 'studio-default@6']);
  });

  it('honours an explicit composed set version', () => {
    const context = createTestPackContext({ algorithmSetVersion: 'node-packs-test@1' });
    const report = composeNodePacksWithReport([], context);

    expect(report.algorithmSetVersion).toBe('node-packs-test@1');
    expect(context.algorithms.hasSet('node-packs-test@1')).toBe(true);
  });

  it('reuses an existing target set when selections are identical', () => {
    const context = createTestPackContext();
    const baseline = context.algorithms.getSet(DEFAULT_ALGORITHM_SET_VERSION);
    context.algorithms.defineSet({
      version: 'node-packs@1',
      selections: cloneSelections(baseline.selections),
    });

    const report = composeNodePacksWithReport([], context);

    expect(report.algorithmSetVersion).toBe('node-packs@1');
    expect(context.algorithms.getSet('node-packs@1').selections).toEqual(baseline.selections);
  });

  it('rejects an existing target set with different selections', () => {
    const context = createTestPackContext();
    const baseline = context.algorithms.getSet(DEFAULT_ALGORITHM_SET_VERSION);
    const selections = cloneSelections(baseline.selections);
    selections.layout['flow-overlay'] = 'v1';
    context.algorithms.defineSet({ version: 'node-packs@1', selections });

    expect(() => composeNodePacks([], context)).toThrow('PACK_ALGORITHM_SET_CONFLICT');
  });

  it('rejects two packs selecting different versions of the same algorithm', () => {
    const context = createTestPackContext();
    const owner = testPack('owner', {
      provides: [declaration('motion', 'fade-in')],
      register(registerContext) {
        registerContext.algorithms.motion.register('fade-in', 'v9-sdk-owner', testMotionPreset('fade-in', 'v9-sdk-owner'), {
          semantics: [declaration('motion', 'fade-in')],
        });
      },
      algorithms: { motion: { 'fade-in': 'v9-sdk-owner' } },
    });
    const challenger = testPack('challenger', {
      algorithms: { motion: { 'fade-in': 'v1' } },
    });

    expect(() => composeNodePacks([owner, challenger], context))
      .toThrow('PACK_ALGORITHM_SELECTION_CONFLICT');
  });
});
