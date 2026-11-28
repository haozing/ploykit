import { describe, expect, it } from 'vitest';

import { ARTIFACT_PROTOCOL_VERSION, createNodeCompiler, type NodeArtifact } from '../src/index.js';
import { createDefaultDefinitionRegistry, type NodeDefinition } from '../src/algorithms.js';
import { artifactHash } from '../src/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function compileDemo(intent: unknown = DEMO_INTENT, context: unknown = BASE_CONTEXT) {
  const compiler = makeCompiler();
  return { compiler, result: await compiler.compile(intent, context) };
}

function okArtifact(result: Awaited<ReturnType<ReturnType<typeof makeCompiler>['compile']>>): NodeArtifact {
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
  return result.artifact;
}

describe('compile: end to end', () => {
  it('编译 demo 意图并生成结构完整的 Artifact', async () => {
    const { result } = await compileDemo();
    const artifact = okArtifact(result);
    expect(artifact.protocolVersion).toBe(ARTIFACT_PROTOCOL_VERSION);
    expect(artifact.scene.elements).toHaveLength(5);
    expect(artifact.scene.relations).toHaveLength(1);
    expect(artifact.scene.relations[0]?.from).toEqual({ ref: 'card-a', anchor: 'right' });
    expect(artifact.scene.relations[0]?.to).toEqual({ ref: 'card-b', anchor: 'left' });
    expect(artifact.motion.tracks).toHaveLength(6);
    expect(artifact.temporal.frameCount).toBe(90);
    expect(Object.keys(artifact.temporal.windows).sort()).toEqual([
      'motion.cards-enter',
      'motion.flow-draw',
      'motion.labels-enter',
      'motion.title-enter',
    ]);
    expect(artifact.diagnostics.map((item) => item.code)).toContain('SPATIAL_ANCHOR_AUTO');
  });

  it('同一 Intent / Context / 算法集得到完全相同的 Artifact', async () => {
    const first = okArtifact((await compileDemo()).result);
    const second = okArtifact((await compileDemo()).result);
    expect(second).toEqual(first);
    expect(artifactHash(second)).toBe(artifactHash(first));
  });

  it('seed 改变会改变 contextHash，但不改变几何与轨道', async () => {
    const base = okArtifact((await compileDemo()).result);
    const seeded = okArtifact((await compileDemo(DEMO_INTENT, { ...BASE_CONTEXT, seed: 43 })).result);
    expect(seeded.provenance.contextHash).not.toBe(base.provenance.contextHash);
    expect(seeded.scene.elements).toEqual(base.scene.elements);
    expect(seeded.scene.relations).toEqual(base.scene.relations);
    expect(seeded.motion).toEqual(base.motion);
    expect(artifactHash(seeded)).not.toBe(artifactHash(base));
  });

  it('坏意图返回 ok:false 且不携带 artifact', async () => {
    const { result } = await compileDemo({
      specVersion: '5',
      nodeId: 'bad',
      children: [{ id: 'x', type: 'triangle' }],
    });
    expect(result.ok).toBe(false);
    expect('artifact' in result).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('UNSUPPORTED_CHILD_KIND');
  });

  it('根模板抛错不会被吞成空 Artifact', async () => {
    const definition: NodeDefinition = {
      name: 'throwing-template',
      version: '1',
      accepts: { elements: ['rect'], relations: [], motions: [], instances: false },
      inputs: { properties: {}, additionalProperties: false },
      boundary: { anchors: ['left', 'right', 'center'], events: ['enter'] },
      template: () => {
        throw Object.assign(new Error('template rejected its inputs'), { code: 'TEMPLATE_INPUT_REJECTED' });
      },
    };
    const definitions = createDefaultDefinitionRegistry();
    definitions.register(definition);
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        definitions,
      },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'throwing-root',
      definition: 'throwing-template',
      inputs: {},
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('TEMPLATE_INPUT_REJECTED');
    expect(result.errors[0]?.phase).toBe('definition');
    expect('artifact' in result).toBe(false);
  });

  it('测量端口失败时给出明确错误码', async () => {
    const compiler = makeCompiler({ measurementFail: true });
    const result = await compiler.compile(DEMO_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('MEASUREMENT_UNAVAILABLE');
  });

  it('缺失图片资产是硬错误', async () => {
    const { result } = await compileDemo({
      specVersion: '5',
      nodeId: 'image-node',
      children: [{ id: 'img', type: 'image', asset: 'missing', size: { width: 100, height: 100 } }],
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('ASSET_UNAVAILABLE');
  });

  it('未注册的风格返回能力错误', async () => {
    const { result } = await compileDemo({ ...DEMO_INTENT, style: 'neon' }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('STYLE_NOT_REGISTERED');
    expect(result.errors[0]?.phase).toBe('capability');
  });

  it('显式窗口短于最小动效时长时报错', async () => {
    const { result } = await compileDemo({
      specVersion: '5',
      nodeId: 'short-motion',
      children: [{ id: 'a', type: 'rect', size: { width: 40, height: 40 } }],
      timeline: { windows: [{ id: 'w', from: 0, for: { frames: 4 } }], end: 4 },
      motions: [{ preset: 'fade-in', target: 'a', window: 'w', minFrames: 10 }],
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('MOTION_WINDOW_TOO_SHORT');
  });

  it('没有动效的静态节点也能产出 1 帧 Artifact', async () => {
    const { result } = await compileDemo({
      specVersion: '5',
      nodeId: 'static',
      children: [{ id: 'a', type: 'rect', size: { width: 40, height: 40 } }],
    });
    const artifact = okArtifact(result);
    expect(artifact.temporal.frameCount).toBe(1);
    expect(artifact.motion.tracks).toEqual([]);
    expect(artifact.boundary.events).toEqual({ enter: { start: 0, end: 0 } });
  });
});
