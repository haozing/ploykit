/**
 * Public contract of `free-scene`.
 *
 * Freezing = sanitize + compute identity + compile exactly one single-image
 * node package. It never renders and never uploads. The package is
 * stateless: no module-level mutable state; `freezeScene` is a pure function
 * of its input (see `freeze.ts` for the one environment-derived caveat).
 */

/**
 * Bumped on any change to what a frozen package contains for the same input.
 *
 * NOT bumped for the beat-locked loops: they are opt-in. A request that does
 * not name a loop motion freezes to exactly the bytes it froze to before they
 * existed, so for every input that was valid before, the package is unchanged.
 */
export const FREE_SCENE_SPEC_VERSION = '1';

/**
 * The Algorithm Set version recorded in the provenance of a scene frozen with
 * a beat-locked loop (a `beat` was given).
 *
 * It is for loop scenes ONLY, and it does not replace the base set: it IS the
 * base set (`studio-default@4`) plus the four request-local loop presets,
 * each built for that one request's frames-per-beat. Every other algorithm is
 * the base set's own selection, unchanged. A scene without a loop still
 * records the base set's version, exactly as before.
 *
 * The compiler publishes, for one Algorithm Set, only the presets that set
 * selects — and a set's selection table cannot be redefined. So a preset that
 * is not in the base set can only be compiled under a set that adds it; this
 * is that set, named so that the base it extends is readable in the provenance.
 */
export const LOOP_ALGORITHM_SET_VERSION = 'studio-default@4+free-scene-beat@1';

export type FreezeMotion =
  | 'none' | 'push-in' | 'fade-in'
  // beat-locked loops: require `beat`, repeat for the whole duration
  | 'bounce-soft'     // translateY 0 → -12 each beat (back to 0 on the next beat)
  | 'bounce-strong'   // translateY 0 → -24 each beat
  | 'pulse'           // scale 1 → 1.06 each beat
  | 'flash';          // opacity 1 → 0.35 each beat

/**
 * The loop motions. `pulse` is the name callers use; the preset registered
 * with the compiler is named `free-scene-pulse` instead, because the compiler
 * already has a built-in `pulse@v1` (a one-shot emphasis pulse selected by the
 * base set) and two presets cannot share a name and version.
 */
export type FreezeLoopMotion = Extract<FreezeMotion, 'bounce-soft' | 'bounce-strong' | 'pulse' | 'flash'>;

export interface FreezeBeat {
  /** Beats per minute. A finite number > 0 and <= 1000. */
  bpm: number;
}

export interface FreezeSceneInput {
  /** Raw SVG source as produced by the AI. */
  svg: string;
  /** nodeId. Must match /^[a-z][a-z0-9-]{0,39}$/. */
  name: string;
  viewport: { width: number; height: number };
  /** Default 30/1. */
  frameRate?: { numerator: number; denominator: number };
  /** Default 90. A positive integer. */
  frameCount?: number;
  /** Default 'none'. */
  motion?: FreezeMotion;
  /**
   * Required by the beat-locked loop motions; forbidden with the others.
   * It changes the motion tracks only: never the SVG or its `assetHash`.
   */
  beat?: FreezeBeat;
  /** Default 'ws-demo'. */
  workspace?: string;
}

export interface FreezeWarning {
  code: string;
  message: string;
}

export interface FreezeError {
  /**
   * One of `FREE_SCENE_INPUT_ERROR_CODES`, `FREE_SCENE_SVG_ERROR_CODES`,
   * `SANITIZE_FAILED`, `COMPILE_FAILED`, or a sanitizer code passed through
   * unchanged (`SVG_...`).
   */
  code: string;
  message: string;
  /**
   * Where the problem is: a JSON path into the request (`$.name`), `svg` for
   * the document, `svg:<line>:<column>` when the sanitizer located it, or the
   * compiler's own path for a compile failure.
   */
  path?: string;
}

export interface FrozenScene {
  /** sha256 of the normalized SVG, 64 lowercase hex chars. This is the asset identity. */
  assetHash: string;
  /** The normalized SVG: the exact bytes to upload to the host. */
  svg: string;
  mimeType: 'image/svg+xml';
  /** Width/height parsed from the root viewBox. */
  intrinsicSize: { width: number; height: number };
  sanitize: { elements: number; paths: number; bytes: number; removed: string[] };
  package: {
    manifest: object;
    manifestText: string;
    bundleText: string;
    bundleHash: string;
    bundleBytesSha256: string;
  };
  /**
   * Identity of the measurement provider recorded inside the bundle's
   * provenance. Informational: it changes nothing in `package`. It is reported
   * because it is the only input to `package.bundleHash` that comes from the
   * machine rather than from the request — see `createFreeSceneMeasurementProvider`.
   */
  measurement: { id: string; version: string; fontFingerprint: string };
  /**
   * The loop a scene with a `beat` was frozen to. Present only when the
   * request gave `beat`; a scene without one has no `beat` property at all.
   */
  beat?: { bpm: number; framesPerBeat: number; beats: number };
}

