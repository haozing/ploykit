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

function keysFor(input: MotionCompileInput, style: ExpandedStyle, pulses: number): MotionKey[] {
  const { start, end } = input.window;
  const keys: MotionKey[] = [{ frame: start, value: 0 }];
  if (pulses > 0) {
    const duration = end - start;
    const segment = duration / (2 * pulses + 1);
    for (let index = 0; index < pulses; index += 1) {
      appendPulseKey(keys, {
        frame: Math.round(start + (2 * index + 1) * segment),
        value: style.motion.flash.peak,
      }, end);
      appendPulseKey(keys, {
        frame: Math.round(start + (2 * index + 2) * segment),
        value: 0,
      }, end);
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
      const maxPulsesByRate = Math.max(1, Math.floor(durationSeconds * MAX_PULSES_PER_SECOND));
      const pulseBudget = Math.floor(duration / input.style.motion.flash.minPulseFrames);
      const pulses = Math.min(requested, Math.max(0, pulseBudget - 1), maxPulsesByRate);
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
