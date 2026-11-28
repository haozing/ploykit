import { createHash } from 'node:crypto';

import { createNodeCompiler } from 'semantic-node-compiler';
import { createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { describe, expect, it, vi } from 'vitest';

import { createInlineSvgAssets } from '../src/assets.js';

/**
 * "Reads no file" is proven by counting calls into the file-system module.
 * The `node:` built-ins' exports cannot be redefined with `vi.spyOn`, so the
 * module is replaced with a proxy that forwards everything and records each
 * call. The provider module imports `node:crypto` only, so the count taken
 * around its own calls must stay at zero.
 */
const fsCalls: string[] = [];
vi.mock('node:fs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('node:fs')>();
  return new Proxy(actual, {
    get(target, property, receiver) {
      const value = Reflect.get(target, property, receiver);
      if (typeof value !== 'function') return value;
      return (...args: unknown[]) => {
        fsCalls.push(String(property));
        return value.apply(target, args);
      };
    },
  });
});

/**
 * The inline asset provider, exercised against the real compiler. It needs
 * no sanitizer: the SVG here is typed by hand. What is pinned is the contract
 * the compiler holds a provider to (`context/assets.ts` in node-compiler):
 * the snapshot echoes the requested ids, every requested id has a record, and
 * the published hash is `sha256:<hex>`.
 */

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><rect width="1280" height="540" fill="#123456"/></svg>';
const HASH = createHash('sha256').update(SVG, 'utf8').digest('hex');
const SIZE = { width: 1280, height: 540 };

function assets() {
  return createInlineSvgAssets({ assetId: 'scene-svg', svg: SVG, assetHash: HASH, intrinsicSize: SIZE });
}

async function compileWith(provider: ReturnType<typeof assets>['provider'], assetId = 'scene-svg') {
  const compiler = createNodeCompiler({
    services: { assets: provider, measurements: createFakeMeasurementProvider() },
  });
  return compiler.compile(
    {
      specVersion: '5',
      nodeId: 'inline-asset',
      layout: { mode: 'free', padding: 0 },
      children: [{ id: 'scene', type: 'image', asset: assetId, fit: 'contain', role: 'data', frame: { x: 0, y: 0, width: 1280, height: 540 } }],
      timeline: { windows: [{ id: 'complete', from: 0, until: 30 }], end: 30 },
    },
    {
      viewport: { width: 1280, height: 540 },
      frameRate: { numerator: 30, denominator: 1 },
      styleRef: { name: 'default', version: '1' },
      algorithmSetVersion: 'studio-default@4',
      seed: 0,
    },
  );
}

describe('createInlineSvgAssets: the bytes', () => {
  it('refuses a declared hash that does not match the bytes', () => {
    // The hash is the name the asset is stored under on the host. A mismatch
    // would file one document under another document's name.
    const wrong = HASH.slice(0, 62) + (HASH.endsWith('00') ? '11' : '00');
    expect(() => createInlineSvgAssets({ assetId: 'a', svg: SVG, assetHash: wrong, intrinsicSize: SIZE }))
      .toThrow(/does not match the svg bytes/u);
  });

  it('resolves to a base64 data URI of exactly the SVG, without touching the file system', async () => {
    // A "zero calls" assertion only means something if the counter works, so
    // first make one real call through the mocked module and see it recorded.
    const fs = await import('node:fs');
    const controlStart = fsCalls.length;
    fs.readFileSync(new URL(import.meta.url), 'utf8');
    const control = fsCalls.slice(controlStart);
    expect(control).toContain('readFileSync');

    const before = fsCalls.length;
    const created = createInlineSvgAssets({ assetId: 'scene-svg', svg: SVG, assetHash: HASH, intrinsicSize: SIZE });
    const uri = created.resolveAsset('scene-svg');
    await created.provider.prepare({ assetIds: ['scene-svg'] });
    expect(uri).toBeDefined();
    expect(uri?.startsWith('data:image/svg+xml;base64,')).toBe(true);
    const decoded = Buffer.from(uri?.slice('data:image/svg+xml;base64,'.length) ?? '', 'base64').toString('utf8');
    expect(decoded).toBe(SVG);
    expect(fsCalls.slice(before)).toEqual([]);
  });

  it('resolves only its own asset id', () => {
    expect(assets().resolveAsset('other')).toBeUndefined();
  });

  it('publishes the hash in the asset format the compiler and host expect', async () => {
    const prepared = await assets().provider.prepare({ assetIds: ['scene-svg'] });
    expect(prepared.ok).toBe(true);
    if (!prepared.ok) return;
    const record = prepared.value.assets['scene-svg'];
    expect(record).toEqual({
      assetId: 'scene-svg',
      mimeType: 'image/svg+xml',
      hash: `sha256:${HASH}`,
      status: 'ready',
      intrinsicSize: SIZE,
    });
  });
});

describe('createInlineSvgAssets: the compiler contract', () => {
  it('compiles a single-image node and publishes the hash in the artifact', async () => {
    const result = await compileWith(assets().provider);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.assets).toEqual([
      { assetId: 'scene-svg', mimeType: 'image/svg+xml', hash: `sha256:${HASH}`, intrinsicSize: SIZE },
    ]);
    expect(result.diagnostics.filter((item) => item.severity === 'error')).toEqual([]);
  });

  it('echoes the requested ids, sorted and de-duplicated', async () => {
    const prepared = await assets().provider.prepare({ assetIds: ['scene-svg', 'scene-svg'] });
    expect(prepared.ok && prepared.value.requestedIds).toEqual(['scene-svg']);
  });

  it('echoes a snapshotRef when the caller pins one', async () => {
    const prepared = await assets().provider.prepare({ assetIds: ['scene-svg'], snapshotRef: 'pin-1' });
    expect(prepared.ok && prepared.value.snapshotRef).toBe('pin-1');
  });

  it('reports an asset it does not hold as failed instead of aliasing it', async () => {
    // If an intent ever named another id, the compile must fail loudly.
    const prepared = await assets().provider.prepare({ assetIds: ['not-the-scene'] });
    expect(prepared.ok && prepared.value.assets['not-the-scene']?.status).toBe('failed');
    const result = await compileWith(assets().provider, 'not-the-scene');
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('ASSET_UNAVAILABLE');
  });

  it('produces a fresh, equal snapshot on every prepare (no shared mutable state)', async () => {
    const first = await assets().provider.prepare({ assetIds: ['scene-svg'] });
    const second = await assets().provider.prepare({ assetIds: ['scene-svg'] });
    expect(second).toEqual(first);
    expect(second).not.toBe(first);
  });
});
