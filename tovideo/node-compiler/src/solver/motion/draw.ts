import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import type { MotionExtent, MotionFragment } from '../../contract/motion.js';
import { trackTarget } from '../../contract/motion.js';
import { rationalToNumber } from '../../contract/rational.js';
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

/**
 * `draw@v1`: path progress 0 → 1. Duration is estimated from path length,
 * which is why Motion Estimate must run after spatial resolution.
 */
export function createDrawPreset(): MotionPreset {
  const estimate = (input: MotionEstimateInput): MotionExtent => {
    const { minFrames, maxFrames } = boundsFor(input, input.style);
    const fps = rationalToNumber(input.frameRate);
    const pathLength = input.pathLength ?? 0;
    const raw = pathLength > 0
      ? Math.round((pathLength / input.style.motion.drawPixelsPerSecond) * fps)
      : minFrames;
    return { minFrames, desiredFrames: clamp(raw, minFrames, maxFrames), maxFrames };
  };

  return {
    name: 'draw',
    version: 'v1',
    estimate,
    capabilities(): ['svg-path', 'stroke-draw'] {
      return ['svg-path', 'stroke-draw'];
    },
    compile(input: MotionCompileInput): Outcome<MotionFragment> {
      const extent = estimate(input);
      const duration = input.window.end - input.window.start;
      if (duration < extent.minFrames) {
        const error: Diagnostic = {
          code: 'MOTION_WINDOW_TOO_SHORT',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${input.target}`,
          ref: input.target,
          message: `The window for "${input.target}" is shorter than the minimum draw duration.`,
          detail: `Minimum ${extent.minFrames} frames, window has ${duration}.`,
        };
        return { ok: false, errors: [error], diagnostics: [error] };
      }
      const diagnostics: Diagnostic[] = duration < extent.desiredFrames
        ? [{
          code: 'MOTION_COMPRESSED',
          phase: 'motion',
          severity: 'warning',
          path: `$.motion.tracks.${input.target}`,
          ref: input.target,
          message: `Draw for "${input.target}" was compressed to fit its window.`,
          detail: `Desired ${extent.desiredFrames} frames, available ${duration}.`,
          degraded: true,
        }]
        : [];
      return {
        ok: true,
        value: {
          tracks: [{
            target: trackTarget(input.target, 'progress'),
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
