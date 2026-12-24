/**
 * Component source adapter (remediation plan Task 5): the author-time compile
 * lane that turns one ComponentSource × StyleProfile × Viewport × FPS into an
 * immutable NodePackage v9 variant.
 *
 * This is tooling, not a core module: it lives under scripts/ so the compiler
 * layer graph stays untouched. It reuses the existing machinery end to end —
 *
 *   - `createNodeCompiler` + the Pack SDK (`composeNodePacks`) assemble the
 *     Definition world; compilation always runs a REGISTERED Definition's
 *     template. The source document is DATA: its `inputs` are validated and
 *     handed to the definition, and nothing inside the source is ever
 *     executed (plan Global Constraint: 不执行任意用户代码).
 *   - `measurement-resvg` / `assets-local-svg` are the real provider ports;
 *     the Go adapter materializes workspace assets into `--asset-dir` and
 *     this module maps them by id.
 *   - `buildNodePackage` (scripts/lib/node-package.ts) produces the exact
 *     manifest/bundle texts the Go consumer ingests; the free-scene lane
 *     freezes through `freezeScene`, whose own `buildNodePackageTexts` builds
 *     the same two files.
 *
 * Identity rules are shared with the Go host (example/internal/video/app):
 *   - sourceHash = sha256(canonicalJSON(definitionRef+kind+inputs+context))
 *   - styleHash  = sha256(canonicalJSON(styleProfile)) with Go's zero-value
 *     field shape (missing fields hash like the Go struct's zero values)
 *   - variantHash = sha256(sourceHash + styleHash + canonicalJSON(viewport)
 *     + decimal fps + consumerProfile)
 * where canonicalJSON is the Node canonical rules (`stableStringify`: sorted
 * keys, ECMAScript number formatting) — the same rule the Go side implements
 * in CanonicalBundleJSON. The literals in tests/component-source.test.ts are
 * pinned by BOTH implementations on one fixed vector.
 */
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

import {
  createNodeCompiler,
  createDefaultShapeRegistry,
  stableStringify,
} from 'semantic-node-compiler';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
  type NodeDefinition,
} from 'semantic-node-compiler/algorithms';
import type { AssetProvider } from 'semantic-node-compiler/spi';
import { composeNodePacks } from 'node-pack-sdk';
import { explainerPack } from 'explainer-pack';
import { createResvgMeasurementProvider } from 'measurement-resvg';
import { createLocalFileAssets } from 'assets-local-svg';
import { freezeScene } from 'free-scene';

import { buildNodePackage } from './node-package.js';

/** The fixed NodePackage v9 host profile (Go: videoapp.NodeConsumerProfileV9). */
export const NODE_CONSUMER_PROFILE = 'reference-svg-v9@1';
/** The go-ir snapshot consumer profile (Go: videoapp.GoIRConsumerProfile). */
export const GO_IR_CONSUMER_PROFILE = 'go-ir@1';

/** Host capability non-goals: required by an artifact ⇒ explicit refusal. */
const HOST_UNSUPPORTED_CAPABILITIES: readonly string[] = [
  'video-frame-sampling',
  'video-playback',
];

/** Stable error surface; `code` mirrors the Go adapter's failure classes. */
export class ComponentSourceError extends Error {
  override readonly name = 'ComponentSourceError';
  readonly code: string;
  /** Extra machine-readable payload (capability names, freeze error codes). */
  readonly detail: Record<string, unknown>;

  constructor(code: string, message: string, detail: Record<string, unknown> = {}) {
    super(`${code}: ${message}`);
    this.code = code;
    this.detail = detail;
  }
}

// ---------------------------------------------------------------------------
// Source document
// ---------------------------------------------------------------------------

const KINDS: readonly string[] = ['native', 'node', 'free-scene'];

