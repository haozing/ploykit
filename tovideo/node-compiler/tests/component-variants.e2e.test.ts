import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdir, mkdtemp, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { afterAll, describe, expect, it } from 'vitest';

import {
  computeSourceHash,
  computeVariantHash,
  NODE_CONSUMER_PROFILE,
  normalizeStyleProfile,
  styleProfileHash,
  validateComponentSource,
} from '../scripts/lib/component-source.js';

/**
 * Remediation plan Task 5: the author-time compiler CLI protocol, exercised
 * as a real subprocess (the Go adapter runs this same script through
 * TOVIDEO_COMPILER_PATH/TOVIDEO_COMPILER_SCRIPT). Contract:
 *
 *   compile-component.mts --source <file> --style <file> --viewport <WxH>
 *                         --fps <n> --asset-dir <dir> --out <dir>
 *
 * Success writes source.json / manifest.json / bundle.json / assets.json /
 * review.json into --out and exits 0. Failures exit non-zero with a
 * structured JSON error on stderr: 2 = input/validation, 3 = capability
 * unsupported (video-frame-sampling / video-playback are explicit non-goals
 * of this host), 1 = compile failure.
 */

const repoRoot = join(import.meta.dirname, '..');
const scriptPath = join(repoRoot, 'scripts', 'compile-component.mts');
// tsx is hoisted to the tovideo workspace root (tovideo/node_modules).
const tsxCli = join(repoRoot, '..', 'node_modules', 'tsx', 'dist', 'cli.mjs');

interface CliResult {
  status: number;
  stdout: string;
  stderr: string;
}

async function runCli(args: string[]): Promise<CliResult> {
  return await new Promise((resolvePromise, rejectPromise) => {
    const child = spawn(process.execPath, [tsxCli, scriptPath, ...args], {
      cwd: repoRoot,
      env: { ...process.env },
    });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (chunk: Buffer) => { stdout += chunk.toString('utf8'); });
    child.stderr.on('data', (chunk: Buffer) => { stderr += chunk.toString('utf8'); });
    child.on('error', rejectPromise);
    child.on('close', (status) => {
      resolvePromise({ status: status ?? -1, stdout, stderr });
    });
  });
}

const tempDirs: string[] = [];

async function makeTemp(prefix: string): Promise<string> {
  const dir = await mkdtemp(join(tmpdir(), `t5-${prefix}-`));
  tempDirs.push(dir);
  return dir;
}

async function writeJson(dir: string, name: string, value: unknown): Promise<string> {
  const path = join(dir, name);
  await writeFile(path, JSON.stringify(value, null, 2), 'utf8');
  return path;
}

afterAll(async () => {
  await Promise.all(tempDirs.map((dir) => rm(dir, { recursive: true, force: true })));
});

const VECTOR_CONTEXT = {
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
  assets: {},
  measurements: {},
};

function heroSource() {
  return {
    workspaceId: 'ws-components',
    definitionRef: 'hero-title@3',
    kind: 'node',
    inputs: { title: 'Agent 创作', subtitle: '组件变体' },
    context: VECTOR_CONTEXT,
  };
}

const inkStyle = {
  name: 'ink',
  version: '1',
  node: { name: 'default', version: '1' },
  visual: {
    background: 'transparent', text: '#101828', accent: '#FF3D8A',
    muted: '#667085', surface: '#FFFFFF', stroke: '#D0D5DD',
  },
  typography: { family: 'Noto Sans SC', weight: '600', scale: 1.25, lineHeight: 1.4 },
  layout: { safeMargin: 64, gap: 24, blockHeight: 160, small: 24, medium: 40, large: 64 },
  motion: { mood: 'calm', enter: 'fade-rise', exit: 'fade', easing: 'ease-out', durationFrames: 12 },
};

async function compileOnce(tag: string, source: unknown, style: unknown, viewport: string, fps: string) {
  const work = await makeTemp(tag);
  const sourcePath = await writeJson(work, 'source.json', source);
  const stylePath = await writeJson(work, 'style.json', style);
  const assetDir = join(work, 'assets');
  const outDir = join(work, 'out');
  const result = await runCli([
    '--source', sourcePath,
    '--style', stylePath,
    '--viewport', viewport,
    '--fps', fps,
    '--asset-dir', assetDir,
    '--out', outDir,
  ]);
  return { work, outDir, result };
}

