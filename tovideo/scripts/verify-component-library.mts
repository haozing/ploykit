/**
 * Component library acceptance matrix (delivery audit 2026-12-04 P1-11;
 * reworked after delivery audit 2026-12-05 R-09).
 *
 *   npx tsx scripts/verify-component-library.mts [--only <ref-substring>]...
 *        [--concurrency <n>] [--chrome <path>] [--approve-scope <ref>]...
 *        [--skip-golden] [--strict]
 *
 * What this verifier proves, and what it refuses to claim:
 *
 *   1. every source compiles AS-IS through the REAL lane of its kind:
 *      - node / free-scene: compileComponent (the TS compiler) for every
 *        declared example x viewport x style;
 *      - native: the Go host itself — each cell runs the production
 *        pipeline (ComponentService.CreateVariant → template.Apply →
 *        artifact verification → GoReviewer evidence) through
 *        example/cmd/app/nativematrix, a JSON-lines
 *        worker. Native entries used to get a contract check and a
 *        pseudo-variant "(go-lane) status=pass" with no compile and no
 *        pixels; they are a real matrix now.
 *   2. a GOLDEN FAILURE IS A VARIANT FAILURE. The record status is the
 *        compile AND the golden; "compiled but rendered nothing" is red.
 *   3. every variant leaves an EVIDENCE SET, not one frame: the mid
 *        keyframe, three key frames and a five-frame motion strip (a single
 *        frame cannot tell a static card from a broken animation). The
 *        pixels stay local under reports/component-library/ (gitignored);
 *        the sha256 of every image is persisted in the tracked artifact
 *        JSON, so a visual verdict is bound to exact pixels and a stale
 *        verdict is detected, never inherited.
 *   4. machine pixel checks that CAN fail: a blank keyframe fails the
 *        variant (every lane, measured in THIS script by a full-pixel scan
 *        — a sampled grid called the "stage" backdrop blank because its
 *        only element is a 16px line); whether anything moves is recorded;
 *        a native cell whose Go-side automated review failed is red too.
 *   5. visual acceptance is honest: component-library/visual-verdicts.json
 *        records human/agent conclusions bound to evidence sha256s. An
 *        entry is "reviewed-pass" only when a verdict exists AND every
 *        current evidence hash matches it; otherwise it is unreviewed or
 *        stale. The machine pass rate is never reported as visual
 *        acceptance; --strict fails the run while any entry is not
 *        reviewed-pass.
 *   6. scope is explicit: the plan baseline is 20 components; entries beyond
 *      it (chart@1) are scope extensions that need an APPROVAL to stop being
 *      flagged. An approval is durable in the manifest
 *      (`scope.approvedExtensions`, with date and basis) or run-scoped
 *      (--approve-scope); --strict fails while an extension is unapproved.
 *   7. reports: component-library/final-e2e-report.json (matrix + visual
 *        column) and final-performance-report.json (frames/sec, peak
 *        memory, temp disk, worker warm-up cost).
 *
 * Why a worker pool: text-heavy long-text variants take seconds to tens of
 * seconds of resvg measurement, and one compile can abort the whole process
 * (a resvg panic is not a catchable error). Workers are PERSISTENT processes
 * serving many jobs over a stdin/stdout JSON-lines protocol — a per-job
 * spawn would pay the several-second font-scan warm-up on every variant.
 * Variant identity is content-derived (sourceHash/styleHash/variantHash), so
 * concurrency cannot change a hash.
 *
 * Source resolution per matrix cell:
 *   - node entries: one source per EXAMPLE ("default" is the declared source,
 *     "long-text" is the sibling `<stem>.long.json` stress document); the
 *     registered definition re-lays-out per viewport, so one source serves
 *     both aspects;
 *   - free-scene entries: one source per ASPECT — the freeze lane refuses an
 *     SVG whose viewBox aspect diverges from the viewport (fail-closed
 *     letterbox guard, FREE_SCENE_ASPECT_MISMATCH), so the declared source
 *     covers portrait and `<stem>.<viewportRef>.json` covers landscape;
 *   - native entries: the native source file IS the inputs document; the
 *     matrix compiles it at every declared viewport (the manifest declares
 *     portrait AND landscape — the template layer reflows on the swapped
 *     canvas, delivery audit r3 T3-06) under every declared style's theme key.
 */
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { createInterface } from 'node:readline';

import { PNG } from 'pngjs';

import { buildStrips } from './component-library-review-aids.mjs';
import { nodeInputSchemaToJSONSchema } from './lib/input-schema.mjs';

import {
  createDefaultShapeRegistry,
} from 'semantic-node-compiler';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
} from 'semantic-node-compiler/algorithms';
import { composeNodePacks } from 'node-pack-sdk';
import { explainerPack } from 'explainer-pack';

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..'); // tovideo/
const REPO = join(ROOT, '..');
const LIB = join(ROOT, 'component-library');
const ARTIFACTS = join(LIB, 'artifacts');
const REVIEWS = join(LIB, 'reviews');
const REPORTS = join(ROOT, 'reports', 'component-library');
const VISUAL_VERDICTS = join(LIB, 'visual-verdicts.json');
const GO_TEMPLATE_DIR = join(REPO, 'example', 'internal', 'video', 'app', 'template');
const EXAMPLE_DIR = join(REPO, 'example');
/** The Go native-lane worker (run once, kept alive for every native cell). */
const NATIVE_HELPER = './cmd/app/nativematrix';
const NON_GOALS = new Set(['video-frame-sampling', 'video-playback']);
const FPS = 30;
const REF_PATTERN = /^([^@]+)@(.+)$/u;
/** A single variant compile may not hold a worker longer than this. */
const JOB_WATCHDOG_MS = 420_000;
/** The native worker's first job also pays `go run`'s compile. */
const NATIVE_FIRST_JOB_WATCHDOG_MS = 600_000;
/** The remediation plan's component count; the manifest may exceed it only as an approved scope extension. */
const PLAN_BASELINE_COMPONENTS = 20;
/**
 * Scope extensions beyond the plan baseline (component-library/README.md:
 * "21 entries = 20 visual components + chart@1, the native chart card's own
 * entry"): flagged until approved. Adding a component is a scope decision,
 * never a silent completion of the original list.
 */
const KNOWN_SCOPE_EXTENSIONS = ['chart@1'];
/**
 * One approval record in the manifest's `scope.approvedExtensions`: a bare ref
 * or a ref with an explicit `decision` (only `approved` counts), normally with
 * `decidedAt` / `decidedBy` / `basis` beside it.
 */
type ScopeApproval = string | { ref: string; decision: string };
/** Motion-strip geometry: five frames at this tile width. */
const STRIP_TILE_WIDTH = 480;
/** Entry montage (review aid): mid keyframes of every variant, this many per row. */
const MONTAGE_TILE_WIDTH = 480;
const MONTAGE_PER_ROW = 4;
const STRIP_GAP = 4;

// ---------------------------------------------------------------------------
// child lanes (this file re-invoked with --worker / --compile-one)
// ---------------------------------------------------------------------------

interface CompileJob {
  sourceFile: string;
  styleFile: string;
  viewport: { width: number; height: number };
  fps: number;
  golden: boolean;
  workerId: number;
}

interface EvidenceImage {
  name: string;
  pngBase64: string;
  pngBytes: number;
  width: number;
  height: number;
}

interface PixelChecks {
  /**
   * fail only when EVERY pixel of the mid keyframe equals its background
   * (a blank render). Measured by a full-pixel scan, not a sampled grid:
   * a sampled variance flagged a legit backdrop ("stage": one 16px line on
   * a full-frame rect) as blank.
   */
  blankKeyframe: 'pass' | 'fail' | 'skipped';
  /** Share of pixels that differ from the top-left background (0..1). */
  inkCoverage?: number;
  /** true when the keyframe carries less than 0.1% non-background pixels — worth a look, not a failure. */
  nearBlank?: boolean;
  /** Whether the sampled key frames differ at all. */
  motionObserved?: 'static' | 'animated';
  meanFrameDelta?: number;
}

interface GoldenResult {
  status: 'rendered' | 'failed' | 'skipped';
  frame?: number | null;
  renderMs: number;
  framesRendered: number;
  evidence: EvidenceImage[];
  pixelChecks: PixelChecks;
  message?: string;
}

interface CompileResult {
  ok: boolean;
  crashed?: boolean;
  code?: string;
  message?: string;
  sourceHash?: string;
  styleHash?: string;
  variantHash?: string;
  bundleHash?: string;
  bundleBytesSha256?: string;
  manifest?: unknown;
  bundle?: unknown;
  assets?: unknown;
  review?: unknown;
  events?: Record<string, { start: number; end: number }>;
  compileMs?: number;
  golden?: GoldenResult;
  workerId?: number;
  /** The worker's resident set after this job (bytes). */
  rssBytes?: number;
}

/** Compiles one source AS-IS and renders its evidence set. */
async function handleJob(job: CompileJob): Promise<CompileResult> {
  try {
    const { compileComponent } = await import('../node-compiler/scripts/lib/component-source.js');
    const sourceRaw = JSON.parse(await readFile(job.sourceFile, 'utf8')) as {
      kind: string;
      inputs: Record<string, unknown>;
      workspaceId: string;
    };
    const styleRaw = JSON.parse(await readFile(job.styleFile, 'utf8'));
    const t0 = Date.now();
    const compiled = await compileComponent(sourceRaw, styleRaw, job.viewport, job.fps);
    const compileMs = Date.now() - t0;
    const bundle = JSON.parse(compiled.bundleText) as { artifact: { temporal: { frameCount: number } } };
    const result: CompileResult = {
      ok: true,
      sourceHash: compiled.sourceHash,
      styleHash: compiled.styleHash,
      variantHash: compiled.variantHash,
      bundleHash: compiled.bundleHash,
      bundleBytesSha256: compiled.bundleBytesSha256,
      manifest: JSON.parse(compiled.manifestText),
      bundle,
      assets: JSON.parse(compiled.assetsText),
      review: compiled.review,
      events: compiled.events,
      compileMs,
      workerId: job.workerId,
    };
    if (job.golden) {
      try {
        result.golden = await renderEvidence(compiled, sourceRaw, job);
      } catch (error) {
        result.golden = {
          status: 'failed',
          renderMs: 0,
          framesRendered: 0,
          evidence: [],
          pixelChecks: { blankKeyframe: 'skipped' },
          message: String((error as Error).message).slice(0, 300),
        };
      }
    }
    result.rssBytes = process.memoryUsage().rss;
    return result;
  } catch (error) {
    const code = (error as { code?: string }).code ?? 'COMPILE_FAILED';
    return { ok: false, code, message: String((error as Error).message).slice(0, 400) };
  }
}

type Compiled = { bundleHash: string; bundleText: string };

/**
 * The SVG of one frame. Node bundles go through the reference renderer (the
 * module render.ts itself uses). Free-scene bundles ARE a frozen SVG: the
 * freeze lane is re-run deterministically for the pixels and its bundleHash
 * is asserted equal to the compiled artifact's, so the golden cannot drift
 * from the persisted machine product. Returns null for a free-scene frame
 * other than the single frozen document.
 */
