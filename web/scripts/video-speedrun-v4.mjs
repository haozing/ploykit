#!/usr/bin/env node
/**
 * video-speedrun-v4.mjs —— TikTok 概念片①「贴纸房间速通 Sticker Room Speedrun (any%)」v4。
 *
 * v4 相对 v2 的改动（v4 三件套：精修布局 + 字效套件 + TikTok 安全区构图；概念/动画/节奏全保留）：
 * ① 布局：30 件位姿全部改用精修布局 .runtime/layouts/room_shell_A-cozy-full.json
 *    （按 assetId 对应取位姿），落件顺序保留 v2 编排（assetId 序列不变，piece-19=遮阳伞 /
 *    piece-20=野餐篮 的坑已按 assetId 对齐）；误操作件（slot19 = piece-12 篮柜）不变。
 * ② 字效：抄自 typo-demo.mjs 套件（Baloo 2 + Nunito，FontFace 加载 +
 *    strokeTextMain/drawWordLine 原语），清除全部 system-ui 旧 pill：
 *    - 开场 02 hormozi_keyword「STICKER ROOM SPEEDRUN」（SPEEDRUN 黄色关键词）
 *    - NEW WR 定格改 05 sticker_badge 盖章（粉底白字白描边硬阴影）+ Baloo 800 计时/差值
 *    - 计时器本体逻辑保留，数字换 Baloo 800 + counter_pop 风格整秒弹跳
 *    - GO!/件数/罚时文本全部换 Baloo 800 描边字；HUD 标签/分段时间戳换 Nunito
 * ③ 安全区：白卡固定 x90 y250 w900 h805（卡内房间图随 z 轻推近）；计时器从贴顶 y44
 *    下移到 y262；split 弹窗改底部左侧堆叠（y830 起，y≤1260、右缘 <900）；NEW WR 块
 *    入 y≈870-1050 字幕带；舷炮礼花原点从 y1400 抬到 y1230 入安全区；运镜/节奏不变。
 *
 * FIX3 修复轮（美学审计 7.5/10）：
 * - P1 split 栏限 4 条（删第 5 条 room ✔——出卡低区+低对比+撞 WR 高潮），第 5 段完成由
 *   计时器定格变金表达；chip 底色提亮提实。
 * - P2 WR 高潮信息分层 stagger：badge 即刻 → 定格时间 +0.15s → vs PB +0.6s。
 * - P2 罚时字改与失误件同帧弹出（PENALTY_AT = m.at+0.06）且锚幽灵件视觉中心上方 74px
 *   （探针实测 piece-12 视觉中心 = (445, 688)）。
 * - P2 计时器数字 tabular 等宽格绘制（drawMonoDigits），消整秒弹跳的字宽抖动。
 * - vite 端口统一 5215（串行渲染）。
 *
 * 分镜（不变）：GO 双 beep 0.35s 后首件落地 + 30 件 0.17s 间隔极速落位 + 计时器
 * + 每 6 件 split 弹窗（vs PB 差值）+ 一次误操作（-2s penalty）+ 定格 0:23.87 NEW WR
 * + 贴纸色板礼花两波。
 *
 * 用法：node web/scripts/video-speedrun-v4.mjs（串行使用 vite :5214）
 * 产物：.runtime/videos/speedrun/speedrun-v4.mp4（+ frames/、probe-v4-*.png、audio.wav、hero 帧）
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
const VITE_PORT = 5215; // FIX3：v4 统一端口串行渲染（下方 spawn 字符串用同一常量插值，两处一致）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_FILE = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');

/* ==================== 时间轴 ==================== */
const FPS = 20;
const GO_AT = 0.5; // 开始 beep 时刻（双 beep 0.48/0.62）
const ITEM_START = 0.85; // run 开始（第一件入场 = beep 后 0.35s，落地 0.97s）
const STAGGER = 0.17; // 相邻两件间隔（s）
const DUR = 0.12; // 单件入场 pop 时长（s）
const DROP = 46; // 极短落距（设计 px）
const RUN_END = ITEM_START + STAGGER * 29 + DUR; // 末件落位 = 计时定格（s）
const MISTAKE_IDX = 19; // slot19 = piece-12 篮柜：放错→撤回
const MISTAKE = { at: ITEM_START + STAGGER * MISTAKE_IDX, dur: 0.22, x: 445, y: 745, delay: 0.34 };
// FIX3 P2：罚时字改与失误件同帧弹出（旧 = 幽灵件消失后 0.02s，文字指向空位）
const PENALTY_AT = MISTAKE.at + 0.06;
const PENALTY = 2.0; // 计时器罚时（timer 秒）
const WR_FINAL = 23.87; // 定格显示值
const TIMER_SCALE = (WR_FINAL - PENALTY) / (RUN_END - ITEM_START);
// FIX3 P1：split 栏限 4 条（原第 5 条 room ✔ 出卡低区 + 低对比 + 撞 WR 高潮）——
// 第 5 段完成改由计时器定格变金（#ffd66a + NEW WR 盖章）表达。
const SPLITS = [
  { atItem: 6, label: 'floor ✔' },
  { atItem: 12, label: 'furniture ✔' },
  { atItem: 18, label: 'big pieces ✔' },
  { atItem: 24, label: 'small stuff ✔' },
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

/* ==================== 精修布局（cozy-full）→ 装配表 ==================== */
// 位姿取自 room_shell_A-cozy-full.json（按 assetId 对应）；落件顺序保留 v2 编排
// （v2 ITEMS 的 assetId 序列，含 i19/i20 与 piece-19/piece-20 的历史错位按 assetId 矫正）。
const LAYOUT = JSON.parse(readFileSync(LAYOUT_FILE, 'utf8'));
const POSE_BY_ASSET = new Map(LAYOUT.items.map((it) => [it.assetId, it]));
const ORDER_ASSETS = [
  '25', '28', '26', '27', '30', '29', '01', '02', '05', '06', '11', '07', '08', '04', '03',
  '20', '09', '10', '22', '12', '23', '24', '21', '19', '15', '16', '17', '14', '13', '18',
].map((n) => 'piece-' + n);
if (ORDER_ASSETS.length !== 30 || new Set(ORDER_ASSETS).size !== 30) throw new Error('编排序列异常');
const ITEMS = ORDER_ASSETS.map((assetId, i) => {
  const pose = POSE_BY_ASSET.get(assetId);
  if (!pose) throw new Error(`布局缺 assetId ${assetId}`);
  const { id, ...rest } = pose;
  const start = ITEM_START + STAGGER * i;
  if (i === MISTAKE_IDX) {
    return { id: 'i' + assetId.slice(6), assetId, ...rest, start: start + MISTAKE.delay, mistake: { at: start, dur: MISTAKE.dur, x: MISTAKE.x, y: MISTAKE.y } };
  }
  return { id: 'i' + assetId.slice(6), assetId, ...rest, start, order: i };
});

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
// v4 安全区构图：白卡固定（TikTok 安全区 y∈[240,1260]、右轨 x<900 仅 y>840）
const CARD = { x: 90, y: 250, w: 900, h: 805 };
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  dur: DUR,
  drop: DROP,
  card: CARD,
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
  items: ITEMS,
};

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function srPageInit(payload) {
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
    for (const spec of ['800 58px "Baloo 2 Variable"', '800 44px "Baloo 2 Variable"', '700 28px "Nunito Variable"', '600 44px "Nunito Variable"']) {
      await document.fonts.load(spec, 'Mm');
    }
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
        bctx.save();
        bctx.translate(x + word.width / 2, cy);
        bctx.scale(s, s);
        strokeTextMain(word.w, 0, 0, font, fillFn(i), strokeW, alpha);
        bctx.restore();
        x += word.width + spaceW;
      });
    }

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

    // 画布坐标 → 1080×1920 合成屏坐标（v4：卡内房间图映射，z 为房间图推近倍率）
    function mapPt(px, py, z) {
      const C = payload.card;
      const RW = C.w - 24, RH0 = RW * (H / W);
      const rw = RW * z, rh = RH0 * z;
      const cx = C.x + C.w / 2, cy = C.y + C.h / 2;
      return { x: cx - rw / 2 + (px / W) * rw, y: cy - rh / 2 + (py / H) * rh };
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
    // FIX3 P2：tabular 计时数字——每个字符固定等宽格（advance = '0' 字宽），
    // 消 Baloo 比例字宽（'1' 窄）在整秒弹跳时的视觉抖动（ghost）
    function drawMonoDigits(text, cx, cy) {
      const cw = bctx.measureText('0').width;
      const total = cw * text.length;
      let x = cx - total / 2 + cw / 2;
      for (const ch of text) {
        bctx.fillText(ch, x, cy);
        x += cw;
      }
    }

    // 彩点礼花：确定性粒子（预生成，渲染无状态）——贴纸色板 + 中央喷泉/左右舷炮两波错开
    // v4：舷炮原点 y1400→1230 入安全区（x≤880 <900 右轨内），速度/密度不变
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
    // 波2：左右舷炮 2×19 粒向内喷（错开 1.15s，补纵向覆盖；原点入安全区）
    for (const side of [-1, 1]) {
      for (let i = 0; i < 19; i++) {
        const ang = side === -1 ? -1.05 + (rnd() - 0.5) * 0.7 : -2.1 + (rnd() - 0.5) * 0.7;
        const sp = 560 + rnd() * 520;
        const circle = rnd() < 0.35;
        PARTICLES.push({
          t0: payload.confetti2At + rnd() * 0.2, x: side === -1 ? 120 : 880, y: 1230,
          vx: Math.cos(ang) * sp, vy: Math.sin(ang) * sp,
          g: 980, rot: rnd() * Math.PI, spin: (rnd() - 0.5) * 14,
          w: 8 + rnd() * 12, h: circle ? 0 : 6 + rnd() * 10, circle,
          color: COLORS[Math.floor(rnd() * COLORS.length)], life: 1.8 + rnd() * 0.5,
        });
      }
    }

    function drawComposite(t, placed) {
      const CW = 1080, CH = 1920;
      const C = payload.card;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, CW, CH);
      const gEnd = 1 - clamp01((payload.total - t) / payload.fadeOut);
      bctx.fillStyle = '#12172a';
      bctx.fillRect(0, 0, CW, CH);
      // 轻微暗角
      const vg = bctx.createRadialGradient(540, 960, 420, 540, 960, 1180);
      vg.addColorStop(0, 'rgba(0,0,0,0)'); vg.addColorStop(1, 'rgba(0,0,8,0.5)');
      bctx.fillStyle = vg; bctx.fillRect(0, 0, CW, CH);

      // v4：卡固定，房间图在卡内随 z 轻推近（运镜参数不变：1.0→1.06）
      const z = 1.0 + 0.06 * easeInOut(clamp01(t / payload.total));
      const RW = C.w - 24, RH0 = RW * (H / W);
      const rw = RW * z, rh = RH0 * z;
      const rx = C.x + C.w / 2 - rw / 2, ry = C.y + C.h / 2 - rh / 2;
      bctx.save();
      bctx.shadowColor = 'rgba(0,0,0,0.5)';
      bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 30);
      bctx.fillStyle = '#fffdf8'; bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 30); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(A, rx, ry, rw, rh);
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(255,255,255,0.14)';
      roundRectPath(bctx, C.x + 1.25, C.y + 1.25, C.w - 2.5, C.h - 2.5, 29); bctx.stroke();
      bctx.restore();

      // —— 计时器（v4：右上 y262 入安全区；数字 Baloo 800 + counter_pop 整秒弹跳） ——
      const frozen = t >= payload.runEnd;
      const tv = timerVal(t);
      const tx = 672, ty = 262, tw = 384, th = 126;
      const flash = frozen ? 0.5 + 0.5 * Math.sin((t - payload.runEnd) * 9) : 0;
      const frac = tv - Math.floor(tv);
      const popS = frozen ? 1 + 0.34 * Math.exp(-9 * (t - payload.runEnd)) : 1 + 0.26 * Math.exp(-9 * frac);
      bctx.save();
      roundRectPath(bctx, tx, ty, tw, th, 16);
      bctx.fillStyle = 'rgba(8,12,26,0.9)'; bctx.fill();
      bctx.lineWidth = 3;
      bctx.strokeStyle = frozen ? `rgba(255,214,90,${0.6 + 0.4 * flash})` : 'rgba(93,255,155,0.55)';
      bctx.stroke();
      bctx.fillStyle = '#7c86ab'; bctx.font = '700 24px "Nunito Variable"';
      bctx.textAlign = 'left'; bctx.textBaseline = 'alphabetic';
      bctx.fillText('any%', tx + 20, ty + 34);
      bctx.fillStyle = '#8b93b8';
      bctx.textAlign = 'right';
      bctx.fillText('PB 0:31.02', tx + tw - 18, ty + 34);
      bctx.save();
      bctx.translate(tx + tw / 2, ty + 92); bctx.scale(popS, popS);
      bctx.fillStyle = frozen ? '#ffd66a' : '#5dff9b';
      bctx.font = '800 58px "Baloo 2 Variable"';
      bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
      drawMonoDigits(fmtTimer(tv), 0, 2); // FIX3 P2：tabular 等宽数位，消整秒弹跳的字宽抖动（ghost）
      bctx.restore();
      bctx.restore();

      // —— split 弹窗（v4：底部左侧堆叠 y830 起，y≤1260、右缘 <900；Nunito/Baloo 字体） ——
      let sy = 830;
      for (let si = 0; si < payload.splits.length; si++) {
        const s = payload.splits[si];
        if (t >= s.t) {
          const pop = clamp01((t - s.t) / 0.18);
          const k = 0.7 + 0.3 * easeOutBack(pop);
          bctx.save();
          bctx.globalAlpha = pop;
          bctx.font = '700 28px "Nunito Variable"';
          const text = s.label + ' ' + fmtTimer(s.timer);
          const delta = s.timer - payload.pbSplits[si];
          const dText = (delta < 0 ? '-' : '+') + Math.abs(delta).toFixed(2);
          const w1 = bctx.measureText(text).width;
          bctx.font = '800 28px "Baloo 2 Variable"';
          const w2 = bctx.measureText(dText).width;
          const w = w1 + w2 + 48, h = 56;
          bctx.translate(24 + w / 2, sy + h / 2); bctx.scale(k, k); bctx.translate(-(24 + w / 2), -(sy + h / 2));
          roundRectPath(bctx, 24, sy, w, h, 12);
          bctx.fillStyle = 'rgba(16,22,46,0.94)'; bctx.fill(); // FIX3 P1：chip 底提亮提实
          bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,255,155,0.65)'; bctx.stroke();
          bctx.textAlign = 'left'; bctx.textBaseline = 'middle';
          bctx.font = '700 28px "Nunito Variable"';
          bctx.fillStyle = '#eafff3';
          bctx.fillText(text, 46, sy + h / 2 + 1);
          bctx.font = '800 28px "Baloo 2 Variable"';
          bctx.fillStyle = delta < 0 ? '#5dff9b' : '#ff5a5a';
          bctx.fillText(dText, 46 + w1 + 14, sy + h / 2 + 1);
          bctx.restore();
        }
        sy += 62;
      }

      // —— GO! 闪现（beep 后 0.35s 首件落地；v4 Baloo 800 描边字） ——
      if (t >= payload.goAt - 0.05 && t < payload.itemStart) {
        const gp = clamp01((t - payload.goAt + 0.05) / 0.12);
        bctx.save();
        bctx.globalAlpha = gp * clamp01((payload.itemStart - t) / 0.08);
        bctx.translate(540, 420); bctx.scale(0.8 + 0.2 * easeOutBack(gp), 0.8 + 0.2 * easeOutBack(gp));
        bctx.font = '800 100px "Baloo 2 Variable"';
        bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.lineJoin = 'round'; bctx.miterLimit = 2;
        bctx.strokeStyle = '#171009'; bctx.lineWidth = 10;
        bctx.strokeText('GO!', 0, 0);
        bctx.fillStyle = '#ffd66a';
        bctx.fillText('GO!', 0, 0);
        bctx.restore();
      }

      // —— 开场 hormozi / 件数 / 误操作罚时 / NEW WR 盖章 / 结尾字幕（全部 v4 字效，安全区） ——
      const capA = clamp01(t / 0.4) * clamp01((payload.itemStart + 0.75 - t) / 0.5);
      if (capA > 0.01) {
        drawWordLine('STICKER ROOM SPEEDRUN', 540, 950, '800 58px "Baloo 2 Variable"',
          (i) => (i === 2 ? '#F7C204' : '#ffffff'), 4, capA,
          (i) => { const p = clamp01((t - 0.06 - i * 0.09) / 0.18); return p === 0 ? 0.001 : 0.86 + 0.14 * easeOutBack(p); }, 1);
      }
      if (!frozen && t >= payload.itemStart) {
        const cA = clamp01((t - payload.itemStart) / 0.25);
        strokeTextMain(placed + ' / 30', 540, 445, '800 46px "Baloo 2 Variable"', '#ffffff', 4, cA);
      }
      // FIX3 P2：罚时字跟随失误件（幽灵件仍可见时弹出，锚其视觉中心上方）——
      // 探针实测 piece-12@wPx110 视觉中心 = (mistake.x, mistake.y − rectH/2) ≈ (445, 688)
      if (t >= payload.penaltyAt && t < payload.penaltyAt + 1.0) {
        const mIt = payload.items.find((it) => it.mistake);
        const mH = mIt ? (mIt.wPx / (aspects[mIt.assetId] || 1)) / 2 : 55;
        const mp = mapPt(mIt.mistake.x, mIt.mistake.y - mH, z);
        const p = clamp01((t - payload.penaltyAt) / 0.12);
        const shake = Math.sin((t - payload.penaltyAt) * 60) * 6 * (1 - (t - payload.penaltyAt));
        bctx.save();
        bctx.translate(mp.x + shake, mp.y - 74);
        bctx.font = '800 64px "Baloo 2 Variable"';
        bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.lineJoin = 'round'; bctx.miterLimit = 2;
        bctx.globalAlpha = p * clamp01((payload.penaltyAt + 1.0 - t) / 0.3);
        bctx.strokeStyle = 'rgba(23,16,9,0.9)'; bctx.lineWidth = 8;
        bctx.strokeText('-2.00s', 0, 0);
        bctx.fillStyle = '#ff5a5a';
        bctx.fillText('-2.00s', 0, 0);
        bctx.restore();
      }
      if (frozen) {
        // FIX3 P2：WR 高潮信息分层 stagger——badge 即刻 → 定格时间 +0.15s → vs PB +0.6s
        const p = clamp01((t - payload.runEnd) / 0.22);
        const k = 0.6 + 0.4 * easeOutBack(p);
        const p2 = clamp01((t - payload.runEnd - 0.15) / 0.22);
        const k2 = 0.6 + 0.4 * easeOutBack(p2);
        const p3 = clamp01((t - payload.runEnd - 0.6) / 0.25);
        const k3 = 0.6 + 0.4 * easeOutBack(p3);
        // 05 sticker_badge：NEW WR 盖章（块中心 x650 避开底部 split 堆，y≈870 入字幕带）
        bctx.save();
        bctx.translate(650, 880); bctx.rotate(-0.17 + 0.11 * p); bctx.scale(k, k);
        bctx.globalAlpha = p;
        bctx.font = '800 44px "Baloo 2 Variable"';
        const bw = bctx.measureText('NEW WR').width + 52, bh = 78;
        bctx.shadowColor = 'rgba(0,0,0,0.30)'; bctx.shadowBlur = 0; bctx.shadowOffsetX = 5; bctx.shadowOffsetY = 6;
        roundRectPath(bctx, -bw / 2, -bh / 2, bw, bh, 20); bctx.fillStyle = '#FF8FA3'; bctx.fill();
        bctx.shadowColor = 'transparent';
        bctx.lineWidth = 5; bctx.strokeStyle = '#ffffff'; roundRectPath(bctx, -bw / 2, -bh / 2, bw, bh, 20); bctx.stroke();
        bctx.fillStyle = '#ffffff'; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.fillText('NEW WR', 0, 2);
        bctx.restore();
        if (p2 > 0.01) {
          bctx.save();
          bctx.translate(650, 975); bctx.scale(k2, k2); bctx.globalAlpha = p2;
          strokeTextMain('0:23.87', 0, 0, '800 64px "Baloo 2 Variable"', '#ffd66a', 6, 1);
          bctx.restore();
        }
        if (p3 > 0.01) {
          bctx.save();
          bctx.translate(650, 1043); bctx.scale(k3, k3); bctx.globalAlpha = p3;
          strokeTextMain('vs PB  -7.15', 0, 0, '800 46px "Baloo 2 Variable"', '#5dff9b', 5, 1);
          bctx.restore();
        }
        const eA = clamp01((t - payload.endCapAt) / 0.5);
        if (eA > 0.01) strokeTextMain('beat my time. link in bio.', 540, 1185, '600 44px "Nunito Variable"', '#ffffff', 4, eA);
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
  // ② 落件 pop：短 chirp（AUD2：线性 Hz 阶梯 520-1020 与垫底 C 大调琶音打架（偏差 0.11-1.97
  // 半音随机漂移=脏感）→ 改取同调 C 大调音阶 POPS[i%8]；相位累积；click 噪声加低通）
  const POPS = [523.25, 587.33, 659.25, 783.99, 880, 987.77, 1046.5, 1174.7];
  ITEMS.forEach((it, i) => {
    const t0 = it.start + DUR;
    const f0 = POPS[i % 8];
    let ph = 0, nlp = 0;
    addTone(t0, 0.1, 0.34, (tt) => {
      const env = Math.exp(-tt * 34) * Math.min(1, tt / 0.002);
      const f = f0 + 180 * Math.exp(-tt * 14);
      ph += (2 * Math.PI * f) / SR;
      nlp += 0.12 * (noise() - nlp);
      const s = Math.sin(ph) * env + nlp * env * Math.exp(-tt * 60) * 0.7;
      return [s, s];
    });
  });
  // ③ split 双音上行
  for (const s of SPLITS) {
    addTone(s.t, 0.09, 0.4, (tt) => { const env = Math.exp(-tt * 20) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 659 * tt) * env, Math.sin(2 * Math.PI * 659 * tt) * env]; });
    addTone(s.t + 0.09, 0.14, 0.4, (tt) => { const env = Math.exp(-tt * 16) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 988 * tt) * env, Math.sin(2 * Math.PI * 988 * tt) * env]; });
  }
  // ④ 误操作 buzz（低方波下滑；AUD2：f(t)*tt 直写相位导致末 43ms 相位倒放「打嗝」→ 相位累积）
  {
    let ph = 0;
    addTone(PENALTY_AT, 0.26, 0.4, (tt) => {
      const env = Math.min(1, tt / 0.004) * Math.exp(-tt * 8);
      const f = 150 - 90 * (tt / 0.26);
      ph += (2 * Math.PI * f) / SR;
      const s = square(ph) * 0.8;
      return [s * env, s * env];
    });
  }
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
  // ⑥b 尾声余韵（AUD2 死气修复 7.66-10.05s 全静音）：jingle 落幕后的 C 大调软 pad（C3/E3/G3/C4
  // 慢衰减）+ 低通空气床（lp0.045、LFO 0.3Hz），托住「beat my time.」定格段，无 ≥1s 死气
  {
    [261.63, 329.63, 392.0, 523.25].forEach((f, k) => {
      let ph = 0;
      addTone(RUN_END + 1.15, 2.6, 0.09, (tt) => {
        const env = Math.min(1, tt / 0.4) * Math.exp(-tt * 0.9);
        ph += (2 * Math.PI * f) / SR;
        const v = Math.sin(ph) * env;
        return [v * (k % 2 ? 0.92 : 1), v * (k % 2 ? 1 : 0.92)];
      });
    });
    let lpe = 0;
    addTone(RUN_END + 1.05, 2.7, 0.05, (tt) => {
      lpe += 0.045 * (noise() - lpe);
      const env = Math.min(1, tt / 0.5) * Math.min(1, (2.7 - tt) / 0.4);
      const lfo = 1 + 0.3 * Math.sin(2 * Math.PI * 0.3 * tt);
      const v = lpe * 2.4 * env * lfo;
      return [v, v * 0.9];
    });
  }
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
    const outMp4 = path.join(OUT_DIR, 'speedrun-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧（GO / split 对比 / 误操作罚时 / NEW WR 盖章 / WR 分层 stagger / 舷炮礼花）
    for (const [sec, name] of [[0.62, 'probe-v4-1-go'], [SPLITS[1].t + 0.12, 'probe-v4-2-splitpb'], [PENALTY_AT + 0.08, 'probe-v4-3-mistake'], [RUN_END + 0.45, 'probe-v4-4-wr'], [RUN_END + 0.8, 'probe-v4-6-wr-stagger'], [CONFETTI2_AT + 0.5, 'probe-v4-5-cannons']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // FIX3 放大裁剪：罚时字 vs 幽灵件同框（QA 跟随）+ WR 块分层完成态
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(PENALTY_AT + 0.08), '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=560:340:230:700,scale=1120:680:flags=neighbor', path.join(OUT_DIR, 'qa-v4-penalty-follow.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(RUN_END + 0.9), '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=620:280:340:830,scale=1240:560:flags=neighbor', path.join(OUT_DIR, 'qa-v4-wr-block.png')]);
    // 放大裁剪：计时器区域（新位 y262）+ split 区域（新位 y830 起）（手机小屏可读性自查）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '2.6', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=410:150:650:250,scale=820:300:flags=neighbor', path.join(OUT_DIR, 'probe-v4-zoom-timer.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(SPLITS[3].t + 0.3), '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=520:330:10:820,scale=1040:660:flags=neighbor', path.join(OUT_DIR, 'probe-v4-zoom-splits.png')]);
    // hero 帧：NEW WR 盖章 + 礼花顶点
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(RUN_END + 0.5), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'speedrun-v4-hero.png')]);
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
