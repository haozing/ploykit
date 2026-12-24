import { createHash } from 'node:crypto';

import type {
  ArtifactBundle,
  AssetRef,
  Diagnostic,
  NodeCompiler,
  Outcome,
} from 'semantic-node-compiler';
import type { DiagnosticPhase, NodeIntent } from 'semantic-node-compiler';
import { hasErrors, isPlainObject, isRational, stableStringify } from 'semantic-node-compiler';

import type {
  VideoContext,
  VideoIntent,
  VideoProvenance,
  VideoScene,
} from '../contract/video.js';
import { VIDEO_INTENT_SPEC_VERSION, videoDiagnostic } from '../contract/video.js';
import type { NarrationCue, NarrationSnapshot } from '../contract/timing.js';
import { CAPTION_MAX_LINES, timingDiagnostic } from '../contract/timing.js';
import type { CaptionProvider } from '../providers/captions.js';
import type { NarrationProvider } from '../providers/narration.js';
import {
  mapNarrationCues,
  validateCaptionCues,
  validateNarrationSnapshot,
  withNarrationExtent,
} from '../solver/narration-timing.js';

/** Value produced by the sequential scene stage, before Video Artifact assembly. */
export interface SequentialScenesCompilation {
  frameCount: number;
  scenes: VideoScene[];
  captions: NarrationCue[];
  /** Scene id that authored each caption cue, parallel to `captions`. */
  captionSceneIds: string[];
  narrationAssets: Array<{
    sceneId: string;
    assetId: string;
    hash: string;
    mimeType: string;
    /** Authoritative audio length from the frozen provider snapshot. */
    frameCount: number;
    cues: NarrationCue[];
  }>;
  assets: AssetRef[];
  diagnostics: Diagnostic[];
  provenance: VideoProvenance;
}

export interface CompileSequentialScenesOptions {
  narration?: NarrationProvider;
  captions?: CaptionProvider;
}

const INTENT_KEYS = ['specVersion', 'videoId', 'scenes', 'transitions', 'audio'] as const;
const SCENE_KEYS = ['id', 'node', 'narrationAsset'] as const;
const TRANSITION_KEYS = ['id', 'from', 'to', 'preset', 'version'] as const;
const AUDIO_KEYS = [
  'id', 'assetId', 'role', 'window', 'sourceStartSeconds', 'playbackRate', 'volume', 'mimeType', 'hash',
] as const;
const CONTEXT_KEYS: readonly string[] = ['viewport', 'frameRate', 'styleRef', 'algorithmSetVersion', 'seed'];

function fail(
  code: string,
  phase: DiagnosticPhase,
  path: string,
  message: string,
  detail?: string,
): Diagnostic {
  return videoDiagnostic({
    code,
    phase,
    path,
    message,
    ...(detail !== undefined ? { detail } : {}),
  });
}

function hasOwn(value: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(value, key);
}

function isNonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0;
}

function unknownFields(
  value: Record<string, unknown>,
  allowed: readonly string[],
  path: string,
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  for (const key of Object.keys(value)) {
    if (!allowed.includes(key)) {
      diagnostics.push(fail(
        'VIDEO_INTENT_INVALID',
        'intent',
        `${path}.${key}`,
        `Unknown video intent field "${key}".`,
      ));
    }
  }
  return diagnostics;
}

