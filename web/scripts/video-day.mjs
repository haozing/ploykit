#!/usr/bin/env node
/**
 * video-day.mjs —— TikTok 概念片③「同一房间的一天 One Room, One Day」。
 *
 * 复用已验证 harness（video-sample.mjs 模式）：3s 快速摆好房间 → 10s+ 时间流逝：
 * composite 层做色温/亮度连续渐变（清晨冷蓝 multiply → 正午暖白 → 黄昏橙 →
 * 夜晚深蓝 + 窗位暖光斑 'screen' 径向渐变），左下角时间戳依次 6:12am→9:30→
 * 12:00→6:45pm→11:02pm，结尾 1.1s 叠化回清晨（grade 回到 k0，无缝循环）。
 * 音效：清晨高频随机啁啾（鸟鸣，正弦短音簇）→白天渐弱→夜晚周期性短鸣
 * （蟋蟀）→归零，全部程序化，整片无旋律。
 *
 * 用法：node web/scripts/video-day.mjs（串行使用 vite :5202）
 * 产物：.runtime/videos/day/day.mp4
 * 纪律：src/ 只读；不改现有样片文件；不 git commit。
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
const VITE_PORT = 5203; // 串行共享端口（spawn 字符串用模板引用同值）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表 ==================== */
const FPS = 18;
const ITEM_START = 0.5;
const STAGGER = 0.1;
const DUR = 0.14;
const DROP = 90;
const BUILD_END = ITEM_START + STAGGER * 29 + DUR; // 3.54
// 色温关键帧（multiply=色温/亮度主控；veil=色罩；glow=窗位光斑强度；glowRGB=光斑色；
// star=窗内星光/月色；shadow=黄昏长影子强度；stamp=时间戳）
const KEYS = [
  { t: 3.8, mul: [188, 203, 235], veil: [173, 196, 255, 0.10], glow: 0.0, glowRGB: [205, 216, 255], star: 0, shadow: 0, stamp: '6:12am' },
  { t: 6.4, mul: [243, 246, 253], veil: [255, 255, 255, 0.0], glow: 0.08, glowRGB: [255, 236, 190], star: 0, shadow: 0, stamp: '9:30' },
  { t: 8.9, mul: [255, 251, 241], veil: [255, 242, 205, 0.07], glow: 0.15, glowRGB: [255, 220, 150], star: 0, shadow: 0.05, stamp: '12:00' },
  { t: 11.4, mul: [255, 193, 135], veil: [255, 138, 60, 0.13], glow: 0.30, glowRGB: [255, 182, 96], star: 0, shadow: 0.38, stamp: '6:45pm' },
  { t: 13.4, mul: [92, 102, 165], veil: [14, 20, 68, 0.36], glow: 0.85, glowRGB: [205, 216, 255], star: 1, shadow: 0, stamp: '11:02pm' },
];
const LOOP_FADE = 1.1; // 结尾叠化回清晨时长
const LOOP_HOLD = 0.15; // 叠化完成后静止帧数余量（保证末帧=首帧，loop 缝逐像素一致）
const TOTAL = 15.4;
const LF = TOTAL - LOOP_FADE - LOOP_HOLD; // 叠化起点
// 窗位（画布坐标，夜晚光斑；初值由空房探针目测，QA 校准）
const GLOW_SPOTS = [
  { x: 745, y: 285, r: 175 },
  { x: 230, y: 310, r: 160 },
];
// 窗内星点域（椭圆域，画布坐标；星光只落在玻璃可见范围内——
// 右窗玻璃 655-774×166-314，拱窗可见月牙在梯子/吊兰上方 y<230）
const STAR_FIELDS = [
  { cx: 714, cy: 240, rx: 44, ry: 50 },
  { cx: 245, cy: 218, rx: 28, ry: 14 },
];
// 黄昏长影子：主要立式家具（画布坐标 + 宽度），影子朝画面左前方向拉伸
const SHADOW_ITEMS = [
  { x: 876, y: 585, w: 158 },
  { x: 806, y: 692, w: 135 },
  { x: 700, y: 728, w: 110 },
  { x: 632, y: 668, w: 150 },
  { x: 522, y: 646, w: 85 },
  { x: 330, y: 706, w: 105 },
  { x: 245, y: 742, w: 110 },
];
// 时间戳显示窗口 [in, out]（5 窗对应 5 个 grade 关键帧，互相交叠交叉淡化；
// 首窗从 0s 起恒显 → loop 缝对齐；末窗 14.05 收，loop 戳 14.15 起）
const STAMP_WINDOWS = [
  [0, 5.9], [6.05, 8.6], [8.55, 11.1], [11.05, 13.55], [13.5, 14.05],
];
const LOOP_STAMP = ['6:12am', LF, TOTAL + 1];
const OUT0 = LF + 0.05; // 结尾清场：逆建造序退场（末位先撤），0.022s/件 × 0.16s 收缩

