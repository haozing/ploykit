#!/usr/bin/env node
/**
 * video-versus-v4.mjs —— 「Two Rooms Enter」gingerbread vs dino v4 升级版（概念/动画/节奏与 v2 一致）。
 *
 * v2 的双页渲染架构保留（渲染器壳/贴纸注册表是模块级全局，两主题贴纸 id 同名——左 gingerbread
 * PNG 透明右半 + 右 dino JPEG 全帧，ffmpeg overlay 合成）。
 *
 * v4 三件套（相对 v2）：
 * ① 摆位保持不变：跨主题（gingerbread/dino）无精修布局，房间内贴纸位姿逐字不动。
 * ② 字效：Baloo 2 + Nunito（FontFace 加载），清除全部 system-ui 旧 pill——
 *    开场「two rooms enter.」→ 09 editorial_minimal；VS 徽章文字 → Baloo；
 *    投票提问「TEAM GINGER or TEAM DINO?」→ 02 hormozi_keyword（队名各自队色）；
 *    旧 PICK GINGER/PICK DINO 投票按钮 → 05 sticker_badge 两枚 TEAM 盖章 pill（盖章动效：重击
 *    1.8→0.94→弹回 1.0 + 旋转回正 + 呼吸脉冲，GINGER/DINO 错拍 0.18s）；队名 pill 也换贴纸样式。
 * ③ TikTok 安全区构图：投票区整体重排进 y1080-1240（提问 y1100 / 进度条 y1150 /
 *    TEAM badge y1216；右列进度条与 badge 钳到 x<900）；分隔线下端 1290→1245；其余（卡片
 *    dy640、队名 y552、VS y930）本就在安全区内不动。运镜/动画参数不变。
 * ②b 文字瘦身（设计原则：解释性文字全删，只留关键文字）：进度计数文字删除（条形填充即进度）；
 *    保留开场钩子「two rooms enter.」、TEAM 徽章、提问「TEAM GINGER or TEAM DINO?」为唯一 CTA。
 *
 * FIX3 修复轮（美学审计 7/10）：
 * - P1 开场字幕：白字压藏青在 0.2s 处对比仅 1.5:1（低 alpha 淡入近似深灰）→ 白字 + 深描边
 *   （strokeTextMain），淡入压至 0.3s。
 *
 * AUD2 音频修复轮（B 组，只动 buildWav；画面/时间轴不动）：
 * - L546 单声道 bug：WAV 写出 R 通道误写 L[i] → Rch[i]（立体声相关性 1.0 → <0.95）
 * - S8 pop：双线性 Hz 阶梯 470→890/500→930 → 标准五声半音域（PENT %5 + 八度 %2）；
 *   声像硬编码 s*1.25/s*0.75 → 恒功率 sqrt(1∓pan)；相位累积 + 标准包络/泛音/低通 click/thump
 * - 结构死气 48%：中段 3.54-6.0s 补建造 ambience（轻 pop 续节奏 + pad + room tone）；
 *   尾部 8.02-10.6s 补投票段音效（chips 弹入 + 和弦余韵 + 轻 crowd 白噪），无 >1s 死气
 * - P1 进度条：右列偏移/左右缩进不一致 → 移入各卡内部底缘作 overlay（内缩 30px、贴底 36px、
 *   同宽 445，绕开右轨约束）；track 换卡上可读深色。
 * - P2 分隔线止于卡片下缘 1057（不再穿过问句）；投票出现时进度条 0.35s 排水重置（满格语义）；
 *   投票 TEAM 徽章 stagger 与队名 pill 同节奏 0.14s（0.30→0.26）。
 *
 * 用法：node web/scripts/video-versus-v4.mjs（串行使用 vite :5215）
 * 产物：.runtime/videos/versus/versus-v4.mp4（+ framesL/framesR-v4/、probe-v4-*.png、audio-v4.wav、hero 帧）
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // web/（vite 根）
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'versus');
const FRAME_L = path.join(OUT_DIR, 'framesL-v4');
const FRAME_R = path.join(OUT_DIR, 'framesR-v4');
const VITE_PORT = 5215; // v4 统一端口（spawn 字符串里同值，两处一起改）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 时间轴与装配表（时间轴 = v2，逐项不动） ==================== */
const FPS = 20;
const PAIR_START = 0.8;
const PAIR_STAGGER = 0.34;
const R_OFFSET = 0.14;
const DUR = 0.24;
const TIME_AT = PAIR_START + 14 * PAIR_STAGGER + R_OFFSET + DUR + 0.06; // ≈6.04 VS 盖章
const VOTE_AT = TIME_AT + 0.35;
const FADE_OUT = 0.8;
const TOTAL = 10.6;

function lerp(a, b, t) { return a + (b - a) * t; }

/** 由壳 geometry 七点生成摆位：左右墙基线插值 + NC 前景 + 地毯/墙饰 decal UV。
 *  faceId：A=左墙（u 0=前左→1=内角）B=右墙（u 0=内角→1=前右）C=地板，u,v=UV 左下角锚。 */