/** Strict runtime validation of the caller-facing Video Intent. */
export function validateVideoIntent(value: unknown): Diagnostic[] {
  if (!isPlainObject(value)) {
    return [fail('VIDEO_INTENT_INVALID', 'intent', '$', 'Video intent must be a plain object.')];
  }

  const diagnostics: Diagnostic[] = unknownFields(value, INTENT_KEYS, '$');

  if (!hasOwn(value, 'specVersion')) {
    diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', '$.specVersion', 'Missing required field "specVersion".'));
  } else if (value.specVersion !== '1') {
    diagnostics.push(fail(
      'VIDEO_INTENT_VERSION_UNSUPPORTED',
      'intent',
      '$.specVersion',
      `Unsupported video intent spec version "${String(value.specVersion)}".`,
      `Expected "${VIDEO_INTENT_SPEC_VERSION}".`,
    ));
  }

  if (!isNonEmptyString(value.videoId)) {
    diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', '$.videoId', 'videoId must be a non-empty string.'));
  }

  const scenes = value.scenes;
  if (!Array.isArray(scenes)) {
    diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', '$.scenes', 'scenes must be an array.'));
    return diagnostics;
  }
  if (scenes.length === 0) {
    diagnostics.push(fail('VIDEO_SCENES_EMPTY', 'intent', '$.scenes', 'A video requires at least one scene.'));
    return diagnostics;
  }

  const seenIds = new Map<string, number>();
  const roots: Array<{ index: number; sceneId?: string; nodeId?: string }> = [];
  scenes.forEach((entry, index) => {
    const path = `$.scenes[${index}]`;
    if (!isPlainObject(entry)) {
      diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', path, 'Each scene must be a plain object.'));
      return;
    }
    diagnostics.push(...unknownFields(entry, SCENE_KEYS, path));

    if (!isNonEmptyString(entry.id)) {
      diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', `${path}.id`, 'Scene id must be a non-empty string.'));
    } else if (seenIds.has(entry.id)) {
      diagnostics.push(fail(
        'VIDEO_SCENE_ID_DUPLICATE',
        'intent',
        `${path}.id`,
        `Scene id "${entry.id}" is duplicated.`,
        `First declared at $.scenes[${seenIds.get(entry.id)}].`,
      ));
    } else {
      seenIds.set(entry.id, index);
    }

    if (!isPlainObject(entry.node)) {
      diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', `${path}.node`, 'Scene node must be a Node Intent object.'));
    }

    if (hasOwn(entry, 'narrationAsset') && !isNonEmptyString(entry.narrationAsset)) {
      diagnostics.push(fail(
        'VIDEO_INTENT_INVALID',
        'intent',
        `${path}.narrationAsset`,
        'narrationAsset must be a non-empty string when present.',
      ));
    }

    roots.push({
      index,
      ...(isNonEmptyString(entry.id) ? { sceneId: entry.id } : {}),
      ...(isPlainObject(entry.node) && isNonEmptyString(entry.node.nodeId)
        ? { nodeId: entry.node.nodeId }
        : {}),
    });
  });

  // Scene ids and node ids share one adapter-facing namespace. A scene may
  // carry the same name as its own root node (the plan's canonical fixture
  // does), but a scene id colliding with another scene's node id is rejected.
  for (const root of roots) {
    if (root.sceneId === undefined) continue;
    for (const other of roots) {
      if (other.index === root.index || other.nodeId === undefined) continue;
      if (other.nodeId === root.sceneId) {
        diagnostics.push(fail(
          'VIDEO_SCENE_ID_CONFLICT',
          'intent',
          `$.scenes[${root.index}].id`,
          `Scene id "${root.sceneId}" collides with the node id of $.scenes[${other.index}].`,
          `Both use "${root.sceneId}".`,
        ));
      }
    }
  }

  if (value.transitions !== undefined) {
    if (!Array.isArray(value.transitions)) {
      diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', '$.transitions', 'transitions must be an array.'));
    } else {
      const transitionIds = new Set<string>();
      value.transitions.forEach((entry, index) => {
        const path = `$.transitions[${index}]`;
        if (!isPlainObject(entry)) {
          diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', path, 'Each transition must be a plain object.'));
          return;
        }
        diagnostics.push(...unknownFields(entry, TRANSITION_KEYS, path));
        for (const key of ['id', 'from', 'to', 'preset'] as const) {
          if (!isNonEmptyString(entry[key])) {
            diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', `${path}.${key}`, `${key} must be a non-empty string.`));
          }
        }
        if (entry.version !== undefined && !isNonEmptyString(entry.version)) {
          diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', `${path}.version`, 'version must be a non-empty string when present.'));
        }
        if (isNonEmptyString(entry.id)) {
          if (transitionIds.has(entry.id)) {
            diagnostics.push(fail('VIDEO_TRANSITION_DUPLICATE', 'intent', `${path}.id`, `Transition id "${entry.id}" is duplicated.`));
          }
          transitionIds.add(entry.id);
        }
      });
    }
  }

  if (value.audio !== undefined) {
    if (!Array.isArray(value.audio)) {
      diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', '$.audio', 'audio must be an array.'));
    } else {
      const audioIds = new Set<string>();
      // Auto-generated narration clip ids share the audio-id namespace.
      if (Array.isArray(value.scenes)) {
        for (const scene of value.scenes) {
          if (isPlainObject(scene) && isNonEmptyString(scene.id) && isNonEmptyString(scene.narrationAsset)) {
            audioIds.add(`narration-${scene.id}`);
          }
        }
      }
      value.audio.forEach((entry, index) => {
        const path = `$.audio[${index}]`;
        if (!isPlainObject(entry)) {
          diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', path, 'Each audio clip must be a plain object.'));
          return;
        }
        diagnostics.push(...unknownFields(entry, AUDIO_KEYS, path));
        if (!isNonEmptyString(entry.id)) {
          diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', `${path}.id`, 'Audio id must be a non-empty string.'));
        } else if (audioIds.has(entry.id)) {
          diagnostics.push(fail('VIDEO_AUDIO_DUPLICATE', 'intent', `${path}.id`, `Audio clip id "${entry.id}" is duplicated.`));
        } else {
          audioIds.add(entry.id);
        }
        if (!isNonEmptyString(entry.assetId)) {
          diagnostics.push(fail('VIDEO_INTENT_INVALID', 'intent', `${path}.assetId`, 'Audio assetId must be a non-empty string.'));
        }
        for (const key of ['mimeType', 'hash'] as const) {
          if (entry[key] !== undefined && !isNonEmptyString(entry[key])) {
            diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', `${path}.${key}`, `${key} must be a non-empty string when present.`));
          }
        }
        if (!isNonEmptyString(entry.role) || !['narration', 'music', 'effect'].includes(entry.role)) {
          diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', `${path}.role`, 'Audio role must be narration, music or effect.'));
        }
        const window = entry.window;
        if (!isPlainObject(window)
          || !Number.isSafeInteger(window.start)
          || !Number.isSafeInteger(window.end)
          || (window.start as number) < 0
          || (window.end as number) <= (window.start as number)) {
          diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', `${path}.window`, 'Audio window must be a non-empty integer range.'));
        }
        for (const key of ['sourceStartSeconds', 'playbackRate'] as const) {
          const rational = entry[key];
          const minimum = key === 'sourceStartSeconds' ? 0 : 1;
          if (rational !== undefined && (!isRational(rational) || rational.numerator < minimum)) {
            diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', `${path}.${key}`, `${key} must be a ${minimum === 0 ? 'non-negative' : 'positive'} rational.`));
          }
        }
        if (entry.volume !== undefined) {
          if (!Array.isArray(entry.volume)) {
            diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', `${path}.volume`, 'volume must be an array.'));
          } else {
            let previousFrame = -1;
            entry.volume.forEach((point, pointIndex) => {
              const pointPath = `${path}.volume[${pointIndex}]`;
              if (!isPlainObject(point)
                || !Number.isSafeInteger(point.frame)
                || (point.frame as number) < 0
                || typeof point.value !== 'number'
                || !Number.isFinite(point.value)
                || point.value < 0
                || point.value > 1) {
                diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', pointPath, 'Volume points need an integer frame >= 0 and value in [0, 1].'));
                return;
              }
              const frame = point.frame as number;
              if (frame <= previousFrame) {
                diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', pointPath, 'Volume points must be strictly increasing by frame.'));
              }
              previousFrame = frame;
              if (isPlainObject(window) && Number.isSafeInteger(window.start) && Number.isSafeInteger(window.end)
                && (frame < (window.start as number) || frame > (window.end as number))) {
                diagnostics.push(fail('VIDEO_AUDIO_INVALID', 'intent', pointPath, 'Volume point frame must lie inside the clip window.'));
              }
            });
          }
        }
      });
    }
  }

  return diagnostics;
}
export function validateVideoContext(value: unknown): Diagnostic[] {
  if (!isPlainObject(value)) {
    return [fail('VIDEO_CONTEXT_INVALID', 'context', '$', 'Video context must be a plain object.')];
  }

  const diagnostics: Diagnostic[] = [];
  for (const key of Object.keys(value)) {
    if (!CONTEXT_KEYS.includes(key)) {
      diagnostics.push(fail(
        'VIDEO_CONTEXT_INVALID',
        'context',
        `$.${key}`,
        `Unknown video context field "${key}".`,
      ));
    }
  }

  const viewport = value.viewport;
  if (!isPlainObject(viewport)) {
    diagnostics.push(fail('VIDEO_CONTEXT_INVALID', 'context', '$.viewport', 'viewport must be an object.'));
  } else {
    for (const key of ['width', 'height'] as const) {
      const size = viewport[key];
      if (typeof size !== 'number' || !Number.isFinite(size) || size <= 0) {
        diagnostics.push(fail(
          'VIDEO_CONTEXT_INVALID',
          'context',
          `$.viewport.${key}`,
          'Viewport size must be a positive finite number.',
        ));
      }
    }
    for (const key of Object.keys(viewport)) {
      if (key !== 'width' && key !== 'height') {
        diagnostics.push(fail(
          'VIDEO_CONTEXT_INVALID',
          'context',
          `$.viewport.${key}`,
          `Unknown viewport field "${key}".`,
        ));
      }
    }
  }

  if (!isRational(value.frameRate) || value.frameRate.numerator <= 0) {
    diagnostics.push(fail(
      'VIDEO_CONTEXT_INVALID',
      'context',
      '$.frameRate',
      'frameRate must be a positive rational with safe integer parts.',
    ));
  }

  const styleRef = value.styleRef;
  if (!isPlainObject(styleRef)
    || !isNonEmptyString(styleRef.name)
    || !isNonEmptyString(styleRef.version)) {
    diagnostics.push(fail(
      'VIDEO_CONTEXT_INVALID',
      'context',
      '$.styleRef',
      'styleRef must be { name, version } with non-empty strings.',
    ));
  } else {
    for (const key of Object.keys(styleRef)) {
      if (key !== 'name' && key !== 'version') {
        diagnostics.push(fail(
          'VIDEO_CONTEXT_INVALID',
          'context',
          `$.styleRef.${key}`,
          `Unknown styleRef field "${key}".`,
        ));
      }
    }
  }

  if (!isNonEmptyString(value.algorithmSetVersion)) {
    diagnostics.push(fail(
      'VIDEO_CONTEXT_INVALID',
      'context',
      '$.algorithmSetVersion',
      'algorithmSetVersion must be a non-empty string.',
    ));
  }

  if (!Number.isSafeInteger(value.seed)) {
    diagnostics.push(fail('VIDEO_CONTEXT_INVALID', 'context', '$.seed', 'seed must be a safe integer.'));
  }

  return diagnostics;
}

