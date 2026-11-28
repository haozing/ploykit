import { describe, expect, it } from 'vitest';

import { FREE_SCENE_BEAT_INVALID, freezeScene } from '../src/index.js';
import type { FreezeSceneInput, FreezeSceneResult } from '../src/index.js';

/**
 * `beat` has exactly one field. Anything else inside it would be dropped
 * without a word, so it is refused.
 *
 * Found by reading the BUILT package after the beat feature landed:
 * `{ bpm: 120, foo: 1 }` froze "ok". The rule that refuses a `beat` nobody
 * reads was there; the same lie one level down was not.
 */

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '</svg>';

function input(beat: unknown): FreezeSceneInput {
  return {
    svg: SVG,
    name: 'beat-fields',
    viewport: { width: 1280, height: 540 },
    frameRate: { numerator: 30, denominator: 1 },
    frameCount: 30,
    motion: 'bounce-soft',
    beat,
  } as unknown as FreezeSceneInput;
}

function codes(result: FreezeSceneResult): string[] {
  return result.ok ? ['ok'] : result.errors.map((item) => item.code);
}

describe('beat: unknown fields are refused, not ignored', () => {
  it('the one field beat has freezes ok', async () => {
    const result = await freezeScene(input({ bpm: 120 }));
    expect(result.ok).toBe(true);
    if (result.ok) expect(result.scene.beat).toEqual({ bpm: 120, framesPerBeat: 15, beats: 2 });
  });

  it('an unknown field next to bpm is refused, and named', async () => {
    const result = await freezeScene(input({ bpm: 120, foo: 1 }));
    expect(codes(result)).toEqual([FREE_SCENE_BEAT_INVALID]);
    if (!result.ok) {
      expect(result.errors[0]?.path).toBe('$.beat.foo');
      expect(result.errors[0]?.message).toContain('"foo"');
      // The message says what to do, not only what is wrong.
      expect(result.errors[0]?.message).toContain('bpm');
    }
  });

  it('every unknown field is named, in the order sent', async () => {
    const result = await freezeScene(input({ bpm: 120, offset: 3, swing: true }));
    expect(codes(result)).toEqual([FREE_SCENE_BEAT_INVALID]);
    if (!result.ok) {
      expect(result.errors[0]?.path).toBe('$.beat.offset');
      expect(result.errors[0]?.message).toContain('"offset"');
      expect(result.errors[0]?.message).toContain('"swing"');
    }
  });

  it('a misspelled bpm is an unknown field, not a missing one', async () => {
    // Both facts are true of this request: nothing named bpm is there, and
    // BPM is not a field. Both are reported.
    const result = await freezeScene(input({ BPM: 120 }));
    expect(codes(result)).toEqual([FREE_SCENE_BEAT_INVALID, FREE_SCENE_BEAT_INVALID]);
    if (!result.ok) {
      expect(result.errors.map((item) => item.path)).toEqual(['$.beat.BPM', '$.beat.bpm']);
    }
  });

  it('the plausible mistakes an author might send are all refused', async () => {
    // Each of these looks reasonable and none of them exists. A loop that
    // silently ignored them would come out not doing what was asked.
    for (const beat of [
      { bpm: 120, framesPerBeat: 15 },
      { bpm: 120, beats: 4 },
      { bpm: 120, phase: 3 },
      { bpm: 120, offsetFrames: 2 },
      { bpm: 120, loop: true },
    ]) {
      const result = await freezeScene(input(beat));
      expect(codes(result), JSON.stringify(beat)).toEqual([FREE_SCENE_BEAT_INVALID]);
    }
  });
});
