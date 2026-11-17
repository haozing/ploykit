#!/usr/bin/env node
/**
 * psnr-v2.mjs —— v2 成片 PSNR 三时点对比（对原片 speedrun-v4.mp4 + 对 v1 成片）。
 * 时点沿用 v1 验收：1.0s（早，GO+首件）/ 4.2s（中，罚时+splits）/ 7.5s（晚，WR+礼花）。
 * 输出逐帧 PSNR + RGB 均差（与 v1 报告口径一致）。
 */
import { spawnSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT = path.join(ROOT, '.runtime', 'videos', 'speedrun-pilot');
const ORIG = path.join(ROOT, '.runtime', 'videos', 'speedrun', 'speedrun-v4.mp4');
const V1 = path.join(PILOT, 'speedrun-studio-final.mp4');
const V2 = path.join(PILOT, 'speedrun-studio-final-v2.mp4');

// ffmpeg 提帧（png）→ 手算 PSNR（用 ffmpeg 的 psnr filter 也行，但要对齐帧号：
// 原片 20fps、成片 30fps —— 按 wall-clock 时间 -ss 取帧即可，容差 ±1 帧）
function grab(mp4, t, out) {
  const r = spawnSync('ffmpeg', ['-y', '-loglevel', 'error', '-ss', String(t), '-i', mp4, '-frames:v', '1', out], { encoding: 'utf8' });
  if (r.status !== 0) throw new Error(`grab failed ${mp4}@${t}: ${r.stderr}`);
  return out;
}

function psnr(aPng, bPng) {
  // 借 ffmpeg 的 psnr filter（单帧图对图）
  const r = spawnSync('ffmpeg', ['-i', aPng, '-i', bPng, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8' });
  const m = (r.stderr || '').match(/average:([\d. inf]+)/);
  return m ? m[1] : 'ERR';
}
function mse(aPng, bPng) {
  // 用 ffmpeg signalstats 的 YAVG？—— 简化：Python 后处理。这里返回 null，Python 侧算。
  return null;
}

const times = [1.0, 4.2, 7.5];
const table = [];
for (const t of times) {
  grab(ORIG, t, path.join(PILOT, `_o2-${t}.png`));
  grab(V1, t, path.join(PILOT, `_a1-${t}.png`));
  grab(V2, t, path.join(PILOT, `_m2-${t}.png`));
  const p1 = psnr(path.join(PILOT, `_o2-${t}.png`), path.join(PILOT, `_a1-${t}.png`));
  const p2 = psnr(path.join(PILOT, `_o2-${t}.png`), path.join(PILOT, `_m2-${t}.png`));
  const p12 = psnr(path.join(PILOT, `_a1-${t}.png`), path.join(PILOT, `_m2-${t}.png`));
  console.log(`t=${t}s  v2-vs-orig=${p2} dB   v1-vs-orig=${p1} dB   v2-vs-v1=${p12} dB`);
  table.push({ t, p1, p2, p12 });
}
