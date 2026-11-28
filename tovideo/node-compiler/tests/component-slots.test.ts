import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from '../src/index.js';
import { createDefaultDefinitionRegistry, type NodeDefinition } from '../src/algorithms.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';

/**
 * Task 2 (component-system plan): named black-box slots.
 *
 * A trusted definition template may place `type:'slot'` children. The
 * agent-provided `NodeInstanceIntent.slots` map supplies an independent
 * NodeIntent per name; each slot is compiled at its allocated frame as an
 * ordinary child bundle (never stretched), and its internal ids stay private.
 */

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
} as const;

function slotComparisonDefinition(): NodeDefinition {
  return {
    name: 'slot-comparison',
    version: '1',
    accepts: { elements: ['rect', 'text'], relations: [], motions: [], instances: false },
    inputs: { properties: {}, additionalProperties: false },
    boundary: { anchors: ['left', 'right', 'center'], events: ['enter', 'complete'] },
    template: ({ instanceId, viewport }) => ({
      specVersion: '6',
      nodeId: instanceId,
      layout: { mode: 'free', padding: 0 },
      children: [
        {
          id: 'left-slot',
          type: 'slot',
          name: 'left',
          frame: { x: 0, y: 0, width: Math.round(viewport.width / 2), height: viewport.height },
        },
        {
          id: 'right-slot',
          type: 'slot',
          name: 'right',
          frame: { x: Math.round(viewport.width / 2), y: 0, width: Math.round(viewport.width / 2), height: viewport.height },
        },
      ],
      motions: [],
      timeline: { end: 120 },
    } as any),
  };
}

function slotContent(id: string, fill: string): any {
  return {
    specVersion: '6',
    nodeId: `${id}-content`,
    layout: { mode: 'flow', gap: 'normal', padding: 24 },
    children: [
      { id: `${id}-box`, type: 'rect', fill, size: { width: 'fill', height: 'medium' } },
      { id: `${id}-label`, type: 'text', text: `${id} panel`, textStyle: 'body' },
    ],
    motions: [],
    timeline: { end: 90 },
  };
}

function compiler() {
  const definitions = createDefaultDefinitionRegistry();
  definitions.register(slotComparisonDefinition());
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

function rootWithSlots(slots: Record<string, unknown>, specVersion = '6'): any {
  return {
    specVersion,
    nodeId: 'root',
    layout: { mode: 'free', padding: 0 },
    children: [
      {
        id: 'cmp',
        type: 'node-instance',
        definition: 'slot-comparison',
        frame: { x: 0, y: 0, width: 960, height: 540 },
        ...(Object.keys(slots).length > 0 ? { slots } : {}),
      },
    ],
    motions: [],
    timeline: { end: 120 },
  };
}

describe('black-box slots: successful composition', () => {
  it('compiles each slot as its own bundle at the allocated frame', async () => {
    const result = await compiler().compile(rootWithSlots({
      left: slotContent('left', 'accent'),
      right: slotContent('right', 'muted'),
    }), CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    expect(result.children).toHaveLength(1);
    const component = result.children[0];
    expect(component).toBeDefined();
    expect(component?.artifact.scene.instances).toHaveLength(2);
    const instances = component?.artifact.scene.instances ?? [];
    for (const instance of instances) {
      expect(instance.definition.name).toBe('freeform');
      expect(instance.boundaryHash).toMatch(/^[0-9a-f]{64}$/u);
      expect(instance.frame.width).toBe(480);
    }
    // The parent sees one black box; slot internals never leak into its scene.
    expect(result.artifact.scene.elements).toHaveLength(0);
    expect(result.artifact.scene.instances).toHaveLength(1);
  });
});

describe('black-box slots: failures are explicit', () => {
  it('rejects a missing slot content', async () => {
    const result = await compiler().compile(rootWithSlots({
      left: slotContent('left', 'accent'),
    }), CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SLOT_MISSING');
  });

  it('rejects slot content the template never uses', async () => {
    const result = await compiler().compile(rootWithSlots({
      left: slotContent('left', 'accent'),
      right: slotContent('right', 'muted'),
      extra: slotContent('extra', 'accent'),
    }), CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SLOT_UNUSED');
  });

  it('rejects an agent-authored slot reference outside a trusted template', async () => {
    const intent = {
      specVersion: '6',
      nodeId: 'root',
      layout: { mode: 'free', padding: 0 },
      children: [
        { id: 'raw-slot', type: 'slot', name: 'left', frame: { x: 0, y: 0, width: 480, height: 540 } },
      ],
    };
    const result = await compiler().compile(intent, CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('UNSUPPORTED_CHILD_KIND');
  });

  it('rejects slots in a v5 intent instead of silently extending v5', async () => {
    const result = await compiler().compile(rootWithSlots({
      left: slotContent('left', 'accent'),
      right: slotContent('right', 'muted'),
    }, '5'), CONTEXT);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SLOT_REQUIRES_V6');
  });
});
