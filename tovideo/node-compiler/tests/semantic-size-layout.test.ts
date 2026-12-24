import { describe, expect, it } from 'vitest';

import { artifactHash } from '../src/artifacts.js';
import {
  createDefaultStyleExpander,
  createFlowOverlayLayoutResolver,
  type LayoutResolver,
  type StyleExpander,
} from '../src/algorithms.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import type { AlgorithmRegistrySet } from '../src/registry/algorithm-set.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, isTextOverflow, layoutRegistrationMetadata, registrationMetadata } from './helpers.js';

/**
 * Acceptance matrix for the semantic-size / layout-resolver work:
 * one intent with no pixels, resolved across aspect ratios, size scales,
 * layout implementations and styles. See
 * reports/semantic-size-shape-style-registry-2026-11-20.md §11.3.
 */

const HERO_INTENT = {
  specVersion: '5',
  nodeId: 'hero-message',
  layout: { mode: 'overlay' },
  children: [
    { id: 'panel', type: 'rect', size: 'large', place: { at: 'center' }, role: 'decoration' },
    {
      id: 'message',
      type: 'text',
      text: '让复杂想法一眼看懂',
      textStyle: 'title',
      place: { within: 'panel', at: 'center' },
      role: 'title',
    },
  ],
  motions: [
    { id: 'panel-in', preset: 'fade-in', target: 'panel' },
    { id: 'message-in', preset: 'flash-in', target: 'message', after: ['panel.enter.end'], minFrames: 30 },
  ],
  timeline: { end: 90 },
} as const;

const PADDING = 24;
const LARGE_RATIO = 0.5;

function compiler(): ReturnType<typeof createNodeCompiler> {
  return createNodeCompiler({
    services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
  });
}

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function element(artifact: NodeArtifact, id: string) {
  const found = artifact.scene.elements.find((item) => item.id === id);
  if (!found) throw new Error(`missing element ${id}`);
  return found;
}

function center(frame: { x: number; y: number; width: number; height: number }) {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
}

