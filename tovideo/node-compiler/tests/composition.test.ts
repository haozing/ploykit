import { describe, expect, it } from 'vitest';

import {
  cardDefinition,
  createConnectResolver,
  createDefaultDefinitionRegistry,
  type NodeDefinition,
  type SpatialPolicy,
} from '../src/algorithms.js';
import { artifactHash } from '../src/artifacts.js';
import { createNodeCompiler, type CompileResult, type ResolutionContext } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

function makeCompositionCompiler(extra: NodeDefinition[] = []) {
  const definitions = createDefaultDefinitionRegistry();
  for (const definition of extra) definitions.register(definition);
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

const PARENT_CONTEXT = {
  ...BASE_CONTEXT,
  viewport: { width: 960, height: 540 },
} as const;

type CompositionResult = Extract<CompileResult, { ok: true }>;

function parentIntent(overrides: Record<string, unknown> = {}) {
  return {
    specVersion: '5',
    nodeId: 'parent',
    layout: { mode: 'free' },
    children: [
      {
        id: 'card-a',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: '方案 A', accent: '#3e7bfa' },
        frame: { x: 80, y: 100, width: 280, height: 180 },
      },
      {
        id: 'card-b',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: '方案 B', accent: '#2f9e44' },
        frame: { x: 600, y: 100, width: 280, height: 180 },
      },
    ],
    relations: [
      { id: 'flow', type: 'connect', from: { ref: 'card-a', anchor: 'right' }, to: { ref: 'card-b', anchor: 'left' } },
    ],
    motions: [
      { id: 'draw', preset: 'draw', target: 'flow', after: ['card-a.enter.end', 'card-b.enter.end'] },
    ],
    timeline: { end: 120 },
    ...overrides,
  };
}

