import { describe, expect, it } from 'vitest';

import type { NodeIntent } from '../src/index.js';
import { validateArtifact } from '../src/artifacts.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

describe('explainer relations: callout', () => {
  it('returns a leader path and a text part', async () => {
    const intent = {
      specVersion: '5',
      nodeId: 'callout',
      layout: { mode: 'overlay' },
      children: [{ id: 'target', type: 'rect', size: 'medium', place: { at: 'center' } }],
      relations: [{
        id: 'note',
        type: 'callout',
        target: { ref: 'target' },
        text: '点击这里开始',
        preferred: 'right',
      }],
      timeline: { end: 60 },
    } as unknown as NodeIntent;
    const result = await makeCompiler().compile(intent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const relation = result.artifact.scene.relations.find((candidate) => candidate.id === 'note');
    expect(relation?.parts).toEqual(expect.arrayContaining([
      expect.objectContaining({ type: 'path', role: 'leader' }),
      expect.objectContaining({ type: 'text', text: '点击这里开始' }),
    ]));
    expect(relation?.label?.text).toBe('点击这里开始');
    expect(result.artifact.requirements).toContain('svg-path');
  });

  it('rejects a callout without target or text', async () => {
    const noTarget = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'bad',
      relations: [{ id: 'note', type: 'callout', text: 'x' }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(noTarget.ok).toBe(false);

    const noText = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'bad',
      children: [{ id: 'target', type: 'rect' }],
      relations: [{ id: 'note', type: 'callout', target: { ref: 'target' } }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(noText.ok).toBe(false);
    if (!noText.ok) expect(noText.errors.map((item) => item.code)).toContain('CALLOUT_TEXT_MISSING');
  });
});

describe('explainer relations: highlight and compare', () => {
  it('publishes a highlight region around the target', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'highlight',
      layout: { mode: 'overlay' },
      children: [{ id: 'target', type: 'rect', size: 'medium', place: { at: 'center' } }],
      relations: [{ id: 'mark', type: 'highlight-region', target: { ref: 'target' }, shape: 'ellipse' }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const relation = result.artifact.scene.relations[0];
    expect(relation?.parts?.[0]).toMatchObject({ type: 'region', role: 'highlight', shape: 'ellipse' });
    expect(result.artifact.requirements).toContain('ellipse');
  });

  it('publishes a compare bracket spanning two targets with a label', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'compare',
      layout: { mode: 'grid' },
      children: [
        { id: 'a', type: 'rect', size: 'medium', span: 'single' },
        { id: 'b', type: 'rect', size: 'medium', span: 'single' },
      ],
      relations: [{
        id: 'range',
        type: 'compare-bracket',
        from: { ref: 'a' },
        to: { ref: 'b' },
        text: '提升 34%',
      }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const relation = result.artifact.scene.relations[0];
    expect(relation?.parts).toEqual(expect.arrayContaining([
      expect.objectContaining({ type: 'region', role: 'bracket' }),
      expect.objectContaining({ type: 'text', text: '提升 34%' }),
    ]));
  });

  it('rejects a compare bracket with a missing endpoint', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'compare',
      children: [{ id: 'a', type: 'rect' }],
      relations: [{ id: 'range', type: 'compare-bracket', from: { ref: 'a' }, to: { ref: 'ghost' } }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('UNKNOWN_REFERENCE');
    }
  });
});

describe('explainer relations: viewport clamping', () => {
  it('clamps a highlight region that would expand past an edge', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'highlight-edge',
      layout: { mode: 'free' },
      children: [{ id: 'target', type: 'rect', frame: { x: 0, y: 0, width: 160, height: 80 } }],
      relations: [{ id: 'mark', type: 'highlight-region', target: { ref: 'target' } }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const relation = result.artifact.scene.relations[0];
    const region = relation?.parts?.[0];
    expect(region).toMatchObject({ type: 'region', role: 'highlight' });
    if (region?.type === 'region') {
      expect(region.frame.x).toBeGreaterThanOrEqual(0);
      expect(region.frame.y).toBeGreaterThanOrEqual(0);
      expect(region.frame.x + region.frame.width).toBeLessThanOrEqual(960);
      expect(region.frame.y + region.frame.height).toBeLessThanOrEqual(540);
    }
    expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
  });

  it('clamps a compare bracket and caps its text box to the viewport', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'compare-edge',
      layout: { mode: 'free' },
      children: [
        { id: 'a', type: 'rect', frame: { x: 0, y: 20, width: 80, height: 80 } },
        { id: 'b', type: 'rect', frame: { x: 50, y: 20, width: 80, height: 80 } },
      ],
      relations: [{
        id: 'range',
        type: 'compare-bracket',
        from: { ref: 'a' },
        to: { ref: 'b' },
        text: '提升 34% 的对比标注文字很长',
      }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
    const relation = result.artifact.scene.relations[0];
    const region = relation?.parts?.find((part) => part.type === 'region');
    const text = relation?.parts?.find((part) => part.type === 'text');
    if (region?.type !== 'region' || text?.type !== 'text') throw new Error('expected bracket parts');
    expect(region.frame.x).toBeGreaterThanOrEqual(0);
    expect(region.frame.y).toBeGreaterThanOrEqual(0);
    expect(text.frame.x).toBeGreaterThanOrEqual(0);
    expect(text.frame.x + text.frame.width).toBeLessThanOrEqual(960);
    expect(text.frame.y).toBeGreaterThanOrEqual(0);
    expect(text.frame.y + text.frame.height).toBeLessThanOrEqual(540);
    expect(text.frame.width).toBeLessThanOrEqual(region.frame.width);
  });

  it('clamps a callout whose target fills the viewport instead of emitting an illegal frame', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'callout-full',
      layout: { mode: 'free' },
      children: [{ id: 'target', type: 'rect', frame: { x: 0, y: 0, width: 960, height: 540 } }],
      relations: [{
        id: 'note',
        type: 'callout',
        target: { ref: 'target' },
        text: '点击这里开始',
        preferred: 'right',
      }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
    const relation = result.artifact.scene.relations[0];
    const text = relation?.parts?.find((part) => part.type === 'text');
    if (text?.type !== 'text') throw new Error('expected callout text part');
    expect(text.frame.x).toBeGreaterThanOrEqual(0);
    expect(text.frame.y).toBeGreaterThanOrEqual(0);
    expect(text.frame.x + text.frame.width).toBeLessThanOrEqual(960);
    expect(text.frame.y + text.frame.height).toBeLessThanOrEqual(540);
  });
});

describe('explainer relations: parts rendering', () => {
  it('draws a callout text part at its own frame without a duplicate label', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'callout-render',
      layout: { mode: 'overlay' },
      children: [{ id: 'target', type: 'rect', size: 'medium', place: { at: 'center' } }],
      relations: [{
        id: 'note',
        type: 'callout',
        target: { ref: 'target' },
        text: '点击这里开始',
        preferred: 'right',
      }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const relation = result.artifact.scene.relations[0];
    const text = relation?.parts?.find((part) => part.type === 'text');
    if (relation === undefined || text?.type !== 'text') throw new Error('expected callout text part');
    expect(relation.from.anchor).toBe('auto');
    const { renderArtifactToSvg } = await import('../renderer/svg.js');
    const svg = renderArtifactToSvg(result.artifact, 0);
    expect(svg.split('点击这里开始')).toHaveLength(2);
    expect(svg).toContain(`<text x="${text.frame.x}"`);
  });

  it('draws a region-only highlight without a degenerate path dot, even under draw motion', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'highlight-draw',
      layout: { mode: 'overlay' },
      children: [{ id: 'target', type: 'rect', size: 'medium', place: { at: 'center' } }],
      relations: [{ id: 'mark', type: 'highlight-region', target: { ref: 'target' }, shape: 'ellipse' }],
      motions: [{ id: 'mark-draw', preset: 'draw', target: 'mark' }],
      timeline: { end: 30 },
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
    const relation = result.artifact.scene.relations[0];
    expect(relation?.length).toBe(0);
    expect(relation?.from.anchor).toBe('auto');
    const { renderArtifactToSvg } = await import('../renderer/svg.js');
    const svg = renderArtifactToSvg(result.artifact, 15);
    expect(svg).toContain('<ellipse');
    expect(svg).not.toContain('<polyline');
    expect(svg).not.toContain('<polygon');
  });
});
