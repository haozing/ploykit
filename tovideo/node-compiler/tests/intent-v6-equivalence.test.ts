import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import type { ArtifactBundle } from '../src/contract/artifact.js';

/**
 * Task 4 gate: Intent v6 is an expression enhancement, not a behaviour change.
 * For intents that use no v6 feature, compiling the same inputs as v5 and v6
 * must produce byte-identical artifacts except the recorded intent version.
 */

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 7,
} as const;

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
}

/** Artifact identity excludes only the intentionally different version field. */
function canonical(value: unknown): string {
  return JSON.stringify(value, (key, current) => (
    key === 'intentSpecVersion' ? '<version>' : current
  ));
}

function canonicalBundle(bundle: ArtifactBundle): string {
  return canonical({ artifact: bundle.artifact, children: bundle.children });
}

const INTENTS: Array<{ name: string; intent: Record<string, unknown> }> = [
  {
    name: 'flow primitives',
    intent: {
      nodeId: 'flow',
      layout: { mode: 'flow', gap: 'normal', padding: 24 },
      children: [
        { id: 'title', type: 'text', text: 'Hello', textStyle: 'display' },
        { id: 'panel', type: 'rect', fill: 'surface', size: { width: 'fill', height: 'medium' } },
      ],
      motions: [{ id: 'title-in', preset: 'fade-in', target: 'title' }],
      timeline: { end: 90 },
    },
  },
  {
    name: 'relation',
    intent: {
      nodeId: 'relation',
      layout: { mode: 'free', padding: 0 },
      children: [
        { id: 'a', type: 'rect', fill: 'accent', frame: { x: 100, y: 200, width: 120, height: 80 } },
        { id: 'b', type: 'rect', fill: 'muted', frame: { x: 600, y: 200, width: 120, height: 80 } },
      ],
      relations: [{ id: 'link', type: 'connect', from: { ref: 'a', anchor: 'right' }, to: { ref: 'b', anchor: 'left' } }],
      timeline: { end: 60 },
    },
  },
  {
    name: 'definition root',
    intent: {
      definition: 'card',
      inputs: { title: 'Card title', accent: 'accent' },
      timeline: { end: 60 },
    },
  },
  {
    name: 'black-box child',
    intent: {
      nodeId: 'parent',
      layout: { mode: 'flow', gap: 'normal', padding: 24 },
      children: [
        { id: 'child', type: 'node-instance', definition: 'card', inputs: { title: 'Nested' }, size: { width: 'fill', height: 'medium' } },
      ],
      timeline: { end: 60 },
    },
  },
];

describe('intent v5 → v6 equivalence', () => {
  for (const { name, intent } of INTENTS) {
    it(`${name}: identical artifact except the recorded intent version`, async () => {
      const v5 = await compiler().compile({ specVersion: '5', ...intent }, CONTEXT);
      const v6 = await compiler().compile({ specVersion: '6', ...intent }, CONTEXT);
      expect(v5.ok && v6.ok).toBe(true);
      if (!v5.ok || !v6.ok) return;

      expect(v6.artifact.provenance.intentSpecVersion).toBe('6');
      expect(v5.artifact.provenance.intentSpecVersion).toBe('5');
      expect(canonicalBundle({ artifact: v5.artifact, children: v5.children }))
        .toBe(canonicalBundle({ artifact: v6.artifact, children: v6.children }));
      expect(v5.artifact.protocolVersion).toBe('9');
      expect(v6.artifact.protocolVersion).toBe('9');
    });
  }

  it('reports the same diagnostics for the same invalid intent', async () => {
    const intent = {
      nodeId: 'invalid',
      children: [{ id: 'x', type: 'rect', fill: 'not-a-token' }],
      timeline: { end: 60 },
    };
    const v5 = await compiler().compile({ specVersion: '5', ...intent }, CONTEXT);
    const v6 = await compiler().compile({ specVersion: '6', ...intent }, CONTEXT);
    if (v5.ok || v6.ok) throw new Error('expected both compiles to fail');
    expect(v5.diagnostics.map((item) => `${item.code}@${item.path}`))
      .toEqual(v6.diagnostics.map((item) => `${item.code}@${item.path}`));
  });
});