async function frameSvg(
  compiled: Compiled,
  sourceRaw: { kind: string; inputs: Record<string, unknown>; workspaceId: string },
  job: CompileJob,
  frame: number,
): Promise<{ svg: string; frame: number | null } | null> {
  if (sourceRaw.kind === 'free-scene') {
    if (frame !== 0) return null;
    const { freezeScene } = await import('free-scene');
    const frozen = await freezeScene({
      svg: String(sourceRaw.inputs.svg),
      name: String(sourceRaw.inputs.name),
      viewport: { width: job.viewport.width, height: job.viewport.height },
      frameRate: { numerator: job.fps, denominator: 1 },
      ...(typeof sourceRaw.inputs.frameCount === 'number' ? { frameCount: sourceRaw.inputs.frameCount as number } : {}),
      ...(typeof sourceRaw.inputs.motion === 'string' ? { motion: sourceRaw.inputs.motion as 'none' } : {}),
      ...(typeof sourceRaw.inputs.beat === 'object' && sourceRaw.inputs.beat !== null
        ? { beat: sourceRaw.inputs.beat as { bpm: number } } : {}),
      workspace: sourceRaw.workspaceId,
    });
    if (!frozen.ok) {
      throw new Error(`golden freeze refused the scene: ${frozen.errors.map((e) => e.code).join(', ')}`);
    }
    if (frozen.scene.package.bundleHash !== compiled.bundleHash) {
      throw new Error(`golden freeze hash ${frozen.scene.package.bundleHash} diverges from compiled ${compiled.bundleHash}`);
    }
    return { svg: frozen.scene.svg, frame: null };
  }
  const { renderBundleToSvg } = await import('../node-compiler/renderer/svg.js');
  const bundle = JSON.parse(compiled.bundleText) as Parameters<typeof renderBundleToSvg>[0];
  const lastFrame = Math.max(0, bundle.artifact.temporal.frameCount - 1);
  const clamped = Math.max(0, Math.min(lastFrame, frame));
  return { svg: renderBundleToSvg(bundle, clamped), frame: clamped };
}

/** Distinct probe frames spread over [0, last]: first, three inner, last. */
function probeFrames(frameCount: number): number[] {
  const last = Math.max(0, frameCount - 1);
  const picks = [0, Math.round(last / 4), Math.round(last / 2), Math.round((3 * last) / 4), last];
  return [...new Set(picks)];
}

/** Nests one frame document as a tile of a wider SVG (the strip canvas). */
function nestFrame(svg: string, x: number, tileW: number, tileH: number, viewport: { width: number; height: number }): string {
  const trimmed = svg.trim();
  const open = trimmed.indexOf('>');
  const rootAttrs = trimmed.slice(0, open);
  const inner = trimmed.slice(open + 1, trimmed.lastIndexOf('</svg>'));
  if (!trimmed.startsWith('<svg') || trimmed.lastIndexOf('</svg>') < 0) {
    throw new Error('frame document is not an <svg> root');
  }
  const viewBox = /viewBox="([^"]+)"/u.exec(rootAttrs)?.[1] ?? `0 0 ${viewport.width} ${viewport.height}`;
  const carried = ['style', 'font-family', 'class']
    .map((attr) => RegExp(`\\s${attr}="([^"]*)"`, 'u').exec(rootAttrs))
    .filter((m): m is RegExpExecArray => m !== null)
    .map((m) => ` ${m[0].trim()}`)
    .join('');
  return `<svg x="${x}" y="0" width="${tileW}" height="${tileH}" viewBox="${viewBox}" preserveAspectRatio="xMidYMid meet"${carried}>${inner}</svg>`;
}

/**
 * Share of pixels that differ from the top-left background by more than a
 * small tolerance — a FULL scan (every pixel), so a thin element on a large
 * backdrop still counts and a truly blank frame is exactly 0.
 */
function inkCoverage(rgba: Buffer, width: number, height: number): number {
  if (width === 0 || height === 0) return 0;
  const br = rgba[0] as number;
  const bg = rgba[1] as number;
  const bb = rgba[2] as number;
  let ink = 0;
  const pixels = width * height;
  for (let i = 0; i < pixels * 4; i += 4) {
    if (Math.abs((rgba[i] as number) - br) > 12
      || Math.abs((rgba[i + 1] as number) - bg) > 12
      || Math.abs((rgba[i + 2] as number) - bb) > 12) {
      ink++;
    }
  }
  return ink / pixels;
}

/** Blank / near-blank classification of the mid keyframe. */
function blankCheck(rgba: Buffer, width: number, height: number): Pick<PixelChecks, 'blankKeyframe' | 'inkCoverage' | 'nearBlank'> {
  const coverage = inkCoverage(rgba, width, height);
  return {
    blankKeyframe: coverage === 0 ? 'fail' : 'pass',
    inkCoverage: Math.round(coverage * 10000) / 10000,
    nearBlank: coverage > 0 && coverage < 0.001,
  };
}

/** Mean absolute per-sample difference between two same-sized RGBA bitmaps. */
function frameDelta(a: Buffer, b: Buffer, width: number, height: number): number {
  const step = Math.max(16, Math.floor(Math.max(width, height) / 64));
  let sum = 0;
  let n = 0;
  for (let y = 0; y < height; y += step) {
    for (let x = 0; x < width; x += step) {
      const i = (y * width + x) * 4;
      sum += Math.abs(a[i] - b[i]) + Math.abs(a[i + 1] - b[i + 1]) + Math.abs(a[i + 2] - b[i + 2]);
      n += 3;
    }
  }
  return n === 0 ? 0 : sum / n;
}

type Raster = { rgba: Buffer; width: number; height: number };

/** Decodes a PNG from disk to RGBA (the native lane's evidence is already pixels). */
function decodePng(file: string): Raster {
  const img = PNG.sync.read(readFileSync(file));
  return { rgba: Buffer.from(img.data.buffer, img.data.byteOffset, img.data.byteLength), width: img.width, height: img.height };
}

/**
 * The pixel checks over the Go host's own evidence set (key-00..02) — the
 * same measures as the node lane, so one artifact field means one thing
 * across lanes: a mid keyframe that is entirely its background fails, and
 * first-vs-last key frames say whether anything moves.
 */
function nativePixelChecks(filePrefix: string, keyNames: string[]): PixelChecks {
  const checks: PixelChecks = { blankKeyframe: 'skipped' };
  const rasters = new Map<string, Raster>();
  const rasterOf = (name: string): Raster => {
    let raster = rasters.get(name);
    if (raster === undefined) {
      raster = decodePng(`${filePrefix}.${name}.png`);
      rasters.set(name, raster);
    }
    return raster;
  };
  const mid = keyNames[Math.floor(keyNames.length / 2)];
  if (mid === undefined) return checks;
  Object.assign(checks, blankCheck(rasterOf(mid)));
  const first = keyNames[0];
  const last = keyNames[keyNames.length - 1];
  if (first !== undefined && last !== undefined) {
    const a = rasterOf(first);
    const b = rasterOf(last);
    if (a.width === b.width && a.height === b.height) {
      const delta = frameDelta(a.rgba, b.rgba, a.width, a.height);
      checks.meanFrameDelta = Math.round(delta * 100) / 100;
      checks.motionObserved = delta > 0.5 ? 'animated' : 'static';
    }
  }
  return checks;
}

/**
 * The evidence set of one variant: key frames (first / mid / last) at full
 * resolution plus a five-frame motion strip, and the pixel checks over them.
 */
async function renderEvidence(
  compiled: Compiled,
  sourceRaw: { kind: string; inputs: Record<string, unknown>; workspaceId: string },
  job: CompileJob,
): Promise<GoldenResult> {
  const t0 = Date.now();
  const { rasterizeSvg } = await import('../node-compiler/renderer/raster.js');
  const evidence: EvidenceImage[] = [];
  const checks: PixelChecks = { blankKeyframe: 'skipped' };

  if (sourceRaw.kind === 'free-scene') {
    // A frozen scene is ONE svg document: there is no timeline to strip.
    const { svg, frame } = (await frameSvg(compiled, sourceRaw, job, 0)) as { svg: string; frame: number | null };
    const png = rasterizeSvg(svg);
    evidence.push({ name: 'key-00', pngBase64: png.png.toString('base64'), pngBytes: png.png.length, width: png.width, height: png.height });
    Object.assign(checks, blankCheck(png.rgba, png.width, png.height));
    checks.motionObserved = 'static';
    return {
      status: 'rendered', frame, renderMs: Date.now() - t0, framesRendered: 1, evidence,
      pixelChecks: checks,
    };
  }

  const bundle = JSON.parse(compiled.bundleText) as { artifact: { temporal: { frameCount: number } } };
  const frames = probeFrames(bundle.artifact.temporal.frameCount);
  const svgs: string[] = [];
  for (const f of frames) {
    svgs.push((await frameSvg(compiled, sourceRaw, job, f))?.svg ?? '');
  }
  const mid = Math.floor(frames.length / 2);

  // Key frames: first, mid, last at full resolution.
  const keyIndices = [...new Set([0, mid, frames.length - 1])];
  const keyRasters: { png: Buffer; rgba: Buffer; width: number; height: number }[] = [];
  for (const [n, idx] of keyIndices.entries()) {
    const png = rasterizeSvg(svgs[idx] as string);
    evidence.push({
      name: `key-${String(n).padStart(2, '0')}`,
      pngBase64: png.png.toString('base64'),
      pngBytes: png.png.length,
      width: png.width,
      height: png.height,
    });
    keyRasters.push(png);
  }
  const midRaster = keyRasters[Math.min(mid, keyRasters.length - 1)] as (typeof keyRasters)[number];
  Object.assign(checks, blankCheck(midRaster.rgba, midRaster.width, midRaster.height));
  if (keyRasters.length >= 2) {
    const first = keyRasters[0] as (typeof keyRasters)[number];
    const last = keyRasters[keyRasters.length - 1] as (typeof keyRasters)[number];
    const delta = frameDelta(first.rgba, last.rgba, first.width, first.height);
    checks.meanFrameDelta = Math.round(delta * 100) / 100;
    checks.motionObserved = delta > 0.5 ? 'animated' : 'static';
  }

  // Motion strip: the five probe frames side by side at tile width.
  const tileW = STRIP_TILE_WIDTH;
  const tileH = Math.round((tileW * job.viewport.height) / job.viewport.width);
  const stripW = tileW * frames.length + STRIP_GAP * (frames.length - 1);
  const tiles = svgs.map((svg, i) => nestFrame(svg, i * (tileW + STRIP_GAP), tileW, tileH, job.viewport)).join('');
  const strip = rasterizeSvg(
    `<svg xmlns="http://www.w3.org/2000/svg" width="${stripW}" height="${tileH}" viewBox="0 0 ${stripW} ${tileH}">`
    + `<rect x="0" y="0" width="${stripW}" height="${tileH}" fill="#202020"/>${tiles}</svg>`,
  );
  evidence.push({ name: 'motion-strip', pngBase64: strip.png.toString('base64'), pngBytes: strip.png.length, width: strip.width, height: strip.height });

  return {
    status: 'rendered',
    frame: frames[mid] ?? null,
    renderMs: Date.now() - t0,
    framesRendered: frames.length,
    evidence,
    pixelChecks: checks,
  };
}

/** Persistent worker: one JSON job per stdin line, one JSON result per stdout line. */
async function runWorker(): Promise<void> {
  const rl = createInterface({ input: process.stdin, crlfDelay: Infinity });
  for await (const line of rl) {
    if (line.trim().length === 0) continue;
    let job: CompileJob;
    try {
      job = JSON.parse(line) as CompileJob;
    } catch (error) {
      process.stdout.write(`${JSON.stringify({ ok: false, code: 'CHILD_JOB_INVALID', message: String(error).slice(0, 200) })}\n`);
      continue;
    }
    const result = await handleJob(job);
    process.stdout.write(`${JSON.stringify(result)}\n`);
  }
  process.exit(0);
}

