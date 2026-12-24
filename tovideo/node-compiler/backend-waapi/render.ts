/**
 * CLI: Artifact / ArtifactBundle -> DOM+SVG in msedge -> WAAPI seek -> PNG.
 *
 *   tsx render.ts --artifact <file> --out <dir> [--frames 0,22,45,68,89] [--repeat 2]
 *
 * The backend consumes only the published artifact protocol entry points
 * (`../dist/artifacts.js`, `../dist/index.js`). It never imports `src/**`
 * or `renderer/**`: this is an independent second backend, not a wrapper
 * around the SVG reference rasterizer.
 */

import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync } from 'node:fs';
import { mkdir, readFile, readdir, rm, unlink, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';

import { build } from 'esbuild';
import { PNG } from 'pngjs';
import { chromium, type Browser } from 'playwright-core';

import {
  artifactHash,
  bundleHash,
  parseArtifact,
  parseBundle,
  type ArtifactBundle,
} from '../dist/artifacts.js';
import { rationalToNumber } from '../dist/index.js';
import type { Inspection } from './types.js';

const RENDERER_ID = '@semantic-node-compiler/backend-waapi@0.1.0';
const HERE = dirname(fileURLToPath(import.meta.url));

/**
 * Capabilities this backend actually implements. Anything else in an
 * artifact's requirements is a hard error: never silently degrade.
 *
 * `rough-path` is baked into the artifact points by the compiler and needs no
 * renderer work; the examples we validate do not use `line-boil` (which would
 * require a shared boil algorithm) or `image`.
 */
const SUPPORTED_CAPABILITIES: ReadonlySet<string> = new Set([
  'rect',
  'ellipse',
  'text',
  'svg-path',
  'text-metrics',
  'stroke-draw',
  'affine-transform',
]);

interface LoadedInput {
  kind: 'artifact' | 'bundle';
  bundle: ArtifactBundle;
  artifactHash: string;
  bundleHash: string | null;
}

interface BrowserLaunch {
  browser: Browser;
  launchMode: string;
  executable: string | null;
}

export interface WaapiFrameRecord {
  frame: number;
  file: string;
  width: number;
  height: number;
  bytes: number;
  sha256: string;
  rgbaSha256: string;
}

export interface StabilityFrameRecord {
  frame: number;
  probeFrame: number;
  file: string;
  bytesEqual: boolean;
  pixelsEqual: boolean;
  diffPixels: number;
  maxDiff: number;
  semanticEqual: boolean;
  first: { sha256: string; rgbaSha256: string };
  repeat: { sha256: string; rgbaSha256: string };
}

export interface StabilityReport {
  repeat: number;
  frames: StabilityFrameRecord[];
  allBytesEqual: boolean;
  allPixelsEqual: boolean;
  allSemanticEqual: boolean;
}

export interface WaapiManifest {
  renderer: string;
  inputKind: 'artifact' | 'bundle';
  inputPath: string;
  artifactHash: string;
  bundleHash: string | null;
  frameCount: number;
  viewport: { width: number; height: number };
  fps: number;
  frameRate: { numerator: number; denominator: number };
  sampledFrames: number[];
  browser: {
    channel: string;
    launchMode: string;
    executable: string | null;
    version: string;
    headless: boolean;
    userAgent: string;
  };
  page: { width: number; height: number; deviceScaleFactor: number; background: '#ffffff'; waapi: true };
  waapi: { animations: number; paused: number; fill: 'both' };
  frames: WaapiFrameRecord[];
  stability?: { repeat: number; file: string; allPixelsEqual: boolean; allSemanticEqual: boolean };
  elapsedMs: number;
}

function sha256(data: string | Uint8Array): string {
  return createHash('sha256').update(data).digest('hex');
}

function isBundleJson(value: unknown): boolean {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const record = value as Record<string, unknown>;
  return record.artifact !== undefined && record.children !== undefined;
}

async function loadInput(artifactPath: string): Promise<LoadedInput> {
  const text = await readFile(artifactPath, 'utf8');
  let parsedJson: unknown;
  try {
    parsedJson = JSON.parse(text);
  } catch (cause) {
    throw new Error(
      `${artifactPath} is not valid JSON: ${cause instanceof Error ? cause.message : String(cause)}`,
    );
  }
  if (isBundleJson(parsedJson)) {
    const bundle = parseBundle(text);
    return {
      kind: 'bundle',
      bundle,
      artifactHash: artifactHash(bundle.artifact),
      bundleHash: bundleHash(bundle),
    };
  }
  const artifact = parseArtifact(text);
  return {
    kind: 'artifact',
    bundle: { artifact, children: [] },
    artifactHash: artifactHash(artifact),
    bundleHash: null,
  };
}

function collectCapabilities(bundle: ArtifactBundle, into = new Set<string>()): Set<string> {
  for (const capability of bundle.artifact.requirements) into.add(capability);
  for (const child of bundle.children) collectCapabilities(child, into);
  return into;
}

function assertSupported(bundle: ArtifactBundle): void {
  const missing = [...collectCapabilities(bundle)]
    .filter((capability) => !SUPPORTED_CAPABILITIES.has(capability))
    .sort();
  if (missing.length > 0) {
    throw new Error(
      `Artifact requires capabilities this WAAPI backend does not support: ${missing.join(', ')}. `
      + 'Refusing to render a silently degraded result.',
    );
  }
  const visit = (node: ArtifactBundle): void => {
    const artifact = node.artifact;
    if (artifact.scene.style.lineBoil !== undefined) {
      throw new Error(
        `Artifact ${artifact.nodeId} requires line-boil algorithm "${artifact.scene.style.lineBoil.algorithm}". `
        + 'The WAAPI backend intentionally does not implement any boil algorithm and refuses to guess one.',
      );
    }
    if (artifact.scene.style.texture !== 'none') {
      throw new Error(
        `Artifact ${artifact.nodeId} requests texture "${artifact.scene.style.texture}"; this backend renders a white `
        + 'page and refuses to silently drop the paper/grain treatment.',
      );
    }
    for (const element of artifact.scene.elements) {
      if (element.kind === 'image') {
        throw new Error(`Artifact ${artifact.nodeId} contains image element ${element.id}; image is not supported.`);
      }
      if (element.kind === 'video') {
        throw new Error(
          `Artifact ${artifact.nodeId} contains video element ${element.id}; this backend does not sample or play video.`,
        );
      }
    }
    for (const child of node.children) visit(child);
  };
  visit(bundle);
}

/** Round half to even, matching the task's example sampling (90 -> 22/45/68/89). */
function roundHalfEven(value: number): number {
  const floor = Math.floor(value);
  const fraction = value - floor;
  if (fraction < 0.5) return floor;
  if (fraction > 0.5) return floor + 1;
  return floor % 2 === 0 ? floor : floor + 1;
}

function defaultFrames(frameCount: number): number[] {
  if (frameCount <= 1) return [0];
  const last = frameCount - 1;
  const values = [
    0,
    roundHalfEven(frameCount * 0.25),
    roundHalfEven(frameCount * 0.5),
    roundHalfEven(frameCount * 0.75),
    last,
  ].map((value) => Math.min(value, last));
  return [...new Set(values)].sort((left, right) => left - right);
}

function parseFrames(raw: string, frameCount: number): number[] {
  const values = raw
    .split(',')
    .map((part) => part.trim())
    .filter((part) => part.length > 0)
    .map((part) => Number(part));
  if (values.length === 0) throw new Error('--frames is empty');
  for (const value of values) {
    if (!Number.isInteger(value)) throw new Error(`--frames contains a non-integer value: ${String(value)}`);
    if (value < 0 || value > frameCount - 1) {
      throw new Error(`--frames value ${value} is outside 0..${frameCount - 1}`);
    }
  }
  return [...new Set(values)].sort((left, right) => left - right);
}

function findMsEdge(): string | null {
  const env = process.env.WAAPI_BROWSER_PATH;
  if (env !== undefined && env.length > 0 && existsSync(env)) return env;
  const candidates = [
    'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
    'C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe',
    '/usr/bin/microsoft-edge',
    '/opt/microsoft/msedge/msedge',
  ];
  for (const candidate of candidates) {
    if (existsSync(candidate)) return candidate;
  }
  try {
    const command = process.platform === 'win32' ? 'where' : 'which';
    const output = execFileSync(command, ['msedge'], { encoding: 'utf8' }).split(/\r?\n/u)[0];
    if (output !== undefined && output.trim().length > 0 && existsSync(output.trim())) {
      return output.trim();
    }
  } catch {
    // Fall through to the "not found" return.
  }
  return null;
}

/**
 * Prefer Playwright's installed-channel lookup; fall back to an explicit
 * system msedge executable (still driven through playwright-core, so the same
 * stable CDP surface is used). A hand-written minimal CDP client is only
 * needed when playwright-core itself cannot launch a browser at all; this
 * environment does not hit that case.
 */
async function launchBrowser(channel: string, headless: boolean, browserPath: string | undefined): Promise<BrowserLaunch> {
  try {
    const browser = await chromium.launch({ channel, headless });
    return { browser, launchMode: `channel:${channel}`, executable: null };
  } catch (channelError) {
    const executable = browserPath ?? findMsEdge();
    if (executable === null) {
      throw new Error(
        `Could not launch "${channel}" via playwright-core (${channelError instanceof Error ? channelError.message : String(channelError)}), `
        + 'and no system msedge executable was found. Install Microsoft Edge or pass --browser-path.',
      );
    }
    try {
      const browser = await chromium.launch({ executablePath: executable, headless });
      return { browser, launchMode: 'executablePath', executable };
    } catch (executableError) {
      throw new Error(
        `Could not launch msedge via channel "${channel}" or executablePath "${executable}": `
        + `${executableError instanceof Error ? executableError.message : String(executableError)}`,
      );
    }
  }
}

function hostHtml(viewport: { width: number; height: number }): string {
  return `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
  html, body {
    margin: 0;
    padding: 0;
    width: ${viewport.width}px;
    height: ${viewport.height}px;
    overflow: hidden;
    background: #ffffff;
  }
  #stage {
    position: relative;
    width: ${viewport.width}px;
    height: ${viewport.height}px;
    overflow: hidden;
    background: #ffffff;
  }
  * { box-sizing: border-box; }
</style>
</head>
<body><div id="stage"></div></body>
</html>`;
}

async function cleanOutput(outDir: string): Promise<void> {
  let entries;
  try {
    entries = await readdir(outDir, { withFileTypes: true });
  } catch {
    return;
  }
  for (const entry of entries) {
    if (!entry.isFile()) continue;
    if (
      /^frame-\d+\.png$/u.test(entry.name)
      || entry.name === 'semantic.json'
      || entry.name === 'manifest.json'
      || entry.name === 'stability.json'
      || entry.name === 'report.json'
    ) {
      await unlink(join(outDir, entry.name));
    }
  }
  await rm(join(outDir, 'repeat'), { recursive: true, force: true });
}

function decodePng(buffer: Buffer, expected: { width: number; height: number }, label: string): PNG {
  const png = PNG.sync.read(buffer);
  if (png.width !== expected.width || png.height !== expected.height) {
    throw new Error(`${label}: screenshot is ${png.width}x${png.height}, expected ${expected.width}x${expected.height}`);
  }
  return png;
}

function compareScreenshots(first: Buffer, repeat: Buffer): { bytesEqual: boolean; pixelsEqual: boolean; diffPixels: number; maxDiff: number } {
  const bytesEqual = first.equals(repeat);
  const a = PNG.sync.read(first);
  const b = PNG.sync.read(repeat);
  if (a.width !== b.width || a.height !== b.height) {
    return { bytesEqual, pixelsEqual: false, diffPixels: a.width * a.height, maxDiff: 255 };
  }
  let diffPixels = 0;
  let maxDiff = 0;
  for (let index = 0; index < a.data.length; index += 4) {
    let diff = 0;
    for (let channel = 0; channel < 4; channel += 1) {
      const delta = Math.abs(a.data[index + channel]! - b.data[index + channel]!);
      if (delta > diff) diff = delta;
    }
    if (diff > 0) diffPixels += 1;
    if (diff > maxDiff) maxDiff = diff;
  }
  return { bytesEqual, pixelsEqual: diffPixels === 0, diffPixels, maxDiff };
}

export interface RenderOptions {
  artifactPath: string;
  outDir: string;
  frames?: number[];
  repeat: number;
  channel: string;
  browserPath?: string;
  headed: boolean;
  onProgress?: (message: string) => void;
}

export interface RenderSummary {
  manifest: WaapiManifest;
  manifestPath: string;
  semanticPath: string;
  stability?: StabilityReport;
  elapsedMs: number;
}

export async function renderToDirectory(options: RenderOptions): Promise<RenderSummary> {
  const started = Date.now();
  const progress = options.onProgress ?? (() => undefined);
  const input = await loadInput(options.artifactPath);
  assertSupported(input.bundle);

  const artifact = input.bundle.artifact;
  const fps = rationalToNumber(artifact.temporal.frameRate);
  if (!Number.isFinite(fps) || fps <= 0) throw new Error(`Invalid artifact frame rate: ${String(fps)}`);
  const frameCount = artifact.temporal.frameCount;
  const viewport = {
    width: artifact.scene.viewport.width,
    height: artifact.scene.viewport.height,
  };
  const sampledFrames = options.frames ?? defaultFrames(frameCount);
  for (const frame of sampledFrames) {
    if (frame < 0 || frame > frameCount - 1) {
      throw new Error(`Sampled frame ${frame} is outside 0..${frameCount - 1}`);
    }
  }
  if (!Number.isInteger(options.repeat) || options.repeat < 1) {
    throw new Error(`--repeat must be an integer >= 1, got ${String(options.repeat)}`);
  }

  const outDir = resolve(options.outDir);
  await mkdir(outDir, { recursive: true });
  await cleanOutput(outDir);
  const repeatDir = join(outDir, 'repeat');
  if (options.repeat > 1) await mkdir(repeatDir, { recursive: true });

  progress(
    `input: ${input.kind} ${artifact.nodeId} (${frameCount} frames @ ${fps} fps, `
    + `${viewport.width}x${viewport.height}); sampled ${sampledFrames.join(',')}`,
  );

  const launch = await launchBrowser(options.channel, !options.headed, options.browserPath);
  const browser = launch.browser;
  let version = '';
  let userAgent = '';
  try {
    version = browser.version();
    const context = await browser.newContext({
      viewport: { width: viewport.width, height: viewport.height },
      deviceScaleFactor: 1,
    });
    const page = await context.newPage();
    const pageErrors: string[] = [];
    const consoleErrors: string[] = [];
    page.on('pageerror', (error: Error) => pageErrors.push(error.stack ?? error.message));
    page.on('console', (message) => {
      if (message.type() === 'error') consoleErrors.push(message.text());
    });

    await page.setContent(hostHtml(viewport), { waitUntil: 'load' });
    const bundleForBrowser = JSON.parse(JSON.stringify(input.bundle)) as ArtifactBundle;
    await page.evaluate((value: unknown) => {
      window.__ARTIFACT_BUNDLE__ = value;
    }, bundleForBrowser);

    // page.ts imports the shared pure transform-keyframe module, so the
    // browser script must be bundled (transform-only would leave a relative
    // import that the browser cannot resolve).
    const built = await build({
      entryPoints: [join(HERE, 'page.ts')],
      bundle: true,
      write: false,
      format: 'esm',
      platform: 'browser',
      target: 'es2022',
      charset: 'utf8',
      logLevel: 'silent',
    });
    const compiledCode = built.outputFiles[0]?.text;
    if (compiledCode === undefined) throw new Error('esbuild produced no WAAPI page bundle.');
    await page.addScriptTag({ content: compiledCode, type: 'module' });
    await page.waitForFunction(
      () => window.__WAAPI__?.ready === true || typeof window.__WAAPI_ERROR__ === 'string',
      undefined,
      { timeout: 20_000 },
    );
    const mountError = await page.evaluate(() => window.__WAAPI_ERROR__ ?? null);
    if (mountError !== null) throw new Error(`WAAPI page failed to mount:\n${mountError}`);
    if (pageErrors.length > 0) {
      throw new Error(`Page errors during mount:\n${pageErrors.join('\n')}`);
    }
    userAgent = await page.evaluate(() => navigator.userAgent);

    const seekAndSettle = async (frame: number): Promise<void> => {
      await page.evaluate((value: number) => {
        if (window.__WAAPI__ === undefined) throw new Error('WAAPI page disappeared');
        window.__WAAPI__.seek(value);
      }, frame);
      await page.evaluate(
        () => new Promise<void>((resolveRaf) => {
          requestAnimationFrame(() => requestAnimationFrame(() => resolveRaf()));
        }),
      );
    };

    await seekAndSettle(sampledFrames[0] ?? 0);
    const initialInspection = await page.evaluate(() => {
      if (window.__WAAPI__ === undefined) throw new Error('WAAPI page disappeared');
      return window.__WAAPI__.inspect();
    });

    const frames: WaapiFrameRecord[] = [];
    const semanticFrames: Array<{ frame: number; file: string; inspection: Inspection }> = [];
    const stabilityFrames: StabilityFrameRecord[] = [];

    for (const frame of sampledFrames) {
      const frameName = `frame-${String(frame).padStart(4, '0')}.png`;
      await seekAndSettle(frame);
      const buffer = await page.screenshot({ animations: 'allow', caret: 'hide' });
      const png = decodePng(buffer, viewport, `frame ${frame}`);
      const framePath = join(outDir, frameName);
      await writeFile(framePath, buffer);
      const inspection = await page.evaluate(() => {
        if (window.__WAAPI__ === undefined) throw new Error('WAAPI page disappeared');
        return window.__WAAPI__.inspect();
      });
      frames.push({
        frame,
        file: frameName,
        width: png.width,
        height: png.height,
        bytes: buffer.length,
        sha256: sha256(buffer),
        rgbaSha256: sha256(png.data),
      });
      semanticFrames.push({ frame, file: frameName, inspection });
      progress(`frame ${frame}: ${png.width}x${png.height}, ${buffer.length} bytes, rgba ${sha256(png.data).slice(0, 12)}`);

      if (options.repeat > 1) {
        const probeFrame = sampledFrames.find((candidate) => candidate !== frame)
          ?? (frame === 0 ? Math.min(1, frameCount - 1) : 0);
        await seekAndSettle(probeFrame);
        await seekAndSettle(frame);
        const repeatBuffer = await page.screenshot({ animations: 'allow', caret: 'hide' });
        const repeatName = `repeat/${frameName}`;
        await writeFile(join(repeatDir, frameName), repeatBuffer);
        const repeatInspection = await page.evaluate(() => {
          if (window.__WAAPI__ === undefined) throw new Error('WAAPI page disappeared');
          return window.__WAAPI__.inspect();
        });
        const repeatPng = decodePng(repeatBuffer, viewport, `repeat frame ${frame}`);
        const comparison = compareScreenshots(buffer, repeatBuffer);
        stabilityFrames.push({
          frame,
          probeFrame,
          file: repeatName,
          bytesEqual: comparison.bytesEqual,
          pixelsEqual: comparison.pixelsEqual,
          diffPixels: comparison.diffPixels,
          maxDiff: comparison.maxDiff,
          semanticEqual: JSON.stringify(inspection) === JSON.stringify(repeatInspection),
          first: { sha256: sha256(buffer), rgbaSha256: sha256(png.data) },
          repeat: { sha256: sha256(repeatBuffer), rgbaSha256: sha256(repeatPng.data) },
        });
      }
    }

    let stability: StabilityReport | undefined;
    if (options.repeat > 1) {
      stability = {
        repeat: options.repeat,
        frames: stabilityFrames,
        allBytesEqual: stabilityFrames.every((record) => record.bytesEqual),
        allPixelsEqual: stabilityFrames.every((record) => record.pixelsEqual),
        allSemanticEqual: stabilityFrames.every((record) => record.semanticEqual),
      };
      await writeFile(
        join(outDir, 'stability.json'),
        `${JSON.stringify(stability, null, 2)}\n`,
        'utf8',
      );
    }

    const semanticPath = join(outDir, 'semantic.json');
    await writeFile(
      semanticPath,
      `${JSON.stringify(
        {
          renderer: RENDERER_ID,
          inputKind: input.kind,
          artifactHash: input.artifactHash,
          bundleHash: input.bundleHash,
          frameCount,
          fps,
          viewport,
          frames: semanticFrames,
        },
        null,
        2,
      )}\n`,
      'utf8',
    );

    const manifest: WaapiManifest = {
      renderer: RENDERER_ID,
      inputKind: input.kind,
      inputPath: resolve(options.artifactPath),
      artifactHash: input.artifactHash,
      bundleHash: input.bundleHash,
      frameCount,
      viewport,
      fps,
      frameRate: {
        numerator: artifact.temporal.frameRate.numerator,
        denominator: artifact.temporal.frameRate.denominator,
      },
      sampledFrames,
      browser: {
        channel: options.channel,
        launchMode: launch.launchMode,
        executable: launch.executable,
        version,
        headless: !options.headed,
        userAgent,
      },
      page: {
        width: viewport.width,
        height: viewport.height,
        deviceScaleFactor: 1,
        background: '#ffffff',
        waapi: true,
      },
      waapi: {
        animations: initialInspection.animations.count,
        paused: initialInspection.animations.paused,
        fill: 'both',
      },
      frames,
      ...(stability === undefined
        ? {}
        : {
            stability: {
              repeat: stability.repeat,
              file: 'stability.json',
              allPixelsEqual: stability.allPixelsEqual,
              allSemanticEqual: stability.allSemanticEqual,
            },
          }),
      elapsedMs: Date.now() - started,
    };
    const manifestPath = join(outDir, 'manifest.json');
    await writeFile(manifestPath, `${JSON.stringify(manifest, null, 2)}\n`, 'utf8');

    if (consoleErrors.length > 0) {
      progress(`console errors (recorded, not fatal): ${consoleErrors.join(' | ')}`);
    }
    progress(`manifest: ${manifestPath}`);
    if (stability !== undefined) {
      progress(
        `stability: pixels=${stability.allPixelsEqual ? 'stable' : 'UNSTABLE'} `
        + `semantic=${stability.allSemanticEqual ? 'stable' : 'UNSTABLE'}`,
      );
    }

    return {
      manifest,
      manifestPath,
      semanticPath,
      ...(stability === undefined ? {} : { stability }),
      elapsedMs: Date.now() - started,
    };
  } finally {
    await browser.close();
  }
}

function usage(): string {
  return [
    'Usage: tsx render.ts --artifact <file> --out <dir> [options]',
    '',
    '  --artifact, -a  Leaf NodeArtifact JSON or recursive ArtifactBundle JSON',
    '  --out, -o       Output directory (frame-####.png, semantic.json, manifest.json)',
    '  --frames        Comma-separated frame indices (default: first/quarter/mid/3-4/last)',
    '  --repeat <n>    Render each sampled frame n times and write stability.json (default 1)',
    '  --channel       Playwright browser channel (default msedge)',
    '  --browser-path  Explicit msedge executable if channel lookup fails',
    '  --headed        Launch a visible browser (default headless)',
    '  --help, -h      Show this help',
  ].join('\n');
}

async function main(): Promise<void> {
  const { values } = parseArgs({
    options: {
      artifact: { type: 'string', short: 'a' },
      out: { type: 'string', short: 'o' },
      frames: { type: 'string' },
      repeat: { type: 'string' },
      channel: { type: 'string' },
      'browser-path': { type: 'string' },
      headed: { type: 'boolean', default: false },
      help: { type: 'boolean', short: 'h', default: false },
    },
    allowPositionals: false,
  });

  if (values.help === true) {
    console.log(usage());
    return;
  }
  if (values.artifact === undefined || values.out === undefined) {
    console.error(usage());
    process.exitCode = 1;
    return;
  }

  try {
    const loaded = await loadInput(resolve(values.artifact));
    const frameCount = loaded.bundle.artifact.temporal.frameCount;
    const frames = values.frames === undefined ? undefined : parseFrames(values.frames, frameCount);
    const repeat = values.repeat === undefined ? 1 : Number(values.repeat);
    const summary = await renderToDirectory({
      artifactPath: resolve(values.artifact),
      outDir: resolve(values.out),
      ...(frames === undefined ? {} : { frames }),
      repeat,
      channel: values.channel ?? 'msedge',
      ...(values['browser-path'] === undefined ? {} : { browserPath: values['browser-path'] }),
      headed: values.headed === true,
      onProgress: (message) => console.log(message),
    });
    console.log(
      `done: ${summary.manifest.frames.length}/${summary.manifest.frameCount} sampled frames, `
      + `${summary.manifest.waapi.animations} paused WAAPI animations, ${summary.elapsedMs} ms`,
    );
  } catch (cause) {
    console.error(cause instanceof Error ? (cause.stack ?? cause.message) : String(cause));
    process.exitCode = 1;
  }
}

const invokedDirectly = process.argv[1] !== undefined
  && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;

if (invokedDirectly) {
  await main();
}
