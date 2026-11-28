import { describe, expect, it } from 'vitest';

import {
  FREE_SCENE_BEAT_INVALID,
  FREE_SCENE_BEAT_NOT_ON_GRID,
  FREE_SCENE_BEAT_REQUIRED,
  FREE_SCENE_BEAT_UNUSED,
  freezeScene,
} from '../src/index.js';
import type { FreezeSceneInput, FreezeSceneResult } from '../src/index.js';

/**
 * The rules a loop request must satisfy, and why `freezeScene` writes an
 * explicit window for a loop. (The happy paths are in `beat.test.ts`.)
 */

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '</svg>';
const FPS_30 = { numerator: 30, denominator: 1 } as const;

function input(overrides: Partial<FreezeSceneInput> = {}): FreezeSceneInput {
  return { svg: SVG, name: 'beat-rules', viewport: { width: 1280, height: 540 }, frameRate: FPS_30, ...overrides };
}

/** A request that deliberately does not satisfy `FreezeSceneInput`: that is the point. Passed through `unknown`. */
function badInput(overrides: Record<string, unknown>): FreezeSceneInput {
  return { ...input(), ...overrides } as unknown as FreezeSceneInput;
}

/**
 * Asserts a rejection FOR THE RIGHT REASON: the code must be present, it must
 * be the ONLY code (a second, unrelated one would mean another rule fired),
 * and nothing may have been produced.
 */
function expectOnly(result: FreezeSceneResult, code: string, path?: string): void {
  expect(result.ok, JSON.stringify(result.ok ? 'ok' : result.errors)).toBe(false);
  if (result.ok) return;
  expect(result.errors.map((item) => item.code)).toEqual([code]);
  if (path !== undefined) expect(result.errors[0]?.path).toBe(path);
  expect(Object.keys(result)).toEqual(['ok', 'errors']);
}

describe('a loop motion needs a beat', () => {
  it.each(['bounce-soft', 'bounce-strong', 'pulse', 'flash'] as const)('FREE_SCENE_BEAT_REQUIRED: %s without beat', async (motion) => {
    expectOnly(await freezeScene(input({ motion, frameCount: 30 })), FREE_SCENE_BEAT_REQUIRED, '$.beat');
  });

  it('the other way round: the same request with a beat freezes', async () => {
    for (const motion of ['bounce-soft', 'bounce-strong', 'pulse', 'flash'] as const) {
      expect((await freezeScene(input({ motion, frameCount: 30, beat: { bpm: 120 } }))).ok, motion).toBe(true);
    }
  });
});

describe('a beat is refused when nothing would use it', () => {
  it.each(['none', 'push-in', 'fade-in'] as const)('FREE_SCENE_BEAT_UNUSED: beat with motion %s', async (motion) => {
    expectOnly(await freezeScene(input({ motion, beat: { bpm: 120 } })), FREE_SCENE_BEAT_UNUSED, '$.beat');
  });

  it('FREE_SCENE_BEAT_UNUSED: beat with no motion at all (the default is "none")', async () => {
    const result = await freezeScene(input({ beat: { bpm: 120 } }));
    expectOnly(result, FREE_SCENE_BEAT_UNUSED, '$.beat');
    // It says that "none" is what was assumed, so the author is not left
    // wondering which motion the message is about.
    if (!result.ok) expect(result.errors[0]?.message).toContain('"none"');
  });

  it('the other way round: each loop accepts a beat', async () => {
    for (const motion of ['bounce-soft', 'pulse'] as const) {
      expect((await freezeScene(input({ motion, frameCount: 30, beat: { bpm: 120 } }))).ok, motion).toBe(true);
    }
  });
});

