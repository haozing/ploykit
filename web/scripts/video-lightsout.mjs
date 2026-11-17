#!/usr/bin/env node
/**
 * video-lightsout.mjs —— TikTok 概念片④「最后一张，灯灭 Last Piece, Lights Off」v2。
 *
 * v2 相对 v1 的改动（第二轮优化，夜晚段是重点）：
 * ① 夜色只落在卡片内（clip 到圆角卡），页面米色边框保持"醒着"——房卡=立体模型夜景；
 * ② 月光奖励层：两扇窗冷月光玻璃辉光 + 窗下地板光池 + 右窗斜向月光束 + 玻璃内
 *    2-3 颗星点闪烁；萤火虫 4 只暖黄光点缓慢漂浮（screen 叠加）；
 * ③ 柠檬树盆暖灯光斑保留并加 0.25Hz 呼吸（明暗律动=生命感）；
 * ④ 暗层上限 0.72（v1 0.8）+ 灯光层补对比——暗部仍可辨认房间轮廓；
 * ⑤ 字幕 14.1s 浮现、15.1s 起缓淡出（v1 是挂到结尾）；
 * ⑥ 声音：落件轻响 + 远处雨声不变，新增一次远处闷雷（低频正弦爆发+衰减，音量很低），
 *    峰值归一化 ~-4dB（本机 AAC 256k 才保真，160k 会塌 23dB——见 disaster v2 注）。
 *
 * 慢节奏：29 件按 ITEMS 序落位（间隔 0.34s），最后一件 = Lemon Tree Pot（安眠首选）
 * 落位后静置 → 13.2s 全画面 2s 渐暗入夜。
 *
 * 用法：node web/scripts/video-lightsout.mjs（串行使用 vite :5205）
 * 产物：.runtime/videos/lightsout/lightsout-v2.mp4（+ frames/、probe-*.png、audio.wav、hero 帧）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'lightsout');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5205; // 本 agent 专用端口（spawn 字符串里同值，两处一起改）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表 ==================== */
const FPS = 18;
const ITEM_START = 1.2; // 第一件落位开始（s）
const STAGGER = 0.34; // 相邻两件间隔（s）
const DUR = 0.55; // 单件落下时长（s）
const DROP = 95; // 短下落行程（设计 px）
const LAST_LAND = ITEM_START + STAGGER * 29 + DUR; // 最后一件（Lemon Tree Pot）落地 ≈11.61s
const NIGHT_T = LAST_LAND + 1.6; // 静置后入夜 ≈13.2s
const NIGHT_DUR = 2.0; // 渐暗时长
const CAP_T = NIGHT_T + 0.9; // 字幕浮现 ≈14.1s
const CAP_OUT_T = 15.1; // 字幕缓淡出开始
const TOTAL = 16.0;

