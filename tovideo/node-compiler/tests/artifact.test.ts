import { describe, expect, it } from 'vitest';

import {
  ArtifactError,
  artifactHash,
  boundaryHash,
  parseArtifact,
  parseBundle,
  serializeArtifact,
  serializeBundle,
  validateArtifact,
  validateBundle,
  type ArtifactBundle,
} from '../src/artifacts.js';
import { JsonSafetyError, type NodeArtifact } from '../src/index.js';
import { FAKE_MEASUREMENT_IDENTITY } from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function demoArtifact(): Promise<NodeArtifact> {
  const compiler = makeCompiler();
  const result = await compiler.compile(DEMO_INTENT, BASE_CONTEXT);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
  return result.artifact;
}

describe('artifact: serialization and protocol', () => {
  it('通过真实 JSON 往返保持 deep equal', async () => {
    const artifact = await demoArtifact();
    const json = JSON.parse(JSON.stringify(artifact)) as unknown;
    expect(json).toEqual(artifact);
    expect(parseArtifact(serializeArtifact(artifact))).toEqual(artifact);
    expect(artifactHash(parseArtifact(serializeArtifact(artifact)))).toBe(artifactHash(artifact));
  });

  it('validateArtifact 接受自产 Artifact 且无诊断', async () => {
    const artifact = await demoArtifact();
    expect(validateArtifact(artifact)).toEqual([]);
  });

  it('text reveal presets compile to valid opacity tracks, never element progress', async () => {
    for (const preset of ['typewriter', 'word-reveal'] as const) {
      const result = await makeCompiler().compile({
        specVersion: '5',
        nodeId: `reveal-${preset}`,
        layout: { mode: 'free' },
        children: [{ id: 'txt', type: 'text', text: '逐字或逐词显示', textStyle: 'body', frame: { x: 40, y: 40, width: 400, height: 60 } }],
        motions: [{ id: 'in', preset, target: 'txt' }],
        timeline: { end: 30 },
      }, BASE_CONTEXT);
      expect(result.ok).toBe(true);
      if (!result.ok) continue;
      expect(result.artifact.motion.tracks.map((track) => track.target)).toEqual(['txt.opacity']);
      expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
    }
  });

  it('boundary 公开根视口、根锚点与根 enter 事件', async () => {
    const artifact = await demoArtifact();
    expect(artifact.boundary.bounds).toEqual({ x: 0, y: 0, width: 960, height: 540 });
    expect(artifact.boundary.anchors.right).toEqual({ x: 960, y: 270 });
    expect(artifact.boundary.anchors.center).toEqual({ x: 480, y: 270 });
    expect(artifact.boundary.events).toEqual({ enter: { start: 0, end: 12 } });
    expect(artifact.boundary.frameDomain.frameCount).toBe(artifact.temporal.frameCount);
    expect(artifact.boundary.frameDomain.frameRate).toEqual(artifact.temporal.frameRate);
  });

  it('requirements 由场景推导且去重', async () => {
    const artifact = await demoArtifact();
    expect(artifact.requirements).toContain('rect');
    expect(artifact.requirements).toContain('text');
    expect(artifact.requirements).toContain('text-metrics');
    expect(artifact.requirements).toContain('svg-path');
    expect(artifact.requirements).toContain('stroke-draw');
    expect(new Set(artifact.requirements).size).toBe(artifact.requirements.length);
  });

  it('provenance 记录版本与哈希证据', async () => {
    const artifact = await demoArtifact();
    expect(artifact.provenance.intentSpecVersion).toBe('5');
    expect(artifact.provenance.nodeDefinitionVersions).toEqual({ freeform: '1' });
    expect(artifact.provenance.algorithmSetVersion).toBe('studio-default@4');
    expect(artifact.provenance.styleVersion).toBe('default@1');
    expect(artifact.provenance.contextHash).toMatch(/^[0-9a-f]{64}$/);
    expect(artifact.provenance.assetSnapshotHash).toMatch(/^[0-9a-f]{64}$/);
    expect(artifact.provenance.measurement).toEqual(FAKE_MEASUREMENT_IDENTITY);
  });

  it('v4 protocol: scene background and explicit linear easing', async () => {
    const artifact = await demoArtifact();
    expect(artifact.scene.style.background).toBe('#ffffff');
    expect(artifact.motion.tracks.length).toBeGreaterThan(0);
    expect(artifact.motion.tracks.every((track) => track.easing === 'linear')).toBe(true);
  });

  it('v4 parser rejects missing measurement provenance and bad motion targets', async () => {
    const artifact = await demoArtifact();
    const base = JSON.parse(serializeArtifact(artifact)) as Record<string, unknown>;

    const missingMeasurement = JSON.parse(JSON.stringify(base)) as { provenance: Record<string, unknown> };
    delete missingMeasurement.provenance.measurement;
    expect(validateArtifact(missingMeasurement).map((item) => item.path))
      .toContain('$.provenance.measurement');

    const missingEasing = JSON.parse(JSON.stringify(base)) as { motion: { tracks: Array<Record<string, unknown>> } };
    delete missingEasing.motion.tracks[0]!.easing;
    expect(validateArtifact(missingEasing).map((item) => item.path))
      .toContain('$.motion.tracks[0].easing');

    const unknownEasing = JSON.parse(JSON.stringify(base)) as { motion: { tracks: Array<Record<string, unknown>> } };
    unknownEasing.motion.tracks[0]!.easing = 'springy';
    expect(validateArtifact(unknownEasing).map((item) => item.code)).toContain('ARTIFACT_INVALID');

    const ghost = JSON.parse(JSON.stringify(base)) as { motion: { tracks: Array<Record<string, unknown>> } };
    ghost.motion.tracks[0]!.target = 'ghost.opacity';
    expect(validateArtifact(ghost).map((item) => item.code)).toContain('ARTIFACT_MOTION_TARGET_MISSING');

    const badSuffix = JSON.parse(JSON.stringify(base)) as { motion: { tracks: Array<Record<string, unknown>> } };
    badSuffix.motion.tracks[0]!.target = 'card-a.bogus';
    expect(validateArtifact(badSuffix).map((item) => item.code)).toContain('ARTIFACT_MOTION_TARGET_INVALID');

    const progressOnElement = JSON.parse(JSON.stringify(base)) as { motion: { tracks: Array<Record<string, unknown>> } };
    progressOnElement.motion.tracks[0]!.target = 'card-a.progress';
    expect(validateArtifact(progressOnElement).map((item) => item.code)).toContain('ARTIFACT_MOTION_TARGET_MISSING');
  });

  it('拒绝不支持的协议版本和坏 JSON', async () => {
    const artifact = await demoArtifact();
    const wrongVersion = JSON.stringify({ ...artifact, protocolVersion: '99' });
    expect(() => parseArtifact(wrongVersion)).toThrow(ArtifactError);
    expect(() => parseArtifact('{ not json')).toThrow(/INVALID_JSON|valid JSON/);
  });

  it('序列化前拒绝 NaN 等不可移植值', async () => {
    const artifact = await demoArtifact();
    const corrupted = {
      ...artifact,
      scene: { ...artifact.scene, bounds: { ...artifact.scene.bounds, x: Number.NaN } },
    };
    expect(() => serializeArtifact(corrupted)).toThrow(JsonSafetyError);
  });
});

