#!/usr/bin/env node
/**
 * build-versus-ir.mjs —— 从 versus manifest 生成 Video Studio IR
 * （「Two Rooms Enter」复刻项目）。
 *
 * v2 版（v0.32.1 能力落地后重写，对照 v1 版的全部降级点）：
 *   零假锚词      —— 全部动画走 atFrame 显式帧锚（v1 版造了 37 个 manual 假词
 *                    + 同刻对子 0.031s 错峰 hack；words 现在为空，script 仅元数据）
 *   进度条原生    —— 每侧 1 个 shape + 15 段链式 resize（atFrame=落件帧）+ 窗口尾
 *                    fadeOut 排水（v1 版 30 个手算窗口 shape；依赖 v0.32.1 的
 *                    immediateRender 位置判定——链式 from 不泄漏、at==0 应用 from）
 *   其余同 v1     —— 卡底/位姿/UI 烘焙 PNG；盖章动效 scaleIn+rotate(back.out)；
 *                    白闪/黑场原生 shape；相机震动/冲击环/逐词 stagger 仍不可表达
 *
 * 用法：node web/scripts/build-versus-ir.mjs
 * 产物：.runtime/videos/versus-pilot/ir.json
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'versus-pilot');
const m = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(m.total * FPS);
const END = DUR_FRAMES - 1;
const DUR = m.dur; // 0.24
const POP_FR = Math.ceil(DUR * FPS); // 8

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 背景原色（原生 shape） */
elements.push({ id: 'el_bg', type: 'shape', color: '#12172a', x: 0, y: 0, w: 1080, h: 1920, z: 0 });

/* 2) 两张空房卡（纸卡+房渲+描边+投影+进度轨道烘焙在内） */
for (const side of ['l', 'r']) {
  const c = m[`card_${side}`];
  elements.push({ id: `card_${side}`, type: 'image', src: `video/versus/${c.file}`,
    x: c.rect.x, y: c.rect.y, w: c.rect.w, h: c.rect.h, z: 10 });
}

