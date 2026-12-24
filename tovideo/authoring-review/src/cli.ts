import { existsSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

import { createNodeCompiler } from 'semantic-node-compiler';
import type { NodeCompiler, NodeContext, NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { createResvgMeasurementProvider } from 'measurement-resvg';

import { reviewIntent } from './review.js';
import type { MeasurementMode, SafeZone } from './types.js';

interface CliOptions {
  intentPath: string;
  outDir: string;
  safeZone: SafeZone;
  measurement: MeasurementMode;
  viewport?: { width: number; height: number };
  columns?: number;
  /** `open` composes the in-repo open vocabulary packs (editorial + explainer). */
  packs: 'none' | 'open';
  packManifest?: string;
}

const USAGE = [
  'Usage: npm run review -- --intent <file.json> [--out <dir>] [--safe-zone none|tiktok] [--measurement resvg|fake] [--viewport WxH] [--columns N] [--packs open] [--pack-manifest <file.json>]',
  '',
  'The intent file is either { "intent": {...}, "context": {...} } or a bare intent.',
  'Default out: out. Default safe zone: none. Default measurement: resvg. Default contact-sheet columns: 3.',
  '--packs open composes the in-repo editorial-diagram-pack and explainer-pack; --pack-manifest loads the packs named by a pack manifest (e.g. artifacts/pack-manifest.json).',
  'Exit code: 0 for PASS or WARN, 1 for FAIL or invalid arguments.',
].join('\n');

function fail(message: string): never {
  console.error(message);
  console.error('');
  console.error(USAGE);
  process.exit(1);
}

function parseViewport(value: string): { width: number; height: number } {
  const match = /^(\d+)x(\d+)$/u.exec(value.trim());
  if (match === null) fail(`Invalid --viewport "${value}". Expected WIDTHxHEIGHT, for example 960x540.`);
  const width = Number.parseInt(match[1] as string, 10);
  const height = Number.parseInt(match[2] as string, 10);
  if (width <= 0 || height <= 0) fail('Viewport width and height must be positive integers.');
  if (width > 4096 || height > 4096) fail('Viewport width and height must not exceed 4096.');
  return { width, height };
}

function parseArgs(argv: readonly string[]): CliOptions {
  let intentPath: string | undefined;
  let outDir = 'out';
  let safeZone: SafeZone = 'none';
  let measurement: MeasurementMode = 'resvg';
  let viewport: { width: number; height: number } | undefined;
  let columns: number | undefined;
  let packs: 'none' | 'open' = 'none';
  let packManifest: string | undefined;

  for (let index = 0; index < argv.length; index += 1) {
    const argument = argv[index];
    if (argument === '--help' || argument === '-h') {
      console.log(USAGE);
      process.exit(0);
    }
    if (argument === '--intent' || argument === '-i') {
      const value = argv[index + 1];
      if (value === undefined) fail('Missing value for --intent.');
      intentPath = value;
      index += 1;
      continue;
    }
    if (argument === '--out' || argument === '-o') {
      const value = argv[index + 1];
      if (value === undefined) fail('Missing value for --out.');
      outDir = value;
      index += 1;
      continue;
    }
    if (argument === '--safe-zone') {
      const value = argv[index + 1];
      if (value !== 'none' && value !== 'tiktok') fail(`Invalid --safe-zone "${String(value)}".`);
      safeZone = value;
      index += 1;
      continue;
    }
    if (argument === '--measurement') {
      const value = argv[index + 1];
      if (value !== 'fake' && value !== 'resvg') fail(`Invalid --measurement "${String(value)}".`);
      measurement = value;
      index += 1;
      continue;
    }
    if (argument === '--viewport') {
      const value = argv[index + 1];
      if (value === undefined) fail('Missing value for --viewport.');
      viewport = parseViewport(value);
      index += 1;
      continue;
    }
    if (argument === '--columns') {
      const value = argv[index + 1];
      if (value === undefined) fail('Missing value for --columns.');
      const parsed = Number.parseInt(value, 10);
      if (!/^\d+$/u.test(value.trim()) || parsed < 1) {
        fail(`Invalid --columns "${value}". Expected a positive integer.`);
      }
      columns = parsed;
      index += 1;
      continue;
    }
    if (argument === '--packs') {
      const value = argv[index + 1];
      if (value !== 'none' && value !== 'open') fail(`Invalid --packs "${String(value)}". Expected none or open.`);
      packs = value;
      index += 1;
      continue;
    }
    if (argument === '--pack-manifest') {
      const value = argv[index + 1];
      if (value === undefined) fail('Missing value for --pack-manifest.');
      packManifest = value;
      index += 1;
      continue;
    }
    fail(`Unknown argument "${String(argument)}".`);
  }

  if (intentPath === undefined) fail('Missing required --intent <file.json>.');
  if (packManifest !== undefined && packs !== 'none') {
    fail('Pass either --packs or --pack-manifest, not both.');
  }
  const options: CliOptions = { intentPath, outDir, safeZone, measurement, packs };
  if (viewport !== undefined) options.viewport = viewport;
  if (columns !== undefined) options.columns = columns;
  if (packManifest !== undefined) options.packManifest = packManifest;
  return options;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function readIntentDocument(document: unknown): { intent: NodeIntent; context: Partial<NodeContext> | undefined } {
  if (!isRecord(document)) fail('The intent file must contain a JSON object.');

  if (isRecord(document.intent)) {
    const context = isRecord(document.context) ? (document.context as Partial<NodeContext>) : undefined;
    return { intent: document.intent as unknown as NodeIntent, context };
  }
  return { intent: document as unknown as NodeIntent, context: undefined };
}

interface PackCompilerBuild {
  compiler: NodeCompiler;
  algorithmSetVersion: string;
}

function measurementProvider(mode: MeasurementMode) {
  return mode === 'resvg' ? createResvgMeasurementProvider() : createFakeMeasurementProvider();
}

function isPackObject(value: unknown): value is { manifest: Record<string, unknown>; register: (context: unknown) => void } {
  return isRecord(value) && typeof value.register === 'function' && isRecord(value.manifest);
}

async function loadPackManifestPacks(manifestPath: string): Promise<unknown[]> {
  let text: string;
  try {
    text = await readFile(resolve(manifestPath), 'utf8');
  } catch (error) {
    fail(`Cannot read pack manifest "${manifestPath}": ${error instanceof Error ? error.message : String(error)}`);
  }
  let manifest: unknown;
  try {
    manifest = JSON.parse(text) as unknown;
  } catch (error) {
    fail(`Invalid JSON in pack manifest "${manifestPath}": ${error instanceof Error ? error.message : String(error)}`);
  }
  if (!isRecord(manifest) || manifest.manifestVersion !== '1' || !Array.isArray(manifest.packs) || manifest.packs.length === 0) {
    fail(`Pack manifest "${manifestPath}" is not a pack manifest (expected manifestVersion "1" with a non-empty packs list).`);
  }
  const manifestDir = dirname(resolve(manifestPath));
  const rootDir = resolve(manifestDir, '..');
  const packs: unknown[] = [];
  for (const row of manifest.packs) {
    if (!isRecord(row) || typeof row.entry !== 'string') {
      fail(`Pack manifest "${manifestPath}" has a pack entry without an entry path.`);
    }
    const entryCandidate = resolve(manifestDir, row.entry);
    const entryPath = existsSync(entryCandidate) ? entryCandidate : resolve(rootDir, row.entry);
    let module: Record<string, unknown>;
    try {
      module = await import(pathToFileURL(entryPath).href) as Record<string, unknown>;
    } catch (error) {
      fail(`Cannot import pack entry "${row.entry}": ${error instanceof Error ? error.message : String(error)}`);
    }
    const factory = isRecord(row.factory) ? row.factory : undefined;
    let pack: unknown;
    if (factory !== undefined && typeof factory.name === 'string') {
      const create = module[factory.name];
      if (typeof create !== 'function') fail(`Pack entry "${row.entry}" does not export ${factory.name}().`);
      const pilot = (create as (options: Record<string, unknown>) => unknown)(isRecord(factory.options) ? factory.options : {});
      pack = isRecord(pilot) ? pilot.pack : undefined;
    } else {
      const exportName = row.exportName;
      pack = typeof exportName === 'string' ? module[exportName] : undefined;
    }
    if (!isPackObject(pack)) {
      fail(`Pack entry "${row.entry}" does not export a pack object (exportName "${String(row.exportName)}").`);
    }
    packs.push(pack);
  }
  return packs;
}

/** Builds the pack-aware compiler requested by --packs / --pack-manifest. */
async function buildPackCompiler(options: CliOptions): Promise<PackCompilerBuild | undefined> {
  if (options.packs === 'none' && options.packManifest === undefined) return undefined;
  let sdk: typeof import('node-pack-sdk');
  let testing: typeof import('node-pack-sdk/testing');
  try {
    sdk = await import('node-pack-sdk');
    testing = await import('node-pack-sdk/testing');
  } catch (error) {
    fail(`Pack support needs node-pack-sdk (build it with: cd node-pack-sdk && npm run build): ${error instanceof Error ? error.message : String(error)}`);
  }
  let packs: unknown[];
  if (options.packManifest !== undefined) {
    packs = await loadPackManifestPacks(options.packManifest);
  } else {
    try {
      const [editorial, explainer] = await Promise.all([
        import('editorial-diagram-pack'),
        import('explainer-pack'),
      ]);
      packs = [editorial.editorialDiagramPack, explainer.explainerPack];
    } catch (error) {
      fail(`Cannot load the open packs (build them first): ${error instanceof Error ? error.message : String(error)}`);
    }
  }
  const packContext = testing.createTestPackContext();
  const report = sdk.composeNodePacksWithReport(
    packs as Parameters<typeof sdk.composeNodePacksWithReport>[0],
    packContext,
  );
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: measurementProvider(options.measurement),
      algorithms: packContext.algorithms,
      definitions: packContext.definitions,
      shapes: packContext.shapes,
    },
  });
  return { compiler, algorithmSetVersion: report.algorithmSetVersion };
}

