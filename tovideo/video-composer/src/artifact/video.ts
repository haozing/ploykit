import { createHash } from 'node:crypto';

import type {
  ArtifactBundle,
  AssetRef,
  Diagnostic,
  MotionFragment,
  Rational,
  TemporalWindow,
} from 'semantic-node-compiler';
import { canonicalizeJson, isPlainObject, stableStringify } from 'semantic-node-compiler';
import { MAX_BUNDLE_DEPTH, validateBundle } from 'semantic-node-compiler/artifacts';

import type {
  AudioClipPlan,
  CaptionCue,
  ResolvedTransition,
  VideoArtifact,
  VideoProvenance,
  VideoScene,
} from '../contract/video.js';
import { VIDEO_ARTIFACT_PROTOCOL_VERSION, videoDiagnostic } from '../contract/video.js';

const VIDEO_SCHEMA_CODE = 'VIDEO_ARTIFACT_INVALID';
const SHA256_HEX = /^[0-9a-f]{64}$/u;

/**
 * Current Node Artifact diagnostic vocabulary, mirrored here so Video Artifact
 * validation stays strict without importing compiler internals.
 */
const DIAGNOSTIC_PHASES = [
  'intent',
  'definition',
  'layout',
  'boundary',
  'context',
  'spatial',
  'temporal',
  'motion',
  'capability',
  'backend',
] as const;
const DIAGNOSTIC_SEVERITIES = ['error', 'warning', 'info'] as const;

