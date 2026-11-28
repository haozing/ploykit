import type { TemporalWindow } from 'semantic-node-compiler';

import type { AudioPolicy } from '../contract/audio.js';
import { DEFAULT_AUDIO_POLICY } from '../contract/audio.js';
import type { AudioClipPlan } from '../contract/video.js';

export { DEFAULT_AUDIO_POLICY };

function volumeAt(clip: AudioClipPlan, frame: number): number {
  const points = clip.volume;
  if (points.length === 0) return 1;
  const sorted = points;
  const first = sorted[0];
  const last = sorted[sorted.length - 1];
  if (first === undefined) return 1;
  if (last === undefined) return first.value;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < sorted.length; index += 1) {
    const left = sorted[index - 1];
    const right = sorted[index];
    if (left === undefined || right === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      if (span <= 0) return right.value;
      return left.value + (right.value - left.value) * ((frame - left.frame) / span);
    }
  }
  return last.value;
}

function duckFactor(
  frame: number,
  windows: readonly TemporalWindow[],
  policy: AudioPolicy,
): number {
  let factor = 1;
  for (const window of windows) {
    const attackStart = window.start - policy.attackFrames;
    const releaseEnd = window.end + policy.releaseFrames;
    if (frame < attackStart || frame > releaseEnd) continue;
    if (frame < window.start && policy.attackFrames > 0) {
      const ramp = (frame - attackStart) / policy.attackFrames;
      factor = Math.min(factor, 1 - (1 - policy.duckRatio) * ramp);
      continue;
    }
    if (frame >= window.end) {
      if (policy.releaseFrames > 0 && frame < releaseEnd) {
        const ramp = (frame - window.end) / policy.releaseFrames;
        factor = Math.min(factor, policy.duckRatio + (1 - policy.duckRatio) * ramp);
      }
      continue;
    }
    factor = Math.min(factor, policy.duckRatio);
  }
  return factor;
}

function roundVolume(value: number): number {
  const rounded = Math.round(value * 1e6) / 1e6;
  return Object.is(rounded, -0) ? 0 : rounded;
}

/**
 * Pure audio mix plan: narration/effect clips keep their authored envelope,
 * music is ducked under narration. The result is sparse integer-frame volume
 * points, not a per-frame array, and contains no FFmpeg or backend objects.
 */
export function planAudioMix(input: {
  clips: readonly AudioClipPlan[];
  narrationWindows: readonly TemporalWindow[];
  policy: AudioPolicy;
}): AudioClipPlan[] {
  const policy = input.policy;
  if (!(policy.duckRatio >= 0 && policy.duckRatio <= 1)) {
    throw new Error('AudioPolicy.duckRatio must be in [0, 1].');
  }
  if (policy.attackFrames < 0 || policy.releaseFrames < 0) {
    throw new Error('AudioPolicy attack/release frames must be non-negative.');
  }

  return input.clips.map((clip) => {
    if (clip.role !== 'music') {
      return {
        ...clip,
        window: { start: clip.window.start, end: clip.window.end },
        sourceStartSeconds: { ...clip.sourceStartSeconds },
        playbackRate: { ...clip.playbackRate },
        volume: clip.volume.map((point) => ({ frame: point.frame, value: point.value })),
      };
    }
    const frames = new Set<number>([clip.window.start, clip.window.end]);
    for (const point of clip.volume) {
      if (point.frame >= clip.window.start && point.frame <= clip.window.end) frames.add(point.frame);
    }
    for (const window of input.narrationWindows) {
      for (const frame of [
        window.start - policy.attackFrames,
        window.start,
        window.end,
        window.end + policy.releaseFrames,
      ]) {
        if (frame >= clip.window.start && frame <= clip.window.end) frames.add(frame);
      }
    }
    const volume = [...frames]
      .sort((left, right) => left - right)
      .map((frame) => ({
        frame,
        value: roundVolume(volumeAt(clip, frame) * duckFactor(frame, input.narrationWindows, policy)),
      }));
    return {
      ...clip,
      window: { start: clip.window.start, end: clip.window.end },
      sourceStartSeconds: { ...clip.sourceStartSeconds },
      playbackRate: { ...clip.playbackRate },
      volume,
    };
  });
}