export type FreezeSceneResult =
  | { ok: true; scene: FrozenScene; warnings: FreezeWarning[] }
  | { ok: false; errors: FreezeError[] };

/*
 * Rejection codes. Each is a named constant and the lists below are built
 * from those constants, so a code cannot be emitted without being declared,
 * and the lists cannot leave one out. They are grouped by the step that
 * raises them (see `freezeScene`).
 */

/** Step 1 — request validation. */
export const FREE_SCENE_EMPTY = 'FREE_SCENE_EMPTY';
export const FREE_SCENE_NAME_INVALID = 'FREE_SCENE_NAME_INVALID';
export const FREE_SCENE_VIEWPORT_INVALID = 'FREE_SCENE_VIEWPORT_INVALID';
export const FREE_SCENE_FRAMES_INVALID = 'FREE_SCENE_FRAMES_INVALID';
export const FREE_SCENE_FRAMERATE_INVALID = 'FREE_SCENE_FRAMERATE_INVALID';
export const FREE_SCENE_MOTION_INVALID = 'FREE_SCENE_MOTION_INVALID';
export const FREE_SCENE_WORKSPACE_INVALID = 'FREE_SCENE_WORKSPACE_INVALID';
/**
 * Step 1 — the beat-locked loops. A loop motion and `beat` need each other:
 * the loop cannot be placed without a tempo, and a `beat` that nothing uses
 * would be a silently ignored parameter.
 */
export const FREE_SCENE_BEAT_REQUIRED = 'FREE_SCENE_BEAT_REQUIRED';
export const FREE_SCENE_BEAT_UNUSED = 'FREE_SCENE_BEAT_UNUSED';
export const FREE_SCENE_BEAT_INVALID = 'FREE_SCENE_BEAT_INVALID';
/**
 * A loop that does not land on the frame grid would drift against the music,
 * so it is refused at freeze time rather than after rendering: either one beat
 * is not a whole number of frames at this frame rate, or the scene is not a
 * whole number of beats.
 */
export const FREE_SCENE_BEAT_NOT_ON_GRID = 'FREE_SCENE_BEAT_NOT_ON_GRID';

/** Rejection codes of step 1 (request validation). */
export const FREE_SCENE_INPUT_ERROR_CODES = Object.freeze([
  FREE_SCENE_EMPTY,
  FREE_SCENE_NAME_INVALID,
  FREE_SCENE_VIEWPORT_INVALID,
  FREE_SCENE_FRAMES_INVALID,
  FREE_SCENE_FRAMERATE_INVALID,
  FREE_SCENE_MOTION_INVALID,
  FREE_SCENE_WORKSPACE_INVALID,
  FREE_SCENE_BEAT_REQUIRED,
  FREE_SCENE_BEAT_UNUSED,
  FREE_SCENE_BEAT_INVALID,
  FREE_SCENE_BEAT_NOT_ON_GRID,
] as const);

/** Step 3 — the viewBox of the sanitized SVG. */
export const FREE_SCENE_VIEWBOX_INVALID = 'FREE_SCENE_VIEWBOX_INVALID';
export const FREE_SCENE_ASPECT_MISMATCH = 'FREE_SCENE_ASPECT_MISMATCH';

/** Rejection codes of step 3 (identity read off the sanitized SVG). */
export const FREE_SCENE_SVG_ERROR_CODES = Object.freeze([
  FREE_SCENE_VIEWBOX_INVALID,
  FREE_SCENE_ASPECT_MISMATCH,
] as const);

/**
 * Step 2 — the sanitizer threw, or returned something this package cannot
 * use (a malformed result, a hash that is not 64 lowercase hex characters).
 *
 * When the sanitizer reports problems in its *result*, its own codes are
 * passed through unchanged (they start with `SVG_`); this code is not used.
 */
export const SANITIZE_FAILED = 'SANITIZE_FAILED';

/**
 * Step 4 — every compile rejection: the compiler returned `ok: false`. The
 * compiler's own diagnostic code and message are kept in `message`, its path
 * in `path`.
 */
export const COMPILE_FAILED = 'COMPILE_FAILED';

/**
 * Step 3-5 — this package's own machinery threw after a successful sanitize
 * (a broken invariant, not a bad request). The cause is in `message`. No
 * package was produced. Not expected on any input; reported rather than
 * swallowed.
 */
export const FREE_SCENE_INTERNAL = 'FREE_SCENE_INTERNAL';

/**
 * Every rejection code this package emits itself. A sanitizer code passed
 * through from its result (`SVG_...`) is not in this list.
 */
export const FREE_SCENE_ERROR_CODES = Object.freeze([
  ...FREE_SCENE_INPUT_ERROR_CODES,
  ...FREE_SCENE_SVG_ERROR_CODES,
  SANITIZE_FAILED,
  COMPILE_FAILED,
  FREE_SCENE_INTERNAL,
] as const);

/** Warning codes. */
export const FREE_SCENE_TEXT_WARN = 'FREE_SCENE_TEXT_WARN';
export const FREE_SCENE_MOTION_CLIPPED = 'FREE_SCENE_MOTION_CLIPPED';
