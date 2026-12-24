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
import { planAudioMix, validateAudioPolicy } from '../solver/audio-plan.js';
import { validateCaptionCues } from '../solver/narration-timing.js';

function audioMimeFromName(assetId: string): string {
  const lower = assetId.toLowerCase();
  if (lower.endsWith('.mp3')) return 'audio/mpeg';
  if (lower.endsWith('.ogg') || lower.endsWith('.oga')) return 'audio/ogg';
  if (lower.endsWith('.m4a') || lower.endsWith('.mp4')) return 'audio/mp4';
  if (lower.endsWith('.flac')) return 'audio/flac';
  if (lower.endsWith('.webm')) return 'audio/webm';
  if (lower.endsWith('.wav')) return 'audio/wav';
  return 'audio/wav';
}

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
  captionSceneIds: readonly string[],
  sequentialScenes: Array<{ id: string; window: { start: number; end: number } }>,
  solvedScenes: Array<{ id: string; window: { start: number; end: number } }>,
): CaptionCue[] {
  const sequentialStart = new Map(sequentialScenes.map((scene) => [scene.id, scene.window.start] as const));
  const solvedStart = new Map(solvedScenes.map((scene) => [scene.id, scene.window.start] as const));
  return captions.map((caption, index) => {
    const sceneId = captionSceneIds[index];
    if (sceneId === undefined) return caption;
    const delta = (solvedStart.get(sceneId) ?? 0) - (sequentialStart.get(sceneId) ?? 0);
    if (delta === 0) return caption;
    return {
      id: caption.id,
      text: caption.text,
      window: { start: caption.window.start + delta, end: caption.window.end + delta },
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
      const policyDiagnostics = validateAudioPolicy(audioPolicy);
      if (policyDiagnostics.length > 0) {
        return failed(policyDiagnostics, policyDiagnostics);
      }
      const compiled = await compileSequentialScenes(node, videoIntent, context, {
        ...(narration !== undefined ? { narration } : {}),
        ...(captions !== undefined ? { captions } : {}),
      });
      if (!compiled.ok) {
        return failed(compiled.errors, compiled.diagnostics);
      }

      const value = compiled.value;
      const transitionIntents = videoIntent.transitions ?? [];
      const transitionInputs: Array<{
        id: string;
        from: string;
        to: string;
        preset: string;
        version: string;
        overlapFrames: number;
      }> = [];
      const transitionIntentIndexes: number[] = [];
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
        let overlapFrames;
        try {
          overlapFrames = preset.overlapFrames({
            fromFrames: fromScene.bundle.artifact.temporal.frameCount,
            toFrames: toScene.bundle.artifact.temporal.frameCount,
            frameRate: context.frameRate,
          });
        } catch (cause) {
          return failed([compileError(
            'VIDEO_TRANSITION_PRESET_FAILED',
            `$.transitions[${index}].preset`,
            `Transition preset "${intent.preset}" threw while computing overlap.`,
            cause instanceof Error ? cause.message : String(cause),
          )]);
        }
        // A non-cut preset that resolves to zero overlap (e.g. a one- or
        // two-frame scene with the default crossfade) degenerates to a cut:
        // publishing an empty non-cut transition window would contradict the
        // artifact validator's domain. Drop it instead of failing the compile.
        if (preset.name !== 'cut' && overlapFrames === 0) continue;
        transitionInputs.push({
          id: intent.id,
          from: intent.from,
          to: intent.to,
          preset: preset.name,
          version: preset.version,
          overlapFrames,
        });
        transitionIntentIndexes.push(index);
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
        const intentIndex = transitionIntentIndexes[index] ?? index;
        const preset = transitions.get(transition.preset, transition.version);
        let outcome;
        try {
          outcome = preset.compile({
            from: transition.from,
            to: transition.to,
            window: transition.window,
            frameRate: context.frameRate,
          });
        } catch (cause) {
          return failed([compileError(
            'VIDEO_TRANSITION_PRESET_FAILED',
            `$.transitions[${intentIndex}]`,
            `Transition preset "${transition.preset}" threw while compiling its motion.`,
            cause instanceof Error ? cause.message : String(cause),
          )]);
        }
        if (!outcome.ok) {
          const errors = outcome.errors.map((item) => ({
            ...item,
            path: item.path.startsWith('$') ? `$.transitions[${intentIndex}]${item.path.slice(1)}` : item.path,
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

      const shiftedCaptions = shiftCaptions(
        value.captions,
        value.captionSceneIds,
        value.scenes,
        scenes,
      );

      const narrationClips: AudioClipPlan[] = [];
      const narrationWindows: TemporalWindow[] = [];
      const narrationErrors: Diagnostic[] = [];
      let previousSpeechEnd = -1;
      let previousSpeechLabel = '';
      for (const asset of value.narrationAssets) {
        const scene = scenes.find((candidate) => candidate.id === asset.sceneId);
        if (scene === undefined) continue;
        const speechStart = scene.window.start;
        const speechEnd = speechStart + asset.frameCount;
        if (speechEnd > solved.frameCount) {
          narrationErrors.push(compileError(
            'VIDEO_NARRATION_WINDOW_INVALID',
            `$.scenes[${scenes.indexOf(scene)}].narrationAsset`,
            `Narration "${asset.assetId}" spans frames [${speechStart}, ${speechEnd}) past the video frame count ${solved.frameCount}.`,
          ));
        }
        // The clip is the audio asset itself (authoritative snapshot frame
        // count), anchored at the scene's visual start — not the scene window,
        // which may be longer or shorter than the recording.
        narrationClips.push({
          id: `narration-${asset.sceneId}`,
          assetId: asset.assetId,
          role: 'narration',
          window: { start: speechStart, end: speechEnd },
          sourceStartSeconds: { numerator: 0, denominator: 1 },
          playbackRate: { numerator: 1, denominator: 1 },
          volume: [{ frame: speechStart, value: 1 }],
        });
        // Ducking follows actual speech cues, not the whole scene window. Cue
        // windows are scene-local, so shift them by the solved scene start —
        // never by a delta against the sequential pre-transition start.
        for (const cue of asset.cues) {
          const start = scene.window.start + cue.window.start;
          const end = scene.window.start + cue.window.end;
          const label = `cue "${cue.id}" of scene "${asset.sceneId}"`;
          if (previousSpeechEnd > start) {
            narrationErrors.push(compileError(
              'VIDEO_NARRATION_OVERLAP',
              `$.scenes[${scenes.indexOf(scene)}].narrationAsset`,
              `${label} (${start}..${end}) overlaps ${previousSpeechLabel} (which ends at ${previousSpeechEnd}).`,
              `Transition overlaps may overlap pictures, but voice must stay sequential; overlap: ${previousSpeechEnd - start} frame(s).`,
            ));
          }
          if (end > previousSpeechEnd) {
            previousSpeechEnd = end;
            previousSpeechLabel = label;
          }
          narrationWindows.push({ start, end });
        }
      }
      if (narrationErrors.length > 0) {
        const captionErrors = validateCaptionCues(shiftedCaptions, solved.frameCount)
          .filter((item) => item.severity === 'error');
        const errors = [...narrationErrors, ...captionErrors];
        return failed(errors, [...value.diagnostics, ...errors]);
      }
      const captionErrors = validateCaptionCues(shiftedCaptions, solved.frameCount)
        .filter((item) => item.severity === 'error');
      if (captionErrors.length > 0) {
        return failed(captionErrors, [...value.diagnostics, ...captionErrors]);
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
        const existing = assets.find((asset) => asset.assetId === intent.assetId);
        if (existing !== undefined) {
          // Reusing an asset already published by a scene (e.g. narration):
          // an explicit hash/mime must agree; omission inherits the record.
          if ((intent.mimeType !== undefined && intent.mimeType !== existing.mimeType)
            || (intent.hash !== undefined && intent.hash !== existing.hash)) {
            return failed([compileError(
              'VIDEO_ASSET_CONFLICT',
              `$.audio`,
              `Audio asset "${intent.assetId}" conflicts with the already published asset record.`,
              `Published ${existing.mimeType}/${existing.hash}, requested ${intent.mimeType ?? '(inherit)'}/${intent.hash ?? '(inherit)'}.`,
            )]);
          }
          continue;
        }
        const reference = {
          assetId: intent.assetId,
          mimeType: intent.mimeType ?? audioMimeFromName(intent.assetId),
          // Unknown content cannot claim a content hash; an opaque reference
          // id keeps the snapshot deterministic without faking content identity.
          hash: intent.hash ?? `external-ref:${intent.assetId}`,
        };
        assets.push(reference);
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
