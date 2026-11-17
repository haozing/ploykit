#!/usr/bin/env node
/**
 * export-lightsout-assets.mjs —— 把「最后一张，灯灭」v4 概念片烘焙成
 * ploykit Video Studio（IR + GSAP 管线）素材包。
 *
 * 配方：逐件位姿（落位 pop）+ 全局渐暗（夜景终态两层盖场 fade）：
 *   base.jpg            t=0 起点整帧（平色底 #f5efe2 + 素墙空房卡 + 白 mat +
 *                       托盘第 1 页 30 件缩略图未勾 + 计数 0/30）——IR 常驻底图
 *   night-dark.jpg      满夜·仅暗层终态（na=1, na2=0：深蓝 0.72 压卡内区）
 *   night-full.jpg      满夜·含辉光终态（na=1, na2=1：+月光/光池/月束/星/萤/暖灯）
 *                       两层分相位 fadeIn 复刻原片 drawNight 的两段 ramp
 *                       （暗层 easeInOut 2s；辉光滞后 0.7s 线性 1.3s）
 *   placed-NN.png ×30   每件最终位姿（带件−空房差分 + 洪泛外域；lightsout 无
 *                       接触阴影 pass——原片 __renderFrame 不画阴影）
 *   tray-p2.png         托盘第 2 页（页参考时刻态，含计数 11/30）
 *   tray-p3.png         托盘第 3 页（placed=30 终态——该页窗口覆盖入夜与定格）
 *   check-tile.png      空槽+绿勾单格裁剪（全部格子通用，落位时刻窗口亮起）
 *   text-capOpen/cap.png 开场/收尾字幕静态成品（Nunito 900 62 + 5px #171009
 *                       描边已烘进像素）
 *   manifest.json       IR 生成器所需全部时间轴常量 + composite 空间矩形
 *
 * 关键实现点：
 *   - 全部资产映射在 z(t=0)=1.0 卡内房间几何（原片房间图缓推 1.0→1.05，
 *     IR 无运镜概念——接受恒定 5% 缩放漂移，见报告框架问题清单）
 *   - 夜景两帧 = 「hack payload 的 item.start/flips 得满屋满勾底板（z=1.0）」
 *     + 直接调闭包 drawNight(t, camZ0) 盖层（绕开 drawComposite 的 z(t)）
 *   - 壳图坑册：原片 2026-11-14 旧素墙壳——运行者需先把旧壳放进
 *     web/public/templates/room_shell_A/shell.webp（vite 服务 web/public/），
 *     烘完恢复（git show 0f3ef48~1:assets/...；shell-1448.webp 暂移 /tmp/）
 *
 * 用法：node web/scripts/export-lightsout-assets.mjs（vite :5224）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'lightsout-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5224;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 从 video-lightsout-v4.mjs 提取常量段 ==================== */
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-lightsout-v4.mjs'), 'utf8');
const sliceStart = SRC.indexOf('/* ==================== 时间轴');
const sliceEnd = SRC.indexOf('/* ==================== 程序化音效');
if (sliceStart < 0 || sliceEnd < 0 || sliceEnd <= sliceStart) {
  throw new Error('常量段提取失败：找不到边界标记');
}
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'lightsout');
const VITE_PORT = 5214;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const LAYOUT_FILE = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
const DOC_URL = '/templates/room_shell_A/project.template.json';
${SRC.slice(sliceStart, sliceEnd)}`;

// 常量段是 ESM（import 绑定），Function 体内看不到——shim 到 globalThis。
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
  FPS, ITEM_START, STAGGER, DUR, DROP, LAST_LAND, NIGHT_T, NIGHT_DUR,
  CAP_T, CAP_OUT_T, OPEN_T, OPEN_OUT_T, TOTAL,
  LAST_ASSET, ITEMS, LAST_ID,
  RAW_DOC, DOC_URL, NIGHT, CARD, TRAY, PAGE_SIZE, FLIPS, PAYLOAD,
};`,
);
const C = loadConstants();
console.log(`[const] 片长 ${C.TOTAL.toFixed(2)}s @${C.FPS}fps | ${C.ITEMS.length} 件 | 入夜 ${C.NIGHT_T.toFixed(2)}s +${C.NIGHT_DUR}s | 末件 ${C.LAST_ID}（${C.LAST_ASSET}）`);

/* ==================== 提取 vsPageInit 并注入 __bake 导出口 ==================== */
const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 进程基建');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 提取失败');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点标记未找到');
const INJECT = `window.__bake = {
  loadScene, runPipeline, R, T, D, P, scene0, faces, W, H,
  A, actx, bctx, B, payload, aspects,
  cardRect, trayCell, drawTray, drawNight, drawComposite,
  clamp01, easeOutCubic, easeInOut, strokeTextMain, roundRectPath,
};
window.__vsReady = true;`;
vsSrc = vsSrc.replace(INJECT_BEFORE, INJECT);

