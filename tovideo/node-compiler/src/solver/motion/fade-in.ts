import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import type { MotionExtent, MotionFragment } from '../../contract/motion.js';
import { trackTarget } from '../../contract/motion.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { MotionCompileInput, MotionEstimateInput, MotionPreset } from '../../registry/contracts.js';

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function boundsFor(input: MotionEstimateInput, style: ExpandedStyle): { minFrames: number; maxFrames: number } {
  const minFrames = input.minFrames ?? style.motion.minFrames;
  const maxFrames = Math.max(minFrames, input.maxFrames ?? style.motion.maxFrames);
  return { minFrames, maxFrames };
}

function compressed(input: MotionCompileInput, style: ExpandedStyle, extent: MotionExtent, duration: number): Diagnostic[] {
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

function tooShort(input: MotionCompileInput, extent: MotionExtent): Diagnostic {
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

/** `fade-in@v1`: opacity 0 → 1 across the resolved window. */
export function createFadeInPreset(): MotionPreset {
  const estimate = (input: MotionEstimateInput): MotionExtent => {
    const { minFrames, maxFrames } = boundsFor(input, input.style);
    return {
      minFrames,
      desiredFrames: clamp(input.style.motion.fadeFrames, minFrames, maxFrames),
      maxFrames,
    };
  };

  return {
    name: 'fade-in',
    version: 'v1',
    estimate,
    capabilities(): [] {
      return [];
    },
    compile(input: MotionCompileInput): Outcome<MotionFragment> {
      const extent = estimate(input);
      const duration = input.window.end - input.window.start;
      if (duration < extent.minFrames) {
        const error = tooShort(input, extent);
        return { ok: false, errors: [error], diagnostics: [error] };
      }
      const diagnostics = compressed(input, input.style, extent, duration);
      return {
        ok: true,
        value: {
          tracks: [{
            target: trackTarget(input.target, 'opacity'),
            keys: [
              { frame: input.window.start, value: 0 },
              { frame: input.window.end, value: 1 },
            ],
            before: 'hold',
            after: 'hold',
            easing: 'linear',
          }],
          diagnostics,
        },
        diagnostics,
      };
    },
  };
}
