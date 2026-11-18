#!/usr/bin/env node
/**
 * build-polished-ir.mjs —— 从 export-polished-assets.mjs 的 manifest.json
 * 生成「54 Empty Slots」Video Studio IR。
 *
 * 映射设计（逐件 pop atFrame=音阶节拍 + 计数 + 空槽托盘底）：
 *   base.jpg          → 常驻底图（底纹 + 空房卡 + 托盘 p1 满格缩略图 + 0/30 已进像素）
 *   tray-p2/p3        → 窗口元素，翻页硬切换；p3 末尾叠化前 fadeOut 收
 *   placed-NN ×30     → 最终位姿 PNG：startFrame=START、land 帧锚 scaleIn pop
 *                       （0.72→1 back.out 复刻 easeOutBack 落地 + squash 意象；
 *                        飞行段（p² 加速下落）无对应缓动——从静态位姿直接 pop，
 *                        见报告框架问题清单「无 physics drop」）
 *   check-tile ×30    → 托盘勾格：land 帧 fadeIn；页翻走即隐（时序坑照抄：
 *                        polished flips 早于 land 的格子——按 landedAt(pageref)
 *                        规则跳过永不显示的勾）
 *   counter-NN ×31    → 计数 n/30 静态 PNG 窗口链：n 从 land[i-1] 显示到
 *                        land[i]（硬切换链，30+1 个窗口元素）
 *   text-hook         → 钩子字幕：fadeIn 0.24s + fadeOut 0.3s（swap 前 0.3s 收）
 *   text-label        → 揭晓标签：swapAt 弹入（scaleIn 0.7→1 back.out + rotate
 *                        -8°→0 复刻 pop+rot）；叠化期 fadeOut
 *   text-cta          → CTA 白底条：ctaAt fadeIn 0.3s；叠化期 fadeOut
 *   end.jpg           → 结尾终态整帧：fadeIn(38f, power2.out) 盖场
 *                       （复刻 fp 叠化回空房 + 托盘回卷；pop 计数与所有元素
 *                        在其下面淡出与否被盖住，无鬼影）
 *
 * 帧钟（§7.0）：frame = ceil(t × fps)；零词锚。原片 20fps → IR 30fps 墙钟对帧。
 * 用法：node web/scripts/build-polished-ir.mjs → .runtime/videos/polished-pilot/ir.json
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'polished-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

/* ==================== 帧时钟 ==================== */
const FPS = 30; // 原片 20fps 不在 IR 合法集 → 升 30，按墙钟对帧
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(manifest.total * FPS); // 11.825s → 355
const LAST_F = DUR_FRAMES - 1;

const el = (o) => o;
const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 底图（常驻） */
elements.push(el({
  id: 'el_bg', type: 'image', src: 'video/toolsite/base.jpg',
  x: 0, y: 0, w: 1080, h: 1920, z: 0,
}));

/* 2) 托盘页 2/3（p1 烘在底图；翻页硬切换；p3 叠化前 fadeOut——end.jpg 盖场
      在其上层，fadeOut 只为托盘自己收卷进叠化） */
for (const [k, tp] of manifest.trayPages.entries()) {
  const startF = F(manifest.flips[k]);
  const endF = k === manifest.trayPages.length - 1
    ? Math.min(LAST_F, F(manifest.fadeStart + 0.35))
    : F(manifest.flips[k + 1]);
  elements.push(el({
    id: nid('tray'), type: 'image', src: `video/toolsite/${tp.file}`,
    x: tp.rect.x, y: tp.rect.y, w: tp.rect.w, h: tp.rect.h, z: 30,
    startFrame: startF, endFrame: endF,
    animations: k === manifest.trayPages.length - 1
      ? [{ id: nid('fo'), type: 'fadeOut', durationFrames: 9, easing: 'power2.out' }]
      : [],
  }));
}

