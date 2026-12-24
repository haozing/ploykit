import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { sanitizeSvg } from 'free-scene-sanitize';
import { describe, expect, it } from 'vitest';

import {
  FREE_SCENE_ASPECT_MISMATCH,
  FREE_SCENE_EMPTY,
  FREE_SCENE_FRAMES_INVALID,
  FREE_SCENE_FRAMERATE_INVALID,
  FREE_SCENE_INTERNAL,
  FREE_SCENE_MOTION_CLIPPED,
  FREE_SCENE_MOTION_INVALID,
  FREE_SCENE_NAME_INVALID,
  FREE_SCENE_TEXT_WARN,
  FREE_SCENE_VIEWBOX_INVALID,
  FREE_SCENE_VIEWPORT_INVALID,
  FREE_SCENE_WORKSPACE_INVALID,
  FREE_SCENE_SPEC_VERSION,
  freezeScene,
} from '../src/index.js';
import type { FreezeSceneInput, FreezeSceneResult, FrozenScene } from '../src/index.js';

/**
 * End to end: `freezeScene` over the real sanitizer, the real compiler, the
 * real measurement provider and the real packager. Nothing here is stubbed.
 */

const HEX_64 = /^[0-9a-f]{64}$/u;
const sha256 = (text: string): string => createHash('sha256').update(text, 'utf8').digest('hex');

/** A plain, legal scene: one background rect and two shapes. */
const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '<circle cx="200" cy="270" r="80" fill="#ffaa00"/>'
  + '</svg>';

function input(overrides: Partial<FreezeSceneInput> = {}): FreezeSceneInput {
  return { svg: SVG, name: 'demo-scene', viewport: { width: 1280, height: 540 }, ...overrides };
}

async function frozen(overrides: Partial<FreezeSceneInput> = {}): Promise<FrozenScene> {
  const result = await freezeScene(input(overrides));
  if (!result.ok) throw new Error(`expected a frozen scene, got ${JSON.stringify(result.errors)}`);
  return result.scene;
}

/** Shape of the serialized bundle, for assertions. Typed loosely: it is the package's output. */
interface Bundle {
  artifact: {
    nodeId: string;
    scene: {
      viewport: { width: number; height: number };
      elements: {
        id: string;
        role: string;
        frame: { x: number; y: number; width: number; height: number };
        content: { type: string; assetId?: string; fit?: string; intrinsic?: { width: number; height: number } };
      }[];
      instances: unknown[];
      relations: unknown[];
      motionEnvelope: { x: number; y: number; width: number; height: number };
    };
    temporal: { frameCount: number; frameRate: { numerator: number; denominator: number } };
    motion: { tracks: { target: string; keys: { frame: number; value: number }[] }[] };
    assets: { assetId: string; mimeType: string; hash: string }[];
    provenance: { measurement: { id: string; version: string; fontFingerprint: string } };
  };
  children: unknown[];
}

function bundleOf(scene: FrozenScene): Bundle {
  return JSON.parse(scene.package.bundleText) as Bundle;
}

/** Everything about a package that should be identical for an identical input. */
function identity(scene: FrozenScene): Record<string, string> {
  return {
    assetHash: scene.assetHash,
    bundleHash: scene.package.bundleHash,
    bundleBytesSha256: scene.package.bundleBytesSha256,
    manifestText: scene.package.manifestText,
    bundleText: scene.package.bundleText,
  };
}

describe('freezeScene: spec', () => {
  it('declares spec version 1', () => {
    expect(FREE_SCENE_SPEC_VERSION).toBe('1');
  });
});

