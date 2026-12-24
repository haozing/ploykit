import type { Diagnostic, TemporalWindow } from 'semantic-node-compiler';
import { videoDiagnostic } from '../contract/video.js';

/** A narration sentence with a scene-local frame window. */
export interface NarrationCue {
  id: string;
  text: string;
  window: TemporalWindow;
}

/**
 * Frozen narration facts for one asset. `frameCount` is the authoritative
 * duration: the video timeline may consume it, never the other way around.
 */
export interface NarrationSnapshot {
  assetId: string;
  hash: string;
  frameCount: number;
  cues: NarrationCue[];
  /** Defaults to `audio/wav` when a provider does not declare it. */
  mimeType?: string;
}

/** Cue ids are dot-free so `narration.cue.<id>` stays unambiguous. */
export const NARRATION_CUE_ID_PATTERN = /^[a-z][a-z0-9-]*$/u;

/** Captions may render at most this many lines in the reference adapter. */
export const CAPTION_MAX_LINES = 2;

export function timingDiagnostic(input: {
  code: string;
  phase?: Diagnostic['phase'];
  path: string;
  message: string;
  detail?: string;
}): Diagnostic {
  return videoDiagnostic({
    code: input.code,
    phase: input.phase ?? 'temporal',
    path: input.path,
    message: input.message,
    ...(input.detail !== undefined ? { detail: input.detail } : {}),
  });
}
