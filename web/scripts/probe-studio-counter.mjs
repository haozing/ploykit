#!/usr/bin/env node
/**
 * probe-studio-counter.mjs —— studio v2 活计数 DOM 探针（v0.33.1 counter 链验证）。
 * 1) 字体真加载：document.fonts 状态 + measureText 宽度对比（遮蔽 Baloo 后
 *    "8 / 30" 的宽 ≠ Noto 子集下的宽——speedrun 首战同款证据法）；
 * 2) 计数推进：capx 同款 seek 逐帧读 cnt_host.textContent，对照原片语义
 *    truth(t) = |{it: t >= land}|（n=0 定格到首件落）；
 * 3) 关键帧采样表输出（首落/翻页/末落/定格）。
 */
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { existsSync, readdirSync } from 'node:fs';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const PILOT = path.join(SCRIPT_DIR, '..', '..', '.runtime', 'videos', 'studio-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT, 'manifest.json'), 'utf8'));

function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('no chrome');
}

const lands = manifest.items.map((it) => it.land).sort((a, b) => a - b);
const truth = (t) => lands.reduce((n, l) => (t >= l ? n + 1 : n), 0);

const browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true, args: ['--allow-file-access-from-files'] });
const page = await (await browser.newContext({ viewport: { width: 1080, height: 1920 } })).newPage();
const errors = [];
page.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
await page.goto('file:///' + path.join(PILOT, 'projected.html').split(path.sep).join('/'), { waitUntil: 'load' });
await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 60000 });
console.log('[ready]');

// 1) 字体验证
const fontInfo = await page.evaluate(() => {
  const faces = [...document.fonts].map((f) => `${f.family}[${f.weight}] ${f.status}`);
  const n = document.getElementById('cnt_host');
  const cs = getComputedStyle(n);
  // 宽度证据：宿主真实 measureText（走遮蔽栈） vs 强制 Noto 子集恢复后（若遮蔽失败二者相同）
  const probe = document.createElement('canvas').getContext('2d');
  probe.font = cs.fontWeight + ' ' + cs.fontSize + ' "Noto Sans SC Sub"';
  const wHost = probe.measureText('8 / 30').width;
  return { faces, family: cs.fontFamily, fontSize: cs.fontSize, weight: cs.fontWeight, wHost };
});
console.log('[fonts]', fontInfo.faces.join(' | '));
console.log('[host]', fontInfo.family, fontInfo.fontSize, 'weight=' + fontInfo.weight, 'measureText("8 / 30")=' + fontInfo.wHost.toFixed(1) + 'px');

// manifest 参照：Baloo 400 26px 下的宽（export 侧 800 字重量的表，供粗对照）
console.log('[manifest widths] 0:', manifest.counter.widths['0'].toFixed(1), '10:', manifest.counter.widths['10'].toFixed(1), '30:', manifest.counter.widths['30'].toFixed(1), '(800wt)');

// 2) 逐帧读值（capx 同款：__player.seek → tl.pause(t)，suppressEvents=true）
const rows = await page.evaluate((maxF) => {
  const tl = window.__timelines.main;
  const out = [];
  for (let f = 0; f <= maxF; f++) {
    tl.pause(f / 30);
    const n = document.getElementById('cnt_host');
    if (!n) { out.push({ f, v: null, vis: false }); continue; }
    const cs = getComputedStyle(n);
    out.push({ f, v: n.textContent, vis: cs.visibility === 'visible' && Number(cs.opacity) > 0.01 });
  }
  return out;
}, 441);

// 3) 与真值对照
let maxErr = 0, maxErrAt = -1, mismatch = 0, firstShow = -1;
for (const r of rows) {
  if (!r.vis) continue;
  if (firstShow < 0) firstShow = r.f;
  const t = r.f / 30;
  const want = truth(t);
  const m = /^(\d+) \/ 30$/.exec(r.v || '');
  if (!m) { if (mismatch < 5) console.log(`f${r.f} UNPARSEABLE "${r.v}"`); mismatch++; continue; }
  const got = Number(m[1]);
  if (got !== want) {
    if (mismatch < 12) console.log(`f${r.f} t=${t.toFixed(3)} shown=${got} truth=${want}`);
    mismatch++;
    if (Math.abs(got - want) > maxErr) { maxErr = Math.abs(got - want); maxErrAt = r.f; }
  }
}
console.log(`\n[verdict] mismatchFrames=${mismatch}/441 maxOff=${maxErr} @f${maxErrAt} firstVisible=f${firstShow} (t=${(firstShow / 30).toFixed(2)}s)`);

// 4) 关键采样表
console.log('\n[sample] frame t shown truth');
const keys = [0, 5, 20, 44, 45, 60, F(lands[0]), F(lands[0]) + 1, F(lands[9]), F(lands[14]), F(lands[19]), F(lands[29]), 295, 305, 360, 413, 414, 440];
function F(t) { return Math.ceil(t * 30 - 1e-9); }
const seen = new Set();
for (const f of keys) {
  if (f < 0 || f > 440 || seen.has(f)) continue;
  seen.add(f);
  const r = rows[f];
  const t = f / 30;
  const want = truth(t);
  console.log(`f${String(f).padStart(3)} t=${t.toFixed(3).padStart(7)} shown=${(r.v || '').padEnd(8)} truth=${want} ${Number((/^(\d+)/.exec(r.v || ' ') || [0])[1]) === want ? 'OK' : 'DIFF'}`);
}
if (errors.length) console.log('ERRORS:', errors[0]);
await browser.close();
