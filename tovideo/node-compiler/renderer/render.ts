/**
 * CLI: ArtifactBundle -> SVG per frame -> PNG frames -> optional MP4.
 *
 *   tsx render.ts --artifact <file> --out <dir> [--fps <n>] [--video]
 *
 * Input may be a leaf NodeArtifact JSON or a recursive ArtifactBundle JSON;
 * both are parsed and validated with the published `semantic-node-compiler`
 * entry points (../dist/artifacts.js). Nothing from `src/**` is imported.
 */

import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdir, readFile, readdir, stat, unlink, writeFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';

import { Resvg } from '@resvg/resvg-js';

import {
  artifactHash,
  bundleHash,
  parseArtifact,
  parseBundle,
  type ArtifactBundle,
} from '../dist/artifacts.js';
import { rationalToNumber } from '../dist/index.js';
import { resolveRenderFontFiles, resvgFontOptions } from './raster.js';
import { renderBundleToSvg, type SvgRenderOptions } from './svg.js';

const RENDERER_ID = '@semantic-node-compiler/renderer@0.1.0';

/**
 * Capabilities this backend can honour. Anything else in an artifact's
 * `requirements` is a hard error: the renderer never silently degrades.
 */
const SUPPORTED_CAPABILITIES: ReadonlySet<string> = new Set([
  'rect',
  'ellipse',
  'text',
  'image',
  'svg-path',
  'text-metrics',
  'rough-path',
  'stroke-draw',
  'line-boil',
  'affine-transform',
  'video-frame-sampling',
]);

function collectRequiredCapabilities(bundle: ArtifactBundle, into = new Set<string>()): Set<string> {
  for (const capability of bundle.artifact.requirements) into.add(capability);
  for (const child of bundle.children) collectRequiredCapabilities(child, into);
  return into;
}

function assertCapabilities(bundle: ArtifactBundle): void {
  const missing = [...collectRequiredCapabilities(bundle)]
    .filter((capability) => !SUPPORTED_CAPABILITIES.has(capability))
    .sort();
  if (missing.length > 0) {
    throw new Error(
      `Artifact requires capabilities this renderer does not support: ${missing.join(', ')}. `
      + 'Refusing to render a silently degraded result.',
    );
  }
}

export interface LoadedInput {
  kind: 'artifact' | 'bundle';
  bundle: ArtifactBundle;
  artifactHash: string;
  bundleHash: string | null;
}

export interface FrameRecord {
  frame: number;
  /** SHA-256 of the UTF-8 SVG document for this frame. */
  svgSha256: string;
  /** SHA-256 of the raw RGBA pixel buffer produced by the rasterizer. */
  rgbaSha256: string;
  width: number;
  height: number;
  /** PNG byte size (informational; encoding bytes are not a determinism basis). */
  pngBytes: number;
}

export interface RenderManifest {
  renderer: string;
  inputKind: 'artifact' | 'bundle';
  artifactHash: string;
  /** Null for a leaf artifact input; bundleHash covers every child artifact. */
  bundleHash: string | null;
  frameCount: number;
  viewport: { width: number; height: number };
  /** Effective output frame rate. Defaults to artifact.temporal.frameRate. */
  fps: number;
  /** The artifact's authoritative rational frame rate. */
  frameRate: { numerator: number; denominator: number };
  frames: FrameRecord[];
}

export interface RenderOptions {
  artifactPath: string;
  outDir: string;
  /** Output rate override; defaults to the artifact's temporal frame rate. */
  fps?: number;
  video?: boolean;
  /**
   * Absolute TTF/OTF/TTC paths for the rasterizer.
   *
   * Non-empty => closed font set: system fonts are NOT loaded, so the rendered
   * glyphs depend only on these bytes. Pass the exact same list to the
   * measurement provider or compile-time line breaks and render-time glyphs can
   * disagree. Empty/omitted => system fonts (historical behaviour).
   */
  fontFiles?: string[];
  svg?: SvgRenderOptions;
  onProgress?: (message: string) => void;
}

export interface RenderSummary {
  manifest: RenderManifest;
  manifestPath: string;
  elapsedMs: number;
  videoPath?: string;
  videoBytes?: number;
  videoDurationSeconds?: number;
}

function sha256(data: string | Uint8Array): string {
  return createHash('sha256').update(data).digest('hex');
}

function isBundleJson(value: unknown): boolean {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const record = value as Record<string, unknown>;
  return record.artifact !== undefined && record.children !== undefined;
}

