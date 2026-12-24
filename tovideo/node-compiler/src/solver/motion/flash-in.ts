import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import type { MotionExtent, MotionFragment, MotionKey } from '../../contract/motion.js';
import { trackTarget } from '../../contract/motion.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { MotionCompileInput, MotionEstimateInput, MotionPreset } from '../../registry/contracts.js';

/** Accessibility ceiling: opacity pulses per second of scene time. */
const MAX_PULSES_PER_SECOND = 3;

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function boundsFor(input: MotionEstimateInput, style: ExpandedStyle): { minFrames: number; maxFrames: number } {
  const minFrames = input.minFrames ?? style.motion.minFrames;
  const maxFrames = Math.max(minFrames, input.maxFrames ?? style.motion.maxFrames);
  return { minFrames, maxFrames };
}

/** Fade time plus the time reserved for every requested pulse. */
function desiredFrames(style: ExpandedStyle): number {
  return style.motion.fadeFrames + style.motion.flash.pulses * style.motion.flash.minPulseFrames;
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

function compressed(
  input: MotionCompileInput,
  style: ExpandedStyle,
  requested: number,
  pulses: number,
  duration: number,
): Diagnostic[] {
  if (pulses >= requested) return [];
  const seconds = duration * input.frameRate.denominator / input.frameRate.numerator;
  return [{
    code: 'MOTION_COMPRESSED',
    phase: 'motion',
    severity: 'warning',
    path: `$.motion.tracks.${input.target}`,
    ref: input.target,
    message: `Flash pulses for "${input.target}" were reduced to fit its window.`,
    detail: `Requested ${requested} pulses, emitted ${pulses}: ${duration} frames (${seconds.toFixed(2)}s) allow `
      + `${style.motion.flash.minPulseFrames} frames per pulse and at most ${MAX_PULSES_PER_SECOND} pulses per second.`,
    degraded: true,
  }];
}

/** Keeps pulse keys strictly ascending and inside the half-open window. */
function appendPulseKey(keys: MotionKey[], key: MotionKey, end: number): void {
  const previous = keys[keys.length - 1];
  if (previous === undefined || key.frame <= previous.frame || key.frame >= end) return;
  keys.push(key);
}

/**
 * Emits `pulses` visible rising transitions (the WCAG-relevant brightness
 * increases), the last of which holds fully visible through `end`. Internal
 * pulses rise to `peak` and return to 0; the final rise goes straight to 1 and
 * holds, so an extra glow at the tail can never exceed the pulse budget.
 */
function keysFor(input: MotionCompileInput, style: ExpandedStyle, pulses: number): MotionKey[] {
  const { start, end } = input.window;
  const duration = end - start;
  const keys: MotionKey[] = [{ frame: start, value: 0 }];
  if (pulses > 0 && duration > 0) {
    const segment = duration / (2 * pulses);
    for (let index = 0; index < pulses; index += 1) {
      const last = index === pulses - 1;
      appendPulseKey(keys, {
        frame: Math.round(start + (2 * index + 1) * segment),
        value: last ? 1 : style.motion.flash.peak,
      }, end);
      if (!last) {
        appendPulseKey(keys, {
          frame: Math.round(start + (2 * index + 2) * segment),
          value: 0,
        }, end);
      }
    }
  }
  const finalKey: MotionKey = { frame: end, value: 1 };
  const previous = keys[keys.length - 1];
  if (previous !== undefined && previous.frame === end) {
    keys[keys.length - 1] = finalKey;
  } else {
    keys.push(finalKey);
  }
  return keys;
}

/** `flash-in@v1`: opacity pulses, then a mandatory visible hold. */
export function createFlashInPreset(): MotionPreset {
  const estimate = (input: MotionEstimateInput): MotionExtent => {
    const { minFrames, maxFrames } = boundsFor(input, input.style);
    return {
      minFrames,
      desiredFrames: clamp(desiredFrames(input.style), minFrames, maxFrames),
      maxFrames,
    };
  };

  return {
    name: 'flash-in',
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
      const requested = input.style.motion.flash.pulses;
      const durationSeconds = duration * input.frameRate.denominator / input.frameRate.numerator;
      // One budget unit is one visible rising transition, including the final
      // hold. Three rises per second is the accessibility ceiling; adjacent
      // rises are kept at least ceil(fps / 3) frames apart so no 1s sliding
      // window can contain four.
      const fps = input.frameRate.numerator / input.frameRate.denominator;
      const minRiseSpacingFrames = Math.max(2, Math.ceil(fps / MAX_PULSES_PER_SECOND));
      const maxRisesByRate = Math.max(1, Math.floor(durationSeconds * MAX_PULSES_PER_SECOND));
      const maxRisesBySpacing = Math.max(1, Math.floor(duration / minRiseSpacingFrames));
      const maxRisesByDuration = Math.max(1, Math.floor(duration / input.style.motion.flash.minPulseFrames));
      const wanted = Math.max(1, requested);
      const pulses = Math.min(wanted, maxRisesByRate, maxRisesBySpacing, maxRisesByDuration);
      const diagnostics = compressed(input, input.style, requested, pulses, duration);
      return {
        ok: true,
        value: {
          tracks: [{
            target: trackTarget(input.target, 'opacity'),
            keys: keysFor(input, input.style, pulses),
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
