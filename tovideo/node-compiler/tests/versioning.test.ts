import { describe, expect, it } from 'vitest';

import {
  createTimelineDagResolver,
  RegistryError,
  type LegacyRelationSolveValue,
  type RelationSolveInput,
  type TemporalResolver,
} from '../src/algorithms.js';
import { artifactHash, createMemoryArtifactStore } from '../src/artifacts.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { createNodeCompiler, type NodeArtifact } from '../src/index.js';
import type { AlgorithmRegistrySet } from '../src/registry/algorithm-set.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT, registrationMetadata } from './helpers.js';

function arcResolver(input: RelationSolveInput): { ok: true; value: LegacyRelationSolveValue; diagnostics: [] } {
  const from = input.elements.find((element) => element.id === input.relation.from.ref);
  const to = input.elements.find((element) => element.id === input.relation.to.ref);
  if (!from || !to) throw new Error('missing endpoint');
  const points = [
    { x: from.frame.x + from.frame.width, y: from.frame.y + from.frame.height / 2 },
    { x: from.frame.x + from.frame.width, y: 40 },
    { x: to.frame.x, y: 40 },
    { x: to.frame.x, y: to.frame.y + to.frame.height / 2 },
  ];
  let length = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (!previous || !current) continue;
    length += Math.hypot(current.x - previous.x, current.y - previous.y);
  }
  const xs = points.map((point) => point.x);
  const ys = points.map((point) => point.y);
  const bbox = {
    x: Math.min(...xs),
    y: Math.min(...ys),
    width: Math.max(...xs) - Math.min(...xs),
    height: Math.max(...ys) - Math.min(...ys),
  };
  return {
    ok: true,
    value: { path: { points }, fromAnchor: 'right', toAnchor: 'left', length, bbox, capabilities: ['svg-path'] },
    diagnostics: [],
  };
}

function compilerFor(algorithms: AlgorithmRegistrySet) {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      algorithms,
    },
  });
}

