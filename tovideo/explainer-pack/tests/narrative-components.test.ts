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
});
