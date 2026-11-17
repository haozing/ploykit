#!/usr/bin/env node
/**
 * video-versus.mjs —— TikTok 概念片⑤「Two Rooms Enter」gingerbread vs dino v2。
 *
 * v2 相对 v1 的改动（第二轮优化，双页渲染架构保留——它是对的，只修内容质量）：
 * ① 摆位手工重建（贴纸 pack 30 张缩略网格目检后重排）：
 *    - ginger 右墙原本近乎空墙（只有短柜 waffle chest）→ 换高身展示柜 piece-10、
 *      地毯 cookie platter 换巧克力棋盘格 27、右墙加姜饼窗 16（face B）、
 *      地板三件重新分布（姜饼人从贴边 732,688 挪到 (758,598)、薄荷凳右移）；
 *    - dino 地板三件原本一字排开等 y → 错落深度 (400,600)/(585,680)/(745,588)，
 *      墙饰 15 吊铃换成 18 恐龙拱窗（face B），与 ginger 两侧窗对窗构图对称；
 * ② 两侧进度条（落位件数填充，两侧同一固定 y 对齐）替换原计数 pill；
 * ③ VS 徽章升级：白闪 + 盖章弹跳（2.3→0.94→1.0 + 旋转回正）+ 冲击环 + 短震屏；
 * ④ 投票区加字幕 "vote in the comments"；
 * ⑤ 音频 256k（本机原生 AAC 在 160k 下对宽带+低频内容会塌 23dB——实测，见 disaster v2 注），
 *    TIME 撞击加盖章 thump。
 *
 * 分屏实现：渲染器壳/贴纸注册表是模块级全局，两个主题的贴纸 id 都叫 piece-NN、
 * setRoomShell 单槽——用**两个独立浏览器页面**（各自模块实例互不可见）分别渲染
 * 左（gingerbread，PNG 带透明右半）与右（dino，JPEG 全帧含共享层），ffmpeg overlay 合成。
 *
 * 用法：node web/scripts/video-versus.mjs（串行使用 vite :5205）
 * 产物：.runtime/videos/versus/versus-v2.mp4（+ framesL/framesR/、probe-*.png、audio.wav、hero 帧）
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
const FRAME_L = path.join(OUT_DIR, 'framesL');
const FRAME_R = path.join(OUT_DIR, 'framesR');
const VITE_PORT = 5205; // 本 agent 专用端口（spawn 字符串里同值，两处一起改）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 时间轴与装配表 ==================== */
const FPS = 20;
const PAIR_START = 0.8; // 第一对入场
const PAIR_STAGGER = 0.34; // 每对间隔（L 先 R 后 0.14s）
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
  // 贴纸 id 重映射 piece-NN → prefix+NN（两主题 id 同名，注册表按 id 索引会冲突）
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

// —— gingerbread 15 件（v2 摆位：左右墙均衡，右墙由展示柜+窗撑起视觉重量）——
const GINGER = buildSide('room_shell_gingerbread', 'g', [
  { kind: 'rug', piece: '25', u: 0.15, v: 0.54, w: 0.28, h: 0.24 }, // 甘草糖螺旋圆毯
  { kind: 'rug', piece: '26', u: 0.4, v: 0.38, w: 0.3, h: 0.26 }, // 薄荷星纹圆毯
  { kind: 'rug', piece: '27', u: 0.66, v: 0.58, w: 0.26, h: 0.2 }, // 巧克力棋盘方毯（换掉曲奇拼盘 30）
  { kind: 'bb', piece: '01', wall: 'L', t: 0.1, wPx: 150, yaw: 8 }, // 姜饼高柜
  { kind: 'bb', piece: '02', wall: 'L', t: 0.4, wPx: 150, yaw: 6 }, // 砖炉
  { kind: 'bb', piece: '05', wall: 'L', t: 0.68, wPx: 140, yaw: -6 }, // 巧克力矮柜
  { kind: 'bb', piece: '03', wall: 'L', t: 0.9, wPx: 140, yaw: 10 }, // 棉花糖长椅（背角）
  { kind: 'bb', piece: '10', wall: 'R', t: 0.14, wPx: 135, yaw: -8, flip: true }, // 姜饼展示高柜（v1 是矮华夫柜）
  { kind: 'bb', piece: '08', wall: 'R', t: 0.44, wPx: 145, yaw: -6, flip: true }, // 姜饼书桌
  { kind: 'bb', piece: '11', wall: 'R', t: 0.72, wPx: 130, yaw: 8, flip: true }, // 椒盐卷饼椅
  { kind: 'bb', piece: '21', x: 430, y: 700, wPx: 80, yaw: 6 }, // 热可可锅
  { kind: 'bb', piece: '12', x: 620, y: 688, wPx: 110, yaw: -5 }, // 薄荷糖凳
  { kind: 'bb', piece: '19', x: 758, y: 598, wPx: 80, rot: 4 }, // 姜饼人（v1 贴地边 732,688）
  { kind: 'wall', piece: '13', face: 'A', u: 0.42, v: 0.55, w: 0.15, h: 0.19 }, // 拐杖糖镜（左墙）
  { kind: 'wall', piece: '16', face: 'B', u: 0.3, v: 0.44, w: 0.16, h: 0.21 }, // 姜饼雪夜窗（右墙，v1 是花环 17）
]);

