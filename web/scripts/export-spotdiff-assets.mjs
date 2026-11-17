#!/usr/bin/env node
/**
 * export-spotdiff-assets.mjs —— 「找茬 I Hid 5 Things」(video-spotdiff-v4) 资产烘焙 v2。
 *
 * v2 架构（clip 固定相机窗，ploykit v0.33）：v1 把 hunt drift 离散成整卡 + 每处
 * punch 烘独立整卡（8 张大卡）；v2 退役 punch 卡与挖孔框，改为
 * 「1 张房间图层 + clip 卡窗 + IR 缩放链」：
 *   hunt-room.png   房间图 @drift(0) 相机（60px 透明余边，v1 原样复用）——IR 侧
 *                   clip:{卡窗} + transformOrigin:"top left" + scaleIn/move 链
 *                   连续表达 hunt drift 与 5 处 punch 推拉（相机逐帧算式见
 *                   build-spotdiff-ir.mjs）
 *   card-base.png   白卡底（投影+白底，无洞）——房间缩放时垫底
 *   card-rim.png    卡内描边环（透明底）——压在 clip 窗上方复刻 2.5px 内描边
 *   circle-r0..4    每处揭晓红圈，烘在房间图层坐标系（与 hunt-room 同映射，
 *                   随同一缩放链走，落点几何精确）
 * 文本层（全部烘 PNG，窗口编排由 IR 表达，v1 原样）：
 *   hormozi.png / cd-10..1.png（倒计时 10 张）/ found-1..5.png / badge-r0..4.png /
 *   endcap.png / wash-open.png（开场白场）
 * 相机关键帧（manifest.cams）：drift0/driftEnd + 每处 punch hold 相机
 * （revealCam(t_k+0.45)，含原片卡窗覆盖 clamp）——IR 侧换算 scale/move。
 *
 * 产物目录：.runtime/videos/spotdiff-pilot/assets/
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'spotdiff-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5223;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-spotdiff-v4.mjs'), 'utf8');

/* ==================== 提取常量段 ==================== */
const csStart = SRC.indexOf('/* ==================== 时间轴');
const csEnd = SRC.indexOf('/* ==================== 页面内逐帧渲染器');
if (csStart < 0 || csEnd < 0) throw new Error('常量段边界未找到');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'spotdiff');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5215;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_FILE = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
${SRC.slice(csStart, csEnd)}
return { FPS, TOTAL, HUNT_START, HUNT_LEN, HUNT_END, REVEAL_DUR, REVEALS, END_CAP_AT, CARD, PAYLOAD };`;
globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;
const C = (() => {
  const fn = new Function(sliceSrc)();
  return { FPS: fn.FPS, TOTAL: fn.TOTAL, HUNT_START: fn.HUNT_START, HUNT_END: fn.HUNT_END,
           REVEAL_DUR: fn.REVEAL_DUR, REVEALS: fn.REVEALS, END_CAP_AT: fn.END_CAP_AT,
           CARD: fn.CARD, PAYLOAD: fn.PAYLOAD };
})();
console.log(`[const] 片长 ${C.TOTAL}s @${C.FPS}fps | hunt ${C.HUNT_START}-${C.HUNT_END}s | ${C.REVEALS.length} 处揭晓 @${C.REVEAL_DUR}s | 卡 ${C.CARD.w}×${C.CARD.h}`);

/* ==================== 提取 sdPageInit + 注入 ==================== */
const vsStart = SRC.indexOf('async function sdPageInit');
const vsEnd = SRC.indexOf('/* ==================== 程序化音效');
if (vsStart < 0 || vsEnd < 0) throw new Error('sdPageInit 边界未找到');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJ = 'window.__vsReady = true;';
if (!vsSrc.includes(INJ)) throw new Error('注入点未找到');
vsSrc = vsSrc.replace(INJ, `window.__bake = {
  payload, A, actx, W, H, bctx, B, aspects, scene0, faces, EXTRAS,
  loadScene, runPipeline, R, items, marks, revealCam, mapPt, drawMarks,
  C: payload.card, RW, RH0, roundRectPath, strokeTextMain, drawWordLine,
  easeOutBack, easeInOut, clamp01,
};
window.__vsReady = true;`);

/* ==================== 进程基建（同族） ==================== */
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
  const { payload, A, actx, W, H, bctx, loadScene, runPipeline, R, scene0, faces, EXTRAS,
          items, marks, revealCam, mapPt, drawMarks, roundRectPath, strokeTextMain, drawWordLine,
          easeOutBack, easeInOut, clamp01 } = Bk;
  const C_ = Bk.C, RW = Bk.RW, RH0 = Bk.RH0;

  function renderRoom() {
    const doc = { schemaVersion: 4, scene: { ...scene0, items } };
    const sc = loadScene(doc);
    const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
    actx.setTransform(1, 0, 0, 1, 0, 0);
    actx.globalCompositeOperation = 'source-over';
    actx.globalAlpha = 1;
    actx.clearRect(0, 0, W, H);
    R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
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

  // hunt 房间图层：完整房间画布内容 @drift(0) 相机 {z=1.02, cx=540, cy=652.5}，
  // 60px 透明余边，**1x 采样**（v1 原样复用）。保真依据（v2 实测）：原片房间像素
  // = drawImage(A→894px 窗) 的 1x 采样网格；1x 烘焙逐格复刻该网格 → hunt 段 35dB。
  // 2x 直采样实验（A 以 2x 直画）反而 21dB——采样相位改变，整卡内容错位（非模糊，
  // 是网格对齐问题；2x 路线弃用，见报告）。punch hold 的窗内上采样损失是 clip 架构
  // 的固有代价（~30dB），如实记录。
  window.__bakeHuntRoomLayer = () => {
    renderRoom();
    const cam = revealCam(0);
    const dw = RW * cam.z, rh = RH0 * cam.z;
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.imageSmoothingQuality = 'high';
    bctx.drawImage(A, cam.cx - dw / 2, cam.cy - rh / 2, dw, rh);
    const rect = { x: Math.round(cam.cx - dw / 2) - 60, y: Math.round(cam.cy - rh / 2) - 60,
      w: Math.round(dw) + 120, h: Math.round(rh) + 120 };
    return { dataUrl: cropDataUrl(rect), rect, cam: { z: cam.z, cx: cam.cx, cy: cam.cy }, pxScale: 1 };
  };

  // v2 卡三件套：白卡底（含投影，无洞——房间 punch 缩放时垫底）+
  // 卡内描边环（透明底，压 clip 窗上方）+ 逐处红圈（房间图层坐标系）。
  // pad 与 v1 drawCardLayer 一致（阴影余边 40px）。
  const CARD_PAD = 40;
  window.__bakeCardBase = () => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.save();
    bctx.shadowColor = 'rgba(93,74,48,0.20)';
    bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
    roundRectPath(bctx, C_.x, C_.y, C_.w, C_.h, 30);
    bctx.fillStyle = '#fffdf8'; bctx.fill();
    bctx.restore();
    const rect = { x: Math.round(C_.x - CARD_PAD), y: Math.round(C_.y - CARD_PAD),
      w: Math.round(C_.w + CARD_PAD * 2), h: Math.round(C_.h + CARD_PAD * 2) };
    return { dataUrl: cropDataUrl(rect), rect };
  };
  window.__bakeCardRim = () => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.16)';
    roundRectPath(bctx, C_.x + 1.25, C_.y + 1.25, C_.w - 2.5, C_.h - 2.5, 29); bctx.stroke();
    const rect = { x: Math.round(C_.x - CARD_PAD), y: Math.round(C_.y - CARD_PAD),
      w: Math.round(C_.w + CARD_PAD * 2), h: Math.round(C_.h + CARD_PAD * 2) };
    return { dataUrl: cropDataUrl(rect), rect };
  };
  // 红圈 k：与原片 drawMarks 同款（白晕 11px + 红圈 6.5px、满圈终态、alpha=1），
  // 坐标 = 房间画布 mark (cx,cy) 经 hunt-room 映射（roomRect 内偏移 = 60 + 值本身）。
  // 1x 直画（与房间图层同网格；线宽细、上采样损失可忽略）。
  window.__bakeCircle = (k) => {
    const mk = marks[k];
    const rl = window.__roomRect;
    const sx = mk.cx / W, sy = mk.cy / H;
    const px = (rl.x + 60) + sx * (rl.w - 120);
    const py = (rl.y + 60) + sy * (rl.h - 120);
    const rx = mk.rx * ((rl.w - 120) / W), ry = mk.ry * ((rl.h - 120) / H);
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.lineWidth = 11; bctx.strokeStyle = 'rgba(255,255,255,0.45)';
    bctx.beginPath(); bctx.ellipse(px, py, rx, ry, 0, 0, Math.PI * 2); bctx.stroke();
    bctx.lineWidth = 6.5; bctx.strokeStyle = '#ff3b3b';
    bctx.beginPath(); bctx.ellipse(px, py, rx, ry, 0, 0, Math.PI * 2); bctx.stroke();
    const pad = 14;
    const rect = { x: Math.round(px - rx - pad), y: Math.round(py - ry - pad),
      w: Math.round(rx * 2 + pad * 2), h: Math.round(ry * 2 + pad * 2) };
    return { dataUrl: cropDataUrl(rect), rect, roomPt: { x: px, y: py }, pxScale: 1 };
  };

  // 开场 hormozi（静帧：词 pop 已收，alpha=1）
  window.__bakeHormozi = () => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    drawWordLine('I HID 5 THINGS', 540, 930, '800 58px "Baloo 2 Variable"',
      (i) => (i === 2 ? '#F7C204' : '#ffffff'), 4, 1, null, 1);
    strokeTextMain('you have 10 seconds.', 540, 1015, '600 40px "Nunito Variable"', '#3a2d1c', 4, 0.95, 'rgba(255,253,248,0.92)');
    return { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
  };

  // 倒计时数字 n（box 拉开/弹入已收：t = tn + 0.26；n≤3 红字）
  window.__bakeCountdown = (n) => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.save();
    bctx.globalAlpha = 1;
    bctx.font = '800 136px "Baloo 2 Variable"';
    const tw = bctx.measureText(String(n)).width;
    const bw = tw + 52, bh = 168, bx = 540 - bw / 2, by = 430 - bh / 2;
    bctx.shadowColor = 'rgba(0,0,0,0.28)'; bctx.shadowBlur = 0; bctx.shadowOffsetX = 5; bctx.shadowOffsetY = 6;
    roundRectPath(bctx, bx, by, bw, bh, 16); bctx.fillStyle = '#FFF3B0'; bctx.fill();
    bctx.shadowColor = 'transparent';
    bctx.lineWidth = 6; bctx.strokeStyle = '#ffffff';
    roundRectPath(bctx, bx, by, bw, bh, 16); bctx.stroke();
    bctx.fillStyle = n <= 3 ? '#c92a1e' : '#171009';
    bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
    bctx.fillText(String(n), 540, 433);
    bctx.restore();
    return { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
  };

  // found 计数 k（alpha=1；盒宽随文字）
  window.__bakeFound = (k) => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.save();
    bctx.globalAlpha = 1;
    bctx.font = '800 50px "Baloo 2 Variable"';
    const label = 'found  ' + k + ' / 5';
    const m = bctx.measureText(label);
    const w = m.width + 56, h = 88;
    const bx = 1080 - w - 36, by = 262;
    roundRectPath(bctx, bx, by, w, h, 22);
    bctx.fillStyle = 'rgba(255,253,248,0.94)'; bctx.fill();
    bctx.lineWidth = 3; bctx.strokeStyle = 'rgba(93,74,48,0.25)'; bctx.stroke();
    bctx.fillStyle = '#171009';
    bctx.textAlign = 'left'; bctx.textBaseline = 'middle';
    bctx.fillText(label, bx + 28, by + h / 2 + 1);
    for (let i = 0; i < 5; i++) {
      bctx.beginPath();
      bctx.arc(bx + 40 + i * 46, by + h + 26, 11, 0, Math.PI * 2);
      bctx.fillStyle = i < k ? '#ff3b3b' : 'rgba(74,63,47,0.22)';
      bctx.fill();
    }
    bctx.restore();
    return { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
  };

  // 徽章 k（pIn=1：s=1、rot=-0.06、alpha=1；安全区 clamp 平移烘进位置）
  window.__bakeBadge = (k) => {
    const mk = marks[k];
    const tHold = mk.t + payload.revealDur * 0.5;
    const cam = revealCam(tHold);
    let sp;
    if (mk.idx === 0) sp = { x: 700, y: 900 };
    else sp = mapPt(mk.cx, mk.cy + mk.ry + 30, { cx: cam.cx, cy: cam.cy, z: cam.z });
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    const rot = -0.06, s = 1;
    bctx.save();
    bctx.globalAlpha = 1;
    bctx.translate(sp.x, sp.y); bctx.rotate(rot); bctx.scale(s, s);
    bctx.font = '800 40px "Baloo 2 Variable"';
    const bw = bctx.measureText(mk.text).width + 52, bh = 76;
    let bcx = 0, bcy = 0;
    const halfW = bw / 2 + 6, halfH = bh / 2 + 6;
    const cxMin = 24 + halfW - sp.x, cxMax = ((sp.y > 840 ? 890 : 1080 - 24) - halfW) - sp.x;
    const cyMin = 260 + halfH - sp.y, cyMax = 1210 - halfH - sp.y;
    bcx = Math.max(cxMin, Math.min(cxMax, 0));
    bcy = Math.max(cyMin, Math.min(cyMax, 0));
    bctx.translate(bcx, bcy);
    bctx.shadowColor = 'rgba(0,0,0,0.30)'; bctx.shadowBlur = 0; bctx.shadowOffsetX = 5; bctx.shadowOffsetY = 6;
    roundRectPath(bctx, -bw / 2, -bh / 2, bw, bh, 20); bctx.fillStyle = '#FF8FA3'; bctx.fill();
    bctx.shadowColor = 'transparent';
    bctx.lineWidth = 5; bctx.strokeStyle = '#ffffff'; roundRectPath(bctx, -bw / 2, -bh / 2, bw, bh, 20); bctx.stroke();
    bctx.fillStyle = '#ffffff'; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
    bctx.fillText(mk.text, 0, 2);
    bctx.restore();
    return { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8), anchor: sp };
  };

  // 结尾问句
  window.__bakeEndcap = () => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    strokeTextMain('how many did you find?', 540, 950, '800 60px "Baloo 2 Variable"', '#fff6e6', 7, 1);
    return { dataUrl: cropDataUrl(scanBbox(8)), rect: scanBbox(8) };
  };

  // 开场白场（#f5efe2 全幅，IR fadeOut 表达 0.5s 揭开）
  window.__bakeWash = () => {
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.clearRect(0, 0, 1080, 1920);
    bctx.fillStyle = '#f5efe2';
    bctx.fillRect(0, 0, 1080, 1920);
    return { dataUrl: cropDataUrl({ x: 0, y: 0, w: 1080, h: 1920 }), rect: { x: 0, y: 0, w: 1080, h: 1920 } };
  };
  return { ok: true, marks: marks.map((mk) => ({ idx: mk.idx, t: mk.t, text: mk.text, cx: mk.cx, cy: mk.cy, rx: mk.rx, ry: mk.ry })) };
};
// 相机关键帧在 Node 侧换算（revealCam 纯函数依赖 payload/marks，页面侧直接求值）：
// drift0 {z=1.02,cx=540,cy=652.5}、driftEnd {z=1.10,cx=520,cy=662.5}、
// punch hold k = revealCam(mk.t + 0.45)（含卡窗覆盖 clamp，与原片逐帧一致）。
const CAM_JS = () => {
  const Bk = window.__bake;
  const { payload, marks, revealCam } = Bk;
  const t0 = 0, tEnd = payload.huntEnd;
  const c = (t) => { const r = revealCam(t); return { z: r.z, cx: r.cx, cy: r.cy }; };
  return {
    drift0: c(t0), driftEnd: c(tEnd),
    punch: marks.map((mk) => c(mk.t + payload.revealDur * 0.5)),
  };
};

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(ASSET_DIR, { recursive: true, force: true });
  mkdirSync(ASSET_DIR, { recursive: true });
  const t0 = Date.now();
  const initFn = new Function('payload', `return (${vsSrc})(payload);`);
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    fpsOriginal: C.FPS, total: C.TOTAL,
    huntStart: C.HUNT_START, huntEnd: C.HUNT_END, revealDur: C.REVEAL_DUR,
    reveals: C.REVEALS, endCapAt: C.END_CAP_AT,
    card: C.CARD, huntCard: null, punchCards: [], marks: [],
    countdown: [], found: [], badges: [], hormozi: null, endcap: null, wash: null,
  };  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(e.message));
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    const init = await page.evaluate(initFn, C.PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok 画布 ${init.canvas.w}×${init.canvas.h} | marks: ${init.marks.map((m) => `${m.cx.toFixed(0)},${m.cy.toFixed(0)} r${m.ry.toFixed(0)}`).join(' ')}`);
    const bakeInfo = await page.evaluate(BAKE_FNS);
    manifest.marks = bakeInfo.marks;

    // 1) 房间图层（v1 原样）+ v2 卡三件套 + 逐处红圈
    {
      const rl = await page.evaluate(() => window.__bakeHuntRoomLayer());
      writeFileSync(path.join(ASSET_DIR, 'hunt-room.png'), Buffer.from(rl.dataUrl.split(',')[1], 'base64'));
      await page.evaluate((rr) => { window.__roomRect = rr; }, rl.rect);
      const cb = await page.evaluate(() => window.__bakeCardBase());
      writeFileSync(path.join(ASSET_DIR, 'card-base.png'), Buffer.from(cb.dataUrl.split(',')[1], 'base64'));
      const cr = await page.evaluate(() => window.__bakeCardRim());
      writeFileSync(path.join(ASSET_DIR, 'card-rim.png'), Buffer.from(cr.dataUrl.split(',')[1], 'base64'));
      manifest.huntLayers = { room: { file: 'hunt-room.png', rect: rl.rect, cam: rl.cam } };
      manifest.cardBase = { file: 'card-base.png', rect: cb.rect };
      manifest.cardRim = { file: 'card-rim.png', rect: cr.rect };
      manifest.circles = [];
      for (let k = 0; k < 5; k++) {
        const c = await page.evaluate((kk) => window.__bakeCircle(kk), k);
        const file = `circle-r${k}.png`;
        writeFileSync(path.join(ASSET_DIR, file), Buffer.from(c.dataUrl.split(',')[1], 'base64'));
        manifest.circles.push({ file, rect: c.rect, at: C.REVEALS[k].t });
      }
      const cams = await page.evaluate(CAM_JS);
      manifest.cams = cams;
      console.log(`[card] hunt-room(复用) + card-base + card-rim + circle ×5 + cams（drift0 z=${cams.drift0.z.toFixed(3)} / driftEnd z=${cams.driftEnd.z.toFixed(3)} / punch z=${cams.punch.map((p) => p.z.toFixed(2)).join(',')}）`);
    }

    // 2) 文本层
    {
      const h = await page.evaluate(() => window.__bakeHormozi());
      writeFileSync(path.join(ASSET_DIR, 'hormozi.png'), Buffer.from(h.dataUrl.split(',')[1], 'base64'));
      manifest.hormozi = { file: 'hormozi.png', rect: h.rect };
      for (let n = 10; n >= 1; n--) {
        const r = await page.evaluate((nn) => window.__bakeCountdown(nn), n);
        const file = `cd-${n}.png`;
        writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
        manifest.countdown.push({ n, file, rect: r.rect, from: C.HUNT_END - n });
      }
      console.log(`[text] hormozi + countdown ×${manifest.countdown.length}`);
      for (let k = 1; k <= 5; k++) {
        const r = await page.evaluate((kk) => window.__bakeFound(kk), k);
        const file = `found-${k}.png`;
        writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
        manifest.found.push({ k, file, rect: r.rect });
      }
      for (let k = 0; k < 5; k++) {
        const r = await page.evaluate((kk) => window.__bakeBadge(kk), k);
        const file = `badge-r${k}.png`;
        writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
        manifest.badges.push({ file, rect: r.rect, at: C.REVEALS[k].t, anchor: r.anchor });
      }
      const e = await page.evaluate(() => window.__bakeEndcap());
      writeFileSync(path.join(ASSET_DIR, 'endcap.png'), Buffer.from(e.dataUrl.split(',')[1], 'base64'));
      manifest.endcap = { file: 'endcap.png', rect: e.rect };
      const w = await page.evaluate(() => window.__bakeWash());
      writeFileSync(path.join(ASSET_DIR, 'wash-open.png'), Buffer.from(w.dataUrl.split(',')[1], 'base64'));
      manifest.wash = { file: 'wash-open.png', rect: w.rect };
      console.log(`[text] found ×5 + badge ×5 + endcap + wash`);
    }

    // v1 大卡退役核对（硬规则：如实记录）
    for (const legacy of ['hunt.png', 'frame-overlay.png', 'punch-r0.png', 'punch-r1.png', 'punch-r2.png', 'punch-r3.png', 'punch-r4.png']) {
      const p = path.join(ASSET_DIR, legacy);
      if (existsSync(p)) { rmSync(p); console.log(`[retire] 删除 v1 资产 ${legacy}`); }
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