/* 3) 贴纸 ×30：startFrame 起窗 + land 帧 pop（scaleIn 0.72→1 back.out）+ fadeIn */
const POP_FR = 8; // 0.26s 落地弹
const orderIdx = new Map((manifest.order || []).map((id, i) => [id, i]));
for (const it of manifest.items) {
  const z = 100 + (orderIdx.get(it.id) ?? it.idx);
  elements.push(el({
    id: `st_${it.idx}`, type: 'image', src: `video/toolsite/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h, z,
    startFrame: F(it.start), endFrame: LAST_F,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 5, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.72, toValue: 1, durationFrames: POP_FR, easing: 'back.out', atFrame: F(it.start) },
    ],
  }));
}

/* 4) 托盘勾格 ×30：land 帧 fadeIn 亮起；页翻走即隐。
      原片时序：flips = STARTS[k*12]-0.3（起飞前 0.3s 翻页）→ 本页最后一勾
      （land 晚于 flip）永不显示——按同规则跳过 */
for (const it of manifest.items) {
  const pageEnd = it.page < 2
    ? F(manifest.flips[it.page])
    : Math.min(LAST_F, F(manifest.fadeStart + 0.35));
  const startF = F(it.land);
  if (startF >= pageEnd) continue;
  elements.push(el({
    id: `ck_${it.idx}`, type: 'image', src: 'video/toolsite/check-tile.png',
    x: it.cellRect.x, y: it.cellRect.y, w: it.cellRect.w, h: it.cellRect.h, z: 60,
    startFrame: startF, endFrame: pageEnd,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out' },
    ],
  }));
}

/* 5) 计数（v2 原生重写，v0.33.0 能力）：1 个 text 占位 + 31 段 counter 效果链
      （n=0..30，各段 atFrame=land[n-1]、from/to=n-1→n、format:"{v}/30"）——
      事件驱动节奏由 atFrame 链复刻（每段 0.3s < counter 的 1.2s duration 上限），
      取代 v1 的 31 张 counter-NN PNG 窗口链（31/92 元素 → 1 元素 + 31 效果）。 */
const effects = [];
{
  const N = manifest.items.length;
  const lands = manifest.items.map((it) => it.land);
  const c0 = manifest.counters['0'];
  elements.push(el({
    id: 'cnt_host', type: 'text', text: '0/30',
    color: '#5a3f22', fontSize: 22,
    x: c0.rect.x - 6, y: c0.rect.y - 5, w: c0.rect.w + 12, h: c0.rect.h + 10, z: 70,
    startFrame: F(0.15), endFrame: F(manifest.fadeStart),
    animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: 15, easing: 'power2.out' }],
  }));
  // n=0 段：from=to=0（显示 0/30 定格到首件落）
  effects.push({ id: 'cf_00', type: 'counter',
    atFrame: 0,
    targetElementId: 'cnt_host',
    params: { from: 0, to: 0, format: '{v}/30', color: '#5a3f22' } });
  for (let n = 1; n <= N; n++) {
    effects.push({ id: `cf_${String(n).padStart(2, '0')}`, type: 'counter',
      atFrame: F(lands[n - 1]),
      targetElementId: 'cnt_host',
      params: { from: n, to: n, format: '{v}/30', color: '#5a3f22' } }); // v0.33.2 离散 set：land 帧精确翻值
  }
}

/* 6) 钩子字幕：0.15s 起 fadeIn(7f)，swapAt-0.3s 起 fadeOut(9f)（窗口尾锚） */
{
  const t = manifest.texts.hook;
  const inAt = 0.15;
  const outAt = manifest.swapAt - 0.3; // 窗口 [in, out]，fadeOut 结束于窗口尾
  elements.push(el({
    id: 'el_hook', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(inAt), endFrame: F(outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 7, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 9, easing: 'power2.out' },
    ],
  }));
}

/* 7) 揭晓标签：swapAt-0.10s（原片提前 2 帧弹入）scaleIn 0.7→1 back.out(7f)
      + rotate -8→0(7f) + fadeIn(4f)；窗口到 fadeStart（fadeOut 收进 end 盖场） */
{
  const t = manifest.texts.label;
  const inAt = manifest.swapAt - 0.10;
  elements.push(el({
    id: 'el_label', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 210,
    startFrame: F(inAt), endFrame: F(manifest.fadeStart + 0.3),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.7, toValue: 1, durationFrames: 7, easing: 'back.out', atFrame: F(inAt) },
      { id: nid('rt'), type: 'rotate', fromValue: -8, toValue: 0, durationFrames: 7, easing: 'power2.out', atFrame: F(inAt) },
    ],
  }));
}

/* 8) CTA：ctaAt 起 fadeIn(9f)；叠化期 fadeOut（窗口尾锚） */
{
  const t = manifest.cta;
  elements.push(el({
    id: 'el_cta', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 205,
    startFrame: F(t.at), endFrame: F(manifest.fadeStart + 0.35),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 9, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 10, easing: 'power2.out' },
    ],
  }));
}

/* 9) 结尾终态盖场：fadeIn(38f, power2.out)——复刻 fp 叠化回空房 */
{
  const e = manifest.end;
  elements.push(el({
    id: 'el_end', type: 'image', src: `video/toolsite/${e.file}`,
    x: 0, y: 0, w: 1080, h: 1920, z: 400,
    startFrame: F(e.at), endFrame: LAST_F,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(e.dur * FPS), easing: 'power2.out' },
    ],
  }));
}

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: 'restocking my tiny cabin. it becomes a room.',
  words: [],
  effects,
  elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=0 frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
