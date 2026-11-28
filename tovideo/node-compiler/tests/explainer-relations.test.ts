import { describe, expect, it } from 'vitest';

import type { NodeIntent } from '../src/index.js';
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
