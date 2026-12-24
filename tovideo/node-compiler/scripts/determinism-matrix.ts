/**
 * Cross-environment determinism matrix.
 *
 * Compiles one fixed intent through the built `dist` entry points and compares
 * the *canonical serialized bytes* (not just a field-level hash) across real
 * child processes with different TZ / LANG values.
 *
 * Usage:
 *
 *   npx tsx scripts/determinism-matrix.ts
 *     Compile in the current environment, print the SHA-256 of the canonical
 *     artifact/bundle bytes, and verify that compiling twice is byte-identical.
 *
 *   npx tsx scripts/determinism-matrix.ts --matrix
 *     Spawn one child per TZ x LANG combination (defaults: UTC / America/New_York
 *     / Asia/Shanghai x C / tr_TR.UTF-8 / zh_CN.UTF-8), compare every child's
 *     SHA-256 against the first one, and exit non-zero on any mismatch.
 *
 *   --require-locale-variation
 *     Additionally fail if the spawned children do not observe at least two
 *     distinct ICU locales and two distinct resolved time zones. Used by CI so
 *     the matrix cannot silently degrade into "same locale nine times".
 *
 * The lists can be overridden with DETERMINISM_TZ / DETERMINISM_LANG
 * (comma-separated). Windows is intentionally not part of the CI locale job,
 * but the script is platform-neutral.
 */

import { createHash } from 'node:crypto';
import { existsSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  DEFAULT_ALGORITHM_SET_VERSION,
  createNodeCompiler,
} from '../dist/index.js';
import {
  AlgorithmRegistrySet,
  createConnectResolver,
  createDefaultDefinitionRegistry,
  createDefaultStyleExpander,
  createDrawPreset,
  createFadeInPreset,
  createFlowOverlayLayoutResolver,
  createHandDrawnStyleExpander,
  createTimelineDagResolver,
} from '../dist/algorithms.js';
import {
  type ArtifactBundle,
  serializeArtifact,
  serializeBundle,
} from '../dist/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../dist/testing.js';

const HERE = fileURLToPath(import.meta.url);
const PROJECT_ROOT = fileURLToPath(new URL('..', import.meta.url));

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: DEFAULT_ALGORITHM_SET_VERSION,
  seed: 7,
};

/**
 * Fixed input: Unicode text (Turkish dotted/dotless i, German sharp s, Han,
 * emoji), a connector, two motions, and a black-box child. Locale-sensitive
 * code paths (collation, case mapping, date formatting) would show up here.
 */
const FIXED_INTENT = {
  specVersion: '5',
  nodeId: 'determinism-fixture',
  layout: { mode: 'free' },
  children: [
    {
      id: 'title',
      type: 'text',
      text: 'Determinism Δİıß 中文 😀',
      frame: { x: 40, y: 24, width: 880, height: 60 },
      textStyle: 'title',
      role: 'title',
    },
    {
      id: 'panel-a',
      type: 'rect',
      frame: { x: 40, y: 110, width: 300, height: 180 },
      fill: 'accent',
      stroke: '#3e7bfa',
      strokeWidth: 2,
      radius: 12,
      role: 'data',
    },
    {
      id: 'panel-b',
      type: 'rect',
      frame: { x: 620, y: 110, width: 300, height: 180 },
      fill: '#dcfce7',
      stroke: '#2f9e44',
      strokeWidth: 2,
      radius: 12,
      role: 'data',
    },
    {
      id: 'label-a',
      type: 'text',
      text: 'İstanbul I ı i — Türkçe',
      frame: { x: 60, y: 140, width: 260, height: 60 },
      textStyle: 'label',
      role: 'label',
    },
    {
      id: 'label-b',
      type: 'text',
      text: '中文标签：跨语言一致性',
      frame: { x: 640, y: 140, width: 260, height: 60 },
      textStyle: 'label',
      role: 'label',
    },
    {
      id: 'card',
      type: 'node-instance',
      definition: 'card',
      inputs: { title: 'Grüße İstanbul 中文', accent: '#3e7bfa' },
      frame: { x: 40, y: 330, width: 360, height: 160 },
    },
  ],
  relations: [{
    id: 'flow',
    type: 'connect',
    from: { ref: 'panel-a', anchor: 'right' },
    to: { ref: 'panel-b', anchor: 'left' },
  }],
  motions: [
    { id: 'panels', preset: 'fade-in', target: ['panel-a', 'panel-b'] },
    { id: 'draw', preset: 'draw', target: 'flow', after: ['panel-a.enter.end', 'panel-b.enter.end'] },
  ],
  timeline: { end: 90 },
};

/** Minimal declaration metadata for implementations registered by this script. */
function testSemantics(
  family: 'layout' | 'relation' | 'temporal' | 'motion' | 'style',
  name: string,
) {
  return { semantics: [{ family, name, summary: `${family} ${name} registered by the determinism matrix.` }] };
}

