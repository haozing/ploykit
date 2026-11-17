#!/usr/bin/env node
/**
 * build-advent-ir.mjs —— 「Advent 倒计时」原生 IR（TOP12 #6）。
 *
 * 量产线第一个**原生概念**（非旧脚本移植）：零烘焙、零 Playwright——
 * pack 贴纸直接作 image 元素（object-fit:contain 自适配格子），文字用
 * 原生 text，动效全 atFrame。验证「作者直写 IR」路径的极限简度。
 *
 * 分镜（~13.4s @30fps）：
 *   0-2s     hook 淡入 "24 days of stickers."
 *   2-11.1s  24 贴纸 6×4 网格逐格盖章 pop（0.38s 间隔，scaleIn back.out + rotate 回正）
 *   11.1-13.4s 尾行淡入 "the advent calendar you can print."
 *
 * 用法：node web/scripts/build-advent-ir.mjs
 * 产物：.runtime/videos/advent-pilot/ir.json
 */
import { readdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'advent-pilot');

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const POP_EVERY = 0.38;
const START = 2.0;
const TOTAL = START + 24 * POP_EVERY + 2.3; // ≈13.4
const DUR_FRAMES = Math.ceil(TOTAL * FPS);
const END = DUR_FRAMES - 1;
const POP_FR = Math.round(0.28 * FPS); // 8f

// 6×4 网格（cell 150 gap 12，x0=60，y0=430）
const CELL = 150, GAP = 12, X0 = 60, Y0 = 430;

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 背景：深圣诞绿 */
elements.push({ id: 'el_bg', type: 'shape', color: '#1c3328', x: 0, y: 0, w: 1080, h: 1920, z: 0 });

/* 2) hook（原生 text） */
elements.push({ id: 'el_hook', type: 'text', text: '24 days of stickers.',
  color: '#f4ead8', fontSize: 64, x: 90, y: 240, w: 900, h: 80, z: 50,
  startFrame: 0, endFrame: END,
  animations: [
    { id: nid('fi'), type: 'fadeIn', durationFrames: 9, easing: 'power2.out' },
    { id: nid('sc'), type: 'scaleIn', fromValue: 1.2, toValue: 1, durationFrames: 9, easing: 'back.out', atFrame: 0 },
  ] });

/* 3) 24 贴纸网格 pop（pack 原图直用，contain 自适配） */
const files = readdirSync(path.join(PILOT_DIR, 'assets')).filter((f) => /^piece-\d+\.webp$/.test(f)).sort();
if (files.length !== 24) throw new Error(`expect 24 stickers, got ${files.length}`);
for (let i = 0; i < 24; i++) {
  const col = i % 6, row = Math.floor(i / 6);
  const at = START + i * POP_EVERY;
  elements.push({
    id: `day_${i + 1}`, type: 'image', src: `video/advent/${files[i]}`,
    x: X0 + col * (CELL + GAP), y: Y0 + row * (CELL + GAP), w: CELL, h: CELL, z: 10,
    startFrame: F(at), endFrame: END,
    animations: [
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.1, toValue: 1, durationFrames: POP_FR, easing: 'back.out', atFrame: F(at) },
      { id: nid('rt'), type: 'rotate', fromValue: -14 + (i % 5) * 7, toValue: 0, durationFrames: POP_FR, easing: 'power2.out', atFrame: F(at) },
    ],
  });
}

/* 4) 尾行 CTA（原生 text） */
const tailAt = START + 24 * POP_EVERY + 0.2;
elements.push({ id: 'el_tail', type: 'text', text: 'the advent calendar you can print.',
  color: '#f4ead8', fontSize: 44, x: 90, y: 1160, w: 900, h: 60, z: 50,
  startFrame: F(tailAt), endFrame: END,
  animations: [
    { id: nid('fi'), type: 'fadeIn', durationFrames: 10, easing: 'power2.out' },
    { id: nid('sc'), type: 'scaleIn', fromValue: 0.92, toValue: 1, durationFrames: 10, easing: 'back.out', atFrame: F(tailAt) },
  ] });

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: TOTAL },
  script: '24 days of stickers. the advent calendar you can print.',
  words: [], effects: [], elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=0 frames=${DUR_FRAMES} total=${TOTAL.toFixed(2)}s → ${path.join(PILOT_DIR, 'ir.json')}`);
