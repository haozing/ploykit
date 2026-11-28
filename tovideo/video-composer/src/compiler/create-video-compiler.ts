import { createHash } from 'node:crypto';

import type { Diagnostic, MotionFragment, NodeCompiler, TemporalWindow } from 'semantic-node-compiler';
import { hasErrors, stableStringify } from 'semantic-node-compiler';

import type {
  AudioClipPlan,
  CaptionCue,
  ResolvedTransition,
  VideoArtifact,
  VideoCompileResult,
  VideoContext,
  VideoIntent,
} from '../contract/video.js';
import { VIDEO_ARTIFACT_PROTOCOL_VERSION, videoDiagnostic } from '../contract/video.js';
import type { AudioPolicy } from '../contract/audio.js';
import { DEFAULT_AUDIO_POLICY } from '../contract/audio.js';
import { validateVideoArtifact } from '../artifact/video.js';
import { compileSequentialScenes } from './compile-scenes.js';
import type { CaptionProvider } from '../providers/captions.js';
import type { NarrationProvider } from '../providers/narration.js';
import { TransitionPresetRegistry } from '../registry/transitions.js';
import { createDefaultTransitionRegistry } from '../registry/default-transitions.js';
import {
  solveGlobalTimeline,
  VideoTimelineError,
} from '../solver/global-timeline.js';
import { planAudioMix } from '../solver/audio-plan.js';

export interface CreateVideoCompilerOptions {
  services: {
    /** The only Node Compiler surface this package is allowed to orchestrate. */
    node: NodeCompiler;
    /** Required only for scenes that declare `narrationAsset`. */
    narration?: NarrationProvider;
    /** Optional caption segmentation; identity when omitted. */
    captions?: CaptionProvider;
    /** Omit for the built-in cut/crossfade/wipe/slide set. */
    transitions?: TransitionPresetRegistry;
    /** Music ducking policy; defaults to 0.25 with no ramps. */
    audioPolicy?: AudioPolicy;
  };
}

export interface VideoCompiler {
  compile(videoIntent: VideoIntent, context: VideoContext): Promise<VideoCompileResult>;
}

function validationErrors(diagnostics: Diagnostic[]): Diagnostic[] {
  return diagnostics.filter((diagnostic) => diagnostic.severity === 'error');
}

function compileError(code: string, path: string, message: string, detail?: string): Diagnostic {
  return videoDiagnostic({
    code,
    phase: 'boundary',
    path,
    message,
    ...(detail !== undefined ? { detail } : {}),
  });
}

function failed(errors: Diagnostic[], diagnostics: Diagnostic[] = errors): VideoCompileResult {
  return { ok: false, errors, diagnostics };
}

function shiftCaptions(
  captions: CaptionCue[],
  sequentialScenes: Array<{ id: string; window: { start: number; end: number } }>,
  solvedScenes: Array<{ id: string; window: { start: number; end: number } }>,
): CaptionCue[] {
  return captions.map((caption) => {
    const index = sequentialScenes.findIndex((scene) => (
      caption.window.start >= scene.window.start && caption.window.start < scene.window.end
    ));
    if (index < 0) return caption;
    const delta = (solvedScenes[index]?.window.start ?? 0) - (sequentialScenes[index]?.window.start ?? 0);
    const scene = solvedScenes[index];
    const next = solvedScenes[index + 1];
    const start = Math.max(scene?.window.start ?? 0, caption.window.start + delta);
    const end = Math.min(
      scene?.window.end ?? Number.POSITIVE_INFINITY,
      next?.window.start ?? Number.POSITIVE_INFINITY,
      caption.window.end + delta,
    );
    if (start === caption.window.start && end === caption.window.end) return caption;
    return {
      id: caption.id,
      text: caption.text,
      window: { start, end },
    };
  });
}

/**
 * Composition root. It deliberately holds only the public NodeCompiler port;
 * no solver, registry, session or Scene Model is reachable from here.
 */
