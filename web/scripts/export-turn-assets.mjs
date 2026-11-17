#!/usr/bin/env node
/**
 * export-turn-assets.mjs —— 「眨眼即动 Weeping Angel」(video-turn-v4) 资产烘焙。
 *
 * 架构（对照前两个试点的关键差异）：turn 的房间在眨眼之间完全静止，状态机是
 * 离散的（blinkCount 0..5），wash 遮挡换帧——所以不逐件提取位姿，而是**整卡
 * 状态烘焙**：每个 blinkCount 一张「卡框+mat+房间（该状态位姿+该状态步进缩放
 * 已烘进像素）」。
 *
 * 产物（.runtime/videos/turn-pilot/assets/）：
 *   card-s0..s4.png    bc=0..4 状态卡（zoom 1+0.03k 已烘入）
 *   card-final.png     终眨状态（全员正对 bc=5 位姿，zoom 1.0——punch 链由 IR 元素缩放表达）
 *   tray-p0/p1/p2.png  演员表托盘三页（全 thumbs 无勾）
 *   cap1.png/cap2.png  两幕字幕（Baloo/Nunito 已烘进像素）
 *   wash-72.png/wash-95.png  白 wash（72%/95% 白，full 帧——fadeIn 峰值即图像 alpha）
 *   manifest.json      时间轴常量 + 矩形
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'turn-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5218;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-turn-v4.mjs'), 'utf8');

/* ==================== 提取常量段（同族模式） ==================== */
const csStart = SRC.indexOf('/* ==================== 时间轴与装配表');
const csEnd = SRC.indexOf('async function vsPageInit');
if (csStart < 0 || csEnd < 0) throw new Error('常量段边界未找到');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'turn');
const FRAME_DIR = path.join(OUT_DIR, 'frames-v4');
const VITE_PORT = 5214;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
${SRC.slice(csStart, csEnd)}
return { FPS, TOTAL, BLINKS, FINAL, CAP2_T, CARD, TRAY, PAGE_SIZE, TRAY_FLIPS,
         CAP1_Y, CAP2_Y, PAYLOAD };`;
globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;
const C = new Function(sliceSrc)();
console.log(`[const] 片长 ${C.TOTAL}s @${C.FPS}fps | blinks ${C.BLINKS.join('/')} final ${C.FINAL} | 卡 ${C.CARD.w}×${C.CARD.h}`);

/* ==================== 提取 vsPageInit + 注入 ==================== */
const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 进程基建');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 边界未找到');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJ = 'window.__vsReady = true;';
if (!vsSrc.includes(INJ)) throw new Error('注入点未找到');
vsSrc = vsSrc.replace(INJ, `window.__bake = {
  payload, A, actx, W, H, bctx, B, aspects, scene0, faces, loadScene, runPipeline, R,
  itemState, zoomAt, drawTray, strokeTextMain, drawWordLine, roundRectPath,
  clamp01, easeOutCubic, easeOutBack, easeInOut,
  card: payload.card, tray: payload.tray,
};
window.__vsReady = true;`);

/* ==================== 进程基建 ==================== */
function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  if (!existsSync(base)) throw new Error('未找到 Chromium 缓存目录');
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('ms-playwright 下无 chrome.exe');
}
function startVite() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  const m = r.stdout.match(new RegExp(`127.0.0.1:${VITE_PORT}\\s.*LISTENING\\s+(\\d+)`));
  if (m) spawnSync('taskkill', ['/PID', m[1], '/T', '/F'], { encoding: 'utf8' });
  return new Promise((resolve, reject) => {
    const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
      cwd: path.resolve(SCRIPT_DIR, '..'), shell: true, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let out = '', err = '';
    child.stdout.on('data', (d) => { out += d; });
    child.stderr.on('data', (d) => { err += d; });
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\n${out}\n${err}`)), 90_000);
    const tick = setInterval(() => {
      if (out.includes('ready in')) { clearInterval(tick); clearTimeout(timer); setTimeout(() => resolve(child), 500); }
    }, 300);
    child.on('exit', (code) => { clearInterval(tick); clearTimeout(timer); reject(new Error(`vite 退出 code=${code}\n${err}`)); });
  });
}
function stopVite(child) {
  if (!child) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill();
}