describe('intent v3: semantic size scales', () => {
  it.each([
    [1920, 1080],
    [1080, 1920],
    [1080, 1080],
  ])('%ix%i：large 方块居中等比成立，文字在方块内', async (width, height) => {
    const result = await compiler().compile(HERO_INTENT, {
      ...BASE_CONTEXT,
      viewport: { width, height },
      styleRef: { name: 'yellow-hand-drawn', version: 'v1' },
    });
    const artifact = ok(result);

    const shortSide = Math.min(width - PADDING * 2, height - PADDING * 2);
    const side = shortSide * LARGE_RATIO;
    const panel = element(artifact, 'panel');
    expect(panel.frame.width).toBeCloseTo(side, 6);
    expect(panel.frame.height).toBeCloseTo(side, 6);
    expect(center(panel.frame).x).toBeCloseTo(width / 2, 6);
    expect(center(panel.frame).y).toBeCloseTo(height / 2, 6);

    const message = element(artifact, 'message');
    expect(center(message.frame).x).toBeCloseTo(center(panel.frame).x, 6);
    expect(center(message.frame).y).toBeCloseTo(center(panel.frame).y, 6);
    expect(message.frame.x).toBeGreaterThanOrEqual(panel.frame.x);
    expect(message.frame.y).toBeGreaterThanOrEqual(panel.frame.y);
    expect(message.frame.x + message.frame.width).toBeLessThanOrEqual(panel.frame.x + panel.frame.width);
    expect(message.frame.y + message.frame.height).toBeLessThanOrEqual(panel.frame.y + panel.frame.height);
    expect(result.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);

    expect(artifact.provenance.intentSpecVersion).toBe('5');
    expect(artifact.provenance.layoutVersion).toBe('flow-overlay@v2');
    // No pixel vocabulary in the Agent input: no frames, paths or coordinates.
    expect(JSON.stringify(HERO_INTENT)).not.toMatch(/"(frame|path|x|y)"\s*:/u);
  });

  it('small ≤ medium ≤ large 保持秩序，且 per-axis 只约束指定轴', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'sizes',
      layout: { mode: 'overlay' },
      children: [
        { id: 'small', type: 'rect', size: 'small', place: { at: 'top-left', inset: 20 }, role: 'data' },
        { id: 'medium', type: 'rect', size: 'medium', place: { at: 'top', inset: 20 }, role: 'data' },
        { id: 'large', type: 'rect', size: 'large', place: { at: 'center' }, role: 'data' },
        { id: 'wide-only', type: 'rect', size: { width: 'medium' }, place: { at: 'bottom', inset: 20 }, role: 'data' },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    const small = element(artifact, 'small').frame;
    const medium = element(artifact, 'medium').frame;
    const large = element(artifact, 'large').frame;
    const wideOnly = element(artifact, 'wide-only').frame;

    expect(small.width).toBeLessThan(medium.width);
    expect(medium.width).toBeLessThan(large.width);
    expect(small.width).toBeCloseTo(small.height, 6);
    expect(medium.width).toBeCloseTo(medium.height, 6);
    expect(large.width).toBeCloseTo(large.height, 6);
    expect(wideOnly.width).toBeCloseTo(medium.width, 6);
    // The unconstrained axis falls back to the style block height.
    expect(wideOnly.height).toBe(120);
  });

  it('text 上的 scale 只约束换行宽度，高度仍由测量决定', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'text-scale',
      layout: { mode: 'overlay' },
      children: [
        {
          id: 'copy',
          type: 'text',
          text: '让复杂想法一眼看懂，这句话需要换行来测试 width scale 的语义',
          textStyle: 'body',
          size: 'small',
          place: { at: 'center' },
          role: 'title',
        },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    const copy = element(artifact, 'copy');
    const content = copy.content;
    if (content?.type !== 'text') throw new Error('expected text content');
    const shortSide = Math.min(BASE_CONTEXT.viewport.width - PADDING * 2, BASE_CONTEXT.viewport.height - PADDING * 2);
    expect(copy.frame.width).toBeCloseTo(shortSide * 0.25, 6);
    expect(copy.frame.height).toBeCloseTo(content.lines.length * content.fontSize * content.lineHeight, 6);
    expect(content.lines.length).toBeGreaterThan(1);
    for (const line of content.lines) expect(line.width).toBeLessThanOrEqual(copy.frame.width + 1e-6);
  });

  it('node-instance 也能使用尺寸档位，子节点按最终 frame 编译', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'instance-scale',
      layout: { mode: 'overlay' },
      children: [
        {
          id: 'card',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: 'Card' },
          size: 'medium',
          place: { at: 'center' },
          role: 'data',
        },
      ],
    }, BASE_CONTEXT);
    if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
    const artifact = result.artifact;
    const instance = artifact.scene.instances[0];
    expect(instance).toBeDefined();
    const shortSide = Math.min(BASE_CONTEXT.viewport.width - PADDING * 2, BASE_CONTEXT.viewport.height - PADDING * 2);
    expect(instance!.frame.width).toBeCloseTo(shortSide * 0.375, 6);
    expect(instance!.frame.height).toBeCloseTo(shortSide * 0.375, 6);
    expect(result.children[0]?.artifact.scene.viewport.width).toBeCloseTo(instance!.frame.width, 6);
  });

  it('scale 超出容器时钳制并报 SIZE_CLAMPED，不静默变小', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'clamped',
      layout: { mode: 'overlay' },
      children: [
        { id: 'card', type: 'rect', size: { width: 200, height: 200 }, place: { at: 'center' }, role: 'data' },
        { id: 'badge', type: 'rect', size: 'large', place: { within: 'card', at: 'center', inset: 20 }, role: 'decoration' },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    const badge = element(artifact, 'badge');
    expect(badge.frame.width).toBe(160);
    expect(badge.frame.height).toBe(160);
    const clamped = result.diagnostics.find((item) => item.code === 'SIZE_CLAMPED');
    expect(clamped?.severity).toBe('warning');
    expect(clamped?.ref).toBe('badge');
  });
});

