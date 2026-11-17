#!/usr/bin/env node
/**
 * build-day-ir.mjs —— 从 day manifest 生成 Video Studio IR
 * （「同一房间的一天」复刻项目）。
 *
 * ===== v2 blend 架构（ploykit v0.33.1 mixBlendMode 实战瘦身第一连）=====
 * 原 FRICTION 清单第 4 条：无 blend mode，day 色温被迫离散 5 态卡。
 * v2 把 5 张整卡瘦身成「1 张基准卡 + 5 组色罩元素」：
 *
 *   card-base.png（素色，零 grade）      → 常驻整卡（30 件完成态位姿）
 *   grade_k0..k4  multiply 色罩 shape    → 窗口交叉 fade（mul=STATE_T 时刻
 *                                          gradeAt 的插值色，与 v1 烘进 k 卡
 *                                          的色值同源同刻——罩卡内房间区，
 *                                          不是全屏：v1 色温烘在房间图上，
 *                                          卡外底纹/mat 无色温）
 *   veil_k*       normal 色罩 shape      → veil=α 0 时省略；k3 黄昏/k4 夜用
 *                                          rgba(veilRGB, veilA) 罩（source-over
 *                                          语义与原片 applyGrade 相同）
 *   night_veil_k4 soft-light 深蓝罩      → 夜态兜底：k4 veil 以 normal 罩近
 *                                          似（精确）；soft-light 备选记录在
 *                                          报告（实测 normal 更贴原片数学）
 *   mist_overlay  白色渐变近似           → 清晨薄雾（底部浓白纱）。IR shape
 *                                          无渐变支持——用两层叠 alpha 近似
 *                                          （0.35m@上段 + m@下段）；loop 缝
 *                                          回升段同罩复用
 *
 * 原片数学（applyGrade）：
 *   out = ((p × mul/255) × (1-veilA) + veilRGB×veilA) × (1-mist) + mistWhite×mist
 * v2 IR 逐项映射：
 *   p × mul/255           → multiply 色罩（CSS multiply 与 canvas globalComposite-
 *                           Operation='multiply' 同公式，浏览器合成精度内一致）
 *   veil source-over      → normal 罩 rgba(veilRGB, veilA)（同一合成序：
 *                           multiply 罩 z=11 → veil 罩 z=12，自下而上同序叠加）
 *   mist                  → 白纱 normal 罩（α 顶部 0.35m / 底部 m 两段近似）
 *   glow 窗光斑           → 丢失（v1 烘进卡里；v2 色罩是平色无径向渐变——
 *                           差异主要在 k2/k3 窗位局部，记录保真边界）
 *   star 星光             → 丢失（v1 静态烘入 k4；v2 无）
 *   shadow 黄昏软投影      → 丢失（v1 烘 k3 卡底）
 *
 * 编排设计（其余层与 v1 一致）：
 *   背景奶油纸色 #f5efe2              → 原生 shape
 *   托盘 p0/p2                         → 窗口硬切（同 v1）
 *   时间戳 ×5+1                        → 窗口切换（同 v1）
 *   开场钩子 cap                       → fadeIn/fadeOut 窗口（同 v1）
 *   loop 缝（14.15s 起）               → grade_k4 持有 + grade_k0 副本 fadeIn
 *                                       （叠化回清晨，同 v1 k0_loop 语义）
 *
 * 窗口几何与 v1 逐帧一致：同一 KEYS 中点缝 + 0.8s 线性交叉 fade——
 * v1 是两卡 opacity 对半混合，v2 是两 multiply 色罩 opacity 对半混合。
 * 数学上 (p×c1)×a + (p×c2)×(1-a) = p×lerp(c1,c2,a)（opacity 混合对 multiply
 * 罩是线性的）——缝中点两侧语义一致。
 *
 * 已知近似（v2 相对原片的保真边界，报告记录）：
 *   - 建造段逐件落件动画 → 基准卡直接呈现（同 v1）
 *   - glow 光斑 / star 星光 / 黄昏软投影 → 无（v1 有静态烘入）
 *   - 薄雾线性渐变 → 两段 alpha 阶梯近似
 *   - 连续色温渐变 → 5 态交叉 fade（同 v1）
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'day-pilot');
const m = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(m.total * FPS);
const END = DUR_FRAMES - 1;
const LF = m.loopStart; // 14.15

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 背景（原生 shape） */
elements.push({ id: 'el_bg', type: 'shape', color: '#f5efe2', x: 0, y: 0, w: 1080, h: 1920, z: 0 });

