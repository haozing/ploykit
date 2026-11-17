#!/usr/bin/env node
/**
 * video-day-v4.mjs —— TikTok 概念片③「同一房间的一天 One Room, One Day」v4
 * （精修布局 + 字效套件 + 安全区构图）。
 *
 * 基座 = video-day.mjs v2（3s 建造 → 10s+ 色温时间流逝：清晨冷蓝→正午暖白→黄昏橙→
 * 夜晚深蓝+窗光斑/星光/长影子→结尾叠化回清晨无缝循环；鸟鸣/微风/蟋蟀全程序化），
 * v4 三件套：
 *   1) 布局：30 件位姿全部取自 .runtime/layouts/room_shell_A-cozy-full.json（按 assetId
 *      对应取位姿——piece-19=遮阳伞、piece-20=野餐篮 manifest 标签互换已按 assetId 修正；
 *      floor decal zBias 透传；billboard 深度键=着地点 y），落件顺序/节奏保留 v2 编排；
 *      黄昏长影子清单按 assetId 重锚到新位姿。
 *   2) 字效（typo-demo 套件，system-ui 旧 pill 清除）：09 editorial_minimal
 *      "one room. one day."（Nunito 600 极简白字+柔影）；时间戳改 Nunito 小字极简风
 *      （去 pill 盒，卡内左下角）；收尾揭晓标签省略（day 用循环缝），无 CTA——
 *      循环片只留画面元素（文字瘦身原则）。
 *   3) 安全区构图（v4.1 修复轮统一标准）：白卡固定 794×710 @ (143,250) 水平居中；
 *      底部贴纸托盘（整段复制旗舰 video-v4-assembly 系统：y971 h285、6 列×2 行分页
 *      cell115 gapX14、格网撑满、盒左右缘与卡片齐平、die-cut 白边缩略图烘焙、页点、
 *      翻页 swish）——建造时勾随落件亮起、清场时随退场复位（loop 缝逐位一致）；
 *      末页 6 件 ≤6 → 单排居中（泛化规则）。房间图 12px 内缩 + 12px 白纸 mat 压边。
 *
 * v4.1 修复（美学审计）：
 *   - P1 时段字幕浅底白字不可见 → 颜色随时段自适应（mul 亮度 ≥0.78 用深字+浅影，
 *     否则白字+深影）；时间格式统一 am/pm（9:30am / 12:00pm）。
 *   - P1 黄昏假影子落卡外读作污渍 → 删逐件假影子，改为贴合卡底边的宽椭圆软投影
 *     （大 blur 低 opacity，clip 卡内）。
 *   - P2 夜景暗部抬一档（mul/veil 上调）；loop 接缝双字幕改即时替换（窗口相接、无交叉淡）。
 *
 * 用法：node web/scripts/video-day-v4.mjs
 * 产物：.runtime/videos/day/day-v4.mp4 + day-v4-hero.png（+ frames/、probe-*、crop-*）
 *
 * 纪律：src/ 只读；原 video-day.mjs 不动；vite 端口 5214（本轮统一）；无外部资产。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // web/（vite 根）
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'day');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5214;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_PATH = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');

/* ==================== 时间轴（与 v2 完全一致） ==================== */
const FPS = 18;
const ITEM_START = 0.5;
const STAGGER = 0.1;
const DUR = 0.14;
const DROP = 90;
const BUILD_END = ITEM_START + STAGGER * 29 + DUR;
// 色温关键帧（multiply=色温/亮度主控；veil=色罩；glow=窗位光斑强度；glowRGB=光斑色；
// star=窗内星光/月色；shadow=黄昏长影子强度；stamp=时间戳）
const KEYS = [
  { t: 3.8, mul: [188, 203, 235], veil: [173, 196, 255, 0.10], glow: 0.0, glowRGB: [205, 216, 255], star: 0, shadow: 0, stamp: '6:12am' },
  { t: 6.4, mul: [243, 246, 253], veil: [255, 255, 255, 0.0], glow: 0.08, glowRGB: [255, 236, 190], star: 0, shadow: 0, stamp: '9:30am' },
  { t: 8.9, mul: [255, 251, 241], veil: [255, 242, 205, 0.07], glow: 0.15, glowRGB: [255, 220, 150], star: 0, shadow: 0.05, stamp: '12:00pm' },
  { t: 11.4, mul: [255, 193, 135], veil: [255, 138, 60, 0.13], glow: 0.30, glowRGB: [255, 182, 96], star: 0, shadow: 0.38, stamp: '6:45pm' },
  // v4.1：夜景暗部抬一档（mul 上调、veil 减淡）
  { t: 13.4, mul: [106, 116, 176], veil: [14, 20, 68, 0.32], glow: 0.85, glowRGB: [205, 216, 255], star: 1, shadow: 0, stamp: '11:02pm' },
];
const LOOP_FADE = 1.1;
const LOOP_HOLD = 0.15;
const TOTAL = 15.4;
const LF = TOTAL - LOOP_FADE - LOOP_HOLD;
// 窗位（画布坐标，房间壳固定，不随布局变）
const GLOW_SPOTS = [
  { x: 745, y: 285, r: 175 },
  { x: 230, y: 310, r: 160 },
];
const STAR_FIELDS = [
  { cx: 714, cy: 240, rx: 44, ry: 50 },
  { cx: 245, cy: 218, rx: 28, ry: 14 },
];
// v4.1：黄昏逐件假影子清单已删（改贴卡底边软投影）；字幕窗口相接、即时替换，杜绝双字幕同框
const STAMP_WINDOWS = [
  [0, 5.9], [5.9, 8.6], [8.6, 11.1], [11.1, 13.5], [13.5, LF],
];
const LOOP_STAMP = ['6:12am', LF, TOTAL + 1];
const OUT0 = LF + 0.05; // 结尾清场：逆建造序退场，0.022s/件 × 0.16s 收缩

