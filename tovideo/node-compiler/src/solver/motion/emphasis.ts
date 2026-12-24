import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import type { MotionFragment } from '../../contract/motion.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { MotionCompileInput, MotionEstimateInput, MotionPreset } from '../../registry/contracts.js';
import type { MotionAccessibilityPolicy } from './transform.js';
import { DEFAULT_MOTION_ACCESSIBILITY, styleRequestsReducedMotion } from './transform.js';

function isReduced(style: ExpandedStyle, policy: MotionAccessibilityPolicy): boolean {
  return policy.reducedMotion === 'reduce' || styleRequestsReducedMotion(style);
}
import {
  clamp,
  compressed,
  extentFor,
  keysTrack,
  tooShort,
  twoKeyTrack,
} from './shared.js';

function revealPreset(name: MotionPreset['name']): MotionPreset {
  return {
    name,
    version: 'v1',
    estimate(input: MotionEstimateInput) {
      return extentFor(input, input.style);
    },
    capabilities() {
      return [];
    },
    compile(input: MotionCompileInput): Outcome<MotionFragment> {
      const extent = extentFor(input, input.style);
      const duration = input.window.end - input.window.start;
      if (duration < extent.minFrames) {
        const error = tooShort(input, extent);
        return { ok: false, errors: [error], diagnostics: [error] };
      }
      const diagnostics = compressed(input, input.style, extent, duration);
      return {
        ok: true,
        value: {
          // Element `.progress` is not part of the published artifact protocol
          // (progress is a relation-only property), so text reveal presets use
          // the cross-backend opacity track instead of emitting a dead track.
          tracks: [twoKeyTrack(input, 'opacity', 0, 1)],
          diagnostics,
        },
        diagnostics,
      };
    },
  };
}

export function createTypewriterPreset(_policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return revealPreset('typewriter');
}

export function createWordRevealPreset(_policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return revealPreset('word-reveal');
}

export function createStaggerInPreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return {
    name: 'stagger-in',
    version: 'v1',
    estimate(input: MotionEstimateInput) {
      return extentFor(input, input.style);
    },
    capabilities() {
      return [];
    },
    compile(input: MotionCompileInput): Outcome<MotionFragment> {
      const extent = extentFor(input, input.style);
      const duration = input.window.end - input.window.start;
      if (duration < extent.minFrames) {
        const error = tooShort(input, extent);
        return { ok: false, errors: [error], diagnostics: [error] };
      }
      const diagnostics = compressed(input, input.style, extent, duration);
      return {
        ok: true,
        value: {
          tracks: isReduced(input.style, policy)
            ? [twoKeyTrack(input, 'opacity', 0, 1)]
            : [
              twoKeyTrack(input, 'opacity', 0, 1),
              twoKeyTrack(input, 'translateY', 12, 0),
            ],
          diagnostics,
        },
        diagnostics,
      };
    },
  };
}

export function createPulsePreset(policy = DEFAULT_MOTION_ACCESSIBILITY): MotionPreset {
  return {
    name: 'pulse',
    version: 'v1',
    estimate(input: MotionEstimateInput) {
      const extent = extentFor(input, input.style);
      return {
        ...extent,
        minFrames: Math.max(extent.minFrames, policy.minPulseFrames),
      };
    },
    capabilities() {
      return [];
    },
    compile(input: MotionCompileInput): Outcome<MotionFragment> {
      const extent = this.estimate(input);
      const duration = input.window.end - input.window.start;
      if (duration < extent.minFrames) {
        const error: Diagnostic = {
          code: 'MOTION_WINDOW_TOO_SHORT',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${input.target}`,
          ref: input.target,
          message: `Pulse for "${input.target}" needs at least ${extent.minFrames} frames.`,
          detail: `Window has ${duration}.`,
        };
        return { ok: false, errors: [error], diagnostics: [error] };
      }
      if (isReduced(input.style, policy)) {
        return {
          ok: true,
          value: { tracks: [twoKeyTrack(input, 'opacity', 1, 1)], diagnostics: [] },
          diagnostics: [],
        };
      }
      const peak = clamp(1.06, 1, policy.maxScale);
      const mid = Math.round((input.window.start + input.window.end) / 2);
      return {
        ok: true,
        value: {
          tracks: [
            keysTrack(input, 'scaleX', [
              [input.window.start, 1],
              [mid, peak],
              [input.window.end, 1],
            ]),
            keysTrack(input, 'scaleY', [
              [input.window.start, 1],
              [mid, peak],
              [input.window.end, 1],
            ]),
          ],
          diagnostics: [],
        },
        diagnostics: [],
      };
    },
  };
}
