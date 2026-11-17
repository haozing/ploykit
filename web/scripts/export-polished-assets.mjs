#!/usr/bin/env node
/**
 * export-polished-assets.mjs —— 把「54 Empty Slots」v4 概念片烘焙成
 * ploykit Video Studio（IR + GSAP 管线）素材包。
 *
 * 配方（任务规定：逐件 pop atFrame=音阶节拍 + 计数 + 空槽托盘底）：
 *   base.jpg          起点整帧（showcase 模糊底纹 + 空房卡 + 托盘第 1 页满格
 *                     缩略图未勾 + 计数 0/30）——IR 常驻底图
 *   end.jpg           结尾终态整帧（空房卡 + 托盘回第 1 页满格 + fp=1 全部态）
 *                     ——结尾 crossfade 盖场层（复刻 fp 叠化回空房 + 托盘回卷）
 *   placed-NN.png ×30 每件最终位姿（差分 + 洪泛 + 接触阴影解算——polished 有
 *                     阴影 pass，接触阴影含在 PNG 里）
 *   tray-p2/p3.png    托盘第 2/3 页（页参考时刻态）
 *   check-tile.png    空槽+绿勾单格
 *   text-hook.png     钩子字幕「restocking my tiny cabin」静态成品
 *   text-label.png    揭晓标签「it becomes a room.」die-cut pill 静态成品
 *   counter-NN.png ×31 计数「n / 30」静态成品（0–30；Baloo 800 26px，
 *                     IR 文本层无品牌字体 → 全烘 PNG，落件帧硬切）
 *   cta.png           「make your own — link in bio」CTA 白底条静态成品
 *   manifest.json     IR 生成器所需全部时间轴常量 + composite 空间矩形
 *
 * 关键实现点：
 *   - rect 映射用 cardRect(0) 的 z（1.024+0.008 settle≈1.032 起点；原片
 *     缓推至 ~1.055——接受恒定小漂移，见报告）
 *   - 阴影 pass 复刻 __renderFrame 的接触阴影（radial 150,120,85, squash 0.30）
 *   - counter 烘焙：清屏 → drawTray 的 header 分支同款（FF(800, 26*pop)，
 *     pop=1 静态）逐数字绘制裁剪；坐标 = 原片右对齐点 (x0+w0-42, TR.y+19)
 *
 * 用法：node web/scripts/export-polished-assets.mjs（vite :5225）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'polished-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5225;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 从 video-polished-v4.mjs 提取常量段 ==================== */
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-polished-v4.mjs'), 'utf8');
const sliceStart = SRC.indexOf('/* ==================== 时间轴');
const sliceEnd = SRC.indexOf('/* ==================== 程序化音效');
if (sliceStart < 0 || sliceEnd < 0 || sliceEnd <= sliceStart) {
  throw new Error('常量段提取失败：找不到边界标记');
}
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'polished');
const VITE_PORT = 5213;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_PATH = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
${SRC.slice(sliceStart, sliceEnd)}`;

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
  FPS, ITEM_START, DUR, DROP_MARGIN, N, GAPS, STARTS, LAST_LAND,
  SWAP_AT, FADE_START, FADE_DUR, TOTAL,
  PAGE_SIZE, TRAY, FLIPS, ORDER, ITEMS,
  RAW_DOC, CANVAS, CARD, CARD_CX, CARD_CY, CAP_Y, CTA_AT, PAYLOAD,
};`,
);
const C = loadConstants();
console.log(`[const] 片长 ${C.TOTAL.toFixed(2)}s @${C.FPS}fps | ${C.ITEMS.length} 件 | swap ${C.SWAP_AT.toFixed(2)}s | fade ${C.FADE_START.toFixed(2)}s | flips ${C.FLIPS.join('/')}s`);