export class VideoArtifactError extends Error {
  override readonly name = 'VideoArtifactError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

/* ------------------------------------------------------- minimal strict schema */

interface SchemaContext {
  readonly issues: Diagnostic[];
  fail(path: string, message: string, detail?: string): void;
}

interface Schema<T> {
  parse(value: unknown, path: string, context: SchemaContext): T | undefined;
}

function hasOwn(value: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(value, key);
}

function prefixPath(path: string, prefix: string): string {
  if (path === '$') return prefix;
  return path.startsWith('$') ? `${prefix}${path.slice(1)}` : `${prefix}.${path}`;
}

function createContext(): SchemaContext {
  const issues: Diagnostic[] = [];
  return {
    issues,
    fail(path, message, detail) {
      issues.push(videoDiagnostic({
        code: VIDEO_SCHEMA_CODE,
        phase: 'boundary',
        path,
        message,
        ...(detail !== undefined ? { detail } : {}),
      }));
    },
  };
}

type Shape = Readonly<Record<string, Schema<unknown>>>;

function objectSchema<T = Record<string, unknown>>(
  shape: Shape,
  optional: readonly string[] = [],
): Schema<T> {
  return {
    parse(value, path, context) {
      if (!isPlainObject(value)) {
        context.fail(path, 'Expected a plain object.');
        return undefined;
      }
      const before = context.issues.length;
      for (const key of Object.keys(value)) {
        if (shape[key] === undefined) {
          context.fail(`${path}.${key}`, `Unknown field "${key}".`);
        }
      }
      const result: Record<string, unknown> = {};
      for (const [key, schema] of Object.entries(shape)) {
        const fieldPath = `${path}.${key}`;
        if (!hasOwn(value, key)) {
          if (!optional.includes(key)) context.fail(fieldPath, `Missing required field "${key}".`);
          continue;
        }
        const fieldValue = value[key];
        if (fieldValue === undefined) {
          context.fail(fieldPath, `Field "${key}" cannot be undefined in a JSON-serializable artifact.`);
          continue;
        }
        const parsed = schema.parse(fieldValue, fieldPath, context);
        if (parsed !== undefined) result[key] = parsed;
      }
      return context.issues.length === before ? (result as unknown as T) : undefined;
    },
  };
}

function arraySchema<T>(
  item: Schema<T>,
  options: { minLength?: number; maxLength?: number } = {},
): Schema<T[]> {
  return {
    parse(value, path, context) {
      if (!Array.isArray(value)) {
        context.fail(path, 'Expected an array.');
        return undefined;
      }
      const before = context.issues.length;
      if (options.minLength !== undefined && value.length < options.minLength) {
        context.fail(path, `Expected at least ${options.minLength} item(s).`);
      }
      if (options.maxLength !== undefined && value.length > options.maxLength) {
        context.fail(path, `Expected at most ${options.maxLength} item(s).`);
      }
      const result: T[] = [];
      for (let index = 0; index < value.length; index += 1) {
        const parsed = item.parse(value[index], `${path}[${index}]`, context);
        if (parsed !== undefined) result.push(parsed);
      }
      return context.issues.length === before ? result : undefined;
    },
  };
}

function stringSchema(options: {
  nonEmpty?: boolean;
  values?: readonly string[];
  pattern?: RegExp;
  patternMessage?: string;
} = {}): Schema<string> {
  return {
    parse(value, path, context) {
      if (typeof value !== 'string') {
        context.fail(path, 'Expected a string.');
        return undefined;
      }
      if (options.nonEmpty === true && value.trim().length === 0) {
        context.fail(path, 'String cannot be empty.');
        return undefined;
      }
      if (options.values !== undefined && !options.values.includes(value)) {
        context.fail(path, `Unsupported value "${value}".`, `Allowed: ${options.values.join(', ')}.`);
        return undefined;
      }
      if (options.pattern !== undefined && !options.pattern.test(value)) {
        context.fail(path, options.patternMessage ?? `Value "${value}" has an unsupported shape.`);
        return undefined;
      }
      return value;
    },
  };
}

function numberSchema(options: {
  safeInteger?: boolean;
  min?: number;
  max?: number;
  positive?: boolean;
} = {}): Schema<number> {
  return {
    parse(value, path, context) {
      if (typeof value !== 'number' || !Number.isFinite(value)) {
        context.fail(path, 'Expected a finite number.');
        return undefined;
      }
      if (options.safeInteger === true && !Number.isSafeInteger(value)) {
        context.fail(path, 'Expected a safe integer.');
        return undefined;
      }
      if (options.positive === true && value <= 0) {
        context.fail(path, 'Expected a positive number.');
        return undefined;
      }
      if (options.min !== undefined && value < options.min) {
        context.fail(path, `Value must be >= ${options.min}.`);
        return undefined;
      }
      if (options.max !== undefined && value > options.max) {
        context.fail(path, `Value must be <= ${options.max}.`);
        return undefined;
      }
      return Object.is(value, -0) ? 0 : value;
    },
  };
}

function literalSchema<T extends string>(expected: T): Schema<T> {
  return {
    parse(value, path, context) {
      if (value !== expected) {
        context.fail(path, `Expected ${JSON.stringify(expected)}.`);
        return undefined;
      }
      return expected;
    },
  };
}

function booleanSchema(): Schema<boolean> {
  return {
    parse(value, path, context) {
      if (typeof value !== 'boolean') {
        context.fail(path, 'Expected a boolean.');
        return undefined;
      }
      return value;
    },
  };
}

function recordSchema<T>(valueSchema: Schema<T>): Schema<Record<string, T>> {
  return {
    parse(value, path, context) {
      if (!isPlainObject(value)) {
        context.fail(path, 'Expected an object record.');
        return undefined;
      }
      const before = context.issues.length;
      const result: Record<string, T> = {};
      for (const key of Object.keys(value)) {
        const entryPath = `${path}.${key}`;
        const entry = value[key];
        if (entry === undefined) {
          context.fail(entryPath, 'Record values cannot be undefined.');
          continue;
        }
        const parsed = valueSchema.parse(entry, entryPath, context);
        if (parsed !== undefined) result[key] = parsed;
      }
      return context.issues.length === before ? result : undefined;
    },
  };
}

/* --------------------------------------------------------------- leaf schemas */

const nonNegativeSafe = (): Schema<number> => numberSchema({ safeInteger: true, min: 0 });
const positiveSafe = (): Schema<number> => numberSchema({ safeInteger: true, positive: true });

const windowSchema = objectSchema<TemporalWindow>({
  start: nonNegativeSafe(),
  end: nonNegativeSafe(),
});

const frameRateSchema = objectSchema<Rational>({
  numerator: positiveSafe(),
  denominator: positiveSafe(),
});

const sourceRationalSchema = objectSchema<Rational>({
  numerator: nonNegativeSafe(),
  denominator: positiveSafe(),
});

const playbackRationalSchema = objectSchema<Rational>({
  numerator: positiveSafe(),
  denominator: positiveSafe(),
});

const viewportSchema = objectSchema<{ width: number; height: number }>({
  width: numberSchema({ positive: true }),
  height: numberSchema({ positive: true }),
});

const mediaMetadataSchema = objectSchema({
  durationSeconds: sourceRationalSchema,
  sourceFrameRate: sourceRationalSchema,
  hasAudio: booleanSchema(),
}, ['sourceFrameRate']);

const assetRefSchema = objectSchema<AssetRef>({
  assetId: stringSchema({ nonEmpty: true }),
  mimeType: stringSchema({ nonEmpty: true }),
  hash: stringSchema({ nonEmpty: true }),
  intrinsicSize: objectSchema({
    width: numberSchema({ positive: true }),
    height: numberSchema({ positive: true }),
  }),
  media: mediaMetadataSchema,
}, ['intrinsicSize', 'media']);

const diagnosticSchema = objectSchema<Diagnostic>({
  code: stringSchema({ nonEmpty: true }),
  phase: stringSchema({ values: DIAGNOSTIC_PHASES }),
  severity: stringSchema({ values: DIAGNOSTIC_SEVERITIES }),
  path: stringSchema({ nonEmpty: true }),
  ref: stringSchema({ nonEmpty: true }),
  message: stringSchema(),
  detail: stringSchema(),
  degraded: booleanSchema(),
}, ['ref', 'detail', 'degraded']);

const motionTrackSchema = objectSchema<Record<string, unknown>>({
  target: stringSchema({ nonEmpty: true }),
  keys: arraySchema(objectSchema({
    frame: nonNegativeSafe(),
    value: numberSchema(),
  }), { minLength: 1 }),
  before: literalSchema('hold'),
  after: literalSchema('hold'),
  easing: literalSchema('linear'),
});

const motionFragmentSchema = objectSchema<MotionFragment>({
  tracks: arraySchema(motionTrackSchema),
  diagnostics: arraySchema(diagnosticSchema),
});

const captionCueSchema = objectSchema<CaptionCue>({
  id: stringSchema({ nonEmpty: true }),
  text: stringSchema({ nonEmpty: true }),
  window: windowSchema,
});

const transitionSchema = objectSchema<ResolvedTransition>({
  id: stringSchema({ nonEmpty: true }),
  preset: stringSchema({ nonEmpty: true }),
  version: stringSchema({ nonEmpty: true }),
  from: stringSchema({ nonEmpty: true }),
  to: stringSchema({ nonEmpty: true }),
  window: windowSchema,
  motion: motionFragmentSchema,
});

const audioClipSchema = objectSchema<AudioClipPlan>({
  id: stringSchema({ nonEmpty: true }),
  assetId: stringSchema({ nonEmpty: true }),
  role: stringSchema({ values: ['narration', 'music', 'effect'] }),
  window: windowSchema,
  sourceStartSeconds: sourceRationalSchema,
  playbackRate: playbackRationalSchema,
  volume: arraySchema(objectSchema({
    frame: nonNegativeSafe(),
    value: numberSchema({ min: 0, max: 1 }),
  })),
});

const provenanceSchema = objectSchema<VideoProvenance>({
  videoSpecVersion: stringSchema({ nonEmpty: true }),
  algorithmSetVersion: stringSchema({ nonEmpty: true }),
  contextHash: stringSchema({
    pattern: SHA256_HEX,
    patternMessage: 'contextHash must be a 64-character lowercase sha256 hex string.',
  }),
  assetSnapshotHash: stringSchema({
    pattern: SHA256_HEX,
    patternMessage: 'assetSnapshotHash must be a 64-character lowercase sha256 hex string.',
  }),
  providerVersions: recordSchema(stringSchema({ nonEmpty: true })),
});

function checkBundleShape(
  value: unknown,
  path: string,
  context: SchemaContext,
  depth: number,
): void {
  if (depth > MAX_BUNDLE_DEPTH) {
    context.fail(path, `Artifact bundle nesting exceeds ${MAX_BUNDLE_DEPTH} levels.`);
    return;
  }
  if (!isPlainObject(value)) {
    context.fail(path, 'Artifact bundle must be a plain object with artifact and children.');
    return;
  }
  for (const key of Object.keys(value)) {
    if (key !== 'artifact' && key !== 'children') {
      context.fail(`${path}.${key}`, `Unknown bundle field "${key}".`);
    }
  }
  if (!hasOwn(value, 'artifact')) {
    context.fail(`${path}.artifact`, 'Missing required field "artifact".');
  } else if (value.artifact === undefined) {
    context.fail(`${path}.artifact`, 'Field "artifact" cannot be undefined.');
  }
  if (!hasOwn(value, 'children')) {
    context.fail(`${path}.children`, 'Missing required field "children".');
    return;
  }
  if (!Array.isArray(value.children)) {
    context.fail(`${path}.children`, 'children must be an array.');
    return;
  }
  value.children.forEach((child, index) => {
    checkBundleShape(child, `${path}.children[${index}]`, context, depth + 1);
  });
}

const bundleSchema: Schema<ArtifactBundle> = {
  parse(value, path, context) {
    const before = context.issues.length;
    checkBundleShape(value, path, context, 1);
    if (context.issues.length !== before) return undefined;

    // Reuse the Node Artifact public validator rather than reimplementing its
    // leaf schema or importing solver internals.
    for (const item of validateBundle(value)) {
      context.issues.push({
        ...item,
        path: prefixPath(item.path, path),
      });
    }
    return context.issues.length === before ? (value as ArtifactBundle) : undefined;
  },
};

const sceneSchema = objectSchema<VideoScene>({
  id: stringSchema({ nonEmpty: true }),
  window: windowSchema,
  bundle: bundleSchema,
});

const videoArtifactSchema = objectSchema<VideoArtifact>({
  protocolVersion: stringSchema({ nonEmpty: true }),
  videoId: stringSchema({ nonEmpty: true }),
  viewport: viewportSchema,
  frameRate: frameRateSchema,
  frameCount: positiveSafe(),
  scenes: arraySchema(sceneSchema, { minLength: 1 }),
  captions: arraySchema(captionCueSchema),
  transitions: arraySchema(transitionSchema),
  audio: arraySchema(audioClipSchema),
  assets: arraySchema(assetRefSchema),
  diagnostics: arraySchema(diagnosticSchema),
  provenance: provenanceSchema,
});

/* ------------------------------------------------------------ cross-field checks */

function error(code: string, path: string, message: string, detail?: string): Diagnostic {
  return videoDiagnostic({
    code,
    phase: 'boundary',
    path,
    message,
    ...(detail !== undefined ? { detail } : {}),
  });
}

function sameRational(left: Rational, right: Rational): boolean {
  return left.numerator === right.numerator && left.denominator === right.denominator;
}

function validWindow(window: TemporalWindow, frameCount: number): boolean {
  return window.start >= 0
    && window.end > window.start
    && window.end <= frameCount;
}

function collectDescendantNodeIds(
  bundle: ArtifactBundle,
  path: string,
  output: Array<{ nodeId: string; path: string }>,
): void {
  bundle.children.forEach((child, index) => {
    const childPath = `${path}.children[${index}]`;
    output.push({ nodeId: child.artifact.nodeId, path: `${childPath}.artifact.nodeId` });
    collectDescendantNodeIds(child, childPath, output);
  });
}

function crossCheck(artifact: VideoArtifact): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];

  if (artifact.protocolVersion !== VIDEO_ARTIFACT_PROTOCOL_VERSION) {
    diagnostics.push(error(
      'VIDEO_ARTIFACT_UNSUPPORTED_VERSION',
      '$.protocolVersion',
      `Unsupported Video Artifact protocol version "${artifact.protocolVersion}".`,
    ));
  }
  if (artifact.provenance.videoSpecVersion !== '1') {
    diagnostics.push(error(
      'VIDEO_ARTIFACT_PROVENANCE_INVALID',
      '$.provenance.videoSpecVersion',
      `Unsupported video spec version "${artifact.provenance.videoSpecVersion}".`,
    ));
  }

  const sceneIds = new Set<string>();
  const overlapByFrom = new Map<string, number>();
  for (const transition of artifact.transitions) {
    const overlap = transition.window.end - transition.window.start;
    overlapByFrom.set(transition.from, Math.max(0, overlap));
  }
  let cursor = 0;
  for (const [index, scene] of artifact.scenes.entries()) {
    const path = `$.scenes[${index}]`;
    if (sceneIds.has(scene.id)) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_SCENE_DUPLICATE',
        `${path}.id`,
        `Scene id "${scene.id}" is duplicated.`,
      ));
    }
    sceneIds.add(scene.id);

    const previous = artifact.scenes[index - 1];
    const expectedStart = index === 0
      ? 0
      : cursor - (previous === undefined ? 0 : overlapByFrom.get(previous.id) ?? 0);
    if (scene.window.start !== expectedStart) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_WINDOW_INVALID',
        `${path}.window`,
        `Scene "${scene.id}" must start at frame ${expectedStart}.`,
        `Received [${scene.window.start}, ${scene.window.end}).`,
      ));
    }
    if (scene.window.end <= scene.window.start) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_WINDOW_INVALID',
        `${path}.window`,
        `Scene "${scene.id}" must have a non-empty frame window.`,
      ));
    }
    if (scene.window.end > artifact.frameCount) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_WINDOW_INVALID',
        `${path}.window`,
        `Scene "${scene.id}" extends past the video frame domain.`,
      ));
    }

    const local = scene.bundle.artifact.temporal.frameCount;
    if (local !== scene.window.end - scene.window.start) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_SCENE_FRAME_COUNT_MISMATCH',
        `${path}.bundle.artifact.temporal.frameCount`,
        `Scene "${scene.id}" local frame count does not match its global window.`,
        `Window ${scene.window.end - scene.window.start}, local ${local}.`,
      ));
    }
    if (!sameRational(scene.bundle.artifact.temporal.frameRate, artifact.frameRate)) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_CONTEXT_MISMATCH',
        `${path}.bundle.artifact.temporal.frameRate`,
        `Scene "${scene.id}" was compiled with a different frame rate.`,
      ));
    }
    if (scene.bundle.artifact.provenance.algorithmSetVersion
      !== artifact.provenance.algorithmSetVersion) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_CONTEXT_MISMATCH',
        `${path}.bundle.artifact.provenance.algorithmSetVersion`,
        `Scene "${scene.id}" was compiled with a different Algorithm Set.`,
      ));
    }
    const sceneViewport = scene.bundle.artifact.scene.viewport;
    if (sceneViewport.width !== artifact.viewport.width
      || sceneViewport.height !== artifact.viewport.height) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_CONTEXT_MISMATCH',
        `${path}.bundle.artifact.scene.viewport`,
        `Scene "${scene.id}" was compiled for a different viewport.`,
      ));
    }

    cursor = scene.window.end;
  }

  if (artifact.frameCount !== cursor) {
    diagnostics.push(error(
      'VIDEO_ARTIFACT_FRAME_COUNT_MISMATCH',
      '$.frameCount',
      `Video frameCount must equal the end of the last scene window (${cursor}).`,
      `Received ${artifact.frameCount}.`,
    ));
  }

  // Scene ids and node ids share one namespace for adapters. A scene may
  // reuse its own root node name (the canonical sequential fixture does), but
  // another scene's root or any descendant must not collide with a scene id.
  artifact.scenes.forEach((scene, index) => {
    const rootNodeId = scene.bundle.artifact.nodeId;
    if (sceneIds.has(rootNodeId) && rootNodeId !== scene.id) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_SCENE_ID_CONFLICT',
        `$.scenes[${index}].bundle.artifact.nodeId`,
        `Node id "${rootNodeId}" collides with a video scene id.`,
      ));
    }
    const nodeIds: Array<{ nodeId: string; path: string }> = [];
    collectDescendantNodeIds(scene.bundle, `$.scenes[${index}].bundle`, nodeIds);
    for (const entry of nodeIds) {
      if (sceneIds.has(entry.nodeId)) {
        diagnostics.push(error(
          'VIDEO_ARTIFACT_SCENE_ID_CONFLICT',
          entry.path,
          `Node id "${entry.nodeId}" collides with a video scene id.`,
        ));
      }
    }
  });

  for (const [index, asset] of artifact.assets.entries()) {
    const path = `$.assets[${index}]`;
    const previous = artifact.assets[index - 1];
    if (previous !== undefined && previous.assetId === asset.assetId) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_ASSET_DUPLICATE',
        `${path}.assetId`,
        `Asset "${asset.assetId}" is published more than once.`,
      ));
    }
    if (previous !== undefined && previous.assetId > asset.assetId) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_ASSET_ORDER',
        `${path}.assetId`,
        'Assets must be sorted by assetId in code-unit order.',
      ));
    }
  }

  const expectedAssetHash = createHash('sha256')
    .update(stableStringify(artifact.assets), 'utf8')
    .digest('hex');
  const actualHash = artifact.provenance.assetSnapshotHash;
  if (expectedAssetHash !== actualHash) {
    diagnostics.push(error(
      'VIDEO_ARTIFACT_PROVENANCE_MISMATCH',
      '$.provenance.assetSnapshotHash',
      'assetSnapshotHash does not match the published assets.',
      `Expected ${expectedAssetHash}, received ${actualHash}.`,
    ));
  }

  const captionIds = new Set<string>();
  for (const [index, cue] of artifact.captions.entries()) {
    const path = `$.captions[${index}]`;
    if (captionIds.has(cue.id)) {
      diagnostics.push(error('VIDEO_ARTIFACT_CAPTION_INVALID', `${path}.id`, `Caption id "${cue.id}" is duplicated.`));
    }
    captionIds.add(cue.id);
    if (!validWindow(cue.window, artifact.frameCount)) {
      diagnostics.push(error('VIDEO_ARTIFACT_CAPTION_INVALID', `${path}.window`, `Caption "${cue.id}" window is outside the video frame domain.`));
    }
  }

  const transitionIds = new Set<string>();
  for (const [index, transition] of artifact.transitions.entries()) {
    const path = `$.transitions[${index}]`;
    if (transitionIds.has(transition.id)) {
      diagnostics.push(error('VIDEO_ARTIFACT_TRANSITION_INVALID', `${path}.id`, `Transition id "${transition.id}" is duplicated.`));
    }
    transitionIds.add(transition.id);
    if (!sceneIds.has(transition.from) || !sceneIds.has(transition.to)) {
      diagnostics.push(error('VIDEO_ARTIFACT_TRANSITION_INVALID', path, `Transition "${transition.id}" must reference two existing scenes.`));
    }
    if (transition.from === transition.to) {
      diagnostics.push(error('VIDEO_ARTIFACT_TRANSITION_INVALID', path, `Transition "${transition.id}" cannot connect a scene to itself.`));
    }
    const cutWindowValid = transition.preset === 'cut'
      && transition.window.start >= 0
      && transition.window.end >= transition.window.start
      && transition.window.end <= artifact.frameCount;
    if (!cutWindowValid && !validWindow(transition.window, artifact.frameCount)) {
      diagnostics.push(error('VIDEO_ARTIFACT_TRANSITION_INVALID', `${path}.window`, `Transition "${transition.id}" window is outside the video frame domain.`));
    }
  }

  // Adjacent transitions must not overlap: a scene standing between two
  // transitions needs at least one frame that belongs to neither window.
  const orderedTransitions = artifact.transitions
    .map((transition, index) => ({ transition, index }))
    .filter(({ transition }) => transition.window.end > transition.window.start)
    .sort((left, right) => (
      left.transition.window.start - right.transition.window.start
      || left.transition.window.end - right.transition.window.end
      || left.index - right.index
    ));
  for (let index = 1; index < orderedTransitions.length; index += 1) {
    const previous = orderedTransitions[index - 1];
    const current = orderedTransitions[index];
    if (previous === undefined || current === undefined) continue;
    if (current.transition.window.start < previous.transition.window.end) {
      diagnostics.push(error(
        'VIDEO_ARTIFACT_TRANSITION_INVALID',
        `$.transitions[${current.index}].window`,
        `Transition "${current.transition.id}" overlaps transition "${previous.transition.id}"; `
        + 'adjacent transitions must leave at least one exclusive scene frame.',
      ));
    }
  }

  const audioIds = new Set<string>();
  const assetIds = new Set(artifact.assets.map((asset) => asset.assetId));
  for (const [index, clip] of artifact.audio.entries()) {
    const path = `$.audio[${index}]`;
    if (audioIds.has(clip.id)) {
      diagnostics.push(error('VIDEO_ARTIFACT_AUDIO_INVALID', `${path}.id`, `Audio clip id "${clip.id}" is duplicated.`));
    }
    audioIds.add(clip.id);
    if (!assetIds.has(clip.assetId)) {
      diagnostics.push(error('VIDEO_ARTIFACT_AUDIO_INVALID', `${path}.assetId`, `Audio clip "${clip.id}" references an unpublished asset.`));
    }
    if (!validWindow(clip.window, artifact.frameCount)) {
      diagnostics.push(error('VIDEO_ARTIFACT_AUDIO_INVALID', `${path}.window`, `Audio clip "${clip.id}" window is outside the video frame domain.`));
    }
    for (const [keyIndex, key] of clip.volume.entries()) {
      if (key.frame > artifact.frameCount) {
        diagnostics.push(error(
          'VIDEO_ARTIFACT_AUDIO_INVALID',
          `${path}.volume[${keyIndex}].frame`,
          `Audio clip "${clip.id}" volume key is outside the video frame domain.`,
        ));
      }
    }
  }

  return diagnostics;
}

