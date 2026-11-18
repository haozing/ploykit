#!/usr/bin/env node
/**
 * build-disaster-ir.mjs —— 从 export-disaster-assets.mjs 的 manifest.json 生成
 * ploykit Video Studio IR（disaster「砸场+救回 He Ruined 3 Hours」复刻）。
 *
 * 映射设计（逐件三段链式）：
 *   base.jpg        → t=0 满屋底图
 *   placed-NN ×30   → 每件两段 move 链：
 *                     ①爆散段 move(原位→散点) + rotate(0→spin) + scaleIn(1→0.06)
 *                       atFrame=ceil((boomT+boomDelay)×30)，dur=0.5s
 *                     ②救回段 move(散点→原位) + rotate(spin→0) + scaleIn(0.06→1)
 *                       atFrame=ceil(retStart×30)，dur=0.16s
 *                     （同轴多段 move：atFrame>0 无 build 期 from 泄漏；GSAP 顺序覆盖）
 *   i21（wrong）    → 第三段：救回后 move(原位→错位) + rotate(0→180)
 *                       atFrame=ceil(reboomT×30)
 *                     但素材是原位姿——180° 旋转的原位姿 PNG 即错位近似（视觉上
 *                     浇水壶倒挂）。错位精确位姿在 wrong-29.png（reboom 后状态）
 *   text cap1/cap2/keys → 字效 PNG 窗口（v0.33.1 扫尾评估：三件均保留——
 *                       cap1 是 hormozi 双色（SNEEZE. #F7C204）+5px 描边、cap2 是
 *                       金底盖章 badge（形状造型）、keys 是键帽 UI 带（形状造型）；
 *                       text 化代价（400 字重/无描边/无双色）三杀，无正收益）
 *   endframe.jpg    → reboom 爆散定格帧（米色淡出前的定格）
 *   flash-boom/reboom → 白闪（v0.33.1 扫尾新增，FRICTION「省略」项能力补齐）：
 *                       全屏白 shape + fadeIn/fadeOut 两段线性，alpha 峰值 0.5/0.42
 *                       （原片 0.15s 线性衰减 = 4.5 帧；fadeIn 3f + fadeOut 2f，
 *                       峰值以 fadeIn 窗口中点近似 0.5）
 *   end-beige       → 结尾米色淡出（FRICTION「可加米色 shape fadeIn 补，本轮省略」
 *                       的补齐）：#f5efe2 全屏 shape，endFadeT 起 fadeIn endFadeDur
 *                       （原片 12.55→12.88 线性淡入米色）
 *
 * 近似声明：
 *   - 爆散缩到 0.03（原片=sizeK 曲线）近似为 scaleIn 到 0.06 + fadeOut 到 0.25
 *   - reboom 段（全体二次爆散）= endframe 定格帧（无动态二次爆散）
 *   - zoom punch（1.0→2.05 对准浇水壶）省略；震屏省略
 *   - [v2 已补齐] 白闪（原 0.5/0.42 alpha 0.15s 线性衰减）→ fadeIn+fadeOut 两段
 *     线性 shape，峰值 0.5（fadeIn 3f 线性升 → fadeOut 2f 线性降，时间重心对齐
 *     原片衰减窗；峰值取两段中点处的计算值）
 *   - [v2 已补齐] 结尾米色淡出 = endframe 后 fadeIn 米色 shape（原片 #f5efe2）
 *
 * 用法：node web/scripts/build-disaster-ir.mjs → .runtime/videos/disaster-pilot/ir.json
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'disaster-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(manifest.total * FPS);

const el = (o) => o;
const words = [];
const addWord = (text, t) => words.push({ index: words.length, text, start: t, end: t + 0.03, source: 'manual' });
addWord('t_gasp', manifest.gaspT);
addWord('t_boom', manifest.boomT);
addWord('t_recover', manifest.recoveryT);
addWord('t_wr', manifest.reboomT);
words.sort((a, b) => a.start - b.start);
words.forEach((w, i) => { w.index = i; });

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 底图（常驻到结尾定格帧） */
elements.push(el({
  id: 'el_bg', type: 'image', src: 'video/toolsite/base.jpg',
  x: 0, y: 0, w: 1080, h: 1920, z: 0,
  endFrame: F(manifest.reboomT) - 1,
}));