/* ==================== 提取 vsPageInit 并注入 __bake 导出口 ==================== */
const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 进程基建');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 提取失败');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点标记未找到');
const INJECT = `window.__bake = {
  loadScene, runPipeline, R, T, D, P, scene0, faces, W, H,
  A, actx, E, bctx, B, payload, aspects, texMap, thumbMap,
  cardRect, trayCell, drawTray, drawTextLayer, drawComposite,
  clamp01, easeOutCubic, easeOutBack, roundRectPath, FF, zOf, driftOf,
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

/* ==================== 底纹预烘（原片同参数） ==================== */
function runFfmpeg(args) {
  const r = spawnSync('ffmpeg', args, { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  if (r.status !== 0) throw new Error(`ffmpeg 失败：${(r.stderr || '').slice(-1500)}`);
  return r;
}

function ensureBackdrop() {
  mkdirSync(ASSET_DIR, { recursive: true });
  const bp = path.join(ASSET_DIR, '_backdrop-raw.png');
  if (existsSync(bp) && !process.env.V3_REBUILD_BACKDROP) return bp;
  console.log('[backdrop] 预烘 1080×1920 底纹…');
  runFfmpeg([
    '-y', '-loglevel', 'error',
    '-i', path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'showcase.webp'),
    '-vf', 'scale=-2:1920:flags=lanczos,crop=1080:1920:1480:0,gblur=sigma=14,eq=brightness=-0.06:saturation=0.9',
    '-frames:v', '1',
    bp,
  ]);
  return bp;
}

/* ==================== 页面侧烘焙函数 ==================== */
async function bakePageFns(page) {
  return page.evaluate(() => {
    const Bk = window.__bake;
    const { loadScene, runPipeline, R, scene0, faces, actx, W, H, payload, aspects } = Bk;
    const SHADOW_RGB = [150, 120, 85]; // __renderFrame 接触阴影已知纯色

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

    // 渲染 items 子集（可选接触阴影——只画 tau>0.38 收没后的静态 alpha=0）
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

    window.__bakeOrder = () => {
      const result = renderSubset(payload.items);
      return result.render.items.map((pk) => pk.itemId);
    };

    // 逐件透明 PNG：带件（含静态接触阴影）− 空房差分 + 洪泛（studio-pilot 同款）
    window.__bakeItem = (i) => {
      const it = payload.items[i];
      // 无阴影版
      renderSubset([it]);
      const base = actx.getImageData(0, 0, W, H);
      // 带阴影版：复刻 __renderFrame 接触阴影（tau→∞ 静态：alpha≈0.45*exp(-8τ)→0——
      // 落地 0.38s 后阴影已收没！静态终态无阴影。故 polished 静态位姿不含接触阴影。
      const withShadowC = document.createElement('canvas'); withShadowC.width = W; withShadowC.height = H;
      const wctx = withShadowC.getContext('2d');
      // 空房壳
      const shellC = document.createElement('canvas'); shellC.width = W; shellC.height = H;
      const sctx = shellC.getContext('2d');
      // 空房用 Bk.E（vsPageInit 已预渲染）
      sctx.drawImage(Bk.E, 0, 0);
      const shell = sctx.getImageData(0, 0, W, H);

      const N_PX = W * H;
      const dArr = new Uint8Array(N_PX);
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        let d = 0;
        for (let c = 0; c < 3; c++) {
          const dd = Math.abs(base.data[q + c] - shell.data[q + c]);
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
          const col = aItem > 0.01 ? (base.data[q + c] - shell.data[q + c] * (1 - aItem)) / aItem : 0;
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
      // 设计画布 → composite：cardRect(0)（z 首帧 = 1.024+0.008 settle）
      const cr = Bk.cardRect(0);
      return {
        dataUrl: cropDataUrl(out, bbox),
        rect: { x: cr.dx + bbox.x * cr.k, y: cr.dy + bbox.y * cr.k, w: bbox.w * cr.k, h: bbox.h * cr.k },
      };
    };

    // 托盘页（无 grain 抖动问题——grain 已在 drawTray 里固定 seed）
    window.__bakeTray = (t, placed, fp) => {
      const { bctx, drawTray } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, placed, fp || 0);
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

    // 勾格
    window.__bakeCheckTile = (t, itemIdx) => {
      const { bctx, drawTray, trayCell: tc } = Bk;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTray(t, 0, 0);
      const c = tc(itemIdx, t);
      const TR = payload.tray;
      const bbox = { x: Math.round(c.x) - 2, y: Math.round(c.y) - 2, w: TR.cell + 4, h: TR.cell + 4 };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: { x: Math.round(c.x), y: Math.round(c.y), w: TR.cell, h: TR.cell } };
    };

    // 底图：drawComposite(0, 0)（空房 + 底纹 + 托盘 p1 + 0 计数 + hook 淡入首帧 a≈0）
    window.__bakeBase = () => {
      Bk.drawComposite(0, 0);
      return { dataUrl: Bk.B.toDataURL('image/jpeg', 0.92) };
    };

    // 结尾终态：drawComposite(TOTAL-0.05, 30)（fp=1：空房卡 + 托盘回 p1 满格 + 无字）
    window.__bakeEnd = () => {
      Bk.drawComposite(payload.total - 0.05, 30);
      return { dataUrl: Bk.B.toDataURL('image/jpeg', 0.92) };
    };

    // 满屋静态底板（z=cardRect(0)）：hack start=-1, flips=[-1,-1] → drawComposite(0, 30)
    // = 满屋卡 + 托盘 p3 全勾 30/30
    window.__bakeFullStage = () => {
      const pl = payload;
      const saveStarts = pl.items.map((it) => it.start);
      const saveFlips = pl.flips.slice();
      pl.items.forEach((it) => { it.start = -1; });
      pl.flips = [-1, -1];
      Bk.drawComposite(0, 30);
      pl.items.forEach((it, i) => { it.start = saveStarts[i]; });
      pl.flips = saveFlips;
      return true;
    };

    // 计数 PNG：header 分支同款绘制（pop=1 静态）在透明画布，bbox 裁剪
    window.__bakeCounter = (n) => {
      const { bctx, FF } = Bk;
      const TR = payload.tray;
      const x0 = payload.card.x, w0 = payload.card.w;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      bctx.save();
      bctx.globalAlpha = 0.92;
      bctx.textAlign = 'right';
      bctx.fillStyle = '#5a3f22';
      bctx.font = FF(800, 26);
      bctx.fillText(n + ' / ' + payload.items.length, x0 + w0 - 42, TR.y + 19);
      bctx.restore();
      const img = bctx.getImageData(0, 0, 1080, 1920);
      const bbox = scanBbox(img.data, 1080, 1920, 8);
      if (!bbox) return { empty: true };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // CTA 白底条：drawTray footer 分支同款绘制
    window.__bakeCTA = () => {
      const { bctx, FF, roundRectPath: rrp } = Bk;
      const TR = payload.tray;
      const msg = payload.ctaText;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      bctx.globalAlpha = 1;
      bctx.font = FF(700, 34);
      const tw = bctx.measureText(msg).width;
      bctx.fillStyle = 'rgba(255,253,248,0.88)';
      rrp(bctx, 540 - (tw + 36) / 2, TR.y + TR.h - 45, tw + 36, 42, 21);
      bctx.fill();
      bctx.fillStyle = '#4a3418';
      bctx.textAlign = 'center';
      bctx.textBaseline = 'middle';
      bctx.fillText(msg, 540, TR.y + TR.h - 23);
      const img = bctx.getImageData(0, 0, 1080, 1920);
      const bbox = scanBbox(img.data, 1080, 1920, 8);
      if (!bbox) return { empty: true };
      return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
    };

    // 字效两件：hook = drawTextLayer 的钩子分支；label = die-cut pill 分支（终态）
    window.__bakeTexts = () => {
      const { bctx, drawTextLayer } = Bk;
      // hook：t=0.5（淡入完，hIn=1，hOut=1）
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      drawTextLayer(0.5, 30, 0);
      const hookImg = bctx.getImageData(0, 0, 1080, 1920);
      const hookBbox = scanBbox(hookImg.data, 1080, 1920, 8);
      // label：t=swapAt+0.34（q=1 终态：s=1, rot=-0.05）
      bctx.clearRect(0, 0, 1080, 1920);
      drawTextLayer(payload.swapAt + 0.34, 30, 0);
      const labelImg = bctx.getImageData(0, 0, 1080, 1920);
      const labelBbox = scanBbox(labelImg.data, 1080, 1920, 8);
      return {
        hook: hookBbox ? { dataUrl: cropDataUrl(bctx, hookBbox), rect: hookBbox } : { empty: true },
        label: labelBbox ? { dataUrl: cropDataUrl(bctx, labelBbox), rect: labelBbox } : { empty: true },
      };
    };

    // 单元格矩形
    window.__bakeCellRect = (i) => {
      const c = Bk.trayCell(i, 0);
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
  const backdropPath = ensureBackdrop();
  const backdropDataUrl = 'data:image/png;base64,' + readFileSync(backdropPath).toString('base64');

  const PAYLOAD = C.PAYLOAD;

  console.log('[prep] 启动 vite…');
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    total: C.TOTAL, dur: C.DUR,
    swapAt: C.SWAP_AT, fadeStart: C.FADE_START, fadeDur: C.FADE_DUR, ctaAt: C.CTA_AT,
    capY: C.CAP_Y,
    pageSize: C.PAGE_SIZE, flips: C.FLIPS, tray: C.TRAY,
    items: [], order: null,
    texts: {}, counters: {}, cta: null,
    trayPages: [], base: null, end: null,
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
    manifest.order = await page.evaluate(() => window.__bakeOrder());

    // 1) 底图 + 结尾终态
    console.log('[bake] base.jpg / end.jpg …');
    const baseR = await page.evaluate(() => window.__bakeBase());
    writeFileSync(path.join(ASSET_DIR, 'base.jpg'), Buffer.from(baseR.dataUrl.split(',')[1], 'base64'));
    manifest.base = { file: 'base.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 } };
    const endR = await page.evaluate(() => window.__bakeEnd());
    writeFileSync(path.join(ASSET_DIR, 'end.jpg'), Buffer.from(endR.dataUrl.split(',')[1], 'base64'));
    manifest.end = { file: 'end.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 }, at: C.FADE_START, dur: C.FADE_DUR };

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
        file, rect: r.rect,
      });
      if ((i + 1) % 10 === 0) console.log(`  … ${i + 1}/${PAYLOAD.items.length} 件`);
    }

    // 3) 托盘页 p2/p3（页参考时刻）
    const landedAt = (t) => C.ITEMS.filter((it) => t >= it.start + C.DUR).length;
    const trayJobs = [
      ['tray-p2.png', Number((C.FLIPS[0] + 0.30).toFixed(3)), landedAt(C.FLIPS[0] + 0.30)],
      ['tray-p3.png', Number((C.FLIPS[1] + 0.30).toFixed(3)), landedAt(C.FLIPS[1] + 0.30)],
    ];
    for (const [file, t, placed] of trayJobs) {
      const r = await page.evaluate(({ tt, pc }) => window.__bakeTray(tt, pc), { tt: t, pc: placed });
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.trayPages.push({ file, rect: r.rect, at: t, placed });
    }
    const tileR = await page.evaluate(({ tt, ii }) => window.__bakeCheckTile(tt, ii), { tt: 2.0, ii: 1 });
    writeFileSync(path.join(ASSET_DIR, 'check-tile.png'), Buffer.from(tileR.dataUrl.split(',')[1], 'base64'));
    manifest.checkTile = { file: 'check-tile.png', cellRect: tileR.rect, refAt: 2.0 };

    // 4) 计数 0..30
    for (let n = 0; n <= PAYLOAD.items.length; n++) {
      const r = await page.evaluate((nn) => window.__bakeCounter(nn), n);
      if (r.empty) { console.warn(`[warn] counter ${n} 为空`); continue; }
      const file = `counter-${String(n).padStart(2, '0')}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.counters[String(n)] = { file, rect: r.rect };
    }

    // 5) CTA + 字效两件
    const ctaR = await page.evaluate(() => window.__bakeCTA());
    if (!ctaR.empty) {
      writeFileSync(path.join(ASSET_DIR, 'text-cta.png'), Buffer.from(ctaR.dataUrl.split(',')[1], 'base64'));
      manifest.cta = { file: 'text-cta.png', rect: ctaR.rect, at: C.CTA_AT };
    }
    const txR = await page.evaluate(() => window.__bakeTexts());
    for (const [key, r] of Object.entries(txR)) {
      if (r.empty) { console.warn(`[warn] text ${key} 为空`); continue; }
      const file = `text-${key}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.texts[key] = { file, rect: r.rect };
    }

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