function createDefaultAlgorithms(): AlgorithmRegistrySet {
  const algorithms = new AlgorithmRegistrySet();
  algorithms.layout.register('flow-overlay', 'v1', createFlowOverlayLayoutResolver(), testSemantics('layout', 'flow-overlay'));
  algorithms.relation.register('connect', 'v1', createConnectResolver(), testSemantics('relation', 'connect'));
  algorithms.temporal.register('timeline-dag', 'v1', createTimelineDagResolver(), testSemantics('temporal', 'timeline-dag'));
  algorithms.motion.register('fade-in', 'v1', createFadeInPreset(), testSemantics('motion', 'fade-in'));
  algorithms.motion.register('draw', 'v1', createDrawPreset(), testSemantics('motion', 'draw'));
  algorithms.style.register('default', '1', createDefaultStyleExpander(), testSemantics('style', 'default'));
  algorithms.style.register('hand-drawn', 'v1', createHandDrawnStyleExpander(), testSemantics('style', 'hand-drawn'));
  algorithms.defineSet({
    version: DEFAULT_ALGORITHM_SET_VERSION,
    selections: {
      layout: { 'flow-overlay': 'v1' },
      relation: { connect: 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: { 'fade-in': 'v1', draw: 'v1' },
      style: { default: '1', 'hand-drawn': 'v1' },
    },
  });
  return algorithms;
}

async function compileFixture(): Promise<ArtifactBundle> {
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      algorithms: createDefaultAlgorithms(),
      definitions: createDefaultDefinitionRegistry(),
    },
  });
  const result = await compiler.compile(FIXED_INTENT, CONTEXT);
  if (!result.ok) {
    throw new Error(`fixture compile failed: ${result.errors.map((item) => `${item.code}@${item.path}`).join(', ')}`);
  }
  return { artifact: result.artifact, children: result.children };
}