export function createVideoCompiler(options: CreateVideoCompilerOptions): VideoCompiler {
  const node = options.services.node;
  if (node === null || typeof node !== 'object' || typeof node.compile !== 'function') {
    throw new TypeError('createVideoCompiler requires services.node to implement compile().');
  }
  if (options.services.narration !== undefined
    && typeof options.services.narration.prepare !== 'function') {
    throw new TypeError('createVideoCompiler requires services.narration.prepare().');
  }
  if (options.services.captions !== undefined
    && typeof options.services.captions.segment !== 'function') {
    throw new TypeError('createVideoCompiler requires services.captions.segment().');
  }
  const narration = options.services.narration;
  const captions = options.services.captions;
  const transitions = options.services.transitions ?? createDefaultTransitionRegistry();
  const audioPolicy = options.services.audioPolicy ?? DEFAULT_AUDIO_POLICY;

  return {
    async compile(videoIntent, context) {
      const compiled = await compileSequentialScenes(node, videoIntent, context, {
        ...(narration !== undefined ? { narration } : {}),
        ...(captions !== undefined ? { captions } : {}),
      });
      if (!compiled.ok) {
        return failed(compiled.errors, compiled.diagnostics);
      }

      const value = compiled.value;
      const transitionIntents = videoIntent.transitions ?? [];
      const transitionInputs = [];
      for (const [index, intent] of transitionIntents.entries()) {
        const fromScene = value.scenes.find((scene) => scene.id === intent.from);
        const toScene = value.scenes.find((scene) => scene.id === intent.to);
        if (fromScene === undefined || toScene === undefined) {
          return failed([compileError(
            'VIDEO_TRANSITION_ENDPOINT_MISSING',
            `$.transitions[${index}]`,
            `Transition "${intent.id}" references an unknown scene.`,
          )]);
        }
        let preset;
        try {
          preset = transitions.get(intent.preset, intent.version);
        } catch (cause) {
          return failed([compileError(
            'VIDEO_TRANSITION_NOT_FOUND',
            `$.transitions[${index}].preset`,
            `Transition preset "${intent.preset}" is not registered.`,
            cause instanceof Error ? cause.message : String(cause),
          )]);
        }
        transitionInputs.push({
          id: intent.id,
          from: intent.from,
          to: intent.to,
          preset: preset.name,
          version: preset.version,
          overlapFrames: preset.overlapFrames({
            fromFrames: fromScene.bundle.artifact.temporal.frameCount,
            toFrames: toScene.bundle.artifact.temporal.frameCount,
            frameRate: context.frameRate,
          }),
        });
      }

      let solved;
      try {
        solved = solveGlobalTimeline({
          scenes: value.scenes.map((scene) => ({
            id: scene.id,
            frameCount: scene.bundle.artifact.temporal.frameCount,
          })),
          transitions: transitionInputs,
        });
      } catch (cause) {
        if (cause instanceof VideoTimelineError) {
          return failed([compileError(cause.code, '$.transitions', cause.message)]);
        }
        throw cause;
      }

      const scenes = value.scenes.map((scene, index) => ({
        ...scene,
        window: solved.scenes[index]?.window ?? scene.window,
      }));

      const resolvedTransitions: ResolvedTransition[] = [];
      for (const [index, transition] of solved.transitions.entries()) {
        const preset = transitions.get(transition.preset, transition.version);
        const outcome = preset.compile({
          from: transition.from,
          to: transition.to,
          window: transition.window,
          frameRate: context.frameRate,
        });
        if (!outcome.ok) {
          const errors = outcome.errors.map((item) => ({
            ...item,
            path: item.path.startsWith('$') ? `$.transitions[${index}]${item.path.slice(1)}` : item.path,
          }));
          return failed(errors, [...value.diagnostics, ...outcome.diagnostics]);
        }
        const motion: MotionFragment = {
          tracks: outcome.value.tracks.map((track) => ({
            ...track,
            keys: track.keys.map((key) => ({ frame: key.frame, value: key.value })),
          })),
          diagnostics: outcome.value.diagnostics.map((item) => ({ ...item })),
        };
        resolvedTransitions.push({
          id: transition.id,
          preset: transition.preset,
          version: transition.version,
          from: transition.from,
          to: transition.to,
          window: { start: transition.window.start, end: transition.window.end },
          motion,
        });
      }

      const shiftedCaptions = shiftCaptions(value.captions, value.scenes, scenes);

      const narrationClips: AudioClipPlan[] = [];
      const narrationWindows: TemporalWindow[] = [];
      for (const asset of value.narrationAssets) {
        const scene = scenes.find((candidate) => candidate.id === asset.sceneId);
        if (scene === undefined) continue;
        narrationClips.push({
          id: `narration-${asset.sceneId}`,
          assetId: asset.assetId,
          role: 'narration',
          window: { start: scene.window.start, end: scene.window.end },
          sourceStartSeconds: { numerator: 0, denominator: 1 },
          playbackRate: { numerator: 1, denominator: 1 },
          volume: [{ frame: scene.window.start, value: 1 }],
        });
        // Ducking follows actual speech cues, not the whole scene window. Cue
        // windows are scene-local, so shift them by the solved scene start —
        // never by a delta against the sequential pre-transition start.
        for (const cue of asset.cues) {
          narrationWindows.push({
            start: scene.window.start + cue.window.start,
            end: scene.window.start + cue.window.end,
          });
        }
      }
      const authoredClips: AudioClipPlan[] = (videoIntent.audio ?? []).map((clip) => ({
        id: clip.id,
        assetId: clip.assetId,
        role: clip.role,
        window: { start: clip.window.start, end: clip.window.end },
        sourceStartSeconds: clip.sourceStartSeconds ?? { numerator: 0, denominator: 1 },
        playbackRate: clip.playbackRate ?? { numerator: 1, denominator: 1 },
        volume: clip.volume ?? [{ frame: clip.window.start, value: 1 }],
      }));
      const audio = planAudioMix({
        clips: [...narrationClips, ...authoredClips],
        narrationWindows,
        policy: audioPolicy,
      });

      // Authored audio assets join the published asset list. The snapshot hash
      // is recomputed from the final list so the artifact stays self-verifying.
      const assets = [...value.assets];
      for (const intent of videoIntent.audio ?? []) {
        const reference = {
          assetId: intent.assetId,
          mimeType: intent.mimeType ?? 'audio/wav',
          hash: intent.hash ?? `sha256:video-audio:${intent.assetId}`,
        };
        const existing = assets.find((asset) => asset.assetId === intent.assetId);
        if (existing === undefined) {
          assets.push(reference);
        } else if (existing.mimeType !== reference.mimeType || existing.hash !== reference.hash) {
          return failed([compileError(
            'VIDEO_ASSET_CONFLICT',
            '$.audio',
            `Audio asset "${intent.assetId}" conflicts with an already published asset.`,
            `Published ${existing.mimeType}/${existing.hash}, requested ${reference.mimeType}/${reference.hash}.`,
          )]);
        }
      }
      assets.sort((left, right) => {
        if (left.assetId !== right.assetId) return left.assetId < right.assetId ? -1 : 1;
        const leftKey = stableStringify(left);
        const rightKey = stableStringify(right);
        return leftKey < rightKey ? -1 : leftKey > rightKey ? 1 : 0;
      });
      const assetSnapshotHash = createHash('sha256')
        .update(stableStringify(assets), 'utf8')
        .digest('hex');
      const provenance = { ...value.provenance, assetSnapshotHash };

      const artifact: VideoArtifact = {
        protocolVersion: VIDEO_ARTIFACT_PROTOCOL_VERSION,
        videoId: videoIntent.videoId,
        viewport: { ...context.viewport },
        frameRate: { ...context.frameRate },
        frameCount: solved.frameCount,
        scenes,
        captions: shiftedCaptions,
        transitions: resolvedTransitions,
        audio,
        assets,
        diagnostics: value.diagnostics,
        provenance,
      };

      // A compiler must never return an artifact its own parser would reject.
      const artifactDiagnostics = validateVideoArtifact(artifact);
      if (hasErrors(artifactDiagnostics)) {
        const errors = validationErrors(artifactDiagnostics);
        return failed(errors, [...value.diagnostics, ...artifactDiagnostics]);
      }

      return { ok: true, artifact, diagnostics: artifact.diagnostics };
    },
  };
}
