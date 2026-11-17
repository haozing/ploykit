#!/usr/bin/env node
/** probe-v2-visual.mjs —— v2 计时器视觉截图（探针帧 + 区域放大） */
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';
import { existsSync, readdirSync } from 'node:fs';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT = path.join(ROOT, '.runtime', 'videos', 'speedrun-pilot');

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
const page = await (await browser.newContext({ viewport: { width: 1080, height: 1920 }, deviceScaleFactor: 1 })).newPage();
await page.goto('file:///' + path.join(PILOT, 'projected.html').split(path.sep).join('/'), { waitUntil: 'load' });
await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 60000 });

for (const [f, name] of [[0, 'f000'], [30, 'f030'], [126, 'f126'], [150, 'f150'], [177, 'f177']]) {
  await page.evaluate((fr) => { window.__timelines.main.pause(fr / 30, false); }, f);
  await page.screenshot({ path: path.join(PILOT, `v2-dom-${name}.png`), clip: { x: 0, y: 0, width: 1080, height: 1920 } });
  // 计时器区域放大
  await page.screenshot({ path: path.join(PILOT, `v2-timer-${name}.png`), clip: { x: 640, y: 230, width: 440, height: 200 } });
  console.log('shot', name);
}
await browser.close();
