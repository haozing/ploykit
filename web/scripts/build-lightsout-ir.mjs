#!/usr/bin/env node
/**
 * build-lightsout-ir.mjs —— 从 export-lightsout-assets.mjs 的 manifest.json
 * 生成「最后一张，灯灭」Video Studio IR。
 *
 * 映射设计：
 *   base.jpg          → 常驻底图（素墙空房卡 + 托盘 p1 + 0/30 计数已进像素）
 *   tray-p2/p3        → 窗口元素，翻页硬切换；p3 覆盖入夜与定格（不淡出）
 *   placed-NN ×30     → 最终位姿 PNG：startFrame=落位起始帧，scaleIn 0.55→1
 *                       （back.out 复刻 easeOutCubic 软着陆）+ fadeIn 窗口锚定
 *   check-tile ×30    → 托盘勾格：落位时刻 fadeIn 亮起，所属页翻走即隐
 *                       （原片时序坑照抄：item 11/23 落地晚于翻页 → 勾永不显示，
 *                        生成器按同规则跳过）
 *   night-dark        → 满夜·暗层终态整帧：fadeIn(60f, linear) @NIGHT_T
 *                       复刻 drawNight 暗层 easeInOut 2s 渐暗
 *   night-full        → 满夜·含辉光终态整帧：fadeIn(39f, linear) @NIGHT_T+0.7
 *                       复刻辉光滞后 0.7s + 线性 1.3s 两段 ramp——两层叠加的
 *                       任意中间帧 = 原片 drawNight(na, na2) 的合成近似
 *   capOpen PNG      → 开场字幕保留 PNG（v2 试 text 化后回退：白字无描边在亮卡面
 *                       上白上白不可读——可感退化，见 6a 注释里的直方图证据）
 *   cap text 化      → 收尾字幕（v0.33.1 扫尾保留项）：text 宿主（Nunito 400 62px
 *                       白字）+ nunito.woff2 以 family "Noto Sans SC Sub" weight
 *                       "1 1000" 注册（speedrun baloo 配方同款遮蔽法）。夜景底上
 *                       白字可读（区域实测白墨 11.6%），代价 400 字重/无描边已记录。
 *
 * 帧钟（§7.0）：frame = ceil(t × fps)；零词锚（words=[]），动画全 atFrame/窗口。
 * 用法：node web/scripts/build-lightsout-ir.mjs → .runtime/videos/lightsout-pilot/ir.json
 */
import { copyFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'lightsout-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

/* ==================== v2: 品牌字体就位（nunito.woff2 → assets/） ====================
 * speedrun 的字体由 export-speedrun-assets.mjs 拷入；本轮只改 build 脚本 →
 * 此处自足：从 web/node_modules 拷 Nunito latin variable 进资产目录 + 回填
 * manifest.fontAsset（幂等：已存在则跳过拷贝）。 */
const FONT_SRC = path.join(ROOT, 'web', 'node_modules', '@fontsource-variable', 'nunito', 'files', 'nunito-latin-wght-normal.woff2');
const FONT_DST = path.join(PILOT_DIR, 'assets', 'nunito.woff2');
if (!manifest.fontAsset) {
  if (!existsSync(FONT_DST)) copyFileSync(FONT_SRC, FONT_DST);
  manifest.fontAsset = {
    file: 'nunito.woff2', key: 'video/toolsite/nunito.woff2',
    family: 'Noto Sans SC Sub', weight: '1 1000',
  };
  writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
  console.log('[font] nunito.woff2 → assets/ + manifest.fontAsset 回填');
}

/* ==================== 帧时钟 ==================== */
const FPS = 30; // 原片 18fps 不在 IR 合法集 {24,25,30,50,60} → 升 30，按墙钟对帧
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(manifest.total * FPS); // 16.0s → 480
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

/* 2) 托盘页 2/3（p1 烘在底图；翻页硬切换；p3 覆盖入夜定格不淡出） */
for (const [k, tp] of manifest.trayPages.entries()) {
  const startF = F(manifest.flips[k]);
  const endF = k === manifest.trayPages.length - 1
    ? LAST_F
    : F(manifest.flips[k + 1]);
  elements.push(el({
    id: nid('tray'), type: 'image', src: `video/toolsite/${tp.file}`,
    x: tp.rect.x, y: tp.rect.y, w: tp.rect.w, h: tp.rect.h, z: 30,
    startFrame: startF, endFrame: endF,
  }));
}

/* 3) 贴纸 ×30：startFrame 起窗 + 窗口锚 fadeIn + atFrame pop
      （复刻 itemState：billboard 0.5→1 生长 + decal 原位 easeOutCubic；
       scaleIn back.out 是可用缓动里最接近软着陆的） */
const POP_FR = Math.round(manifest.dur * FPS); // 0.55s → 17
const orderIdx = new Map((manifest.order || []).map((id, i) => [id, i]));
for (const it of manifest.items) {
  const z = 100 + (orderIdx.get(it.id) ?? it.idx);
  elements.push(el({
    id: `st_${it.idx}`, type: 'image', src: `video/toolsite/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h, z,
    startFrame: F(it.start), endFrame: LAST_F,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 6, easing: 'power2.out' },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.55, toValue: 1, durationFrames: POP_FR, easing: 'back.out', atFrame: F(it.start) },
    ],
  }));
}

/* 4) 托盘勾格 ×30：落位时刻亮起；所属页翻走即隐。
      原片时序坑照抄：land 晚于本页翻走（item 11/23）→ 勾永不显示 → 跳过 */
for (const it of manifest.items) {
  const pageEnd = it.page < 2
    ? F(manifest.flips[it.page])
    : LAST_F;
  const startF = F(it.land);
  if (startF >= pageEnd) continue; // 原片该格永不被勾（翻页先走）
  elements.push(el({
    id: `ck_${it.idx}`, type: 'image', src: 'video/toolsite/check-tile.png',
    x: it.cellRect.x, y: it.cellRect.y, w: it.cellRect.w, h: it.cellRect.h, z: 60,
    startFrame: startF, endFrame: pageEnd,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out' },
    ],
  }));
}

/* 5) 夜景两层：暗层 + 辉光层（终态整帧 fadeIn；无 atFrame → 窗口锚定）
      dark: NIGHT_T 起 60f linear（原 easeInOut 2s）
      glow: NIGHT_T+0.7 起 39f linear（原 0.7s 滞后 + 1.3s 线性） */
{
  const nd = manifest.night.dark;
  elements.push(el({
    id: 'el_night_dark', type: 'image', src: `video/toolsite/${nd.file}`,
    x: 0, y: 0, w: 1080, h: 1920, z: 300,
    startFrame: F(nd.at), endFrame: LAST_F,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(nd.dur * FPS), easing: 'linear' },
    ],
  }));
  const ng = manifest.night.glow;
  elements.push(el({
    id: 'el_night_glow', type: 'image', src: `video/toolsite/${ng.file}`,
    x: 0, y: 0, w: 1080, h: 1920, z: 301,
    startFrame: F(ng.at), endFrame: LAST_F,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(ng.dur * FPS), easing: 'linear' },
    ],
  }));
}

/* 6a) 开场字幕 capOpen：保留 PNG（v2 试 text 化后回退——实测可感退化）。
 *     回退依据（t=2.0s 字形带 y862-942 luma 直方图，orig/v1/v2 对比）：
 *       orig/v1 有 8.2% 纯暗描边墨（strokeW=5 #171009）——白字落在亮卡面
 *       （bg 行 luma 188-213）上，可读性完全由描边承载；
 *       v2 text 化后暗墨 0.0%、白字 luma 230 vs 背景 213 → 白上白，
 *       开场字幕不可读（虽然全帧 PSNR 仅 -2.03dB < 3dB 阈值，但可感性明确）。
 *     PNG（Nunito 900 62px + 5px 描边已进像素）保留为正确形态。 */
{
  const t = manifest.texts.capOpen;
  elements.push(el({
    id: 'el_cap_open', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 200,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 15, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 18, easing: 'power2.out' },
    ],
  }));
}

/* 6b) 收尾字幕 cap：text 化（v2 保留——夜景底上白字可读，正收益成立）。
 *     几何推导（Chromium measureText 实测，Nunito latin variable 400 @62px）：
 *       'goodnight, little room.' 宽 615.93px
 *     原片 textAlign:center + textBaseline:middle 于 (540, 895)：
 *       div 宽 = 文本宽，x = 540 - w/2；行盒高 = 62 × 1.35 = 83.7，
 *       行内文字垂直居中 → div y = 895 - 83.7/2 ≈ 853
 *     代价（如实记录）：原片 Nunito 900 + 5px 描边 → text 化锁 400 无描边；
 *     夜景底（t=14.9 字形带 63-78% 中暗像素）白字仍清晰（v2 白墨 11.6% 可见，
 *     全帧 PSNR -2.11dB，区域可读性实测保留）。 */
{
  const t = manifest.texts.cap;
  const CAP_FS = 62;
  const CAP_LH = CAP_FS * 1.35;
  const capY = 895;
  elements.push(el({
    id: 'el_cap_end', type: 'text', text: 'goodnight, little room.',
    color: '#ffffff', fontSize: CAP_FS,
    x: Math.round(540 - 615.93 / 2), y: Math.round(capY - CAP_LH / 2),
    w: Math.round(615.93), h: Math.round(CAP_LH), z: 320,
    startFrame: F(t.inAt), endFrame: LAST_F,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 24, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 15, easing: 'power2.out' },
    ],
  }));
}

/* 7) fontAssets（v2）：Nunito Variable 挂为品牌字体（speedrun baloo 配方同款）。
 *    family 遮蔽消费：.el-text 字体栈第一名 "Noto Sans SC Sub" 同名注册、
 *    weight "1 1000" 全区间覆盖 → 后声明规则赢，字幕字形换 Nunito（原片字幕
 *    即 Nunito，字形族正确；weight 锁 400 + 无描边为已记录代价）。 */
const fontAssets = manifest.fontAsset
  ? [{ key: manifest.fontAsset.key, family: manifest.fontAsset.family, weight: manifest.fontAsset.weight }]
  : [];

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: 'last piece, lights off. goodnight, little room.',
  words: [],
  effects: [],
  elements,
  fontAssets,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} effects=0 fonts=${fontAssets.length} words=0 frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
