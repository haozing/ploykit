#!/usr/bin/env node
/**
 * export-disaster-assets.mjs —— 把 video-disaster-v4.mjs「砸场+救回 He Ruined 3 Hours」
 * 的视觉资产烘焙成 ploykit Video Studio 素材包（结构照抄 export-studio-assets.mjs）。
 *
 * 产物（.runtime/videos/disaster-pilot/assets/）：
 *   base.jpg            t=0 整帧（米色底+白卡满屋）
 *   placed-NN.png ×30   每件原位姿（全量 − 去件 差分提取；i21 额外烘 wrong 位姿）
 *   wrong-29.png        i21 错位（180° 贴天花板）位姿
 *   text-cap1.png       钩子「3 HOURS. ONE SNEEZE.」
 *   badge-cap2.png      「CEILING ONE.」盖章（金底）
 *   keys.png            Ctrl+Z 键帽 UI 带
 *   endframe.jpg        结尾定格帧（11.95s 爆散飞行中）
 *   manifest.json       IR 生成器所需全部时间轴常量 + 矩形
 *
 * 烘焙前必须已把 web/public/templates/room_shell_A/{shell.webp,shell-1448.webp}
 * 换成 0f3ef48~1 素墙壳。
 *
 * 用法：node web/scripts/export-disaster-assets.mjs（vite 端口 5221）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'disaster-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5221;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 从 video-disaster-v4.mjs 提取常量段 ==================== */
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-disaster-v4.mjs'), 'utf8');
const sliceStart = SRC.indexOf('/* ==================== 时间轴与装配表');
const sliceEnd = SRC.indexOf('/* ==================== 程序化音效');
if (sliceStart < 0 || sliceEnd < 0 || sliceEnd <= sliceStart) throw new Error('常量段提取失败');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'disaster');
const FRAME_DIR = path.join(OUT_DIR, 'frames-v4');
const VITE_PORT = 5215;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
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
  FPS, BOOM_T, GASP_T, BOOM_DUR, BOOM_SPREAD, RECOVERY_T, RET_STAG, RET_DUR, RET_END,
  ZOOM_IN_T, ZOOM_HOLD_T, ZOOM_OUT_T, CAP2_T, CAP2_OUT, REBOOM_T, END_FADE_T, END_FADE_DUR, TOTAL,
  ITEMS_FULL, PAYLOAD, WRONG_ID,
};`);
const C = loadConstants();
console.log(`[const] 片长 ${C.TOTAL.toFixed(2)}s | boom ${C.BOOM_T}s | recovery ${C.RECOVERY_T}s | retEnd ${C.RET_END.toFixed(2)}s | reboom ${C.REBOOM_T}s`);

/* ==================== 提取 vsPageInit 并注入 __bake 导出口 ==================== */
const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 进程基建');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 提取失败');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点标记未找到');
vsSrc = vsSrc.replace(INJECT_BEFORE, `window.__bake = {
  loadScene, runPipeline, R, scene0, faces, W, H,
  A, actx, bctx, B, payload, aspects,
  itemState, drawComposite, camera,
};
window.__vsReady = true;`);

/* ==================== 进程基建 ==================== */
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

/* ==================== 页面侧烘焙函数 ==================== */
async function bakePageFns(page) {
  return page.evaluate(() => {
    const Bk = window.__bake;
    const { loadScene, runPipeline, R, scene0, faces, actx, W, H, payload, aspects, bctx, B } = Bk;
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };

    function cropDataUrl(canvas, bbox) {
      const src = canvas.canvas || canvas;
      const c = document.createElement('canvas');
      c.width = bbox.w; c.height = bbox.h;
      c.getContext('2d').drawImage(src, bbox.x, bbox.y, bbox.w, bbox.h, 0, 0, bbox.w, bbox.h);
      return c.toDataURL('image/png');
    }

    // t 时刻全量状态渲进 A（含爆散/救回中间态）
    function renderStates(items) {
      const sc = loadScene({ schemaVersion: 4, scene: { ...scene0, items } });
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
    }
    // t 时刻 items（除 skip 外），t<boomStart 的件按原位姿
    function statesAt(t, skipIdx) {
      return payload.items
        .filter((_, i) => i !== skipIdx)
        .map((it) => Bk.itemState(it, t));
    }

    // 逐件原位姿提取：t=0 全量 − 去件
    window.__bakeItem = (i) => {
      const full = (renderStates(statesAt(0, -1)), actx.getImageData(0, 0, W, H));
      const rest = (renderStates(statesAt(0, i)), actx.getImageData(0, 0, W, H));
      const N_PX = W * H;
      const out = document.createElement('canvas'); out.width = W; out.height = H;
      const octx = out.getContext('2d');
      const O = octx.createImageData(W, H);
      let minX = W, minY = H, maxX = -1, maxY = -1;
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        let d = 0;
        for (let c = 0; c < 3; c++) { const dd = Math.abs(full.data[q + c] - rest.data[q + c]); if (dd > d) d = dd; }
        if (d < 6) continue;
        for (let c = 0; c < 3; c++) O.data[q + c] = full.data[q + c];
        O.data[q + 3] = Math.round(Math.min(1, d / 40) * 255);
        const x = p % W, y = (p / W) | 0;
        if (x < minX) minX = x; if (x > maxX) maxX = x;
        if (y < minY) minY = y; if (y > maxY) maxY = y;
      }
      if (maxX < 0) return { empty: true, idx: i };
      octx.putImageData(O, 0, 0);
      return finishCrop(octx, { minX, minY, maxX, maxY });
    };

    // i21 错位（180° 天花板）提取：reboom 后全量(t=12.3) − 无 i21(t=12.3)
    window.__bakeWrong = (i) => {
      const t = payload.reboomT + 0.55;
      const full = (renderStates(statesAt(t, -1)), actx.getImageData(0, 0, W, H));
      const rest = (renderStates(statesAt(t, i)), actx.getImageData(0, 0, W, H));
      const N_PX = W * H;
      const out = document.createElement('canvas'); out.width = W; out.height = H;
      const octx = out.getContext('2d');
      const O = octx.createImageData(W, H);
      let minX = W, minY = H, maxX = -1, maxY = -1;
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        let d = 0;
        for (let c = 0; c < 3; c++) { const dd = Math.abs(full.data[q + c] - rest.data[q + c]); if (dd > d) d = dd; }
        if (d < 6) continue;
        for (let c = 0; c < 3; c++) O.data[q + c] = full.data[q + c];
        O.data[q + 3] = Math.round(Math.min(1, d / 40) * 255);
        const x = p % W, y = (p / W) | 0;
        if (x < minX) minX = x; if (x > maxX) maxX = x;
        if (y < minY) minY = y; if (y > maxY) maxY = y;
      }
      if (maxX < 0) return { empty: true, idx: i };
      octx.putImageData(O, 0, 0);
      return finishCrop(octx, { minX, minY, maxX, maxY });
    };

    // 画布 bbox → composite 空间（z=1、focus=卡中心：爆散期 t<zoom 的 rest 相机）
    function finishCrop(octx, bb) {
      let { minX, minY, maxX, maxY } = bb;
      const pad = 4;
      minX = Math.max(0, minX - pad); minY = Math.max(0, minY - pad);
      maxX = Math.min(W - 1, maxX + pad); maxY = Math.min(H - 1, maxY + pad);
      const bbox = { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
      const CARD_W = payload.card.w;
      const CARD_H = (859 / 960) * CARD_W;
      const CARD_X = payload.card.x, CARD_Y = payload.card.y;
      const k = CARD_W / W; // design→composite（drawImage(A, dx,dy,dw,dh) 等比）
      const kh = CARD_H / 859;
      return {
        dataUrl: cropDataUrl(octx, bbox),
        rect: { x: CARD_X + bbox.x * k, y: CARD_Y + bbox.y * kh, w: bbox.w * k, h: bbox.h * kh },
      };
    }

    // 整帧：t 时刻渲 A + drawComposite
    window.__bakeFrame = (t, bbox, format) => {
      renderStates(statesAt(t, -1));
      Bk.drawComposite(t);
      if (bbox) return { dataUrl: cropDataUrl(B, bbox) };
      return { dataUrl: B.toDataURL(format === 'jpeg' ? 'image/jpeg' : 'image/png', 0.92) };
    };

    // t 时刻件 i 的 composite 中心（爆散轨迹采样）
    window.__flightAt = (i, t) => {
      const st = Bk.itemState(payload.items[i], t);
      const CARD_W = payload.card.w, CARD_H = (859 / 960) * CARD_W;
      const k = CARD_W / W, kh = CARD_H / 859;
      if (st.renderMode === 'billboard') {
        const aspect = st.aspectPx > 0 ? st.aspectPx : 1;
        const h = st.wPx / aspect;
        return { cx: payload.card.x + st.x * k, cy: payload.card.y + st.y * kh - (h * kh) / 2, w: st.wPx * k, h: h * kh, rot: st.rotationDeg, sizeK: st.wPx / payload.items[i].wPx };
      }
      const f = faces[st.faceId];
      const map = (u, v) => {
        const w0 = f.h[6] * u + f.h[7] * v + f.h[8];
        return { x: (f.h[0] * u + f.h[1] * v + f.h[2]) / w0, y: (f.h[3] * u + f.h[4] * v + f.h[5]) / w0 };
      };
      const corners = [[st.u, st.v], [st.u + st.w, st.v], [st.u + st.w, st.v + st.h], [st.u, st.v + st.h]].map(([u, v]) => map(u, v));
      const cx = (corners[0].x + corners[1].x + corners[2].x + corners[3].x) / 4;
      const cy = (corners[0].y + corners[1].y + corners[2].y + corners[3].y) / 4;
      return { cx: payload.card.x + cx * k, cy: payload.card.y + cy * kh, w: Math.hypot(corners[1].x - corners[0].x, corners[1].y - corners[0].y) * k, rot: 0, sizeK: st.w / payload.items[i].w };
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
  const WRONG_IDX = C.ITEMS_FULL.findIndex((it) => it.wrong);
  console.log(`[plan] wrong idx=${WRONG_IDX} (i21)`);
  console.log('[prep] 启动 vite…');
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    total: C.TOTAL, boomT: C.BOOM_T, boomDur: C.BOOM_DUR, boomSpread: C.BOOM_SPREAD,
    recoveryT: C.RECOVERY_T, retStag: C.RET_STAG, retDur: C.RET_DUR, retEnd: C.RET_END,
    zoomInT: C.ZOOM_IN_T, zoomHoldT: C.ZOOM_HOLD_T, zoomOutT: C.ZOOM_OUT_T,
    cap2T: C.CAP2_T, cap2Out: C.CAP2_OUT, reboomT: C.REBOOM_T, endFadeT: C.END_FADE_T, endFadeDur: C.END_FADE_DUR,
    gaspT: C.GASP_T,
    wrongIdx: WRONG_IDX,
    items: [], texts: {}, base: null, flightSample: {},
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
    const init = await page.evaluate(initFn, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件`);

    console.log('[bake] 注入烘焙函数…');
    await bakePageFns(page);

    // 0) 爆散轨迹采样（供 IR 三段 move 端点）
    for (const [name, i] of Object.entries({ first: 0, wrong: WRONG_IDX, mid: 15 })) {
      const it = PAYLOAD.items[i];
      const ts = [0, C.BOOM_T + (it.boomDelay ?? 0) + C.BOOM_DUR, (C.RECOVERY_T + C.RET_STAG * i).toFixed(3) * 1 - 0.01, C.RET_END + 0.2].map(Number);
      const pts = [];
      for (const tt of ts) pts.push(await page.evaluate(({ ii, tt }) => window.__flightAt(ii, tt), { ii: i, tt }));
      manifest.flightSample[name] = { idx: i, times: ts, pts };
    }

    // 1) 底图 t=0（满屋）
    console.log('[bake] base.jpg…');
    const baseR = await page.evaluate(() => window.__bakeFrame(0, null, 'jpeg'));
    writeFileSync(path.join(ASSET_DIR, 'base.jpg'), Buffer.from(baseR.dataUrl.split(',')[1], 'base64'));
    manifest.base = { file: 'base.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 } };

    // 2) 逐件原位姿 + i21 错位
    for (let i = 0; i < PAYLOAD.items.length; i++) {
      const r = await page.evaluate((idx) => window.__bakeItem(idx), i);
      if (r.empty) { console.warn(`[warn] item ${i} 空`); continue; }
      const file = `placed-${String(i).padStart(2, '0')}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      const it = PAYLOAD.items[i];
      manifest.items.push({
        idx: i, id: it.id, assetId: it.assetId,
        mode: it.renderMode === 'billboard' ? 'bb' : 'decal',
        wrong: !!it.wrong,
        scatterX: Math.round(it.scatterX), scatterY: Math.round(it.scatterY), spin: Math.round(it.spin),
        boomDelay: Number((it.boomDelay ?? 0).toFixed(3)),
        retStart: Number(it.retStart.toFixed(3)),
        file, rect: r.rect,
      });
      if ((i + 1) % 10 === 0) console.log(`  … ${i + 1}/${PAYLOAD.items.length} 件`);
    }
    {
      const r = await page.evaluate((idx) => window.__bakeWrong(idx), WRONG_IDX);
      if (!r.empty) {
        writeFileSync(path.join(ASSET_DIR, 'wrong-29.png'), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
        manifest.wrongPose = { idx: WRONG_IDX, file: 'wrong-29.png', rect: r.rect };
      }
    }

    // 3) 字效/键帽/结尾帧
    const textJobs = [
      ['cap1', 0.9, { x: 90, y: 890, w: 900, h: 130 }],          // 钩子稳定态
      ['cap2', 9.2, { x: 380, y: 930, w: 560, h: 130 }],         // badge 定格期（y990 附近）
      ['keys', 3.6, { x: 360, y: 1120, w: 360, h: 110 }],        // Ctrl+Z 键帽带
    ];
    for (const [name, t, bbox] of textJobs) {
      const r = await page.evaluate(({ tt, bb }) => window.__bakeFrame(tt, bb), { tt: t, bb: bbox });
      const file = `text-${name}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.texts[name] = { file, rect: bbox, refAt: t };
    }
    manifest.texts.cap1.inAt = 0.15; manifest.texts.cap1.outAt = C.CAP1_OUT ?? 1.35 + 0.25;
    manifest.texts.cap2.inAt = C.CAP2_T; manifest.texts.cap2.outAt = C.CAP2_OUT + 0.55;
    manifest.texts.keys.inAt = C.BOOM_T + C.BOOM_DUR + C.BOOM_SPREAD; manifest.texts.keys.outAt = C.RET_END + 0.5;

    // 4) 结尾定格帧（reboom 爆散飞行中 + 米色淡出前）
    {
      const t = Number((C.END_FADE_T - 0.1).toFixed(2)); // 12.45
      const r = await page.evaluate((tt) => window.__bakeFrame(tt, null, 'jpeg'), t);
      writeFileSync(path.join(ASSET_DIR, 'endframe.jpg'), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.endFrame = { file: 'endframe.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 }, at: t };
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
