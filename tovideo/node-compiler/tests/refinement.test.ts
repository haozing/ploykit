import { describe, expect, it } from 'vitest';

import { artifactHash } from '../src/artifacts.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, isTextOverflow } from './helpers.js';

/**
 * P0 regression: measurement used to run before layout, so a placed text was
 * wrapped against an anticipated container width (the root content box) and
 * could be drawn wider than the frame layout finally gave it.
 */

const COMPARISON_INTENT = {
  specVersion: '5',
  nodeId: 'refinement-comparison',
  layout: { mode: 'flow', direction: 'row', align: 'start', gap: 40, padding: 32 },
  children: [
    { id: 'before', type: 'rect', fill: 'surface', size: { width: 'fill' }, role: 'data' },
    {
      id: 'before-label',
      type: 'text',
      text: 'Before：手工拼时间线，导出后再修',
      textStyle: 'label',
      role: 'label',
      place: { within: 'before', at: 'top-left', inset: 20 },
    },
    { id: 'after', type: 'rect', fill: 'accent', size: { width: 'fill' }, role: 'data' },
    {
      id: 'after-label',
      type: 'text',
      text: 'After：Intent 一次编译，Artifact 可重放',
      textStyle: 'label',
      role: 'label',
      place: { within: 'after', at: 'top-left', inset: 20 },
    },
  ],
} as const;

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function textOf(artifact: NodeArtifact, id: string) {
  const element = artifact.scene.elements.find((item) => item.id === id);
  if (element?.content?.type !== 'text') throw new Error(`missing text element ${id}`);
  return { element, content: element.content };
}

function compiler() {
  const measurements = createFakeMeasurementProvider();
  return {
    measurements,
    nodeCompiler: createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements },
    }),
  };
}

describe('layout-driven measurement refinement', () => {
  it('placed text 用最终槽宽重测并换行，不再溢出卡片', async () => {
    const { nodeCompiler, measurements } = compiler();
    const result = await nodeCompiler.compile(COMPARISON_INTENT, BASE_CONTEXT);
    const artifact = ok(result);

    expect(measurements.calls).toBe(2);
    expect(result.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);

    const refined = result.diagnostics.find((item) => item.code === 'TEXT_MEASUREMENT_REFINED');
    expect(refined?.severity).toBe('info');
    expect(refined?.detail).toContain('after-label');
    // before-label already fit its slot; it is not re-measured.
    expect(refined?.detail).not.toContain('before-label');

    const { element: after, content } = textOf(artifact, 'after-label');
    expect(content.lines.length).toBeGreaterThan(1);
    for (const line of content.lines) {
      expect(line.width).toBeLessThanOrEqual(after.frame.width + 1e-6);
    }
    // The re-measured block still sits inside the card it was placed in.
    const card = artifact.scene.elements.find((item) => item.id === 'after')!;
    expect(after.frame.x + after.frame.width).toBeLessThanOrEqual(card.frame.x + card.frame.width);
    expect(after.frame.y + after.frame.height).toBeLessThanOrEqual(card.frame.y + card.frame.height);
  });

  it('已放得下的 placed text 不触发重测', async () => {
    const { nodeCompiler, measurements } = compiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'refinement-short',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 40, padding: 32 },
      children: [
        { id: 'card', type: 'rect', fill: 'surface', size: { width: 'fill' }, role: 'data' },
        {
          id: 'label',
          type: 'text',
          text: 'ok',
          textStyle: 'label',
          role: 'label',
          place: { within: 'card', at: 'top-left', inset: 20 },
        },
      ],
    }, BASE_CONTEXT);
    ok(result);
    expect(measurements.calls).toBe(1);
    expect(result.diagnostics.some((item) => item.code === 'TEXT_MEASUREMENT_REFINED')).toBe(false);
  });

  it('flow 里的 fill 文本按分配到的槽宽重测', async () => {
    const { nodeCompiler, measurements } = compiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'refinement-flow-fill',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 24, padding: 32 },
      children: [
        { id: 'fixed', type: 'rect', fill: 'surface', size: { width: 600, height: 120 }, role: 'data' },
        {
          id: 'copy',
          type: 'text',
          text: 'After：Intent 一次编译，Artifact 可重放',
          textStyle: 'label',
          role: 'label',
          size: { width: 'fill' },
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);

    expect(measurements.calls).toBe(2);
    expect(result.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);

    const { element, content } = textOf(artifact, 'copy');
    expect(element.frame.width).toBe(272);
    expect(content.lines.length).toBeGreaterThan(1);
    for (const line of content.lines) {
      expect(line.width).toBeLessThanOrEqual(element.frame.width + 1e-6);
    }
  });

  it('换行也放不下的单字符宽度溢出记为 TEXT_OVERFLOW_RECORDED（warning，不再是光秃秃的 TEXT_OVERFLOW）', async () => {
    const { nodeCompiler } = compiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'refinement-unavoidable',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 24, padding: 32 },
      children: [
        { id: 'narrow', type: 'rect', fill: 'surface', size: { width: 30, height: 120 }, role: 'data' },
        {
          id: 'big',
          type: 'text',
          text: 'W',
          textStyle: 'display',
          role: 'label',
          place: { within: 'narrow', at: 'top-left', inset: 10 },
        },
      ],
    }, BASE_CONTEXT);
    ok(result);
    const overflow = result.diagnostics.filter((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
    const recorded = overflow.find((item) => item.ref === 'big');
    expect(recorded?.severity).toBe('warning');
    // A single glyph cannot fold: the axis did not change the rendered lines.
    expect(recorded?.detail).toContain('axis=width');
    expect(recorded?.detail).toContain('lineCountChanged=false');
    expect(result.diagnostics.some((item) => item.code === 'TEXT_TRUNCATED')).toBe(false);
  });

  it('flow 中单个 token 宽于槽宽时记为 TEXT_OVERFLOW_RECORDED（不静默裁剪）', async () => {
    const { nodeCompiler } = compiler();
    const result = await nodeCompiler.compile({
      specVersion: '5',
      nodeId: 'refinement-flow-narrow',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 24, padding: 32 },
      children: [
        { id: 'wide', type: 'text', text: 'W', textStyle: 'display', role: 'label', size: { width: 30 } },
      ],
    }, BASE_CONTEXT);
    ok(result);
    const overflow = result.diagnostics.filter((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
    expect(overflow.length).toBeGreaterThan(0);
  });

  it('重测是有界的，且同一输入产出的 Artifact 逐字节一致', async () => {
    const { nodeCompiler } = compiler();
    const first = ok(await nodeCompiler.compile(COMPARISON_INTENT, BASE_CONTEXT));
    const second = ok(await nodeCompiler.compile(COMPARISON_INTENT, BASE_CONTEXT));
    expect(artifactHash(second)).toBe(artifactHash(first));
  });
});
