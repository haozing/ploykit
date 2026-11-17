#!/usr/bin/env node
/**
 * video-disaster.mjs —— TikTok 概念片③「砸场+救回 He Ruined 3 Hours」v2。
 *
 * v2 相对 v1 的改动（第二轮优化）：
 * ① 钩子提前：1.0s 吸气脉冲（zoom bump + 程序化 gasp）→ 1.2s 白闪+震屏+crash 爆散；
 * ② 爆散更戏剧：逐件 50-300ms 级联弹飞，飞行前 60% 保持 55% 尺寸翻滚、后 40% 才缩为微点；
 * ③ 救回段加 Ctrl+Z 键帽 UI：每吸回一件 z 键下沉一次（机械连击节奏感）；
 * ④ 错位彩蛋换到净空墙面（340,150，不再叠在拱窗上），6.1-8.9s zoom punch 推到天花板件
 *    再回拉，字幕趁 zoom 时揭晓；
 * ⑤ 喜剧循环收尾：11.6s 字幕淡出 → 12.15s 突然二次爆散 → 黑场（TikTok loop 友好）；
 * ⑥ 音效：gasp/crash/riser/键盘连击/whoosh+thud/lofi/二次 crash，峰值归一化 ~-4dB。
 *
 * 用法：node web/scripts/video-disaster.mjs（串行使用 vite :5205）
 * 产物：.runtime/videos/disaster/disaster-v2.mp4（+ frames/、probe-*.png、audio.wav、hero 帧）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'disaster');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5205; // 本 agent 专用端口（spawn 字符串里同值，两处一起改）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表 ==================== */
const FPS = 20;
const BOOM_T = 1.2; // 灾难爆散时刻（s）——v2 钩子提前（v1 2.0）
const GASP_T = 1.0; // 吸气脉冲（zoom bump + gasp 音效）
const BOOM_DUR = 0.5; // 单件爆散飞行时长
const BOOM_SPREAD = 0.3; // 级联总错开（逐件 0-300ms）
const RECOVERY_T = 2.8; // 救回开始（空壳静置 ~0.8s，riser 蓄力）
const RET_STAG = 0.1; // 逐件吸回间隔（机械键盘连击节奏）
const RET_DUR = 0.16; // 单件吸回时长
const RET_END = RECOVERY_T + RET_STAG * 29 + RET_DUR; // ≈5.86 末件（错位件）落地
const ZOOM_IN_T = 6.1; // zoom punch 开始（错位件落地后 0.24s）
const ZOOM_HOLD_T = 8.3; // zoom 保持
const ZOOM_OUT_T = 8.9; // zoom 回拉完成
const CAP2_T = 6.35; // 字幕2趁 zoom 揭晓
const CAP2_OUT = 11.6; // 字幕2淡出开始
const REBOOM_T = 12.15; // 二次爆散（喜剧循环）
const TOTAL = 13.0;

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

