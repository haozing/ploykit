import { buildNodePackageTexts } from './node-package.js';
import { sanitizeSvg } from 'free-scene-sanitize';
import type { SanitizeResult } from 'free-scene-sanitize';
import { createNodeCompiler } from 'semantic-node-compiler';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
  createDefaultShapeRegistry,
} from 'semantic-node-compiler/algorithms';
import type { Diagnostic, NodeIntent } from 'semantic-node-compiler';

import { createInlineSvgAssets } from './assets.js';
import { loopDeclaration, loopPresetName, loopPresets, loopPresetRef } from './beat-loop.js';
import { addLoopWorld as addLoopWorldTo } from './loop-world.js';
import { createFreeSceneMeasurementProvider } from './measurements.js';
import {
  MalformedSvgError,
  NotAnSvgError,
  parseViewBox,
  readRootSvgTag,
} from './svg-root.js';
import {
  COMPILE_FAILED,
  FREE_SCENE_ASPECT_MISMATCH,
  FREE_SCENE_BEAT_INVALID,
  FREE_SCENE_BEAT_NOT_ON_GRID,
  FREE_SCENE_BEAT_REQUIRED,
  FREE_SCENE_BEAT_UNUSED,
  FREE_SCENE_EMPTY,
  FREE_SCENE_FRAMERATE_INVALID,
  FREE_SCENE_FRAMES_INVALID,
  FREE_SCENE_INTERNAL,
  FREE_SCENE_MOTION_CLIPPED,
  FREE_SCENE_MOTION_INVALID,
  FREE_SCENE_NAME_INVALID,
  FREE_SCENE_TEXT_WARN,
  FREE_SCENE_VIEWBOX_INVALID,
  FREE_SCENE_VIEWPORT_INVALID,
  FREE_SCENE_WORKSPACE_INVALID,
  LOOP_ALGORITHM_SET_VERSION,
  SANITIZE_FAILED,
} from './types.js';
import type {
  FreezeBeat,
  FreezeError,
  FreezeLoopMotion,
  FreezeMotion,
  FreezeSceneInput,
  FreezeSceneResult,
  FreezeWarning,
  FrozenScene,
} from './types.js';

/** The `ok: true` branch of the sanitizer's result, taken from its own contract. */
type SanitizeSuccess = Extract<SanitizeResult, { ok: true }>;

/**
 * `freezeScene`: sanitize, identify, compile.
 *
 * Order, and why each step is where it is:
 *   1. validate the request (nothing downstream runs on a bad one)
 *   2. sanitize — the only gate between untrusted AI output and everything else
 *   3. read the root viewBox off the *sanitized* bytes and check the aspect ratio
 *   4. compile exactly one image element over those bytes
 *   5. package
 *
 * It never renders and never uploads. A rejection at any step produces no
 * package: there is no partial result to leak, and the result of a rejection
 * is exactly `{ ok: false, errors }`. `freezeScene` resolves to a
 * `FreezeSceneResult` for every argument, including values that are not a
 * `FreezeSceneInput` at all, and for a value that throws when read.
 * This module holds no state; the compiler and registries are built inside
 * the function, once per call.
 */

const NAME_PATTERN = /^[a-z][a-z0-9-]{0,39}$/u;
/** Same rule the packager enforces on the storage key segment. */
const WORKSPACE_PATTERN = /^[a-z0-9][a-z0-9_-]*$/u;
const HEX_64 = /^[0-9a-f]{64}$/u;

const DEFAULT_FRAME_RATE = Object.freeze({ numerator: 30, denominator: 1 });
const DEFAULT_FRAME_COUNT = 90;
const DEFAULT_MOTION: FreezeMotion = 'none';
const DEFAULT_WORKSPACE = 'ws-demo';
/** The four beat-locked loop motions, in the order they are documented. */
const LOOP_MOTIONS: readonly FreezeLoopMotion[] = Object.freeze(['bounce-soft', 'bounce-strong', 'pulse', 'flash']);
/**
 * Whether `motion` names a loop. Takes `unknown` on purpose: it is asked about
 * the raw value a request sent, before anything has established its type.
 */
function isLoopMotion(motion: unknown): motion is FreezeLoopMotion {
  return (LOOP_MOTIONS as readonly unknown[]).includes(motion);
}
/** The highest tempo a loop may be frozen at; above it a beat is too short to animate. */
const MAX_BPM = 1000;
/** Tolerance for "is this a whole number of frames" on floating-point division. */
const GRID_TOLERANCE = 1e-9;
/**
 * Name of the node definition a loop scene is compiled as. It is registered
 * on this request's own definition registry, which holds the compiler's
 * defaults (`bar-chart`, `card`, `freeform`, `sparkline`) — none of which is
 * this name, checked against the registry itself, not by search.
 */
const LOOP_DEFINITION_NAME = 'free-scene-loop';
/** Every motion `checkMotion` accepts: the three that were always here, then the beat-locked loops. */
const MOTIONS: readonly FreezeMotion[] = Object.freeze(['none', 'push-in', 'fade-in', ...LOOP_MOTIONS]);

/**
 * What the HOST will accept, restated here so that a package this entry calls
 * "ok" is one the host will take. These are the host's rules, not this
 * package's; each one was found by freezing a package at the limit and
 * handing it to the host (ploykit .../testdata/free_scene_limits_hostgate_test.go,
 * which keeps checking that the two sides agree).
 *
 *   frame rate   The host's model is an integer frames per second: it refuses
 *                a manifest whose rate is not "a positive integer over 1", and
 *                requires a node's rate to equal the scene's render rate. A
 *                rate of 1/1000 froze fine here and was refused on sight.
 *   duration     The host renders at most 600 seconds. At 30 fps that is
 *                18000 frames: 18000 is placed, 18001 is refused
 *                ("durationSec must be <= 600"). A package of a billion frames
 *                froze fine here.
 *
 * The bounds are exact, so the boundary is refused on the right side: a
 * package at the limit is accepted, one frame more is not.
 */
const HOST_MAX_DURATION_SECONDS = 600;
const HOST_FRAME_RATE_DENOMINATOR = 1;
/**
 * The only frame rates the host renders at (ir.go: `validFPS`). A scene whose
 * fps is not one of them is refused ("unsupported fps"), and a node must
 * match its scene, so a package frozen at any other rate cannot be placed in
 * any scene the host accepts.
 */
const HOST_FRAME_RATES: readonly number[] = Object.freeze([18, 20, 24, 25, 30, 50, 60]);

