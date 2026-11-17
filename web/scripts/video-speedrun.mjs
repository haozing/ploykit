#!/usr/bin/env node
/**
 * video-speedrun.mjs —— TikTok 概念片①「贴纸房间速通 Sticker Room Speedrun (any%)」。
 *
 * 复用 video-sample.mjs 已验证 harness：零侵入驱动引擎模块链
 * （loadScene → deriveFaces → runPipeline → drawFrame）逐帧出图 → ffmpeg 合成 MP4。
 * 分镜：GO 双 beep 0.35s 后首件落地（无留白）+ 30 件 0.17s 间隔极速落位 + 角落速度跑计时器
 * + 每 6 件 split 弹窗（含 vs PB 绿字差值，罚时后差值肉眼可见地"变差"）+ 一次"误操作"（-2s penalty）
 * + 定格 0:23.87 NEW WR + 贴纸色板礼花两波（中央喷泉 + 左右舷炮错开）。
 * 音效：GO 双 beep + chiptune 琶音（压低垫底）+ 落件 pop/tick 清晰在前 + split 双音 + penalty buzz + jingle。
 * v2（第二轮优化）：开场提速、split PB 对比、礼花密度/配色升级、混音重排、字号下限自查。
 *
 * 用法：node web/scripts/video-speedrun.mjs（串行使用 vite :5204）
 * 产物：.runtime/videos/speedrun/speedrun-v2.mp4（+ frames/、probe-*.png、audio.wav、hero 帧）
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
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'speedrun');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5204; // 本 agent 专用端口（spawn 字符串用同一常量插值）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表 ==================== */
const FPS = 20;
const GO_AT = 0.5; // 开始 beep 时刻（双 beep 0.48/0.62）
const ITEM_START = 0.85; // run 开始（第一件入场 = beep 后 0.35s，落地 0.97s）
const STAGGER = 0.17; // 相邻两件间隔（s）
const DUR = 0.12; // 单件入场 pop 时长（s）
const DROP = 46; // 极短落距（设计 px）
const RUN_END = ITEM_START + STAGGER * 29 + DUR; // 末件落位 = 计时定格（s）
const MISTAKE_IDX = 19; // i12 Basket Cabinet：放错→撤回
const MISTAKE = { at: ITEM_START + STAGGER * MISTAKE_IDX, dur: 0.22, x: 445, y: 745, delay: 0.34 };
const PENALTY_AT = MISTAKE.at + MISTAKE.dur + 0.02;
const PENALTY = 2.0; // 计时器罚时（timer 秒）
const WR_FINAL = 23.87; // 定格显示值
const TIMER_SCALE = (WR_FINAL - PENALTY) / (RUN_END - ITEM_START);
const SPLITS = [
  { atItem: 6, label: 'floor ✔' },
  { atItem: 12, label: 'furniture ✔' },
  { atItem: 18, label: 'big pieces ✔' },
  { atItem: 24, label: 'small stuff ✔' },
  { atItem: 30, label: 'room ✔' },
].map((s) => ({
  ...s,
  t: ITEM_START + STAGGER * (s.atItem - 1) + DUR,
  timer: (ITEM_START + STAGGER * (s.atItem - 1) + DUR - ITEM_START) * TIMER_SCALE + (ITEM_START + STAGGER * (s.atItem - 1) + DUR >= PENALTY_AT ? PENALTY : 0),
}));
const CONFETTI2_AT = RUN_END + 1.15;
const END_CAP_AT = RUN_END + 1.15;
const FADE_OUT = 1.0;
const TOTAL = RUN_END + 1.3 + 2.85; // ≈9.9s
// PB 分段（叙事：PB 0:31.02；split 差值全绿，罚时后差值明显回吐 2s）
const PB_SPLITS = [5.3, 10.4, 16.2, 23.5, 31.02];

