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
 *   hook/label     → 字效静态成品 PNG（hook 的 text 化试验已回退：描边/投影/
 *                     800 字重丢失致 PSNR 33.6→13.0dB 塌方，见 §5 试验记录）
 *   badge          → v2 text 化（裁决保留）：shape 圆角框 resize 揭示 + text
 *                     深字——分区 PSNR 10.1→11.5dB（优于 v1 的整张 fadeIn）
 *   cnt_host + counter 链（v2 活计数，v0.33.1）
 *                   → 1 个 text 宿主 + 31 段离散 counter 效果（from=to=n，照
 *                     speedrun 实证配方；渐变段会有 0.3s set 落点滞后），atFrame=
 *                     各 land 帧，format "{v} / 30"。v1 缺失补齐：原片右下 "n / 30"
 *                     随落件递增，v1 烘死在托盘页里（翻页才跳变）；v2 底图/托盘页
 *                     已反烘焙计数（export noCount），数字层全部原生。损失如实
 *                     记录：落件 26→35px 弹性 pop 与引擎微缩下的右锚漂移不表达
 *                     （静态 26px、中心锚定位）。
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

/* 5) 字效三件——badge/活计数 v2 text 化（PSNR 裁决保留）；hook/label 保留 PNG */
// hook：v2 试验记录（2026-11-18）：曾拆 2 词 text 元素（词级 stagger 原生），
// 渲染帧分区 PSNR 裁决——v1(PNG)-vs-orig 33.6dB → text 化 13.0dB，塌方
// （米金描边 4.5px+投影+800 字重全部丢失）。裁决：**回退保留 PNG**。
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
// badge：v2 text 化（裁决保留）：shape（#FFF3B0 圆角 16——el-shape 默认 8px
// 圆角不可改，用 clip.radius=16）resize 宽度揭示（原片 0.26s 宽度扫开）+
// text 深字（淡入比 shape 晚 0.06s）。分区 PSNR：v1=10.1dB → v2=11.5dB
// （+1.4，原片宽度揭示比 v1 整张 fadeIn 更近）；损失：盒体投影、800 字重。
{
  const bg = manifest.textGeom.badge;
  const t = manifest.texts.badge;
  const boxY = Math.round(bg.cy - bg.bh / 2);
  elements.push(el({
    id: 'el_badge_box', type: 'shape', color: '#FFF3B0',
    x: Math.round(540 - bg.bw / 2), y: boxY, w: 2, h: bg.bh, z: 199,
    clip: { x: Math.round(540 - bg.bw / 2), y: boxY, w: Math.round(bg.bw), h: bg.bh, radius: 16 },
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      {
        id: nid('rs'), type: 'resize',
        from: { x: 2, y: bg.bh }, to: { x: Math.round(bg.bw), y: bg.bh },
        durationFrames: 8, easing: 'power2.out', atFrame: F(t.inAt),
      },
    ],
  }));
  elements.push(el({
    id: 'el_badge_txt', type: 'text', text: bg.text,
    color: '#171009', fontSize: bg.size,
    x: Math.round(bg.cx - bg.tw / 2), y: Math.round(bg.cy - bg.size * 0.75),
    w: Math.ceil(bg.tw + 4), h: Math.round(bg.size * 1.5), z: 200,
    startFrame: F(t.inAt + 0.06), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 3, easing: 'power2.out' },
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
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 1.18, toValue: 1, durationFrames: 13, easing: 'back.out', startAnchor: anchor('t_label') },
    ],
  }));
}

