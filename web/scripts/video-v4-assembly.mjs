#!/usr/bin/env node
/**
 * video-v4-assembly.mjs —— 旗舰样片 v4「托盘飞入 · 精修布局 · 安全区构图 · 字效套件」。
 *
 * 基座 = video-polished.mjs（loadScene → runPipeline → drawFrame 离屏出帧 → composite → ffmpeg）。
 * v3 相对 polished-v2 的四个升级（对应产品四诉求）：
 *   1) 底部贴纸托盘：1080×1920 下带（y≈1446–1742）一张 30 格贴纸纸带（15 列 × 2 行，
 *      格 58×58），每格 = 贴纸原图贴在白卡纸 die-cut 槽上；已放置 → 空槽 + 小勾，
 *      托盘自身就是进度条（配套计数 pop）。
 *   2) 逐张飞入：composite 空间画"幽灵"（T.getTexture 直取贴纸位图），从托盘格中心沿
 *      二次贝塞尔弧线上拱飞向房间目标位；飞行中尺寸从托盘格尺寸放大到最终屏幕尺寸、
 *      旋转 ±20°→目标 rotationDeg、±6px 呼吸；落点前 0.14s 引擎接手（幽灵同步淡出，
 *      交叉溶解隐藏 yaw/透视差异），落件瞬间"啵"声 + 托盘格小勾。
 *   3) 背景升级：showcase.webp（桌面实拍营销图）ffmpeg 预烘 1080×1920 竖屏底纹
 *      （blur 14 + 压暗 6% + 去饱和 10%）；合成层 = 底纹 + 左上暖色径向光晕（缓慢呼吸）
 *      + 确定性 LCG 颗粒 + 四角暗角；房间白纸卡悬浮其上（深投影）→「纸卡摆桌面上」。
 *   4) 动态字效套件：a) 开场词级 spring pop（Baloo 2 Variable 800，scale 1.38→1、
 *      -3°→0、词间 0.09s）；b) 描边徽章「what happens next?」（黄字黑描边 + 黑阴影）；
 *      c) 收尾 die-cut 贴纸标签「it becomes a room.」（白描边外框 + 圆角 + 虚线裁切线
 *      + 柔影）；d) 托盘计数弹跳。
 *
 * 内容脚本（≈14.7s）：0–1.4s 空房 + 满托盘 + 钩子字 → 逐张飞入（8 张紧凑 0.32s/张 →
 * 14 张 0.40s/张 留呼吸 → 8 张 0.28s/张 加速收尾）→ 满屋定格 + 贴纸标签 → 叠化回空房
 * （托盘同步复原、首尾帧同构图，loop 友好）。声音全程序化：飞行 whoosh（扫频滤波噪声）
 * + 落件啵（音高上行）+ 结尾 chime + -30dB 氛围底；AAC 256k。
 *
 * 用法：node web/scripts/video-v3-assembly.mjs [--layout=<path>]
 *   --layout=<path>：可选，读 JSON 覆盖内置 ITEMS 装配表（数组或 { items: [...] }；
 *   每项 { id?, assetId, kind: 'bb'|'decal', x,y,wPx,rotationDeg?,yawDeg?,flipX? |
 *   faceId,u,v,w,h }）。不传则用内置 30 件调优表。布局库接口预留，不等外部产出。
 *   环境变量 V3_QUICK=1：只渲 8 张关键帧 PNG（布局迭代用，不合成视频）。
 *
 * 产物（.runtime/videos/v3-assembly/）：v3-assembly.mp4、v3-assembly-hero.png、
 *   probe-*.png、crop-*.png、audio.wav、timeline.json、qa.json、backdrop.png。
 *
 * 纪律：只新增本文件；src/ 只读；不改已有 video-*.mjs 与样片；无外部音频资产。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // web/（vite 根）
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'v4-assembly');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5213;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';
const TEMPLATE_DIR = path.join(ROOT, 'assets', 'templates', 'room_shell_A');
const BACKDROP_PATH = path.join(OUT_DIR, 'backdrop.png');

/* ==================== 时间轴（8 紧凑 → 14 留呼吸 → 8 加速收尾） ==================== */
const FPS = 20;
const ITEM_START = 1.45; // 第一件起飞（钩子字 0.25–1.1s、徽章 1.12s 之后）
const DUR = 0.52; // 单件飞行时长（s）
const VIS_OFF = 0.14; // 引擎提前接手量：落点前 0.14s 入场景，幽灵同步淡出（交叉溶解）
const N = 30;
const GAPS = [];
for (let i = 0; i < N - 1; i++) GAPS.push(i < 7 ? 0.32 : i < 21 ? 0.40 : 0.28);
const STARTS = [];
for (let i = 0; i < N; i++) STARTS.push(i === 0 ? ITEM_START : STARTS[i - 1] + GAPS[i - 1]);
const PAGE_SIZE = 12;
const FLIPS = [];
for (let k = 1; k * PAGE_SIZE < N; k++) FLIPS.push(Number((STARTS[k * PAGE_SIZE] - 0.3).toFixed(3))); // 页 k→k+1 翻页时刻（下页首件起飞前 0.3s）
const LAST_LAND = STARTS[N - 1] + DUR;
const LABEL_AT = LAST_LAND - 0.05; // 贴纸标签「it becomes a room.」pop 时刻
const FADE_START = LABEL_AT + 1.50; // 定格满屋 → 叠化回空房
const FADE_DUR = 1.05;
const TOTAL = FADE_START + FADE_DUR + 0.12;

/* ==================== 画面布局（composite 空间，1080×1920） ==================== */
const CARD_W = 794; // 房间纸卡基础宽（z=1），纸卡高 = CARD_W × 859/960
const CARD_CY = 605; // 纸卡中心 y（安全区卡 y250–960；托盘 y972–1256 两排六列）
const TRAY = {
  // 宽度跟随卡片矩形（x/w 每帧由 cardRect 提供，左右边缘与卡片齐平）——此处只存纵向与格网
  y: 971, h: 285, cols: 6, rows: 2, cell: 115, gapX: 14, gapY: 8,
  gridW: 6 * 115 + 5 * 14, // 760（格网撑满托盘：两侧内边距 32→17px）
  gridY: 997,
};
const HOOK = {
  line1: ['30', 'stickers.'],
  line2: [],
  start: 0.25, wordGap: 0.09, lineGap: 0.24, size: 58,
  y1: 340, y2: 0, fadeStart: 3.15,
};
const BADGE = { text: 'what happens next?', at: 1.12, y: 468, size: 50, out: 4.35 };
const LABEL = { text: 'it becomes a room.', y: 880, size: 50 };

