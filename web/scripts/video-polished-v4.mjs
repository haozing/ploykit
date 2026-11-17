#!/usr/bin/env node
/**
 * video-polished-v4.mjs —— TikTok 样片 v4（「54 Empty Slots」· 精修布局 + 字效套件 + 安全区构图）。
 *
 * 基座 = video-polished.mjs v2（落件物理感 / 音阶 ladder / loop 叠化全部保留），v4 三件套：
 *   1) 布局：30 件位姿全部取自 .runtime/layouts/room_shell_A-cozy-full.json（精修布局，
 *      按 assetId 对应取位姿——piece-19=遮阳伞、piece-20=野餐篮 manifest 标签互换已按
 *      assetId 修正；floor decal zBias 透传；billboard 深度键=着地点 y；decal UV 左下锚），
 *      落件顺序/节奏保留 v2 自己的编排（疏→密→疏余弦包络）。
 *   2) 字效（typo-demo 套件：Baloo 2 + Nunito，全部 system-ui 旧 pill 清除）：
 *      01 classic_outline 钩子 "restocking my tiny cabin"（卡内字幕带 y880）
 *      + 08 diecut_label 收尾 "it becomes a room."（提前 2 帧弹入）；
 *      文字瘦身：删署名行与旧 30 点进度条（由托盘承担计数/进度），CTA 移入托盘 footer。
 *   3) 安全区构图：白卡 794×710 @ y250 水平居中 540（x143，卡底 960）+ 底部贴纸托盘
 *      （y971 h285，6 列×2 行分页 cell115 gapX14 gapY8，盒 x/w 跟随卡片矩形=固定 794；
 *      dieCutWrap 白边缩略图 + 翻页全透明滑动 + swish + 页点 + 托盘计数，末页 ≤6 件单排居中），
 *      修下 1/3 空腔；底纹换旗舰同款 showcase 模糊照片（替代平色，消空腔）。
 *      运镜作用于卡内房间图变换（卡窗不动，房间图在卡内推近/漂移；基础放大 1.024
 *      保证漂移 ±7px 不露卡底色）；收尾标签 pill 提前 2 帧弹入与字幕尾重叠；
 *      卡内加极淡暖色内描边（白高柜右轮廓与卡缘分离）。
 *
 * 用法：node web/scripts/video-polished-v4.mjs
 * 产物：.runtime/videos/polished/polished-v4.mp4 + polished-v4-hero.png（+ frames/、probe-*、crop-*）
 *
 * 纪律：src/ 只读；原 video-polished.mjs 不动；vite 端口 5213；无外部资产。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // web/（vite 根）
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'polished');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5213;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`; // 复用现有宿主页（只读）
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_PATH = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');

/* ==================== 时间轴（与 v2 完全一致：节奏渐变 疏→密→疏） ==================== */
const FPS = 20;
const ITEM_START = 0.25;
const DUR = 0.52; // 单件下落时长（s）
const DROP_MARGIN = 170; // 入场起点在着地点上方的余量（设计 px）
const N = 30;
const GAPS = [];
for (let i = 0; i < N - 1; i++) {
  const m = 0.5 * (1 - Math.cos((2 * Math.PI * i) / (N - 1))); // 0→1→0 余弦包络
  GAPS.push(0.34 - 0.15 * m);
}
const STARTS = [];
for (let i = 0; i < N; i++) STARTS.push(i === 0 ? ITEM_START : STARTS[i - 1] + GAPS[i - 1]);
const LAST_LAND = STARTS[N - 1] + DUR;
const SWAP_AT = LAST_LAND + 0.45; // 揭晓标签时刻（chime 同拍）
const FADE_START = SWAP_AT + 1.55;
const FADE_DUR = 1.25;
const TOTAL = FADE_START + FADE_DUR + 0.12;

