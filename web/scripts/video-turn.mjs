#!/usr/bin/env node
/**
 * video-turn.mjs v2 —— TikTok 概念片③「眨眼即动 Weeping Angel」。
 *
 * v1 失败根因：引擎 billboard yaw 钳 ±20°，"集体转头"形变太细微（A/B 对比图证实不可读）。
 * v2 pivot：把"细微"变成恐怖片核心语法——离散状态跳变。0-2s 房间静置 + 字幕
 * "the stickers move when you're not looking."；随后 4 次"眨眼"（白闪 2 帧，间隔渐短），
 * 每次眨眼：更多 billboard 醒来（yaw 侧对 → 0 正对）+ 已醒物件向镜头/房间中线爬近一步
 * （y+10、x±7 朝中线）+ 镜头整体推近 3%；眨眼之间画面完全静止（心跳/tick 渐密）。
 * 最后一次眨眼：全员正对 + 再爬一步 + zoom punch + 静默一拍 + choir hit + 字幕
 * "they know you're watching."。decal 不动（墙是安全的）。
 * 与 v1 的差异逻辑：v1 把"转头"当连续动画做（受 ±20° 钳制失败）；v2 把运动全部折叠进
 * 眨眼瞬间（状态跳变），位移（爬近）取代角度成为主信号——引擎静态渲染强项 + 观众记忆差。
 *
 * 用法：node web/scripts/video-turn.mjs（串行使用 vite :5204）
 * 产物：.runtime/videos/turn/turn-v2.mp4（+ frames/、probe-*.png、audio.wav、hero 帧）
 * 纪律：src/ 只读；不改现有样片文件；不 git commit。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'turn');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5204; // 本 agent 专用端口（spawn 字符串用同一常量插值）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表 ==================== */
const FPS = 20;
const TOTAL = 12.0;
const BLINKS = [2.0, 3.5, 4.9, 6.2]; // 4 次常规眨眼（间隔 1.5/1.4/1.3 渐短）
const FINAL = 7.5; // 最后一次眨眼：全员正对 + punch + 静默拍
const CHOIR_T = 8.1; // 静默 0.6s 后 choir hit
const CAP2_T = 8.35;
const ALL_BLINKS = [...BLINKS, FINAL];