/* ==================== 装配表（30 件，order 即入场序；沿用 polished-v2 调优表） ==================== */
const BASE_ITEMS = [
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
  // —— 墙上装饰（拱窗垂挂 + 左墙净空区，压轴收尾） ——
  { id: 'i15', assetId: 'piece-15', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.28, v: 0.82, w: 0.2, h: 0.16 },
  { id: 'i16', assetId: 'piece-16', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.5, v: 0.84, w: 0.14, h: 0.18 },
  { id: 'i17', assetId: 'piece-17', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.74, v: 0.38, w: 0.14, h: 0.2 },
  { id: 'i14', assetId: 'piece-14', kind: 'decal', faceId: 'B', mountType: 'wall', u: 0.16, v: 0.4, w: 0.15, h: 0.21 },
  // —— 装饰板件（billboard 前景叠贴） ——
  { id: 'i18', assetId: 'piece-18', kind: 'bb', x: 900, y: 606, wPx: 82, rotationDeg: 3 },
  { id: 'i13', assetId: 'piece-13', kind: 'bb', x: 648, y: 528, wPx: 88, rotationDeg: -3 },
];

/* ---- 可选布局库覆盖（--layout=<path>，接口预留；不传用内置表） ---- */
const DEFAULT_LAYOUT = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
function readLayoutOverride() {
  const arg = process.argv.find((a) => a.startsWith('--layout='));
  const p0 = arg ? arg.slice('--layout='.length).replace(/^"|"$/g, '')
    : (existsSync(DEFAULT_LAYOUT) ? DEFAULT_LAYOUT : null);
  if (!p0) return null;
  const p = p0;
  if (!existsSync(p)) throw new Error(`--layout 文件不存在：${p}`);
  const data = JSON.parse(readFileSync(p, 'utf8'));
  const arr = Array.isArray(data) ? data : data.items;
  if (!Array.isArray(arr) || arr.length === 0) throw new Error('--layout 需为数组或 { items: [...] }');
  return arr.map((o, i) => {
    if (!o || typeof o.assetId !== 'string') throw new Error(`--layout 第 ${i} 项缺 assetId`);
    const kind = o.kind === 'decal' || o.renderMode === 'decal' ? 'decal' : 'bb';
    if (kind === 'bb') {
      if (!Number.isFinite(o.x) || !Number.isFinite(o.y) || !Number.isFinite(o.wPx)) {
        throw new Error(`--layout 第 ${i} 项 billboard 需 x/y/wPx 数值`);
      }
      return {
        id: o.id ?? `L${String(i + 1).padStart(2, '0')}`, assetId: o.assetId, kind: 'bb',
        x: o.x, y: o.y, wPx: o.wPx,
        rotationDeg: Number.isFinite(o.rotationDeg) ? o.rotationDeg : 0,
        yawDeg: Number.isFinite(o.yawDeg) ? o.yawDeg : 0,
        flipX: o.flipX === true,
      };
    }
    const faceId = o.faceId ?? 'C';
    if (!['A', 'B', 'C'].includes(faceId) || !Number.isFinite(o.u) || !Number.isFinite(o.v)
      || !Number.isFinite(o.w) || !Number.isFinite(o.h)) {
      throw new Error(`--layout 第 ${i} 项 decal 需 faceId(A/B/C)+u/v/w/h 数值`);
    }
    return {
      id: o.id ?? `L${String(i + 1).padStart(2, '0')}`, assetId: o.assetId, kind: 'decal',
      faceId, mountType: o.mountType ?? (faceId === 'C' ? 'floor' : 'wall'),
      u: o.u, v: o.v, w: o.w, h: o.h, rotationDeg: 0,
    };
  });
}

const OVERRIDE = readLayoutOverride();
const ITEMS = (OVERRIDE ?? BASE_ITEMS).slice(0, 30).map((it, i) => ({
  ...it,
  start: STARTS[Math.min(i, N - 1)],
  order: i,
  pan: it.kind === 'bb' ? Math.max(-0.62, Math.min(0.62, (it.x - 500) / 700))
    : it.faceId === 'A' ? -0.3 : it.faceId === 'B' ? 0.3 : (it.u + it.w / 2 - 0.5) * 0.9,
}));

const RAW_DOC = JSON.parse(readFileSync(path.join(TEMPLATE_DIR, 'project.template.json'), 'utf8'));
const CANVAS = RAW_DOC.scene.scene.canvas; // { x: 960, y: 859 }

