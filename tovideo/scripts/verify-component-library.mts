/**
 * Component library acceptance matrix (delivery audit 2026-12-04, P1-11 fix).
 *
 *   npx tsx scripts/verify-component-library.mts [--only <ref-substring>]...
 *                                               [--concurrency <n>] [--skip-golden]
 *
 * The previous verifier proved only that each manifest entry EXISTED and that
 * ONE default example compiled at ONE viewport in ONE style — and that a
 * version-REWRITTEN source compiled, which proves the rewrite, not the source.
 * This verifier walks the whole declared matrix and leaves evidence behind:
 *
 *   1. every node source compiles AS-IS: its definitionRef must be
 *      name@version, must match the registry version AND the manifest pin
 *      (no runtime rewrite — audit P1-11 finding on `hero-title@`);
 *   2. every declared example (default + long-text) x every declared viewport
 *      x every declared style is compiled through the REAL lane
 *      (compileComponent) for node and free-scene entries;
 *   3. each compiled variant persists its machine products (manifest, bundle,
 *      assets, review, all identity hashes) to
 *      component-library/artifacts/<definitionRef>/<viewport>-<style>[-long].json
 *      — tracked in git, JSON text only;
 *   4. each compiled variant renders ONE golden keyframe with the reference
 *      renderer (node-compiler/renderer) into
 *      reports/component-library/<definitionRef>/<viewport>-<style>[-long].png
 *      — LOCAL ONLY (reports/ is gitignored): pixels are review material,
 *      never committed binaries;
 *   5. native entries stay on the declared contract: their real compile and
 *      lowering live in the Go host (example/internal/video/app/template +
 *      example/internal/video/adapters/tovideo/compileNative). The boundary
 *      this script asserts from the Node side is that every declared
 *      templateKey EXISTS among the Go builtin template registrations —
 *      read from those files, not from a hand-copied list — and that each
 *      example's native inputs document matches the contract
 *      (kind/templateKey/card.role/fps);
 *   6. per-entry review files land in component-library/reviews/<definitionRef>.json
 *      recording the matrix outcome; humanVisualCheck is honestly "pending":
 *      the goldens exist, no human has judged them — pending is NOT a pass;
 *   7. summary reports land as component-library/final-e2e-report.json
 *      (matrix pass rate; visual column honestly pending) and
 *      component-library/final-performance-report.json (real per-variant
 *      timings collected during this run).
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
 *     covers portrait and `<stem>.<viewportRef>.json` covers landscape.
 */
import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { createInterface } from 'node:readline';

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
const GO_TEMPLATE_DIR = join(REPO, 'example', 'internal', 'video', 'app', 'template');
const NON_GOALS = new Set(['video-frame-sampling', 'video-playback']);
const FPS = 30;
const REF_PATTERN = /^([^@]+)@(.+)$/u;
/** A single variant compile may not hold a worker longer than this. */
const JOB_WATCHDOG_MS = 420_000;

// ---------------------------------------------------------------------------
// child lanes (this file re-invoked with --worker / --compile-one)
// ---------------------------------------------------------------------------

interface CompileJob {
  sourceFile: string;
  styleFile: string;
  viewport: { width: number; height: number };
  fps: number;
  golden: boolean;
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
  golden?: {
    status: 'rendered' | 'failed';
    frame?: number | null;
    pngBase64?: string;
    pngBytes?: number;
    renderMs?: number;
    message?: string;
  };
}

/** Compiles one source AS-IS and renders its golden frame. */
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
    };
    if (job.golden) {
      try {
        result.golden = await renderGolden(compiled, sourceRaw, job);
      } catch (error) {
        result.golden = { status: 'failed', message: String((error as Error).message).slice(0, 300) };
      }
    }
    return result;
  } catch (error) {
    const code = (error as { code?: string }).code ?? 'COMPILE_FAILED';
    return { ok: false, code, message: String((error as Error).message).slice(0, 400) };
  }
}

/**
 * One golden keyframe per variant. Node bundles go through the reference
 * renderer (the module render.ts itself uses). Free-scene bundles ARE a
 * frozen SVG: the freeze lane is re-run deterministically for the pixels and
 * its bundleHash is asserted equal to the compiled artifact's, so the golden
 * cannot drift from the persisted machine product.
 */
