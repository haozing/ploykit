#!/usr/bin/env node
/**
 * build-turn-ir.mjs —— 从 turn manifest 生成 Video Studio IR
 * （「眨眼即动 Weeping Angel」复刻项目，整卡状态烘焙架构）。
 *
 * 编排设计（对照原片分镜逐层）：
 *   背景奶油纸色 #f5efe2      → 原生 shape
 *   六个整卡状态（zoom 已烘）  → 窗口硬切换（含尾语义：s_k 的 endFrame == s_{k+1}
 *                               的 startFrame——边界帧归前卡，wush 遮挡）
 *   终卡 punch 链             → scaleIn 三段链 @final：1.12→1.24(0.25s) →
 *                               settle 1.16(0.45s) → 缓拉回 1.03(3.0s)——
 *                               atFrame 链式（依赖 v0.32.1 位置判定规则）
 *   托盘三页                  → 窗口硬切换（翻页时刻藏进 wash——但 wash 谷底只有
 *                               0.72 白，原片滑页动画 0.26s 大半藏在 wash 里；
 *                               IR 版直接硬切在 wash 换帧内，可接受近似）
 *   两幕字幕                  → cap1 全程淡入淡出窗口；cap2 终幕 pop
 *   眨眼 wash ×5              → wash-72 元素 ×4 + wash-95 ×1（final），每个
 *                               fadeIn(2f)→fadeIn? 不行——IR 的 fadeIn 是 0→1。
 *                               近似：短窗 + fadeIn(1f)+fadeOut(6f)？谷底 0.72
 *                               无法表达 → wash-72.png 本身就是 72% 白图！
 *                               元素 opacity 0→1 即 0→72% 白。完美。
 *   心跳/钟摆音轨             → 原片 audio-v4.wav 整轨 mux（同前两个试点）
 *
 * 已知近似（报告记录）：
 *   - zoom 步进在眨眼间离散跳变 vs 原片同步跳（一致）；但 s4→final 的 zoom
 *     1.12→1.24 punch 链只缩放 final 卡，s4 窗口直接切走——原片 punch 从
 *     1.12 连续起跳。视觉差异：终眨 punch 前一帧 1.12 / 后一帧 1.12（final
 *     烘的是 1.0 基准 + 链从 1.12 起跳）——衔接连续，OK。
 *   - wash 时序：原片 -0.05s 预入 + 谷底 0.12s + 0.14s 睁眼；IR 版窗口
 *     [blink-0.05, blink+0.26]，fadeIn(1f)/fadeOut(4f) @20fps≈原节奏。
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'turn-pilot');
const m = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(m.total * FPS);
const END = DUR_FRAMES - 1;

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 背景（原生 shape，原片 composite fillRect 色） */
elements.push({ id: 'el_bg', type: 'shape', color: '#f5efe2', x: 0, y: 0, w: 1080, h: 1920, z: 0 });

/* 2) 六个整卡状态：窗口硬切换（含尾——边界帧归前卡，被 wash 谷底盖住） */
{
  const states = [
    ...m.cardStates.map((s, k) => ({ ...s, from: k === 0 ? 0 : F(m.blinks[k - 1]), to: F(s.until) })),
    { ...m.cardFinal, from: F(m.final), to: END, isFinal: true },
  ];
  for (const s of states) {
    const el = {
      id: s.isFinal ? 'card_final' : `card_s${states.indexOf(s)}`,
      type: 'image', src: `video/turn/${s.file}`,
      x: s.rect.x, y: s.rect.y, w: s.rect.w, h: s.rect.h, z: 10,
      startFrame: s.from, endFrame: s.to,
      animations: [],
    };
    if (s.isFinal) {
      // punch 链（zoomAt 三段）+ 顶边锚定补偿。烘焙几何真值：rect 含 40px pad，
      // 图区顶在 rect 内偏移 52（40 pad + 12 mat），图区高 ih0=(794−24)×859/960≈689。
      // 元素中心缩放（transformOrigin 50%）下，图区顶视觉位 = top+52+(scale−1)·ih0/2
      // （图区中心在框内、框中心缩放）。原片锚 = 图区顶恒定（iy=262）→ 元素静止位
      // top = iy−52，每段 move y = top+(scale−1)·(ih0/2)（把中心缩放的对称上半
      // 折回顶边钉住）。ih0≈689 与 rect.h=791 的差只进了顶边公式，水平零补偿。
      const ih0 = (794 - 24) * (859 / 960); // ≈689
      const iy = 250 + 12; // 原片图区顶（C.y+12）
      const rx = s.rect.x;
      const seg2 = (v0, v1, at, dur, ease) => ([
        { id: nid('sc'), type: 'scaleIn', fromValue: v0, toValue: v1,
          durationFrames: dur, easing: ease, atFrame: F(at) },
        { id: nid('mv'), type: 'move',
          from: { x: rx, y: (iy - 52) + (v0 - 1) * ih0 / 2 },
          to: { x: rx, y: (iy - 52) + (v1 - 1) * ih0 / 2 },
          durationFrames: dur, easing: ease, atFrame: F(at) },
      ]);
      el.y = iy - 52; // 静止位：图区顶对齐原片 iy（rect.y 原 210 → 210=iy−52 ✓ 一致）
      el.animations.push(
        ...seg2(1.12, 1.24, m.final, Math.round(0.25 * FPS), 'power2.out'),
        ...seg2(1.24, 1.16, m.final + 0.25, Math.round(0.45 * FPS), 'power2.out'),
        // p3（easeInOut 1.16→1.03 @8.2-11.2s）三段折线逼近（节点取自 zoomAt 逐点）
        ...seg2(1.16, 1.132, 8.2, Math.round(0.45 * FPS), 'power2.out'),
        ...seg2(1.132, 1.052, 8.65, Math.round(1.35 * FPS), 'linear'),
        ...seg2(1.052, 1.03, 10.0, Math.round(1.2 * FPS), 'power2.out'),
      );
    }
    elements.push(el);
  }
}

