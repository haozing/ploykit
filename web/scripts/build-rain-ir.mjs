#!/usr/bin/env node
/**
 * build-rain-ir.mjs —— 从 export-rain-assets.mjs 的 manifest.json 生成
 * ploykit Video Studio IR（rain「贴纸雨 Built by Gravity」复刻）。
 *
 * 映射设计：
 *   base.jpg        → 常驻底图（t=0：空房 + 托盘 p1 满格）
 *   placed-NN ×30   → 雨落位姿：move（画布上方 y=-幅偏移 → 落位）+ rotate（随机起角→0）
 *                     + scaleIn（billboard 下落中略大 1.12→1 近大远小）同窗链式 atFrame；
 *                     atFrame==0 的动画 from 值会 build 期应用（坑 3）——rain 全部 at>0 无此坑
 *   tray-p2/p3      → 窗口元素翻页硬切
 *   check-tile ×30  → 落地时刻亮起
 *   hook/label/cta  → 字效 PNG（v0.33.1 扫尾评估：三件均保留 PNG——
 *                     hook 是 hormozi 双色钩子（"ZERO HANDS." #F7C204 高亮 +
 *                     4px #171009 描边 + 阴影，ink 分析 25% 描边墨/17% 黄），
 *                     label 是 die-cut 标签（白 pill + 虚线 #FFE9A6 内框），
 *                     cta 是 footer pill（白底条 + 深字）——后两者属形状造型；
 *                     text 化代价（400 字重/无描边/无双色）在 hook 上三杀，
 *                     标签/CTA 是形状件非纯字效。判定：无正收益，不 text 化）
 *
 * 近似声明（vs 原片）：
 *   - 弧线横向（arcAmp easeOutCubic）与 easeOutCubic 垂直合成简化为 power2.out 直线 +
 *     起角旋转；无 arc 通道（框架 move 是单段直线）
 *   - billboard 落地弹跳（hop/sx/sy squash 0.24s）省略（无 squash 通道；scaleIn 已到 1）
 *   - settle 呼吸（全员 1.02 缩放脉冲）省略
 *   - 迟到者（i18 墙 decal）飘降 = move + scaleIn 近似（降落伞曲线 + 摆动不可表达）
 *   - 运镜缓推（z 1.01→1.05）省略——位姿烘焙自末值参考帧
 *   - settle 呼吸（settleT 后全员 1.02 缩放脉冲，sin(π·sp) 0.55s）仍省略——
 *     v0.33.1 可用 scaleIn 1→1.02 + scaleIn 1.02→1 两段链表达（费 60 动画），
 *     但幅度 2% 的同步脉冲在中远景几乎不可感知，正收益不足（维持 v1 决策）
 *
 * 用法：node web/scripts/build-rain-ir.mjs → .runtime/videos/rain-pilot/ir.json
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'rain-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(manifest.total * FPS);

const el = (o) => o;
const words = [];
const addWord = (text, t) => words.push({ index: words.length, text, start: t, end: t + 0.03, source: 'manual' });
addWord('t_hook', manifest.texts.hook.inAt);
addWord('t_label', manifest.texts.label.inAt);
addWord('t_cta', manifest.texts.cta.inAt);
words.sort((a, b) => a.start - b.start);
words.forEach((w, i) => { w.index = i; });

const anchor = (text) => ({ text, occurrence: 0 });
const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 底图（常驻） */
elements.push(el({
  id: 'el_bg', type: 'image', src: 'video/toolsite/base.jpg',
  x: 0, y: 0, w: 1080, h: 1920, z: 0,
}));

/* 2) 托盘页 2/3（p1 烘在底图；翻页硬切换；末页不淡出——原片无全局淡出） */
for (const [k, tp] of manifest.trayPages.entries()) {
  const startF = F(manifest.flips[k]);
  const endF = k === manifest.trayPages.length - 1
    ? DUR_FRAMES - 1
    : F(manifest.flips[k + 1]);
  elements.push(el({
    id: nid('tray'), type: 'image', src: `video/toolsite/${tp.file}`,
    x: tp.rect.x, y: tp.rect.y, w: tp.rect.w, h: tp.rect.h, z: 30,
    startFrame: startF, endFrame: endF,
  }));
}