/* ==================== 精修布局（cozy-full）× v2 落件编排 ==================== */
const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const LAYOUT = JSON.parse(readFileSync(LAYOUT_PATH, 'utf8'));
const jsonByAsset = new Map(LAYOUT.items.map((o) => [o.assetId, o]));

// v2 落件顺序（[id, assetId]）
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
    id: vid, assetId, ...base,
    start: ITEM_START + STAGGER * i,
    // v2 结尾清场：逆建造序退场（index 大者先撤）
    outStart: OUT0 + (29 - i) * 0.022,
    outEnd: OUT0 + (29 - i) * 0.022 + 0.16,
  };
});
const BUILD_END_CHECK = ITEM_START + STAGGER * 29 + DUR;

/* ==================== 统一构图（v4.1）：白卡 794×710 @ (143,250) + 底部贴纸托盘 ==================== */
const CARD = { x: 143, y: 250, w: 794, h: Math.round(794 * (859 / 960) * 10) / 10 }; // 710.8，卡底 960.8
const CAP_Y = 880; // 字幕带中心（卡内下部，随新卡几何等比上移）
const TRAY = {
  // 宽度跟随卡片矩形（x/w = 卡片 x/w，左右缘齐平）；纵向与格网为旗舰常量
  y: 971, h: 285, cols: 6, rows: 2, cell: 115, gapX: 14, gapY: 8,
  gridW: 6 * 115 + 5 * 14, // 760
  gridY: 997,
};
const PAGE_SIZE = 12; // 6 列 × 2 行
// 建造翻页（下页首件起飞前 0.3s）与清场逆翻页（该页首件退场时刻）
const FLIPS = [ITEMS[12].start - 0.3, ITEMS[24].start - 0.3].map((x) => Number(x.toFixed(3)));
const UNFLIPS = [ITEMS[24].outStart, ITEMS[12].outStart].map((x) => Number(x.toFixed(3))); // 2→1、1→0