// —— dino 15 件（v2 摆位：地板错落 + 窗对窗对称）——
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
  { kind: 'bb', piece: '19', x: 400, y: 600, wPx: 95, yaw: 6 }, // 雷龙玩偶（v1 382,630）
  { kind: 'bb', piece: '12', x: 585, y: 680, wPx: 100, yaw: -5 }, // 恐龙脚脚凳（v1 562,668）
  { kind: 'bb', piece: '20', x: 745, y: 588, wPx: 80, yaw: 5 }, // 破壳蛋灯（v1 贴地边 732,635）
  { kind: 'wall', piece: '13', face: 'A', u: 0.4, v: 0.52, w: 0.15, h: 0.19 }, // 恐龙画（左墙）
  { kind: 'wall', piece: '17', face: 'B', u: 0.34, v: 0.36, w: 0.15, h: 0.13 }, // 蛋架墙搁板（右墙净空区；18 拱窗/过高位置都会叠壁画恐龙，弃用）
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

    // 单侧卡片 + 队名 + 进度条（两侧固定同一 y，落位件数填充）
    function drawSide(g, card, header, accent) {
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
      // 队名
      g.save();
      g.font = '800 44px system-ui, sans-serif';
      const m = g.measureText(header);
      const hw = m.width + 44, hh = 66;
      roundRectPath(g, dx + dw / 2 - hw / 2, dy - 88, hw, hh, 20);
      g.fillStyle = accent; g.fill();
      g.fillStyle = '#1c1408';
      g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(header, dx + dw / 2, dy - 88 + hh / 2 + 1);
      g.restore();
      // 进度条（两侧固定 y=1120，与卡片底距一致）
      const placed = payload.items.filter((it) => t >= it.start + it.dur).length;
      const by = 1120, bh = 15, bx = dx + 6, bw = dw - 12;
      g.save();
      roundRectPath(g, bx, by, bw, bh, bh / 2);
      g.fillStyle = 'rgba(255,255,255,0.13)'; g.fill();
      const fillW = Math.max(bh, bw * (placed / payload.items.length));
      if (placed > 0) {
        roundRectPath(g, bx, by, fillW, bh, bh / 2);
        g.fillStyle = accent; g.fill();
      }
      g.lineWidth = 1.5; g.strokeStyle = 'rgba(255,255,255,0.25)'; g.stroke();
      g.font = '700 30px Consolas, monospace';
      g.fillStyle = 'rgba(255,246,230,0.92)';
      g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(placed + ' / ' + payload.items.length, dx + dw / 2, by + bh + 26);
      g.restore();
    }

    function drawShared(g, t) {
      // 分隔线
      g.save();
      g.strokeStyle = 'rgba(255,255,255,0.16)'; g.lineWidth = 3;
      g.beginPath(); g.moveTo(540, 560); g.lineTo(540, 1290); g.stroke();
      g.restore();
      // 开场字幕
      const capA = clamp01((t - 0.12) / 0.35) * clamp01((1.6 - t) / 0.4);
      if (capA > 0.01) {
        g.save(); g.globalAlpha = capA;
        g.font = '600 52px system-ui, sans-serif';
        const m = g.measureText('two rooms enter.');
        const w = m.width + 60, h = 84;
        roundRectPath(g, 540 - w / 2, 300 - h / 2, w, h, h / 2);
        g.fillStyle = 'rgba(255,253,248,0.94)'; g.fill();
        g.fillStyle = '#4a3f2f'; g.textAlign = 'center'; g.textBaseline = 'middle';
        g.fillText('two rooms enter.', 540, 302);
        g.restore();
      }
      // 投票字幕 + 两票 pill + "vote in the comments"
      if (t >= payload.voteAt) {
        const p = clamp01((t - payload.voteAt) / 0.3);
        const k = 0.7 + 0.3 * easeOutBack(p);
        g.save();
        g.translate(540, 1408); g.scale(k, k);
        g.globalAlpha = p;
        g.font = '800 62px system-ui, sans-serif';
        g.textAlign = 'center'; g.textBaseline = 'middle';
        g.strokeStyle = 'rgba(10,8,4,0.85)'; g.lineWidth = 10;
        g.strokeText('TEAM GINGER or TEAM DINO?', 0, 0);
        g.fillStyle = '#fff6e6';
        g.fillText('TEAM GINGER or TEAM DINO?', 0, 0);
        g.restore();
        const pills = [
          { x: 274, text: 'PICK GINGER', bg: '#ffb59a', ph: 0 },
          { x: 806, text: 'PICK DINO', bg: '#b9d8b0', ph: Math.PI },
        ];
        for (const pl of pills) {
          const pu = 1 + 0.05 * Math.sin((t - payload.voteAt) * 5 + pl.ph);
          g.save();
          g.translate(pl.x, 1548); g.scale(pu, pu);
          g.font = '800 40px system-ui, sans-serif';
          const m = g.measureText(pl.text);
          const w = m.width + 52, h = 76;
          roundRectPath(g, -w / 2, -h / 2, w, h, h / 2);
          g.fillStyle = pl.bg; g.fill();
          g.lineWidth = 3; g.strokeStyle = 'rgba(30,20,10,0.5)'; g.stroke();
          g.fillStyle = '#1c1408'; g.textAlign = 'center'; g.textBaseline = 'middle';
          g.fillText(pl.text, 0, 2);
          g.restore();
        }
        // vote in the comments（小字，呼吸提示）
        const va = p * (0.75 + 0.25 * Math.sin((t - payload.voteAt) * 2.6));
        g.save();
        g.globalAlpha = va;
        g.font = '600 34px system-ui, sans-serif';
        g.textAlign = 'center'; g.textBaseline = 'middle';
        g.fillStyle = '#f5e9d3';
        g.fillText('vote in the comments', 540, 1662);
        g.restore();
      }
    }

    // 覆盖层（VS 徽章盖章 / 白闪 / 冲击环 / 尾部淡出）——两页都画，保证盖过各自半区最后一张图
    function drawOverlays(g, t) {
      // 震屏（VS 撞击后 0.25s 衰减）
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
        // 盖章弹跳：2.3 → 0.94（0.13s 重击）→ 弹回 1.0（0.22s）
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
        g.font = '900 58px system-ui, sans-serif';
        g.fillStyle = '#ffd66a'; g.textAlign = 'center'; g.textBaseline = 'middle';
        g.fillText('VS', 0, 2);
        g.restore();
        // 冲击环
        if (dt < 0.32) {
          const rp = clamp01(dt / 0.32);
          g.save();
          g.globalAlpha = 0.5 * (1 - rp);
          g.beginPath(); g.arc(540, 930, 70 + 80 * easeOutCubic(rp), 0, Math.PI * 2);
          g.lineWidth = 5; g.strokeStyle = '#ffd66a'; g.stroke();
          g.restore();
        }
        // 白闪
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
        drawSide(bctx, payload.cardR, 'TEAM DINO', '#b9d8b0');
        drawShared(bctx, t);
        drawOverlays(bctx, t);
        return B.toDataURL('image/jpeg', 0.92);
      }
      // L：透明底，只画左半区 + 覆盖层（overlay 合成，盖在最终图最上）
      drawSide(bctx, payload.cardL, 'TEAM GINGER', '#ffb59a');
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

