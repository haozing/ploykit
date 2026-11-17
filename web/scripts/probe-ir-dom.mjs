#!/usr/bin/env node
/**
 * probe-ir-dom.mjs —— Video Studio 投影 HTML 的 DOM 探针（通用，两概念共用）。
 * 打开 projected.html（file://），等 __player.ready，逐帧 seek 后扫 .el 元素的
 * computedStyle/transform，输出指定帧的可见元素清单 + 截图。
 * 用法：node web/scripts/probe-ir-dom.mjs <pilotDir> <frame,...> [outPrefix]
 */
import { mkdirSync, writeFileSync, existsSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');

const pilotDir = process.argv[2];
const framesArg = process.argv[3] || '0,60,200,400';
const prefix = process.argv[4] || 'probe';
if (!pilotDir) { console.error('usage: probe-ir-dom.mjs <pilotDir> <frames csv> [prefix]'); process.exit(2); }
const frames = framesArg.split(',').map((s) => parseInt(s, 10));

function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  const dirs = readdirSync(base)
    .filter((d) => /^chromium-\d+$/.test(d))
    .sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) {
    for (const sub of ['chrome-win64', 'chrome-win']) {
      const exe = path.join(base, d, sub, 'chrome.exe');
      if (existsSync(exe)) return exe;
    }
  }
  throw new Error('no chrome');
}

const html = `file:///${path.join(pilotDir, 'projected.html').replace(/\\/g, '/')}`;
const browser = await pw.chromium.launch({
  executablePath: findChromium(),
  headless: true,
  args: ['--allow-file-access-from-files'],
});
const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
const errs = [];
page.on('pageerror', (e) => errs.push(e.message));
page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text()); });
await page.goto(html, { waitUntil: 'load', timeout: 60_000 });

// 等 ready（图片 decode 全完成才置位）
await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 60_000 });
console.log('[ready] ok');

for (const f of frames) {
  const info = await page.evaluate((fr) => {
    window.__player.seek(fr);
    const els = [];
    for (const node of document.querySelectorAll('.el')) {
      const cs = getComputedStyle(node);
      const visible = cs.visibility !== 'hidden' && parseFloat(cs.opacity) > 0.01;
      if (!visible) continue;
      els.push({
        id: node.id,
        z: cs.zIndex,
        op: (Math.round(parseFloat(cs.opacity) * 1000) / 1000),
        clip: node.id.startsWith('st_') || node.id.startsWith('ck_') || node.id.startsWith('tray'),
      });
    }
    els.sort((a, b) => Number(a.z) - Number(b.z));
    return {
      frame: fr,
      total: document.querySelectorAll('.el').length,
      visible: els.length,
      els: els.map((e) => `${e.id}(${e.z},${e.op})`),
      err: window.__player.error || null,
    };
  }, f);
  console.log(`[f${f}] visible ${info.visible}/${info.total}${info.err ? ' ERR=' + info.err : ''}`);
  console.log('   ', info.els.slice(0, 14).join(' '), info.els.length > 14 ? `… +${info.els.length - 14}` : '');
  const shot = path.join(pilotDir, `${prefix}-f${String(f).padStart(3, '0')}.png`);
  await page.screenshot({ path: shot, clip: { x: 0, y: 0, width: 1080, height: 1920 } });
}
if (errs.length) console.log(`[warn] page errors ×${errs.length}: ${errs.slice(0, 3).join(' | ')}`);
await browser.close();
console.log('[done]');
