import { describe, expect, it } from 'vitest';

import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { artifactHash } from '../src/artifacts.js';
import {
  createDefaultStyleExpander,
  type StyleExpander,
} from '../src/algorithms.js';
import {
  createNodeCompiler,
  type CompileResult,
  type NodeArtifact,
} from '../src/index.js';
import {
  createFakeAssetProvider,
  createFakeMeasurementProvider,
} from '../src/testing.js';
import { BASE_CONTEXT, isTextOverflow, registrationMetadata } from './helpers.js';

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function elementOf(artifact: NodeArtifact, id: string) {
  const element = artifact.scene.elements.find((item) => item.id === id);
  if (element === undefined) throw new Error(`missing element ${id}`);
  return element;
}

function relationOf(artifact: NodeArtifact, id: string) {
  const relation = artifact.scene.relations.find((item) => item.id === id);
  if (relation === undefined) throw new Error(`missing relation ${id}`);
  return relation;
}

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
}

/** A style expander whose token tables are deliberately absent. */
function createTokenlessStyleExpander(): StyleExpander {
  const base = createDefaultStyleExpander();
  return (input) => {
    const outcome = base(input);
    if (!outcome.ok) return outcome;
    const tokens = { ...outcome.value.tokens };
    delete tokens.spacing;
    delete tokens.radius;
    delete tokens.strokeWidth;
    return {
      ok: true,
      value: { ...outcome.value, tokens },
      diagnostics: outcome.diagnostics,
    };
  };
}

/**
 * Default registries plus a `no-tokens` style selected by its own set. Numeric
 * values must still compile; any semantic token must fail in preflight.
 */
function tokenlessCompiler() {
  const algorithms = createDefaultAlgorithmRegistrySet();
  algorithms.style.register('no-tokens', 'v1', createTokenlessStyleExpander(), registrationMetadata('style', 'no-tokens'));
  const selections = algorithms.getSet('studio-default@4').selections;
  algorithms.defineSet({
    version: 'lane-d@1',
    selections: {
      layout: { ...selections.layout },
      relation: { ...selections.relation },
      temporal: { ...selections.temporal },
      motion: { ...selections.motion },
      style: { ...selections.style, 'no-tokens': 'v1' },
    },
  });
  const measurements = createFakeMeasurementProvider();
  const nodeCompiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements,
      algorithms,
    },
  });
  return {
    compiler: nodeCompiler,
    measurements,
    context: {
      ...BASE_CONTEXT,
      algorithmSetVersion: 'lane-d@1',
      styleRef: { name: 'no-tokens', version: 'v1' },
    },
  };
}

function collectStrings(value: unknown, into: string[] = []): string[] {
  if (typeof value === 'string') {
    into.push(value);
    return into;
  }
  if (Array.isArray(value)) {
    for (const item of value) collectStrings(item, into);
    return into;
  }
  if (value !== null && typeof value === 'object') {
    for (const item of Object.values(value)) collectStrings(item, into);
  }
  return into;
}

describe('style tokens: spacing', () => {
  it('root flow gap tight resolves to 8px between frames', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'gap-tight',
      layout: { mode: 'flow', direction: 'column', gap: 'tight' },
      children: [
        { id: 'a', type: 'rect', size: { height: 100 } },
        { id: 'b', type: 'rect', size: { height: 100 } },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    const a = elementOf(artifact, 'a');
    const b = elementOf(artifact, 'b');
    expect(a.frame).toEqual({ x: 24, y: 24, width: 912, height: 100 });
    expect(b.frame.y - (a.frame.y + a.frame.height)).toBe(8);
  });

  it('group padding loose inscribes children by 32px', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'group-padding-loose',
      layout: { mode: 'flow', direction: 'column' },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 300, height: 300 },
          layout: { direction: 'column', padding: 'loose' },
          children: [{ id: 'inner', type: 'rect', size: { width: 'fill', height: 'fill' } }],
        },
      ],
    }, BASE_CONTEXT);
    const inner = elementOf(ok(result), 'inner');
    // Root padding 24 plus group token padding 32.
    expect(inner.frame).toEqual({ x: 56, y: 56, width: 236, height: 236 });
  });
});