/* ==================== 程序化音效：交替 pop + TIME 撞击盖章 + 双队和弦 ==================== */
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
  // ① 落件 pop：左右交替声像、音高按对上行
  GINGER.items.forEach((it, i) => {
    const t0 = it.start + DUR;
    const f0 = 470 + (420 * i) / 14;
    addTone(t0, 0.12, 0.3, (tt) => {
      const env = Math.exp(-tt * 26) * Math.min(1, tt / 0.002);
      const f = f0 + 160 * Math.exp(-tt * 12);
      const s = Math.sin(2 * Math.PI * f * tt) * env + noise() * env * Math.exp(-tt * 50) * 0.6;
      return [s * 1.25, s * 0.75];
    });
  });
  DINO.items.forEach((it, i) => {
    const t0 = it.start + DUR;
    const f0 = 500 + (430 * i) / 14;
    addTone(t0, 0.12, 0.3, (tt) => {
      const env = Math.exp(-tt * 26) * Math.min(1, tt / 0.002);
      const f = f0 + 160 * Math.exp(-tt * 12);
      const s = Math.sin(2 * Math.PI * f * tt) * env + noise() * env * Math.exp(-tt * 50) * 0.6;
      return [s * 0.75, s * 1.25];
    });
  });
  // ② TIME 撞击：低频 thud + 噪声拍 + 高 ding
  addTone(TIME_AT, 0.35, 0.5, (tt) => {
    const env = Math.exp(-tt * 9) * Math.min(1, tt / 0.002);
    const s = Math.sin(2 * Math.PI * (95 - 30 * tt / 0.35) * tt) * env;
    return [s, s];
  });
  addTone(TIME_AT, 0.12, 0.3, (tt) => { const env = Math.exp(-tt * 30); return [noise() * env, noise() * env]; });
  addTone(TIME_AT + 0.03, 0.7, 0.3, (tt) => { const env = Math.exp(-tt * 5) * Math.min(1, tt / 0.004); return [Math.sin(2 * Math.PI * 1318.5 * tt) * env, Math.sin(2 * Math.PI * 1318.5 * tt) * env]; });
  // ③ 盖章 thump（VS 徽章砸落瞬间，@TIME_AT+0.1）：90Hz + 噪声 slap
  addTone(TIME_AT + 0.1, 0.22, 0.4, (tt) => {
    const env = Math.exp(-tt * 22) * Math.min(1, tt / 0.003);
    const s = Math.sin(2 * Math.PI * (92 - 26 * tt / 0.22) * tt) * env;
    return [s, s];
  });
  addTone(TIME_AT + 0.1, 0.08, 0.22, (tt) => { const env = Math.exp(-tt * 55) * Math.min(1, tt / 0.001); return [noise() * env, noise() * env]; });
  // ④ 投票交替和弦：左 C 大调 / 右 A 大调，各三次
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
  // master：软限幅 + 峰值归一化 -4dB + 尾部淡出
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
    buf.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(Rch[i] * 32767))), 44 + i * 4 + 2);
  }
  return buf;
}

/* ==================== 进程基建（复用 print-walkthrough 模式） ==================== */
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
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());

    console.log('[encode] ffmpeg overlay 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'versus-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_R, 'frame_%05d.jpg'),
      '-framerate', String(FPS), '-i', path.join(FRAME_L, 'frame_%05d.png'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-filter_complex', '[0][1]overlay=0:0[v]',
      '-map', '[v]', '-map', '2:a',
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      // 256k：本机 ffmpeg 原生 AAC 在 160k 下对宽带+低频内容会塌 23dB（实测）
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    for (const [sec, name] of [[3.0, 'probe-1-build'], [6.14, 'probe-2-stamp'], [9.4, 'probe-3-vote']]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 双侧房间终态放大裁剪（摆位 QA 用）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.8', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=505:430:20:640,scale=758:645:flags=neighbor', path.join(OUT_DIR, 'zoom-ginger.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.8', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=505:400:555:640,scale=758:600:flags=neighbor', path.join(OUT_DIR, 'zoom-dino.png')]);
    // hero 帧：终局投票画面（最抓眼的一帧）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '9.4', '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'versus-v2-hero.png')]);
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
