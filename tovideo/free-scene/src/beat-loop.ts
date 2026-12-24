import type { MotionPreset } from 'semantic-node-compiler/algorithms';
import type { MotionKey, MotionPresetName } from 'semantic-node-compiler';
import type { SemanticDeclaration } from 'semantic-node-compiler/algorithms';

/**
 * Beat-locked loop presets, one per loop motion, built for ONE request's
 * frames-per-beat.
 *
 * The protocol has no per-instance motion parameters and no loop/`repeat`
 * field (`MotionIntent` carries a preset name, a target and a window only), so
 * the tempo is bound into the preset: the repetition is baked into the
 * keyframes at compile time — one track with many keys — and nothing loops at
 * runtime.
 *
 * Re-implemented here on purpose rather than imported from `music-visual-pack`
 * (the reference this follows): `free-scene` must stay self-contained.
 */

/**
 * What one loop does. `from` is the resting value, `to` the value reached at
 * the half-beat (see `loopKeys`).
 */
interface LoopSpec {
  /** The caller-facing motion name; also the registered preset name, except `pulse`. */
  motion: 'bounce-soft' | 'bounce-strong' | 'pulse' | 'flash';
  /** The name the preset is registered under. */
  preset: string;
  property: 'translateY' | 'scaleY' | 'opacity';
  from: number;
  to: number;
  summary: string;
}

const LOOP_SPECS: readonly LoopSpec[] = Object.freeze([
  { motion: 'bounce-soft', preset: 'bounce-soft', property: 'translateY', from: 0, to: -12, summary: 'Beat-locked bounce, 12px lift.' },
  { motion: 'bounce-strong', preset: 'bounce-strong', property: 'translateY', from: 0, to: -24, summary: 'Beat-locked bounce, 24px lift.' },
  // `pulse` is taken by the compiler's built-in `pulse@v1`, so this one is
  // registered under another name (see `FreezeMotion` in types.ts).
  { motion: 'pulse', preset: 'free-scene-pulse', property: 'scaleY', from: 1, to: 1.06, summary: 'Beat-locked scale pulse to 1.06.' },
  { motion: 'flash', preset: 'flash', property: 'opacity', from: 1, to: 0.35, summary: 'Beat-locked opacity dip to 0.35.' },
]);

/** The registered preset name of a loop motion. */
export function loopPresetName(motion: 'bounce-soft' | 'bounce-strong' | 'pulse' | 'flash'): string {
  return LOOP_SPECS.find((spec) => spec.motion === motion)?.preset ?? '';
}

/**
 * A preset name as the intent's type wants it.
 *
 * `MotionPresetName` is a closed union of the compiler's BUILT-IN presets, so
 * a loop preset's name is not in it — even though the compiler accepts the
 * name at run time, because what it actually validates against is the catalog
 * of the Algorithm Set the intent is compiled with, and the loop set publishes
 * these names (see `LOOP_ALGORITHM_SET_VERSION`). The union simply has no way
 * to name a pack-provided preset, so the one cast is made here, once, where
 * the reason lives, rather than at every use.
 */
export function loopPresetRef(preset: string): MotionPresetName {
  if (!LOOP_PRESET_NAMES.includes(preset)) {
    throw new Error(`"${preset}" is not a loop preset this package registers.`);
  }
  return preset as MotionPresetName;
}

/**
 * Keys for the window `[start, end)`: one key at every half-beat, alternating
 * between the two values, plus a closing key on `end`.
 *
 * The keys land on the HALF-beat, not only on the beat. One beat is
 * `from -> to -> from`, so with two values the peak `to` sits half-way
 * between two beats and the resting value `from` sits ON every beat. At 120
 * bpm and 30 fps (15 frames a beat) over 30 frames that is frames 0, 8, 15,
 * 23 and the closing key: values `from, to, from, to, from`. Between keys the
 * track interpolates linearly, so the element rises to its peak after the
 * beat and is back home on the next one.
 *
 * A half-beat need not be a whole number of frames (15 frames a beat gives
 * 7.5). Each key is placed at the nearest frame, with an exact half rounded
 * UP (`Math.round`): 7.5 -> 8 and 22.5 -> 23 above. The beat keys themselves
 * are always exact, because one beat is a whole number of frames here.
 *
 * The closing key sits on `end` itself; the compiler clamps it to the last
 * renderable frame (`frameCount - 1`), which is what makes the loop end on
 * its resting value instead of frozen at the peak.
 */
function loopKeys(start: number, end: number, framesPerBeat: number, from: number, to: number): MotionKey[] {
  const values = [from, to];
  const keys: MotionKey[] = [];
  for (let index = 0; ; index += 1) {
    const frame = start + Math.round((index * framesPerBeat) / 2);
    if (frame >= end) break;
    keys.push({ frame, value: values[index % 2] ?? from });
  }
  keys.push({ frame: end, value: from });
  return keys;
}

/** The semantic declaration a loop preset is registered with. */
export function loopDeclaration(preset: string, summary: string): SemanticDeclaration {
  return { family: 'motion', name: preset, summary, targets: ['element'] };
}

/**
 * The loop preset `spec` for a given `framesPerBeat` (a whole number of
 * frames; the grid check in `freeze.ts` has already refused anything else).
 */
function createLoopPreset(spec: LoopSpec, framesPerBeat: number): MotionPreset {
  const presetName = spec.preset as MotionPresetName;
  return {
    name: presetName,
    version: 'v1',
    // An "extent" for a loop is not one cycle: the loop runs for whatever
    // window it is given. The estimate is what the compiler uses when a motion
    // has NO explicit window, and a one-beat window is the honest answer for
    // "how long is one repetition". `freezeScene` always passes an explicit
    // window (the whole scene), so this is the fallback, not the loop.
    estimate() {
      return { minFrames: 2, desiredFrames: framesPerBeat, maxFrames: Math.max(framesPerBeat, framesPerBeat * 600) };
    },
    capabilities() {
      return [];
    },
    compile(input) {
      const { start, end } = input.window;
      if (end - start < 2) {
        const tooShort = {
          code: 'MOTION_WINDOW_TOO_SHORT',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${input.target}`,
          ref: input.target,
          message: `Loop preset "${spec.preset}" for "${input.target}" needs at least 2 frames.`,
          detail: `Window has ${end - start}.`,
        } as const;
        return { ok: false, errors: [tooShort], diagnostics: [tooShort] };
      }
      return {
        ok: true,
        value: {
          tracks: [{
            target: `${input.target}.${spec.property}`,
            keys: loopKeys(start, end, framesPerBeat, spec.from, spec.to),
            before: 'hold',
            after: 'hold',
            easing: 'linear',
          }],
          diagnostics: [],
        },
        diagnostics: [],
      };
    },
  };
}

/** All four loop presets for one beat length. */
export function loopPresets(framesPerBeat: number): MotionPreset[] {
  return LOOP_SPECS.map((spec) => createLoopPreset(spec, framesPerBeat));
}

/** Every loop preset name, in `LOOP_SPECS` order. */
const LOOP_PRESET_NAMES: readonly string[] = Object.freeze(LOOP_SPECS.map((spec) => spec.preset));
