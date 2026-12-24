import { describe, expect, it } from 'vitest';

import {
  cardDefinition,
  freeformDefinition,
  NodeDefinitionRegistry,
  type NodeSpec,
  type Outcome,
} from '../src/algorithms.js';
import { parseArtifact } from '../src/artifacts.js';
import {
  createNodeCompiler,
  DEFAULT_ALGORITHM_SET_VERSION,
  type CompileResult,
} from '../src/index.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { compileIntent } from '../src/semantic/compile-intent.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT } from './helpers.js';

const STYLE_VERSIONS = { default: '1', 'hand-drawn': 'v1' } as const;

function registry(...definitions: ReturnType<typeof freeformDefinition>[]): NodeDefinitionRegistry {
  const value = new NodeDefinitionRegistry();
  for (const definition of definitions) value.register(definition);
  return value;
}

function compile(intent: unknown, definitions = registry(freeformDefinition())): Outcome<NodeSpec> {
  return compileIntent({
    intent,
    definitions,
    defaultDefinition: 'freeform',
    defaultStyleName: 'default',
    styleVersions: STYLE_VERSIONS,
    defaultMotionMood: 'normal',
  });
}

function codes(outcome: Outcome<NodeSpec>): string[] {
  return outcome.diagnostics.map((item) => item.code);
}

function expectOk(outcome: Outcome<NodeSpec>): NodeSpec {
  if (!outcome.ok) throw new Error(`expected ok, got ${outcome.errors.map((item) => item.code).join(', ')}`);
  return outcome.value;
}

function nestedGroups(depth: number): unknown[] {
  let children: unknown[] = [{ id: 'leaf', type: 'text', text: 'x' }];
  for (let level = depth; level >= 1; level -= 1) {
    children = [{ id: `g${level}`, type: 'group', children }];
  }
  return children;
}

describe('intent v4: version gate', () => {
  it('v3 is rejected after the hard bump', () => {
    const result = compile({ specVersion: '3', nodeId: 'old' });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('INTENT_UNSUPPORTED_VERSION');
  });

  it('the compiler rejects v3 before any layout runs', async () => {
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
      },
    });
    const result = await compiler.compile({ specVersion: '3', nodeId: 'old' }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.errors.map((item) => item.code)).toContain('INTENT_UNSUPPORTED_VERSION');
  });
});