export interface ComponentSourceDocument {
  workspaceId: string;
  definitionRef: string;
  kind: 'native' | 'node' | 'free-scene';
  inputs: Record<string, unknown>;
  context: {
    algorithmSetVersion: string;
    seed: number;
    assets: Record<string, unknown>;
    measurements: Record<string, unknown>;
  };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function invalid(reason: string): ComponentSourceError {
  return new ComponentSourceError('SOURCE_INVALID', reason);
}

/**
 * Validates the ComponentSource document exactly as the Go host stores it.
 * Fail closed: any shape deviation is a structured error, never a guess.
 */
export function validateComponentSource(raw: unknown): ComponentSourceDocument {
  if (!isRecord(raw)) throw invalid('the source document must be a JSON object');
  const { workspaceId, definitionRef, kind, inputs, context } = raw;
  if (typeof workspaceId !== 'string' || workspaceId.length === 0) {
    throw invalid('workspaceId is required');
  }
  if (typeof definitionRef !== 'string' || definitionRef.length === 0) {
    throw invalid('definitionRef is required');
  }
  if (typeof kind !== 'string' || !KINDS.includes(kind)) {
    throw invalid(`unknown kind ${JSON.stringify(kind)} (want native|node|free-scene)`);
  }
  if (!isRecord(inputs)) throw invalid('inputs must be a JSON object');
  if (!isRecord(context)) throw invalid('context must be a JSON object');
  const { algorithmSetVersion, seed, assets, measurements } = context;
  if (typeof algorithmSetVersion !== 'string' || algorithmSetVersion.length === 0) {
    throw invalid('context.algorithmSetVersion is required');
  }
  if (typeof seed !== 'number' || !Number.isFinite(seed)) {
    throw invalid('context.seed must be a finite number');
  }
  if (assets !== undefined && !isRecord(assets)) throw invalid('context.assets must be a JSON object');
  if (measurements !== undefined && !isRecord(measurements)) {
    throw invalid('context.measurements must be a JSON object');
  }
  return {
    workspaceId,
    definitionRef,
    kind: kind as ComponentSourceDocument['kind'],
    inputs,
    context: {
      algorithmSetVersion,
      seed,
      assets: assets ?? {},
      measurements: measurements ?? {},
    },
  };
}

/**
 * sourceHash = sha256(canonicalJSON(definitionRef+kind+inputs+context)).
 * Mirrors videoapp.ComputeSourceHash byte for byte (same payload shape, same
 * canonical rules); the pinned literals in component-source.test.ts prove it.
 */
export function computeSourceHash(source: ComponentSourceDocument): string {
  const payload = {
    definitionRef: source.definitionRef,
    kind: source.kind,
    inputs: source.inputs,
    context: {
      algorithmSetVersion: source.context.algorithmSetVersion,
      seed: source.context.seed,
      assets: source.context.assets,
      measurements: source.context.measurements,
    },
  };
  return sha256Text(stableStringify(payload));
}

function sha256Text(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

// ---------------------------------------------------------------------------
// Style profile
// ---------------------------------------------------------------------------

export interface StyleProfileShape {
  name: string;
  version: string;
  node: { name: string; version: string };
  visual: {
    background: string; text: string; accent: string;
    muted: string; surface: string; stroke: string;
  };
  typography: { family: string; weight: string; scale: number; lineHeight: number };
  layout: {
    safeMargin: number; gap: number; blockHeight: number;
    small: number; medium: number; large: number;
  };
  motion: {
    mood: string; enter: string; exit: string; easing: string;
    durationFrames: number;
    tempo?: { id: string; startFrame: number; bpm: number; beatsPerBar: number; phaseFrame: number };
  };
}

function stringToken(value: unknown, path: string): string {
  if (typeof value !== 'string') {
    throw new ComponentSourceError('STYLE_INVALID', `${path} must be a string`);
  }
  return value;
}

function numberToken(value: unknown, path: string): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    // Non-finite token values are unhashable: the Go side returns the empty
    // string sentinel and ComputeVariantHash refuses the style (fail closed).
    throw new ComponentSourceError(
      'STYLE_UNHASHABLE',
      `${path} must be a finite number (non-finite style tokens cannot take part in a variant identity)`,
    );
  }
  return value;
}

/**
 * Normalizes a raw style document into EXACTLY the Go StyleProfile JSON shape
 * (style_profile.go field tags): every field present with Go zero values when
 * absent, `tempo` only when given — so the canonical hash of a partial
 * document equals the hash of the Go struct it would unmarshal into.
 */
