#!/usr/bin/env node
/**
 * video-rain-v4.mjs —— TikTok 概念片①「贴纸雨 Built by Gravity」v4（精修布局 + 字效套件 + 安全区构图）。
 *
 * 基座 = video-rain.mjs v2（波次坠落 + 弧线/旋转 + 迟到者喜剧节拍 + settle 呼吸 + 雨声/琶音
 * 全部保留），v4 三件套：
 *   1) 布局：30 件位姿全部取自 .runtime/layouts/room_shell_A-cozy-full.json（按 assetId
 *      对应取位姿——piece-19=遮阳伞、piece-20=野餐篮 manifest 标签互换已按 assetId 修正；
 *      floor decal zBias 透传；billboard 深度键=着地点 y；decal UV 左下锚），落件波次/
 *      节奏保留 v2 自己的编排。v2 的 billboard 迟到者（piece-18）在精修布局中改挂右墙
 *      （wall decal）→ 迟到喜剧节拍平移为「慢速飘降贴墙」专道（降落伞曲线 + 摆动 +
 *      落墙两次递减弹跳），音效（滑哨/boing）节拍不变。
 *   2) 字效（typo-demo 套件：Baloo 2 + Nunito，全部 system-ui 旧 pill 清除）：
 *      02 hormozi_keyword 钩子 "30 STICKERS. ZERO HANDS."（词级 spring pop，关键词高亮，
 *      文字瘦身按协调原则只留数字+关键词）+ 08 diecut_label 收尾 "built by gravity."
 *      + 结尾 CTA 一条（移入 y≤1240）；署名行删除。
 *   3) 安全区构图：白卡 794×710 @ y250 水平居中 540（x143，卡底 960）+ 底部贴纸托盘
 *      （y971 h285，6 列×2 行分页 cell115 gapX14 gapY8，盒 x/w 跟随卡片矩形=固定 794；
 *      dieCutWrap 白边缩略图 + 分页勾进度 + 翻页全透明滑动 + swish + 页点，末页 ≤6 件单排居中），
 *      修下 1/3 空腔；底纹换旗舰同款 showcase 模糊照片。
 *      字幕带 950→880 上移让出迟到者滑降道（卡内 y≈880）；揭晓 pill 提前 2 帧弹入消无字空窗；
 *      billboard 入场点内收（垂直 ≥48 / 水平 [48,W-48]，不压白卡边）；运镜作用于卡内房间图变换。
 *
 * 用法：node web/scripts/video-rain-v4.mjs
 * 产物：.runtime/videos/rain/rain-v4.mp4 + rain-v4-hero.png（+ frames/、probe-*、crop-*）
 *
 * 纪律：src/ 只读；原 video-rain.mjs 不动；vite 端口 5213；无外部资产。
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
const VITE_PORT = 5213;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_PATH = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');

/* ==================== 时间轴与波次（与 v2 完全一致） ==================== */
const FPS = 20;
const DROP = 580; // 下落行程（设计 px）
const BOUNCE_DUR = 0.24;
const WAVE_STARTS = [0.4, 1.2, 2.0, 2.85, 3.65, 4.5];
const COMIC_FALL = 1.15; // 迟到者慢速飘落时长（s）
const COMIC_LAG = 0.9; // 全员落定后的静默时长（s）
const SETTLE_DUR = 0.55;
const waveOf = (i) => (i <= 5 ? 0 : i <= 9 ? 1 : i <= 14 ? 2 : i <= 18 ? 3 : i <= 23 ? 4 : i <= 28 ? 5 : 6); // 6 = 迟到者

/* ==================== 精修布局（cozy-full）× v2 落件编排 ==================== */
const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const LAYOUT = JSON.parse(readFileSync(LAYOUT_PATH, 'utf8'));
const jsonByAsset = new Map(LAYOUT.items.map((o) => [o.assetId, o]));

// v2 落件顺序（[id, assetId]）；位姿按 assetId 从精修布局取
const ORDER = [
  ['i25', 'piece-25'], ['i28', 'piece-28'], ['i26', 'piece-26'], ['i27', 'piece-27'], ['i30', 'piece-30'], ['i29', 'piece-29'],
  ['i01', 'piece-01'], ['i02', 'piece-02'], ['i05', 'piece-05'], ['i06', 'piece-06'], ['i11', 'piece-11'], ['i07', 'piece-07'],
  ['i08', 'piece-08'], ['i04', 'piece-04'], ['i03', 'piece-03'],
  ['i19', 'piece-20'], ['i09', 'piece-09'], ['i10', 'piece-10'], ['i22', 'piece-22'], ['i12', 'piece-12'],
  ['i23', 'piece-23'], ['i24', 'piece-24'], ['i21', 'piece-21'], ['i20', 'piece-19'],
  ['i15', 'piece-15'], ['i16', 'piece-16'], ['i17', 'piece-17'], ['i14', 'piece-14'],
  ['i13', 'piece-13'], ['i18', 'piece-18'],
];

const ITEMS = ORDER.map(([vid, assetId], i) => {
  const o = jsonByAsset.get(assetId);
  if (!o) throw new Error(`精修布局缺 ${assetId}`);
  const base = o.renderMode === 'billboard'
    ? { kind: 'bb', x: o.x, y: o.y, wPx: o.wPx, rotationDeg: o.rotationDeg ?? 0, yawDeg: o.yawDeg ?? 0, flipX: o.flipX === true }
    : {
        kind: 'decal', faceId: o.faceId, mountType: o.mountType ?? (o.faceId === 'C' ? 'floor' : 'wall'),
        u: o.u, v: o.v, w: o.w, h: o.h, rotationDeg: o.rotationDeg ?? 0,
        ...(o.zBias !== undefined ? { zBias: o.zBias } : {}),
      };
  return { id: vid, assetId, ...base };
});