describe('intent v4: group validation', () => {
  it('a top-level group is normalized with parentOf and its own child order', () => {
    const spec = expectOk(compile({
      specVersion: '5',
      nodeId: 'group-normalize',
      layout: { mode: 'flow', direction: 'column' },
      children: [
        { id: 'title', type: 'text', text: 'T' },
        {
          id: 'g',
          type: 'group',
          layout: { direction: 'row', gap: 8, padding: 0 },
          children: [
            { id: 'a', type: 'rect' },
            { id: 'b', type: 'rect' },
          ],
        },
      ],
      motions: [{ id: 'gin', preset: 'fade-in', target: 'g' }],
      timeline: { end: 30 },
    }));

    expect(spec.groups).toHaveLength(1);
    expect(spec.groups[0]?.id).toBe('g');
    expect(spec.groups[0]?.layout.direction).toBe('row');
    expect(spec.groups[0]?.layout.gap).toBe(8);
    expect(spec.groups[0]?.childIds).toEqual(['a', 'b']);
    expect(spec.childOrder).toEqual(['title', 'g']);
    expect(spec.parentOf).toEqual({ title: null, g: null, a: 'g', b: 'g' });
    expect(spec.elements.map((element) => element.id)).toEqual(['title', 'a', 'b']);
    expect(spec.groups[0]?.size).toBe('auto');
    expect(spec.groups[0]?.role).toBe('decoration');
  });

  it('group fade-in expands to leaves in pre-order exactly once', () => {
    const spec = expectOk(compile({
      specVersion: '5',
      nodeId: 'group-motion',
      layout: { mode: 'flow' },
      children: [
        {
          id: 'g',
          type: 'group',
          children: [
            { id: 'a', type: 'rect' },
            { id: 'b', type: 'rect' },
          ],
        },
        { id: 'c', type: 'rect' },
      ],
      motions: [
        { id: 'all', preset: 'fade-in', target: ['g', 'a'] },
      ],
      timeline: { end: 30 },
    }));
    expect(spec.motions[0]?.targets).toEqual(['a', 'b']);
  });

  it('draw on a group is a target-kind error', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-draw',
      layout: { mode: 'flow' },
      children: [{ id: 'g', type: 'group', children: [{ id: 'a', type: 'rect' }] }],
      relations: [],
      motions: [{ id: 'd', preset: 'draw', target: 'g' }],
      timeline: { end: 30 },
    });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('MOTION_TARGET_KIND');
  });

  it('group.enter is not a public event', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-enter',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'g', type: 'group', children: [{ id: 'b', type: 'rect' }] },
      ],
      motions: [{ id: 'm', preset: 'fade-in', target: 'a', after: ['g.enter.end'] }],
      timeline: { end: 30 },
    });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('UNKNOWN_REFERENCE');
  });

  it('a path inside a group is rejected', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-path',
      layout: { mode: 'flow' },
      children: [{
        id: 'g',
        type: 'group',
        children: [{ id: 'p', type: 'path', points: [{ x: 0, y: 0 }, { x: 1, y: 1 }] }],
      }],
    });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('PATH_IN_GROUP_UNSUPPORTED');
  });

  it('a group cannot be a relation endpoint', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-endpoint',
      layout: { mode: 'flow' },
      children: [
        { id: 'g', type: 'group', children: [{ id: 'a', type: 'rect' }] },
        { id: 'b', type: 'rect' },
      ],
      relations: [{ id: 'r', type: 'connect', from: { ref: 'g' }, to: { ref: 'b' } }],
    });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('RELATION_ENDPOINT_GROUP');
  });

  it('group mode other than flow is rejected', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-overlay',
      layout: { mode: 'flow' },
      children: [{ id: 'g', type: 'group', layout: { mode: 'overlay' }, children: [] }],
    });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('GROUP_MODE_UNSUPPORTED');
  });

  it('group nesting is bounded at 8 levels', () => {
    const ok = compile({
      specVersion: '5',
      nodeId: 'group-depth-ok',
      layout: { mode: 'flow' },
      children: nestedGroups(8),
    });
    expect(ok.ok).toBe(true);

    const tooDeep = compile({
      specVersion: '5',
      nodeId: 'group-depth-bad',
      layout: { mode: 'flow' },
      children: nestedGroups(9),
    });
    expect(tooDeep.ok).toBe(false);
    expect(codes(tooDeep)).toContain('GROUP_DEPTH_EXCEEDED');
  });

  it('ids are one flat namespace and duplicates are rejected across groups', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-duplicate',
      layout: { mode: 'flow' },
      children: [
        { id: 'g1', type: 'group', children: [{ id: 'x', type: 'rect' }] },
        { id: 'g2', type: 'group', children: [{ id: 'x', type: 'rect' }] },
      ],
    });
    expect(result.ok).toBe(false);
    expect(codes(result).filter((code) => code === 'DUPLICATE_ID').length).toBeGreaterThanOrEqual(1);
  });

  it('ids beginning with @ or $ are reserved', () => {
    const at = compile({
      specVersion: '5',
      nodeId: 'reserved-at',
      layout: { mode: 'flow' },
      children: [{ id: '@x', type: 'rect' }],
    });
    expect(codes(at)).toContain('INTENT_ID_RESERVED');

    const dollar = compile({
      specVersion: '5',
      nodeId: 'reserved-dollar',
      layout: { mode: 'flow' },
      children: [{ id: '$x', type: 'rect' }],
    });
    expect(codes(dollar)).toContain('INTENT_ID_RESERVED');
  });

  it('a free root still requires a frame for a group, but its children are flow', () => {
    const missing = compile({
      specVersion: '5',
      nodeId: 'group-free-missing',
      layout: { mode: 'free' },
      children: [{ id: 'g', type: 'group', children: [] }],
    });
    expect(codes(missing)).toContain('LAYOUT_FRAME_REQUIRED');

    const ok = compile({
      specVersion: '5',
      nodeId: 'group-free-ok',
      layout: { mode: 'free' },
      children: [{
        id: 'g',
        type: 'group',
        frame: { x: 0, y: 0, width: 100, height: 100 },
        children: [{ id: 'a', type: 'rect', size: { width: 'fill' } }],
      }],
    });
    expect(ok.ok).toBe(true);
  });

  it('a definition must opt into group containers', () => {
    const result = compile({
      specVersion: '5',
      nodeId: 'group-not-accepted',
      definition: 'card',
      inputs: { title: 'x' },
      layout: { mode: 'flow' },
      children: [{ id: 'g', type: 'group', children: [] }],
    }, registry(freeformDefinition(), cardDefinition()));
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('DEFINITION_CHILD_NOT_ACCEPTED');
  });

  it('the total child count across containers is bounded', () => {
    const children = Array.from({ length: 513 }, (_, index) => ({ id: `r${index}`, type: 'rect' }));
    const result = compile({
      specVersion: '5',
      nodeId: 'too-large',
      layout: { mode: 'flow' },
      children,
    });
    expect(result.ok).toBe(false);
    expect(codes(result)).toContain('INTENT_TOO_LARGE');
  });
});