export function normalizeStyleProfile(raw: unknown): StyleProfileShape {
  if (!isRecord(raw)) {
    throw new ComponentSourceError('STYLE_INVALID', 'the style document must be a JSON object');
  }
  const node = isRecord(raw.node) ? raw.node : {};
  const visual = isRecord(raw.visual) ? raw.visual : {};
  const typography = isRecord(raw.typography) ? raw.typography : {};
  const layout = isRecord(raw.layout) ? raw.layout : {};
  const motion = isRecord(raw.motion) ? raw.motion : {};
  const shape: StyleProfileShape = {
    name: stringToken(raw.name ?? '', '$.name'),
    version: stringToken(raw.version ?? '', '$.version'),
    node: {
      name: stringToken(node.name ?? '', '$.node.name'),
      version: stringToken(node.version ?? '', '$.node.version'),
    },
    visual: {
      background: stringToken(visual.background ?? '', '$.visual.background'),
      text: stringToken(visual.text ?? '', '$.visual.text'),
      accent: stringToken(visual.accent ?? '', '$.visual.accent'),
      muted: stringToken(visual.muted ?? '', '$.visual.muted'),
      surface: stringToken(visual.surface ?? '', '$.visual.surface'),
      stroke: stringToken(visual.stroke ?? '', '$.visual.stroke'),
    },
    typography: {
      family: stringToken(typography.family ?? '', '$.typography.family'),
      weight: stringToken(typography.weight ?? '', '$.typography.weight'),
      scale: numberToken(typography.scale ?? 0, '$.typography.scale'),
      lineHeight: numberToken(typography.lineHeight ?? 0, '$.typography.lineHeight'),
    },
    layout: {
      safeMargin: numberToken(layout.safeMargin ?? 0, '$.layout.safeMargin'),
      gap: numberToken(layout.gap ?? 0, '$.layout.gap'),
      blockHeight: numberToken(layout.blockHeight ?? 0, '$.layout.blockHeight'),
      small: numberToken(layout.small ?? 0, '$.layout.small'),
      medium: numberToken(layout.medium ?? 0, '$.layout.medium'),
      large: numberToken(layout.large ?? 0, '$.layout.large'),
    },
    motion: {
      mood: stringToken(motion.mood ?? '', '$.motion.mood'),
      enter: stringToken(motion.enter ?? '', '$.motion.enter'),
      exit: stringToken(motion.exit ?? '', '$.motion.exit'),
      easing: stringToken(motion.easing ?? '', '$.motion.easing'),
      durationFrames: numberToken(motion.durationFrames ?? 0, '$.motion.durationFrames'),
    },
  };
  if (isRecord(motion.tempo)) {
    const tempo = motion.tempo;
    shape.motion.tempo = {
      id: stringToken(tempo.id ?? '', '$.motion.tempo.id'),
      startFrame: numberToken(tempo.startFrame ?? 0, '$.motion.tempo.startFrame'),
      bpm: numberToken(tempo.bpm ?? 0, '$.motion.tempo.bpm'),
      beatsPerBar: numberToken(tempo.beatsPerBar ?? 0, '$.motion.tempo.beatsPerBar'),
      phaseFrame: numberToken(tempo.phaseFrame ?? 0, '$.motion.tempo.phaseFrame'),
    };
  }
  return shape;
}

/** sha256(canonicalJSON(styleProfile)) — mirrors videoapp.StyleProfile.Hash. */
export function styleProfileHash(style: StyleProfileShape): string {
  return sha256Text(stableStringify(style));
}

// ---------------------------------------------------------------------------
// Variant identity
// ---------------------------------------------------------------------------

/**
 * variantHash = sha256(sourceHash + styleHash + canonicalJSON(viewport) +
 * decimal(fps) + consumerProfile) — the Go formula's literal concatenation
 * (videoapp.ComputeVariantHash, fixed order; viewport contributes its
 * canonical JSON with SORTED keys, so {"height":H,"width":W}).
 */
