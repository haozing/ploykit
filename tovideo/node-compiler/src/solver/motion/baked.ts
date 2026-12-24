import type { MotionTrack } from '../../contract/motion.js';
import { trackTarget } from '../../contract/motion.js';
import type { MotionProperty } from '../../contract/motion.js';
import type { MotionCompileInput, MotionEstimateInput, MotionPreset } from '../../registry/contracts.js';
import type { ExpandedStyle } from '../../contract/style.js';
import {
  compressed,
  extentFor,
  tooShort,
  twoKeyTrack,
} from './shared.js';
import {
  DEFAULT_MOTION_ACCESSIBILITY,
  styleRequestsReducedMotion,
  type MotionAccessibilityPolicy,
} from './transform.js';

/**
 * Baked-curve motion presets (plan P0-a, boundary doc §4 M1).
 *
 * The Artifact ABI only allows linear interpolation between keys, so these
 * presets bake a designed easing curve into densely sampled keys. The
 * perceived motion carries character (deceleration, overshoot, settle) while
 * both backends keep byte-identical output — the curve is a pure function of
 * t ∈ [0,1] from a CLOSED set, evaluated once at compile time.
 */

export type BakedEase = (t: number) => number;

/** Fast start, long gentle settle. */
export const easeOutCubic: BakedEase = (t) => 1 - Math.pow(1 - t, 3);
/** Stronger deceleration for distance moves. */
export const easeOutQuint: BakedEase = (t) => 1 - Math.pow(1 - t, 5);
/**
 * CSS-style easeOutBack with configurable overshoot strength.
 * `pull = 1.70158` ≈ the classic 10% overshoot; larger pulls spring harder.
 */
export function easeOutBack(pull: number): BakedEase {
  const c3 = pull + 1;
  return (t) => 1 + c3 * Math.pow(t - 1, 3) + pull * Math.pow(t - 1, 2);
}

function round6(value: number): number {
  return Math.round(value * 1e6) / 1e6;
}

/**
 * Sample `ease` across the motion window into strictly-increasing integer
 * frames. First/last keys are pinned to (window.start, from) / (window.end, to)
 * exactly, so hold semantics and final states are identical to the v1 presets.
 */
export function bakeTrack(
  input: MotionCompileInput,
  property: MotionProperty,
  from: number,
  to: number,
  ease: BakedEase,
  samples: number,
): MotionTrack {
  const { start, end } = input.window;
  const span = end - start;
  const count = Math.max(1, Math.min(samples, span - 1));
  const keys = [] as Array<{ frame: number; value: number }>;
  for (let index = 0; index <= count; index += 1) {
    const t = index / count;
    const frame = index === 0
      ? start
      : index === count
        ? end
        : Math.round(start + span * t);
    const value = index === count ? to : round6(from + (to - from) * ease(t));
    const previous = keys[keys.length - 1];
    if (previous !== undefined && frame <= previous.frame) continue;
    keys.push({ frame, value });
  }
  return {
    target: trackTarget(input.target, property),
    keys,
    before: 'hold',
    after: 'hold',
    easing: 'linear',
  };
}

function bakedPreset(
  name: MotionPreset['name'],
  policy: MotionAccessibilityPolicy,
  tracks: (input: MotionCompileInput, style: ExpandedStyle, settings: MotionAccessibilityPolicy) => MotionTrack[],
): MotionPreset {
  return {
    name,
    version: 'v2',
    estimate(input: MotionEstimateInput) {
      return extentFor(input, input.style);
    },
    capabilities() {
      return [];
    },
    compile(input: MotionCompileInput) {
      const extent = extentFor(input, input.style);
      const duration = input.window.end - input.window.start;
      if (duration < extent.minFrames) {
        const error = tooShort(input, extent);
        return { ok: false, errors: [error], diagnostics: [error] };
      }
      const diagnostics = compressed(input, input.style, extent, duration);
      return {
        ok: true,
        value: { tracks: tracks(input, input.style, policy), diagnostics },
        diagnostics,
      };
    },
  };
}

function isReduced(style: ExpandedStyle, policy: MotionAccessibilityPolicy): boolean {
  return policy.reducedMotion === 'reduce' || styleRequestsReducedMotion(style);
}

/** `fade-in@v2`: opacity 0→1 on a decelerating curve (fast appear, soft settle). */
export function createFadeInV2Preset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return bakedPreset('fade-in', policy, (input) => [
    bakeTrack(input, 'opacity', 0, 1, easeOutCubic, 10),
  ]);
}

/**
 * `pop-in@v2`: scale 0.6→1 on a designed spring (easeOutBack pull 3.5 ≈ 6%
 * overshoot, settled EXACTLY at 1.0 — v1 parked 1.08 mid-track on linear
 * segments), opacity decelerating in parallel.
 */
export function createPopInV2Preset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return bakedPreset('pop-in', policy, (input, style, settings) => {
    if (isReduced(style, settings)) return [twoKeyTrack(input, 'opacity', 0, 1)];
    const spring = easeOutBack(3.5);
    return [
      bakeTrack(input, 'opacity', 0, 1, easeOutCubic, 8),
      bakeTrack(input, 'scaleX', 0.6, 1, spring, 12),
      bakeTrack(input, 'scaleY', 0.6, 1, spring, 12),
    ];
  });
}

/** `slide-in@v2`: travel decelerates hard (quint), opacity decelerates too. */
export function createSlideInV2Preset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return bakedPreset('slide-in', policy, (input, style, settings) => {
    if (isReduced(style, settings)) return [twoKeyTrack(input, 'opacity', 0, 1)];
    return [
      bakeTrack(input, 'opacity', 0, 1, easeOutCubic, 8),
      bakeTrack(input, 'translateX', -48, 0, easeOutQuint, 12),
    ];
  });
}