function prefixPath(path: string, prefix: string): string {
  if (path === '$') return prefix;
  return path.startsWith('$') ? `${prefix}${path.slice(1)}` : `${prefix}.${path}`;
}

function mergeDiagnostics(...groups: readonly Diagnostic[][]): Diagnostic[] {  const seen = new Set<string>();
  const merged: Diagnostic[] = [];
  for (const group of groups) {
    for (const item of group) {
      const key = `${item.code}|${item.path}|${item.message}`;
      if (seen.has(key)) continue;
      seen.add(key);
      merged.push(item);
    }
  }
  return merged;
}

function mapSceneDiagnostic(
  item: Diagnostic,
  index: number,
  sceneId: string,
): Diagnostic {
  return {
    code: item.code,
    phase: item.phase,
    severity: item.severity,
    path: prefixPath(item.path, `$.scenes[${index}].node`),
    message: item.message,
    ...(item.ref !== undefined ? { ref: item.ref } : { ref: sceneId }),
    ...(item.detail !== undefined ? { detail: item.detail } : {}),
    ...(item.degraded !== undefined ? { degraded: item.degraded } : {}),
  };
}

function collectAssets(bundle: ArtifactBundle, output: AssetRef[]): void {
  for (const asset of bundle.artifact.assets) output.push(asset);
  for (const child of bundle.children) collectAssets(child, output);
}

