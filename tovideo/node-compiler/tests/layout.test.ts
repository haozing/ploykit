import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type CompileResult } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
}

function ok(result: CompileResult) {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function frames(result: CompileResult) {
  const artifact = ok(result);
  return Object.fromEntries(artifact.scene.elements.map((element) => [element.id, element.frame]));
}

describe('layout: flow', () => {
  it('默认列流：无 frame 的两个矩形纵向排开', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'flow-column',
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect', size: { width: 'fill' } },
      ],
    }, BASE_CONTEXT);
    expect(frames(result)).toEqual({
      a: { x: 24, y: 24, width: 912, height: 120 },
      b: { x: 24, y: 160, width: 912, height: 120 },
    });
  });

  it('行流 + start 交叉对齐：矩形按块高排开', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'flow-row',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 24 },
      children: [
        { id: 'a', type: 'rect' },
        { id: 'b', type: 'rect' },
      ],
    }, BASE_CONTEXT);
    expect(frames(result)).toEqual({
      a: { x: 24, y: 24, width: 120, height: 120 },
      b: { x: 168, y: 24, width: 120, height: 120 },
    });
  });

  it('fill 平分主轴剩余空间', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'flow-fill',
      layout: { mode: 'flow', direction: 'row', align: 'start', gap: 16 },
      children: [
        { id: 'a', type: 'rect', size: { width: 'fill' } },
        { id: 'b', type: 'rect', size: { width: 'fill' } },
      ],
    }, BASE_CONTEXT);
    const value = frames(result);
    expect(value.a).toEqual({ x: 24, y: 24, width: 448, height: 120 });
    expect(value.b).toEqual({ x: 488, y: 24, width: 448, height: 120 });
  });

  it('内容溢出是硬错误，不静默裁剪', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'flow-overflow',
      children: [{ id: 'a', type: 'rect', size: { height: 600 } }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('LAYOUT_OVERFLOW');
  });
});

describe('layout: overlay and free', () => {
  it('overlay：within 把标签放进卡片左上角', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'overlay',
      children: [
        { id: 'card', type: 'rect', size: { height: 200 } },
        { id: 'label', type: 'text', text: 'hello', textStyle: 'body', place: { within: 'card', at: 'top-left', inset: 16 } },
      ],
    }, BASE_CONTEXT);
    const value = frames(result);
    expect(value.card).toEqual({ x: 24, y: 24, width: 912, height: 200 });
    expect(value.label?.x).toBe(40);
    expect(value.label?.y).toBe(40);
  });

  it('free 模式必须给 frame，flow 模式禁止 frame', async () => {
    const missing = await compiler().compile({
      specVersion: '5',
      nodeId: 'free-missing',
      layout: { mode: 'free' },
      children: [{ id: 'a', type: 'rect' }],
    }, BASE_CONTEXT);
    expect(missing.ok).toBe(false);
    if (!missing.ok) expect(missing.errors.map((item) => item.code)).toContain('LAYOUT_FRAME_REQUIRED');

    const forbidden = await compiler().compile({
      specVersion: '5',
      nodeId: 'flow-frame',
      children: [{ id: 'a', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
    }, BASE_CONTEXT);
    expect(forbidden.ok).toBe(false);
    if (!forbidden.ok) expect(forbidden.errors.map((item) => item.code)).toContain('LAYOUT_FRAME_NOT_ALLOWED');
  });

  it('未知布局词与不适用的字段被拒绝', async () => {
    const unknownMode = await compiler().compile({
      specVersion: '5',
      nodeId: 'bad-mode',
      layout: { mode: 'masonry' },
    }, BASE_CONTEXT);
    expect(unknownMode.ok).toBe(false);
    if (!unknownMode.ok) expect(unknownMode.errors.map((item) => item.code)).toContain('INTENT_ENUM');

    const notApplicable = await compiler().compile({
      specVersion: '5',
      nodeId: 'overlay-direction',
      layout: { mode: 'overlay', direction: 'row' },
    }, BASE_CONTEXT);
    expect(notApplicable.ok).toBe(false);
    if (!notApplicable.ok) expect(notApplicable.errors.map((item) => item.code)).toContain('LAYOUT_FIELD_NOT_APPLICABLE');
  });

  it('path 是自定位几何，不参与流布局', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'path-node',
      children: [
        { id: 'a', type: 'rect' },
        { id: 'line', type: 'path', points: [{ x: 10, y: 300 }, { x: 90, y: 300 }] },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    const line = artifact.scene.elements.find((element) => element.id === 'line');
    expect(line?.frame).toEqual({ x: 10, y: 300, width: 80, height: 1 });
  });
});