/* ==================== 页面侧烘焙函数 ==================== */
const BAKE_FNS = () => {
  const Bk = window.__bake;
  const { payload, A, actx, W, H, bctx, loadScene, runPipeline, R, scene0, faces,
          itemState, zoomAt, roundRectPath, drawTray, strokeTextMain, drawWordLine, aspects } = Bk;
  const C_ = Bk.card;

  function renderRoom(t) {
    const items = payload.items.filter((it) => t >= it.start).map((it) => itemState(it, t));
    const doc = { schemaVersion: 4, scene: { ...scene0, items } };
    const sc = loadScene(doc);
    const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
    actx.setTransform(1, 0, 0, 1, 0, 0);
    actx.globalCompositeOperation = 'source-over';
    actx.globalAlpha = 1;
    actx.clearRect(0, 0, W, H);
    R.drawFrame(actx, result.render, faces, sc, { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null }, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
  }

  function cropDataUrl(bbox) {
    const c = document.createElement('canvas');
    c.width = bbox.w; c.height = bbox.h;
    c.getContext('2d').drawImage(Bk.B, bbox.x, bbox.y, bbox.w, bbox.h, 0, 0, bbox.w, bbox.h);
    return c.toDataURL('image/png');
  }
  function scanBbox(thresh) {
    const img = bctx.getImageData(0, 0, 1080, 1920);
    let minX = 1080, minY = 1920, maxX = -1, maxY = -1;
    for (let y = 0; y < 1920; y++) for (let x = 0; x < 1080; x++) {
      if (img.data[(y * 1080 + x) * 4 + 3] > thresh) {
        if (x < minX) minX = x; if (x > maxX) maxX = x;
        if (y < minY) minY = y; if (y > maxY) maxY = y;
      }
    }
    return maxX < 0 ? null : { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
  }

  // 整卡状态：卡框+投影+mat+房间（zoomAt(t) 步进缩放烘进像素）。不含托盘/字幕/wash。
  window.__bakeCard = (t) => {
    renderRoom(t);
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    const z = zoomAt(t);
    const iw0 = C_.w - 24, ih0 = iw0 * (A.height / A.width);
    const iw = iw0 * z, ih = ih0 * z;
    const ix = 540 - iw / 2, iy = C_.y + 12;
    bctx.save();
    bctx.shadowColor = 'rgba(93,74,48,0.20)';
    bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
    roundRectPath(bctx, C_.x, C_.y, C_.w, C_.h, 30);
    bctx.fillStyle = '#fffdf8'; bctx.fill();
    bctx.shadowColor = 'transparent';
    bctx.save();
    roundRectPath(bctx, C_.x, C_.y, C_.w, C_.h, 30); bctx.clip();
    bctx.imageSmoothingQuality = 'high';
    bctx.drawImage(A, ix, iy, iw, ih);
    bctx.fillStyle = '#fffdf8';
    bctx.fillRect(C_.x, C_.y, C_.w, 12);
    bctx.fillRect(C_.x, C_.y + C_.h - 12, C_.w, 12);
    bctx.fillRect(C_.x, C_.y + 12, 12, C_.h - 24);
    bctx.fillRect(C_.x + C_.w - 12, C_.y + 12, 12, C_.h - 24);
    bctx.restore();
    bctx.restore();
    const pad = 40;
    const bbox = { x: Math.round(C_.x - pad), y: Math.round(C_.y - pad),
      w: Math.round(C_.w + pad * 2), h: Math.round(C_.h + pad * 2) };
    return { dataUrl: cropDataUrl(bbox), rect: bbox };
  };

  // 托盘页：drawTray(t) 在页参考时刻（翻页滑行动画避开——取页区间中点）
  window.__bakeTray = (t) => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    drawTray(t);
    const TR = Bk.tray;
    const bbox = { x: 100, y: TR.y - 14, w: 880, h: TR.h + 60 };
    return { dataUrl: cropDataUrl(bbox), rect: bbox };
  };

  // 字幕两幕（alpha=1 静态）
  window.__bakeCaps = () => {
    const out = {};
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.save();
    const dy1 = 0;
    strokeTextMain(payload.cap1a, 540, payload.cap1Y[0] + dy1, '700 48px "Nunito Variable"', '#fffdf8', 4.5, 1);
    strokeTextMain(payload.cap1b, 540, payload.cap1Y[1] + dy1, '700 48px "Nunito Variable"', '#fffdf8', 4.5, 1);
    bctx.restore();
    out.cap1 = { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
    bctx.clearRect(0, 0, 1080, 1920);
    drawWordLine(payload.cap2, 540, payload.cap2Y, '800 46px "Baloo 2 Variable"',
      (i) => (i === 3 ? '#F7C204' : '#ffffff'), 6, 1, null, 1);
    out.cap2 = { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
    return out;
  };

  // 白 wash（72% / 95%）
  window.__bakeWash = (alpha) => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.fillStyle = 'rgba(255,255,255,' + alpha + ')';
    bctx.fillRect(0, 0, 1080, 1920);
    return { dataUrl: cropDataUrl({ x: 0, y: 0, w: 1080, h: 1920 }), rect: { x: 0, y: 0, w: 1080, h: 1920 } };
  };

  // 终眨状态卡：位姿取 t=8.0（bc=5 全员正对），zoom 强制 1.0——punch 缩放链由 IR 元素表达
  window.__bakeCardFinal = () => {
    renderRoom(8.0);
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    const z = 1.0;
    const iw0 = C_.w - 24, ih0 = iw0 * (A.height / A.width);
    const iw = iw0 * z, ih = ih0 * z;
    const ix = 540 - iw / 2, iy = C_.y + 12;
    bctx.save();
    bctx.shadowColor = 'rgba(93,74,48,0.20)';
    bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
    roundRectPath(bctx, C_.x, C_.y, C_.w, C_.h, 30);
    bctx.fillStyle = '#fffdf8'; bctx.fill();
    bctx.shadowColor = 'transparent';
    bctx.save();
    roundRectPath(bctx, C_.x, C_.y, C_.w, C_.h, 30); bctx.clip();
    bctx.imageSmoothingQuality = 'high';
    bctx.drawImage(A, ix, iy, iw, ih);
    bctx.fillStyle = '#fffdf8';
    bctx.fillRect(C_.x, C_.y, C_.w, 12);
    bctx.fillRect(C_.x, C_.y + C_.h - 12, C_.w, 12);
    bctx.fillRect(C_.x, C_.y + 12, 12, C_.h - 24);
    bctx.fillRect(C_.x + C_.w - 12, C_.y + 12, 12, C_.h - 24);
    bctx.restore();
    bctx.restore();
    const pad = 40;
    const bbox = { x: Math.round(C_.x - pad), y: Math.round(C_.y - pad),
      w: Math.round(C_.w + pad * 2), h: Math.round(C_.h + pad * 2) };
    return { dataUrl: cropDataUrl(bbox), rect: bbox };
  };
  return { ok: true };
};

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(ASSET_DIR, { recursive: true, force: true });
  mkdirSync(ASSET_DIR, { recursive: true });
  const t0 = Date.now();
  const initFn = new Function('payload', `return (${vsSrc})(payload);`);
  const vite = await startVite();
  let browser;
  // 状态参考时刻：bc=0..4 取眨眼间安全中点；final 取 8.0（终眨后位姿，zoom 分支已进 punch——
  // 烘 final 时 zoomAt(8.0)=1.1999...？不行：final 卡要 zoom 1.0 基准。特判：烘 final 用 t 使
  // zoomAt=1.0？punch 分支 t≥finalBlink 恒 >1。→ final 卡在 __bakeCard 里对 t>=final 强制 z=1。
  const STATE_T = [1.0, 2.6, 4.15, 5.45, 6.7, 8.0];
  const manifest = {
    generatedAt: new Date().toISOString(),
    fpsOriginal: C.FPS, total: C.TOTAL, blinks: C.BLINKS, final: C.FINAL,
    cap2At: C.CAP2_T, card: C.CARD, tray: C.TRAY, trayFlips: C.TRAY_FLIPS,
    cardStates: [], trayPages: [], caps: null, wash: {},
  };
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(e.message));
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    const init = await page.evaluate(initFn, C.PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok 画布 ${init.canvas ? init.canvas.w + '×' + init.canvas.h : '?'}（init 返回结构以脚本为准）`);
    await page.evaluate(BAKE_FNS);

    // 1) 六个整卡状态（final 在页面侧强制 z=1——见注入说明，先做 0..4）
    for (let k = 0; k < 5; k++) {
      const r = await page.evaluate((tt) => window.__bakeCard(tt), STATE_T[k]);
      const file = `card-s${k}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.cardStates.push({ file, rect: r.rect, until: C.BLINKS[k] ?? C.FINAL });
      console.log(`[card] s${k} @t=${STATE_T[k]}（zoom ${1 + 0.03 * k}）`);
    }
    // final 卡：强制 zoom 1.0（punch 由 IR 元素缩放链表达）——页面侧特判 t===-1
    const rf = await page.evaluate(() => window.__bakeCardFinal());
    writeFileSync(path.join(ASSET_DIR, 'card-final.png'), Buffer.from(rf.dataUrl.split(',')[1], 'base64'));
    manifest.cardFinal = { file: 'card-final.png', rect: rf.rect };
    console.log('[card] final @zoom 1.0（全员正对）');

    // 2) 托盘三页（翻页区间中点）
    const trayT = { 0: 1.0, 1: 2.6, 2: 4.15 };
    for (const p of [0, 1, 2]) {
      const r = await page.evaluate((tt) => window.__bakeTray(tt), trayT[p]);
      const file = `tray-p${p}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.trayPages.push({ page: p, file, rect: r.rect });
    }
    console.log('[tray] p0/p1/p2');

    // 3) 字幕两幕
    const caps = await page.evaluate(() => window.__bakeCaps());
    for (const k of ['cap1', 'cap2']) {
      writeFileSync(path.join(ASSET_DIR, `${k}.png`), Buffer.from(caps[k].dataUrl.split(',')[1], 'base64'));
    }
    manifest.caps = { cap1: { file: 'cap1.png', rect: caps.cap1.rect }, cap2: { file: 'cap2.png', rect: caps.cap2.rect } };

    // 4) wash 两档
    for (const [name, a] of [['wash-72', 0.72], ['wash-95', 0.95]]) {
      const r = await page.evaluate((al) => window.__bakeWash(al), a);
      writeFileSync(path.join(ASSET_DIR, `${name}.png`), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.wash[name] = { file: `${name}.png`, rect: r.rect };
    }

    if (jsErrors.length > 0) console.warn(`[warn] console ×${jsErrors.length}: ${jsErrors[0]}`);
    writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
    console.log(`[done] 资产包 → ${ASSET_DIR}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
  } finally {
    await browser?.close();
    stopVite(vite);
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