describe('freezeScene: a normal freeze', () => {
  it('freezes a simple legal SVG', async () => {
    const result = await freezeScene(input());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const { scene } = result;

    // Identity: 64 lowercase hex, and really the hash of the bytes returned.
    expect(scene.assetHash).toMatch(HEX_64);
    expect(sha256(scene.svg)).toBe(scene.assetHash);

    expect(scene.mimeType).toBe('image/svg+xml');
    expect(scene.intrinsicSize).toEqual({ width: 1280, height: 540 });
    expect(scene.svg).toContain('viewBox="0 0 1280 540"');

    const manifest = scene.package.manifest as Record<string, unknown>;
    expect(manifest.viewport).toEqual({ width: 1280, height: 540 });
    // transparent: the scene is a layer that paints what its author drew.
    // (See package-parity.test.ts for why it is not "page".)
    expect(manifest.background).toBe('transparent');
    expect(manifest.nodeId).toBe('demo-scene');
    expect(manifest.frameCount).toBe(90);
    expect(manifest.frameRate).toEqual({ numerator: 30, denominator: 1 });

    // Exactly one image element, and nothing else in the scene.
    const bundle = bundleOf(scene);
    expect(bundle.artifact.scene.elements).toHaveLength(1);
    // The image covers the viewport exactly: origin at 0,0 and the viewport's
    // size, so nothing of the page shows around it and nothing is cropped.
    expect(bundle.artifact.scene.elements[0]?.frame).toEqual({ x: 0, y: 0, width: 1280, height: 540 });
    expect(bundle.artifact.scene.motionEnvelope).toEqual({ x: 0, y: 0, width: 1280, height: 540 });
    expect(bundle.artifact.scene.elements[0]).toMatchObject({
      id: 'scene',
      role: 'data',
      content: { type: 'image', assetId: 'scene-svg', fit: 'contain', intrinsic: { width: 1280, height: 540 } },
    });
    expect(bundle.artifact.scene.instances).toEqual([]);
    expect(bundle.artifact.scene.relations).toEqual([]);
    expect(bundle.children).toEqual([]);
    expect(bundle.artifact.motion.tracks).toHaveLength(0);
  });

  it('publishes the asset identity as sha256:<hex> in the manifest and the bundle', async () => {
    const scene = await frozen();
    const expected = { assetId: 'scene-svg', mimeType: 'image/svg+xml', hash: `sha256:${scene.assetHash}` };
    expect((scene.package.manifest as { assets: unknown[] }).assets).toEqual([expected]);
    expect(bundleOf(scene).artifact.assets).toEqual([{ ...expected, intrinsicSize: { width: 1280, height: 540 } }]);
  });

  it('returns the sanitizer statistics with the scene', async () => {
    const scene = await frozen();
    const direct = sanitizeSvg(SVG);
    expect(direct.ok && direct.stats).toEqual(scene.sanitize);
    // `bytes` is the size of the bytes that will be uploaded.
    expect(scene.sanitize.bytes).toBe(Buffer.byteLength(scene.svg, 'utf8'));
  });

  it('reports the measurement identity that is recorded in the bundle', async () => {
    const scene = await frozen();
    expect(scene.measurement).toEqual(bundleOf(scene).artifact.provenance.measurement);
  });

  // Why the fake provider: a frozen scene is one image and no text, so text
  // measurement is never used, but the provider identity IS recorded in the
  // bundle and therefore in bundleHash. With a real (resvg + system fonts)
  // provider the fontFingerprint is a hash of the compiling machine's font
  // directory, and the same drawing froze to DIFFERENT packages on machines
  // with different fonts. Freezing must be a function of the drawing alone.
  it('records a measurement identity that is the same on every machine', async () => {
    const scene = await frozen();
    expect(scene.measurement.id).toBe('fake-measurement');
    expect(scene.measurement.fontFingerprint).toBe('fake-font-metrics-v1');
  });

  it('returns package texts and nothing that could be a handle to a render or an upload', async () => {
    // What "it does not render or upload" means at this boundary: the result
    // is plain data. There is no file path, no URL and no stream in it.
    const scene = await frozen();
    expect(Object.keys(scene.package).sort()).toEqual(
      ['bundleBytesSha256', 'bundleHash', 'bundleText', 'manifest', 'manifestText'],
    );
    const serialized = JSON.stringify(scene.package);
    expect(serialized).not.toMatch(/https?:\/\//u);
    expect(Object.keys(scene).sort()).toEqual(
      ['assetHash', 'intrinsicSize', 'measurement', 'mimeType', 'package', 'sanitize', 'svg'],
    );
  });

  it('the image frame follows the viewport', async () => {
    const scene = await frozen({ viewport: { width: 1920, height: 1080 }, svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1920 1080"><rect width="1920" height="1080"/></svg>' });
    const element = bundleOf(scene).artifact.scene.elements[0];
    expect(element?.frame).toEqual({ x: 0, y: 0, width: 1920, height: 1080 });
    expect(element?.content).toMatchObject({ type: 'image', fit: 'contain', assetId: 'scene-svg' });
    expect(element?.role).toBe('data');
    expect((scene.package.manifest as { viewport: unknown }).viewport).toEqual({ width: 1920, height: 1080 });
  });

  // 60/1 rather than 24000/1001: the host renders at an integer frames per
  // second from a fixed set, and 23.976 fps does not exist in its model, so a
  // package frozen at that rate could not be placed in any scene it accepts.
  // The point of the test is unchanged — an explicit, non-default rate is
  // carried through exactly — with a rate the host will take.
  it('honours an explicit frame rate, frame count and workspace', async () => {
    const scene = await frozen({ frameRate: { numerator: 60, denominator: 1 }, frameCount: 45, workspace: 'my-ws' });
    const manifest = scene.package.manifest as Record<string, unknown>;
    expect(manifest.frameRate).toEqual({ numerator: 60, denominator: 1 });
    expect(manifest.frameCount).toBe(45);
    expect(bundleOf(scene).artifact.temporal.frameCount).toBe(45);
    expect(bundleOf(scene).artifact.temporal.frameRate).toEqual({ numerator: 60, denominator: 1 });
    expect(String(manifest.manifestKey)).toMatch(/^video\/my-ws\/nodes\/[0-9a-f]{64}\.manifest\.json$/u);
  });
});

describe('freezeScene: determinism', () => {
  it('yields byte-identical output for the same input, 50 times in a row', async () => {
    const first = identity(await frozen());
    for (let round = 0; round < 50; round += 1) {
      expect(identity(await frozen()), `round ${round}`).toEqual(first);
    }
  });

  it('yields the same output when calls run concurrently', async () => {
    // Statelessness is easier to break under interleaving than in sequence.
    const results = await Promise.all(Array.from({ length: 12 }, () => frozen()));
    const first = results[0];
    if (first === undefined) throw new Error('no result');
    for (const [index, scene] of results.entries()) expect(identity(scene), `call ${index}`).toEqual(identity(first));
  });

  it('does not depend on an earlier, different call (no module-level state)', async () => {
    const before = identity(await frozen({ name: 'first-scene' }));
    await frozen({ svg: SVG.replace('#ffaa00', '#00aaff'), name: 'other-scene', motion: 'push-in', frameCount: 30 });
    expect(identity(await frozen({ name: 'first-scene' }))).toEqual(before);
  });

  it('is independent of object identity and of fields it does not know', async () => {
    const a = identity(await frozen());
    const shared = { ...input(), extraField: 'ignored', viewport: { width: 1280, height: 540 } };
    const result = await freezeScene(shared);
    expect(result.ok && identity(result.scene)).toEqual(a);
  });
});

describe('freezeScene: format variants are the same asset', () => {
  // The guarantee is the sanitizer's (its bytes are a function of what the SVG
  // says, not of how it was typed). These tests only confirm it still holds on
  // the way through `freezeScene`, which is what makes `assetHash` a usable
  // asset identity: the same drawing typed two ways is one asset, not two.
  const BODY = '<rect x="0" y="0" width="1280" height="540" fill="#ff0000"/>'
    + '<circle cx="100" cy="100" r="50" fill="rgb(0,255,0)"/>'
    + '<path d="M 10 10 L 20 20" stroke="black" stroke-width="2" fill="none"/>';
  // Root width/height are KEPT by the sanitizer (they are not defaults), so
  // every variant here carries the same ones. Leaving them out of one variant
  // would make it a different document — see the last test in this block.
  const ROOT = 'xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540" width="1280" height="540"';

  const variants: Record<string, string> = {
    'double quotes, attribute order A': `<svg ${ROOT}>${BODY}</svg>`,
    'single quotes, attributes reordered': `<svg height='540' width='1280' viewBox='0 0 1280 540' xmlns='http://www.w3.org/2000/svg'>${BODY.replace(/"/gu, "'")}</svg>`,
    'extra whitespace and a comment': `<svg  viewBox="0 0 1280 540"\n    xmlns="http://www.w3.org/2000/svg" width="1280"\n height="540">\n  <!-- drawn by an agent -->\n  ${BODY.replace(/></gu, '>\n  <')}\n</svg>`,
    'XML declaration and byte-order mark': `\uFEFF<?xml version="1.0" encoding="UTF-8"?>\n<svg ${ROOT}>${BODY}</svg>`,
    'numeric spellings': `<svg ${ROOT}>${BODY.replace('x="0"', 'x="0.0"').replace('r="50"', 'r="50.00"').replace('cy="100"', 'cy="1e2"')}</svg>`,
    'color spellings': `<svg ${ROOT}>${BODY.replace('#ff0000', 'red').replace('rgb(0,255,0)', '#00ff00').replace('stroke="black"', 'stroke="#000"')}</svg>`,
    'indentation': `<svg ${ROOT}>\n\t${BODY.replace(/></gu, '>\n\t<')}\n</svg>`,
  };

  it.each(Object.entries(variants))('%s has the same assetHash as the reference typing', async (_label, svg) => {
    const reference = await frozen({ svg: variants['double quotes, attribute order A'] ?? '' });
    const scene = await frozen({ svg });
    expect(scene.assetHash, _label).toBe(reference.assetHash);
    // Same asset, therefore the same package.
    expect(identity(scene), _label).toEqual(identity(reference));
  });

  it('gives a different asset when the drawing actually differs', async () => {
    const reference = await frozen();
    const moved = await frozen({ svg: SVG.replace('cx="200"', 'cx="201"') });
    expect(moved.assetHash).not.toBe(reference.assetHash);
    expect(moved.package.bundleHash).not.toBe(reference.package.bundleHash);
  });

  it('treats root width/height as part of the document (the sanitizer keeps them)', async () => {
    const withSize = await frozen({ svg: `<svg ${ROOT}>${BODY}</svg>` });
    const withoutSize = await frozen({ svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">${BODY}</svg>` });
    expect(withoutSize.assetHash).not.toBe(withSize.assetHash);
    // ... and both still have the intrinsic size read from the viewBox.
    expect(withoutSize.intrinsicSize).toEqual({ width: 1280, height: 540 });
  });
});

describe('freezeScene: rejections', () => {
  function expectRejection(result: FreezeSceneResult, code: string, path?: string): void {
    expect(result.ok, JSON.stringify(result.ok ? 'ok' : result.errors)).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain(code);
    if (path !== undefined) {
      const found = result.errors.find((item) => item.code === code);
      expect(found?.path).toBe(path);
    }
    // A rejection carries no scene and no package.
    expect((result as { scene?: unknown }).scene).toBeUndefined();
    expect(Object.keys(result)).toEqual(['ok', 'errors']);
  }

  it('FREE_SCENE_EMPTY: empty svg', async () => {
    expectRejection(await freezeScene(input({ svg: '' })), FREE_SCENE_EMPTY, '$.svg');
  });

  it('FREE_SCENE_EMPTY: whitespace-only svg', async () => {
    expectRejection(await freezeScene(input({ svg: '  \n\t ' })), FREE_SCENE_EMPTY, '$.svg');
  });

  it('FREE_SCENE_EMPTY: svg that is not a string', async () => {
    expectRejection(await freezeScene(input({ svg: 42 as unknown as string })), FREE_SCENE_EMPTY, '$.svg');
  });

  it.each([
    'Demo-Scene', 'demo_scene', '1demo', 'demo scene', '-demo', 'demo/scéne', '', 'Demo',
  ])('FREE_SCENE_NAME_INVALID: %j', async (name) => {
    expectRejection(await freezeScene(input({ name })), FREE_SCENE_NAME_INVALID, '$.name');
  });

  it('FREE_SCENE_NAME_INVALID: a name longer than 40 characters', async () => {
    expectRejection(await freezeScene(input({ name: `a${'b'.repeat(40)}` })), FREE_SCENE_NAME_INVALID, '$.name');
  });

  it('accepts a name of exactly 40 characters', async () => {
    expect((await frozen({ name: `a${'b'.repeat(39)}` })).package.manifest).toMatchObject({ nodeId: `a${'b'.repeat(39)}` });
  });

  it.each([
    { width: 0, height: 540 }, { width: 1280, height: 0 }, { width: -1280, height: 540 },
    { width: Number.NaN, height: 540 }, { width: Number.POSITIVE_INFINITY, height: 540 },
    { width: '1280', height: 540 }, { width: 1280 },
  ])('FREE_SCENE_VIEWPORT_INVALID: %j', async (viewport) => {
    expectRejection(await freezeScene(input({ viewport: viewport as unknown as { width: number; height: number } })),
      FREE_SCENE_VIEWPORT_INVALID, '$.viewport');
  });

  it.each([0, -1, 1.5, 2.5, Number.NaN, Number.POSITIVE_INFINITY, '90', null])('FREE_SCENE_FRAMES_INVALID: %j', async (frameCount) => {
    expectRejection(await freezeScene(input({ frameCount: frameCount as unknown as number })), FREE_SCENE_FRAMES_INVALID, '$.frameCount');
  });

  it.each([
    { numerator: 0, denominator: 1 }, { numerator: 30, denominator: 0 }, { numerator: -30, denominator: 1 },
    { numerator: 29.97, denominator: 1 }, { numerator: 30 }, { numerator: '30', denominator: 1 }, 30,
  ])('FREE_SCENE_FRAMERATE_INVALID: %j', async (frameRate) => {
    expectRejection(await freezeScene(input({ frameRate: frameRate as unknown as { numerator: number; denominator: number } })),
      FREE_SCENE_FRAMERATE_INVALID, '$.frameRate');
  });

  // Rates that are well-formed rationals and that the host cannot use. Each
  // froze successfully before the host's model was restated here, and the
  // host then refused the package — at three different points, all after the
  // author had been told "ok" (free_scene_limits_hostgate_test.go keeps the
  // evidence on the host side).
  it.each([
    // 23.976 fps: a fractional rate. The host refuses the manifest unread
    // ("frameRate must be a positive integer over 1").
    { numerator: 24000, denominator: 1001 },
    { numerator: 1, denominator: 1000 },
    // A whole rate outside the host's set. The host refuses the scene
    // ("node.fps must equal the effective render FPS") — no scene has it.
    { numerator: 100000, denominator: 1 },
    { numerator: 31, denominator: 1 },
    { numerator: 1, denominator: 1 },
  ])('FREE_SCENE_FRAMERATE_INVALID, a rate the host cannot render at: %j', async (frameRate) => {
    expectRejection(await freezeScene(input({ frameRate })), FREE_SCENE_FRAMERATE_INVALID);
  });

  it.each([18, 20, 24, 25, 30, 50, 60])('accepts the host rate %i fps', async (numerator) => {
    const scene = await frozen({ frameRate: { numerator, denominator: 1 } });
    expect((scene.package.manifest as { frameRate: unknown }).frameRate).toEqual({ numerator, denominator: 1 });
  });

  it('names the rates the host accepts when it refuses one', async () => {
    const result = await freezeScene(input({ frameRate: { numerator: 24000, denominator: 1001 } }));
    if (!result.ok) {
      expect(result.errors[0]?.message).toContain('18, 20, 24, 25, 30, 50, 60');
      expect(result.errors[0]?.path).toBe('$.frameRate.denominator');
    }
  });

  // The host renders at most 600 seconds. At the limit the package is
  // placed; one frame more it is refused ("durationSec must be <= 600").
  it('accepts exactly the host duration limit and refuses one frame more', async () => {
    const atLimit = await freezeScene(input({ frameCount: 18_000 }));
    expect(atLimit.ok).toBe(true);
    const oneMore = await freezeScene(input({ frameCount: 18_001 }));
    expectRejection(oneMore, FREE_SCENE_FRAMES_INVALID, '$.frameCount');
    if (!oneMore.ok) {
      expect(oneMore.errors[0]?.message).toContain('600 seconds');
      expect(oneMore.errors[0]?.message).toContain('18000 frames at this rate');
    }
  });

  it('the duration limit follows the frame rate', async () => {
    // 600 s at 60 fps is 36000 frames.
    expect((await freezeScene(input({ frameCount: 36_000, frameRate: { numerator: 60, denominator: 1 } }))).ok).toBe(true);
    expectRejection(await freezeScene(input({ frameCount: 36_001, frameRate: { numerator: 60, denominator: 1 } })), FREE_SCENE_FRAMES_INVALID, '$.frameCount');
  });

  it.each(['zoom', 'PUSH-IN', 'fade', '', null, 0, ['push-in']])('FREE_SCENE_MOTION_INVALID: %j', async (motion) => {
    expectRejection(await freezeScene(input({ motion: motion as unknown as 'none' })), FREE_SCENE_MOTION_INVALID, '$.motion');
  });

  it('FREE_SCENE_WORKSPACE_INVALID: a workspace the storage key could not hold', async () => {
    expectRejection(await freezeScene(input({ workspace: 'Bad Workspace' })), FREE_SCENE_WORKSPACE_INVALID, '$.workspace');
    expectRejection(await freezeScene(input({ workspace: '' })), FREE_SCENE_WORKSPACE_INVALID, '$.workspace');
  });

  it('rejects a value that is not an object at all', async () => {
    for (const bad of [null, undefined, 'svg', 42, [], [{ svg: SVG }]]) {
      const result = await freezeScene(bad as unknown as FreezeSceneInput);
      expect(result.ok, JSON.stringify(bad)).toBe(false);
      if (result.ok) return;
      expect(result.errors.map((item) => item.code)).toEqual([FREE_SCENE_EMPTY]);
      expect(result.errors[0]?.path).toBe('$');
    }
  });

  it('never throws for a request, not even one that throws when read', async () => {
    // The request is untrusted, and reading an untrusted value can throw
    // before any check has had a say. `freezeScene` promises a result, so
    // such a value is reported as FREE_SCENE_INTERNAL instead of escaping.
    // Deliberately ill-typed values: these do not satisfy `FreezeSceneInput`,
    // which is the point. The public signature still takes the typed input,
    // so each is passed through `unknown`.
    const throwing: Record<string, unknown> = {
      'an object whose svg getter throws': { ...input(), get svg(): string { throw new Error('boom-getter'); } },
      'a Proxy that throws on every get': new Proxy({}, {
        get(): never { throw new Error('boom-proxy'); },
        ownKeys(): never { throw new Error('boom-keys'); },
      }),
      'viewport with a throwing getter': { ...input(), viewport: { get width(): number { throw new Error('boom-vw'); }, height: 540 } },
      'frameRate as a Proxy': { ...input(), frameRate: new Proxy({}, { get(): never { throw new Error('boom-fr'); } }) },
    };
    for (const [label, value] of Object.entries(throwing)) {
      const result = await freezeScene(value as FreezeSceneInput);
      expect(result.ok, label).toBe(false);
      if (result.ok) return;
      expect(result.errors.map((item) => item.code), label).toEqual([FREE_SCENE_INTERNAL]);
      expect(result.errors[0]?.message, label).toMatch(/boom/u);
      expect(result.errors[0]?.message, label).toMatch(/no package was produced/u);
    }
  });

  it('accepts unusual but honest request objects', async () => {
    // A null-prototype object and one carrying extra (even cyclic) fields are
    // plain data; they freeze exactly like the ordinary object.
    const expected = identity(await frozen());
    const nullPrototype = Object.assign(Object.create(null), input()) as FreezeSceneInput;
    const cyclic = { ...input() } as FreezeSceneInput & { self?: unknown };
    cyclic.self = cyclic;
    for (const [label, value] of [['null prototype', nullPrototype], ['cyclic', cyclic]] as const) {
      const result = await freezeScene(value);
      expect(result.ok, label).toBe(true);
      if (result.ok) expect(identity(result.scene), label).toEqual(expected);
    }
  });

  it('reports every problem in the request, not only the first', async () => {
    const result = await freezeScene({
      svg: '', name: 'Bad Name', viewport: { width: 0, height: 540 }, frameCount: 0,
      frameRate: { numerator: 0, denominator: 1 }, motion: 'spin' as 'none', workspace: 'Bad',
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toEqual([
      FREE_SCENE_EMPTY,
      FREE_SCENE_NAME_INVALID,
      FREE_SCENE_VIEWPORT_INVALID,
      FREE_SCENE_FRAMES_INVALID,
      FREE_SCENE_FRAMERATE_INVALID,
      FREE_SCENE_MOTION_INVALID,
      FREE_SCENE_WORKSPACE_INVALID,
    ]);
  });

  it('reports a bad request before doing anything else: the SVG is never parsed', async () => {
    // A request with both a bad name and an SVG the sanitizer would reject.
    // The rejection names the request, and nothing else.
    const result = await freezeScene(input({ name: 'Bad Name', svg: '<svg><script/></svg>' }));
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toEqual([FREE_SCENE_NAME_INVALID]);
  });
});

// The production renderer loses the picture outside a range of user
// coordinates — gradually, and with no error anywhere. The numbers below are
// what Chrome drew (free_scene_scale_capx_test.go): a frame of 1.6e6 user
// units wide is complete, 3.2e6 keeps 70% of a circle, and a frame whose
// origin is at 1e8 is not drawn at all. A scene like that froze fine, and
// "frozen against the author's" scored 0.0000 because BOTH were wrong alike.
describe('freezeScene: the viewBox must be where the renderer draws faithfully', () => {
  // 1280x540 in user units, scaled by `unit`; the aspect ratio always matches.
  const scene = (unit: number, origin = 0) =>
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${origin * 1280} ${origin * 720} ${1280 * unit} ${540 * unit}">`
    + `<rect x="${origin * 1280}" y="${origin * 720}" width="${1280 * unit}" height="${540 * unit}" fill="#171923"/></svg>`;

  it.each([
    ['exactly the extent limit', 1e6 / 1280, 0],
    ['a large but ordinary drawing', 500, 0],
    ['an origin exactly at the limit', 1, 1e6 / 1280],
  ])('accepts %s', async (_label, unit, origin) => {
    expect((await freezeScene(input({ svg: scene(unit, origin) }))).ok).toBe(true);
  });

  it('FREE_SCENE_VIEWBOX_INVALID: a viewBox wider than the limit', async () => {
    const result = await freezeScene(input({ svg: scene((1e6 / 1280) * 1.5) }));
    if (result.ok) { expect(result.ok).toBe(false); return; }
    expect(result.errors.map((item) => item.code)).toContain(FREE_SCENE_VIEWBOX_INVALID);
    const message = result.errors[0]?.message ?? '';
    // 540 x (1e6 / 1280) x 1.5 = 632812.5 exactly — and the message must say
    // exactly that, not a rounded "632813" the author cannot find in their SVG.
    expect(message).toContain('1500000 x 632812.5');
    expect(message).not.toContain('632813');
    expect(message).toContain('Scale the whole drawing down');
    // The one fix that always works is stated, and it is safe.
    expect(message).toContain('the picture does not change');
  });

  it('FREE_SCENE_VIEWBOX_INVALID: a viewBox taller than the limit', async () => {
    const tall = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${540 * 3000} ${1280 * 3000}"/>`;
    const result = await freezeScene(input({ svg: tall, viewport: { width: 540, height: 1280 } }));
    expect(result.ok).toBe(false);
  });

  it('FREE_SCENE_VIEWBOX_INVALID: a viewBox whose origin is far from (0,0)', async () => {
    // origin * 1280 = 2e7: ten times the limit.
    const result = await freezeScene(input({ svg: scene(1, 2e7 / 1280) }));
    expect(result.ok).toBe(false);
  });

  it('names the origin in its refusal and says the fix is a translation', async () => {
    const result = await freezeScene(input({ svg: scene(1, 1e8 / 1280) }));
    if (result.ok) { expect(result.ok).toBe(false); return; }
    const message = result.errors[0]?.message ?? '';
    expect(message).toContain('100000000, 56250000');
    expect(message).toContain('Move the drawing towards the origin');
  });

  it('a negative origin counts too (distance, not direction)', async () => {
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${-2e6} 0 1280 540"/>`;
    expect((await freezeScene(input({ svg }))).ok).toBe(false);
  });

  // The translation the message recommends really is safe: the same drawing
  // moved next to the origin is accepted and is the same picture.
  it('the drawing the refusal tells the author to make is accepted', async () => {
    const far = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="1e8 1e8 1280 540"><rect x="1e8" y="1e8" width="1280" height="540" fill="#171923"/></svg>`;
    expect((await freezeScene(input({ svg: far }))).ok).toBe(false);
    const near = far.replaceAll('1e8', '0');
    expect((await freezeScene(input({ svg: near }))).ok).toBe(true);
  });
});

describe('freezeScene: aspect ratio', () => {
  it('FREE_SCENE_ASPECT_MISMATCH: a square viewBox on a 1280x540 viewport', async () => {
    const result = await freezeScene(input({ svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 1000"><rect width="1000" height="1000"/></svg>' }));
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors).toHaveLength(1);
    expect(result.errors[0]?.code).toBe(FREE_SCENE_ASPECT_MISMATCH);
    // The message states both ratios and says what to change.
    const message = result.errors[0]?.message ?? '';
    expect(message).toContain('1000/1000');
    expect(message).toContain('1280/540');
    expect(message).toMatch(/viewBox/u);
    expect((result as { scene?: unknown }).scene).toBeUndefined();
  });

  it('accepts a viewBox of the same aspect ratio at another size', async () => {
    const scene = await frozen({ svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1920 810"><rect width="1920" height="810"/></svg>' });
    expect(scene.intrinsicSize).toEqual({ width: 1920, height: 810 });
  });

  it('accepts a viewBox with a non-zero origin', async () => {
    const scene = await frozen({ svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="-640 -270 1280 540"><rect x="-640" y="-270" width="1280" height="540"/></svg>' });
    expect(scene.intrinsicSize).toEqual({ width: 1280, height: 540 });
  });

  it('holds the tolerance at 1e-3, relative', async () => {
    const freeze = (width: number): Promise<FreezeSceneResult> =>
      freezeScene(input({ svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} 540"><rect width="${width}" height="540"/></svg>` }));
    // 1281/540 differs from 1280/540 by 7.8e-4: inside. 1282: 1.56e-3, outside.
    expect((await freeze(1281)).ok).toBe(true);
    expect((await freeze(1282)).ok).toBe(false);

    // The same relative differences at another scale must get the same
    // answers. The heights are derived, not chosen by hand. With
    // t = (320/h) / (320/180) = 180/h and r the relative difference of the
    // ratios, r = (t - 1)/t for t > 1, so t = 1/(1 - r) and h = 180(1 - r).
    const relative = (a: number, b: number): number => Math.abs(a - b) / Math.max(a, b);
    const inside = relative(1281 / 1280, 1);
    const outside = relative(1282 / 1280, 1);
    const freezeHeight = (height: number): Promise<FreezeSceneResult> =>
      freezeScene(input({
        svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 ${height}"><rect width="320" height="${height}"/></svg>`,
        viewport: { width: 320, height: 180 },
      }));
    const insideHeight = 180 * (1 - inside);
    const outsideHeight = 180 * (1 - outside);
    // The arithmetic the expectations rest on, checked rather than assumed.
    // Compared relatively: floating point cannot reproduce r to the last bit.
    const relativelyClose = (a: number, b: number): boolean => relative(a, b) < 1e-12;
    expect(relativelyClose(relative(320 / insideHeight, 320 / 180), inside)).toBe(true);
    expect(relativelyClose(relative(320 / outsideHeight, 320 / 180), outside)).toBe(true);
    expect(inside).toBeLessThan(1e-3);
    expect(outside).toBeGreaterThan(1e-3);
    expect((await freezeHeight(insideHeight)).ok).toBe(true);
    expect((await freezeHeight(outsideHeight)).ok).toBe(false);
  });
});

describe('freezeScene: a viewBox that cannot be used', () => {
  it('is caught by the sanitizer before freezing, so no package is produced', async () => {
    // `FREE_SCENE_VIEWBOX_INVALID` guards the step that reads the viewBox off
    // the sanitized bytes. The sanitizer refuses a missing or non-positive
    // viewBox first (SVG_NO_VIEWBOX / SVG_VIEWBOX_INVALID), so through the
    // public function that code is not reached today. What is pinned here is
    // the reachable behaviour: such a document is refused, by the sanitizer's
    // code, and nothing is produced. The reader's own handling of a bad
    // viewBox is covered by the svg-root tests.
    const result = await freezeScene(input({ svg: '<svg xmlns="http://www.w3.org/2000/svg"><rect width="1280" height="540"/></svg>' }));
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toEqual(['SVG_NO_VIEWBOX']);
    expect((result as { scene?: unknown }).scene).toBeUndefined();
  });
});

describe('freezeScene: the sanitizer is the gate', () => {
  it.each([
    ['a script', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><script>alert(1)</script></svg>', 'SVG_FORBIDDEN_ELEMENT'],
    ['an event handler attribute', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540" onload="alert(1)"><rect width="1" height="1"/></svg>', 'SVG_FORBIDDEN_ATTRIBUTE'],
    ['an external reference', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><image href="https://evil.example/x.png" width="1" height="1"/></svg>', 'SVG_FORBIDDEN_ELEMENT'],
    ['a foreignObject', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><foreignObject width="1" height="1"/></svg>', 'SVG_FORBIDDEN_ELEMENT'],
    ['an animation element', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><rect width="1" height="1"><animate attributeName="width" to="9"/></rect></svg>', 'SVG_FORBIDDEN_ELEMENT'],
    ['a dangling paint reference', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><rect width="1" height="1" fill="url(#nope)"/></svg>', 'SVG_DANGLING_REFERENCE'],
    ['malformed XML', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><rect width="1" height="1"</svg>', 'SVG_NOT_WELL_FORMED'],
    ['a missing viewBox', '<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>', 'SVG_NO_VIEWBOX'],
    ['a non-positive viewBox', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 0 540"><rect width="1" height="1"/></svg>', 'SVG_VIEWBOX_INVALID'],
  ])('rejects %s and produces no package', async (_label, svg, code) => {
    const result = await freezeScene(input({ svg }));
    expect(result.ok, _label).toBe(false);
    if (result.ok) return;
    // The sanitizer's own code, passed through unchanged.
    expect(result.errors[0]?.code, _label).toBe(code);
    expect(result.errors[0]?.code).toMatch(/^SVG_/u);
    expect(result.errors[0]?.message).toBe(sanitizeSvg(svg).ok ? '' : (sanitizeSvg(svg) as { errors: { message: string }[] }).errors[0]?.message);
    // No scene, no package: nothing to upload, nothing to store.
    expect((result as { scene?: unknown }).scene).toBeUndefined();
    expect(Object.keys(result)).toEqual(['ok', 'errors']);
    expect(JSON.stringify(result)).not.toContain('bundleHash');
    expect(JSON.stringify(result)).not.toContain('bundleBytesSha256');
  });

  it('passes the sanitizer line and column through as a location', async () => {
    const result = await freezeScene(input({ svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><script/></svg>' }));
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.path).toMatch(/^svg:\d+:\d+$/u);
  });

  it('gives the same rejection every time', async () => {
    const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><script/></svg>';
    const first = await freezeScene(input({ svg }));
    for (let round = 0; round < 5; round += 1) expect(await freezeScene(input({ svg }))).toEqual(first);
  });
});

describe('freezeScene: text', () => {
  it('warns about <text> elements and still freezes', async () => {
    const result = await freezeScene(input({ svg: `${SVG.replace('</svg>', '')}<text x="40" y="60" font-size="32">Hello</text></svg>` }));
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const warning = result.warnings.find((item) => item.code === FREE_SCENE_TEXT_WARN);
    expect(warning).toBeDefined();
    // It says that font resolution is the render host's job, and how many
    // (freefilm P1-6: the warning must also name the host-font dependence
    // and the hash-does-not-cover-glyphs fact).
    expect(warning?.message).toMatch(/font/iu);
    expect(warning?.message).toMatch(/RENDER HOST/iu);
    expect(warning?.message).toMatch(/different machines/iu);
  });

  it('counts every <text> element', async () => {
    const svg = `${SVG.replace('</svg>', '')}<text x="1" y="2">a</text><g><text x="3" y="4">b</text></g></svg>`;
    const result = await freezeScene(input({ svg }));
    expect(result.ok && result.warnings.find((item) => item.code === FREE_SCENE_TEXT_WARN)?.message).toMatch(/\b2\b/u);
  });

  it('does not warn when there is no text', async () => {
    const result = await freezeScene(input());
    expect(result.ok && result.warnings).toEqual([]);
  });

  it('does not warn for a <text> that exists only inside a comment', async () => {
    // The sanitizer drops comments, so nothing of the sort is uploaded and
    // there is nothing to warn about. The warning is computed on the
    // sanitized bytes; this pins that it is, and that no comment survives.
    const result = await freezeScene(input({ svg: `${SVG.replace('</svg>', '')}<!-- <text>x</text> --></svg>` }));
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.warnings).toEqual([]);
    expect(result.scene.svg).not.toContain('<!--');
    expect(result.scene.svg).not.toContain('<text');
  });

  it('warns for a real <text> even when a comment sits next to it', async () => {
    const svg = `${SVG.replace('</svg>', '')}<!-- heading --><text x="1" y="2">real</text></svg>`;
    const result = await freezeScene(input({ svg }));
    expect(result.ok && result.warnings.map((item) => item.code)).toEqual([FREE_SCENE_TEXT_WARN]);
  });
});

describe('freezeScene: motion', () => {
  it('motion "none" adds no tracks', async () => {
    expect(bundleOf(await frozen({ motion: 'none' })).artifact.motion.tracks).toHaveLength(0);
  });

  it('motion "push-in" adds tracks', async () => {
    const scene = await frozen({ motion: 'push-in' });
    const tracks = bundleOf(scene).artifact.motion.tracks;
    expect(tracks.length).toBeGreaterThanOrEqual(1);
    // The compiler's push-in: opacity in, scale up to 1.12, centred on the image.
    expect(tracks.map((track) => track.target).sort()).toEqual(['scene.opacity', 'scene.scaleX', 'scene.scaleY']);
    for (const track of tracks) {
      expect(track.keys[0]?.frame).toBe(0);
      expect(track.keys.at(-1)?.value).toBe(track.target === 'scene.scaleX' || track.target === 'scene.scaleY' ? 1.12 : 1);
    }
  });

  it('motion "fade-in" adds a track', async () => {
    const tracks = bundleOf(await frozen({ motion: 'fade-in' })).artifact.motion.tracks;
    expect(tracks.length).toBeGreaterThanOrEqual(1);
    expect(tracks.map((track) => track.target)).toEqual(['scene.opacity']);
  });

  it('default motion is none', async () => {
    const explicit = await frozen({ motion: 'none' });
    expect(identity(await frozen())).toEqual(identity(explicit));
  });

  it('motion changes the package but never the asset', async () => {
    const still = await frozen({ motion: 'none' });
    const pushed = await frozen({ motion: 'push-in' });
    expect(pushed.assetHash).toBe(still.assetHash);
    expect(pushed.svg).toBe(still.svg);
    expect(pushed.package.bundleHash).not.toBe(still.package.bundleHash);
  });

  it('a push-in on a full-viewport image is clipped, and says so', async () => {
    const result = await freezeScene(input({ motion: 'push-in' }));
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.warnings.map((item) => item.code)).toContain(FREE_SCENE_MOTION_CLIPPED);
    // It is a warning, not a failure: the package is produced, with the zoom.
    const tracks = bundleOf(result.scene).artifact.motion.tracks;
    expect(tracks.map((track) => track.target).sort()).toEqual(['scene.opacity', 'scene.scaleX', 'scene.scaleY']);
  });

  it('a frame count too short for the entrance is a compile failure, not a throw', async () => {
    // The presets need a minimum window; a 6-frame scene cannot hold one.
    const result = await freezeScene(input({ motion: 'push-in', frameCount: 6 }));
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.length).toBeGreaterThan(0);
    for (const item of result.errors) expect(item.code).toBe('COMPILE_FAILED');
    expect(result.errors[0]?.message).toMatch(/INSTANT_OUT_OF_RANGE/u);
    expect((result as { scene?: unknown }).scene).toBeUndefined();
  });

  it.each(['push-in', 'fade-in'] as const)('motion %s is deterministic across 10 freezes', async (motion) => {
    const first = identity(await frozen({ motion }));
    for (let round = 0; round < 10; round += 1) expect(identity(await frozen({ motion }))).toEqual(first);
  });
});

describe('freezeScene: the package on disk', () => {
  it('sha256(bundleText) equals manifest.bundleBytesSha256 after a round trip through files', async () => {
    const scene = await frozen();
    const dir = mkdtempSync(join(tmpdir(), 'free-scene-'));
    try {
      const manifestPath = join(dir, 'node.manifest.json');
      const bundlePath = join(dir, 'node.bundle.json');
      // Exactly how a host would store them: UTF-8, no transformation.
      writeFileSync(manifestPath, scene.package.manifestText, 'utf8');
      writeFileSync(bundlePath, scene.package.bundleText, 'utf8');
      const manifest = JSON.parse(readFileSync(manifestPath, 'utf8')) as Record<string, unknown>;
      const bundleBytes = readFileSync(bundlePath, 'utf8');
      expect(sha256(bundleBytes)).toBe(manifest.bundleBytesSha256);
      expect(sha256(bundleBytes)).toBe(scene.package.bundleBytesSha256);
      // The semantic hash is a different value from the byte hash, by design.
      expect(manifest.bundleHash).toBe(scene.package.bundleHash);
      expect(manifest.bundleHash).not.toBe(manifest.bundleBytesSha256);
      // Keys are derived from the semantic hash.
      expect(manifest.manifestKey).toBe(`video/ws-demo/nodes/${scene.package.bundleHash}.manifest.json`);
      expect(manifest.bundleKey).toBe(`video/ws-demo/nodes/${scene.package.bundleHash}.bundle.json`);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it('the manifest text parses back to the manifest object', async () => {
    const scene = await frozen();
    expect(JSON.parse(scene.package.manifestText)).toEqual(scene.package.manifest);
    expect(scene.package.manifestText.endsWith('\n')).toBe(true);
  });
});
