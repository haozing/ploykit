#!/usr/bin/env node
/**
 * export-rain-assets.mjs —— 把 video-rain-v4.mjs「贴纸雨 Built by Gravity」的视觉资产
 * 烘焙成 ploykit Video Studio（IR + GSAP 管线）素材包（结构照抄 export-studio-assets.mjs）。
 *
 * 产物（.runtime/videos/rain-pilot/assets/）：
 *   base.jpg            t=0 态整帧（底纹+白卡+空房+托盘 p1 满格）
 *   placed-NN.png ×30   每件最终位姿（引擎渲染，差分+外域洪泛透明提取）
 *   tray-p2/p3.png      托盘第 2/3 页满格状态
 *   check-tile.png      空槽+绿勾格
 *   text-hook.png       钩子「30 STICKERS. ZERO HANDS.」（Baloo 烘进像素）
 *   text-label.png      揭晓标签「built by gravity.」
 *   text-cta.png        托盘 footer CTA「make your own — link in bio」
 *   manifest.json       IR 生成器所需全部时间轴常量 + composite 空间矩形
 *
 * 烘焙前必须已把 web/public/templates/room_shell_A/{shell.webp,shell-1448.webp}
 * 换成 0f3ef48~1 的素墙壳（v4 原片 2026-11-14 用旧素墙壳渲的；vite 服务 web/public/ 这份）。
 *
 * 用法：node web/scripts/export-rain-assets.mjs（vite 端口 5219）
 * 纪律：只新增本文件；src/ 只读；不改已有 video-*.mjs。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'rain-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5219;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 从 video-rain-v4.mjs 提取常量段 ==================== */
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-rain-v4.mjs'), 'utf8');
const sliceStart = SRC.indexOf('/* ==================== 时间轴与波次');
const sliceEnd = SRC.indexOf('/* ==================== 程序化音效');
if (sliceStart < 0 || sliceEnd < 0 || sliceEnd <= sliceStart) throw new Error('常量段提取失败');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'rain');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5213;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_PATH = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
const BACKDROP_PATH = path.join(OUT_DIR, 'backdrop.png');
${SRC.slice(sliceStart, sliceEnd)}`;

globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;

const loadConstants = new Function(`${sliceSrc}
return {
  FPS, DROP, BOUNCE_DUR, WAVE_STARTS, COMIC_FALL, COMIC_LAG, SETTLE_DUR,
  ORDER, ITEMS, TOTAL, ITEMS_FULL, RAIN,
  maxLandNormal, COMIC_START, COMIC_LAND, SETTLE_T, CAP2_T,
  PAGE_SIZE, TRAY, FLIPS, CARD, CARD_CX, CARD_CY, CAP_Y, CTA_AT, PAYLOAD,
};`);
const C = loadConstants();
console.log(`[const] 片长 ${C.TOTAL.toFixed(2)}s @${C.FPS}fps | comic ${C.COMIC_START.toFixed(2)}s 入场 | flips @ ${C.FLIPS.join('s, ')}s | CTA ${C.CTA_AT.toFixed(2)}s`);

/* ==================== 提取 vsPageInit 并注入 __bake 导出口 ==================== */
const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 进程基建');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 提取失败');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点标记未找到');
vsSrc = vsSrc.replace(INJECT_BEFORE, `window.__bake = {
  loadScene, runPipeline, R, scene0, faces, W, H,
  A, actx, bctx, B, payload, aspects, texMap, thumbMap,
  cardRect, trayCell, drawTray, drawTextLayer, drawComposite,
  itemState, grainPattern, backdropImg: backdrop, topGrad, vignetteGrad, EXTRAS,
};
window.__vsReady = true;`);

/* ==================== 进程基建（照抄 export-studio-assets 模式） ==================== */
function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  if (!existsSync(base)) throw new Error(`未找到 Chromium 缓存目录：${base}`);
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('ms-playwright 下无可用 chrome.exe');
}
function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  const m = r.stdout.match(new RegExp(`127.0.0.1:${VITE_PORT}\\s.*LISTENING\\s+(\\d+)`));
  if (m) {
    console.log(`[prep] 端口 ${VITE_PORT} 被 pid ${m[1]} 占用，清理…`);
    spawnSync('taskkill', ['/PID', m[1], '/T', '/F'], { encoding: 'utf8' });
  }
}
function startVite() {
  freePort();
  return new Promise((resolve, reject) => {
    const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
      cwd: path.resolve(SCRIPT_DIR, '..'), shell: true, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let out = '', err = '';
    child.stdout.on('data', (d) => { out += d; });
    child.stderr.on('data', (d) => { err += d; });
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\n${out}\n${err}`)), 90_000);
    const tick = setInterval(() => {
      if (out.includes('ready in') || out.includes(String(VITE_PORT))) {
        clearInterval(tick); clearTimeout(timer); setTimeout(() => resolve(child), 500);
      }
    }, 300);
    child.on('exit', (code) => { clearInterval(tick); clearTimeout(timer); reject(new Error(`vite 提前退出（code=${code}）\n${err}`)); });
  });
}
function stopVite(child) {
  if (!child) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill();
}
function runFfmpeg(args) {
  const r = spawnSync('ffmpeg', args, { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  if (r.status !== 0) throw new Error(`ffmpeg 失败：${(r.stderr || '').slice(-1500)}`);
  return r;
}

/* ==================== 底纹预烘（与原片同参数；原片已有 backdrop.png 可复用） ==================== */
function ensureBackdrop() {
  mkdirSync(ASSET_DIR, { recursive: true });
  const bp = path.join(ASSET_DIR, '_backdrop-raw.png');
  if (existsSync(bp)) return bp;
  const orig = path.join(ROOT, '.runtime', 'videos', 'rain', 'backdrop.png');
  if (existsSync(orig)) {
    // 原片预烘的底纹直接复用（同参数产物，避免重复 ffmpeg）
    writeFileSync(bp, readFileSync(orig));
    return bp;
  }
  runFfmpeg(['-y', '-loglevel', 'error', '-i', path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'showcase.webp'),
    '-vf', 'scale=-2:1920:flags=lanczos,crop=1080:1920:1480:0,gblur=sigma=14,eq=brightness=-0.06:saturation=0.9',
    '-frames:v', '1', bp]);
  return bp;
}

/* ==================== 页面侧烘焙函数 ==================== */
async function bakePageFns(page) {
  return page.evaluate(() => {
    const Bk = window.__bake;
    const { loadScene, runPipeline, R, scene0, faces, actx, W, H, EXTRAS, payload, aspects, cardRect, trayCell, bctx } = Bk;

    function cropDataUrl(canvas, bbox) {
      const src = canvas.canvas || canvas;
      const c = document.createElement('canvas');
      c.width = bbox.w; c.height = bbox.h;
      c.getContext('2d').drawImage(src, bbox.x, bbox.y, bbox.w, bbox.h, 0, 0, bbox.w, bbox.h);
      return c.toDataURL('image/png');
    }
    function scanBbox(data, w, h, thresh) {
      let minX = w, minY = h, maxX = -1, maxY = -1;
      for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
        if (data[(y * w + x) * 4 + 3] > thresh) {
          if (x < minX) minX = x; if (x > maxX) maxX = x;
          if (y < minY) minY = y; if (y > maxY) maxY = y;
        }
      }
      return maxX < 0 ? null : { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
    }

    // 渲染空场景到 A（壳+面线，供 bakeBase 底图 / flightAt 面映射复用）
    function renderA() {
      const sc = loadScene({ schemaVersion: 4, scene: { ...scene0, items: [] } });
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
    }
    window.__bake = Object.assign(window.__bake, { renderA });

    // 逐件透明提取（与 export-studio-assets 相同配方：壳+件 − 空壳差分 + 外域洪泛 + 边缘带分数 alpha）
    function renderSubset(items) {
      const states = items.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
      const doc = { schemaVersion: 4, scene: { ...scene0, items: states } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      return actx.getImageData(0, 0, W, H);
    }
    window.__bakeItem = (i) => {
      const it = payload.items[i];
      const base = renderSubset([it]);
      // 空房壳 = 空场景渲染（rain 无旗舰的预渲染 E 画布——shell 由 drawFrame 逐帧画）
      const shell = renderSubset([]);
      const N_PX = W * H;
      const dArr = new Uint8Array(N_PX);
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4; let d = 0;
        for (let c = 0; c < 3; c++) { const dd = Math.abs(base.data[q + c] - shell.data[q + c]); if (dd > d) d = dd; }
        dArr[p] = d;
      }
      const outside = new Uint8Array(N_PX);
      const stack = [];
      for (let x = 0; x < W; x++) { stack.push(x); stack.push((H - 1) * W + x); }
      for (let y = 0; y < H; y++) { stack.push(y * W); stack.push(y * W + W - 1); }
      while (stack.length > 0) {
        const p = stack.pop();
        if (outside[p] || dArr[p] > 6) continue;
        outside[p] = 1;
        const x = p % W;
        if (x > 0) stack.push(p - 1);
        if (x < W - 1) stack.push(p + 1);
        if (p >= W) stack.push(p - W);
        if (p < N_PX - W) stack.push(p + W);
      }
      const edge = new Uint8Array(N_PX);
      for (let y = 0; y < H; y++) for (let x = 0; x < W; x++) {
        const p = y * W + x;
        if (outside[p]) continue;
        let near = false;
        for (let dy = -1; dy <= 1 && !near; dy++) for (let dx = -1; dx <= 1 && !near; dx++) {
          const nx = x + dx, ny = y + dy;
          if (nx < 0 || ny < 0 || nx >= W || ny >= H) { near = true; break; }
          if (outside[ny * W + nx]) near = true;
        }
        if (near) edge[p] = 1;
      }
      const out = document.createElement('canvas'); out.width = W; out.height = H;
      const octx = out.getContext('2d');
      const O = octx.createImageData(W, H);
      let minX = W, minY = H, maxX = -1, maxY = -1;
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        const d = dArr[p];
        let aItem;
        if (outside[p]) aItem = 0;
        else if (edge[p]) aItem = Math.max(0.35, Math.min(1, d / 60));
        else aItem = 1;
        if (aItem < 0.02) continue;
        const af = aItem;
        for (let c = 0; c < 3; c++) {
          let col = aItem > 0.01 ? (base.data[q + c] - shell.data[q + c] * (1 - aItem)) / aItem : 0;
          O.data[q + c] = Math.max(0, Math.min(255, Math.round(col)));
        }
        O.data[q + 3] = Math.round(af * 255);
        const x = p % W, y = (p / W) | 0;
        if (x < minX) minX = x; if (x > maxX) maxX = x;
        if (y < minY) minY = y; if (y > maxY) maxY = y;
      }
      if (maxX < 0) return { empty: true, idx: i };
      octx.putImageData(O, 0, 0);
      const pad = 4;
      minX = Math.max(0, minX - pad); minY = Math.max(0, minY - pad);
      maxX = Math.min(W - 1, maxX + pad); maxY = Math.min(H - 1, maxY + pad);
      const bbox = { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
      const cr = cardRect(payload.total); // t=total：z 取末值（运镜静止参考）
      renderA(); // 恢复 A 为空场景（后续 bakeBase/flight 用）
      return {
        dataUrl: cropDataUrl(out, bbox),
        rect: { x: cr.dx + bbox.x * cr.k, y: cr.dy + bbox.y * cr.k, w: bbox.w * cr.k, h: bbox.h * cr.k },
        rectT0: (() => { const c0 = cardRect(0); return { x: c0.dx + bbox.x * c0.k, y: c0.dy + bbox.y * c0.k, w: bbox.w * c0.k, h: bbox.h * c0.k }; })(),
      };
    };

    // 字效静态成品：清屏后调用 drawTextLayer 的对应段——这里复刻其绘制逻辑（透明画布）
    window.__bakeText = (which) => {
      const clamp01 = (t) => Math.max(0, Math.min(1, t));
      const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };
      const { drawTextLayer, payload: pl } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      if (which === 'hook') {
        drawTextLayer(0.35 + 4 * 0.09 + 0.19); // 全词落定后的稳定态
      } else if (which === 'label') {
        drawTextLayer(pl.cap2At + 0.30); // pop 完成（0.24s）后的稳定态
      } else if (which === 'cta') {
        // CTA 在 drawTray footer——用 drawTray 自带逻辑，t > ctaAt
        drawTrayOfCTA();
      } else throw new Error('unknown text ' + which);
      const img = bctx.getImageData(0, 0, 1080, 1920);
      const bbox = scanBbox(img.data, 1080, 1920, 8);
      if (!bbox) return { empty: true };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };
    // CTA 单独烘：只保留 footer 条（复刻 drawTray 的 footer CTA 段，FF 字体串内联）
    function drawTrayOfCTA() {
      const TR = payload.tray;
      const msg = payload.ctaText;
      const FF = (weight, size) => `${weight} ${size}px "Baloo 2 Variable", "Nunito Variable", "Segoe UI", system-ui, sans-serif`;
      function rr(g, x, y, w, h, r) {
        if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
        g.beginPath();
        g.moveTo(x + r, y);
        g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
        g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
        g.closePath();
      }
      bctx.save();
      bctx.font = FF(700, 34);
      const tw = bctx.measureText(msg).width;
      bctx.fillStyle = 'rgba(255,253,248,0.88)';
      rr(bctx, 540 - (tw + 36) / 2, TR.y + TR.h - 45, tw + 36, 42, 21);
      bctx.fill();
      bctx.fillStyle = '#4a3418';
      bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
      bctx.fillText(msg, 540, TR.y + TR.h - 23);
      bctx.restore();
    }

    // 托盘页（drawTray(t, placed)）
    window.__bakeTray = (t, placed) => {
      const { drawTray } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, placed);
      const TR = payload.tray;
      const card = payload.card;
      const gridX = card.x + (card.w - TR.gridW) / 2;
      const bbox = {
        x: Math.max(0, Math.round(gridX - 40)),
        y: Math.max(0, Math.round(TR.y - 14)),
        w: Math.min(1080, Math.round(gridX + TR.gridW + 40)) - Math.max(0, Math.round(gridX - 40)),
        h: Math.min(1920, Math.round(TR.y + TR.h + 60)) - Math.max(0, Math.round(TR.y - 14)),
      };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // 勾格：从「已放置」态裁单格
    window.__bakeCheckTile = (t, placed, itemIdx) => {
      const { drawTray, trayCell: tc } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, placed, 0);
      const c = tc(itemIdx, t);
      const TR = payload.tray;
      const bbox = { x: Math.round(c.x) - 2, y: Math.round(c.y) - 2, w: TR.cell + 4, h: TR.cell + 4 };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: { x: Math.round(c.x), y: Math.round(c.y), w: TR.cell, h: TR.cell } };
    };

    // 整帧底图：t=0（雨未落、托盘 p1 满格、无字）。先把空场景渲进 A（壳+面线），
    // 再 drawComposite(0, 0)（钩子 hIn=0 不可见 ✓）
    window.__bakeBase = () => {
      const { drawComposite, renderA } = Bk;
      renderA(); // A ← 空场景（壳+空房）
      const { bctx: g, B: comp } = Bk;
      g.setTransform(1, 0, 0, 1, 0, 0);
      g.globalCompositeOperation = 'source-over';
      g.globalAlpha = 1;
      g.clearRect(0, 0, 1080, 1920);
      drawComposite(0, 0);
      return { dataUrl: comp.toDataURL('image/jpeg', 0.92) };
    };

    // 飞行轨迹采样：item i 在飞行内时刻 t 的 composite 中心（用于校验 IR move 曲线）
    window.__flightAt = (i, t) => {
      const it = payload.items[i];
      const st = window.__bake.itemState(it, t);
      const cr = cardRect(t);
      if (st.renderMode === 'billboard') {
        const aspect = st.aspectPx > 0 ? st.aspectPx : 1;
        const h = st.wPx / aspect;
        return { cx: cr.dx + st.x * cr.k, cy: cr.dy + st.y * cr.k - (h * cr.k) / 2, w: st.wPx * cr.k, h: h * cr.k, rot: st.rotationDeg };
      }
      const f = faces[st.faceId];
      const map = (u, v) => {
        const w0 = f.h[6] * u + f.h[7] * v + f.h[8];
        return { x: (f.h[0] * u + f.h[1] * v + f.h[2]) / w0, y: (f.h[3] * u + f.h[4] * v + f.h[5]) / w0 };
      };
      const corners = [[st.u, st.v], [st.u + st.w, st.v], [st.u + st.w, st.v + st.h], [st.u, st.v + st.h]].map(([u, v]) => map(u, v));
      const cx = (corners[0].x + corners[1].x + corners[2].x + corners[3].x) / 4;
      const cy = (corners[0].y + corners[1].y + corners[2].y + corners[3].y) / 4;
      return { cx: cr.dx + cx * cr.k, cy: cr.dy + cy * cr.k, w: Math.hypot(corners[1].x - corners[0].x, corners[1].y - corners[0].y) * cr.k, rot: 0 };
    };

    return { ok: true };
  });
}

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(ASSET_DIR, { recursive: true, force: true });
  mkdirSync(ASSET_DIR, { recursive: true });
  const t0 = Date.now();
  const backdropPath = ensureBackdrop();
  const backdropDataUrl = 'data:image/png;base64,' + readFileSync(backdropPath).toString('base64');

  const PAYLOAD = C.PAYLOAD;
  console.log('[prep] 启动 vite…');
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    total: C.TOTAL, waveStarts: C.WAVE_STARTS,
    comicStart: C.COMIC_START, comicLand: C.COMIC_LAND, comicFall: C.COMIC_FALL,
    settleT: C.SETTLE_T, cap2At: C.CAP2_T, ctaAt: C.CTA_AT,
    pageSize: C.PAGE_SIZE, flips: C.FLIPS, tray: C.TRAY,
    card: C.CARD, capY: C.CAP_Y, drop: C.DROP,
    rain: C.RAIN.map((r) => ({ fallDur: Number(r.fallDur.toFixed(3)), jitter: Number(r.jitter.toFixed(3)), arcAmp: Math.round(r.arcAmp), spin: Math.round(r.spin), hop: Math.round(r.hop) })),
    pageRefTimes: [1.0, Number((C.FLIPS[0] + 0.30).toFixed(3)), Number((C.FLIPS[1] + 0.30).toFixed(3))],
    items: [], texts: {}, trayPages: [], base: null, flightSample: {},
  };
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器…');
    const initFn = new Function('initArgs', `return (${vsSrc})(initArgs);`);
    const init = await page.evaluate(initFn, { payload: PAYLOAD, backdrop: backdropDataUrl });
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件，Baloo=${init.fontOk ? 'yes' : 'NO'}`);

    console.log('[bake] 注入烘焙函数…');
    await bakePageFns(page);

    // 0) 飞行轨迹采样（首件 + 各模式代表件，供 IR 设计/校验）
    {
      const probes = { first: 0, comic: 29 };
      for (const [name, i] of Object.entries(probes)) {
        const it = PAYLOAD.items[i];
        const ts = [0, 0.2, 0.5, 0.8].map((k) => it.start + it.dur * k).map((v) => Number(v.toFixed(3)));
        const pts = [];
        for (const tt of ts) pts.push(await page.evaluate(({ ii, tt }) => window.__flightAt(ii, tt), { ii: i, tt }));
        manifest.flightSample[name] = { idx: i, times: ts, pts };
      }
    }

    // 1) 底图（t=0：空房 + 托盘 p1 满格）
    console.log('[bake] base.jpg（t=0 底图）…');
    const baseR = await page.evaluate(() => window.__bakeBase());
    writeFileSync(path.join(ASSET_DIR, 'base.jpg'), Buffer.from(baseR.dataUrl.split(',')[1], 'base64'));
    manifest.base = { file: 'base.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 } };

    // 2) 逐件透明位姿
    for (let i = 0; i < PAYLOAD.items.length; i++) {
      const r = await page.evaluate((idx) => window.__bakeItem(idx), i);
      if (r.empty) { console.warn(`[warn] item ${i} 渲染为空`); continue; }
      const file = `placed-${String(i).padStart(2, '0')}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      const it = PAYLOAD.items[i];
      manifest.items.push({
        idx: i, id: it.id, assetId: it.assetId,
        mode: it.renderMode === 'billboard' ? 'bb' : (it.faceId === 'C' ? 'floor' : 'wall'),
        comic: !!it.comic,
        start: Number(it.start.toFixed(3)), dur: Number(it.dur.toFixed(3)), land: Number((it.start + it.dur).toFixed(3)),
        file, rect: r.rect, rectT0: r.rectT0,
        rain: manifest.rain[i],
      });
      if ((i + 1) % 10 === 0) console.log(`  … ${i + 1}/${PAYLOAD.items.length} 件`);
    }

    // 3) 托盘页 p2/p3（p1 烘在底图）
    const landedAt = (t) => PAYLOAD.items.filter((it) => t >= it.start + it.dur).length;
    const trayJobs = [
      ['tray-p2.png', manifest.pageRefTimes[1], landedAt(manifest.pageRefTimes[1])],
      ['tray-p3.png', manifest.pageRefTimes[2], landedAt(manifest.pageRefTimes[2])],
    ];
    for (const [file, t, placed] of trayJobs) {
      const r = await page.evaluate(({ tt, pc }) => window.__bakeTray(tt, pc), { tt: t, pc: placed });
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',', 2)[1], 'base64'));
      manifest.trayPages.push({ file, rect: r.rect, at: t, placed });
    }
    // 勾格：页 2 中段（placed>12）裁 slot 0（item 12）
    const tileR = await page.evaluate(({ tt, pc, ii }) => window.__bakeCheckTile(tt, pc, ii), { tt: manifest.pageRefTimes[1] + 0.5, pc: 16, ii: 12 });
    writeFileSync(path.join(ASSET_DIR, 'check-tile.png'), Buffer.from(tileR.dataUrl.split(',')[1], 'base64'));
    manifest.checkTile = { file: 'check-tile.png', cellRect: tileR.rect, refAt: manifest.pageRefTimes[1] + 0.5 };

    // 4) 字效三件（hook / label / cta）
    for (const which of ['hook', 'label', 'cta']) {
      const r = await page.evaluate((w) => window.__bakeText(w), which);
      if (r.empty) { console.warn(`[warn] text ${which} 为空`); continue; }
      const file = `text-${which}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.texts[which] = { file, rect: r.rect };
    }
    manifest.texts.hook.inAt = 0.3; manifest.texts.hook.outAt = C.CAP2_T - 0.4;
    manifest.texts.label.inAt = C.CAP2_T - 0.10; manifest.texts.label.outAt = C.TOTAL;
    manifest.texts.cta.inAt = C.CTA_AT; manifest.texts.cta.outAt = C.TOTAL;

    // 5) 每件托盘格矩形（页参考时刻）
    {
      const queries = manifest.items.map((it) => ({ idx: it.idx, pg: Math.floor(it.idx / C.PAGE_SIZE) }));
      const rects = await page.evaluate((qs) => qs.map(({ idx, pg }) => {
        const ref = [1.0, window.__bake.payload.flips[0] + 0.05, window.__bake.payload.flips[1] + 0.05][Math.min(pg, 2)];
        const c = window.__bake.trayCell(idx, ref);
        return { x: c.x, y: c.y, w: window.__bake.payload.tray.cell, h: window.__bake.payload.tray.cell };
      }), queries);
      for (let k = 0; k < manifest.items.length; k++) {
        manifest.items[k].page = queries[k].pg;
        manifest.items[k].cellRect = rects[k];
      }
    }

    writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
    console.log(`[done] 资产包 → ${ASSET_DIR}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    if (jsErrors.length > 0) console.log(`[warn] console/pageerror ×${jsErrors.length}（首条：${jsErrors[0]}）`);
  } finally {
    await browser?.close();
    stopVite(vite);
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