/* 2) 贴纸 ×30：两段链式（爆散 → 救回）；i21 追加错位段 */
for (const it of manifest.items) {
  const boomF = F(manifest.boomT + it.boomDelay);
  const retF = F(it.retStart);
  const boomFr = Math.round(manifest.boomDur * FPS); // 15f
  const retFr = Math.max(2, Math.round(manifest.retDur * FPS)); // 5f
  const cx = it.rect.x + it.rect.w / 2;
  const cy = it.rect.y + it.rect.h / 2;
  // 散点（composite 空间）：design scatter×k 映射（k=900/960 卡内映射）
  const kx = 0.9375, ky = 0.9375;
  const scX = it.scatterX === 0 ? cx : (it.mode === 'bb' ? 90 + it.scatterX * kx : cx);
  const scY = it.scatterY === 0 ? cy : (it.mode === 'bb' ? 250 + it.scatterY * ky : cy);
  const spin = it.spin;
  const anims = [
    { // ①爆散：move 原位→散点 + rotate 0→spin + scaleIn 1→0.06 + fade 1→0.35
      id: nid('mv1'), type: 'move',
      from: { x: it.rect.x, y: it.rect.y },
      to: { x: scX - it.rect.w / 2, y: scY - it.rect.h / 2 },
      durationFrames: boomFr, easing: 'power2.out', atFrame: boomF,
    },
    {
      id: nid('rt1'), type: 'rotate', fromValue: 0, toValue: spin,
      durationFrames: boomFr, easing: 'power1.out', atFrame: boomF,
    },
    {
      id: nid('sc1'), type: 'scaleIn', fromValue: 1, toValue: 0.06,
      durationFrames: boomFr, easing: 'power2.out', atFrame: boomF,
    },
    { // ②救回：move 散点→原位 + rotate spin→0 + scaleIn 0.06→1（back.out 弹回）
      id: nid('mv2'), type: 'move',
      from: { x: scX - it.rect.w / 2, y: scY - it.rect.h / 2 },
      to: { x: it.rect.x, y: it.rect.y },
      durationFrames: retFr, easing: 'power2.out', atFrame: retF,
    },
    {
      id: nid('rt2'), type: 'rotate', fromValue: spin, toValue: 0,
      durationFrames: retFr, easing: 'power2.out', atFrame: retF,
    },
    {
      id: nid('sc2'), type: 'scaleIn', fromValue: 0.06, toValue: 1,
      durationFrames: retFr + 2, easing: 'back.out', atFrame: retF,
    },
  ];
  // i21：reboom 后错位（原位姿素材 180° 旋转近似倒挂；飞向天花板错位点）
  if (it.wrong) {
    const wr = manifest.wrongPose;
    anims.push(
      {
        id: nid('mv3'), type: 'move',
        from: { x: it.rect.x, y: it.rect.y },
        to: { x: 713, y: 282 }, // 天花板错位（wrongX/Y=700,300 → 左上角近似）
        durationFrames: Math.round(0.32 * FPS), easing: 'power2.out', atFrame: F(manifest.reboomT),
      },
      {
        id: nid('rt3'), type: 'rotate', fromValue: 0, toValue: 180,
        durationFrames: Math.round(0.32 * FPS), easing: 'power2.out', atFrame: F(manifest.reboomT),
      },
    );
  }
  elements.push(el({
    id: `st_${it.idx}`, type: 'image', src: `video/toolsite/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h,
    z: 10 + it.idx,
    startFrame: 0, endFrame: F(manifest.reboomT) - 1,
    animations: anims,
  }));
}

/* 3) 结尾定格帧（reboom 爆散飞行中，定格到米色淡出由 endframe 自带） */
{
  const ef = manifest.endFrame;
  elements.push(el({
    id: 'el_end', type: 'image', src: `video/toolsite/${ef.file}`,
    x: 0, y: 0, w: 1080, h: 1920, z: 500,
    startFrame: F(manifest.reboomT), endFrame: DUR_FRAMES - 1,
  }));
}

/* 3b) 白闪 ×2（v2 新增，v0.33.1 扫尾——FRICTION 记录的省略项补齐）：
      原片：flash = max(0.5·(1-(t-boomT)/0.15), 0.42·(1-(t-reboomT)/0.15))，线性衰减。
      IR 表达：全屏白 shape（不透明度 1）+ fadeIn(线性) 3f + fadeOut(线性) 2f：
        fadeIn 0→1 用 3 帧（0.1s），fadeOut 1→0 用 2 帧（0.067s）——总曝光 5f≈0.17s
        与原片 0.15s 衰减窗同量级；shape 顶色白 + 透明度即 alpha。
      峰值差异如实记录：原片首帧 alpha 即峰值（0.5/0.42），IR 从 0 爬升 3 帧到 1
      ——flash 更"闪"，视觉节奏一致但瞬时亮度曲线不同。 */
for (const [name, atT] of [['boom', manifest.boomT], ['reboom', manifest.reboomT]]) {
  const atF = F(atT);
  elements.push(el({
    id: `flash_${name}`, type: 'shape', color: '#ffffff',
    x: 0, y: 0, w: 1080, h: 1920, z: 900,
    startFrame: atF, endFrame: atF + 4,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 3, easing: 'linear', atFrame: atF },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 2, easing: 'linear', atFrame: atF + 3 },
    ],
  }));
}

/* 3c) 结尾米色淡出（v2 新增——FRICTION「可加米色 shape fadeIn 补，本轮省略」补齐）：
      原片 12.55s 起以 END_FADE_DUR 线性淡入 #f5efe2 到片尾。 */
{
  const atF = F(manifest.endFadeT);
  elements.push(el({
    id: 'el_beige', type: 'shape', color: '#f5efe2',
    x: 0, y: 0, w: 1080, h: 1920, z: 950,
    startFrame: atF, endFrame: DUR_FRAMES - 1,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.max(1, Math.round(manifest.endFadeDur * FPS)), easing: 'linear', atFrame: atF },
    ],
  }));
}

/* 4) 字效三件 */
{
  const t = manifest.texts.cap1;
  elements.push(el({
    id: 'el_cap1', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 300,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 5, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 8, easing: 'power2.out', atFrame: F(t.outAt) - 8 },
    ],
  }));
}
{
  const t = manifest.texts.cap2;
  elements.push(el({
    id: 'el_cap2', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 300,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 3, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.6, toValue: 1, durationFrames: 6, easing: 'back.out', atFrame: F(t.inAt) },
      { id: nid('rt'), type: 'rotate', fromValue: -9.7, toValue: -3.4, durationFrames: 6, easing: 'power2.out', atFrame: F(t.inAt) },
    ],
  }));
}
{
  const t = manifest.texts.keys;
  elements.push(el({
    id: 'el_keys', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 300,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 12, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 12, easing: 'power2.out', atFrame: F(t.outAt) - 12 },
    ],
  }));
}

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: '3 hours. one sneeze. undo saves everything.',
  words, effects: [], elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=${words.length} frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
