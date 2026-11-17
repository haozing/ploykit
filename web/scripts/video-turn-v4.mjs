#!/usr/bin/env node
/**
 * video-turn-v4.mjs —— 「眨眼即动 Weeping Angel」v4 升级版（概念/动画/节奏与 v2 完全一致）。
 *
 * v4 三件套（相对 v2）：
 * ① 精修布局：房间位姿逐 id 取 .runtime/layouts/room_shell_A-cozy-full.json（落件/眨眼分组保留 v2
 *    编排）。已知坑处理：piece-19=遮阳伞、piece-20=野餐篮 —— 资产映射以布局 JSON 为准；
 *    i11/i18/i13 按布局改为墙饰 decal（墙是安全的，本来就不该醒）。
 * ② 字效：Baloo 2 + Nunito（FontFace 加载），清除全部 system-ui 旧 pill——
 *    09 editorial_minimal 开场「the stickers move / when you're not looking.」（极简更瘆人）
 *    + 02 hormozi_keyword 终幕「THEY KNOW YOU'RE WATCHING.」（WATCHING. 黄色关键词，单行）。
 * ②b 文字瘦身（设计原则：解释性文字全删，只留关键文字）：删署名行；两幕字幕属叙事关键保留，
 *    终幕精简为单行。
 * ③ 统一构图（v4.1 修复轮）：白卡固定 794×710 @ (143,250)；底部静置贴纸托盘（整段移植旗舰
 *    video-v4-assembly 系统：y971 h285、6 列×2 行分页 cell115 gapX14、die-cut 白边缩略图、
 *    页点、盒左右缘与卡片齐平）——"这个房间的演员表"：全 30 张 thumbs、无勾、无落件时序；
 *    翻页只发生在眨眼 wash 内（motion 藏进 blink，不破"不看才动"的前提）；末页 6 件 ≤6 →
 *    单排居中（泛化规则）。房间图 12px 白纸 mat 压边。
 *    运镜适配：v4 的整卡推近（z≤1.24，底边会撞托盘）改为房间图在固定卡窗内推近
 *    （锚 = 图区顶边中点，zoom 数值序列/时长不变——" lean in " 体感一致，卡/托盘几何恒定）。
 *
 * v4.1 修复（美学审计）：
 *   - P1 眨眼 wash 谷底太浅（家具 ~75% 可见，观众看到"跳一下"）→ 谷底白 wash 0.72
 *     持 0.12s（家具可见度 ≤28%），前 0.05s 闭眼渐入 / 后 0.14s 睁眼渐显（偷动被盖住）。
 *   - P2 开场字幕字重 600→700、描边 3.5→4.5px。
 *
 * 用法：node web/scripts/video-turn-v4.mjs（串行使用 vite :5214）
 * 产物：.runtime/videos/turn/turn-v4.mp4（+ frames-v4/、probe-v4-*.png、audio-v4.wav、hero 帧）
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
const FRAME_DIR = path.join(OUT_DIR, 'frames-v4');
const VITE_PORT = 5214; // 本轮统一端口（spawn 字符串用同一常量插值）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表（时间轴 = v2，逐项不动） ==================== */
const FPS = 20;
const TOTAL = 12.0;
const BLINKS = [2.0, 3.5, 4.9, 6.2]; // 4 次常规眨眼（间隔 1.5/1.4/1.3 渐短）
const FINAL = 7.5; // 最后一次眨眼：全员正对 + punch + 静默拍
const CHOIR_T = 8.1;
const CAP2_T = 8.35;
const ALL_BLINKS = [...BLINKS, FINAL];

