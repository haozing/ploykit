#!/usr/bin/env node
/**
 * video-polished.mjs —— TikTok 样片 v2 打磨版（「54 Empty Slots」· Garden Cottage 30 件）。
 *
 * 从 video-sample.mjs 复制改造，零侵入驱动引擎模块链（loadScene → runPipeline → drawFrame）
 * 逐帧出图 + 程序化音效 → ffmpeg MP4。v2 相对 v1：
 *   1) 落件物理感：贴纸从卡片上沿之外入场（行程=着地点 y+余量），重力加速下落，
 *      飞行中随速度纵向拉伸，接触瞬间 squash-stretch（压扁 5-8% 再回弹），
 *      接触点淡椭圆软阴影随高度收缩/变淡，落地后收没；
 *   2) 开场钩子：空房间静帧 <0.3s，钩子字幕 "POV: restocking my tiny cabin" 0.15s 起淡入，
 *      第一张贴纸 0.9s 入场；卡片带 0.7s 落定微推；
 *   3) 声音：保留音阶 ladder（每张落件音高上行、按画面 x 声像定位）+ 收尾 chime，
 *      新增 -30dB 级程序化氛围底（低通噪声 room tone + 三音软 pad），落件声加
 *      高频纸感瞬态 + 低频 thump；
 *   4) 结尾 loop 友好：'full.' 定格后 1.25s 内整场叠化回空房间，镜头回拉到首帧
 *      缩放 → 首尾同帧无缝循环；
 *   5) 节奏渐变：落件间隔 疏→密→疏（余弦包络），计数器升级为 30 格进度点。
 *
 * 用法：node web/scripts/video-polished.mjs
 * 产物：.runtime/videos/polished/polished.mp4（+ frames/、probe-*.png、audio.wav、timeline.json、qa.json）
 *
 * 纪律：src/ 只读；不改 video-sample.mjs / video-sample.html；无外部资产。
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
const VITE_PORT = 5203;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`; // 复用现有宿主页（只读）
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴（节奏渐变：疏→密→疏） ==================== */
const FPS = 20;
const ITEM_START = 0.25; // v2：开场提速——第一件 0.25s 即入场，0.77s 落地，首帧不空转
const DUR = 0.52; // 单件下落时长（s）
const DROP_MARGIN = 170; // 入场起点在画布上沿之外的余量（设计 px）
const N = 30;
const GAPS = [];
for (let i = 0; i < N - 1; i++) {
  const m = 0.5 * (1 - Math.cos((2 * Math.PI * i) / (N - 1))); // 0→1→0 余弦包络
  GAPS.push(0.34 - 0.15 * m); // 0.34s（疏）→ 0.19s（密）→ 0.34s（疏）
}
const STARTS = [];
for (let i = 0; i < N; i++) STARTS.push(i === 0 ? ITEM_START : STARTS[i - 1] + GAPS[i - 1]);
const LAST_LAND = STARTS[N - 1] + DUR;
const SWAP_AT = LAST_LAND + 0.45; // "full." 时刻（chime 同拍）
const FADE_START = SWAP_AT + 1.55; // 结尾叠化起点
const FADE_DUR = 1.25; // 叠化时长（→空房间，loop 缝合）
const TOTAL = FADE_START + FADE_DUR + 0.12;