/* ==================== 进程基建 ==================== */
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
  if (r.status !== 0 && !r.stdout) return;
  const pids = new Set();
  for (const line of r.stdout.split('\n')) {
    if (!line.includes(`:${VITE_PORT}`) || !line.includes('LISTENING')) continue;
    const pid = line.trim().split(/\s+/).pop();
    if (pid && pid !== '0' && pid !== '4') pids.add(pid);
  }
  for (const pid of pids) {
    console.log(`[prep] 端口 ${VITE_PORT} 被 PID ${pid} 占用，taskkill /T /F`);
    spawnSync('taskkill', ['/PID', pid, '/T', '/F'], { encoding: 'utf8' });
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
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\nstdout:\n${out}\nstderr:\n${err}`)), 90_000);
    child.stdout.on('data', (d) => {
      out += d;
      if (/Local:\s/.test(out) || /ready in/.test(out)) {
        clearTimeout(timer);
        resolve(child);
      }
    });
    child.stderr.on('data', (d) => { err += d; });
    child.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`vite 提前退出（code=${code}）\nstdout:\n${out}`));
    });
  });
}

function stopVite(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill('SIGKILL');
}

/* ==================== 页面侧烘焙函数 ==================== */
async function bakePageFns(page) {
  return page.evaluate(() => {
    const Bk = window.__bake;
    const { loadScene, runPipeline, R, scene0, faces, actx, W, H, payload, aspects, drawNight } = Bk;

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
      const src = canvas.canvas || canvas;
      const c = document.createElement('canvas');
      c.width = bbox.w; c.height = bbox.h;
      c.getContext('2d').drawImage(src, bbox.x, bbox.y, bbox.w, bbox.h, 0, 0, bbox.w, bbox.h);
      return c.toDataURL('image/png');
    }

    // 渲染 items 子集到 actx（设计画布域）。lightsout 无接触阴影 pass。
    function renderSubset(items) {
      const states = items.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
      const doc = { schemaVersion: 4, scene: { ...scene0, items: states } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null }, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      return result;
    }

    // 引擎渲染序（z 序真源）
    window.__bakeOrder = () => {
      const result = renderSubset(payload.items);
      return result.render.items.map((pk) => pk.itemId);
    };

    // 逐件透明 PNG：带件 − 空房差分 + 外域洪泛（studio-pilot 配方，阴影分支删去）
    window.__bakeItem = (i) => {
      const it = payload.items[i];
      const base = renderSubset([it]);
      const baseImg = actx.getImageData(0, 0, W, H);
      renderSubset([]);
      const shell = actx.getImageData(0, 0, W, H);

      const N_PX = W * H;
      const dArr = new Uint8Array(N_PX);
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        let d = 0;
        for (let c = 0; c < 3; c++) {
          const dd = Math.abs(baseImg.data[q + c] - shell.data[q + c]);
          if (dd > d) d = dd;
        }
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
      for (let y = 0; y < H; y++) {
        for (let x = 0; x < W; x++) {
          const p = y * W + x;
          if (outside[p]) continue;
          let near = false;
          for (let dy = -1; dy <= 1 && !near; dy++) {
            for (let dx = -1; dx <= 1 && !near; dx++) {
              const nx = x + dx, ny = y + dy;
              if (nx < 0 || ny < 0 || nx >= W || ny >= H) { near = true; break; }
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
        const d = dArr[p];
        let aItem;
        if (outside[p]) aItem = 0;
        else if (edge[p]) aItem = Math.max(0.35, Math.min(1, d / 60));
        else aItem = 1;
        if (aItem < 0.02) continue;
        for (let c = 0; c < 3; c++) {
          const col = aItem > 0.01 ? (baseImg.data[q + c] - shell.data[q + c] * (1 - aItem)) / aItem : 0;
          O.data[q + c] = Math.max(0, Math.min(255, Math.round(col)));
        }
        O.data[q + 3] = Math.round(aItem * 255);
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
      // 设计画布域 → composite 空间（z(t=0)=1.0：RW=C.w-24，卡内居中）
      const cam = window.__camZ0();
      const kk = cam.k2;
      return {
        dataUrl: cropDataUrl(out, bbox),
        rect: { x: cam.rx + bbox.x * kk, y: cam.ry + bbox.y * kk, w: bbox.w * kk, h: bbox.h * kk },
      };
    };

    // z=1.0 卡内房间几何（drawComposite 在 t=0 的房间图矩形；k2 = rw/W 供 drawNight）
    window.__camZ0 = () => {
      const Cc = payload.card;
      const RW = Cc.w - 24;
      const rw = RW, rh = RW * (H / W);
      const cx = Cc.x + Cc.w / 2, cy = Cc.y + Cc.h / 2;
      return { rx: cx - rw / 2, ry: cy - rh / 2, k2: rw / W };
    };

    // 满屋底板（z=1.0）：hack item.start=-1 + flips=[-1,-1] → drawComposite(0)
    // = 全件在位 + 托盘第 3 页全勾 + 计数 30/30、无夜景（t=0）无字幕。
    window.__bakeFullStage = () => {
      const pl = payload;
      const saveStarts = pl.items.map((it) => it.start);
      const saveFlips = pl.flips.slice();
      pl.items.forEach((it) => { it.start = -1; });
      pl.flips = [-1, -1];
      Bk.drawComposite(0);
      pl.items.forEach((it, i) => { it.start = saveStarts[i]; });
      pl.flips = saveFlips;
      return true;
    };

    // 夜景终态：__bakeFullStage 打底 + drawNight(tNight, camZ0) 盖层。
    // na=1 & na2=0（仅暗层）：nightDur=0.7, nightT=tNight-0.7；
    // na=1 & na2=1（含辉光）：nightDur 原值, nightT=tNight-2。
    window.__bakeNight = (tNight, glow) => {
      const pl = payload;
      window.__bakeFullStage();
      const saveNightT = pl.nightT, saveNightDur = pl.nightDur;
      if (glow) { pl.nightT = tNight - 2.0; pl.nightDur = 2.0; }
      else { pl.nightT = tNight - 0.7; pl.nightDur = 0.7; }
      drawNight(tNight, window.__camZ0());
      pl.nightT = saveNightT; pl.nightDur = saveNightDur;
      return { dataUrl: Bk.B.toDataURL('image/jpeg', 0.92) };
    };

    // 托盘页（placed 传入决定计数文字；格态由真实 item 时间决定）
    window.__bakeTray = (t, placed) => {
      const { bctx, drawTray } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, placed);
      const TR = payload.tray;
      const Cc = payload.card;
      const gridX = Cc.x + (Cc.w - TR.gridW) / 2;
      const bbox = {
        x: Math.max(0, Math.round(gridX - 40)),
        y: Math.max(0, Math.round(TR.y - 14)),
        w: Math.min(1080, Math.round(gridX + TR.gridW + 40)) - Math.max(0, Math.round(gridX - 40)),
        h: Math.min(1920, Math.round(TR.y + TR.h + 60)) - Math.max(0, Math.round(TR.y - 14)),
      };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // 空槽+勾格单格（从已勾页裁剪）
    window.__bakeCheckTile = (t, itemIdx) => {
      const { bctx, drawTray, trayCell: tc } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, 0);
      const c = tc(itemIdx);
      const TR = payload.tray;
      const bbox = { x: Math.round(c.x) - 2, y: Math.round(c.y) - 2, w: TR.cell + 4, h: TR.cell + 4 };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: { x: Math.round(c.x), y: Math.round(c.y), w: TR.cell, h: TR.cell } };
    };

    // 底图：t=0 起点态（素墙空房 + 托盘第 1 页 0/30，无夜景无字幕）
    window.__bakeBase = () => {
      Bk.drawComposite(0);
      return { dataUrl: Bk.B.toDataURL('image/jpeg', 0.92) };
    };

    // 字幕静态成品（同 drawComposite 参数：居中 540,895，900 62px Nunito + 5px 描边）
    window.__bakeCap = (text) => {
      const { bctx, strokeTextMain } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      strokeTextMain(text, 540, 895, '900 62px "Nunito Variable"', '#ffffff', 5, 1);
      const img = bctx.getImageData(0, 0, 1080, 1920);
      const bbox = scanBbox(img.data, 1080, 1920, 8);
      if (!bbox) return { empty: true };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // 单元格矩形（composite 空间）
    window.__bakeCellRect = (i) => {
      const c = Bk.trayCell(i);
      return { x: c.x, y: c.y, w: payload.tray.cell, h: payload.tray.cell };
    };

    return { ok: true };
  });
}

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(ASSET_DIR, { recursive: true, force: true });
  mkdirSync(ASSET_DIR, { recursive: true });
  const t0 = Date.now();

  const PAYLOAD = C.PAYLOAD;
  const T_NIGHT_END = C.NIGHT_T + C.NIGHT_DUR; // 15.2（终态相位）

  console.log('[prep] 启动 vite…');
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    total: C.TOTAL, dur: C.DUR,
    itemStart: C.ITEM_START, stagger: C.STAGGER,
    nightT: C.NIGHT_T, nightDur: C.NIGHT_DUR, nightGlowT: C.NIGHT_T + 0.7,
    capT: C.CAP_T, capOutT: C.CAP_OUT_T, openT: C.OPEN_T, openOutT: C.OPEN_OUT_T,
    lastLand: C.LAST_LAND, lastId: C.LAST_ID,
    pageSize: C.PAGE_SIZE, flips: C.FLIPS, tray: C.TRAY,
    items: [], order: null,
    texts: {}, trayPages: [], base: null, night: {},
  };
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器…');
    // lightsout-v4 的 vsPageInit(payload) 直收 payload（无 {payload,backdrop} 包裹）
    const initFn = new Function('initArgs', `return (${vsSrc})(initArgs);`);
    const init = await page.evaluate(initFn, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件`);

    console.log('[bake] 注入烘焙函数…');
    await bakePageFns(page);
    manifest.order = await page.evaluate(() => window.__bakeOrder());

    // 1) 底图（起点态）
    console.log('[bake] base.jpg（起点整帧）…');
    const baseR = await page.evaluate(() => window.__bakeBase());
    writeFileSync(path.join(ASSET_DIR, 'base.jpg'), Buffer.from(baseR.dataUrl.split(',')[1], 'base64'));
    manifest.base = { file: 'base.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 } };

    // 2) 夜景两层终态（z=1.0 几何）
    console.log('[bake] night-dark.jpg / night-full.jpg（满夜两层，z=1.0）…');
    const nd = await page.evaluate(({ tt }) => window.__bakeNight(tt, false), { tt: T_NIGHT_END });
    writeFileSync(path.join(ASSET_DIR, 'night-dark.jpg'), Buffer.from(nd.dataUrl.split(',')[1], 'base64'));
    const nf = await page.evaluate(({ tt }) => window.__bakeNight(tt, true), { tt: T_NIGHT_END });
    writeFileSync(path.join(ASSET_DIR, 'night-full.jpg'), Buffer.from(nf.dataUrl.split(',')[1], 'base64'));
    manifest.night = {
      dark: { file: 'night-dark.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 }, at: C.NIGHT_T, dur: C.NIGHT_DUR },
      glow: { file: 'night-full.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 }, at: C.NIGHT_T + 0.7, dur: 1.3 },
    };

    // 3) 逐件透明位姿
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
        isLast: it.assetId === C.LAST_ASSET,
        file, rect: r.rect,
      });
      if ((i + 1) % 10 === 0) console.log(`  … ${i + 1}/${PAYLOAD.items.length} 件`);
    }

    // 4) 托盘页：p2 = 页参考时刻态；p3 = placed=30 终态（窗口覆盖入夜+定格）
    const landedAt = (t) => C.ITEMS.filter((it) => t >= it.start + C.DUR).length;
    const trayJobs = [
      ['tray-p2.png', Number((C.FLIPS[0] + 0.30).toFixed(3)), landedAt(C.FLIPS[0] + 0.30)],
      ['tray-p3.png', Math.min(C.TOTAL - 0.5, C.LAST_LAND + 0.8), 30],
    ];
    for (const [file, t, placed] of trayJobs) {
      const r = await page.evaluate(({ tt, pc }) => window.__bakeTray(tt, pc), { tt: t, pc: placed });
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.trayPages.push({ file, rect: r.rect, at: t, placed });
    }
    // 勾格：t=6.0（页 1，item 5 已落）裁其格
    const tileR = await page.evaluate(({ tt, ii }) => window.__bakeCheckTile(tt, ii), { tt: 6.0, ii: 5 });
    writeFileSync(path.join(ASSET_DIR, 'check-tile.png'), Buffer.from(tileR.dataUrl.split(',')[1], 'base64'));
    manifest.checkTile = { file: 'check-tile.png', cellRect: tileR.rect, refAt: 6.0 };

    // 5) 字幕两件
    for (const [key, text] of [['capOpen', PAYLOAD.capOpen], ['cap', PAYLOAD.cap]]) {
      const r = await page.evaluate((tx) => window.__bakeCap(tx), text);
      if (r.empty) { console.warn(`[warn] cap ${key} 为空`); continue; }
      const file = `text-${key}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.texts[key] = { file, rect: r.rect };
    }
    manifest.texts.capOpen.inAt = C.OPEN_T; manifest.texts.capOpen.outAt = C.OPEN_OUT_T;
    manifest.texts.cap.inAt = C.CAP_T; manifest.texts.cap.outAt = C.CAP_OUT_T;

    // 6) 每件托盘格矩形
    {
      const queries = manifest.items.map((it) => ({ idx: it.idx, pg: Math.floor(it.idx / C.PAGE_SIZE) }));
      const rects = await page.evaluate((qs) => qs.map(({ idx }) => window.__bakeCellRect(idx)), queries);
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