describe('beat.bpm must be a finite number greater than 0 and at most 1000', () => {
  it.each([
    ['0', 0], ['a negative number', -5], ['2000, above the limit', 2000], ['NaN', Number.NaN],
    ['Infinity', Number.POSITIVE_INFINITY], ['the string "120"', '120'],
  ])('FREE_SCENE_BEAT_INVALID: bpm %s', async (_label, bpm) => {
    expectOnly(await freezeScene(badInput({ motion: 'flash', frameCount: 30, beat: { bpm } })),
      FREE_SCENE_BEAT_INVALID, '$.beat.bpm');
  });

  it.each([120, 1000, 0.5, 12.34])('never calls a well-formed bpm of %s INVALID', async (bpm) => {
    // The value is a legal tempo, so this rule has nothing to say about it:
    // the request either freezes, or is refused by a LATER rule (the grid).
    const result = await freezeScene(input({ motion: 'flash', frameCount: 30, beat: { bpm } }));
    expect(result.ok || result.errors.every((item) => item.code !== FREE_SCENE_BEAT_INVALID), `bpm ${bpm}`).toBe(true);
  });

  it('a beat that is not an object is INVALID, and points at $.beat', async () => {
    // `{}` IS an object, so its bpm is what is wrong; the others are not objects at all.
    const expectedPath = (beat: unknown): string => (typeof beat === 'object' && beat !== null && !Array.isArray(beat) ? '$.beat.bpm' : '$.beat');
    for (const beat of [120, null, 'fast', [], {}]) {
      expectOnly(await freezeScene(badInput({ motion: 'flash', frameCount: 30, beat })), FREE_SCENE_BEAT_INVALID, expectedPath(beat));
    }
  });

  it('says what it received, even when that is NaN or Infinity', async () => {
    // JSON.stringify would turn both into `null`, which is not what was sent.
    const result = await freezeScene(input({ motion: 'flash', frameCount: 30, beat: { bpm: Number.NaN } }));
    if (!result.ok) expect(result.errors[0]?.message).toContain('received NaN');
  });
});

describe('a loop must land on the frame grid', () => {
  it('128 bpm at 30 fps is 14.0625 frames a beat, which is not a whole number', async () => {
    const result = await freezeScene(input({ motion: 'flash', frameCount: 30, beat: { bpm: 128 } }));
    expectOnly(result, FREE_SCENE_BEAT_NOT_ON_GRID, '$.beat.bpm');
    if (result.ok) return;
    const message = result.errors[0]?.message ?? '';
    expect(message).toContain('14.0625 frames per beat');
    expect(message).toContain('128');
    // The nearest tempos that DO work, both sides, with the beat length each gives.
    expect(message).toContain('120 bpm (15 frames a beat)');
    expect(message).toContain('128.5714 bpm (14 frames a beat)');
  });

  it('150 bpm with the default frame count: 90 frames is 7.5 beats', async () => {
    // The default is fine at 120 bpm (6 beats) but not at 150, so the caller
    // must pass a frame count. Refused, with the nearest ones that work.
    const result = await freezeScene(input({ motion: 'bounce-soft', beat: { bpm: 150 } }));
    expectOnly(result, FREE_SCENE_BEAT_NOT_ON_GRID, '$.frameCount');
    if (result.ok) return;
    const message = result.errors[0]?.message ?? '';
    expect(message).toContain('one beat is 12 frames');
    expect(message).toContain('7.5 beats');
    expect(message).toContain('84 (7 beats)');
    expect(message).toContain('96 (8 beats)');
  });

  it('the other way round: the default frame count works at 120 and 60 bpm — but NOT at 90', async () => {
    // 90 frames is a whole number of beats at 120 bpm (6 beats of 15) and at
    // 60 bpm (3 beats of 30).
    expect((await freezeScene(input({ motion: 'flash', beat: { bpm: 120 } }))).ok).toBe(true);
    expect((await freezeScene(input({ motion: 'flash', beat: { bpm: 60 } }))).ok).toBe(true);
    // At 90 bpm a beat is 20 frames and 90 frames is 4.5 beats, so the default
    // frame count is NOT valid there: refused for the frame count, not the bpm.
    expectOnly(await freezeScene(input({ motion: 'flash', beat: { bpm: 90 } })), FREE_SCENE_BEAT_NOT_ON_GRID, '$.frameCount');
  });

  it('never suggests a tempo above the 1000 bpm limit', async () => {
    // 1000 bpm is 1.8 frames a beat. The next faster working tempo is
    // 1800 bpm, which is not a legal request, so it must not be offered.
    const result = await freezeScene(input({ motion: 'flash', frameCount: 30, beat: { bpm: 1000 } }));
    expectOnly(result, FREE_SCENE_BEAT_NOT_ON_GRID);
    if (result.ok) return;
    expect(result.errors[0]?.message).toContain('900 bpm (2 frames a beat)');
    expect(result.errors[0]?.message).not.toMatch(/\b1800 bpm \(/u);
    expect(result.errors[0]?.message).toContain('above the 1000 bpm limit');
  });
});