/* 6) 活计数（v2 补功能，v0.33.1 counter 链）：
 *    1 个 text 宿主 + 31 段离散 counter（from=to=n）。
 *
 *    ⚠ 框架实证（2026-11-18，本 pilot 探针发现，与 speedrun/polished 探针
 *    结论相反的关键事实）：capx 渲染走 __player.seek → tl.pause(t)（GSAP
 *    suppressEvents=TRUE）——onUpdate 的 DOM 写在 seek 帧从不触发，计数文本
 *    只由段的 tl.set 落点驱动。counter 的 dur = min(1.2, max(0.3, 余量))
 *    ——段中段钳到 1.2s 上限 → set 落点 = at + 1.2s（滞后 36 帧；speedrun
 *    源码注释「SET_LAG_F = 36」即此，本 pilot 首次实测证实）。speedrun 的
 *    probe-speedrun-v2 用的是 tl.pause(t, false)（suppressEvents=FALSE），
 *    onUpdate 会触发——两套语义不同，旧探针高估了链的 seek 精度（polished
 *    链在 capx seek 下同样滞后最多 6 计数，已复测确认）。
 *    修正：atFrame = F(land) - 36（把 set 落点精确对准 land 帧；首段 at 仍
 *    ≥0），探针（probe-studio-counter.mjs，tl.pause(t) 同款语义）逐帧断言。
 *
 *    format '{v} / 30' 复刻原片 `${placed} / ${total}`（空格环绕斜杠）。
 *    定位：中心锚（原片右锚 pop 不可表达；rightX 三页 895.7/897.8/900.0 漂移
 *    4.3px——取 width(10)=74.5 为中心带宽，n∈[0,30] 的右缘落在 rightX±10px）。
 *    基线：CSS 行盒 ascent≈0.8em、行高 1.35 → top = baselineY - (26*1.35-26)/2 - 26*0.8 ≈ 960。
 */
const effects = [];
{
  const N = manifest.counter.total;
  const widths = manifest.counter.widths;
  const anchor0 = manifest.counter.anchors[0]; // rightX @t=1.5（全片仅漂 4.3px，取首页锚）
  const midW = widths['10'] ?? 74.5;
  const FS = 26;
  const lh = FS * 1.35;
  const top = anchor0.baselineY - (lh - FS) / 2 - FS * 0.8; // ≈ 960.4
  const left = anchor0.rightX - midW;
  elements.push(el({
    id: 'cnt_host', type: 'text', text: '0 / 30',
    color: '#5a3f22', fontSize: FS,
    x: Math.round(left), y: Math.round(top), w: 90, h: Math.round(lh), z: 70,
    startFrame: F(0.15), endFrame: Math.min(DUR_FRAMES - 1, F(manifest.fadeStart + 0.3)),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 15, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 9, easing: 'power2.out' },
    ],
  }));
  effects.push({ id: 'cf_00', type: 'counter', atFrame: 0, targetElementId: 'cnt_host',
    params: { from: 0, to: 0, format: '{v} / 30', color: '#5a3f22' } });
  const SET_LAG_F = Math.round(1.2 * FPS); // counter dur 中段钳 1.2s 上限 → set 落点滞后量
  const lands = manifest.items.map((it) => it.land).sort((a, b) => a - b);
  for (let n = 1; n <= N; n++) {
    effects.push({ id: `cf_${String(n).padStart(2, '0')}`, type: 'counter',
      atFrame: Math.max(0, F(lands[n - 1]) - SET_LAG_F),
      targetElementId: 'cnt_host',
      params: { from: n, to: n, format: '{v} / 30', color: '#5a3f22' } });
  }
}

/* 7) fontAssets：Baloo 2 Variable family 遮蔽（speedrun 首战配方）——
 *    "Noto Sans SC Sub" 同名注册（weight 1 1000），声明规则赢，.el-text 拉丁
 *    字形走 Baloo（计数数字/hook/badge 文本）。限制：锁 400 字重（原片 800）。 */
const fontAssets = manifest.fontAsset
  ? [{ key: manifest.fontAsset.key, family: manifest.fontAsset.family, weight: manifest.fontAsset.weight }]
  : [];

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: '30 stickers. what happens next? it becomes a room.',
  words,
  effects,
  elements,
  fontAssets,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
const nAnim = elements.reduce((s, e) => s + (e.animations?.length ?? 0), 0);
console.log(`[ir-v2] elements=${elements.length} effects=${effects.length} fonts=${fontAssets.length} words=${words.length} animations=${nAnim} frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
