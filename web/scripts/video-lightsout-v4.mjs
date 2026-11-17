#!/usr/bin/env node
/**
 * video-lightsout-v4.mjs —— TikTok 概念片④「最后一张，灯灭 Last Piece, Lights Off」v4。
 *
 * v4 相对 v2 的改动（v4 三件套：精修布局 + 字效套件 + TikTok 安全区构图；概念/动画/节奏全保留）：
 * ① 布局：30 件位姿全部改用精修布局 .runtime/layouts/room_shell_A-cozy-full.json
 *    （按 assetId 取位姿）；落件顺序 = JSON 序，仅重排末件——piece-23 柠檬树（夜灯意象）
 *    仍收尾，叙事「最后一件 = 安眠首选」不变。
 * ② 字效：抄自 typo-demo.mjs 套件（Baloo 2 + Nunito，FontFace 加载 +
 *    strokeTextMain/drawWordLine 原语），清除全部 system-ui 旧字幕：
 *    开场 01 classic_outline「last piece, lights off.」+ 收尾 09 editorial_minimal
 *    「goodnight, little room.」；底部署名移除。
 * ③ 统一构图（v4.1 修复轮）：白卡固定 794×710 @ (143,250)；底部贴纸托盘（整段移植旗舰
 *    video-v4-assembly 系统：y971 h285、6 列×2 行分页 cell115 gapX14、die-cut 白边缩略图、
 *    页点、翻页 swish、盒左右缘与卡片齐平）——建造进度勾逐格亮起，末件柠檬树落位后
 *    最后格才勾（倒数第二件勾完后托盘留最后一格未勾 = "last piece" 悬念）；末页 6 件
 *    ≤6 → 单排居中（泛化规则）。房间图 12px 内缩 + 12px 白纸 mat 压边（夜景只压内区，
 *    mat 恒白可测）。
 *
 * v4.1 修复（美学审计）：
 *   - P1 结尾字幕黄昏灰底读不到 → 等 night 推进更深再出字（CAP_T 14.1→14.5），
 *     且统一为开场同款粗描边组件（Nunito 900 62px + 5px #171009 描边）。
 *   - P1 两条字幕风格不一致 → 开场/收尾统一 strokeTextMain 同规格。
 *   - P2 月光束软化为锥形渐变（filter blur 9px）；萤火虫 4→8 只并拉开大小节奏（r 2.0–3.6）。
 *
 * 慢节奏：30 件按 JSON 序落位（间隔 0.34s），最后一件 = Lemon Tree Pot。
 *
 * 用法：node web/scripts/video-lightsout-v4.mjs（串行使用 vite :5214）
 * 产物：.runtime/videos/lightsout/lightsout-v4.mp4（+ frames/、probe-v4-*.png、audio.wav、hero 帧）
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
const VITE_PORT = 5214; // 本 agent 专用端口（下方 spawn 字符串用同一常量插值，两处一致）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_FILE = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');

/* ==================== 时间轴 ==================== */
const FPS = 18;
const ITEM_START = 1.2; // 第一件落位开始（s）
const STAGGER = 0.34; // 相邻两件间隔（s）
const DUR = 0.55; // 单件落下时长（s）
const DROP = 95; // 短下落行程（设计 px）
const LAST_LAND = ITEM_START + STAGGER * 29 + DUR; // 最后一件（Lemon Tree Pot）落地 ≈11.61s
const NIGHT_T = LAST_LAND + 1.6; // 静置后入夜 ≈13.2s
const NIGHT_DUR = 2.0; // 渐暗时长
const CAP_T = NIGHT_T + 1.3; // v4.1：收尾字幕等天色压得更深再出 ≈14.5s
const CAP_OUT_T = 15.5; // 收尾字幕缓淡出开始（片尾留渐隐）
const OPEN_T = 0.5; // 开场字幕浮现
const OPEN_OUT_T = 3.2; // 开场字幕淡出开始
const TOTAL = 16.0;