/** 槽位装配表（30 件，order 即入场序——自 video-sample.mjs 目检调优版直接复用）。 */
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
].map((it, i) => {
  const start = ITEM_START + STAGGER * i;
  if (i === MISTAKE_IDX) {
    return { ...it, start: start + MISTAKE.delay, mistake: { at: start, dur: MISTAKE.dur, x: MISTAKE.x, y: MISTAKE.y } };
  }
  return { ...it, start, order: i };
});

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
  goAt: GO_AT,
  itemStart: ITEM_START,
  runEnd: RUN_END,
  timerScale: TIMER_SCALE,
  penaltyAt: PENALTY_AT,
  penalty: PENALTY,
  wrFinal: WR_FINAL,
  splits: SPLITS,
  pbSplits: PB_SPLITS,
  confetti2At: CONFETTI2_AT,
  endCapAt: END_CAP_AT,
  fadeOut: FADE_OUT,
  items: ITEMS.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function srPageInit(payload) {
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

    // 单件动画态：p=0 未入场；极短落下 + pop（speedrun 节奏）
    function itemState(it, t) {
      const p = clamp01((t - it.start) / payload.dur);
      const pe = easeOutBack(p);
      const k = 0.06 + 0.94 * pe;
      const base = { ...it, aspectPx: aspects[it.assetId] };
      if (base.renderMode === 'billboard') {
        return { ...base, wPx: base.wPx * k, y: base.y - payload.drop * (1 - easeOutCubic(p)), rotationDeg: (base.rotationDeg ?? 0) * (1 - p) };
      }
      return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - pe) / 2, v: base.v + base.h * (1 - pe) / 2, rotationDeg: (base.rotationDeg ?? 0) * (1 - p) };
    }

    // 当前帧可见物品（含 mistake 幽灵窗口）
    function itemsAt(t) {
      const out = [];
      for (const it of payload.items) {
        if (it.mistake) {
          const m = it.mistake;
          if (t >= m.at && t < m.at + m.dur) {
            out.push(itemState({ ...it, x: m.x, y: m.y, start: m.at }, t));
            continue;
          }
        }
        if (t >= it.start) out.push(itemState(it, t));
      }
      return out;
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

    // 画布坐标 → 1080×1920 合成屏坐标
    function mapPt(px, py, cx, cy, z, cardW) {
      const dw = cardW * z, dh = (H / W) * dw;
      return { x: cx - dw / 2 + (px / W) * dw, y: cy - dh / 2 + (py / H) * dh };
    }

    // 计时器显示值（timer 秒）
    function timerVal(t) {
      if (t >= payload.runEnd) return payload.wrFinal;
      const pen = t >= payload.penaltyAt ? payload.penalty : 0;
      return Math.max(0, (t - payload.itemStart) * payload.timerScale + pen);
    }
    function fmtTimer(v) {
      const m = Math.floor(v / 60);
      const s = v - m * 60;
      return m + ':' + s.toFixed(2).padStart(5, '0');
    }

    // 彩点礼花：确定性粒子（预生成，渲染无状态）——贴纸色板 + 中央喷泉/左右舷炮两波错开
    let seed = 777;
    const rnd = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x7fffffff; };
    const COLORS = ['#d97757', '#e0a878', '#7c9a6d', '#a5b076', '#6f8fc9', '#d9a441', '#b5636e', '#f2e3c1', '#fffdf8'];
    const PARTICLES = [];
    // 波1：中央喷泉 60 粒（NEW WR 定格瞬间）
    for (let i = 0; i < 60; i++) {
      const ang = -Math.PI / 2 + (rnd() - 0.5) * 2.3;
      const sp = 460 + rnd() * 560;
      const circle = rnd() < 0.35;
      PARTICLES.push({
        t0: payload.runEnd + 0.05 + rnd() * 0.14, x: 540, y: 660,
        vx: Math.cos(ang) * sp, vy: Math.sin(ang) * sp,
        g: 940 + rnd() * 240, rot: rnd() * Math.PI, spin: (rnd() - 0.5) * 14,
        w: 8 + rnd() * 12, h: circle ? 0 : 6 + rnd() * 10, circle,
        color: COLORS[Math.floor(rnd() * COLORS.length)], life: 1.7 + rnd() * 0.6,
      });
    }
    // 波2：左右舷炮 2×19 粒向内喷（错开 1.15s，补纵向覆盖）
    for (const side of [-1, 1]) {
      for (let i = 0; i < 19; i++) {
        const ang = side === -1 ? -1.05 + (rnd() - 0.5) * 0.7 : -2.1 + (rnd() - 0.5) * 0.7;
        const sp = 560 + rnd() * 520;
        const circle = rnd() < 0.35;
        PARTICLES.push({
          t0: payload.confetti2At + rnd() * 0.2, x: side === -1 ? 130 : 950, y: 1400,
          vx: Math.cos(ang) * sp, vy: Math.sin(ang) * sp,
          g: 980, rot: rnd() * Math.PI, spin: (rnd() - 0.5) * 14,
          w: 8 + rnd() * 12, h: circle ? 0 : 6 + rnd() * 10, circle,
          color: COLORS[Math.floor(rnd() * COLORS.length)], life: 1.8 + rnd() * 0.5,
        });
      }
    }

    function drawComposite(t, placed) {
      const CW = 1080, CH = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, CW, CH);
      const gEnd = 1 - clamp01((payload.total - t) / payload.fadeOut);
      bctx.fillStyle = '#12172a';
      bctx.fillRect(0, 0, CW, CH);
      // 轻微暗角
      const vg = bctx.createRadialGradient(540, 960, 420, 540, 960, 1180);
      vg.addColorStop(0, 'rgba(0,0,0,0)'); vg.addColorStop(1, 'rgba(0,0,8,0.5)');
      bctx.fillStyle = vg; bctx.fillRect(0, 0, CW, CH);

      const z = 1.0 + 0.06 * easeInOut(clamp01(t / payload.total));
      const cx = 540, cy = 960;
      const dw = payload.cardW * z, dh = (H / W) * dw;
      const dx = cx - dw / 2, dy = cy - dh / 2;
      bctx.save();
      bctx.shadowColor = 'rgba(0,0,0,0.5)';
      bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
      roundRectPath(bctx, dx, dy, dw, dh, 30);
      bctx.fillStyle = '#fffdf8'; bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.save();
      roundRectPath(bctx, dx, dy, dw, dh, 30); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(A, dx, dy, dw, dh);
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(255,255,255,0.14)';
      roundRectPath(bctx, dx + 1.25, dy + 1.25, dw - 2.5, dh - 2.5, 29); bctx.stroke();
      bctx.restore();

      // —— 计时器（右上角，LiveSplit 风） ——
      const frozen = t >= payload.runEnd;
      const tv = timerVal(t);
      const tx = 656, ty = 44, tw = 384, th = 126;
      const flash = frozen ? 0.5 + 0.5 * Math.sin((t - payload.runEnd) * 9) : 0;
      bctx.save();
      roundRectPath(bctx, tx, ty, tw, th, 16);
      bctx.fillStyle = 'rgba(8,12,26,0.9)'; bctx.fill();
      bctx.lineWidth = 3;
      bctx.strokeStyle = frozen ? `rgba(255,214,90,${0.6 + 0.4 * flash})` : 'rgba(93,255,155,0.55)';
      bctx.stroke();
      bctx.fillStyle = '#7c86ab'; bctx.font = '600 25px Consolas, monospace';
      bctx.textAlign = 'left'; bctx.textBaseline = 'alphabetic';
      bctx.fillText('any%', tx + 20, ty + 34);
      bctx.fillStyle = '#8b93b8'; bctx.font = '600 25px Consolas, monospace';
      bctx.textAlign = 'right';
      bctx.fillText('PB 0:31.02', tx + tw - 18, ty + 34);
      bctx.fillStyle = frozen ? '#ffd66a' : '#5dff9b';
      bctx.font = '700 58px Consolas, monospace';
      bctx.textAlign = 'left';
      bctx.fillText(fmtTimer(tv), tx + 20, ty + 100);
      bctx.restore();

      // —— split 弹窗（左上堆叠，含 vs PB 绿字差值） ——
      let sy = 44;
      for (let si = 0; si < payload.splits.length; si++) {
        const s = payload.splits[si];
        if (t >= s.t) {
          const pop = clamp01((t - s.t) / 0.18);
          const k = 0.7 + 0.3 * easeOutBack(pop);
          bctx.save();
          bctx.globalAlpha = pop;
          bctx.font = '600 33px Consolas, monospace';
          const text = s.label + ' ' + fmtTimer(s.timer);
          const delta = s.timer - payload.pbSplits[si];
          const dText = (delta < 0 ? '-' : '+') + Math.abs(delta).toFixed(2);
          const w1 = bctx.measureText(text).width;
          const w2 = bctx.measureText(dText).width;
          const w = w1 + w2 + 48, h = 60;
          bctx.translate(0, sy + h / 2); bctx.scale(k, k); bctx.translate(0, -(sy + h / 2));
          roundRectPath(bctx, 24, sy, w, h, 12);
          bctx.fillStyle = 'rgba(10,14,30,0.86)'; bctx.fill();
          bctx.lineWidth = 2; bctx.strokeStyle = 'rgba(93,255,155,0.5)'; bctx.stroke();
          bctx.textAlign = 'left'; bctx.textBaseline = 'middle';
          bctx.fillStyle = '#d9ffe9';
          bctx.fillText(text, 46, sy + h / 2 + 1);
          bctx.fillStyle = delta < 0 ? '#5dff9b' : '#ff5a5a';
          bctx.fillText(dText, 46 + w1 + 14, sy + h / 2 + 1);
          bctx.restore();
        }
        sy += 70;
      }

      // —— GO! 闪现（beep 后 0.35s 首件落地，itemStart 硬切交给计数 pill） ——
      if (t >= payload.goAt - 0.05 && t < payload.itemStart) {
        const gp = clamp01((t - payload.goAt + 0.05) / 0.12);
        bctx.save();
        bctx.globalAlpha = gp * clamp01((payload.itemStart - t) / 0.08);
        bctx.translate(540, 420); bctx.scale(0.8 + 0.2 * easeOutBack(gp), 0.8 + 0.2 * easeOutBack(gp));
        bctx.font = '900 100px system-ui, sans-serif';
        bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.strokeStyle = 'rgba(20,14,0,0.85)'; bctx.lineWidth = 10;
        bctx.strokeText('GO!', 0, 0);
        bctx.fillStyle = '#ffd66a';
        bctx.fillText('GO!', 0, 0);
        bctx.restore();
      }

      // —— 开场字幕 / 件数计数 / 误操作罚时 / NEW WR / 结尾字幕 ——
      const capA = clamp01(t / 0.4) * clamp01((payload.itemStart + 0.75 - t) / 0.5);
      pillLight(bctx, 'sticker room speedrun (any%)', 540, 236, '600 50px system-ui, sans-serif', 36, capA);
      if (!frozen && t >= payload.itemStart) {
        const cA = clamp01((t - payload.itemStart) / 0.25);
        pillLight(bctx, placed + ' / 30', 540, 445, '600 36px system-ui, sans-serif', 26, cA);
      }
      if (t >= payload.penaltyAt && t < payload.penaltyAt + 1.0) {
        const mp = mapPt(445, 745, cx, cy, z, payload.cardW);
        const p = clamp01((t - payload.penaltyAt) / 0.12);
        const shake = Math.sin((t - payload.penaltyAt) * 60) * 6 * (1 - (t - payload.penaltyAt));
        bctx.save();
        bctx.globalAlpha = p * clamp01((payload.penaltyAt + 1.0 - t) / 0.3);
        bctx.font = '800 64px Consolas, monospace';
        bctx.fillStyle = '#ff5a5a'; bctx.strokeStyle = 'rgba(0,0,0,0.65)'; bctx.lineWidth = 7;
        bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.strokeText('-2.00s', mp.x + shake, mp.y - 90);
        bctx.fillText('-2.00s', mp.x + shake, mp.y - 90);
        bctx.restore();
      }
      if (frozen) {
        const p = clamp01((t - payload.runEnd) / 0.22);
        const k = 0.6 + 0.4 * easeOutBack(p);
        bctx.save();
        bctx.translate(540, 1560); bctx.scale(k, k);
        bctx.globalAlpha = p;
        bctx.font = '900 108px system-ui, sans-serif';
        bctx.fillStyle = '#ffd66a'; bctx.strokeStyle = 'rgba(20,14,0,0.85)'; bctx.lineWidth = 10;
        bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.strokeText('NEW WR', 0, 0); bctx.fillText('NEW WR', 0, 0);
        bctx.font = '700 60px Consolas, monospace';
        bctx.fillStyle = '#ffffff'; bctx.lineWidth = 8;
        bctx.strokeText('0:23.87', 0, 92); bctx.fillText('0:23.87', 0, 92);
        bctx.font = '700 46px Consolas, monospace';
        bctx.fillStyle = '#5dff9b'; bctx.lineWidth = 7;
        bctx.strokeText('vs PB  -7.15', 0, 162); bctx.fillText('vs PB  -7.15', 0, 162);
        bctx.restore();
        const eA = clamp01((t - payload.endCapAt) / 0.5);
        pillLight(bctx, 'beat my time. link in bio.', 540, 1806, '600 46px system-ui, sans-serif', 32, eA);
      }

      // —— 彩点礼花（确定性粒子：矩形+圆点混合） ——
      for (const pt of PARTICLES) {
        const dt = t - pt.t0;
        if (dt < 0 || dt > pt.life) continue;
        const px = pt.x + pt.vx * dt;
        const py = pt.y + pt.vy * dt + 0.5 * pt.g * dt * dt;
        if (py > 1960) continue;
        bctx.save();
        bctx.globalAlpha = clamp01((pt.life - dt) / 0.7);
        bctx.translate(px, py); bctx.rotate(pt.rot + pt.spin * dt);
        bctx.fillStyle = pt.color;
        if (pt.circle) { bctx.beginPath(); bctx.arc(0, 0, pt.w / 2, 0, Math.PI * 2); bctx.fill(); }
        else bctx.fillRect(-pt.w / 2, -pt.h / 2, pt.w, pt.h);
        bctx.restore();
      }

      // 全片尾淡出
      if (gEnd > 0) { bctx.fillStyle = `rgba(0,0,0,${gEnd})`; bctx.fillRect(0, 0, CW, CH); }
    }

    window.__renderFrame = (t) => {
      const items = itemsAt(t);
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      const placed = payload.items.filter((it) => t >= it.start + payload.dur).length;
      drawComposite(t, placed);
      return B.toDataURL('image/jpeg', 0.92);
    };
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 程序化音效：chiptune 琶音 + pops + splits + penalty + jingle + tick ==================== */
function buildWav() {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 424242;
  const noise = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x3fffffff - 1; };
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
  const square = (ph) => (Math.sin(ph) >= 0 ? 1 : -1);
  // ⓪ GO 双 beep（短 880 → 长 1320，run 的发令枪）
  addTone(GO_AT, 0.07, 0.42, (tt) => {
    const env = Math.min(1, tt / 0.003) * Math.exp(-tt * 24);
    const s = square(2 * Math.PI * 880 * tt) * 0.7 + noise() * 0.25;
    return [s * env, s * env];
  });
  addTone(GO_AT + 0.14, 0.12, 0.46, (tt) => {
    const env = Math.min(1, tt / 0.003) * Math.exp(-tt * 16);
    const s = square(2 * Math.PI * 1318.5 * tt) * 0.7 + noise() * 0.2;
    return [s * env, s * env];
  });
  // ① chiptune 琶音：C 大调上行循环（垫底，压低让 pop/tick 清晰在前）
  const ARP = [261.63, 329.63, 392.0, 523.25, 659.25, 523.25, 392.0, 329.63];
  const noteDur = 0.106;
  for (let k = 0; k * noteDur + ITEM_START < RUN_END; k++) {
    const f = ARP[k % ARP.length];
    const t0 = ITEM_START + k * noteDur;
    addTone(t0, noteDur * 0.92, 0.068, (tt) => {
      const env = Math.min(1, tt / 0.004) * Math.exp(-tt * 9);
      const ph = 2 * Math.PI * f * tt;
      const s = square(ph) * 0.7 + Math.sin(ph) * 0.3;
      return [s * env, s * env];
    });
  }
  // ② 落件 pop：短 chirp，音高随序号上行
  ITEMS.forEach((it, i) => {
    const t0 = it.start + DUR;
    const f0 = 520 + (500 * i) / 29;
    addTone(t0, 0.1, 0.34, (tt) => {
      const env = Math.exp(-tt * 34) * Math.min(1, tt / 0.002);
      const f = f0 + 180 * Math.exp(-tt * 14);
      const s = Math.sin(2 * Math.PI * f * tt) * env + noise() * env * Math.exp(-tt * 60) * 0.7;
      return [s, s];
    });
  });
  // ③ split 双音上行
  for (const s of SPLITS) {
    addTone(s.t, 0.09, 0.4, (tt) => { const env = Math.exp(-tt * 20) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 659 * tt) * env, Math.sin(2 * Math.PI * 659 * tt) * env]; });
    addTone(s.t + 0.09, 0.14, 0.4, (tt) => { const env = Math.exp(-tt * 16) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 988 * tt) * env, Math.sin(2 * Math.PI * 988 * tt) * env]; });
  }
  // ④ 误操作 buzz（低方波下滑）
  addTone(PENALTY_AT, 0.26, 0.4, (tt) => {
    const env = Math.min(1, tt / 0.004) * Math.exp(-tt * 8);
    const f = 150 - 90 * (tt / 0.26);
    const s = square(2 * Math.PI * f * tt) * 0.8;
    return [s * env, s * env];
  });
  // ⑤ 计时 tick：每个整数 timer 秒一记（罚时后重排）
  const tickTimes = [];
  for (let k = 1; k <= Math.floor(WR_FINAL); k++) {
    const tt = k <= Math.floor((PENALTY_AT - ITEM_START) * TIMER_SCALE)
      ? ITEM_START + k / TIMER_SCALE
      : ITEM_START + (k - PENALTY) / TIMER_SCALE;
    if (tt > ITEM_START && tt < RUN_END) tickTimes.push(tt);
  }
  for (const tt of tickTimes) {
    addTone(tt, 0.03, 0.24, (t) => { const env = Math.exp(-t * 90) * Math.min(1, t / 0.001); return [Math.sin(2 * Math.PI * 1568 * t) * env, Math.sin(2 * Math.PI * 1568 * t) * env]; });
  }
  // ⑤b NEW WR 定格镲片：高通噪声短爆
  {
    let hp = 0, hp2 = 0;
    addTone(RUN_END, 0.5, 0.2, (tt) => {
      const x = noise();
      hp2 = hp; hp = x - hp * 0.7; // 粗高通
      const env = Math.exp(-tt * 10) * Math.min(1, tt / 0.002);
      return [hp * env * 0.9, hp2 * env * 0.9];
    });
  }
  // ⑥ NEW WR jingle：上行琶音 + 高八度和弦
  const JL = [523.25, 659.25, 783.99, 1046.5, 1318.5];
  JL.forEach((f, k) => {
    addTone(RUN_END + 0.05 + k * 0.1, 0.5, 0.3, (tt) => {
      const env = Math.min(1, tt / 0.005) * Math.exp(-tt * 6);
      const s = Math.sin(2 * Math.PI * f * tt) + 0.25 * Math.sin(2 * Math.PI * f * 2 * tt);
      return [s * env * 0.8, s * env * 0.8];
    });
  });
  addTone(RUN_END + 0.55, 1.6, 0.26, (tt) => {
    const env = Math.min(1, tt / 0.02) * Math.exp(-tt * 2.2);
    const s = Math.sin(2 * Math.PI * 1046.5 * tt) + Math.sin(2 * Math.PI * 1318.5 * tt) * 0.8 + Math.sin(2 * Math.PI * 1568 * tt) * 0.6;
    return [s * env * 0.5, s * env * 0.5];
  });
  // master：软限幅 + 峰值归一化到 -4dB（满足 ≤ -3dB）+ 尾部淡出
  const fade = Math.floor(0.6 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i]) * g; Rch[i] = Math.tanh(Rch[i]) * g;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const norm = peak > 0 ? 0.63 / peak : 1;
  for (let i = 0; i < N; i++) { L[i] *= norm; Rch[i] *= norm; }
  // WAV 16-bit stereo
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
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器（首次 import 含 vite 转换，稍等）…');
    const init = await page.evaluate(srPageInit, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件，片长 ${TOTAL.toFixed(2)}s @${FPS}fps，计时倍率 ${TIMER_SCALE.toFixed(3)}x`);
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

    console.log('[audio] 合成 chiptune 音效 WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'speedrun-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧（GO / split 对比 / 误操作罚时 / NEW WR 礼花 / 舷炮礼花）
    for (const [sec, name] of [[0.62, 'probe-1-go'], [SPLITS[1].t + 0.12, 'probe-2-splitpb'], [PENALTY_AT + 0.08, 'probe-3-mistake'], [RUN_END + 0.45, 'probe-4-wr'], [CONFETTI2_AT + 0.5, 'probe-5-cannons']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 放大裁剪：计时器区域 + split 区域（手机小屏可读性自查）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '2.6', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=410:150:640:30,scale=820:300:flags=neighbor', path.join(OUT_DIR, 'probe-zoom-timer.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(SPLITS[3].t + 0.3), '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=760:330:0:0,scale=1140:495:flags=neighbor', path.join(OUT_DIR, 'probe-zoom-splits.png')]);
    // hero 帧：NEW WR + 礼花顶点
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(RUN_END + 0.5), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'speedrun-v2-hero.png')]);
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
