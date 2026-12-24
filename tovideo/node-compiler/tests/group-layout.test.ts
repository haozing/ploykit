import { describe, expect, it } from 'vitest';

import {
  AlgorithmRegistrySet,
  createConnectResolver,
  createDefaultStyleExpander,
  createDrawPreset,
  createFadeInPreset,
  createFlashInPreset,
  createHandDrawnStyleExpander,
  createTimelineDagResolver,
  createYellowHandDrawnStyleExpander,
  type LayoutResolver,
} from '../src/algorithms.js';
import { artifactHash } from '../src/artifacts.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import type { LayoutPlan } from '../src/contract/node.js';
import type { SpatialFrame } from '../src/contract/spatial.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { createFlowOverlayLayoutResolver, createFlowOverlayLayoutResolverV2 } from '../src/solver/layout/flow-overlay.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, layoutRegistrationMetadata, registrationMetadata } from './helpers.js';

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function elementFrame(artifact: NodeArtifact, id: string): SpatialFrame {
  const element = artifact.scene.elements.find((item) => item.id === id);
  if (element === undefined) throw new Error(`missing element ${id}`);
  return element.frame;
}

function expectFrame(actual: SpatialFrame | undefined, expected: SpatialFrame): void {
  expect(actual).toBeDefined();
  if (actual === undefined) return;
  expect(actual.x).toBeCloseTo(expected.x, 6);
  expect(actual.y).toBeCloseTo(expected.y, 6);
  expect(actual.width).toBeCloseTo(expected.width, 6);
  expect(actual.height).toBeCloseTo(expected.height, 6);
}

/**
 * Default algorithm set with a spy around `flow-overlay@v2`, so group frames
 * (which never enter the scene) can be asserted. The captured plan is the one
 * from the last layout pass, i.e. the refined pass.
 */
