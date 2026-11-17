#!/usr/bin/env node
/**
 * build-spotdiff-ir.mjs —— 从 spotdiff manifest 生成 Video Studio IR
 * （「找茬 I Hid 5 Things」复刻项目）。
 *
 * v2 版（ploykit v0.33.1 clip 固定相机窗 + transformOrigin 落地后重写）：
 * v1 的「hunt 分层（房间层+挖孔框）+ 5 张 punch 整卡」→ v2 的
 * 「1 张房间图 + clip:{卡窗} + 缩放链」：
 *
 *   card_base      白卡底（含投影）——房间 punch 缩放时垫底（挖孔框退役）
 *   card_room      hunt-room.png（v1 复用）+ clip{卡窗,r30} + transformOrigin
 *                  "top left" + 11 段链（1 drift + 5×(push+pull)）scaleIn/move：
 *                  相机 cam{z,cx,cy} → scale s = RW·z/CW、元素左上
 *                  L = cx − s·(CW/2+60)、T = cy − s·(CH/2+60)（top-left 原点
 *                  缩放下内容左上 = L + 60s，几何精确——v1 的双层中心锚定
 *                  补偿数学由 transformOrigin 一字段替代）
 *   circle-r0..4   逐处红圈（房间图层坐标系烘焙），与 card_room 同 clip、
 *                  同步缩放链（Lc = L + Δ·s）——圈随相机走，与原片 drawMarks
 *                  「圈画在房间画布上」一致；窗口 [t_k, t_k+1.1) + fadeOut 0.2s
 *                  （残圈消退，比 v1 的 punch 卡硬切更贴原片）
 *   card_rim       2.5px 卡内描边（透明底），压 clip 窗上方
 *   punch-r0..4    整卡退役（内容 = 同房间 + 仅第 k 圈 + 运镜，全部由
 *                  clip+链表达）；hunt/frame-overlay 同步退役
 *
 * punch 运镜（对照原片 revealCam，节奏 0.279 推/0.279 停/0.342 拉）：
 *   push  [t_k, t_k+0.279]   driftEnd → punch_k（power2.inOut ≈ 原片 smoothstep）
 *   hold  [t_k+0.279, +0.558] 静止
 *   pull  [t_k+0.558, t_k+0.9] punch_k → driftEnd
 * 剩余近似（相对原片，报告记录）：
 *   - drift/punch 的 easeInOut=smoothstep(3t²−2t³) → power2.inOut（形状略异）
 *   - 红圈扫入 0.4s sweep + 脉动 → fadeIn 0.2s + 静态满圈
 *   - 倒计时数字盒拉开/弹入、徽章盖章弹入、词级 pop 仍为静态/淡入（同 v1）
 *
 * 时间轴重排：原片 18fps → IR 30fps。
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'spotdiff-pilot');
const m = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(m.total * FPS);
const END = DUR_FRAMES - 1;
const HUNT_END = m.huntEnd; // 10.6
const RD = m.revealDur; // 0.9
const CARD = m.card; // {x:90,y:250,w:900,h:805}

/* —— 相机 → 元素 scale/pos 换算（详见文件头）—— */
const roomRect = m.huntLayers.room.rect; // {x:33,y:193,w:1014,h:920}
const CW = roomRect.w - 120, CH = roomRect.h - 120; // 烘焙房间内容像素（60px 余边）
const RW = CARD.w - 24, RH0 = RW * (859 / 960); // 原片房间图基尺寸（960×859 画布）
const clampWin = { x: CARD.x, y: CARD.y, w: CARD.w, h: CARD.h, radius: 30 };
const camOf = (cam) => {
  const s = (RW * cam.z) / CW;
  return { s, L: cam.cx - s * (CW / 2 + 60), T: cam.cy - s * (CH / 2 + 60) };
};
const d0 = camOf(m.cams.drift0), dE = camOf(m.cams.driftEnd);
const pk = m.cams.punch.map(camOf);

/* —— 链段时刻（对照原片 revealCam 的 0.31/0.62 分段；帧数取整，帧锚随 dur 对齐）—— */
const PUSH = Math.round(0.31 * RD * FPS); // 0.279s → 9 帧
const PULL_AT = Math.round(0.62 * RD * FPS); // 0.558s → 17 帧
const PULL = Math.round(0.38 * RD * FPS); // 0.342s → 10 帧

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 背景 */
elements.push({ id: 'el_bg', type: 'shape', color: '#f5efe2', x: 0, y: 0, w: 1080, h: 1920, z: 0 });