const ITEMS = [
  { id: 'i25', assetId: 'piece-25', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.16, v: 0.52, w: 0.28, h: 0.24 },
  { id: 'i28', assetId: 'piece-28', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.38, v: 0.4, w: 0.3, h: 0.26 },
  { id: 'i26', assetId: 'piece-26', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.14, v: 0.7, w: 0.3, h: 0.22 },
  { id: 'i27', assetId: 'piece-27', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.42, v: 0.62, w: 0.3, h: 0.2 },
  { id: 'i30', assetId: 'piece-30', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.64, v: 0.44, w: 0.28, h: 0.18 },
  { id: 'i29', assetId: 'piece-29', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.66, v: 0.2, w: 0.24, h: 0.24 },
  { id: 'i01', assetId: 'piece-01', kind: 'bb', x: 62, y: 568, wPx: 150, yawDeg: 10 },
  { id: 'i02', assetId: 'piece-02', kind: 'bb', x: 158, y: 532, wPx: 160, yawDeg: 6 },
  { id: 'i05', assetId: 'piece-05', kind: 'bb', x: 252, y: 486, wPx: 140, yawDeg: -6 },
  { id: 'i06', assetId: 'piece-06', kind: 'bb', x: 344, y: 448, wPx: 130, yawDeg: 8 },
  { id: 'i11', assetId: 'piece-11', kind: 'bb', x: 532, y: 408, wPx: 105, yawDeg: -10 },
  { id: 'i07', assetId: 'piece-07', kind: 'bb', x: 618, y: 440, wPx: 150, yawDeg: -8 },
  { id: 'i08', assetId: 'piece-08', kind: 'bb', x: 712, y: 484, wPx: 145, yawDeg: 10 },
  { id: 'i04', assetId: 'piece-04', kind: 'bb', x: 795, y: 545, wPx: 155, yawDeg: -8, flipX: true },
  { id: 'i03', assetId: 'piece-03', kind: 'bb', x: 876, y: 585, wPx: 158, yawDeg: 12 },
  { id: 'i19', assetId: 'piece-20', kind: 'bb', x: 470, y: 492, wPx: 95, rotationDeg: 4, yawDeg: 6 },
  { id: 'i09', assetId: 'piece-09', kind: 'bb', x: 575, y: 487, wPx: 105, rotationDeg: -6, yawDeg: 12 },
  { id: 'i10', assetId: 'piece-10', kind: 'bb', x: 522, y: 646, wPx: 85, yawDeg: 5 },
  { id: 'i22', assetId: 'piece-22', kind: 'bb', x: 632, y: 668, wPx: 150, yawDeg: -5 },
  { id: 'i12', assetId: 'piece-12', kind: 'bb', x: 700, y: 728, wPx: 110, yawDeg: -6 },
  { id: 'i23', assetId: 'piece-23', kind: 'bb', x: 330, y: 706, wPx: 105, yawDeg: 8 },
  { id: 'i24', assetId: 'piece-24', kind: 'bb', x: 806, y: 692, wPx: 135, rotationDeg: -4, yawDeg: -7, flipX: true },
  { id: 'i21', assetId: 'piece-21', kind: 'bb', x: 398, y: 624, wPx: 70, rotationDeg: 6, yawDeg: 14 },
  { id: 'i20', assetId: 'piece-19', kind: 'bb', x: 245, y: 742, wPx: 110, yawDeg: -9 },
  { id: 'i15', assetId: 'piece-15', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.28, v: 0.82, w: 0.2, h: 0.16 },
  { id: 'i16', assetId: 'piece-16', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.5, v: 0.84, w: 0.14, h: 0.18 },
  { id: 'i17', assetId: 'piece-17', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.74, v: 0.38, w: 0.14, h: 0.2 },
  { id: 'i14', assetId: 'piece-14', kind: 'decal', faceId: 'B', mountType: 'wall', u: 0.16, v: 0.4, w: 0.15, h: 0.21 },
  { id: 'i13', assetId: 'piece-13', kind: 'bb', x: 900, y: 606, wPx: 82, rotationDeg: 3 },
  { id: 'i18', assetId: 'piece-18', kind: 'bb', x: 648, y: 528, wPx: 88, rotationDeg: -3 },
];

// 29 件按 ITEMS 序，最后一件单独收尾 = Lemon Tree Pot（i23，安眠首选）
const LAST_ID = 'i23';
const ordered = ITEMS.filter((it) => it.id !== LAST_ID).concat(ITEMS.find((it) => it.id === LAST_ID));
const ITEMS_FULL = ordered.map((it, i) => ({ ...it, start: ITEM_START + STAGGER * i, isLast: it.id === LAST_ID }));

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
// 夜景图层参数（canvas 坐标；窗玻璃矩形由 shell 实测：拱窗玻璃 ≈(182-276,213-357)，方窗 ≈(686-782,204-343)）
const NIGHT = {
  windows: [
    { cx: 229, cy: 285, r: 105 }, // 拱窗玻璃辉光
    { cx: 734, cy: 274, r: 100 }, // 方窗玻璃辉光
  ],
  pools: [
    { cx: 255, cy: 570, rx: 150, ry: 84 }, // 拱窗下地板光池
    { cx: 735, cy: 550, rx: 140, ry: 80 }, // 方窗下地板光池
  ],
  beam: { x1: 700, y1: 432, x2: 780, y2: 432, x3: 610, y3: 645, x4: 520, y4: 645 }, // 方窗斜向月光束
  stars: [
    { x: 205, y: 248, f: 0.42, ph: 0.7 },
    { x: 252, y: 232, f: 0.55, ph: 2.1 },
    { x: 226, y: 300, f: 0.33, ph: 4.0 },
    { x: 712, y: 240, f: 0.48, ph: 1.3 },
    { x: 756, y: 286, f: 0.37, ph: 5.2 },
  ],
  fireflies: [
    { bx: 360, by: 600, ph: 0.4, f: 0.13 },
    { bx: 505, by: 545, ph: 2.2, f: 0.1 },
    { bx: 625, by: 660, ph: 4.1, f: 0.16 },
    { bx: 438, by: 488, ph: 5.6, f: 0.08 },
  ],
  lamp: { cx: 330, cy: 655, r: 345 }, // 柠檬树盆暖灯（呼吸 0.25Hz）
  pot: { cx: 330, cy: 706 }, // pot 着地点
};
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  dur: DUR,
  drop: DROP,
  nightT: NIGHT_T,
  nightDur: NIGHT_DUR,
  capT: CAP_T,
  capOutT: CAP_OUT_T,
  cap: 'goodnight, little room.',
  cardW: 1000,
  night: NIGHT,
  items: ITEMS_FULL.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 程序化音效：轻柔落件 thump + 远处雨声 + 一次远处闷雷 ==================== */