/* ==================== 精修布局（cozy-full）→ 装配表 ==================== */
// 位姿取自 room_shell_A-cozy-full.json（按 assetId 对应）；落件顺序 = JSON 序，
// 仅重排末件：piece-23 柠檬树作最后一件（夜灯意象）。
const LAYOUT = JSON.parse(readFileSync(LAYOUT_FILE, 'utf8'));
const POSE_BY_ASSET = new Map(LAYOUT.items.map((it) => [it.assetId, it]));
const LAST_ASSET = 'piece-23';
const ORDER_ASSETS = LAYOUT.items.map((it) => it.assetId).filter((a) => a !== LAST_ASSET).concat([LAST_ASSET]);
if (ORDER_ASSETS.length !== 30) throw new Error(`布局件数异常：${ORDER_ASSETS.length}`);
const ITEMS = ORDER_ASSETS.map((assetId, i) => {
  const pose = POSE_BY_ASSET.get(assetId);
  if (!pose) throw new Error(`布局缺 assetId ${assetId}`);
  const { id, ...rest } = pose;
  return { id: 'i' + assetId.slice(6), assetId, ...rest, start: ITEM_START + STAGGER * i, isLast: assetId === LAST_ASSET };
});
const LAST_ID = ITEMS.find((it) => it.assetId === LAST_ASSET).id;

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
// 夜景图层参数（canvas 坐标；窗玻璃矩形由 shell 实测：拱窗玻璃 ≈(182-276,213-357)，方窗 ≈(686-782,204-343)）
// v4：暖灯光斑/盆坐标跟随柠檬树新位（cozy-full: piece-23 @ x790 y645）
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
  // v4.1：萤火虫 4→8 只，r 2.0–3.6 拉开大小节奏
  fireflies: [
    { bx: 360, by: 600, ph: 0.4, f: 0.13, r: 2.4 },
    { bx: 505, by: 545, ph: 2.2, f: 0.1, r: 3.2 },
    { bx: 625, by: 660, ph: 4.1, f: 0.16, r: 2.0 },
    { bx: 438, by: 488, ph: 5.6, f: 0.08, r: 3.6 },
    { bx: 310, by: 500, ph: 1.3, f: 0.12, r: 2.2 },
    { bx: 560, by: 612, ph: 3.0, f: 0.14, r: 2.8 },
    { bx: 682, by: 522, ph: 0.9, f: 0.09, r: 2.1 },
    { bx: 395, by: 668, ph: 4.8, f: 0.15, r: 3.0 },
  ],
  lamp: { cx: 790, cy: 594, r: 345 }, // 柠檬树盆暖灯（呼吸 0.25Hz），跟随新位
  pot: { cx: 790, cy: 645 }, // pot 着地点
};
// v4.1 统一构图：白卡 794×710 @ (143,250) + 底部贴纸托盘（旗舰系统）
const CARD = { x: 143, y: 250, w: 794, h: Math.round(794 * (859 / 960) * 10) / 10 }; // 卡底 960.8
const TRAY = {
  y: 971, h: 285, cols: 6, rows: 2, cell: 115, gapX: 14, gapY: 8,
  gridW: 6 * 115 + 5 * 14, // 760
  gridY: 997,
};
const PAGE_SIZE = 12;
// 建造翻页（下页首件起飞前 0.3s）；无清场 → 无逆翻页，末页（6 件）单排居中
const FLIPS = [ITEMS[12].start - 0.3, ITEMS[24].start - 0.3].map((x) => Number(x.toFixed(3)));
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
  openT: OPEN_T,
  openOutT: OPEN_OUT_T,
  capOpen: 'last piece, lights off.',
  cap: 'goodnight, little room.',
  card: CARD,
  night: NIGHT,
  tray: TRAY,
  pageSize: PAGE_SIZE,
  flips: FLIPS,
  items: ITEMS.map(({ assetId, ...rest }) => ({ assetId, ...rest })),
};

