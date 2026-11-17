#!/usr/bin/env node
/**
 * video-disaster-v4.mjs —— 「砸场+救回 He Ruined 3 Hours」v4 升级版（概念/动画/节奏与 v2 完全一致）。
 *
 * v4 三件套（相对 v2）：
 * ① 精修布局：房间位姿逐 id 取 .runtime/layouts/room_shell_A-cozy-full.json（结构与 ITEMS 同构，
 *    落件/爆散/救回次序保留 v2 编排）。已知坑处理：piece-19=遮阳伞、piece-20=野餐篮 —— 资产映射
 *    以布局 JSON 为准（伞立在桌旁、篮在桌前地面）；i11/i18/i13 按布局改为墙饰 decal（不再立地）。
 *    错位彩蛋挪到新布局的净空墙面 (700,300)（原 340,150 在 cozy-full 里被 i15 花环占据）。
 * ② 字效：Baloo 2 + Nunito（FontFace 加载），清除全部 system-ui 旧 pill——
 *    02 hormozi_keyword「3 HOURS. ONE SNEEZE.」+ 05 sticker_badge「CEILING ONE.」盖章揭晓。
 *    键帽 UI 字符也换 Baloo。
 * ②b 文字瘦身（设计原则：解释性文字全删，只留关键文字）：删 diecut 收尾quip 与署名行；
 *    保留开场钩子、彩蛋揭晓、Ctrl+Z 键帽（机制可视化）。
 * ③ TikTok 安全区构图：白卡 x90 y250 w900 h805（卡面即画布原比 960:859）；字幕带中心 y≈950、
 *    diecut y≈1150；Ctrl+Z 键帽 cy 1175（原 1652 在死区）；署名 y1252；相机 rest focus=卡中心、
 *    zoom punch 目标随新卡几何重算；运镜/动画参数（z 序列、时长、震屏）不变。
 *
 * FIX3 修复轮（美学审计 7.5/10）：
 * - P1 结尾：fade-to-black（12.85-13.0 纯黑定格）→ 淡出到品牌米色 #f5efe2；REBOOM_T
 *   12.15→11.8，二次爆散可见窗口 0.45s→0.82s。
 * - P1 punch：目标按 sprite alpha 实测改浇水壶翻转后视觉中心 (700,326)（旧 (700,274) 偏上
 *   52px 打在柜子上）；zoom 峰值 1.95→2.05；badge 跟随 punch 平移、峰值时挂目标正下方 50px，
 *   定格期落 y990（不再长期遮挡格纹毯）。
 * - P2：白闪衰减 0.09→0.15s（@20fps 满 3 帧）；badge 粉底→品牌金底 #F7C204。
 *
 * 用法：node web/scripts/video-disaster-v4.mjs（串行使用 vite :5215）
 * 产物：.runtime/videos/disaster/disaster-v4.mp4（+ frames-v4/、probe-v4-*.png、audio-v4.wav、hero 帧）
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
const FRAME_DIR = path.join(OUT_DIR, 'frames-v4');
const VITE_PORT = 5215; // v4 统一端口（spawn 字符串里同值，两处一起改）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表（时间轴 = v2，逐项不动） ==================== */
const FPS = 20;
const BOOM_T = 1.2;
const GASP_T = 1.0;
const BOOM_DUR = 0.5;
const BOOM_SPREAD = 0.3;
const RECOVERY_T = 2.8;
const RET_STAG = 0.1;
const RET_DUR = 0.16;
const RET_END = RECOVERY_T + RET_STAG * 29 + RET_DUR; // ≈5.86 末件（错位件）落地
const ZOOM_IN_T = 6.1;
const ZOOM_HOLD_T = 8.3;
const ZOOM_OUT_T = 8.9;
const CAP2_T = 6.35;
const CAP2_OUT = 11.2; // badge 提前淡出：11.2+0.55=11.75 恰在 reboom 前归零
const REBOOM_T = 11.75; // FIX3：提前（原 12.15）——给二次爆散 ≥0.8s 可见窗口（11.75→12.55 淡出）
const END_FADE_T = 12.55; // FIX3：结尾淡出到品牌米色（替代旧纯黑定格），可见爆散 0.80s，12.88s 起纯米色定格
const END_FADE_DUR = 0.33;
const TOTAL = 13.0;

/* v4 ①：位姿取精修布局（逐 id 合并），数组顺序 = v2 编排次序（决定爆散级联与救回次序） */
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
const ITEMS = ITEMS_ORDER.map((id) => {
  const p = LAYOUT_POSE.get(id);
  if (!p) throw new Error(`cozy-full 布局缺少 ${id}`);
  return JSON.parse(JSON.stringify(p)); // 深拷贝（billboard/decal 位姿 + zBias）
});

