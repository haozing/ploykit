import { readdir, readFile } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { join } from 'node:path';
import { PNG } from 'pngjs';

/**
 * Compare two PNG sequences.
 *
 *   node scripts/compare-frames.mjs <frames-a> <frames-b> [options]
 *
 * Default is strict: every raw RGBA buffer must be byte-identical.
 *
 * Browser rasterization of an SVG image under a fractional CSS transform can
 * differ by one LSB depending on whether Chrome reuses a cached raster. Callers
 * that accept that bounded noise can opt in:
 *
 *   --max-delta=<n>        allow per-channel differences up to n (default 0)
 *   --max-diff-ratio=<r>   allow at most r of the pixels to differ within max-delta (default 0)
 *   --max-outlier-ratio=<r> allow at most r of the pixels to exceed max-delta entirely
 *                          (default 0). Text glyph edges under fractional transforms
 *                          can shift by one subpixel; cap that population by ratio.
 *
 * A frame is tolerated only when every bound holds; anything larger still fails.
 */

const rawArgs = process.argv.slice(2);
const options = { maxDelta: 0, maxDiffRatio: 0, maxOutlierRatio: 0 };
const positional = [];
for (const arg of rawArgs) {
  if (arg.startsWith('--max-delta=')) options.maxDelta = Number(arg.slice('--max-delta='.length));
  else if (arg.startsWith('--max-diff-ratio=')) options.maxDiffRatio = Number(arg.slice('--max-diff-ratio='.length));
  else if (arg.startsWith('--max-outlier-ratio=')) options.maxOutlierRatio = Number(arg.slice('--max-outlier-ratio='.length));
  else positional.push(arg);
}
const [dirA, dirB] = positional;
if (!dirA || !dirB) {
  console.error('usage: node scripts/compare-frames.mjs <frames-a> <frames-b> [--max-delta=<n>] [--max-diff-ratio=<r>] [--max-outlier-ratio=<r>]');
  process.exit(2);
}
if (!Number.isInteger(options.maxDelta) || options.maxDelta < 0
  || !Number.isFinite(options.maxDiffRatio) || options.maxDiffRatio < 0 || options.maxDiffRatio > 1
  || !Number.isFinite(options.maxOutlierRatio) || options.maxOutlierRatio < 0 || options.maxOutlierRatio > 1) {
  console.error('invalid tolerance options');
  process.exit(2);
}
const tolerant = options.maxDelta > 0 || options.maxDiffRatio > 0;

async function frames(dir) {
  const entries = await readdir(dir);
  return entries.filter((name) => /^frame[_-]\d+\.png$/u.test(name)).sort();
}

function measure(first, second) {
  let diffPixels = 0;
  let outlierPixels = 0;
  let maxDelta = 0;
  const total = first.width * first.height;
  for (let index = 0; index < first.data.length; index += 4) {
    let delta = 0;
    for (let channel = 0; channel < 4; channel += 1) {
      delta = Math.max(delta, Math.abs(first.data[index + channel] - second.data[index + channel]));
    }
    if (delta > 0) {
      diffPixels += 1;
      maxDelta = Math.max(maxDelta, delta);
      if (delta > options.maxDelta) outlierPixels += 1;
    }
  }
  const boundedPixels = diffPixels - outlierPixels;
  return {
    diffPixels,
    outlierPixels,
    boundedPixels,
    maxDelta,
    ratio: boundedPixels / total,
    outlierRatio: outlierPixels / total,
  };
}

const a = await frames(dirA);
const b = await frames(dirB);
if (a.length !== b.length) {
  console.error(`frame count differs: ${a.length} vs ${b.length}`);
  process.exit(1);
}
if (a.length === 0) {
  console.error('no frame-*.png files found');
  process.exit(1);
}

let mismatches = 0;
let toleratedFrames = 0;
let worst = { diffPixels: 0, maxDelta: 0, ratio: 0 };
let width = 0;
let height = 0;
for (let index = 0; index < a.length; index += 1) {
  const name = a[index];
  if (name !== b[index]) {
    console.error(`file order differs at ${index}: ${name} vs ${b[index]}`);
    process.exit(1);
  }
  const first = PNG.sync.read(await readFile(join(dirA, name)));
  const second = PNG.sync.read(await readFile(join(dirB, name)));
  width = first.width;
  height = first.height;
  if (first.width !== second.width || first.height !== second.height) {
    console.error(`${name}: size differs ${first.width}x${first.height} vs ${second.width}x${second.height}`);
    mismatches += 1;
    continue;
  }
  const hashA = createHash('sha256').update(first.data).digest('hex');
  const hashB = createHash('sha256').update(second.data).digest('hex');
  if (hashA === hashB) continue;

  const measured = measure(first, second);
  const withinBounds = measured.ratio <= options.maxDiffRatio
    && measured.outlierRatio <= options.maxOutlierRatio;
  if (withinBounds) {
    toleratedFrames += 1;
    if (measured.maxDelta > worst.maxDelta) worst = measured;
    else if (measured.maxDelta === worst.maxDelta && measured.diffPixels > worst.diffPixels) worst = measured;
    continue;
  }
  console.error(
    `${name}: raw RGBA differs (${hashA.slice(0, 12)} vs ${hashB.slice(0, 12)}; `
    + `max delta ${measured.maxDelta}, ${measured.diffPixels} pixels)`,
  );
  mismatches += 1;
}

if (mismatches > 0) {
  console.error(`FAIL: ${mismatches}/${a.length} frames differ`);
  process.exit(1);
}
if (toleratedFrames > 0) {
  console.log(
    `PASS: ${a.length} frames, ${width}x${height}, bounded AA tolerance `
    + `(${toleratedFrames} frame(s), max delta ${worst.maxDelta}, max ${worst.diffPixels} pixels, `
    + `outliers ${worst.outlierPixels}, ratio ${(worst.ratio * 100).toFixed(4)}%)`,
  );
} else {
  console.log(`PASS: ${a.length} frames, ${width}x${height}, raw RGBA identical`);
}