function collectDescendantNodeIds(bundle: ArtifactBundle, output: string[]): void {
  for (const child of bundle.children) {
    output.push(child.artifact.nodeId);
    collectDescendantNodeIds(child, output);
  }
}

interface NormalizedAssets {
  assets: AssetRef[];
  errors: Diagnostic[];
}

/**
 * Deterministic asset publication: code-unit sorted by assetId, exact
 * duplicates removed, conflicting records for one asset id rejected.
 */
function normalizeAssets(records: readonly AssetRef[]): NormalizedAssets {
  const keyed = records.map((asset) => ({ asset, key: stableStringify(asset) }));
  keyed.sort((left, right) => {
    if (left.asset.assetId !== right.asset.assetId) {
      return left.asset.assetId < right.asset.assetId ? -1 : 1;
    }
    if (left.key === right.key) return 0;
    return left.key < right.key ? -1 : 1;
  });

  const assets: AssetRef[] = [];
  const errors: Diagnostic[] = [];
  let previous: { asset: AssetRef; key: string } | undefined;
  for (const entry of keyed) {
    if (previous !== undefined && previous.key === entry.key) continue;
    if (previous !== undefined && previous.asset.assetId === entry.asset.assetId) {
      errors.push(fail(
        'VIDEO_ASSET_CONFLICT',
        'boundary',
        '$.assets',
        `Asset id "${entry.asset.assetId}" was published with conflicting metadata.`,
        `Hashes: ${previous.asset.hash}, ${entry.asset.hash}.`,
      ));
      continue;
    }
    assets.push(entry.asset);
    previous = entry;
  }
  return { assets, errors };
}

