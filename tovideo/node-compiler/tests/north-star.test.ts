import { describe, expect, it } from 'vitest';

import {
  createConnectResolver,
  createDefaultDefinitionRegistry,
  createFadeInPreset,
  createTimelineDagResolver,
  freeformDefinition,
  type RelationResolver,
} from '../src/algorithms.js';
import { artifactHash, parseArtifact, parseBundle, validateArtifact, validateBundle } from '../src/artifacts.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import {
  createNodeCompiler,
  type CompileResult,
  type NodeArtifact,
} from '../src/index.js';
import type { AlgorithmRegistrySet } from '../src/registry/algorithm-set.js';
import { createDefaultStyleExpander } from '../src/solver/style/default.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler, registrationMetadata } from './helpers.js';

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function compilerWith(algorithms: AlgorithmRegistrySet, extra: {
  assets?: ReturnType<typeof createFakeAssetProvider>;
  measurements?: ReturnType<typeof createFakeMeasurementProvider>;
} = {}) {
  const definitions = createDefaultDefinitionRegistry();
  return createNodeCompiler({
    services: {
      assets: extra.assets ?? createFakeAssetProvider(),
      measurements: extra.measurements ?? createFakeMeasurementProvider(),
      algorithms,
      definitions,
    },
  });
}

describe('north star: semantic input', () => {
  it('两个矩形 + connect + fade/draw 不需要 frame 就能编译', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'minimal',
      children: [
        { id: 'a', type: 'rect', fill: 'accent' },
        { id: 'b', type: 'rect', fill: '#dcfce7' },
      ],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, avoid: 'none' }],
      motions: [
        { id: 'cards', preset: 'fade-in', target: ['a', 'b'] },
        { id: 'draw', preset: 'draw', target: 'flow', after: ['a.enter.end', 'b.enter.end'] },
      ],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expect(artifact.scene.elements).toHaveLength(2);
    expect(artifact.scene.relations).toHaveLength(1);
    expect(artifact.temporal.frameCount).toBeGreaterThan(1);
  });

  it('任意 CSS / 远程 URL 不能进入 Artifact', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'css',
      children: [
        { id: 'a', type: 'rect', fill: 'url(https://example.invalid/remote.svg#paint)' },
        { id: 'b', type: 'rect', fill: 'var(--x)' },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('INTENT_PAINT_INVALID');
  });

  it('子实例 inputs 与根 inputs 走同一条 JSON 安全检查', async () => {
    const definitions = createDefaultDefinitionRegistry();
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        definitions,
      },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'inputs',
      children: [{
        id: 'card',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: 'ok', callback: () => 1, missing: undefined },
        size: { width: 200, height: 120 },
      }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('INTENT_NON_SERIALIZABLE');
    expect(result.errors[0]?.path).toMatch(/^\$\.children\[0\]\.inputs\.(callback|missing)$/u);
  });
});

describe('north star: identity and versions', () => {
  it('修改注册前保留的定义对象不会改变同版本编译结果', async () => {
    const definitions = createDefaultDefinitionRegistry();
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        definitions,
      },
    });
    const before = ok(await compiler.compile(DEMO_INTENT, BASE_CONTEXT));

    const stored = definitions.get('freeform');
    expect(Object.isFrozen(stored)).toBe(true);
    expect(() => {
      (stored.boundary.anchors as string[]).push('hacked');
    }).toThrow(TypeError);

    const after = ok(await compiler.compile(DEMO_INTENT, BASE_CONTEXT));
    expect(artifactHash(after)).toBe(artifactHash(before));
  });

  it('修改注册前保留的算法对象不会改变同 Set 的输出', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const preset = createFadeInPreset();
    algorithms.motion.register('fade-in', 'v2-audit', preset, registrationMetadata('motion', 'fade-in'));
    algorithms.defineSet({
      version: 'audit@2',
      selections: {
        layout: { 'flow-overlay': 'v1' },
        relation: { connect: 'v1' },
        temporal: { 'timeline-dag': 'v1' },
        motion: { 'fade-in': 'v2-audit', draw: 'v1' },
        style: { default: '1' },
      },
    });
    const compiler = compilerWith(algorithms);
    const context = { ...BASE_CONTEXT, algorithmSetVersion: 'audit@2' };
    const before = ok(await compiler.compile(DEMO_INTENT, context));

    preset.compile = () => {
      throw new Error('mutated');
    };

    const after = ok(await compiler.compile(DEMO_INTENT, context));
    expect(artifactHash(after)).toBe(artifactHash(before));
  });

  it('不存在的 Style 版本被当作硬错误', async () => {
    const result = await makeCompiler().compile(DEMO_INTENT, {
      ...BASE_CONTEXT,
      styleRef: { name: 'default', version: 'does-not-exist@999' },
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('STYLE_VERSION_MISMATCH');
  });

  it('-0 被规范化，序列化往返保持 deep equal', async () => {
    const artifact = ok(await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'negative-zero',
      children: [
        { id: 'line', type: 'path', points: [{ x: -0, y: 10 }, { x: 80, y: 10 }] },
      ],
    }, BASE_CONTEXT));
    const content = artifact.scene.elements[0]?.content;
    expect(content?.type).toBe('path');
    if (content?.type === 'path') {
      expect(Object.is(content.points[0]?.x, -0)).toBe(false);
    }
    expect(parseArtifact(JSON.stringify(artifact))).toEqual(artifact);
  });
});