export function computeVariantHash(input: {
  sourceHash: string;
  styleHash: string;
  viewport: { width: number; height: number };
  fps: number;
  consumerProfile: string;
}): string {
  const { sourceHash, styleHash, viewport, fps, consumerProfile } = input;
  if (!/^[0-9a-f]{64}$/u.test(sourceHash)) {
    throw new ComponentSourceError('SOURCE_INVALID', 'variant hash needs a computed 64-hex sourceHash');
  }
  if (!/^[0-9a-f]{64}$/u.test(styleHash)) {
    throw new ComponentSourceError('STYLE_UNHASHABLE', 'variant hash needs a computed 64-hex styleHash');
  }
  if (!Number.isFinite(viewport.width) || !Number.isFinite(viewport.height) || viewport.width <= 0 || viewport.height <= 0) {
    throw new ComponentSourceError('SOURCE_INVALID', 'viewport must be positive and finite');
  }
  if (!Number.isInteger(fps) || fps <= 0) {
    throw new ComponentSourceError('SOURCE_INVALID', 'fps must be a positive integer');
  }
  const viewportCanonical = stableStringify({ height: viewport.height, width: viewport.width });
  return sha256Text(`${sourceHash}${styleHash}${viewportCanonical}${fps}${consumerProfile}`);
}

// ---------------------------------------------------------------------------
// Compilation
// ---------------------------------------------------------------------------

export interface CompiledComponent {
  sourceHash: string;
  styleHash: string;
  variantHash: string;
  artifactKind: 'node-bundle';
  consumerProfile: typeof NODE_CONSUMER_PROFILE;
  workspaceId: string;
  manifest: ReturnType<typeof buildNodePackage>['manifest'];
  manifestText: string;
  bundleText: string;
  assetsText: string;
  review: ComponentReview;
  reviewText: string;
  bundleHash: string;
  bundleBytesSha256: string;
  events: Record<string, { start: number; end: number }>;
  degraded: string[];
}

export interface ComponentReview {
  reviewVersion: '1';
  status: 'ok' | 'rejected';
  artifactKind: 'node-bundle';
  consumerProfile: string;
  sourceHash: string;
  variantHash: string;
  styleHash: string;
  definitionRef: string;
  nodeId: string;
  viewport: { width: number; height: number };
  fps: number;
  frameCount?: number | undefined;
  bundleHash?: string | undefined;
  bundleBytesSha256?: string | undefined;
  manifestKey?: string | undefined;
  bundleKey?: string | undefined;
  events?: Record<string, { start: number; end: number }> | undefined;
  degraded: string[];
  background?: string | undefined;
  reasons?: Array<Record<string, unknown>> | undefined;
}

export interface CompileComponentOptions {
  /**
   * Directory of materialized workspace assets; a receipt file
   * `assets.json` (asset id → local file name) written by the Go adapter
   * maps ids to files. Omit for sources without assets.
   */
  assetDir?: string;
  /** Who paints the page background (see NodeBackground). Default transparent. */
  background?: 'page' | 'transparent';
  /**
   * TEST-ONLY seam: replaces the local-file asset provider (mirrors
   * capx.SetLauncherForTest). The CLI never sets it; tests use it to reach
   * host shapes the local provider physically cannot produce (a video asset
   * with media metadata — assets-local-svg accepts SVG/PNG/JPEG/WebP only),
   * which is how the capability pre-check gets a real artifact to refuse.
   */
  providers?: { assets?: AssetProvider };
}

const REF_PATTERN = /^(?<name>.+)@(?<version>.+)$/u;

/**
 * Compiles one component source × style × viewport × fps into an immutable
 * node-bundle variant. Throws ComponentSourceError with stable codes:
 *
 *   LANE_UNSUPPORTED        kind=native (go-ir lowering lands with Task 10)
 *   DEFINITION_NOT_REGISTERED
 *   CAPABILITY_UNSUPPORTED  artifact requires video-frame-sampling/playback
 *   COMPILE_FAILED          the compiler rejected the intent
 *   FREE_SCENE_REJECTED     the sanitizer/freeze pipeline refused the SVG
 */