/* ------------------------------------------------------------ public handles */

/**
 * Strict, closed-schema validation. Returns one diagnostic per ABI violation;
 * an empty array means the artifact is structurally and semantically valid.
 */
export function validateVideoArtifact(value: unknown): Diagnostic[] {
  const context = createContext();
  const parsed = videoArtifactSchema.parse(value, '$', context);
  if (parsed === undefined) return context.issues;
  return [...context.issues, ...crossCheck(parsed as unknown as VideoArtifact)];
}

/** Canonical, deterministic JSON with sorted keys and no unsafe values. */
export function serializeVideoArtifact(artifact: VideoArtifact): string {
  const errors = validateVideoArtifact(artifact);
  const first = errors.find((diagnostic) => diagnostic.severity === 'error');
  if (first !== undefined) throw new VideoArtifactError(first.code, first.message);
  return JSON.stringify(canonicalizeJson(artifact), null, 2);
}

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch (cause) {
    throw new VideoArtifactError(
      'VIDEO_ARTIFACT_INVALID_JSON',
      `Video Artifact text is not valid JSON: ${cause instanceof Error ? cause.message : String(cause)}`,
    );
  }
}

/** Parses and validates canonical Video Artifact JSON. */
export function parseVideoArtifact(text: string): VideoArtifact {
  const parsed = parseJson(text);
  const errors = validateVideoArtifact(parsed);
  const first = errors.find((diagnostic) => diagnostic.severity === 'error');
  if (first !== undefined) throw new VideoArtifactError(first.code, first.message);
  return canonicalizeJson(parsed) as unknown as VideoArtifact;
}