const ITEMS = [
  { id: 'i25', assetId: 'piece-25', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.16, v: 0.52, w: 0.28, h: 0.24 },
  { id: 'i28', assetId: 'piece-28', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.38, v: 0.4, w: 0.3, h: 0.26 },
  { id: 'i26', assetId: 'piece-26', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.14, v: 0.7, w: 0.3, h: 0.22 },
  { id: 'i27', assetId: 'piece-27', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.42, v: 0.62, w: 0.3, h: 0.2 },
  { id: 'i30', assetId: 'piece-30', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.64, v: 0.44, w: 0.28, h: 0.18 },
  { id: 'i29', assetId: 'piece-29', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.66, v: 0.2, w: 0.24, h: 0.24 },
  { id: 'i01', assetId: 'piece-01', kind: 'bb', x: 62, y: 568, wPx: 150, yawDeg: 10, blinkGroup: 3 },
  { id: 'i02', assetId: 'piece-02', kind: 'bb', x: 158, y: 532, wPx: 160, yawDeg: 6, blinkGroup: 2 },
  { id: 'i05', assetId: 'piece-05', kind: 'bb', x: 252, y: 486, wPx: 140, yawDeg: -6, blinkGroup: 1 },
  { id: 'i06', assetId: 'piece-06', kind: 'bb', x: 344, y: 448, wPx: 130, yawDeg: 8, blinkGroup: 1 },
  { id: 'i11', assetId: 'piece-11', kind: 'bb', x: 532, y: 408, wPx: 105, yawDeg: -10, blinkGroup: 1 },
  { id: 'i07', assetId: 'piece-07', kind: 'bb', x: 618, y: 440, wPx: 150, yawDeg: -8, blinkGroup: 1 },
  { id: 'i08', assetId: 'piece-08', kind: 'bb', x: 712, y: 484, wPx: 145, yawDeg: 10, blinkGroup: 1 },
  { id: 'i04', assetId: 'piece-04', kind: 'bb', x: 795, y: 545, wPx: 155, yawDeg: -8, flipX: true, blinkGroup: 2 },
  { id: 'i03', assetId: 'piece-03', kind: 'bb', x: 876, y: 585, wPx: 158, yawDeg: 12, blinkGroup: 2 },
  { id: 'i19', assetId: 'piece-20', kind: 'bb', x: 470, y: 492, wPx: 95, rotationDeg: 4, yawDeg: 6, blinkGroup: 2 },
  { id: 'i09', assetId: 'piece-09', kind: 'bb', x: 575, y: 487, wPx: 105, rotationDeg: -6, yawDeg: 12, blinkGroup: 2 },
  { id: 'i10', assetId: 'piece-10', kind: 'bb', x: 522, y: 646, wPx: 85, yawDeg: 5, blinkGroup: 3 },
  { id: 'i22', assetId: 'piece-22', kind: 'bb', x: 632, y: 668, wPx: 150, yawDeg: -5, blinkGroup: 3 },
  { id: 'i12', assetId: 'piece-12', kind: 'bb', x: 700, y: 728, wPx: 110, yawDeg: -6, blinkGroup: 4 },
  { id: 'i23', assetId: 'piece-23', kind: 'bb', x: 330, y: 706, wPx: 105, yawDeg: 8, blinkGroup: 4 },
  { id: 'i24', assetId: 'piece-24', kind: 'bb', x: 806, y: 692, wPx: 135, rotationDeg: -4, yawDeg: -7, flipX: true, blinkGroup: 4 },
  { id: 'i21', assetId: 'piece-21', kind: 'bb', x: 398, y: 624, wPx: 70, rotationDeg: 6, yawDeg: 14, blinkGroup: 3 },
  { id: 'i20', assetId: 'piece-19', kind: 'bb', x: 245, y: 742, wPx: 110, yawDeg: -9, blinkGroup: 4 },
  { id: 'i15', assetId: 'piece-15', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.28, v: 0.82, w: 0.2, h: 0.16 },
  { id: 'i16', assetId: 'piece-16', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.5, v: 0.84, w: 0.14, h: 0.18 },
  { id: 'i17', assetId: 'piece-17', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.74, v: 0.38, w: 0.14, h: 0.2 },
  { id: 'i14', assetId: 'piece-14', kind: 'decal', faceId: 'B', mountType: 'wall', u: 0.16, v: 0.4, w: 0.15, h: 0.21 },
  { id: 'i13', assetId: 'piece-13', kind: 'bb', x: 900, y: 606, wPx: 82, rotationDeg: 3, blinkGroup: 3 },
  { id: 'i18', assetId: 'piece-18', kind: 'bb', x: 648, y: 528, wPx: 88, rotationDeg: -3, blinkGroup: 3 },
];