// 爆散目标与救回次序（确定性，= v2）：i21（Watering Can）最后吸回但落错位（180° 贴在天花板边缘净空墙面）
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
  scatterX: clamp(it.renderMode === 'billboard' ? it.x + (rnd() * 2 - 1) * 1300 : 0, 6, 954),
  scatterY: clamp((it.renderMode === 'billboard' ? it.y : 0) + (rnd() * 2 - 1) * 900, 8, 851),
  spin: (rnd() * 2 - 1) * 340,
  boomDelay: rnd() * BOOM_SPREAD,
  retStart: RECOVERY_T + RET_STAG * retIdxOf.get(it.id),
  wrong: it.id === WRONG_ID,
  wrongX: 700, // v4：cozy-full 布局下右墙上部净空区（避开 i15 花环/i11/i18 与拱窗）
  wrongY: 300,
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
  endFadeT: END_FADE_T,
  endFadeDur: END_FADE_DUR,
  // FIX3 P1：punch 目标=倒挂浇水壶（i21）翻转后视觉中心。探针实测（sprite alpha bbox，
  // 180° 绕着地点翻转，anchor=(700,300) wPx=60）：视觉 bbox x[670,729] y[300,352]，
  // 中心 (699.5,326)。旧值 (700,274) 按未翻转矩形算，偏上 52px——badge 因此盖住抽屉柜。
  punch: { cx: 700, cy: 326, bottomY: 352 }, // bottomY=翻转后视觉底缘（badge 挂点基准）
  cap1: '3 HOURS. ONE SNEEZE.',
  cap1Out: 1.35,
  cap2: 'CEILING ONE.',
  card: { x: 90, y: 250, w: 900 }, // v4 安全区白卡（h 由画布比 960:859 导出 ≈805）
  items: ITEMS_FULL.map((it) => ({ ...it })),
};

/* ==================== 程序化音效（AUD2 修复轮：只动本节；画面/时间轴不动） ==================== */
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
  // 1) 吸气 gasp @GASP_T（AUD2 修复：旧 hp=lp-0.55*hp-0.45*hp 是不稳定梳状（=lp-hp），
  //    raw 峰值 12.66 把 master 归一化压到 0.049（-26dB），键盘 click/riser/lofi 全被级联吃掉
  //    → 换成双低通差分带通（lp1-lp2），峰值回到正常量级，呼吸质感不变）
  {
    let lp1 = 0, lp2 = 0;
    add(GASP_T, 0.24, 0, 1.0, (tt) => {
      const x = noise();
      lp1 += 0.3 * (x - lp1);
      lp2 += 0.05 * (x - lp2);
      const bp = lp1 - lp2;
      const env = Math.sin(Math.PI * Math.min(1, tt / 0.24)) ** 1.5;
      return [bp * env * 0.55, bp * env * 0.55];
    });
  }
  // 2) crash @BOOM_T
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
  // 3) 倒带 riser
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
  // 4) 机械键盘连击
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
    add(t0, 0.09, pan, 0.26, (tt) => {
      const env = Math.exp(-tt * 60) * Math.min(1, tt / 0.002);
      const x = noise();
      nlp += 0.5 * (x - nlp);
      return [nlp * env, nlp * env];
    });
    let ph = 0;
    add(t0, 0.07, pan, 0.14, (tt) => {
      const env = Math.exp(-tt * 80);
      ph += (2 * Math.PI * (1500 + 500 * ((retIdxOf.get(it.id) * 7) % 5))) / SR;
      return [Math.sin(ph) * env, Math.sin(ph) * env];
    });
  });
  // 4b) 灾后低频余韵（AUD2 死气修复：crash 1.9s 后衰减殆尽、riser 到 2.8s，之间留缝）——
  //     45Hz 慢衰减 rumble 托住「炸→静→救」的低频连续性
  {
    let ph = 0;
    add(BOOM_T + 0.1, 2.1, 0, 0.30, (tt) => {
      const env = Math.exp(-tt * 1.9) * Math.min(1, tt / 0.06);
      const lfo = 1 + 0.35 * Math.sin(2 * Math.PI * 2.1 * tt);
      ph += (2 * Math.PI * 45) / SR;
      const s = Math.sin(ph) * env * lfo;
      return [s, s];
    });
  }
  // 4c) 环境床（AUD2 死气修复：1.35-8.54s 连续 -35dB 死气 → lp0.045 低通白噪 + 呼吸 LFO
  //     0.17Hz（不恒定响度），跨 1.6→12.85s，与 riser/click/zoom/lofi 共同保证无 ≥3s 死气）
  {
    let lp = 0;
    add(1.6, 11.25, 0, 0.085, (tt) => {
      lp += 0.045 * (noise() - lp);
      const lfo = 0.7 + 0.3 * Math.sin(2 * Math.PI * 0.17 * tt + 1.3);
      const env = Math.min(1, tt / 0.8) * Math.min(1, (11.25 - tt) / 0.4);
      const v = lp * 2.4 * env * lfo;
      return [v, v * 0.9];
    });
  }
  // 5) zoom punch whoosh + thud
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
  // 6) lofi 收尾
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
  // 7) 二次 crash @REBOOM_T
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
  // master：峰值归一化 ~-4dB + 首尾淡出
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
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(L[i] * 32767))), 44 + i * 4 + 2);
  }
  return buf;
}