const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  dur: DUR,
  drop: DROP,
  card: CARD,
  capY: CAP_Y,
  keys: KEYS,
  loopFade: LOOP_FADE,
  loopStart: LF,
  glowSpots: GLOW_SPOTS,
  starFields: STAR_FIELDS,
  mistMax: 0.22,
  mistStart: 3.9,
  mistEnd: 7.2,
  stampWindows: STAMP_WINDOWS,
  loopStamp: LOOP_STAMP,
  tray: TRAY,
  pageSize: PAGE_SIZE,
  flips: FLIPS,
  unflips: UNFLIPS,
  items: ITEMS.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', ...rest },
  ),
};

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function dayPageInit(payload) {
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
    // 品牌字体（typo-demo 套件）：Nunito 为主（editorial_minimal）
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
      await document.fonts.load('600 50px "Nunito Variable"', 'Mm');
      fontOk = document.fonts.check('600 50px "Nunito Variable"');
    } catch (e) { fontOk = false; }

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
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };

    function itemState(it, t) {
      const p = clamp01((t - it.start) / payload.dur);
      const pe = easeOutBack(p);
      let k = 0.06 + 0.94 * pe;
      // v2 结尾清场：逆建造序收缩退场（outEnd 后从场景剔除 → 末帧=空房=首帧）
      if (t > it.outStart) {
        const q = clamp01((t - it.outStart) / (it.outEnd - it.outStart));
        k *= 1 - 0.98 * q * q * q;
      }
      const base = { ...it, aspectPx: aspects[it.assetId] };
      if (base.renderMode === 'billboard') {
        return { ...base, wPx: base.wPx * k, y: base.y - payload.drop * (1 - easeOutCubic(p)), rotationDeg: (base.rotationDeg ?? 0) * (1 - p) };
      }
      return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - pe) / 2, v: base.v + base.h * (1 - pe) / 2, rotationDeg: (base.rotationDeg ?? 0) * (1 - p) };
    }

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }

    // —— 色温 grade（与 v2 一致）——
    function lerpKey(a, b, k) {
      const out = { mul: [0, 0, 0], veil: [0, 0, 0, 0], glow: 0, glowRGB: [0, 0, 0], star: 0, shadow: 0 };
      for (let i = 0; i < 3; i++) out.mul[i] = a.mul[i] + (b.mul[i] - a.mul[i]) * k;
      for (let i = 0; i < 4; i++) out.veil[i] = a.veil[i] + (b.veil[i] - a.veil[i]) * k;
      for (let i = 0; i < 3; i++) out.glowRGB[i] = a.glowRGB[i] + (b.glowRGB[i] - a.glowRGB[i]) * k;
      out.glow = a.glow + (b.glow - a.glow) * k;
      out.star = a.star + (b.star - a.star) * k;
      out.shadow = a.shadow + (b.shadow - a.shadow) * k;
      return out;
    }
    function gradeAt(t) {
      const K = payload.keys;
      if (t <= K[0].t) return lerpKey(K[0], K[0], 0);
      const lf = payload.loopStart;
      if (t >= lf) return lerpKey(K[4], K[0], clamp01((t - lf) / payload.loopFade));
      for (let i = 0; i < K.length - 1; i++) {
        if (t <= K[i + 1].t) return lerpKey(K[i], K[i + 1], clamp01((t - K[i].t) / (K[i + 1].t - K[i].t)));
      }
      return lerpKey(K[4], K[4], 0);
    }

    // 窗内星点（确定性 PRNG，初始化一次）
    const starDots = (() => {
      let s = 0xc0ffee;
      const r = () => { s = (s * 1103515245 + 12345) & 0x7fffffff; return s / 0x7fffffff; };
      const dots = [];
      for (const f of payload.starFields) {
        for (let i = 0; i < 7; i++) {
          dots.push({
            x: f.cx + (r() * 2 - 1) * f.rx * 0.8,
            y: f.cy + (r() * 2 - 1) * f.ry * 0.8,
            rad: 1.2 + r() * 1.3,
            spd: 0.5 + r() * 0.9,
            ph: r() * Math.PI * 2,
          });
        }
      }
      return dots;
    })();

    function applyGrade(g, t) {
      const gr = gradeAt(t);
      g.save();
      g.setTransform(1, 0, 0, 1, 0, 0);
      // v4.1：逐件黄昏假影子已删（落卡外读作污渍）——黄昏氛围改由 drawComposite 的
      // 贴卡底边宽椭圆软投影承担
      g.globalCompositeOperation = 'multiply';
      g.fillStyle = `rgb(${Math.round(gr.mul[0])},${Math.round(gr.mul[1])},${Math.round(gr.mul[2])})`;
      g.fillRect(0, 0, W, H);
      g.globalCompositeOperation = 'source-over';
      g.fillStyle = `rgba(${Math.round(gr.veil[0])},${Math.round(gr.veil[1])},${Math.round(gr.veil[2])},${gr.veil[3].toFixed(3)})`;
      g.fillRect(0, 0, W, H);
      if (gr.glow > 0.01) {
        g.globalCompositeOperation = 'screen';
        const [gr0, gr1, gr2] = gr.glowRGB.map(Math.round);
        for (const s of payload.glowSpots) {
          const rg = g.createRadialGradient(s.x, s.y, 10, s.x, s.y, s.r);
          rg.addColorStop(0, `rgba(${gr0},${gr1},${gr2},${(0.55 * gr.glow).toFixed(3)})`);
          rg.addColorStop(0.55, `rgba(${gr0},${gr1},${gr2},${(0.22 * gr.glow).toFixed(3)})`);
          rg.addColorStop(1, `rgba(${gr0},${gr1},${gr2},0)`);
          g.fillStyle = rg;
          g.beginPath(); g.arc(s.x, s.y, s.r, 0, Math.PI * 2); g.fill();
        }
        g.globalCompositeOperation = 'source-over';
      }
      g.restore();
      if (gr.star > 0.02) {
        g.save();
        g.setTransform(1, 0, 0, 1, 0, 0);
        for (const st of starDots) {
          const tw = 0.5 + 0.5 * Math.sin(2 * Math.PI * st.spd * t * 0.35 + st.ph);
          const a = gr.star * (0.30 + 0.55 * tw);
          g.fillStyle = `rgba(225,235,255,${a.toFixed(3)})`;
          g.beginPath(); g.arc(st.x, st.y, st.rad, 0, Math.PI * 2); g.fill();
        }
        g.restore();
      }
      // 清晨薄雾：白纱渐变（底部浓），清晨淡出、loop 缝回升回同值
      {
        const smooth = (x) => { const v = clamp01(x); return v * v * (3 - 2 * v); };
        const morning = 1 - smooth((t - payload.mistStart) / (payload.mistEnd - payload.mistStart));
        const loopP = clamp01((t - payload.loopStart) / payload.loopFade);
        const m = payload.mistMax * Math.max(morning, loopP);
        if (m > 0.005) {
          g.save();
          g.setTransform(1, 0, 0, 1, 0, 0);
          const lg = g.createLinearGradient(0, H * 0.30, 0, H);
          lg.addColorStop(0, `rgba(255,253,245,${(m * 0.35).toFixed(3)})`);
          lg.addColorStop(1, `rgba(255,253,245,${m.toFixed(3)})`);
          g.fillStyle = lg;
          g.fillRect(0, 0, W, H);
          g.restore();
        }
      }
      return gr;
    }

    /* ---- 文字层（editorial_minimal：钩子一句 + 极简时间戳；循环片无 CTA/揭晓标签） ---- */
    function drawTextLayer(t) {
      // 09 editorial_minimal 钩子：0.15–2.9s，Nunito 600 白字 + 柔影
      const capA = clamp01((t - 0.15) / 0.4) * clamp01((2.9 - t) / 0.5);
      if (capA > 0.01) {
        const dy = (1 - easeOutCubic(clamp01((t - 0.15) / 0.3))) * 10;
        bctx.save();
        bctx.globalAlpha = capA;
        bctx.font = '600 50px "Nunito Variable"';
        bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.shadowColor = 'rgba(0,0,0,0.55)'; bctx.shadowBlur = 20; bctx.shadowOffsetY = 3;
        bctx.fillStyle = '#fffdf8';
        bctx.fillText('one room. one day.', 540, payload.capY + dy);
        bctx.restore();
      }
      // 时间戳：Nunito 小字极简（无 pill 盒），卡内左下角。
      // v4.1：颜色随时段自适应——mul 亮度 ≥0.78（浅底）用深字+浅影，否则白字+深影（对比 ≥4.5:1）
      const stampDraw = (text, a, tt) => {
        const gr = gradeAt(tt);
        const lum = (gr.mul[0] * 0.299 + gr.mul[1] * 0.587 + gr.mul[2] * 0.114) / 255;
        const dark = lum >= 0.78;
        bctx.save();
        bctx.globalAlpha = a;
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
      };
      // v4.1：窗口相接 + 即时替换（无交叉淡，杜绝双字幕同框；loop 缝逐位一致）
      payload.stampWindows.forEach(([w0, w1], i) => {
        if (t >= w0 && t < w1) stampDraw(payload.keys[i].stamp, 1, t);
      });
      if (t >= payload.loopStamp[1]) stampDraw(payload.loopStamp[0], 1, t);
    }

    /* ---- 底部贴纸托盘（整段移植旗舰 video-v4-assembly：盒 x/w 跟随卡片矩形） ---- */
    function cardRect() {
      const C = payload.card;
      return { dx: C.x, dy: C.y, dw: C.w, dh: C.h };
    }
    function trayCell(idx, t) {
      const TR = payload.tray;
      const cr = cardRect();
      const gridX = cr.dx + (cr.dw - TR.gridW) / 2;
      const page = Math.floor(idx / payload.pageSize);
      const slot = idx % payload.pageSize;
      const total = payload.items.length;
      const n = Math.min(payload.pageSize, total - page * payload.pageSize);
      const bandH = TR.rows * TR.cell + (TR.rows - 1) * TR.gapY; // 238
      if (n <= TR.cols) {
        // 泛化规则：末页件数 ≤ 列数 → 单排居中（水平按件数居中、垂直格网带内居中）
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
    function pageOf(t) {
      let page = 0;
      for (let k = 0; k < payload.flips.length; k++) if (t >= payload.flips[k]) page = k + 1;
      for (let k = 0; k < payload.unflips.length; k++) {
        if (t >= payload.unflips[k]) page = Math.max(0, payload.flips.length - 1 - k);
      }
      return page;
    }
    function drawTray(t, placed) {
      const TR = payload.tray;
      const cr = cardRect();
      const x0 = cr.dx, w0 = cr.dw; // 与卡片同宽同轴（左右缘齐平）
      const total = payload.items.length;
      const PAGE = payload.pageSize;
      const nPages = Math.ceil(total / PAGE);
      // 翻页动画（正向滑入自右 / 逆向滑入自左）
      let flipping = false, flipQ = 0, backward = false;
      for (const f of payload.flips) {
        if (t >= f && t < f + 0.26) { flipping = true; flipQ = easeOutCubic((t - f) / 0.26); backward = false; }
      }
      for (const f of payload.unflips) {
        if (t >= f && t < f + 0.26) { flipping = true; flipQ = easeOutCubic((t - f) / 0.26); backward = true; }
      }
      const page = pageOf(t);
      // 底板（纯 #fdf9ee：无纹理叠加，保证像素 QA 阈值 |r-253|≤4 可测）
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
      // header：右上计数（落件 pop；清场不 pop）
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
      // 单页格网（建造勾亮起 / 清场勾复位；落件 pop 环）
      const drawPage = (pIdx, offX, alpha) => {
        const n = Math.min(PAGE, total - pIdx * PAGE);
        bctx.save();
        bctx.translate(offX, 0);
        bctx.globalAlpha = alpha;
        for (let s = 0; s < n; s++) {
          const idx = pIdx * PAGE + s;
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
          const land = it.start + payload.dur;
          const used = t >= land;
          const clearQ = used && it.outEnd !== undefined
            ? clamp01((t - it.outStart) / Math.max(0.001, it.outEnd - it.outStart))
            : 0;
          if (!used || clearQ > 0.01) {
            const th = thumbMap[it.id];
            bctx.save();
            bctx.globalAlpha = alpha * (used ? clearQ : 1);
            bctx.shadowColor = 'rgba(80,54,24,0.22)';
            bctx.shadowBlur = 6;
            bctx.shadowOffsetY = 3;
            bctx.drawImage(th, cell.cx - th.width / 2, cell.cy - th.height / 2);
            bctx.restore();
          }
          if (used && clearQ < 0.99) drawCheck(bctx, cell.cx, cell.cy, 20, alpha * (1 - clearQ));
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
        if (backward) {
          drawPage(page + 1, 380 * flipQ, 1 - flipQ);
          drawPage(page, -380 * (1 - flipQ), flipQ);
        } else {
          drawPage(page - 1, -380 * flipQ, 1 - flipQ);
          drawPage(page, 380 * (1 - flipQ), flipQ);
        }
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
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, 1080, 1920);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, 1080, 1920);
      const gr = gradeAt(t);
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
      if (gr.shadow > 0.02) {
        // v4.1 黄昏软投影：贴合卡底边的宽椭圆（大 blur 低 opacity，clip 卡内，替代假影子）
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
      // 12px 白纸 mat 压边（房间图不蚀白卡缘；三片统一，QA 卡 bbox 可测）
      bctx.fillStyle = '#fffdf8';
      bctx.fillRect(C.x, C.y, C.w, 12);
      bctx.fillRect(C.x, C.y + C.h - 12, C.w, 12);
      bctx.fillRect(C.x, C.y + 12, 12, C.h - 24);
      bctx.fillRect(C.x + C.w - 12, C.y + 12, 12, C.h - 24);
      bctx.restore();
      // v4.1：去 2.5px 描边（QA 卡白阈值 r>248 需直测卡缘；描边 alpha 0.16 视觉贡献可忽略）
      // 托盘：建造勾亮起 / 清场复位
      const placed = payload.items.filter((it) => t >= it.start + payload.dur
        && !(it.outStart !== undefined && t >= it.outStart)).length;
      drawTray(t, placed);
      drawTextLayer(t);
    }

    window.__renderFrame = (t) => {
      const items = payload.items
        .filter((it) => t >= it.start && !(it.outEnd !== undefined && t >= it.outEnd))
        .map((it) => itemState(it, t));
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      applyGrade(actx, t);
      drawComposite(t);
      return B.toDataURL('image/jpeg', 0.92);
    };
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects, fontOk };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 程序化音效（与 v2 一致 + 托盘翻页 swish）：鸟鸣啁啾 → 微风 → 蟋蟀 ==================== */
function buildWav(flips) {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const clamp01 = (v) => Math.max(0, Math.min(1, v));
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 31337;
  const noise = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x3fffffff - 1; };
  const rnd = () => { seed = (seed * 22695477 + 1) & 0x7fffffff; return seed / 0x7fffffff; };
  const addTone = (t0, dur, gain, fn) => {
    const s0 = Math.max(0, Math.floor(t0 * SR));
    const n = Math.min(Math.floor(dur * SR), N - s0);
    if (n <= 0) return;
    let phase = 0;
    for (let i = 0; i < n; i++) {
      const tt = i / SR;
      const [l, r] = fn(tt, () => { phase += (2 * Math.PI) / SR; return phase; });
      L[s0 + i] += l * gain; Rch[s0 + i] += r * gain;
    }
  };
  // ① 鸟鸣（AUD2 loop 空洞修复：3.8s 才进 → 0.3s 起（1.2s 渐强），与「清晨薄雾」画面对齐；
  // 每次循环不再有 ~3.8s 无声清晨）
  let ct = 0.3;
  let side = 1;
  while (ct < 8.6) {
    const nNotes = 2 + Math.floor(rnd() * 3);
    let nt = ct;
    const baseF = 2300 + rnd() * 1500;
    const pan = 0.18 * side; side = -side;
    const gMorning = 0.15 * (0.35 + 0.65 * clamp01((ct - 0.3) / 1.2)); // 清晨淡入
    for (let k = 0; k < nNotes; k++) {
      const f0 = baseF * (0.92 + rnd() * 0.16);
      const dur = 0.035 + rnd() * 0.05;
      const bend = (rnd() - 0.35) * 900;
      const tt0 = nt;
      addTone(tt0, dur, gMorning, (tt) => {
        const env = Math.sin(Math.PI * clamp01(tt / dur)) ** 1.5;
        const f = f0 + bend * (tt / dur);
        const s = Math.sin(2 * Math.PI * f * tt) + 0.3 * Math.sin(2 * Math.PI * f * 2.02 * tt);
        return [s * env * (1 - pan), s * env * (1 + pan)];
      });
      nt += dur + 0.045 + rnd() * 0.09;
    }
    ct = nt + 0.3 + rnd() * 0.7 * (1 - 0.55 * clamp01((ct - 5.5) / 3));
  }
  // ①b 清晨微风（AUD2 loop 空洞修复：0.3s 淡入的低通风床——白噪 lp0.045，托住片头 0-7.5s
  // 的清晨段并与 7.5s 正午微风衔接，消灭循环开头的无声死气）
  {
    let lp = 0;
    addTone(0.3, 7.2, 0.05, (tt) => {
      lp += 0.045 * (noise() - lp);
      const env = clamp01(tt / 1.5) * clamp01((7.2 - tt) / 1.0);
      const lfo = 0.6 + 0.4 * Math.sin(2 * Math.PI * 0.19 * tt);
      const s = lp * 2.4 * env * lfo;
      return [s, s * 0.85];
    });
  }
  // ② 正午微风
  addTone(7.5, 4.5, 0.05, (tt) => {
    const lfo = 0.55 + 0.45 * Math.sin(2 * Math.PI * 0.23 * tt);
    const envIn = clamp01(tt / 0.8) * clamp01((4.5 - tt) / 0.8);
    const s = noise() * 0.5 * lfo * envIn;
    return [s, s * 0.85];
  });
  // ③ 蟋蟀
  let cct = 11.3;
  while (cct < 15.2) {
    const gIn = clamp01((cct - 11.3) / 1.0);
    const gOut = clamp01((15.2 - cct) / 0.6);
    const g = gIn * gOut;
    for (let k = 0; k < 3; k++) {
      const t0 = cct + k * 0.075;
      addTone(t0, 0.04, 0.13 * g, (tt) => {
        const env = Math.sin(Math.PI * clamp01(tt / 0.04));
        const s = Math.sin(2 * Math.PI * 4300 * tt) + 0.35 * Math.sin(2 * Math.PI * 4300 * 1.5 * tt);
        return [s * env * 0.9, s * env * 1.1];
      });
    }
    cct += 0.72 + rnd() * 0.18;
  }
  // ④ 夜深安
  addTone(12.3, TOTAL - 12.3, 0.05, (tt) => {
    const env = clamp01(tt / 1.2) * clamp01((TOTAL - 12.3 - tt) / 0.8);
    const s1 = Math.sin(2 * Math.PI * 130.81 * tt) * 0.55;
    const s2 = Math.sin(2 * Math.PI * 196.0 * tt + 0.7) * 0.4;
    const lfo = 1 + 0.25 * Math.sin(2 * Math.PI * 0.13 * tt);
    const v = (s1 + s2) * env * lfo;
    return [v, v * 0.95];
  });
  // ⑤ 托盘翻页 swish（建造两页，旗舰托盘系统随件）：扫频低通噪声 + 纸张 snap
  for (const f of flips) {
    let lp = 0;
    addTone(f, 0.26, 0.2, (tt) => {
      const q = Math.min(1, tt / 0.26);
      const env = Math.pow(Math.sin(Math.PI * q), 1.3);
      const fc = 2600 - 1900 * q;
      const a = 1 - Math.exp((-2 * Math.PI * fc) / SR);
      lp += a * (noise() - lp);
      const s = (noise() - lp) * env;
      return [s, s];
    });
    addTone(f + 0.2, 0.06, 0.13, (tt) => {
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * 320 * tt) * env, Math.sin(2 * Math.PI * 320 * tt) * env];
    });
  }
  // master：软限幅 + 峰值归一化 + 尾部淡出
  const fade = Math.floor(0.8 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i]) * g; Rch[i] = Math.tanh(Rch[i]) * g;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const norm = peak > 0 ? 0.6 / peak : 1;
  for (let i = 0; i < N; i++) { L[i] *= norm; Rch[i] *= norm; }
  const bytesPerSample = 2;
  const dataSize = N * 2 * bytesPerSample;
  const buf = Buffer.alloc(44 + dataSize);
  buf.write('RIFF', 0); buf.writeUInt32LE(36 + dataSize, 4); buf.write('WAVE', 8);
  buf.write('fmt ', 12); buf.writeUInt32LE(16, 16); buf.writeUInt16LE(1, 20); buf.writeUInt16LE(2, 22);
  buf.writeUInt32LE(SR, 24); buf.writeUInt32LE(SR * 2 * bytesPerSample, 28);
  buf.writeUInt16LE(2 * bytesPerSample, 32); buf.writeUInt16LE(16, 34);
  buf.write('data', 36); buf.writeUInt32LE(dataSize, 40);
  for (let i = 0; i < N; i++) {
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(L[i] * 32767))), 44 + i * 4);
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(Rch[i] * 32767))), 44 + i * 4 + 2);
  }
  return buf;
}