function sha256Json(value: unknown): string {
  return createHash('sha256').update(stableStringify(value), 'utf8').digest('hex');
}

function relocateNarrationDiagnostic(
  item: Diagnostic,
  index: number,
  assetId: string,
): Diagnostic {
  return {
    code: item.code,
    phase: item.phase,
    severity: item.severity,
    path: `$.scenes[${index}].narrationAsset`,
    message: item.message,
    ref: assetId,
    ...(item.detail !== undefined ? { detail: item.detail } : {}),
    ...(item.degraded !== undefined ? { degraded: item.degraded } : {}),
  };
}

interface PreparedNarrations {
  snapshots: Map<string, NarrationSnapshot>;
  diagnostics: Diagnostic[];
  versions: Record<string, string>;
}

/**
 * Prepares every distinct narration asset before the first scene compiles.
 * The snapshot is cloned and frozen so a later provider call cannot change a
 * duration that has already been consumed.
 */
async function prepareNarrations(
  intent: VideoIntent,
  context: VideoContext,
  provider: NarrationProvider | undefined,
): Promise<Outcome<PreparedNarrations>> {
  const snapshots = new Map<string, NarrationSnapshot>();
  const diagnostics: Diagnostic[] = [];
  const errors: Diagnostic[] = [];
  const versions: Record<string, string> = {};

  for (const [index, scene] of intent.scenes.entries()) {
    const assetId = scene.narrationAsset;
    if (assetId === undefined || snapshots.has(assetId)) continue;
    if (provider === undefined) {
      errors.push(fail(
        'VIDEO_NARRATION_PROVIDER_MISSING',
        'context',
        `$.scenes[${index}].narrationAsset`,
        `Scene "${scene.id}" declares narration asset "${assetId}" but no NarrationProvider was injected.`,
      ));
      continue;
    }
    let prepared;
    try {
      prepared = await provider.prepare({ assetId, frameRate: context.frameRate });
    } catch (cause) {
      errors.push(fail(
        'VIDEO_NARRATION_PROVIDER_FAILED',
        'context',
        `$.scenes[${index}].narrationAsset`,
        `NarrationProvider threw while preparing asset "${assetId}".`,
        cause instanceof Error ? cause.message : String(cause),
      ));
      continue;
    }
    diagnostics.push(...prepared.diagnostics.map((item) =>
      relocateNarrationDiagnostic(item, index, assetId)));
    if (!prepared.ok) {
      errors.push(...prepared.errors.map((item) =>
        relocateNarrationDiagnostic(item, index, assetId)));
      continue;
    }
    const snapshot = prepared.value;
    const issues = validateNarrationSnapshot(snapshot, `$.scenes[${index}].narration`);
    if (issues.length > 0) {
      errors.push(...issues.map((item) => ({
        ...item,
        path: `$.scenes[${index}].narrationAsset`,
        ref: assetId,
      })));
      continue;
    }
    if (snapshot.assetId !== assetId) {
      errors.push(fail(
        'VIDEO_NARRATION_INVALID',
        'context',
        `$.scenes[${index}].narrationAsset`,
        `NarrationProvider returned assetId "${snapshot.assetId}" for requested "${assetId}".`,
      ));
      continue;
    }
    let frozen: NarrationSnapshot;
    try {
      frozen = JSON.parse(JSON.stringify(snapshot)) as NarrationSnapshot;
    } catch (cause) {
      errors.push(fail(
        'VIDEO_NARRATION_INVALID',
        'context',
        `$.scenes[${index}].narrationAsset`,
        'Narration snapshot is not JSON-serializable.',
        cause instanceof Error ? cause.message : String(cause),
      ));
      continue;
    }
    Object.freeze(frozen.cues);
    for (const cue of frozen.cues) Object.freeze(cue.window);
    snapshots.set(assetId, Object.freeze(frozen));
  }

  if (errors.length > 0) {
    return { ok: false, errors, diagnostics: mergeDiagnostics(diagnostics, errors) };
  }
  if (snapshots.size > 0 && provider?.version !== undefined) {
    versions.narration = provider.version;
  }
  return {
    ok: true,
    value: { snapshots, diagnostics, versions },
    diagnostics,
  };
}