// 雨景逐件随机参数（确定性 PRNG，与 v2 同种子 → 同节奏手感）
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
  arcAmp: (rnd() * 2 - 1) * (40 + rnd() * 55),
  spin: (rnd() * 2 - 1) * (28 + rnd() * 32),
  fallDur: 0.44 + rnd() * 0.16,
  jitter: rnd() * 0.06,
  hop: 8 + rnd() * 8,
  order: i,
}));
const maxLandNormal = Math.max(...ITEMS.slice(0, 29).map((_, i) => WAVE_STARTS[waveOf(i)] + RAIN[i].jitter + RAIN[i].fallDur));
const COMIC_START = maxLandNormal + COMIC_LAG;
const COMIC_LAND = COMIC_START + COMIC_FALL;
const SETTLE_T = COMIC_LAND + 0.7;
const CAP2_T = SETTLE_T + 0.18; // 揭晓标签时刻
const TOTAL = CAP2_T + 3.0;
const ITEMS_FULL = ITEMS.map((it, i) => ({
  ...it,
  start: i === 29 ? COMIC_START : WAVE_STARTS[waveOf(i)] + RAIN[i].jitter,
  dur: i === 29 ? COMIC_FALL : RAIN[i].fallDur,
  comic: i === 29,
  ...RAIN[i],
}));

/* ==================== 贴纸托盘（整段复制旗舰系统） ==================== */
const PAGE_SIZE = 12;
const TRAY = {
  // 盒 x/w 每帧跟随卡片矩形（rain 卡窗固定 → 盒固定 794 宽）；此处只存纵向与格网
  y: 971, h: 285, cols: 6, rows: 2, cell: 115, gapX: 14, gapY: 8,
  gridW: 6 * 115 + 5 * 14, // 760
  gridY: 997,
};
const FLIPS = [];
for (let k = 1; k * PAGE_SIZE < ITEMS_FULL.length; k++) {
  FLIPS.push(Number((ITEMS_FULL[k * PAGE_SIZE].start - 0.3).toFixed(3))); // 页 k→k+1 翻页时刻
}

/* ==================== 安全区构图（统一标准：卡 794×710 @ y250 居中 540；运镜作用于卡内房间图） ==================== */
const CARD = { x: 143, y: 250, w: 794, h: 710 };
const CARD_CX = CARD.x + CARD.w / 2; // 540
const CARD_CY = CARD.y + CARD.h / 2; // 605
const CAP_Y = 880; // 字幕带中心（卡内下部，上移让出迟到者滑降道）
const CTA_AT = CAP2_T + 0.3; // 结尾 CTA 入托盘 footer 的时刻

const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  drop: DROP,
  bounceDur: BOUNCE_DUR,
  wallSlide: 0.16,
  comicSlide: 0.30, // 迟到者（墙 decal）慢速飘降行程（UV v 增量）
  settleT: SETTLE_T,
  settleDur: SETTLE_DUR,
  cap2At: CAP2_T,
  hookText: '30 STICKERS. ZERO HANDS.',
  labelText: 'built by gravity.',
  ctaText: 'make your own — link in bio',
  card: CARD,
  cardCx: CARD_CX,
  cardCy: CARD_CY,
  capY: CAP_Y,
  ctaAt: CTA_AT,
  tray: TRAY,
  pageSize: PAGE_SIZE,
  flips: FLIPS,
  items: ITEMS_FULL.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', ...rest },
  ),
};

