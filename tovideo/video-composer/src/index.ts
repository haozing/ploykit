/**
 * Public API of `video-composer`.
 *
 * It exposes the Video Intent/Context/Artifact DTOs, the strict artifact
 * utilities and one composition root. The package never re-exports Node
 * Compiler internals; adapters import those from `semantic-node-compiler`.
 */
export {
  VIDEO_ARTIFACT_PROTOCOL_VERSION,
  VIDEO_INTENT_SPEC_VERSION,
} from './contract/video.js';
export type {
  AudioClipPlan,
  CaptionCue,
  ResolvedTransition,
  VideoArtifact,
  VideoCompileResult,
  VideoContext,
  VideoIntent,
  VideoProvenance,
  VideoScene,
  VideoSceneIntent,
} from './contract/video.js';
export {
  VideoArtifactError,
  parseVideoArtifact,
  serializeVideoArtifact,
  validateVideoArtifact,
} from './artifact/video.js';
export { createVideoCompiler } from './compiler/create-video-compiler.js';
export type {
  CreateVideoCompilerOptions,
  VideoCompiler,
} from './compiler/create-video-compiler.js';
export type { NarrationCue, NarrationSnapshot } from './contract/timing.js';
export {
  CAPTION_MAX_LINES,
  NARRATION_CUE_ID_PATTERN,
} from './contract/timing.js';
export type { NarrationProvider } from './providers/narration.js';
export type { CaptionProvider } from './providers/captions.js';
export { layoutCaptionLines } from './providers/captions.js';
export {
  mapNarrationCues,
  validateCaptionCues,
  validateNarrationSnapshot,
  withNarrationExtent,
} from './solver/narration-timing.js';
export type {
  TransitionIntent,
  TransitionPreset,
} from './contract/transition.js';
export { transitionTarget } from './contract/transition.js';
export type { AudioIntent, AudioPolicy, AudioPlan } from './contract/audio.js';
export { DEFAULT_AUDIO_POLICY } from './contract/audio.js';
export { TransitionPresetRegistry } from './registry/transitions.js';
export { createDefaultTransitionRegistry } from './registry/default-transitions.js';
export { solveGlobalTimeline, VideoTimelineError } from './solver/global-timeline.js';
export type {
  GlobalSceneInput,
  GlobalTransitionInput,
  SolvedGlobalTimeline,
  SolvedTransition,
} from './solver/global-timeline.js';
export { planAudioMix } from './solver/audio-plan.js';
