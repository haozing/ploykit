/**
 * Determinism check: render the same artifact twice into two directories and
 * compare, frame by frame:
 *   - raw RGBA SHA-256 (the determinism basis),
 *   - the SVG document hash,
 *   - the manifest (no output paths are embedded, so byte equality is valid).
 *
 * PNG bytes are compared as informational output only; they are an encoding
 * artifact, not the contract.
 *
 *   tsx check.ts --artifact <file> [--fps <n>] [--out <baseDir>]
 *
 * Exits non-zero on any mismatch.
 */

import { createHash } from 'node:crypto';
import { mkdir, readFile, rm } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';

import { renderToDirectory, type RenderManifest } from './render.js';

const here = dirname(fileURLToPath(import.meta.url));

interface RunResult {
  dir: string;
  manifest: RenderManifest;
  manifestText: string;
  frameFileNames: string[];
  pngSha256: string[];
}

function sha256(data: string | Uint8Array): string {
  return createHash('sha256').update(data).digest('hex');
}

async function runRender(artifactPath: string, dir: string, fps: number | undefined): Promise<RunResult> {
  await rm(dir, { recursive: true, force: true });
  await mkdir(dir, { recursive: true });
  const summary = await renderToDirectory({
    artifactPath,
    outDir: dir,
    fps,
    onProgress: (message) => console.log(`  [${dir}] ${message}`),
  });
  const manifestText = await readFile(summary.manifestPath, 'utf8');
  const fileNames: string[] = [];
  for (const frame of summary.manifest.frames) {
    fileNames.push(`frame-${String(frame.frame).padStart(4, '0')}.png`);
  }
  const pngSha256: string[] = [];
  for (const fileName of fileNames) {
    pngSha256.push(sha256(await readFile(join(dir, fileName))));
  }
  return {
    dir,
    manifest: summary.manifest,
    manifestText,
    frameFileNames: fileNames,
    pngSha256,
  };
}

function firstDifference(a: readonly string[], b: readonly string[], limit = 5): string[] {
  const output: string[] = [];
  const length = Math.max(a.length, b.length);
  for (let index = 0; index < length && output.length < limit; index += 1) {
    if (a[index] !== b[index]) {
      output.push(`  frame ${index}: A=${a[index] ?? '<missing>'} B=${b[index] ?? '<missing>'}`);
    }
  }
  return output;
}

function usage(): string {
  return [
    'Usage: tsx check.ts --artifact <file> [--fps <n>] [--out <baseDir>]',
    '',
    '  --artifact, -a  Leaf NodeArtifact JSON or recursive ArtifactBundle JSON',
    '  --fps           Output frame rate passed to both runs (default: artifact)',
    '  --out, -o       Base directory; runs go to <base>/run-a and <base>/run-b',
    '                  (default: renderer/out/check)',
    '  --help, -h      Show this help',
  ].join('\n');
}

async function main(): Promise<void> {
  const { values } = parseArgs({
    options: {
      artifact: { type: 'string', short: 'a' },
      out: { type: 'string', short: 'o' },
      fps: { type: 'string' },
      help: { type: 'boolean', short: 'h', default: false },
    },
    allowPositionals: false,
  });

  if (values.help === true) {
    console.log(usage());
    return;
  }
  if (values.artifact === undefined) {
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

  const artifactPath = resolve(values.artifact);
  const baseDir = values.out !== undefined ? resolve(values.out) : join(here, 'out', 'check');
  const dirA = join(baseDir, 'run-a');
  const dirB = join(baseDir, 'run-b');

  console.log(`artifact: ${artifactPath}`);
  console.log(`run A:    ${dirA}`);
  console.log(`run B:    ${dirB}`);

  let a: RunResult;
  let b: RunResult;
  try {
    console.log('\n[run A]');
    a = await runRender(artifactPath, dirA, fps);
    console.log('\n[run B]');
    b = await runRender(artifactPath, dirB, fps);
  } catch (cause) {
    console.error(cause instanceof Error ? cause.message : String(cause));
    process.exitCode = 1;
    return;
  }

  const problems: string[] = [];
  if (a.manifest.frameCount !== b.manifest.frameCount) {
    problems.push(`frameCount differs: A=${a.manifest.frameCount} B=${b.manifest.frameCount}`);
  }
  if (a.manifest.viewport.width !== b.manifest.viewport.width
    || a.manifest.viewport.height !== b.manifest.viewport.height) {
    problems.push('viewport differs between runs');
  }
  if (a.manifest.frames.length !== b.manifest.frames.length) {
    problems.push(`manifest frame record count differs: A=${a.manifest.frames.length} B=${b.manifest.frames.length}`);
  }

  const rgbaA = a.manifest.frames.map((frame) => frame.rgbaSha256);
  const rgbaB = b.manifest.frames.map((frame) => frame.rgbaSha256);
  const svgA = a.manifest.frames.map((frame) => frame.svgSha256);
  const svgB = b.manifest.frames.map((frame) => frame.svgSha256);

  if (rgbaA.length !== rgbaB.length) {
    problems.push('raw RGBA hash lists have different lengths');
  }
  const rgbaDiffs = firstDifference(rgbaA, rgbaB);
  if (rgbaDiffs.length > 0) problems.push(`raw RGBA mismatches:\n${rgbaDiffs.join('\n')}`);

  const svgDiffs = firstDifference(svgA, svgB);
  if (svgDiffs.length > 0) problems.push(`SVG hash mismatches:\n${svgDiffs.join('\n')}`);

  const manifestEqual = a.manifestText === b.manifestText;
  if (!manifestEqual) problems.push('manifest.json bytes differ after normalizing (no output paths are embedded)');

  const pngDiffs = firstDifference(a.pngSha256, b.pngSha256);
  const pngEqual = pngDiffs.length === 0;

  console.log('\n--- determinism result ---');
  console.log(`frames compared: ${rgbaA.length}`);
  console.log(`frameCount:      ${a.manifest.frameCount}`);
  console.log(`viewport:        ${a.manifest.viewport.width}x${a.manifest.viewport.height}`);
  console.log(`fps:             ${a.manifest.fps}`);
  console.log(`manifest:        ${manifestEqual ? 'IDENTICAL' : 'DIFFERENT'}`);
  console.log(`SVG hashes:      ${svgDiffs.length === 0 ? 'IDENTICAL' : 'DIFFERENT'}`);
  console.log(`raw RGBA hashes: ${rgbaDiffs.length === 0 ? 'IDENTICAL' : 'DIFFERENT'}`);
  console.log(`PNG bytes:       ${pngEqual ? 'IDENTICAL (informational)' : 'DIFFERENT (informational, not a failure)'}`);

  if (problems.length > 0) {
    console.log('\nRESULT: FAIL');
    for (const problem of problems) console.log(`- ${problem}`);
    process.exitCode = 1;
    return;
  }
  console.log('\nRESULT: PASS - two independent renders produced identical frame pixels.');
}

const invokedDirectly = process.argv[1] !== undefined
  && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;

if (invokedDirectly) {
  await main();
}
