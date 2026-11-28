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
import type { LayoutPlan } from '../src/contract/node.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { createFlowOverlayLayoutResolver, createFlowOverlayLayoutResolverV2 } from '../src/solver/layout/flow-overlay.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, isTextOverflow, layoutRegistrationMetadata, registrationMetadata } from './helpers.js';

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function textOf(artifact: NodeArtifact, id: string) {
  const element = artifact.scene.elements.find((item) => item.id === id);
  if (element?.content?.type !== 'text') throw new Error(`missing text element ${id}`);
  return { element, content: element.content };
}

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

const NARROW_GROUP_INTENT = {
  specVersion: '5',
  nodeId: 'group-refinement',
  layout: { mode: 'flow', direction: 'row', gap: 24, padding: 32, align: 'start', justify: 'start' },
  children: [
    { id: 'fixed', type: 'rect', fill: 'surface', size: { width: 600, height: 200 } },
    {
      id: 'g',
      type: 'group',
      size: { width: 'fill', height: 'auto' },
      layout: { direction: 'column', gap: 0, padding: 0, align: 'start' },
      children: [
        {
          id: 'copy',
          type: 'text',
          text: '这是一段放在窄组里的长文本，需要换行之后再检查是否溢出。',
          textStyle: 'label',
          role: 'data',
        },
      ],
    },
  ],
} as const;

describe('group layout-driven refinement', () => {
  it('narrow text inside a group is re-measured at the group slot', async () => {
    const { compiler: nodeCompiler, measurements, layout } = spyCompiler();
    const result = await nodeCompiler.compile(NARROW_GROUP_INTENT, BASE_CONTEXT);
    const artifact = ok(result);

    expect(measurements.calls).toBe(2);
    const refined = result.diagnostics.find((item) => item.code === 'TEXT_MEASUREMENT_REFINED');
    expect(refined?.severity).toBe('info');
    expect(refined?.detail).toContain('copy');
    expect(result.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);

    // The group slot is 896 - 600 - 24 = 272 and the group uses no padding.
    expect(layout()?.frames.g?.width).toBeCloseTo(272, 6);
    const { element, content } = textOf(artifact, 'copy');
    expect(element.frame.width).toBeLessThanOrEqual(272 + 1e-6);
    expect(content.lines.length).toBeGreaterThan(1);
    for (const line of content.lines) {
      expect(line.width).toBeLessThanOrEqual(element.frame.width + 1e-6);
    }
    expect(layout()?.textSlots?.copy).toBe('measured');
  });

  it('fill text inside a group wraps to its slot', async () => {
    const { compiler: nodeCompiler } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'group-fill-text',
      layout: { mode: 'flow', direction: 'column', padding: 24, align: 'start' },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 400, height: 'auto' },
          layout: { direction: 'column', gap: 0, padding: 0, align: 'start' },
          children: [
            {
              id: 'copy',
              type: 'text',
              text: '这段文字需要在组内填满槽宽并自动换行显示不能溢出边界',
              textStyle: 'label',
              size: { width: 'fill' },
            },
          ],
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expect(result.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);
    const { element, content } = textOf(artifact, 'copy');
    expect(element.frame.width).toBeCloseTo(400, 6);
    expect(content.lines.length).toBeGreaterThan(1);
    for (const line of content.lines) {
      expect(line.width).toBeLessThanOrEqual(element.frame.width + 1e-6);
    }
  });

  it('three levels of nested groups do not overflow and stay deterministic', async () => {
    const intent = {
      specVersion: '5',
      nodeId: 'group-nesting-refinement',
      layout: { mode: 'flow', direction: 'column', gap: 12, padding: 24, align: 'stretch' },
      children: [
        {
          id: 'g1',
          type: 'group',
          size: { width: 'fill', height: 'auto' },
          layout: { direction: 'column', gap: 8, padding: 8, align: 'start' },
          children: [
            {
              id: 'g2',
              type: 'group',
              size: { width: 500, height: 'auto' },
              layout: { direction: 'column', gap: 8, padding: 8, align: 'start' },
              children: [
                {
                  id: 'g3',
                  type: 'group',
                  size: { width: 300, height: 'auto' },
                  layout: { direction: 'column', gap: 0, padding: 0, align: 'start' },
                  children: [
                    {
                      id: 'copy',
                      type: 'text',
                      text: '三层嵌套组里的文字必须在每一层的宽度限制内换行，不能溢出。',
                      textStyle: 'label',
                    },
                  ],
                },
              ],
            },
          ],
        },
      ],
    } as const;

    const first = await compilerOnce(intent);
    const second = await compilerOnce(intent);
    expect(artifactHash(ok(second))).toBe(artifactHash(ok(first)));
    expect(ok(first).diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);

    const { element, content } = textOf(ok(first), 'copy');
    expect(element.frame.width).toBeLessThanOrEqual(300 + 1e-6);
    for (const line of content.lines) {
      expect(line.width).toBeLessThanOrEqual(element.frame.width + 1e-6);
    }
  });

  it('publishes textSlots for explicit, measured and container widths', async () => {
    const { compiler: nodeCompiler, layout } = spyCompiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'text-slots',
      layout: { mode: 'flow', direction: 'column', gap: 8, padding: 24, align: 'start' },
      children: [
        { id: 'explicit', type: 'text', text: '固定', textStyle: 'label', size: { width: 200 } },
        { id: 'measured', type: 'text', text: '测量', textStyle: 'label' },
        { id: 'container', type: 'text', text: '填满', textStyle: 'label', size: { width: 'fill' } },
      ],
    }, BASE_CONTEXT);
    ok(result);
    expect(layout()?.textSlots).toEqual({
      explicit: 'explicit',
      measured: 'measured',
      container: 'container',
    });
  });
});

function compilerOnce(intent: unknown) {
  return createNodeCompiler({
    services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
  }).compile(intent, BASE_CONTEXT);
}
