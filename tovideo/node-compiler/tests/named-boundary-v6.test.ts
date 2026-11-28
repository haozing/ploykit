import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from '../src/index.js';
import { createDefaultDefinitionRegistry, type NodeDefinition } from '../src/algorithms.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';

/**
 * Task 3 (component-system plan): named point anchors and public event
 * patterns. A trusted template publishes an internal element's standard point
 * under a public name; parents can reference only declared names/patterns.
 * Artifact v9 is unchanged: `boundary.anchors` is already a point map.
 */

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
} as const;

function publishDemoDefinition(): NodeDefinition {
  return {
    name: 'publish-demo',
    version: '1',
    accepts: { elements: ['rect'], relations: [], motions: [], instances: false },
    inputs: { properties: {}, additionalProperties: false },
    boundary: {
      anchors: ['center', 'target'],
      anchorPatterns: ['item.*'],
      events: ['enter', 'complete', 'reveal.correction'],
    },
    template: ({ instanceId }) => ({
      specVersion: '6',
      nodeId: instanceId,
      layout: { mode: 'free', padding: 0 },
      children: [
        { id: 'toggle', type: 'rect', fill: 'accent', frame: { x: 40, y: 30, width: 200, height: 100 } },
        { id: 'item-one', type: 'rect', fill: 'muted', frame: { x: 40, y: 160, width: 120, height: 60 } },
      ],
      publish: {
        anchors: {
          target: { ref: 'toggle', at: 'center' },
          'item.one': { ref: 'item-one', at: 'left' },
        },
      },
      motions: [],
      timeline: { end: 60 },
    } as any),
  };
}

function compiler() {
  const definitions = createDefaultDefinitionRegistry();
  definitions.register(publishDemoDefinition());
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

function rootWithRelations(anchors: Array<{ from: string; to: string }>): any {
  return {
    specVersion: '6',
    nodeId: 'root',
    layout: { mode: 'free', padding: 0 },
    children: [
      {
        id: 'cmp',
        type: 'node-instance',
        definition: 'publish-demo',
        frame: { x: 100, y: 50, width: 400, height: 300 },
      },
      { id: 'dot', type: 'rect', fill: 'accent', frame: { x: 800, y: 400, width: 40, height: 40 } },
    ],
    relations: anchors.map((pair, index) => ({
      id: `link-${index}`,
      type: 'connect',
      from: { ref: 'cmp', anchor: pair.from },
      to: { ref: 'dot', anchor: pair.to },
    })),
    timeline: { end: 60 },
  };
}

describe('named anchors: publication and composition', () => {
  it('publishes declared point anchors and resolves a parent relation through them', async () => {
    const result = await compiler().compile(rootWithRelations([{ from: 'target', to: 'left' }]), CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    const component = result.children[0];
    expect(component?.artifact.protocolVersion).toBe('9');
    const target = component?.artifact.boundary.anchors.target;
    expect(target).toEqual({ x: 140, y: 80 });
    expect(component?.artifact.boundary.anchors['item.one']).toEqual({ x: 40, y: 190 });

    const mapped = result.artifact.scene.instances[0]?.boundary.anchors.target;
    expect(mapped).toEqual({ x: 240, y: 130 });
    expect(result.artifact.scene.relations).toHaveLength(1);
  });

  it('resolves a pattern-declared anchor only when the template published that exact name', async () => {
    const result = await compiler().compile(rootWithRelations([{ from: 'item.one', to: 'left' }]), CONTEXT);
    expect(result.ok).toBe(true);
  });

  it('rejects a reference to a name the declaration only covers by pattern but the template never published', async () => {
    const result = await compiler().compile(rootWithRelations([{ from: 'item.two', to: 'left' }]), CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('BOUNDARY_ANCHOR_MISSING');
  });

  it('rejects a reference to a private internal element id', async () => {
    const result = await compiler().compile(rootWithRelations([{ from: 'toggle', to: 'left' }]), CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('BOUNDARY_ANCHOR_MISSING');
    expect(result.diagnostics[0]?.detail).toContain('target');
  });
});

describe('named anchors: trust boundary', () => {
  it('rejects an agent-authored publish block at the root', async () => {
    const result = await compiler().compile({
      specVersion: '6',
      nodeId: 'root',
      definition: 'publish-demo',
      inputs: {},
      publish: { anchors: { hacked: { ref: 'toggle', at: 'center' } } },
    }, CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('INTENT_UNKNOWN_FIELD');
    expect(result.diagnostics.map((item) => item.path)).toContain('$.publish');
  });

  it('rejects a published name that collides with a standard anchor', async () => {
    const definitions = createDefaultDefinitionRegistry();
    const definition = publishDemoDefinition();
    (definition as any).template = () => ({
      specVersion: '6',
      nodeId: 'x',
      layout: { mode: 'free', padding: 0 },
      children: [{ id: 'toggle', type: 'rect', fill: 'accent', frame: { x: 0, y: 0, width: 10, height: 10 } }],
      publish: { anchors: { left: { ref: 'toggle', at: 'center' } } },
      motions: [],
      timeline: { end: 30 },
    });
    definitions.register(definition);
    const result = await createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        definitions,
      },
    }).compile(rootWithRelations([{ from: 'target', to: 'left' }]), CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('BOUNDARY_ANCHOR_UNDECLARED');
  });
});

describe('public event patterns: declaration gate', () => {
  it('rejects an unsupported event namespace at registration', () => {
    const definition = publishDemoDefinition();
    definition.boundary.events = ['enter', 'bogus.event'];
    expect(() => {
      const definitions = createDefaultDefinitionRegistry();
      definitions.register(definition);
    }).toThrow(/bogus\.event/u);
  });
});
