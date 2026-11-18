#!/usr/bin/env node
/**
 * export-studio-assets.mjs —— 把 v4-assembly 旗舰样片的视觉资产烘焙成
 * ploykit Video Studio（IR + GSAP 管线）可消费的素材包。
 *
 * 产物（.runtime/videos/studio-pilot/assets/）：
 *   base.jpg            循环末帧整帧（底纹+空房纸卡+复原托盘 p1+页点）——IR 常驻底图层
 *   placed-NN.png ×30   每件贴纸最终位姿（引擎渲染，透明 PNG + 接触阴影精确提取），
 *                       rect 已映射到 composite 空间
 *   tray-p2/3.png       托盘第 2/3 页满格状态（含页点）
 *   check-tile.png      空槽+绿勾格（单格裁剪，全部格子通用）
 *   hook/badge/label.png  三段字效静态成品（Baloo 2 已烘焙进像素——studio 文本层无此字体）
 *   manifest.json       IR 生成器所需全部时间轴常量 + composite 空间矩形
 *
 * 原理：
 *   - 复用 video-v4-assembly.mjs 的常量段与 vsPageInit 页面渲染器（源码提取 + 注入
 *     __bake 导出口），不修改原文件；
 *   - 逐件透明提取 = 「带件渲染 − 空房壳渲染」逐像素差分 + 反预乘；
 *   - 接触阴影 = 「带阴影渲染 − 无阴影渲染」对已知纯色阴影色解 alpha（精确）；
 *   - 托盘/字效 = 清屏后直接调用闭包内 drawTray/drawHook/drawBadge/drawStickerLabel
 *     在透明画布上绘制再裁剪。
 *
 * 用法：node web/scripts/export-studio-assets.mjs
 * 纪律：只新增本文件；src/ 只读；不改已有 video-*.mjs。
 */
import { spawn, spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'studio-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5216;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 从 video-v4-assembly.mjs 提取常量段 ==================== */
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-v4-assembly.mjs'), 'utf8');
const sliceStart = SRC.indexOf('/* ==================== 时间轴');
const sliceEnd = SRC.indexOf('async function vsPageInit');
if (sliceStart < 0 || sliceEnd < 0 || sliceEnd <= sliceStart) {
  throw new Error('常量段提取失败：找不到边界标记');
}
// 头部路径常量（含 import.meta，无法进 Function 体）自己定义，值与原脚本一致
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'v4-assembly');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5213;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
const TEMPLATE_DIR = path.join(ROOT, 'assets', 'templates', 'room_shell_A');
const BACKDROP_PATH = path.join(OUT_DIR, 'backdrop.png');
${SRC.slice(sliceStart, sliceEnd)}`;

// 常量段是 ESM（用 import 的绑定），Function 体内看不到——先挂到 globalThis。
globalThis.__bakerPath = path;
globalThis.__bakerReadFileSync = readFileSync;
globalThis.__bakerExistsSync = existsSync;
globalThis.__bakerMkdirSync = mkdirSync;
globalThis.__bakerReaddirSync = readdirSync;
globalThis.__bakerWriteFileSync = writeFileSync;
globalThis.__bakerRmSync = rmSync;
// 原文用短名（path.join / readFileSync(...)），shim 到原名
globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;

const loadConstants = new Function(
  `${sliceSrc}