describe('artifact: bundle publication', () => {
  it('叶子 Artifact 作为空 bundle 序列化往返保持 deep equal', async () => {
    const artifact = await demoArtifact();
    const bundle: ArtifactBundle = { artifact, children: [] };
    expect(validateBundle(bundle)).toEqual([]);
    const restored = parseBundle(serializeBundle(bundle));
    expect(restored).toEqual(bundle);
    expect(artifactHash(restored.artifact)).toBe(artifactHash(artifact));
  });

  it('boundaryHash 对同一公开边界稳定，对边界变化敏感', async () => {
    const artifact = await demoArtifact();
    const hash = boundaryHash(artifact.boundary);
    expect(hash).toMatch(/^[0-9a-f]{64}$/);
    expect(boundaryHash(parseBundle(serializeBundle({ artifact, children: [] })).artifact.boundary)).toBe(hash);

    const movedBoundary = {
      ...artifact.boundary,
      anchors: { ...artifact.boundary.anchors, left: { x: 4, y: 270 } },
    };
    expect(boundaryHash(movedBoundary)).not.toBe(hash);
  });

  it('bundle 拒绝坏 JSON', () => {
    expect(() => parseBundle('{ not json')).toThrow(ArtifactError);
  });
});

describe('artifact: transform motion ABI', () => {
  function withTransformTrack(artifact: NodeArtifact, target: string, keys: Array<[number, number]>): NodeArtifact {
    const copy = JSON.parse(JSON.stringify(artifact)) as NodeArtifact;
    copy.motion.tracks.push({
      target,
      keys: keys.map(([frame, value]) => ({ frame, value })),
      before: 'hold',
      after: 'hold',
      easing: 'linear',
    });
    return copy;
  }

  it('接受闭集 transform track 并保持 JSON 往返', async () => {
    const artifact = await demoArtifact();
    const transformed = withTransformTrack(artifact, 'card-a.translateX', [[0, 0], [12, 20], [24, 0]]);
    expect(validateArtifact(transformed)).toEqual([]);
    expect(parseArtifact(serializeArtifact(transformed))).toEqual(transformed);
  });

  it('拒绝未知 motion property', async () => {
    const artifact = await demoArtifact();
    const corrupted = withTransformTrack(artifact, 'card-a.skewY', [[0, 0], [12, 3]]);
    const codes = validateArtifact(corrupted).map((item) => item.code);
    expect(codes).toContain('ARTIFACT_MOTION_TARGET_INVALID');
  });

  it('拒绝非正 scale', async () => {
    const artifact = await demoArtifact();
    for (const target of ['card-a.scaleX', 'card-a.scaleY']) {
      const corrupted = withTransformTrack(artifact, target, [[0, 0], [12, 1]]);
      expect(validateArtifact(corrupted).map((item) => item.code)).toContain('ARTIFACT_MOTION_INVALID');
    }
  });

  it('拒绝未知 target 与 relation 上的 transform', async () => {
    const artifact = await demoArtifact();
    const ghost = withTransformTrack(artifact, 'ghost.rotation', [[0, 0], [12, 3]]);
    expect(validateArtifact(ghost).map((item) => item.code)).toContain('ARTIFACT_MOTION_TARGET_MISSING');
    const relation = withTransformTrack(artifact, 'flow.translateX', [[0, 0], [12, 3]]);
    expect(validateArtifact(relation).map((item) => item.code)).toContain('ARTIFACT_MOTION_TARGET_INVALID');
  });

  it('拒绝字符串/NaN 等非数值', async () => {
    const artifact = await demoArtifact();
    const corrupted = withTransformTrack(artifact, 'card-a.rotation', [[0, 0]]);
    (corrupted.motion.tracks[corrupted.motion.tracks.length - 1] as unknown as {
      keys: Array<{ frame: number; value: unknown }>;
    }).keys[0]!.value = 'fast';
    expect(validateArtifact(corrupted).length).toBeGreaterThan(0);

    const nan = withTransformTrack(artifact, 'card-a.rotation', [[0, 0], [12, 1]]);
    (nan.motion.tracks[nan.motion.tracks.length - 1] as unknown as {
      keys: Array<{ frame: number; value: number }>;
    }).keys[1]!.value = Number.NaN;
    expect(validateArtifact(nan).length).toBeGreaterThan(0);
  });
});
