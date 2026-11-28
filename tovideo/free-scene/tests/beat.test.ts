import { describe, expect, it } from 'vitest';

import { LOOP_ALGORITHM_SET_VERSION, freezeScene } from '../src/index.js';
import type { FreezeSceneInput, FrozenScene } from '../src/index.js';

/**
 * The beat-locked loops, end to end over the real sanitizer, compiler,
 * measurement provider and packager.
 *
 * WHERE THE KEYS LAND — read this first. One beat is
 * `rest -> peak -> rest`, so keys sit on the HALF-beat: the peak is reached
 * half-way between two beats and the element is back at rest ON every beat.
 * (An earlier version of this feature's brief said "keys on 0 / 15 / 30" for
 * 120 bpm at 30 fps over 30 frames. That is wrong, and the tests below pin
 * what is actually compiled: frames 0, 8, 15, 23 and the closing key 29.)
 */

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '<circle cx="200" cy="270" r="80" fill="#ffaa00"/>'
  + '</svg>';
const FPS_30 = { numerator: 30, denominator: 1 } as const;

function input(overrides: Partial<FreezeSceneInput> = {}): FreezeSceneInput {
  return { svg: SVG, name: 'beat-scene', viewport: { width: 1280, height: 540 }, frameRate: FPS_30, ...overrides };
}

/** A loop request: 120 bpm at 30 fps is 15 frames a beat, so 30 frames is 2 beats. */
function loop(motion: 'bounce-soft' | 'bounce-strong' | 'pulse' | 'flash', overrides: Partial<FreezeSceneInput> = {}): FreezeSceneInput {
  return input({ motion, beat: { bpm: 120 }, frameCount: 30, ...overrides });
}

async function frozen(request: FreezeSceneInput): Promise<FrozenScene> {
  const result = await freezeScene(request);
  if (!result.ok) throw new Error(`expected a frozen scene, got ${JSON.stringify(result.errors)}`);
  return result.scene;
}

interface Track { target: string; keys: { frame: number; value: number }[]; easing: string; before: string; after: string }

/** The bundle's `artifact`, for assertions. Typed loosely: it is the package's output. */
function artifactOf(scene: FrozenScene): {
  motion: { tracks: Track[] };
  temporal: { frameCount: number };
  provenance: { algorithmSetVersion: string; nodeDefinitionVersions: Record<string, string> };
} {
  // The bundle text is `{ artifact, children }`; the plan lives in `artifact`.
  return (JSON.parse(scene.package.bundleText) as { artifact: ReturnType<typeof artifactOf> }).artifact;
}

const framesOf = (track: Track): number[] => track.keys.map((key) => key.frame);
const valuesOf = (track: Track): number[] => track.keys.map((key) => key.value);

const LOOP_CASES = [
  { motion: 'bounce-soft', target: 'scene.translateY', rest: 0, peak: -12 },
  { motion: 'bounce-strong', target: 'scene.translateY', rest: 0, peak: -24 },
  { motion: 'pulse', target: 'scene.scaleY', rest: 1, peak: 1.06 },
  { motion: 'flash', target: 'scene.opacity', rest: 1, peak: 0.35 },
] as const;

describe('a loop freezes, with ONE track whose keys sit on the half-beat', () => {
  it.each(LOOP_CASES)('$motion', async ({ motion, target, rest, peak }) => {
    const scene = await frozen(loop(motion));
    const { motion: plan } = artifactOf(scene);

    // One track, naming the element and the one property the loop moves.
    expect(plan.tracks).toHaveLength(1);
    expect(plan.tracks[0]?.target).toBe(target);
    expect(plan.tracks[0]).toMatchObject({ easing: 'linear', before: 'hold', after: 'hold' });

    // Keys on the half-beat, NOT only on the beat. 15 frames a beat: the
    // peaks fall at 7.5 and 22.5, each rounded UP to the next frame.
    expect(framesOf(plan.tracks[0] as Track)).toEqual([0, 8, 15, 23, 29]);
    expect(valuesOf(plan.tracks[0] as Track)).toEqual([rest, peak, rest, peak, rest]);
  });
});

