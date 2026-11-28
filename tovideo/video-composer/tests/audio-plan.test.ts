import { describe, expect, it } from 'vitest';

import type { AudioClipPlan, VideoIntent } from '../src/index.js';
import { DEFAULT_AUDIO_POLICY, planAudioMix } from '../src/solver/audio-plan.js';
import { createTestVideoCompiler, createVideoTestContext } from '../src/testing.js';

function clip(overrides: Partial<AudioClipPlan> = {}): AudioClipPlan {
  return {
    id: 'music',
    assetId: 'bed',
    role: 'music',
    window: { start: 0, end: 100 },
    sourceStartSeconds: { numerator: 0, denominator: 1 },
    playbackRate: { numerator: 1, denominator: 1 },
    volume: [{ frame: 0, value: 0.2 }],
    ...overrides,
  };
}

function valueAt(points: Array<{ frame: number; value: number }>, frame: number): number | undefined {
  const first = points[0];
  const last = points[points.length - 1];
  if (first === undefined) return undefined;
  if (last === undefined) return first.value;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < points.length; index += 1) {
    const left = points[index - 1];
    const right = points[index];
    if (left === undefined || right === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      if (span <= 0) return right.value;
      return left.value + (right.value - left.value) * ((frame - left.frame) / span);
    }
  }
  return last.value;
}

describe('audio plan: ducking', () => {
  it('ducks music to the policy ratio during narration and restores it afterwards', () => {
    const [music] = planAudioMix({
      clips: [clip()],
      narrationWindows: [{ start: 30, end: 60 }],
      policy: { duckRatio: 0.25, attackFrames: 0, releaseFrames: 0 },
    });
    expect(music?.volume).toEqual(expect.arrayContaining([
      { frame: 0, value: 0.2 },
      { frame: 30, value: 0.05 },
      { frame: 60, value: 0.2 },
    ]));
    expect(music?.sourceStartSeconds).toEqual({ numerator: 0, denominator: 1 });
    expect(music?.playbackRate).toEqual({ numerator: 1, denominator: 1 });
  });

  it('ramps down before and up after the narration window', () => {
    const [music] = planAudioMix({
      clips: [clip()],
      narrationWindows: [{ start: 30, end: 60 }],
      policy: { duckRatio: 0.25, attackFrames: 10, releaseFrames: 10 },
    });
    expect(valueAt(music?.volume ?? [], 20)).toBe(0.2);
    expect(valueAt(music?.volume ?? [], 25)).toBeCloseTo(0.125, 8);
    expect(valueAt(music?.volume ?? [], 30)).toBeCloseTo(0.05, 8);
    expect(valueAt(music?.volume ?? [], 65)).toBeCloseTo(0.125, 8);
    expect(valueAt(music?.volume ?? [], 70)).toBeCloseTo(0.2, 8);
  });

  it('does not duck narration or effect clips', () => {
    const clips: AudioClipPlan[] = [
      clip({ id: 'voice', role: 'narration', assetId: 'voice' }),
      clip({ id: 'hit', role: 'effect', assetId: 'hit', window: { start: 40, end: 45 } }),
    ];
    const [voice, hit] = planAudioMix({
      clips,
      narrationWindows: [{ start: 30, end: 60 }],
      policy: DEFAULT_AUDIO_POLICY,
    });
    expect(voice?.volume).toEqual([{ frame: 0, value: 0.2 }]);
    expect(hit?.volume).toEqual([{ frame: 0, value: 0.2 }]);
  });

  it('keeps music unchanged when there is no narration', () => {
    const [music] = planAudioMix({
      clips: [clip()],
      narrationWindows: [],
      policy: DEFAULT_AUDIO_POLICY,
    });
    expect(music?.volume?.[0]).toEqual({ frame: 0, value: 0.2 });
    expect(music?.volume?.at(-1)).toEqual({ frame: 100, value: 0.2 });
  });

  it('rejects an invalid duck ratio', () => {
    expect(() => planAudioMix({
      clips: [clip()],
      narrationWindows: [],
      policy: { duckRatio: 1.5, attackFrames: 0, releaseFrames: 0 },
    })).toThrow(/duckRatio/u);
  });
});

describe('video compiler: audio plan', () => {
  it('publishes narration and ducks authored music under it', async () => {
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'audio-video',
      scenes: [{
        id: 'voice',
        narrationAsset: 'voice-problem',
        node: {
          specVersion: '5',
          nodeId: 'voice',
          children: [{ id: 'title', type: 'text', text: '旁白', textStyle: 'title' }],
          timeline: { end: { op: 'latest', refs: ['narration.end'] } },
        },
      }],
      audio: [{
        id: 'bed',
        assetId: 'music-bed',
        role: 'music',
        window: { start: 0, end: 96 },
        volume: [{ frame: 0, value: 0.2 }],
      }],
    };
    const result = await createTestVideoCompiler().compile(intent, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.audio.map((clip) => clip.id)).toEqual(['narration-voice', 'bed']);
    const music = result.artifact.audio.find((clip) => clip.id === 'bed');
    expect(music?.volume).toEqual(expect.arrayContaining([
      { frame: 0, value: 0.05 },
      { frame: 30, value: 0.05 },
      { frame: 96, value: 0.2 },
    ]));
    expect(result.artifact.assets.map((asset) => asset.assetId)).toEqual([
      'music-bed', 'voice-problem',
    ]);
  });
});