/* ===== 2) v2 色温系统：基准卡 + multiply/veil/mist 色罩 ===== */
{
  const base = m.cardBase;
  const RR = base.roomRect; // 卡内房间图区（12px mat 内缩）——色罩只罩这里
  const hex = (rgb) => '#' + rgb.map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');

  // STATE_T 时刻的 grade（与 v1 烘 card-k* 的 grade 同源同刻——
  // export-day-assets.mjs 的 STATE_T=[4.4,6.9,9.4,11.9,13.8]）
  const K = m.gradeKeys;
  const lp = (a, b, k) => a + (b - a) * k;
  const gradeAt = (t) => {
    if (t <= K[0].t) return K[0];
    if (t >= m.loopStart) {
      const k = Math.min(1, (t - m.loopStart) / m.loopFade);
      return { mul: K[4].mul.map((v, c) => lp(v, K[0].mul[c], k)), veil: K[4].veil.map((v, c) => lp(v, K[0].veil[c], k)) };
    }
    for (let i = 0; i < K.length - 1; i++) {
      if (t <= K[i + 1].t) {
        const k = (t - K[i].t) / (K[i + 1].t - K[i].t);
        return { mul: K[i].mul.map((v, c) => lp(v, K[i + 1].mul[c], k)), veil: K[i].veil.map((v, c) => lp(v, K[i + 1].veil[c], k)) };
      }
    }
    return K[4];
  };
  const STATE_T = [4.4, 6.9, 9.4, 11.9, 13.8];
  const G = STATE_T.map((t) => {
    const g = gradeAt(t);
    return { mulHex: hex(g.mul), veilRGB: g.veil.slice(0, 3), veilA: g.veil[3] };
  });

  // 2a) 基准卡常驻（素色，整卡含 pad 底影——与 v1 卡 PNG 同 rect 同 z）
  elements.push({
    id: 'card_base', type: 'image', src: `video/day/${base.file}`,
    x: base.rect.x, y: base.rect.y, w: base.rect.w, h: base.rect.h, z: 10,
  });

  // 色罩几何：房间图区，但要剪掉底部 mat 底条重叠——房间图底 950.99 vs mat 底条
  // 起 948.5（v1 合成序里 mat 画在 grade 之后 = 这 2.49px 是无色温白边，色罩不得盖）
  const OV = { x: RR.x, y: RR.y, w: RR.w, h: Math.round(RR.h - 2.0) }; // 盖到 y=948 整行（过渡行带色），949 起 mat 白

  // 2b) 5 个 multiply 色罩：窗口 = v1 整卡窗口（KEYS 中点缝 ± 0.4s 交叉 fade）
  const KT = m.keys.map((k) => k.t); // [3.8,6.4,8.9,11.4,13.4]
  const mids = KT.slice(1).map((t, i) => (t + KT[i]) / 2); // [5.1,7.65,10.15,12.4]
  const XFADE = 0.8;
  const wins = [];
  for (let k = 0; k < 5; k++) {
    const from = k === 0 ? 0 : mids[k - 1] - XFADE / 2;
    const to = k === 4 ? LF + m.loopFade : mids[k] + XFADE / 2;
    wins.push({ k, from, to });
  }
  for (const w of wins) {
    const anims = [];
    if (w.k > 0) {
      anims.push({ id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(XFADE * FPS), easing: 'linear' });
      if (w.k < 4) anims.push({ id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(XFADE * FPS), easing: 'linear' });
    }
    elements.push({
      id: `grade_k${w.k}`, type: 'shape', color: G[w.k].mulHex,
      x: OV.x, y: OV.y, w: OV.w, h: OV.h, z: 11,
      startFrame: F(w.from), endFrame: F(w.to), animations: anims,
      mixBlendMode: 'multiply',
    });
    // veil 罩（normal）：α 阈值 0.03 以上才值得（k3 黄昏暖橙 / k4 夜深蓝）
    if (G[w.k].veilA > 0.03) {
      const [vr, vg, vb] = G[w.k].veilRGB.map(Math.round);
      elements.push({
        id: `veil_k${w.k}`, type: 'shape',
        color: `rgba(${vr},${vg},${vb},${G[w.k].veilA.toFixed(3)})`,
        x: OV.x, y: OV.y, w: OV.w, h: OV.h, z: 12,
        startFrame: F(w.from), endFrame: F(w.to), animations: anims.map((a) => ({ ...a, id: nid('v') + a.id })),
      });
    }
  }

  // 2c) loop 缝：grade_k0 副本 fadeIn（叠化回清晨；k4 罩不淡出到 LF+loopFade）
  elements.push({
    id: 'grade_k0_loop', type: 'shape', color: G[0].mulHex,
    x: OV.x, y: OV.y, w: OV.w, h: OV.h, z: 13,
    startFrame: F(LF), endFrame: END,
    animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(m.loopFade * FPS), easing: 'linear' }],
    mixBlendMode: 'multiply',
  });
  if (G[0].veilA > 0.03) {
    const [vr, vg, vb] = G[0].veilRGB.map(Math.round);
    elements.push({
      id: `veil_k0_loop`, type: 'shape',
      color: `rgba(${vr},${vg},${vb},${G[0].veilA.toFixed(3)})`,
      x: OV.x, y: OV.y, w: OV.w, h: OV.h, z: 13,
      startFrame: F(LF), endFrame: END,
      animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(m.loopFade * FPS), easing: 'linear' }],
    });
  }

  // 2d) 清晨薄雾 + loop 回升（v1 烘进卡里的底部浓白纱；原片 mistMax=0.22，
  // 线性渐变 α(y)=m*(0.35+0.65*(y-0.3H)/0.7H)，y 从房间区 30% 到底部）。
  // IR shape 无渐变——4 段阶梯近似（覆盖渐变区间 0.30H..H，其上无雾；
  // 每段取段内中点 α）。窗口：清晨段 0→mistEnd(7.2)（mist 在 3.9-7.2 间
  // smoothstep 消失，近似为末端 2.1s 线性 fadeOut）+ loop 缝 LF→END fadeIn 回升。
  {
    const mm = m.mist; // {max,start,end}
    const NB = 4; // 阶梯段数（2 段试过：清晨 36.0dB；4 段更贴线性渐变）
    const rampTop = 0.30 * RR.h; // 渐变区间起点（房间区内相对 30%）
    const rampH = RR.h - rampTop;
    const bandH = rampH / NB;
    const mkBand = (i, loop) => {
      const mid = rampTop + bandH * (i + 0.5); // 段中点（渐变 α 取样点）
      const a = (mm.max * (0.35 + 0.65 * (mid - rampTop) / rampH)).toFixed(3);
      return {
        id: `mist_b${i}${loop ? '_loop' : ''}`, type: 'shape',
        color: `rgba(255,253,245,${a})`,
        x: RR.x, y: RR.y + rampTop + bandH * i, w: RR.w, h: bandH, z: 12,
        startFrame: loop ? F(LF) : 0, endFrame: loop ? END : F(mm.end),
        animations: [{
          id: nid(loop ? 'mfi' : 'mfo'), type: loop ? 'fadeIn' : 'fadeOut',
          durationFrames: Math.round((loop ? m.loopFade : 2.1) * FPS), easing: 'linear',
        }],
      };
    };
    for (let i = 0; i < NB; i++) elements.push(mkBand(i, false));
    for (let i = 0; i < NB; i++) elements.push(mkBand(i, true));
  }
}