/* ==================== 程序化音效 v3（全合成，无外部资产）——标准音效包规范 ====================
 * ① 氛围底：低通 room tone + C3/G3/C4 软 pad（-30dB 量级），随结尾叠化淡出
 * ② 飞行 whoosh：0.30s（< 落件间隔），白噪过一阶低通扫频（fc 峰值 1780Hz），恒功率声像
 * ③ 落件"啵"：五声音阶半音域映射（PENT[i%5]+八度封顶%2，300~1200Hz）+ 软起振回落扫频
 *    + 相位累积 + 二次泛音 + lp0.5 噪声 click + 92→50Hz thump；gain 0.30 恒定（无强弱拍）
 * ④ 收尾 chime：C5-G5-C6 + shimmer + C4 垫
 * master 峰值归一 0.88 + tanh 软限幅。 */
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

  // ① 氛围底（同 v2 配方）
  let lp = 0;
  const padF = [[130.81, 0.0075], [196.0, 0.006], [261.63, 0.005]];
  const padPhase = padF.map(() => ({ p: 0, p2: 0 }));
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

  const landTimes = ITEMS.map((it) => it.start + DUR);
  // ② 飞行 whoosh（每件一条：0.30s < 落件间隔 0.28-0.40s，一阶低通扫频 fc 峰值 1780Hz，
  //    不再带高频差分层 → 不与落件啵抢频段；恒功率声像跟随画面，gain 0.09-0.11）
  let rseed = 0x9e3779b9;
  const rnd = () => { rseed = (rseed * 1664525 + 1013904223) & 0x7fffffff; return rseed / 0x7fffffff; };
  ITEMS.forEach((it) => {
    let lpL = 0, lpR = 0;
    add(it.start, 0.30, it.pan, 0.10 * (0.9 + rnd() * 0.2), (tt, gi) => {
      const q = Math.min(1, tt / 0.30);
      const env = Math.pow(Math.sin(Math.PI * q), 1.5);
      const fc = 380 + 1400 * Math.sin(Math.PI * q);
      const a = 1 - Math.exp((-2 * Math.PI * fc) / SR);
      lpL += a * (white[gi] - lpL);
      lpR += a * (white[gi + 1] - lpR);
      return [lpL * env, lpR * env];
    });
  });
  // ③ 落件"啵"：五声音阶半音域映射（PENT[i%5] + 八度封顶 %2，300~1200Hz 两八度循环，
  //    禁线性 Hz 阶梯）；软起振回落扫频（禁 ×2.5 上扬）；相位累积；无强弱拍（S11）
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
    // thump：92→50Hz 下滑（相位累积）
    let phT = 0;
    add(t0, 0.09, 0, 0.15, (tt) => {
      const f = Math.max(50, 92 - (42 * tt) / 0.09);
      phT += (2 * Math.PI * f) / SR;
      const env = Math.min(1, tt / 0.002) * Math.exp(-tt * 30);
      const s = Math.sin(phT) * env;
      return [s, s];
    });
    // 噪声 click：白噪过 lp0.5（禁全频直出），gain ≤ 主音 0.5 倍
    let lpC = 0;
    add(t0, 0.05, pan, 0.12, (tt, gi) => {
      lpC += 0.5 * (white[gi] - lpC);
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.001);
      return [lpC * env, lpC * env];
    });
  });
  // ④ 收尾 chime（贴纸标签 pop 同拍）：C5-G5-C6 琶音 + C7 shimmer + C4 垫
  [523.25, 783.99, 1046.5].forEach((f, k) => {
    add(LABEL_AT + k * 0.09, 1.5, 0, 0.20, (tt) => {
      const env = Math.exp(-tt * 3.0) * Math.min(1, tt / 0.01);
      const p = 2 * Math.PI * f * tt;
      const s = Math.sin(p) * env + Math.sin(p * 2) * env * 0.15;
      return [s, s];
    });
  });
  add(LABEL_AT + 0.3, 1.2, 0.1, 0.05, (tt) => {
    const env = Math.exp(-tt * 4.2) * Math.min(1, tt / 0.01);
    return [Math.sin(2 * Math.PI * 2093 * tt) * env, Math.sin(2 * Math.PI * 2093 * tt) * env];
  });
  add(LABEL_AT, 1.6, 0, 0.06, (tt) => {
    const env = Math.min(1, tt / 0.05) * Math.exp(-tt * 2.0);
    return [Math.sin(2 * Math.PI * 130.81 * tt) * env, Math.sin(2 * Math.PI * 130.81 * tt) * env];
  });

  // ⑤ 翻页 swish（每页一次：快速扫频噪声 + 纸张 snap）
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
    add(f + 0.20, 0.06, 0, 0.18, (tt) => {
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * 320 * tt) * env, Math.sin(2 * Math.PI * 320 * tt) * env];
    });
  }

  // master
  let peak = 1e-9;
  for (let i = 0; i < NF; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(R[i]));
  const k = 0.88 / peak; // 峰值 ≈ -3.0 dBFS（tanh 软限幅后），手机上不吃亏
  const fade = Math.floor(0.3 * SR);
  const fadeI = Math.floor(0.12 * SR);
  for (let i = 0; i < NF; i++) {
    let g = 1;
    if (i > NF - fade) g = (NF - i) / fade;
    if (i < fadeI) g *= i / fadeI;
    L[i] = Math.tanh(L[i] * k) * g;
    R[i] = Math.tanh(R[i] * k) * g;
  }
  const dataSize = NF * 2 * 2;
  const buf = Buffer.alloc(44 + dataSize);
  buf.write('RIFF', 0);
  buf.writeUInt32LE(36 + dataSize, 4);
  buf.write('WAVE', 8);
  buf.write('fmt ', 12);
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20);
  buf.writeUInt16LE(2, 22);
  buf.writeUInt32LE(SR, 24);
  buf.writeUInt32LE(SR * 2 * 2, 28);
  buf.writeUInt16LE(4, 32);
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
    // 品牌字体：Baloo 2 Variable（vite 直接服务 node_modules woff2）
    let fontOk = false;
    try {
      const face = new FontFace(
        'Baloo 2 Variable',
        'url(/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2)',
        { weight: '400 800', style: 'normal' },
      );
      await face.load();
      document.fonts.add(face);
      const face2 = new FontFace(
        'Nunito Variable',
        'url(/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2)',
        { weight: '200 1000', style: 'normal' },
      );
      await face2.load();
      document.fonts.add(face2);
      await document.fonts.load('800 58px "Baloo 2 Variable"');
      await document.fonts.load('900 54px "Nunito Variable"');
      fontOk = document.fonts.check('800 58px "Baloo 2 Variable"');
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
    const texMap = {};
    for (const it of payload.items) {
      const tex = T.getTexture(it.assetId);
      if (!tex) throw new Error('贴图缺失: ' + it.assetId);
      texMap[it.id] = tex;
    }
    // die-cut 白边托盘缩略图（与货架缩略图同一工艺：dieCutWrap 白边）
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
    const E = document.createElement('canvas'); E.width = W; E.height = H;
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
    const easeInOutCubic = (t) => t * t * (3 - 2 * t);
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };
    const FF = (weight, size) => `${weight} ${size}px "Baloo 2 Variable", "Nunito Variable", "Segoe UI", system-ui, sans-serif`;

    // —— 最终位姿下的目标屏幕位（设计画布域；composite 映射每帧现算）——
    const finalItems = payload.items.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
    const scF = loadScene({ schemaVersion: 4, scene: { ...scene0, items: finalItems } });
    const resF = runPipeline({ scene: scF, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: scF });
    const targets = {};
    for (const pk of resF.render.items) {
      const it = payload.items.find((q) => q.id === pk.itemId);
      if (!it) continue;
      if (it.renderMode === 'billboard') {
        targets[it.id] = {
          mode: 'bb', ax: pk.billboard.anchorScreen.x, ay: pk.billboard.anchorScreen.y,
          wp: pk.billboard.widthPx, rot: it.rotationDeg ?? 0,
        };
      } else {
        const c = pk.cornersScreen;
        const cx = (c[0].x + c[1].x + c[2].x + c[3].x) / 4;
        const cy = (c[0].y + c[1].y + c[2].y + c[3].y) / 4;
        const wTop = Math.hypot(c[1].x - c[0].x, c[1].y - c[0].y);
        const wBot = Math.hypot(c[2].x - c[3].x, c[2].y - c[3].y);
        targets[it.id] = { mode: 'decal', ax: cx, ay: cy, wp: (wTop + wBot) / 2, rot: 0 };
      }
    }

    // —— 确定性颗粒（160×160 LCG 噪点，pattern 平铺）——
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

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }
    function containSize(tex, box) {
      const a = tex.width / tex.height;
      let w = box, h = box / a;
      if (h > box) { h = box; w = box * a; }
      return { w, h };
    }
    function drawContain(g, tex, cx, cy, boxW, boxH) {
      const a = tex.width / tex.height;
      let w = boxW, h = boxW / a;
      if (h > boxH) { h = boxH; w = boxH * a; }
      g.drawImage(tex, cx - w / 2, cy - h / 2, w, h);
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
    function trayCell(i, t) {
      const TR = payload.tray;
      const cr = cardRect(t);
      const gridX = cr.dx + (cr.dw - TR.gridW) / 2;
      const slot = i % payload.pageSize; // 页内槽位（翻页后位置循环）
      const page = Math.floor(i / payload.pageSize);
      const count = Math.min(payload.pageSize, payload.items.length - page * payload.pageSize);
      if (count <= TR.cols) {
        // 【P0】页内件数 ≤ 列数 → 单排居中：水平按件数居中、垂直在两行格网带内居中（收官托盘满格）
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

    // —— 相机：0→push 1.05，落定前微推；叠化期回拉到 1.012（=首帧），loop 缝合 ——
    function zOf(t) {
      const settle = 0.012 * (1 - easeOutCubic(clamp01(t / 0.7)));
      const push = 0.015 * clamp01(t / payload.labelAt); // 【对齐优先】推近收窄：卡底缘 z 峰值 ≤967，与托盘顶 971 恒有 ≥3.9px 间隙
      let z = 1 + settle + push;
      const bt = (t - payload.labelAt) / 0.55;
      if (bt > 0 && bt < 1) z += 0.005 * Math.sin(Math.PI * bt); // chime overshoot 收窄到 0.005（z 峰值 1.020，卡底 967.1，间隙 3.9px）
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      if (fp > 0) z = 1.012 + (z - 1.012) * (1 - fp);
      return z;
    }
    function driftOf(t) {
      // 【对齐优先】漂移会让卡片晃而托盘不动（实测中段偏差 6px）——托盘加入后废除漂移
      return { dx: 0, dy: 0 };
    }
    function cardRect(t) {
      const z = zOf(t);
      const dw = payload.cardW * z;
      const dh = (H / W) * dw;
      const dr = driftOf(t);
      const cx = 540 + dr.dx;
      const cy = payload.cardCy + dr.dy;
      return { z, dx: cx - dw / 2, dy: cy - dh / 2, dw, dh, k: dw / W };
    }

    // —— 贴纸标签（die-cut：白描边外框 + 米黄内芯 + 虚线裁切线 + 柔影）——
    function drawStickerLabel(t, fp) {
      const dt = t - payload.labelAt;
      if (dt < 0) return;
      const q = clamp01(dt / 0.42);
      const pop = 1 + 0.18 * (1 - easeOutBack(q));
      const rot = (-8 + 5.4 * easeOutCubic(q)) * (Math.PI / 180);
      const alpha = clamp01(dt / 0.2) * (1 - fp);
      if (alpha <= 0.01) return;
      bctx.font = FF(800, payload.label.size);
      const tw = bctx.measureText(payload.label.text).width;
      const innerW = tw + 92, innerH = 106;
      const outerW = innerW + 16, outerH = innerH + 16;
      bctx.save();
      bctx.globalAlpha = alpha;
      bctx.translate(540, payload.label.y);
      bctx.rotate(rot);
      bctx.scale(pop, pop);
      bctx.save();
      bctx.shadowColor = 'rgba(46,28,12,0.42)';
      bctx.shadowBlur = 24;
      bctx.shadowOffsetY = 10;
      bctx.fillStyle = '#ffffff';
      roundRectPath(bctx, -outerW / 2, -outerH / 2, outerW, outerH, 46);
      bctx.fill();
      bctx.restore();
      bctx.fillStyle = '#ffe9a6';
      roundRectPath(bctx, -innerW / 2, -innerH / 2, innerW, innerH, 40);
      bctx.fill();
      bctx.save();
      bctx.setLineDash([7, 6]);
      bctx.strokeStyle = 'rgba(150,112,58,0.40)';
      bctx.lineWidth = 2;
      roundRectPath(bctx, -innerW / 2 + 13, -innerH / 2 + 13, innerW - 26, innerH - 26, 27);
      bctx.stroke();
      bctx.restore();
      bctx.fillStyle = '#3f2f1a';
      bctx.textAlign = 'center';
      bctx.textBaseline = 'middle';
      bctx.fillText(payload.label.text, 0, 3);
      bctx.restore();
    }

    // —— 飞行幽灵：托盘格 → 房间目标位，二次贝塞尔上拱，尺寸/旋转/呼吸 ——
    function paintGhost(tex, flip, x, y, w, rotDeg, alpha, anchorY) {
      if (alpha <= 0.004) return;
      const h = w / (tex.width / tex.height);
      bctx.save();
      bctx.globalAlpha = alpha;
      bctx.translate(x, y);
      bctx.rotate((rotDeg * Math.PI) / 180);
      if (flip) bctx.scale(-1, 1);
      bctx.imageSmoothingQuality = 'high';
      bctx.shadowColor = 'rgba(44,28,12,0.34)';
      bctx.shadowBlur = 18;
      bctx.shadowOffsetY = 9;
      bctx.drawImage(tex, -w / 2, -h * anchorY, w, h);
      bctx.restore();
    }
    function flightOf(it, t) {
      const p = (t - it.start) / payload.dur;
      if (p < 0 || p > 1) return null;
      const arriveP = 1 - payload.visOff / payload.dur; // 引擎接手时刻 = 幽灵到位时刻
      const pm = Math.min(1, p / arriveP); // 到位后静止：交叉溶解期间双图逐像素对齐
      const tgt = targets[it.id];
      const cr = cardRect(t);
      const tsx = cr.dx + tgt.ax * cr.k;
      const tsy = cr.dy + tgt.ay * cr.k;
      const tw = tgt.wp * cr.k;
      const tex = texMap[it.id];
      const thumb = containSize(tex, payload.tray.cell - 10);
      const cell = trayCell(it.order, t);
      const sx = cell.cx;
      const sy = it.renderMode === 'billboard' ? cell.cy + thumb.h / 2 : cell.cy;
      const dxT = tsx - sx, dyT = tsy - sy;
      const len = Math.hypot(dxT, dyT) || 1;
      const side = it.order % 2 === 0 ? 1 : -1;
      const cxp = sx + dxT * 0.5 + side * Math.min(130, len * 0.13);
      const cyp = sy + dyT * 0.5 - Math.min(280, len * 0.32); // 控制点上拱（弧高≈弦高的 1/2）
      const e = easeInOutCubic(pm);
      const qb = (a, b, c2, u) => (1 - u) * (1 - u) * a + 2 * (1 - u) * u * b + u * u * c2;
      let px = qb(sx, cxp, tsx, e);
      let py = qb(sy, cyp, tsy, e);
      py += 6 * Math.sin(Math.PI * e) * Math.sin(2 * Math.PI * 1.6 * t + it.order * 0.9); // ±6px 呼吸
      const rot = tgt.rot + side * 20 * (1 - pm); // 线性收敛：全程保留可见倾角，到位即目标角
      let w = thumb.w + (tw - thumb.w) * easeInOutCubic(pm);
      let alpha = 1;
      if (pm >= 0.999) {
        alpha = Math.max(0, 1 - (p - arriveP) / (payload.visOff / payload.dur));
        if (tgt.mode === 'decal') w *= 1 - 0.12 * (1 - alpha);
      }
      return { x: px, y: py, w, rot, alpha, tex, flip: it.flipX === true, mode: tgt.mode, targetX: tsx, targetY: tsy, targetW: tw, targetH: tw / (tex.width / tex.height), targetRot: tgt.rot };
    }
    function drawGhost(it, t) {
      const f = flightOf(it, t);
      if (!f) return;
      const anchorY = f.mode === 'bb' ? 1 : 0.5;
      paintGhost(f.tex, f.flip, f.x, f.y, f.w, f.rot, f.alpha, anchorY);
    }

    // —— 贴纸托盘 v6：宽度跟随卡片矩形（左右边缘齐平），6×2 大格分页 + 翻页滑动 + swish ——
    function drawTray(t, placed, fp) {
      const TR = payload.tray;
      const crT = cardRect(t);
      const x0 = crT.dx, w0 = crT.dw; // 与卡片同宽同轴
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
      // header：左标签（含页码）+ 右计数（落件 pop）
      let lastLand = -1;
      for (const it of payload.items) if (t >= it.start + payload.dur) lastLand = Math.max(lastLand, it.start + payload.dur);
      const pop = lastLand >= 0 ? 1 + 0.34 * Math.exp(-7 * (t - lastLand)) : 1;
      bctx.save();
      bctx.globalAlpha = 0.92;
      bctx.fillStyle = '#7a5b39';
      bctx.font = FF(800, 20);
      bctx.globalAlpha = clamp01((t - 0.15) / 0.5) * (1 - fp);
      bctx.textAlign = 'right';
      bctx.fillStyle = '#5a3f22';
      bctx.font = FF(800, Math.round(26 * pop));
      bctx.fillText(`${placed} / ${total}`, x0 + w0 - 42, TR.y + 19); // 【P2】右对齐点左移 16px，避让 x900 右轨
      bctx.restore();
      // 单页 12 格（6×2，末页 ≤6 件时单排居中）；翻页 = 全透明度整页滑动 + 托盘盒裁剪（无叠化鬼影）
      const drawPage = (pIdx, offX) => {
        bctx.save();
        roundRectPath(bctx, x0, TR.y, w0, TR.h, 22);
        bctx.clip(); // 页内容裁剪于托盘盒：滑动出界不外溢
        bctx.translate(offX, 0);
        for (let s = 0; s < PAGE; s++) {
          const idx = pIdx * PAGE + s;
          if (idx >= total) continue; // 超出总件数的槽位连格都不画（单排居中页不出现幽灵空格）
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
        // 【P2】鬼影修复：废掉交叉溶解（两页半透明叠印 = 1-2 帧鬼影），改全不透明整页滑动——
        // 滑距取整托盘宽 ×1.05，两页内容恒不相交（间隙 ≥74px），出界部分由托盘盒裁剪
        const q = easeOutCubic(flipDt / 0.26);
        drawPage(page - 1, -w0 * 1.05 * q);
        drawPage(page, w0 * 1.05 * (1 - q));
      } else {
        drawPage(page, 0);
      }
      // footer：CTA（半透明白底条垫开虚线边框）+ 页点（上移 6px 离开虚线、非激活加深加描边）
      bctx.save();
      const footY = TR.y + TR.h - 22;
      const msg = t >= payload.labelAt ? 'make your own — link in bio' : null;
      if (msg) {
        const fa = clamp01((t - payload.labelAt) / 0.3) * (1 - fp);
        if (fa > 0.01) {
          bctx.globalAlpha = fa;
          bctx.font = FF(700, 34); // 【P1】字号 20→34
          const tw = bctx.measureText(msg).width;
          bctx.fillStyle = 'rgba(255,253,248,0.88)';
          roundRectPath(bctx, 540 - (tw + 36) / 2, TR.y + TR.h - 45, tw + 36, 42, 21);
          bctx.fill();
          bctx.fillStyle = '#4a3418'; // 【P1】字色加深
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

    // —— 字效：词级 spring pop ——
    function drawHook(t) {
      const hp = payload.hook;
      const out = 1 - clamp01((t - hp.fadeStart) / 0.4);
      if (out <= 0.01) return;
      const drawLine = (words, y, lineIndex) => {
        bctx.font = FF(800, hp.size);
        const gapW = hp.size * 0.30;
        const widths = words.map((w) => bctx.measureText(w).width);
        const total = widths.reduce((a, b) => a + b, 0) + gapW * (words.length - 1);
        let x = 540 - total / 2;
        words.forEach((word, i) => {
          const t0 = hp.start + (lineIndex === 0 ? 0 : hp.lineGap) + i * hp.wordGap;
          const dt = t - t0;
          if (dt > 0) {
            const q = clamp01(dt / 0.36);
            const pop = 1 + 0.38 * (1 - easeOutBack(q));
            const rot = (-3 * (1 - easeOutCubic(q))) * (Math.PI / 180);
            const off = -18 * (1 - easeOutCubic(q));
            const a = clamp01(dt / 0.12) * out;
            bctx.save();
            bctx.globalAlpha = a;
            bctx.translate(x + widths[i] / 2, y + off);
            bctx.rotate(rot);
            bctx.scale(pop, pop);
            bctx.font = FF(800, hp.size);
            bctx.textAlign = 'center';
            bctx.textBaseline = 'middle';
            bctx.lineJoin = 'round';
            // 【P1】钩子对比度：描边加深到 4.5px（深棕 62%），字色改米金——白卡上不再融边
            bctx.strokeStyle = 'rgba(52,30,10,0.62)';
            bctx.lineWidth = 4.5;
            bctx.shadowColor = 'rgba(38,22,8,0.55)';
            bctx.shadowBlur = 12;
            bctx.shadowOffsetY = 4;
            bctx.strokeText(word, 0, 0);
            bctx.shadowColor = 'transparent';
            bctx.fillStyle = lineIndex === 1 && i >= 1 ? '#F7C204' : '#e8b957';
            bctx.fillText(word, 0, 0);
            bctx.restore();
          }
          x += widths[i] + gapW;
        });
      };
      drawLine(hp.line1, hp.y1, 0);
      if (hp.line2.length > 0) drawLine(hp.line2, hp.y2, 1);
    }

    // —— 字效：04 highlight_box（黑字黄盒，左起擦入）——
    function drawBadge(t) {
      const bd = payload.badge;
      const a = 1 - clamp01((t - bd.out) / 0.38);
      if (a <= 0.01) return;
      const p = easeOutCubic(clamp01((t - bd.at) / 0.26));
      if (p <= 0) return;
      bctx.save();
      bctx.globalAlpha = a;
      bctx.font = FF(800, bd.size);
      const tw = bctx.measureText(bd.text).width;
      const bw = tw + 56, bh = 84;
      bctx.beginPath();
      bctx.rect(540 - bw / 2, bd.y - bh / 2, bw * p, bh);
      bctx.clip();
      bctx.shadowColor = 'rgba(38,22,8,0.35)';
      bctx.shadowBlur = 16;
      bctx.shadowOffsetY = 6;
      roundRectPath(bctx, 540 - bw / 2, bd.y - bh / 2, bw, bh, 16);
      bctx.fillStyle = '#FFF3B0';
      bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.globalAlpha = a * clamp01((t - bd.at - 0.06) / 0.1);
      bctx.fillStyle = '#171009';
      bctx.textAlign = 'center';
      bctx.textBaseline = 'middle';
      bctx.fillText(bd.text, 540, bd.y + 2);
      bctx.restore();
    }

    function drawComposite(t, placed) {
      const fp = clamp01((t - payload.fadeStart) / payload.fadeDur);
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.globalCompositeOperation = 'source-over';
      bctx.globalAlpha = 1;
      // 1) 底纹 + 整体压暗（≈12% 亮度）+ 顶暗 + 暖光晕（呼吸：2 周期/片长，首尾同相）+ 颗粒 + 暗角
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

      // 2) 房间白纸卡（悬浮 + 深投影），内嵌房间（结尾叠化空房）
      const cr = cardRect(t);
      bctx.save();
      roundRectPath(bctx, cr.dx, cr.dy, cr.dw, cr.dh, 26);
      bctx.shadowColor = 'rgba(34,20,9,0.34)';
      bctx.shadowBlur = 104;
      bctx.shadowOffsetY = 52;
      bctx.fillStyle = 'rgba(255,253,248,0.02)';
      bctx.fill();
      bctx.restore();
      bctx.save();
      roundRectPath(bctx, cr.dx, cr.dy, cr.dw, cr.dh, 26);
      bctx.shadowColor = 'rgba(34,20,9,0.55)';
      bctx.shadowBlur = 46;
      bctx.shadowOffsetY = 18;
      bctx.fillStyle = '#fffdf8';
      bctx.fill();
      bctx.restore();
      bctx.save();
      roundRectPath(bctx, cr.dx, cr.dy, cr.dw, cr.dh, 26);
      bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      if (fp > 0) bctx.drawImage(E, cr.dx, cr.dy, cr.dw, cr.dh);
      bctx.globalAlpha = 1 - fp;
      bctx.drawImage(A, cr.dx, cr.dy, cr.dw, cr.dh);
      bctx.globalAlpha = 1;
      bctx.restore();
      bctx.save();
      bctx.strokeStyle = 'rgba(112,86,54,0.20)';
      bctx.lineWidth = 2;
      roundRectPath(bctx, cr.dx + 1, cr.dy + 1, cr.dw - 2, cr.dh - 2, 25);
      bctx.stroke();
      bctx.restore();

      // 3) 托盘纸带
      drawTray(t, placed, fp);
      // 4) 飞行幽灵（画在托盘与纸卡之上，起飞时盖住自己的格子）
      for (const it of payload.items) drawGhost(it, t);
      // 5) 文案层（文字极简原则：只留钩子数字 + 收尾标签）
      drawHook(t);
      drawStickerLabel(t, fp);
    }

    window.__renderFrame = (t) => {
      const visible = payload.items.filter((it) => t >= it.start + payload.dur - payload.visOff);
      const states = visible.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
      const doc = { schemaVersion: 4, scene: { ...scene0, items: states } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      // 落件接触阴影（仅 billboard；提前 0.14s 随引擎件一起出现）
      for (const st of states) {
        if (st.renderMode !== 'billboard') continue;
        const landAt = st.start + payload.dur;
        const age = t - (landAt - payload.visOff);
        if (age < 0) continue;
        const alpha = 0.34 * clamp01(age / 0.10);
        const rx = st.wPx * 0.52;
        const g2 = actx.createRadialGradient(st.x, st.y, 0, st.x, st.y, rx);
        g2.addColorStop(0, 'rgba(140,110,78,' + alpha.toFixed(3) + ')');
        g2.addColorStop(0.5, 'rgba(140,110,78,' + (alpha * 0.5).toFixed(3) + ')');
        g2.addColorStop(1, 'rgba(140,110,78,0)');
        actx.save();
        actx.translate(st.x, st.y);
        actx.scale(1, 0.30);
        actx.translate(-st.x, -st.y);
        actx.fillStyle = g2;
        actx.beginPath();
        actx.arc(st.x, st.y, rx, 0, Math.PI * 2);
        actx.fill();
        actx.restore();
      }
      const placed = payload.items.filter((it) => t >= it.start + payload.dur).length;
      drawComposite(t, placed);
      return B.toDataURL('image/jpeg', 0.92);
    };
    window.__v3 = {
      fontOk,
      target: (i) => {
        const it = payload.items[i];
        const tgt = targets[it.id];
        if (!tgt) return null;
        const cr = cardRect(payload.labelAt + 0.5);
        return {
          x: cr.dx + tgt.ax * cr.k,
          y: cr.dy + tgt.ay * cr.k,
          w: tgt.wp * cr.k,
          h: (tgt.wp / (texMap[it.id].width / texMap[it.id].height)) * cr.k,
          mode: tgt.mode,
        };
      },
      ghost: (i, t) => {
        const it = payload.items[i];
        const f = flightOf(it, t);
        if (!f) return null;
        return { x: f.x, y: f.y, w: f.w, rot: f.rot, alpha: f.alpha, landAt: it.start + payload.dur, start: it.start };
      },
      cell: (i, t) => { const c = trayCell(i, t ?? payload.labelAt); return { x: c.cx, y: c.cy }; },
      tex: (i) => ({ w: texMap[payload.items[i].id].width, h: texMap[payload.items[i].id].height }),
    };
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects, fontOk, nTargets: Object.keys(targets).length };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 进程基建（照抄 print-walkthrough / polished 模式） ==================== */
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

function ensureBackdrop() {
  mkdirSync(OUT_DIR, { recursive: true });
  if (existsSync(BACKDROP_PATH) && !process.env.V3_REBUILD_BACKDROP) return BACKDROP_PATH;
  console.log('[backdrop] 预烘 1080×1920 底纹（showcase.webp → blur14 + 压暗6% + 去饱和10%）…');
  runFfmpeg([
    '-y', '-loglevel', 'error',
    '-i', path.join(TEMPLATE_DIR, 'showcase.webp'),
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

  const PAYLOAD = {
    docUrl: DOC_URL,
    docJson: RAW_DOC,
    total: TOTAL,
    dur: DUR,
    visOff: VIS_OFF,
    fadeStart: FADE_START,
    fadeDur: FADE_DUR,
    cardW: CARD_W,
    cardCy: CARD_CY,
    labelAt: LABEL_AT,
    tray: TRAY,
    pageSize: PAGE_SIZE,
    flips: FLIPS,
    hook: HOOK,
    badge: BADGE,
    label: LABEL,
    items: ITEMS.map(({ kind, pan, ...rest }) =>
      kind === 'bb'
        ? { renderMode: 'billboard', ...rest }
        : { renderMode: 'decal', rotationDeg: rest.rotationDeg ?? 0, ...rest },
    ),
  };

  freePort();
  console.log(`[plan] 片长 ${TOTAL.toFixed(2)}s @${FPS}fps | ${ITEMS.length} 件 | 首件 ${ITEM_START}s 起飞 | 末件落地 ${LAST_LAND.toFixed(2)}s | 标签 ${LABEL_AT.toFixed(2)}s | 叠化 ${FADE_START.toFixed(2)}–${(FADE_START + FADE_DUR).toFixed(2)}s`);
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
    const init = await page.evaluate(vsPageInit, { payload: PAYLOAD, backdrop: backdropDataUrl });
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件，目标 ${init.nTargets}，Baloo=${init.fontOk ? 'yes' : 'NO(兜底)'}，片长 ${TOTAL.toFixed(2)}s @${FPS}fps`);
    if (jsErrors.length > 0) console.log(`[warn] 初始化期 console error ×${jsErrors.length}：${jsErrors[0]}`);

    // 关键帧探针时间表
    const probeTimes = [
      [0.75, 'probe-1-hook-tray'],
      [2.45, 'probe-2-flights'],
      [8.40, 'probe-3-mid'],
      [LABEL_AT + 0.55, 'probe-4-full-label'],
      [12.5, 'probe-7-lastpage'],
      [FADE_START + 0.6, 'probe-5-fade'],
      [TOTAL - 0.13, 'probe-6-loopend'],
    ];

    if (process.env.V4_QUICK || process.env.V3_QUICK) {
      for (const [sec, name] of probeTimes) {
        const url = await page.evaluate((tt) => window.__renderFrame(tt), sec);
        writeFileSync(path.join(OUT_DIR, `quick-${name}.jpg`), Buffer.from(url.split(',')[1], 'base64'));
      }
      const qIdx = Math.min(18, ITEMS.length - 1);
      const qinfo = await page.evaluate(({ idx, tt }) => ({
        ghost: window.__v3.ghost(idx, tt),
        target: window.__v3.target(idx),
        c0: window.__v3.cell(0),
        cLast: window.__v3.cell(Math.max(0, idx)),
      }), { idx: qIdx, tt: ITEMS[qIdx].start + 0.24 });
      console.log('[quick] frames →', OUT_DIR);
      console.log('[quick] info', JSON.stringify(qinfo));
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

    // QA 坐标（页面内与渲染同源；探针件取第 19 件，布局覆盖不足时退到末件）
    const QA_IDX = Math.min(18, ITEMS.length - 1);
    const QA_START = ITEMS[QA_IDX].start;
    const qi = await page.evaluate(({ idx, tGhost }) => ({
      ghost: window.__v3.ghost(idx, tGhost),
      target: window.__v3.target(idx),
      cell0: window.__v3.cell(0),
    }), { idx: QA_IDX, tGhost: QA_START + 0.21 });
    console.log(`[qa] item#${QA_IDX} ${ITEMS[QA_IDX].id} ghost@${(QA_START + 0.21).toFixed(2)}`, JSON.stringify(qi.ghost), 'target', JSON.stringify(qi.target));

    console.log('[audio] 合成 v3 分层音效 WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());
    writeFileSync(path.join(OUT_DIR, 'timeline.json'), JSON.stringify({
      fps: FPS, total: TOTAL, itemStart: ITEM_START, flightDur: DUR, visOff: VIS_OFF,
      labelAt: LABEL_AT, fadeStart: FADE_START, fadeEnd: FADE_START + FADE_DUR,
      tray: TRAY, layoutOverride: OVERRIDE ? 'yes' : 'builtin',
      items: ITEMS.map((it) => ({
        id: it.id, assetId: it.assetId, kind: it.kind,
        start: Number(it.start.toFixed(3)), land: Number((it.start + DUR).toFixed(3)),
        target: it.kind === 'bb' ? { x: it.x, y: it.y, wPx: it.wPx } : { faceId: it.faceId, u: it.u, v: it.v, w: it.w, h: it.h },
      })),
    }, null, 2));

    // QA 裁剪清单（合成坐标来自页面同源计算）
    const QW = 400, QH = 340;
    const gx = qi.ghost ? Math.round(qi.ghost.x) : 540;
    const gy = qi.ghost ? Math.round(qi.ghost.y) : 900;
    const tx = qi.target ? Math.round(qi.target.x) : 540;
    const ty = qi.target ? Math.round(qi.target.y - qi.target.h / 2) : 900;
    const clampCrop = (cx, cy, cw, ch) => `crop=${cw}:${ch}:${Math.round(Math.max(0, Math.min(1080 - cw, cx - cw / 2)))}:${Math.round(Math.max(0, Math.min(1920 - ch, cy - ch / 2)))}`;
    const qa = {
      probes: probeTimes,
      qaItem: ITEMS[QA_IDX].id,
      crops: [
        { t: 8.40, name: 'crop-tray', vf: `crop=820:296:130:962`, scale: 1.4 },
        { t: 12.5, name: 'crop-tray-lastpage', vf: `crop=820:296:130:962`, scale: 1.4 },
        { t: 12.5, name: 'crop-cta-dots', vf: `crop=660:110:210:1158`, scale: 2.0 },
        { t: Number((QA_START + 0.21).toFixed(3)), name: 'crop-ghost-flight', vf: clampCrop(gx, gy, 560, 460), scale: 1.7 },
        { t: Number((QA_START + DUR - 0.06).toFixed(3)), name: 'crop-handoff-before', vf: clampCrop(tx, ty, QW, QH), scale: 2.0 },
        { t: Number((QA_START + DUR + 0.06).toFixed(3)), name: 'crop-handoff-after', vf: clampCrop(tx, ty, QW, QH), scale: 2.0 },
        { t: 1.05, name: 'crop-hook-type', vf: 'crop=1000:280:40:230', scale: 1.5 },
        { t: LABEL_AT + 0.55, name: 'crop-sticker-label', vf: clampCrop(540, LABEL.y, 760, 300), scale: 1.6 },
      ],
      pixelTimes: [0.5, 8.4, 12.5],
    };
    writeFileSync(path.join(OUT_DIR, 'qa.json'), JSON.stringify(qa, null, 2));

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'v4-assembly.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    for (const [sec, name] of qa.probes) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    for (const c of qa.crops) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(c.t), '-i', outMp4, '-frames:v', '1', '-vf', `${c.vf},scale=iw*${c.scale}:-1`, path.join(OUT_DIR, `${c.name}.png`)]);
    }
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(LABEL_AT + 0.75), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'v4-assembly-hero.png')]);

    const vol = spawnSync('ffmpeg', ['-i', outMp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const vmax = /max_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const vmean = /mean_volume:\s*([-\d.]+) dB/.exec(vol.stderr || '');
    const f1 = path.join(FRAME_DIR, 'frame_00001.jpg');
    const fN = path.join(FRAME_DIR, `frame_${String(nFrames).padStart(5, '0')}.jpg`);
    const ps = spawnSync('ffmpeg', ['-loglevel', 'info', '-i', f1, '-i', fN, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true });
    const pm = /average:([^\s]+)/.exec(ps.stderr || '');
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}`);
    console.log(`[done] ${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(2)}s，${nFrames} 帧 @${FPS}fps，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s`);
    console.log(`[audio] max_volume=${vmax ? vmax[1] : '?'} dB，mean_volume=${vmean ? vmean[1] : '?'} dB`);
    console.log(`[loop] 首末帧 PSNR = ${pm ? pm[1] : '?'} dB`);
    // 像素级 QA：卡片/托盘 bbox 左右缘差与卡底-托盘顶间隙（ffmpeg rawvideo + python 逐像素）
    const qaPy = path.join(ROOT, '.runtime', 'videos', 'qa_pixels.py');
    if (existsSync(qaPy)) {
      const pr = spawnSync('python', ['-I', qaPy, outMp4, ...qa.pixelTimes.map(String)], { encoding: 'utf8', windowsHide: true });
      if (pr.stdout && pr.stdout.trim()) console.log(`[qa-pixels]\n${pr.stdout.trim()}`);
      if (pr.status !== 0) console.log(`[qa-pixels] FAILED: ${(pr.stderr || '').slice(-400)}`);
    }
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