/* 2) 卡三件套 + 房间相机链：card_base < room_hunt/room_punch/circles(clip) < card_rim
 *
 * 链拆两元素（GSAP fromTo 首渲 from 泄漏的窗口解法——探针实测 f0 会显示
 * 末段 from=pk4，v1 的「首段 from=静态」惯例这里做不到：drift 段 from=drift0
 * 而末段 pull from=pk4，后加者胜）：
 *   room_hunt   窗口 [·, F(10.6)]（endFrame-only），静态=drift0=drift 段 from
 *               → 首渲写回与静态一致，无泄漏
 *   room_punch  窗口 [F(10.6), ·]（startFrame-only），静态=dE（punch 起点相机
 *               = drift 终态），首渲泄漏被 visibility:hidden 挡住；边界帧
 *               F(10.6) 两元素同处 dE 态 → 无缝交接（endFrame 含端语义）
 * 圈 overlay 只带自己 punch 的 push/pull 两段（f0 泄漏同样被窗口挡住）。 */
{
  const cb = m.cardBase, cr = m.cardRim;
  elements.push({ id: 'card_base', type: 'image', src: `video/spotdiff/${cb.file}`,
    x: cb.rect.x, y: cb.rect.y, w: cb.rect.w, h: cb.rect.h, z: 10 });

  const huntEndF = F(HUNT_END);
  const roomSrc = `video/spotdiff/${m.huntLayers.room.file}`;
  // hunt 段：drift0 → driftEnd（from=静态）
  elements.push({ id: 'room_hunt', type: 'image', src: roomSrc,
    x: roomRect.x, y: roomRect.y, w: roomRect.w, h: roomRect.h, z: 11,
    transformOrigin: 'top left', clip: clampWin,
    endFrame: huntEndF,
    animations: [
      { id: nid('sc'), type: 'scaleIn', fromValue: 1, toValue: dE.s,
        durationFrames: huntEndF, easing: 'linear' },
      { id: nid('mv'), type: 'move',
        from: { x: roomRect.x, y: roomRect.y },
        to: { x: dE.L, y: dE.T },
        durationFrames: huntEndF, easing: 'linear' },
    ] });
  // punch 段：静态 dE，10 段 push/pull（push from=dE=静态）
  const pAnims = [];
  for (let k = 0; k < 5; k++) {
    const at = F(m.reveals[k].t);
    pAnims.push({ id: nid('sc'), type: 'scaleIn', fromValue: dE.s, toValue: pk[k].s,
      durationFrames: PUSH, easing: 'power2.inOut', atFrame: at });
    pAnims.push({ id: nid('mv'), type: 'move', from: { x: dE.L, y: dE.T }, to: { x: pk[k].L, y: pk[k].T },
      durationFrames: PUSH, easing: 'power2.inOut', atFrame: at });
    pAnims.push({ id: nid('sc'), type: 'scaleIn', fromValue: pk[k].s, toValue: dE.s,
      durationFrames: PULL, easing: 'power2.inOut', atFrame: at + PULL_AT });
    pAnims.push({ id: nid('mv'), type: 'move', from: { x: pk[k].L, y: pk[k].T }, to: { x: dE.L, y: dE.T },
      durationFrames: PULL, easing: 'power2.inOut', atFrame: at + PULL_AT });
  }
  elements.push({ id: 'room_punch', type: 'image', src: roomSrc,
    x: dE.L, y: dE.T, w: roomRect.w, h: roomRect.h, z: 11,
    transformOrigin: 'top left', clip: clampWin,
    startFrame: huntEndF,
    animations: pAnims });

  for (let k = 0; k < 5; k++) {
    const c = m.circles[k];
    const dx = c.rect.x - roomRect.x, dy = c.rect.y - roomRect.y;
    const at = F(m.reveals[k].t);
    elements.push({ id: `circle_${k}`, type: 'image', src: `video/spotdiff/${c.file}`,
      x: dE.L + dx * dE.s, y: dE.T + dy * dE.s, w: c.rect.w, h: c.rect.h, z: 12,
      transformOrigin: 'top left', clip: clampWin,
      startFrame: at, endFrame: F(m.reveals[k].t + RD + 0.2),
      animations: [
        { id: nid('sc'), type: 'scaleIn', fromValue: dE.s, toValue: pk[k].s,
          durationFrames: PUSH, easing: 'power2.inOut', atFrame: at },
        { id: nid('mv'), type: 'move',
          from: { x: dE.L + dx * dE.s, y: dE.T + dy * dE.s }, to: { x: pk[k].L + dx * pk[k].s, y: pk[k].T + dy * pk[k].s },
          durationFrames: PUSH, easing: 'power2.inOut', atFrame: at },
        { id: nid('sc'), type: 'scaleIn', fromValue: pk[k].s, toValue: dE.s,
          durationFrames: PULL, easing: 'power2.inOut', atFrame: at + PULL_AT },
        { id: nid('mv'), type: 'move',
          from: { x: pk[k].L + dx * pk[k].s, y: pk[k].T + dy * pk[k].s }, to: { x: dE.L + dx * dE.s, y: dE.T + dy * dE.s },
          durationFrames: PULL, easing: 'power2.inOut', atFrame: at + PULL_AT },
        { id: nid('fi'), type: 'fadeIn', durationFrames: 6, easing: 'power2.out' },
        { id: nid('fo'), type: 'fadeOut', durationFrames: 6, easing: 'power2.out' },
      ] });
  }

  elements.push({ id: 'card_rim', type: 'image', src: `video/spotdiff/${cr.file}`,
    x: cr.rect.x, y: cr.rect.y, w: cr.rect.w, h: cr.rect.h, z: 13 });
}

