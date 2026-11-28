import { describe, expect, it } from 'vitest';

import { artifactHash } from '../src/artifacts.js';
import type { Diagnostic } from '../src/contract/diagnostics.js';
import type { PlacementIntent } from '../src/contract/intent.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import type { LayoutItem, ScaleContext } from '../src/solver/layout/group.js';
import { resolveBetweenFrame } from '../src/solver/layout/between.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

function compiler() {
  return createNodeCompiler({
    services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
  });
}

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function frameOf(result: CompileResult, id: string) {
  const artifact = ok(result);
  const element = artifact.scene.elements.find((item) => item.id === id);
  if (element === undefined) throw new Error(`missing element ${id}`);
  return element.frame;
}

function errorCodes(result: CompileResult): string[] {
  return result.ok ? [] : result.errors.map((item) => item.code);
}

const VS = { id: 'vs', type: 'text', text: 'VS', textStyle: 'label' } as const;

const ROW_INTENT = {
  specVersion: '5',
  nodeId: 'between-row',
  layout: { mode: 'flow', direction: 'row', gap: 40, padding: 32, align: 'start', justify: 'start' },
  children: [
    { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
    { id: 'b', type: 'rect', size: { width: 300, height: 100 } },
    { ...VS, place: { between: ['a', 'b'] } },
  ],
} as const;

describe('place.between', () => {
  it('row: VS sits inside the 40px gap and is vertically centered', async () => {
    const result = await compiler().compile(ROW_INTENT, BASE_CONTEXT);
    const a = frameOf(result, 'a');
    const b = frameOf(result, 'b');
    const vs = frameOf(result, 'vs');

    expect(a).toEqual({ x: 32, y: 32, width: 300, height: 100 });
    expect(b).toEqual({ x: 372, y: 32, width: 300, height: 100 });
    expect(vs.x).toBeCloseTo(340, 6);
    expect(vs.width).toBeCloseTo(24, 6);
    expect(vs.height).toBeCloseTo(28, 6);
    expect(vs.x).toBeGreaterThanOrEqual(332);
    expect(vs.x + vs.width).toBeLessThanOrEqual(372);
    expect(vs.y + vs.height / 2).toBeCloseTo(32 + 476 / 2, 6);
  });

  it('column variant centers VS on the vertical gap', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-column',
      layout: { mode: 'flow', direction: 'column', gap: 40, padding: 32, align: 'start', justify: 'start' },
      children: [
        { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 300, height: 100 } },
        { ...VS, place: { between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    const a = frameOf(result, 'a');
    const b = frameOf(result, 'b');
    const vs = frameOf(result, 'vs');
    expect(a).toEqual({ x: 32, y: 32, width: 300, height: 100 });
    expect(b).toEqual({ x: 32, y: 172, width: 300, height: 100 });
    expect(vs.y).toBeCloseTo(138, 6);
    expect(vs.y).toBeGreaterThanOrEqual(132);
    expect(vs.y + vs.height).toBeLessThanOrEqual(172);
    expect(vs.x + vs.width / 2).toBeCloseTo(32 + 896 / 2, 6);
  });

  it('at start/end maps to the gap edges on the main axis', () => {
    // Semantic validation currently rejects at:"start"/"end" (it validates
    // `at` against PLACEMENT_ANCHORS before the between-specific check), so the
    // solver contract is exercised directly here.
    const scale: ScaleContext = {
      ratios: { small: 0.25, medium: 0.375, large: 0.5 },
      shortSide: 476,
    };
    const endpointFrames = [
      { x: 32, y: 32, width: 300, height: 100 },
      { x: 372, y: 32, width: 300, height: 100 },
    ] as const;
    const resolve = (at: 'start' | 'end') => {
      const item: LayoutItem = {
        id: 'vs',
        kind: 'text',
        role: 'label',
        size: 'auto',
        place: { between: ['a', 'b'], at } as unknown as PlacementIntent,
        text: {
          text: 'VS',
          width: 24,
          height: 28,
          lines: [{ text: 'VS', width: 24 }],
          fontSize: 20,
          fontFamily: 'fake',
          lineHeight: 1.4,
        },
      };
      const diagnostics: Diagnostic[] = [];
      return resolveBetweenFrame({
        item,
        endpointFrames,
        containerBox: { x: 32, y: 32, width: 896, height: 476 },
        direction: 'row',
        blockHeight: 120,
        scale,
        diagnostics,
      });
    };
    expect(resolve('start')).toEqual({ x: 332, y: 256, width: 24, height: 28 });
    expect(resolve('end')).toEqual({ x: 348, y: 256, width: 24, height: 28 });
  });

  it('fill panel fills the whole gap box', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-fill',
      layout: { mode: 'flow', direction: 'row', gap: 40, padding: 32, align: 'start', justify: 'start' },
      children: [
        { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'panel', type: 'rect', size: { width: 'fill', height: 'fill' }, place: { between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    expect(frameOf(result, 'panel')).toEqual({ x: 332, y: 32, width: 40, height: 476 });
  });

  it('space-between widens the gap because the gap comes from allocated frames', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-space',
      layout: { mode: 'flow', direction: 'row', gap: 40, padding: 32, align: 'start', justify: 'space-between' },
      children: [
        { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 300, height: 100 } },
        { ...VS, place: { between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    const a = frameOf(result, 'a');
    const b = frameOf(result, 'b');
    const vs = frameOf(result, 'vs');
    expect(a.x).toBeCloseTo(32, 6);
    expect(b.x + b.width).toBeCloseTo(928, 6);
    const gapStart = a.x + a.width;
    const gapEnd = b.x;
    expect(vs.x).toBeCloseTo(gapStart + (gapEnd - gapStart - vs.width) / 2, 6);
  });

  it('works identically inside a nested group', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-group',
      layout: { mode: 'flow', direction: 'column', padding: 24, align: 'start' },
      children: [
        {
          id: 'g',
          type: 'group',
          size: { width: 500, height: 100 },
          layout: { direction: 'row', gap: 40, padding: 10, align: 'start', justify: 'start' },
          children: [
            { id: 'a', type: 'rect', size: { width: 100, height: 80 } },
            { id: 'b', type: 'rect', size: { width: 100, height: 80 } },
            { ...VS, place: { between: ['a', 'b'] } },
          ],
        },
      ],
    }, BASE_CONTEXT);
    const a = frameOf(result, 'a');
    const b = frameOf(result, 'b');
    const vs = frameOf(result, 'vs');
    expect(a).toEqual({ x: 34, y: 34, width: 100, height: 80 });
    expect(b).toEqual({ x: 174, y: 34, width: 100, height: 80 });
    expect(vs.x).toBeCloseTo(142, 6);
    expect(vs.y).toBeCloseTo(60, 6);
    expect(vs.x).toBeGreaterThanOrEqual(134);
    expect(vs.x + vs.width).toBeLessThanOrEqual(174);
  });
});

describe('place.between rejections', () => {
  it('non-adjacent endpoints are rejected during semantic validation', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-not-adjacent',
      layout: { mode: 'flow', direction: 'row', gap: 10 },
      children: [
        { id: 'a', type: 'rect', size: { width: 100, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 100, height: 100 } },
        { id: 'c', type: 'rect', size: { width: 100, height: 100 } },
        { ...VS, place: { between: ['a', 'c'] } },
      ],
    }, BASE_CONTEXT);
    expect(errorCodes(result)).toContain('PLACE_BETWEEN_NOT_ADJACENT');
  });

  it('cross-container endpoints are rejected', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-cross',
      layout: { mode: 'flow', direction: 'column' },
      children: [
        { id: 'a', type: 'rect', size: { width: 100, height: 100 } },
        {
          id: 'g',
          type: 'group',
          children: [
            { id: 'b', type: 'rect', size: { width: 100, height: 100 } },
            { ...VS, place: { between: ['a', 'b'] } },
          ],
        },
      ],
    }, BASE_CONTEXT);
    expect(errorCodes(result)).toContain('PLACE_BETWEEN_CROSS_CONTAINER');
  });

  it('a placed endpoint is rejected as non-flow', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-non-flow',
      layout: { mode: 'flow', direction: 'row', gap: 10 },
      children: [
        { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'label', type: 'text', text: 'x', textStyle: 'label', place: { within: 'a', at: 'center' } },
        { ...VS, place: { between: ['a', 'label'] } },
      ],
    }, BASE_CONTEXT);
    expect(errorCodes(result)).toContain('PLACE_BETWEEN_ENDPOINT_NOT_FLOW');
  });

  it('within + between is ambiguous', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-ambiguous',
      layout: { mode: 'flow', direction: 'row', gap: 10 },
      children: [
        { id: 'a', type: 'rect', size: { width: 100, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 100, height: 100 } },
        { ...VS, place: { within: 'a', between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    expect(errorCodes(result)).toContain('PLACE_TARGET_AMBIGUOUS');
  });

  it('between outside flow is rejected', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-overlay',
      layout: { mode: 'overlay' },
      children: [
        { id: 'a', type: 'rect', size: { width: 100, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 100, height: 100 } },
        { ...VS, place: { between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    expect(errorCodes(result)).toContain('PLACE_BETWEEN_REQUIRES_FLOW');
  });

  it('a zero gap is a PLACE_BETWEEN_NO_GAP error', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-no-gap',
      layout: { mode: 'flow', direction: 'row', gap: 0, padding: 32, align: 'start', justify: 'start' },
      children: [
        { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 300, height: 100 } },
        { ...VS, place: { between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(errorCodes(result)).toContain('PLACE_BETWEEN_NO_GAP');
  });

  it('an oversized VS is a PLACE_BETWEEN_OVERFLOW error', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'between-overflow',
      layout: { mode: 'flow', direction: 'row', gap: 40, padding: 32, align: 'start', justify: 'start' },
      children: [
        { id: 'a', type: 'rect', size: { width: 300, height: 100 } },
        { id: 'b', type: 'rect', size: { width: 300, height: 100 } },
        { ...VS, size: { width: 100 }, place: { between: ['a', 'b'] } },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(errorCodes(result)).toContain('PLACE_BETWEEN_OVERFLOW');
  });
});

describe('place.between determinism', () => {
  it('two compiles produce the same artifact hash', async () => {
    const first = ok(await compiler().compile(ROW_INTENT, BASE_CONTEXT));
    const second = ok(await compiler().compile(ROW_INTENT, BASE_CONTEXT));
    expect(artifactHash(second)).toBe(artifactHash(first));
  });
});
