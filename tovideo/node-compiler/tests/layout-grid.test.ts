import { describe, expect, it } from 'vitest';

import type { NodeIntent } from '../src/index.js';
import { BASE_CONTEXT, isTextOverflow, makeCompiler } from './helpers.js';

function gridIntent(children: unknown[] = [
  { id: 'title', type: 'text', text: '对比结果', textStyle: 'title', span: 'full' },
  { id: 'a', type: 'rect', size: 'medium', span: 'single' },
  { id: 'b', type: 'rect', size: 'medium', span: 'single' },
]): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'grid',
    layout: { mode: 'grid', gap: 'normal' },
    children,
  } as unknown as NodeIntent;
}

describe('layout: grid', () => {
  it('allocates full/single spans in both aspect ratios', async () => {
    for (const viewport of [{ width: 1920, height: 1080 }, { width: 1080, height: 1920 }]) {
      const result = await makeCompiler().compile(gridIntent(), { ...BASE_CONTEXT, viewport });
      expect(result.ok).toBe(true);
      if (!result.ok) continue;
      const frames = Object.fromEntries(
        result.artifact.scene.elements.map((element) => [element.id, element.frame]),
      );
      expect(frames.title?.width).toBeGreaterThan(frames.a?.width ?? 0);
      expect(frames.a?.width).toBe(frames.b?.width);
      expect(frames.a?.y).toBe(frames.b?.y);
      expect(frames.a?.x).toBeLessThan(frames.b?.x ?? 0);
      expect(result.artifact.diagnostics.some((item) => isTextOverflow(item.code))).toBe(false);
      for (const frame of Object.values(frames)) {
        expect(frame.x).toBeGreaterThanOrEqual(0);
        expect(frame.y).toBeGreaterThanOrEqual(0);
        expect(frame.x + frame.width).toBeLessThanOrEqual(viewport.width + 1e-6);
        expect(frame.y + frame.height).toBeLessThanOrEqual(viewport.height + 1e-6);
      }
    }
  });

  it('orders single < double < full widths', async () => {
    const result = await makeCompiler().compile(gridIntent([
      { id: 'one', type: 'rect', size: 'small', span: 'single' },
      { id: 'two', type: 'rect', size: 'small', span: 'double' },
      { id: 'three', type: 'rect', size: 'small', span: 'full' },
    ]), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const byId = Object.fromEntries(result.artifact.scene.elements.map((element) => [element.id, element.frame.width]));
    expect(byId.one).toBeLessThan(byId.two ?? 0);
    expect(byId.two).toBeLessThan(byId.three ?? 0);
  });

  it('rejects unknown spans at the semantic gate', async () => {
    const result = await makeCompiler().compile(gridIntent([
      { id: 'a', type: 'rect', size: 'small', span: 'triple' },
    ]), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.errors.map((item) => item.code)).toContain('INTENT_ENUM');
  });

  it('is deterministic across repeated compiles', async () => {
    const first = await makeCompiler().compile(gridIntent(), BASE_CONTEXT);
    const second = await makeCompiler().compile(gridIntent(), BASE_CONTEXT);
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(first.artifact).toEqual(second.artifact);
  });
});