/* ==================== 程序化音效：轻柔落件 thump + 远处雨声 + 一次远处闷雷 + 托盘翻页 swish ==================== */
function buildWav(landTimes, flips) {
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
  // 4) 托盘翻页 swish（建造两页，旗舰托盘系统随件）：轻扫频噪声，音量克制不抢雨床
  for (const f of flips || []) {
    let lp = 0;
    add(f, 0.26, 0, 0.16, (tt) => {
      const q = Math.min(1, tt / 0.26);
      const env = Math.pow(Math.sin(Math.PI * q), 1.3);
      const fc = 2400 - 1700 * q;
      const a = 1 - Math.exp((-2 * Math.PI * fc) / SR);
      lp += a * (noise() - lp);
      const s = (noise() - lp) * env;
      return [s, s];
    });
    add(f + 0.2, 0.06, 0, 0.1, (tt) => {
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * 300 * tt) * env, Math.sin(2 * Math.PI * 300 * tt) * env];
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
    // —— v4 字效套件字体（Baloo 2 展示字 + Nunito 正文，仓库内 @fontsource-variable） ——
    const fonts = [
      ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
      ['Nunito Variable', '/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2'],
    ];
    for (const [fam, url] of fonts) {
      const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
      await face.load(); document.fonts.add(face);
    }
    for (const spec of ['800 64px "Baloo 2 Variable"', '900 62px "Nunito Variable"', '600 50px "Nunito Variable"']) {
      await document.fonts.load(spec, 'Mm');
    }
    const [{ loadScene }, { deriveFaces }, { runPipeline }, T, R, P, D] = await Promise.all([
      import('/src/editor/constraints/serialize/scene.ts'),
      import('/src/editor/constraints/geometry/faces.ts'),
      import('/src/editor/constraints/pipeline/run.ts'),
      import('/src/editor/textures.ts'),
      import('/src/editor/renderer.ts'),
      import('/src/editor/project.ts'),
      import('/src/editor/diecut.ts'),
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
    // 托盘缩略图（旗舰工艺：dieCutWrap 白边烘焙）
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
    const easeInOut = (t) => t * t * (3 - 2 * t);

    // —— v4 字效原语（抄自 typo-demo.mjs，绑定合成画布） ——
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

    // 夜景奖励层（clip 在卡内；效果坐标经房间图变换映射）：暗层 → 窗户辉光 → 地板光池 → 月光束 → 星点 → 萤火虫 → 暖灯呼吸
    function drawNight(t, cam) {
      const na = easeInOut(clamp01((t - payload.nightT) / payload.nightDur));
      if (na <= 0) return;
      const na2 = clamp01((t - payload.nightT - 0.7) / 1.3);
      const { rx, ry, k2 } = cam;
      const C = payload.card;
      // v4.1：夜景只压房间图内区（12px 白纸 mat 恒白——QA 卡 bbox 可测 + 纸卡边框保持）
      bctx.save();
      roundRectPath(bctx, C.x + 12, C.y + 12, C.w - 24, C.h - 24, 22);
      bctx.clip();
      // ① 深蓝暗层（上限 0.72：暗部保留房间轮廓；覆盖整卡=夜景模型）
      bctx.globalAlpha = 0.72 * na;
      bctx.fillStyle = '#0e1a33';
      bctx.fillRect(C.x, C.y, C.w, C.h);
      if (na2 > 0) {
        bctx.globalCompositeOperation = 'screen';
        // ② 窗玻璃冷月光辉光
        for (const wd of payload.night.windows) {
          const gx = rx + wd.cx * k2, gy = ry + wd.cy * k2, gr = wd.r * k2;
          const grad = bctx.createRadialGradient(gx, gy, 0, gx, gy, gr);
          grad.addColorStop(0, 'rgba(172,200,255,' + 0.3 * na2 + ')');
          grad.addColorStop(0.55, 'rgba(150,185,245,' + 0.13 * na2 + ')');
          grad.addColorStop(1, 'rgba(140,180,240,0)');
          bctx.fillStyle = grad;
          bctx.fillRect(gx - gr, gy - gr, gr * 2, gr * 2);
        }
        // ③ 窗下地板光池（椭圆感：径向渐变 + 竖向压缩）
        for (const pd of payload.night.pools) {
          const gx = rx + pd.cx * k2, gy = ry + pd.cy * k2, gr = pd.rx * k2;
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
        // ④ 方窗斜向月光束（v4.1：锥形多边形 + 线性淡出 + filter blur 软化边缘）
        const b = payload.night.beam;
        const bg = bctx.createLinearGradient(0, ry + b.y1 * k2, 0, ry + b.y3 * k2);
        bg.addColorStop(0, 'rgba(158,190,252,' + 0.12 * na2 + ')');
        bg.addColorStop(1, 'rgba(150,185,248,0)');
        bctx.save();
        bctx.filter = 'blur(9px)';
        bctx.fillStyle = bg;
        bctx.beginPath();
        bctx.moveTo(rx + b.x1 * k2, ry + b.y1 * k2);
        bctx.lineTo(rx + b.x2 * k2, ry + b.y2 * k2);
        bctx.lineTo(rx + b.x3 * k2, ry + b.y3 * k2);
        bctx.lineTo(rx + b.x4 * k2, ry + b.y4 * k2);
        bctx.closePath();
        bctx.fill();
        bctx.restore();
        // ⑤ 玻璃内星点闪烁
        for (const st of payload.night.stars) {
          const tw = 0.55 + 0.45 * Math.sin(2 * Math.PI * st.f * t + st.ph);
          const sx = rx + st.x * k2, sy = ry + st.y * k2;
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
        // ⑥ 萤火虫（v4.1：8 只 + r 2.0–3.6 大小节奏；暖黄光点缓慢漂浮 + 明暗脉动）
        for (const ff of payload.night.fireflies) {
          const fx = ff.bx + 28 * Math.sin(2 * Math.PI * ff.f * t + ff.ph) + 12 * Math.sin(2 * Math.PI * ff.f * 0.61 * t + ff.ph * 2.3);
          const fy = ff.by + 20 * Math.sin(2 * Math.PI * ff.f * 0.83 * t + ff.ph * 1.7);
          const glow = 0.45 + 0.4 * Math.sin(2 * Math.PI * ff.f * 2.2 * t + ff.ph);
          const px2 = rx + fx * k2, py2 = ry + fy * k2;
          const hr = 11 * k2 * 1.7 * (ff.r / 2.8);
          const halo = bctx.createRadialGradient(px2, py2, 0, px2, py2, hr);
          halo.addColorStop(0, 'rgba(255,214,122,' + 0.42 * glow * na2 + ')');
          halo.addColorStop(1, 'rgba(255,200,100,0)');
          bctx.fillStyle = halo;
          bctx.fillRect(px2 - hr, py2 - hr, hr * 2, hr * 2);
          bctx.globalAlpha = glow * na2;
          bctx.fillStyle = '#ffd678';
          bctx.beginPath();
          bctx.arc(px2, py2, ff.r * k2 * 1.5, 0, Math.PI * 2);
          bctx.fill();
          bctx.globalAlpha = 1;
        }
        // ⑦ 柠檬树盆暖灯（0.25Hz 呼吸）
        const breathe = 0.82 + 0.18 * Math.sin(2 * Math.PI * 0.25 * (t - payload.nightT));
        const gx = rx + payload.night.lamp.cx * k2, gy = ry + payload.night.lamp.cy * k2;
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

    /* ---- 底部贴纸托盘（整段移植旗舰 video-v4-assembly；盒 x/w 跟随卡片矩形） ---- */
    function cardRect() {
      const C = payload.card;
      return { dx: C.x, dy: C.y, dw: C.w, dh: C.h };
    }
    function trayCell(idx) {
      const TR = payload.tray;
      const cr = cardRect();
      const gridX = cr.dx + (cr.dw - TR.gridW) / 2;
      const page = Math.floor(idx / payload.pageSize);
      const slot = idx % payload.pageSize;
      const total = payload.items.length;
      const n = Math.min(payload.pageSize, total - page * payload.pageSize);
      const bandH = TR.rows * TR.cell + (TR.rows - 1) * TR.gapY;
      if (n <= TR.cols) {
        // 泛化规则：末页件数 ≤ 列数 → 单排居中
        const rowW = n * TR.cell + (n - 1) * TR.gapX;
        const x = gridX + (TR.gridW - rowW) / 2 + slot * (TR.cell + TR.gapX);
        const y = TR.gridY + (bandH - TR.cell) / 2;
        return { x, y, cx: x + TR.cell / 2, cy: y + TR.cell / 2 };
      }
      const col = slot % TR.cols, row = Math.floor(slot / TR.cols);
      const x = gridX + col * (TR.cell + TR.gapX);
      const y = TR.gridY + row * (TR.cell + TR.gapY);
      return { x, y, cx: x + TR.cell / 2, cy: y + TR.cell / 2 };
    }
    function drawCheck(g, x, y, s, alpha) {
      if (alpha <= 0.01) return;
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
    function drawTray(t, placed) {
      const TR = payload.tray;
      const cr = cardRect();
      const x0 = cr.dx, w0 = cr.dw; // 与卡片同宽同轴（左右缘齐平）
      const total = payload.items.length;
      const PAGE = payload.pageSize;
      const nPages = Math.ceil(total / PAGE);
      let page = 0, flipRef = -1;
      for (let k = 0; k < payload.flips.length; k++) if (t >= payload.flips[k]) { page = k + 1; flipRef = payload.flips[k]; }
      const flipping = flipRef >= 0 && t - flipRef < 0.26;
      // 底板（纯 #fdf9ee，QA 阈值可测）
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
      bctx.save();
      bctx.setLineDash([12, 8]);
      bctx.strokeStyle = 'rgba(158,128,88,0.26)';
      bctx.lineWidth = 2;
      roundRectPath(bctx, x0 + 9, TR.y + 9, w0 - 18, TR.h - 18, 16);
      bctx.stroke();
      bctx.restore();
      bctx.restore();
      // header：右上计数（落件 pop）
      let lastLand = -1;
      for (const it of payload.items) {
        const L = it.start + payload.dur;
        if (t >= L && L > lastLand) lastLand = L;
      }
      const pop = lastLand >= 0 ? 1 + 0.34 * Math.exp(-7 * (t - lastLand)) : 1;
      bctx.save();
      bctx.globalAlpha = 0.92;
      bctx.textAlign = 'right';
      bctx.fillStyle = '#5a3f22';
      bctx.font = '800 ' + Math.round(26 * pop) + 'px "Nunito Variable"';
      bctx.fillText(placed + ' / ' + total, x0 + w0 - 26, TR.y + 19);
      bctx.restore();
      // 单页格网：建造进度勾逐格亮起；末件（柠檬树）落位后最后格才勾 = 悬念承接
      const drawPage = (pIdx, offX, alpha) => {
        const n = Math.min(PAGE, total - pIdx * PAGE);
        bctx.save();
        bctx.translate(offX, 0);
        bctx.globalAlpha = alpha;
        for (let s = 0; s < n; s++) {
          const idx = pIdx * PAGE + s;
          const cell = trayCell(idx);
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
          const land = it.start + payload.dur;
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
            drawCheck(bctx, cell.cx, cell.cy, 20, alpha);
          }
          const age = t - land;
          if (age >= 0 && age < 0.34) {
            const q = age / 0.34;
            bctx.save();
            bctx.globalAlpha = 0.55 * (1 - q) * alpha;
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
        const q = easeOutCubic((t - flipRef) / 0.26);
        drawPage(page - 1, -380 * q, 1 - q);
        drawPage(page, 380 * (1 - q), q);
      } else {
        drawPage(page, 0, 1);
      }
      // footer：页点
      bctx.save();
      bctx.globalAlpha = 0.72;
      for (let k = 0; k < nPages; k++) {
        bctx.beginPath();
        bctx.arc(x0 + w0 - 102 + k * 17, TR.y + TR.h - 16, 3.4, 0, Math.PI * 2);
        bctx.fillStyle = k === page ? '#c99a55' : 'rgba(154,122,80,0.35)';
        bctx.fill();
      }
      bctx.restore();
    }

    function drawComposite(t) {
      const CW = 1080, CH = 1920;
      const C = payload.card;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, CW, CH);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, CW, CH);
      // v4.1：卡固定（794×710），房间图在卡内随 z 轻推近（运镜参数不变：1.0→1.05）
      const z = 1.0 + 0.05 * easeInOut(clamp01(t / payload.total));
      const RW = C.w - 24, RH0 = RW * (H / W);
      const rw = RW * z, rh = RH0 * z;
      const cx = C.x + C.w / 2, cy = C.y + C.h / 2;
      const rx = cx - rw / 2, ry = cy - rh / 2;
      bctx.save();
      bctx.shadowColor = 'rgba(93,74,48,0.20)';
      bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 30);
      bctx.fillStyle = '#fffdf8'; bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 30); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(A, rx, ry, rw, rh);
      // 12px 白纸 mat 压边（三片统一；夜景只压内区，mat 恒白）
      bctx.fillStyle = '#fffdf8';
      bctx.fillRect(C.x, C.y, C.w, 12);
      bctx.fillRect(C.x, C.y + C.h - 12, C.w, 12);
      bctx.fillRect(C.x, C.y + 12, 12, C.h - 24);
      bctx.fillRect(C.x + C.w - 12, C.y + 12, 12, C.h - 24);
      bctx.restore();
      // v4.1：去 2.5px 描边（QA 卡白阈值直测卡缘；alpha 0.16 视觉贡献可忽略）
      bctx.restore();
      // 托盘：建造进度勾（末件悬念：柠檬树落位前最后格保持未勾）
      const placed = payload.items.filter((it) => t >= it.start + payload.dur).length;
      drawTray(t, placed);
      // 夜景（clip 在房间图内区，效果坐标经房间图变换）
      const na = drawNight(t, { rx, ry, k2: rw / W });
      // 字幕层（v4.1：开场/收尾统一 01 classic_outline 粗描边组件，y≈895 卡内下部）
      if (t >= payload.openT) {
        const a = clamp01((t - payload.openT) / 0.5) * (1 - clamp01((t - payload.openOutT) / 0.6));
        const dy = (1 - easeOutCubic(clamp01((t - payload.openT) / 0.24))) * 14;
        if (a > 0.01) strokeTextMain(payload.capOpen, 540, 895 + dy, '900 62px "Nunito Variable"', '#ffffff', 5, a);
      }
      if (t >= payload.capT) {
        const a = clamp01((t - payload.capT) / 0.8) * (1 - clamp01((t - payload.capOutT) / 0.8));
        const dy2 = (1 - easeOutCubic(clamp01((t - payload.capT) / 0.3))) * 10;
        if (a > 0.01) strokeTextMain(payload.cap, 540, 895 + dy2, '900 62px "Nunito Variable"', '#ffffff', 5, a);
      }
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
    console.log(`[init] 末件：${LAST_ID}（${LAST_ASSET}）@ t=${(ITEM_START + STAGGER * 29).toFixed(2)}s`);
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

    console.log('[audio] 合成轻落件 + 远雨 + 闷雷 + 托盘翻页 swish WAV…');
    const landTimes = PAYLOAD.items.map((it) => it.start + DUR);
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav(landTimes, FLIPS));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'lightsout-v4.mp4');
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
      [3.0, 'probe-v4-1-early'],
      [11.0, 'probe-v4-2-suspense'],
      [12.4, 'probe-v4-3-last-rest'],
      [14.9, 'probe-v4-4-night'],
      [15.8, 'probe-v4-5-cap-fade'],
    ]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 夜景细节放大：左窗月光+星点 / 暖灯区（柠檬树新位右墙 x790）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '14.9', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=560:420:60:320,scale=840:630:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-arch-moon.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '14.9', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=440:480:590:620,scale=660:720:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-lamp.png')]);
    // v4.1 托盘/字幕放大：建造勾 / 末件悬念格 / 全勾 / 统一粗描边字幕
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '6.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=830:300:125:965,scale=1245:450:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-tray-build.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '11.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=830:300:125:965,scale=1245:450:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-tray-suspense.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '12.2', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=830:300:125:965,scale=1245:450:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-tray-full.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '1.8', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=900:170:90:800,scale=1350:255:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-cap-open.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '15.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=900:170:90:800,scale=1350:255:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-cap-end.png')]);
    // hero 帧：夜景 + 月光 + 收尾字幕（最抓眼的一帧）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '15.0', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'lightsout-v4-hero.png')]);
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