/** Single-shot child kept for debugging one variant: `--compile-one < job.json`. */
async function runCompileOne(): Promise<void> {
  // fd 0 via the SYNC reader: fs.promises.readFile rejects numeric fds here,
  // and an encoding-arg read breaks on Windows (verify-canonical-raster
  // discipline).
  const jobText = readFileSync(0, 'utf8');
  const job = JSON.parse(jobText) as CompileJob;
  const result = await handleJob({ ...job, workerId: 0 });
  process.stdout.write(`${JSON.stringify(result)}\n`);
  process.exit(0);
}

// ---------------------------------------------------------------------------
// parent lane: the acceptance matrix
// ---------------------------------------------------------------------------

interface ManifestEntry {
  definitionRef: string;
  kind: 'native' | 'node' | 'free-scene';
  source: string;
  templateKey?: string;
  mapping?: string;
  viewports: string[];
  unsupportedViewports?: { ref: string; reason: string }[];
  styles: string[];
  capabilities: string[];
  publicEvents: string[];
  examples: string[];
}

interface EvidenceRecord {
  name: string;
  path: string;
  sha256: string;
  bytes: number;
  width: number;
  height: number;
}

interface VariantRecord {
  example: string;
  viewportRef: string;
  styleRef: string;
  lane: 'node' | 'free-scene' | 'native';
  status: 'pass' | 'fail';
  bundleHash?: string;
  variantHash?: string;
  compileMs?: number;
  /** Native lane only: the reviewer's evidence-capture time (T3-11). */
  evidenceMs?: number;
  renderMs?: number;
  artifactPath?: string;
  goldenPath?: string;
  goldenStatus?: string;
  evidence?: EvidenceRecord[];
  pixelChecks?: PixelChecks;
  reviewStatus?: string;
  error?: string;
}

interface EntryOutcome {
  entry: ManifestEntry;
  variants: VariantRecord[];
  native?: { templateKey: string; goTemplateFound: boolean; examplesChecked: string[] };
  checks: Record<string, boolean>;
  automatedVerdict: 'pass' | 'fail';
}

/** Entry-scoped failure reporter: poisons this entry's verdict and the global count. */
interface FailReporter {
  (msg: string): void;
  count: number;
}

function makeFail(): FailReporter {
  const reporter = ((msg: string) => {
    reporter.count++;
    globalFailures++;
    console.error(`  FAIL ${msg}`);
  }) as FailReporter;
  reporter.count = 0;
  return reporter;
}
let globalFailures = 0;

function buildRegistry() {
  const definitions = createDefaultDefinitionRegistry();
  composeNodePacks([explainerPack], {
    algorithms: createDefaultAlgorithmRegistrySet(),
    definitions,
    shapes: createDefaultShapeRegistry(),
  });
  return definitions;
}

/**
 * The Go template directory is the native lane's registry: read the `Key:`
 * registrations out of the REAL builtin layout table (template.go's
 * `var builtinTemplates = []Template{...}`) instead of hand-copying the list.
 * Themes (ink/midnight/...) live in a separate table and are NOT templates.
 */
function goTemplateKeys(): Set<string> {
  let files: string[];
  try {
    files = readdirSync(GO_TEMPLATE_DIR).filter((f) => f.endsWith('.go'));
  } catch {
    throw new Error(`Go template directory not readable at ${GO_TEMPLATE_DIR} — the native contract check needs the sibling example/ checkout`);
  }
  const keys = new Set<string>();
  for (const file of files) {
    const text = readFileSync(join(GO_TEMPLATE_DIR, file), 'utf8');
    const table = /var\s+builtinTemplates\s*=\s*\[\]Template\{([\s\S]*?)\n\}/u.exec(text);
    if (!table) continue;
    for (const match of table[1].matchAll(/Key:\s*"([a-z0-9-]+)"/gu)) {
      keys.add(match[1]);
    }
  }
  if (keys.size === 0) throw new Error(`no builtinTemplates Key registrations found under ${GO_TEMPLATE_DIR}`);
  return keys;
}

/**
 * Source resolution per matrix cell (see the header for the convention).
 */
function sourceFileForVariant(entry: ManifestEntry, example: string, viewportRef: string): string {
  const stem = entry.source.replace(/\.json$/u, '');
  if (entry.kind === 'free-scene') {
    const parts: string[] = [];
    if (viewportRef !== 'portrait') parts.push(viewportRef);
    if (example !== 'default') parts.push(example === 'long-text' ? 'long' : example);
    return parts.length === 0 ? entry.source : `${stem}.${parts.join('.')}.json`;
  }
  if (example === 'default') return entry.source;
  const suffix = example === 'long-text' ? 'long' : example;
  return `${stem}.${suffix}.json`;
}

function variantName(example: string, viewportRef: string, styleRef: string): string {
  const suffix = example === 'default' ? '' : `.${example === 'long-text' ? 'long' : example}`;
  return `${viewportRef}-${styleRef}${suffix}`;
}

function dirBytes(dir: string): number {
  let total = 0;
  let names: string[];
  try {
    names = readdirSync(dir);
  } catch {
    return 0;
  }
  for (const name of names) {
    const p = join(dir, name);
    try {
      const st = statSync(p);
      total += st.isDirectory() ? dirBytes(p) : st.size;
    } catch {
      /* vanished between list and stat */
    }
  }
  return total;
}

// --- the native worker: the Go host, kept alive across every native cell ----

interface NativeJob {
  definitionRef: string;
  sourceFile: string;
  styleName: string;
  width: number;
  height: number;
  fps: number;
  golden: boolean;
  outDir: string;
}

interface NativeResult {
  ok: boolean;
  code?: string;
  message?: string;
  sourceHash?: string;
  variantHash?: string;
  bundleHash?: string;
  bundleBytesSha256?: string;
  compileMs?: number;
  review?: { status?: string; checks?: { code?: string; status?: string; message?: string }[] };
  snapshot?: unknown;
  sidecar?: unknown;
  evidence?: { name: string; file: string; sha256: string; bytes: number; width: number; height: number }[];
  golden?: { status: 'rendered' | 'unavailable' | 'failed' | 'skipped'; message?: string };
  processMemoryBytes?: number;
}

interface NativeWorker {
  run(job: NativeJob): Promise<NativeResult>;
  close(): void;
  jobs: number;
  peakMemoryBytes: number;
}

/**
 * One `go run -tags capx` process serving JSON lines. Started lazily on the
 * first native cell so a node-only run never pays the Go build; the first
 * job's watchdog covers the compile.
 */
function startNativeWorker(chromePath: string | undefined): NativeWorker {
  let child: ChildProcess | null = null;
  let stderrTail = '';
  let pending: { resolve: (r: NativeResult) => void } | null = null;
  let ready: Promise<void> | null = null;
  const state: NativeWorker = {
    jobs: 0,
    peakMemoryBytes: 0,
    run: (job: NativeJob) => new Promise<NativeResult>((resolve) => {
      void (async () => {
        if (child === null) {
          ready = new Promise<void>((resolveReady) => {
            const env = { ...process.env };
            if (chromePath) env.CAPX_CHROME_PATH = chromePath;
            child = spawn('go', ['run', '-tags', 'capx', NATIVE_HELPER], {
              cwd: EXAMPLE_DIR, stdio: ['pipe', 'pipe', 'pipe'], env, windowsHide: true,
            });
            const proc = child;
            proc.on('error', (error) => {
              stderrTail = `spawn failed: ${String(error)}`;
            });
            proc.stderr?.on('data', (chunk: Buffer) => {
              stderrTail = (stderrTail + chunk.toString('utf8')).slice(-800);
            });
            const rl = createInterface({ input: proc.stdout, crlfDelay: Infinity });
            rl.on('line', (line) => {
              if (!pending) return;
              let result: NativeResult;
              try {
                result = JSON.parse(line) as NativeResult;
              } catch {
                result = { ok: false, code: 'NATIVE_MALFORMED', message: line.slice(0, 200) };
              }
              const current = pending;
              pending = null;
              current.resolve(result);
            });
            proc.on('exit', () => {
              if (pending) {
                pending.resolve({ ok: false, code: 'NATIVE_WORKER_EXITED', message: stderrTail || 'native worker exited' });
                pending = null;
              }
              child = null;
              resolveReady();
            });
            resolveReady();
          }) as Promise<void>;
          await ready;
        }
        state.jobs++;
        const first = state.jobs === 1;
        pending = { resolve };
        const timer = setTimeout(() => {
          try { child?.kill(); } catch { /* already gone */ }
          if (pending) {
            pending.resolve({
              ok: false,
              code: 'NATIVE_TIMEOUT',
              message: `native worker exceeded the ${Math.round((first ? NATIVE_FIRST_JOB_WATCHDOG_MS : JOB_WATCHDOG_MS) / 1000)}s ${first ? 'first-job (go run compile) ' : ''}watchdog`,
            });
            pending = null;
          }
        }, first ? NATIVE_FIRST_JOB_WATCHDOG_MS : JOB_WATCHDOG_MS);
        timer.unref();
        const prevResolve = pending.resolve;
        pending.resolve = (r: NativeResult) => {
          clearTimeout(timer);
          prevResolve(r);
        };
        child?.stdin?.write(`${JSON.stringify(job)}\n`);
      })();
    }),
    close: () => {
      if (child && child.stdin?.writable) child.stdin.end();
    },
  };
  const origRun = state.run;
  state.run = async (job: NativeJob) => {
    const r = await origRun(job);
    state.peakMemoryBytes = Math.max(state.peakMemoryBytes, r.processMemoryBytes ?? 0);
    return r;
  };
  return state;
}