/**
 * Pinned on purpose, as literals: each of these is written into the intent or
 * the compile context, and both are part of the package's identity. They must
 * NOT be read from the compiler's "current default" — when a default moves,
 * every bundle compiled here would change with nobody touching this file.
 * The compiler validates them itself (an unknown set or style comes back as
 * `ok: false`), so they are not re-validated here; they are simply asserted.
 *
 * `studio-default@4` is the Algorithm Set every existing pack and script
 * compiles with. It selects `fade-in@v1` and `zoom-to@v1`.
 *
 * It names the BASE set, and is not changed by the beat-locked loops. The four
 * loop presets are request-local additions: they are registered on this one
 * request's registry, built for its frames-per-beat, and they exist nowhere
 * else — so the base set cannot select them, and it does not. A loop scene is
 * compiled under `LOOP_ALGORITHM_SET_VERSION` instead: the base set's own
 * selections with the four loops added, and nothing else different. Every
 * other motion still compiles under this exact string.
 */
const ALGORITHM_SET_VERSION = 'studio-default@4';
const STYLE_NAME = 'default';
const STYLE_VERSION = '1';
/** The intent language version this package emits. */
const INTENT_VERSION = '5';
/**
 * Seed. Nothing in a single-image node is random, but the seed is hashed into
 * provenance, so it is fixed rather than left to the caller.
 */
const SEED = 0;
const STYLE_REF = Object.freeze({ name: STYLE_NAME, version: STYLE_VERSION });

/**
 * Logical id of the one asset. It is not derived from the input, so the
 * bundle's asset reference is the same for every scene and the SVG's own
 * hash is what tells scenes apart.
 */
const ASSET_ID = 'scene-svg';
/** Id of the one image element. */
const ELEMENT_ID = 'scene';
/**
 * Who paints the page: NOBODY. The host paints nothing behind a frozen scene.
 *
 * The first version said `page`, on the assumption that "a frozen scene is a
 * whole page". It is not: it is a drawing, and whether it owns the whole
 * page — or is a character meant to sit over other elements — only its author
 * knows. With `page` the host painted an opaque sheet UNDER the scene, in
 * the compiler's default style colour (white). A drawing with a backdrop of
 * its own hid it; one without came out on white, and anything it was placed
 * over was covered. The failure was silent.
 *
 * With `transparent` the scene paints exactly what its author drew and
 * nothing else. A backdrop the author wants is a rect in the SVG, where
 * everything else about the picture is decided too; there is one place for
 * that decision, not two. If it fails, it fails visibly (see-through), which
 * is the harmless side.
 */
const BACKGROUND = 'transparent';
/** Relative tolerance when comparing the viewBox and viewport aspect ratios. */
const ASPECT_TOLERANCE = 1e-3;

/**
 * The range of user coordinates the production renderer (Chrome) draws
 * faithfully. Outside it the picture comes apart — gradually, and with no
 * error anywhere — so a scene that is accepted, frozen and "identical to
 * the author's" can still be wrong.
 *
 * Measured in Chrome (ploykit .../testdata/free_scene_scale_capx_test.go,
 * which keeps these numbers true): the same frame with a gold circle, in
 * units of 10^k.
 *
 *   size      viewBox width      gold pixels drawn
 *             1.6e6              44978   (complete)
 *             3.2e6              31617   (70%)
 *             4.8e6              14036   (31%)
 *             8.0e6               5004   (11%)
 *
 *   origin    a normal-size frame whose (0,0) sits at
 *             1e7               drawn   (complete)
 *             1e8               nothing (not even the backdrop)
 *
 * So there are two independent conditions, and the picture is only safe
 * when BOTH hold: the picture must not be enormous in user units, and it
 * must not be placed far from the origin. (That the renderer keeps
 * coordinates as 32-bit floats would explain both — about seven significant
 * decimal digits — but that is an interpretation; the numbers above are
 * what was measured.)
 *
 * The limits sit on the safe side of the measurements, with room: a viewBox
 * up to 1e6 wide is complete at 1.6e6, and an origin up to 1e6 is fine at 1e7.
 */
const HOST_MAX_VIEWBOX_EXTENT = 1e6;
const HOST_MAX_VIEWBOX_ORIGIN = 1e6;

/**
 * `zoom-to` is the compiler's push-in: opacity 0 -> 1 and scale 1 -> 1.12
 * across the motion's window. Both names were confirmed against the
 * compiler's own registry (`solver/default-algorithms.ts`) and are selected in
 * `studio-default@4`.
 *
 * The entrance motions only. The beat-locked loops are not looked up here:
 * they are not built-in presets but request-local ones (see `beat-loop.ts`).
 */
const MOTION_PRESET: Readonly<Record<Exclude<FreezeMotion, 'none' | FreezeLoopMotion>, 'zoom-to' | 'fade-in'>> = Object.freeze({
  'push-in': 'zoom-to',
  'fade-in': 'fade-in',
});

const TEXT_ELEMENT = /<text(?=[\s/>])/giu;

function error(code: string, message: string, path?: string): FreezeError {
  return path === undefined ? { code, message } : { code, message, path };
}