/**
 * Caption provider contract: it may not retranscribe, drop or reorder cues.
 * The reference behavior is identity; a future segmentation provider may only
 * choose cue granularity while preserving exactly the same text.
 */
function validateCaptionSegmentation(
  input: readonly NarrationCue[],
  output: unknown,
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  if (!Array.isArray(output)) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_CAPTION_INVALID',
      phase: 'boundary',
      path: '$.captions',
      message: 'CaptionProvider output must be an array of cues.',
    }));
    return diagnostics;
  }
  if (output.length !== input.length) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_CAPTION_INVALID',
      phase: 'boundary',
      path: '$.captions',
      message: `CaptionProvider returned ${output.length} cues for ${input.length} narration cues.`,
    }));
    return diagnostics;
  }
  for (const [index, raw] of output.entries()) {
    const source = input[index];
    if (source === undefined) continue;
    if (!isPlainObject(raw)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `$.captions[${index}]`,
        message: 'CaptionProvider cues must be plain objects.',
      }));
      continue;
    }
    const cue = raw as { id?: unknown; text?: unknown; window?: unknown };
    if (typeof cue.id !== 'string' || typeof cue.text !== 'string'
      || !isPlainObject(cue.window)
      || !Number.isSafeInteger((cue.window as { start?: unknown }).start)
      || !Number.isSafeInteger((cue.window as { end?: unknown }).end)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `$.captions[${index}]`,
        message: 'Caption cues need string id/text and an integer window.',
      }));
      continue;
    }
    const window = cue.window as { start: number; end: number };
    if (cue.id !== source.id) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `$.captions[${index}].id`,
        message: `Caption id "${cue.id}" does not match narration cue "${source.id}".`,
      }));
    }
    if (cue.text !== source.text) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_RETRANSCRIBED',
        phase: 'boundary',
        path: `$.captions[${index}].text`,
        message: 'Caption text must remain identical to the narration cue text.',
      }));
    }
    if (window.start !== source.window.start || window.end !== source.window.end) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_WINDOW_MISMATCH',
        phase: 'boundary',
        path: `$.captions[${index}].window`,
        message: 'Caption window must match the narration cue window.',
      }));
    }
  }
  return diagnostics;
}

/**
 * Sequential scene compilation: each scene stays an independent Node compile
 * and is published as the Node Compiler's own public ArtifactBundle. The
 * composer reads only public artifact fields (nodeId, temporal.frameCount,
 * assets and provenance.algorithmSetVersion); it never inspects the resolved
 * scene model or any solver state.
 */
