import { describe, expect, it } from 'vitest';

import type { VideoIntent } from '../src/index.js';
import {
  createFakeCaptionProvider,
  createFakeNarrationProvider,
  createSequentialSceneNode,
  createTestVideoCompiler,
  createVideoTestContext,
} from '../src/testing.js';

function valueAt(
  points: ReadonlyArray<{ frame: number; value: number }>,
  frame: number,
): number | undefined {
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

/**
 * Regression for the global narration-window bug: cue windows are scene-local,
 * so a crossfade-shifted second act must still duck the music during its own
 * cue. Two 96-frame acts with a 30-frame crossfade put the second cue at
 * global frames 66..106.
 */
describe('video compiler: narration ducking across scenes', () => {
  it('ducks the music during every act cue after a crossfade shift', async () => {
    const cues = [{ id: 'line', text: '这一句需要压低音乐。', window: { start: 0, end: 40 } }];
    const secondStart = 96 - 30;
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'ducking-regression',
      scenes: [
        { id: 'first', node: createSequentialSceneNode('first', 96), narrationAsset: 'voice-first' },
        { id: 'second', node: createSequentialSceneNode('second', 96), narrationAsset: 'voice-second' },
      ],
      transitions: [{ id: 'first-second', from: 'first', to: 'second', preset: 'crossfade' }],
      audio: [{
        id: 'bed',
        assetId: 'music-bed',
        role: 'music',
        window: { start: 0, end: 96 + 96 - 30 },
        volume: [{ frame: 0, value: 0.2 }],
      }],
    };
    const compiler = createTestVideoCompiler({
      narration: createFakeNarrationProvider({
        assets: {
          'voice-first': { frameCount: 96, cues },
          'voice-second': { frameCount: 96, cues },
        },
      }),
      captions: createFakeCaptionProvider(),
    });

    const result = await compiler.compile(intent, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    expect(result.artifact.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 96 },
      { start: secondStart, end: 162 },
    ]);

    const music = result.artifact.audio.find((clip) => clip.id === 'bed');
    const volume = music?.volume ?? [];
    // First act cue 0..40.
    expect(valueAt(volume, 20)).toBeLessThan(0.2);
    // Second act cue is scene-local 0..40, i.e. global 66..106.
    for (const frame of [secondStart, 80, 96, 105]) {
      expect(valueAt(volume, frame)).toBeLessThan(0.2);
    }
    // No duck once the second cue ends.
    expect(valueAt(volume, 130)).toBeCloseTo(0.2, 8);
  });
});
