#!/usr/bin/env node
/**
 * video-rain.mjs —— TikTok 概念片①「贴纸雨 Built by Gravity」。
 *
 * 30 张贴纸从画面顶部依次坠入（各自弧线 + 随机旋转），落地瞬间弹跳一下并
 * snap 到装配位（复用 video-sample 的 ITEMS 终位）；落地音 = 按落地顺序映射
 * 五声音阶上行（30 张 ≈ 一段琶音）。结尾全员同步 settle（scale 1→1.02→1 呼吸
 * 一次）+ 定格。字幕：开场 "30 stickers. zero hands."，结尾 "built by gravity."。
 *
 * 用法：node web/scripts/video-rain.mjs
 * 产物：.runtime/videos/rain/rain.mp4（+ frames/、probe-*.png、audio.wav）
 *
 * 纪律：src/ 只读；零侵入驱动引擎（loadScene → runPipeline → drawFrame）。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // web/（vite 根）
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'rain');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5203;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表（v2：波次坠落 + 迟到喜剧节拍） ==================== */
const FPS = 20;
const DROP = 580; // 下落行程（设计 px；配合画布钳位，保证足够长的可视下落窗口）
const BOUNCE_DUR = 0.24; // 落地弹跳时长（s）
// v2 波次：3-6 张一组同落（组间节奏差 0.8/0.8/0.85/0.8/0.85s），与 polished 的逐张仪式感拉开气质
const WAVE_STARTS = [0.4, 1.2, 2.0, 2.85, 3.65, 4.5];
const COMIC_FALL = 1.15; // 迟到者慢速飘落时长（s）
const COMIC_LAG = 0.9; // 全员落定后的静默时长（s）——雨停，它才姗姗来迟
const SETTLE_DUR = 0.55;
const waveOf = (i) => (i <= 5 ? 0 : i <= 9 ? 1 : i <= 14 ? 2 : i <= 18 ? 3 : i <= 23 ? 4 : i <= 28 ? 5 : 6); // 6 = 迟到者

/** 槽位装配表（30 件，order 即入场序）——与 video-sample.mjs 逐字一致。 */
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