async function compileWith(
  compiler: ReturnType<typeof compilerFor>,
  version: string,
): Promise<NodeArtifact> {
  const result = await compiler.compile(DEMO_INTENT, { ...BASE_CONTEXT, algorithmSetVersion: version });
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => `${item.code}@${item.path}`).join(', ')}`);
  return result.artifact;
}

function expSelections(overrides: Partial<import('../src/registry/algorithm-set.js').AlgorithmSelections> = {}) {
  return {
    layout: { 'flow-overlay': 'v1' },
    relation: { connect: 'v1' },
    temporal: { 'timeline-dag': 'v1' },
    motion: { 'fade-in': 'v1', draw: 'v1' },
    style: { default: '1', 'hand-drawn': 'v1' },
    ...overrides,
  };
}

describe('versioning: algorithm set upgrade', () => {
  it('新 Algorithm Set 通过新编译器生效，旧 Artifact 与快照保持不变', async () => {
    const v1Algorithms = createDefaultAlgorithmRegistrySet();
    const v1Compiler = compilerFor(v1Algorithms);
    const store = createMemoryArtifactStore();

    const before = await compileWith(v1Compiler, 'studio-default@4');
    const beforeHash = artifactHash(before);
    const snapshotId = await store.save(before);

    // A new compiler gets a new, explicitly versioned world. The v1 compiler
    // is sealed and can never observe this registration.
    const v2Algorithms = createDefaultAlgorithmRegistrySet();
    v2Algorithms.relation.register('connect', 'v2', arcResolver, registrationMetadata('relation', 'connect'));
    v2Algorithms.defineSet({ version: 'studio-default@exp', selections: expSelections({ relation: { connect: 'v2' } }) });
    const v2Compiler = compilerFor(v2Algorithms);

    const after = await compileWith(v2Compiler, 'studio-default@exp');
    expect(before.provenance.algorithmSetVersion).toBe('studio-default@4');
    expect(after.provenance.algorithmSetVersion).toBe('studio-default@exp');
    expect(before.scene.relations[0]?.path.points).toHaveLength(2);
    expect(after.scene.relations[0]?.path.points).toHaveLength(4);
    expect(after.scene.relations[0]?.path.points[1]).toEqual({ x: 400, y: 40 });

    // The old artifact is untouched, byte-for-byte.
    expect(artifactHash(before)).toBe(beforeHash);
    expect(await store.load(snapshotId)).toEqual(before);
  });

  it('同一 Intent 只切换 algorithmSetVersion 即可重放新算法', async () => {
    const v1Compiler = compilerFor(createDefaultAlgorithmRegistrySet());
    const v1 = await compileWith(v1Compiler, 'studio-default@4');

    const v2Algorithms = createDefaultAlgorithmRegistrySet();
    v2Algorithms.relation.register('connect', 'v2', arcResolver, registrationMetadata('relation', 'connect'));
    v2Algorithms.defineSet({ version: 'studio-default@exp', selections: expSelections({ relation: { connect: 'v2' } }) });
    const v2 = await compileWith(compilerFor(v2Algorithms), 'studio-default@exp');

    expect(v1.provenance.contextHash).not.toBe(v2.provenance.contextHash);
    expect(v2.provenance.styleVersion).toBe('default@1');
  });

  it('时间求解器同样通过注册表选择，升级 v2 生效', async () => {
    const base = await compileWith(compilerFor(createDefaultAlgorithmRegistrySet()), 'studio-default@4');

    const algorithms = createDefaultAlgorithmRegistrySet();
    const v1 = createTimelineDagResolver();
    const v2: TemporalResolver = (input) => {
      const result = v1(input);
      if (!result.ok) return result;
      return { ok: true, value: { ...result.value, frameCount: result.value.frameCount + 10 }, diagnostics: [] };
    };
    algorithms.temporal.register('timeline-dag', 'v2', v2, registrationMetadata('temporal', 'timeline-dag'));
    algorithms.defineSet({ version: 'studio-default@temporal', selections: expSelections({ temporal: { 'timeline-dag': 'v2' } }) });

    const upgraded = await compileWith(compilerFor(algorithms), 'studio-default@temporal');
    expect(upgraded.temporal.frameCount).toBe(base.temporal.frameCount + 10);
    expect(upgraded.boundary.frameDomain.frameCount).toBe(base.temporal.frameCount + 10);
    expect(upgraded.provenance.algorithmSetVersion).toBe('studio-default@temporal');
  });

  it('算法集缺少必需算法时返回诊断而不是抛异常', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    algorithms.defineSet({ version: 'incomplete@1', selections: expSelections({ relation: {} }) });
    const compiler = compilerFor(algorithms);
    const result = await compiler.compile(DEMO_INTENT, { ...BASE_CONTEXT, algorithmSetVersion: 'incomplete@1' });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('ALGORITHM_NOT_SELECTED');
    expect(result.errors[0]?.path).toBe('$.relations');
  });

  it('未定义的算法集与重复定义都有稳定错误', async () => {
    const compiler = compilerFor(createDefaultAlgorithmRegistrySet());
    const result = await compiler.compile(DEMO_INTENT, { ...BASE_CONTEXT, algorithmSetVersion: 'missing@1' });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('ALGORITHM_SET_NOT_FOUND');
    expect(result.errors[0]?.path).toBe('$.algorithmSetVersion');

    const algorithms = createDefaultAlgorithmRegistrySet();
    expect(() => algorithms.defineSet({
      version: 'studio-default@4',
      selections: expSelections(),
    })).toThrow(RegistryError);
  });

  it('请求的 Style 版本与 Set 选择不一致时是硬错误', async () => {
    const compiler = compilerFor(createDefaultAlgorithmRegistrySet());
    const result = await compiler.compile(DEMO_INTENT, {
      ...BASE_CONTEXT,
      styleRef: { name: 'default', version: 'does-not-exist@999' },
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('STYLE_VERSION_MISMATCH');
    expect(result.errors[0]?.path).toBe('$.styleRef.version');
  });
});
