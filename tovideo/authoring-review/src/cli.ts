import { readFile } from 'node:fs/promises';
import { resolve } from 'node:path';

import type { NodeContext, NodeIntent } from 'semantic-node-compiler';

import { reviewIntent } from './review.js';
import type { MeasurementMode, SafeZone } from './types.js';

interface CliOptions {
  intentPath: string;
  outDir: string;
  safeZone: SafeZone;
  measurement: MeasurementMode;
  viewport?: { width: number; height: number };
  columns?: number;
}

const USAGE = [
  'Usage: npm run review -- --intent <file.json> [--out <dir>] [--safe-zone none|tiktok] [--measurement resvg|fake] [--viewport WxH] [--columns N]',
  '',
  'The intent file is either { "intent": {...}, "context": {...} } or a bare intent.',
  'Default out: out. Default safe zone: none. Default measurement: resvg. Default contact-sheet columns: 3.',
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
  return { width, height };
}

function parseArgs(argv: readonly string[]): CliOptions {
  let intentPath: string | undefined;
  let outDir = 'out';
  let safeZone: SafeZone = 'none';
  let measurement: MeasurementMode = 'resvg';
  let viewport: { width: number; height: number } | undefined;
  let columns: number | undefined;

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
    fail(`Unknown argument "${String(argument)}".`);
  }

  if (intentPath === undefined) fail('Missing required --intent <file.json>.');
  const options: CliOptions = { intentPath, outDir, safeZone, measurement };
  if (viewport !== undefined) options.viewport = viewport;
  if (columns !== undefined) options.columns = columns;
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

  const { intent, context } = readIntentDocument(document);
  const mergedContext: Partial<NodeContext> | undefined = options.viewport === undefined
    ? context
    : { ...context, viewport: options.viewport };

  const review = await reviewIntent({
    intent,
    ...(mergedContext !== undefined ? { context: mergedContext } : {}),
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
}

await main();