async function main(argv: string[]): Promise<void> {
  const { values } = parseArgs({
    options: {
      only: { type: 'string', multiple: true },
      concurrency: { type: 'string', default: '6' },
      chrome: { type: 'string' },
      'approve-scope': { type: 'string', multiple: true },
      'skip-golden': { type: 'boolean', default: false },
      strict: { type: 'boolean', default: false },
    },
    args: argv,
  });
  const only = values.only ?? [];
  const concurrency = Math.max(1, Math.min(12, Number(values.concurrency ?? 6) || 6));
  const skipGolden = values['skip-golden'] === true;
  const strict = values.strict === true;
  const cliApprovedScope = new Set(values['approve-scope'] ?? []);

  const chromePath = values.chrome
    ?? process.env.CAPX_CHROME_PATH
    ?? (process.platform === 'win32' && existsSync('C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe')
      ? 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe'
      : undefined);

  const manifest = JSON.parse(await readFile(join(LIB, 'manifest.json'), 'utf8')) as {
    libraryVersion: string;
    strictTotality: boolean;
    styles: { ref: string; file: string }[];
    viewports: { ref: string; width: number; height: number }[];
    components: ManifestEntry[];
    scope?: {
      planBaselineComponents?: number;
      approvedExtensions?: ScopeApproval[];
    };
  };
  const components = manifest.components ?? [];
  console.log(`component library acceptance matrix: ${components.length} entries (plan baseline ${PLAN_BASELINE_COMPONENTS}), strictTotality=${manifest.strictTotality}, workers=${concurrency}, golden=${skipGolden ? 'SKIPPED (not an acceptance run)' : 'rendered locally to reports/'}, native goldens=${chromePath ? `via ${chromePath}` : 'compile-only (no Chrome: set --chrome or CAPX_CHROME_PATH)'}`);

  // Scope is explicit: the plan baseline plus APPROVED extensions. The durable
  // record is the manifest's `scope.approvedExtensions`; --approve-scope
  // approves for this run only. Neither may approve a ref that is not a known
  // extension — that list is where a new component's scope decision lands.
  if (manifest.scope?.planBaselineComponents !== undefined
    && manifest.scope.planBaselineComponents !== PLAN_BASELINE_COMPONENTS) {
    globalFailures++;
    console.error(`  FAIL manifest scope.planBaselineComponents=${manifest.scope.planBaselineComponents} disagrees with the plan baseline ${PLAN_BASELINE_COMPONENTS} this verifier enforces`);
  }
  const manifestApproved = new Set<string>();
  for (const record of manifest.scope?.approvedExtensions ?? []) {
    const ref = typeof record === 'string' ? record : record.ref;
    const approved = typeof record === 'string' || record.decision === 'approved';
    if (!approved || !KNOWN_SCOPE_EXTENSIONS.includes(ref)) {
      globalFailures++;
      console.error(`  FAIL manifest scope approval ${JSON.stringify(record)} is not an approved known scope extension (${KNOWN_SCOPE_EXTENSIONS.join(', ')})`);
      continue;
    }
    manifestApproved.add(ref);
  }
  for (const ref of cliApprovedScope) {
    if (!KNOWN_SCOPE_EXTENSIONS.includes(ref)) {
      globalFailures++;
      console.error(`  FAIL --approve-scope ${ref} is not a known scope extension (${KNOWN_SCOPE_EXTENSIONS.join(', ')}) — record a new component's scope decision in KNOWN_SCOPE_EXTENSIONS first`);
    }
  }
  const approvedScope = new Set([...manifestApproved, ...cliApprovedScope]);
  const scopeExtensions = components.filter((c) => KNOWN_SCOPE_EXTENSIONS.includes(c.definitionRef));
  const unapproved = scopeExtensions.filter((c) => !approvedScope.has(c.definitionRef));
  const unknownExtras = components.length - PLAN_BASELINE_COMPONENTS - scopeExtensions.length;
  if (unknownExtras !== 0) {
    globalFailures++;
    console.error(`  FAIL manifest carries ${components.length} entries: ${PLAN_BASELINE_COMPONENTS} baseline + ${scopeExtensions.length} known scope extensions leaves ${unknownExtras} unexplained entries — a new component needs an explicit scope decision (plan update, then KNOWN_SCOPE_EXTENSIONS + an approval)`);
  }
  if (unapproved.length > 0) {
    console.error(`  SCOPE ${unapproved.map((c) => c.definitionRef).join(', ')} beyond the plan baseline of ${PLAN_BASELINE_COMPONENTS}: scope extension WITHOUT recorded approval — record it in manifest scope.approvedExtensions, or rerun with --approve-scope ${unapproved.map((c) => c.definitionRef).join(',')} for this run`);
  } else {
    console.log(`scope: ${components.length} entries = ${PLAN_BASELINE_COMPONENTS} plan baseline + ${scopeExtensions.length} approved extension(s)${scopeExtensions.length > 0 ? ` (${scopeExtensions.map((c) => c.definitionRef).join(', ')})` : ''}`);
  }

  const selected = components.filter((entry) =>
    only.length === 0 || only.some((needle) => entry.definitionRef.includes(needle) || entry.source.includes(needle)));
  const partial = selected.length !== components.length;

  // Fresh evidence only: artifacts/, reviews/, the golden output and the two
  // summary reports are this script's products — a run must never mix with,
  // nor leave behind, a stale previous one (a killed run used to leave a
  // green-looking e2e report on disk). A FULL run starts from an empty tree.
  // A --only run clears just the selected entries: it used to wipe every
  // entry's outputs — tracked artifacts included — and then rewrite the two
  // summary reports from a one-entry sample.
  if (partial) {
    for (const entry of selected) {
      rmSync(join(ARTIFACTS, entry.definitionRef), { recursive: true, force: true });
      rmSync(join(REPORTS, entry.definitionRef), { recursive: true, force: true });
      rmSync(join(REVIEWS, `${entry.definitionRef}.json`), { force: true });
    }
    console.log(`  NOTE partial run (--only): ${selected.length}/${components.length} ${selected.length === 1 ? 'entry' : 'entries'}; every other entry's artifacts, reviews and goldens and the two summary reports are left untouched`);
  } else {
    rmSync(ARTIFACTS, { recursive: true, force: true });
    rmSync(REVIEWS, { recursive: true, force: true });
    rmSync(REPORTS, { recursive: true, force: true });
    rmSync(join(LIB, 'final-e2e-report.json'), { force: true });
    rmSync(join(LIB, 'final-performance-report.json'), { force: true });
  }
  mkdirSync(ARTIFACTS, { recursive: true });
  mkdirSync(REVIEWS, { recursive: true });
  mkdirSync(REPORTS, { recursive: true });

  for (const style of manifest.styles ?? []) {
    try {
      const raw = JSON.parse(await readFile(join(LIB, style.file), 'utf8'));
      if (typeof raw.name !== 'string' || !raw.visual) {
        globalFailures++;
        console.error(`  FAIL style ${style.ref}: not a StyleProfile shape`);
      } else {
        console.log(`  ok   style ${style.ref} parses`);
        if (typeof raw.visual.background === 'string') {
          styleBackgrounds.set(style.ref, raw.visual.background);
        }
      }
    } catch (e) {
      globalFailures++;
      console.error(`  FAIL style ${style.ref}: unreadable (${(e as Error).message})`);
    }
  }

  const goTemplates = goTemplateKeys();
  console.log(`  ok   Go builtin template registrations: ${[...goTemplates].sort().join(', ')}`);

  const registry = buildRegistry();

  const outcomes: EntryOutcome[] = [];
  const wallStart = Date.now();
  const nativeWorker = startNativeWorker(skipGolden ? undefined : chromePath);
  /** Worker warm-up: per worker, the first job's compile time vs the median of the rest. */
  const perWorker = new Map<number, number[]>();
  let peakRss = 0;
  let totalFrames = 0;
  let totalRenderMs = 0;

  for (const entry of selected) {
    const fail = makeFail();
    const outcome: EntryOutcome = { entry, variants: [], checks: {}, automatedVerdict: 'fail' };
    outcomes.push(outcome);
    const label = entry.definitionRef;
    const unsupported = (entry.unsupportedViewports ?? []).map((u) => u.ref);
    console.log(`\n[${label}] kind=${entry.kind} source=${entry.source}${unsupported.length ? ` unsupported=[${unsupported.join(',')}]` : ''}`);

    try {
      const badCaps = (entry.capabilities ?? []).filter((c) => NON_GOALS.has(c));
      outcome.checks.capabilitiesWithinNonGoals = badCaps.length === 0;
      if (badCaps.length > 0) {
        fail(`${label}: declares non-goal capabilities ${badCaps.join(', ')}`);
      }
      if (!entry.examples || entry.examples.length === 0) {
        fail(`${label}: no examples declared`);
        continue;
      }
      outcome.checks.examplesDeclared = true;

      const viewportTable = new Map(manifest.viewports.map((v) => [v.ref, v]));
      const styleTable = new Map(manifest.styles.map((s) => [s.ref, s.file]));
      const missingViewport = entry.viewports.filter((ref) => !viewportTable.has(ref));
      const missingStyle = entry.styles.filter((ref) => !styleTable.has(ref));
      if (missingViewport.length > 0 || missingStyle.length > 0) {
        fail(`${label}: refs missing from manifest tables (viewports: ${missingViewport.join(', ') || 'none'}; styles: ${missingStyle.join(', ') || 'none'})`);
        continue;
      }
      // A declared viewport must not also be declared unsupported.
      const contradictory = unsupported.filter((ref) => entry.viewports.includes(ref));
      if (contradictory.length > 0) {
        fail(`${label}: viewports ${contradictory.join(', ')} are declared both supported and unsupported`);
        continue;
      }

      if (entry.kind === 'native') {
        await verifyNative(entry, outcome, fail, goTemplates, viewportTable, styleTable, { nativeWorker, skipGolden });
      } else {
        await verifyCompiled(entry, outcome, fail, registry, viewportTable, styleTable, { concurrency, skipGolden },
          { perWorker: (id, ms) => { const arr = perWorker.get(id) ?? []; arr.push(ms); perWorker.set(id, arr); }, onRender: (frames, ms, rss) => { totalFrames += frames; totalRenderMs += ms; peakRss = Math.max(peakRss, rss); } });
      }
    } catch (e) {
      fail(`${label}: ${(e as Error).message}`);
    }

    outcome.automatedVerdict = fail.count === 0 && outcome.variants.length > 0 ? 'pass' : 'fail';
    const passed = outcome.variants.filter((v) => v.status === 'pass').length;
    const goldens = outcome.variants.filter((v) => v.goldenStatus === 'rendered').length;
    console.log(`  -> ${label}: ${passed}/${outcome.variants.length} variants pass (${goldens} goldens), automated verdict=${outcome.automatedVerdict}`);
    if (!skipGolden && goldens > 0) {
      // One image per entry for the reviewer: every variant's mid keyframe.
      const montage = await writeMontage(outcome);
      if (montage !== null) console.log(`      montage: ${montage}`);
      // The strips sheet (first → last state of every variant) is the other
      // half of the reviewer's material: a still cannot show an element
      // that is visible before its animation starts.
      const strips = await buildStrips(label, outcome.variants.map((v) => ({
        label: `${v.example} ${v.viewportRef} ${v.styleRef}`, evidence: v.evidence ?? [],
      })), async (svg) => (await import('../node-compiler/renderer/raster.js')).rasterizeSvg(svg));
      if (strips !== null) console.log(`      strips:  ${strips}`);
    }
  }
  nativeWorker.close();

  const wallMs = Date.now() - wallStart;
  const verdicts = readVisualVerdicts();
  const visual = writeReports(manifest, outcomes, verdicts, {
    wallMs, concurrency, skipGolden, strict, chromePath: chromePath ?? null, partial,
    approvedScope: [...approvedScope], approvedInManifest: [...manifestApproved],
    unapprovedScope: unapproved.map((c) => c.definitionRef),
    perWorker, peakRss, native: nativeWorker, totalFrames, totalRenderMs,
    tempBytes: dirBytes(REPORTS) + dirBytes(ARTIFACTS),
  });

  const allVariants = outcomes.flatMap((o) => o.variants);
  const passedAll = allVariants.filter((v) => v.status === 'pass').length;
  console.log(`\nmatrix summary: ${passedAll}/${allVariants.length} variants pass (node/free-scene ${allVariants.filter((v) => v.lane !== 'native').length}, native ${allVariants.filter((v) => v.lane === 'native').length}), goldens rendered ${allVariants.filter((v) => v.goldenStatus === 'rendered').length}, wall=${(wallMs / 1000).toFixed(1)}s`);
  console.log(`visual acceptance: reviewed-pass ${visual.reviewedPass}, reviewed-fail ${visual.reviewedFail}, stale ${visual.stale}, unreviewed ${visual.unreviewed} — the machine pass rate is NOT visual acceptance`);

  if (globalFailures > 0) {
    console.error(`\nVERIFY FAILED: ${globalFailures} failure(s)`);
    process.exit(1);
  }
  const notPass = visual.reviewedFail + visual.stale + visual.unreviewed;
  if (strict && (notPass > 0 || unapproved.length > 0)) {
    const reasons = [
      ...(notPass > 0 ? [`${notPass} entry(ies) are not reviewed-pass`] : []),
      ...(unapproved.length > 0 ? [`scope extension(s) without recorded approval: ${unapproved.map((c) => c.definitionRef).join(', ')}`] : []),
    ];
    console.error(`\nVERIFY FAILED (--strict): ${reasons.join('; ')}`);
    process.exit(1);
  }
  console.log(`\nVERIFY OK (machine matrix)${notPass > 0 ? ` — visual acceptance incomplete: ${notPass} entry(ies) not reviewed-pass (record verdicts in component-library/visual-verdicts.json, rerun with --strict for the release gate)` : ' — visual acceptance complete'}`);
}

