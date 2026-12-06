import { createHash } from 'node:crypto';

import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from '../src/index.js';
import { parseBundle } from '../src/artifact/snapshot.js';
import { bundleHash } from '../src/artifact/snapshot.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { buildNodePackage } from '../scripts/lib/node-package.js';
import { buildConsumerVectorSet } from '../scripts/lib/consumer-vectors.js';
import type { ArtifactBundle } from '../src/contract/artifact.js';

/**
 * Task 21: content-addressed NodePackage + semantic consumer vectors.
 * Hard contract = semantics (tracks/state/progress); pixels are not exported.
 */

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 11,
} as const;

async function compileBundle(): Promise<ArtifactBundle> {
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider({
        assets: { logo: { mimeType: 'image/svg+xml', intrinsicSize: { width: 120, height: 120 } } },
      }),
      measurements: createFakeMeasurementProvider(),
    },
  });
  const result = await compiler.compile({
    specVersion: '6',
    nodeId: 'pkg-demo',
    layout: { mode: 'free', padding: 0 },
    children: [
      {
        id: 'card-a',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: 'Card' },
        frame: { x: 40, y: 40, width: 400, height: 200 },
      },
      {
        id: 'label',
        type: 'text',
        text: 'Package',
        textStyle: 'title',
        frame: { x: 40, y: 300, width: 400, height: 60 },
      },
      {
        id: 'logo',
        type: 'image',
        asset: 'logo',
        frame: { x: 700, y: 40, width: 120, height: 120 },
      },
    ],
    relations: [{
      id: 'link',
      type: 'connect',
      from: { ref: 'card-a', anchor: 'bottom' },
      to: { ref: 'label', anchor: 'top' },
    }],
    motions: [{ id: 'fade', preset: 'fade-in', target: 'label' }],
    timeline: { end: 90 },
  }, CONTEXT);
  if (!result.ok) throw new Error(`compile failed: ${result.errors.map((item) => item.code).join(', ')}`);
  return { artifact: result.artifact, children: result.children };
}

describe('node package export', () => {
  it('separates semantic bundle identity from raw bytes and collects assets/fonts', async () => {
    const bundle = await compileBundle();
    const pkg = buildNodePackage({ bundle, workspace: 'ws-demo' });
    const bytesSha = createHash('sha256').update(pkg.bundleText, 'utf8').digest('hex');
    expect(pkg.bundleHash).toBe(bundleHash(bundle));
    expect(pkg.bundleBytesSha256).toBe(bytesSha);
    expect(pkg.manifest.manifestVersion).toBe('1');
    expect(pkg.manifest.consumerProfile).toBe('reference-svg-v9@1');
    expect(pkg.manifest.artifactProtocol).toBe('9');
    expect(pkg.manifest.bundleKey).toBe(`video/ws-demo/nodes/${pkg.bundleHash}.bundle.json`);
    expect(pkg.manifest.manifestKey).toBe(`video/ws-demo/nodes/${pkg.bundleHash}.manifest.json`);
    expect(pkg.manifest.nodeId).toBe('pkg-demo');
    expect(pkg.manifest.frameCount).toBe(90);
    expect(pkg.manifest.viewport).toEqual({ width: 960, height: 540 });
    expect(pkg.manifest.assets).toEqual([
      { assetId: 'logo', mimeType: 'image/svg+xml', hash: expect.stringMatching(/^[0-9a-f]{64}$/u) },
    ]);
    expect(pkg.manifest.fontFamilies.length).toBeGreaterThan(0);
    expect(pkg.manifest.anchors).toEqual(expect.arrayContaining(['center', 'left', 'right']));
    expect(pkg.manifest.events.enter).toEqual({ start: 0, end: expect.any(Number) });
    expect(JSON.parse(JSON.stringify(pkg.manifest))).toEqual(pkg.manifest);
  });

  it('round-trips the written bundle through the public parser unchanged', async () => {
    const bundle = await compileBundle();
    const pkg = buildNodePackage({ bundle, workspace: 'ws-demo' });
    expect(parseBundle(pkg.bundleText)).toEqual(bundle);
  });

  // Delivery audit R-05 (beat-lock declaration), corrected by the free-scene
  // package-parity failure: the key is written only for a declared loop. An
  // ordinary package keeps the exact manifest bytes it had before the field
  // existed, so the reference builder and its copies stay byte-identical.
  it('writes beatLocked only when the Definition declared a beat-locked loop', async () => {
    const bundle = await compileBundle();
    const ordinary = buildNodePackage({ bundle, workspace: 'ws-demo' });
    expect('beatLocked' in ordinary.manifest).toBe(false);
    expect(ordinary.manifestText).not.toContain('beatLocked');
    const declared = buildNodePackage({ bundle, workspace: 'ws-demo', beatLocked: true });
    expect(declared.manifest.beatLocked).toBe(true);
    expect(JSON.parse(declared.manifestText).beatLocked).toBe(true);
    // The declaration changes the manifest only: identity is the bundle's.
    expect(declared.bundleHash).toBe(ordinary.bundleHash);
    expect(declared.bundleBytesSha256).toBe(ordinary.bundleBytesSha256);
  });

  it('rejects workspace ids that could escape the storage prefix', () => {
    expect(() => buildNodePackage({ bundle: { artifact: {} as never, children: [] }, workspace: '../evil' })).toThrow(/invalid workspace/u);
  });
});

describe('consumer semantic vectors', () => {
  it('samples every track, element state and relation progress per selected frame', async () => {
    const bundle = await compileBundle();
    const set = buildConsumerVectorSet(bundle);
    expect(set.bundleHash).toBe(bundleHash(bundle));
    expect(set.artifactProtocol).toBe('9');
    expect(set.frameCount).toBe(90);
    expect(set.frames[0]).toBe(0);
    expect(set.frames).toContain(89);
    expect(set.vectors).toHaveLength(set.frames.length);

    for (const vector of set.vectors) {
      expect(vector.tracks).toHaveLength(bundle.artifact.motion.tracks.length);
      expect(vector.elements.map((element) => element.id)).toEqual(
        bundle.artifact.scene.elements.map((element) => element.id),
      );
      expect(vector.instances).toHaveLength(bundle.artifact.scene.instances.length);
      expect(vector.relations).toHaveLength(bundle.artifact.scene.relations.length);
    }

    const first = set.vectors.find((vector) => vector.frame === 0);
    expect(first?.elements.find((element) => element.id === 'label')?.opacity).toBe(0);
    const last = set.vectors.find((vector) => vector.frame === 89);
    expect(last?.elements.find((element) => element.id === 'label')?.opacity).toBe(1);
    expect(last?.relations[0]?.progress).toBe(1);
    expect(last?.instances[0]?.childIndex).toBe(0);
  });

  it('exports deterministically', async () => {
    const bundle = await compileBundle();
    const first = buildConsumerVectorSet(bundle);
    const second = buildConsumerVectorSet(bundle);
    expect(second.vectorSetHash).toBe(first.vectorSetHash);
    expect(second.vectors).toEqual(first.vectors);
    expect(JSON.parse(JSON.stringify(first))).toEqual(first);
  });
});