describe('intent v3: versioned layout resolver', () => {
  function registryWithShiftedResolver(): AlgorithmRegistrySet {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const base = createFlowOverlayLayoutResolver();
    const shifted: LayoutResolver = (input) => {
      const outcome = base(input);
      if (!outcome.ok) return outcome;
      const frames = Object.fromEntries(
        Object.entries(outcome.value.frames).map(([id, frame]) => [id, { ...frame, y: frame.y - 10 }]),
      );
      return { ok: true, value: { ...outcome.value, frames }, diagnostics: outcome.diagnostics };
    };
    algorithms.layout.register('flow-overlay', 'v3', shifted, layoutRegistrationMetadata('flow-overlay'));
    const selections = algorithms.getSet('studio-default@4').selections;
    algorithms.defineSet({
      version: 'layout-swap@1',
      selections: { ...selections, layout: { 'flow-overlay': 'v3' } },
    });
    return algorithms;
  }

  it('同一 Intent 切换 LayoutResolver 得到不同合法结果，provenance 记录版本', async () => {
    const v1 = ok(await compiler().compile(HERO_INTENT, BASE_CONTEXT));
    const swapped = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms: registryWithShiftedResolver(),
      },
    });
    const v2 = ok(await swapped.compile(HERO_INTENT, { ...BASE_CONTEXT, algorithmSetVersion: 'layout-swap@1' }));

    expect(v1.provenance.layoutVersion).toBe('flow-overlay@v2');
    expect(v2.provenance.layoutVersion).toBe('flow-overlay@v3');
    expect(element(v2, 'panel').frame.y).toBeCloseTo(element(v1, 'panel').frame.y - 10, 6);
    expect(element(v2, 'panel').frame.width).toBeCloseTo(element(v1, 'panel').frame.width, 6);
    // The intent did not change; only the selected implementation did.
    expect(v2.nodeId).toBe(v1.nodeId);
    expect(v2.motion.tracks.map((track) => track.target)).toEqual(v1.motion.tracks.map((track) => track.target));
  });

  it('算法集缺少 layout 选择时返回稳定诊断而不是抛异常', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    algorithms.defineSet({
      version: 'no-layout@1',
      selections: {
        layout: {},
        relation: { connect: 'v1' },
        temporal: { 'timeline-dag': 'v1' },
        motion: { 'fade-in': 'v1' },
        style: { default: '1' },
      },
    });
    const nodeCompiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms,
      },
    });
    const result = await nodeCompiler.compile(HERO_INTENT, { ...BASE_CONTEXT, algorithmSetVersion: 'no-layout@1' });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('ALGORITHM_NOT_SELECTED');
    expect(result.errors[0]?.path).toBe('$.layout');
  });
});

