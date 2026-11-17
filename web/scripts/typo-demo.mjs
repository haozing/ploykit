#!/usr/bin/env node
/**
 * typo-demo.mjs —— 字效预设样片：10 种字幕样式在 v4 构图（安全区）上逐一演示动画。
 *
 * 产物：
 *   .runtime/videos/typo-demo/typo-reel.mp4   14s 演示卷（每样式 1.4s，含入场动画）
 *   .runtime/videos/typo-demo/typo-sheet.png  10 预设全家福对照图（终态静帧）
 *
 * 构图即 v4 预演：底纹板 + 白卡（cozy-full 房间）+ 安全区辅助线（y240/y1260/右轨 x900）。
 * 字体：仓库内 @fontsource-variable baloo-2（展示字）+ nunito（正文字），OFL 商用免费。
 *
 * 纪律：不改 web/src/；端口 5211；不 commit。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'typo-demo');
const VITE_PORT = 5211;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const FPS = 20;
const SLOT = 1.4; // 每样式演示时长（s）
const SLOTS = 10;
const TOTAL = SLOT * SLOTS;

const CARD = { x: 90, y: 250, w: 900, h: 805 };

async function typoPageInit() {
  const SLOT = 1.4, SLOTS = 10;
  const CARD = { x: 90, y: 250, w: 900, h: 805 };
  try {
    const fonts = [
      ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
      ['Nunito Variable', '/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2'],
    ];
    for (const [fam, url] of fonts) {
      const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
      await face.load(); document.fonts.add(face);
    }
    const loadImg = (src) => new Promise((res, rej) => {
      const im = new Image(); im.onload = () => res(im); im.onerror = () => rej(new Error('img ' + src)); im.src = src;
    });
    const [backdrop, room] = await Promise.all([
      loadImg('/__typro_backdrop__'),
      loadImg('/__typro_room__'),
    ]);
    for (const spec of ['800 64px "Baloo 2 Variable"', '700 52px "Baloo 2 Variable"', '900 62px "Nunito Variable"', '600 50px "Nunito Variable"']) {
      await document.fonts.load(spec, 'Mm');
    }
    const cv = document.createElement('canvas'); cv.width = 1080; cv.height = 1920;
    const g = cv.getContext('2d');

    function roundRect(x, y, w, h, r) {
      g.beginPath();
      if (g.roundRect) { g.roundRect(x, y, w, h, r); return; }
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }
    function easeOutCubic(t) { return 1 - Math.pow(1 - t, 3); }
    function easeOutBack(t) { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); }
    function easeInOut(t) { return t * t * (3 - 2 * t); }
    const clamp01 = (t) => Math.max(0, Math.min(1, t));

    function drawBase(withCard, guides) {
      g.setTransform(1, 0, 0, 1, 0, 0);
      g.clearRect(0, 0, 1080, 1920);
      g.drawImage(backdrop, 0, 0, 1080, 1920);
      if (!withCard) return;
      // 白卡 + 房间（v4 安全区构图预演：卡 y250-1055）
      if (withCard) g.save();
      g.shadowColor = 'rgba(93,74,48,0.30)'; g.shadowBlur = 42; g.shadowOffsetY = 18;
      roundRect(CARD.x, CARD.y, CARD.w, CARD.h, 28);
      g.fillStyle = '#fffdf8'; g.fill();
      g.restore();
      g.save();
      roundRect(CARD.x, CARD.y, CARD.w, CARD.h, 28); g.clip();
      g.imageSmoothingQuality = 'high';
      const rw = CARD.w - 24, rh = rw * (room.height / room.width);
      g.drawImage(room, CARD.x + 12, CARD.y + (CARD.h - rh) / 2, rw, rh);
      g.restore();
      g.lineWidth = 2.5; g.strokeStyle = 'rgba(93,74,48,0.18)';
      roundRect(CARD.x + 1.25, CARD.y + 1.25, CARD.w - 2.5, CARD.h - 2.5, 27); g.stroke();
      // 安全区辅助线（演示专用）
      if (!guides) return;
      g.save();
      g.setLineDash([10, 8]); g.lineWidth = 2; g.strokeStyle = 'rgba(40,30,15,0.30)';
      g.font = '700 22px "Nunito Variable"'; g.fillStyle = 'rgba(40,30,15,0.45)';
      for (const [yy, label] of [[240, 'safe top 240'], [1260, 'safe bottom 1260 (TikTok UI below)']]) {
        g.beginPath(); g.moveTo(40, yy); g.lineTo(1040, yy); g.stroke();
        g.fillText(label, 48, yy - 10);
      }
      g.beginPath(); g.moveTo(900, 840); g.lineTo(900, 1260); g.stroke();
      g.fillText('right rail', 842, 866);
      g.restore();
    }

    /* ---------- 字效绘制原语 ---------- */
    function strokeTextMain(text, cx, cy, font, fill, strokeW, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.lineJoin = 'round'; g.miterLimit = 2;
      g.shadowColor = 'rgba(0,0,0,0.45)'; g.shadowBlur = 14; g.shadowOffsetY = 3;
      g.lineWidth = strokeW; g.strokeStyle = '#171009';
      g.strokeText(text, cx, cy);
      g.shadowColor = 'transparent';
      g.fillStyle = fill; g.fillText(text, cx, cy);
      g.restore();
    }
    function wordsOf(text, font) {
      g.font = font;
      const parts = text.split(' ');
      const spaceW = g.measureText(' ').width;
      const ws = parts.map((w) => ({ w, width: g.measureText(w).width }));
      const total = ws.reduce((s, x) => s + x.width, 0) + spaceW * (ws.length - 1);
      return { ws, spaceW, total };
    }
    function drawWordLine(text, cx, cy, font, fillFn, strokeW, alpha, scaleFn, baseScale) {
      const { ws, spaceW, total } = wordsOf(text, font);
      let x = cx - total / 2;
      ws.forEach((word, i) => {
        const s = (scaleFn ? scaleFn(i) : 1) * (baseScale || 1);
        g.save();
        g.translate(x + word.width / 2, cy);
        g.scale(s, s);
        strokeTextMain(word.w, 0, 0, font, fillFn(i), strokeW, alpha);
        g.restore();
        x += word.width + spaceW;
      });
    }

    /* ---------- 10 个预设（t 为本槽内局部时间 s） ---------- */
    const STYLES = [
      { id: '01 classic_outline', draw(t) {
          const a = clamp01(t / 0.24), dy = (1 - easeOutCubic(a)) * 14;
          strokeTextMain('restocking my tiny cabin', 540, 960 + dy, '900 62px "Nunito Variable"', '#ffffff', 5, a);
      } },
      { id: '02 hormozi_keyword', draw(t) {
          drawWordLine('30 STICKERS. ONE EMPTY ROOM.', 540, 960, '800 60px "Baloo 2 Variable"',
            (i) => (i === 3 || i === 4 ? '#F7C204' : '#ffffff'), 4,
            1, (i) => { const p = clamp01((t - i * 0.09) / 0.18); return p === 0 ? 0 : 0.86 + 0.14 * easeOutBack(p); }, 1);
      } },
      { id: '03 one_word_pop', draw(t) {
          const p = clamp01(t / 0.2);
          const s = 0.7 + 0.3 * easeOutBack(p);
          g.save(); g.translate(540, 960); g.rotate((1 - p) * -0.035); g.scale(s, s);
          strokeTextMain('FULL.', 0, 0, '800 130px "Baloo 2 Variable"', '#ffffff', 7, clamp01(t / 0.12));
          g.restore();
      } },
      { id: '04 highlight_box', draw(t) {
          const p = easeOutCubic(clamp01(t / 0.26));
          g.save(); g.font = '900 54px "Nunito Variable"';
          const tw = g.measureText('what happens next?').width;
          const bw = tw + 56, bh = 86, bx = 540 - bw / 2, by = 960 - bh / 2;
          g.beginPath(); g.rect(bx, by, bw * p, bh); g.clip();
          roundRect(bx, by, bw, bh, 16); g.fillStyle = '#FFF3B0'; g.fill();
          const ta = clamp01((t - 0.08) / 0.1);
          g.globalAlpha = ta; g.fillStyle = '#171009';
          g.textAlign = 'center'; g.textBaseline = 'middle';
          g.fillText('what happens next?', 540, 962);
          g.restore();
      } },
      { id: '05 sticker_badge', draw(t) {
          const p = clamp01(t / 0.2);
          const s = 0.6 + 0.4 * easeOutBack(p), rot = -0.17 + 0.11 * p;
          g.save(); g.translate(540, 960); g.rotate(rot); g.scale(s, s);
          g.font = '800 44px "Baloo 2 Variable"';
          const tw = g.measureText('RESTOCK · DAY 1').width;
          const bw = tw + 52, bh = 78;
          g.shadowColor = 'rgba(0,0,0,0.30)'; g.shadowBlur = 0; g.shadowOffsetX = 5; g.shadowOffsetY = 6;
          roundRect(-bw / 2, -bh / 2, bw, bh, 20); g.fillStyle = '#FF8FA3'; g.fill();
          g.shadowColor = 'transparent';
          g.lineWidth = 5; g.strokeStyle = '#ffffff'; roundRect(-bw / 2, -bh / 2, bw, bh, 20); g.stroke();
          g.fillStyle = '#ffffff'; g.textAlign = 'center'; g.textBaseline = 'middle';
          g.fillText('RESTOCK · DAY 1', 0, 2);
          g.restore();
      } },
      { id: '06 karaoke_fill', draw(t) {
          const line = 'watch the room fill up';
          const { ws, spaceW, total } = wordsOf(line, '800 58px "Nunito Variable"');
          let x = 540 - total / 2;
          ws.forEach((word, i) => {
            const active = t > 0.3 + i * 0.22;
            const s = active && t < 0.42 + i * 0.22 ? 1.06 : 1;
            g.save(); g.translate(x + word.width / 2, 960); g.scale(s, s);
            strokeTextMain(word.w, 0, 0, '800 58px "Nunito Variable"', active ? '#FFD400' : '#ffffff', 4, 1);
            g.restore();
            x += word.width + spaceW;
          });
      } },
      { id: '07 marker_sweep', draw(t) {
          const line = 'it fills the whole floor';
          const { ws, spaceW, total } = wordsOf(line, '800 58px "Nunito Variable"');
          let x = 540 - total / 2;
          const kwStart = x + ws.slice(0, 3).reduce((s, w) => s + w.width + spaceW, 0);
          const kwW = ws[3].width + spaceW + ws[4].width;
          const sweep = easeInOut(clamp01((t - 0.35) / 0.35));
          g.save(); g.globalAlpha = 0.45; g.fillStyle = '#FFD400';
          g.fillRect(kwStart, 960 - 30, kwW * sweep, 60);
          g.restore();
          let xx = 540 - total / 2;
          ws.forEach((word) => {
            strokeTextMain(word.w, xx + word.width / 2, 960, '800 58px "Nunito Variable"', '#ffffff', 4, 1);
            xx += word.width + spaceW;
          });
      } },
      { id: '08 diecut_label', draw(t) {
          const p = clamp01(t / 0.24);
          const s = 0.7 + 0.3 * easeOutBack(p), rot = -0.14 + 0.09 * p;
          g.save(); g.translate(540, 960); g.rotate(rot); g.scale(s, s);
          g.font = '700 52px "Baloo 2 Variable"';
          const tw = g.measureText('it becomes a room.').width;
          const bw = tw + 64, bh = 96;
          g.shadowColor = 'rgba(0,0,0,0.30)'; g.shadowBlur = 18; g.shadowOffsetY = 8;
          roundRect(-bw / 2, -bh / 2, bw, bh, 26); g.fillStyle = '#ffffff'; g.fill();
          g.shadowColor = 'transparent';
          roundRect(-bw / 2 + 10, -bh / 2 + 10, bw - 20, bh - 20, 18); g.fillStyle = '#FFE9A6'; g.fill();
          g.setLineDash([7, 6]); g.lineWidth = 2; g.strokeStyle = 'rgba(93,74,48,0.45)';
          roundRect(-bw / 2 + 10, -bh / 2 + 10, bw - 20, bh - 20, 18); g.stroke(); g.setLineDash([]);
          g.fillStyle = '#4a3f2f'; g.textAlign = 'center'; g.textBaseline = 'middle';
          g.fillText('it becomes a room.', 0, 2);
          g.restore();
      } },
      { id: '09 editorial_minimal', draw(t) {
          const a = clamp01(t / 0.3), dy = (1 - easeOutCubic(a)) * 10;
          g.save(); g.globalAlpha = a;
          g.font = '600 50px "Nunito Variable"'; g.textAlign = 'center'; g.textBaseline = 'middle';
          g.shadowColor = 'rgba(0,0,0,0.5)'; g.shadowBlur = 18; g.shadowOffsetY = 2;
          g.fillStyle = '#fffdf8';
          g.fillText('a quiet corner, the rest breathes', 540, 960 + dy);
          g.restore();
      } },
      { id: '10 counter_pop', draw(t) {
          const s = 1 + 0.34 * Math.exp(-9 * t);
          g.save(); g.translate(540, 950); g.scale(s, s);
          strokeTextMain('30 / 30', 0, 0, '800 76px "Baloo 2 Variable"', '#ffffff', 5, 1);
          g.restore();
          g.save(); g.globalAlpha = clamp01(t / 0.3);
          for (let i = 0; i < 30; i++) {
            const dx = 540 + (i - 14.5) * 27;
            g.beginPath(); g.arc(dx, 1030, 6, 0, Math.PI * 2);
            g.fillStyle = '#F7C204'; g.fill();
          }
          g.restore();
      } },
    ];

    function drawFrame(t) {
      drawBase(true, true);
      const slot = Math.min(SLOTS - 1, Math.floor(t / SLOT));
      const lt = t - slot * SLOT;
      const fade = clamp01((SLOT - 0.25 - lt) / 0.25);
      g.save();
      if (fade < 1) g.globalAlpha = Math.max(0, fade);
      STYLES[slot].draw(lt);
      g.restore();
      // 槽位标签
      g.save(); g.globalAlpha = 0.8;
      g.font = '700 26px "Nunito Variable"'; g.fillStyle = 'rgba(255,253,248,0.95)';
      g.textAlign = 'left'; g.textBaseline = 'alphabetic';
      g.fillText(STYLES[slot].id, 60, 1180);
      g.restore();
      return cv.toDataURL('image/jpeg', 0.92);
    }
    function drawSheet() {
      drawBase(false, false);
      g.fillStyle = 'rgba(245,239,226,0.30)'; g.fillRect(0, 0, 1080, 1920);
      g.font = '800 46px "Baloo 2 Variable"'; g.fillStyle = '#fffdf8';
      g.textAlign = 'center'; g.textBaseline = 'alphabetic';
      g.shadowColor = 'rgba(0,0,0,0.4)'; g.shadowBlur = 12;
      g.fillText('CAPTION KIT — 10 presets', 540, 130);
      g.shadowColor = 'transparent';
      STYLES.forEach((st, i) => {
        const rowY = 190 + i * 168;
        g.font = '700 24px "Nunito Variable"'; g.fillStyle = 'rgba(255,253,248,0.85)';
        g.textAlign = 'left';
        g.fillText(st.id.toUpperCase(), 60, rowY + 24);
        g.save();
        g.translate(540, rowY + 96); g.scale(0.72, 0.72); g.translate(-540, -960);
        st.draw(10);
        g.restore();
      });
      return cv.toDataURL('image/png');
    }

    window.__reelFrame = drawFrame;
    window.__sheet = drawSheet;
    window.__ready = true;
    return { ok: true };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}


