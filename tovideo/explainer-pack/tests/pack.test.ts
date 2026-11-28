import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';

import { createExplainerDefinitionRegistry, explainerPack } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

const EXPLAINER_DEFINITIONS = [
  'hero-title', 'section-title', 'key-message', 'summary',
  'lower-third', 'bullet-list', 'numbered-steps', 'code-block',
  'image-with-caption', 'screenshot', 'video-clip', 'device-frame',
  'picture-in-picture', 'camera-rig',
  'metric-card', 'line-chart', 'comparison-table', 'timeline',
  'process-steps', 'flow-diagram', 'comparison', 'annotated-image',
  'question-hook', 'concept-card', 'claim-evidence',
] as const;

describe('explainer pack: manifest', () => {
  it('declares the domain definitions and the current protocol', () => {
    expect(explainerPack.manifest.name).toBe('explainer');
    expect(explainerPack.manifest.version).toBe('5');
    expect(explainerPack.manifest.requiredProtocol).toEqual({ intent: '5', artifact: '9' });
    expect(explainerPack.manifest.provides.map((entry) => entry.family)).toEqual(
      EXPLAINER_DEFINITIONS.map(() => 'definition'),
    );
    expect(explainerPack.manifest.provides.map((entry) => entry.name)).toEqual([...EXPLAINER_DEFINITIONS]);
    expect(explainerPack.manifest.provides.map((entry) => entry.name)).not.toContain('bar-chart');
    expect(explainerPack.manifest.provides.map((entry) => entry.name)).not.toContain('sparkline');
    expect(explainerPack.algorithms).toBeUndefined();
  });

  it('keeps the convenience registry and the declared names in sync', () => {
    const definitions = createExplainerDefinitionRegistry();
    for (const name of EXPLAINER_DEFINITIONS) {
      expect(definitions.has(name)).toBe(true);
    }
    expect(definitions.has('bar-chart')).toBe(true);
    expect(definitions.has('sparkline')).toBe(true);
  });
});

describe('explainer pack: composition', () => {
  it('registers through the pack SDK without touching the baseline set', () => {
    const context = createTestPackContext();
    const report = composeNodePacksWithReport([explainerPack], context);

    expect(report.packOrder).toEqual(['explainer']);
    expect(report.algorithmSetVersion).toBe('node-packs@1');
    expect(Object.isFrozen(report.manifests[0])).toBe(true);
    for (const name of EXPLAINER_DEFINITIONS) {
      expect(context.definitions.has(name)).toBe(true);
    }
    expect(context.definitions.has('bar-chart')).toBe(true);
    expect(context.algorithms.getSet('studio-default@4').selections.motion['fade-in']).toBe('v1');
  });

  it('compiles a domain component from the composed registries', async () => {
    const context = createTestPackContext();
    const report = composeNodePacksWithReport([explainerPack], context);
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms: context.algorithms,
        definitions: context.definitions,
        shapes: context.shapes,
      },
    });

    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'hero',
      definition: 'hero-title',
      inputs: { title: '从 Pack 开始', subtitle: '核心不再包含领域组件' },
    } as unknown as NodeIntent, {
      ...BASE_CONTEXT,
      algorithmSetVersion: report.algorithmSetVersion,
    });

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['title', 'subtitle']),
    );
  });
});
