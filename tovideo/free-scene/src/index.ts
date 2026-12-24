/**
 * Public surface of `free-scene`.
 *
 * Everything a host needs is `freezeScene` plus the types and codes it
 * returns. The measurement provider factory is exported so a caller can read
 * the identity that will end up in a package before freezing anything.
 */
export { freezeScene } from './freeze.js';
export { createFreeSceneMeasurementProvider, freeSceneMeasurementIdentity } from './measurements.js';
export {
  COMPILE_FAILED,
  FREE_SCENE_ASPECT_MISMATCH,
  FREE_SCENE_BEAT_INVALID,
  FREE_SCENE_BEAT_NOT_ON_GRID,
  FREE_SCENE_BEAT_REQUIRED,
  FREE_SCENE_BEAT_UNUSED,
  FREE_SCENE_EMPTY,
  FREE_SCENE_ERROR_CODES,
  FREE_SCENE_FRAMERATE_INVALID,
  FREE_SCENE_FRAMES_INVALID,
  FREE_SCENE_INPUT_ERROR_CODES,
  FREE_SCENE_INTERNAL,
  FREE_SCENE_MOTION_CLIPPED,
  FREE_SCENE_MOTION_INVALID,
  FREE_SCENE_NAME_INVALID,
  FREE_SCENE_SVG_ERROR_CODES,
  FREE_SCENE_SPEC_VERSION,
  FREE_SCENE_TEXT_WARN,
  FREE_SCENE_VIEWBOX_INVALID,
  FREE_SCENE_VIEWPORT_INVALID,
  FREE_SCENE_WORKSPACE_INVALID,
  LOOP_ALGORITHM_SET_VERSION,
  SANITIZE_FAILED,
} from './types.js';
export type {
  FreezeBeat,
  FreezeError,
  FreezeMotion,
  FreezeSceneInput,
  FreezeSceneResult,
  FreezeWarning,
  FrozenScene,
} from './types.js';