return {
  FPS, ITEM_START, DUR, VIS_OFF, N, GAPS, STARTS, PAGE_SIZE, FLIPS,
  LAST_LAND, LABEL_AT, FADE_START, FADE_DUR, TOTAL,
  CARD_W, CARD_CY, TRAY, HOOK, BADGE, LABEL,
  BASE_ITEMS, ITEMS, RAW_DOC, DOC_URL, TEMPLATE_DIR,
  buildWav,
};`,
);
const C = loadConstants();
console.log(`[const] 片长 ${C.TOTAL.toFixed(2)}s @${C.FPS}fps | ${C.ITEMS.length} 件 | flips @ ${C.FLIPS.join('s, ')}s`);

/* ==================== 提取 vsPageInit 并注入 __bake 导出口 ==================== */
const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 进程基建');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 提取失败');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点标记未找到');
const INJECT = `window.__bake = {
  loadScene, runPipeline, R, T, D, P, scene0, faces, W, H,
  A, actx, E, bctx, B, EXTRAS, payload, aspects, texMap, thumbMap,
  cardRect, trayCell, zOf, drawTray, drawGhost, drawHook, drawBadge,
  drawStickerLabel, drawComposite, flightOf, targets,
  FF, roundRectPath, clamp01, easeOutCubic, easeInOutCubic, easeOutBack,
  backdropImg: backdrop, topGrad, vignetteGrad,
  order: resF.render.items.map(function (pk) { return pk.itemId; }),
};
window.__vsReady = true;`;
vsSrc = vsSrc.replace(INJECT_BEFORE, INJECT);

/* ==================== 进程基建（照抄原脚本模式） ==================== */
function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  if (!existsSync(base)) throw new Error(`未找到 Chromium 缓存目录：${base}`);
  const dirs = readdirSync(base)
    .filter((d) => /^chromium-\d+$/.test(d))
    .sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) {
    for (const sub of ['chrome-win64', 'chrome-win']) {
      const exe = path.join(base, d, sub, 'chrome.exe');
      if (existsSync(exe)) return exe;
    }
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
      cwd: path.resolve(SCRIPT_DIR, '..'),
      shell: true,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let out = '';
    let err = '';
    child.stdout.on('data', (d) => { out += d; });
    child.stderr.on('data', (d) => { err += d; });
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\nstdout:\n${out}\nstderr:\n${err}`)), 90_000);
    const tick = setInterval(() => {
      if (out.includes('ready in') || /Local:\s*\x1b?\[?36m/.test(out) || out.includes('5216')) {
        clearInterval(tick); clearTimeout(timer);
        setTimeout(() => resolve(child), 500);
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

/* ==================== 底纹预烘（与原片同参数） ==================== */
function ensureBackdrop() {
  mkdirSync(ASSET_DIR, { recursive: true });
  const bp = path.join(ASSET_DIR, '_backdrop-raw.png');
  if (existsSync(bp) && !process.env.V3_REBUILD_BACKDROP) return bp;
  console.log('[backdrop] 预烘 1080×1920 底纹（showcase.webp → blur14 + 压暗6% + 去饱和10%）…');
  runFfmpeg([
    '-y', '-loglevel', 'error',
    '-i', path.join(C.TEMPLATE_DIR, 'showcase.webp'),
    '-vf', 'scale=-2:1920:flags=lanczos,crop=1080:1920:1480:0,gblur=sigma=14,eq=brightness=-0.06:saturation=0.9',
    '-frames:v', '1',
    bp,
  ]);
  return bp;
}

/* ==================== 页面侧烘焙函数（经 evaluate 注入） ==================== */
// 逐件透明提取：带件渲染（含接触阴影）与两组参照逐像素解算
async function bakePageFns(page) {
  // 在页面里定义 window.__bakeItem / __bakeText / __bakeTray / __bakeBase / __bakeCellRect
  return page.evaluate(() => {
    const Bk = window.__bake;
    const { loadScene, runPipeline, R, scene0, faces, actx, W, H, EXTRAS, payload, aspects, clamp01, cardRect, trayCell } = Bk;
    const SHADOW_RGB = [140, 110, 78]; // __renderFrame 接触阴影的已知纯色

    function scanBbox(data, w, h, thresh) {
      let minX = w, minY = h, maxX = -1, maxY = -1;
      for (let y = 0; y < h; y++) {
        for (let x = 0; x < w; x++) {
          if (data[(y * w + x) * 4 + 3] > thresh) {
            if (x < minX) minX = x; if (x > maxX) maxX = x;
            if (y < minY) minY = y; if (y > maxY) maxY = y;
          }
        }
      }
      return maxX < 0 ? null : { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
    }

    function cropDataUrl(canvas, bbox) {
      const src = canvas.canvas || canvas; // 兼容传 context 或 canvas
      const c = document.createElement('canvas');
      c.width = bbox.w; c.height = bbox.h;
      c.getContext('2d').drawImage(src, bbox.x, bbox.y, bbox.w, bbox.h, 0, 0, bbox.w, bbox.h);
      return c.toDataURL('image/png');
    }

    // 渲染 items 子集到 actx（设计画布域），返回 {itemAlpha, shadowAlpha} 两个 ImageData
    function renderSubset(items, withShadow) {
      const states = items.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
      const doc = { schemaVersion: 4, scene: { ...scene0, items: states } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      if (withShadow) {
        for (const st of states) {
          if (st.renderMode !== 'billboard') continue;
          const alpha = 0.34;
          const rx = st.wPx * 0.52;
          const g2 = actx.createRadialGradient(st.x, st.y, 0, st.x, st.y, rx);
          g2.addColorStop(0, 'rgba(140,110,78,0.340)');
          g2.addColorStop(0.5, 'rgba(140,110,78,0.170)');
          g2.addColorStop(1, 'rgba(140,110,78,0)');
          actx.save();
          actx.translate(st.x, st.y);
          actx.scale(1, 0.30);
          actx.translate(-st.x, -st.y);
          actx.fillStyle = g2;
          actx.beginPath();
          actx.arc(st.x, st.y, rx, 0, Math.PI * 2);
          actx.fill();
          actx.restore();
        }
      }
      return actx.getImageData(0, 0, W, H);
    }

    // 逐件透明 PNG：item = 带件−空房 差分 + 外域洪泛填充（低对比内部不抠穿）；
    // shadow = (带阴影−无阴影)/(阴影色−底) 解 alpha
    window.__bakeItem = (i) => {
      const it = payload.items[i];
      const base = renderSubset([it], false); // 壳+件
      const withShadow = renderSubset([it], true); // 壳+件+阴影
      // 空房壳
      const shellC = document.createElement('canvas'); shellC.width = W; shellC.height = H;
      const sctx = shellC.getContext('2d');
      sctx.drawImage(Bk.E, 0, 0);
      const shell = sctx.getImageData(0, 0, W, H);

      const N_PX = W * H;
      const dArr = new Uint8Array(N_PX); // max 通道差
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        let d = 0;
        for (let c = 0; c < 3; c++) {
          const dd = Math.abs(base.data[q + c] - shell.data[q + c]);
          if (dd > d) d = dd;
        }
        dArr[p] = d;
      }
      // 外域洪泛：从画布边缘穿过「低差分」像素（栈式 DFS）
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

      // 边缘带 = 内部像素中与外域 8 邻接者（反锯齿边界），只有它们用分数 alpha；
      // 其余内部像素 alpha=1（避免中对比度像素被错误半透明化 → 鬼影）
      const edge = new Uint8Array(N_PX);
      for (let y = 0; y < H; y++) {
        for (let x = 0; x < W; x++) {
          const p = y * W + x;
          if (outside[p]) continue;
          let near = false;
          for (let dy = -1; dy <= 1 && !near; dy++) {
            for (let dx = -1; dx <= 1 && !near; dx++) {
              const nx = x + dx, ny = y + dy;
              if (nx < 0 || ny < 0 || nx >= W || ny >= H) { near = true; break; } // 画布边缘也算外侧
              if (outside[ny * W + nx]) near = true;
            }
          }
          if (near) edge[p] = 1;
        }
      }

      const out = document.createElement('canvas'); out.width = W; out.height = H;
      const octx = out.getContext('2d');
      const O = octx.createImageData(W, H);
      let minX = W, minY = H, maxX = -1, maxY = -1;
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        // —— 件 alpha：内部=1；边缘带=差分分数；外域=0 ——
        const d = dArr[p];
        let aItem;
        if (outside[p]) aItem = 0;
        else if (edge[p]) aItem = Math.max(0.35, Math.min(1, d / 60));
        else aItem = 1;
        // —— 阴影 alpha：对已知阴影色解 (A2-A1)/(C-A1) ——
        let aSh = 0;
        {
          let acc = 0, n = 0;
          for (let c = 0; c < 3; c++) {
            const denom = SHADOW_RGB[c] - base.data[q + c];
            if (Math.abs(denom) > 24) {
              const a = (withShadow.data[q + c] - base.data[q + c]) / denom;
              if (a > -0.05 && a < 1.05) { acc += a; n++; }
            }
          }
          if (n > 0) aSh = Math.max(0, Math.min(1, acc / n));
        }
        if (aItem < 0.02 && aSh < 0.02) continue;
        // 合成：件在上、阴影在下
        const af = aItem + aSh * (1 - aItem);
        for (let c = 0; c < 3; c++) {
          let col;
          if (aItem > 0.02) {
            // 反预乘回件本色
            col = aItem > 0.01 ? (base.data[q + c] - shell.data[q + c] * (1 - aItem)) / aItem : 0;
            col = col * (aItem / af) + SHADOW_RGB[c] * (aSh * (1 - aItem) / af);
          } else {
            col = SHADOW_RGB[c];
          }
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
      // 设计画布域 → composite 空间（与 base.jpg 同一卡位 z：t=1.4 素墙起点态）
      const cr = cardRect(1.4);
      return {
        dataUrl: cropDataUrl(out, bbox),
        rect: { x: cr.dx + bbox.x * cr.k, y: cr.dy + bbox.y * cr.k, w: bbox.w * cr.k, h: bbox.h * cr.k },
        target: window.__v3.target(i),
      };
    };

    // 字效静态成品：清屏后调闭包 draw 函数，透明画布上裁剪
    window.__bakeText = (which) => {
      const { bctx, drawHook, drawBadge, drawStickerLabel, payload: pl } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      if (which === 'hook') drawHook(1.2);
      else if (which === 'badge') drawBadge(2.0);
      else if (which === 'label') drawStickerLabel(pl.labelAt + 0.9, 0);
      else throw new Error('unknown text ' + which);
      const img = bctx.getImageData(0, 0, 1080, 1920);
      const bbox = scanBbox(img.data, 1080, 1920, 8);
      if (!bbox) return { empty: true };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // 托盘页：清屏后 drawTray(t, placed, 0)，裁剪纸带+页点区域。
    // noCount（2026-11-18，活计数 v2）：true 时临时摘除 header 计数 fillText
    // （"n / 30"）——该数字改由 IR text 宿主 + counter 链原生表达，烘焙像素
    // 里再留一份会造成双层残影。托盘其余像素（左标签/页点/格子）不动。
    window.__bakeTray = (t, placed, noCount) => {
      const { bctx, drawTray, payload: pl, cardRect: crFn } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      const origFillText = bctx.fillText.bind(bctx);
      if (noCount) {
        // 屏蔽右计数整行（drawTray 里唯一的计数 fillText 是 `${placed} / ${total}`；
        // CTA msg / 勾格无 fillText，不受影响）——数字层改由 IR 原生表达。
        bctx.fillText = function (text, ...args) {
          if (typeof text === 'string' && text.includes(' / ')) return;
          return origFillText(text, ...args);
        };
      }
      try { drawTray(t, placed, 0); } finally { bctx.fillText = origFillText; }
      const TR = pl.tray;
      const cr = crFn(t);
      const gridX = cr.dx + (cr.dw - TR.gridW) / 2;
      const bbox = {
        x: Math.max(0, Math.round(gridX - 40)),
        y: Math.max(0, Math.round(TR.y - 14)),
        w: Math.min(1080, Math.round(gridX + TR.gridW + 40)) - Math.max(0, Math.round(gridX - 40)),
        h: Math.min(1920, Math.round(TR.y + TR.h + 60)) - Math.max(0, Math.round(TR.y - 14)),
      };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // 空槽+勾格：从「部分已放置」托盘帧裁单格
    window.__bakeCheckTile = (t, placed, itemIdx) => {
      const { bctx, drawTray, trayCell: tc } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, placed, 0);
      const c = tc(itemIdx, t);
      const TR = Bk.payload.tray;
      const bbox = { x: Math.round(c.x) - 2, y: Math.round(c.y) - 2, w: TR.cell + 4, h: TR.cell + 4 };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: { x: Math.round(c.x), y: Math.round(c.y), w: TR.cell, h: TR.cell } };
    };

    // 整帧底图：t=1.4 起点态（素墙空房 + 满托盘第 1 页 + 计数 0/30，无字无幽灵）。
    // 不能用 drawComposite(t=1.4)——钩子字/徽章已可见会烘进底图；这里复刻
    // drawComposite 的底纹+卡片段但跳过文案层。
    // v2（2026-11-18，活计数）：计数 "0 / 30" 不再烘进底图（noCount）——
    // 数字由 IR text 宿主 + counter 链驱动，烘焙副本会成双层残影。
    window.__bakeBase = () => {
      const Bk2 = window.__bake;
      const { bctx, B: comp, payload: pl, cardRect: crFn, drawTray, E, roundRectPath, clamp01, grainPattern } = Bk2;
      const t = 1.4;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      // 1) 底纹 + 压暗 + 顶暗 + 光晕（呼吸相位取 t=1.4）+ 颗粒 + 暗角
      bctx.drawImage(Bk2.backdropImg, 0, 0, 1080, 1920);
      bctx.fillStyle = 'rgba(58,38,18,0.13)';
      bctx.fillRect(0, 0, 1080, 1920);
      bctx.fillStyle = Bk2.topGrad;
      bctx.fillRect(0, 0, 1080, 430);
      const breath = 0.5 + 0.5 * Math.sin(2 * Math.PI * (2 * t) / pl.total - Math.PI / 2);
      const glowR = 760 + 150 * breath;
      const glow = bctx.createRadialGradient(190, 205, 0, 190, 205, glowR);
      glow.addColorStop(0, `rgba(255,198,132,${(0.15 + 0.09 * breath).toFixed(3)})`);
      glow.addColorStop(0.55, `rgba(255,172,96,${(0.05 + 0.04 * breath).toFixed(3)})`);
      glow.addColorStop(1, 'rgba(255,172,96,0)');
      bctx.fillStyle = glow;
      bctx.fillRect(0, 0, 1080, 1920);
      bctx.save();
      bctx.globalAlpha = 0.055;
      bctx.globalCompositeOperation = 'overlay';
      bctx.fillStyle = grainPattern;
      bctx.fillRect(0, 0, 1080, 1920);
      bctx.restore();
      bctx.fillStyle = Bk2.vignetteGrad;
      bctx.fillRect(0, 0, 1080, 1920);
      // 2) 纸卡（悬浮投影 + 素墙空房 E）
      const cr = crFn(t);
      bctx.save();
      roundRectPath(bctx, cr.dx, cr.dy, cr.dw, cr.dh, 26);
      bctx.shadowColor = 'rgba(34,20,9,0.34)';
      bctx.shadowBlur = 104;
      bctx.shadowOffsetY = 52;
      bctx.fillStyle = 'rgba(255,253,248,0.02)';
      bctx.fill();
      bctx.restore();
      bctx.save();
      roundRectPath(bctx, cr.dx, cr.dy, cr.dw, cr.dh, 26);
      bctx.shadowColor = 'rgba(34,20,9,0.55)';
      bctx.shadowBlur = 46;
      bctx.shadowOffsetY = 18;
      bctx.fillStyle = '#fffdf8';
      bctx.fill();
      bctx.restore();
      bctx.save();
      roundRectPath(bctx, cr.dx, cr.dy, cr.dw, cr.dh, 26);
      bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(E, cr.dx, cr.dy, cr.dw, cr.dh);
      bctx.restore();
      bctx.save();
      bctx.strokeStyle = 'rgba(112,86,54,0.20)';
      bctx.lineWidth = 2;
      roundRectPath(bctx, cr.dx + 1, cr.dy + 1, cr.dw - 2, cr.dh - 2, 25);
      bctx.stroke();
      bctx.restore();
      // 3) 托盘第 1 页满格（含页点；计数已由 noCount 摘除）
      const origFillTextB = bctx.fillText.bind(bctx);
      bctx.fillText = function (text, ...args) {
        if (typeof text === 'string' && text.includes(' / ')) return;
        return origFillTextB(text, ...args);
      };
      try { drawTray(t, 0, 0); } finally { bctx.fillText = origFillTextB; }
      return { dataUrl: comp.toDataURL('image/jpeg', 0.92) };
    };

    // 单元格矩形查询（页参考时刻的 composite 空间）
    window.__bakeCellRect = (i, t) => {
      const c = trayCell(i, t);
      return { x: c.x, y: c.y, w: Bk.payload.tray.cell, h: Bk.payload.tray.cell };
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

  const PAYLOAD = {
    docUrl: C.DOC_URL,
    docJson: C.RAW_DOC,
    total: C.TOTAL,
    dur: C.DUR,
    visOff: C.VIS_OFF,
    fadeStart: C.FADE_START,
    fadeDur: C.FADE_DUR,
    cardW: C.CARD_W,
    cardCy: C.CARD_CY,
    labelAt: C.LABEL_AT,
    tray: C.TRAY,
    pageSize: C.PAGE_SIZE,
    flips: C.FLIPS,
    hook: C.HOOK,
    badge: C.BADGE,
    label: C.LABEL,
    items: C.ITEMS.map(({ kind, pan, ...rest }) =>
      kind === 'bb'
        ? { renderMode: 'billboard', ...rest }
        : { renderMode: 'decal', rotationDeg: rest.rotationDeg ?? 0, ...rest },
    ),
  };

  console.log('[prep] 启动 vite…');
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    total: C.TOTAL, dur: C.DUR, visOff: C.VIS_OFF,
    labelAt: C.LABEL_AT, fadeStart: C.FADE_START, fadeDur: C.FADE_DUR,
    pageSize: C.PAGE_SIZE, flips: C.FLIPS, tray: C.TRAY,
    // 页参考时刻：翻页是 0.26s 整页滑动动画，+0.30s 确保滑完再烘（否则两页叠印进资产）
    pageRefTimes: [1.5, Number((C.FLIPS[0] + 0.30).toFixed(3)), Number((C.FLIPS[1] + 0.30).toFixed(3))],
    items: [], order: null,
    texts: {}, trayPages: [], base: null,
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
    manifest.order = await page.evaluate(() => window.__bake.order);

    console.log('[bake] 注入烘焙函数…');
    await bakePageFns(page);

    // 1) 底图（循环末帧）
    console.log('[bake] base.jpg（循环末帧整帧）…');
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
        mode: it.renderMode === 'billboard' ? 'bb' : 'decal',
        start: Number(it.start.toFixed(3)), land: Number((it.start + C.DUR).toFixed(3)),
        file, rect: r.rect, target: r.target,
      });
      if ((i + 1) % 10 === 0) console.log(`  … ${i + 1}/${PAYLOAD.items.length} 件`);
    }

    // 3) 托盘页（p1 烘在底图里，只导 p2/p3）+ 勾格。
    //    v2（活计数）：noCount=true——右计数 "n / 30" 不进托盘页像素。
    const landedAt = (t) => C.ITEMS.filter((it) => t >= it.start + C.DUR).length;
    const trayJobs = [
      ['tray-p2.png', manifest.pageRefTimes[1], landedAt(manifest.pageRefTimes[1])],
      ['tray-p3.png', manifest.pageRefTimes[2], landedAt(manifest.pageRefTimes[2])],
    ];
    for (const [file, t, placed] of trayJobs) {
      const r = await page.evaluate(({ tt, pc }) => window.__bakeTray(tt, pc, true), { tt: t, pc: placed });
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.trayPages.push({ file, rect: r.rect, at: t, placed });
    }
    // 勾格：取 8.4s（placed=20 → 页 2 的 slot 0-7 已勾）裁 slot 0（item 12）
    const tileR = await page.evaluate(({ tt, pc, ii }) => window.__bakeCheckTile(tt, pc, ii), { tt: 8.4, pc: 20, ii: 12 });
    writeFileSync(path.join(ASSET_DIR, 'check-tile.png'), Buffer.from(tileR.dataUrl.split(',')[1], 'base64'));
    manifest.checkTile = { file: 'check-tile.png', cellRect: tileR.rect, refAt: 8.4 };

    // 4) 字效三件
    for (const which of ['hook', 'badge', 'label']) {
      const r = await page.evaluate((w) => window.__bakeText(w), which);
      if (r.empty) { console.warn(`[warn] text ${which} 为空`); continue; }
      const file = `text-${which}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.texts[which] = { file, rect: r.rect };
    }
    manifest.texts.hook.inAt = C.HOOK.start; manifest.texts.hook.outAt = C.HOOK.fadeStart;
    manifest.texts.badge.inAt = C.BADGE.at; manifest.texts.badge.outAt = C.BADGE.out + 0.38;
    manifest.texts.label.inAt = C.LABEL_AT; manifest.texts.label.outAt = C.FADE_START;

    // 5) 每件的托盘格矩形（页参考时刻，composite 空间）——一次批量
    {
      const queries = manifest.items.map((it) => ({
        idx: it.idx,
        pg: Math.floor(it.idx / C.PAGE_SIZE),
      }));
      const rects = await page.evaluate((qs) => qs.map(({ idx, pg }) => {
        const ref = window.__bake.payload
          ? [1.5, window.__bake.payload.flips[0] + 0.05, window.__bake.payload.flips[1] + 0.05][Math.min(pg, 2)]
          : null;
        const c = window.__bake.trayCell(idx, ref);
        return { x: c.x, y: c.y, w: window.__bake.payload.tray.cell, h: window.__bake.payload.tray.cell };
      }), queries);
      for (let k = 0; k < manifest.items.length; k++) {
        manifest.items[k].page = queries[k].pg;
        manifest.items[k].cellRect = rects[k];
      }
    }

    // 6) 活计数几何（v2，2026-11-18）：右侧 "n / 30" 改由 IR text 宿主 + counter 链
    //    原生表达。这里量出三页参考态的锚点几何（右对齐点 + 基线）与每个
    //    n∈[0,30] 的整串宽（Baloo 800 26px，页面已加载品牌字体，measureText
    //    与原片 drawTray 同一闭包同一字体状态）。
    //    语义差异如实记录：原片计数随每次落件做 26→35px 的弹性 pop + 引擎微缩
    //    （cr.dw(t)），IR 链是静态 26px 定位（跳变时刻正确、无 pop 缩放、无
    //    引擎 z 变化）；右锚恒定 → 视觉重心稳。
    {
      const probe = await page.evaluate(() => {
        const { bctx, payload: pl, cardRect: crFn, FF } = window.__bake;
        const N = pl.items.length;
        const widths = {};
        for (let n = 0; n <= N; n++) {
          bctx.font = FF(800, 26);
          widths[n] = bctx.measureText(`${n} / ${N}`).width;
        }
        const anchors = [1.5, pl.flips[0] + 0.3, pl.flips[1] + 0.3].map((t) => {
          const cr = crFn(t);
          return {
            refT: t,
            rightX: cr.dx + cr.dw - 42, // drawTray 的右对齐 x
            baselineY: pl.tray.y + 19,  // drawTray 的 y（alphabetic 基线）
          };
        });
        return { widths, anchors, total: N };
      });
      manifest.counter = probe;
    }

    // 6b) 字效文本几何（v2 实验数据）：hook 双词 / badge 一行 的词宽与布局
    //     （Baloo 800 已加载，measureText 与原片 drawHook/drawBadge 同一闭包）。
    //     hook 布局复刻 drawHook：gapW=size*0.30，行内逐词居中排布，词中心
    //     y=hp.y1（textBaseline middle）；badge 文本中心 (540, bd.y+2)，
    //     框 bw=tw+56, bh=84。
    {
      const probe = await page.evaluate(() => {
        const { bctx, FF, payload: pl } = window.__bake;
        const hp = pl.hook, bd = pl.badge;
        bctx.font = FF(800, hp.size);
        const words = hp.line1;
        const widths = words.map((w) => bctx.measureText(w).width);
        const gapW = hp.size * 0.30;
        const total = widths.reduce((a, b) => a + b, 0) + gapW * (words.length - 1);
        let x = 540 - total / 2;
        const wordRects = words.map((w, i) => {
          const cx = x + widths[i] / 2;
          x += widths[i] + gapW;
          return { text: w, cx, cy: hp.y1, w: widths[i] };
        });
        bctx.font = FF(800, bd.size);
        const bdw = bctx.measureText(bd.text).width;
        return {
          hook: { size: hp.size, gapW, total, wordRects, fontPx: hp.size },
          badge: { text: bd.text, size: bd.size, tw: bdw, bw: bdw + 56, bh: 84, cx: 540, cy: bd.y + 2 },
        };
      });
      manifest.textGeom = probe;
    }

    // 7) 品牌字体（fontAssets，照 export-speedrun-assets 首战配方）：Baloo 2
    //    Variable 拷入资产目录，family 遮蔽 "Noto Sans SC Sub"（.el-text 字体栈
    //    第一名）→ 声明规则赢，计数 text 宿主自动用上 Baloo 字形（拉丁数字）。
    //    限制如实记录：.el-text 锁 400 字重 → 原片计数 800 会偏细。
    {
      const fontSrc = path.join(ROOT, 'web', 'node_modules', '@fontsource-variable', 'baloo-2', 'files', 'baloo-2-latin-wght-normal.woff2');
      copyFileSync(fontSrc, path.join(ASSET_DIR, 'baloo.woff2'));
      manifest.fontAsset = {
        file: 'baloo.woff2', key: 'video/toolsite/baloo.woff2',
        family: 'Noto Sans SC Sub', weight: '1 1000',
      };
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