describe('compile-component CLI: the Go adapter protocol', () => {
  it('compiles a node source into the five protocol outputs', async () => {
    const { outDir, result } = await compileOnce('cli-ok', heroSource(), inkStyle, '1080x1920', '30');
    expect(result.status).toBe(0);

    const names = (await readdir(outDir)).sort();
    expect(names).toEqual(['assets.json', 'bundle.json', 'manifest.json', 'review.json', 'source.json']);

    // source.json is the RAW component source: recompilable, byte-faithful.
    const sourceRoundtrip = JSON.parse(await readFile(join(outDir, 'source.json'), 'utf8'));
    expect(sourceRoundtrip).toEqual(heroSource());

    const manifest = JSON.parse(await readFile(join(outDir, 'manifest.json'), 'utf8'));
    const bundleText = await readFile(join(outDir, 'bundle.json'), 'utf8');
    expect(manifest.consumerProfile).toBe(NODE_CONSUMER_PROFILE);
    expect(manifest.artifactProtocol).toBe('9');
    expect(manifest.bundleKey).toBe(`video/${heroSource().workspaceId}/nodes/${manifest.bundleHash}.bundle.json`);
    expect(createHash('sha256').update(bundleText, 'utf8').digest('hex')).toBe(manifest.bundleBytesSha256);
    expect(manifest.events.enter).toBeDefined();

    const assets = JSON.parse(await readFile(join(outDir, 'assets.json'), 'utf8'));
    expect(Array.isArray(assets.assets)).toBe(true);
    expect(Array.isArray(assets.fontFamilies)).toBe(true);

    const review = JSON.parse(await readFile(join(outDir, 'review.json'), 'utf8'));
    const source = validateComponentSource(heroSource());
    const style = normalizeStyleProfile(inkStyle);
    expect(review.status).toBe('ok');
    expect(review.sourceHash).toBe(computeSourceHash(source));
    expect(review.variantHash).toBe(computeVariantHash({
      sourceHash: review.sourceHash,
      styleHash: styleProfileHash(style),
      viewport: { width: 1080, height: 1920 },
      fps: 30,
      consumerProfile: NODE_CONSUMER_PROFILE,
    }));
    expect(review.manifestKey).toBe(manifest.manifestKey);
    expect(review.bundleHash).toBe(manifest.bundleHash);
    expect(review.degraded).toEqual([]);
  }, 120_000);

  it('compiles the same inputs to byte-identical outputs (determinism)', async () => {
    const first = await compileOnce('cli-det-a', heroSource(), inkStyle, '1080x1920', '30');
    const second = await compileOnce('cli-det-b', heroSource(), inkStyle, '1080x1920', '30');
    expect(first.result.status).toBe(0);
    expect(second.result.status).toBe(0);
    const bundleA = await readFile(join(first.outDir, 'bundle.json'), 'utf8');
    const bundleB = await readFile(join(second.outDir, 'bundle.json'), 'utf8');
    expect(bundleB).toBe(bundleA);
    const manifestA = await readFile(join(first.outDir, 'manifest.json'), 'utf8');
    const manifestB = await readFile(join(second.outDir, 'manifest.json'), 'utf8');
    expect(manifestB).toBe(manifestA);
  }, 180_000);

  it('produces a different variantHash for a different style with the same sourceHash', async () => {
    const ink = await compileOnce('cli-style-a', heroSource(), inkStyle, '1080x1920', '30');
    const midnightStyle = {
      ...inkStyle,
      name: 'midnight',
      node: { name: 'dark-studio', version: 'v1' },
    };
    const night = await compileOnce('cli-style-b', heroSource(), midnightStyle, '1080x1920', '30');
    expect(ink.result.status).toBe(0);
    expect(night.result.status).toBe(0);
    const inkReview = JSON.parse(await readFile(join(ink.outDir, 'review.json'), 'utf8'));
    const nightReview = JSON.parse(await readFile(join(night.outDir, 'review.json'), 'utf8'));
    expect(nightReview.variantHash).not.toBe(inkReview.variantHash);
    expect(nightReview.sourceHash).toBe(inkReview.sourceHash);
  }, 180_000);

  it('cannot smuggle video content through the local-file CLI path (no package outputs)', async () => {
    // video-clip@3 in default (video) mode needs a video asset with media
    // metadata. The CLI's local-file provider (assets-local-svg) accepts
    // SVG/PNG/JPEG/WebP only and publishes no media metadata, so a video
    // source fails compilation ASSET_MEDIA_METADATA_MISSING before any
    // package exists — the CLI path physically cannot emit a
    // video-capability bundle. (The explicit CAPABILITY_UNSUPPORTED verdict
    // on such an artifact is pinned at lib level in component-source.test.ts
    // via the provider seam, and the Go ingest gate enforces it a third
    // time.) Here we pin the CLI-side behavior: exit 1, structured error, no
    // package outputs, durable rejected review.
    const work = await makeTemp('cli-cap');
    const assetDir = join(work, 'assets');
    await mkdir(assetDir, { recursive: true });
    await writeFile(join(assetDir, 'clip.svg'), '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 120"><rect width="120" height="120" fill="#123"/></svg>', 'utf8');
    await writeFile(join(assetDir, 'assets.json'), JSON.stringify({ clip: 'clip.svg' }), 'utf8');
    const sourcePath = await writeJson(work, 'source.json', {
      workspaceId: 'ws-components',
      definitionRef: 'video-clip@3',
      kind: 'node',
      inputs: { asset: 'clip' },
      context: { algorithmSetVersion: 'studio-default@4', seed: 42, assets: { clip: 'video/ws-components/assets/clip.svg' }, measurements: {} },
    });
    const stylePath = await writeJson(work, 'style.json', inkStyle);
    const outDir = join(work, 'out');
    const result = await runCli([
      '--source', sourcePath,
      '--style', stylePath,
      '--viewport', '1080x1920',
      '--fps', '30',
      '--asset-dir', assetDir,
      '--out', outDir,
    ]);
    expect(result.status).toBe(1);
    const failure = JSON.parse(result.stderr.trim());
    expect(failure.error.code).toBe('COMPILE_FAILED');
    const names = await readdir(outDir);
    expect(names).not.toContain('manifest.json');
    expect(names).not.toContain('bundle.json');
    // Rejection evidence is durable for the Task 15 review gate.
    const review = JSON.parse(await readFile(join(outDir, 'review.json'), 'utf8'));
    expect(review.status).toBe('rejected');
    expect(review.reasons[0].code).toBe('COMPILE_FAILED');
  }, 120_000);

  it('fails with exit 2 on usage errors (missing arg, malformed viewport)', async () => {
    const work = await makeTemp('cli-usage');
    const sourcePath = await writeJson(work, 'source.json', heroSource());
    const stylePath = await writeJson(work, 'style.json', inkStyle);
    const missing = await runCli([
      '--source', sourcePath,
      '--style', stylePath,
      '--viewport', '1080x1920',
      '--asset-dir', join(work, 'assets'),
      '--out', join(work, 'out'),
    ]);
    expect(missing.status).toBe(2);
    expect(JSON.parse(missing.stderr.trim()).error.code).toBe('USAGE_INVALID');

    const badViewport = await runCli([
      '--source', sourcePath,
      '--style', stylePath,
      '--viewport', 'big',
      '--fps', '30',
      '--asset-dir', join(work, 'assets'),
      '--out', join(work, 'out2'),
    ]);
    expect(badViewport.status).toBe(2);
    expect(JSON.parse(badViewport.stderr.trim()).error.code).toBe('USAGE_INVALID');
  }, 60_000);

  it('freezes a free-scene source through the same protocol', async () => {
    const source = {
      workspaceId: 'ws-components',
      definitionRef: 'free-scene@1',
      kind: 'free-scene',
      inputs: {
        name: 'scene-card',
        // viewBox aspect matches the 1080x1920 viewport (90:160 = 0.5625).
        svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 90 160"><circle cx="45" cy="80" r="36" fill="#dcfce7"/></svg>',
        motion: 'none',
      },
      context: VECTOR_CONTEXT,
    };
    const { outDir, result } = await compileOnce('cli-free', source, inkStyle, '1080x1920', '30');
    expect(result.status).toBe(0);
    const manifest = JSON.parse(await readFile(join(outDir, 'manifest.json'), 'utf8'));
    expect(manifest.nodeId).toBe('scene-card');
    const review = JSON.parse(await readFile(join(outDir, 'review.json'), 'utf8'));
    expect(review.artifactKind).toBe('node-bundle');
    expect(review.consumerProfile).toBe(NODE_CONSUMER_PROFILE);
  }, 120_000);
});