function buildSide(templateId, prefix, spec) {
  const raw = JSON.parse(readFileSync(path.join(ROOT, 'assets', 'templates', templateId, 'project.template.json'), 'utf8'));
  raw.assets = raw.assets.map((a) => ({ ...a, id: a.id.replace('piece-', prefix) }));
  const pts = raw.scene.scene.geometry.points;
  const OL = pts.pOuterLeftBottom, IB = pts.pInnerBottom, OR = pts.pOuterRightBottom, NC = pts.pNearCenter;
  const wallL = (t) => ({ x: lerp(OL.x, IB.x, t) + 14, y: lerp(OL.y, IB.y, t) + 14 });
  const wallR = (t) => ({ x: lerp(IB.x, OR.x, t), y: lerp(IB.y, OR.y, t) + 16 });
  const items = [];
  let k = 0;
  for (const s of spec) {
    const idx = k++;
    const start = PAIR_START + PAIR_STAGGER * Math.floor(idx / 2) + (idx % 2) * R_OFFSET;
    if (s.kind === 'bb') {
      const p = s.wall === 'L' ? wallL(s.t) : s.wall === 'R' ? wallR(s.t) : { x: s.x, y: s.y };
      items.push({
        id: prefix + 'i' + String(idx + 1).padStart(2, '0'),
        assetId: prefix + s.piece,
        renderMode: 'billboard',
        x: Math.round(p.x), y: Math.round(p.y),
        wPx: s.wPx,
        yawDeg: s.yaw ?? 0,
        rotationDeg: s.rot ?? 0,
        flipX: s.flip === true,
        start, dur: DUR,
      });
    } else if (s.kind === 'rug') {
      items.push({
        id: prefix + 'i' + String(idx + 1).padStart(2, '0'),
        assetId: prefix + s.piece,
        renderMode: 'decal', faceId: 'C', mountType: 'floor',
        u: s.u, v: s.v, w: s.w, h: s.h, rotationDeg: 0,
        start, dur: DUR,
      });
    } else {
      items.push({
        id: prefix + 'i' + String(idx + 1).padStart(2, '0'),
        assetId: prefix + s.piece,
        renderMode: 'decal', faceId: s.face, mountType: 'wall',
        u: s.u, v: s.v, w: s.w, h: s.h, rotationDeg: 0,
        start, dur: DUR,
      });
    }
  }
  return { docJson: raw, items, canvas: raw.scene.scene.canvas, shellSrc: raw.background.src };
}

// —— gingerbread 15 件（v2 摆位原样保留）——
const GINGER = buildSide('room_shell_gingerbread', 'g', [
  { kind: 'rug', piece: '25', u: 0.15, v: 0.54, w: 0.28, h: 0.24 }, // 甘草糖螺旋圆毯
  { kind: 'rug', piece: '26', u: 0.4, v: 0.38, w: 0.3, h: 0.26 }, // 薄荷星纹圆毯
  { kind: 'rug', piece: '27', u: 0.66, v: 0.58, w: 0.26, h: 0.2 }, // 巧克力棋盘方毯
  { kind: 'bb', piece: '01', wall: 'L', t: 0.1, wPx: 150, yaw: 8 }, // 姜饼高柜
  { kind: 'bb', piece: '02', wall: 'L', t: 0.4, wPx: 150, yaw: 6 }, // 砖炉
  { kind: 'bb', piece: '05', wall: 'L', t: 0.68, wPx: 140, yaw: -6 }, // 巧克力矮柜
  { kind: 'bb', piece: '03', wall: 'L', t: 0.9, wPx: 140, yaw: 10 }, // 棉花糖长椅（背角）
  { kind: 'bb', piece: '10', wall: 'R', t: 0.14, wPx: 135, yaw: -8, flip: true }, // 姜饼展示高柜
  { kind: 'bb', piece: '08', wall: 'R', t: 0.44, wPx: 145, yaw: -6, flip: true }, // 姜饼书桌
  { kind: 'bb', piece: '11', wall: 'R', t: 0.72, wPx: 130, yaw: 8, flip: true }, // 椒盐卷饼椅
  { kind: 'bb', piece: '21', x: 430, y: 700, wPx: 80, yaw: 6 }, // 热可可锅
  { kind: 'bb', piece: '12', x: 620, y: 688, wPx: 110, yaw: -5 }, // 薄荷糖凳
  { kind: 'bb', piece: '19', x: 758, y: 598, wPx: 80, rot: 4 }, // 姜饼人
  { kind: 'wall', piece: '13', face: 'A', u: 0.42, v: 0.55, w: 0.15, h: 0.19 }, // 拐杖糖镜（左墙）
  { kind: 'wall', piece: '16', face: 'B', u: 0.3, v: 0.44, w: 0.16, h: 0.21 }, // 姜饼雪夜窗（右墙）
]);

// —— dino 15 件（v2 摆位原样保留）——
const DINO = buildSide('room_shell_dino', 'd', [
  { kind: 'rug', piece: '25', u: 0.15, v: 0.54, w: 0.28, h: 0.24 }, // 编织蛋纹圆毯
  { kind: 'rug', piece: '27', u: 0.4, v: 0.4, w: 0.28, h: 0.24 }, // 苔藓圆毯
  { kind: 'rug', piece: '30', u: 0.64, v: 0.56, w: 0.26, h: 0.22 }, // 绿棋盘方毯
  { kind: 'bb', piece: '02', wall: 'L', t: 0.15, wPx: 150, yaw: 8 }, // 恐龙床
  { kind: 'bb', piece: '03', wall: 'L', t: 0.42, wPx: 145, yaw: 6 }, // 绘本书架
  { kind: 'bb', piece: '05', wall: 'L', t: 0.68, wPx: 145, yaw: -6 }, // 恐龙长凳
  { kind: 'bb', piece: '09', wall: 'L', t: 0.9, wPx: 110, yaw: 10 }, // 蛋旋钮床头柜（背角）
  { kind: 'bb', piece: '08', wall: 'R', t: 0.15, wPx: 140, yaw: -8, flip: true }, // 鼠尾草柜
  { kind: 'bb', piece: '07', wall: 'R', t: 0.45, wPx: 150, yaw: -6, flip: true }, // 书桌
  { kind: 'bb', piece: '10', wall: 'R', t: 0.72, wPx: 130, yaw: 8, flip: true }, // 剑龙椅
  { kind: 'bb', piece: '19', x: 400, y: 600, wPx: 95, yaw: 6 }, // 雷龙玩偶
  { kind: 'bb', piece: '12', x: 585, y: 680, wPx: 100, yaw: -5 }, // 恐龙脚脚凳
  { kind: 'bb', piece: '20', x: 745, y: 588, wPx: 80, yaw: 5 }, // 破壳蛋灯
  { kind: 'wall', piece: '13', face: 'A', u: 0.4, v: 0.52, w: 0.15, h: 0.19 }, // 恐龙画（左墙）
  { kind: 'wall', piece: '17', face: 'B', u: 0.34, v: 0.36, w: 0.15, h: 0.13 }, // 蛋架墙搁板（右墙净空区）
]);

