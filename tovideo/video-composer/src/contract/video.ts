import type {
  ArtifactBundle,
  AssetRef,
  Diagnostic,
  DiagnosticInput,
  MotionFragment,
  NodeIntent,
  Rational,
  StyleRef,
  TemporalWindow,
} from 'semantic-node-compiler';
import type { AudioIntent } from './audio.js';
import type { TransitionIntent } from './transition.js';

/** Version of the serializable Video Artifact protocol published by this package. */
export const VIDEO_ARTIFACT_PROTOCOL_VERSION = '1' as const;

/** Version of the caller-facing Video Intent protocol. */
export const VIDEO_INTENT_SPEC_VERSION = '1' as const;

/**
 * A scene is an ordinary Node Intent plus a video-level identity. The composer
 * never inspects the scene's resolved contents; it only consumes the public
 * Node ArtifactBundle returned by the Node Compiler.
 */
export interface VideoSceneIntent {
  id: string;
  node: NodeIntent;
  /** Reserved for Task 13 narration provisioning; unused in sequential mode. */
  narrationAsset?: string;
}

/**
 * Video-level input. Scene order is the timeline order in the sequential
 * compiler; global windows are derived from each scene's local frame count.
 */
export interface VideoIntent {
  specVersion: '1';
  videoId: string;
  scenes: VideoSceneIntent[];
  /** Adjacent-scene transitions; omitted means pure sequential cuts. */
  transitions?: TransitionIntent[];
  /** Music/effects/narration authored at the video level. */
  audio?: AudioIntent[];
}

/** Pure replay input shared by every scene compile. Matches the NodeContext subset. */
export interface VideoContext {
  viewport: { width: number; height: number };
  frameRate: Rational;
  styleRef: StyleRef;
  algorithmSetVersion: string;
  seed: number;
}

/** One scene placed at its global frame window. */
export interface VideoScene {
  id: string;
  window: TemporalWindow;
  bundle: ArtifactBundle;
}

/** A timed caption cue. Empty in Task 12; filled by the Task 13 caption provider. */
export interface CaptionCue {
  id: string;
  text: string;
  window: TemporalWindow;
}

/** A resolved cross-scene transition. Empty in Task 12; filled by Task 14. */
export interface ResolvedTransition {
  id: string;
  preset: string;
  version: string;
  from: string;
  to: string;
  window: TemporalWindow;
  motion: MotionFragment;
}

/** A media clip plan. Empty in Task 12; filled by the Task 14 audio planner. */
export interface AudioClipPlan {
  id: string;
  assetId: string;
  role: 'narration' | 'music' | 'effect';
  window: TemporalWindow;
  sourceStartSeconds: Rational;
  playbackRate: Rational;
  /** Sparse integer-frame volume envelope, values in [0, 1]. */
  volume: Array<{ frame: number; value: number }>;
}

/** Replay identity of the video-level inputs. */
export interface VideoProvenance {
  videoSpecVersion: '1';
  algorithmSetVersion: string;
  contextHash: string;
  assetSnapshotHash: string;
  providerVersions: Record<string, string>;
}

/**
 * The only object an adapter needs. It is closed, JSON-serializable and
 * deterministic; every nested scene bundle is a public ArtifactBundle.
 */
export interface VideoArtifact {
  protocolVersion: '1';
  videoId: string;
  viewport: { width: number; height: number };
  frameRate: Rational;
  frameCount: number;
  scenes: VideoScene[];
  captions: CaptionCue[];
  transitions: ResolvedTransition[];
  audio: AudioClipPlan[];
  assets: AssetRef[];
  diagnostics: Diagnostic[];
  provenance: VideoProvenance;
}

/**
 * Result of a video compile. Success exposes `artifact` (mirroring the Node
 * Compiler's CompileResult); failure exposes structured diagnostics and never
 * a partial artifact.
 */
export type VideoCompileResult =
  | {
    readonly ok: true;
    readonly artifact: VideoArtifact;
    readonly diagnostics: Diagnostic[];
  }
  | {
    readonly ok: false;
    readonly errors: Diagnostic[];
    readonly diagnostics: Diagnostic[];
  };

/**
 * The Video Artifact is a strict ABI. Small helpers are kept here so every
 * producer and the parser emit diagnostics with the same JSON-safe shape.
 */
export function videoDiagnostic(input: DiagnosticInput): Diagnostic {
  return {
    code: input.code,
    phase: input.phase,
    severity: input.severity ?? 'error',
    path: input.path,
    message: input.message,
    ...(input.ref !== undefined ? { ref: input.ref } : {}),
    ...(input.detail !== undefined ? { detail: input.detail } : {}),
    ...(input.degraded !== undefined ? { degraded: input.degraded } : {}),
  };
}