async function main(): Promise<void> {
  const options = parseArgs(process.argv.slice(2));
  let text: string;
  try {
    text = await readFile(resolve(options.intentPath), 'utf8');
  } catch (error) {
    fail(`Cannot read intent file "${options.intentPath}": ${error instanceof Error ? error.message : String(error)}`);
  }

  let document: unknown;
  try {
    document = JSON.parse(text) as unknown;
  } catch (error) {
    fail(`Invalid JSON in "${options.intentPath}": ${error instanceof Error ? error.message : String(error)}`);
  }

  const packBuild = await buildPackCompiler(options);
  const { intent, context } = readIntentDocument(document);
  const baseContext: Partial<NodeContext> | undefined = packBuild === undefined
    ? context
    : {
      ...(context ?? {}),
      ...(context?.algorithmSetVersion === undefined
        ? { algorithmSetVersion: packBuild.algorithmSetVersion }
        : {}),
    };
  const mergedContext: Partial<NodeContext> | undefined = options.viewport === undefined
    ? baseContext
    : { ...baseContext, viewport: options.viewport };

  const review = await reviewIntent({
    intent,
    ...(mergedContext !== undefined ? { context: mergedContext } : {}),
    ...(packBuild !== undefined ? { compiler: packBuild.compiler } : {}),
    safeZone: options.safeZone,
    measurement: options.measurement,
    ...(options.columns !== undefined ? { columns: options.columns } : {}),
    outDir: options.outDir,
  });

  console.log(`summary: ${review.summary}`);
  for (const check of review.checks) console.log(`  ${check.id}: ${check.status} - ${check.message}`);
  console.log(`frames: ${review.frames.length}`);
  if (review.images.contactSheet !== undefined) console.log(`contact sheet: ${review.images.contactSheet}`);
  if (review.images.motionStrip !== undefined) console.log(`motion strip: ${review.images.motionStrip}`);
  console.log(`review: ${options.outDir.replace(/[\\/]+$/u, '')}/review.json`);
  if (review.summary === 'FAIL') process.exitCode = 1;
}

await main();