// 爆散目标与救回次序（确定性）：i21（Watering Can）最后吸回但落错位（180° 贴在天花板边缘净空墙面）
function mulberry32(seed) {
  let a = seed >>> 0;
  return () => {
    a |= 0; a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const rnd = mulberry32(0xb00b1e);
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
const WRONG_ID = 'i21';
const retOrder = ITEMS.filter((it) => it.id !== WRONG_ID).concat(ITEMS.find((it) => it.id === WRONG_ID));
const retIdxOf = new Map(retOrder.map((it, i) => [it.id, i]));
const ITEMS_FULL = ITEMS.map((it) => ({
  ...it,
  start: 0,
  scatterX: clamp(it.kind === 'bb' ? it.x + (rnd() * 2 - 1) * 1300 : 0, 6, 954),
  scatterY: clamp((it.kind === 'bb' ? it.y : 0) + (rnd() * 2 - 1) * 900, 8, 851),
  spin: (rnd() * 2 - 1) * 340,
  boomDelay: rnd() * BOOM_SPREAD, // 级联弹飞（v2）
  retStart: RECOVERY_T + RET_STAG * retIdxOf.get(it.id),
  wrong: it.id === WRONG_ID,
  wrongX: 340, // v2：拱窗与墙角之间的净空墙面（v1 210 叠在拱窗上）
  wrongY: 150,
}));

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  gaspT: GASP_T,
  boomT: BOOM_T,
  boomDur: BOOM_DUR,
  boomSpread: BOOM_SPREAD,
  retDur: RET_DUR,
  retEnd: RET_END,
  zoomInT: ZOOM_IN_T,
  zoomHoldT: ZOOM_HOLD_T,
  zoomOutT: ZOOM_OUT_T,
  cap2T: CAP2_T,
  cap2Out: CAP2_OUT,
  reboomT: REBOOM_T,
  punch: { cx: 340, cy: 110 }, // zoom 目标：错位件视觉中心（canvas 坐标）
  cap1: '3 hours. one sneeze.',
  cap1Out: 1.35,
  cap2: "we don't talk about the ceiling one.",
  cardW: 1000,
  items: ITEMS_FULL.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
};

/* ==================== 程序化音效：gasp + crash + 倒带 riser + 键盘连击 + whoosh + lofi + 二次 crash ==================== */
function buildWav() {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 13579;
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
  // 1) 吸气 gasp @GASP_T：带通噪声上扬（快速 swell），短促"倒吸气"
  {
    let lp = 0, hp = 0;
    add(GASP_T, 0.24, 0, 1.0, (tt) => {
      const x = noise();
      lp += 0.28 * (x - lp);
      hp = lp - 0.55 * hp - 0.45 * hp; // 简易带通
      const env = Math.sin(Math.PI * Math.min(1, tt / 0.24)) ** 1.5;
      return [hp * env * 1.4, hp * env * 1.4];
    });
  }
  // 2) crash @BOOM_T：低通噪声爆 + 双低频砰 + 3 记碎片 tick
  {
    let lp = 0;
    add(BOOM_T, 0.9, 0, 0.85, (tt) => {
      const x = noise();
      lp += 0.12 * (x - lp);
      const env = Math.exp(-tt * 6.5) * Math.min(1, tt / 0.002);
      return [lp * env, lp * env];
    });
    [55, 41].forEach((f, k) => {
      let ph = 0;
      add(BOOM_T + k * 0.05, 0.6, 0, 0.55, (tt) => {
        const env = Math.exp(-tt * (k ? 14 : 9)) * Math.min(1, tt / 0.003);
        ph += (2 * Math.PI * (f * (1 - 0.3 * Math.min(1, tt / 0.5)))) / SR;
        return [Math.sin(ph) * env, Math.sin(ph) * env];
      });
    });
    for (let k = 0; k < 3; k++) {
      add(BOOM_T + 0.12 + k * 0.07, 0.05, (k - 1) * 0.5, 0.2, (tt) => {
        const env = Math.exp(-tt * 120) * Math.min(1, tt / 0.001);
        return [noise() * env, noise() * env];
      });
    }
  }
  // 3) 倒带 riser：1.45→2.8 正弦上滑 + 颤幅（磁带回卷感）
  {
    let ph = 0;
    add(1.45, RECOVERY_T - 1.45, 0, 0.14, (tt) => {
      const prog = tt / (RECOVERY_T - 1.45);
      const f = 180 + 760 * prog * prog;
      const trem = 0.6 + 0.4 * Math.sin(2 * Math.PI * 9 * tt);
      const env = Math.min(1, tt / 0.05) * trem;
      ph += (2 * Math.PI * f) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  }
  // 4) 机械键盘连击：30 次落位 click（噪声 tick + 高频 ping），错位件改闷响
  ITEMS_FULL.forEach((it) => {
    const t0 = it.retStart + RET_DUR;
    const pan = (retIdxOf.get(it.id) % 3 - 1) * 0.25;
    if (it.wrong) {
      let lp = 0;
      add(t0, 0.3, 0, 0.42, (tt) => {
        const env = Math.exp(-tt * 16) * Math.min(1, tt / 0.003);
        const x = noise();
        lp += 0.08 * (x - lp);
        return [lp * env, lp * env];
      });
      let ph = 0;
      add(t0, 0.25, 0, 0.32, (tt) => {
        const env = Math.exp(-tt * 18);
        ph += (2 * Math.PI * (115 * (1 - 0.2 * Math.min(1, tt / 0.2)))) / SR;
        return [Math.sin(ph) * env, Math.sin(ph) * env];
      });
      return;
    }
    let nlp = 0;
    add(t0, 0.06, pan, 0.26, (tt) => {
      const env = Math.exp(-tt * 90) * Math.min(1, tt / 0.001);
      const x = noise();
      nlp += 0.5 * (x - nlp);
      return [nlp * env, nlp * env];
    });
    let ph = 0;
    add(t0, 0.05, pan, 0.14, (tt) => {
      const env = Math.exp(-tt * 120);
      ph += (2 * Math.PI * (1500 + 500 * ((retIdxOf.get(it.id) * 7) % 5))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  });
  // 5) zoom punch whoosh（6.1→6.45 噪声上扬）+ 落定 thud @6.45
  {
    let lp = 0;
    add(ZOOM_IN_T, 0.35, 0, 0.5, (tt) => {
      const x = noise();
      lp += 0.06 * (x - lp);
      const env = Math.min(1, tt / 0.1) * Math.exp(-Math.max(0, tt - 0.3) * 18);
      return [lp * env * 1.6, lp * env * 1.6];
    });
    let ph = 0;
    add(ZOOM_IN_T + 0.35, 0.4, 0, 0.4, (tt) => {
      const env = Math.exp(-tt * 12) * Math.min(1, tt / 0.004);
      ph += (2 * Math.PI * (82 * (1 - 0.25 * Math.min(1, tt / 0.3)))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  }
  // 6) lofi 收尾 @7.6：Cmaj7 软垫 + 两记轻拨 + 黑胶炒豆声（12.0 前淡出）
  const LOFI_T = 7.6, LOFI_LEN = REBOOM_T - LOFI_T;
  [261.63, 329.63, 392.0, 493.88].forEach((f, k) => {
    let ph = 0;
    add(LOFI_T + 0.1 + k * 0.03, LOFI_LEN, k % 2 ? 0.15 : -0.15, 0.095, (tt) => {
      const env = Math.min(1, tt / 0.6) * Math.exp(-Math.max(0, tt - (LOFI_LEN - 1.0)) * 2.4);
      const wob = 1 + 0.006 * Math.sin(2 * Math.PI * 0.7 * tt + k);
      ph += (2 * Math.PI * f * wob) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  });
  [659.26, 783.99].forEach((f, k) => {
    let ph = 0;
    add(LOFI_T + 0.9 + k * 0.8, 0.9, k ? 0.2 : -0.2, 0.09, (tt) => {
      const env = Math.min(1, tt / 0.02) * Math.exp(-tt * 5);
      ph += (2 * Math.PI * f) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  });
  {
    let crSeed = 777;
    const crRnd = () => {
      crSeed = (crSeed * 1103515245 + 12345) & 0x7fffffff;
      return crSeed / 0x7fffffff;
    };
    let next = LOFI_T + 0.2;
    while (next < REBOOM_T - 0.25) {
      const t0 = next;
      add(t0, 0.012, crRnd() * 1.4 - 0.7, 0.05, (tt) => {
        const env = Math.exp(-tt * 600);
        return [noise() * env, noise() * env];
      });
      next += 0.04 + crRnd() * 0.16;
    }
  }
  // 7) 二次 crash @REBOOM_T（喜剧循环）：更响更短 + 低频下沉
  {
    let lp = 0;
    add(REBOOM_T, 0.7, 0, 0.95, (tt) => {
      const x = noise();
      lp += 0.14 * (x - lp);
      const env = Math.exp(-tt * 8) * Math.min(1, tt / 0.002);
      return [lp * env, lp * env];
    });
    let ph = 0;
    add(REBOOM_T, 0.7, 0, 0.6, (tt) => {
      const env = Math.exp(-tt * 6) * Math.min(1, tt / 0.003);
      ph += (2 * Math.PI * (60 * (1 - 0.45 * Math.min(1, tt / 0.6)))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  }
  // master：峰值归一化到 ~-4dB + 首尾淡出
  const fade = Math.floor(0.35 * SR);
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
    const easeInOutQuad = (t) => (t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2);
    const easeInOutCubic = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
    const cvClamp = (v, hi) => Math.max(0, Math.min(hi, v));

    // 爆散位姿（可逆）：pBoom 0=原位 → 1=散场。v2：逐件 boomDelay 级联；飞行前 60% 保持
    // 55% 尺寸翻滚（看得见的"弹飞"），后 40% 缩为微点。救回 = 同一插值倒放。
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      const boomStart = payload.boomT + (it.boomDelay ?? 0);
      let pBoom = 0;
      if (t >= boomStart && t < payload.reboomT) {
        if (t < boomStart + payload.boomDur) pBoom = clamp01((t - boomStart) / payload.boomDur);
        else if (t < it.retStart) pBoom = 1;
        else pBoom = 1 - easeInOutQuad(clamp01((t - it.retStart) / payload.retDur));
      }
      // 二次爆散（喜剧循环）：全件无错峰快速飞出
      let p2 = 0;
      if (t >= payload.reboomT) p2 = clamp01((t - payload.reboomT) / 0.32);
      const p = Math.max(pBoom, p2);
      const e = easeOutCubic(p);
      // 尺寸曲线：0-0.6 → 1→0.55（翻滚可见），0.6-1 → 0.55→0.03
      let sizeK;
      if (p <= 0.6) sizeK = 1 - 0.45 * (p / 0.6);
      else sizeK = 0.55 - 0.52 * ((p - 0.6) / 0.4);
      if (p >= 1) sizeK = 0.03;
      if (base.renderMode === 'billboard') {
        // 错位件：爆散后（含救回与二次爆散前夜）始终以错位姿态为家
        const wrongPhase = it.wrong && t >= boomStart;
        const hx = wrongPhase ? it.wrongX : base.x;
        const hy = wrongPhase ? it.wrongY : base.y;
        const hrot = wrongPhase ? 180 : (base.rotationDeg ?? 0);
        const x = cvClamp(hx + (it.scatterX - hx) * e, W);
        const y = cvClamp(hy + (it.scatterY - hy) * e, H);
        const rot = hrot + it.spin * p;
        const wPx = Math.max(0.8, base.wPx * sizeK);
        return { ...base, x, y, rotationDeg: rot, wPx };
      }
      // decal：原位收缩 → 空壳 0.0005 → 吸回 easeOutBack 弹回 → 二次爆散再缩
      let k;
      if (t < boomStart) k = 1;
      else if (t >= payload.reboomT) k = Math.max(0.0005, sizeK);
      else if (t < it.retStart) k = Math.max(0.0005, sizeK);
      else k = Math.max(0.0005, easeOutBack(clamp01((t - it.retStart) / payload.retDur)));
      const w = base.w * k, h = base.h * k;
      return { ...base, w, h, u: base.u + base.w * (1 - k) / 2, v: base.v + base.h * (1 - k) / 2, rotationDeg: base.rotationDeg ?? 0 };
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

    // Ctrl+Z 键帽 UI（救回段）：ctrl + z 两颗键帽，z 随每件落位下沉 90ms
    function drawKeys(t) {
      const show = t >= payload.boomT + payload.boomDur + payload.boomSpread && t <= payload.retEnd + 0.5;
      if (!show) return;
      const alpha = Math.min(1, (t - (payload.boomT + 0.7)) / 0.4) * (t > payload.retEnd ? 1 - (t - payload.retEnd) / 0.5 : 1);
      if (alpha <= 0.01) return;
      const cy = 1652;
      // z 键按压判定：距最近一次落位的时差
      let press = 0;
      for (const it of payload.items) {
        const lt = it.retStart + payload.retDur;
        if (t >= lt && t < lt + 0.09) { press = 1 - (t - lt) / 0.09; break; }
      }
      const g = bctx;
      g.save();
      g.globalAlpha = alpha;
      g.font = '700 34px Consolas, monospace';
      const cap = (x, label, w, sink, accent) => {
        const h = 74;
        roundRectPath(g, x - w / 2, cy - h / 2 + sink * 10, w, h, 14);
        g.fillStyle = accent ? '#ffd66a' : 'rgba(250,246,238,0.95)';
        g.fill();
        g.lineWidth = 3; g.strokeStyle = 'rgba(60,45,25,0.45)'; g.stroke();
        g.fillStyle = accent ? '#4a3405' : '#4a3f2f';
        g.textAlign = 'center'; g.textBaseline = 'middle';
        g.fillText(label, x, cy + 2 + sink * 10);
        // 底座（按下时变薄）
        roundRectPath(g, x - w / 2 + 4, cy + h / 2 - 6 + (1 - sink) * 6, w - 8, 8, 4);
        g.fillStyle = 'rgba(60,45,25,0.5)'; g.fill();
      };
      cap(462, 'ctrl', 118, 0, false);
      g.globalAlpha = alpha * 0.8;
      g.font = '700 40px Consolas, monospace';
      g.fillStyle = '#4a3f2f'; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText('+', 540, cy + 2);
      g.globalAlpha = alpha;
      g.font = '700 34px Consolas, monospace';
      cap(618, 'z', 84, press, true);
      g.restore();
    }

    // 相机：慢推 + 吸气脉冲 + zoom punch（错位件）+ 震屏。
    // 变换：translate(sx,sy) → translate(cam) → scale(z) → translate(-focus)：
    // focus 点恒定出现在 (540,930)。中性态 focus=(540,930)、z=baseZ（中心慢推，同 v1）。
    function camera(t) {
      const baseZ = 1.0 + 0.045 * easeInOutQuad(clamp01(t / payload.total));
      let z = baseZ, fx = 540, fy = 930;
      if (t >= payload.gaspT && t < payload.boomT) {
        z += 0.028 * Math.sin(Math.PI * (t - payload.gaspT) / (payload.boomT - payload.gaspT)); // 吸气脉冲
      }
      if (t >= payload.zoomInT && t <= payload.zoomOutT) {
        const k2 = payload.cardW / W;
        const dh = (H / W) * payload.cardW;
        const tx = (540 - payload.cardW / 2) + payload.punch.cx * k2; // 错位件在页面坐标系的位置
        const ty = (930 - dh / 2) + payload.punch.cy * k2;
        let p;
        if (t < payload.zoomHoldT) {
          p = easeInOutCubic(clamp01((t - payload.zoomInT) / (payload.zoomHoldT - payload.zoomInT)));
          z = baseZ + (1.95 - baseZ) * p;
        } else {
          p = 1 - easeInOutCubic(clamp01((t - payload.zoomHoldT) / (payload.zoomOutT - payload.zoomHoldT)));
          z = baseZ + (1.95 - baseZ) * p;
        }
        fx = 540 + (tx - 540) * p;
        fy = 930 + (ty - 930) * p;
        z += 0.012 * Math.sin((t - payload.zoomInT) * 5); // 呼吸微动
      }
      // 震屏：首次爆散 + 二次爆散
      let sx = 0, sy = 0;
      const shake = (t0, amp) => {
        if (t >= t0 && t < t0 + 0.4) {
          const dt = t - t0;
          sx += amp * Math.exp(-9 * dt) * Math.sin(2 * Math.PI * 21 * dt);
          sy += amp * 0.7 * Math.exp(-9 * dt) * Math.cos(2 * Math.PI * 17 * dt);
        }
      };
      shake(payload.boomT, 9);
      shake(payload.reboomT, 11);
      return { z, fx, fy, sx, sy };
    }

    function drawComposite(t) {
      const W = 1080, H = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, W, H);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, W, H);
      const cam = camera(t);
      const dw = payload.cardW, dh = (A.height / A.width) * dw;
      const dx = 540 - dw / 2, dy = 930 - dh / 2;
      bctx.save();
      bctx.translate(cam.sx, cam.sy);
      bctx.translate(540, 930);
      bctx.scale(cam.z, cam.z);
      bctx.translate(-cam.fx, -cam.fy);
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
      // 白闪（首次爆散 + 二次爆散）
      const flash = Math.max(
        t >= payload.boomT ? 0.5 * (1 - (t - payload.boomT) / 0.09) : 0,
        t >= payload.reboomT ? 0.42 * (1 - (t - payload.reboomT) / 0.09) : 0,
      );
      if (flash > 0.01) {
        bctx.save(); bctx.globalAlpha = flash;
        bctx.fillStyle = '#ffffff'; bctx.fillRect(0, 0, W, H); bctx.restore();
      }
      // 字幕层（zoom 期间字幕也在相机外层，不受 zoom 影响 → 固定在画面上更清晰）
      if (t < payload.boomT + 0.4) {
        const a1 = clamp01((t - 0.15) / 0.4) * (1 - clamp01((t - payload.cap1Out) / 0.25));
        if (a1 > 0.01) pill(bctx, payload.cap1, 540, 168, '600 52px system-ui, sans-serif', 34, a1);
      }
      if (t >= payload.cap2T && t <= payload.cap2Out + 0.55) {
        const a2 = clamp01((t - payload.cap2T) / 0.4) * (1 - clamp01((t - payload.cap2Out) / 0.55));
        if (a2 > 0.01) pill(bctx, payload.cap2, 540, 168, '600 46px system-ui, sans-serif', 34, a2);
      }
      drawKeys(t);
      // 尾部黑场（二次爆散后，12.85s 前黑完，留 0.15s 全黑便于循环）
      const black = clamp01((t - (payload.reboomT + 0.42)) / 0.28);
      if (black > 0) {
        bctx.save(); bctx.globalAlpha = black;
        bctx.fillStyle = '#000000'; bctx.fillRect(0, 0, W, H); bctx.restore();
      }
      // 底部署名（黑场前淡出）
      const credA = 0.55 * clamp01(t / 0.6) * (1 - clamp01((t - payload.reboomT) / 0.3));
      if (credA > 0.01) {
        bctx.save(); bctx.globalAlpha = credA;
        bctx.font = '500 27px system-ui, sans-serif';
        bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center';
        bctx.fillText('made with sticker scene maker', 540, 1878);
        bctx.restore();
      }
    }

    window.__renderFrame = (t) => {
      const items = payload.items.map((it) => itemState(it, t));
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

    console.log('[audio] 合成 gasp/crash/riser/键盘连击/whoosh/lofi/二次crash WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'disaster-v2.mp4');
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
      [0.6, 'probe-1-full'],
      [1.45, 'probe-2-boom-fly'],
      [3.6, 'probe-3-recover-keys'],
      [7.4, 'probe-4-zoom-gag'],
      [11.8, 'probe-5-hold'],
      [12.45, 'probe-6-reboom'],
    ]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // hero 帧：zoom punch 到天花板彩蛋 + 字幕（最抓眼的一帧）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '7.4', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'disaster-v2-hero.png')]);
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
