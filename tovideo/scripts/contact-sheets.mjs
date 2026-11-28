#!/usr/bin/env node
/**
 * Contact sheets for the five reference projects (plan Task 9 Step 3).
 *
 * Samples 12 frames evenly across each project's `frames-a` PNG sequence and
 * tiles them 4x3 into one sheet per project, written to
 * `hyperframes-adapter/examples/out/contact-sheets/<project>-sheet.png`.
 * Labels are omitted on purpose: the sheet is visual-check material, not a
 * measurement artifact. Requires ffmpeg on PATH and a completed `--render`.
 *
 * Pure Node ESM; child processes use spawnSync with an argument array (no
 * shell strings), matching verify-video-packs.mjs discipline.
 */

import { spawnSync } from 'node:child_process';
import { mkdirSync, readdirSync, rmSync } from 'node:fs';
import { join } from 'node:path';

const ROOT = join(import.meta.dirname, '..');
const OUT = join(ROOT, 'hyperframes-adapter', 'examples', 'out');
const SHEETS = join(OUT, 'contact-sheets');
const PROJECTS = [
  'agent-intro',
  'agent-intro-vertical',
  'mcp-intro',
  'mcp-intro-vertical',
  'product-settings-tour',
];
const SAMPLES = 12;

function pngCount(dir) {
  return readdirSync(dir).filter((name) => name.startsWith('frame_') && name.endsWith('.png')).length;
}

function makeSheet(project, tmpDir) {
  const framesDir = join(OUT, project, 'frames-a');
  const total = pngCount(framesDir);
  if (total === 0) throw new Error(`${project}: frames-a has no PNG frames`);
  const step = Math.max(1, Math.floor(total / SAMPLES));
  const columns = 4;
  const rows = Math.ceil(SAMPLES / columns);
  const sheet = join(SHEETS, `${project}-sheet.png`);

  // Two steps instead of one select+tile pass: the single-pass variant only
  // flushed the first tile row (image2 + select + tile interaction), which the
  // visual judge correctly rejected as mostly-black grids.
  const select = spawnSync('ffmpeg', [
    '-y',
    '-i', join(framesDir, 'frame_%06d.png'),
    '-vf', `select='not(mod(n\\,${step}))'`,
    '-vsync', '0',
    join(tmpDir, `sample_%02d.png`),
  ], { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024 });
  if (select.status !== 0 || select.error !== undefined) {
    throw new Error(`${project}: frame sampling failed\n${select.stderr ?? ''}${String(select.error ?? '')}`);
  }
  const sampled = readdirSync(tmpDir).filter((name) => name.startsWith('sample_') && name.endsWith('.png'));
  if (sampled.length < SAMPLES) {
    throw new Error(`${project}: sampled only ${sampled.length}/${SAMPLES} frames (step ${step} of ${total})`);
  }

  const tile = spawnSync('ffmpeg', [
    '-y',
    '-framerate', '1',
    '-start_number', '1',
    '-i', join(tmpDir, 'sample_%02d.png'),
    '-vf', `scale=320:-1,tile=${columns}x${rows}`,
    '-frames:v', '1',
    sheet,
  ], { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024 });
  if (tile.status !== 0 || tile.error !== undefined) {
    throw new Error(`${project}: tiling failed\n${tile.stderr ?? ''}${String(tile.error ?? '')}`);
  }
  console.log(`[sheets] ${project}: ${total} frames, step ${step}, ${sampled.length} samples → ${sheet}`);
}

mkdirSync(SHEETS, { recursive: true });
let failed = 0;
for (const project of PROJECTS) {
  const tmpDir = join(SHEETS, `.tmp-${project}`);
  mkdirSync(tmpDir, { recursive: true });
  try {
    makeSheet(project, tmpDir);
  } catch (error) {
    failed += 1;
    console.error(`[sheets] FAIL ${String(error.message)}`);
  } finally {
    rmSync(tmpDir, { recursive: true, force: true });
  }
}
if (failed > 0) {
  console.error(`[sheets] FAIL: ${failed} project(s)`);
  process.exitCode = 1;
} else {
  console.log('[sheets] PASS: five contact sheets written');
}