function rejection(...errors: FreezeError[]): FreezeSceneResult {
  return { ok: false, errors };
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isPositiveInteger(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0;
}

/** Finite and > 0. Viewport sides may be fractional, so this is not restricted to integers. */
function isPositiveFinite(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0;
}

/**
 * Step 1. Every check is independent, so a request with several problems
 * reports all of them rather than only the first.
 *
 * The parameter is `unknown` on purpose: this is the trust boundary. By the
 * time the caller's value reaches `freezeScene` it has only been
 * JSON-parsed, so each field is checked for what it actually is. On success
 * the same object is returned, now known to be a valid `FreezeSceneInput`.
 */
function validateInput(input: unknown): { value?: FreezeSceneInput; errors: FreezeError[] } {
  if (input === null || typeof input !== 'object' || Array.isArray(input)) {
    return { errors: [error(FREE_SCENE_EMPTY, 'freezeScene requires an input object.', '$')] };
  }
  const record: Record<string, unknown> = { ...input };

  // Each check runs independently, so a request with several problems reports
  // all of them; and each returns its value already narrowed to its type, so
  // the assembled input below needs no type assertion.
  const errors: FreezeError[] = [];
  const svg = checkSvg(record.svg, errors);
  const name = checkName(record.name, errors);
  const viewport = checkViewport(record.viewport, errors);
  const frameCount = checkFrameCount(record.frameCount, errors);
  const frameRate = checkFrameRate(record.frameRate, errors);
  const motion = checkMotion(record.motion, errors);
  // `beat` is checked against the motion the request ASKED for (the default
  // 'none' when absent), not the narrowed value: an unknown motion pushes its
  // own error and yields undefined, and must not also be reported as "needs a
  // beat" or "beat unused" on top of it.
  const beat = checkBeat(record.beat, record.motion, errors);
  const workspace = checkWorkspace(record.workspace, errors);

  if (errors.length > 0) return { errors };

  // A fresh object holding only the known fields, so freezing cannot depend
  // on anything the caller might change afterwards, and a field this version
  // does not know about never reaches the compile. `svg`, `name` and
  // `viewport` are always set here: each pushed an error when invalid.
  const value: FreezeSceneInput = {
    svg: svg ?? '',
    name: name ?? '',
    viewport: viewport ?? { width: 1, height: 1 },
    ...(frameCount !== undefined ? { frameCount } : {}),
    ...(frameRate !== undefined ? { frameRate } : {}),
    ...(motion !== undefined ? { motion } : {}),
    ...(beat !== undefined ? { beat } : {}),
    ...(workspace !== undefined ? { workspace } : {}),
  };
  return { value, errors };
}

/** Non-empty string. Whitespace-only counts as empty: there is nothing to sanitize in it. */
function checkSvg(raw: unknown, errors: FreezeError[]): string | undefined {
  if (typeof raw !== 'string' || raw.trim().length === 0) {
    errors.push(error(FREE_SCENE_EMPTY, 'svg must be a non-empty string.', '$.svg'));
    return undefined;
  }
  return raw;
}

function checkName(raw: unknown, errors: FreezeError[]): string | undefined {
  if (typeof raw !== 'string' || !NAME_PATTERN.test(raw)) {
    errors.push(error(
      FREE_SCENE_NAME_INVALID,
      `name must match /^[a-z][a-z0-9-]{0,39}$/ (a lowercase letter, then lowercase letters, digits or "-"; at most 40 characters); received ${JSON.stringify(raw) ?? 'undefined'}.`,
      '$.name',
    ));
    return undefined;
  }
  return raw;
}

function checkViewport(raw: unknown, errors: FreezeError[]): IntrinsicSize | undefined {
  // Read each field into a local so the narrowing survives: a property access
  // on a Record is `unknown` again on every read, so checking `raw.width`
  // twice would not prove anything the second time.
  const width = isPlainObject(raw) ? raw.width : undefined;
  const height = isPlainObject(raw) ? raw.height : undefined;
  if (!isPositiveFinite(width) || !isPositiveFinite(height)) {
    errors.push(error(
      FREE_SCENE_VIEWPORT_INVALID,
      'viewport.width and viewport.height must be finite numbers greater than 0.',
      '$.viewport',
    ));
    return undefined;
  }
  return { width, height };
}

function checkFrameCount(raw: unknown, errors: FreezeError[]): number | undefined {
  if (raw === undefined) return undefined;
  if (!isPositiveInteger(raw)) {
    errors.push(error(
      FREE_SCENE_FRAMES_INVALID,
      `frameCount must be a positive integer; received ${JSON.stringify(raw)}.`,
      '$.frameCount',
    ));
    return undefined;
  }
  return raw;
}

function checkFrameRate(
  raw: unknown,
  errors: FreezeError[],
): { numerator: number; denominator: number } | undefined {
  if (raw === undefined) return undefined;
  const numerator = isPlainObject(raw) ? raw.numerator : undefined;
  const denominator = isPlainObject(raw) ? raw.denominator : undefined;
  if (!isPositiveInteger(numerator) || !isPositiveInteger(denominator)) {
    errors.push(error(
      FREE_SCENE_FRAMERATE_INVALID,
      'frameRate.numerator and frameRate.denominator must both be positive integers.',
      '$.frameRate',
    ));
    return undefined;
  }
  // The host's frame rate is an integer number of frames per second drawn
  // from a fixed set: it refuses a package whose rate is not over 1
  // (node_package.go: "manifest frameRate must be a positive integer over 1")
  // before it reads anything else, and a scene whose fps is not in its set
  // (ir.go: validFPS) — and a node must match its scene. A fractional rate
  // such as 24000/1001 (23.976 fps, common in video) is a legal Rational
  // here and does not exist there; neither does 100000 fps. Refused here,
  // with the reason and the rates that ARE accepted.
  const isWhole = denominator === HOST_FRAME_RATE_DENOMINATOR;
  const isKnown = isWhole && HOST_FRAME_RATES.includes(numerator);
  if (!isKnown) {
    errors.push(error(
      FREE_SCENE_FRAMERATE_INVALID,
      `frameRate ${numerator}/${denominator} is not one the host renders at. `
      + `The host's frame rate is a whole number of frames per second from {${HOST_FRAME_RATES.join(', ')}}; `
      + 'a node must have the same rate as the scene it is placed in.',
      isWhole ? '$.frameRate.numerator' : '$.frameRate.denominator',
    ));
    return undefined;
  }
  return { numerator, denominator };
}

/**
 * The host renders at most HOST_MAX_DURATION_SECONDS of a scene, so a package
 * longer than that is refused when the scene is placed — after the
 * author has been told it froze. Checked here, on the effective values (the
 * requested ones, or the defaults), so the refusal comes at the moment it
 * can still be acted on, and with the exact limit.
 */
function checkHostDuration(frameCount: number, frameRate: { numerator: number; denominator: number }): FreezeError | undefined {
  const seconds = frameCount / (frameRate.numerator / frameRate.denominator);
  if (seconds <= HOST_MAX_DURATION_SECONDS) return undefined;
  const maxFrames = Math.floor(HOST_MAX_DURATION_SECONDS * (frameRate.numerator / frameRate.denominator));
  return error(
    FREE_SCENE_FRAMES_INVALID,
    `frameCount ${frameCount} at ${frameRate.numerator}/${frameRate.denominator} fps is ${seconds.toFixed(2)} seconds; `
    + `the host renders at most ${HOST_MAX_DURATION_SECONDS} seconds (${maxFrames} frames at this rate). `
    + 'Freeze a shorter segment.',
    '$.frameCount',
  );
}

function checkMotion(raw: unknown, errors: FreezeError[]): FreezeMotion | undefined {
  if (raw === undefined) return undefined;
  const known = MOTIONS.find((candidate) => candidate === raw);
  if (known === undefined) {
    errors.push(error(
      FREE_SCENE_MOTION_INVALID,
      // The list is read from `MOTIONS`, so this message cannot fall behind it.
      `motion must be one of ${MOTIONS.map((item) => `"${item}"`).join(', ')}; received ${JSON.stringify(raw) ?? 'undefined'}.`,
      '$.motion',
    ));
    return undefined;
  }
  return known;
}

function checkWorkspace(raw: unknown, errors: FreezeError[]): string | undefined {
  if (raw === undefined) return undefined;
  if (typeof raw !== 'string' || !WORKSPACE_PATTERN.test(raw)) {
    errors.push(error(
      FREE_SCENE_WORKSPACE_INVALID,
      'workspace must match /^[a-z0-9][a-z0-9_-]*$/ (a lowercase letter or digit, then lowercase letters, digits, "_" or "-").',
      '$.workspace',
    ));
    return undefined;
  }
  return raw;
}

/**
 * The three beat checks that do not depend on effective values. Each is its
 * own rule and fires on its own, so a request breaking several reports all of
 * them. The two grid checks need the EFFECTIVE frame rate and frame count, so
 * they live where those are known (see `checkBeatGrid`).
 *
 * `motion` is the raw value the request asked for. Only a KNOWN loop motion
 * counts as one. An unknown motion (already refused by `checkMotion`) is "not
 * a loop", so with no `beat` it is not also reported as needing one; with a
 * `beat` it IS reported as not using it, because that is true of the request
 * as sent, and every true problem is reported rather than the first.
 */
function checkBeat(raw: unknown, motion: unknown, errors: FreezeError[]): FreezeBeat | undefined {
  const loop = isLoopMotion(motion);
  if (raw === undefined) {
    if (loop) {
      errors.push(error(
        FREE_SCENE_BEAT_REQUIRED,
        `motion "${String(motion)}" is a beat-locked loop and needs beat: { bpm }. `
        + 'Without a tempo there is nothing to lock the loop to.',
        '$.beat',
      ));
    }
    return undefined;
  }
  // A `beat` nothing reads would be a silently ignored parameter: refuse it.
  if (!loop) {
    errors.push(error(
      FREE_SCENE_BEAT_UNUSED,
      `beat was given, but motion ${JSON.stringify(motion) ?? 'undefined'}${motion === undefined ? ' (the default, "none")' : ''} is not a beat-locked loop, so nothing would use it. `
      + `beat is only accepted with one of: ${LOOP_MOTIONS.map((item) => `"${item}"`).join(', ')}. `
      + 'Remove beat, or choose a loop motion.',
      '$.beat',
    ));
    // Nothing to carry forward: there is no loop to lock it to.
    return undefined;
  }
  // A field inside `beat` that nothing reads is the same silent lie one level
  // down. `beat` has exactly one field; anything else next to it would be
  // dropped without a word (found by reading the built package with
  // `{ bpm: 120, foo: 1 }`, which froze "ok"). Checked independently of bpm,
  // so both problems are reported when both are present.
  if (isPlainObject(raw)) {
    const unknown = Object.keys(raw).filter((key) => key !== 'bpm');
    if (unknown.length > 0) {
      errors.push(error(
        FREE_SCENE_BEAT_INVALID,
        `beat has no field ${unknown.map((key) => JSON.stringify(key)).join(', ')}; its only field is bpm. `
          + 'An unknown field would be ignored, so it is refused instead. '
          + '(To change the beat length, change bpm; to offset the loop, place the scene on a different beat.)',
        `$.beat.${unknown[0]}`,
      ));
    }
  }
  const bpm = isPlainObject(raw) ? raw.bpm : undefined;
  if (typeof bpm !== 'number' || !Number.isFinite(bpm) || bpm <= 0 || bpm > MAX_BPM) {
    errors.push(error(
      FREE_SCENE_BEAT_INVALID,
      // Not JSON.stringify for the number: it turns NaN and Infinity into
      // `null`, which would tell the author they sent something they did not.
      `beat.bpm must be a finite number greater than 0 and at most ${MAX_BPM}; received ${isPlainObject(raw) ? String(bpm) : JSON.stringify(raw) ?? 'undefined'}.`,
      isPlainObject(raw) ? '$.beat.bpm' : '$.beat',
    ));
    return undefined;
  }
  return { bpm };
}

/**
 * The two grid checks, on the EFFECTIVE frame rate and frame count (the
 * requested ones, or the defaults) — the same place `checkHostDuration` looks,
 * and for the same reason: what matters is what will actually be compiled.
 *
 * A loop that is not on the frame grid would drift against the music, with no
 * error anywhere. It is refused at freeze time, and the refusal names values
 * that DO work, so the author can act on it without guessing.
 *
 * Returns the beat length on success; it is what the presets are built for.
 */
function checkBeatGrid(
  beat: FreezeBeat,
  frameCount: number,
  frameRate: { numerator: number; denominator: number },
): { framesPerBeat: number } | { errors: FreezeError[] } {
  const fps = frameRate.numerator / frameRate.denominator;
  const framesPerBeat = (60 / beat.bpm) * fps;
  const errors: FreezeError[] = [];

  // 1. One beat must be a whole number of frames.
  const nearest = Math.round(framesPerBeat);
  if (!(Math.abs(framesPerBeat - nearest) <= GRID_TOLERANCE) || nearest < 1) {
    errors.push(error(
      FREE_SCENE_BEAT_NOT_ON_GRID,
      `beat.bpm ${show(beat.bpm)} at ${frameRate.numerator}/${frameRate.denominator} fps is ${show(framesPerBeat)} frames per beat, which is not a whole number; `
      + 'a loop that does not land on the frame grid drifts against the music. '
      + `Nearest tempos that work at this frame rate: ${nearestTempos(fps, beat.bpm)}.`,
      '$.beat.bpm',
    ));
    return { errors };
  }

  // 2. The scene must be a whole number of beats.
  if (frameCount % nearest !== 0) {
    errors.push(error(
      FREE_SCENE_BEAT_NOT_ON_GRID,
      `frameCount ${frameCount} is not a whole number of beats: at ${show(beat.bpm)} bpm and ${frameRate.numerator}/${frameRate.denominator} fps one beat is ${nearest} frames, `
      + `so ${frameCount} frames is ${show(frameCount / nearest)} beats. A partial beat would end mid-motion. `
      + `Nearest frame counts that are whole beats: ${nearestFrameCounts(nearest, frameCount)}.`,
      '$.frameCount',
    ));
  }
  return errors.length > 0 ? { errors } : { framesPerBeat: nearest };
}

/**
 * A number for a message, as what it IS: integers without a decimal point and
 * everything else with up to 4 decimals, so 14.0625 is not shown as "14.062"
 * one line and "14.06" on the next.
 */
function show(value: number): string {
  return Number.isInteger(value) ? String(value) : String(Number(value.toFixed(4)));
}

/**
 * The nearest tempos on each side of `bpm` whose beat is a whole number of
 * frames at `fps`. A beat of `k` frames is a tempo of `60·fps / k`, so the
 * working tempos are exactly those; the one below `bpm` has more frames a
 * beat than it does, the one above fewer.
 *
 * A suggestion is only made when it is a legal tempo (at most MAX_BPM). Near
 * the top of the range the faster neighbour is not, and saying so beats
 * silently listing one value where the reader expects two.
 */
function nearestTempos(fps: number, bpm: number): string {
  // The frames-per-beat just above and below the requested tempo.
  const exact = (60 * fps) / bpm;
  const slower = Math.floor(exact + GRID_TOLERANCE) + 1; // more frames a beat => slower
  const faster = Math.ceil(exact - GRID_TOLERANCE) - 1; // fewer frames a beat => faster
  const tempo = (frames: number): number | undefined => {
    const value = (60 * fps) / frames;
    return value <= MAX_BPM && frames >= 1 ? value : undefined;
  };
  const below = tempo(slower);
  const above = tempo(faster);
  const parts: string[] = [];
  if (below !== undefined) parts.push(`${show(below)} bpm (${slower} frames a beat)`);
  if (above !== undefined) parts.push(`${show(above)} bpm (${faster} frames a beat)`);
  if (parts.length === 0) return `none at this frame rate (a beat would be under 1 frame at any tempo up to ${MAX_BPM} bpm)`;
  // Was the faster neighbour dropped only because it is faster than MAX_BPM?
  if (above === undefined && faster >= 1 && (60 * fps) / faster > MAX_BPM) {
    parts.push(`and nothing faster (the next one, ${show((60 * fps) / faster)} bpm, is above the ${MAX_BPM} bpm limit)`);
  }
  return parts.join(', ');
}

/** The nearest frame counts on each side of `frameCount` that are whole beats of `beat` frames. */
function nearestFrameCounts(beat: number, frameCount: number): string {
  const below = Math.floor(frameCount / beat) * beat;
  const above = (Math.floor(frameCount / beat) + 1) * beat;
  const parts: string[] = [];
  if (below > 0) parts.push(`${below} (${below / beat} beats)`);
  parts.push(`${above} (${above / beat} beats)`);
  return parts.join(', ');
}

interface IntrinsicSize {
  width: number;
  height: number;
}

/**
 * Step 3a. Reads width/height from the root viewBox of the sanitized SVG.
 * The SVG is taken exactly as the sanitizer produced it.
 *
 * A missing or unusable viewBox is rejected rather than defaulted: an image
 * without one has no intrinsic size to fit, and guessing one would make the
 * package disagree with the bytes it was built from.
 */
function readIntrinsicSize(svg: string): { size: IntrinsicSize } | { error: FreezeError } {
  let viewBox: string | undefined;
  try {
    viewBox = readRootSvgTag(svg).attributes.get('viewBox');
  } catch (failure) {
    const reason = failure instanceof NotAnSvgError
      ? failure.message
      : failure instanceof MalformedSvgError
        ? `The sanitized SVG could not be read: ${failure.message}`
        : 'The sanitized SVG could not be read.';
    return { error: error(FREE_SCENE_VIEWBOX_INVALID, reason, 'svg') };
  }
  if (viewBox === undefined) {
    return {
      error: error(
        FREE_SCENE_VIEWBOX_INVALID,
        'The SVG root has no viewBox. Add viewBox="<x> <y> <width> <height>" with the same aspect ratio as the viewport.',
        'svg',
      ),
    };
  }
  let box: ReturnType<typeof parseViewBox>;
  try {
    box = parseViewBox(viewBox);
  } catch (failure) {
    const reason = failure instanceof MalformedSvgError ? failure.message : 'viewBox is not usable.';
    return { error: error(FREE_SCENE_VIEWBOX_INVALID, `The SVG root viewBox is invalid. ${reason}`, 'svg') };
  }
  if (!(box.width > 0) || !(box.height > 0) || !Number.isFinite(box.width) || !Number.isFinite(box.height)) {
    return {
      error: error(
        FREE_SCENE_VIEWBOX_INVALID,
        `The SVG root viewBox must have a positive width and height; received width ${box.width}, height ${box.height}.`,
        'svg',
      ),
    };
  }
  const range = coordinateRange(box);
  if (range !== undefined) return { error: range };
  return { size: { width: box.width, height: box.height } };
}

/**
 * The viewBox must lie where the production renderer draws faithfully (see
 * HOST_MAX_VIEWBOX_EXTENT / HOST_MAX_VIEWBOX_ORIGIN). Checked here rather
 * than in the sanitizer: whether a picture comes apart depends on how its
 * user units relate to the viewport, which the sanitizer never sees, and a
 * drawing may legitimately hold big numbers in places that are not drawn
 * (a far-off element that is clipped away).
 *
 * The refusal says what to do, and the fix is always the same and always
 * safe: scale the whole drawing down about the origin. That changes no
 * pixel of the picture.
 */
function coordinateRange(box: { x: number; y: number; width: number; height: number }): FreezeError | undefined {
  const tooLarge = box.width > HOST_MAX_VIEWBOX_EXTENT || box.height > HOST_MAX_VIEWBOX_EXTENT;
  const tooFar = Math.max(Math.abs(box.x), Math.abs(box.y)) > HOST_MAX_VIEWBOX_ORIGIN;
  if (!tooLarge && !tooFar) return undefined;
  const extent = `${round(box.width)} x ${round(box.height)}`;
  const origin = `${round(box.x)}, ${round(box.y)}`;
  return error(
    FREE_SCENE_VIEWBOX_INVALID,
    tooLarge
      ? `The SVG viewBox is ${extent} user units, which is larger than the renderer draws faithfully `
        + `(at most ${HOST_MAX_VIEWBOX_EXTENT} in either direction). A picture this large in user units `
        + 'loses detail when scaled into the viewport — a shape shrinks or vanishes — with no error. '
        + 'Scale the whole drawing down about the origin (divide every coordinate by the same factor); '
        + 'the picture does not change.'
      : `The SVG viewBox starts at ${origin}, which is farther from the origin than the renderer draws `
        + `(at most ${HOST_MAX_VIEWBOX_ORIGIN} user units). This far out the picture is not drawn at all — `
        + 'not even a shape that fills the viewBox. Move the drawing towards the origin (subtract the same '
        + 'offset from every coordinate); the picture does not change.',
    'svg',
  );
}

/**
 * A number for a message, shown as what it IS: every integer digit kept, and
 * up to 4 decimals (trailing zeros dropped). A first version used 6
 * significant digits, which turned 632812.5 into "632813" — a number the
 * author would then not find in their own viewBox.
 */
function round(value: number): string {
  return String(Number(value.toFixed(4)));
}

/**
 * Relative difference between two ratios: |a - b| divided by the larger of
 * the two, so the measure is symmetric (swapping scene and viewport does not
 * change it). Returns NaN when either ratio is not a positive finite number;
 * callers treat NaN as "not comparable", which is a mismatch.
 */
function relativeRatioDifference(sceneRatio: number, viewportRatio: number): number {
  if (!Number.isFinite(sceneRatio) || !Number.isFinite(viewportRatio) || sceneRatio <= 0 || viewportRatio <= 0) {
    return Number.NaN;
  }
  return Math.abs(sceneRatio - viewportRatio) / Math.max(sceneRatio, viewportRatio);
}

/**
 * Step 3b. The renderer draws the image with
 * `<image preserveAspectRatio="xMidYMid meet">`: a viewBox whose aspect ratio
 * differs from the viewport's is letterboxed, leaving bars the author never
 * drew. Better to say so now than to publish a scene with edges missing.
 *
 * Tolerance is relative, so a 320x180 scene and a 3840x2160 one are held to
 * the same standard. A ratio that cannot be computed (overflow, underflow) is
 * a mismatch: it is not something a fit could be reasoned about.
 */
function aspectMismatch(size: IntrinsicSize, viewport: IntrinsicSize): FreezeError | undefined {
  const sceneRatio = size.width / size.height;
  const viewportRatio = viewport.width / viewport.height;
  const relative = relativeRatioDifference(sceneRatio, viewportRatio);
  if (!Number.isNaN(relative) && relative <= ASPECT_TOLERANCE) return undefined;
  const show = (value: number): string => {
    if (Number.isNaN(value)) return 'NaN';
    if (!Number.isFinite(value)) return value > 0 ? 'Infinity' : '-Infinity';
    return value.toFixed(4).replace(/0+$/u, '').replace(/\.$/u, '');
  };
  const comparison = Number.isNaN(relative)
    ? `their aspect ratios (${show(sceneRatio)} and ${show(viewportRatio)}) cannot be compared as finite numbers`
    : `relative difference ${show(relative)} exceeds ${ASPECT_TOLERANCE}`;
  return error(
    FREE_SCENE_ASPECT_MISMATCH,
    `The SVG viewBox aspect ratio (${show(sceneRatio)} = ${size.width}/${size.height}) does not match the viewport (${show(viewportRatio)} = ${viewport.width}/${viewport.height}): ${comparison}. `
    + 'Change the viewBox to the same aspect ratio as the viewport.',
    'svg',
  );
}

/**
 * Counts `<text>` elements, on the sanitized bytes: an element the sanitizer
 * removed is not uploaded, so it is not something to warn about.
 *
 * The sanitizer emits a canonical document with no comments (verified
 * against it: a comment is dropped in every position), so a `<text>` named
 * inside one is gone before this runs and this function does not strip
 * comments itself. Should the sanitizer ever start preserving them, the test
 * "counts text on the sanitized bytes" is what will notice.
 *
 * What is and is not counted, verified against the regex:
 *   - counts `<text>`, `<text ...>`, `<text/>`;
 *   - does not count `<textarea>`, `<textPath>` (different elements) or an
 *     entity-escaped `&lt;text&gt;`;
 *   - does NOT count a prefix-qualified `<svg:text>`. The sanitizer emits the
 *     default namespace, so a prefix cannot occur on the sanitized bytes.
 */
function countTextElements(svg: string): number {
  return (svg.match(TEXT_ELEMENT) ?? []).length;
}

/**
 * What moves the scene. One value, so "a loop motion without its preset" or
 * "an entrance that carries one" cannot be expressed, let alone compiled.
 */
type SceneAnimation =
  | { kind: 'none'; motion: 'none' }
  | { kind: 'entrance'; motion: 'push-in' | 'fade-in' }
  /** `preset` is the loop's registered preset name, built for this request. */
  | { kind: 'loop'; motion: FreezeLoopMotion; preset: string };

/**
 * The one animation value for a request. `loop` is present exactly when
 * `motion` is a loop motion — step 1 (`checkBeat`) made that so — so the two
 * are turned into one value here, and a disagreement between them is a broken
 * invariant rather than something to compile.
 */
function sceneAnimation(motion: FreezeMotion, loop: LoopPlan | undefined): SceneAnimation {
  if (isLoopMotion(motion)) {
    if (loop === undefined) throw new Error(`Loop motion "${motion}" reached the compile without a beat.`);
    return { kind: 'loop', motion, preset: loopPresetName(motion) };
  }
  if (loop !== undefined) throw new Error(`Motion "${motion}" is not a loop but reached the compile with a beat.`);
  return motion === 'none' ? { kind: 'none', motion } : { kind: 'entrance', motion };
}

/**
 * The intent handed to the compiler (step 4): the whole scene is free layout,
 * no padding, one image that fills the viewport for the full timeline.
 *
 * `fit` is `contain`. The reference preview renderer
 * (`authoring-review/src/svg.ts`) draws an image as
 * `<image preserveAspectRatio="xMidYMid meet">`: the picture is scaled to
 * fit inside its box and centered, so when the viewBox and the box have
 * different aspect ratios it leaves bars. That is why step 3b rejects a
 * mismatch instead of relying on the fit. (The ploykit host's own image
 * fitting was not inspected for this package; see the report.)
 *
 * A loop is different in three ways, and in nothing else. Its motion uses the
 * preset built for this request (not a built-in one); it names its window
 * explicitly, because without one the compiler gives a motion a window as long
 * as the preset's own estimate — one beat, for a loop — so the loop would play
 * once and hold, which is exactly what it must not do; and it is compiled as
 * the definition that accepts loop presets. The entrance motions are left
 * exactly as they were: no window, no definition, the built-in preset, so what
 * they compile to does not change by one byte.
 */
function buildIntent(name: string, viewport: IntrinsicSize, frameCount: number, animation: SceneAnimation): NodeIntent {
  const children: NodeIntent['children'] = [
    {
      id: ELEMENT_ID,
      type: 'image',
      asset: ASSET_ID,
      fit: 'contain',
      role: 'data',
      frame: { x: 0, y: 0, width: viewport.width, height: viewport.height },
    },
  ];
  // One fact, so there is no pair of arguments that could disagree: a loop
  // motion ALWAYS carries its preset, an entrance NEVER does.
  const motionId = `${ELEMENT_ID}-${animation.motion}`;
  const motions: NodeIntent['motions'] = animation.kind === 'none'
    ? undefined
    : [{
      id: motionId,
      preset: animation.kind === 'loop' ? loopPresetRef(animation.preset) : MOTION_PRESET[animation.motion],
      target: ELEMENT_ID,
      // Only a loop names its window: see above.
      ...(animation.kind === 'loop' ? { window: 'complete' as const } : {}),
    }];
  return {
    specVersion: INTENT_VERSION,
    nodeId: name,
    layout: { mode: 'free', padding: 0 },
    // A loop is compiled as the definition that accepts loop presets; any
    // other motion is the compiler's default definition, as it always was.
    ...(animation.kind === 'loop' ? { definition: LOOP_DEFINITION_NAME } : {}),
    children,
    ...(motions !== undefined ? { motions } : {}),
    timeline: { windows: [{ id: 'complete', from: 0, until: frameCount }], end: frameCount },
  };
}

/**
 * What to tell the caller about a `MOTION_ENVELOPE_CLIPPED` diagnostic.
 *
 * The same clipping means a different thing per motion, so the message names
 * the motion actually requested. The push-in text is kept exactly as it was:
 * it is what callers may already be matching on.
 */
function clippedMessage(motion: FreezeMotion): string {
  if (isLoopMotion(motion)) {
    // Not "the intended look": for a PART this is a real defect. Measured in
    // Chrome on a character cropped flush to its own outline and frozen with
    // "bounce-strong" (24 px up): the top 18 rows of the drawing were cut off
    // by its own viewport on every beat. For a full-stage backdrop that fills
    // its viewport the same clipping is invisible — there is nothing beyond
    // the edge to lose. Which one applies only the author knows, so the
    // warning says what happens and how to avoid it, and does not call it good.
    return `The "${motion}" loop moves the whole image, so at the peak of each beat its edges extend past the viewport and are clipped there. `
      + 'For a drawing that fills its viewport this loses nothing anyone can see. '
      + 'For a drawing cropped flush to its outline (a character, an icon) it cuts into the drawing itself. '
      + 'Leave empty margin around such a drawing — at least the loop\'s travel, plus a little (24 px for "bounce-strong", 12 for "bounce-soft", about 3% of the height for "pulse") — or use motion "none".';
  }
  return 'The push-in zooms a full-viewport image, so its edges extend past the viewport and are clipped. This is the intended look of a push-in; use motion "none" for a still scene.';
}

/** Compiler diagnostics worth telling the caller about, without failing. */
function warningsFrom(diagnostics: readonly Diagnostic[], textCount: number, motion: FreezeMotion): FreezeWarning[] {
  const warnings: FreezeWarning[] = [];
  if (textCount > 0) {
    warnings.push({
      code: FREE_SCENE_TEXT_WARN,
      message: `The SVG contains ${textCount} <text> element(s). Font resolution is the RENDER HOST's job: font-family is resolved by whatever fonts are installed on the machine that renders (freefilm P1-6 measured: monospace fell back to serif on a host with no mono font), and the package hash covers the SVG bytes only, not the glyphs any host resolves them to — the same package can render different glyphs on different machines. Bind a woff2 font via the package's font bindings when the text must be reproducible.`,
    });
  }
  if (diagnostics.some((item) => item.code === 'MOTION_ENVELOPE_CLIPPED')) {
    warnings.push({
      code: FREE_SCENE_MOTION_CLIPPED,
      message: clippedMessage(motion),
    });
  }
  return warnings;
}

function describeCompileFailure(errors: readonly Diagnostic[]): FreezeError[] {
  return errors.map((item) => error(
    COMPILE_FAILED,
    `${item.code}: ${item.message}${item.detail !== undefined ? ` (${item.detail})` : ''}`,
    item.path,
  ));
}

/**
 * Freeze an AI-drawn SVG into a content-hashed NodePackage.
 *
 * Pure function of its input, with one documented exception that is not an
 * input: the measurement provider's font fingerprint (see
 * `createFreeSceneMeasurementProvider`). It affects `package.bundleHash` only
 * and is reported as `scene.measurement`.
 *
 * Always resolves to a `FreezeSceneResult`; it does not throw for any
 * argument, including ones that do not match `FreezeSceneInput` (a host may
 * pass JSON that was only parsed).
 */
export async function freezeScene(input: FreezeSceneInput): Promise<FreezeSceneResult> {
  // One boundary for the whole function. Nothing below is meant to throw:
  // validation and the sanitizer report problems in their results, and so
  // does the compiler. But the request is untrusted, and merely *reading* an
  // untrusted value can throw (a getter or a Proxy that does) before any
  // check has had a say — verified: without this boundary a request with a
  // throwing `svg` getter escaped as an exception. Whatever escapes becomes
  // a rejection with its cause in the message. It never yields a package.
  try {
    return await freezeTrusted(input);
  } catch (failure: unknown) {
    const reason = failure instanceof Error ? `${failure.name}: ${failure.message}` : String(failure);
    return rejection(error(
      FREE_SCENE_INTERNAL,
      `freezing failed unexpectedly and no package was produced. ${reason}`,
    ));
  }
}

/** The steps themselves. `input` is still untrusted here: step 1 is what makes it trusted. */
async function freezeTrusted(input: unknown): Promise<FreezeSceneResult> {
  // 1. Validate. This is the trust boundary: `input` is checked for what it
  // actually is, field by field, and the rest works only on what it returns.
  const checked = validateInput(input);
  if (checked.value === undefined) return rejection(...checked.errors);
  const valid = checked.value;
  const frameCount = valid.frameCount ?? DEFAULT_FRAME_COUNT;
  const frameRate = valid.frameRate ?? DEFAULT_FRAME_RATE;
  const motion = valid.motion ?? DEFAULT_MOTION;
  const workspace = valid.workspace ?? DEFAULT_WORKSPACE;
  const viewport = { width: valid.viewport.width, height: valid.viewport.height };
  // What the host will do with these values is known now, so it is asked now.
  const tooLong = checkHostDuration(frameCount, frameRate);
  if (tooLong !== undefined) return rejection(tooLong);

  // A loop must land on the frame grid. `beat` is present exactly when the
  // motion is a loop (checkBeat paired them), and nothing below looks at it
  // otherwise: a request without a loop takes the same path as before.
  let framesPerBeat: number | undefined;
  if (valid.beat !== undefined) {
    const grid = checkBeatGrid(valid.beat, frameCount, frameRate);
    if ('errors' in grid) return rejection(...grid.errors);
    framesPerBeat = grid.framesPerBeat;
  }

  // 2. Sanitize. Everything after this works on `svg` and nothing else.
  //
  // `sanitizeSvg` is synchronous and contracts not to throw for bad input,
  // so a throw here would be a broken contract rather than a bad document.
  // It gets its own code so that it is not mistaken for either.
  let sanitized: SanitizeResult;
  try {
    sanitized = sanitizeSvg(valid.svg);
  } catch (failure: unknown) {
    const reason = failure instanceof Error ? failure.message : String(failure);
    return rejection(error(
      SANITIZE_FAILED,
      `The sanitizer threw instead of returning a result: ${reason}`,
      'svg',
    ));
  }
  if (!sanitized.ok) {
    const passedThrough: FreezeError[] = sanitized.errors.map((item) => ({
      code: String(item.code),
      message: String(item.message),
      ...(item.line !== undefined || item.column !== undefined
        ? { path: `svg:${item.line ?? 0}:${item.column ?? 0}` }
        : {}),
    }));
    return rejection(...passedThrough);
  }
  const svg: string = sanitized.svg;
  const assetHash: string = sanitized.hash;
  if (!HEX_64.test(assetHash)) {
    // The hash is the asset's name on the host. Publish only one we can vouch for.
    return rejection(error(
      SANITIZE_FAILED,
      `The sanitizer returned a hash that is not 64 lowercase hex characters: ${JSON.stringify(assetHash)}.`,
      'svg',
    ));
  }

  // 3-5. Not expected to throw — the compiler reports problems through its
  // result — but "not expected" is not "cannot": a violated contract (a hash
  // that does not match the bytes it came with, a registry that rejects a
  // pinned version) surfaces as a throw, and `freezeScene` turns it into a
  // `FREE_SCENE_INTERNAL` rejection.
  return freezeSanitized(
    { svg, assetHash, sanitized },
    {
      frameCount, frameRate, motion, workspace, viewport, name: valid.name,
      ...(framesPerBeat !== undefined ? { loop: { bpm: valid.beat?.bpm ?? 0, framesPerBeat, beats: frameCount / framesPerBeat } } : {}),
    },
  );
}

/**
 * Registers the four loop presets for THIS request, built for its
 * frames-per-beat, and returns the Algorithm Set version to compile under.
 *
 * What this has to do, and why (the compiler's three gates for a preset that
 * is not a built-in), is documented on `addLoopWorld`; this supplies what is
 * specific here: the base set, the loop set's name, the definition's name.
 *
 * Mutates `algorithms` and `definitions`, which are this request's own (see
 * `freezeSanitized`), before the compiler seals them.
 */
function addLoopWorld(
  algorithms: ReturnType<typeof createDefaultAlgorithmRegistrySet>,
  definitions: ReturnType<typeof createDefaultDefinitionRegistry>,
  framesPerBeat: number,
): string {
  return addLoopWorldTo(algorithms, definitions, {
    presets: loopPresets(framesPerBeat),
    baseSetVersion: ALGORITHM_SET_VERSION,
    loopSetVersion: LOOP_ALGORITHM_SET_VERSION,
    definitionName: LOOP_DEFINITION_NAME,
    declaration: loopDeclaration,
  });
}

/** The beat a loop was locked to. Present only for a loop; it is what the presets are built from. */
interface LoopPlan {
  bpm: number;
  /** Whole frames: `checkBeatGrid` refused anything else. */
  framesPerBeat: number;
  /** `frameCount / framesPerBeat`: a whole number, for the same reason. */
  beats: number;
}

/** Steps 3-5, on bytes the sanitizer produced. Throws on a broken invariant; see the caller. */
async function freezeSanitized(
  source: { svg: string; assetHash: string; sanitized: SanitizeSuccess },
  options: {
    name: string;
    frameCount: number;
    frameRate: { numerator: number; denominator: number };
    motion: FreezeMotion;
    workspace: string;
    viewport: IntrinsicSize;
    loop?: LoopPlan;
  },
): Promise<FreezeSceneResult> {
  const { svg, assetHash, sanitized } = source;
  const { name, frameCount, frameRate, motion, workspace, viewport, loop } = options;

  // 3. Identity and aspect ratio.
  const intrinsic = readIntrinsicSize(svg);
  if ('error' in intrinsic) return rejection(intrinsic.error);
  const mismatch = aspectMismatch(intrinsic.size, viewport);
  if (mismatch !== undefined) return rejection(mismatch);

  // 4. Compile.
  //
  // `createDefaultAlgorithmRegistrySet()` builds a NEW registry set on every
  // call (confirmed by reading it: it is a plain constructor with no
  // module-level state, and two calls share nothing). So the registries are
  // this request's own, and a loop's presets registered on them cannot leak
  // into another call. No extra isolation is needed.
  const algorithms = createDefaultAlgorithmRegistrySet();
  const definitions = createDefaultDefinitionRegistry();
  // A loop is compiled with four presets that exist only for this request,
  // under a set that adds them to the base one. A request without a loop
  // gets the base set and the default definitions, exactly as before.
  const algorithmSetVersion = loop !== undefined
    ? addLoopWorld(algorithms, definitions, loop.framesPerBeat)
    : ALGORITHM_SET_VERSION;
  const compiler = createNodeCompiler({
    services: {
      assets: createInlineSvgAssets({ assetId: ASSET_ID, svg, assetHash, intrinsicSize: intrinsic.size }).provider,
      measurements: createFreeSceneMeasurementProvider(),
      algorithms,
      definitions,
      shapes: createDefaultShapeRegistry(),
    },
  });
  const compiled = await compiler.compile(
    // `loop` is present exactly when `motion` is a loop (step 1 paired them),
    // so the two agree; if they ever did not, that is a broken invariant and
    // is reported rather than compiled.
    buildIntent(name, viewport, frameCount, sceneAnimation(motion, loop)),
    {
      viewport,
      frameRate,
      styleRef: { ...STYLE_REF },
      algorithmSetVersion,
      seed: SEED,
    },
  );
  if (!compiled.ok) return rejection(...describeCompileFailure(compiled.errors));

  // 5. Package.
  const built = buildNodePackageTexts({
    bundle: { artifact: compiled.artifact, children: compiled.children },
    workspace,
    background: BACKGROUND,
  });

  const scene: FrozenScene = {
    assetHash,
    svg,
    mimeType: 'image/svg+xml',
    intrinsicSize: { width: intrinsic.size.width, height: intrinsic.size.height },
    sanitize: {
      elements: sanitized.stats.elements,
      paths: sanitized.stats.paths,
      bytes: sanitized.stats.bytes,
      removed: [...sanitized.stats.removed],
    },
    package: {
      manifest: built.manifest,
      manifestText: built.manifestText,
      bundleText: built.bundleText,
      bundleHash: built.bundleHash,
      bundleBytesSha256: built.bundleBytesSha256,
    },
    measurement: {
      id: compiled.artifact.provenance.measurement.id,
      version: compiled.artifact.provenance.measurement.version,
      fontFingerprint: compiled.artifact.provenance.measurement.fontFingerprint,
    },
    // Last, and absent entirely without a loop (not `undefined`): the shape of
    // a scene that does not loop is exactly what it was.
    ...(loop !== undefined ? { beat: { bpm: loop.bpm, framesPerBeat: loop.framesPerBeat, beats: loop.beats } } : {}),
  };
  return { ok: true, scene, warnings: warningsFrom(compiled.diagnostics, countTextElements(svg), motion) };
}