/* ==================== 进程基建 ==================== */
function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  if (r.status !== 0 && !r.stdout) return;
  const pids = new Set();
  for (const line of r.stdout.split('\n')) {
    if (!new RegExp(':' + VITE_PORT + '\\s').test(line) || !line.includes('LISTENING')) continue;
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

function audioLevel(mp4) {
  const r = spawnSync('ffmpeg', ['-y', '-loglevel', 'info', '-i', mp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  const m = (r.stderr || '').match(/max_volume:\s*(-?[\d.]+)\s*dB/);
  const mv = (r.stderr || '').match(/mean_volume:\s*(-?[\d.]+)\s*dB/);
  return { max: m ? Number(m[1]) : null, mean: mv ? Number(mv[1]) : null };
}

/* ==================== QA：合成坐标（1080×1920）→ ffmpeg 裁剪参数 ==================== */
function cropAt(cx, cy, cw, ch) {
  const x = Math.round(Math.max(0, Math.min(1080 - cw, cx - cw / 2)));
  const y = Math.round(Math.max(0, Math.min(1920 - ch, cy - ch / 2)));
  return `crop=${cw}:${ch}:${x}:${y}`;
}
// 画布坐标 → 合成坐标（v4.1：卡 794 宽、房间图 770 宽内缩 12px，无运镜）
const K9 = 770 / 960;
const CARD_CY_N = CARD.y + CARD.h / 2; // 605.4
const toScreen = (cx, cy) => ({ x: 540 + (cx - 480) * K9, y: CARD_CY_N + (cy - 429.5) * K9 });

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
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器（首次 import 含 vite 转换，稍等）…');
    const init = await page.evaluate(dayPageInit, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，Nunito=${init.fontOk ? 'yes' : 'NO(兜底)'}，片长 ${TOTAL.toFixed(2)}s @${FPS}fps，建造 ${BUILD_END_CHECK.toFixed(2)}s 收尾`);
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
      if ((f + 1) % 40 === 0) console.log(`  … ${f + 1}/${nFrames}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    }
    const errs = jsErrors.filter((e) => !/favicon/i.test(e));
    if (errs.length > 0) console.log(`[warn] 渲染期 console/pageerror ×${errs.length}（首条：${errs[0]}）`);

    console.log('[audio] 合成鸟鸣/蟋蟀 + 托盘翻页 swish WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav(FLIPS));
    writeFileSync(path.join(OUT_DIR, 'timeline.json'), JSON.stringify({
      fps: FPS, total: TOTAL, loopStart: LF, loopEnd: LF + LOOP_FADE,
      card: CARD, capY: CAP_Y, tray: TRAY, pageSize: PAGE_SIZE,
      flips: FLIPS, unflips: UNFLIPS, layout: path.basename(LAYOUT_PATH),
      items: ITEMS.map((it) => ({ id: it.id, assetId: it.assetId, kind: it.kind, start: Number(it.start.toFixed(3)), outStart: Number(it.outStart.toFixed(3)) })),
    }, null, 2));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'day-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧（清晨薄雾/建造托盘/正午/黄昏软投影/夜晚星光/清场托盘复位）+ 放大裁剪 + hero
    const st1 = toScreen(714, 240); // 右窗星域
    const qa = {
      probes: [
        [2.2, 'probe-5-build-tray'], [4.4, 'probe-1-morning'], [9.0, 'probe-2-noon'],
        [11.9, 'probe-3-dusk'], [13.8, 'probe-4-night'], [15.1, 'probe-6-cleared-tray'],
      ],
      crops: [
        { t: 13.8, name: 'crop-stars', vf: cropAt(st1.x, st1.y, 380, 280) },
        { t: 12.5, name: 'crop-dusk-band', vf: cropAt(540, 925, 800, 160) },
        { t: 9.5, name: 'crop-stamp-noon', vf: cropAt(270, 920, 380, 110) },
        { t: 13.8, name: 'crop-stamp-night', vf: cropAt(270, 920, 380, 110) },
        { t: 4.5, name: 'crop-stamp-morning', vf: cropAt(270, 920, 380, 110) },
        { t: 1.2, name: 'crop-cap', vf: cropAt(540, CAP_Y, 820, 150) },
        { t: 3.7, name: 'crop-tray-lastpage', vf: cropAt(540, 1113, 830, 300) },
        { t: 15.1, name: 'crop-tray-cleared', vf: cropAt(540, 1113, 830, 300) },
      ],
    };
    writeFileSync(path.join(OUT_DIR, 'qa.json'), JSON.stringify(qa, null, 2));
    for (const [sec, name] of qa.probes) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    for (const c of qa.crops) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(c.t), '-i', outMp4, '-frames:v', '1', '-vf', c.vf + ',scale=iw*2:-1', path.join(OUT_DIR, `${c.name}.png`)]);
    }
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '13.9', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'day-v4-hero.png')]);
    // loop 缝验证：首帧 vs 末帧（PSNR=inf 才算逐像素无缝）
    const f1 = path.join(FRAME_DIR, 'frame_00001.jpg');
    const fN = path.join(FRAME_DIR, `frame_${String(nFrames).padStart(5, '0')}.jpg`);
    const ps = spawnSync('ffmpeg', ['-loglevel', 'info', '-i', f1, '-i', fN, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const pm = /average:([^\s]+)/.exec(ps.stderr || '');
    const lvl = audioLevel(outMp4);
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}（${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(1)}s，${nFrames} 帧，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    console.log(`[loop] 首末帧 PSNR = ${pm ? pm[1] : '?'} dB（inf=逐位无缝）| 叠化 ${LF.toFixed(2)}–${(LF + LOOP_FADE).toFixed(2)}s`);
    console.log(`[audio] max_volume=${lvl.max} dB，mean_volume=${lvl.mean} dB`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