const SHARED = {
  fps: FPS, total: TOTAL, timeAt: TIME_AT, voteAt: VOTE_AT, fadeOut: FADE_OUT,
  pairStart: PAIR_START,
  cardW: 505,
  cardL: { dx: 22, dy: 640, dh: Math.round(505 * GINGER.canvas.y / GINGER.canvas.x) },
  cardR: { dx: 553, dy: 640, dh: Math.round(505 * DINO.canvas.y / DINO.canvas.x) },
};

const PAYLOAD_L = { side: 'L', withBase: false, ...SHARED, docJson: GINGER.docJson, items: GINGER.items };
const PAYLOAD_R = { side: 'R', withBase: true, ...SHARED, docJson: DINO.docJson, items: DINO.items };

/* ==================== 页面内逐帧渲染器（两页面各注入一份，互不可见） ==================== */
async function vsPageInit(payload) {
  try {
    // v4 ②：字效字体（Baloo 2 展示字 + Nunito 正文）
    const fonts = [
      ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
      ['Nunito Variable', '/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2'],
    ];
    for (const [fam, url] of fonts) {
      const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
      await face.load(); document.fonts.add(face);
    }
    for (const spec of ['800 30px "Baloo 2 Variable"', '800 42px "Baloo 2 Variable"', '900 58px "Baloo 2 Variable"', '600 50px "Nunito Variable"']) {
      await document.fonts.load(spec, 'Mm');
    }
    const [{ loadScene }, { deriveFaces }, { runPipeline }, T, R, P] = await Promise.all([
      import('/src/editor/constraints/serialize/scene.ts'),
      import('/src/editor/constraints/geometry/faces.ts'),
      import('/src/editor/constraints/pipeline/run.ts'),
      import('/src/editor/textures.ts'),
      import('/src/editor/renderer.ts'),
      import('/src/editor/project.ts'),
    ]);
    const raw = payload.docJson;
    const resolved = P.normalizeProject(raw);
    await T.initSprites(resolved.assets.map((a) => ({ id: a.assetId, src: a.src })));
    const usedIds = [...new Set(payload.items.map((i) => i.assetId))];
    for (const id of usedIds) T.ensureSprite(id);
    await T.awaitSprites(usedIds);
    const missing = usedIds.filter((id) => T.getTexture(id) === null);
    if (missing.length > 0) throw new Error('贴图缺失: ' + missing.join(','));
    const aspects = {};
    for (const id of usedIds) aspects[id] = T.getSpriteAspect(id) ?? 1;
    R.setRoomShell(resolved.background);
    await R.roomShellReady();
    const scene0 = loadScene(raw.scene);
    const faces = deriveFaces(scene0.geometry, scene0.projectionMode === 'isometric' ? 'isometric' : 'perspective');
    const W = resolved.canvas.x, H = resolved.canvas.y;
    const A = document.createElement('canvas'); A.width = W; A.height = H;
    const actx = A.getContext('2d');
    const B = document.createElement('canvas'); B.width = 1080; B.height = 1920;
    const bctx = B.getContext('2d');
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };
    const clamp01 = (t) => Math.max(0, Math.min(1, t));
    const easeOutCubic = (t) => 1 - Math.pow(1 - t, 3);
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };

    function itemState(it, t) {
      const p = clamp01((t - it.start) / it.dur);
      const pe = easeOutBack(p);
      const k = 0.06 + 0.94 * pe;
      const base = { ...it, aspectPx: aspects[it.assetId] };
      if (base.renderMode === 'billboard') {
        return { ...base, wPx: base.wPx * k, y: base.y - 60 * (1 - easeOutCubic(p)), rotationDeg: (base.rotationDeg ?? 0) * (1 - p) };
      }
      return { ...base, w: base.w * k, h: base.h * k, u: base.u + base.w * (1 - pe) / 2, v: base.v + base.h * (1 - pe) / 2, rotationDeg: (base.rotationDeg ?? 0) * (1 - p) };
    }

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }

    /* ---------- v4 ②：字效绘制原语（抄自 typo-demo.mjs，作用域绑 bctx） ---------- */
    const g = bctx;
    function strokeTextMain(text, cx, cy, font, fill, strokeW, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.lineJoin = 'round'; g.miterLimit = 2;
      g.shadowColor = 'rgba(0,0,0,0.45)'; g.shadowBlur = 14; g.shadowOffsetY = 3;
      g.lineWidth = strokeW; g.strokeStyle = '#171009';
      g.strokeText(text, cx, cy);
      g.shadowColor = 'transparent';
      g.fillStyle = fill; g.fillText(text, cx, cy);
      g.restore();
    }
    function wordsOf(text, font) {
      g.font = font;
      const parts = text.split(' ');
      const spaceW = g.measureText(' ').width;
      const ws = parts.map((w) => ({ w, width: g.measureText(w).width }));
      const total = ws.reduce((s, x) => s + x.width, 0) + spaceW * (ws.length - 1);
      return { ws, spaceW, total };
    }
    function drawWordLine(text, cx, cy, font, fillFn, strokeW, alpha, scaleFn, baseScale) {
      const { ws, spaceW, total } = wordsOf(text, font);
      let x = cx - total / 2;
      ws.forEach((word, i) => {
        const s = (scaleFn ? scaleFn(i) : 1) * (baseScale || 1);
        g.save();
        g.translate(x + word.width / 2, cy);
        g.scale(s, s);
        strokeTextMain(word.w, 0, 0, font, fillFn(i), strokeW, alpha);
        g.restore();
        x += word.width + spaceW;
      });
    }
    // 05 sticker_badge 盖章 pill（TEAM 徽章 / 队名标签共用）
    function drawStickerPill(text, bg, rot, scale, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.rotate(rot); g.scale(scale, scale);
      g.font = '800 30px "Baloo 2 Variable"';
      const tw = g.measureText(text).width;
      const bw = tw + 52, bh = 60;
      g.shadowColor = 'rgba(0,0,0,0.40)'; g.shadowBlur = 0; g.shadowOffsetX = 5; g.shadowOffsetY = 6;
      roundRectPath(g, -bw / 2, -bh / 2, bw, bh, 18); g.fillStyle = bg; g.fill();
      g.shadowColor = 'transparent';
      g.lineWidth = 5; g.strokeStyle = '#ffffff'; roundRectPath(g, -bw / 2, -bh / 2, bw, bh, 18); g.stroke();
      g.fillStyle = '#1c1408'; g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(text, 0, 2);
      g.restore();
    }
    // 盖章动效：重击 1.8→0.94（0.13s）→ 弹回 1.0（0.2s）+ 旋转回正 + 呼吸脉冲
    function stampPose(lt, baseRot) {
      const q = clamp01(lt / 0.28);
      let k, rot;
      if (lt < 0.13) {
        const p = clamp01(lt / 0.13);
        k = 1.8 - (1.8 - 0.94) * easeOutCubic(p);
        rot = baseRot * 4 * (1 - p);
      } else {
        const p = clamp01((lt - 0.13) / 0.2);
        k = 0.94 + 0.06 * easeOutBack(p);
        rot = baseRot;
      }
      const pulse = 1 + 0.03 * Math.sin(lt * 5);
      return { k: k * pulse, rot };
    }

    // 单侧卡片 + 队名贴纸 + 进度条（FIX3：条入卡片内部底缘作 overlay——绕开右轨约束，
    // 左右同缩进/同宽；投票出现时满格排水重置，消"满格悬置"歧义）
    function drawSide(g, card, header, accent, t) {
      const dw = payload.cardW, dh = card.dh;
      const dx = card.dx, dy = card.dy;
      g.save();
      g.shadowColor = 'rgba(0,0,0,0.5)';
      g.shadowBlur = 34; g.shadowOffsetY = 16;
      roundRectPath(g, dx, dy, dw, dh, 26);
      g.fillStyle = '#fffdf8'; g.fill();
      g.shadowColor = 'transparent';
      g.save();
      roundRectPath(g, dx, dy, dw, dh, 26); g.clip();
      g.imageSmoothingQuality = 'high';
      g.drawImage(A, dx, dy, dw, dh);
      g.restore();
      g.lineWidth = 2.5; g.strokeStyle = accent;
      roundRectPath(g, dx + 1.25, dy + 1.25, dw - 2.5, dh - 2.5, 25); g.stroke();
      g.restore();
      // 队名贴纸 pill（盖章入场，微旋）
      const hAt = payload.side === 'L' ? 0.35 : 0.49;
      if (t >= hAt) {
        const { k, rot } = stampPose(t - hAt, payload.side === 'L' ? -0.035 : 0.035);
        g.save();
        g.translate(dx + dw / 2, dy - 88);
        drawStickerPill(header, accent, rot, k, clamp01((t - hAt) / 0.05));
        g.restore();
      }
      // 进度条（FIX3：入卡 overlay——内缩 30px、贴卡底缘 36px、同宽 445；track 换卡上可读的深色）
      const placed = payload.items.filter((it) => t >= it.start + it.dur).length;
      const bh = 14, barW = payload.cardW - 60;
      const bx = dx + 30, by = dy + dh - 36;
      // 满格语义：投票出现时 0.35s 排水回零（条形完成态不再悬置在 CTA 区里）
      const shown = t < payload.voteAt ? placed : placed * (1 - clamp01((t - payload.voteAt) / 0.35));
      g.save();
      roundRectPath(g, bx, by, barW, bh, bh / 2);
      g.fillStyle = 'rgba(60,45,25,0.16)'; g.fill();
      const fillW = Math.max(0, barW * (shown / payload.items.length));
      if (fillW > 0) {
        roundRectPath(g, bx, by, fillW, bh, bh / 2);
        g.fillStyle = accent; g.fill();
      }
      g.lineWidth = 1.5; g.strokeStyle = 'rgba(60,45,25,0.30)'; g.stroke();
      g.restore();
    }

    function drawShared(g, t) {
      // 分隔线（FIX3：止于卡片下缘 1057——不再穿过问句区）
      g.save();
      g.strokeStyle = 'rgba(255,255,255,0.16)'; g.lineWidth = 3;
      g.beginPath(); g.moveTo(540, 560); g.lineTo(540, payload.cardL.dy + payload.cardL.dh); g.stroke();
      g.restore();
      // 开场字幕：09 editorial_minimal（FIX3 P1：白字 + 深描边（旧为白字低对比近隐形），
      // 淡入压至 0.3s）
      const capA = clamp01((t - 0.08) / 0.3) * clamp01((1.6 - t) / 0.4);
      if (capA > 0.01) {
        strokeTextMain('two rooms enter.', 540, 300, '600 50px "Nunito Variable"', '#fffdf8', 6, capA);
      }
      // 投票区（v4 安全区 y1080-1246）：hormozi 提问 + 两枚 TEAM 盖章 badge
      if (t >= payload.voteAt) {
        const lt = t - payload.voteAt;
        // 02 hormozi_keyword：TEAM GINGER or TEAM DINO?（队名各自队色，逐词盖章弹入）
        drawWordLine('TEAM GINGER or TEAM DINO?', 540, 1100, '800 42px "Baloo 2 Variable"',
          (i) => (i === 1 ? '#ffb59a' : i === 4 ? '#b9d8b0' : '#ffffff'), 8,
          clamp01(lt / 0.05),
          (i) => { const p = clamp01((lt - i * 0.09) / 0.18); return p === 0 ? 0 : 0.86 + 0.14 * easeOutBack(p); }, 1);
        // 两枚 TEAM 盖章 pill（错拍盖章；FIX3 P2：stagger 与队名 pill 同节奏 0.14s）
        const badges = [
          { x: 274, text: 'TEAM GINGER', bg: '#ffb59a', at: payload.voteAt + 0.12, rot: -0.05 },
          { x: 785, text: 'TEAM DINO', bg: '#b9d8b0', at: payload.voteAt + 0.26, rot: 0.05 },
        ];
        for (const b of badges) {
          if (t < b.at) continue;
          const blt = t - b.at;
          const { k, rot } = stampPose(blt, b.rot);
          g.save();
          g.translate(b.x, 1216);
          drawStickerPill(b.text, b.bg, rot, k, clamp01(blt / 0.05));
          g.restore();
        }
      }
    }

    // 覆盖层（VS 徽章盖章 / 白闪 / 冲击环 / 尾部淡出）——两页都画
    function drawOverlays(g, t) {
      let sx = 0, sy = 0;
      if (t >= payload.timeAt && t < payload.timeAt + 0.3) {
        const dt = t - payload.timeAt;
        sx = 8 * Math.exp(-11 * dt) * Math.sin(2 * Math.PI * 24 * dt);
        sy = 6 * Math.exp(-11 * dt) * Math.cos(2 * Math.PI * 19 * dt);
      }
      g.save();
      g.translate(sx, sy);
      if (t >= payload.timeAt) {
        const dt = t - payload.timeAt;
        let k, rot;
        if (dt < 0.13) {
          const p = clamp01(dt / 0.13);
          k = 2.3 - (2.3 - 0.94) * easeOutCubic(p);
          rot = -7 * (1 - p);
        } else {
          const p = clamp01((dt - 0.13) / 0.22);
          k = 0.94 + 0.06 * easeOutBack(p);
          rot = 0;
        }
        const pulse = 1 + 0.03 * Math.sin((t - payload.timeAt) * 6);
        g.save();
        g.translate(540, 930); g.scale(k * pulse, k * pulse);
        g.rotate((rot * Math.PI) / 180);
        g.globalAlpha = clamp01(dt / 0.05);
        g.beginPath(); g.arc(0, 0, 70, 0, Math.PI * 2);
        g.fillStyle = '#12172a'; g.fill();
        g.lineWidth = 6; g.strokeStyle = '#ffd66a'; g.stroke();
        g.font = '900 58px "Baloo 2 Variable"';
        g.fillStyle = '#ffd66a'; g.textAlign = 'center'; g.textBaseline = 'middle';
        g.fillText('VS', 0, 2);
        g.restore();
        if (dt < 0.32) {
          const rp = clamp01(dt / 0.32);
          g.save();
          g.globalAlpha = 0.5 * (1 - rp);
          g.beginPath(); g.arc(540, 930, 70 + 80 * easeOutCubic(rp), 0, Math.PI * 2);
          g.lineWidth = 5; g.strokeStyle = '#ffd66a'; g.stroke();
          g.restore();
        }
        if (dt < 0.14) {
          g.save(); g.globalAlpha = 0.6 * (1 - dt / 0.14);
          g.fillStyle = '#ffffff'; g.fillRect(-40, -40, 1160, 2000); g.restore();
        }
      }
      const gEnd = 1 - clamp01((payload.total - t) / payload.fadeOut);
      if (gEnd > 0) { g.fillStyle = `rgba(0,0,0,${gEnd})`; g.fillRect(-40, -40, 1160, 2000); }
      g.restore();
    }

    window.__renderFrame = (tt) => {
      t = tt;
      const items = payload.items.filter((it) => t >= it.start).map((it) => itemState(it, t));
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, 1080, 1920);
      if (payload.withBase) {
        bctx.fillStyle = '#12172a'; bctx.fillRect(0, 0, 1080, 1920);
        drawSide(bctx, payload.cardR, 'TEAM DINO', '#b9d8b0', t);
        drawShared(bctx, t);
        drawOverlays(bctx, t);
        return B.toDataURL('image/jpeg', 0.92);
      }
      // L：透明底，只画左半区 + 覆盖层（overlay 合成，盖在最终图最上）
      drawSide(bctx, payload.cardL, 'TEAM GINGER', '#ffb59a', t);
      drawOverlays(bctx, t);
      return B.toDataURL('image/png');
    };
    let t = 0;
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, count: payload.items.length };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 程序化音效（AUD2 修复轮：标准音效包规范） ==================== */
function buildWav() {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 60613;
  const noise = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x3fffffff - 1; };
  const addTone = (t0, dur, gain, fn) => {
    const s0 = Math.max(0, Math.floor(t0 * SR));
    const n = Math.min(Math.floor(dur * SR), N - s0);
    if (n <= 0) return;
    let phase = 0;
    for (let i = 0; i < n; i++) {
      const tt = i / SR;
      const [l, r] = fn(tt, () => { phase += (2 * Math.PI) / SR; return phase; });
      L[s0 + i] += l * gain; Rch[s0 + i] += r * gain;
    }
  };
  // ⓪ 开场铺垫（AUD2 死气修复 0-1.04s：room tone + 两记标准 whoosh，预告建造开始）
  {
    let lpA = 0, lpB = 0;
    addTone(0.05, 1.25, 0.025, (tt) => {
      lpA += 0.045 * (noise() - lpA);
      lpB += 0.045 * (noise() - lpB);
      const env = Math.min(1, tt / 0.3) * Math.min(1, (1.25 - tt) / 0.35);
      return [lpA * 2.4 * env, lpB * 2.4 * env];
    });
    const whoosh = (t0, pan) => {
      let lpw = 0;
      const gl = Math.sqrt(1 - pan), gr = Math.sqrt(1 + pan);
      addTone(t0, 0.3, 0.1, (tt) => {
        const q = Math.min(1, tt / 0.3);
        const env = Math.pow(Math.sin(Math.PI * q), 1.5);
        const fc = 380 + 1400 * Math.sin(Math.PI * q);
        const a = 1 - Math.exp((-2 * Math.PI * fc) / SR);
        lpw += a * (noise() - lpw);
        return [lpw * env * gl, lpw * env * gr];
      });
    };
    whoosh(0.35, -0.2);
    whoosh(0.7, 0.2);
  }
  // ① 落件 pop（AUD2 标准音色）：五声半音域 f0=300*2^(st/12)（%5 + 八度 %2 循环重置）、
  // 相位累积、恒功率声像 gl=g*sqrt(1-pan)/gr=g*sqrt(1+pan)、attack 3ms/decay 24/dur 0.16s、
  // 泛音 0.15、低通 click ≤0.5、thump 92→50Hz gain 0.15 dur 0.09s、gain 0.30
  const PENT = [0, 3, 5, 7, 10];
  const pop = (t0, f0, gain, pan) => {
    let ph = 0, lpL = 0, lpR = 0, tph = 0;
    const gl = Math.sqrt(1 - pan), gr = Math.sqrt(1 + pan);
    addTone(t0, 0.16, gain, (tt) => {
      const env = Math.exp(-tt * 24) * Math.min(1, tt / 0.003);
      const f = f0 * (1 + 0.25 * Math.exp(-tt * 30));
      ph += (2 * Math.PI * f) / SR;
      lpL += 0.12 * (noise() - lpL);
      lpR += 0.12 * (noise() - lpR);
      const sL = Math.sin(ph) + 0.15 * Math.sin(2 * ph) + lpL * Math.exp(-tt * 55) * Math.min(1, tt / 0.001) * 0.4;
      const sR = Math.sin(ph) + 0.15 * Math.sin(2 * ph) + lpR * Math.exp(-tt * 55) * Math.min(1, tt / 0.001) * 0.4;
      return [sL * env * gl, sR * env * gr];
    });
    addTone(t0, 0.09, gain * 0.5, (tt) => {
      const env = Math.exp(-tt * 30) * Math.min(1, tt / 0.003);
      const f = 92 - 42 * (tt / 0.09);
      tph += (2 * Math.PI * f) / SR;
      const s = Math.sin(tph) * env;
      return [s * gl, s * gr];
    });
  };
  GINGER.items.forEach((it, i) => {
    const t0 = it.start + DUR;
    const f0 = 300 * Math.pow(2, (PENT[i % 5] + 12 * (Math.floor(i / 5) % 2)) / 12);
    pop(t0, f0, 0.30, -0.65);
  });
  DINO.items.forEach((it, i) => {
    const t0 = it.start + DUR;
    const f0 = 300 * Math.pow(2, (PENT[i % 5] + 12 * (Math.floor(i / 5) % 2)) / 12);
    pop(t0, f0, 0.30, 0.65);
  });
  // ② TIME 撞击
  addTone(TIME_AT, 0.35, 0.5, (tt) => {
    const env = Math.exp(-tt * 9) * Math.min(1, tt / 0.002);
    const s = Math.sin(2 * Math.PI * (95 - 30 * tt / 0.35) * tt) * env;
    return [s, s];
  });
  addTone(TIME_AT, 0.12, 0.3, (tt) => {
    const env = Math.exp(-tt * 30);
    return [noise() * env, noise() * env]; // crash 独立双噪声（宽声像 + 立体声去相关）
  });
  addTone(TIME_AT + 0.03, 0.7, 0.3, (tt) => { const env = Math.exp(-tt * 5) * Math.min(1, tt / 0.004); return [Math.sin(2 * Math.PI * 1318.5 * tt) * env, Math.sin(2 * Math.PI * 1318.5 * tt) * env]; });
  // ③ 盖章 thump
  addTone(TIME_AT + 0.1, 0.22, 0.4, (tt) => {
    const env = Math.exp(-tt * 22) * Math.min(1, tt / 0.003);
    const s = Math.sin(2 * Math.PI * (92 - 26 * tt / 0.22) * tt) * env;
    return [s, s];
  });
  addTone(TIME_AT + 0.1, 0.08, 0.22, (tt) => {
    const env = Math.exp(-tt * 55) * Math.min(1, tt / 0.001);
    return [noise() * env, noise() * env]; // 独立双噪声
  });
  // ④ 投票交替和弦
  for (let k = 0; k < 3; k++) {
    const t0 = VOTE_AT + k * 0.5;
    addTone(t0, 0.42, 0.22, (tt) => {
      const env = Math.min(1, tt / 0.01) * Math.exp(-tt * 6);
      const s = Math.sin(2 * Math.PI * 523.25 * tt) + Math.sin(2 * Math.PI * 659.25 * tt) * 0.8 + Math.sin(2 * Math.PI * 783.99 * tt) * 0.6;
      return [s * env * 0.6, s * env * 0.2];
    });
    addTone(t0 + 0.25, 0.42, 0.22, (tt) => {
      const env = Math.min(1, tt / 0.01) * Math.exp(-tt * 6);
      const s = Math.sin(2 * Math.PI * 440 * tt) + Math.sin(2 * Math.PI * 554.37 * tt) * 0.8 + Math.sin(2 * Math.PI * 659.25 * tt) * 0.6;
      return [s * env * 0.2, s * env * 0.6];
    });
  }
  // ⑤ 中段建造 ambience（AUD2 死气修复 3.54-6.0s，画面在演、声音全无）：延续落件节奏的轻 pop
  // （五声低八度、恒功率 pan 交替、落在 1.04+0.34k 的 L 声部格点上）+ 标准 pad（C3/G3/C4
  // ±0.7Hz 双振、LFO 0.11Hz ±30%、attack 1.6s、单音 0.0075）+ room tone（白噪 lp0.045 ×2.4）
  {
    for (let k = 0; k < 7; k++) {
      const t0 = 3.76 + 0.34 * k;
      const f0 = 150 * Math.pow(2, PENT[k % 5] / 12);
      pop(t0, f0, 0.13, k % 2 ? 0.55 : -0.55);
    }
  }
  {
    const P0 = 3.5, P1 = 6.0;
    [130.81, 196.0, 261.63].forEach((f, k) => {
      let pa = 0, pb = 0;
      const pan = k % 2 ? 0.3 : -0.3;
      const gl = Math.sqrt(1 - pan), gr = Math.sqrt(1 + pan);
      addTone(P0, P1 - P0, 0.0075, (tt) => {
        const env = Math.min(1, tt / 1.6) * Math.min(1, (P1 - P0 - tt) / 0.25);
        const lfo = 1 + 0.3 * Math.sin(2 * Math.PI * 0.11 * tt + k * 2.1);
        pa += (2 * Math.PI * (f - 0.7)) / SR;
        pb += (2 * Math.PI * (f + 0.7)) / SR;
        const v = (Math.sin(pa) + Math.sin(pb)) * 0.5 * lfo * env;
        return [v * gl, v * gr];
      });
    });
    let lpL = 0, lpR = 0;
    addTone(P0, P1 - P0, 0.028, (tt) => {
      lpL += 0.045 * (noise() - lpL);
      lpR += 0.045 * (noise() - lpR);
      const env = Math.min(1, tt / 0.5) * Math.min(1, (P1 - P0 - tt) / 0.25);
      return [lpL * 2.4 * env, lpR * 2.4 * env];
    });
  }
  // ⑥ 投票段（AUD2 死气修复 8.02-10.6s）：投票 chips 弹入声（五声、恒功率交替 pan）+
  // C 大调余韵和弦（C4/E4/G4 慢衰减）+ 轻 crowd 感白噪（lp0.045、呼吸 LFO 0.4Hz）
  {
    for (let k = 0; k < 6; k++) {
      const t0 = 8.15 + 0.3 * k;
      const f0 = 300 * Math.pow(2, (PENT[k % 5] + 12 * (Math.floor(k / 5) % 2)) / 12);
      pop(t0, f0, 0.16, k % 2 ? 0.65 : -0.65);
    }
  }
  {
    [261.63, 329.63, 392.0].forEach((f, k) => {
      let ph = 0;
      addTone(8.15, 2.3, 0.10, (tt) => {
        const env = Math.min(1, tt / 0.25) * Math.exp(-tt * 1.1);
        ph += (2 * Math.PI * f) / SR;
        const v = Math.sin(ph) * env;
        return [v * (k % 2 ? 0.9 : 1), v * (k % 2 ? 1 : 0.9)];
      });
    });
  }
  {
    let lpcL = 0, lpcR = 0;
    addTone(8.0, 2.55, 0.09, (tt) => {
      lpcL += 0.045 * (noise() - lpcL);
      lpcR += 0.045 * (noise() - lpcR);
      const env = Math.min(1, tt / 0.4) * Math.min(1, (2.55 - tt) / 0.5);
      const lfo = 1 + 0.4 * Math.sin(2 * Math.PI * 0.4 * tt);
      return [lpcL * 2.4 * env * lfo, lpcR * 2.4 * env * lfo];
    });
  }
  // master：软限幅 + 峰值归一化 + 尾部淡出
  const fade = Math.floor(0.6 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i]) * g; Rch[i] = Math.tanh(Rch[i]) * g;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const norm = peak > 0 ? 0.63 / peak : 1;
  for (let i = 0; i < N; i++) { L[i] *= norm; Rch[i] *= norm; }
  const bytesPerSample = 2;
  const dataSize = N * 2 * bytesPerSample;
  const buf = Buffer.alloc(44 + dataSize);
  buf.write('RIFF', 0); buf.writeUInt32LE(36 + dataSize, 4); buf.write('WAVE', 8);
  buf.write('fmt ', 12); buf.writeUInt32LE(16, 16); buf.writeUInt16LE(1, 20); buf.writeUInt16LE(2, 22);
  buf.writeUInt32LE(SR, 24); buf.writeUInt32LE(SR * 2 * bytesPerSample, 28);
  buf.writeUInt16LE(2 * bytesPerSample, 32); buf.writeUInt16LE(16, 34);
  buf.write('data', 36); buf.writeUInt32LE(dataSize, 40);
  for (let i = 0; i < N; i++) {
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(L[i] * 32767))), 44 + i * 4);
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(Rch[i] * 32767))), 44 + i * 4 + 2); // AUD2 修复：误写 L[i] → Rch[i]（单声道 bug）
  }
  return buf;
}