async function renderGolden(
  compiled: { bundleHash: string; bundleText: string },
  sourceRaw: { kind: string; inputs: Record<string, unknown>; workspaceId: string },
  job: CompileJob,
): Promise<NonNullable<CompileResult['golden']> & { status: 'rendered' }> {
  const t0 = Date.now();
  let svg: string;
  let frame: number | null = null;
  if (sourceRaw.kind === 'free-scene') {
    const { freezeScene } = await import('free-scene');
    const frozen = await freezeScene({
      svg: String(sourceRaw.inputs.svg),
      name: String(sourceRaw.inputs.name),
      viewport: { width: job.viewport.width, height: job.viewport.height },
      frameRate: { numerator: job.fps, denominator: 1 },
      ...(typeof sourceRaw.inputs.frameCount === 'number' ? { frameCount: sourceRaw.inputs.frameCount } : {}),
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
    svg = frozen.scene.svg;
  } else {
    const { renderBundleToSvg } = await import('../node-compiler/renderer/svg.js');
    const bundle = JSON.parse(compiled.bundleText) as Parameters<typeof renderBundleToSvg>[0];
    const lastFrame = Math.max(0, bundle.artifact.temporal.frameCount - 1);
    frame = Math.min(lastFrame, Math.floor(bundle.artifact.temporal.frameCount / 2));
    svg = renderBundleToSvg(bundle, frame);
  }
  const { rasterizeSvg } = await import('../node-compiler/renderer/raster.js');
  const png = rasterizeSvg(svg);
  return {
    status: 'rendered',
    frame,
    pngBase64: png.png.toString('base64'),
    pngBytes: png.png.length,
    renderMs: Date.now() - t0,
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
  const result = await handleJob(job);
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
  styles: string[];
  capabilities: string[];
  publicEvents: string[];
  examples: string[];
}

interface VariantRecord {
  example: string;
  viewportRef: string;
  styleRef: string;
  status: 'pass' | 'fail';
  bundleHash?: string;
  compileMs?: number;
  artifactPath?: string;
  goldenPath?: string;
  goldenStatus?: string;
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

async function main(argv: string[]): Promise<void> {
  const { values } = parseArgs({
    options: {
      only: { type: 'string', multiple: true },
      concurrency: { type: 'string', default: '6' },
      'skip-golden': { type: 'boolean', default: false },
    },
    args: argv,
  });
  const only = values.only ?? [];
  const concurrency = Math.max(1, Math.min(12, Number(values.concurrency ?? 6) || 6));
  const skipGolden = values['skip-golden'] === true;

  const manifest = JSON.parse(await readFile(join(LIB, 'manifest.json'), 'utf8')) as {
    libraryVersion: string;
    strictTotality: boolean;
    styles: { ref: string; file: string }[];
    viewports: { ref: string; width: number; height: number }[];
    components: ManifestEntry[];
  };
  const components = manifest.components ?? [];
  console.log(`component library acceptance matrix: ${components.length} entries, strictTotality=${manifest.strictTotality}, workers=${concurrency}, golden=${skipGolden ? 'skipped' : 'rendered locally to reports/'}`);

  if (components.length !== 20) {
    globalFailures++;
    console.error(`  FAIL expected exactly 20 entries, manifest carries ${components.length}`);
  }

  // Fresh evidence only: artifacts/, reviews/, the golden output and the two
  // summary reports are this script's products — a run must never mix with,
  // nor leave behind, a stale previous one (a killed run used to leave a
  // green-looking e2e report on disk).
  rmSync(ARTIFACTS, { recursive: true, force: true });
  rmSync(REVIEWS, { recursive: true, force: true });
  rmSync(REPORTS, { recursive: true, force: true });
  rmSync(join(LIB, 'final-e2e-report.json'), { force: true });
  rmSync(join(LIB, 'final-performance-report.json'), { force: true });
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
      }
    } catch (e) {
      globalFailures++;
      console.error(`  FAIL style ${style.ref}: unreadable (${(e as Error).message})`);
    }
  }

  const goTemplates = goTemplateKeys();
  console.log(`  ok   Go builtin template registrations: ${[...goTemplates].sort().join(', ')}`);

  const registry = buildRegistry();
  const selected = components.filter((entry) =>
    only.length === 0 || only.some((needle) => entry.definitionRef.includes(needle) || entry.source.includes(needle)));

  const outcomes: EntryOutcome[] = [];
  const wallStart = Date.now();

  for (const entry of selected) {
    const fail = makeFail();
    const outcome: EntryOutcome = { entry, variants: [], checks: {}, automatedVerdict: 'fail' };
    outcomes.push(outcome);
    const label = entry.definitionRef;
    console.log(`\n[${label}] kind=${entry.kind} source=${entry.source}`);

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

      if (entry.kind === 'native') {
        await verifyNative(entry, outcome, fail, goTemplates);
      } else {
        await verifyCompiled(entry, outcome, fail, registry, viewportTable, styleTable, { concurrency, skipGolden });
      }
    } catch (e) {
      fail(`${label}: ${(e as Error).message}`);
    }

    outcome.automatedVerdict = fail.count === 0 && outcome.variants.length > 0 ? 'pass' : 'fail';
    const passed = outcome.variants.filter((v) => v.status === 'pass').length;
    const lane = entry.kind === 'native' ? ' (native contract; the real compile is the Go lane)' : '';
    console.log(`  -> ${label}: ${passed}/${outcome.variants.length} variants pass, automated verdict=${outcome.automatedVerdict}${lane}`);
  }

  const wallMs = Date.now() - wallStart;
  writeReports(manifest, outcomes, { wallMs, concurrency, skipGolden });

  const allVariants = outcomes.flatMap((o) => o.variants);
  const totalCompiled = allVariants.filter((v) => v.viewportRef !== '(go-lane)');
  const passedCompiled = totalCompiled.filter((v) => v.status === 'pass');
  console.log(`\nmatrix summary: ${passedCompiled.length}/${totalCompiled.length} compiled variants pass, ${allVariants.filter((v) => v.viewportRef === '(go-lane)').length} native contract checks, wall=${(wallMs / 1000).toFixed(1)}s, reports: component-library/final-e2e-report.json + final-performance-report.json`);

  if (globalFailures > 0) {
    console.error(`\nVERIFY FAILED: ${globalFailures} failure(s)`);
    process.exit(1);
  }
  console.log('\nVERIFY OK');
}