describe('intent v4: place.between', () => {
  it('accepts two distinct earlier flow siblings in the same container', () => {
    const spec = expectOk(compile({
      specVersion: '5',
      nodeId: 'between-ok',
      layout: { mode: 'flow', direction: 'row', gap: 40 },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'] } },
      ],
    }));
    expect(spec.elements.find((element) => element.id === 'vs')?.place).toEqual({ between: ['a', 'b'] });
  });

  it('requires exactly two different references', () => {
    const one = compile({
      specVersion: '5',
      nodeId: 'between-one',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a'] } },
      ],
    });
    expect(codes(one)).toContain('PLACE_BETWEEN_INVALID');

    const same = compile({
      specVersion: '5',
      nodeId: 'between-same',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'a'] } },
      ],
    });
    expect(codes(same)).toContain('PLACE_BETWEEN_INVALID');
  });

  it('is flow-only and cannot combine with within', () => {
    const overlay = compile({
      specVersion: '5',
      nodeId: 'between-overlay',
      layout: { mode: 'overlay' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'] } },
      ],
    });
    expect(codes(overlay)).toContain('PLACE_BETWEEN_REQUIRES_FLOW');

    const ambiguous = compile({
      specVersion: '5',
      nodeId: 'between-ambiguous',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { within: 'a', between: ['a', 'b'] } },
      ],
    });
    expect(codes(ambiguous)).toContain('PLACE_TARGET_AMBIGUOUS');
  });

  it('restricts at to center/start/end and requires an earlier declaration', () => {
    const badAnchor = compile({
      specVersion: '5',
      nodeId: 'between-anchor',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'], at: 'top' } },
      ],
    });
    expect(codes(badAnchor)).toContain('PLACE_BETWEEN_ANCHOR_INVALID');

    const late = compile({
      specVersion: '5',
      nodeId: 'between-order',
      layout: { mode: 'flow' },
      children: [
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'] } },
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
      ],
    });
    expect(codes(late)).toContain('PLACEMENT_ORDER_INVALID');
  });

  it('rejects cross-container, placed and non-adjacent endpoints', () => {
    const cross = compile({
      specVersion: '5',
      nodeId: 'between-cross',
      layout: { mode: 'flow' },
      children: [
        { id: 'g1', type: 'group', children: [{ id: 'a', type: 'rect' }] },
        { id: 'g2', type: 'group', children: [{ id: 'b', type: 'rect' }] },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'] } },
      ],
    });
    expect(codes(cross)).toContain('PLACE_BETWEEN_CROSS_CONTAINER');

    const placed = compile({
      specVersion: '5',
      nodeId: 'between-placed',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'label', type: 'text', text: 'x', place: { within: 'a' } },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'label'] } },
      ],
    });
    expect(codes(placed)).toContain('PLACE_BETWEEN_ENDPOINT_NOT_FLOW');

    const nonAdjacent = compile({
      specVersion: '5',
      nodeId: 'between-non-adjacent',
      layout: { mode: 'flow' },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'c', type: 'rect' },
        { id: 'b', type: 'rect' },
        { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'] } },
      ],
    });
    expect(codes(nonAdjacent)).toContain('PLACE_BETWEEN_NOT_ADJACENT');
  });
});

