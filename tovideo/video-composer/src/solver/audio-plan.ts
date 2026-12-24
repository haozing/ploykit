import type { Diagnostic } from 'semantic-node-compiler';
import type { TemporalWindow } from 'semantic-node-compiler';

import type { AudioPolicy } from '../contract/audio.js';
import { DEFAULT_AUDIO_POLICY } from '../contract/audio.js';
import type { AudioClipPlan } from '../contract/video.js';

export { DEFAULT_AUDIO_POLICY };

/** Validates an AudioPolicy against the documented invariants. */
export function validateAudioPolicy(policy: AudioPolicy): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  if (typeof policy !== 'object' || policy === null) {
    return [{
      code: 'VIDEO_AUDIO_INVALID',
      phase: 'intent',
      severity: 'error',
      path: '$.audioPolicy',
      message: 'audioPolicy must be an object.',
    }];
  }
  if (typeof policy.duckRatio !== 'number' || !Number.isFinite(policy.duckRatio)
    || policy.duckRatio < 0 || policy.duckRatio > 1) {
    diagnostics.push({
      code: 'VIDEO_AUDIO_INVALID',
      phase: 'intent',
      severity: 'error',
      path: '$.audioPolicy.duckRatio',
      message: 'AudioPolicy.duckRatio must be a finite number in [0, 1].',
    });
  }
  for (const key of ['attackFrames', 'releaseFrames'] as const) {
    if (!Number.isSafeInteger(policy[key]) || policy[key] < 0) {
      diagnostics.push({
        code: 'VIDEO_AUDIO_INVALID',
        phase: 'intent',
        severity: 'error',
        path: `$.audioPolicy.${key}`,
        message: `AudioPolicy.${key} must be a non-negative integer.`,
      });
    }
  }
  return diagnostics;
}

function volumeAt(clip: AudioClipPlan, frame: number): number {
  // Defensive sort: authored envelopes arrive in arbitrary order from
  // untrusted callers of this public helper.
  const points = [...clip.volume].sort((left, right) => left.frame - right.frame);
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
  const policyIssues = validateAudioPolicy(policy);
  if (policyIssues.length > 0) {
    const first = policyIssues[0] as Diagnostic;
    throw Object.assign(new Error(first.message), { code: first.code, path: first.path });
  }

  return input.clips.map((clip) => {
    if (clip.role !== 'music') {
      const volume = clip.volume
        .map((point) => ({ frame: point.frame, value: point.value }))
        .sort((left, right) => left.frame - right.frame);
      return {
        ...clip,
        window: { start: clip.window.start, end: clip.window.end },
        sourceStartSeconds: { ...clip.sourceStartSeconds },
        playbackRate: { ...clip.playbackRate },
        volume,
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