export async function compileComponent(
  rawSource: unknown,
  rawStyle: unknown,
  viewport: { width: number; height: number },
  fps: number,
  options: CompileComponentOptions = {},
): Promise<CompiledComponent> {
  const source = validateComponentSource(rawSource);
  const style = normalizeStyleProfile(rawStyle);
  const styleHash = styleProfileHash(style);
  const sourceHash = computeSourceHash(source);
  const variantHash = computeVariantHash({
    sourceHash,
    styleHash,
    viewport,
    fps,
    consumerProfile: NODE_CONSUMER_PROFILE,
  });

  if (source.kind === 'native') {
    // The go-ir lane does NOT run the Node CLI at all: native templates lower
    // to a canonical IR snapshot inside the Go host. That lowering ships with
    // the SceneSpec task (plan Task 10); until then the lane refuses
    // structurally instead of pretending.
    throw new ComponentSourceError(
      'LANE_UNSUPPORTED',
      'native components compile to go-ir snapshots in the Go host; SceneSpec lowering lands with remediation Task 10',
    );
  }

  if (source.kind === 'free-scene') {
    return await compileFreeScene({ source, style, styleHash, sourceHash, variantHash, viewport, fps });
  }
  return await compileNodeDefinition({ source, style, styleHash, sourceHash, variantHash, viewport, fps, options });
}

interface CompileContext {
  source: ComponentSourceDocument;
  style: StyleProfileShape;
  styleHash: string;
  sourceHash: string;
  variantHash: string;
  viewport: { width: number; height: number };
  fps: number;
}

function reviewBase(ctx: {
  sourceHash: string;
  styleHash: string;
  variantHash: string;
  source: ComponentSourceDocument;
  viewport: { width: number; height: number };
  fps: number;
}): ComponentReview {
  return {
    reviewVersion: '1',
    status: 'ok',
    artifactKind: 'node-bundle',
    consumerProfile: NODE_CONSUMER_PROFILE,
    sourceHash: ctx.sourceHash,
    variantHash: ctx.variantHash,
    styleHash: ctx.styleHash,
    definitionRef: ctx.source.definitionRef,
    nodeId: '',
    viewport: { width: ctx.viewport.width, height: ctx.viewport.height },
    fps: ctx.fps,
    degraded: [],
  };
}

/** Refuses artifacts that need the host's declared non-goal capabilities. */
function precheckCapabilities(required: readonly string[], nodeId: string): void {
  const unsupported = required.filter((name) => HOST_UNSUPPORTED_CAPABILITIES.includes(name));
  if (unsupported.length > 0) {
    throw new ComponentSourceError(
      'CAPABILITY_UNSUPPORTED',
      `compiled artifact for ${nodeId} requires capabilities this host does not implement: ${unsupported.join(', ')}`,
      { capabilities: unsupported },
    );
  }
}

function assetProviderFor(options: CompileComponentOptions) {
  const files: Record<string, string> = {};
  if (options.assetDir !== undefined) {
    const receiptPath = join(resolve(options.assetDir), 'assets.json');
    let receipt: Record<string, string>;
    try {
      receipt = JSON.parse(readFileSync(receiptPath, 'utf8')) as Record<string, string>;
    } catch {
      receipt = {}; // no receipt = an empty asset dir; a source that names an
      // asset anyway fails compilation with ASSET_UNAVAILABLE (fail closed).
    }
    for (const [assetId, fileName] of Object.entries(receipt)) {
      files[assetId] = join(resolve(options.assetDir), fileName);
    }
  }
  return createLocalFileAssets({ files }).provider;
}