// 侧对 yaw：按房间中线分左右两束、各朝一侧转开 ±17~20（渲染器钳 ±20，取上限）
function mulberry32(seed) {
  let a = seed >>> 0;
  return () => {
    a |= 0; a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const rnd = mulberry32(0x7ea110);
const ITEMS_FULL = ITEMS.map((it) => {
  if (it.kind !== 'bb') return { ...it, start: 0 };
  const sideYaw = (it.x < 480 ? -1 : 1) * (17 + Math.round(rnd() * 3));
  return { ...it, start: 0, sideYaw };
});

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  blinks: ALL_BLINKS,
  finalBlink: FINAL,
  cap2At: CAP2_T,
  cap1: "the stickers move when you're not looking.",
  cap2: "they know you're watching.",
  cardW: 1000,
  items: ITEMS_FULL.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 程序化音效：心跳/钟摆渐密 + 眨眼玻璃轻响 + 静默拍 + choir hit ==================== */
function buildWav() {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 24680;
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
  // 1) 心跳：lub-dub，间隔 1.15→0.40 渐密、渐强渐升频；最后一次 lub 在 FINAL 前 0.15s，之后静默
  const LUBS = [1.0, 2.15, 3.2, 4.15, 5.0, 5.75, 6.4, 6.95, 7.35];
  LUBS.forEach((tLub, k) => {
    const g = 0.2 + 0.22 * (k / (LUBS.length - 1));
    const f = 48 + 10 * (k / (LUBS.length - 1));
    let ph = 0;
    add(tLub, 0.3, 0, g, (tt) => {
      const env = Math.exp(-tt * 16) * Math.min(1, tt / 0.004);
      ph += (2 * Math.PI * (f * (1 - 0.25 * Math.min(1, tt / 0.3)))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
    let ph2 = 0;
    add(tLub + 0.2, 0.25, 0, g * 0.72, (tt) => {
      const env = Math.exp(-tt * 20) * Math.min(1, tt / 0.004);
      ph2 += (2 * Math.PI * (f * 0.92 * (1 - 0.25 * Math.min(1, tt / 0.25)))) / SR;
      return [Math.sin(ph2) * env, Math.sin(ph2) * env];
    });
  });
  // 2) 钟摆 tick：lub 间隔中点一记，高频短促（与心跳一起渐密）
  for (let k = 0; k < LUBS.length - 1; k++) {
    const tt0 = (LUBS[k] + LUBS[k + 1]) / 2;
    add(tt0, 0.04, k % 2 ? 0.25 : -0.25, 0.11, (t) => {
      const env = Math.exp(-t * 80) * Math.min(1, t / 0.001);
      return [Math.sin(2 * Math.PI * 1450 * t) * env, Math.sin(2 * Math.PI * 1450 * t) * env];
    });
  }
  // 3) 每次眨眼一声玻璃轻响（双 ding，左右交替），最后一次更亮
  ALL_BLINKS.forEach((bt, k) => {
    const pan = k % 2 ? 0.3 : -0.3;
    const g = k === ALL_BLINKS.length - 1 ? 0.22 : 0.15;
    add(bt, 0.08, pan, g, (tt) => {
      const env = Math.exp(-tt * 42) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * 2093 * tt) * env, Math.sin(2 * Math.PI * 2093 * tt) * env];
    });
    add(bt + 0.07, 0.1, pan, g * 0.85, (tt) => {
      const env = Math.exp(-tt * 36) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * 2793 * tt) * env, Math.sin(2 * Math.PI * 2793 * tt) * env];
    });
  });
  // 4) choir hit @CHOIR_T：C 大三和弦叠 + 八度 + 亚低频砰 + 空气瞬态
  [261.63, 262.4, 329.63, 330.3, 392.0, 523.25, 524.1].forEach((f, k) => {
    let ph = 0;
    add(CHOIR_T, 1.9, (k % 3 - 1) * 0.18, 0.19, (tt) => {
      const env = Math.min(1, tt / 0.02) * Math.exp(-tt * 3.0);
      const vib = 1 + 0.008 * Math.sin(2 * Math.PI * 5 * tt);
      ph += (2 * Math.PI * f * vib) / SR;
      const s = Math.sin(ph) * env + Math.sin(ph * 2) * env * 0.15;
      return [s, s];
    });
  });
  {
    let ph = 0;
    add(CHOIR_T, 0.5, 0, 0.5, (tt) => {
      const env = Math.exp(-tt * 9) * Math.min(1, tt / 0.003);
      ph += (2 * Math.PI * (64 * (1 - 0.3 * Math.min(1, tt / 0.4)))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  }
  {
    let lp = 0;
    add(CHOIR_T, 0.3, 0, 0.4, (tt) => {
      const x = noise();
      lp += 0.2 * (x - lp);
      const env = Math.exp(-tt * 26) * Math.min(1, tt / 0.002);
      return [lp * env, lp * env];
    });
  }
  // 5) 尾段轻垫：Cmaj 极低音量慢垫（8.8s 起）
  [130.81, 196.0, 261.63].forEach((f, k) => {
    let ph = 0;
    add(8.8, TOTAL - 8.8, k % 2 ? 0.12 : -0.12, 0.075, (tt) => {
      const env = Math.min(1, tt / 0.8) * Math.exp(-Math.max(0, tt - (TOTAL - 8.8 - 0.9)) * 2.5);
      ph += (2 * Math.PI * f) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  });
  // master：软限幅 + 峰值归一化到 -4.2dB + 尾部淡出
  const fade = Math.floor(0.7 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i]) * g;
    Rch[i] = Math.tanh(Rch[i]) * g;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const norm = peak > 0 ? 0.62 / peak : 1;
  for (let i = 0; i < N; i++) { L[i] *= norm; Rch[i] *= norm; }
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
    const easeInOut = (t) => t * t * (3 - 2 * t);
    const easeOutCubic = (t) => 1 - Math.pow(1 - t, 3);

    const blinkCount = (t) => {
      let n = 0;
      for (const b of payload.blinks) if (t >= b) n++;
      return n;
    };

    // 眨眼即动：billboard 醒来后 yaw 正对 + 每次眨眼向镜头爬近一步（y+10、x±7 朝中线）；decal 永不动
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      if (base.renderMode !== 'billboard') return base;
      const bc = blinkCount(t);
      if (bc < base.blinkGroup) return { ...base, yawDeg: base.sideYaw ?? 0 };
      const creeps = bc - base.blinkGroup + 1;
      const x = Math.max(20, Math.min(940, base.x + (base.x < 480 ? 7 : -7) * creeps));
      const y = Math.min(845, base.y + 10 * creeps);
      return { ...base, yawDeg: 0, x, y };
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

    // 镜头：眨眼间完全静止（每眨一步 +3%）；最后一次眨眼 punch 1.24 → settle 1.16 → 缓拉回 1.03
    function zoomAt(t) {
      if (t < payload.finalBlink) return 1.0 + 0.03 * blinkCount(t);
      if (t < payload.finalBlink + 0.25) return 1.12 + 0.12 * easeOutCubic((t - payload.finalBlink) / 0.25);
      if (t < 8.2) return 1.24 - 0.08 * easeInOut((t - payload.finalBlink - 0.25) / 0.45);
      return 1.16 - 0.13 * easeInOut(clamp01((t - 8.2) / 3.0));
    }

    function drawComposite(t) {
      const CW = 1080, CH = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, CW, CH);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, CW, CH);
      const z = zoomAt(t);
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
      // 字幕层：cap1 渐隐于最后一次眨眼前；cap2 在 choir hit 后出现
      const a1 = clamp01(t / 0.5) * (1 - clamp01((t - 6.5) / 0.4));
      if (a1 > 0.01) pill(bctx, payload.cap1, 540, 168, '600 46px system-ui, sans-serif', 34, a1);
      if (t >= payload.cap2At) {
        const a2 = clamp01((t - payload.cap2At) / 0.45);
        pill(bctx, payload.cap2, 540, 168, '700 54px system-ui, sans-serif', 36, a2);
      }
      bctx.save(); bctx.globalAlpha = 0.55 * clamp01(t / 0.6);
      bctx.font = '500 27px system-ui, sans-serif';
      bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center';
      bctx.fillText('made with sticker scene maker', 540, 1878);
      bctx.restore();
      // 白闪：每次眨眼 2 帧（全亮 → 半衰），最后一次更亮
      for (const bt of payload.blinks) {
        const dtb = t - bt;
        if (dtb < 0 || dtb >= 0.1) continue;
        const isFinal = bt === payload.finalBlink;
        const fa = dtb < 0.05 ? (isFinal ? 0.95 : 0.8) : (isFinal ? 0.45 : 0.32);
        bctx.save();
        bctx.globalAlpha = fa;
        bctx.fillStyle = '#ffffff';
        bctx.fillRect(0, 0, CW, CH);
        bctx.restore();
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
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件，片长 ${TOTAL.toFixed(2)}s @${FPS}fps，眨眼 ${PAYLOAD.blinks.join('/')}s`);
    if (jsErrors.length > 0) console.log(`[warn] 初始化期 console error ×${jsErrors.length}：${jsErrors[0]}`);

    const nFrames = Math.round(TOTAL * FPS);
    console.log('[render] 逐帧渲染…');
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

    console.log('[audio] 合成心跳/钟摆/玻璃响/choir hit WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'turn-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧：静置 / 眨眼2后 / 眨眼4后（末眨前）/ 末眨闪白 / 末眨后全员正对 / 尾段
    for (const [sec, name] of [[1.5, 'probe-1-still'], [4.2, 'probe-2-after-b2'], [7.0, 'probe-3-after-b4'], [7.52, 'probe-4-flash'], [8.6, 'probe-5-facing'], [11.4, 'probe-6-end']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // A/B 位移自查：末眨前 vs 末眨后，同一画布区域裁剪放大（左花架区 + 右衣柜区）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '7.4', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=760:700:20:330,scale=1140:1050:flags=neighbor', path.join(OUT_DIR, 'qa-ab-before.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '8.6', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=760:700:20:330,scale=1140:1050:flags=neighbor', path.join(OUT_DIR, 'qa-ab-after.png')]);
    // hero 帧：末眨后全员正对 + cap2
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '8.6', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'turn-v2-hero.png')]);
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