/* ==================== 进程基建 ==================== */
function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  if (r.status !== 0 && !r.stdout) return;
  const pids = new Set();
  for (const line of r.stdout.split('\n')) {
    if (!new RegExp(':' + VITE_PORT + '\\s').test(line) || !line.includes('LISTENING')) continue;
    const pid = line.trim().split(/\s+/).pop();
    if (pid && pid !== '0' && pid !== '4') pids.add(pid);
  }
  for (const pid of pids) {
    console.log(`[prep] 端口 ${VITE_PORT} 被 PID ${pid} 占用，taskkill /T /F`);
    spawnSync('taskkill', ['/PID', pid, '/T', '/F'], { encoding: 'utf8' });
  }
}

function startVite() {
  const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
    cwd: EDITOR_DIR,
    shell: true,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  return new Promise((resolve, reject) => {
    let out = '';
    let err = '';
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\nstdout:\n${out}\nstderr:\n${err}`)), 90_000);
    child.stdout.on('data', (c) => {
      out += c;
      if (/Local:\s/.test(out) || /ready in/.test(out)) {
        clearTimeout(timer);
        resolve(child);
      }
    });
    child.stderr.on('data', (c) => { err += c; });
    child.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`vite 提前退出（code=${code}）\nstdout:\n${out}`));
    });
  });
}

function killTree(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill('SIGKILL');
}

function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  if (!existsSync(base)) throw new Error(`未找到 Chromium 缓存目录：${base}`);
  const dirs = readdirSync(base)
    .filter((d) => /^chromium-\d+$/.test(d))
    .sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) {
    for (const sub of ['chrome-win64', 'chrome-win']) {
      const exe = path.join(base, d, sub, 'chrome.exe');
      if (existsSync(exe)) return exe;
    }
  }
  throw new Error('ms-playwright 下无可用 chrome.exe');
}

function runFfmpeg(args) {
  const r = spawnSync('ffmpeg', args, { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  if (r.status !== 0) throw new Error(`ffmpeg 失败：${(r.stderr || '').slice(-1500)}`);
  return r;
}

function audioLevel(mp4) {
  const r = spawnSync('ffmpeg', ['-y', '-loglevel', 'info', '-i', mp4, '-af', 'volumedetect', '-f', 'null', '-'], { encoding: 'utf8', windowsHide: true, maxBuffer: 16 * 1024 * 1024 });
  const m = (r.stderr || '').match(/max_volume:\s*(-?[\d.]+)\s*dB/);
  return m ? Number(m[1]) : null;
}

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(FRAME_L, { recursive: true, force: true });
  rmSync(FRAME_R, { recursive: true, force: true });
  mkdirSync(FRAME_L, { recursive: true });
  mkdirSync(FRAME_R, { recursive: true });
  const t0 = Date.now();
  freePort();
  console.log(`[prep] 启动 vite (port ${VITE_PORT})…`);
  const vite = await startVite();
  let browser;
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const pageL = await ctx.newPage();
    const pageR = await ctx.newPage();
    const jsErrors = [];
    const wire = (page, tag) => {
      page.on('pageerror', (e) => jsErrors.push(`[${tag}] pageerror: ${e.message}`));
      page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`[${tag}] console: ${m.text()}`); });
    };
    wire(pageL, 'L'); wire(pageR, 'R');
    await Promise.all([
      pageL.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 }),
      pageR.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 }),
    ]);
    console.log('[init] 注入两页渲染器…');
    const [initL, initR] = await Promise.all([
      pageL.evaluate(vsPageInit, PAYLOAD_L),
      pageR.evaluate(vsPageInit, PAYLOAD_R),
    ]);
    if (!initL.ok) throw new Error(`L 初始化失败：\n${initL.error}`);
    if (!initR.ok) throw new Error(`R 初始化失败：\n${initR.error}`);
    console.log(`[init] ok：L ${initL.canvas.w}×${initL.canvas.h}×${initL.count} 件 / R ${initR.canvas.w}×${initR.canvas.h}×${initR.count} 件，片长 ${TOTAL.toFixed(2)}s @${FPS}fps`);

    const nFrames = Math.round(TOTAL * FPS);
    console.log(`[render] 逐帧渲染 ${nFrames} 帧 ×2 页…`);
    for (let f = 0; f < nFrames; f++) {
      const t = f / FPS;
      const [urlL, urlR] = await Promise.all([
        pageL.evaluate((tt) => window.__renderFrame(tt), t),
        pageR.evaluate((tt) => window.__renderFrame(tt), t),
      ]);
      if (typeof urlL !== 'string' || !urlL.startsWith('data:image/png')) throw new Error(`L 第 ${f} 帧异常：${String(urlL).slice(0, 60)}`);
      if (typeof urlR !== 'string' || !urlR.startsWith('data:image/jpeg')) throw new Error(`R 第 ${f} 帧异常：${String(urlR).slice(0, 60)}`);
      writeFileSync(path.join(FRAME_L, `frame_${String(f + 1).padStart(5, '0')}.png`), Buffer.from(urlL.split(',')[1], 'base64'));
      writeFileSync(path.join(FRAME_R, `frame_${String(f + 1).padStart(5, '0')}.jpg`), Buffer.from(urlR.split(',')[1], 'base64'));
      if ((f + 1) % 40 === 0) console.log(`  … ${f + 1}/${nFrames}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    }
    const errs = jsErrors.filter((e) => !/favicon/i.test(e));
    if (errs.length > 0) console.log(`[warn] 渲染期 console/pageerror ×${errs.length}（首条：${errs[0]}）`);

    console.log('[audio] 合成音效 WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio-v4.wav'), buildWav());

    console.log('[encode] ffmpeg overlay 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'versus-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_R, 'frame_%05d.jpg'),
      '-framerate', String(FPS), '-i', path.join(FRAME_L, 'frame_%05d.png'),
      '-i', path.join(OUT_DIR, 'audio-v4.wav'),
      '-filter_complex', '[0][1]overlay=0:0[v]',
      '-map', '[v]', '-map', '2:a',
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    for (const [sec, name] of [[0.5, 'probe-v4-0-introcap'], [3.0, 'probe-v4-1-build'], [6.14, 'probe-v4-2-stamp'], [7.4, 'probe-v4-3-badges'], [9.7, 'probe-v4-4-final']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 放大裁剪：投票区带（QA y1080-1246 排布与 x<900 钳位）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '9.7', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=1080:230:0:1040,scale=1512:322:flags=neighbor', path.join(OUT_DIR, 'qa-v4-vote-band.png')]);
    // FIX3 放大裁剪：开场字幕可读性 + 进度条入卡 overlay 对位
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '0.5', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=700:170:190:215,scale=1400:340:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-introcap.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=1080:520:0:560,scale=1296:624:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-bars.png')]);
    // hero 帧：终局投票画面（最抓眼的一帧）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '9.7', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'versus-v4-hero.png')]);
    const lvl = audioLevel(outMp4);
    const sz = statSync(outMp4).size;
    console.log(`\n[done] ${outMp4}（${(sz / 1024 / 1024).toFixed(2)} MB，${TOTAL.toFixed(1)}s，${nFrames} 帧，全程 ${((Date.now() - t0) / 1000).toFixed(0)}s，音量峰值 ${lvl} dB）`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
