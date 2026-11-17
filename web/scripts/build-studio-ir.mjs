#!/usr/bin/env node
/**
 * build-studio-ir.mjs —— 从 export-studio-assets.mjs 的 manifest.json 生成
 * ploykit Video Studio IR（v4-assembly 复刻项目）。
 *
 * 映射设计（详见会话报告）：
 *   base.jpg        → 常驻底图（底纹+空房卡+复原托盘 p1 已烘焙进像素）
 *   tray-p2/p3      → 窗口元素，翻页时刻硬切换（与原片一致）
 *   placed-NN ×30   → 最终位姿 PNG 元素：move（托盘格→目标位）+ scaleIn（格内尺寸→1）
 *                     同锚同窗起飞；z 按引擎渲染序
 *   check-tile ×30  → 起飞时刻出现盖住托盘格（ fadeIn 窗口锚定），loop 淡出前消失
 *   hook/badge/label→ 字效静态成品 PNG（Baloo 已进像素），pop 用 scaleIn/rotate 复刻
 *   词表            → 全 manual 锚词（无配音），给每个起飞/pop 一个确定性时间锚
 *
 * 用法：node web/scripts/build-studio-ir.mjs
 * 产物：.runtime/videos/studio-pilot/ir.json
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'studio-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

/* ==================== 帧时钟（§7.0：frame = ceil(t × fps)） ==================== */
const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(manifest.total * FPS);
const DUR = 0.52;
const FLIGHT_FR = Math.ceil(DUR * FPS); // 16

const el = (o) => o;
const words = [];
const addWord = (text, t) => words.push({ index: words.length, text, start: t, end: t + 0.03, source: 'manual' });

addWord('t_hook', manifest.texts.hook.inAt);
addWord('t_badge', manifest.texts.badge.inAt);
for (const it of manifest.items) addWord(`s${it.idx}`, it.start);
addWord('t_label', manifest.labelAt);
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

/* 2) 托盘页 2/3（p1 已烘在底图；翻页硬切换；p3 末尾 0.3s 淡出叠 loop 淡化） */
for (const [k, tp] of manifest.trayPages.entries()) {
  const startF = F(manifest.flips[k]);
  const endF = k === manifest.trayPages.length - 1
    ? Math.min(DUR_FRAMES - 1, F(manifest.fadeStart + 0.3))
    : F(manifest.flips[k + 1]);
  elements.push(el({
    id: nid('tray'), type: 'image', src: `video/toolsite/${tp.file}`,
    x: tp.rect.x, y: tp.rect.y, w: tp.rect.w, h: tp.rect.h, z: 30,
    startFrame: startF, endFrame: endF,
    animations: k === manifest.trayPages.length - 1
      ? [{ id: nid('an'), type: 'fadeOut', durationFrames: 9, easing: 'power2.out' }]
      : [],
  }));
}

/* 3) 贴纸 ×30：最终位姿 PNG 从托盘格飞入 */
const orderIdx = new Map(manifest.order.map((id, i) => [id, i]));
for (const it of manifest.items) {
  const cx = it.rect.x + it.rect.w / 2;
  const cy = it.rect.y + it.rect.h / 2;
  const ccx = it.cellRect.x + it.cellRect.w / 2;
  const ccy = it.cellRect.y + it.cellRect.h / 2;
  const fit = Math.min(1, (0.86 * it.cellRect.w) / Math.max(it.rect.w, it.rect.h));
  const z = 100 + (orderIdx.get(it.id) ?? it.idx);
  elements.push(el({
    id: `st_${it.idx}`, type: 'image', src: `video/toolsite/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h, z,
    startFrame: F(it.start), endFrame: DUR_FRAMES - 1,
    animations: [
      {
        id: nid('mv'), type: 'move',
        // move 的 from/to 是绝对「左上角」画布坐标（builder 内部减 base left/top
        // 转成 transform——终点填中心坐标会让整件右下偏移半幅）
        from: { x: it.cellRect.x, y: it.cellRect.y },
        to: { x: it.rect.x, y: it.rect.y },
        durationFrames: FLIGHT_FR, easing: 'power2.out',
        startAnchor: anchor(`s${it.idx}`),
      },
      {
        id: nid('sc'), type: 'scaleIn',
        fromValue: fit, toValue: 1,
        durationFrames: FLIGHT_FR, easing: 'power2.out',
        startAnchor: anchor(`s${it.idx}`),
      },
    ],
  }));
}

/* 4) 托盘勾格 ×30：起飞时刻亮起（勾格资产共用 1 个）；所属页翻走时隐藏
      （原片托盘只画当前页，勾格不能漂在已翻走的格位上） */
for (const it of manifest.items) {
  const pageEnd = it.page < 2
    ? F(manifest.flips[it.page]) // 页 0/1 勾格：翻页即隐
    : Math.min(DUR_FRAMES - 1, F(manifest.fadeStart + 0.3)); // 页 2（末页）：叠 loop 淡化再隐
  // 钳制：起飞晚于本页翻走时（item 23: 9.85 > flip 9.83），勾格提前到翻页帧出现
  const startF = Math.min(F(it.start + 0.02), pageEnd);
  elements.push(el({
    id: `ck_${it.idx}`, type: 'image', src: 'video/toolsite/check-tile.png',
    x: it.cellRect.x, y: it.cellRect.y, w: it.cellRect.w, h: it.cellRect.h, z: 60,
    startFrame: startF, endFrame: pageEnd,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out' },
      ...((it.page < 2 ? [] : [{ id: nid('fo'), type: 'fadeOut', durationFrames: 9, easing: 'power2.out' }])),
    ],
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
      { id: nid('fi'), type: 'fadeIn', durationFrames: 5, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 1.38, toValue: 1, durationFrames: 9, easing: 'back.out', startAnchor: anchor('t_hook') },
      { id: nid('rt'), type: 'rotate', fromValue: -3, toValue: 0, durationFrames: 9, easing: 'power2.out', startAnchor: anchor('t_hook') },
    ],
  }));
}
{
  const t = manifest.texts.badge;
  elements.push(el({
    id: 'el_badge', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: 8, easing: 'power2.out' }],
  }));
}
{
  const t = manifest.texts.label;
  elements.push(el({
    id: 'el_label', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(t.inAt), endFrame: DUR_FRAMES - 1,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 1.18, toValue: 1, durationFrames: 13, easing: 'back.out', startAnchor: anchor('t_label') },
    ],
  }));
}

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: '30 stickers. what happens next? it becomes a room.',
  words,
  effects: [],
  elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=${words.length} frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
