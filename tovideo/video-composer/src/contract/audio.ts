import type { Rational, TemporalWindow } from 'semantic-node-compiler';
import type { AudioClipPlan } from './video.js';

/** Caller-facing audio clip; global windows are in video frames. */
export interface AudioIntent {
  id: string;
  assetId: string;
  role: 'narration' | 'music' | 'effect';
  window: TemporalWindow;
  sourceStartSeconds?: Rational;
  playbackRate?: Rational;
  /** Sparse base volume envelope, values in [0, 1]. */
  volume?: Array<{ frame: number; value: number }>;
  /** Asset publication metadata; defaults to audio/wav + a deterministic hash. */
  mimeType?: string;
  hash?: string;
}

export interface AudioPolicy {
  /** Music volume multiplier while narration is speaking. */
  duckRatio: number;
  /** Frames used to ramp down before/after a narration window. */
  attackFrames: number;
  releaseFrames: number;
}

export const DEFAULT_AUDIO_POLICY: AudioPolicy = {
  duckRatio: 0.25,
  attackFrames: 0,
  releaseFrames: 0,
};

export interface AudioPlanInput {
  clips: readonly AudioClipPlan[];
  narrationWindows: readonly TemporalWindow[];
  policy: AudioPolicy;
}

/** The video-level mix contract consumed by the adapter; never FFmpeg options. */
export interface AudioPlan {
  clips: AudioClipPlan[];
  policy: AudioPolicy;
}
