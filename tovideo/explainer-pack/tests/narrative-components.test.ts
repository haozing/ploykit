import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { createExplainerDefinitionRegistry } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

function compilerWithExplainer() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
}

function heroInput(title: string, subtitle?: string): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'hero',
    definition: 'hero-title',
    inputs: { title, ...(subtitle !== undefined ? { subtitle } : {}) },
  } as unknown as NodeIntent;
}

async function compileHero(title: string, subtitle?: string) {
  return compilerWithExplainer().compile(heroInput(title, subtitle), BASE_CONTEXT);
}

function keysOf(value: unknown): string[] {
  if (value === null || typeof value !== 'object') return [];
  if (Array.isArray(value)) return value.flatMap((entry) => keysOf(entry));
  return [...Object.keys(value), ...Object.values(value).flatMap((entry) => keysOf(entry))];
}

describe('explainer components: registry', () => {
  it('registers the narrative and text component set', () => {
    const definitions = createExplainerDefinitionRegistry();
    for (const name of [
      'hero-title', 'section-title', 'key-message', 'summary',
      'lower-third', 'bullet-list', 'numbered-steps', 'code-block',
    ]) {
      expect(definitions.has(name)).toBe(true);
    }
  });

  it('compiles a hero title with provenance and a complete event', async () => {
    const result = await compileHero('从一个问题开始', '复杂概念也可以被看懂');
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.provenance.nodeDefinitionVersions['hero-title']).toBe('3');
    expect(result.artifact.boundary.events.complete).toBeDefined();
    expect(result.artifact.boundary.events.enter).toBeDefined();
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['title', 'subtitle']),
    );
  });

  it('publishes the hand-drawn hero parts through the template', () => {
    const definition = createExplainerDefinitionRegistry().get('hero-title');
    if (definition.template === undefined) throw new Error('missing template');
    const intent = definition.template({
      instanceId: 'hero',
      inputs: { title: '标题', subtitle: '副标题' },
      viewport: { width: 960, height: 540 },
    });
    expect(intent.children?.map((child) => child.id)).toEqual(
      expect.arrayContaining(['frame', 'title', 'title-underline', 'subtitle']),
    );
    expect(keysOf(intent)).toContain('points');
  });
});

describe('explainer components: key-message banner', () => {
  it('fills its allocated frame with a readable full-width message', async () => {
    const viewport = { width: 768, height: 92 };
    const result = await compilerWithExplainer().compile({
      specVersion: '5',
      nodeId: 'message',
      definition: 'key-message',
      inputs: { message: '工具让它动手做事' },
    } as unknown as NodeIntent, { ...BASE_CONTEXT, viewport });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.provenance.nodeDefinitionVersions['key-message']).toBe('4');
    const panel = result.artifact.scene.elements.find((element) => element.id === 'panel');
    const message = result.artifact.scene.elements.find((element) => element.id === 'message');
    if (panel === undefined || message === undefined) throw new Error('missing key-message parts');
    expect(panel.frame.width).toBeGreaterThanOrEqual(viewport.width * 0.9);
    expect(panel.frame.height).toBeGreaterThanOrEqual(40);
    expect(message.frame.width).toBeGreaterThanOrEqual(viewport.width * 0.8);
    expect(message.content).toMatchObject({ type: 'text', text: '工具让它动手做事' });
  });
});

/**
 * Type scale (visual review 2026-12-05): a template sizes its frames from the
 * role table the compiler hands it, never from sizes it assumes for one style.
 *
 * Banner 960x260 with a 34-glyph message. At the default roles the title
 * (32px) wraps to 2 lines and the authored layout holds it. At typeScale 2 the
 * title is 64px and needs 3 lines = 250px, more than the 180px the banner has
 * below its top margin: the ladder must step down to `label` (40px, 2 lines).
 * Sized against the pack's old reference table (title 34px → "2 lines × 45px
 * = 90px, it fits"), the banner keeps the title role and truncates.
 */