/* ==================== 槽位装配表（与 v1 同布局，30 件，order 即入场序） ==================== */
const ITEMS = [
  // —— 地毯（地板 decal，打底） ——
  { id: 'i25', assetId: 'piece-25', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.16, v: 0.52, w: 0.28, h: 0.24 },
  { id: 'i28', assetId: 'piece-28', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.38, v: 0.4, w: 0.3, h: 0.26 },
  { id: 'i26', assetId: 'piece-26', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.14, v: 0.7, w: 0.3, h: 0.22 },
  { id: 'i27', assetId: 'piece-27', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.42, v: 0.62, w: 0.3, h: 0.2 },
  { id: 'i30', assetId: 'piece-30', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.64, v: 0.44, w: 0.28, h: 0.18 },
  { id: 'i29', assetId: 'piece-29', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.66, v: 0.2, w: 0.24, h: 0.24 },
  // —— 墙边家具（billboard，沿两墙基线从后到前） ——
  { id: 'i01', assetId: 'piece-01', kind: 'bb', x: 62, y: 568, wPx: 150, yawDeg: 10 },
  { id: 'i02', assetId: 'piece-02', kind: 'bb', x: 158, y: 532, wPx: 160, yawDeg: 6 },
  { id: 'i05', assetId: 'piece-05', kind: 'bb', x: 252, y: 486, wPx: 140, yawDeg: -6 },
  { id: 'i06', assetId: 'piece-06', kind: 'bb', x: 344, y: 448, wPx: 130, yawDeg: 8 },
  { id: 'i11', assetId: 'piece-11', kind: 'bb', x: 532, y: 408, wPx: 105, yawDeg: -10 },
  { id: 'i07', assetId: 'piece-07', kind: 'bb', x: 618, y: 440, wPx: 150, yawDeg: -8 },
  { id: 'i08', assetId: 'piece-08', kind: 'bb', x: 712, y: 484, wPx: 145, yawDeg: 10 },
  { id: 'i04', assetId: 'piece-04', kind: 'bb', x: 795, y: 545, wPx: 155, yawDeg: -8, flipX: true },
  { id: 'i03', assetId: 'piece-03', kind: 'bb', x: 876, y: 585, wPx: 158, yawDeg: 12 },
  // —— 居中立式小件（前后错落） ——
  { id: 'i19', assetId: 'piece-20', kind: 'bb', x: 470, y: 492, wPx: 95, rotationDeg: 4, yawDeg: 6 },
  { id: 'i09', assetId: 'piece-09', kind: 'bb', x: 575, y: 487, wPx: 105, rotationDeg: -6, yawDeg: 12 },
  { id: 'i10', assetId: 'piece-10', kind: 'bb', x: 522, y: 646, wPx: 85, yawDeg: 5 },
  { id: 'i22', assetId: 'piece-22', kind: 'bb', x: 632, y: 668, wPx: 150, yawDeg: -5 },
  { id: 'i12', assetId: 'piece-12', kind: 'bb', x: 700, y: 728, wPx: 110, yawDeg: -6 },
  { id: 'i23', assetId: 'piece-23', kind: 'bb', x: 330, y: 706, wPx: 105, yawDeg: 8 },
  { id: 'i24', assetId: 'piece-24', kind: 'bb', x: 806, y: 692, wPx: 135, rotationDeg: -4, yawDeg: -7, flipX: true },
  { id: 'i21', assetId: 'piece-21', kind: 'bb', x: 398, y: 624, wPx: 70, rotationDeg: 6, yawDeg: 14 },
  { id: 'i20', assetId: 'piece-19', kind: 'bb', x: 245, y: 742, wPx: 110, yawDeg: -9 },
  // —— 墙上装饰：拱窗上沿垂挂 + 左墙净空区（压轴收尾） ——
  { id: 'i15', assetId: 'piece-15', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.28, v: 0.82, w: 0.2, h: 0.16 },
  { id: 'i16', assetId: 'piece-16', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.5, v: 0.84, w: 0.14, h: 0.18 },
  { id: 'i17', assetId: 'piece-17', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.74, v: 0.38, w: 0.14, h: 0.2 },
  { id: 'i14', assetId: 'piece-14', kind: 'decal', faceId: 'B', mountType: 'wall', u: 0.16, v: 0.4, w: 0.15, h: 0.21 },
  // —— 装饰板件（billboard 前景叠贴：贴纸拼贴语义允许 overlap） ——
  { id: 'i13', assetId: 'piece-13', kind: 'bb', x: 900, y: 606, wPx: 82, rotationDeg: 3 },
  { id: 'i18', assetId: 'piece-18', kind: 'bb', x: 648, y: 528, wPx: 88, rotationDeg: -3 },
].map((it, i) => ({
  ...it,
  start: STARTS[i],
  order: i,
  // 声像按画面位置定位（bb 用 x；decal 用 face/UV 估中心）
  pan: it.kind === 'bb' ? Math.max(-0.62, Math.min(0.62, (it.x - 500) / 700))
    : it.faceId === 'A' ? -0.3 : it.faceId === 'B' ? 0.3 : (it.u + it.w / 2 - 0.5) * 0.9,
}));

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const CANVAS = RAW_DOC.scene.scene.canvas; // { x, y } 设计画布（Node 侧读，供 QA 裁剪换算）
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  dur: DUR,
  dropMargin: DROP_MARGIN,
  swapAt: SWAP_AT,
  fadeStart: FADE_START,
  fadeDur: FADE_DUR,
  cardW: 1000,
  hookText: 'POV: restocking my tiny cabin',
  items: ITEMS.map(({ kind, pan, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 程序化音效 v2（无外部资产） ====================
 * 分层：①氛围底（低通噪声 room tone + C3/G3/C4 软 pad，-30dB 量级）
 *      ②落件：音阶 chirp（420→940Hz 上行）×声像 + 高频纸感瞬态 + 低频 thump
 *      ③收尾：C5-G5-C6 chime + 泛音 shimmer + 低八度垫音
 * master：峰值归一到 0.62（≈-4.2dB，不削波）。 */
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
  const bedOut = FADE_START + FADE_DUR; // 氛围底随结尾叠化淡出
  for (let i = 0; i < NF; i++) {
    const t = i / SR;
    lp += 0.045 * (white[i] - lp);
    let bed = lp * 2.4 * 0.02;
    for (let k = 0; k < padF.length; k++) {
      const f = padF[k][0], g = padF[k][1];
      padPhase[k].p += (2 * Math.PI * f) / SR;
      padPhase[k].p2 += (2 * Math.PI * (f + 0.7)) / SR; // 微失谐制造缓慢拍频
      const lfo = 1 + 0.3 * Math.sin(2 * Math.PI * 0.11 * t + k * 2.1);
      const s = (Math.sin(padPhase[k].p) + Math.sin(padPhase[k].p2)) * 0.5;
      bed += s * g * lfo;
    }
    const atk = Math.min(1, t / 1.6);
    const rel = t > FADE_START ? Math.max(0, 1 - (t - FADE_START) / FADE_DUR) : 1;
    const b = bed * atk * rel;
    L[i] += b; R[i] += b;
  }

  // ② 落件（每张：chirp 音阶上行 + 纸感高频瞬态 + thump）
  // v2：同音阶但音色微随机（音高 ±3%、二次/三次谐波量随机）+ 强弱拍（每 5 张一强拍、第 4 张弱拍）
  let rseed = 0x9e3779b9;
  const rnd = () => { rseed = (rseed * 1664525 + 1013904223) & 0x7fffffff; return rseed / 0x7fffffff; };
  landTimes.forEach((t0, i) => {
    const f0 = (420 + ((940 - 420) * i) / Math.max(1, landTimes.length - 1)) * (1 + (rnd() - 0.5) * 0.06);
    const pan = ITEMS[i].pan;
    const beat = i % 5 === 0 ? 1.22 : i % 5 === 3 ? 0.78 : 1.0;
    const g = 0.40 * beat * (0.85 + rnd() * 0.3);
    const h2 = 0.10 + rnd() * 0.14;
    const h3 = rnd() * 0.06;
    add(t0, 0.16, pan, g, (tt) => {
      const env = Math.exp(-tt * 26) * Math.min(1, tt / 0.003);
      const f = f0 + 140 * Math.exp(-tt * 9);
      const ph = 2 * Math.PI * f * tt; // chirp 相位近似（tt 短，误差可忽略）
      const s = Math.sin(ph) * env + Math.sin(ph * 2) * env * h2 + Math.sin(ph * 3) * env * h3;
      return [s, s];
    });
    add(t0, 0.05, pan, 0.26 * beat, (tt, gi) => {
      const env = Math.exp(-tt * 70) * Math.min(1, tt / 0.001);
      const crackle = (white[gi] - white[gi - 1]) * 0.5; // 一阶差分=高通 → 纸感
      return [crackle * env, crackle * env];
    });
    add(t0, 0.09, 0, 0.17 * beat * (0.8 + rnd() * 0.4), (tt) => {
      const env = Math.exp(-tt * 45) * Math.min(1, tt / 0.002);
      const f = 95 - 400 * tt; // 快速下扫
      const s = Math.sin(2 * Math.PI * Math.max(50, f) * tt) * env;
      return [s, s];
    });
  });

  // ③ 收尾 chime（full. 同拍）：C5-G5-C6 + C7 shimmer + C4 垫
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

  // master：峰值归一 → 软限幅 → 收到 0.62（≈-4.2dB 峰值，不削波）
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
  buf.writeUInt16LE(1, 20); // PCM
  buf.writeUInt16LE(2, 22); // stereo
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
    const raw = payload.docJson; // JSON 真身由 Node 读盘传入（public 镜像无 JSON）
    const resolved = P.normalizeProject(raw); // setDesignCanvas 注入画布
    // 贴图：注册清单 → 按需拉取场景引用子集 → 等落定 → 硬校验真身（防灰图）
    await T.initSprites(resolved.assets.map((a) => ({ id: a.assetId, src: a.src })));
    const usedIds = [...new Set(payload.items.map((i) => i.assetId))];
    for (const id of usedIds) T.ensureSprite(id);
    await T.awaitSprites(usedIds);
    const missing = usedIds.filter((id) => T.getTexture(id) === null);
    if (missing.length > 0) throw new Error('贴图缺失: ' + missing.join(','));
    const aspects = {};
    for (const id of usedIds) aspects[id] = T.getSpriteAspect(id) ?? 1;
    // 房间壳
    R.setRoomShell(resolved.background);
    await R.roomShellReady();
    // 场景与面几何（几何静态，faces 只派生一次）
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
    const easeInOut = (t) => t * t * (3 - 2 * t);
    // 接触脉冲：快速起、指数收的单峰（squash 用）
    const pulse = (tau, d, dec) => (tau <= 0 || tau >= d) ? 0 : Math.sin((Math.PI * tau) / d) * Math.exp(-dec * tau);

    // 单件动画态（v2 物理）：billboard 重力下落 + 速度拉伸 + 落地 squash-stretch；
    // decal 原位中心生长（easeOutBack）+ 落地一拍纵向压扁（锚 UV 底边）。
    // 深度键仍是着地点 y（y 大者后绘）——飞行中 y 变小 → 暂时画在更后层，物理上等价"还在远处"。
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      const p = clamp01((t - it.start) / payload.dur);
      const tau = t - it.start - payload.dur; // 落地后经过时间（<0 = 飞行中）
      if (base.renderMode === 'billboard') {
        const drop = base.y + payload.dropMargin; // 起点恒在画布上沿之外
        const fallOff = drop * (1 - p * p); // 重力加速（easeInQuad）：offset = drop·(1-p²)
        const speedN = clamp01((2 * p * drop) / payload.dur / 2800); // 归一速度
        const s0 = Math.min(0.09, 0.085 * (2 * drop) / payload.dur / 2800); // 触底瞬间残留拉伸
        let sy, sx, rot;
        if (tau < 0) {
          sy = 1 + s0 * p * p; // 速度越快纵向拉伸越明显
          sx = 1 - 0.5 * s0 * p * p;
          rot = (base.rotationDeg ?? 0) * (1 - p * p);
        } else {
          const p1 = pulse(tau, 0.12, 5); // 压扁一拍（20fps 下占 2-3 帧，峰值≈8%）
          const p2 = pulse(tau - 0.13, 0.18, 8); // 回弹（轻微过冲）
          sy = 1 + s0 * Math.exp(-16 * tau) - 0.10 * p1 + 0.035 * p2;
          sx = 1 - 0.5 * s0 * Math.exp(-16 * tau) + 0.052 * p1 - 0.018 * p2;
          rot = 0;
        }
        // 校验器要求 y ∈ [0,H]：入场地（gyNow<0）段用 liftPx 把可视着地点抬到画布外
        // （渲染位 = y − liftPx，深度键仍读 y → 飞行件暂沉底，物理等价"还在高处"）
        const gyNow = base.y - fallOff;
        const yv = Math.max(0, gyNow);
        return {
          ...base, gy: base.y,
          wPx: base.wPx * sx, aspectPx: (base.aspectPx * sx) / sy, // 高=宽/aspectPx → 独立控高
          y: yv, liftPx: yv - gyNow, rotationDeg: rot,
        };
      }
      // decal：中心生长 + 落地压扁（h 收缩锚底边 v；u/v 为外接矩形左下角）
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

    // 相机：0.7s 落定微推（0.985→1）→ 全片缓推至 1.055 → chime 处 overshoot ±0.02 →
    // 结尾叠化期回拉到 1.015（=首帧缩放，loop 缝合）
    function zOf(t) {
      const settle = 0.015 * (1 - easeOutCubic(clamp01(t / 0.7)));
      const push = 0.055 * clamp01(t / payload.swapAt);
      let z = 1 + settle + push;
      const bt = (t - payload.swapAt) / 0.55;
      if (bt > 0 && bt < 1) z += 0.02 * Math.sin(Math.PI * bt);
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      if (fp > 0) z = 1.015 + (z - 1.015) * (1 - fp);
      return z;
    }

    // v2 极缓镜头漂移：sin 半周期首尾归零，叠化期随 (1-fp) 收敛 → loop 缝合不受影响
    function driftOf(t) {
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      const k = 1 - fp;
      return { dx: 7.0 * Math.sin((Math.PI * t) / payload.total) * k, dy: 3.0 * Math.sin((2 * Math.PI * t) / payload.total) * k };
    }

    function drawComposite(t, placed) {
      const W = 1080, H = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, W, H);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, W, H);
      const z = zOf(t);
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      const dw = payload.cardW * z, dh = (A.height / A.width) * dw;
      const dr = driftOf(t);
      const cx = 540 + dr.dx, cy = 930 + dr.dy;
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
      if (fp > 0) bctx.drawImage(E, dx, dy, dw, dh); // 结尾叠化：空房间打底
      bctx.globalAlpha = 1 - fp;
      bctx.drawImage(A, dx, dy, dw, dh);
      bctx.globalAlpha = 1;
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx, dx + 1.25, dy + 1.25, dw - 2.5, dh - 2.5, 29); bctx.stroke();
      bctx.restore();
      // 字幕/计数层（首帧 alpha=0、结尾随叠化归零 → 首尾同帧）
      const capAlpha = clamp01((t - 0.15) / 0.55);
      const outA = capAlpha * (1 - fp);
      if (outA > 0.01) {
        if (t < payload.swapAt) {
          pill(bctx, payload.hookText, 540, 168, '600 46px system-ui, sans-serif', 32, outA);
        } else {
          const pulse2 = 1 + 0.14 * Math.exp(-8 * (t - payload.swapAt));
          pill(bctx, 'full.', 540, 168, '700 ' + Math.round(58 * pulse2) + 'px system-ui, sans-serif', 40, outA);
        }
        // 计数：数字 + 30 格进度点（最新一颗 pop）
        bctx.save(); bctx.globalAlpha = 0.85 * outA;
        bctx.font = '600 33px system-ui, sans-serif';
        bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
        bctx.fillText(placed + ' / 30', 540, 1746);
        bctx.restore();
        const pitch = 16.4, r0 = 5.2, x0 = 540 - ((30 - 1) * pitch) / 2;
        for (let i = 0; i < 30; i++) {
          const filled = i < placed;
          let r = r0;
          if (filled && i === placed - 1) r = r0 * (1 + 0.9 * Math.exp(-6 * (t - (payload.items[i].start + payload.dur))));
          bctx.save(); bctx.globalAlpha = (filled ? 0.9 : 0.22) * outA;
          bctx.fillStyle = filled ? '#6b5439' : '#6b5439';
          bctx.beginPath(); bctx.arc(x0 + i * pitch, 1806, r, 0, Math.PI * 2); bctx.fill();
          bctx.restore();
        }
        bctx.save(); bctx.globalAlpha = 0.55 * outA;
        bctx.font = '500 27px system-ui, sans-serif';
        bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center';
        bctx.fillText('made with sticker scene maker', 540, 1878);
        bctx.restore();
        // v2 小 CTA：'full.' 时刻淡入，与 made-with 行并列，不喧宾夺主
        const ctaA = clamp01((t - payload.swapAt) / 0.4) * outA;
        if (ctaA > 0.01) {
          bctx.save(); bctx.globalAlpha = 0.72 * ctaA;
          bctx.font = '600 29px system-ui, sans-serif';
          bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center';
          bctx.fillText('make your own — link in bio', 540, 1840);
          bctx.restore();
        }
      }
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
      window.__dbgLog = [];
      for (const st of states) {
        if (st.renderMode !== 'billboard') continue;
        const tau = t - st.start - payload.dur;
        if (tau > 0.38) continue;
        const drop = st.gy + payload.dropMargin;
        let h01, alpha, scale;
        if (tau < 0) {
          const p = clamp01((t - st.start) / payload.dur);
          h01 = 1 - p * p; // 剩余高度占比
          alpha = 0.45 * (1 - 0.55 * h01) * clamp01((t - st.start) / 0.10 + 0.55);
          scale = 1 + 1.0 * h01;
        } else {
          alpha = 0.45 * Math.exp(-tau * 8) * (1 + 0.25 * Math.exp(-tau * 6));
          scale = 1 + 0.16 * Math.exp(-tau * 7);
        }
        const rx = st.wPx * 0.56 * scale;
        window.__dbgLog.push({ id: st.id, x: st.x, gy: st.gy, rx, alpha });
        // multiply 混合：对地板与相邻物件底缘都是自然 AO；核心密、边缘散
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
      window.__dbgStates = states;
      drawComposite(t, placed);
      return B.toDataURL('image/jpeg', 0.92);
    };
    window.__vsReady = true;
    // SHADOW_PROBE=1 时的诊断钩子：像素采样 / 上下文状态 / 独立椭圆复现
    window.__dbg = {
      sample: (x, y) => { const d = actx.getImageData(x, y, 1, 1).data; return [d[0], d[1], d[2], d[3]]; },
      state: () => { const tf = actx.getTransform(); return [tf.a, tf.b, tf.c, tf.d, tf.e, tf.f]; },
      ellipseTest: () => {
        const c2 = document.createElement('canvas'); c2.width = 200; c2.height = 200;
        const g = c2.getContext('2d');
        g.fillStyle = '#d2a76a'; g.fillRect(0, 0, 200, 200);
        const x = 100, y = 100, rx = 60;
        const g2 = g.createRadialGradient(x, y, 0, x, y, rx);
        g2.addColorStop(0, 'rgba(55,42,24,0.35)');
        g2.addColorStop(1, 'rgba(55,42,24,0)');
        g.save();
        g.translate(x, y); g.scale(1, 0.30); g.translate(-x, -y);
        g.fillStyle = g2;
        g.beginPath(); g.arc(x, y, rx, 0, Math.PI * 2); g.fill();
        g.restore();
        const d = g.getImageData(x, y, 1, 1).data;
        return [d[0], d[1], d[2], d[3]];
      },
      trace: (id) => {
        const st = (window.__dbgStates || []).find((s) => s.id === id);
        if (!st) return null;
        const t = 6.068;
        const tau = t - st.start - payload.dur;
        const drop = st.gy + payload.dropMargin;
        let h01, alpha, scale;
        if (tau < 0) {
          const p = clamp01((t - st.start) / payload.dur);
          h01 = 1 - p * p;
          alpha = 0.27 * (1 - 0.70 * h01) * clamp01((t - st.start) / 0.10 + 0.55);
          scale = 1 + 1.15 * h01;
        } else {
          alpha = 0.27 * Math.exp(-tau * 8) * (1 + 0.3 * Math.exp(-tau * 6));
          scale = 1 + 0.18 * Math.exp(-tau * 7);
        }
        return { id: st.id, renderMode: st.renderMode, x: st.x, gy: st.gy, y: st.y, wPx: st.wPx, tau, alpha, scale, rx: st.wPx * 0.56 * scale };
      },
      manualShadow: () => {
        const x = 632, y = 668, rx = 107;
        const g2 = actx.createRadialGradient(x, y, 0, x, y, rx);
        g2.addColorStop(0, 'rgba(55,42,24,0.35)');
        g2.addColorStop(1, 'rgba(55,42,24,0)');
        actx.save();
        actx.translate(x, y); actx.scale(1, 0.30); actx.translate(-x, -y);
        actx.fillStyle = g2;
        actx.beginPath(); actx.arc(x, y, rx, 0, Math.PI * 2); actx.fill();
        actx.restore();
        return window.__dbg.sample(x, y + 4);
      },
    };
    return { ok: true, canvas: { w: W, h: H }, aspects };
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
  const child = spawn('npx vite --port 5203 --strictPort --host 127.0.0.1', {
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

/* ==================== QA 辅助：合成坐标 → ffmpeg 裁剪参数 ==================== */
function zOfNode(t) {
  const settle = 0.015 * (1 - (1 - Math.pow(1 - Math.min(1, t / 0.7), 3)));
  const push = 0.055 * Math.max(0, Math.min(1, t / SWAP_AT));
  let z = 1 + settle + push;
  const bt = (t - SWAP_AT) / 0.55;
  if (bt > 0 && bt < 1) z += 0.02 * Math.sin(Math.PI * bt);
  const fp = Math.max(0, Math.min(1, (t - FADE_START) / FADE_DUR));
  if (fp > 0) z = 1.015 + (z - 1.015) * (1 - fp);
  return z;
}
function cropAt(t, cx, cy, cw, ch) {
  const z = zOfNode(t);
  const fp = Math.max(0, Math.min(1, (t - FADE_START) / FADE_DUR));
  const dr = { dx: 7.0 * Math.sin((Math.PI * t) / TOTAL) * (1 - fp), dy: 3.0 * Math.sin((2 * Math.PI * t) / TOTAL) * (1 - fp) };
  const dw = 1000 * z, dh = (CANVAS.y / CANVAS.x) * dw;
  const dx = 540 + dr.dx - dw / 2, dy = 930 + dr.dy - dh / 2;
  const k = dw / CANVAS.x; // 画布→屏幕缩放：卡宽 1000z 对应画布 CANVAS.x 宽
  const sx = dx + cx * k, sy = dy + cy * k;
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
  console.log(`[plan] 片长 ${TOTAL.toFixed(2)}s @${FPS}fps | 首件 ${ITEM_START}s 入场 | 末件落地 ${LAST_LAND.toFixed(2)}s | full. ${SWAP_AT.toFixed(2)}s | 叠化 ${FADE_START.toFixed(2)}–${(FADE_START + FADE_DUR).toFixed(2)}s`);
  console.log('[prep] 启动 vite (port 5203)…');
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

    if (process.env.SHADOW_PROBE) {
      const probe = await page.evaluate(() => {
        const url = window.__renderFrame(5.95); // 与渲染帧完全同参
        const actxPx = window.__dbg.sample(700, 732);
        return new Promise((resolve) => {
          const img = new Image();
          img.onload = () => {
            const c = document.createElement('canvas'); c.width = img.width; c.height = img.height;
            const g = c.getContext('2d');
            g.drawImage(img, 0, 0);
            const d = g.getImageData(777, 1251, 1, 1).data; // 画布(700,728)在合成画布上的屏幕位（k=1000z/960）
            resolve({ actxPx, jpegPx: [d[0], d[1], d[2], d[3]], size: [img.width, img.height], dbgLog: window.__dbgLog });
          };
          img.src = url;
        });
      });
      console.log('[probe]', JSON.stringify(probe, null, 1));
      console.log('[probe] 期望：atShadow 明显暗于 control（若 manual 暗而 atShadow 亮 → 循环逻辑 bug；若 manual 也亮 → drawFrame 后上下文状态损坏）');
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
      items: ITEMS.map((it) => ({ id: it.id, assetId: it.assetId, kind: it.kind, x: it.x, y: it.y, start: Number(it.start.toFixed(3)), land: Number((it.start + DUR).toFixed(3)) })),
    }, null, 2));
    // QA 裁剪清单：squash 特写（两件不同落点）+ 进度点行
    const sq1 = ITEMS.find((it) => it.id === 'i22');
    const sq2 = ITEMS.find((it) => it.id === 'i10');
    const qa = {
      probes: [[0.45, 'probe-1-hook'], [2.3, 'probe-2-early'], [5.0, 'probe-3-mid'], [SWAP_AT + 0.3, 'probe-4-full'], [FADE_START + 0.7, 'probe-5-fade'], [TOTAL - 0.08, 'probe-6-end']],
      crops: [
        { t: Number((sq1.start + DUR + 0.045).toFixed(3)), name: 'crop-squash-i22', vf: cropAt(sq1.start + DUR + 0.045, sq1.x, sq1.y - 60, 460, 340) },
        { t: Number((sq2.start + DUR + 0.045).toFixed(3)), name: 'crop-squash-i10', vf: cropAt(sq2.start + DUR + 0.045, sq2.x, sq2.y - 50, 440, 320) },
        { t: Number((SWAP_AT + 0.35).toFixed(3)), name: 'crop-dots', vf: cropAt(SWAP_AT + 0.35, 540, 1770, 660, 170) },
      ],
    };
    writeFileSync(path.join(OUT_DIR, 'qa.json'), JSON.stringify(qa, null, 2));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'polished-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '160k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧 + 放大裁剪（供人工目检）
    for (const [sec, name] of qa.probes) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    for (const c of qa.crops) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(c.t), '-i', outMp4, '-frames:v', '1', '-vf', c.vf + ',scale=iw*2:-1', path.join(OUT_DIR, `${c.name}.png`)]);
    }
    const vol = spawnSync('ffmpeg', ['-i', outMp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const vmax = /max_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const vmean = /mean_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    // v2 hero 帧（'full.' 定格最饱满时刻）+ loop 缝验证（首帧 vs 末帧 PSNR）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(SWAP_AT + 0.55), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'polished-v2-hero.png')]);
    const f1 = path.join(FRAME_DIR, 'frame_00001.jpg');
    const fN = path.join(FRAME_DIR, `frame_${String(nFrames).padStart(5, '0')}.jpg`);
    const ps = spawnSync('ffmpeg', ['-loglevel', 'info', '-i', f1, '-i', fN, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const pm = /average:([^\s]+)/.exec(ps.stderr || '');
    console.log(`[loop] 首末帧 PSNR = ${pm ? pm[1] : '?'} dB（inf=逐位无缝）`);
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}`);
    console.log(`[done] ${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(2)}s，${nFrames} 帧 @${FPS}fps，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s`);
    console.log(`[audio] max_volume=${vmax ? vmax[1] : '?'} dB，mean_volume=${vmean ? vmean[1] : '?'} dB`);
    console.log(`[audio] land 拍点（前 8）: ${ITEMS.slice(0, 8).map((it) => (it.start + DUR).toFixed(2)).join(', ')} …`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