/* ==================== 贴纸托盘（整段复制旗舰系统 video-v4-assembly.mjs） ==================== */
const PAGE_SIZE = 12;
const TRAY = {
  // 盒 x/w 每帧跟随卡片矩形（polished 卡窗固定 → 盒固定 794 宽）；此处只存纵向与格网
  y: 971, h: 285, cols: 6, rows: 2, cell: 115, gapX: 14, gapY: 8,
  gridW: 6 * 115 + 5 * 14, // 760
  gridY: 997,
};
const FLIPS = [];
for (let k = 1; k * PAGE_SIZE < N; k++) FLIPS.push(Number((STARTS[k * PAGE_SIZE] - 0.3).toFixed(3))); // 页 k→k+1 翻页时刻

/* ==================== 精修布局（cozy-full）× v2 落件编排 ====================
 * 位姿全部来自 room_shell_A-cozy-full.json，按 assetId 对应取位姿（piece-19/20 标签互换坑
 * 由此修正）；落件顺序 = v2 编排（ORDER 逐项对应 STARTS[i]）。 */
const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const CANVAS = RAW_DOC.scene.scene.canvas; // { x, y } 设计画布（960×859）
const LAYOUT = JSON.parse(readFileSync(LAYOUT_PATH, 'utf8'));
const jsonByAsset = new Map(LAYOUT.items.map((o) => [o.assetId, o]));

// v2 落件顺序（[id, assetId]，地毯打底 → 墙边家具 → 居中小件 → 墙饰压轴 → 板件收尾）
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
  return {
    id: vid, assetId, ...base, start: STARTS[i], dur: DUR, order: i,
    pan: base.kind === 'bb' ? Math.max(-0.62, Math.min(0.62, (base.x - 500) / 700))
      : base.faceId === 'A' ? -0.3 : base.faceId === 'B' ? 0.3 : (base.u + base.w / 2 - 0.5) * 0.9,
  };
});

/* ==================== 安全区构图（统一标准：卡 794×710 @ y250 居中 540；运镜作用于卡内房间图） ==================== */
const CARD = { x: 143, y: 250, w: 794, h: 710 }; // 卡底 960；托盘 y971 起（间隙恒 ≥3px——卡窗固定不缩放）
const CARD_CX = CARD.x + CARD.w / 2; // 540
const CARD_CY = CARD.y + CARD.h / 2; // 605
const CAP_Y = 880; // 字幕带中心（卡内下部，与旗舰揭晓标签同轴）
const CTA_AT = SWAP_AT + 0.3; // 结尾 CTA 入托盘 footer 的时刻