describe('style tokens: radius and stroke width', () => {
  it('radius card resolves to 12 in the artifact element style', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'radius-card',
      children: [{ id: 'card', type: 'rect', size: { width: 100, height: 80 }, radius: 'card' }],
    }, BASE_CONTEXT);
    expect(elementOf(ok(result), 'card').style.radius).toBe(12);
  });

  it('relation strokeWidth bold resolves to 4 in the artifact', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'relation-bold',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 40 },
      children: [
        { id: 'a', type: 'rect', size: { width: 120, height: 120 } },
        { id: 'b', type: 'rect', size: { width: 120, height: 120 } },
      ],
      relations: [
        { id: 'link', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, avoid: 'none', strokeWidth: 'bold' },
      ],
    }, BASE_CONTEXT);
    expect(relationOf(ok(result), 'link').style.strokeWidth).toBe(4);
  });

  it('pill radius is preserved as 999 and none as 0', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'radius-pill',
      children: [
        { id: 'pill', type: 'rect', size: { height: 80 }, radius: 'pill' },
        { id: 'flat', type: 'rect', size: { height: 80 }, radius: 'none' },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expect(elementOf(artifact, 'pill').style.radius).toBe(999);
    expect(elementOf(artifact, 'flat').style.radius).toBe(0);
  });

  it('numeric gap, radius and strokeWidth bypass style tables entirely', async () => {
    const { compiler: nodeCompiler, context } = tokenlessCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'numeric-bypass',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 13, padding: 11 },
      children: [
        { id: 'a', type: 'rect', size: { width: 100, height: 100 }, radius: 7, strokeWidth: 2.5 },
        { id: 'b', type: 'rect', size: { width: 100, height: 100 } },
      ],
      relations: [
        { id: 'link', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, avoid: 'none', strokeWidth: 2.5 },
      ],
    }, context);
    const artifact = ok(result);
    expect(result.diagnostics.some((item) => item.code === 'STYLE_TOKEN_UNAVAILABLE')).toBe(false);
    const a = elementOf(artifact, 'a');
    const b = elementOf(artifact, 'b');
    expect(a.frame).toEqual({ x: 11, y: 11, width: 100, height: 100 });
    expect(b.frame.x - (a.frame.x + a.frame.width)).toBe(13);
    expect(a.style.radius).toBe(7);
    expect(a.style.strokeWidth).toBe(2.5);
    expect(relationOf(artifact, 'link').style.strokeWidth).toBe(2.5);
  });
});

describe('style tokens: explicit failures', () => {
  it('a token under a style without its table is STYLE_TOKEN_UNAVAILABLE before measurement', async () => {
    const cases = [
      {
        label: 'layout gap',
        token: 'tight',
        intent: {
          specVersion: '5',
          nodeId: 'missing-layout-token',
          layout: { mode: 'flow', gap: 'tight' },
          children: [{ id: 'a', type: 'rect', size: { height: 40 } }],
        },
      },
      {
        label: 'group padding',
        token: 'loose',
        intent: {
          specVersion: '5',
          nodeId: 'missing-group-token',
          layout: { mode: 'flow' },
          children: [{
            id: 'g',
            type: 'group',
            layout: { direction: 'column', padding: 'loose' },
            children: [{ id: 'a', type: 'rect', size: { height: 40 } }],
          }],
        },
      },
      {
        label: 'element radius',
        token: 'card',
        intent: {
          specVersion: '5',
          nodeId: 'missing-radius-token',
          children: [{ id: 'a', type: 'rect', size: { height: 40 }, radius: 'card' }],
        },
      },
      {
        label: 'relation strokeWidth',
        token: 'bold',
        intent: {
          specVersion: '5',
          nodeId: 'missing-stroke-token',
          layout: { mode: 'flow', direction: 'row' },
          children: [
            { id: 'a', type: 'rect', size: { width: 80, height: 80 } },
            { id: 'b', type: 'rect', size: { width: 80, height: 80 } },
          ],
          relations: [
            { id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, strokeWidth: 'bold' },
          ],
        },
      },
    ];

    for (const testCase of cases) {
      const { compiler: nodeCompiler, measurements, context } = tokenlessCompiler();
      const result = await nodeCompiler.compile(testCase.intent, context);
      expect(result.ok, testCase.label).toBe(false);
      if (result.ok) continue;
      const failure = result.errors.find((item) => item.code === 'STYLE_TOKEN_UNAVAILABLE');
      expect(failure, testCase.label).toBeDefined();
      expect(failure?.phase).toBe('capability');
      expect(failure?.path).toBe('$.style');
      expect(failure?.detail).toContain('no-tokens@v1');
      expect(failure?.detail).toContain(testCase.token);
      expect(measurements.calls, `${testCase.label} must fail before measurement`).toBe(0);
    }
  });

  it('an unknown spacing word is an INTENT_ENUM error', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'bad-gap',
      layout: { mode: 'flow', gap: 'huge' },
      children: [],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('INTENT_ENUM');
  });
});