/* v4 ①：位姿取精修布局（逐 id 合并），数组顺序/眨眼分组 = v2 编排 */
const LAYOUT = JSON.parse(
  readFileSync(path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json'), 'utf8'),
);
const LAYOUT_POSE = new Map(LAYOUT.items.map((it) => [it.id, it]));
const ITEMS_ORDER = [
  'i25', 'i28', 'i26', 'i27', 'i30', 'i29',
  'i01', 'i02', 'i05', 'i06', 'i11', 'i07', 'i08', 'i04', 'i03',
  'i19', 'i09', 'i10', 'i22', 'i12', 'i23', 'i24', 'i21', 'i20',
  'i15', 'i16', 'i17', 'i14', 'i13', 'i18',
];
// 眨眼分组（= v2；i11/i18/i13 在精修布局里是墙饰 decal，不参与醒来）
const BLINK_GROUP = {
  i01: 3, i02: 2, i05: 1, i06: 1, i07: 1, i08: 1,
  i04: 2, i03: 2, i19: 2, i09: 2,
  i10: 3, i22: 3, i21: 3,
  i12: 4, i23: 4, i24: 4, i20: 4,
};
const ITEMS = ITEMS_ORDER.map((id) => {
  const p = LAYOUT_POSE.get(id);
  if (!p) throw new Error(`cozy-full 布局缺少 ${id}`);
  const it = JSON.parse(JSON.stringify(p));
  if (BLINK_GROUP[id] !== undefined) it.blinkGroup = BLINK_GROUP[id];
  return it;
});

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
  if (it.renderMode !== 'billboard') return { ...it, start: 0 };
  const sideYaw = (it.x < 480 ? -1 : 1) * (17 + Math.round(rnd() * 3));
  return { ...it, start: 0, sideYaw };
});

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
// v4.1 统一构图：白卡 794×710 @ (143,250) + 静置贴纸托盘（演员表：全 thumbs 无勾）
const CARD = { x: 143, y: 250, w: 794, h: Math.round(794 * (859 / 960) * 10) / 10 }; // 卡底 960.8
const TRAY = {
  y: 971, h: 285, cols: 6, rows: 2, cell: 115, gapX: 14, gapY: 8,
  gridW: 6 * 115 + 5 * 14, // 760
  gridY: 997,
};
const PAGE_SIZE = 12;
// 静置托盘翻页只在眨眼 wash 内发生（motion 藏进 blink）：blinks[0..2] 依次 0→1→2→0
const TRAY_FLIPS = [BLINKS[0], BLINKS[1], BLINKS[2]];
const CAP1_Y = [834, 895]; // 开场两行（随新卡几何等比上移，恒在卡内）
const CAP2_Y = 890; // 终幕单行
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  blinks: ALL_BLINKS,
  finalBlink: FINAL,
  cap2At: CAP2_T,
  cap1a: 'the stickers move',
  cap1b: "when you're not looking.",
  cap2: "THEY KNOW YOU'RE WATCHING.",
  card: CARD,
  tray: TRAY,
  pageSize: PAGE_SIZE,
  trayFlips: TRAY_FLIPS,
  cap1Y: CAP1_Y,
  cap2Y: CAP2_Y,
  items: ITEMS_FULL.map((it) => ({ ...it })),
};