export async function compileSequentialScenes(
  node: NodeCompiler,
  videoIntent: VideoIntent,
  context: VideoContext,
  options: CompileSequentialScenesOptions = {},
): Promise<Outcome<SequentialScenesCompilation>> {
  const intentErrors = validateVideoIntent(videoIntent);
  const contextErrors = validateVideoContext(context);
  if (intentErrors.length > 0 || contextErrors.length > 0) {
    const errors = mergeDiagnostics(intentErrors, contextErrors);
    return { ok: false, errors, diagnostics: errors };
  }

  // Runtime validation has established the shapes above.
  const intent = videoIntent as VideoIntent;
  const validatedContext = context as VideoContext;

  // Narration is prepared and frozen BEFORE any scene compiles. A scene may
  // consume the extent; the extent never consumes the scene.
  const narration = await prepareNarrations(intent, validatedContext, options.narration);
  if (!narration.ok) {
    return { ok: false, errors: narration.errors, diagnostics: narration.diagnostics };
  }
  const narrationValue = narration.value;
  const providerVersions: Record<string, string> = { ...narrationValue.versions };
  const diagnostics: Diagnostic[] = [...narrationValue.diagnostics];

  const scenes: VideoScene[] = [];
  const captions: NarrationCue[] = [];
  const captionSceneIds: string[] = [];
  const narrationAssets: SequentialScenesCompilation['narrationAssets'] = [];
  const usedCaptionIds = new Set<string>();
  const assetRecords: AssetRef[] = [];
  for (const [assetId, snapshot] of narrationValue.snapshots) {
    assetRecords.push({
      assetId,
      mimeType: snapshot.mimeType ?? 'audio/wav',
      hash: snapshot.hash,
    });
  }
  let cursor = 0;

  for (const [index, scene] of intent.scenes.entries()) {
    const snapshot = scene.narrationAsset === undefined
      ? undefined
      : narrationValue.snapshots.get(scene.narrationAsset);
    let sceneNode: NodeIntent = scene.node;
    if (snapshot !== undefined) {
      try {
        sceneNode = withNarrationExtent(scene.node, snapshot, validatedContext.frameRate);
      } catch (cause) {
        const error = fail(
          'VIDEO_TIMING_DUPLICATE',
          'temporal',
          `$.scenes[${index}].node.timeline`,
          `Scene "${scene.id}" cannot accept the narration extent/windows.`,
          cause instanceof Error ? cause.message : String(cause),
        );
        return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
      }
    }

    let compiled;
    try {
      compiled = await node.compile(sceneNode, validatedContext);
    } catch (cause) {
      const error = fail(
        'VIDEO_NODE_COMPILE_FAILED',
        'boundary',
        `$.scenes[${index}].node`,
        `Node compiler threw while compiling scene "${scene.id}".`,
        cause instanceof Error ? cause.message : String(cause),
      );
      return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
    }
    if (!compiled.ok) {
      const mapped = compiled.diagnostics.map((item) =>
        mapSceneDiagnostic(item, index, scene.id));
      const errors = mergeDiagnostics(
        mapped.filter((item) => item.severity === 'error'),
        compiled.errors.map((item) => mapSceneDiagnostic(item, index, scene.id)),
      ).filter((item) => item.severity === 'error');
      if (compiled.errors.some((item) => item.code === 'TEMPORAL_CYCLE')) {
        const cycle = fail(
          'VIDEO_TIMING_CYCLE',
          'temporal',
          `$.scenes[${index}].node.timeline`,
          `Scene "${scene.id}" contains a temporal dependency cycle that involves narration.`,
        );
        errors.push(cycle);
        mapped.push(cycle);
      }
      return {
        ok: false,
        errors: errors.length > 0 ? errors : mapped.filter((item) => item.severity === 'error'),
        diagnostics: mergeDiagnostics(diagnostics, mapped),
      };
    }

    const artifact = compiled.artifact;
    const frameCount = artifact.temporal.frameCount;
    if (!Number.isSafeInteger(frameCount) || frameCount <= 0) {
      const error = fail(
        'VIDEO_SCENE_FRAME_COUNT_INVALID',
        'boundary',
        `$.scenes[${index}].node.temporal.frameCount`,
        `Scene "${scene.id}" published an invalid frame count.`,
      );
      return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
    }
    if (!Number.isSafeInteger(cursor + frameCount)) {
      const error = fail(
        'VIDEO_FRAME_COUNT_OVERFLOW',
        'boundary',
        '$.frameCount',
        'The sum of scene frame counts exceeds the safe integer domain.',
      );
      return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
    }

    if (artifact.provenance.algorithmSetVersion !== validatedContext.algorithmSetVersion) {
      const error = fail(
        'VIDEO_ALGORITHM_SET_MISMATCH',
        'boundary',
        `$.scenes[${index}].node.provenance.algorithmSetVersion`,
        `Scene "${scene.id}" was compiled with a different Algorithm Set.`,
        `Expected ${validatedContext.algorithmSetVersion}, received ${artifact.provenance.algorithmSetVersion}.`,
      );
      return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
    }

    const window = { start: cursor, end: cursor + frameCount };
    const bundle: ArtifactBundle = { artifact, children: compiled.children };
    scenes.push({ id: scene.id, window, bundle });
    diagnostics.push(...compiled.diagnostics.map((item) => mapSceneDiagnostic(item, index, scene.id)));
    collectAssets(bundle, assetRecords);

    if (snapshot !== undefined) {
      narrationAssets.push({
        sceneId: scene.id,
        assetId: snapshot.assetId,
        hash: snapshot.hash,
        mimeType: snapshot.mimeType ?? 'audio/wav',
        frameCount: snapshot.frameCount,
        cues: snapshot.cues.map((cue) => ({
          id: cue.id,
          text: cue.text,
          window: { start: cue.window.start, end: cue.window.end },
        })),
      });
      const localCues = mapNarrationCues(snapshot.cues, window.start);
      let captionCues: NarrationCue[] = localCues;
      if (options.captions !== undefined) {
        let segmented;
        try {
          segmented = options.captions.segment({
            cues: localCues,
            maxLines: CAPTION_MAX_LINES,
          });
        } catch (cause) {
          const error = fail(
            'VIDEO_CAPTION_PROVIDER_FAILED',
            'boundary',
            `$.scenes[${index}].captions`,
            `CaptionProvider threw while segmenting scene "${scene.id}".`,
            cause instanceof Error ? cause.message : String(cause),
          );
          return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
        }
        if (!isPlainObject(segmented) || typeof segmented.ok !== 'boolean'
          || !Array.isArray(segmented.diagnostics)) {
          const error = fail(
            'VIDEO_CAPTION_INVALID',
            'boundary',
            `$.scenes[${index}].captions`,
            'CaptionProvider returned a malformed outcome.',
          );
          return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
        }
        diagnostics.push(...segmented.diagnostics.map((item) =>
          relocateNarrationDiagnostic(item, index, scene.narrationAsset ?? scene.id)));
        if (!segmented.ok) {
          const errors = (Array.isArray(segmented.errors) ? segmented.errors : segmented.diagnostics).map((item) =>
            relocateNarrationDiagnostic(item, index, scene.narrationAsset ?? scene.id));
          return {
            ok: false,
            errors,
            diagnostics: mergeDiagnostics(diagnostics, errors),
          };
        }
        const issues = validateCaptionSegmentation(localCues, segmented.value);
        if (issues.length > 0) {
          const errors = issues.map((item) => ({
            ...item,
            path: prefixPath(item.path, `$.scenes[${index}]`),
          }));
          return {
            ok: false,
            errors,
            diagnostics: mergeDiagnostics(diagnostics, errors),
          };
        }
        captionCues = segmented.value as NarrationCue[];
        if (options.captions.version !== undefined) {
          providerVersions.captions = options.captions.version;
        }
      }
      captions.push(...captionCues.map((cue, cueIndex) => {
        // Reusing one narration asset across scenes repeats its cue ids. Caption
        // ids are global, so only the colliding occurrences get a deterministic
        // scene-index prefix; a single-scene video keeps the authored ids.
        let id = cue.id;
        if (usedCaptionIds.has(id)) id = `s${index}-${cue.id}`;
        while (usedCaptionIds.has(id)) id = `s${index}-${cueIndex}-${cue.id}`;
        usedCaptionIds.add(id);
        return {
          id,
          text: cue.text,
          window: { start: cue.window.start, end: cue.window.end },
        };
      }));
      captionSceneIds.push(...captionCues.map(() => scene.id));
    }

    cursor = window.end;
  }

  const sceneIds = new Set(scenes.map((scene) => scene.id));
  for (const [index, scene] of scenes.entries()) {
    const descendantIds: string[] = [];
    collectDescendantNodeIds(scene.bundle, descendantIds);
    for (const nodeId of descendantIds) {
      if (sceneIds.has(nodeId)) {
        const error = fail(
          'VIDEO_SCENE_ID_CONFLICT',
          'boundary',
          `$.scenes[${index}].bundle.children`,
          `Descendant node id "${nodeId}" collides with a video scene id.`,
        );
        return { ok: false, errors: [error], diagnostics: mergeDiagnostics(diagnostics, [error]) };
      }
    }
  }

  const normalizedAssets = normalizeAssets(assetRecords);
  if (normalizedAssets.errors.length > 0) {
    return {
      ok: false,
      errors: normalizedAssets.errors,
      diagnostics: mergeDiagnostics(diagnostics, normalizedAssets.errors),
    };
  }

  const captionIssues = validateCaptionCues(captions, cursor);
  if (hasErrors(captionIssues)) {
    const errors = captionIssues.filter((item) => item.severity === 'error');
    return {
      ok: false,
      errors,
      diagnostics: mergeDiagnostics(diagnostics, captionIssues),
    };
  }

  const contextHash = sha256Json({
    viewport: { ...validatedContext.viewport },
    frameRate: { ...validatedContext.frameRate },
    styleRef: { ...validatedContext.styleRef },
    algorithmSetVersion: validatedContext.algorithmSetVersion,
    seed: validatedContext.seed,
  });
  // The published `assets` list stays the Task 12 contract: only Node asset
  // refs. Narration identity is recorded separately in providerVersions/audio
  // plans, so the artifact's asset snapshot hash remains reproducible from
  // `artifact.assets` alone.
  const assetSnapshotHash = sha256Json(normalizedAssets.assets);

  return {
    ok: true,
    value: {
      frameCount: cursor,
      scenes,
      captions,
      captionSceneIds,
      narrationAssets,
      assets: normalizedAssets.assets,
      diagnostics: mergeDiagnostics(diagnostics),
      provenance: {
        videoSpecVersion: '1',
        algorithmSetVersion: validatedContext.algorithmSetVersion,
        contextHash,
        assetSnapshotHash,
        providerVersions,
      },
    },
    diagnostics: mergeDiagnostics(diagnostics),
  };
}