/* 3) 开场 hormozi（0.08-2.5s） */
{
  const c = m.hormozi;
  elements.push({ id: 'hormozi', type: 'image', src: `video/spotdiff/${c.file}`,
    x: c.rect.x, y: c.rect.y, w: c.rect.w, h: c.rect.h, z: 30,
    startFrame: F(0.08), endFrame: F(2.5),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(0.3 * FPS), easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.4 * FPS), easing: 'power2.out' },
    ] });
}

/* 4) 倒计时（每数字 1s 硬切；最后 0.25s 整体淡出在数字 1 窗口内） */
{
  for (const cd of m.countdown) {
    const from = cd.from; // huntEnd - n
    const to = from + 1;
    const isLast = cd.n === 1;
    const anims = [];
    if (isLast) anims.push({ id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.25 * FPS), easing: 'power2.out' });
    elements.push({ id: `cd_${cd.n}`, type: 'image', src: `video/spotdiff/${cd.file}`,
      x: cd.rect.x, y: cd.rect.y, w: cd.rect.w, h: cd.rect.h, z: 30,
      startFrame: F(from), endFrame: F(Math.min(to, m.total)), animations: anims });
  }
}

/* 5) found 计数（每 punch 起点 +1，持有到 END——原片 t<endCapAt+0.5 后无，
 * 尾段 0.5s 留白近似为持有） */
{
  for (const f of m.found) {
    const from = m.reveals[f.k - 1].t;
    elements.push({ id: `found_${f.k}`, type: 'image', src: `video/spotdiff/${f.file}`,
      x: f.rect.x, y: f.rect.y, w: f.rect.w, h: f.rect.h, z: 30,
      startFrame: F(from), endFrame: END,
      animations: f.k === 1
        ? [{ id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(0.3 * FPS), easing: 'power2.out' }]
        : [] });
  }
}

/* 6) 徽章（punch 窗口内 [t+0.1, t+0.72]：原片 pIn 0.2s 弹入 / 0.2s 退） */
for (let k = 0; k < 5; k++) {
  const b = m.badges[k];
  const t = m.reveals[k].t;
  elements.push({ id: `badge_${k}`, type: 'image', src: `video/spotdiff/${b.file}`,
    x: b.rect.x, y: b.rect.y, w: b.rect.w, h: b.rect.h, z: 35,
    startFrame: F(t + 0.1), endFrame: F(t + 0.72),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 6, easing: 'power2.out' },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 6, easing: 'power2.out' },
    ] });
}

/* 7) 结尾问句 */
{
  const c = m.endcap;
  elements.push({ id: 'endcap', type: 'image', src: `video/spotdiff/${c.file}`,
    x: c.rect.x, y: c.rect.y, w: c.rect.w, h: c.rect.h, z: 30,
    startFrame: F(m.endCapAt), endFrame: END,
    animations: [{ id: nid('fi'), type: 'fadeIn', durationFrames: Math.round(0.35 * FPS), easing: 'power2.out' }] });
}

/* 8) 开场白场（0-0.5s fadeOut 揭开） */
{
  const w = m.wash;
  elements.push({ id: 'wash_open', type: 'image', src: `video/spotdiff/${w.file}`,
    x: 0, y: 0, w: 1080, h: 1920, z: 100,
    startFrame: 0, endFrame: F(0.5),
    animations: [{ id: nid('fo'), type: 'fadeOut', durationFrames: Math.round(0.5 * FPS), easing: 'linear' }] });
}

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: m.total },
  script: 'i hid 5 things. you have 10 seconds. spot them all.',
  words: [], effects: [], elements,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} words=0 frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);
console.log(`[cam] drift s ${d0.s.toFixed(4)}→${dE.s.toFixed(4)} @L ${d0.L.toFixed(1)}→${dE.L.toFixed(1)} | punch s=${pk.map((p) => p.s.toFixed(3)).join(',')}`);