async function compileParent(overrides: Record<string, unknown> = {}): Promise<CompositionResult> {
  const compiler = makeCompositionCompiler();
  const result = await compiler.compile(parentIntent(overrides), PARENT_CONTEXT);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => `${item.code}:${item.path}`).join(', ')}`);
  return result;
}

describe('composition: black-box children', () => {
  it('父节点发布两个子 bundle，并只映射公共边界', async () => {
    const result = await compileParent();
    const { artifact, children } = result;
    expect(children).toHaveLength(2);
    expect(children.map((bundle) => bundle.artifact.nodeId)).toEqual(['card-a', 'card-b']);

    const child = children[0]?.artifact;
    expect(child?.scene.elements).toHaveLength(2);
    expect(child?.boundary.bounds).toEqual({ x: 0, y: 0, width: 280, height: 180 });
    expect(child?.boundary.events.enter).toEqual({ start: 0, end: 12 });

    const instance = artifact.scene.instances[0];
    expect(instance?.id).toBe('card-a');
    expect(instance?.boundary.bounds).toEqual({ x: 80, y: 100, width: 280, height: 180 });
    expect(instance?.boundaryHash).toMatch(/^[0-9a-f]{64}$/);
    // 父节点不再持有子 Artifact 哈希，也不持有子 inputs/style。
    expect(instance).not.toHaveProperty('artifactHash');
    expect(instance).not.toHaveProperty('inputs');
    expect(instance).not.toHaveProperty('style');
  });

  it('子 bundle 完整保留自己的 children，父 Artifact 不内嵌', async () => {
    const result = await compileParent();
    // card 模板没有黑盒子节点，因此每个子 bundle 都是叶子。
    expect(result.children.map((bundle) => bundle.children.length)).toEqual([0, 0]);
    expect(result.artifact).not.toHaveProperty('children');
  });

  it('父节点用子节点公开锚点连接两个黑盒子', async () => {
    const { artifact } = await compileParent();
    const relation = artifact.scene.relations[0];
    expect(relation?.from).toEqual({ ref: 'card-a', anchor: 'right' });
    expect(relation?.to).toEqual({ ref: 'card-b', anchor: 'left' });
    expect(relation?.path.points[0]).toEqual({ x: 360, y: 190 });
    expect(relation?.path.points.at(-1)).toEqual({ x: 600, y: 190 });
    expect(relation?.length).toBe(240);
  });

  it('after 引用子节点 enter 事件，映射到父局部帧', async () => {
    const { artifact } = await compileParent();
    expect(artifact.temporal.windows['motion.draw']).toEqual({ start: 12, end: 35 });
    expect(artifact.boundary.events).toEqual({ enter: { start: 0, end: 12 } });
  });

  it('windowOffset 平移子节点公开事件', async () => {
    const { artifact } = await compileParent({
      children: [
        {
          id: 'card-a',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 A' },
          frame: { x: 80, y: 100, width: 280, height: 180 },
        },
        {
          id: 'card-b',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 B' },
          frame: { x: 600, y: 100, width: 280, height: 180 },
          windowOffset: 30,
        },
      ],
    });
    expect(artifact.scene.instances[1]?.boundary.events.enter).toEqual({ start: 30, end: 42 });
    expect(artifact.temporal.windows['motion.draw']?.start).toBe(42);
  });

  it('不同帧尺寸会重新编译子节点，而不是视觉拉伸', async () => {
    const narrow = await compileParent();
    const result = await compileParent({
      children: [
        {
          id: 'card-a',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 A', accent: '#3e7bfa' },
          frame: { x: 80, y: 100, width: 360, height: 220 },
        },
        {
          id: 'card-b',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 B', accent: '#2f9e44' },
          frame: { x: 600, y: 100, width: 280, height: 180 },
        },
      ],
    });
    const narrowChild = narrow.children[0]?.artifact;
    const wideChild = result.children[0]?.artifact;
    expect(wideChild?.boundary.bounds).toEqual({ x: 0, y: 0, width: 360, height: 220 });
    expect(wideChild?.scene.elements[0]?.frame).toEqual({ x: 0, y: 0, width: 360, height: 220 });
    expect(artifactHash(wideChild as NonNullable<typeof wideChild>)).not.toBe(artifactHash(narrowChild as NonNullable<typeof narrowChild>));
    expect(result.artifact.scene.instances[0]?.boundary.bounds).toEqual({ x: 80, y: 100, width: 360, height: 220 });
  });

  it('父节点对实例的 fade-in 是容器透明度，不遮蔽子节点 enter', async () => {
    const { artifact } = await compileParent({
      motions: [
        { id: 'draw', preset: 'draw', target: 'flow', after: ['card-a.enter.end'] },
        { id: 'reveal', preset: 'fade-in', target: 'card-a' },
      ],
    });
    expect(artifact.motion.tracks.some((track) => track.target === 'card-a.opacity')).toBe(true);
    expect(artifact.scene.instances[0]?.boundary.events.enter).toEqual({ start: 0, end: 12 });
    expect(artifact.boundary.events.enter).toEqual({ start: 0, end: 12 });
  });

  it('只声明 left/right 的组件只公开声明的锚点', async () => {
    const narrowCard: NodeDefinition = {
      ...cardDefinition(),
      name: 'narrow-card',
      boundary: { anchors: ['left', 'right'], events: ['enter'] },
    };
    const compiler = makeCompositionCompiler([narrowCard]);
    const result = await compiler.compile(parentIntent({
      children: [
        {
          id: 'card-a',
          type: 'node-instance',
          definition: 'narrow-card',
          inputs: { title: '方案 A' },
          frame: { x: 80, y: 100, width: 280, height: 180 },
        },
        {
          id: 'card-b',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 B' },
          frame: { x: 600, y: 100, width: 280, height: 180 },
        },
      ],
    }), PARENT_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const child = result.children[0]?.artifact;
    expect(Object.keys(child?.boundary.anchors ?? {}).sort()).toEqual(['left', 'right']);
    expect(child?.boundary.anchors.top).toBeUndefined();
    expect(child?.boundary.events).toEqual({ enter: { start: 0, end: 12 } });
    // 父场景里映射后的边界同样只有 left/right。
    expect(Object.keys(result.artifact.scene.instances[0]?.boundary.anchors ?? {}).sort()).toEqual(['left', 'right']);
  });

  it('未公开的锚点被拒绝', async () => {
    const narrowCard: NodeDefinition = {
      ...cardDefinition(),
      name: 'narrow-card',
      boundary: { anchors: ['left', 'right'], events: ['enter'] },
    };
    const compiler = makeCompositionCompiler([narrowCard]);
    const result = await compiler.compile(parentIntent({
      children: [
        {
          id: 'card-a',
          type: 'node-instance',
          definition: 'narrow-card',
          inputs: { title: '方案 A' },
          frame: { x: 80, y: 100, width: 280, height: 180 },
        },
        {
          id: 'card-b',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 B' },
          frame: { x: 600, y: 100, width: 280, height: 180 },
        },
      ],
      relations: [
        { id: 'flow', type: 'connect', from: { ref: 'card-a', anchor: 'top' }, to: { ref: 'card-b', anchor: 'left' } },
      ],
    }), PARENT_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('BOUNDARY_ANCHOR_MISSING');
  });

  it('子节点内部元素不能被父节点引用', async () => {
    const compiler = makeCompositionCompiler();
    const result = await compiler.compile(parentIntent({
      relations: [
        { id: 'flow', type: 'connect', from: { ref: 'title', anchor: 'left' }, to: { ref: 'card-b', anchor: 'left' } },
      ],
    }), PARENT_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('UNKNOWN_REFERENCE');
  });

  it('定义自引用被循环检测拒绝', async () => {
    const recursive = {
      ...cardDefinition(),
      name: 'recursive-card',
      template: ({ instanceId, viewport }: { instanceId: string; viewport: { width: number; height: number } }) => ({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free' },
        children: [{
          id: 'inner',
          type: 'node-instance',
          definition: 'recursive-card',
          inputs: { title: 'loop' },
          frame: { x: 0, y: 0, width: viewport.width, height: viewport.height },
        }],
      }),
    } as NodeDefinition;
    const compiler = makeCompositionCompiler([recursive]);
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'root',
      layout: { mode: 'free' },
      children: [{
        id: 'loop',
        type: 'node-instance',
        definition: 'recursive-card',
        inputs: { title: 'loop' },
        frame: { x: 0, y: 0, width: 100, height: 100 },
      }],
    }, PARENT_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('DEFINITION_CYCLE');
  });

  it('定义只能声明标准或 kebab 命名锚点，且必须公开 enter', () => {
    const definitions = createDefaultDefinitionRegistry();
    expect(() => definitions.register({
      ...cardDefinition(),
      name: 'named-anchor',
      boundary: { anchors: ['left', 'target'], anchorPatterns: ['item.*'], events: ['enter', 'reveal.correction'] },
    })).not.toThrow();
    expect(() => definitions.register({
      ...cardDefinition(),
      name: 'bad-anchor',
      boundary: { anchors: ['left', 'Bad Anchor'], events: ['enter'] },
    })).toThrow(/INVALID_DEFINITION_BOUNDARY|unsupported boundary anchor/);
    expect(() => definitions.register({
      ...cardDefinition(),
      name: 'no-enter',
      boundary: { anchors: ['left', 'right'], events: [] },
    })).toThrow(/INVALID_DEFINITION_BOUNDARY|"enter"/);
  });

  it('父 Artifact 合并子节点能力要求', async () => {
    const { artifact } = await compileParent();
    expect(artifact.requirements).toContain('text-metrics');
    expect(artifact.requirements).toContain('text');
    expect(artifact.requirements).toContain('svg-path');
    expect(artifact.requirements).toContain('stroke-draw');
  });

  it('父 Artifact 哈希不依赖子节点内部实现', async () => {
    const first = await compileParent();
    const second = await compileParent({
      children: [
        {
          id: 'card-a',
          type: 'node-instance',
          definition: 'card',
          // 只改标题文本：子节点内部场景变化，但公开边界（尺寸、帧域、enter）不变。
          inputs: { title: '方案 A2', accent: '#3e7bfa' },
          frame: { x: 80, y: 100, width: 280, height: 180 },
        },
        {
          id: 'card-b',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 B', accent: '#2f9e44' },
          frame: { x: 600, y: 100, width: 280, height: 180 },
        },
      ],
    });

    expect(artifactHash(second.artifact)).toBe(artifactHash(first.artifact));
    expect(second.artifact.scene.instances[0]?.boundaryHash).toBe(first.artifact.scene.instances[0]?.boundaryHash);
    // 子 Artifact 自身确实变了：父节点身份不能再跟着漂移。
    const firstChild = first.children[0]?.artifact;
    const secondChild = second.children[0]?.artifact;
    expect(firstChild).toBeDefined();
    if (!firstChild || !secondChild) return;
    expect(artifactHash(secondChild)).not.toBe(artifactHash(firstChild));
  });
});

describe('composition: relation boundary diagnostics', () => {
  it('connect 求解器把缺失锚点定位到具体 relation 端点', () => {
    const resolver = createConnectResolver();
    const outcome = resolver({
      relation: {
        id: 'flow',
        kind: 'connector',
        algorithm: 'connect',
        from: { ref: 'card-a', anchor: 'top' },
        to: { ref: 'card-b', anchor: 'left' },
        avoid: { includeImportant: false, extra: [] },
        style: { stroke: '#1f2933', strokeWidth: 2 },
        render: { strokePattern: 'solid', markerEnd: 'none', crossing: 'avoid' },
      },
      scene: {
        nodeId: 'parent',
        viewport: { width: 960, height: 540 },
        elements: [],
        relations: [],
        instances: [],
      },
      elements: [],
      targets: [
        {
          id: 'card-a',
          frame: { x: 80, y: 100, width: 280, height: 180 },
          anchors: { left: { x: 80, y: 190 }, right: { x: 360, y: 190 } },
        },
        {
          id: 'card-b',
          frame: { x: 600, y: 100, width: 280, height: 180 },
          anchors: { left: { x: 600, y: 190 }, right: { x: 880, y: 190 } },
        },
      ],
      context: {} as unknown as ResolutionContext,
      policy: {} as unknown as SpatialPolicy,
    });
    expect(outcome.ok).toBe(false);
    if (outcome.ok) return;
    expect(outcome.errors.map((item) => item.code)).toContain('BOUNDARY_ANCHOR_MISSING');
    expect(outcome.errors[0]?.path).toBe('$.relations.flow.from');
  });
});