/* ==================== 程序化音效（= v2 原样保留） ==================== */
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
  // 1) 心跳：lub-dub，间隔渐密、渐强渐升频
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
  // 2) 钟摆 tick
  for (let k = 0; k < LUBS.length - 1; k++) {
    const tt0 = (LUBS[k] + LUBS[k + 1]) / 2;
    add(tt0, 0.04, k % 2 ? 0.25 : -0.25, 0.11, (t) => {
      const env = Math.exp(-t * 80) * Math.min(1, t / 0.001);
      return [Math.sin(2 * Math.PI * 1450 * t) * env, Math.sin(2 * Math.PI * 1450 * t) * env];
    });
  }
  // 3) 每次眨眼一声玻璃轻响：C7(2093)+E7(2637) 协和大三度（原 C7+F#7=三全音已弃），
  //    每声 ±80Hz 随机失谐模拟玻璃非谐性（5 次不重样）
  let gseed = 0x51a5;
  const grnd = () => { gseed = (gseed * 1664525 + 1013904223) & 0x7fffffff; return gseed / 0x7fffffff; };
  ALL_BLINKS.forEach((bt, k) => {
    const pan = k % 2 ? 0.3 : -0.3;
    const g = k === ALL_BLINKS.length - 1 ? 0.22 : 0.15;
    const f1 = 2093 + (grnd() - 0.5) * 160;
    const f2 = 2637 + (grnd() - 0.5) * 160;
    add(bt, 0.08, pan, g, (tt) => {
      const env = Math.exp(-tt * 42) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * f1 * tt) * env, Math.sin(2 * Math.PI * f1 * tt) * env];
    });
    add(bt + 0.07, 0.1, pan, g * 0.85, (tt) => {
      const env = Math.exp(-tt * 36) * Math.min(1, tt / 0.002);
      return [Math.sin(2 * Math.PI * f2 * tt) * env, Math.sin(2 * Math.PI * f2 * tt) * env];
    });
  });
  // 4) choir hit @CHOIR_T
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
  // 5) 尾段轻垫
  [130.81, 196.0, 261.63].forEach((f, k) => {
    let ph = 0;
    add(8.8, TOTAL - 8.8, k % 2 ? 0.12 : -0.12, 0.075, (tt) => {
      const env = Math.min(1, tt / 0.8) * Math.exp(-Math.max(0, tt - (TOTAL - 8.8 - 0.9)) * 2.5);
      ph += (2 * Math.PI * f) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  });
  // master：软限幅 + 峰值归一化 + 尾部淡出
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
    // v4 ②：字效字体（Baloo 2 展示字 + Nunito 正文）
    const fonts = [
      ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
      ['Nunito Variable', '/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2'],
    ];
    for (const [fam, url] of fonts) {
      const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
      await face.load(); document.fonts.add(face);
    }
    for (const spec of ['800 46px "Baloo 2 Variable"', '600 48px "Nunito Variable"']) {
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
    // 托盘缩略图（旗舰工艺：dieCutWrap 白边烘焙）——静置演员表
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
    const easeInOut = (t) => t * t * (3 - 2 * t);
    const easeOutCubic = (t) => 1 - Math.pow(1 - t, 3);
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };

    const blinkCount = (t) => {
      let n = 0;
      for (const b of payload.blinks) if (t >= b) n++;
      return n;
    };

    // 眨眼即动：billboard 醒来后 yaw 正对 + 每次眨眼向镜头爬近一步；decal 永不动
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

    /* ---------- v4 ②：字效绘制原语（抄自 typo-demo.mjs，作用域绑 bctx） ---------- */
    const g = bctx;
    function strokeTextMain(text, cx, cy, font, fill, strokeW, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.lineJoin = 'round'; g.miterLimit = 2;
      g.shadowColor = 'rgba(0,0,0,0.45)'; g.shadowBlur = 14; g.shadowOffsetY = 3;
      g.lineWidth = strokeW; g.strokeStyle = '#171009';
      g.strokeText(text, cx, cy);
      g.shadowColor = 'transparent';
      g.fillStyle = fill; g.fillText(text, cx, cy);
      g.restore();
    }
    function wordsOf(text, font) {
      g.font = font;
      const parts = text.split(' ');
      const spaceW = g.measureText(' ').width;
      const ws = parts.map((w) => ({ w, width: g.measureText(w).width }));
      const total = ws.reduce((s, x) => s + x.width, 0) + spaceW * (ws.length - 1);
      return { ws, spaceW, total };
    }
    function drawWordLine(text, cx, cy, font, fillFn, strokeW, alpha, scaleFn, baseScale) {
      const { ws, spaceW, total } = wordsOf(text, font);
      let x = cx - total / 2;
      ws.forEach((word, i) => {
        const s = (scaleFn ? scaleFn(i) : 1) * (baseScale || 1);
        g.save();
        g.translate(x + word.width / 2, cy);
        g.scale(s, s);
        strokeTextMain(word.w, 0, 0, font, fillFn(i), strokeW, alpha);
        g.restore();
        x += word.width + spaceW;
      });
    }

    // 镜头：眨眼间完全静止（每眨一步 +3%）；最后眨眼 punch 1.24 → settle 1.16 → 缓拉回 1.03。
    // v4：缩放锚 = 卡顶边中点 (540,250)——顶边钉在安全线上，z=1.24 底边 1248 仍在安全带内。
    function zoomAt(t) {
      if (t < payload.finalBlink) return 1.0 + 0.03 * blinkCount(t);
      if (t < payload.finalBlink + 0.25) return 1.12 + 0.12 * easeOutCubic((t - payload.finalBlink) / 0.25);
      if (t < 8.2) return 1.24 - 0.08 * easeInOut((t - payload.finalBlink - 0.25) / 0.45);
      return 1.16 - 0.13 * easeInOut(clamp01((t - 8.2) / 3.0));
    }

    /* ---- 静置贴纸托盘（旗舰系统移植；全 thumbs 无勾 = 房间演员表；盒 x/w 跟随卡片矩形） ---- */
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
    function drawTray(t) {
      const TR = payload.tray;
      const cr = cardRect();
      const x0 = cr.dx, w0 = cr.dw; // 与卡片同宽同轴（左右缘齐平）
      const total = payload.items.length;
      const PAGE = payload.pageSize;
      const nPages = Math.ceil(total / PAGE);
      // 翻页只在眨眼 wash 内发生（0→1→2→0 循环回首页）；滑页动画 0.26s，大半藏在 wash 里
      let page = 0, prevPage = 0, flipRef = -1;
      for (let k = 0; k < payload.trayFlips.length; k++) {
        if (t >= payload.trayFlips[k]) { prevPage = page; page = (k + 1) % nPages; flipRef = payload.trayFlips[k]; }
      }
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
      // header：右上计数（静置满员，无 pop）
      bctx.save();
      bctx.globalAlpha = 0.92;
      bctx.textAlign = 'right';
      bctx.fillStyle = '#5a3f22';
      bctx.font = '800 26px "Nunito Variable"';
      bctx.fillText(total + ' / ' + total, x0 + w0 - 26, TR.y + 19);
      bctx.restore();
      // 单页格网：全 thumbs、无勾（演员表；不做落件时序）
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
          const th = thumbMap[payload.items[idx].id];
          bctx.save();
          bctx.shadowColor = 'rgba(80,54,24,0.22)';
          bctx.shadowBlur = 6;
          bctx.shadowOffsetY = 3;
          bctx.drawImage(th, cell.cx - th.width / 2, cell.cy - th.height / 2);
          bctx.restore();
        }
        bctx.restore();
      };
      if (flipping) {
        const q = easeOutCubic((t - flipRef) / 0.26);
        drawPage(prevPage, -380 * q, 1 - q);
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
      // v4.1：卡固定（794×710，底边 960.8 恒不撞托盘 y971）；推近改为房间图在卡窗内
      // zoom（锚 = 图区顶边中点——"顶边钉住"语义保留，zoom 数值序列不变）
      const z = zoomAt(t);
      const iw0 = C.w - 24, ih0 = iw0 * (A.height / A.width);
      const iw = iw0 * z, ih = ih0 * z;
      const ix = 540 - iw / 2, iy = C.y + 12; // 图区顶边钉住
      bctx.save();
      bctx.shadowColor = 'rgba(93,74,48,0.20)';
      bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 30);
      bctx.fillStyle = '#fffdf8'; bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.save();
      roundRectPath(bctx, C.x, C.y, C.w, C.h, 30); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(A, ix, iy, iw, ih);
      // 12px 白纸 mat 压边（三片统一；推近时房间图溢出被 mat 盖住，卡缘恒白可测）
      bctx.fillStyle = '#fffdf8';
      bctx.fillRect(C.x, C.y, C.w, 12);
      bctx.fillRect(C.x, C.y + C.h - 12, C.w, 12);
      bctx.fillRect(C.x, C.y + 12, 12, C.h - 24);
      bctx.fillRect(C.x + C.w - 12, C.y + 12, 12, C.h - 24);
      bctx.restore();
      // v4.1：去 2.5px 描边（QA 卡白阈值直测卡缘；alpha 0.16 视觉贡献可忽略）
      bctx.restore();
      // 静置托盘（演员表）
      drawTray(t);
      // ---- 字幕层 ----
      // 09 editorial_minimal：开场两行（v4.1：字重 700、描边 4.5px——白卡边距上更稳）
      const a1 = clamp01(t / 0.5) * (1 - clamp01((t - 6.5) / 0.4));
      if (a1 > 0.01) {
        const dy1 = (1 - easeOutCubic(clamp01(t / 0.5))) * 10;
        strokeTextMain(payload.cap1a, 540, payload.cap1Y[0] + dy1, '700 48px "Nunito Variable"', '#fffdf8', 4.5, a1);
        strokeTextMain(payload.cap1b, 540, payload.cap1Y[1] + dy1, '700 48px "Nunito Variable"', '#fffdf8', 4.5, a1);
      }
      // 02 hormozi_keyword：终幕单行（瘦身稿），WATCHING. 黄色关键词，逐词盖章弹入
      if (t >= payload.cap2At) {
        const a2 = clamp01((t - payload.cap2At) / 0.45);
        if (a2 > 0.01) {
          drawWordLine(payload.cap2, 540, payload.cap2Y, '800 46px "Baloo 2 Variable"',
            (i) => (i === 3 ? '#F7C204' : '#ffffff'), 6, a2,
            (i) => { const p = clamp01((t - payload.cap2At - i * 0.09) / 0.18); return p === 0 ? 0 : 0.86 + 0.14 * easeOutBack(p); }, 1);
        }
      }
      // v4.1 眨眼 wash：闭眼渐入(0.05s) → 谷底 0.72 持 0.12s（家具可见度 ≤28%，"偷动"被盖住）
      // → 睁眼渐显(0.14s)。终眨谷底 0.95。总窗 0.31s ≈ 6 帧 @20fps。
      for (const bt of payload.blinks) {
        const dtb = t - bt;
        if (dtb < -0.05 || dtb >= 0.26) continue;
        const isFinal = bt === payload.finalBlink;
        const peak = isFinal ? 0.95 : 0.72;
        let fa;
        if (dtb < 0) fa = peak * 0.7 * ((dtb + 0.05) / 0.05);
        else if (dtb < 0.12) fa = peak;
        else fa = peak * (1 - (dtb - 0.12) / 0.14);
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
    writeFileSync(path.join(OUT_DIR, 'audio-v4.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'turn-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio-v4.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧：静置+开场字幕+托盘p0 / 翻页1后 / 翻页2后（末页单排）/ 回p0 / 末眨后正对+终幕 / 尾段
    for (const [sec, name] of [
      [1.5, 'probe-v4-1-still'], [3.0, 'probe-v4-2-page1'], [4.3, 'probe-v4-3-page2'],
      [5.5, 'probe-v4-4-page0'], [8.6, 'probe-v4-5-facing'], [11.4, 'probe-v4-6-end'],
    ]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // A/B 位移自查：末眨前 vs 末眨后，同一画布区域裁剪放大（新卡几何 x143..937）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '7.4', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=780:690:150:335,scale=1170:1035:flags=neighbor', path.join(OUT_DIR, 'qa-v4-ab-before.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '8.6', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=780:690:150:335,scale=1170:1035:flags=neighbor', path.join(OUT_DIR, 'qa-v4-ab-after.png')]);
    // v4.1 wash A/B：眨眼谷底（3.55）vs 眨眼前（3.45）——验证谷底把家具压到 ≤28% 可见
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '3.45', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'qa-v4-wash-before.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '3.55', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'qa-v4-wash-trough.png')]);
    // v4.1 托盘放大：三页演员表 + 开场/终幕字幕
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '1.5', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=830:300:125:965,scale=1245:450:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-tray-p0.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '4.3', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=830:300:125:965,scale=1245:450:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-tray-p2.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '1.5', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=900:230:90:790,scale=1350:345:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-cap1.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '9.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=900:150:90:815,scale=1350:225:flags=neighbor', path.join(OUT_DIR, 'zoom-v4-cap2.png')]);
    // hero 帧：末眨后全员正对 + THEY KNOW YOU'RE WATCHING.（9.2s：逐词盖章完成、黄色关键词在画）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '9.2', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'turn-v4-hero.png')]);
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