/** Loads and strictly validates a leaf artifact or a recursive bundle. */
export async function loadInput(artifactPath: string): Promise<LoadedInput> {
  const text = await readFile(artifactPath, 'utf8');
  let parsedJson: unknown;
  try {
    parsedJson = JSON.parse(text);
  } catch (cause) {
    throw new Error(`${artifactPath} is not valid JSON: ${cause instanceof Error ? cause.message : String(cause)}`);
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

function formatFps(fps: number): string {
  return String(Math.round(fps * 1_000_000) / 1_000_000);
}

async function cleanPreviousOutput(outDir: string): Promise<number> {
  let entries;
  try {
    entries = await readdir(outDir, { withFileTypes: true });
  } catch {
    return 0;
  }
  let removed = 0;
  for (const entry of entries) {
    if (!entry.isFile()) continue;
    if (/^frame-\d+\.png$/u.test(entry.name) || entry.name === 'out.mp4') {
      await unlink(join(outDir, entry.name));
      removed += 1;
    }
  }
  return removed;
}

function runFfmpeg(args: string[]): Promise<void> {
  return new Promise((resolvePromise, rejectPromise) => {
    const child = spawn('ffmpeg', args, { stdio: ['ignore', 'ignore', 'pipe'] });
    let stderr = '';
    child.stderr.on('data', (chunk: Buffer) => {
      stderr += chunk.toString('utf8');
      if (stderr.length > 16_384) stderr = stderr.slice(-16_384);
    });
    child.on('error', (cause: NodeJS.ErrnoException) => {
      rejectPromise(new Error(
        cause.code === 'ENOENT'
          ? 'ffmpeg was not found on PATH; install ffmpeg or render frames without --video.'
          : `Failed to start ffmpeg: ${cause.message}`,
      ));
    });
    child.on('close', (code) => {
      if (code === 0) {
        resolvePromise();
        return;
      }
      rejectPromise(new Error(`ffmpeg exited with code ${String(code)}:\n${stderr.trim()}`));
    });
  });
}

async function renderVideo(
  outDir: string,
  frameCount: number,
  fps: number,
  width: number,
  height: number,
): Promise<{ videoPath: string; videoBytes: number; videoDurationSeconds: number }> {
  const videoPath = join(outDir, 'out.mp4');
  // -framerate feeds the PNG sequence at the effective fps; -frames:v pins the
  // exact frame count so stale files from an earlier render can never leak in.
  // PNG frames keep their alpha channel (the artifact does not carry a page
  // background), but H.264/yuv420p cannot. Composite over white explicitly
  // instead of letting ffmpeg flatten transparent pixels to black. The pad
  // filter keeps libx264 happy for odd viewport dimensions (no-op for even
  // sizes) without silently scaling the image.
  const filter = [
    `color=c=white:s=${width}x${height}:r=${formatFps(fps)}[bg]`,
    '[0:v]format=rgba[fg]',
    '[bg][fg]overlay=shortest=1:format=auto[composite]',
    '[composite]pad=ceil(iw/2)*2:ceil(ih/2)*2:color=white,format=yuv420p[v]',
  ].join(';');
  await runFfmpeg([
    '-hide_banner',
    '-loglevel', 'error',
    '-nostdin',
    '-y',
    '-framerate', formatFps(fps),
    '-start_number', '0',
    '-i', join(outDir, 'frame-%04d.png'),
    '-frames:v', String(frameCount),
    '-filter_complex', filter,
    '-map', '[v]',
    '-c:v', 'libx264',
    '-preset', 'medium',
    '-crf', '18',
    '-pix_fmt', 'yuv420p',
    '-movflags', '+faststart',
    videoPath,
  ]);
  const info = await stat(videoPath);
  return {
    videoPath,
    videoBytes: info.size,
    videoDurationSeconds: frameCount / fps,
  };
}

/**
 * Renders every frame `0 .. frameCount-1`, writes `frame-####.png`, hashes the
 * SVG text and the raw RGBA pixels, and writes `manifest.json`.
 */
export async function renderToDirectory(options: RenderOptions): Promise<RenderSummary> {
  const started = Date.now();
  const progress = options.onProgress ?? (() => undefined);
  const input = await loadInput(options.artifactPath);
  const artifact = input.bundle.artifact;
  assertCapabilities(input.bundle);
  const outDir = resolve(options.outDir);
  const fontFiles = resolveRenderFontFiles(options.fontFiles);
  const font = resvgFontOptions(fontFiles);

  const frameRate = artifact.temporal.frameRate;
  const artifactFps = rationalToNumber(frameRate);
  const fps = options.fps ?? artifactFps;
  if (!Number.isFinite(fps) || fps <= 0) {
    throw new Error(`Invalid fps: ${String(fps)}`);
  }

  const frameCount = artifact.temporal.frameCount;
  const viewport = {
    width: artifact.scene.viewport.width,
    height: artifact.scene.viewport.height,
  };

  progress(`input: ${input.kind} ${artifact.nodeId} (${frameCount} frames @ ${formatFps(fps)} fps, ${viewport.width}x${viewport.height})`);
  if (fontFiles !== undefined) {
    progress(`fonts: ${fontFiles.length} explicit file(s), system fonts disabled: ${fontFiles.join(', ')}`);
  }
  await mkdir(outDir, { recursive: true });
  const removed = await cleanPreviousOutput(outDir);
  if (removed > 0) progress(`removed ${removed} stale frame/video file(s) from ${outDir}`);

  const frames: FrameRecord[] = [];
  for (let frame = 0; frame < frameCount; frame += 1) {
    const svg = renderBundleToSvg(input.bundle, frame, options.svg);
    const resvg = new Resvg(svg, {
      fitTo: { mode: 'original' },
      font,
      logLevel: 'error',
    });
    const image = resvg.render();
    if (image.width !== viewport.width || image.height !== viewport.height) {
      throw new Error(
        `Rasterizer produced ${image.width}x${image.height}, expected viewport ${viewport.width}x${viewport.height}`,
      );
    }
    const png = image.asPng();
    const frameName = `frame-${String(frame).padStart(4, '0')}.png`;
    await writeFile(join(outDir, frameName), png);
    frames.push({
      frame,
      svgSha256: sha256(svg),
      rgbaSha256: sha256(image.pixels),
      width: image.width,
      height: image.height,
      pngBytes: png.length,
    });
    if (frame % 30 === 0 || frame === frameCount - 1) {
      progress(`frame ${frame + 1}/${frameCount}`);
    }
  }

  const manifest: RenderManifest = {
    renderer: RENDERER_ID,
    inputKind: input.kind,
    artifactHash: input.artifactHash,
    bundleHash: input.bundleHash,
    frameCount,
    viewport,
    fps,
    frameRate: { numerator: frameRate.numerator, denominator: frameRate.denominator },
    frames,
  };
  const manifestPath = join(outDir, 'manifest.json');
  await writeFile(manifestPath, `${JSON.stringify(manifest, null, 2)}\n`, 'utf8');
  progress(`manifest: ${manifestPath}`);

  let videoPath: string | undefined;
  let videoBytes: number | undefined;
  let videoDurationSeconds: number | undefined;
  if (options.video === true) {
    progress(`encoding ${join(outDir, 'out.mp4')} with ffmpeg (${formatFps(fps)} fps)...`);
    const video = await renderVideo(outDir, frameCount, fps, viewport.width, viewport.height);
    videoPath = video.videoPath;
    videoBytes = video.videoBytes;
    videoDurationSeconds = video.videoDurationSeconds;
    progress(`video: ${videoPath} (${videoBytes} bytes, ${videoDurationSeconds.toFixed(3)}s)`);
  }

  return {
    manifest,
    manifestPath,
    elapsedMs: Date.now() - started,
    videoPath,
    videoBytes,
    videoDurationSeconds,
  };
}

function usage(): string {
  return [
    'Usage: tsx render.ts --artifact <file> --out <dir> [--fps <n>] [--video] [--font-file <ttf> ...]',
    '',
    '  --artifact, -a  Leaf NodeArtifact JSON or recursive ArtifactBundle JSON',
    '  --out, -o       Output directory for frame-####.png, manifest.json, out.mp4',
    '  --fps           Output frame rate (default: artifact.temporal.frameRate)',
    '  --video         Encode out.mp4 from the PNG sequence with ffmpeg/libx264',
    '  --font-file     Absolute TTF/OTF/TTC path; repeatable. Non-empty disables',
    '                  system fonts so rendering is reproducible from these bytes',
    '  --help, -h      Show this help',
  ].join('\n');
}

async function main(): Promise<void> {
  const { values } = parseArgs({
    options: {
      artifact: { type: 'string', short: 'a' },
      out: { type: 'string', short: 'o' },
      fps: { type: 'string' },
      video: { type: 'boolean', default: false },
      'font-file': { type: 'string', multiple: true },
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

  let fps: number | undefined;
  if (values.fps !== undefined) {
    fps = Number(values.fps);
    if (!Number.isFinite(fps) || fps <= 0) {
      console.error(`Invalid --fps value: ${values.fps}`);
      process.exitCode = 1;
      return;
    }
  }

  try {
    const summary = await renderToDirectory({
      artifactPath: resolve(values.artifact),
      outDir: resolve(values.out),
      fps,
      video: values.video === true,
      fontFiles: values['font-file'],
      onProgress: (message) => console.log(message),
    });
    console.log(
      `done: ${summary.manifest.frameCount} frames, ${summary.manifest.frames.length} frame records, ${summary.elapsedMs} ms`,
    );
  } catch (cause) {
    console.error(cause instanceof Error ? cause.message : String(cause));
    process.exitCode = 1;
  }
}

const invokedDirectly = process.argv[1] !== undefined
  && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;

if (invokedDirectly) {
  await main();
}
