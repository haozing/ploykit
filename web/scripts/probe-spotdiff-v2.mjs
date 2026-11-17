#!/usr/bin/env node
/**
 * probe-spotdiff-v2.mjs —— spotdiff v2（clip 相机窗）DOM 探针。
 * 探点：
 *   A. clipwrap 几何（card_room / circle_k 的 wrapper 定位 = 卡窗，窗不随缩放动）
 *   B. card_room transform 逐帧推进：drift 中点缩放值、punch hold 峰值、
 *      pull 回落、段间连续（换算 s → 与相机关键帧对照）
 *   C. 圈 overlay 与房间同缩放（同 transform）
 *   D. f0 无 build 期 from 泄漏（card_room scale 应恰为 1）
 *   E. 可见性窗口（circle 只在自己 punch 窗口内可见）
 */
import { existsSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const PILOT = path.resolve(SCRIPT_DIR, '..', '..', '.runtime', 'videos', 'spotdiff-pilot');
const HTML = 'file:///' + path.join(PILOT, 'projected.html').replace(/\\/g, '/');

function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('no chrome');
}

const FPS = 30;
const t2f = (t) => Math.ceil(t * FPS - 1e-9);
// 关键时刻：f0 / drift 中点(5.3s) / drift 终(10.59) / punch0 推中(10.74)/hold(10.83)/拉回末(11.49) /
// punch1 hold(11.73) / punch3 hold(13.53) / punch4 hold(14.44) / 尾(15.5)
const PROBES = [
  [0.0, 'f0 无泄漏'], [5.3, 'drift 中点'], [10.59, 'drift 终态'],
  [10.74, 'p0 推中'], [10.83, 'p0 hold 峰'], [11.49, 'p0 拉回末'],
  [11.73, 'p1 hold'], [13.53, 'p3 hold 峰(s≈2.02)'], [14.44, 'p4 hold'],
  [15.5, '尾段静持'],
];

const browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
try {
  const page = await (await browser.newContext({ viewport: { width: 1080, height: 1920 } })).newPage();
  const errs = [];
  page.on('pageerror', (e) => errs.push(e.message));
  await page.goto(HTML, { waitUntil: 'load', timeout: 60_000 });
  await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 30_000 });
  console.log('[ready] ok');

  // A. clipwrap 几何（不随 seek 变）
  const wrapInfo = await page.evaluate(() => {
    const out = {};
    for (const id of ['room_hunt', 'room_punch', 'circle_0', 'circle_4']) {
      const w = document.getElementById('clipwrap-' + id);
      const n = document.getElementById(id);
      if (!w || !n) { out[id] = null; continue; }
      out[id] = { wrapLeft: w.style.left, wrapTop: w.style.top, wrapW: w.style.width, wrapH: w.style.height,
        clipPath: w.style.clipPath, nodeLeft: n.style.left, nodeTop: n.style.top, TO: n.style.transformOrigin };
    }
    return out;
  });
  console.log('[clipwrap]', JSON.stringify(wrapInfo, null, 1));

  for (const [t, label] of PROBES) {
    const f = t2f(t);
    const snap = await page.evaluate((fr) => {
      window.__player.seek(fr);
      const pick = {};
      for (const id of ['room_hunt', 'room_punch', 'circle_0', 'circle_1', 'circle_2', 'circle_3', 'circle_4']) {
        const n = document.getElementById(id);
        if (!n) continue;
        const cs = getComputedStyle(n);
        pick[id] = { vis: cs.visibility, op: Math.round(parseFloat(cs.opacity) * 1000) / 1000, tf: cs.transform };
      }
      return pick;
    }, f);
    const fmt = (id) => {
      const s = snap[id];
      if (!s) return `${id}:MISS`;
      if (s.tf === 'none') return `${id}:s=1,tx=0`;
      const mm = s.tf.match(/matrix\(([^)]+)\)/);
      if (!mm) return `${id}:${s.tf}`;
      const v = mm[1].split(',').map(Number);
      return `${id}:s=${v[0].toFixed(4)},tx=${v[4].toFixed(1)},${v[5].toFixed(1)}`;
    };
    const onStage = (id) => { const s = snap[id]; return s && s.vis === 'visible' && s.op > 0.01 ? 1 : 0; };
    const circles = [0, 1, 2, 3, 4].map((k) => `c${k}:${onStage('circle_' + k) ? 'V' : '-'}`).join('');
    console.log(`[f${f} t=${t}] ${label} | ${fmt('room_hunt')} | ${fmt('room_punch')} | circles ${circles}`);
  }
  if (errs.length) console.log('[pageerror]', errs.slice(0, 3).join(' | '));
} finally {
  await browser.close();
}
console.log('[done]');