async function verifyNative(
  entry: ManifestEntry,
  outcome: EntryOutcome,
  fail: FailReporter,
  goTemplates: Set<string>,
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
  console.log(`  ok   ${label} (native, template ${entry.templateKey}) — Go template registered, ${examplesChecked.length} example(s) contract-checked. Boundary: real compile/lowering runs in the Go host (template.Apply); pixels are that lane's evidence.`);
  outcome.variants.push(...examplesChecked.map((example) => ({
    example,
    viewportRef: '(go-lane)',
    styleRef: '(go-lane)',
    status: 'pass' as const,
  })));
}

async function verifyCompiled(
  entry: ManifestEntry,
  outcome: EntryOutcome,
  fail: FailReporter,
  registry: ReturnType<typeof buildRegistry>,
  viewportTable: Map<string, { ref: string; width: number; height: number }>,
  styleTable: Map<string, string>,
  opts: { concurrency: number; skipGolden: boolean },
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
      status: result.ok === true ? 'pass' : 'fail',
    };

    if (result.ok !== true) {
      record.error = `${result.code}: ${result.message}`;
      outcome.variants.push(record);
      fail(`${label} ${name}: ${record.error}`);
      done++;
      console.log(`  (${done}/${jobs.length}) ${name} FAIL`);
      return;
    }

    record.bundleHash = result.bundleHash;
    record.compileMs = result.compileMs;

    const golden: Record<string, unknown> = {};
    if (opts.skipGolden) {
      record.goldenStatus = 'skipped';
      golden.status = 'skipped';
    } else if (result.golden?.status === 'rendered') {
      const png = Buffer.from(result.golden.pngBase64 ?? '', 'base64');
      writeFileSync(join(goldenDir, `${name}.png`), png);
      record.goldenPath = `reports/component-library/${label}/${name}.png`;
      record.goldenStatus = 'rendered';
      golden.status = 'rendered';
      golden.path = record.goldenPath;
      golden.frame = result.golden.frame;
      golden.bytes = result.golden.pngBytes;
      golden.pngSha256 = createHash('sha256').update(png).digest('hex');
      golden.renderMs = result.golden.renderMs;
    } else {
      record.goldenStatus = `failed: ${result.golden?.message ?? 'unknown'}`;
      golden.status = record.goldenStatus;
    }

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
    outcome.variants.push(record);

    done++;
    const goldenNote = opts.skipGolden
      ? ' golden=skipped'
      : record.goldenStatus === 'rendered'
        ? ` golden=${((result.golden?.renderMs ?? 0) / 1000).toFixed(1)}s`
        : ` golden=${record.goldenStatus}`;
    console.log(`  (${done}/${jobs.length}) ${name} OK compile=${((result.compileMs ?? 0) / 1000).toFixed(1)}s${goldenNote} bundleHash=${(result.bundleHash ?? '').slice(0, 8)}…`);
  }

  // Persistent worker pool over a shared cursor: each worker owns one child
  // process (one in-flight job at a time) and survives many jobs, so the
  // font-scan warm-up is paid once per worker instead of once per variant.
  // A crashed worker costs its in-flight variant's evidence, never the run.
  function jobPayload(job: Job): CompileJob {
    return {
      sourceFile: join(LIB, job.sourceFile),
      styleFile: join(LIB, job.styleFile),
      viewport: { width: job.viewport.width, height: job.viewport.height },
      fps: FPS,
      golden: !opts.skipGolden,
    };
  }
  const workerCount = Math.max(1, Math.min(opts.concurrency, jobs.length));
  async function workerLoop(): Promise<void> {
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
      let pending: { job: Job; resolve: (r: CompileResult) => void } | null = null;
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
          const outcome = await new Promise<CompileResult>((resolve) => {
            pending = { job, resolve };
            const timer = setTimeout(() => {
              killed = true;
              try { child.kill(); } catch { /* already gone */ }
            }, JOB_WATCHDOG_MS);
            if (typeof timer.unref === 'function') timer.unref();
            pending.resolve = (r: CompileResult) => {
              clearTimeout(timer);
              resolve(r);
            };
            child.stdin?.write(`${JSON.stringify(jobPayload(job))}\n`);
          });
          await onResult(job, outcome);
          if (outcome.crashed === true) break;
        }
        if (!killed && child.stdin?.writable) child.stdin.end();
      })();
    });
  }
  await Promise.all(Array.from({ length: workerCount }, workerLoop));

  const failedVariants = outcome.variants.filter((v) => v.status !== 'pass');
  if (failedVariants.length > 0 || outcome.variants.length !== jobs.length) {
    fail(`${label}: ${failedVariants.length}/${jobs.length} matrix variants failed`);
    return;
  }
  console.log(`  ok   ${label}: ${outcome.variants.length} variants compiled AS-IS (definitionRef ${sourceRaw.definitionRef} honoured, no rewrite)`);
}

