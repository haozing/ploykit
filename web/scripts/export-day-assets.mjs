#!/usr/bin/env node
/**
 * export-day-assets.mjs —— 「同一房间的一天 One Room, One Day」(video-day-v4) 整卡状态烘焙。
 *
 * 架构（整卡状态机，对照 turn 试点）：day 的连续维度是色温时间流逝（multiply 调色 +
 * veil 色罩 + 窗光斑 + 星光 + 薄雾 + 黄昏软投影），IR 无 blend mode——离散化为
 * 5 个时段卡：每个 KEYS[i] 烘一张「卡框+mat+房间（30 件完成态位姿+该时段完整 grade）」，
 * 色温/光斑/影子全烘进像素。原片的逐件落件动画与连续渐变丢失（可接受近似，见报告）：
 *   - 建造段（0-3.5s）用首卡淡入近似（原片逐件 easeOutBack 落位 + 托盘勾亮起）
 *   - 时段间用窗口交叉 fade（原片连续 lerp 渐变）
 *   - 星光闪烁（正弦相位）烘成静态帧（取 t=13.8 相位）
 *   - 薄雾渐变烘进首卡/尾卡
 *   - 托盘：建造期勾亮起→时序近似为「三页托盘静态图」+ 窗口切换（p0 无勾 / p2 全勾），
 *     清场复位用末窗口切回 p0 近似
 *   - 时间戳字幕：烘 5+1 张小 PNG，窗口切换（原片即时替换语义一致）
 *
 * 产物（.runtime/videos/day-pilot/assets/）：
 *   card-k0..k4.png   5 时段整卡（grade 全烘入）—— v1 方案（5 态卡）
 *   card-base.png     素色基准卡（30 件完成态，**无任何 grade**）—— v2 blend 方案
 *                     （ploykit v0.33.1 mixBlendMode）：色温改为 IR 内 5 个 multiply
 *                     色罩 shape 元素实时叠加，卡只烘一张。--base-only 模式产出。
 *   tray-p0/p2.png    托盘首页（无勾）/ 末页（全勾）
 *   stamp-0..4.png + stamp-loop.png  时间戳（自适应深浅色烘入）
 *   cap.png           开场钩子「one room. one day.」
 *   manifest.json     时间轴常量 + 矩形（v2 追加 gradeKeys / roomRect / cardBase）
 *
 * 用法：
 *   node export-day-assets.mjs              全量重烘（rm assets/ 后重建，需钉旧壳）
 *   node export-day-assets.mjs --base-only  只烘 card-base（保留现有资产，manifest 原位合并；
 *                                            仍需钉旧壳——壳变了卡内容就变）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'day-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5222;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-day-v4.mjs'), 'utf8');

/* ==================== 提取常量段（时间轴到 PAYLOAD，同族模式） ==================== */
const csStart = SRC.indexOf('/* ==================== 时间轴（与 v2 完全一致）');
const csEnd = SRC.indexOf('/* ==================== 页面内逐帧渲染器');
if (csStart < 0 || csEnd < 0) throw new Error('常量段边界未找到');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'day');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5214;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_PATH = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
${SRC.slice(csStart, csEnd)}
return { FPS, TOTAL, KEYS, LOOP_FADE, LOOP_HOLD, LF, STAMP_WINDOWS, LOOP_STAMP,
         OUT0, CARD, TRAY, PAYLOAD, FLIPS, UNFLIPS, ITEMS };`;
globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;
const C = JSON.parse(JSON.stringify((() => {
  // JSON 洗一遍去掉函数/undefined（PAYLOAD 全是数据）
  const fn = new Function(sliceSrc)();
  return { FPS: fn.FPS, TOTAL: fn.TOTAL, KEYS: fn.KEYS, LOOP_FADE: fn.LOOP_FADE, LOOP_HOLD: fn.LOOP_HOLD,
           LF: fn.LF, STAMP_WINDOWS: fn.STAMP_WINDOWS, LOOP_STAMP: fn.LOOP_STAMP, OUT0: fn.OUT0,
           CARD: fn.CARD, TRAY: fn.TRAY, FLIPS: fn.FLIPS, UNFLIPS: fn.UNFLIPS,
           PAYLOAD: fn.PAYLOAD };
})()));
console.log(`[const] 片长 ${C.TOTAL}s @${C.FPS}fps | loop 起始 ${C.LF.toFixed(2)}s | 卡 ${C.CARD.w}×${C.CARD.h} | ${C.KEYS.length} 时段`);

/* ==================== 提取 vsPageInit（dayPageInit）+ 注入 ==================== */
const vsStart = SRC.indexOf('async function dayPageInit');
const vsEnd = SRC.indexOf('/* ==================== 程序化音效');
if (vsStart < 0 || vsEnd < 0) throw new Error('dayPageInit 边界未找到');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJ = 'window.__vsReady = true;';
if (!vsSrc.includes(INJ)) throw new Error('注入点未找到');
vsSrc = vsSrc.replace(INJ, `window.__bake = {
  payload, A, actx, W, H, bctx, B, aspects, scene0, faces, loadScene, runPipeline, R,
  itemState, gradeAt, applyGrade, roundRectPath, drawTray, drawComposite, clamp01,
  card: payload.card, tray: payload.tray, applyGradeSrc: applyGrade.toString(),
};
window.__vsReady = true;`);

/* ==================== 进程基建（同 turn） ==================== */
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
          itemState, gradeAt, applyGrade, roundRectPath, drawTray } = Bk;
  const C_ = Bk.card;

  function renderRoomAllItems() {
    // 30 件完成态：t 取远大于全部 start+dur（start 最大 = 0.5+2.9=3.4，dur 0.14 → 4.0 即全落）
    const t = 4.0;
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
    c.width = Math.round(bbox.w); c.height = Math.round(bbox.h);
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

  // 时段整卡：30 件完成态 + 该时刻 grade（mul/veil/glow/star/shadow/mist 全烘进像素）。
  // 卡结构照原片 drawComposite：底影→白卡→clip→房间图→黄昏软投影→mat 压边。
  // day 无运镜（v4.1 无 zoom），无 punch——窗口切换即可，无需 IR 元素动画。
  window.__bakeCardK = (t) => {
    renderRoomAllItems();
    applyGrade(actx, t); // grade 画在房间画布 A 上
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    const C = payload.card;
    const gr = gradeAt(t);
    bctx.save();
    bctx.shadowColor = 'rgba(93,74,48,0.20)';
    bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
    roundRectPath(bctx, C.x, C.y, C.w, C.h, 30);
    bctx.fillStyle = '#fffdf8'; bctx.fill();
    bctx.shadowColor = 'transparent';
    bctx.restore();
    bctx.save();
    roundRectPath(bctx, C.x, C.y, C.w, C.h, 30); bctx.clip();
    bctx.imageSmoothingQuality = 'high';
    const iw = C.w - 24, ih = iw * (H / W);
    bctx.drawImage(A, C.x + 12, C.y + 12, iw, ih);
    if (gr.shadow > 0.02) {
      // v4.1 黄昏软投影（贴合卡底边宽椭圆）
      const ecx = C.x + C.w / 2, ecy = C.y + C.h - 40;
      const rx = C.w * 0.5, ry = 55;
      bctx.save();
      bctx.filter = 'blur(8px)';
      bctx.translate(ecx, ecy); bctx.scale(1, ry / rx); bctx.translate(-ecx, -ecy);
      const rg = bctx.createRadialGradient(ecx, ecy, 0, ecx, ecy, rx);
      const a0 = 0.45 * gr.shadow;
      rg.addColorStop(0, 'rgba(96,52,28,' + a0.toFixed(3) + ')');
      rg.addColorStop(0.55, 'rgba(96,52,28,' + (a0 * 0.6).toFixed(3) + ')');
      rg.addColorStop(1, 'rgba(96,52,28,0)');
      bctx.fillStyle = rg;
      bctx.beginPath(); bctx.arc(ecx, ecy, rx, 0, Math.PI * 2); bctx.fill();
      bctx.restore();
    }
    bctx.fillStyle = '#fffdf8';
    bctx.fillRect(C.x, C.y, C.w, 12);
    bctx.fillRect(C.x, C.y + C.h - 12, C.w, 12);
    bctx.fillRect(C.x, C.y + 12, 12, C.h - 24);
    bctx.fillRect(C.x + C.w - 12, C.y + 12, 12, C.h - 24);
    bctx.restore();
    const pad = 40;
    const bbox = { x: Math.round(C.x - pad), y: Math.round(C.y - pad),
      w: Math.round(C.w + pad * 2), h: Math.round(C.h + pad * 2) };
    return { dataUrl: cropDataUrl(bbox), rect: bbox };
  };

  // 素色基准卡（v2 blend 方案）：30 件完成态、**零 grade**——不带 mul/veil/光斑/
  // 星光/薄雾/软投影，只画「底影→白卡→clip→房间图→mat 压边」。色温全部由 IR 的
  // multiply/soft-light 色罩 shape 元素在渲染时叠加（ploykit v0.33.1 mixBlendMode）。
  // 附带读回卡内房间绘制区（12px mat 内缩），供 IR 色罩精确对位（罩卡区≠罩全屏：
  // v1 色温烘在房间图上，卡外底纹无色温）。
  window.__bakeCardBase = () => {
    renderRoomAllItems();
    // 不调 applyGrade —— 素色
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    const C = payload.card;
    bctx.save();
    bctx.shadowColor = 'rgba(93,74,48,0.20)';
    bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
    roundRectPath(bctx, C.x, C.y, C.w, C.h, 30);
    bctx.fillStyle = '#fffdf8'; bctx.fill();
    bctx.shadowColor = 'transparent';
    bctx.restore();
    bctx.save();
    roundRectPath(bctx, C.x, C.y, C.w, C.h, 30); bctx.clip();
    bctx.imageSmoothingQuality = 'high';
    const iw = C.w - 24, ih = iw * (H / W);
    bctx.drawImage(A, C.x + 12, C.y + 12, iw, ih);
    bctx.restore();
    bctx.fillStyle = '#fffdf8';
    bctx.fillRect(C.x, C.y, C.w, 12);
    bctx.fillRect(C.x, C.y + C.h - 12, C.w, 12);
    bctx.fillRect(C.x, C.y + 12, 12, C.h - 24);
    bctx.fillRect(C.x + C.w - 12, C.y + 12, 12, C.h - 24);
    const pad = 40;
    const bbox = { x: Math.round(C.x - pad), y: Math.round(C.y - pad),
      w: Math.round(C.w + pad * 2), h: Math.round(C.h + pad * 2) };
    // 房间图绘制区（含 12px mat）：IR 色罩/光斑罩的几何基准
    const roomRect = { x: C.x + 12, y: C.y + 12, w: C.w - 24, h: (C.w - 24) * (H / W) };
    return { dataUrl: cropDataUrl(bbox), rect: bbox, roomRect };
  };

  // 托盘静态页：t 参考时刻调 drawTray（p0=无勾页首 t=1.0；p2=全勾末页 t=4.5）
  window.__bakeTrayAt = (t) => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    drawTray(t, 0); // placed 计数由 header 显示（p0 传 0；全勾页单独传 30）
    const TR = Bk.tray;
    const bbox = { x: 100, y: TR.y - 14, w: 880, h: TR.h + 60 };
    return { dataUrl: cropDataUrl(bbox), rect: bbox };
  };
  window.__bakeTrayFull = (t) => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    drawTray(t, 30);
    const TR = Bk.tray;
    const bbox = { x: 100, y: TR.y - 14, w: 880, h: TR.h + 60 };
    return { dataUrl: cropDataUrl(bbox), rect: bbox };
  };

  // 时间戳（自适应深浅色）+ 开场钩子
  window.__bakeTexts = () => {
    const out = {};
    const stampDraw = (text, tt) => {
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, 1080, 1920);
      const gr = gradeAt(tt);
      const lum = (gr.mul[0] * 0.299 + gr.mul[1] * 0.587 + gr.mul[2] * 0.114) / 255;
      const dark = lum >= 0.78;
      bctx.save();
      bctx.globalAlpha = 1;
      bctx.font = '600 30px "Nunito Variable"';
      bctx.textAlign = 'left'; bctx.textBaseline = 'middle';
      if (dark) {
        bctx.shadowColor = 'rgba(255,250,238,0.85)'; bctx.shadowBlur = 7; bctx.shadowOffsetY = 1;
        bctx.fillStyle = '#3a2c18';
      } else {
        bctx.shadowColor = 'rgba(26,18,38,0.78)'; bctx.shadowBlur = 9; bctx.shadowOffsetY = 2;
        bctx.fillStyle = '#fffdf8';
      }
      bctx.fillText(text, payload.card.x + 30, payload.card.y + payload.card.h - 40);
      bctx.restore();
      return { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
    };
    // 5 时段 + loop 回 6:12am（loop 缝 t=LF 附近 grade 与首时段同）
    const times = [3.8, 6.4, 8.9, 11.4, 13.4, 14.75];
    const texts = payload.keys.map((k) => k.stamp).concat([payload.loopStamp[0]]);
    out.stamps = times.map((tt, i) => ({ i, ...stampDraw(texts[i], tt) }));
    // 开场钩子
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.save();
    bctx.font = '600 50px "Nunito Variable"';
    bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
    bctx.shadowColor = 'rgba(0,0,0,0.55)'; bctx.shadowBlur = 20; bctx.shadowOffsetY = 3;
    bctx.fillStyle = '#fffdf8';
    bctx.fillText('one room. one day.', 540, payload.capY);
    bctx.restore();
    out.cap = { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
    return out;
  };
  return { ok: true };
};

/* ==================== 主流程 ==================== */
const BASE_ONLY = process.argv.includes('--base-only');
async function main() {
  // --base-only：不动现有资产，只烘 card-base；manifest 读旧原位合并（保 v1 字段）
  let manifest;
  if (BASE_ONLY) {
    manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));
  } else {
    rmSync(ASSET_DIR, { recursive: true, force: true });
    mkdirSync(ASSET_DIR, { recursive: true });
    manifest = {
      generatedAt: new Date().toISOString(),
      fpsOriginal: C.FPS, total: C.TOTAL,
      keys: C.KEYS.map((k) => ({ t: k.t, stamp: k.stamp })),
      loopStart: C.LF, loopFade: C.LOOP_FADE, loopHold: C.LOOP_HOLD,
      stampWindows: C.STAMP_WINDOWS, loopStamp: C.LOOP_STAMP,
      out0: C.OUT0,
      card: C.CARD, tray: C.TRAY, flips: C.FLIPS, unflips: C.UNFLIPS,
      cardStates: [], trayPages: [], stamps: [], cap: null,
    };
  }
  // v2 blend 方案常量：原片色温关键帧全量（mul/veil/glow/star/shadow）——
  // IR 色罩色值由 build-day-ir.mjs 从这里推导（mul→multiply 罩，veil→soft-light 罩）
  manifest.gradeKeys = C.KEYS.map((k) => ({
    t: k.t, stamp: k.stamp, mul: k.mul, veil: k.veil,
    glow: k.glow, glowRGB: k.glowRGB, star: k.star, shadow: k.shadow,
  }));
  manifest.mist = { max: 0.22, start: 3.9, end: 7.2 };
  manifest.glowSpots = [{ x: 745, y: 285, r: 175 }, { x: 230, y: 310, r: 160 }];
  const t0 = Date.now();
  const initFn = new Function('payload', `return (${vsSrc})(payload);`);
  const vite = await startVite();
  let browser;
  // 时段参考时刻：取 KEYS[i].t 稍后（该时段 grade 全值；star 用夜相 13.8）
  const KT = C.KEYS.map((k) => k.t);
  const STATE_T = [4.4, 6.9, 9.4, 11.9, 13.8];
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(e.message));
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    const init = await page.evaluate(initFn, C.PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok 画布 ${init.canvas.w}×${init.canvas.h}`);
    await page.evaluate(BAKE_FNS);

    // 0) 素色基准卡（v2 blend 方案；全量模式也一并产出）
    {
      const rb = await page.evaluate(() => window.__bakeCardBase());
      writeFileSync(path.join(ASSET_DIR, 'card-base.png'), Buffer.from(rb.dataUrl.split(',')[1], 'base64'));
      manifest.cardBase = { file: 'card-base.png', rect: rb.rect, roomRect: rb.roomRect };
      console.log(`[base] card-base（素色，roomRect ${rb.roomRect.w.toFixed(0)}×${rb.roomRect.h.toFixed(0)}）`);
    }

    if (BASE_ONLY) {
      if (jsErrors.length > 0) console.warn(`[warn] console ×${jsErrors.length}: ${jsErrors[0]}`);
      writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
      console.log(`[done] base-only → ${ASSET_DIR}/card-base.png（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
      return;
    }

    // 1) 5 时段整卡
    for (let k = 0; k < 5; k++) {
      const r = await page.evaluate((tt) => window.__bakeCardK(tt), STATE_T[k]);
      const file = `card-k${k}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.cardStates.push({ file, rect: r.rect, at: KT[k], stamp: C.KEYS[k].stamp });
      console.log(`[card] k${k} @t=${STATE_T[k]}（${C.KEYS[k].stamp}）`);
    }

    // 2) 托盘两态（p0 无勾 / 末页全勾）——页索引由 drawTray 内 pageOf(t) 决定：
    //    t=1.0 → page0 无勾；t=4.5 → page2 全勾（30 件全部落位）
    {
      const r0 = await page.evaluate(() => window.__bakeTrayAt(1.0));
      writeFileSync(path.join(ASSET_DIR, 'tray-p0.png'), Buffer.from(r0.dataUrl.split(',')[1], 'base64'));
      manifest.trayPages.push({ page: 0, file: 'tray-p0.png', rect: r0.rect });
      const r2 = await page.evaluate(() => window.__bakeTrayFull(4.5));
      writeFileSync(path.join(ASSET_DIR, 'tray-p2.png'), Buffer.from(r2.dataUrl.split(',')[1], 'base64'));
      manifest.trayPages.push({ page: 2, file: 'tray-p2.png', rect: r2.rect });
      console.log('[tray] p0(无勾) / p2(全勾)');
    }

    // 3) 时间戳 + 开场钩子
    const texts = await page.evaluate(() => window.__bakeTexts());
    for (const s of texts.stamps) {
      const file = `stamp-${s.i}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(s.dataUrl.split(',')[1], 'base64'));
      manifest.stamps.push({ i: s.i, file, rect: s.rect });
    }
    writeFileSync(path.join(ASSET_DIR, 'cap.png'), Buffer.from(texts.cap.dataUrl.split(',')[1], 'base64'));
    manifest.cap = { file: 'cap.png', rect: texts.cap.rect };
    console.log(`[text] ${texts.stamps.length} 时间戳 + cap`);

    if (jsErrors.length > 0) console.warn(`[warn] console ×${jsErrors.length}: ${jsErrors[0]}`);
    writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
    console.log(`[done] 资产包 → ${ASSET_DIR}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
  } finally {
    await browser?.close();
    stopVite(vite);
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