/* ==================== 程序化音效 v2（与 v2 完全一致，pan 随新位姿重算） ==================== */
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
  const white = new Float32Array(N + 4); // 托盘翻页 swish 用（旗舰配方）
  for (let i = 0; i < white.length; i++) white[i] = noise();
  const rndA = mulberry32(0x54123);
  const clamp01 = (v) => Math.max(0, Math.min(1, v));
  const PENT = [0, 3, 5, 7, 10];
  const noteFreq = (i) => {
    // 五声索引 %5 + 八度封顶 %2（禁跨波续爬 5.5 个八度）：f0 恒在 220~784Hz
    const st = PENT[i % PENT.length] + 12 * (Math.floor(i / PENT.length) % 2);
    return 220 * Math.pow(2, st / 12);
  };
  const add = (t0, dur, pan, gain, fn) => {
    const s0 = Math.max(0, Math.floor(t0 * SR));
    const n = Math.min(Math.floor(dur * SR), N - s0);
    if (n <= 0) return;
    for (let i = 0; i < n; i++) {
      const tt = i / SR;
      const [l, r] = fn(tt, s0 + i);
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
  const RAIN_END = COMIC_START - 0.15;
  // 1) 雨声铺底
  {
    let lp = 0;
    add(0, RAIN_END, 0, 0.5, (tt) => {
      const x = noise();
      lp += 0.05 * (x - lp);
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
      let ph = 0;
      add(dt, 0.05, pan, g, (tt) => {
        const env = Math.exp(-tt * 90) * Math.min(1, tt / 0.001);
        const f = f0 * (1 - 3 * tt);
        ph += (2 * Math.PI * f) / SR; // 相位累积（禁 sin(2πf(t)·tt)）
        const s = Math.sin(ph) * env;
        return [s, s];
      });
      dt += 0.16 + rndA() * 0.22;
    }
  }
  // 2) 落地琶音（波次簇）
  landTimes.forEach((t0, i) => {
    if (items[i].comic) return;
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
      nlp += 0.35 * (x - nlp);
      const n = nlp * env * Math.exp(-tt * 60) * 0.8;
      return [s + n, s + n];
    });
  });
  // 波次低频 thump
  for (let w = 0; w < WAVE_STARTS.length; w++) {
    const idx = items.map((it, i) => (i < 29 && waveOf(i) === w ? i : -1)).filter((i) => i >= 0);
    if (idx.length === 0) continue;
    const t0 = idx.reduce((a, i) => a + landTimes[i], 0) / idx.length;
    let ph = 0;
    add(t0, 0.12, 0, 0.20, (tt) => {
      const env = Math.exp(-tt * 30) * Math.min(1, tt / 0.002);
      const f = Math.max(45, 85 - 320 * tt);
      ph += (2 * Math.PI * f) / SR; // 相位累积（下滑 thump）
      const s = Math.sin(ph) * env;
      return [s, s];
    });
  }
  // 3) 迟到者：滑哨上升（飘落全程，vibrato ±18Hz 走相位累积——原 sin(2πf(t)·tt) 写法把
  //    深度放大 40 倍成 ±716Hz 哭腔）→ 落墙 boing + thump（同为相位累积）
  {
    let ph = 0;
    add(COMIC_START, COMIC_FALL, 0.05, 0.20, (tt) => {
      const p = tt / COMIC_FALL;
      const env = Math.min(1, tt / 0.08) * Math.min(1, (COMIC_FALL - tt) / 0.1 + 0.25);
      const cut = tt > COMIC_FALL - 0.04 ? Math.exp(-(tt - (COMIC_FALL - 0.04)) * 60) : 1;
      const f = 300 + 620 * Math.pow(p, 1.3) + 18 * Math.sin(2 * Math.PI * 5.5 * tt);
      ph += (2 * Math.PI * f) / SR;
      const s = Math.sin(ph) * env * cut;
      return [s, s];
    });
  }
  {
    let ph = 0;
    add(COMIC_LAND, 0.6, 0, 0.30, (tt) => {
      const env = Math.exp(-tt * 6) * Math.min(1, tt / 0.003);
      const wob = 1 + 0.45 * Math.sin(2 * Math.PI * 9 * tt) * Math.exp(-tt * 5);
      ph += (2 * Math.PI * 175 * wob) / SR;
      const s = Math.sin(ph) * env;
      return [s, s];
    });
  }
  {
    let ph = 0;
    add(COMIC_LAND, 0.1, 0, 0.22, (tt) => {
      const env = Math.exp(-tt * 40) * Math.min(1, tt / 0.002);
      const f = Math.max(50, 90 - 300 * tt);
      ph += (2 * Math.PI * f) / SR;
      const s = Math.sin(ph) * env;
      return [s, s];
    });
  }
  // 3') 托盘翻页 swish（旗舰配方：快速扫频噪声 + 纸张 snap）
  for (const f of FLIPS) {
    let lp2 = 0;
    add(f, 0.26, 0, 0.30, (tt, gi) => {
      const q = Math.min(1, tt / 0.26);
      const env = Math.pow(Math.sin(Math.PI * q), 1.3);
      const fc = 2600 - 1900 * q;
      const a = 1 - Math.exp((-2 * Math.PI * fc) / SR);
      lp2 += a * (white[gi] - lp2);
      return [(white[gi] - lp2) * env, (white[gi + 1] - lp2) * env];
    });
    add(f + 0.2, 0.06, 0, 0.18, (tt) => {
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * 320 * tt) * env, Math.sin(2 * Math.PI * 320 * tt) * env];
    });
  }
  // 4) settle 泛音：C 大调 add9 轻和弦
  [523.25, 587.33, 783.99, 1046.5].forEach((f, k) => {
    let phase = 0;
    add(SETTLE_T + k * 0.02, 1.7, k % 2 ? 0.15 : -0.15, 0.13, (tt) => {
      const env = Math.min(1, tt / 0.09) * Math.exp(-tt * 2.6);
      phase += (2 * Math.PI * f) / SR;
      const s = Math.sin(phase) * env + Math.sin(phase * 2) * env * 0.12;
      return [s, s];
    });
  });
  // 4') 尾部余韵：room tone（白噪 lp0.045）+ C3/G3/C4 软 pad（单音 ≤0.0075，1.6s attack）
  //     ——修掉 settle 和弦衰减后 ~1.8s 的死寂，随 master 尾部 0.7s 淡出收口
  {
    let lp = 0;
    const padF = [[130.81, 0.0075], [196.0, 0.006], [261.63, 0.005]];
    const padPhase = padF.map(() => ({ p: 0, p2: 0 }));
    add(SETTLE_T, TOTAL - SETTLE_T, 0, 1.0, (tt, gi) => {
      lp += 0.045 * (white[gi] - lp);
      let s = lp * 2.4 * 0.02;
      for (let k = 0; k < padF.length; k++) {
        const f = padF[k][0], g = padF[k][1];
        padPhase[k].p += (2 * Math.PI * f) / SR;
        padPhase[k].p2 += (2 * Math.PI * (f + 0.7)) / SR;
        const lfo = 1 + 0.3 * Math.sin(2 * Math.PI * 0.11 * tt + k * 2.1);
        s += (Math.sin(padPhase[k].p) + Math.sin(padPhase[k].p2)) * 0.5 * g * lfo;
      }
      const atk = Math.min(1, tt / 1.6);
      const b = s * atk;
      return [b, b];
    });
  }
  // master：峰值归一 → 软限幅 → 0.62 + 尾部淡出
  let peak = 1e-9;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const kN = 0.62 / peak;
  const fade = Math.floor(0.7 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i] * kN) * g;
    Rch[i] = Math.tanh(Rch[i] * kN) * g;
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

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function vsPageInit(initArgs) {
  const payload = initArgs.payload;
  const backdropDataUrl = initArgs.backdrop;
  try {
    const [{ loadScene }, { deriveFaces }, { runPipeline }, T, R, P, D] = await Promise.all([
      import('/src/editor/constraints/serialize/scene.ts'),
      import('/src/editor/constraints/geometry/faces.ts'),
      import('/src/editor/constraints/pipeline/run.ts'),
      import('/src/editor/textures.ts'),
      import('/src/editor/renderer.ts'),
      import('/src/editor/project.ts'),
      import('/src/editor/diecut.ts'),
    ]);
    // 品牌字体（typo-demo 套件）
    let fontOk = false;
    try {
      const fonts = [
        ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
        ['Nunito Variable', '/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2'],
      ];
      for (const [fam, url] of fonts) {
        const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
        await face.load();
        document.fonts.add(face);
      }
      await document.fonts.load('800 60px "Baloo 2 Variable"', 'Mm');
      await document.fonts.load('900 62px "Nunito Variable"', 'Mm');
      fontOk = document.fonts.check('800 60px "Baloo 2 Variable"');
    } catch (e) { fontOk = false; }

    const loadImg = (src) => new Promise((res, rej) => {
      const im = new Image();
      im.onload = () => res(im);
      im.onerror = () => rej(new Error('图片加载失败'));
      im.src = src;
    });
    const backdrop = await loadImg(backdropDataUrl);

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
    // 托盘缩略图（旗舰同工艺：原图缩格 + dieCutWrap 白边烘焙）
    const texMap = {};
    for (const it of payload.items) {
      const tex = T.getTexture(it.assetId);
      if (!tex) throw new Error('贴图缺失: ' + it.assetId);
      texMap[it.id] = tex;
    }
    const thumbMap = {};
    for (const it of payload.items) {
      const tex = texMap[it.id];
      const maxE = payload.tray.cell - 14;
      const sc = Math.min(1, maxE / Math.max(tex.width, tex.height));
      const c2 = document.createElement('canvas');
      c2.width = Math.max(1, Math.round(tex.width * sc));
      c2.height = Math.max(1, Math.round(tex.height * sc));
      const cx2 = c2.getContext('2d');
      cx2.imageSmoothingQuality = 'high';
      cx2.drawImage(tex, 0, 0, c2.width, c2.height);
      thumbMap[it.id] = D.dieCutWrap(c2, 5, '#ffffff');
    }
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

    // 雨景单件动画态（v2 物理保留）：billboard 重力下落 + 弧线 + 旋转→归位 + 落地弹跳；
    // 迟到者（v4 中为墙 decal）走慢速飘降贴墙专道；地板 decal 盖章生长；
    // 墙饰 decal 下滑入位；结尾全员 settle 呼吸。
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
        // 【P2】入场点内收：垂直 ≥48 / 水平 [48, W-48]（设计 px），入场件不再压白卡边穿帮
        yFall = Math.max(48, base.y - payload.drop * (1 - p * p));
        xa = Math.max(48, Math.min(W - 48, base.x + it.arcAmp * (1 - easeOutCubic(p))));
        rot = (base.rotationDeg ?? 0) + it.spin * (1 - p);
        const tb = t - (it.start + it.dur);
        if (tb > 0 && tb < payload.bounceDur) {
          const bp = tb / payload.bounceDur;
          hop = it.hop * Math.sin(Math.PI * bp);
          sy = 1 - 0.07 * Math.sin(Math.PI * bp);
          sx = 1 + 0.045 * Math.sin(Math.PI * bp);
        }
        return { ...base, wPx: base.wPx * pulse * sx, aspectPx: (base.aspectPx * sx) / sy, x: xa, y: yFall - hop, gy: base.y, rotationDeg: rot };
      }
      if (base.faceId === 'C') {
        const pe = easeOutBack(p);
        const k = (0.12 + 0.88 * pe) * pulse;
        return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - k) / 2, v: base.v + base.h * (1 - k) / 2, rotationDeg: base.rotationDeg ?? 0 };
      }
      if (base.comic) {
        // 迟到者（墙 decal）：慢速飘降贴墙（降落伞曲线 q=0.7(1-p)^1.6+0.3(1-p)，快起缓收）
        // + 横向摆动衰减 + 落墙两次递减弹跳（v 向上回弹）
        const q = 0.7 * Math.pow(1 - p, 1.6) + 0.3 * (1 - p);
        const dv = payload.comicSlide * q + 0.016 * Math.sin(p * Math.PI * 3) * (1 - p);
        const du = 0.012 * Math.sin(p * Math.PI * 3) * (1 - p);
        const k = (0.62 + 0.38 * easeOutBack(p)) * pulse;
        let vB = 0;
        const tb = t - (it.start + it.dur);
        if (tb > 0 && tb < 0.6) {
          const bp = tb / 0.6;
          vB = 0.014 * Math.abs(Math.sin(Math.PI * bp * 2.4)) * Math.pow(1 - bp, 1.4);
        }
        return { ...base, w: base.w * k, h: base.h * k, u: base.u + du + base.w * (1 - k) / 2, v: base.v + dv + vB, rotationDeg: base.rotationDeg ?? 0 };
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

    /* ---- 底纹覆膜层（旗舰同款：确定性颗粒 / 暗角 / 顶暗） ---- */
    const grainC = document.createElement('canvas'); grainC.width = 160; grainC.height = 160;
    {
      const gg = grainC.getContext('2d');
      const img = gg.createImageData(160, 160);
      let gs = 0x51f3a7b9;
      for (let i = 0; i < img.data.length; i += 4) {
        gs = (gs * 1664525 + 1013904223) & 0x7fffffff;
        const v = 96 + Math.floor((gs / 0x7fffffff) * 96);
        img.data[i] = v; img.data[i + 1] = v; img.data[i + 2] = v; img.data[i + 3] = 255;
      }
      gg.putImageData(img, 0, 0);
    }
    const grainPattern = bctx.createPattern(grainC, 'repeat');
    const vignetteGrad = bctx.createRadialGradient(540, 930, 320, 540, 930, 1250);
    vignetteGrad.addColorStop(0, 'rgba(28,16,6,0)');
    vignetteGrad.addColorStop(0.55, 'rgba(28,16,6,0.06)');
    vignetteGrad.addColorStop(1, 'rgba(20,10,4,0.46)');
    const topGrad = bctx.createLinearGradient(0, 0, 0, 430);
    topGrad.addColorStop(0, 'rgba(24,14,6,0.38)');
    topGrad.addColorStop(1, 'rgba(24,14,6,0)');
    const FF = (weight, size) => `${weight} ${size}px "Baloo 2 Variable", "Nunito Variable", "Segoe UI", system-ui, sans-serif`;
    function containSize(tex, box) {
      const a = tex.width / tex.height;
      let w = box, h = box / a;
      if (h > box) { h = box; w = box * a; }
      return { w, h };
    }
    function drawCheck(g, x, y, s, alpha) {
      g.save();
      g.globalAlpha = alpha;
      g.strokeStyle = '#6d8a4c';
      g.lineWidth = 3.6;
      g.lineCap = 'round';
      g.lineJoin = 'round';
      g.beginPath();
      g.moveTo(x - s * 0.42, y + s * 0.02);
      g.lineTo(x - s * 0.10, y + s * 0.34);
      g.lineTo(x + s * 0.48, y - s * 0.34);
      g.stroke();
      g.restore();
    }

    /* ---- 字效原语（typo-demo.mjs 套件移植，作用面 = bctx） ---- */
    function strokeTextMain(text, cx, cy, font, fill, strokeW, alpha) {
      bctx.save(); bctx.globalAlpha = alpha;
      bctx.font = font; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
      bctx.lineJoin = 'round'; bctx.miterLimit = 2;
      bctx.shadowColor = 'rgba(0,0,0,0.45)'; bctx.shadowBlur = 14; bctx.shadowOffsetY = 3;
      bctx.lineWidth = strokeW; bctx.strokeStyle = '#171009';
      bctx.strokeText(text, cx, cy);
      bctx.shadowColor = 'transparent';
      bctx.fillStyle = fill; bctx.fillText(text, cx, cy);
      bctx.restore();
    }
    function wordsOf(text, font) {
      bctx.font = font;
      const parts = text.split(' ');
      const spaceW = bctx.measureText(' ').width;
      const ws = parts.map((w) => ({ w, width: bctx.measureText(w).width }));
      const total = ws.reduce((s, x) => s + x.width, 0) + spaceW * (ws.length - 1);
      return { ws, spaceW, total };
    }
    function drawWordLine(text, cx, cy, font, fillFn, strokeW, alpha, scaleFn, baseScale) {
      const { ws, spaceW, total } = wordsOf(text, font);
      let x = cx - total / 2;
      ws.forEach((word, i) => {
        const s = (scaleFn ? scaleFn(i) : 1) * (baseScale || 1);
        if (s > 0.02) {
          bctx.save();
          bctx.translate(x + word.width / 2, cy);
          bctx.scale(s, s);
          strokeTextMain(word.w, 0, 0, font, fillFn(i), strokeW, alpha);
          bctx.restore();
        }
        x += word.width + spaceW;
      });
    }

    // 运镜（v2 手感保留）：全程缓推 1.05 收尾；v4 作用于卡内房间图。
    // 基座抬到 1.01：794 宽卡窗下房间图恒有 ≥4px 裕量，不露卡底色缝。
    function zOf(t) {
      return 1.01 + 0.04 * easeInOut(clamp01(t / payload.total));
    }
    function cardRect(t) {
      const z = zOf(t);
      const dw = payload.card.w * z;
      const dh = dw * (H / W);
      const cx = payload.cardCx;
      const cy = payload.cardCy;
      return { z, dx: cx - dw / 2, dy: cy - dh / 2, dw, dh, k: dw / W };
    }

    /* ---- 贴纸托盘（整段复制旗舰 video-v4-assembly.mjs；卡窗固定 → 盒 x/w=卡矩形常量） ---- */
    function trayCell(i, t) {
      const TR = payload.tray;
      const x0 = payload.card.x, w0 = payload.card.w;
      const gridX = x0 + (w0 - TR.gridW) / 2;
      const slot = i % payload.pageSize;
      const page = Math.floor(i / payload.pageSize);
      const count = Math.min(payload.pageSize, payload.items.length - page * payload.pageSize);
      if (count <= TR.cols) {
        // 页内件数 ≤ 列数 → 单排居中（与旗舰同规）
        const rowW = count * TR.cell + (count - 1) * TR.gapX;
        const x = gridX + (TR.gridW - rowW) / 2 + slot * (TR.cell + TR.gapX);
        const bandH = TR.rows * TR.cell + (TR.rows - 1) * TR.gapY;
        const y = TR.gridY + (bandH - TR.cell) / 2;
        return { x, y, cx: x + TR.cell / 2, cy: y + TR.cell / 2 };
      }
      const col = slot % TR.cols, row = Math.floor(slot / TR.cols);
      return {
        x: gridX + col * (TR.cell + TR.gapX),
        y: TR.gridY + row * (TR.cell + TR.gapY),
        cx: gridX + col * (TR.cell + TR.gapX) + TR.cell / 2,
        cy: TR.gridY + row * (TR.cell + TR.gapY) + TR.cell / 2,
      };
    }

    function drawTray(t, placed) {
      const TR = payload.tray;
      const x0 = payload.card.x, w0 = payload.card.w; // 与卡片同宽同轴（固定 794）
      const total = payload.items.length;
      const PAGE = payload.pageSize;
      const nPages = Math.ceil(total / PAGE);
      let page = 0;
      for (let k = 0; k < payload.flips.length; k++) if (t >= payload.flips[k]) page = k + 1;
      const flipDt = page > 0 ? t - payload.flips[page - 1] : -1;
      const flipping = flipDt >= 0 && flipDt < 0.26;
      // 底板
      bctx.save();
      roundRectPath(bctx, x0, TR.y, w0, TR.h, 22);
      bctx.shadowColor = 'rgba(38,22,9,0.38)';
      bctx.shadowBlur = 30;
      bctx.shadowOffsetY = 12;
      bctx.fillStyle = '#fdf9ee';
      bctx.fill();
      bctx.restore();
      bctx.save();
      roundRectPath(bctx, x0, TR.y, w0, TR.h, 22);
      bctx.clip();
      bctx.globalAlpha = 0.07;
      bctx.fillStyle = grainPattern;
      bctx.fillRect(x0, TR.y, w0, TR.h);
      bctx.globalAlpha = 1;
      const ig = bctx.createLinearGradient(0, TR.y, 0, TR.y + 30);
      ig.addColorStop(0, 'rgba(122,96,60,0.10)');
      ig.addColorStop(1, 'rgba(122,96,60,0)');
      bctx.fillStyle = ig;
      bctx.fillRect(x0, TR.y, w0, 30);
      bctx.save();
      bctx.setLineDash([12, 8]);
      bctx.strokeStyle = 'rgba(158,128,88,0.26)';
      bctx.lineWidth = 2;
      roundRectPath(bctx, x0 + 9, TR.y + 9, w0 - 18, TR.h - 18, 16);
      bctx.stroke();
      bctx.restore();
      bctx.restore();
      // header：右计数（落件 pop）
      let lastLand = -1;
      for (const it of payload.items) if (t >= it.start + it.dur) lastLand = Math.max(lastLand, it.start + it.dur);
      const pop = lastLand >= 0 ? 1 + 0.34 * Math.exp(-7 * (t - lastLand)) : 1;
      bctx.save();
      bctx.globalAlpha = clamp01((t - 0.15) / 0.5);
      bctx.textAlign = 'right';
      bctx.fillStyle = '#5a3f22';
      bctx.font = FF(800, Math.round(26 * pop));
      bctx.fillText(`${placed} / ${total}`, x0 + w0 - 42, TR.y + 19); // 右对齐点左移 16px 避右轨
      bctx.restore();
      // 单页 12 格（6×2，末页 ≤6 件单排居中）；翻页 = 全不透明整页滑动 + 托盘盒裁剪（无叠化鬼影）
      const drawPage = (pIdx, offX) => {
        bctx.save();
        roundRectPath(bctx, x0, TR.y, w0, TR.h, 22);
        bctx.clip();
        bctx.translate(offX, 0);
        for (let s = 0; s < PAGE; s++) {
          const idx = pIdx * PAGE + s;
          if (idx >= total) continue; // 超出总件数的槽位连格都不画
          const cell = trayCell(idx, t);
          bctx.save();
          roundRectPath(bctx, cell.x, cell.y, TR.cell, TR.cell, 14);
          bctx.fillStyle = 'rgb(255,253,247)';
          bctx.fill();
          bctx.setLineDash([5, 5]);
          bctx.strokeStyle = 'rgba(148,118,78,0.30)';
          bctx.lineWidth = 1.5;
          roundRectPath(bctx, cell.x + 0.8, cell.y + 0.8, TR.cell - 1.6, TR.cell - 1.6, 13.4);
          bctx.stroke();
          bctx.restore();
          const it = payload.items[idx];
          const land = it.start + it.dur;
          const used = t >= land;
          if (!used) {
            const th = thumbMap[it.id];
            bctx.save();
            bctx.shadowColor = 'rgba(80,54,24,0.22)';
            bctx.shadowBlur = 6;
            bctx.shadowOffsetY = 3;
            bctx.drawImage(th, cell.cx - th.width / 2, cell.cy - th.height / 2);
            bctx.restore();
          } else {
            drawCheck(bctx, cell.cx, cell.cy, 20, 1);
          }
          const age = t - land;
          if (age >= 0 && age < 0.34) {
            const q = age / 0.34;
            bctx.save();
            bctx.globalAlpha = 0.55 * (1 - q);
            bctx.strokeStyle = '#e8b957';
            bctx.lineWidth = 2.5;
            roundRectPath(bctx, cell.cx - 30 - 14 * q, cell.cy - 30 - 14 * q, 60 + 28 * q, 60 + 28 * q, 16 + 7 * q);
            bctx.stroke();
            bctx.restore();
          }
        }
        bctx.restore();
      };
      if (flipping) {
        const q = easeOutCubic(flipDt / 0.26);
        drawPage(page - 1, -w0 * 1.05 * q);
        drawPage(page, w0 * 1.05 * (1 - q));
      } else {
        drawPage(page, 0);
      }
      // footer：CTA（半透明白底条垫开虚线）+ 页点（上移离开虚线、非激活加深加描边）
      bctx.save();
      const footY = TR.y + TR.h - 22;
      const msg = t >= payload.ctaAt ? payload.ctaText : null;
      if (msg) {
        const fa = clamp01((t - payload.ctaAt) / 0.3);
        if (fa > 0.01) {
          bctx.globalAlpha = fa;
          bctx.font = FF(700, 34);
          const tw = bctx.measureText(msg).width;
          bctx.fillStyle = 'rgba(255,253,248,0.88)';
          roundRectPath(bctx, 540 - (tw + 36) / 2, TR.y + TR.h - 45, tw + 36, 42, 21);
          bctx.fill();
          bctx.fillStyle = '#4a3418';
          bctx.textAlign = 'center';
          bctx.textBaseline = 'middle';
          bctx.fillText(msg, 540, TR.y + TR.h - 23);
        }
      }
      bctx.globalAlpha = clamp01((t - 0.15) / 0.5);
      for (let k = 0; k < nPages; k++) {
        bctx.beginPath();
        bctx.arc(x0 + w0 - 102 + k * 17, footY, k === page ? 4.2 : 3.2, 0, Math.PI * 2);
        bctx.fillStyle = k === page ? '#c99a55' : 'rgba(133,100,62,0.85)';
        bctx.fill();
        bctx.lineWidth = 1.2;
        bctx.strokeStyle = k === page ? 'rgba(93,64,32,0.65)' : 'rgba(93,64,32,0.45)';
        bctx.stroke();
      }
      bctx.restore();
    }

    /* ---- 文字层（瘦身：钩子 / 揭晓标签；CTA 移入托盘 footer） ---- */
    function drawTextLayer(t) {
      // 02 hormozi_keyword 钩子：词级 spring pop（0.35s 起、0.09s 词距），关键词 "ZERO HANDS." 高亮
      const hIn = clamp01((t - 0.3) / 0.25);
      const hOut = 1 - clamp01((t - (payload.cap2At - 0.4)) / 0.35);
      const hA = hIn * hOut;
      if (hA > 0.01) {
        drawWordLine(payload.hookText, 540, payload.capY, '800 56px "Baloo 2 Variable"',
          (i) => (i === 2 || i === 3 ? '#F7C204' : '#ffffff'), 4, hA,
          (i) => {
            const p = clamp01((t - 0.35 - i * 0.09) / 0.18);
            return p === 0 ? 0 : 0.86 + 0.14 * easeOutBack(p);
          }, 1);
      }
      // 08 diecut_label 揭晓标签：cap2At pop，【P1】提前 2 帧（0.10s）弹入与钩子尾重叠，消无字空窗
      const dt = t - payload.cap2At + 0.1;
      if (dt >= 0) {
        const q = clamp01(dt / 0.24);
        const s = 0.7 + 0.3 * easeOutBack(q);
        const rot = -0.14 + 0.09 * q;
        bctx.save();
        bctx.globalAlpha = clamp01(dt / 0.12);
        bctx.translate(540, payload.capY);
        bctx.rotate(rot);
        bctx.scale(s, s);
        bctx.font = '700 46px "Baloo 2 Variable"';
        const tw = bctx.measureText(payload.labelText).width;
        const bw = tw + 56, bh = 88;
        bctx.shadowColor = 'rgba(0,0,0,0.30)'; bctx.shadowBlur = 18; bctx.shadowOffsetY = 8;
        roundRectPath(bctx, -bw / 2, -bh / 2, bw, bh, 26);
        bctx.fillStyle = '#ffffff'; bctx.fill();
        bctx.shadowColor = 'transparent';
        roundRectPath(bctx, -bw / 2 + 9, -bh / 2 + 9, bw - 18, bh - 18, 17);
        bctx.fillStyle = '#FFE9A6'; bctx.fill();
        bctx.setLineDash([7, 6]); bctx.lineWidth = 2; bctx.strokeStyle = 'rgba(93,74,48,0.45)';
        roundRectPath(bctx, -bw / 2 + 9, -bh / 2 + 9, bw - 18, bh - 18, 17); bctx.stroke();
        bctx.setLineDash([]);
        bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.fillText(payload.labelText, 0, 2);
        bctx.restore();
      }
    }

    function drawComposite(t, placed) {
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      bctx.clearRect(0, 0, 1080, 1920);
      // 1) 底纹（旗舰同款 showcase 模糊照片）+ 压暗 + 顶暗 + 暖光晕（呼吸，首尾同相）+ 颗粒 + 暗角
      bctx.drawImage(backdrop, 0, 0, 1080, 1920);
      bctx.fillStyle = 'rgba(58,38,18,0.13)';
      bctx.fillRect(0, 0, 1080, 1920);
      bctx.fillStyle = topGrad;
      bctx.fillRect(0, 0, 1080, 430);
      const breath = 0.5 + 0.5 * Math.sin(2 * Math.PI * (2 * t) / payload.total - Math.PI / 2);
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
      bctx.fillStyle = vignetteGrad;
      bctx.fillRect(0, 0, 1080, 1920);

      const C = payload.card;
      // 2) 固定白卡（卡窗不动；双层投影 = 旗舰工艺）
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 26);
      bctx.shadowColor = 'rgba(34,20,9,0.34)';
      bctx.shadowBlur = 104;
      bctx.shadowOffsetY = 52;
      bctx.fillStyle = 'rgba(255,253,248,0.02)';
      bctx.fill();
      bctx.restore();
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 26);
      bctx.shadowColor = 'rgba(34,20,9,0.55)';
      bctx.shadowBlur = 46;
      bctx.shadowOffsetY = 18;
      bctx.fillStyle = '#fffdf8';
      bctx.fill();
      bctx.restore();
      // 卡内房间图（运镜变换）
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 26); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      const cr = cardRect(t);
      bctx.drawImage(A, cr.dx, cr.dy, cr.dw, cr.dh);
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx, C.x + 1.25, C.y + 1.25, C.w - 2.5, C.h - 2.5, 25); bctx.stroke();

      // 3) 贴纸托盘（分页 + 勾进度） + 4) 文案层（钩子/揭晓标签，卡内）
      drawTray(t, placed);
      drawTextLayer(t);
    }

    window.__renderFrame = (t) => {
      const items = payload.items.filter((it) => t >= it.start).map((it) => itemState(it, t));
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      // 接触点软阴影（仅 billboard）：飞行中随高度收缩/变淡，落地 0.38s 内收没
      for (const st of items) {
        if (st.renderMode !== 'billboard') continue;
        const tau = t - st.start - st.dur;
        if (tau > 0.38) continue;
        let h01, alpha, scale;
        if (tau < 0) {
          const p = clamp01((t - st.start) / st.dur);
          h01 = 1 - p * p;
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
      const placed = payload.items.filter((it) => t >= it.start + it.dur).length;
      drawComposite(t, placed);
      return B.toDataURL('image/jpeg', 0.92);
    };

    // QA：物品当前时刻的合成空间（1080×1920）矩形中心
    window.__qaRect = (id, t) => {
      const it = payload.items.find((q) => q.id === id);
      if (!it || t < it.start) return null;
      const st = itemState(it, t);
      const cr = cardRect(t);
      if (st.renderMode === 'billboard') {
        const aspect = st.aspectPx > 0 ? st.aspectPx : 1;
        const h = st.wPx / aspect;
        return { cx: cr.dx + st.x * cr.k, cy: cr.dy + st.y * cr.k - (h * cr.k) / 2, w: st.wPx * cr.k, h: h * cr.k, mode: 'bb' };
      }
      const f = faces[st.faceId];
      const map = (u, v) => {
        const w0 = f.h[6] * u + f.h[7] * v + f.h[8];
        return { x: (f.h[0] * u + f.h[1] * v + f.h[2]) / w0, y: (f.h[3] * u + f.h[4] * v + f.h[5]) / w0 };
      };
      const corners = [[st.u, st.v], [st.u + st.w, st.v], [st.u + st.w, st.v + st.h], [st.u, st.v + st.h]].map(([u, v]) => map(u, v));
      const cx = (corners[0].x + corners[1].x + corners[2].x + corners[3].x) / 4;
      const cy = (corners[0].y + corners[1].y + corners[2].y + corners[3].y) / 4;
      const wT = Math.hypot(corners[1].x - corners[0].x, corners[1].y - corners[0].y);
      const wB = Math.hypot(corners[2].x - corners[3].x, corners[2].y - corners[3].y);
      const w = ((wT + wB) / 2) * cr.k;
      return { cx: cr.dx + cx * cr.k, cy: cr.dy + cy * cr.k, w, h: w, mode: 'decal' };
    };
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects, fontOk };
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
    child.stderr.on('data', (c) => { err += c; });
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

/* ==================== QA：合成坐标（1080×1920）→ ffmpeg 裁剪参数 ==================== */
function cropAt(cx, cy, cw, ch) {
  const x = Math.round(Math.max(0, Math.min(1080 - cw, cx - cw / 2)));
  const y = Math.round(Math.max(0, Math.min(1920 - ch, cy - ch / 2)));
  return `crop=${cw}:${ch}:${x}:${y}`;
}

/* ==================== 底纹预烘（旗舰同款：showcase.webp → blur14 + 压暗6% + 去饱和10%） ==================== */
const BACKDROP_PATH = path.join(OUT_DIR, 'backdrop.png');
function ensureBackdrop() {
  mkdirSync(OUT_DIR, { recursive: true });
  if (existsSync(BACKDROP_PATH) && !process.env.V4_REBUILD_BACKDROP) return BACKDROP_PATH;
  console.log('[backdrop] 预烘 1080×1920 底纹（showcase.webp → blur14 + 压暗6% + 去饱和10%）…');
  runFfmpeg([
    '-y', '-loglevel', 'error',
    '-i', path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'showcase.webp'),
    '-vf', 'scale=-2:1920:flags=lanczos,crop=1080:1920:1480:0,gblur=sigma=14,eq=brightness=-0.06:saturation=0.9',
    '-frames:v', '1',
    BACKDROP_PATH,
  ]);
  return BACKDROP_PATH;
}

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(FRAME_DIR, { recursive: true, force: true });
  mkdirSync(FRAME_DIR, { recursive: true });
  const t0 = Date.now();
  const backdropPath = ensureBackdrop();
  const backdropDataUrl = 'data:image/png;base64,' + readFileSync(backdropPath).toString('base64');
  freePort();
  console.log(`[plan] 片长 ${TOTAL.toFixed(2)}s @${FPS}fps | 波次 ${WAVE_STARTS.join(', ')} | 迟到者 ${COMIC_START.toFixed(2)}s 入场 / ${COMIC_LAND.toFixed(2)}s 落墙 | settle ${SETTLE_T.toFixed(2)}s | 标签 ${CAP2_T.toFixed(2)}s`);
  console.log(`[plan] 精修布局 ${LAYOUT.items.length} 件 × v2 波次序 | 卡 143,250 794×710 + 托盘 971+285（页 ${PAGE_SIZE}/翻 ${FLIPS.join('/')}s）| 字幕带 y${CAP_Y}`);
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
    const init = await page.evaluate(vsPageInit, { payload: PAYLOAD, backdrop: backdropDataUrl });
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件，Baloo=${init.fontOk ? 'yes' : 'NO(兜底)'}，片长 ${TOTAL.toFixed(2)}s @${FPS}fps`);
    if (jsErrors.length > 0) console.log(`[warn] 初始化期 console error ×${jsErrors.length}：${jsErrors[0]}`);

    const probeTimes = [
      [0.9, 'probe-1-early'],
      [2.2, 'probe-2-wave'],
      [COMIC_START + 0.5, 'probe-3-comic'],
      [CAP2_T + 0.6, 'probe-4-label'],
      [9.5, 'probe-7-tray-end'],
      [TOTAL - 0.3, 'probe-5-final'],
    ];
    if (process.env.V4_QUICK) {
      for (const [sec, name] of probeTimes) {
        const url = await page.evaluate((tt) => window.__renderFrame(tt), sec);
        writeFileSync(path.join(OUT_DIR, `quick-${name}.jpg`), Buffer.from(url.split(',')[1], 'base64'));
      }
      console.log('[quick] frames →', OUT_DIR);
      return;
    }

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
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav(PAYLOAD.items));
    writeFileSync(path.join(OUT_DIR, 'timeline.json'), JSON.stringify({
      fps: FPS, total: TOTAL, cap2At: CAP2_T, settleT: SETTLE_T,
      comicStart: COMIC_START, comicLand: COMIC_LAND,
      card: CARD, capY: CAP_Y, tray: TRAY, flips: FLIPS, ctaAt: CTA_AT, layout: path.basename(LAYOUT_PATH),
      items: PAYLOAD.items.map((it) => ({ id: it.id, assetId: it.assetId, kind: it.renderMode, start: Number(it.start.toFixed(3)), land: Number((it.start + it.dur).toFixed(3)) })),
    }, null, 2));

    // QA：迟到者飘降矩形（页面同源）+ 字效特写
    const comicT = COMIC_START + 0.42;
    const comicRect = await page.evaluate((t) => window.__qaRect('i18', t), comicT);
    console.log(`[qa] comic@${comicT.toFixed(2)}`, JSON.stringify(comicRect));
    const cc = comicRect || { cx: 540, cy: 500 };
    const qa = {
      probes: probeTimes,
      crops: [
        { t: Number(comicT.toFixed(3)), name: 'crop-comic', vf: cropAt(cc.cx, cc.cy, 460, 340) },
        { t: 1.5, name: 'crop-hook', vf: cropAt(540, CAP_Y, 940, 170) },
        { t: Number((CAP2_T + 0.6).toFixed(3)), name: 'crop-label', vf: cropAt(540, CAP_Y, 760, 220) },
        { t: 9.5, name: 'crop-tray', vf: 'crop=820:300:130:960', scale: 1.4 },
        { t: 9.5, name: 'crop-tray-lastpage', vf: 'crop=820:300:130:960', scale: 1.4 },
        { t: 9.5, name: 'crop-cta-dots', vf: 'crop=660:110:210:1158' },
      ],
      pixelTimes: [0.9, 3.0, 9.5],
    };
    writeFileSync(path.join(OUT_DIR, 'qa.json'), JSON.stringify({ qa, comicRect }, null, 2));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'rain-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    for (const [sec, name] of qa.probes) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    for (const c of qa.crops) {
      const sc = c.scale ?? 2;
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(c.t), '-i', outMp4, '-frames:v', '1', '-vf', c.vf + `,scale=iw*${sc}:-1`, path.join(OUT_DIR, `${c.name}.png`)]);
    }
    // hero 帧：迟到者飘降中段（挂墙半空、未被遮挡的窗口）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(comicT), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'rain-v4-hero.png')]);
    const vol = spawnSync('ffmpeg', ['-i', outMp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const vmax = /max_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const vmean = /mean_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    // 像素级 QA：卡片/托盘 bbox 左右缘差与卡底-托盘顶间隙（ffmpeg rawvideo + python 逐像素）
    const qaPy = path.join(ROOT, '.runtime', 'videos', 'qa_pixels.py');
    if (existsSync(qaPy)) {
      const pr = spawnSync('python', ['-I', qaPy, outMp4, ...qa.pixelTimes.map(String)], { encoding: 'utf8', windowsHide: true });
      if (pr.stdout && pr.stdout.trim()) console.log(`[qa-pixels]\n${pr.stdout.trim()}`);
      if (pr.status !== 0) console.log(`[qa-pixels] FAILED: ${(pr.stderr || '').slice(-400)}`);
    }
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}（${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(1)}s，${nFrames} 帧，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    console.log(`[audio] max_volume=${vmax ? vmax[1] : '?'} dB，mean_volume=${vmean ? vmean[1] : '?'} dB`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