// 雨景逐件随机参数（确定性 PRNG，保证重渲一致）
function mulberry32(seed) {
  let a = seed >>> 0;
  return () => {
    a |= 0; a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const rnd = mulberry32(0xbadf00d);
const RAIN = ITEMS.map((it, i) => ({
  arcAmp: (rnd() * 2 - 1) * (40 + rnd() * 55), // 弧线横向漂移幅度（设计 px，v2 加大）
  spin: (rnd() * 2 - 1) * (28 + rnd() * 32), // 下落中额外旋转角（deg，落地归位）
  fallDur: 0.44 + rnd() * 0.16, // 单件下落时长（s，组内微差 → 落地小瀑布感）
  jitter: rnd() * 0.06, // 组内起跳错峰（s）
  hop: 8 + rnd() * 8, // 弹跳高度（设计 px）
  order: i,
}));
const maxLandNormal = Math.max(...ITEMS.slice(0, 29).map((_, i) => WAVE_STARTS[waveOf(i)] + RAIN[i].jitter + RAIN[i].fallDur));
const COMIC_START = maxLandNormal + COMIC_LAG; // 迟到者入场时刻（雨声刚停、静默后）
const COMIC_LAND = COMIC_START + COMIC_FALL;
const SETTLE_T = COMIC_LAND + 0.7; // 全员 settle 时刻
const CAP2_T = SETTLE_T + 0.18; // "built by gravity." 时刻
const TOTAL = CAP2_T + 3.0; // 片长（s）
const ITEMS_FULL = ITEMS.map((it, i) => ({
  ...it,
  start: i === 29 ? COMIC_START : WAVE_STARTS[waveOf(i)] + RAIN[i].jitter,
  dur: i === 29 ? COMIC_FALL : RAIN[i].fallDur,
  comic: i === 29,
  spinC: (rnd() * 2 - 1) * 150, // 迟到者大旋转（deg）
  ...RAIN[i],
}));

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  drop: DROP,
  bounceDur: BOUNCE_DUR,
  wallSlide: 0.16, // 墙饰 decal 下滑行程（UV v 增量；终位本身 v+h 可超 1，垂挂语义允许）
  settleT: SETTLE_T,
  settleDur: SETTLE_DUR,
  cap2At: CAP2_T,
  cap1: "it's raining furniture.",
  cap2: 'built by gravity.',
  cardW: 1000,
  items: ITEMS_FULL.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 程序化音效 v2：雨声铺底 + 波次琶音簇 + 迟到者滑哨/boing ==================== */
function buildWav(items) {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  const landTimes = items.map((it) => it.start + it.dur);
  let seed = 987654321;
  const noise = () => {
    seed = (seed * 1103515245 + 12345) & 0x7fffffff;
    return seed / 0x3fffffff - 1;
  };
  const rndA = mulberry32(0x54123);
  const clamp01 = (v) => Math.max(0, Math.min(1, v));
  // A 小调五声音阶上行：30 音跨 3 个八度（220Hz → ~1.6kHz）
  const PENT = [0, 3, 5, 7, 10];
  const noteFreq = (i) => {
    const st = PENT[i % PENT.length] + 12 * Math.floor(i / PENT.length);
    return 220 * Math.pow(2, st / 12);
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
  const panOf = (it) => {
    const x = it.renderMode === 'billboard'
      ? it.x
      : it.faceId === 'A' ? 230 : it.faceId === 'B' ? 730 : (it.u + it.w / 2) * 960;
    return Math.max(-0.6, Math.min(0.6, (x - 480) / 500));
  };
  const RAIN_END = COMIC_START - 0.15; // 雨声在"静默拍"前收干
  // 1) 雨声铺底：低通噪声（慢 LFO 起伏）+ 高频雨滴 plink 散点；静默拍前 0.6s 收干
  {
    let lp = 0;
    add(0, RAIN_END, 0, 0.5, (tt) => {
      const x = noise();
      lp += 0.05 * (x - lp); // 一极低通 ~500Hz
      const lfo = 0.75 + 0.25 * Math.sin(2 * Math.PI * 0.17 * tt);
      const env = Math.min(1, tt / 0.5) * clamp01((RAIN_END - tt) / 0.6);
      const s = lp * env * lfo * 0.17;
      return [s, s * 0.92];
    });
    let dt = 0.2;
    while (dt < RAIN_END - 0.05) {
      const f0 = 1900 + rndA() * 1500;
      const pan = (rndA() * 2 - 1) * 0.6;
      const g = 0.022 + rndA() * 0.03;
      add(dt, 0.05, pan, g, (tt) => {
        const env = Math.exp(-tt * 90) * Math.min(1, tt / 0.001);
        const f = f0 * (1 - 3 * tt);
        const s = Math.sin(2 * Math.PI * f * tt) * env;
        return [s, s];
      });
      dt += 0.16 + rndA() * 0.22;
    }
  }
  // 2) 落地琶音：按落地序上行（波次簇 = 组内小琶音），pop = 上滑 chirp + 噪声瞬态
  landTimes.forEach((t0, i) => {
    if (items[i].comic) return; // 迟到者单独处理
    const f0 = noteFreq(i);
    const pan = panOf(items[i]);
    let phase = 0;
    let nlp = 0;
    add(t0, 0.22, pan, 0.30, (tt) => {
      const env = Math.exp(-tt * 22) * Math.min(1, tt / 0.003);
      const f = f0 * (1 + 0.35 * Math.exp(-tt * 14));
      phase += (2 * Math.PI * f) / SR;
      const s = Math.sin(phase) * env;
      const x = noise();
      nlp += 0.35 * (x - nlp); // 瞬态噪声压暗
      const n = nlp * env * Math.exp(-tt * 60) * 0.8;
      return [s + n, s + n];
    });
  });
  // 波次低频 thump：每波落地平均时刻一声闷响 → 波的"重量感"
  for (let w = 0; w < WAVE_STARTS.length; w++) {
    const idx = items.map((it, i) => (i < 29 && waveOf(i) === w ? i : -1)).filter((i) => i >= 0);
    if (idx.length === 0) continue;
    const t0 = idx.reduce((a, i) => a + landTimes[i], 0) / idx.length;
    add(t0, 0.12, 0, 0.20, (tt) => {
      const env = Math.exp(-tt * 30) * Math.min(1, tt / 0.002);
      const f = 85 - 320 * tt;
      const s = Math.sin(2 * Math.PI * Math.max(45, f) * tt) * env;
      return [s, s];
    });
  }
  // 3) 迟到者：滑哨上升（飘落全程）→ 落地 boing（音高摆动衰减）+ 轻微 thump
  add(COMIC_START, COMIC_FALL, 0.05, 0.20, (tt) => {
    const p = tt / COMIC_FALL;
    const env = Math.min(1, tt / 0.08) * Math.min(1, (COMIC_FALL - tt) / 0.1 + 0.25);
    const cut = tt > COMIC_FALL - 0.04 ? Math.exp(-(tt - (COMIC_FALL - 0.04)) * 60) : 1;
    const f = 300 + 620 * Math.pow(p, 1.3) + 18 * Math.sin(2 * Math.PI * 5.5 * tt);
    const s = Math.sin(2 * Math.PI * f * tt) * env * cut;
    return [s, s];
  });
  add(COMIC_LAND, 0.6, 0, 0.30, (tt) => {
    const env = Math.exp(-tt * 6) * Math.min(1, tt / 0.003);
    const wob = 1 + 0.45 * Math.sin(2 * Math.PI * 9 * tt) * Math.exp(-tt * 5);
    const s = Math.sin(2 * Math.PI * 175 * wob * tt) * env;
    return [s, s];
  });
  add(COMIC_LAND, 0.1, 0, 0.22, (tt) => {
    const env = Math.exp(-tt * 40) * Math.min(1, tt / 0.002);
    const f = 90 - 300 * tt;
    const s = Math.sin(2 * Math.PI * Math.max(50, f) * tt) * env;
    return [s, s];
  });
  // 4) settle 泛音：C 大调 add9 轻和弦（软起音长衰减）
  [523.25, 587.33, 783.99, 1046.5].forEach((f, k) => {
    let phase = 0;
    add(SETTLE_T + k * 0.02, 1.7, k % 2 ? 0.15 : -0.15, 0.13, (tt) => {
      const env = Math.min(1, tt / 0.09) * Math.exp(-tt * 2.6);
      phase += (2 * Math.PI * f) / SR;
      const s = Math.sin(phase) * env + Math.sin(phase * 2) * env * 0.12;
      return [s, s];
    });
  });
  // master：峰值归一 → 软限幅 → 0.62（≈ -4.2dB 峰值，不削波）+ 尾部淡出
  let peak = 1e-9;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const kN = 0.62 / peak;
  const fade = Math.floor(0.7 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i] * kN) * g;
    Rch[i] = Math.tanh(Rch[i] * kN) * g;
  }
  // WAV 16-bit stereo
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

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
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
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };
    const easeInOut = (t) => t * t * (3 - 2 * t);

    // 雨景单件动画态（v2）：billboard 重力下落（easeInQuad）+ 弧线 + 旋转→归位 + 落地
    // 弹跳/压扁（aspectPx 独立控高）；迟到者走慢速飘降专道（快起缓收 + 摆动 + 大旋转 +
    // 两次递减弹跳）；decal 墙饰下滑入位、地板 decal 盖章生长；结尾全员 settle 呼吸。
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      let pulse = 1;
      if (t >= payload.settleT) {
        const sp = clamp01((t - payload.settleT) / payload.settleDur);
        pulse = 1 + 0.02 * Math.sin(Math.PI * sp);
      }
      const p = clamp01((t - it.start) / it.dur);
      if (base.renderMode === 'billboard') {
        let hop = 0, sy = 1, sx = 1, rot, yFall, xa;
        if (base.comic) {
          // 迟到者：慢速飘降（q(p)=0.7(1-p)^1.6+0.3(1-p)，快起缓收像降落伞）+ 摆动衰减
          const q = 0.7 * Math.pow(1 - p, 1.6) + 0.3 * (1 - p);
          yFall = Math.max(0, base.y - payload.drop * q);
          xa = Math.max(0, Math.min(W, base.x + Math.sin(p * Math.PI * 3) * 26 * (1 - p)));
          rot = (base.rotationDeg ?? 0) + it.spinC * Math.pow(1 - p, 1.6);
          const tb = t - (it.start + it.dur);
          if (tb > 0 && tb < 0.6) {
            const bp = tb / 0.6;
            hop = 15 * Math.abs(Math.sin(Math.PI * bp * 2.4)) * Math.pow(1 - bp, 1.4); // 两次递减弹跳
            sy = 1 - 0.10 * Math.exp(-tb * 9); // 落地压扁回弹
            sx = 1 + (1 - sy) * 0.6;
          }
        } else {
          // 着地点域校验 [0,W]×[0,H]：下落段钳进画布——y<0 时钳 0（贴纸整体在画布上缘外，不可见）
          yFall = Math.max(0, base.y - payload.drop * (1 - p * p)); // 重力加速
          xa = Math.max(0, Math.min(W, base.x + it.arcAmp * (1 - easeOutCubic(p)))); // 弧线漂移→摆正
          rot = (base.rotationDeg ?? 0) + it.spin * (1 - p);
          const tb = t - (it.start + it.dur);
          if (tb > 0 && tb < payload.bounceDur) {
            const bp = tb / payload.bounceDur;
            hop = it.hop * Math.sin(Math.PI * bp);
            sy = 1 - 0.07 * Math.sin(Math.PI * bp); // 落地压扁
            sx = 1 + 0.045 * Math.sin(Math.PI * bp);
          }
        }
        return { ...base, wPx: base.wPx * pulse * sx, aspectPx: (base.aspectPx * sx) / sy, x: xa, y: yFall - hop, gy: base.y, rotationDeg: rot };
      }
      if (base.faceId === 'C') {
        // 地板 decal：原位盖章生长（中心锚定）
        const pe = easeOutBack(p);
        const k = (0.12 + 0.88 * pe) * pulse;
        return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - k) / 2, v: base.v + base.h * (1 - k) / 2, rotationDeg: base.rotationDeg ?? 0 };
      }
      // 墙饰 decal：自上方沿墙下滑入位 + 轻微回弹
      const dv = payload.wallSlide * (1 - easeOutCubic(p));
      const k = (0.62 + 0.38 * easeOutBack(p)) * pulse;
      return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - k) / 2, v: base.v + dv, rotationDeg: base.rotationDeg ?? 0 };
    }

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }

    function pill(g, text, cx, cy, font, pad, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font;
      const m = g.measureText(text);
      const w = m.width + pad * 2, h = 76;
      roundRectPath(g, cx - w / 2, cy - h / 2, w, h, h / 2);
      g.fillStyle = 'rgba(255,253,248,0.92)'; g.fill();
      g.lineWidth = 2.5; g.strokeStyle = 'rgba(93,74,48,0.22)'; g.stroke();
      g.fillStyle = '#4a3f2f';
      g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(text, cx, cy + 2);
      g.restore();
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
      // 字幕层：开场 cap1 → settle 时刻切 cap2（带脉冲）
      if (t < payload.cap2At) {
        const a1 = clamp01(t / 0.5) * (1 - clamp01((t - (payload.cap2At - 0.4)) / 0.35));
        if (a1 > 0.01) pill(bctx, payload.cap1, 540, 168, '600 52px system-ui, sans-serif', 34, a1);
      } else {
        const pulse = 1 + 0.14 * Math.exp(-8 * (t - payload.cap2At));
        pill(bctx, payload.cap2, 540, 168, '700 ' + Math.round(58 * pulse) + 'px system-ui, sans-serif', 40, 1);
      }
      bctx.save(); bctx.globalAlpha = 0.55 * clamp01(t / 0.6);
      bctx.font = '500 27px system-ui, sans-serif';
      bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center';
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
      // 接触点软阴影（仅 billboard，含迟到者）：飞行中随高度收缩/变淡，落地 0.38s 内收没
      for (const st of items) {
        if (st.renderMode !== 'billboard') continue;
        const tau = t - st.start - st.dur;
        if (tau > 0.38) continue;
        let h01, alpha, scale;
        if (tau < 0) {
          const p = clamp01((t - st.start) / st.dur);
          h01 = st.comic ? 0.7 * Math.pow(1 - p, 1.6) + 0.3 * (1 - p) : 1 - p * p; // 剩余高度占比
          alpha = 0.42 * (1 - 0.55 * h01) * clamp01((t - st.start) / 0.10 + 0.55);
          scale = 1 + 1.0 * h01;
        } else {
          alpha = 0.42 * Math.exp(-tau * 8) * (1 + 0.25 * Math.exp(-tau * 6));
          scale = 1 + 0.16 * Math.exp(-tau * 7);
        }
        const rx = st.wPx * 0.56 * scale;
        const g2 = actx.createRadialGradient(st.x, st.gy, 0, st.x, st.gy, rx);
        g2.addColorStop(0, 'rgba(150,120,85,' + alpha.toFixed(3) + ')');
        g2.addColorStop(0.5, 'rgba(150,120,85,' + (alpha * 0.55).toFixed(3) + ')');
        g2.addColorStop(1, 'rgba(150,120,85,0)');
        actx.save();
        actx.translate(st.x, st.gy); actx.scale(1, 0.30); actx.translate(-st.x, -st.gy);
        actx.fillStyle = g2;
        actx.beginPath(); actx.arc(st.x, st.gy, rx, 0, Math.PI * 2); actx.fill();
        actx.restore();
      }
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

/* ==================== QA：合成坐标 → ffmpeg 裁剪参数（镜像页面 z(t)） ==================== */
const easeInOutN = (x) => { const v = Math.max(0, Math.min(1, x)); return v * v * (3 - 2 * v); };
function cropAt(t, cx, cy, cw, ch) {
  const z = 1.0 + 0.05 * easeInOutN(t / TOTAL);
  const dw = 1000 * z, dh = (859 / 960) * dw;
  const dx = 540 - dw / 2, dy = 930 - dh / 2;
  const k = dw / 960;
  const sx = dx + cx * k, sy = dy + cy * k;
  const x = Math.round(Math.max(0, Math.min(1080 - cw, sx - cw / 2)));
  const y = Math.round(Math.max(0, Math.min(1920 - ch, sy - ch / 2)));
  return `crop=${cw}:${ch}:${x}:${y}`;
}
// 迟到者飘降曲线（Node 侧镜像，供 QA 取景）
const comicQ = (p) => 0.7 * Math.pow(1 - p, 1.6) + 0.3 * (1 - p);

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

    console.log('[init] 注入页面渲染器（首次 import 含 vite 转换，稍等）…');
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

    console.log('[audio] 合成雨声铺底 + 波次琶音 WAV…');
    const wav = buildWav(PAYLOAD.items);
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), wav);

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'rain-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '160k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧：波次中段 / 迟到者空中 / 终帧；hero 帧 + 迟到者放大裁剪 + 电平检测
    // （hero 取 COMIC_START+0.42：挂架悬空且未被边柜遮挡的窗口；+0.7 后会被 sideboard 半遮挡）
    const comicT = COMIC_START + 0.42;
    const cp = (comicT - COMIC_START) / COMIC_FALL;
    const comicY = 528 - DROP * comicQ(cp) - 40;
    const comicX = 648 + Math.sin(cp * Math.PI * 3) * 26 * (1 - cp);
    for (const [sec, name] of [[2.2, 'probe-1-wave'], [comicT, 'probe-2-comic'], [TOTAL - 0.4, 'probe-3-final']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(comicT), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'rain-v2-hero.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(comicT), '-i', outMp4, '-frames:v', '1', '-vf', cropAt(comicT, comicX, comicY, 460, 340) + ',scale=iw*2:-1', path.join(OUT_DIR, 'crop-comic.png')]);
    const vol = spawnSync('ffmpeg', ['-i', outMp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const vmax = /max_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const vmean = /mean_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}（${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(1)}s，${nFrames} 帧，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    console.log(`[audio] max_volume=${vmax ? vmax[1] : '?'} dB，mean_volume=${vmean ? vmean[1] : '?'} dB`);
    console.log(`[plan] 波次起点 ${WAVE_STARTS.join(', ')} | 迟到者 ${COMIC_START.toFixed(2)}s 入场 / ${COMIC_LAND.toFixed(2)}s 落地 | settle ${SETTLE_T.toFixed(2)}s`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