function buildWav(landTimes) {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 555555;
  const noise = () => {
    seed = (seed * 1103515245 + 12345) & 0x7fffffff;
    return seed / 0x3fffffff - 1;
  };
  const add = (t0, dur, pan, gain, fn) => {
    const s0 = Math.max(0, Math.floor(t0 * SR));
    const n = Math.min(Math.floor(dur * SR), N - s0);
    if (n <= 0) return;
    for (let i = 0; i < n; i++) {
      const tt = i / SR;
      const [l, r] = fn(tt);
      L[s0 + i] += l * gain * Math.sqrt(1 - pan);
      Rch[s0 + i] += r * gain * Math.sqrt(1 + pan);
    }
  };
  // 1) 远处雨声：两极低通白噪声（~300Hz），0.35 摆动 + 3s 淡入 / 1.5s 淡出，音量极低
  {
    let lp1 = 0, lp2 = 0;
    add(0, TOTAL, 0, 1, (tt) => {
      const x = noise();
      lp1 += 0.04 * (x - lp1);
      lp2 += 0.06 * (lp1 - lp2);
      const fadeIn = Math.min(1, tt / 3.0);
      const fadeOut = Math.min(1, Math.max(0, (TOTAL - tt) / 1.5));
      const wash = 0.75 + 0.25 * Math.sin(2 * Math.PI * 0.33 * tt);
      const s = lp2 * 0.42 * fadeIn * fadeOut * wash;
      return [s, s * 0.96];
    });
  }
  // 2) 落件轻响：低频软 thump（无 chirp、无弹跳），音量减半；最后一件略暖（f=140）
  landTimes.forEach((t0, i) => {
    const isLast = i === landTimes.length - 1;
    const f = isLast ? 140 : 168 + ((i * 5) % 3) * 7;
    const pan = (i % 2 === 0 ? -0.2 : 0.2) * 0.6;
    let ph = 0;
    add(t0, 0.28, pan, isLast ? 0.3 : 0.22, (tt) => {
      const env = Math.exp(-tt * 20) * Math.min(1, tt / 0.006);
      ph += (2 * Math.PI * (f * (1 - 0.15 * Math.min(1, tt / 0.25)))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
    let nlp = 0;
    add(t0, 0.1, pan, isLast ? 0.1 : 0.07, (tt) => {
      const env = Math.exp(-tt * 48) * Math.min(1, tt / 0.003);
      const x = noise();
      nlp += 0.1 * (x - nlp);
      return [nlp * env, nlp * env];
    });
  });
  // 3) 远处闷雷 @13.55（入夜瞬间）：低频正弦爆发 + 低通隆隆，慢起音长衰减，音量很低（仅略高于雨床）
  {
    const T0 = 13.55;
    let ph = 0;
    add(T0, 2.2, 0, 0.42, (tt) => {
      const env = Math.min(1, tt / 0.09) * Math.exp(-tt * 1.9);
      ph += (2 * Math.PI * (44 * (1 - 0.18 * Math.min(1, tt / 1.8)))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env * 0.94];
    });
    let lp = 0;
    add(T0 + 0.05, 2.4, -0.3, 0.5, (tt) => {
      const x = noise();
      lp += 0.015 * (x - lp);
      const env = Math.min(1, tt / 0.15) * Math.exp(-tt * 1.6);
      return [lp * env * 2.4, lp * env * 2.0];
    });
  }
  // master：峰值归一化到 ~-4dB（补低电平）+ 尾部淡出
  const fade = Math.floor(1.2 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] *= g;
    Rch[i] *= g;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const norm = peak > 0 ? 0.62 / peak : 1;
  for (let i = 0; i < N; i++) {
    L[i] = Math.max(-1, Math.min(1, L[i] * norm));
    Rch[i] = Math.max(-1, Math.min(1, Rch[i] * norm));
  }
  const bytesPerSample = 2;
  const dataSize = N * 2 * bytesPerSample;
  const buf = Buffer.alloc(44 + dataSize);
  buf.write('RIFF', 0);
  buf.writeUInt32LE(36 + dataSize, 4);
  buf.write('WAVE', 8);
  buf.write('fmt ', 12);
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20);
  buf.writeUInt16LE(2, 22);
  buf.writeUInt32LE(SR, 24);
  buf.writeUInt32LE(SR * 2 * bytesPerSample, 28);
  buf.writeUInt16LE(2 * bytesPerSample, 32);
  buf.writeUInt16LE(16, 34);
  buf.write('data', 36);
  buf.writeUInt32LE(dataSize, 40);
  for (let i = 0; i < N; i++) {
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(L[i] * 32767))), 44 + i * 4);
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(Rch[i] * 32767))), 44 + i * 4 + 2);
  }
  return buf;
}