function writeReports(
  manifest: { libraryVersion: string },
  outcomes: EntryOutcome[],
  run: { wallMs: number; concurrency: number; skipGolden: boolean },
): void {
  const generatedAt = new Date().toISOString();
  const allVariants = outcomes.flatMap((o) => o.variants);
  const compiledVariants = allVariants.filter((v) => v.viewportRef !== '(go-lane)');
  const nativeChecks = allVariants.filter((v) => v.viewportRef === '(go-lane)');
  const passedCompiled = compiledVariants.filter((v) => v.status === 'pass');
  const goldenRendered = compiledVariants.filter((v) => v.goldenStatus === 'rendered').length;

  for (const outcome of outcomes) {
    const review = {
      reviewSchema: 'component-library-review@1',
      definitionRef: outcome.entry.definitionRef,
      kind: outcome.entry.kind,
      source: outcome.entry.source,
      matrix: {
        examples: outcome.entry.examples,
        viewports: outcome.entry.kind === 'native' ? ['(go-lane)'] : outcome.entry.viewports,
        styles: outcome.entry.kind === 'native' ? ['(go-lane)'] : outcome.entry.styles,
      },
      checks: outcome.checks,
      ...(outcome.native !== undefined ? { native: outcome.native } : {}),
      variants: outcome.variants,
      automatedVerdict: outcome.automatedVerdict,
      humanVisualCheck: {
        status: 'pending',
        goldenDir: outcome.entry.kind === 'native' ? null : `reports/component-library/${outcome.entry.definitionRef}/`,
        note: 'Honest pending, not a pass: the machine matrix is recorded above, the golden keyframes exist locally under reports/ (gitignored), and NO human or agent has judged the pixels yet. Visual acceptance is a separate, unclaimed step.',
      },
    };
    writeFileSync(join(REVIEWS, `${outcome.entry.definitionRef}.json`), `${JSON.stringify(review, null, 2)}\n`);
  }

  const e2e = {
    reportSchema: 'component-library-final-e2e@1',
    generatedAt,
    libraryVersion: manifest.libraryVersion,
    command: 'npx tsx scripts/verify-component-library.mts',
    scope: 'component-library acceptance matrix (delivery audit P1-11): declared examples x viewports x styles, compiled AS-IS through the real lane; native entries contract-checked against the Go template directory',
    entries: {
      total: outcomes.length,
      node: outcomes.filter((o) => o.entry.kind === 'node').length,
      freeScene: outcomes.filter((o) => o.entry.kind === 'free-scene').length,
      native: outcomes.filter((o) => o.entry.kind === 'native').length,
    },
    matrix: {
      compiledVariants: compiledVariants.length,
      passedCompiledVariants: passedCompiled.length,
      failedCompiledVariants: compiledVariants.length - passedCompiled.length,
      nativeContractChecks: nativeChecks.length,
      goldenKeyframesRendered: goldenRendered,
      goldenPolicy: run.skipGolden
        ? 'skipped by --skip-golden'
        : 'one keyframe per compiled variant, rendered locally to reports/component-library/ (gitignored, NOT committed)',
    },
    passRate: {
      compiled: `${passedCompiled.length}/${compiledVariants.length}`,
      percent: compiledVariants.length === 0 ? 0 : Math.round((passedCompiled.length / compiledVariants.length) * 1000) / 10,
    },
    visualColumn: {
      status: 'pending',
      note: 'Every entry is honestly pending: no human/agent has reviewed the golden keyframes. This column does NOT inherit the machine pass rate.',
    },
    entries: outcomes.map((o) => ({
      definitionRef: o.entry.definitionRef,
      kind: o.entry.kind,
      variants: o.variants.length,
      passed: o.variants.filter((v) => v.status === 'pass').length,
      failed: o.variants.filter((v) => v.status !== 'pass').length,
      automatedVerdict: o.automatedVerdict,
      humanVisualCheck: 'pending',
    })),
    failures: outcomes.flatMap((o) => o.variants
      .filter((v) => v.status !== 'pass')
      .map((v) => ({ definitionRef: o.entry.definitionRef, ...v }))),
  };
  writeFileSync(join(LIB, 'final-e2e-report.json'), `${JSON.stringify(e2e, null, 2)}\n`);

  const perf = {
    reportSchema: 'component-library-final-performance@1',
    generatedAt,
    concurrency: run.concurrency,
    wallMs: run.wallMs,
    totals: {
      variants: compiledVariants.length,
      compileMs: compiledVariants.reduce((sum, v) => sum + (v.compileMs ?? 0), 0),
      goldenKeyframesRendered: goldenRendered,
    },
    byVariant: outcomes.flatMap((o) => o.variants
      .filter((v) => v.viewportRef !== '(go-lane)')
      .map((v) => ({
        definitionRef: o.entry.definitionRef,
        example: v.example,
        viewportRef: v.viewportRef,
        styleRef: v.styleRef,
        compileMs: v.compileMs ?? 0,
        goldenStatus: v.goldenStatus ?? 'unknown',
      }))),
    slowest: outcomes.flatMap((o) => o.variants
      .filter((v) => v.viewportRef !== '(go-lane)')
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
  writeFileSync(join(LIB, 'final-performance-report.json'), `${JSON.stringify(perf, null, 2)}\n`);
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
