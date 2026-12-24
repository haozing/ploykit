import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { describe, expect, it } from 'vitest';

import {
  clampMotionTrack,
  createNodeCompiler,
  framesToSeconds,
  RationalError,
} from '../src/index.js';
import {
  capabilitySet,
  checkAnimationBackendContract,
} from '../src/spi/index.js';
import { roughPolyline } from '../src/algorithms.js';
import { pathDistance, segmentDistance } from '../src/solver/geometry/segments.js';
import { createFileArtifactStore, artifactHash } from '../src/artifacts.js';
import { createFakeAssetProvider, createFakeAnimationBackend } from '../src/testing.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

describe('wave2 remediation: temporal solver', () => {
  it('resolves a long window chain declared in reverse order without stack overflow', async () => {
    const count = 300;
    const windows = [];
    windows.push({ id: 'w0', from: 0, for: { frames: 1 } });
    for (let index = 1; index < count; index += 1) {
      windows.push({ id: `w${index}`, from: `w${index - 1}.end`, for: { frames: 1 } });
    }
    windows.reverse();
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'chain',
      layout: { mode: 'free' },
      children: [{ id: 'box', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
      timeline: { windows, end: count + 5 },
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
  });

  it('accepts bare window references in temporal positions', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'bare',
      layout: { mode: 'free' },
      children: [{ id: 'box', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
      timeline: {
        windows: [
          { id: 'intro', from: 0, for: { frames: 10 } },
          { id: 'second', from: 'intro', for: { frames: 5 } },
        ],
        end: 30,
      },
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
  });

  it('rejects duplicate timeline extents with DUPLICATE_TEMPORAL_ID', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'dup-ext',
      layout: { mode: 'free' },
      children: [{ id: 'box', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
      timeline: {
        extents: [
          { id: 'e1', frameCount: 10, frameRate: { numerator: 30, denominator: 1 } },
          { id: 'e1', frameCount: 99, frameRate: { numerator: 30, denominator: 1 } },
        ],
        end: 30,
      },
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('DUPLICATE_TEMPORAL_ID');
  });

  it('framesToSeconds validates frameRate instead of throwing RangeError', () => {
    expect(() => framesToSeconds(10, { numerator: 1.5, denominator: 1 })).toThrow(RationalError);
    expect(() => framesToSeconds(10, { numerator: -30, denominator: 1 })).toThrow(RationalError);
  });
});

describe('wave2 remediation: geometry and motion helpers', () => {
  it('roughPolyline refuses NaN/Infinity parameters without looping', () => {
    const points = [{ x: 0, y: 0 }, { x: 10, y: 0 }];
    expect(roughPolyline(points, { seed: 1, amplitude: 1, segments: Infinity })).toEqual(points);
    expect(roughPolyline(points, { seed: 1, amplitude: Number.NaN, segments: 2 })).toEqual(points);
  });

  it('segment distance fails closed on overflowed coordinates', () => {
    const a = { x: 0, y: 0 };
    const b = { x: 1e155, y: 0 };
    const c = { x: 1e155, y: 1e150 };
    const d = { x: 1.5e155, y: 1e150 };
    expect(Number.isFinite(segmentDistance(a, b, c, d))).toBe(true);
    expect(pathDistance([a, b], [c, d])).toBeGreaterThan(0);
    // Collinear containment at huge coordinates must still be detected.
    expect(pathDistance(
      [{ x: 0, y: 0 }, { x: 2e200, y: 2e200 }],
      [{ x: 5e199, y: 5e199 }, { x: 1.5e200, y: 1.5e200 }],
    )).toBe(0);
  });

  it('clampMotionTrack merges both clamped keys with later value winning', () => {
    const track = clampMotionTrack({
      target: 'a.opacity',
      easing: 'linear',
      before: 'hold',
      after: 'hold',
      keys: [{ frame: -2, value: 0.2 }, { frame: 0, value: 0.9 }],
    }, 10);
    expect(track.keys).toEqual([{ frame: 0, value: 0.9 }]);
  });
});

describe('wave2 remediation: contract hardening', () => {
  it('capabilitySet keeps required and optional disjoint', () => {
    const set = capabilitySet(['text', 'rect'], ['rect', 'svg-path']);
    expect(set.required).toEqual(['text', 'rect']);
    expect(set.optional).toEqual(['svg-path']);
  });

  it('FakeAssetProvider cache key separates ids containing commas', async () => {
    const provider = createFakeAssetProvider({
      assets: {
        a: { mimeType: 'image/png' },
        b: { mimeType: 'image/png' },
        'a,b': { mimeType: 'image/png' },
      },
    });
    const first = await provider.prepare({ assetIds: ['a', 'b'] });
    const second = await provider.prepare({ assetIds: ['a,b'] });
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(second.value.requestedIds).toEqual(['a,b']);
    expect(Object.keys(second.value.assets)).toEqual(['a,b']);
  });

  it('contract suite converts a throwing capabilities() into diagnostics', async () => {
    const result = await checkAnimationBackendContract({
      capabilities() {
        throw new Error('boom');
      },
      createSession() {
        throw new Error('should not be called');
      },
    }, { temporal: { frameCount: 10 } } as never);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SPI_CAPABILITIES_INVALID');
  });

  it('file store replaces a corrupted content-addressed target instead of reporting success', async () => {
    const compiler = makeCompiler();
    const compiled = await compiler.compile({
      specVersion: '5',
      nodeId: 'store',
      layout: { mode: 'free' },
      children: [{ id: 'box', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
    }, BASE_CONTEXT);
    expect(compiled.ok).toBe(true);
    if (!compiled.ok) return;
    const directory = await mkdtemp(join(tmpdir(), 'store-corrupt-'));
    try {
      const store = createFileArtifactStore({ directory });
      const id = artifactHash(compiled.artifact);
      await writeFile(join(directory, `${id}.json`), 'not json', 'utf8');
      await store.save(compiled.artifact);
      await expect(store.load(id)).resolves.toEqual(compiled.artifact);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  it('compile rejects prototype style names with STYLE_NOT_REGISTERED', async () => {
    const result = await createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: (await import('../src/testing.js')).createFakeMeasurementProvider(),
      },
    }).compile({
      specVersion: '5',
      nodeId: 'proto',
      style: 'constructor',
      layout: { mode: 'free' },
      children: [{ id: 'box', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('STYLE_NOT_REGISTERED');
  });

  it('fake animation backend rejects seeking at frameCount', () => {
    const backend = createFakeAnimationBackend();
    const session = backend.createSession({
      artifact: {
        motion: { tracks: [] },
        temporal: { frameCount: 10 },
      },
    } as never);
    expect(() => session.seek(10)).toThrow();
  });
});