/* 3) 托盘两态窗口（同 v1） */
{
  const p0 = m.trayPages.find((p) => p.page === 0);
  const p2 = m.trayPages.find((p) => p.page === 2);
  const OUT0 = m.out0; // 14.2
  const SWITCH = 3.5; // 建造完成近似时刻
  elements.push({ id: 'tray_p0_a', type: 'image', src: `video/day/${p0.file}`,
    x: p0.rect.x, y: p0.rect.y, w: p0.rect.w, h: p0.rect.h, z: 20,
    startFrame: 0, endFrame: F(SWITCH), animations: [] });
  elements.push({ id: 'tray_p2', type: 'image', src: `video/day/${p2.file}`,
    x: p2.rect.x, y: p2.rect.y, w: p2.rect.w, h: p2.rect.h, z: 20,
    startFrame: F(SWITCH), endFrame: F(OUT0), animations: [] });
  elements.push({ id: 'tray_p0_b', type: 'image', src: `video/day/${p0.file}`,
    x: p0.rect.x, y: p0.rect.y, w: p0.rect.w, h: p0.rect.h, z: 20,
    startFrame: F(OUT0), endFrame: END, animations: [] });
}

/* 4) 时间戳窗口（同 v1：STAMP_WINDOWS 即时替换；loop 缝回 6:12am） */
{
  const wins = [
    ...m.stampWindows.map(([a, b]) => ({ from: a, to: Math.min(b, m.total) })),
    { from: LF, to: m.total },
  ];
  for (let i = 0; i < wins.length; i++) {
    const st = m.stamps[i];
    const w = wins[i];
    elements.push({ id: `stamp_${i}`, type: 'image', src: `video/day/${st.file}`,
      x: st.rect.x, y: st.rect.y, w: st.rect.w, h: st.rect.h, z: 30,
      startFrame: F(w.from), endFrame: F(w.to), animations: [] });
  }
}

/* 5) 开场钩子 cap（0.15-2.9s：淡入 0.4s / 淡出 0.5s，同 v1） */
{
  const c = m.cap;
  elements.push({ id: 'cap', type: 'image', src: `video/day/${c.file}`,
    x: c.rect.x, y: c.rect.y, w: c.rect.w, h: c.rect.h, z: 30,
    startFrame: F(0.15), endFrame: F(2.9),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(0.4 * FPS), easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.5 * FPS), easing: 'power2.out' },
    ] });
}

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: m.total },
  script: 'one room. one day. morning to night and back again.',
  words: [], effects: [], elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir v2] elements=${elements.length} words=0 frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
console.log(`[ir v2] 架构：card-base 常驻 + ${elements.filter((e) => e.mixBlendMode === 'multiply').length} multiply 色罩 + ${elements.filter((e) => (e.id || '').startsWith('veil_')).length} veil 罩 + 4 mist 罩（v1: 5 态整卡 ×6 实例）`);