async function compileNodeDefinition(
  ctx: CompileContext & { options: CompileComponentOptions },
): Promise<CompiledComponent> {
  const { source, sourceHash } = ctx;

  const match = REF_PATTERN.exec(source.definitionRef);
  const definitionName = match?.groups?.name;
  const definitionVersion = match?.groups?.version;
  if (definitionName === undefined || definitionVersion === undefined || definitionName.length === 0 || definitionVersion.length === 0) {
    throw new ComponentSourceError(
      'DEFINITION_NOT_REGISTERED',
      `definitionRef ${JSON.stringify(source.definitionRef)} is not name@version`,
    );
  }

  // Pack SDK assembly: baseline registries + the explainer pack (the only
  // pack whose definitions this workspace compiles). Registration order is
  // explicit; nothing is sealed until createNodeCompiler snapshots the world.
  const definitions = createDefaultDefinitionRegistry();
  try {
    composeNodePacks([explainerPack], {
      algorithms: createDefaultAlgorithmRegistrySet(),
      definitions,
      shapes: createDefaultShapeRegistry(),
      baseAlgorithmSetVersion: source.context.algorithmSetVersion,
      algorithmSetVersion: source.context.algorithmSetVersion,
    });
  } catch (error) {
    const code = (error as { code?: string }).code;
    if (code === 'PACK_BASE_SET_NOT_FOUND') {
      throw new ComponentSourceError(
        'ALGORITHM_SET_UNKNOWN',
        `context.algorithmSetVersion ${JSON.stringify(source.context.algorithmSetVersion)} is not defined by this compiler installation`,
      );
    }
    throw new ComponentSourceError(
      'COMPILE_FAILED',
      `pack assembly failed: ${error instanceof Error ? error.message : String(error)}`,
    );
  }

  let definition: NodeDefinition;
  try {
    definition = definitions.get(definitionName);
  } catch {
    throw new ComponentSourceError(
      'DEFINITION_NOT_REGISTERED',
      `definition ${JSON.stringify(source.definitionRef)} is not registered (searched the baseline + explainer pack)`,
    );
  }
  if (definition.version !== definitionVersion) {
    throw new ComponentSourceError(
      'DEFINITION_NOT_REGISTERED',
      `definition ${definitionName} is registered at version ${definition.version}, not ${definitionVersion}`,
    );
  }

  const compiler = createNodeCompiler({
    services: {
      assets: ctx.options.providers?.assets ?? assetProviderFor(ctx.options),
      measurements: createResvgMeasurementProvider(),
      definitions,
    },
  });

  // The source is DATA: only its inputs cross into the intent, and the
  // registered definition's template does all the work.
  const nodeId = `${definitionName}-${sourceHash.slice(0, 8)}`;
  const result = await compiler.compile({
    specVersion: '5',
    nodeId,
    definition: definitionName,
    inputs: source.inputs,
  }, {
    viewport: { width: ctx.viewport.width, height: ctx.viewport.height },
    frameRate: { numerator: ctx.fps, denominator: 1 },
    styleRef: { name: ctx.style.node.name, version: ctx.style.node.version },
    algorithmSetVersion: source.context.algorithmSetVersion,
    seed: source.context.seed,
    // The profile's `typography.scale` is the host's type scale: the compiler
    // multiplies every text role by it before measuring. The token is part of
    // the profile hash, so a rescale is a new variant, never a re-fit. Absent
    // (0) keeps the context — and every artifact compiled without one — as is.
    ...(ctx.style.typography.scale > 0 ? { typeScale: ctx.style.typography.scale } : {}),
  });
  if (!result.ok) {
    throw new ComponentSourceError(
      'COMPILE_FAILED',
      `compiler rejected the intent: ${result.errors.map((item) => `${item.code} (${item.path})`).join(', ')}`,
      { errors: result.errors.map((item) => ({ code: item.code, path: item.path, message: item.message })) },
    );
  }

  const bundle = { artifact: result.artifact, children: result.children };
  precheckCapabilities(bundle.artifact.requirements, nodeId);

  const pkg = buildNodePackage({
    bundle,
    workspace: source.workspaceId,
    ...(ctx.options.background !== undefined ? { background: ctx.options.background } : {}),
    // The Definition's beat-locked declaration travels on the artifact: the
    // host enforces segment identity only for artifacts that declare it.
    beatLocked: definition.beatLocked === true,
  });
  const assetsText = `${JSON.stringify({
    assets: pkg.manifest.assets,
    fontFamilies: pkg.manifest.fontFamilies,
  }, null, 2)}\n`;
  const review: ComponentReview = {
    ...reviewBase(ctx),
    nodeId: pkg.manifest.nodeId,
    frameCount: pkg.manifest.frameCount,
    bundleHash: pkg.bundleHash,
    bundleBytesSha256: pkg.bundleBytesSha256,
    manifestKey: pkg.manifest.manifestKey,
    bundleKey: pkg.manifest.bundleKey,
    events: pkg.manifest.events,
    background: pkg.manifest.background,
  };
  return {
    sourceHash: ctx.sourceHash,
    styleHash: ctx.styleHash,
    variantHash: ctx.variantHash,
    artifactKind: 'node-bundle',
    consumerProfile: NODE_CONSUMER_PROFILE,
    workspaceId: source.workspaceId,
    manifest: pkg.manifest,
    manifestText: pkg.manifestText,
    bundleText: pkg.bundleText,
    assetsText,
    review,
    reviewText: `${JSON.stringify(review, null, 2)}\n`,
    bundleHash: pkg.bundleHash,
    bundleBytesSha256: pkg.bundleBytesSha256,
    events: pkg.manifest.events,
    degraded: [],
  };
}