describe('explainer components: type scale', () => {
  const BANNER = { width: 960, height: 260 };
  const MESSAGE = '语义优先像素随后：作者只表达意图，布局折行与投影交给确定性的编译器';
  const SCALED_DEFAULT_ROLES = {
    display: { font: 'sans', fontSize: 96, lineHeight: 1.2 },
    title: { font: 'sans', fontSize: 64, lineHeight: 1.3 },
    body: { font: 'sans', fontSize: 48, lineHeight: 1.4 },
    label: { font: 'sans', fontSize: 40, lineHeight: 1.4 },
    caption: { font: 'sans', fontSize: 32, lineHeight: 1.4 },
  } as const;

  async function compileBanner(context: Record<string, unknown>) {
    return compilerWithExplainer().compile({
      specVersion: '5',
      nodeId: 'message',
      definition: 'key-message',
      inputs: { message: MESSAGE },
    } as unknown as NodeIntent, { ...BASE_CONTEXT, viewport: BANNER, ...context });
  }

  function messageOf(result: Awaited<ReturnType<typeof compileBanner>>): { fontSize: number; lines: number; height: number } {
    if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
    const message = result.artifact.scene.elements.find((element) => element.id === 'message');
    if (message?.content?.type !== 'text') throw new Error('missing message');
    return { fontSize: message.style.fontSize ?? 0, lines: message.content.lines.length, height: message.frame.height };
  }

  it('fits a short banner at a doubled type scale by stepping its ladder down — no truncation', async () => {
    const result = await compileBanner({ typeScale: 2 });
    const message = messageOf(result);
    expect(message.fontSize).toBe(40);
    expect(message.lines).toBe(2);
    expect(message.height).toBeGreaterThanOrEqual(112);
    expect(result.diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED' || item.code === 'TEXT_OVERFLOW_RECORDED')).toEqual([]);
  });

  it('keeps the authored title layout for the same banner at the unscaled roles', async () => {
    const message = messageOf(await compileBanner({}));
    expect(message.fontSize).toBe(32);
    expect(message.lines).toBe(2);
  });

  it('chooses the ladder step from the handed table; a template called without one uses its reference sizes', () => {
    const definition = createExplainerDefinitionRegistry().get('key-message');
    if (definition.template === undefined) throw new Error('missing template');
    const roleOf = (intent: NodeIntent): unknown =>
      (intent.children?.find((child) => child.id === 'message') as { textStyle?: unknown } | undefined)?.textStyle;
    expect(roleOf(definition.template({ instanceId: 'message', inputs: { message: MESSAGE }, viewport: BANNER }))).toBe('title');
    expect(roleOf(definition.template({
      instanceId: 'message', inputs: { message: MESSAGE }, viewport: BANNER, textStyles: SCALED_DEFAULT_ROLES,
    }))).toBe('label');
  });
});

describe('explainer components: step events', () => {
  it('publishes step.<name> events for the steps that exist', async () => {
    const result = await compilerWithExplainer().compile({
      specVersion: '5',
      nodeId: 'steps',
      definition: 'numbered-steps',
      inputs: { steps: ['收集信号', '压缩结构', '驱动行动'] },
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.boundary.events['step.one']).toBeDefined();
    expect(result.artifact.boundary.events['step.two']).toBeDefined();
    expect(result.artifact.boundary.events['step.three']).toBeDefined();
    expect(result.artifact.boundary.events['step.four']).toBeUndefined();
    expect(result.artifact.boundary.events.complete).toBeDefined();
  });

  it('lets a parent sequence on the child complete event', async () => {
    const result = await compilerWithExplainer().compile({
      specVersion: '5',
      nodeId: 'parent',
      layout: { mode: 'free' },
      children: [{
        id: 'hero',
        type: 'node-instance',
        definition: 'hero-title',
        inputs: { title: '标题' },
        frame: { x: 40, y: 40, width: 880, height: 460 },
      }],
      motions: [{ id: 'next', preset: 'fade-in', target: 'hero', after: ['hero.complete'] }],
      timeline: { end: 180 },
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.instances[0]?.boundary.events.complete).toBeDefined();
  });

  it('validates component inputs strictly', async () => {
    const result = await compilerWithExplainer().compile({
      specVersion: '5',
      nodeId: 'steps',
      definition: 'numbered-steps',
      inputs: { steps: ['only-one'] },
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(false);
  });

  // Delivery audit R-09 visual review: the accent mark had no motion of its
  // own, so four orphan ticks were the whole picture on frame 0 while every
  // card and label waited for its step window.
  it('fades each step mark in inside its own step window', async () => {
    const result = await compilerWithExplainer().compile({
      specVersion: '5',
      nodeId: 'steps',
      definition: 'numbered-steps',
      inputs: { steps: ['收集信号', '压缩结构', '驱动行动'] },
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const artifact = JSON.parse(JSON.stringify(result.artifact)) as {
      scene: { elements: Array<{ id: string }> };
      motion: { tracks: Array<{ target: string; keys: Array<{ frame: number; value: number }> }> };
    };
    const marks = artifact.scene.elements.map((element) => element.id).filter((id) => id.endsWith('-mark'));
    expect(marks).toHaveLength(3);
    marks.forEach((mark, index) => {
      const track = artifact.motion.tracks.find((candidate) => candidate.target === `${mark}.opacity`);
      expect(track, `${mark} needs an opacity track`).toBeDefined();
      const keys = [...(track?.keys ?? [])].sort((a, b) => a.frame - b.frame);
      expect(keys[0]?.value, `${mark} is hidden when its window opens`).toBe(0);
      expect(keys[0]?.frame, `${mark} enters no earlier than its step window`).toBeGreaterThanOrEqual(index * 30);
    });
  });
});

describe('explainer components: step event instances', () => {
  function stepsParent(steps: string[], stepRef: string): NodeIntent {
    return {
      specVersion: '5',
      nodeId: 'steps-parent',
      layout: { mode: 'free' },
      children: [
        {
          id: 'steps',
          type: 'node-instance',
          definition: 'numbered-steps',
          inputs: { steps },
          frame: { x: 40, y: 40, width: 880, height: 460 },
        },
        { id: 'box', type: 'rect', frame: { x: 40, y: 420, width: 120, height: 80 }, fill: 'accent' },
      ],
      motions: [{ id: 'next', preset: 'fade-in', target: 'box', after: [stepRef] }],
      timeline: { end: 180 },
    } as unknown as NodeIntent;
  }

  it('resolves a wildcard subscription to the span of the actual steps', async () => {
    const result = await compilerWithExplainer().compile(
      stepsParent(['收集信号', '驱动行动'], 'steps.step.*'),
      BASE_CONTEXT,
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const boundary = result.artifact.scene.instances[0]?.boundary;
    expect(boundary?.events['step.one']).toEqual({ start: 0, end: 30 });
    expect(boundary?.events['step.two']).toEqual({ start: 30, end: 60 });
    expect(boundary?.events['step.three']).toBeUndefined();
    const track = result.artifact.motion.tracks.find((candidate) => candidate.target === 'box.opacity');
    expect(track?.keys[0]?.frame).toBe(60);
  });

  it('rejects a subscription to an event the actual step count never publishes', async () => {
    const result = await compilerWithExplainer().compile(
      stepsParent(['收集信号', '驱动行动'], 'steps.step.three'),
      BASE_CONTEXT,
    );
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const failure = result.errors.find((item) => item.code === 'UNKNOWN_REFERENCE');
    expect(failure).toBeDefined();
    expect(failure?.ref).toBe('instance.steps.step.three.end');
  });
});