/* ==================== 页面内逐帧渲染器 ==================== */
async function vsPageInit(payload) {
  try {
    // v4 ②：字效字体（Baloo 2 展示字，仓库内 OFL 可变字体；瘦身稿已无 Nunito 正文）
    const fonts = [
      ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
    ];
    for (const [fam, url] of fonts) {
      const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
      await face.load(); document.fonts.add(face);
    }
    for (const spec of ['800 56px "Baloo 2 Variable"', '800 44px "Baloo 2 Variable"', '800 34px "Baloo 2 Variable"', '800 40px "Baloo 2 Variable"']) {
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
    const easeInOutQuad = (t) => (t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2);
    const easeInOutCubic = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
    const cvClamp = (v, hi) => Math.max(0, Math.min(hi, v));

    // v4 ③：白卡几何（h 由画布比导出）
    const CARD_W = payload.card.w;
    const CARD_H = (A.height / A.width) * CARD_W;
    const CARD_X = payload.card.x, CARD_Y = payload.card.y;
    const REST_FX = 540, REST_FY = CARD_Y + CARD_H / 2; // rest focus = 卡中心

    // 爆散位姿（可逆，= v2 逻辑）
    function itemState(it, t) {
      const base = { ...it, aspectPx: aspects[it.assetId] };
      const boomStart = payload.boomT + (it.boomDelay ?? 0);
      let pBoom = 0;
      if (t >= boomStart && t < payload.reboomT) {
        if (t < boomStart + payload.boomDur) pBoom = clamp01((t - boomStart) / payload.boomDur);
        else if (t < it.retStart) pBoom = 1;
        else pBoom = 1 - easeInOutQuad(clamp01((t - it.retStart) / payload.retDur));
      }
      let p2 = 0;
      if (t >= payload.reboomT) p2 = clamp01((t - payload.reboomT) / 0.32);
      const p = Math.max(pBoom, p2);
      const e = easeOutCubic(p);
      let sizeK;
      if (p <= 0.6) sizeK = 1 - 0.45 * (p / 0.6);
      else sizeK = 0.55 - 0.52 * ((p - 0.6) / 0.4);
      if (p >= 1) sizeK = 0.03;
      if (base.renderMode === 'billboard') {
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
    // 05 sticker_badge（彩蛋揭晓「CEILING ONE.」；FIX3 P2：粉底→品牌金底 #F7C204 + 深字）
    function drawStickerBadge(text, cx, cy, lt, alpha) {
      const p = clamp01(lt / 0.2);
      const s = 0.6 + 0.4 * easeOutBack(p), rot = -0.17 + 0.11 * p;
      g.save(); g.globalAlpha = alpha;
      g.translate(cx, cy); g.rotate(rot); g.scale(s, s);
      g.font = '800 44px "Baloo 2 Variable"';
      const tw = g.measureText(text).width;
      const bw = tw + 52, bh = 78;
      g.shadowColor = 'rgba(0,0,0,0.30)'; g.shadowBlur = 0; g.shadowOffsetX = 5; g.shadowOffsetY = 6;
      roundRectPath(g, -bw / 2, -bh / 2, bw, bh, 20); g.fillStyle = '#F7C204'; g.fill();
      g.shadowColor = 'transparent';
      g.lineWidth = 5; g.strokeStyle = '#ffffff'; roundRectPath(g, -bw / 2, -bh / 2, bw, bh, 20); g.stroke();
      g.fillStyle = '#171009'; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(text, 0, 2);
      g.restore();
    }

    // Ctrl+Z 键帽 UI（救回段；v4 移入安全区 cy≈1175，键帽字符换 Baloo）
    function drawKeys(t) {
      const show = t >= payload.boomT + payload.boomDur + payload.boomSpread && t <= payload.retEnd + 0.5;
      if (!show) return;
      const alpha = Math.min(1, (t - (payload.boomT + 0.7)) / 0.4) * (t > payload.retEnd ? 1 - (t - payload.retEnd) / 0.5 : 1);
      if (alpha <= 0.01) return;
      const cy = 1175;
      let press = 0;
      for (const it of payload.items) {
        const lt = it.retStart + payload.retDur;
        if (t >= lt && t < lt + 0.09) { press = 1 - (t - lt) / 0.09; break; }
      }
      g.save();
      g.globalAlpha = alpha;
      g.font = '800 34px "Baloo 2 Variable"';
      const cap = (x, label, w, sink, accent) => {
        const h = 74;
        roundRectPath(g, x - w / 2, cy - h / 2 + sink * 10, w, h, 14);
        g.fillStyle = accent ? '#ffd66a' : 'rgba(250,246,238,0.95)';
        g.fill();
        g.lineWidth = 3; g.strokeStyle = 'rgba(60,45,25,0.45)'; g.stroke();
        g.fillStyle = accent ? '#4a3405' : '#4a3f2f';
        g.textAlign = 'center'; g.textBaseline = 'middle';
        g.fillText(label, x, cy + 2 + sink * 10);
        roundRectPath(g, x - w / 2 + 4, cy + h / 2 - 6 + (1 - sink) * 6, w - 8, 8, 4);
        g.fillStyle = 'rgba(60,45,25,0.5)'; g.fill();
      };
      cap(462, 'ctrl', 118, 0, false);
      g.globalAlpha = alpha * 0.8;
      g.font = '800 40px "Baloo 2 Variable"';
      g.fillStyle = '#4a3f2f'; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText('+', 540, cy + 2);
      g.globalAlpha = alpha;
      g.font = '800 34px "Baloo 2 Variable"';
      cap(618, 'z', 84, press, true);
      g.restore();
    }

    // 相机（= v2 参数；v4 几何：rest focus/anchor = 卡中心，punch 目标随新卡位置重算）
    // FIX3 P1：punch 峰值 zoom 1.95→2.05（略增，小件浇水壶更可读）；返回 punchP 供 badge 跟随
    function camera(t) {
      const baseZ = 1.0 + 0.045 * easeInOutQuad(clamp01(t / payload.total));
      let z = baseZ, fx = REST_FX, fy = REST_FY, punchP = 0;
      if (t >= payload.gaspT && t < payload.boomT) {
        z += 0.028 * Math.sin(Math.PI * (t - payload.gaspT) / (payload.boomT - payload.gaspT));
      }
      if (t >= payload.zoomInT && t <= payload.zoomOutT) {
        const k2 = CARD_W / W;
        const tx = CARD_X + payload.punch.cx * k2;
        const ty = CARD_Y + payload.punch.cy * k2;
        let p;
        if (t < payload.zoomHoldT) {
          p = easeInOutCubic(clamp01((t - payload.zoomInT) / (payload.zoomHoldT - payload.zoomInT)));
        } else {
          p = 1 - easeInOutCubic(clamp01((t - payload.zoomHoldT) / (payload.zoomOutT - payload.zoomHoldT)));
        }
        punchP = p;
        z = baseZ + (2.05 - baseZ) * p;
        fx = REST_FX + (tx - REST_FX) * p;
        fy = REST_FY + (ty - REST_FY) * p;
        z += 0.012 * Math.sin((t - payload.zoomInT) * 5);
      }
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
      return { z, fx, fy, sx, sy, punchP };
    }

    // FIX3 P1：badge 跟随 punch——punch 目标（浇水壶视觉中心）正下方 50px 处（屏幕坐标）。
    // 复刻 drawComposite 的相机映射（忽略震屏）。
    function badgeFollowPos(cam) {
      const k2 = CARD_W / W;
      const bx = CARD_X + payload.punch.cx * k2;
      const by = CARD_Y + payload.punch.bottomY * k2; // 浇水壶翻转后视觉底缘
      return {
        x: REST_FX + (bx - cam.fx) * cam.z,
        y: REST_FY + (by - cam.fy) * cam.z + 50 + 39, // 50px 间隙 + badge 半高 39
      };
    }

    function drawComposite(t) {
      const W = 1080, H = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, W, H);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, W, H);
      const cam = camera(t);
      const dw = CARD_W, dh = CARD_H;
      const dx = CARD_X, dy = CARD_Y;
      bctx.save();
      bctx.translate(cam.sx, cam.sy);
      bctx.translate(REST_FX, REST_FY);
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
      // 白闪（首次爆散 + 二次爆散；FIX3 P2：衰减 0.09→0.15s = @20fps 满打满算 3 帧）
      const flash = Math.max(
        t >= payload.boomT ? 0.5 * (1 - (t - payload.boomT) / 0.15) : 0,
        t >= payload.reboomT ? 0.42 * (1 - (t - payload.reboomT) / 0.15) : 0,
      );
      if (flash > 0.01) {
        bctx.save(); bctx.globalAlpha = flash;
        bctx.fillStyle = '#ffffff'; bctx.fillRect(0, 0, W, H); bctx.restore();
      }
      // ---- v4 ②字幕层（全部在安全区内；相机外层固定） ----
      // 02 hormozi_keyword：3 HOURS. ONE SNEEZE.（逐词盖章弹入，SNEEZE. 黄色关键词）
      if (t < payload.boomT + 0.4) {
        const a1 = clamp01((t - 0.15) / 0.15) * (1 - clamp01((t - payload.cap1Out) / 0.25));
        if (a1 > 0.01) {
          drawWordLine(payload.cap1, 540, 950, '800 56px "Baloo 2 Variable"',
            (i) => (i === 3 ? '#F7C204' : '#ffffff'), 5, a1,
            (i) => { const p = clamp01((t - 0.2 - i * 0.09) / 0.18); return p === 0 ? 0 : 0.86 + 0.14 * easeOutBack(p); }, 1);
        }
      }
      // 05 sticker_badge：CEILING ONE.（FIX3 P1：跟随 punch 平移，峰值时挂浇水壶正下方 50px；
      // FIX3 P2：定格期（punch 外）落 y990 避免长期遮挡格纹毯）
      if (t >= payload.cap2T && t <= payload.cap2Out + 0.55) {
        const a2 = clamp01((t - payload.cap2T) / 0.05) * (1 - clamp01((t - payload.cap2Out) / 0.55));
        if (a2 > 0.01) {
          const fp = badgeFollowPos(cam);
          const bx = 540 + (fp.x - 540) * cam.punchP;
          const by = 990 + (fp.y - 990) * cam.punchP;
          drawStickerBadge(payload.cap2, bx, by, t - payload.cap2T, a2);
        }
      }
      drawKeys(t);
      // FIX3 P1：尾部淡出到品牌米色（替代旧纯黑定格；二次爆散可见 11.8→12.62 = 0.82s）
      const beige = clamp01((t - payload.endFadeT) / payload.endFadeDur);
      if (beige > 0) {
        bctx.fillStyle = `rgba(245,239,226,${beige})`; bctx.fillRect(0, 0, W, H);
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
// AUD2 音频修复轮摘要（只动 buildWav）：① gasp 梳状滤波（raw 峰值 12.66）曾把 master 归一化
// 压到 0.049 → 双低通差分带通修复，键盘 click 恢复到 -13dBFS 量级（≥-22dBFS 达标）；
// ② click 包络放宽（decay 90→60/120→80）；③ 补灾后 45Hz 余韵 + lp0.045 环境床（1.6-12.85s），
// 消灭 1.35-8.54s 的 ≥3s 连续 -35dB 死气。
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
    writeFileSync(path.join(OUT_DIR, 'audio-v4.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'disaster-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio-v4.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '19', '-pix_fmt', 'yuv420p',
      // 256k：本机 ffmpeg 原生 AAC 在 160k 下对宽带+低频内容会塌 23dB（实测）
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    for (const [sec, name] of [
      [0.7, 'probe-v4-1-full'],
      [1.5, 'probe-v4-2-boom-fly'],
      [3.6, 'probe-v4-3-recover-keys'],
      [7.4, 'probe-v4-4-zoom-gag'],
      [10.9, 'probe-v4-5-hold'],
      [12.0, 'probe-v4-6-reboom'], // FIX3：二次爆散可见窗口
      [12.75, 'probe-v4-7-endfade'], // FIX3：米色淡出中
      [12.95, 'probe-v4-8-endbeige'], // FIX3：结尾定格=品牌米色（非纯黑）
    ]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 放大裁剪：键帽 UI 带（QA 安全区下缘）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '3.6', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=1080:230:0:1090,scale=1512:322:flags=neighbor', path.join(OUT_DIR, 'qa-v4-keys-band.png')]);
    // FIX3 放大裁剪：zoom punch 目标区（浇水壶 + badge 挂点，QA punch 对准）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '7.4', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=760:560:160:420,scale=1140:840:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-punch.png')]);
    // hero 帧：zoom punch 到天花板彩蛋 + CEILING ONE. 盖章（最抓眼的一帧）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '7.4', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'disaster-v4-hero.png')]);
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