const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  dur: DUR,
  dropMargin: DROP_MARGIN,
  swapAt: SWAP_AT,
  fadeStart: FADE_START,
  fadeDur: FADE_DUR,
  card: CARD,
  cardCx: CARD_CX,
  cardCy: CARD_CY,
  capY: CAP_Y,
  ctaAt: CTA_AT,
  tray: TRAY,
  pageSize: PAGE_SIZE,
  flips: FLIPS,
  hookText: 'restocking my tiny cabin',
  labelText: 'it becomes a room.',
  ctaText: 'make your own — link in bio',
  items: ITEMS.map(({ kind, pan, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', ...rest },
  ),
};

/* ==================== 程序化音效 v2（与 v2 完全一致，pan 随新位姿重算） ==================== */
function buildWav() {
  const SR = 44100;
  const NF = Math.ceil(TOTAL * SR);
  const L = new Float32Array(NF);
  const R = new Float32Array(NF);
  let seed = 12345;
  const noise = () => {
    seed = (seed * 1103515245 + 12345) & 0x7fffffff;
    return seed / 0x3fffffff - 1;
  };
  const white = new Float32Array(NF + 4);
  for (let i = 0; i < white.length; i++) white[i] = noise();

  const add = (t0, dur, pan, gain, fn) => {
    const s0 = Math.max(0, Math.floor(t0 * SR));
    const n = Math.min(Math.floor(dur * SR), NF - s0);
    if (n <= 0) return;
    const gl = gain * Math.sqrt(1 - pan);
    const gr = gain * Math.sqrt(1 + pan);
    for (let i = 0; i < n; i++) {
      const [l, r] = fn(i / SR, s0 + i);
      L[s0 + i] += l * gl;
      R[s0 + i] += r * gr;
    }
  };
  const landTimes = ITEMS.map((it) => it.start + DUR);

  // ① 氛围底：room tone（积分低通白噪）+ 软 pad（C3/G3/C4，带 0.11Hz 慢呼吸）
  let lp = 0;
  const padF = [[130.81, 0.0075], [196.0, 0.006], [261.63, 0.005]];
  const padPhase = padF.map(() => ({ p: 0, p2: 0 }));
  const bedOut = FADE_START + FADE_DUR;
  for (let i = 0; i < NF; i++) {
    const t = i / SR;
    lp += 0.045 * (white[i] - lp);
    let bed = lp * 2.4 * 0.02;
    for (let k = 0; k < padF.length; k++) {
      const f = padF[k][0], g = padF[k][1];
      padPhase[k].p += (2 * Math.PI * f) / SR;
      padPhase[k].p2 += (2 * Math.PI * (f + 0.7)) / SR;
      const lfo = 1 + 0.3 * Math.sin(2 * Math.PI * 0.11 * t + k * 2.1);
      const s = (Math.sin(padPhase[k].p) + Math.sin(padPhase[k].p2)) * 0.5;
      bed += s * g * lfo;
    }
    const atk = Math.min(1, t / 1.6);
    const rel = t > FADE_START ? Math.max(0, 1 - (t - FADE_START) / FADE_DUR) : 1;
    const b = bed * atk * rel;
    L[i] += b; R[i] += b;
  }

  // ② 落件（每张：五声音阶啵 + lp 噪声 click + thump；gain 0.30 恒定，无强弱拍）
  //    音高 = PENT[i%5]+八度封顶%2 半音域映射（300~1200Hz 两八度循环，禁线性 Hz 阶梯/随机失谐）；
  //    扫频 = 软起振回落（禁上扬 chirp）；相位一律累积（禁 sin(2πf(t)·tt) 写法）
  const PENT = [0, 3, 5, 7, 10];
  landTimes.forEach((t0, i) => {
    const f0 = 300 * Math.pow(2, (PENT[i % 5] + 12 * (Math.floor(i / 5) % 2)) / 12);
    const pan = ITEMS[i].pan;
    let ph = 0;
    add(t0, 0.16, pan, 0.30, (tt) => {
      const f = f0 * (1 + 0.25 * Math.exp(-tt * 30));
      ph += (2 * Math.PI * f) / SR;
      const env = Math.min(1, tt / 0.003) * Math.exp(-tt * 24);
      const s = (Math.sin(ph) + Math.sin(2 * ph) * 0.15) * env;
      return [s, s];
    });
    // 噪声 click：白噪过 lp0.5（禁全频直出），gain ≤ 主音 0.5 倍
    let lpC = 0;
    add(t0, 0.05, pan, 0.12, (tt, gi) => {
      lpC += 0.5 * (white[gi] - lpC);
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.001);
      return [lpC * env, lpC * env];
    });
    // thump：92→50Hz 下滑（相位累积）
    let phT = 0;
    add(t0, 0.09, 0, 0.15, (tt) => {
      const f = Math.max(50, 92 - (42 * tt) / 0.09);
      phT += (2 * Math.PI * f) / SR;
      const env = Math.min(1, tt / 0.002) * Math.exp(-tt * 30);
      const s = Math.sin(phT) * env;
      return [s, s];
    });
  });

  // ②' 翻页 swish（托盘页 k→k+1：快速扫频噪声 + 纸张 snap，旗舰配方）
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

  // ③ 收尾 chime（揭晓标签同拍）：C5-G5-C6 + C7 shimmer + C4 垫
  [523.25, 783.99, 1046.5].forEach((f, k) => {
    add(SWAP_AT + k * 0.09, 1.4, 0, 0.20, (tt) => {
      const env = Math.exp(-tt * 3.2) * Math.min(1, tt / 0.01);
      const ph = 2 * Math.PI * f * tt;
      const s = Math.sin(ph) * env + Math.sin(ph * 2) * env * 0.16;
      return [s, s];
    });
  });
  add(SWAP_AT + 0.27, 1.1, 0.1, 0.05, (tt) => {
    const env = Math.exp(-tt * 4.5) * Math.min(1, tt / 0.01);
    return [Math.sin(2 * Math.PI * 2093 * tt) * env, Math.sin(2 * Math.PI * 2093 * tt) * env];
  });
  add(SWAP_AT, 1.5, 0, 0.06, (tt) => {
    const env = Math.min(1, tt / 0.05) * Math.exp(-tt * 2.2);
    return [Math.sin(2 * Math.PI * 130.81 * tt) * env, Math.sin(2 * Math.PI * 130.81 * tt) * env];
  });

  // master：峰值归一 → 软限幅 → 0.62（≈-4.2dB 峰值）
  let peak = 1e-9;
  for (let i = 0; i < NF; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(R[i]));
  const k = 0.62 / peak;
  const fade = Math.floor(0.3 * SR);
  const fadeI = Math.floor(0.12 * SR);
  for (let i = 0; i < NF; i++) {
    let g = 1;
    if (i > NF - fade) g = (NF - i) / fade;
    if (i < fadeI) g *= i / fadeI;
    L[i] = Math.tanh(L[i] * k) * g;
    R[i] = Math.tanh(R[i] * k) * g;
  }
  const bytesPerSample = 2;
  const dataSize = NF * 2 * bytesPerSample;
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
  for (let i = 0; i < NF; i++) {
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(L[i] * 32767))), 44 + i * 4);
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(R[i] * 32767))), 44 + i * 4 + 2);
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
    // 品牌字体（typo-demo 套件）：Baloo 2 Variable + Nunito Variable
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
    const E = document.createElement('canvas'); E.width = W; E.height = H; // 空房间（结尾叠化目标）
    {
      const ectx = E.getContext('2d');
      const docE = { schemaVersion: 4, scene: { ...scene0, items: [] } };
      const scE = loadScene(docE);
      const resE = runPipeline({ scene: scE, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: scE });
      const EX = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };
      ectx.setTransform(1, 0, 0, 1, 0, 0);
      ectx.clearRect(0, 0, W, H);
      R.drawFrame(ectx, resE.render, faces, scE, EX, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
    }
    const B = document.createElement('canvas'); B.width = 1080; B.height = 1920;
    const bctx = B.getContext('2d');
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };
    const clamp01 = (t) => Math.max(0, Math.min(1, t));
    const easeOutCubic = (t) => 1 - Math.pow(1 - t, 3);
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };
    const pulse = (tau, d, dec) => (tau <= 0 || tau >= d) ? 0 : Math.sin((Math.PI * tau) / d) * Math.exp(-dec * tau);

    // 单件动画态（v2 物理原样保留；位姿已是精修布局）
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      const p = clamp01((t - it.start) / payload.dur);
      const tau = t - it.start - payload.dur;
      if (base.renderMode === 'billboard') {
        const drop = base.y + payload.dropMargin;
        const fallOff = drop * (1 - p * p);
        const speedN = clamp01((2 * p * drop) / payload.dur / 2800);
        const s0 = Math.min(0.09, 0.085 * (2 * drop) / payload.dur / 2800);
        let sy, sx, rot;
        if (tau < 0) {
          sy = 1 + s0 * p * p;
          sx = 1 - 0.5 * s0 * p * p;
          rot = (base.rotationDeg ?? 0) * (1 - p * p);
        } else {
          const p1 = pulse(tau, 0.12, 5);
          const p2 = pulse(tau - 0.13, 0.18, 8);
          sy = 1 + s0 * Math.exp(-16 * tau) - 0.10 * p1 + 0.035 * p2;
          sx = 1 - 0.5 * s0 * Math.exp(-16 * tau) + 0.052 * p1 - 0.018 * p2;
          rot = 0;
        }
        const gyNow = base.y - fallOff;
        const yv = Math.max(0, gyNow);
        return {
          ...base, gy: base.y,
          wPx: base.wPx * sx, aspectPx: (base.aspectPx * sx) / sy,
          y: yv, liftPx: yv - gyNow, rotationDeg: rot,
        };
      }
      const pe = easeOutBack(p);
      const k = 0.05 + 0.95 * pe;
      const p1 = pulse(tau, 0.12, 5);
      const p2 = pulse(tau - 0.13, 0.18, 8);
      const sy = 1 - 0.07 * p1 + 0.025 * p2;
      const sx = 1 + 0.040 * p1 - 0.014 * p2;
      return {
        ...base,
        w: base.w * k * sx, h: base.h * k * sy,
        u: base.u + base.w * (1 - pe) / 2, v: base.v + base.h * (1 - pe) / 2,
        rotationDeg: (base.rotationDeg ?? 0) * (1 - p),
      };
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

    /* ---- 字效原语（typo-demo.mjs 套件原样移植，作用面 = bctx） ---- */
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

    // 相机（v2 手感保留）：0.7s 落定微推 → 全片缓推至 1.055 → chime overshoot →
    // 结尾叠化期回拉（=首帧缩放，loop 缝合）。v4 作用于卡内房间图。
    // 【统一标准】基础放大抬到 1.024：卡缩至 794×710 后房间图最小裕量 ±9.5px，盖住漂移 ±7px 不露卡底色。
    const Z_FIRST = 1.024 + 0.008; // 首帧 z（settle 峰）＝叠化回拉目标（loop 缝合）
    function zOf(t) {
      const settle = 0.008 * (1 - easeOutCubic(clamp01(t / 0.7)));
      const push = 0.031 * clamp01(t / payload.swapAt);
      let z = 1.024 + settle + push;
      const bt = (t - payload.swapAt) / 0.55;
      if (bt > 0 && bt < 1) z += 0.02 * Math.sin(Math.PI * bt);
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      // 回拉目标 = 首帧 z（1.024 基座 + 0.008 settle）——loop 缝合逐位对齐
      if (fp > 0) z = Z_FIRST + (z - Z_FIRST) * (1 - fp);
      return z;
    }
    function driftOf(t) {
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      const k = 1 - fp;
      return { dx: 7.0 * Math.sin((Math.PI * t) / payload.total) * k, dy: 3.0 * Math.sin((2 * Math.PI * t) / payload.total) * k };
    }
    // 卡内房间图变换（卡窗固定；z/drift 施加于房间图）
    function cardRect(t) {
      const z = zOf(t);
      const dw = payload.card.w * z;
      const dh = dw * (H / W);
      const dr = driftOf(t);
      const cx = payload.cardCx + dr.dx;
      const cy = payload.cardCy + dr.dy;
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

    function drawTray(t, placed, fp) {
      const TR = payload.tray;
      const x0 = payload.card.x, w0 = payload.card.w; // 与卡片同宽同轴（固定 794）
      const total = payload.items.length;
      const PAGE = payload.pageSize;
      const nPages = Math.ceil(total / PAGE);
      let page = 0;
      for (let k = 0; k < payload.flips.length; k++) if (t >= payload.flips[k]) page = k + 1;
      if (fp > 0) page = 0; // 叠化回空房：托盘同步回第 1 页（首末帧同构图）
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
      bctx.globalAlpha = clamp01((t - 0.15) / 0.5) * (1 - fp);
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
            if (fp > 0.01) {
              const th = thumbMap[it.id];
              bctx.save();
              bctx.globalAlpha = fp;
              bctx.drawImage(th, cell.cx - th.width / 2, cell.cy - th.height / 2);
              bctx.restore();
            }
            if (1 - fp > 0.01) drawCheck(bctx, cell.cx, cell.cy, 20, 1 - fp);
          }
          const age = t - land;
          if (age >= 0 && age < 0.34) {
            const q = age / 0.34;
            bctx.save();
            bctx.globalAlpha = 0.55 * (1 - q) * (1 - fp);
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
        const fa = clamp01((t - payload.ctaAt) / 0.3) * (1 - fp);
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
      bctx.globalAlpha = clamp01((t - 0.15) / 0.5) * (1 - fp);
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

    /* ---- 文字层（瘦身原则：钩子 / 揭晓标签；计数与 CTA 移入托盘） ---- */
    function drawTextLayer(t, placed, fp) {
      const outA = 1 - fp;
      // 01 classic_outline 钩子：0.15s 淡入下落 14px，swapAt 前 0.3s 收
      const hIn = clamp01((t - 0.15) / 0.24);
      const hOut = t < payload.swapAt ? 1 - clamp01((t - (payload.swapAt - 0.3)) / 0.3) : 0;
      const hA = hIn * hOut * outA;
      if (hA > 0.01) {
        strokeTextMain(payload.hookText, 540, payload.capY + (1 - easeOutCubic(hIn)) * 14,
          '900 56px "Nunito Variable"', '#ffffff', 5, hA);
      }
      // 08 diecut_label 揭晓标签：swapAt pop，【P2】提前 2 帧（0.10s）弹入与字幕尾重叠，消换场空窗
      const dt = t - payload.swapAt + 0.1;
      if (dt >= 0 && outA > 0.01) {
        const q = clamp01(dt / 0.24);
        const s = 0.7 + 0.3 * easeOutBack(q);
        const rot = -0.14 + 0.09 * q;
        bctx.save();
        bctx.globalAlpha = clamp01(dt / 0.12) * outA;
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
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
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
      // 卡内房间图（运镜变换；结尾叠化空房打底）+【P1】极淡暖色内描边（白高柜右轮廓与卡缘分离，最轻方案）
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 26); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      const cr = cardRect(t);
      if (fp > 0) bctx.drawImage(E, cr.dx, cr.dy, cr.dw, cr.dh);
      bctx.globalAlpha = 1 - fp;
      bctx.drawImage(A, cr.dx, cr.dy, cr.dw, cr.dh);
      bctx.globalAlpha = 1;
      roundRectPath(bctx, C.x + 7, C.y + 7, C.w - 14, C.h - 14, 22);
      bctx.strokeStyle = 'rgba(191,146,92,0.15)';
      bctx.lineWidth = 7;
      bctx.stroke();
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx, C.x + 1.25, C.y + 1.25, C.w - 2.5, C.h - 2.5, 25); bctx.stroke();

      // 3) 贴纸托盘（分页 + 勾进度） + 4) 文案层（钩子/揭晓标签，卡内）
      drawTray(t, placed, fp);
      drawTextLayer(t, placed, fp);
    }

    window.__renderFrame = (t) => {
      const states = payload.items.filter((it) => t >= it.start).map((it) => itemState(it, t));
      const doc = { schemaVersion: 4, scene: { ...scene0, items: states } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      // 接触点软阴影（仅 billboard）：飞行中随高度收缩/变淡，落地 0.38s 内收没
      for (const st of states) {
        if (st.renderMode !== 'billboard') continue;
        const tau = t - st.start - payload.dur;
        if (tau > 0.38) continue;
        const drop = st.gy + payload.dropMargin;
        let h01, alpha, scale;
        if (tau < 0) {
          const p = clamp01((t - st.start) / payload.dur);
          h01 = 1 - p * p;
          alpha = 0.45 * (1 - 0.55 * h01) * clamp01((t - st.start) / 0.10 + 0.55);
          scale = 1 + 1.0 * h01;
        } else {
          alpha = 0.45 * Math.exp(-tau * 8) * (1 + 0.25 * Math.exp(-tau * 6));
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
      const placed = payload.items.filter((it) => t >= it.start + payload.dur).length;
      drawComposite(t, placed);
      return B.toDataURL('image/jpeg', 0.92);
    };

    // QA：物品当前时刻的合成空间（1080×1920）矩形中心（与 __renderFrame 同一套变换）
    window.__qaRect = (id, t) => {
      const it = payload.items.find((q) => q.id === id);
      if (!it || t < it.start) return null;
      const st = itemState(it, t);
      const cr = cardRect(t);
      if (st.renderMode === 'billboard') {
        const aspect = st.aspectPx > 0 ? st.aspectPx : 1;
        const h = st.wPx / aspect;
        return {
          cx: cr.dx + st.x * cr.k,
          cy: cr.dy + st.y * cr.k - (h * cr.k) / 2,
          w: st.wPx * cr.k, h: h * cr.k, mode: 'bb',
        };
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

/* ==================== 进程基建（复用 print-walkthrough 模式） ==================== */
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
  console.log(`[plan] 片长 ${TOTAL.toFixed(2)}s @${FPS}fps | 首件 ${ITEM_START}s 入场 | 末件落地 ${LAST_LAND.toFixed(2)}s | 标签 ${SWAP_AT.toFixed(2)}s | 叠化 ${FADE_START.toFixed(2)}–${(FADE_START + FADE_DUR).toFixed(2)}s`);
  console.log(`[plan] 精修布局 ${LAYOUT.items.length} 件（${path.basename(LAYOUT_PATH)}）× v2 落件序 | 卡 143,250 794×710 + 托盘 971+285（页 ${PAGE_SIZE}/翻 ${FLIPS.join('/')}s）| 字幕带 y${CAP_Y}`);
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
      [0.45, 'probe-1-hook'],
      [2.3, 'probe-2-early'],
      [5.0, 'probe-3-mid'],
      [SWAP_AT + 0.3, 'probe-4-full'],
      [10.3, 'probe-7-tray-end'],
      [FADE_START + 0.7, 'probe-5-fade'],
      [TOTAL - 0.08, 'probe-6-end'],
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
      if ((f + 1) % 50 === 0) console.log(`  … ${f + 1}/${nFrames}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    }
    const errs = jsErrors.filter((e) => !/favicon/i.test(e));
    if (errs.length > 0) console.log(`[warn] 渲染期 console/pageerror ×${errs.length}（首条：${errs[0]}）`);

    console.log('[audio] 合成分层音效 WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());
    writeFileSync(path.join(OUT_DIR, 'timeline.json'), JSON.stringify({
      fps: FPS, total: TOTAL, swapAt: SWAP_AT, fadeStart: FADE_START, fadeEnd: FADE_START + FADE_DUR,
      card: CARD, capY: CAP_Y, tray: TRAY, flips: FLIPS, ctaAt: CTA_AT, layout: path.basename(LAYOUT_PATH),
      items: ITEMS.map((it) => ({ id: it.id, assetId: it.assetId, kind: it.kind, x: it.x, y: it.y, start: Number(it.start.toFixed(3)), land: Number((it.start + DUR).toFixed(3)) })),
    }, null, 2));

    // QA 裁剪清单：squash 特写（矩形来自页面同源 __qaRect）+ 字效/计数特写
    const sq1 = ITEMS.find((it) => it.id === 'i22');
    const sq2 = ITEMS.find((it) => it.id === 'i10');
    const rectSpecs = [
      { key: 'sq1', id: 'i22', t: sq1.start + DUR + 0.045 },
      { key: 'sq2', id: 'i10', t: sq2.start + DUR + 0.045 },
    ];
    const rects = await page.evaluate((specs) => specs.map((s) => ({ key: s.key, rect: window.__qaRect(s.id, s.t) })), rectSpecs);
    const rectOf = (key, fb) => (rects.find((x) => x.key === key) || {}).rect || fb;
    const r1 = rectOf('sq1', { cx: 540, cy: 700 }), r2 = rectOf('sq2', { cx: 540, cy: 700 });
    const qa = {
      probes: probeTimes,
      crops: [
        { t: Number((sq1.start + DUR + 0.045).toFixed(3)), name: 'crop-squash-i22', vf: cropAt(r1.cx, r1.cy - 20, 460, 340) },
        { t: Number((sq2.start + DUR + 0.045).toFixed(3)), name: 'crop-squash-i10', vf: cropAt(r2.cx, r2.cy - 20, 440, 320) },
        { t: 1.2, name: 'crop-hook', vf: cropAt(540, CAP_Y, 900, 150) },
        { t: Number((SWAP_AT + 0.5).toFixed(3)), name: 'crop-label', vf: cropAt(540, CAP_Y, 760, 220) },
        { t: Number((SWAP_AT + 0.5).toFixed(3)), name: 'crop-tray', vf: 'crop=820:300:130:960', scale: 1.4 },
        { t: 10.3, name: 'crop-tray-lastpage', vf: 'crop=820:300:130:960', scale: 1.4 },
        { t: 10.3, name: 'crop-cta-dots', vf: 'crop=660:110:210:1158' },
      ],
      pixelTimes: [1.0, 5.0, 10.3],
    };
    writeFileSync(path.join(OUT_DIR, 'qa.json'), JSON.stringify({ qa, rects }, null, 2));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'polished-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧 + 放大裁剪（供人工目检）
    for (const [sec, name] of qa.probes) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    for (const c of qa.crops) {
      const sc = c.scale ?? 2;
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(c.t), '-i', outMp4, '-frames:v', '1', '-vf', c.vf + `,scale=iw*${sc}:-1`, path.join(OUT_DIR, `${c.name}.png`)]);
    }
    const vol = spawnSync('ffmpeg', ['-i', outMp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const vmax = /max_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const vmean = /mean_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    // v4 hero 帧（揭晓标签最饱满时刻）+ loop 缝验证（首帧 vs 末帧 PSNR）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(SWAP_AT + 0.55), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'polished-v4-hero.png')]);
    const f1 = path.join(FRAME_DIR, 'frame_00001.jpg');
    const fN = path.join(FRAME_DIR, `frame_${String(nFrames).padStart(5, '0')}.jpg`);
    const ps = spawnSync('ffmpeg', ['-loglevel', 'info', '-i', f1, '-i', fN, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const pm = /average:([^\s]+)/.exec(ps.stderr || '');
    console.log(`[loop] 首末帧 PSNR = ${pm ? pm[1] : '?'} dB（inf=逐位无缝）`);
    // 像素级 QA：卡片/托盘 bbox 左右缘差与卡底-托盘顶间隙（ffmpeg rawvideo + python 逐像素）
    const qaPy = path.join(ROOT, '.runtime', 'videos', 'qa_pixels.py');
    if (existsSync(qaPy)) {
      const pr = spawnSync('python', ['-I', qaPy, outMp4, ...qa.pixelTimes.map(String)], { encoding: 'utf8', windowsHide: true });
      if (pr.stdout && pr.stdout.trim()) console.log(`[qa-pixels]\n${pr.stdout.trim()}`);
      if (pr.status !== 0) console.log(`[qa-pixels] FAILED: ${(pr.stderr || '').slice(-400)}`);
    }
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}`);
    console.log(`[done] ${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(2)}s，${nFrames} 帧 @${FPS}fps，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s`);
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