function spyCompiler() {
  const algorithms = new AlgorithmRegistrySet();
  const resolverV2 = createFlowOverlayLayoutResolverV2();
  let captured: LayoutPlan | undefined;
  const spy: LayoutResolver = (input) => {
    const outcome = resolverV2(input);
    if (outcome.ok) captured = outcome.value;
    return outcome;
  };
  algorithms.layout.register('flow-overlay', 'v1', createFlowOverlayLayoutResolver(), layoutRegistrationMetadata('flow-overlay'));
  algorithms.layout.register('flow-overlay', 'v2', spy, layoutRegistrationMetadata('flow-overlay'));
  algorithms.relation.register('connect', 'v1', createConnectResolver(), registrationMetadata('relation', 'connect'));
  algorithms.temporal.register('timeline-dag', 'v1', createTimelineDagResolver(), registrationMetadata('temporal', 'timeline-dag'));
  algorithms.motion.register('fade-in', 'v1', createFadeInPreset(), registrationMetadata('motion', 'fade-in'));
  algorithms.motion.register('draw', 'v1', createDrawPreset(), registrationMetadata('motion', 'draw'));
  algorithms.motion.register('flash-in', 'v1', createFlashInPreset(), registrationMetadata('motion', 'flash-in'));
  algorithms.style.register('default', '1', createDefaultStyleExpander(), registrationMetadata('style', 'default'));
  algorithms.style.register('hand-drawn', 'v1', createHandDrawnStyleExpander(), registrationMetadata('style', 'hand-drawn'));
  algorithms.style.register('yellow-hand-drawn', 'v1', createYellowHandDrawnStyleExpander(), registrationMetadata('style', 'yellow-hand-drawn'));
  algorithms.defineSet({
    version: 'studio-default@4',
    selections: {
      layout: { 'flow-overlay': 'v2' },
      relation: { connect: 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: { 'fade-in': 'v1', draw: 'v1', 'flash-in': 'v1' },
      style: { default: '1', 'hand-drawn': 'v1', 'yellow-hand-drawn': 'v1' },
    },
  });
  const measurements = createFakeMeasurementProvider();
  const compiler = createNodeCompiler({
    services: { assets: createFakeAssetProvider(), measurements, algorithms },
  });
  return { compiler, measurements, layout: () => captured };
}

/** Plain compiler using the built-in default set (which selects v2). */
function compiler() {
  return createNodeCompiler({
    services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
  });
}

const STEPS_INTENT = {
  specVersion: '5',
  nodeId: 'steps',
  layout: { mode: 'flow', direction: 'column', gap: 16, padding: 24, align: 'stretch', justify: 'start' },
  children: [
    { id: 'title', type: 'text', text: '标题', textStyle: 'title', role: 'title' },
    {
      id: 'steps',
      type: 'group',
      size: { width: 'fill', height: 'auto' },
      layout: { direction: 'row', gap: 24, padding: 16, align: 'start', justify: 'start' },
      children: [
        { id: 'step-1', type: 'rect', fill: 'surface', size: { width: 120, height: 120 } },
        { id: 'step-2', type: 'rect', fill: 'surface', size: { width: 120, height: 120 } },
        { id: 'step-3', type: 'rect', fill: 'surface', size: { width: 120, height: 120 } },
      ],
    },
  ],
} as const;

describe('group layout: flow and sizing', () => {
  it('title above a row group: exact frames for the steps shape', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile(STEPS_INTENT, BASE_CONTEXT);
    const artifact = ok(result);

    // title: 2 Han glyphs at title size (32px), one line.
    expectFrame(elementFrame(artifact, 'title'), { x: 24, y: 24, width: 64, height: 41.6 });
    // group height = content 120 + padding 16*2; width is fill (912).
    expectFrame(layout()?.frames.steps, { x: 24, y: 81.6, width: 912, height: 152 });
    // group content box: x 40, y 97.6, 880x120; three 120px cards, gap 24.
    expectFrame(elementFrame(artifact, 'step-1'), { x: 40, y: 97.6, width: 120, height: 120 });
    expectFrame(elementFrame(artifact, 'step-2'), { x: 184, y: 97.6, width: 120, height: 120 });
    expectFrame(elementFrame(artifact, 'step-3'), { x: 328, y: 97.6, width: 120, height: 120 });

    expect(artifact.provenance.layoutVersion).toBe('flow-overlay@v2');
    expect(artifact.scene.elements.map((item) => item.id)).toEqual(['title', 'step-1', 'step-2', 'step-3']);
    expect(layout()?.textSlots?.title).toBe('measured');
  });

  it('auto height equals content plus padding; fill width consumes the slot', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'auto-group',
      layout: { mode: 'flow', direction: 'column', padding: 24 },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 'fill', height: 'auto' },
          layout: { direction: 'row', gap: 10, padding: 12, align: 'start' },
          children: [{ id: 'only', type: 'rect', size: { width: 50, height: 60 } }],
        },
      ],
    }, BASE_CONTEXT);
    ok(result);
    expectFrame(layout()?.frames.g, { x: 24, y: 24, width: 912, height: 84 });
    expectFrame(elementFrame(ok(result), 'only'), { x: 36, y: 36, width: 50, height: 60 });
  });

  it('two levels of nesting honor per-group gap, padding and align', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'nested-groups',
      layout: { mode: 'flow', direction: 'column', gap: 16, padding: 24, align: 'stretch' },
      children: [
        {
          id: 'outer',
          type: 'group',
          size: { width: 'fill', height: 'auto' },
          layout: { direction: 'row', gap: 10, padding: 10, align: 'start', justify: 'start' },
          children: [
            {
              id: 'left',
              type: 'group',
              size: { width: 200, height: 200 },
              layout: { direction: 'column', gap: 8, padding: 12, align: 'start' },
              children: [
                { id: 'a', type: 'rect', size: { width: 50, height: 50 } },
                { id: 'b', type: 'rect', size: { width: 60, height: 60 } },
              ],
            },
            {
              id: 'right',
              type: 'group',
              size: { width: 'fill', height: 200 },
              layout: { direction: 'column', gap: 4, padding: 8, align: 'center' },
              children: [
                { id: 'c', type: 'rect', size: { width: 20, height: 20 } },
                { id: 'd', type: 'rect', size: { width: 20, height: 20 } },
              ],
            },
          ],
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    const plan = layout();

    expectFrame(plan?.frames.outer, { x: 24, y: 24, width: 912, height: 220 });
    expectFrame(plan?.frames.left, { x: 34, y: 34, width: 200, height: 200 });
    expectFrame(plan?.frames.right, { x: 244, y: 34, width: 682, height: 200 });
    expectFrame(elementFrame(artifact, 'a'), { x: 46, y: 46, width: 50, height: 50 });
    expectFrame(elementFrame(artifact, 'b'), { x: 46, y: 104, width: 60, height: 60 });
    expectFrame(elementFrame(artifact, 'c'), { x: 575, y: 42, width: 20, height: 20 });
    expectFrame(elementFrame(artifact, 'd'), { x: 575, y: 66, width: 20, height: 20 });
  });

  it('place.within targets a card inside a group and stays in its content box', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'group-within',
      layout: { mode: 'flow', direction: 'column', gap: 16, padding: 24, align: 'start' },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 500, height: 'auto' },
          layout: { direction: 'column', gap: 12, padding: 20, align: 'start' },
          children: [
            { id: 'card', type: 'rect', size: { width: 'fill', height: 100 } },
            {
              id: 'label',
              type: 'text',
              text: '标签',
              textStyle: 'label',
              place: { within: 'card', at: 'top-left', inset: 10 },
            },
          ],
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expectFrame(layout()?.frames.g, { x: 24, y: 24, width: 500, height: 140 });
    expectFrame(elementFrame(artifact, 'card'), { x: 44, y: 44, width: 460, height: 100 });
    expectFrame(elementFrame(artifact, 'label'), { x: 54, y: 54, width: 40, height: 28 });
    expect(layout()?.textSlots?.label).toBe('measured');
  });

  it('place.at center inside a group uses that group content box, not the root', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'group-center',
      layout: { mode: 'flow', direction: 'column', padding: 24, align: 'start' },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 400, height: 300 },
          layout: { direction: 'column', padding: 0, align: 'start' },
          children: [{ id: 'dot', type: 'rect', size: { width: 20, height: 20 }, place: { at: 'center' } }],
        },
      ],
    }, BASE_CONTEXT);
    ok(result);
    expectFrame(layout()?.frames.g, { x: 24, y: 24, width: 400, height: 300 });
    expectFrame(elementFrame(ok(result), 'dot'), { x: 214, y: 164, width: 20, height: 20 });
    // Root content center is (480, 270); the group's center is (224, 174).
    expect(elementFrame(ok(result), 'dot').x).not.toBeCloseTo(480 - 10, 6);
  });

  it('a group inside a free root keeps its explicit frame and flows its children', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'free-group',
      layout: { mode: 'free' },
      children: [
        {
          id: 'g',
          type: 'group',
          frame: { x: 100, y: 100, width: 200, height: 100 },
          layout: { direction: 'row', gap: 10, padding: 10, align: 'start', justify: 'start' },
          children: [
            { id: 'a', type: 'rect', size: { width: 60, height: 60 } },
            { id: 'b', type: 'rect', size: { width: 60, height: 60 } },
          ],
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expectFrame(layout()?.frames.g, { x: 100, y: 100, width: 200, height: 100 });
    expectFrame(elementFrame(artifact, 'a'), { x: 110, y: 110, width: 60, height: 60 });
    expectFrame(elementFrame(artifact, 'b'), { x: 180, y: 110, width: 60, height: 60 });
    expect(artifact.scene.elements.map((item) => item.id)).toEqual(['a', 'b']);
  });

  it('an empty auto group is GROUP_EMPTY and keeps a positive frame', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'empty-group',
      layout: { mode: 'flow', direction: 'column', padding: 24 },
      children: [{ id: 'empty', type: 'group', size: 'auto', children: [] }],
    }, BASE_CONTEXT);
    ok(result);
    const frame = layout()?.frames.empty;
    expect(frame?.width).toBeGreaterThanOrEqual(1);
    expect(frame?.height).toBeGreaterThanOrEqual(1);
    const info = result.diagnostics.find((item) => item.code === 'GROUP_EMPTY');
    expect(info?.severity).toBe('info');
    expect(info?.ref).toBe('empty');
  });

  it('a fixed child larger than its group content box is a degraded warning', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'group-child-outside',
      layout: { mode: 'flow', direction: 'column', padding: 24, align: 'start' },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 100, height: 100 },
          layout: { direction: 'column', gap: 0, padding: 0, align: 'start' },
          children: [{ id: 'wide', type: 'rect', size: { width: 300, height: 50 } }],
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expectFrame(elementFrame(artifact, 'wide'), { x: 24, y: 24, width: 300, height: 50 });
    const warning = result.diagnostics.find((item) => item.code === 'LAYOUT_CHILD_OUTSIDE_CONTAINER');
    expect(warning?.severity).toBe('warning');
    expect(warning?.degraded).toBe(true);
    expect(warning?.ref).toBe('wide');
  });

  it('nesting deeper than the bound is rejected with GROUP_DEPTH_EXCEEDED', async () => {
    let children: unknown[] = [{ id: 'leaf', type: 'text', text: 'x' }];
    for (let level = 9; level >= 1; level -= 1) {
      children = [{ id: `g${level}`, type: 'group', children }];
    }
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'too-deep',
      layout: { mode: 'flow' },
      children,
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('GROUP_DEPTH_EXCEEDED');
  });

  it('auto group with a fill child on its main axis is an explicit conflict', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'auto-fill-conflict',
      layout: { mode: 'flow', direction: 'column', padding: 24 },
      children: [
        {
          id: 'g',
          type: 'group',
          size: 'auto',
          layout: { direction: 'row', gap: 0, padding: 0 },
          children: [{ id: 'a', type: 'rect', size: { width: 'fill', height: 50 } }],
        },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const conflict = result.errors.find((item) => item.code === 'GROUP_AUTO_FILL_CONFLICT');
    expect(conflict?.phase).toBe('layout');
  });

  it('a group fade-in expands to one opacity track per leaf and none for the group', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'group-fade',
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
      ],
      motions: [{ id: 'gin', preset: 'fade-in', target: 'g' }],
      timeline: { end: 30 },
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expect(artifact.scene.elements.map((item) => item.id)).toEqual(['a', 'b']);
    expect(artifact.motion.tracks.map((track) => track.target).sort()).toEqual(['a.opacity', 'b.opacity']);
    expect(artifact.motion.tracks.some((track) => track.target === 'g.opacity')).toBe(false);
  });

  it('is deterministic across two compiles', async () => {
    const first = ok(await compiler().compile(STEPS_INTENT, BASE_CONTEXT));
    const second = ok(await compiler().compile(STEPS_INTENT, BASE_CONTEXT));
    expect(artifactHash(second)).toBe(artifactHash(first));
  });

  it('the default set selects flow-overlay@v2 while v1 stays registered', () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    expect(algorithms.getSet('studio-default@4').selections.layout['flow-overlay']).toBe('v2');
    expect(algorithms.layout.has('flow-overlay', 'v1')).toBe(true);
    expect(algorithms.layout.has('flow-overlay', 'v2')).toBe(true);
  });

  it('selecting v1 for a group intent is refused instead of flattening it', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const selections = algorithms.getSet('studio-default@4').selections;
    algorithms.defineSet({
      version: 'groups-on-v1@1',
      selections: { ...selections, layout: { 'flow-overlay': 'v1' } },
    });
    const nodeCompiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider(), algorithms },
    });
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'v1-guard',
      layout: { mode: 'flow' },
      children: [{ id: 'g', type: 'group', children: [{ id: 'a', type: 'rect' }] }],
    }, { ...BASE_CONTEXT, algorithmSetVersion: 'groups-on-v1@1' });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('LAYOUT_RESOLVER_UNSUPPORTED');
  });
});
