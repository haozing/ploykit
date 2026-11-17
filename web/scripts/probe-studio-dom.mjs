#!/usr/bin/env node
/**
 * probe-studio-dom.mjs —— Video Studio IR 投影 HTML 的 DOM 探针（渲染前位姿/时序真值）。
 * 读 <pilot>/projected.html，__player.seek 逐帧后 getComputedStyle 查每个 .el 的
 * transform/visibility/opacity，输出 JSON 摘要 + 可选截图 PNG。
 *
 * 用法：node web/scripts/probe-studio-dom.mjs <pilotDir> [--shots f1,f2,...] [--ids id1,id2]
 * 产物：<pilotDir>/probe-dom.json + probe-dom-f<NNNN>.png
 */
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import pw from 'playwright-core';

const [, , pilotArg, ...rest] = process.argv;
if (!pilotArg) { console.error('usage: node probe-studio-dom.mjs <pilotDir> [--shots f1,f2] [--ids a,b]'); process.exit(2); }
const PILOT = path.resolve(pilotArg);
const HTML = path.join(PILOT, 'projected.html');
if (!existsSync(HTML)) throw new Error(`missing ${HTML}`);

const opt = (name) => {
  const i = rest.indexOf(name);
  return i >= 0 && rest[i + 1] ? rest[i + 1] : null;
};
const shots = (opt('--shots') || '').split(',').filter(Boolean).map(Number);
const idFilter = (opt('--ids') || '').split(',').filter(Boolean);

function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('no chrome');
}

const ir = JSON.parse((() => {
  const src = readFileSync(HTML, 'utf8');
  const m = src.match(/<script type="application\/json" id="ploykit-ir">([\s\S]*?)<\/script>/);
  if (!m) throw new Error('IR data block not found');
  return m[1].replaceAll('<\\/', '</');
})());
const DUR_FR = Math.ceil(ir.meta.durationSec * ir.meta.fps);
const els = ir.elements.filter((e) => idFilter.length === 0 || idFilter.includes(e.id));

const browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
try {
  const page = await (await browser.newContext({ viewport: { width: ir.meta.width, height: ir.meta.height } })).newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
  await page.goto('file:///' + HTML.replace(/\\/g, '/'), { waitUntil: 'load', timeout: 60_000 });
  await page.waitForFunction(() => window.__player && window.__player.ready === true, null, { timeout: 30_000 });
  console.log(`[probe] player ready | ${ir.elements.length} elements | ${DUR_FR} frames @${ir.meta.fps}fps`);

  const report = { fps: ir.meta.fps, durFrames: DUR_FR, sampled: {}, errors };

  // 采样帧集合：shots 显式给，否则取关键帧（0、10%、25%、50%、75%、末帧-2）
  const sampleFrames = shots.length > 0 ? shots : [0, Math.round(DUR_FR * 0.1), Math.round(DUR_FR * 0.25), Math.round(DUR_FR * 0.5), Math.round(DUR_FR * 0.75), DUR_FR - 2];

  for (const f of sampleFrames) {
    if (f < 0 || f > DUR_FR) continue;
    const snap = await page.evaluate((frame) => {
      window.__player.seek(frame);
      const out = [];
      for (const node of document.querySelectorAll('.el')) {
        const cs = getComputedStyle(node);
        const visible = cs.visibility === 'visible';
        out.push({
          id: node.id,
          vis: visible,
          opacity: Number(cs.opacity),
          transform: cs.transform === 'none' ? 'none' : cs.transform,
          left: node.style.left, top: node.style.top,
        });
      }
      return out;
    }, f);
    const visible = snap.filter((s) => s.vis && s.opacity > 0.01);
    report.sampled[f] = {
      visibleCount: visible.length,
      hiddenCount: snap.length - visible.length,
      els: Object.fromEntries(els.map((e) => {
        const s = snap.find((q) => q.id === e.id);
        return [e.id, s ? { vis: s.vis, transform: s.transform, opacity: s.opacity } : null];
      })),
    };
    console.log(`  f${f}: visible=${visible.length}/${snap.length}` + (visible.length > 0 ? ` first=${visible[0].id}` : ''));
    if (shots.includes(f)) {
      const shot = await page.screenshot({ path: path.join(PILOT, `probe-dom-f${String(f).padStart(4, '0')}.png`) });
      console.log(`    shot ${shot.length}B → probe-dom-f${String(f).padStart(4, '0')}.png`);
    }
  }
  writeFileSync(path.join(PILOT, 'probe-dom.json'), JSON.stringify(report, null, 1));
  console.log(`[done] ${PILOT}/probe-dom.json${errors.length ? ' ERRORS: ' + errors[0] : ''}`);
} finally {
  await browser.close();
}
