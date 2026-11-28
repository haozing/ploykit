import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import type { MotionFragment } from '../../contract/motion.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { MotionCompileInput, MotionEstimateInput, MotionPreset } from '../../registry/contracts.js';
import {
  clamp,
  compressed,
  extentFor,
  keysTrack,
  tooShort,
  twoKeyTrack,
} from './shared.js';

export interface MotionAccessibilityPolicy {
  maxFlashPulses: number;
  minPulseFrames: number;
  maxScale: number;
  reducedMotion: 'allow' | 'reduce';
}

export const DEFAULT_MOTION_ACCESSIBILITY: MotionAccessibilityPolicy = {
  maxFlashPulses: 2,
  minPulseFrames: 3,
  maxScale: 1.25,
  reducedMotion: 'allow',
};

/**
 * A style may declare reduced motion as an affine-transform degradation
 * (recipe `accessibility.reducedMotion: 'reduce'` writes exactly this rule).
 * When it does, presets degrade regardless of the registry-level policy.
 */
export function styleRequestsReducedMotion(style: ExpandedStyle): boolean {
  return style.degradations.some(
    (rule) => rule.capability === 'affine-transform' && rule.strategy === 'static-fallback',
  );
}

function isReduced(style: ExpandedStyle, policy: MotionAccessibilityPolicy): boolean {
  return policy.reducedMotion === 'reduce' || styleRequestsReducedMotion(style);
}

type TrackBuilder = (input: MotionCompileInput, style: ExpandedStyle, policy: MotionAccessibilityPolicy) => MotionFragment['tracks'];

function build(
  input: MotionCompileInput,
  style: ExpandedStyle,
  policy: MotionAccessibilityPolicy,
  builder: TrackBuilder,
): Outcome<MotionFragment> {
  const extent = extentFor(input, style);
  const duration = input.window.end - input.window.start;
  if (duration < extent.minFrames) {
    const error = tooShort(input, extent);
    return { ok: false, errors: [error], diagnostics: [error] };
  }
  const diagnostics: Diagnostic[] = compressed(input, style, extent, duration);
  return {
    ok: true,
    value: { tracks: builder(input, style, policy), diagnostics },
    diagnostics,
  };
}

function simplePreset(
  name: MotionPreset['name'],
  builder: TrackBuilder,
  policy: MotionAccessibilityPolicy,
): MotionPreset {
  return {
    name,
    version: 'v1',
    estimate(input: MotionEstimateInput) {
      return extentFor(input, input.style);
    },
    capabilities() {
      return [];
    },
    compile(input: MotionCompileInput) {
      return build(input, input.style, policy, builder);
    },
  };
}

export function createFadeOutPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('fade-out', (input) => [
    twoKeyTrack(input, 'opacity', 1, 0),
  ], policy);
}

export function createSlideInPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('slide-in', (input, style, settings) => (
    isReduced(style, settings)
      ? [twoKeyTrack(input, 'opacity', 0, 1)]
      : [
        twoKeyTrack(input, 'opacity', 0, 1),
        twoKeyTrack(input, 'translateX', -48, 0),
      ]
  ), policy);
}

export function createSlideOutPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('slide-out', (input, style, settings) => (
    isReduced(style, settings)
      ? [twoKeyTrack(input, 'opacity', 1, 0)]
      : [
        twoKeyTrack(input, 'opacity', 1, 0),
        twoKeyTrack(input, 'translateX', 0, 48),
      ]
  ), policy);
}

export function createPopInPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('pop-in', (input, style, settings) => {
    if (isReduced(style, settings)) return [twoKeyTrack(input, 'opacity', 0, 1)];
    const peak = clamp(1.08, 1, settings.maxScale);
    return [
      twoKeyTrack(input, 'opacity', 0, 1),
      keysTrack(input, 'scaleX', [
        [input.window.start, 0.6],
        [Math.round((input.window.start + input.window.end) / 2), peak],
        [input.window.end, 1],
      ]),
      keysTrack(input, 'scaleY', [
        [input.window.start, 0.6],
        [Math.round((input.window.start + input.window.end) / 2), peak],
        [input.window.end, 1],
      ]),
    ];
  }, policy);
}

export function createPopOutPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('pop-out', (input, style, settings) => {
    if (isReduced(style, settings)) return [twoKeyTrack(input, 'opacity', 1, 0)];
    return [
      twoKeyTrack(input, 'opacity', 1, 0),
      twoKeyTrack(input, 'scaleX', 1, 0.6),
      twoKeyTrack(input, 'scaleY', 1, 0.6),
    ];
  }, policy);
}

export function createMoveToPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('move-to', (input, style, settings) => (
    isReduced(style, settings)
      ? [twoKeyTrack(input, 'opacity', 0, 1)]
      : [
        twoKeyTrack(input, 'opacity', 0, 1),
        twoKeyTrack(input, 'translateY', -24, 0),
      ]
  ), policy);
}

export function createZoomToPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return simplePreset('zoom-to', (input, style, settings) => {
    if (isReduced(style, settings)) return [twoKeyTrack(input, 'opacity', 0, 1)];
    const peak = clamp(1.12, 1, settings.maxScale);
    return [
      twoKeyTrack(input, 'opacity', 0, 1),
      twoKeyTrack(input, 'scaleX', 1, peak),
      twoKeyTrack(input, 'scaleY', 1, peak),
    ];
  }, policy);
}