/** 槽位装配表（30 件——自 video-sample.mjs 目检调优版直接复用）。 */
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
].map((it, i) => ({
  ...it,
  start: ITEM_START + STAGGER * i,
  order: i,
  // v2 结尾清场：逆建造序退场（index 大者先撤），收缩 0.16s —— 保证末帧回到空房=首帧
  outStart: OUT0 + (29 - i) * 0.022,
  outEnd: OUT0 + (29 - i) * 0.022 + 0.16,
}));

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  dur: DUR,
  drop: DROP,
  cardW: 1000,
  keys: KEYS,
  loopFade: LOOP_FADE,
  loopStart: LF,
  glowSpots: GLOW_SPOTS,
  starFields: STAR_FIELDS,
  shadowItems: SHADOW_ITEMS,
  mistMax: 0.22,
  mistStart: 3.9,
  mistEnd: 7.2,
  stampWindows: STAMP_WINDOWS,
  loopStamp: LOOP_STAMP,
  items: ITEMS.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function dayPageInit(payload) {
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

    function pillLight(g, text, cx, cy, font, pad, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font;
      const m = g.measureText(text);
      const w = m.width + pad * 2, h = 76;
      roundRectPath(g, cx - w / 2, cy - h / 2, w, h, h / 2);
      g.fillStyle = 'rgba(255,253,248,0.94)'; g.fill();
      g.lineWidth = 2.5; g.strokeStyle = 'rgba(93,74,48,0.22)'; g.stroke();
      g.fillStyle = '#4a3f2f';
      g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(text, cx, cy + 2);
      g.restore();
    }

    // —— 色温 grade：分段线性插值 mul/veil/glow/glowRGB/star/shadow；
    // 结尾 [loopStart, loopStart+loopFade] 由夜值叠化回清晨（含星光/影子归零）——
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

    // 窗内星点（确定性 PRNG，初始化一次；只在玻璃椭圆域内）
    const starDots = (() => {
      let s = 0xc0ffee;
      const r = () => { s = (s * 1103515245 + 12345) & 0x7fffffff; return s / 0x7fffffff; }; // [0,1]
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

    // composite 层：黄昏长影子 → multiply 色温 → veil 色罩 → 窗位光斑（screen，暖橙→冷月色）
    // → 窗内星光闪烁 → 清晨薄雾（底部浓、向上淡出；loop 缝两端同值）
    function applyGrade(g, t) {
      const gr = gradeAt(t);
      g.save();
      g.setTransform(1, 0, 0, 1, 0, 0);
      if (gr.shadow > 0.02) {
        // 黄昏假影子：暗棕低透椭圆沿等距左前对角线拉伸（rotate -30°），强度随 shadow 关键帧
        for (const s of payload.shadowItems) {
          const rx = s.w * 0.95, cx = s.x - rx * 0.85, cy = s.y + 20;
          const rg = g.createRadialGradient(cx, cy, 0, cx, cy, rx);
          const a = (0.72 * gr.shadow).toFixed(3);
          rg.addColorStop(0, `rgba(96,52,28,${a})`);
          rg.addColorStop(0.55, `rgba(96,52,28,${(0.72 * gr.shadow * 0.7).toFixed(3)})`);
          rg.addColorStop(1, 'rgba(96,52,28,0)');
          g.save();
          g.translate(cx, cy); g.rotate(-0.5236); g.scale(1, 0.28); g.translate(-cx, -cy);
          g.fillStyle = rg;
          g.beginPath(); g.arc(cx, cy, rx, 0, Math.PI * 2); g.fill();
          g.restore();
        }
      }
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
        // 窗内星光/月色：小白点 + 独立相位闪烁（冷白，落在玻璃域内）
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

    function drawComposite(t) {
      const CW = 1080, CH = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, CW, CH);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, CW, CH);
      const dw = payload.cardW, dh = (H / W) * payload.cardW;
      const cx = 540, cy = 950;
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

      // 开场字幕
      const capA = clamp01((t - 0.15) / 0.4) * clamp01((2.9 - t) / 0.5);
      pillLight(bctx, 'one room. one day.', 540, 200, '600 52px system-ui, sans-serif', 36, capA);

      // 时间戳（卡片左下角小白 pill，与全系列字幕语言统一；首窗从 0s 恒显 → loop 缝对齐）
      payload.stampWindows.forEach(([w0, w1], i) => {
        const inA = w0 <= 0.05 ? 1 : clamp01((t - w0) / 0.35);
        const a = inA * clamp01((w1 - t) / 0.35);
        if (a <= 0.01) return;
        stampPill(payload.keys[i].stamp, a);
      });
      if (t >= payload.loopStamp[1]) {
        stampPill(payload.loopStamp[0], clamp01((t - payload.loopStamp[1]) / 0.35));
      }
      function stampPill(text, a) {
        bctx.save();
        bctx.globalAlpha = a;
        bctx.font = '600 34px system-ui, sans-serif';
        const m = bctx.measureText(text);
        const w = m.width + 36, h = 58;
        const bx = dx + 26, by = dy + dh - h - 26;
        roundRectPath(bctx, bx, by, w, h, h / 2);
        bctx.fillStyle = 'rgba(255,253,248,0.92)'; bctx.fill();
        bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.22)'; bctx.stroke();
        bctx.fillStyle = '#4a3f2f';
        bctx.textAlign = 'left'; bctx.textBaseline = 'middle';
        bctx.fillText(text, bx + 18, by + h / 2 + 1);
        bctx.restore();
      }
      // v2：开场白闪移除——清晨由薄雾承担（mist 在 t=0 即 0.22，与末帧一致，loop 缝逐像素对齐）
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
    return { ok: true, canvas: { w: W, h: H }, aspects };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 程序化音效：鸟鸣啁啾 → 微风 → 蟋蟀，无旋律 ==================== */
function buildWav() {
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
  // ① 鸟鸣：清晨高频随机啁啾簇（3.8–8.6s，密度渐降），每簇 2-4 个短音、带音高弯曲
  let ct = 3.8;
  let side = 1;
  while (ct < 8.6) {
    const nNotes = 2 + Math.floor(rnd() * 3);
    let nt = ct;
    const baseF = 2300 + rnd() * 1500;
    const pan = 0.18 * side; side = -side;
    for (let k = 0; k < nNotes; k++) {
      const f0 = baseF * (0.92 + rnd() * 0.16);
      const dur = 0.035 + rnd() * 0.05;
      const bend = (rnd() - 0.35) * 900;
      const tt0 = nt;
      addTone(tt0, dur, 0.15, (tt) => {
        const env = Math.sin(Math.PI * clamp01(tt / dur)) ** 1.5;
        const f = f0 + bend * (tt / dur);
        const s = Math.sin(2 * Math.PI * f * tt) + 0.3 * Math.sin(2 * Math.PI * f * 2.02 * tt);
        return [s * env * (1 - pan), s * env * (1 + pan)];
      });
      nt += dur + 0.045 + rnd() * 0.09;
    }
    ct = nt + 0.3 + rnd() * 0.7 * (1 - 0.55 * clamp01((ct - 5.5) / 3));
  }
  // ② 正午微风：低幅噪声 + 慢 LFO 起伏（7.5–12s）
  addTone(7.5, 4.5, 0.05, (tt) => {
    const lfo = 0.55 + 0.45 * Math.sin(2 * Math.PI * 0.23 * tt);
    const envIn = clamp01(tt / 0.8) * clamp01((4.5 - tt) / 0.8);
    const s = noise() * 0.5 * lfo * envIn;
    return [s, s * 0.85];
  });
  // ③ 蟋蟀：夜晚周期性短鸣（11.3–15.2s）：每 0.72s 一串 3 脉冲 4.3kHz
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
  // ④ 夜深安：C3/G3 极弱 pad（12.3s 起淡入，情绪弧线收尾）
  addTone(12.3, TOTAL - 12.3, 0.05, (tt) => {
    const env = clamp01(tt / 1.2) * clamp01((TOTAL - 12.3 - tt) / 0.8);
    const s1 = Math.sin(2 * Math.PI * 130.81 * tt) * 0.55;
    const s2 = Math.sin(2 * Math.PI * 196.0 * tt + 0.7) * 0.4;
    const lfo = 1 + 0.25 * Math.sin(2 * Math.PI * 0.13 * tt);
    const v = (s1 + s2) * env * lfo;
    return [v, v * 0.95];
  });
  // master：软限幅 + 峰值归一化到 -4.5dB + 尾部淡出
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

/* ==================== 进程基建（复用 print-walkthrough 模式） ==================== */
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

/* ==================== QA：合成坐标 → ffmpeg 裁剪参数（卡片固定 1000 宽，无缩放） ==================== */
function cropAt(cx, cy, cw, ch) {
  const k = 1000 / 960;
  const sx = 40 + cx * k, sy = 502.6 + cy * k;
  const x = Math.round(Math.max(0, Math.min(1080 - cw, sx - cw / 2)));
  const y = Math.round(Math.max(0, Math.min(1920 - ch, sy - ch / 2)));
  return `crop=${cw}:${ch}:${x}:${y}`;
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
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器（首次 import 含 vite 转换，稍等）…');
    const init = await page.evaluate(dayPageInit, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，片长 ${TOTAL.toFixed(2)}s @${FPS}fps，建造 ${BUILD_END.toFixed(2)}s 收尾`);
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

    console.log('[audio] 合成鸟鸣/蟋蟀 WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'day-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '160k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧（清晨薄雾 / 正午 / 黄昏长影子 / 夜晚星光）+ 放大裁剪 + hero + 电平
    for (const [sec, name] of [[4.4, 'probe-1-morning'], [9.0, 'probe-2-noon'], [11.9, 'probe-3-dusk'], [13.8, 'probe-4-night']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '13.8', '-i', outMp4, '-frames:v', '1', '-vf', cropAt(748, 295, 380, 280) + ',scale=iw*2:-1', path.join(OUT_DIR, 'crop-stars.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '11.9', '-i', outMp4, '-frames:v', '1', '-vf', cropAt(620, 700, 500, 320) + ',scale=iw*2:-1', path.join(OUT_DIR, 'crop-shadows.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '4.5', '-i', outMp4, '-frames:v', '1', '-vf', 'crop=420:150:10:1270,scale=iw*2:-1', path.join(OUT_DIR, 'crop-stamp.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '13.9', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'day-v2-hero.png')]);
    // loop 缝验证：首帧 vs 末帧（PSNR=inf 才算逐像素无缝）
    const f1 = path.join(FRAME_DIR, 'frame_00001.jpg');
    const fN = path.join(FRAME_DIR, `frame_${String(nFrames).padStart(5, '0')}.jpg`);
    const ps = spawnSync('ffmpeg', ['-loglevel', 'info', '-i', f1, '-i', fN, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const pm = /average:([^\s]+)/.exec(ps.stderr || '');
    const lvl = audioLevel(outMp4);
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}（${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(1)}s，${nFrames} 帧，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    console.log(`[loop] 首末帧 PSNR = ${pm ? pm[1] : '?'} dB（inf=逐位无缝）| 叠化 ${LF.toFixed(2)}–${(LF + LOOP_FADE).toFixed(2)}s，清场至 ${(OUT0 + 29 * 0.022 + 0.16).toFixed(2)}s`);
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