function sha256(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

interface EmitPayload {
  tz: string | null;
  lang: string | null;
  lcAll: string | null;
  resolvedLocale: string;
  resolvedTimeZone: string;
  node: string;
  platform: string;
  elementCount: number;
  childCount: number;
  frameCount: number;
  requirements: string[];
  artifactBytes: number;
  bundleBytes: number;
  artifactSha256: string;
  bundleSha256: string;
  repeatIdentical: boolean;
}

async function emitEnvironment(): Promise<void> {
  const first = await compileFixture();
  const second = await compileFixture();
  const firstArtifact = serializeArtifact(first.artifact);
  const secondArtifact = serializeArtifact(second.artifact);
  const firstBundle = serializeBundle(first);
  const secondBundle = serializeBundle(second);

  const resolved = new Intl.DateTimeFormat().resolvedOptions();
  const payload: EmitPayload = {
    tz: process.env.TZ ?? null,
    lang: process.env.LANG ?? null,
    lcAll: process.env.LC_ALL ?? null,
    resolvedLocale: resolved.locale,
    resolvedTimeZone: resolved.timeZone,
    node: process.version,
    platform: `${process.platform}/${process.arch}`,
    elementCount: first.artifact.scene.elements.length,
    childCount: first.children.length,
    frameCount: first.artifact.temporal.frameCount,
    requirements: [...first.artifact.requirements],
    artifactBytes: Buffer.byteLength(firstArtifact, 'utf8'),
    bundleBytes: Buffer.byteLength(firstBundle, 'utf8'),
    artifactSha256: sha256(firstArtifact),
    bundleSha256: sha256(firstBundle),
    repeatIdentical: firstArtifact === secondArtifact && firstBundle === secondBundle,
  };
  if (!payload.repeatIdentical) {
    console.error('determinism: compiling the same intent twice in one process produced different bytes');
  }
  process.stdout.write(`DETERMINISM_RESULT ${JSON.stringify(payload)}\n`);
  if (!payload.repeatIdentical) process.exitCode = 1;
}

interface ChildOutcome {
  tz: string;
  lang: string;
  code: number | null;
  payload: EmitPayload | undefined;
  stderr: string;
}

interface SpawnResult {
  code: number | null;
  stdout: string;
  stderr: string;
}

function resolveChildCommand(): { args: string[] } {
  const tsxCli = join(PROJECT_ROOT, 'node_modules', 'tsx', 'dist', 'cli.mjs');
  if (existsSync(tsxCli)) return { args: [tsxCli, HERE, '--emit'] };
  return { args: ['--import', 'tsx', HERE, '--emit'] };
}

function runChild(tz: string, lang: string, args: string[]): Promise<SpawnResult> {
  return new Promise((resolvePromise) => {
    const child = spawn(process.execPath, args, {
      cwd: PROJECT_ROOT,
      env: {
        ...process.env,
        TZ: tz,
        LANG: lang,
        LC_ALL: lang,
        LANGUAGE: lang,
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let stdout = '';
    let stderr = '';
    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (chunk: string) => {
      stdout += chunk;
    });
    child.stderr.on('data', (chunk: string) => {
      stderr += chunk;
    });
    child.on('error', (error) => {
      resolvePromise({ code: -1, stdout, stderr: `${stderr}${error.message}` });
    });
    child.on('close', (code) => {
      resolvePromise({ code, stdout, stderr });
    });
  });
}

function parsePayload(stdout: string): EmitPayload | undefined {
  const line = stdout.split(/\r?\n/u).find((item) => item.startsWith('DETERMINISM_RESULT '));
  if (line === undefined) return undefined;
  try {
    return JSON.parse(line.slice('DETERMINISM_RESULT '.length)) as EmitPayload;
  } catch {
    return undefined;
  }
}

function list(value: string | undefined, fallback: readonly string[]): string[] {
  if (value === undefined || value.trim().length === 0) return [...fallback];
  return value.split(',').map((item) => item.trim()).filter((item) => item.length > 0);
}

async function runMatrix(requireVariation: boolean): Promise<void> {
  const zones = list(process.env.DETERMINISM_TZ, ['UTC', 'America/New_York', 'Asia/Shanghai']);
  const locales = list(process.env.DETERMINISM_LANG, ['C', 'tr_TR.UTF-8', 'zh_CN.UTF-8']);
  const command = resolveChildCommand();
  const outcomes: ChildOutcome[] = [];

  for (const tz of zones) {
    for (const lang of locales) {
      const result = await runChild(tz, lang, command.args);
      const payload = parsePayload(result.stdout);
      outcomes.push({ tz, lang, code: result.code, payload, stderr: result.stderr.trim() });
    }
  }

  console.log(`determinism matrix: ${outcomes.length} cold processes (node ${process.version})`);
  console.log('TZ                     LANG           ICU LOCALE   RESOLVED TZ         ARTIFACT SHA-256');
  for (const outcome of outcomes) {
    if (outcome.code !== 0 || outcome.payload === undefined) {
      console.log(`${outcome.tz.padEnd(22)} ${outcome.lang.padEnd(14)} FAILED (exit ${String(outcome.code)})`);
      if (outcome.stderr.length > 0) console.log(`  ${outcome.stderr.split(/\r?\n/u).join('\n  ')}`);
      continue;
    }
    const payload = outcome.payload;
    console.log(
      `${outcome.tz.padEnd(22)} ${outcome.lang.padEnd(14)} ${payload.resolvedLocale.padEnd(11)} ${payload.resolvedTimeZone.padEnd(19)} ${payload.artifactSha256}`,
    );
  }

  const failed = outcomes.filter((outcome) => outcome.code !== 0 || outcome.payload === undefined);
  const successful = outcomes.filter((outcome): outcome is ChildOutcome & { payload: EmitPayload } => outcome.payload !== undefined);
  const baseline = successful[0]?.payload;
  const mismatches = baseline === undefined
    ? []
    : successful.filter((outcome) => outcome.payload.artifactSha256 !== baseline.artifactSha256
      || outcome.payload.bundleSha256 !== baseline.bundleSha256
      || outcome.payload.artifactBytes !== baseline.artifactBytes
      || outcome.payload.bundleBytes !== baseline.bundleBytes);

  if (baseline !== undefined) {
    console.log('');
    console.log(`baseline artifact bytes=${baseline.artifactBytes} sha256=${baseline.artifactSha256}`);
    console.log(`baseline bundle   bytes=${baseline.bundleBytes} sha256=${baseline.bundleSha256}`);
  }

  const distinctLocales = new Set(successful.map((outcome) => outcome.payload.resolvedLocale));
  const distinctZones = new Set(successful.map((outcome) => outcome.payload.resolvedTimeZone));
  console.log(`resolved locales=${[...distinctLocales].join(', ')}`);
  console.log(`resolved time zones=${[...distinctZones].join(', ')}`);

  let variationFailed = false;
  if (requireVariation && (distinctLocales.size < 2 || distinctZones.size < 2)) {
    variationFailed = true;
    console.error('determinism: --require-locale-variation requested but the child processes did not observe distinct locales/time zones');
  }

  const consistent = failed.length + mismatches.length === 0 && !variationFailed;
  console.log(`SUMMARY processes=${outcomes.length} consistent=${successful.length - mismatches.length} mismatches=${mismatches.length} failed=${failed.length} variation=${variationFailed ? 'FAIL' : 'ok'}`);
  if (!consistent) process.exitCode = 1;
}

async function main(): Promise<void> {
  const args = process.argv.slice(2);
  if (args.includes('--emit')) {
    await emitEnvironment();
    return;
  }
  if (args.includes('--matrix')) {
    await runMatrix(args.includes('--require-locale-variation'));
    return;
  }
  await emitEnvironment();
}

await main();