describe('north star: trust boundaries', () => {
  it('畸形测量成功值不会让 compile reject', async () => {
    const measurements = {
      identity: () => ({ id: 'malformed-test', version: '1', fontFingerprint: 'test-font' }),
      measure: async () => ({ ok: true, value: null, diagnostics: [] }),
    } as unknown as ReturnType<typeof createFakeMeasurementProvider>;
    const compiler = compilerWith(createDefaultAlgorithmRegistrySet(), { measurements });
    let result: CompileResult | undefined;
    await expect((async () => {
      result = await compiler.compile({
        specVersion: '5',
        nodeId: 'bad-measurement',
        children: [{ id: 't', type: 'text', text: 'hello' }],
      }, BASE_CONTEXT);
    })()).resolves.toBeUndefined();
    expect(result?.ok).toBe(false);
    if (result !== undefined && !result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('MEASUREMENT_SNAPSHOT_INVALID');
    }
  });

  it('数字 asset snapshot hash 被拒绝，编译器不产出自校验失败的产物', async () => {
    const assets = {
      prepare: async () => ({
        ok: true,
        value: {
          hash: 1,
          requestedIds: ['logo'],
          assets: {
            logo: { assetId: 'logo', mimeType: 'image/png', hash: 'h', status: 'ready', intrinsicSize: { width: 10, height: 10 } },
          },
        },
        diagnostics: [],
      }),
    } as unknown as ReturnType<typeof createFakeAssetProvider>;
    const compiler = compilerWith(createDefaultAlgorithmRegistrySet(), { assets });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'bad-asset',
      children: [{ id: 'logo', type: 'image', asset: 'logo' }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('ASSET_SNAPSHOT_INVALID');
    expect('artifact' in result).toBe(false);
  });

  it('Artifact 解析器拒绝 children、缺失 provenance 和分数帧', async () => {
    const artifact = ok(await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT));
    const base = JSON.parse(JSON.stringify(artifact)) as Record<string, unknown>;

    expect(() => parseArtifact(JSON.stringify({ ...base, children: [] }))).toThrow(/Unknown field/u);

    const missing = JSON.parse(JSON.stringify(base)) as { provenance: Record<string, unknown> };
    delete missing.provenance.nodeDefinitionVersions;
    expect(() => parseArtifact(JSON.stringify(missing))).toThrow(/nodeDefinitionVersions/u);

    const fractional = JSON.parse(JSON.stringify(base)) as { boundary: { events: { enter: { start: number } } } };
    fractional.boundary.events.enter.start = 0.5;
    expect(() => parseArtifact(JSON.stringify(fractional))).toThrow(/integer/u);
  });

  it('Bundle 重算 boundaryHash，伪造身份被拒绝', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'parent',
      layout: { mode: 'free' },
      children: [{
        id: 'card',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: 'A' },
        frame: { x: 40, y: 40, width: 200, height: 120 },
      }],
    }, BASE_CONTEXT);
    const artifact = ok(result);
    expect(result.ok && result.children.length).toBe(1);
    const tampered = JSON.parse(JSON.stringify({ artifact, children: result.ok ? result.children : [] })) as {
      artifact: NodeArtifact;
    };
    tampered.artifact.scene.instances[0]!.boundaryHash = '0'.repeat(64);
    expect(validateBundle(tampered).map((item) => item.code)).toContain('ARTIFACT_BOUNDARY_HASH_MISMATCH');
    expect(() => parseBundle(JSON.stringify(tampered))).toThrow(/boundary hash/u);
  });

  it('编译器产物通过自身完整校验', async () => {
    const artifact = ok(await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT));
    expect(validateArtifact(artifact)).toEqual([]);
  });
});

describe('north star: capability propagation', () => {
  it('自定义 Relation 的能力进入 Artifact requirements', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const custom: RelationResolver = (input) => {
      const from = input.elements.find((element) => element.id === input.relation.from.ref);
      const to = input.elements.find((element) => element.id === input.relation.to.ref);
      if (!from || !to) throw new Error('missing endpoint');
      const points = [
        { x: from.frame.x + from.frame.width, y: from.frame.y + from.frame.height / 2 },
        { x: to.frame.x, y: to.frame.y + to.frame.height / 2 },
      ];
      return {
        ok: true,
        value: {
          path: { points },
          fromAnchor: 'right',
          toAnchor: 'left',
          length: Math.abs(points[0]!.x - points[1]!.x),
          bbox: {
            x: Math.min(points[0]!.x, points[1]!.x),
            y: points[0]!.y,
            width: Math.abs(points[0]!.x - points[1]!.x),
            height: 0,
          },
          capabilities: ['svg-path', 'video-frame-sampling'],
        },
        diagnostics: [],
      };
    };
    algorithms.relation.register('connect', 'v2', custom, registrationMetadata('relation', 'connect'));
    algorithms.defineSet({
      version: 'audit@relation',
      selections: {
        layout: { 'flow-overlay': 'v1' },
        relation: { connect: 'v2' },
        temporal: { 'timeline-dag': 'v1' },
        motion: { 'fade-in': 'v1', draw: 'v1' },
        style: { default: '1' },
      },
    });
    const compiler = compilerWith(algorithms);
    const artifact = ok(await compiler.compile({
      specVersion: '5',
      nodeId: 'capability',
      children: [{ id: 'a', type: 'rect' }, { id: 'b', type: 'rect' }],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } }],
    }, { ...BASE_CONTEXT, algorithmSetVersion: 'audit@relation' }));
    expect(artifact.requirements).toContain('video-frame-sampling');
  });
});

describe('north star: layering helpers', () => {
  it('连接解析器仍然可以从 algorithms 入口创建', () => {
    expect(typeof createConnectResolver).toBe('function');
    expect(typeof createTimelineDagResolver).toBe('function');
    expect(typeof createDefaultStyleExpander).toBe('function');
    expect(typeof freeformDefinition).toBe('function');
  });
});