/* 3) 30 件贴纸：pop（scaleIn back.out）+ 落差（move power3.out），全部 atFrame */
const kL = m.cardW / m.canvasL.x, kR = m.cardW / m.canvasR.x;
for (const it of m.items) {
  const k = it.side === 'L' ? kL : kR;
  elements.push({
    id: `st_${it.side}${it.idx}`, type: 'image', src: `video/versus/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h, z: 20 + it.idx,
    startFrame: F(it.start), endFrame: END,
    animations: [
      { id: nid('mv'), type: 'move', from: { x: it.rect.x, y: it.rect.y - 60 * k }, to: { x: it.rect.x, y: it.rect.y },
        durationFrames: POP_FR, easing: 'power3.out', atFrame: F(it.start) },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.06, toValue: 1,
        durationFrames: POP_FR, easing: 'back.out', atFrame: F(it.start) },
    ],
  });
}

/* 4) 进度条填充 ×2：单 shape + 15 段链式 resize + 窗口尾 fadeOut 排水 */
const trackOf = (side) => {
  const c = side === 'L' ? m.cardL : m.cardR;
  const accent = side === 'L' ? '#ffb59a' : '#b9d8b0';
  return { bx: c.dx + 30, by: c.dy + c.dh - 36, barW: m.cardW - 60, bh: 14, accent };
};
for (const side of ['L', 'R']) {
  const tr = trackOf(side);
  const lands = m.items.filter((it) => it.side === side).map((it) => it.land).sort((a, b) => a - b);
  const n = lands.length;
  const anims = lands.map((land, i) => ({
    id: nid('rs'), type: 'resize',
    from: { x: (tr.barW * i) / n, y: tr.bh }, to: { x: (tr.barW * (i + 1)) / n, y: tr.bh },
    durationFrames: 2, easing: 'linear', atFrame: F(land),
  }));
  // 排水：窗口尾 fadeOut（无 atFrame → fadeAnchorTime 窗口回退：结束于 endFrame）
  anims.push({ id: nid('fo'), type: 'fadeOut', durationFrames: 10, easing: 'power2.out' });
  elements.push({
    id: `bar_${side}`, type: 'shape', color: tr.accent,
    x: tr.bx, y: tr.by, w: 0, h: tr.bh, z: 40,
    startFrame: 0, endFrame: F(m.voteAt + 0.35),
    animations: anims,
  });
}

/* 5) 分隔线（原生 shape） */
elements.push({ id: 'divider', type: 'shape', color: 'rgba(255,255,255,0.16)',
  x: 538.5, y: 560, w: 3, h: m.cardL.dy + m.cardL.dh - 560, z: 15 });

/* 6) UI 层（全部 atFrame）。
 * v3 试验记录（2026-11-18，v0.33.1 text 化）：cap/question 曾试拆 text 元素
 * （cap 1 个 + question 5 词各带配色/stagger），渲染帧分区 PSNR 裁决——
 *   cap      v1(PNG)-vs-orig 38.1dB → text 化 9.0dB
 *   question v1(PNG)-vs-orig 32.9dB → text 化 10.4dB
 * 双双塌方（>3dB 阈值），主因：text 无描边/投影（原片 6-8px 深描边+投影是
 * 深底可读性的主体）、.el-text 锁 400 字重（原片 600/800）、cap 的 Nunito
 * 被 Baloo 遮蔽字体顶替。裁决：**回退保留 PNG**——value 在维护性，但视觉
 * 损失不可接受；pill/vs/badge 本就是形状层（text 不可表达的边界）。
 * 试验资产保留：manifest.textGeom（词宽几何）+ assets/baloo.woff2，
 * 待框架补 .el-text stroke/字重后可复活。 */
{
  const u = m.ui.cap;
  elements.push({ id: 'el_cap', type: 'image', src: `video/versus/${u.file}`,
    x: u.rect.x, y: u.rect.y, w: u.rect.w, h: u.rect.h, z: 200,
    startFrame: F(0.08), endFrame: F(1.6),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 9, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 12, easing: 'power2.out' },
    ] });
}
{
  const u = m.ui.pillL;
  elements.push({ id: 'el_pillL', type: 'image', src: `video/versus/${u.file}`,
    x: u.rect.x, y: u.rect.y, w: u.rect.w, h: u.rect.h, z: 210,
    startFrame: F(0.35), endFrame: END,
    animations: [
      { id: nid('sc'), type: 'scaleIn', fromValue: 1.8, toValue: 1, durationFrames: 9, easing: 'back.out', atFrame: F(0.35) },
      { id: nid('rt'), type: 'rotate', fromValue: -8, toValue: -2, durationFrames: 9, easing: 'power2.out', atFrame: F(0.35) },
    ] });
}
{
  const u = m.ui.pillR;
  elements.push({ id: 'el_pillR', type: 'image', src: `video/versus/${u.file}`,
    x: u.rect.x, y: u.rect.y, w: u.rect.w, h: u.rect.h, z: 210,
    startFrame: F(0.49), endFrame: END,
    animations: [
      { id: nid('sc'), type: 'scaleIn', fromValue: 1.8, toValue: 1, durationFrames: 9, easing: 'back.out', atFrame: F(0.49) },
      { id: nid('rt'), type: 'rotate', fromValue: 8, toValue: 2, durationFrames: 9, easing: 'power2.out', atFrame: F(0.49) },
    ] });
}
{
  const u = m.ui.vs;
  elements.push({ id: 'el_vs', type: 'image', src: `video/versus/${u.file}`,
    x: u.rect.x, y: u.rect.y, w: u.rect.w, h: u.rect.h, z: 300,
    startFrame: F(m.timeAt), endFrame: END,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 2, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 2.3, toValue: 1, durationFrames: 11, easing: 'back.out', atFrame: F(m.timeAt) },
      { id: nid('rt'), type: 'rotate', fromValue: -7, toValue: 0, durationFrames: 11, easing: 'power2.out', atFrame: F(m.timeAt) },
    ] });
}
// question：保留 PNG（v3 拆词 text 试验已回退，见上方试验记录——原片逐词
// 盖章弹入由整张 PNG 的 fadeIn+scaleIn 近似，v1 语义不变）。
{
  const u = m.ui.question;
  elements.push({ id: 'el_question', type: 'image', src: `video/versus/${u.file}`,
    x: u.rect.x, y: u.rect.y, w: u.rect.w, h: u.rect.h, z: 300,
    startFrame: F(m.voteAt), endFrame: END,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 1, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.86, toValue: 1, durationFrames: 6, easing: 'back.out', atFrame: F(m.voteAt) },
    ] });
}
for (const [kind, at] of [['badgeG', m.voteAt + 0.12], ['badgeD', m.voteAt + 0.26]]) {
  const u = m.ui[kind];
  elements.push({ id: `el_${kind}`, type: 'image', src: `video/versus/${u.file}`,
    x: u.rect.x, y: u.rect.y, w: u.rect.w, h: u.rect.h, z: 300,
    startFrame: F(at), endFrame: END,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 2, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 1.8, toValue: 1, durationFrames: 10, easing: 'back.out', atFrame: F(at) },
    ] });
}

/* 7) 白闪 + 尾部黑场（原生 shape，窗口锚定 fade） */
elements.push({ id: 'flash', type: 'shape', color: '#ffffff', x: 0, y: 0, w: 1080, h: 1920, z: 400,
  startFrame: F(m.timeAt), endFrame: Math.min(END, F(m.timeAt) + 4),
  animations: [{ id: nid('fo'), type: 'fadeOut', durationFrames: 4, easing: 'linear' }] });
elements.push({ id: 'fadeblack', type: 'shape', color: '#000000', x: 0, y: 0, w: 1080, h: 1920, z: 500,
  startFrame: F(m.total - m.fadeOut), endFrame: END,
  animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(m.fadeOut * FPS), easing: 'linear' }] });

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: m.total },
  script: 'two rooms enter. team ginger or team dino?',
  words: [], // 零假锚词：全部动画走 atFrame（v0.32.1）
  effects: [], elements,
  // fontAssets 省略：v3 text 化试验回退后无 text 元素消费（资产与几何留档）
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
const nAnim = elements.reduce((s, e) => s + (e.animations?.length ?? 0), 0);
console.log(`[ir-v3] elements=${elements.length}（v2:45） animations=${nAnim} frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
