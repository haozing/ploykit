import type { Diagnostic } from '../../contract/diagnostics.js';
import type { MotionExtent, MotionProperty, MotionTrack } from '../../contract/motion.js';
import { trackTarget } from '../../contract/motion.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { MotionCompileInput, MotionEstimateInput } from '../../registry/contracts.js';

export function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

export function boundsFor(input: MotionEstimateInput, style: ExpandedStyle): { minFrames: number; maxFrames: number } {
  const minFrames = input.minFrames ?? style.motion.minFrames;
  const maxFrames = Math.max(minFrames, input.maxFrames ?? style.motion.maxFrames);
  return { minFrames, maxFrames };
}

export function extentFor(input: MotionEstimateInput, style: ExpandedStyle, desired?: number): MotionExtent {
  const { minFrames, maxFrames } = boundsFor(input, style);
  return {
    minFrames,
    desiredFrames: clamp(desired ?? style.motion.fadeFrames, minFrames, maxFrames),
    maxFrames,
  };
}

export function compressed(input: MotionCompileInput, style: ExpandedStyle, extent: MotionExtent, duration: number): Diagnostic[] {
  if (duration >= extent.desiredFrames) return [];
  return [{
    code: 'MOTION_COMPRESSED',
    phase: 'motion',
    severity: 'warning',
    path: `$.motion.tracks.${input.target}`,
    ref: input.target,
    message: `Motion for "${input.target}" was compressed to fit its window.`,
    detail: `Desired ${extent.desiredFrames} frames, available ${duration} (style ${style.ref.name}@${style.ref.version}).`,
    degraded: true,
  }];
}

export function tooShort(input: MotionCompileInput, extent: MotionExtent): Diagnostic {
  return {
    code: 'MOTION_WINDOW_TOO_SHORT',
    phase: 'motion',
    severity: 'error',
    path: `$.motion.tracks.${input.target}`,
    ref: input.target,
    message: `The window for "${input.target}" is shorter than the minimum motion duration.`,
    detail: `Minimum ${extent.minFrames} frames, window has ${input.window.end - input.window.start}.`,
  };
}

export function keysTrack(
  input: MotionCompileInput,
  property: MotionProperty,
  keys: Array<[number, number]>,
): MotionTrack {
  return {
    target: trackTarget(input.target, property),
    keys: keys.map(([frame, value]) => ({ frame, value })),
    before: 'hold',
    after: 'hold',
    easing: 'linear',
  };
}

export function twoKeyTrack(
  input: MotionCompileInput,
  property: MotionProperty,
  fromValue: number,
  toValue: number,
): MotionTrack {
  return keysTrack(input, property, [
    [input.window.start, fromValue],
    [input.window.end, toValue],
  ]);
}