/* 3) 托盘三页（翻页时刻 = blinks[0..2]，藏进 wash；页窗口含尾语义同卡） */
{
  const flips = m.trayFlips; // [2.0, 3.5, 4.9]
  const windows = [
    { page: 0, from: 0, to: F(flips[0]) },
    { page: 1, from: F(flips[0]), to: F(flips[1]) },
    { page: 2, from: F(flips[1]), to: END },
  ];
  // manifest.trayPages 顺序即 p0/p1/p2
  for (let i = 0; i < windows.length; i++) {
    const tp = m.trayPages[i];
    const w = windows[i];
    elements.push({ id: `tray_p${i}`, type: 'image', src: `video/turn/${tp.file}`,
      x: tp.rect.x, y: tp.rect.y, w: tp.rect.w, h: tp.rect.h, z: 20,
      startFrame: w.from, endFrame: w.to, animations: [] });
  }
}

/* 4) 字幕两幕 */
{
  const c = m.caps.cap1;
  elements.push({ id: 'cap1', type: 'image', src: `video/turn/${c.file}`,
    x: c.rect.x, y: c.rect.y, w: c.rect.w, h: c.rect.h, z: 30,
    startFrame: 0, endFrame: F(6.9),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(0.5 * FPS), easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.4 * FPS), easing: 'power2.out' },
    ] });
}
{
  const c = m.caps.cap2;
  elements.push({ id: 'cap2', type: 'image', src: `video/turn/${c.file}`,
    x: c.rect.x, y: c.rect.y, w: c.rect.w, h: c.rect.h, z: 30,
    startFrame: F(m.cap2At), endFrame: END,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(0.45 * FPS), easing: 'power2.out' },
    ] });
}

/* 5) 眨眼 wash ×5（wash-72 图=72% 白，元素 opacity 0→1 即 0→72% 白） */
for (let k = 0; k < m.blinks.length; k++) {
  const b = m.blinks[k];
  elements.push({ id: `wash_${k}`, type: 'image', src: 'video/turn/wash-72.png',
    x: 0, y: 0, w: 1080, h: 1920, z: 100,
    startFrame: F(b - 0.05), endFrame: F(b + 0.26),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 2, easing: 'linear' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.14 * FPS), easing: 'power2.out' },
    ] });
}
// 终眨 wash 95%
elements.push({ id: 'wash_final', type: 'image', src: 'video/turn/wash-95.png',
  x: 0, y: 0, w: 1080, h: 1920, z: 100,
  startFrame: F(m.final - 0.05), endFrame: F(m.final + 0.26),
  animations: [
    { id: nid('fi'), type: 'fadeIn', durationFrames: 2, easing: 'linear' },
    { id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.14 * FPS), easing: 'power2.out' },
  ] });

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: m.total },
  script: "the stickers move when you're not looking. they know you're watching.",
  words: [], effects: [], elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=0 frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