describe('intent v4: relation label', () => {
  const base = {
    specVersion: '5',
    nodeId: 'label',
    layout: { mode: 'flow' },
    children: [
      { id: 'a', type: 'rect' },
      { id: 'b', type: 'rect' },
    ],
    relations: [{ id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } }],
  } as const;

  function withLabel(label: unknown): unknown {
    return {
      ...base,
      relations: [{ id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, label }],
    };
  }

  it('defaults align/side/textStyle on the normalized spec', () => {
    const spec = expectOk(compile(withLabel({ text: 'VS' })));
    expect(spec.relations[0]?.label).toEqual({
      text: 'VS',
      textStyle: 'label',
      align: 'center',
      side: 'auto',
    });
  });

  it('keeps explicit align/side and text style', () => {
    const spec = expectOk(compile(withLabel({ text: '改进', textStyle: 'caption', align: 'end', side: 'below' })));
    expect(spec.relations[0]?.label).toEqual({
      text: '改进',
      textStyle: 'caption',
      align: 'end',
      side: 'below',
    });
  });

  it('rejects empty, over-long and multi-line labels', () => {
    expect(codes(compile(withLabel({ text: '' })))).toContain('RELATION_LABEL_INVALID');
    expect(codes(compile(withLabel({ text: 'x'.repeat(33) })))).toContain('RELATION_LABEL_INVALID');
    expect(codes(compile(withLabel({ text: 'a\nb' })))).toContain('RELATION_LABEL_INVALID');
  });

  it('rejects unknown label alignment or side values', () => {
    expect(codes(compile(withLabel({ text: 'x', align: 'left' })))).toContain('INTENT_ENUM');
    expect(codes(compile(withLabel({ text: 'x', side: 'left' })))).toContain('INTENT_ENUM');
  });

  it('the artifact schema accepts a resolved label and rejects a bad fill', async () => {
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
      },
    });
    const result: CompileResult = await compiler.compile(DEMO_INTENT, BASE_CONTEXT);
    if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
    const clone = JSON.parse(JSON.stringify(result.artifact)) as Record<string, unknown> & {
      scene: { relations: Array<Record<string, unknown>> };
    };
    const relation = clone.scene.relations[0];
    if (relation === undefined) throw new Error('expected a relation');
    relation.label = {
      text: 'VS',
      lines: [{ text: 'VS', width: 20 }],
      fontSize: 20,
      fontFamily: 'Inter, system-ui, sans-serif',
      lineHeight: 1.4,
      align: 'center',
      fill: '#1f2933',
      frame: { x: 10, y: 10, width: 20, height: 28 },
      anchorLength: 0,
    };
    expect(parseArtifact(JSON.stringify(clone)).scene.relations[0]?.label?.text).toBe('VS');

    (relation.label as { fill: string }).fill = 'red';
    expect(() => parseArtifact(JSON.stringify(clone))).toThrow(/#rrggbb/u);
  });
});

describe('intent v4: compiler layout guard', () => {
  it('refuses group intents on a v1 layout resolver instead of flattening them', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const selections = algorithms.getSet(DEFAULT_ALGORITHM_SET_VERSION).selections;
    algorithms.defineSet({
      version: 'v1-layout@1',
      selections: { ...selections, layout: { 'flow-overlay': 'v1' } },
    });
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms,
      },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'guard',
      layout: { mode: 'flow' },
      children: [{ id: 'g', type: 'group', children: [{ id: 'a', type: 'rect' }] }],
    }, { ...BASE_CONTEXT, algorithmSetVersion: 'v1-layout@1' });
    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.errors.map((item) => item.code)).toContain('LAYOUT_RESOLVER_UNSUPPORTED');
  });
});