/* ==================== 页面内逐帧渲染器 ==================== */
async function vsPageInit(payload) {
  try {
    const [{ loadScene }, { deriveFaces }, { runPipeline }, T, R, P] = await Promise.all([
      import('/src/editor/constraints/serialize/scene.ts'),
      import('/src/editor/constraints/geometry/faces.ts'),
      import('/src/editor/constraints/pipeline/run.ts'),
      import('/src/editor/textures.ts'),
      import('/src/editor/renderer.ts'),
      import('/src/editor/project.ts'),
    ]);
    const raw = payload.docJson;
    const resolved = P.normalizeProject(raw);
    await T.initSprites(resolved.assets.map((a) => ({ id: a.assetId, src: a.src })));
    const usedIds = [...new Set(payload.items.map((i) => i.assetId))];
    for (const id of usedIds) T.ensureSprite(id);
    await T.awaitSprites(usedIds);
    const missing = usedIds.filter((id) => T.getTexture(id) === null);
    if (missing.length > 0) throw new Error('贴图缺失: ' + missing.join(','));
    const aspects = {};
    for (const id of usedIds) aspects[id] = T.getSpriteAspect(id) ?? 1;
    R.setRoomShell(resolved.background);
    await R.roomShellReady();
    const scene0 = loadScene(raw.scene);
    const faces = deriveFaces(scene0.geometry, scene0.projectionMode === 'isometric' ? 'isometric' : 'perspective');
    const W = resolved.canvas.x, H = resolved.canvas.y;
    const A = document.createElement('canvas'); A.width = W; A.height = H;
    const actx = A.getContext('2d');
    const B = document.createElement('canvas'); B.width = 1080; B.height = 1920;
    const bctx = B.getContext('2d');
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };
    const clamp01 = (t) => Math.max(0, Math.min(1, t));
    const easeOutCubic = (t) => 1 - Math.pow(1 - t, 3);
    const easeInOut = (t) => t * t * (3 - 2 * t);

    // 慢落位：billboard 短行程软着陆（easeOutCubic、无弹跳）；decal 原位轻柔生长。最后一件 = Lemon Tree Pot。
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      const p = clamp01((t - it.start) / payload.dur);
      if (base.renderMode === 'billboard') {
        const yFall = Math.max(0, base.y - payload.drop * (1 - easeOutCubic(p)));
        const k = 0.5 + 0.5 * easeOutCubic(p);
        const rot = (base.rotationDeg ?? 0);
        return { ...base, wPx: base.wPx * k, y: yFall, rotationDeg: rot };
      }
      const k = 0.2 + 0.8 * easeOutCubic(p);
      return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - k) / 2, v: base.v + base.h * (1 - k) / 2, rotationDeg: base.rotationDeg ?? 0 };
    }

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }

    // 夜景奖励层（全部 clip 在卡片内）：暗层 → 窗户辉光 → 地板光池 → 月光束 → 星点 → 萤火虫 → 暖灯呼吸
    function drawNight(t, dx, dy, k2, dw, dh) {
      const na = easeInOut(clamp01((t - payload.nightT) / payload.nightDur));
      if (na <= 0) return;
      const na2 = clamp01((t - payload.nightT - 0.7) / 1.3);
      bctx.save();
      roundRectPath(bctx, dx, dy, dw, dh, 30 * k2);
      bctx.clip();
      // ① 深蓝暗层（上限 0.72：暗部保留房间轮廓）
      bctx.globalAlpha = 0.72 * na;
      bctx.fillStyle = '#0e1a33';
      bctx.fillRect(dx, dy, dw, dh);
      if (na2 > 0) {
        bctx.globalCompositeOperation = 'screen';
        // ② 窗玻璃冷月光辉光
        for (const wd of payload.night.windows) {
          const gx = dx + wd.cx * k2, gy = dy + wd.cy * k2, gr = wd.r * k2;
          const grad = bctx.createRadialGradient(gx, gy, 0, gx, gy, gr);
          grad.addColorStop(0, 'rgba(172,200,255,' + 0.3 * na2 + ')');
          grad.addColorStop(0.55, 'rgba(150,185,245,' + 0.13 * na2 + ')');
          grad.addColorStop(1, 'rgba(140,180,240,0)');
          bctx.fillStyle = grad;
          bctx.fillRect(gx - gr, gy - gr, gr * 2, gr * 2);
        }
        // ③ 窗下地板光池（椭圆感：径向渐变 + 竖向压缩）
        for (const pd of payload.night.pools) {
          const gx = dx + pd.cx * k2, gy = dy + pd.cy * k2, gr = pd.rx * k2;
          bctx.save();
          bctx.translate(gx, gy);
          bctx.scale(1, pd.ry / pd.rx);
          const grad = bctx.createRadialGradient(0, 0, 0, 0, 0, gr);
          grad.addColorStop(0, 'rgba(150,185,250,' + 0.14 * na2 + ')');
          grad.addColorStop(1, 'rgba(140,180,240,0)');
          bctx.fillStyle = grad;
          bctx.fillRect(-gr, -gr, gr * 2, gr * 2);
          bctx.restore();
        }
        // ④ 方窗斜向月光束（多边形 + 线性渐变淡出）
        const b = payload.night.beam;
        const bg = bctx.createLinearGradient(0, dy + b.y1 * k2, 0, dy + b.y3 * k2);
        bg.addColorStop(0, 'rgba(158,190,252,' + 0.13 * na2 + ')');
        bg.addColorStop(1, 'rgba(150,185,248,0)');
        bctx.fillStyle = bg;
        bctx.beginPath();
        bctx.moveTo(dx + b.x1 * k2, dy + b.y1 * k2);
        bctx.lineTo(dx + b.x2 * k2, dy + b.y2 * k2);
        bctx.lineTo(dx + b.x3 * k2, dy + b.y3 * k2);
        bctx.lineTo(dx + b.x4 * k2, dy + b.y4 * k2);
        bctx.closePath();
        bctx.fill();
        // ⑤ 玻璃内星点闪烁
        for (const st of payload.night.stars) {
          const tw = 0.55 + 0.45 * Math.sin(2 * Math.PI * st.f * t + st.ph);
          const sx = dx + st.x * k2, sy = dy + st.y * k2;
          const halo = bctx.createRadialGradient(sx, sy, 0, sx, sy, 9 * k2 * 1.6);
          halo.addColorStop(0, 'rgba(210,225,255,' + 0.5 * tw * na2 + ')');
          halo.addColorStop(1, 'rgba(210,225,255,0)');
          bctx.fillStyle = halo;
          bctx.fillRect(sx - 16, sy - 16, 32, 32);
          bctx.globalAlpha = tw * na2;
          bctx.fillStyle = '#e8f0ff';
          bctx.beginPath();
          bctx.arc(sx, sy, 2.6 * k2 * 1.5, 0, Math.PI * 2);
          bctx.fill();
          bctx.globalAlpha = 1;
        }
        // ⑥ 萤火虫（暖黄光点缓慢漂浮 + 明暗脉动）
        for (const ff of payload.night.fireflies) {
          const fx = ff.bx + 28 * Math.sin(2 * Math.PI * ff.f * t + ff.ph) + 12 * Math.sin(2 * Math.PI * ff.f * 0.61 * t + ff.ph * 2.3);
          const fy = ff.by + 20 * Math.sin(2 * Math.PI * ff.f * 0.83 * t + ff.ph * 1.7);
          const glow = 0.45 + 0.4 * Math.sin(2 * Math.PI * ff.f * 2.2 * t + ff.ph);
          const px2 = dx + fx * k2, py2 = dy + fy * k2;
          const halo = bctx.createRadialGradient(px2, py2, 0, px2, py2, 11 * k2 * 1.7);
          halo.addColorStop(0, 'rgba(255,214,122,' + 0.42 * glow * na2 + ')');
          halo.addColorStop(1, 'rgba(255,200,100,0)');
          bctx.fillStyle = halo;
          bctx.fillRect(px2 - 22, py2 - 22, 44, 44);
          bctx.globalAlpha = glow * na2;
          bctx.fillStyle = '#ffd678';
          bctx.beginPath();
          bctx.arc(px2, py2, 2.8 * k2 * 1.5, 0, Math.PI * 2);
          bctx.fill();
          bctx.globalAlpha = 1;
        }
        // ⑦ 柠檬树盆暖灯（0.25Hz 呼吸）
        const breathe = 0.82 + 0.18 * Math.sin(2 * Math.PI * 0.25 * (t - payload.nightT));
        const gx = dx + payload.night.lamp.cx * k2, gy = dy + payload.night.lamp.cy * k2;
        const gr = payload.night.lamp.r * k2;
        const grad = bctx.createRadialGradient(gx, gy, 0, gx, gy, gr);
        grad.addColorStop(0, 'rgba(255,190,116,' + 0.5 * na2 * breathe + ')');
        grad.addColorStop(0.45, 'rgba(255,178,100,' + 0.22 * na2 * breathe + ')');
        grad.addColorStop(1, 'rgba(255,170,90,0)');
        bctx.fillStyle = grad;
        bctx.fillRect(gx - gr, gy - gr, gr * 2, gr * 2);
        bctx.globalCompositeOperation = 'source-over';
      }
      bctx.restore();
      return na;
    }

    function drawComposite(t) {
      const W = 1080, H = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, W, H);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, W, H);
      const z = 1.0 + 0.05 * easeInOut(clamp01(t / payload.total));
      const dw = payload.cardW * z, dh = (A.height / A.width) * dw;
      const cx = 540, cy = 930;
      const dx = cx - dw / 2, dy = cy - dh / 2;
      bctx.save();
      bctx.shadowColor = 'rgba(93,74,48,0.20)';
      bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
      roundRectPath(bctx, dx, dy, dw, dh, 30);
      bctx.fillStyle = '#fffdf8'; bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.save();
      roundRectPath(bctx, dx, dy, dw, dh, 30); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(A, dx, dy, dw, dh);
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx, dx + 1.25, dy + 1.25, dw - 2.5, dh - 2.5, 29); bctx.stroke();
      bctx.restore();
      // 夜景（clip 在卡片内）
      const na = drawNight(t, dx, dy, dw / A.width, dw, dh);
      // 字幕层：入夜后浮现、结尾缓淡出（暖白文字 + 柔影）
      if (t >= payload.capT) {
        const a = clamp01((t - payload.capT) / 0.8) * (1 - clamp01((t - payload.capOutT) / 0.8));
        if (a > 0.01) {
          bctx.save();
          bctx.globalAlpha = a;
          bctx.font = '600 52px system-ui, sans-serif';
          bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
          bctx.shadowColor = 'rgba(0,0,0,0.65)';
          bctx.shadowBlur = 18;
          bctx.fillStyle = '#f5e9d3';
          bctx.fillText(payload.cap, 540, 168);
          bctx.restore();
        }
      }
      // 底部署名（夜里换暖色保证可读）
      bctx.save();
      bctx.globalAlpha = 0.55 * clamp01(t / 0.6) * (1 - na) + 0.75 * na;
      bctx.font = '500 27px system-ui, sans-serif';
      bctx.fillStyle = na > 0.5 ? '#cfc2a0' : '#4a3f2f';
      bctx.textAlign = 'center';
      bctx.fillText('made with sticker scene maker', 540, 1878);
      bctx.restore();
    }

    window.__renderFrame = (t) => {
      const items = payload.items.filter((it) => t >= it.start).map((it) => itemState(it, t));
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      drawComposite(t);
      return B.toDataURL('image/jpeg', 0.92);
    };
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 进程基建 ==================== */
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
  const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
    cwd: EDITOR_DIR,
    shell: true,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  return new Promise((resolve, reject) => {
    let out = '';
    let err = '';
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\nstdout:\n${out}\nstderr:\n${err}`)), 90_000);
    child.stdout.on('data', (c) => {
      out += c;
      if (/Local:\s/.test(out) || /ready in/.test(out)) {
        clearTimeout(timer);
        resolve(child);
      }
    });
    child.stderr.on('data', (c) => {
      err += c;
    });
    child.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`vite 提前退出（code=${code}）\nstdout:\n${out}`));
    });
  });
}

function killTree(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill('SIGKILL');
}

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

function runFfmpeg(args) {
  const r = spawnSync('ffmpeg', args, { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  if (r.status !== 0) throw new Error(`ffmpeg 失败：${(r.stderr || '').slice(-1500)}`);
  return r;
}

function audioLevel(mp4) {
  const r = spawnSync('ffmpeg', ['-y', '-loglevel', 'info', '-i', mp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  const m = (r.stderr || '').match(/max_volume:\s*(-?[\d.]+)\s*dB/);
  return m ? Number(m[1]) : null;
}

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(FRAME_DIR, { recursive: true, force: true });
  mkdirSync(FRAME_DIR, { recursive: true });
  const t0 = Date.now();
  freePort();
  console.log(`[prep] 启动 vite (port ${VITE_PORT})…`);
  const vite = await startVite();
  let browser;
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('console', (m) => {
      if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`);
    });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器…');
    const init = await page.evaluate(vsPageInit, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件，片长 ${TOTAL.toFixed(2)}s @${FPS}fps`);
    if (jsErrors.length > 0) console.log(`[warn] 初始化期 console error ×${jsErrors.length}：${jsErrors[0]}`);

    const nFrames = Math.round(TOTAL * FPS);
    console.log(`[render] 逐帧渲染 ${nFrames} 帧…`);
    for (let f = 0; f < nFrames; f++) {
      const t = f / FPS;
      const dataUrl = await page.evaluate((tt) => window.__renderFrame(tt), t);
      if (typeof dataUrl !== 'string' || !dataUrl.startsWith('data:image/jpeg')) {
        throw new Error(`第 ${f} 帧返回异常：${String(dataUrl).slice(0, 80)}`);
      }
      writeFileSync(path.join(FRAME_DIR, `frame_${String(f + 1).padStart(5, '0')}.jpg`), Buffer.from(dataUrl.split(',')[1], 'base64'));
      if ((f + 1) % 36 === 0) console.log(`  … ${f + 1}/${nFrames}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    }
    const errs = jsErrors.filter((e) => !/favicon/i.test(e));
    if (errs.length > 0) console.log(`[warn] 渲染期 console/pageerror ×${errs.length}（首条：${errs[0]}）`);

    console.log('[audio] 合成轻落件 + 远雨 + 闷雷 WAV…');
    const landTimes = PAYLOAD.items.map((it) => it.start + DUR);
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav(landTimes));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'lightsout-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      // 256k：本机 ffmpeg 原生 AAC 在 160k 下对宽带+低频内容会塌 23dB（实测），256k 才保真
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    for (const [sec, name] of [
      [4.0, 'probe-1-early'],
      [12.4, 'probe-2-last-rest'],
      [14.9, 'probe-3-night'],
      [15.8, 'probe-4-cap-fade'],
    ]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 夜景细节放大：左窗月光+星点 / 萤火虫区 / 盆灯呼吸光斑
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '14.9', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=560:420:60:720,scale=840:630:flags=neighbor', path.join(OUT_DIR, 'zoom-arch-moon.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '14.9', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=420:460:180:950,scale=630:690:flags=neighbor', path.join(OUT_DIR, 'zoom-lamp.png')]);
    // hero 帧：夜景 + 月光 + 字幕（最抓眼的一帧）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '15.0', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'lightsout-v2-hero.png')]);
    const lvl = audioLevel(outMp4);
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}（${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(1)}s，${nFrames} 帧，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s，音量峰值 ${lvl} dB）`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