/* 3) 贴纸 ×30：雨落位姿（move from 画布上方 + rotate 起角 → 0 + scaleIn 近大远小）
      z = 10 + 编排序（v4 原片渲染序 = ITEMS 顺序，无引擎 z 重排——固定场景下管线序稳定） */
for (const it of manifest.items) {
  const cx = it.rect.x + it.rect.w / 2;
  const cy = it.rect.y + it.rect.h / 2;
  const fromY = -it.rect.h - 120 - (it.idx % 5) * 40; // 画布上方随机层化（确定性）
  const fromX = cx + Math.max(-140, Math.min(140, it.rain.arcAmp * 0.9)); // 弧线终偏移方向反向起点
  const startF = F(it.start);
  const fallFr = Math.max(2, Math.round(it.dur * FPS));
  const spin = Math.max(-90, Math.min(90, it.rain.spin * 1.6));
  const anims = [
    {
      id: nid('mv'), type: 'move',
      from: { x: fromX - it.rect.w / 2, y: fromY },
      to: { x: it.rect.x, y: it.rect.y },
      durationFrames: fallFr, easing: 'power2.out', atFrame: startF,
    },
    {
      id: nid('rt'), type: 'rotate',
      fromValue: spin, toValue: 0,
      durationFrames: fallFr, easing: 'power2.out', atFrame: startF,
    },
  ];
  if (it.mode === 'bb') {
    anims.push({
      id: nid('sc'), type: 'scaleIn',
      fromValue: 1.12, toValue: 1,
      durationFrames: fallFr, easing: 'power2.out', atFrame: startF,
    });
  }
  elements.push(el({
    id: `st_${it.idx}`, type: 'image', src: `video/toolsite/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h,
    z: 10 + it.idx,
    startFrame: startF, endFrame: DUR_FRAMES - 1,
    animations: anims,
  }));
}

/* 4) 托盘勾格 ×30：落地时刻亮起（落地=起飞于原片语义：贴纸从画布顶落下=托盘格消耗） */
for (const it of manifest.items) {
  const pageEnd = it.page < 2
    ? F(manifest.flips[it.page])
    : DUR_FRAMES - 1;
  const startF = Math.min(F(it.land), pageEnd);
  if (startF >= pageEnd) continue;
  elements.push(el({
    id: `ck_${it.idx}`, type: 'image', src: 'video/toolsite/check-tile.png',
    x: it.cellRect.x, y: it.cellRect.y, w: it.cellRect.w, h: it.cellRect.h, z: 60,
    startFrame: startF, endFrame: pageEnd,
    animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out', atFrame: startF }],
  }));
}

/* 5) 字效三件 */
{
  const t = manifest.texts.hook;
  elements.push(el({
    id: 'el_hook', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 5, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.86, toValue: 1, durationFrames: 8, easing: 'back.out', atFrame: F(t.inAt) },
    ],
  }));
}
{
  const t = manifest.texts.label;
  elements.push(el({
    id: 'el_label', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(t.inAt), endFrame: DUR_FRAMES - 1,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.7, toValue: 1, durationFrames: 8, easing: 'back.out', atFrame: F(t.inAt) },
      { id: nid('rt'), type: 'rotate', fromValue: -8, toValue: -2.9, durationFrames: 8, easing: 'power2.out', atFrame: F(t.inAt) },
    ],
  }));
}
{
  const t = manifest.texts.cta;
  elements.push(el({
    id: 'el_cta', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(t.inAt), endFrame: DUR_FRAMES - 1,
    animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: 9, easing: 'power2.out', atFrame: F(t.inAt) }],
  }));
}

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: '30 stickers. zero hands. built by gravity.',
  words, effects: [], elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=${words.length} frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