async function compileFreeScene(ctx: CompileContext): Promise<CompiledComponent> {
  const { source } = ctx;
  const inputs = source.inputs;
  const svg = inputs.svg;
  const name = inputs.name;
  if (typeof svg !== 'string' || svg.trim().length === 0) {
    throw new ComponentSourceError('SOURCE_INVALID', 'free-scene inputs.svg must be a non-empty SVG document');
  }
  if (typeof name !== 'string' || name.length === 0) {
    throw new ComponentSourceError('SOURCE_INVALID', 'free-scene inputs.name is required');
  }
  const frozen = await freezeScene({
    svg,
    name,
    viewport: { width: ctx.viewport.width, height: ctx.viewport.height },
    frameRate: { numerator: ctx.fps, denominator: 1 },
    ...(typeof inputs.frameCount === 'number' ? { frameCount: inputs.frameCount } : {}),
    ...(typeof inputs.motion === 'string' ? { motion: inputs.motion as 'none' } : {}),
    ...(isRecord(inputs.beat) ? { beat: inputs.beat as { bpm: number } } : {}),
    workspace: source.workspaceId,
  });
  if (!frozen.ok) {
    throw new ComponentSourceError(
      'FREE_SCENE_REJECTED',
      `free-scene pipeline refused the scene: ${frozen.errors.map((item) => `${item.code} (${item.path ?? 'svg'})`).join(', ')}`,
      { errors: frozen.errors },
    );
  }
  const pkg = frozen.scene.package;
  const manifest = pkg.manifest as CompiledComponent['manifest'];
  precheckCapabilities((manifest.requirements as readonly string[]) ?? [], manifest.nodeId as string);
  const assetsText = `${JSON.stringify({
    assets: manifest.assets,
    fontFamilies: manifest.fontFamilies,
  }, null, 2)}\n`;
  const degraded = frozen.warnings.map((warning) => warning.code);
  const review: ComponentReview = {
    ...reviewBase(ctx),
    nodeId: String(manifest.nodeId),
    frameCount: Number(manifest.frameCount),
    bundleHash: pkg.bundleHash,
    bundleBytesSha256: pkg.bundleBytesSha256,
    manifestKey: String(manifest.manifestKey),
    bundleKey: String(manifest.bundleKey),
    events: (manifest.events ?? {}) as Record<string, { start: number; end: number }>,
    background: manifest.background as string | undefined,
  };
  return {
    sourceHash: ctx.sourceHash,
    styleHash: ctx.styleHash,
    variantHash: ctx.variantHash,
    artifactKind: 'node-bundle',
    consumerProfile: NODE_CONSUMER_PROFILE,
    workspaceId: source.workspaceId,
    manifest,
    manifestText: pkg.manifestText,
    bundleText: pkg.bundleText,
    assetsText,
    review,
    reviewText: `${JSON.stringify(review, null, 2)}\n`,
    bundleHash: pkg.bundleHash,
    bundleBytesSha256: pkg.bundleBytesSha256,
    events: (manifest.events ?? {}) as Record<string, { start: number; end: number }>,
    degraded,
  };
}