describe('intent v3: style and motion are independent', () => {
  const structuralIntent = {
    specVersion: '5',
    nodeId: 'style-swap',
    children: [
      { id: 'panel', type: 'rect', size: 'large', place: { at: 'center' }, role: 'decoration' },
      { id: 'message', type: 'text', text: '让复杂想法一眼看懂', textStyle: 'title', place: { within: 'panel', at: 'center' }, role: 'title' },
    ],
    motions: [
      { id: 'panel-in', preset: 'fade-in', target: 'panel' },
      { id: 'message-in', preset: 'flash-in', target: 'message', after: ['panel.enter.end'], minFrames: 30 },
    ],
    timeline: { end: 90 },
  } as const;

  it('换风格不改结构、目标和时间依赖；黄色手绘只改变外观与能力', async () => {
    const plain = ok(await compiler().compile(structuralIntent, BASE_CONTEXT));
    const yellow = ok(await compiler().compile(structuralIntent, {
      ...BASE_CONTEXT,
      styleRef: { name: 'yellow-hand-drawn', version: 'v1' },
    }));

    expect(yellow.scene.elements.map((item) => item.id)).toEqual(plain.scene.elements.map((item) => item.id));
    expect(element(yellow, 'panel').frame).toEqual(element(plain, 'panel').frame);
    expect(yellow.motion.tracks.map((track) => track.target)).toEqual(plain.motion.tracks.map((track) => track.target));
    expect(yellow.temporal.windows).toEqual(plain.temporal.windows);

    expect(plain.scene.style.background).toBe('#ffffff');
    expect(yellow.scene.style.background).toBe('#fffdf0');
    expect(yellow.scene.style.stroke).toBe('rough');
    expect(yellow.scene.style.roughPath).toBeDefined();
    expect(yellow.scene.style.lineBoil).toBeDefined();
    expect(yellow.requirements).toEqual(expect.arrayContaining(['rough-path', 'stroke-draw', 'line-boil']));
    expect(plain.requirements).not.toContain('rough-path');
    expect(yellow.provenance.styleVersion).toBe('yellow-hand-drawn@v1');
    // Structure intent never names colors or strokes.
    expect(JSON.stringify(structuralIntent)).not.toMatch(/"(fill|stroke|strokeWidth|radius)"/u);
  });

  it('flash-in 在方块入场后开始，末键完全可见，重复编译一致', async () => {
    const first = ok(await compiler().compile(structuralIntent, BASE_CONTEXT));
    const second = ok(await compiler().compile(structuralIntent, BASE_CONTEXT));
    expect(artifactHash(second)).toBe(artifactHash(first));

    const panelWindow = first.temporal.windows['motion.panel-in'];
    const messageWindow = first.temporal.windows['motion.message-in'];
    expect(panelWindow).toBeDefined();
    expect(messageWindow).toBeDefined();
    expect(messageWindow!.start).toBeGreaterThanOrEqual(panelWindow!.end);

    const track = first.motion.tracks.find((item) => item.target === 'message.opacity');
    expect(track).toBeDefined();
    expect(track!.keys[0]?.value).toBe(0);
    const last = track!.keys[track!.keys.length - 1];
    expect(last?.value).toBe(1);
    // The closing key sits on the last renderable frame; a window may end on
    // `frameCount`, which is a count, not an index.
    expect(last?.frame).toBe(Math.min(messageWindow!.end, first.temporal.frameCount - 1));
    expect(track!.keys.length).toBeGreaterThan(2);
    for (let index = 1; index < track!.keys.length; index += 1) {
      expect(track!.keys[index]!.frame).toBeGreaterThan(track!.keys[index - 1]!.frame);
    }
  });
});

describe('intent v3: style policy invariants', () => {
  it('倒序的 size scale 是显式错误，不静默产出错误语义', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const base = createDefaultStyleExpander();
    const inverted: StyleExpander = (input) => {
      const outcome = base(input);
      if (!outcome.ok) return outcome;
      return {
        ok: true,
        value: {
          ...outcome.value,
          tokens: {
            ...outcome.value.tokens,
            layout: { ...outcome.value.tokens.layout, sizeScale: { small: 0.5, medium: 0.375, large: 0.25 } },
          },
        },
        diagnostics: outcome.diagnostics,
      };
    };
    algorithms.style.register('inverted', '1', inverted, registrationMetadata('style', 'inverted'));
    const selections = algorithms.getSet('studio-default@4').selections;
    algorithms.defineSet({
      version: 'inverted-style@1',
      selections: { ...selections, style: { ...selections.style, inverted: '1' } },
    });
    const nodeCompiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms,
      },
    });
    const result = await nodeCompiler.compile(HERO_INTENT, {
      ...BASE_CONTEXT,
      algorithmSetVersion: 'inverted-style@1',
      styleRef: { name: 'inverted', version: '1' },
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('STYLE_POLICY_INVALID');
    expect(result.errors[0]?.path).toBe('$.style');
  });
});