/**
 * Native entries: the contract checks AND the real matrix — every example x
 * viewport x style through the Go host.
 */
async function verifyNative(
  entry: ManifestEntry,
  outcome: EntryOutcome,
  fail: FailReporter,
  goTemplates: Set<string>,
  viewportTable: Map<string, { ref: string; width: number; height: number }>,
  styleTable: Map<string, string>,
  opts: { nativeWorker: NativeWorker; skipGolden: boolean },
): Promise<void> {
  const label = entry.definitionRef;
  if (!entry.templateKey) {
    fail(`${label}: native entry without templateKey`);
    return;
  }
  const goTemplateFound = goTemplates.has(entry.templateKey);
  outcome.checks.templateKeyRegisteredInGo = goTemplateFound;
  if (!goTemplateFound) {
    fail(`${label}: native templateKey ${JSON.stringify(entry.templateKey)} is not registered in ${GO_TEMPLATE_DIR}`);
    return;
  }
  const examplesChecked: string[] = [];
  for (const example of entry.examples) {
    const file = sourceFileForVariant(entry, example, entry.viewports[0] ?? 'portrait');
    let doc: { kind?: string; templateKey?: string; card?: { role?: string }; fps?: number };
    try {
      doc = JSON.parse(await readFile(join(LIB, file), 'utf8'));
    } catch (e) {
      fail(`${label}: example ${example} source ${file} unreadable (${(e as Error).message})`);
      continue;
    }
    if (doc.kind !== 'native') {
      fail(`${label}: example ${example} source ${file} is not a native inputs document (kind=${JSON.stringify(doc.kind)})`);
      continue;
    }
    if (doc.templateKey !== entry.templateKey) {
      fail(`${label}: example ${example} source ${file} carries templateKey ${JSON.stringify(doc.templateKey)}, entry declares ${JSON.stringify(entry.templateKey)}`);
      continue;
    }
    if (doc.card?.role !== entry.templateKey) {
      fail(`${label}: example ${example} source ${file} card.role ${JSON.stringify(doc.card?.role)} does not match templateKey`);
      continue;
    }
    if (!(typeof doc.fps === 'number' && Number.isInteger(doc.fps) && doc.fps > 0)) {
      fail(`${label}: example ${example} source ${file} fps must be a positive integer`);
      continue;
    }
    examplesChecked.push(example);
  }
  outcome.native = { templateKey: entry.templateKey, goTemplateFound, examplesChecked };
  if (examplesChecked.length !== entry.examples.length) {
    fail(`${label}: ${entry.examples.length - examplesChecked.length} example(s) failed the native inputs contract`);
    return;
  }

  // The matrix: every declared example x viewport x style, compiled by the
  // Go host (the definitionRef must name the template — the adapter
  // cross-checks it).
  const artDir = join(ARTIFACTS, label);
  const goldenDir = join(REPORTS, label);
  mkdirSync(artDir, { recursive: true });
  mkdirSync(goldenDir, { recursive: true });
  let done = 0;
  let total = 0;
  for (const example of entry.examples) {
    for (const viewportRef of entry.viewports) {
      const sourceFile = sourceFileForVariant(entry, example, viewportRef);
      const viewport = viewportTable.get(viewportRef) as { width: number; height: number };
      for (const styleRef of entry.styles) {
        total++;
        const name = variantName(example, viewportRef, styleRef);
        const record: VariantRecord = {
          example, viewportRef, styleRef, lane: 'native', status: 'fail',
        };
        outcome.variants.push(record);
        const result = await opts.nativeWorker.run({
          definitionRef: label,
          sourceFile: join(LIB, sourceFile),
          styleName: styleRef.split('@')[0] as string, // the theme key travels in style.name
          width: viewport.width,
          height: viewport.height,
          fps: FPS,
          golden: !opts.skipGolden,
          outDir: goldenDir,
        });
        if (!result.ok) {
          record.error = `${result.code}: ${result.message}`;
          fail(`${label} ${name}: ${record.error}`);
          done++;
          console.log(`  (${done}/${total}) ${name} FAIL ${result.code}`);
          continue;
        }
        record.bundleHash = result.bundleHash;
        record.variantHash = result.variantHash;
        record.compileMs = result.compileMs;
        record.evidenceMs = result.evidenceMs;
        record.reviewStatus = result.review?.status;
        const evidence: EvidenceRecord[] = [];
        const pixelChecks: PixelChecks = { blankKeyframe: 'skipped' };
        let pixelError: string | undefined;
        if (opts.skipGolden) {
          record.goldenStatus = 'skipped';
        } else if (result.golden?.status === 'rendered') {
          for (const image of result.evidence ?? []) {
            const target = join(goldenDir, `${name}.${image.name}.png`);
            try {
              writeFileSync(target, readFileSync(image.file));
              rmSync(image.file, { force: true }); // only the prefixed copy is evidence
            } catch (e) {
              fail(`${label} ${name}: evidence ${image.name} not readable (${(e as Error).message})`);
            }
            evidence.push({
              name: image.name,
              path: `reports/component-library/${label}/${name}.${image.name}.png`,
              sha256: image.sha256,
              bytes: image.bytes,
              width: image.width,
              height: image.height,
            });
          }
          record.goldenStatus = 'rendered';
          record.evidence = evidence;
          record.goldenPath = `reports/component-library/${label}/${name}.key-01.png`;
          try {
            Object.assign(pixelChecks, nativePixelChecks(join(goldenDir, name), evidence.filter((e) => e.name.startsWith('key-')).map((e) => e.name)));
          } catch (e) {
            pixelError = `evidence undecodable (${(e as Error).message})`;
          }
        } else {
          record.goldenStatus = `${result.golden?.status ?? 'failed'}: ${result.golden?.message ?? 'unknown'}`;
        }
        record.pixelChecks = pixelChecks;
        // The verdict is the compile AND the golden AND the pixel checks AND
        // the Go host's own automated review: a golden that did not render,
        // a blank or unreadable keyframe, or a review that failed is red.
        if (pixelError !== undefined) {
          record.error = pixelError;
        } else if (!opts.skipGolden && record.goldenStatus !== 'rendered') {
          record.error = `golden ${record.goldenStatus}`;
        } else if (pixelChecks.blankKeyframe === 'fail') {
          record.error = 'blank keyframe (every pixel equals the background)';
        } else if (result.review?.status === 'fail') {
          record.error = `automated review failed: ${failedChecks(result.review).join(', ') || 'no failing check named'}`;
        }
        if (record.error !== undefined) {
          fail(`${label} ${name}: ${record.error}`);
        } else {
          record.status = 'pass';
        }
        writeFileSync(join(artDir, `${name}.json`), `${JSON.stringify({
          artifactSchema: 'component-library-artifact@1',
          definitionRef: label,
          kind: entry.kind,
          lane: 'native',
          source: sourceFile,
          example,
          viewportRef,
          styleRef,
          viewport,
          fps: FPS,
          theme: styleRef.split('@')[0],
          sourceHash: result.sourceHash,
          variantHash: result.variantHash,
          bundleHash: result.bundleHash,
          bundleBytesSha256: result.bundleBytesSha256,
          compileMs: result.compileMs,
          evidenceMs: result.evidenceMs,
          review: result.review,
          snapshot: result.snapshot,
          sidecar: result.sidecar,
          golden: {
            status: record.goldenStatus,
            evidence,
            pixelChecks,
            policy: ' the Go host\'s own review evidence (GoReviewer): contact sheet, motion strip and key frames, produced through the capture bridge',
          },
        }, null, 2)}\n`);
        record.artifactPath = `artifacts/${label}/${name}.json`;
        done++;
        console.log(`  (${done}/${total}) ${name} ${record.status.toUpperCase()} compile=${((result.compileMs ?? 0) / 1000).toFixed(1)}s golden=${record.goldenStatus} motion=${pixelChecks.motionObserved ?? 'n/a'}${nearBlankNote(pixelChecks)}${record.reviewStatus ? ` review=${record.reviewStatus}` : ''}${record.error ? ` — ${record.error}` : ''}`);
      }
    }
  }
  const failed = outcome.variants.filter((v) => v.status !== 'pass').length;
  if (failed > 0) {
    fail(`${label}: ${failed}/${total} native matrix variants failed`);
    return;
  }
  console.log(`  ok   ${label}: ${total} native variants compiled by the Go host (template ${entry.templateKey}, definitionRef cross-checked by the adapter)`);
}

