#!/usr/bin/env node
/**
 * probe-day-dom.mjs —— day-pilot projected.html DOM 探针。
 * v1 探点：窗口/可见性/交叉淡。
 * v2 追加：色罩元素的 computed mix-blend-mode / background / 几何（blend 生效验证）
 * + 关键时点像素抽样（乘法罩是否真把卡染色——读 canvas 前需截图，这里验 DOM 层）。
 */
import { existsSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const PILOT_DIR = path.resolve(SCRIPT_DIR, '..', '..', '.runtime', 'videos', 'day-pilot');
const HTML = 'file:///' + path.join(PILOT_DIR, 'projected.html').replace(/\\/g, '/');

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

// 探针时刻（秒）：含义
const PROBES = [
  [0.5, '开场：base+k0 罩+mist 全显 + cap 淡入中 + tray_p0'],
  [4.4, '清晨稳态：grade_k0+veil_k0+mist ~0.21 + stamp 6:12am'],
  [5.1, 'k0/k1 交叉淡中点：两 multiply 罩应各 ~0.5'],
  [6.9, '上午稳态：grade_k1（veil α=0.014 无元素）+ stamp 9:30am'],
  [9.4, '正午稳态：grade_k2+veil_k2 + stamp 12:00pm'],
  [10.15, 'k2/k3 缝中点'],
  [11.9, '黄昏稳态：grade_k3+veil_k3 + stamp 6:45pm'],
  [12.4, 'k3/k4 缝中点'],
  [13.8, '夜晚稳态：grade_k4+veil_k4（mul #6a74b0）+ stamp 11:02pm'],
  [14.3, 'loop 缝：k4 罩仍显 + k0 系 fadeIn 起步 + stamp 回 6:12am + tray 回 p0'],
  [14.7, 'loop 淡入中点：k0_loop 系 ≈0.5 + mist_loop ≈0.5'],
  [15.35, '末帧：k0_loop ≈1 + mist_loop ≈1（清晨）'],
];

async function main() {
  const browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
  const page = await (await browser.newContext({ viewport: { width: 1080, height: 1920 } })).newPage();
  await page.goto(HTML, { waitUntil: 'domcontentloaded', timeout: 60_000 });
  await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 30_000 });
  console.log('[ready] __player ready');
  for (const [t, label] of PROBES) {
    const f = t2f(t);
    await page.evaluate((ff) => window.__player.seek(ff), f);
    const state = await page.evaluate(() => {
      const out = [];
      for (const el of document.querySelectorAll('.el')) {
        const id = el.getAttribute('data-id') || el.id || '?';
        const cs = getComputedStyle(el);
        const vis = cs.visibility;
        const op = Number(cs.opacity);
        out.push({
          id, vis, op, display: cs.display,
          blend: cs.mixBlendMode,
          bg: (cs.backgroundColor || cs.background || '').slice(0, 40),
        });
      }
      return out;
    });
    const active = state.filter((s) => s.vis !== 'hidden' && s.display !== 'none' && s.op > 0.01);
    const brief = active.map((s) => {
      let tag = s.id;
      if (s.op < 0.99) tag += '(op' + s.op.toFixed(2) + ')';
      if (s.blend && s.blend !== 'normal') tag += '{' + s.blend + '}';
      return tag;
    }).join(' ');
    console.log(`f${String(f).padStart(3)} t=${t.toFixed(2).padStart(5)} | ${label}\n    visible: ${brief}`);
  }
  await browser.close();
}
main().catch((e) => { console.error(e); process.exit(1); });