describe('the closing key of a loop is the LAST RENDERABLE frame, not the frame count', () => {
  it.each(LOOP_CASES)('$motion ends at 29 for a 30-frame scene', async ({ motion, rest }) => {
    const track = artifactOf(await frozen(loop(motion))).motion.tracks[0] as Track;
    const last = track.keys.at(-1);
    // The preset closes its track on the window end, frame 30. But frameCount
    // is a COUNT: frames 0..29 are rendered and frame 30 never is. The
    // compiler clamps that closing key onto 29, which is the whole reason the
    // loop ends at rest instead of frozen at the peak it reached at 23.
    expect(last).toEqual({ frame: 29, value: rest });
    expect(artifactOf(await frozen(loop(motion))).temporal.frameCount).toBe(30);
    // No key is ever outside the renderable range.
    for (const key of track.keys) expect(key.frame).toBeLessThan(30);
  });
});

describe('a loop scene says that it loops, and under which Algorithm Set it was compiled', () => {
  it('reports the beat it was locked to', async () => {
    expect((await frozen(loop('bounce-soft'))).beat).toEqual({ bpm: 120, framesPerBeat: 15, beats: 2 });
  });

  it('is compiled under the loop set, which extends the base set', async () => {
    const { provenance } = artifactOf(await frozen(loop('flash')));
    expect(LOOP_ALGORITHM_SET_VERSION).toBe('studio-default@4+free-scene-beat@1');
    expect(provenance.algorithmSetVersion).toBe(LOOP_ALGORITHM_SET_VERSION);
    // The name of the base set is readable in it: this is base + loops.
    expect(provenance.algorithmSetVersion.endsWith('+free-scene-beat@1')).toBe(true);
    expect(provenance.algorithmSetVersion.startsWith('studio-default@4')).toBe(true);
    // And as the definition that accepts loop presets, nothing more.
    expect(provenance.nodeDefinitionVersions).toEqual({ 'free-scene-loop': '1' });
  });

  it('has no beat property at all without a loop', async () => {
    // Not `undefined` — absent. A scene that does not loop is shaped exactly
    // as it was before loops existed (freeze.test.ts pins the seven keys).
    for (const motion of [undefined, 'none', 'push-in', 'fade-in'] as const) {
      const scene = await frozen(input(motion === undefined ? {} : { motion }));
      expect(Object.hasOwn(scene, 'beat'), `motion ${String(motion)}`).toBe(false);
    }
  });
});

describe('the keys follow the tempo: one beat is 60 / bpm x fps frames', () => {
  it('150 bpm at 30 fps is 12 frames a beat', async () => {
    // 48 frames = 4 beats. Peaks at 6, 18, 30, 42 (half of each beat).
    const track = artifactOf(await frozen(loop('bounce-soft', { beat: { bpm: 150 }, frameCount: 48 }))).motion.tracks[0] as Track;
    expect(framesOf(track)).toEqual([0, 6, 12, 18, 24, 30, 36, 42, 47]);
    expect((await frozen(loop('bounce-soft', { beat: { bpm: 150 }, frameCount: 48 }))).beat).toEqual({ bpm: 150, framesPerBeat: 12, beats: 4 });
  });

  it('90 bpm at 30 fps is 20 frames a beat', async () => {
    // 60 frames = 3 beats. Peaks at 10, 30, 50.
    const track = artifactOf(await frozen(loop('flash', { beat: { bpm: 90 }, frameCount: 60 }))).motion.tracks[0] as Track;
    expect(framesOf(track)).toEqual([0, 10, 20, 30, 40, 50, 59]);
    expect(valuesOf(track)).toEqual([1, 0.35, 1, 0.35, 1, 0.35, 1]);
  });
});