async function verifyCompiled(
  entry: ManifestEntry,
  outcome: EntryOutcome,
  fail: FailReporter,
  registry: ReturnType<typeof buildRegistry>,
  viewportTable: Map<string, { ref: string; width: number; height: number }>,
  styleTable: Map<string, string>,
  opts: { concurrency: number; skipGolden: boolean },
  metrics: { perWorker: (id: number, compileMs: number) => void; onRender: (frames: number, renderMs: number, rss: number) => void },
): Promise<void> {
  const label = entry.definitionRef;

  // The source must be recompilable AS-IS — definitionRef carries name@version.
  const sourceRaw = JSON.parse(await readFile(join(LIB, entry.source), 'utf8')) as {
    definitionRef?: string;
  };
  const refMatch = REF_PATTERN.exec(sourceRaw.definitionRef ?? '');
  if (!refMatch || refMatch[1].length === 0 || refMatch[2].length === 0) {
    fail(`${label}: source ${entry.source} definitionRef ${JSON.stringify(sourceRaw.definitionRef)} is not name@version — the source must recompile as-is, without a version rewrite (audit P1-11)`);
    return;
  }
  const [, sourceName, sourceVersion] = refMatch;

  if (entry.kind === 'node') {
    let definitionVersion: string | undefined;
    let definition: { name: string; version: string; boundary?: { events?: string[]; eventPatterns?: string[] } } | undefined;
    try {
      const resolved = registry.get(sourceName);
      definition = resolved;
      definitionVersion = resolved.version;
    } catch {
      fail(`${label}: definition ${sourceName} is not registered (default set + explainer-pack)`);
      return;
    }
    outcome.checks.definitionRegistered = true;
    outcome.checks.registryVersionMatches = definitionVersion === sourceVersion;
    outcome.checks.manifestPinMatchesSource = entry.definitionRef === sourceRaw.definitionRef;
    if (definitionVersion !== sourceVersion) {
      fail(`${label}: source pins ${sourceName}@${sourceVersion} but the registry carries ${sourceName}@${definitionVersion}`);
      return;
    }
    if (entry.definitionRef !== sourceRaw.definitionRef) {
      fail(`${label}: manifest pins ${entry.definitionRef} but the source carries ${sourceRaw.definitionRef}`);
      return;
    }

    // The catalog's typed input schema is the registry's projection
    // (delivery audit r3, T3-10). Drift here is a production Studio bug: the
    // form would build values from a stale contract. schemas.json is what
    // `go generate ./cmd/app/componentlibrary` embeds.
    try {
      const schemas = JSON.parse(await readFile(join(LIB, 'schemas.json'), 'utf8')) as Record<string, unknown>;
      const exported = schemas[entry.definitionRef];
      const want = nodeInputSchemaToJSONSchema((definition as { inputs?: never }).inputs);
      if (exported === undefined) {
        fail(`${label}: component-library/schemas.json has no entry — run npx tsx scripts/export-input-schemas.mts`);
        return;
      }
      if (JSON.stringify(exported) !== JSON.stringify(want)) {
        fail(`${label}: component-library/schemas.json drifted from the definition registry — regenerate it (npx tsx scripts/export-input-schemas.mts)`);
        return;
      }
      outcome.checks.inputSchemaExported = true;
    } catch (e) {
      fail(`${label}: schemas.json unreadable (${(e as Error).message})`);
      return;
    }

    // Declared public events must be published by the definition's boundary
    // (eventPatterns cover dynamic namespaces like step.*).
    const boundary = definition.boundary ?? {};
    const knownEvents: string[] = boundary.events ?? [];
    const patterns: string[] = boundary.eventPatterns ?? [];
    const unknownEvent = (entry.publicEvents ?? []).find(
      (ev) => !knownEvents.includes(ev)
        && !patterns.some((pat) => ev.startsWith(pat.replace(/\.\*$/, '.'))),
    );
    outcome.checks.publicEventsDeclared = unknownEvent === undefined;
    if (unknownEvent) {
      fail(`${label}: declares event ${unknownEvent} the definition does not publish (${definition.name}@${definition.version}; publishes ${knownEvents.join(', ') || 'none'}${patterns.length ? ' + patterns ' + patterns.join(', ') : ''})`);
      return;
    }
  } else {
    // free-scene: the frozen SVG is the definition; the version-suffixed ref
    // is the library item id (no registry to resolve — freeze lane contract).
    outcome.checks.freeSceneRefComplete = REF_PATTERN.test(sourceRaw.definitionRef ?? '');
  }

  // The matrix: every declared example x viewport x style.
  interface Job {
    example: string;
    viewportRef: string;
    styleRef: string;
    sourceFile: string;
    styleFile: string;
    viewport: { width: number; height: number };
  }
  const jobs: Job[] = [];
  const seenSources = new Set<string>();
  for (const example of entry.examples) {
    for (const viewportRef of entry.viewports) {
      const sourceFile = sourceFileForVariant(entry, example, viewportRef);
      if (!seenSources.has(sourceFile)) {
        seenSources.add(sourceFile);
        try {
          await readFile(join(LIB, sourceFile), 'utf8');
        } catch (e) {
          fail(`${label}: example ${example} viewport ${viewportRef} source ${sourceFile} unreadable (${(e as Error).message})`);
          return;
        }
      }
      for (const styleRef of entry.styles) {
        jobs.push({
          example,
          viewportRef,
          styleRef,
          sourceFile,
          styleFile: styleTable.get(styleRef) as string,
          viewport: viewportTable.get(viewportRef) as { width: number; height: number },
        });
      }
    }
  }

  const artDir = join(ARTIFACTS, label);
  const goldenDir = join(REPORTS, label);
  mkdirSync(artDir, { recursive: true });
  mkdirSync(goldenDir, { recursive: true });

  let cursor = 0;
  let done = 0;
  async function onResult(job: Job, result: CompileResult): Promise<void> {
    const name = variantName(job.example, job.viewportRef, job.styleRef);
    const record: VariantRecord = {
      example: job.example,
      viewportRef: job.viewportRef,
      styleRef: job.styleRef,
      lane: entry.kind,
      status: 'fail',
    };

    if (result.ok !== true) {
      record.error = `${result.code}: ${result.message}`;
      outcome.variants.push(record);
      fail(`${label} ${name}: ${record.error}`);
      done++;
      console.log(`  (${done}/${jobs.length}) ${name} FAIL`);
      return;
    }
    if (typeof result.workerId === 'number' && typeof result.compileMs === 'number') {
      metrics.perWorker(result.workerId, result.compileMs);
    }

    record.bundleHash = result.bundleHash;
    record.variantHash = result.variantHash;
    record.compileMs = result.compileMs;

    const golden: Record<string, unknown> = {};
    const evidence: EvidenceRecord[] = [];
    const pixelChecks: PixelChecks = result.golden?.pixelChecks ?? { blankKeyframe: 'skipped' };
    if (opts.skipGolden) {
      record.goldenStatus = 'skipped';
      golden.status = 'skipped';
    } else if (result.golden?.status === 'rendered') {
      // The evidence set: key frames + motion strip; the mid keyframe keeps
      // the historical name (<name>.png) so older review notes still resolve.
      for (const image of result.golden.evidence) {
        const png = Buffer.from(image.pngBase64, 'base64');
        const file = join(goldenDir, `${name}.${image.name}.png`);
        writeFileSync(file, png);
        const midKey = Math.floor(result.golden.evidence.filter((e) => e.name.startsWith('key-')).length / 2);
        const isMid = image.name === `key-${String(midKey).padStart(2, '0')}`;
        if (isMid) writeFileSync(join(goldenDir, `${name}.png`), png);
        evidence.push({
          name: image.name,
          path: `reports/component-library/${label}/${name}.${image.name}.png`,
          sha256: createHash('sha256').update(png).digest('hex'),
          bytes: png.length,
          width: image.width,
          height: image.height,
        });
      }
      record.goldenStatus = 'rendered';
      record.evidence = evidence;
      record.goldenPath = `reports/component-library/${label}/${name}.png`;
      golden.status = 'rendered';
      golden.frame = result.golden.frame;
      golden.framesRendered = result.golden.framesRendered;
      golden.evidence = evidence;
      golden.renderMs = result.golden.renderMs;
      golden.pixelChecks = pixelChecks;
      metrics.onRender(result.golden.framesRendered, result.golden.renderMs, result.rssBytes ?? 0);
    } else {
      record.goldenStatus = `failed: ${result.golden?.message ?? 'unknown'}`;
      golden.status = record.goldenStatus;
    }
    record.pixelChecks = pixelChecks;

    writeFileSync(join(artDir, `${name}.json`), `${JSON.stringify({
      artifactSchema: 'component-library-artifact@1',
      definitionRef: label,
      kind: entry.kind,
      source: entry.source,
      example: job.example,
      viewportRef: job.viewportRef,
      styleRef: job.styleRef,
      viewport: { width: job.viewport.width, height: job.viewport.height },
      fps: FPS,
      consumerProfile: (result.manifest as { consumerProfile?: string } | undefined)?.consumerProfile,
      sourceHash: result.sourceHash,
      styleHash: result.styleHash,
      variantHash: result.variantHash,
      bundleHash: result.bundleHash,
      bundleBytesSha256: result.bundleBytesSha256,
      events: result.events,
      compileMs: result.compileMs,
      manifest: result.manifest,
      bundle: result.bundle,
      assets: result.assets,
      review: result.review,
      golden,
    }, null, 2)}\n`);
    record.artifactPath = `artifacts/${label}/${name}.json`;

    // The verdict is the compile AND the golden AND the pixel checks: a
    // golden that did not render, or a blank keyframe, is a failed variant.
    if (!opts.skipGolden) {
      if (record.goldenStatus !== 'rendered') {
        record.error = `golden ${record.goldenStatus}`;
      } else if (pixelChecks.blankKeyframe === 'fail') {
        record.error = 'blank keyframe (every pixel equals the background)';
      }
    }
    if (record.error !== undefined) {
      fail(`${label} ${name}: ${record.error}`);
    } else {
      record.status = 'pass';
    }
    outcome.variants.push(record);

    done++;
    const goldenNote = opts.skipGolden
      ? ' golden=skipped'
      : record.goldenStatus === 'rendered'
        ? ` golden=${((result.golden?.renderMs ?? 0) / 1000).toFixed(1)}s motion=${pixelChecks.motionObserved ?? 'n/a'}${nearBlankNote(pixelChecks)}`
        : ` golden=${record.goldenStatus}`;
    console.log(`  (${done}/${jobs.length}) ${name} ${record.status.toUpperCase()} compile=${((result.compileMs ?? 0) / 1000).toFixed(1)}s${goldenNote} bundleHash=${(result.bundleHash ?? '').slice(0, 8)}…`);
  }

  // Persistent worker pool over a shared cursor: each worker owns one child
  // process (one in-flight job at a time) and survives many jobs, so the
  // font-scan warm-up is paid once per worker instead of once per variant.
  // A crashed worker costs its in-flight variant's evidence, never the run.
  const workerCount = Math.max(1, Math.min(opts.concurrency, jobs.length));
  function jobPayload(workerId: number, job: Job): CompileJob {
    return {
      sourceFile: join(LIB, job.sourceFile),
      styleFile: join(LIB, job.styleFile),
      viewport: { width: job.viewport.width, height: job.viewport.height },
      fps: FPS,
      golden: !opts.skipGolden,
      workerId,
    };
  }
  async function workerLoop(workerId: number): Promise<void> {
    await new Promise<void>((resolveWorker) => {
      let stderrTail = '';
      const child = spawn(process.execPath, [
        join(ROOT, 'node_modules', 'tsx', 'dist', 'cli.mjs'),
        import.meta.filename, '--worker',
      ], { stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
      child.on('error', (error) => {
        stderrTail = `spawn failed: ${String(error)}`;
      });
      child.stderr?.on('data', (chunk: Buffer) => {
        stderrTail = (stderrTail + chunk.toString('utf8')).slice(-500);
      });
      const rl = createInterface({ input: child.stdout ?? process.stdin, crlfDelay: Infinity });
      let pending: { resolve: (r: CompileResult) => void } | null = null;
      let killed = false;
      rl.on('line', (line) => {
        if (!pending) return;
        let result: CompileResult;
        try {
          result = JSON.parse(line) as CompileResult;
          if (result.ok !== true && result.ok !== false) {
            result = { ok: false, code: 'CHILD_MALFORMED', message: 'child returned no ok flag' };
          }
        } catch {
          result = { ok: false, code: 'CHILD_MALFORMED', message: line.slice(0, 200) };
        }
        const current = pending;
        pending = null;
        current.resolve(result);
      });
      child.on('exit', () => {
        if (pending) {
          pending.resolve({
            ok: false,
            crashed: true,
            code: killed ? 'CHILD_TIMEOUT' : 'CHILD_CRASHED',
            message: (stderrTail || `worker exited${killed ? ` after exceeding the ${JOB_WATCHDOG_MS / 1000}s per-job watchdog` : ''}`).slice(-400),
          });
          pending = null;
        }
        resolveWorker();
      });
      void (async () => {
        while (true) {
          if (killed) break;
          const job = jobs[cursor];
          if (job === undefined) break;
          cursor++;
          const result = await new Promise<CompileResult>((resolve) => {
            pending = { resolve };
            const timer = setTimeout(() => {
              killed = true;
              try { child.kill(); } catch { /* already gone */ }
            }, JOB_WATCHDOG_MS);
            if (typeof timer.unref === 'function') timer.unref();
            pending.resolve = (r: CompileResult) => {
              clearTimeout(timer);
              resolve(r);
            };
            child.stdin?.write(`${JSON.stringify(jobPayload(workerId, job))}\n`);
          });
          await onResult(job, result);
          if (result.crashed === true) break;
        }
        if (!killed && child.stdin?.writable) child.stdin.end();
      })();
    });
  }
  await Promise.all(Array.from({ length: workerCount }, (_, i) => workerLoop(i + 1)));

  const failedVariants = outcome.variants.filter((v) => v.status !== 'pass');
  if (failedVariants.length > 0 || outcome.variants.length !== jobs.length) {
    fail(`${label}: ${failedVariants.length}/${jobs.length} matrix variants failed`);
    return;
  }
  console.log(`  ok   ${label}: ${outcome.variants.length} variants compiled AS-IS (definitionRef ${sourceRaw.definitionRef} honoured, no rewrite)`);
}

/** Codes of the checks a review report marks as failed. */
function failedChecks(review: unknown): string[] {
  const checks = (review as { checks?: { code?: string; status?: string }[] } | undefined)?.checks;
  if (!Array.isArray(checks)) return [];
  return checks.filter((c) => c?.status === 'fail').map((c) => c.code ?? 'unnamed');
}

/** Console note for a keyframe that is technically not blank but nearly is. */
function nearBlankNote(checks: PixelChecks): string {
  return checks.nearBlank ? ` near-blank(ink=${((checks.inkCoverage ?? 0) * 100).toFixed(2)}%)` : '';
}

// --- entry montage: the reviewer's one image per entry ----------------------

/** style ref → the style's card background (visual.background), filled while the styles parse. */
const styleBackgrounds = new Map<string, string>();

/**
 * Lays every variant's mid keyframe (native: the contact sheet's middle key
 * frame) into one image — a reviewer judges the whole entry at once. The
 * montage is a review AID: verdicts bind to the per-image sha256s in the
 * artifact JSON, not to this file.
 */
async function writeMontage(outcome: EntryOutcome): Promise<string | null> {
  const tiles: { label: string; file: string; width: number; height: number; backdrop?: string }[] = [];
  for (const v of outcome.variants) {
    const mid = (v.evidence ?? []).find((e) => e.name === 'key-01')
      ?? (v.evidence ?? []).find((e) => e.name === 'key-00')
      ?? (v.evidence ?? [])[0];
    if (!mid) continue;
    const file = join(ROOT, mid.path);
    if (!existsSync(file)) continue;
    // A frozen scene paints no background of its own (the host composes it
    // over its stage): show it on its style's card colour, the surface the
    // ink / midnight strokes were drawn for — on a neutral dark backing an
    // ink-style figure's body all but disappears.
    const backdrop = outcome.entry.kind === 'free-scene' ? styleBackgrounds.get(v.styleRef) : undefined;
    tiles.push({ label: `${v.example} ${v.viewportRef} ${v.styleRef}`, file, width: mid.width, height: mid.height, backdrop });
  }
  if (tiles.length === 0) return null;
  const tileW = MONTAGE_TILE_WIDTH;
  const tileH = Math.max(...tiles.map((t) => Math.round((tileW * t.height) / t.width)));
  const labelH = 28;
  const gap = 8;
  const perRow = Math.min(MONTAGE_PER_ROW, tiles.length);
  const rows = Math.ceil(tiles.length / perRow);
  const width = perRow * tileW + (perRow - 1) * gap;
  const height = rows * (tileH + labelH) + (rows - 1) * gap;
  const parts: string[] = [];
  tiles.forEach((t, i) => {
    const col = i % perRow;
    const row = Math.floor(i / perRow);
    const x = col * (tileW + gap);
    const y = row * (tileH + labelH + gap);
    const h = Math.round((tileW * t.height) / t.width);
    if (t.backdrop !== undefined) {
      parts.push(`<rect x="${x}" y="${y}" width="${tileW}" height="${h}" fill="${t.backdrop}"/>`);
    }
    parts.push(`<image x="${x}" y="${y}" width="${tileW}" height="${h}" href="data:image/png;base64,${readFileSync(t.file).toString('base64')}"/>`);
    parts.push(`<text x="${x + 4}" y="${y + tileH + 20}" font-family="sans-serif" font-size="18" fill="#e5e7eb">${t.label.replace(/&/gu, '&amp;').replace(/</gu, '&lt;')}</text>`);
  });
  const { rasterizeSvg } = await import('../node-compiler/renderer/raster.js');
  const png = rasterizeSvg(
    `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">`
    + `<rect x="0" y="0" width="${width}" height="${height}" fill="#111111"/>${parts.join('')}</svg>`,
  );
  const out = join(REPORTS, outcome.entry.definitionRef, '_montage.png');
  writeFileSync(out, png.png);
  return `reports/component-library/${outcome.entry.definitionRef}/_montage.png`;
}

// --- visual verdicts: conclusions bound to evidence sha256s ------------------

interface VisualVerdictEntry {
  decision: 'pass' | 'fail';
  reviewer?: 'human' | 'agent';
  actor?: string;
  note: string;
  at?: string;
  /** evidenceKey ("<variantName>/<evidenceName>") → sha256 the verdict was drawn from. */
  evidence: Record<string, string>;
}

type VisualVerdicts = Record<string, VisualVerdictEntry>;

function readVisualVerdicts(): VisualVerdicts {
  try {
    const raw = JSON.parse(readFileSync(VISUAL_VERDICTS, 'utf8')) as { entries?: VisualVerdicts };
    return raw.entries ?? {};
  } catch {
    return {};
  }
}

type VisualStatus = 'reviewed-pass' | 'reviewed-fail' | 'stale' | 'unreviewed';

/** A verdict counts only when every current evidence hash is one it was drawn from. */
function entryVisualStatus(outcome: EntryOutcome, verdicts: VisualVerdicts): { status: VisualStatus; reason?: string } {
  const verdict = verdicts[outcome.entry.definitionRef];
  const evidence = outcome.variants.flatMap((v) => (v.evidence ?? []).map((e) => ({ key: `${v.example} ${v.viewportRef} ${v.styleRef}/${e.name}`, sha256: e.sha256 })));
  if (verdict === undefined) return { status: 'unreviewed' };
  if (evidence.length === 0) return { status: 'stale', reason: 'no evidence was rendered for this run' };
  const stale = evidence.filter((e) => verdicts[outcome.entry.definitionRef]?.evidence?.[e.key] !== e.sha256);
  if (stale.length > 0) {
    return { status: 'stale', reason: `${stale.length}/${evidence.length} evidence images differ from the ones the verdict was drawn from (first: ${stale[0]?.key})` };
  }
  return { status: verdict.decision === 'pass' ? 'reviewed-pass' : 'reviewed-fail' };
}

function writeReports(
  manifest: { libraryVersion: string },
  outcomes: EntryOutcome[],
  verdicts: VisualVerdicts,
  run: {
    wallMs: number; concurrency: number; skipGolden: boolean; strict: boolean; chromePath: string | null;
    /** A --only run: the two summary reports describe the WHOLE library and are not rewritten from a sample. */
    partial: boolean;
    approvedScope: string[]; approvedInManifest: string[]; unapprovedScope: string[];
    perWorker: Map<number, number[]>; peakRss: number; native: NativeWorker; totalFrames: number; totalRenderMs: number;
    tempBytes: number;
  },
): { reviewedPass: number; reviewedFail: number; stale: number; unreviewed: number } {
  const generatedAt = new Date().toISOString();
  const allVariants = outcomes.flatMap((o) => o.variants);
  const compiledVariants = allVariants;
  const passedCompiled = compiledVariants.filter((v) => v.status === 'pass');
  const goldenRendered = compiledVariants.filter((v) => v.goldenStatus === 'rendered').length;
  const visualOf = new Map(outcomes.map((o) => [o.entry.definitionRef, entryVisualStatus(o, verdicts)]));
  const counts = { reviewedPass: 0, reviewedFail: 0, stale: 0, unreviewed: 0 };
  for (const v of visualOf.values()) {
    if (v.status === 'reviewed-pass') counts.reviewedPass++;
    else if (v.status === 'reviewed-fail') counts.reviewedFail++;
    else if (v.status === 'stale') counts.stale++;
    else counts.unreviewed++;
  }

  for (const outcome of outcomes) {
    const visual = visualOf.get(outcome.entry.definitionRef) as { status: VisualStatus; reason?: string };
    const verdict = verdicts[outcome.entry.definitionRef];
    const review = {
      reviewSchema: 'component-library-review@2',
      definitionRef: outcome.entry.definitionRef,
      kind: outcome.entry.kind,
      source: outcome.entry.source,
      matrix: {
        examples: outcome.entry.examples,
        viewports: outcome.entry.viewports,
        unsupportedViewports: outcome.entry.unsupportedViewports ?? [],
        styles: outcome.entry.styles,
      },
      checks: outcome.checks,
      ...(outcome.native !== undefined ? { native: outcome.native } : {}),
      variants: outcome.variants,
      automatedVerdict: outcome.automatedVerdict,
      visualReview: {
        status: visual.status,
        ...(visual.reason ? { reason: visual.reason } : {}),
        ...(verdict !== undefined
          ? { reviewer: verdict.reviewer ?? 'human', actor: verdict.actor ?? null, note: verdict.note, at: verdict.at ?? null }
          : {}),
        noteOnPending: 'unreviewed/stale is NOT a pass: evidence exists (sha256 per image in each variant), nobody has judged THESE pixels. Record a conclusion in component-library/visual-verdicts.json bound to those sha256s.',
      },
    };
    writeFileSync(join(REVIEWS, `${outcome.entry.definitionRef}.json`), `${JSON.stringify(review, null, 2)}\n`);
  }

  // Per-worker warm-up: the first job of each worker pays the font scan.
  const warmups = [...run.perWorker.entries()].map(([workerId, times]) => {
    const first = times[0] ?? 0;
    const rest = times.slice(1).sort((a, b) => a - b);
    const median = rest.length === 0 ? 0 : rest[Math.floor(rest.length / 2)] ?? 0;
    return { workerId, jobs: times.length, firstJobMs: first, medianRestMs: median, warmUpMs: Math.max(0, first - median) };
  });
  const totalWarmUp = warmups.reduce((s, w) => s + w.warmUpMs, 0);

  const e2e = {
    reportSchema: 'component-library-final-e2e@2',
    generatedAt,
    libraryVersion: manifest.libraryVersion,
    command: 'npx tsx scripts/verify-component-library.mts',
    scope: {
      planBaselineComponents: PLAN_BASELINE_COMPONENTS,
      manifestComponents: outcomes.length,
      approvedExtensions: run.approvedScope,
      approvedInManifest: run.approvedInManifest,
      unapprovedExtensions: run.unapprovedScope,
      note: run.unapprovedScope.length > 0
        ? 'scope extensions beyond the plan baseline are flagged until approved (manifest scope.approvedExtensions, or --approve-scope for one run)'
        : 'every component beyond the plan baseline is an approved scope extension',
    },
    matrix: {
      variants: compiledVariants.length,
      passedVariants: passedCompiled.length,
      failedVariants: compiledVariants.length - passedCompiled.length,
      byLane: {
        node: compiledVariants.filter((v) => v.lane === 'node').length,
        freeScene: compiledVariants.filter((v) => v.lane === 'free-scene').length,
        native: compiledVariants.filter((v) => v.lane === 'native').length,
      },
      goldensRendered: goldenRendered,
      goldenPolicy: run.skipGolden
        ? 'skipped by --skip-golden (NOT an acceptance run: a variant passes on compile alone)'
        : 'an evidence set per variant (mid keyframe + 3 key frames + 5-frame motion strip; native: the Go reviewer\'s contact sheet, motion strip and key frames), rendered locally to reports/component-library/ (gitignored); sha256 of every image is persisted in the tracked artifact JSON',
      goldenFailurePolicy: 'a golden that does not render, or a blank keyframe, FAILS the variant',
      unsupportedViewports: outcomes.flatMap((o) => (o.entry.unsupportedViewports ?? []).map((u) => ({ definitionRef: o.entry.definitionRef, ref: u.ref, reason: u.reason }))),
    },
    passRate: {
      variants: `${passedCompiled.length}/${compiledVariants.length}`,
      percent: compiledVariants.length === 0 ? 0 : Math.round((passedCompiled.length / compiledVariants.length) * 1000) / 10,
    },
    visualColumn: {
      ...counts,
      note: 'Machine pass rate is never visual acceptance. An entry is reviewed-pass only when a recorded verdict exists AND every current evidence sha256 matches it; --strict fails the run otherwise.',
    },
    entries: outcomes.map((o) => ({
      definitionRef: o.entry.definitionRef,
      kind: o.entry.kind,
      variants: o.variants.length,
      passed: o.variants.filter((v) => v.status === 'pass').length,
      failed: o.variants.filter((v) => v.status !== 'pass').length,
      automatedVerdict: o.automatedVerdict,
      visualReview: (visualOf.get(o.entry.definitionRef) as { status: VisualStatus }).status,
    })),
    failures: outcomes.flatMap((o) => o.variants
      .filter((v) => v.status !== 'pass')
      .map((v) => ({ definitionRef: o.entry.definitionRef, ...v }))),
  };
  // The two summary reports describe the whole library: a partial run
  // rewrites the selected entries' review files only.
  if (!run.partial) writeFileSync(join(LIB, 'final-e2e-report.json'), `${JSON.stringify(e2e, null, 2)}\n`);

  const allCompileMs = compiledVariants.reduce((sum, v) => sum + (v.compileMs ?? 0), 0);
  // ---- cost classes + product budgets (delivery audit r3, T3-11) ----
  // Three DIFFERENT costs, never one blended number:
  //   1. referenceRender — resvg rasterization of node/free-scene goldens (tooling);
  //   2. previewEvidence — the native reviewer photographing cells in Chrome;
  //   3. fullMP4 — the product path: project → RenderFrames → libx264 → MP4,
  //      measured by the L3 acceptance batch and read from its committed report.
  const nativeCells = compiledVariants.filter((v) => v.lane === 'native' && v.goldenStatus === 'rendered');
  const evidenceMsTotal = nativeCells.reduce((sum, v) => sum + (v.evidenceMs ?? 0), 0);
  const previewImages = nativeCells.length * 5;
  const referenceMsPerFrame = run.totalFrames === 0 ? null : Math.round((run.totalRenderMs / run.totalFrames) * 10) / 10;
  const previewMsPerImage = previewImages === 0 ? null : Math.round((evidenceMsTotal / previewImages) * 10) / 10;
  let fullMP4: Record<string, unknown>;
  try {
    const l3 = JSON.parse(readFileSync(join(REPO, 'example', 'internal', 'video', 'testdata', 'l3-full-report.json'), 'utf8')) as {
      run_id?: string;
      cases?: { case_id?: string; status?: string; duration_frames_planned?: number; render_ms?: number; total_ms?: number; render_ms_per_frame?: number; spec?: { width?: number; height?: number; fps?: number } }[];
    };
    const cases = (l3.cases ?? []).filter((c) => c.status === 'pass'
      && typeof c.render_ms === 'number' && typeof c.duration_frames_planned === 'number' && c.duration_frames_planned > 0);
    const frames = cases.reduce((sum, c) => sum + (c.duration_frames_planned ?? 0), 0);
    const renderMs = cases.reduce((sum, c) => sum + (c.render_ms ?? 0), 0);
    const totalMs = cases.reduce((sum, c) => sum + (c.total_ms ?? 0), 0);
    fullMP4 = cases.length === 0
      ? { lane: 'full product render (Chrome capture + libx264 encode + mux)', measured: false, reason: 'the L3 report carries no passed cases' }
      : {
        lane: 'full product render (Chrome capture + libx264 encode + mux)',
        measured: true,
        source: 'example/internal/video/testdata/l3-full-report.json',
        runId: l3.run_id ?? '',
        cases: cases.map((c) => ({
          caseId: c.case_id ?? '',
          frames: c.duration_frames_planned,
          renderMs: c.render_ms,
          msPerFrame: c.render_ms_per_frame ?? null,
          totalMs: c.total_ms ?? null,
          geometry: c.spec ? `${c.spec.width}x${c.spec.height}@${c.spec.fps}` : null,
        })),
        frames,
        renderMs,
        totalMs,
        msPerFrame: Math.round((renderMs / frames) * 10) / 10,
      };
  } catch (e) {
    fullMP4 = {
      lane: 'full product render (Chrome capture + libx264 encode + mux)',
      measured: false,
      reason: `l3-full-report.json unreadable in the sibling checkout (${(e as Error).message})`,
    };
  }
  // Static-subtree cache A/B: the SAME text-heavy document captured with the
  // cache on and off through the Go projector/browser (cmd/app/cachecost).
  // Measured only on runs with a Chrome path; a skip is recorded, never guessed.
  let staticCache: Record<string, unknown>;
  try {
    if (run.partial) throw new Error('partial run: the performance report is not rewritten');
    if (!run.chromePath) throw new Error('no Chrome path configured for this run');
    const raw = execFileSync('go', ['run', '-tags', 'capx', './cmd/app/cachecost'], {
      cwd: EXAMPLE_DIR,
      env: { ...process.env, CAPX_CHROME_PATH: run.chromePath, CAPX_FFMPEG_PATH: process.env.CAPX_FFMPEG_PATH ?? '' },
      timeout: 600_000,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    const line = raw.trim().split('\n').pop() ?? '{}';
    const parsed = JSON.parse(line) as { available?: boolean; reason?: string; [k: string]: unknown };
    if (!parsed.available) throw new Error(parsed.reason ?? 'cachecost unavailable');
    staticCache = { lane: 'static-subtree cache A/B (same document, 30 frames per mode, best of 2)', measured: true, ...parsed };
  } catch (e) {
    staticCache = {
      lane: 'static-subtree cache A/B (same document, 30 frames per mode, best of 2)',
      measured: false,
      reason: (e as Error).message,
    };
  }
  const budgets = {
    note: 'Explicit thresholds on THIS reference machine (Windows, headless Chrome, libx264 CRF18). The product budget is the full-MP4 number; reference rendering and preview evidence are tooling lanes with their own caps. A crossed budget fails the performance gate, not the machine matrix.',
    referenceRenderMsPerFrame: { limit: 3000, observed: referenceMsPerFrame, passed: referenceMsPerFrame === null ? null : referenceMsPerFrame <= 3000 },
    previewEvidenceMsPerImage: { limit: 2000, observed: previewMsPerImage, passed: previewMsPerImage === null ? null : previewMsPerImage <= 2000 },
    fullMP4MsPerFrame: {
      limit: 250,
      observed: (fullMP4 as { msPerFrame?: number }).msPerFrame ?? null,
      passed: (fullMP4 as { measured?: boolean; msPerFrame?: number }).measured === true
        ? ((fullMP4 as { msPerFrame?: number }).msPerFrame as number) <= 250
        : null,
    },
  };
  const perf = {
    reportSchema: 'component-library-final-performance@3',
    generatedAt,
    concurrency: run.concurrency,
    wallMs: run.wallMs,
    totals: {
      variants: compiledVariants.length,
      compileMs: allCompileMs,
      goldensRendered: goldenRendered,
      framesRendered: run.totalFrames,
      nativeEvidenceImages: compiledVariants.filter((v) => v.lane === 'native' && v.goldenStatus === 'rendered').length * 5,
      renderMs: run.totalRenderMs,
    },
    throughput: {
      framesPerSecond: run.totalRenderMs === 0 ? 0 : Math.round((run.totalFrames / (run.totalRenderMs / 1000)) * 10) / 10,
      variantsPerMinute: run.wallMs === 0 ? 0 : Math.round((compiledVariants.length / (run.wallMs / 60000)) * 10) / 10,
      note: 'frames/sec counts the REFERENCE renderer (resvg) only. The three cost classes are split under costs: referenceRender, previewEvidence (native Chrome capture) and fullMP4 (the product path, read from the L3 acceptance report).',
    },
    costs: {
      referenceRender: {
        lane: 'node/free-scene golden rasterization (resvg, no browser)',
        frames: run.totalFrames,
        ms: run.totalRenderMs,
        msPerFrame: referenceMsPerFrame,
      },
      previewEvidence: {
        lane: 'native evidence capture (GoReviewer through headless Chrome: contact sheet, motion strip, key frames)',
        cells: nativeCells.length,
        images: previewImages,
        ms: evidenceMsTotal,
        msPerImage: previewMsPerImage,
      },
      fullMP4,
      staticCache,
    },
    budgets,
    memory: {
      peakRssBytes: run.peakRss,
      nativeWorkerPeakBytes: run.native.peakMemoryBytes,
      note: 'peak resident set reported by the node/free-scene worker processes (process.memoryUsage().rss after each job) and the native Go worker (runtime MemStats.Sys).',
    },
    tempDisk: {
      bytesWritten: run.tempBytes,
      note: 'bytes written by this run: tracked artifact JSON under component-library/artifacts + local evidence under reports/.',
    },
    cache: {
      workerWarmUpMs: totalWarmUp,
      perWorker: warmups,
      note: 'each persistent worker pays the font-scan warm-up once (first job minus the median of its later jobs); a per-job spawn would pay it per variant.',
    },
    nativeWorker: { jobs: run.native.jobs, chrome: run.chromePath },
    byVariant: outcomes.flatMap((o) => o.variants.map((v) => ({
      definitionRef: o.entry.definitionRef,
      lane: v.lane,
      example: v.example,
      viewportRef: v.viewportRef,
      styleRef: v.styleRef,
      compileMs: v.compileMs ?? 0,
      goldenStatus: v.goldenStatus ?? 'unknown',
      pixelChecks: v.pixelChecks ?? null,
    }))),
    slowest: outcomes.flatMap((o) => o.variants
      .map((v) => ({ definitionRef: o.entry.definitionRef, name: `${v.example} ${v.viewportRef} ${v.styleRef}`, compileMs: v.compileMs ?? 0 })))
      .sort((a, b) => b.compileMs - a.compileMs)
      .slice(0, 10),
    env: {
      node: process.version,
      platform: `${process.platform} ${process.arch}`,
      concurrency: run.concurrency,
      fonts: 'resvg system fonts — the same default set the measurement provider uses on this machine (docs/fonts.md owns the determinism boundary)',
    },
  };
  if (!run.partial) writeFileSync(join(LIB, 'final-performance-report.json'), `${JSON.stringify(perf, null, 2)}\n`);
  return counts;
}

// Dispatch LAST so every definition above is initialized before either lane
// runs (the child lanes are this same file re-invoked with --worker / --compile-one).
if (process.argv[2] === '--worker') {
  await runWorker();
} else if (process.argv[2] === '--compile-one') {
  await runCompileOne();
} else {
  await main(process.argv.slice(2));
}
