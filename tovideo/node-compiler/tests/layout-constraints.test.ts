import { describe, expect, it } from 'vitest';

import type { NodeIntent } from '../src/index.js';
import { DEFAULT_LAYOUT_POLICY } from '../src/solver/layout/policy.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

function overlayIntent(place: Record<string, unknown>): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'constraints',
    layout: { mode: 'overlay' },
    children: [
      {
        id: 'target',
        type: 'rect',
        size: { width: 'small', height: 'small' },
        place: { at: 'center' },
      },
      {
        id: 'callout',
        type: 'text',
        text: '说明文字',
        textStyle: 'label',
        size: 'small',
        place,
      },
    ],
  } as unknown as NodeIntent;
}

describe('layout: constraint overlay', () => {
  it('publishes the default layout policy', () => {
    expect(DEFAULT_LAYOUT_POLICY.maxCandidates).toBe(12);
    expect(DEFAULT_LAYOUT_POLICY.measurementRefinements).toBe(2);
    expect(DEFAULT_LAYOUT_POLICY.sizeScale.small?.rank).toBe(1);
    expect(DEFAULT_LAYOUT_POLICY.sizeScale.large?.rank).toBe(3);
  });

  it('places a near callout on the preferred side without overlapping the target', async () => {
    const result = await makeCompiler().compile(overlayIntent({ near: 'target', side: 'below', inset: 12 }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const frames = Object.fromEntries(result.artifact.scene.elements.map((element) => [element.id, element.frame]));
    const target = frames.target;
    const callout = frames.callout;
    if (target === undefined || callout === undefined) throw new Error('missing frames');
    expect(callout.y).toBeGreaterThanOrEqual(target.y + target.height);
    expect(callout.x + callout.width).toBeLessThanOrEqual(BASE_CONTEXT.viewport.width + 1e-6);
    expect(result.artifact.diagnostics.some((item) => item.code === 'PLACEMENT_REF_UNKNOWN')).toBe(false);
  });

  it('rejects an unknown near target and a bad side value', async () => {
    const unknown = await makeCompiler().compile(overlayIntent({ near: 'ghost' }), BASE_CONTEXT);
    expect(unknown.ok).toBe(false);
    if (!unknown.ok) expect(unknown.errors.map((item) => item.code)).toContain('PLACEMENT_REF_UNKNOWN');

    const badSide = await makeCompiler().compile(overlayIntent({ near: 'target', side: 'diagonal' }), BASE_CONTEXT);
    expect(badSide.ok).toBe(false);
    if (!badSide.ok) expect(badSide.errors.map((item) => item.code)).toContain('INTENT_ENUM');
  });

  it('degrades with a stable warning when every candidate overlaps or leaves the viewport', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'edge',
      layout: { mode: 'overlay' },
      children: [
        {
          id: 'target',
          type: 'rect',
          size: 'fill',
          place: { at: 'center' },
        },
        {
          id: 'callout',
          type: 'text',
          text: '边缘标注',
          textStyle: 'label',
          size: 'medium',
          place: { near: 'target', side: 'below' },
        },
      ],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.diagnostics.map((item) => item.code)).toContain('PLACEMENT_DEGRADED');
  });

  it('honors place.near on an overlay root that also contains a group (v2 path)', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'v2-overlay-near',
      layout: { mode: 'overlay' },
      children: [
        { id: 'target', type: 'rect', size: { width: 120, height: 80 }, place: { at: 'center' } },
        {
          id: 'callout',
          type: 'text',
          text: '说明文字',
          textStyle: 'label',
          size: { width: 80, height: 28 },
          place: { near: 'target', side: 'below', inset: 12 },
        },
        {
          id: 'g',
          type: 'group',
          size: { width: 80, height: 40 },
          place: { at: 'top-left' },
          layout: { direction: 'row', padding: 0 },
          children: [{ id: 'dot', type: 'rect', size: { width: 20, height: 20 } }],
        },
      ],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const frames = Object.fromEntries(result.artifact.scene.elements.map((element) => [element.id, element.frame]));
    const target = frames.target;
    const callout = frames.callout;
    if (target === undefined || callout === undefined) throw new Error('missing frames');
    expect(callout.y).toBeGreaterThanOrEqual(target.y + target.height + 12 - 1e-6);
    expect(callout.x).toBeGreaterThanOrEqual(target.x);
    expect(callout.x + callout.width).toBeLessThanOrEqual(target.x + target.width + 1e-6);
    expect(result.artifact.diagnostics.map((item) => item.code)).not.toContain('PLACEMENT_REF_UNKNOWN');
  });

  it('honors place.near between siblings of a group flow container', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'v2-group-near',
      layout: { mode: 'flow', direction: 'column', padding: 24 },
      children: [{
        id: 'g',
        type: 'group',
        size: { width: 400, height: 300 },
        layout: { direction: 'column', gap: 12, padding: 16, align: 'start' },
        children: [
          { id: 'card', type: 'rect', size: { width: 100, height: 80 } },
          {
            id: 'note',
            type: 'text',
            text: '旁注',
            textStyle: 'label',
            size: { width: 80, height: 28 },
            place: { near: 'card', side: 'right', inset: 12 },
          },
        ],
      }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const frames = Object.fromEntries(result.artifact.scene.elements.map((element) => [element.id, element.frame]));
    const card = frames.card;
    const note = frames.note;
    if (card === undefined || note === undefined) throw new Error('missing frames');
    expect(note.x).toBeGreaterThanOrEqual(card.x + card.width + 12 - 1e-6);
    expect(note.y).toBeGreaterThanOrEqual(card.y);
    expect(note.y + note.height).toBeLessThanOrEqual(card.y + card.height + 1e-6);
  });

  it('rejects a grid layout containing group containers instead of silently degrading to flow', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'grid-group',
      layout: { mode: 'grid', gap: 'normal' },
      children: [
        {
          id: 'g',
          type: 'group',
          span: 'full',
          layout: { direction: 'row', padding: 0 },
          children: [{ id: 'a', type: 'rect', size: 'small' }],
        },
        { id: 'b', type: 'rect', size: 'small', span: 'full' },
      ],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('LAYOUT_FIELD_NOT_APPLICABLE');
    expect(result.errors[0]?.path).toBe('$.layout.mode');
  });
});