describe('style tokens: refinement and artifact purity', () => {
  const NESTED_TOKEN_INTENT = {
    specVersion: '5',
    nodeId: 'nested-token-refinement',
    layout: { mode: 'flow', direction: 'row', gap: 'tight', padding: 'loose', align: 'start' },
    children: [
      { id: 'fixed', type: 'rect', fill: 'surface', size: { width: 600, height: 200 } },
      {
        id: 'g1',
        type: 'group',
        size: { width: 'fill', height: 'auto' },
        layout: { direction: 'column', gap: 'normal', padding: 'tight', align: 'start' },
        children: [{
          id: 'g2',
          type: 'group',
          size: { width: 'fill', height: 'auto' },
          layout: { direction: 'column', gap: 'tight', padding: 'normal', align: 'start' },
          children: [{
            id: 'copy',
            type: 'text',
            text: '这是一段放在两层嵌套组里的长文本，需要在窄槽内换行后才能确认不溢出。',
            textStyle: 'label',
          }],
        }],
      },
    ],
  } as const;

  it('nested group gap tokens still refine text without overflow and stay deterministic', async () => {
    const nodeCompiler = compiler();
    const first = await nodeCompiler.compile(NESTED_TOKEN_INTENT, BASE_CONTEXT);
    const second = await nodeCompiler.compile(NESTED_TOKEN_INTENT, BASE_CONTEXT);
    const artifact = ok(first);
    expect(artifactHash(ok(second))).toBe(artifactHash(artifact));

    expect(first.diagnostics.some((item) => item.code === 'TEXT_MEASUREMENT_REFINED')).toBe(true);
    expect(first.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);
    expect(first.diagnostics.filter((item) => item.code === 'LAYOUT_CHILD_OUTSIDE_CONTAINER')).toEqual([]);

    // Root 896 - fixed 600 - gap tight 8 = 288; each group removes its token
    // padding (8 then 16), leaving a 240px text slot.
    const copy = elementOf(artifact, 'copy');
    expect(copy.frame.width).toBeLessThanOrEqual(240 + 1e-6);
    expect(copy.content?.type).toBe('text');
    if (copy.content?.type === 'text') {
      expect(copy.content.lines.length).toBeGreaterThan(1);
      for (const line of copy.content.lines) {
        expect(line.width).toBeLessThanOrEqual(copy.frame.width + 1e-6);
      }
    }
  });

  it('provenance keeps the style version and the artifact contains no token strings', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'artifact-numeric',
      layout: { mode: 'flow', direction: 'row', gap: 'tight', padding: 'loose', align: 'start' },
      children: [
        { id: 'a', type: 'rect', size: { width: 120, height: 120 }, radius: 'pill', strokeWidth: 'bold' },
        { id: 'b', type: 'rect', size: { width: 120, height: 120 }, radius: 'card', strokeWidth: 'hairline' },
      ],
      relations: [
        { id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, avoid: 'none', strokeWidth: 'bold' },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expect(artifact.provenance.styleVersion).toBe('default@1');
    expect(elementOf(artifact, 'a').style.radius).toBe(999);
    expect(elementOf(artifact, 'a').style.strokeWidth).toBe(4);
    expect(elementOf(artifact, 'b').style.radius).toBe(12);
    expect(elementOf(artifact, 'b').style.strokeWidth).toBe(1);
    expect(relationOf(artifact, 'r').style.strokeWidth).toBe(4);

    const usedTokens = new Set(['tight', 'loose', 'card', 'pill', 'hairline', 'bold']);
    const leaked = collectStrings(artifact).filter((value) => usedTokens.has(value));
    expect(leaked).toEqual([]);
  });
});
