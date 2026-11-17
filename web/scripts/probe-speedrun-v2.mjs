#!/usr/bin/env node
/**
 * probe-speedrun-v2.mjs —— v2 计时器原生链 DOM 探针。
 * capx 同款 seek（tl.pause(t,false)）逐帧读 tmr_host textContent：
 *  - 0.5s/5s/10s 采样点值 vs 原片 timerVal 真值
 *  - 罚时刻 4.14s（f124-126）跳变行为
 *  - v=10 交叉（f60 附近）格式
 *  - 定格 5.9s（f177+）
 *  - 全程断言：显示值与真值偏差统计
 */
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';
import { existsSync, readdirSync } from 'node:fs';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT = path.join(ROOT, '.runtime', 'videos', 'speedrun-pilot');

const FPS = 30;
const TS = { itemStart: 0.85, runEnd: 5.9, penaltyAt: 4.14, penalty: 2.0, wrFinal: 23.87,
  timerScale: (23.87 - 2.0) / (5.9 - 0.85) };
const timerVal = (t) => t >= TS.runEnd ? TS.wrFinal
  : Math.max(0, (t - TS.itemStart) * TS.timerScale + (t >= TS.penaltyAt ? TS.penalty : 0));
const fmtTrue = (v) => '0:' + v.toFixed(2).padStart(5, '0');

function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('no chrome');
}

const browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true, args: ['--allow-file-access-from-files'] });
const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
await page.goto('file:///' + path.join(PILOT, 'projected.html').split(path.sep).join('/'), { waitUntil: 'load' });
await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 60000 });
console.log('[ready]');

// 字体确认
const fontInfo = await page.evaluate(() => {
  const faces = [...document.fonts].map((f) => `${f.family}[${f.weight}] ${f.status}`);
  const n = document.getElementById('tmr_host');
  return { faces, cs: getComputedStyle(n).fontFamily, fs: getComputedStyle(n).fontSize };
});
console.log('[font]', fontInfo.faces.join(' | '));
console.log('[host]', fontInfo.cs, fontInfo.fs);

// capx 同款逐帧 seek
const rows = await page.evaluate(() => {
  const tl = window.__timelines.main;
  const out = [];
  for (let f = 0; f <= 190; f++) {
    tl.pause(f / 30, false);
    const n = document.getElementById('tmr_host');
    out.push({ f, v: n.textContent });
  }
  return out;
});

// 与真值对照
let maxDev = 0, maxDevAt = -1, bad = 0;
const parse = (s) => { const m = /^0:(\d+)\.(\d+)$/.exec(s); return m ? Number(m[1] + '.' + m[2]) : NaN; };
for (const r of rows) {
  const t = r.f / FPS;
  if (t > 6.05) break; // still 接管后不管
  const truth = timerVal(t);
  const shown = parse(r.v);
  if (Number.isNaN(shown)) { console.log(`f${r.f} t=${t.toFixed(2)}s UNPARSEABLE "${r.v}"`); bad++; continue; }
  const dev = Math.abs(shown - truth);
  if (dev > maxDev) { maxDev = dev; maxDevAt = r.f; }
}
console.log(`\n[deviation] max=${maxDev.toFixed(2)}s-timer @f${maxDevAt} (${(maxDevAt / FPS).toFixed(2)}s), unparseable=${bad}`);

// 关键采样点打印
console.log('\n[sample] frame t shown truth(match)');
for (const f of [0, 10, 26, 30, 45, 60, 61, 62, 95, 96, 123, 124, 125, 126, 127, 150, 176, 177, 178, 185]) {
  const t = f / FPS;
  const r = rows[f];
  const truth = fmtTrue(timerVal(t));
  console.log(`f${String(f).padStart(3)} ${(t).toFixed(3).padStart(6)}s shown=${r.v.padEnd(8)} truth=${truth.padEnd(8)} ${r.v === truth ? 'OK' : 'DIFF'}`);
}

// 偏差分布（>1 计时秒的帧）
const dist = {};
for (const r of rows) {
  const t = r.f / FPS;
  if (t > 6.05) break;
  const dev = Math.abs(parse(r.v) - timerVal(t));
  const b = dev < 0.01 ? '<0.01' : dev < 0.1 ? '<0.1' : dev < 0.5 ? '<0.5' : dev < 1 ? '<1' : '>=1';
  dist[b] = (dist[b] || 0) + 1;
}
console.log('\n[dist]', JSON.stringify(dist));
await browser.close();