/* ==================== 进程基建（同前几轮脚本模式） ==================== */
function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  if (r.status !== 0 && !r.stdout) return;
  const pids = new Set();
  for (const line of r.stdout.split('\n')) {
    if (!line.includes(`:${VITE_PORT}`) || !line.includes('LISTENING')) continue;
    const pid = line.trim().split(/\s+/).pop();
    if (pid && pid !== '0' && pid !== '4') pids.add(pid);
  }
  for (const pid of pids) spawnSync('taskkill', ['/PID', pid, '/T', '/F'], { encoding: 'utf8' });
}
function startVite() {
  const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
    cwd: EDITOR_DIR, shell: true, stdio: ['ignore', 'pipe', 'pipe'],
  });
  return new Promise((resolve, reject) => {
    let out = '', err = '';
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\n${out}\n${err}`)), 90_000);
    child.stdout.on('data', (c) => { out += c; if (/Local:\s/.test(out) || /ready in/.test(out)) { clearTimeout(timer); resolve(child); } });
    child.stderr.on('data', (c) => { err += c; });
    child.on('exit', (code) => { clearTimeout(timer); reject(new Error(`vite 提前退出 code=${code}\n${out}`)); });
  });
}
function killTree(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill('SIGKILL');
}
function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('no chromium');
}
function runFfmpeg(args) {
  const r = spawnSync('ffmpeg', args, { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  if (r.status !== 0) throw new Error(`ffmpeg: ${(r.stderr || '').slice(-1200)}`);
}

async function main() {
  mkdirSync(OUT_DIR, { recursive: true });
  // 底纹与房间素材经 vite 伺服：拷进 web/public 临时文件（demo 专用，跑完删除）
  const pubTmp = path.join(EDITOR_DIR, 'public', '__typo_tmp');
  mkdirSync(pubTmp, { recursive: true });
  const copySync = (src, dst) => writeFileSync(dst, readFileSync(src));
  copySync(path.join(ROOT, '.runtime', 'videos', 'v3-assembly', 'backdrop.png'), path.join(pubTmp, 'backdrop.png'));
  copySync(path.join(ROOT, '.runtime', 'layouts', 'raw-cozy-full.png'), path.join(pubTmp, 'room.png'));

  freePort();
  console.log('[prep] vite 起动…');
  const vite = await startVite();
  let browser;
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    // 页面内图片 URL 用 /__typro_backdrop__ 占位 —— 通过 route 重写到临时文件
    await page.route('**/__typro_backdrop__', (r) => r.fulfill({ path: path.join(pubTmp, 'backdrop.png') }).catch(() => r.continue()));
    await page.route('**/__typro_room__', (r) => r.fulfill({ path: path.join(pubTmp, 'room.png') }).catch(() => r.continue()));
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    const init = await page.evaluate(typoPageInit);
    if (!init.ok) throw new Error(`init: ${init.error}`);

    const n = Math.round(TOTAL * FPS);
    console.log(`[render] ${n} 帧…`);
    const frameDir = path.join(OUT_DIR, 'frames');
    mkdirSync(frameDir, { recursive: true });
    for (let f = 0; f < n; f++) {
      const dataUrl = await page.evaluate((t) => window.__reelFrame(t), f / FPS);
      writeFileSync(path.join(frameDir, `f_${String(f).padStart(5, '0')}.jpg`), Buffer.from(dataUrl.split(',')[1], 'base64'));
      if ((f + 1) % 60 === 0) console.log(`  … ${f + 1}/${n}`);
    }
    const sheet = await page.evaluate(() => window.__sheet());
    writeFileSync(path.join(OUT_DIR, 'typo-sheet.png'), Buffer.from(sheet.split(',')[1], 'base64'));

    console.log('[encode] mp4…');
    runFfmpeg(['-y', '-loglevel', 'error', '-framerate', String(FPS), '-i', path.join(frameDir, 'f_%05d.jpg'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p', '-movflags', '+faststart',
      path.join(OUT_DIR, 'typo-reel.mp4')]);
    console.log(`[done] ${path.join(OUT_DIR, 'typo-reel.mp4')} + typo-sheet.png`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
    try { rmSync(pubTmp, { recursive: true, force: true }); } catch { /* 忽略 */ }
  }
}
main().catch((e) => { console.error('[fatal]', e); process.exit(99); });
