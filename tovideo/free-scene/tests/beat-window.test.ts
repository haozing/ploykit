import { createHash } from 'node:crypto';

import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
  createDefaultShapeRegistry,
} from 'semantic-node-compiler/algorithms';
import { createNodeCompiler } from 'semantic-node-compiler';
import { createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { describe, expect, it } from 'vitest';

import { loopDeclaration, loopPresets } from '../src/beat-loop.js';
import { addLoopWorld } from '../src/loop-world.js';
import {
  FREE_SCENE_INPUT_ERROR_CODES,
  FREE_SCENE_BEAT_INVALID,
  FREE_SCENE_BEAT_NOT_ON_GRID,
  FREE_SCENE_BEAT_REQUIRED,
  FREE_SCENE_BEAT_UNUSED,
  LOOP_ALGORITHM_SET_VERSION,
  freezeScene,
} from '../src/index.js';
import type { FreezeSceneInput, FrozenScene } from '../src/index.js';

/**
 * Two things that must stay true whatever else changes: a loop runs for the
 * WHOLE scene (which needs an explicit window), and adding a loop changes the
 * motion tracks and nothing else about the scene's identity.
 */

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '<circle cx="200" cy="270" r="80" fill="#ffaa00"/>'
  + '</svg>';
const FPS_30 = { numerator: 30, denominator: 1 } as const;
const HEX_64 = /^[0-9a-f]{64}$/u;
const sha256 = (text: string): string => createHash('sha256').update(text, 'utf8').digest('hex');

function input(overrides: Partial<FreezeSceneInput> = {}): FreezeSceneInput {
  return { svg: SVG, name: 'beat-window', viewport: { width: 1280, height: 540 }, frameRate: FPS_30, ...overrides };
}

async function frozen(request: FreezeSceneInput): Promise<FrozenScene> {
  const result = await freezeScene(request);
  if (!result.ok) throw new Error(`expected a frozen scene, got ${JSON.stringify(result.errors)}`);
  return result.scene;
}

const keyCount = (scene: FrozenScene): number =>
  (JSON.parse(scene.package.bundleText) as { artifact: { motion: { tracks: { keys: unknown[] }[] } } })
    .artifact.motion.tracks.reduce((total, track) => total + track.keys.length, 0);

describe('a loop runs for the whole scene, which needs an explicit window', () => {
  it('the compiled loop has a key at every half-beat to the very end', async () => {
    // 30 frames at 120 bpm = 2 beats = 4 half-beats, plus the closing key.
    // If the motion ran for only its own estimate (one beat) there would be
    // 3 keys: the loop would play once and hold — the thing it must not do.
    for (const motion of ['bounce-soft', 'bounce-strong', 'pulse', 'flash'] as const) {
      expect(keyCount(await frozen(input({ motion, beat: { bpm: 120 }, frameCount: 30 }))), motion).toBe(5);
    }
    // And it keeps going: 8 beats is 16 half-beats plus the closing key.
    expect(keyCount(await frozen(input({ motion: 'flash', beat: { bpm: 120 }, frameCount: 120 })))).toBe(17);
  });

  it('the SAME preset, compiled WITHOUT a window, covers one beat instead of the whole scene', async () => {
    // `freezeScene` cannot omit the window, so the preset is compiled here
    // directly against the real compiler, twice: once the way `freezeScene`
    // writes the motion (window: 'complete') and once without a window. The
    // difference between the two is the whole reason the window is written.
    // The loop world is built by the SAME function `freezeScene` uses, so this
    // cannot drift from what freezing really does.
    const algorithms = createDefaultAlgorithmRegistrySet();
    const definitions = createDefaultDefinitionRegistry();
    addLoopWorld(algorithms, definitions, {
      presets: loopPresets(15), baseSetVersion: 'studio-default@4',
      loopSetVersion: LOOP_ALGORITHM_SET_VERSION, definitionName: 'free-scene-loop', declaration: loopDeclaration,
    });
    const compiler = createNodeCompiler({ services: {
      algorithms, definitions, shapes: createDefaultShapeRegistry(),
      assets: { prepare: async () => ({ ok: true, value: { hash: 'h', requestedIds: [], assets: {} }, diagnostics: [] }) } as never,
      measurements: createFakeMeasurementProvider(),
    } });
    const compile = (window: string | undefined): Promise<{ ok: boolean; artifact?: { motion: { tracks: { keys: unknown[] }[] } } }> =>
      compiler.compile({
        specVersion: '5', nodeId: 'window-probe', definition: 'free-scene-loop', layout: { mode: 'free', padding: 0 },
        children: [{ id: 'scene', type: 'rect', frame: { x: 0, y: 0, width: 100, height: 100 } }],
        motions: [{ id: 'scene-flash', preset: 'flash', target: 'scene', ...(window !== undefined ? { window } : {}) }],
        timeline: { windows: [{ id: 'complete', from: 0, until: 30 }], end: 30 },
      }, { viewport: { width: 100, height: 100 }, frameRate: FPS_30, styleRef: { name: 'default', version: '1' },
        algorithmSetVersion: LOOP_ALGORITHM_SET_VERSION, seed: 0 }) as ReturnType<typeof compile>;

    const withWindow = await compile('complete');
    const without = await compile(undefined);
    expect(withWindow.ok, JSON.stringify(withWindow)).toBe(true);
    expect(without.ok, JSON.stringify(without)).toBe(true);
    // With the window: every half-beat of both beats, plus the closing key.
    expect(withWindow.artifact?.motion.tracks[0]?.keys).toHaveLength(5);
    // Without it the compiler gives the motion a one-beat window (the preset's
    // own estimate), so the loop plays ONCE and holds: 3 keys, ending at 15.
    expect(without.artifact?.motion.tracks[0]?.keys).toHaveLength(3);
    expect(without.artifact?.motion.tracks[0]?.keys.at(-1)).toEqual({ frame: 15, value: 1 });
  });
});

describe('identity: a loop changes the motion and nothing else', () => {
  it('assetHash and svg are the same for none and bounce-soft; only the package differs', async () => {
    const still = await frozen(input({ motion: 'none' }));
    const bounced = await frozen(input({ motion: 'bounce-soft', beat: { bpm: 120 }, frameCount: 90 }));
    // The asset is the drawing. The loop lives in the package, not the SVG.
    expect(bounced.assetHash).toBe(still.assetHash);
    expect(bounced.svg).toBe(still.svg);
    expect(bounced.assetHash).toMatch(HEX_64);
    expect(sha256(bounced.svg)).toBe(bounced.assetHash);
    expect(bounced.package.bundleHash).not.toBe(still.package.bundleHash);
  });

  it('every loop motion shares one assetHash, and none of them is the still package', async () => {
    const still = await frozen(input({ motion: 'none' }));
    const loops = await Promise.all((['bounce-soft', 'bounce-strong', 'pulse', 'flash'] as const)
      .map((motion) => frozen(input({ motion, beat: { bpm: 120 }, frameCount: 90 }))));
    for (const scene of loops) {
      expect(scene.assetHash).toBe(still.assetHash);
      expect(scene.package.bundleHash).not.toBe(still.package.bundleHash);
    }
  });

  it('the tempo changes the package but never the asset', async () => {
    const slow = await frozen(input({ motion: 'flash', beat: { bpm: 60 }, frameCount: 90 }));
    const fast = await frozen(input({ motion: 'flash', beat: { bpm: 120 }, frameCount: 90 }));
    expect(slow.assetHash).toBe(fast.assetHash);
    expect(slow.package.bundleHash).not.toBe(fast.package.bundleHash);
  });
});

describe('the beat codes are declared and listed', () => {
  it('each is a member of FREE_SCENE_INPUT_ERROR_CODES, exactly once', () => {
    const listed = [...FREE_SCENE_INPUT_ERROR_CODES];
    for (const code of [FREE_SCENE_BEAT_REQUIRED, FREE_SCENE_BEAT_UNUSED, FREE_SCENE_BEAT_INVALID, FREE_SCENE_BEAT_NOT_ON_GRID]) {
      expect(listed.filter((item) => item === code), code).toHaveLength(1);
    }
    expect(new Set(listed).size).toBe(listed.length);
  });

  it('are spelled as declared', () => {
    expect(FREE_SCENE_BEAT_REQUIRED).toBe('FREE_SCENE_BEAT_REQUIRED');
    expect(FREE_SCENE_BEAT_UNUSED).toBe('FREE_SCENE_BEAT_UNUSED');
    expect(FREE_SCENE_BEAT_INVALID).toBe('FREE_SCENE_BEAT_INVALID');
    expect(FREE_SCENE_BEAT_NOT_ON_GRID).toBe('FREE_SCENE_BEAT_NOT_ON_GRID');
    expect(LOOP_ALGORITHM_SET_VERSION).toBe('studio-default@4+free-scene-beat@1');
  });
});
