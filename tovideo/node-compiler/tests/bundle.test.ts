import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeArtifact } from '../src/index.js';
import { ArtifactError, boundaryHash, bundleHash, parseBundle, serializeBundle, validateBundle, type ArtifactBundle } from '../src/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

function clone<T>(value: T): T {
  return structuredClone(value);
}

async function compositionBundle(): Promise<ArtifactBundle> {
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
  const result = await compiler.compile({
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
  }, { ...BASE_CONTEXT, viewport: { width: 960, height: 540 } });
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}:${item.path}`).join(', '));
  return { artifact: result.artifact, children: result.children };
}

/** Wraps a leaf artifact in `levels` nested bundles, each with one instance. */
function nest(leaf: NodeArtifact, levels: number): ArtifactBundle {
  let bundle: ArtifactBundle = { artifact: leaf, children: [] };
  for (let level = 1; level < levels; level += 1) {
    const parentArtifact: NodeArtifact = {
      ...leaf,
      nodeId: 'layer',
      scene: {
        ...leaf.scene,
        instances: [{
          id: bundle.artifact.nodeId,
          definition: { name: 'freeform', version: '1' },
          frame: { x: 0, y: 0, width: 10, height: 10 },
          frameOffset: 0,
          boundary: leaf.boundary,
          boundaryHash: boundaryHash(leaf.boundary),
        }],
      },
    };
    bundle = { artifact: parentArtifact, children: [bundle] };
  }
  return bundle;
}

describe('bundle: recursive publication', () => {
  it('bundle 序列化往返 deep equal', async () => {
    const bundle = await compositionBundle();
    expect(validateBundle(bundle)).toEqual([]);
    const restored = parseBundle(serializeBundle(bundle));
    expect(restored).toEqual(bundle);
    expect(restored.children).toHaveLength(2);
    expect(restored.children[0]?.artifact.nodeId).toBe('card-a');
  });

  it('子节点协议版本错误被递归拒绝', async () => {
    const broken = clone(await compositionBundle());
    const firstChild = broken.children[0];
    expect(firstChild).toBeDefined();
    if (!firstChild) return;
    firstChild.artifact.protocolVersion = '99';
    const diagnostics = validateBundle(broken);
    const versionError = diagnostics.find((item) => item.code === 'ARTIFACT_UNSUPPORTED_VERSION');
    expect(versionError?.path).toBe('$.children[0].artifact.protocolVersion');
    expect(() => parseBundle(serializeBundle(broken))).toThrow(ArtifactError);
  });

  it('children 数量与 scene.instances 不一致被拒绝', async () => {
    const broken = clone(await compositionBundle());
    broken.children.pop();
    const diagnostics = validateBundle(broken);
    expect(diagnostics.map((item) => item.code)).toContain('ARTIFACT_BUNDLE_INSTANCE_COUNT');
    expect(() => parseBundle(serializeBundle(broken))).toThrow(ArtifactError);
  });

  it('子 nodeId 与 instance id 不一致被拒绝', async () => {
    const broken = clone(await compositionBundle());
    const firstChild = broken.children[0];
    expect(firstChild).toBeDefined();
    if (!firstChild) return;
    firstChild.artifact.nodeId = 'ghost';
    const diagnostics = validateBundle(broken);
    const mismatch = diagnostics.find((item) => item.code === 'ARTIFACT_BUNDLE_INSTANCE_MISMATCH');
    expect(mismatch?.path).toBe('$.children[0]');
    expect(() => parseBundle(serializeBundle(broken))).toThrow(ArtifactError);
  });

  it('bundleHash 覆盖子 Artifact：只改子内容也会改变认证值', async () => {
    const first = await compositionBundle();
    const second = clone(first);
    const child = second.children[0]?.artifact;
    const title = child?.scene.elements.find((element) => element.id === 'title');
    expect(title?.content?.type).toBe('text');
    if (title?.content?.type === 'text') title.content = { ...title.content, text: '子内容已变' };
    expect(bundleHash(second)).not.toBe(bundleHash(first));
    // 父 Artifact 的身份不变，因此认证必须覆盖整棵 Bundle。
    expect(second.artifact).toEqual(first.artifact);
  });

  it('深度上限 16 层，第 17 层被拒绝', async () => {
    const bundle = await compositionBundle();
    const leaf = bundle.children[0]?.artifact;
    expect(leaf).toBeDefined();
    if (!leaf) return;

    const sixteen = nest(clone(leaf), 16);
    expect(validateBundle(sixteen).map((item) => item.code)).not.toContain('ARTIFACT_BUNDLE_TOO_DEEP');

    const seventeen = nest(clone(leaf), 17);
    expect(validateBundle(seventeen).map((item) => item.code)).toContain('ARTIFACT_BUNDLE_TOO_DEEP');
    expect(() => parseBundle(serializeBundle(seventeen))).toThrow(ArtifactError);
  });
});
