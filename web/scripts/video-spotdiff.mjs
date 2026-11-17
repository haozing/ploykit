#!/usr/bin/env node
/**
 * video-spotdiff.mjs —— TikTok 概念片②「找茬 I Hid 5 Things」。
 *
 * 复用已验证 harness（video-sample.mjs 模式）：完整房间藏 5 处违和，难度阶梯 易→难：
 * ①衣柜 180° 倒置（一眼可见）②遮阳伞插在野餐桌上 ③柠檬树悬浮在地毯上方（脱离地板）
 * ④边桌缩到 0.42 倍缩在绿柜旁 ⑤椅子+小圆凳完全重叠同一着地点。
 * 分镜：开场字幕 + 10s 大数字倒计时（缓 drift）→ 每处 0.9s 揭晓 = zoom punch 推近该区域
 * （推近 0.28s / 停 0.34s / 拉回 0.28s，红圈椭圆 + 单条短文字随 punch 缩放）→ 结尾字幕。
 * 音效：tick + 最后 3 秒心跳加速 + time's up 闷响 + 每处 whoosh + found 双音 + 收尾和弦。
 * v2（第二轮优化）：难度重校准（45° 花盆旋转不可见→换悬浮）、zoom punch 揭晓、
 * 双文字压盖修复（单活跃文字）、found 计数放大右上、倒计时尾段心跳。
 *
 * 用法：node web/scripts/video-spotdiff.mjs（串行使用 vite :5204）
 * 产物：.runtime/videos/spotdiff/spotdiff-v2.mp4
 * 纪律：src/ 只读；不改现有样片文件；不 git commit。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // web/（vite 根）
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'spotdiff');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5202; // 本 agent 专用端口（spawn 字符串里同值，两处一起改）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

/* ==================== 时间轴与装配表 ==================== */
const FPS = 18;
const HUNT_START = 0.6;
const HUNT_LEN = 10.0; // "You have 10 seconds"
const HUNT_END = HUNT_START + HUNT_LEN; // 10.6
const REVEAL_DUR = 0.9;
// 难度阶梯 易→难：倒置（一眼）→ 伞插桌 → 悬浮 → 极小 → 同点重叠
const REVEALS = [
  { id: 'i03', text: 'upside down.' },
  { id: 'i20', text: 'on the table.' },
  { id: 'i23', text: 'it floats.' },
  { id: 'i07', text: 'so tiny.' },
  { id: 'i09', text: 'two in one.' },
].map((r, i) => ({ ...r, t: HUNT_END + REVEAL_DUR * i }));
const END_CAP_AT = HUNT_END + REVEAL_DUR * 5; // 15.1
const TOTAL = END_CAP_AT + 0.8; // 15.9s

/** 槽位装配表（30 件基准摆位——自 video-sample.mjs 目检调优版直接复用）。
 *  违和变换在页面侧按 anomaly 类型施加（flip180 需要 aspect，页面加载贴图后才可算）。 */
const ITEMS = [
  { id: 'i25', assetId: 'piece-25', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.16, v: 0.52, w: 0.28, h: 0.24 },
  { id: 'i28', assetId: 'piece-28', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.38, v: 0.4, w: 0.3, h: 0.26 },
  { id: 'i26', assetId: 'piece-26', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.14, v: 0.7, w: 0.3, h: 0.22 },
  { id: 'i27', assetId: 'piece-27', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.42, v: 0.62, w: 0.3, h: 0.2 },
  { id: 'i30', assetId: 'piece-30', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.64, v: 0.44, w: 0.28, h: 0.18 },
  { id: 'i29', assetId: 'piece-29', kind: 'decal', faceId: 'C', mountType: 'floor', u: 0.66, v: 0.2, w: 0.24, h: 0.24 },
  { id: 'i01', assetId: 'piece-01', kind: 'bb', x: 62, y: 568, wPx: 150, yawDeg: 10 },
  { id: 'i02', assetId: 'piece-02', kind: 'bb', x: 158, y: 532, wPx: 160, yawDeg: 6 },
  { id: 'i05', assetId: 'piece-05', kind: 'bb', x: 252, y: 486, wPx: 140, yawDeg: -6 },
  { id: 'i06', assetId: 'piece-06', kind: 'bb', x: 344, y: 448, wPx: 130, yawDeg: 8 },
  { id: 'i11', assetId: 'piece-11', kind: 'bb', x: 532, y: 408, wPx: 105, yawDeg: -10 },
  { id: 'i07', assetId: 'piece-07', kind: 'bb', x: 618, y: 440, wPx: 150, yawDeg: -8 },
  { id: 'i08', assetId: 'piece-08', kind: 'bb', x: 712, y: 484, wPx: 145, yawDeg: 10 },
  { id: 'i04', assetId: 'piece-04', kind: 'bb', x: 795, y: 545, wPx: 155, yawDeg: -8, flipX: true },
  { id: 'i03', assetId: 'piece-03', kind: 'bb', x: 876, y: 585, wPx: 158, yawDeg: 12 },
  { id: 'i19', assetId: 'piece-20', kind: 'bb', x: 470, y: 492, wPx: 95, rotationDeg: 4, yawDeg: 6 },
  { id: 'i09', assetId: 'piece-09', kind: 'bb', x: 575, y: 487, wPx: 105, rotationDeg: -6, yawDeg: 12 },
  { id: 'i10', assetId: 'piece-10', kind: 'bb', x: 522, y: 646, wPx: 85, yawDeg: 5 },
  { id: 'i22', assetId: 'piece-22', kind: 'bb', x: 632, y: 668, wPx: 150, yawDeg: -5 },
  { id: 'i12', assetId: 'piece-12', kind: 'bb', x: 700, y: 728, wPx: 110, yawDeg: -6 },
  { id: 'i23', assetId: 'piece-23', kind: 'bb', x: 330, y: 706, wPx: 105, yawDeg: 8 },
  { id: 'i24', assetId: 'piece-24', kind: 'bb', x: 806, y: 692, wPx: 135, rotationDeg: -4, yawDeg: -7, flipX: true },
  { id: 'i21', assetId: 'piece-21', kind: 'bb', x: 398, y: 624, wPx: 70, rotationDeg: 6, yawDeg: 14 },
  { id: 'i20', assetId: 'piece-19', kind: 'bb', x: 245, y: 742, wPx: 110, yawDeg: -9 },
  { id: 'i15', assetId: 'piece-15', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.28, v: 0.82, w: 0.2, h: 0.16 },
  { id: 'i16', assetId: 'piece-16', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.5, v: 0.84, w: 0.14, h: 0.18 },
  { id: 'i17', assetId: 'piece-17', kind: 'decal', faceId: 'A', mountType: 'wall', u: 0.74, v: 0.38, w: 0.14, h: 0.2 },
  { id: 'i14', assetId: 'piece-14', kind: 'decal', faceId: 'B', mountType: 'wall', u: 0.16, v: 0.4, w: 0.15, h: 0.21 },
  { id: 'i13', assetId: 'piece-13', kind: 'bb', x: 900, y: 606, wPx: 82, rotationDeg: 3 },
  { id: 'i18', assetId: 'piece-18', kind: 'bb', x: 648, y: 528, wPx: 88, rotationDeg: -3 },
];

// 违和变换（页面侧应用；flipDown=180° 头朝下"栽"进地板：y'=y，占据 [y, y+h]）
// v2 重校准：45° 花盆旋转对圆形盆不可见 → 换成柠檬树悬浮（脱离地面，任何分辨率可辨）；
// tiny 桌 0.35→0.42 并移到绿柜旁空地（0.35 在原图位太隐蔽）；伞插桌保留。
const ANOMALIES = [
  { id: 'i03', type: 'flipDown' },
  { id: 'i07', type: 'tiny', scale: 0.42, x: 700, y: 640 },
  { id: 'i09', type: 'move', x: 560, y: 560 },
  { id: 'i10', type: 'move', x: 560, y: 560 },
  { id: 'i23', type: 'move', x: 470, y: 470 },
  { id: 'i20', type: 'move', x: 640, y: 672, wPx: 100 },
];

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  cardW: 1000,
  huntStart: HUNT_START,
  huntEnd: HUNT_END,
  revealDur: REVEAL_DUR,
  reveals: REVEALS,
  endCapAt: END_CAP_AT,
  items: ITEMS.map(({ kind, ...rest }) =>
    kind === 'bb'
      ? { renderMode: 'billboard', ...rest }
      : { renderMode: 'decal', rotationDeg: 0, ...rest },
  ),
  anomalies: ANOMALIES,
};

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function sdPageInit(payload) {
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
    const CW = 1080, CH = 1920;
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };
    const clamp01 = (t) => Math.max(0, Math.min(1, t));
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };
    const easeInOut = (t) => t * t * (3 - 2 * t);

    // —— 违和变换（应用后物品即"藏好"状态；返回带屏幕圈位的物品表） ——
    const items = payload.items.map((it) => {
      const an = payload.anomalies.find((a) => a.id === it.id);
      if (!an || it.renderMode !== 'billboard') return { ...it };
      const out = { ...it };
      const aspect = aspects[it.assetId] || 1;
      if (an.type === 'flipDown') {
        out.rotationDeg = 180;
        out.yawDeg = 0;
      } else if (an.type === 'tiny') {
        out.wPx = it.wPx * an.scale;
        if (an.x !== undefined) out.x = an.x;
        if (an.y !== undefined) out.y = an.y;
        out.yawDeg = 0;
      } else if (an.type === 'move') {
        out.x = an.x; out.y = an.y;
        if (an.rotationDeg !== undefined) out.rotationDeg = an.rotationDeg;
        if (an.wPx !== undefined) out.wPx = an.wPx;
        out.yawDeg = 0;
      }
      return out;
    });
    // 揭晓圈位（画布坐标，billboard 视觉中心 = (x, y − h/2)）
    const marks = payload.reveals.map((rv, idx) => {
      const it = items.find((i) => i.id === rv.id);
      const aspect = aspects[it.assetId] || 1;
      const hPx = it.wPx / aspect;
      if (rv.id === 'i03') {
        // 栽头物品实际占位 [y, y+h]：视觉中心 y + h/2
        return { ...rv, idx, cx: it.x, cy: it.y + hPx / 2, rx: it.wPx * 0.62, ry: hPx * 0.62 };
      }
      if (rv.id === 'i09') {
        // 两件重叠：圈略大
        return { ...rv, idx, cx: it.x, cy: it.y - hPx / 2, rx: it.wPx * 0.85, ry: hPx * 0.85 };
      }
      return { ...rv, idx, cx: it.x, cy: it.y - hPx / 2, rx: Math.max(it.wPx * 0.66, 58), ry: Math.max(hPx * 0.66, 58) };
    });

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }

    function pillLight(g, text, cx, cy, font, pad, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font;
      const m = g.measureText(text);
      const w = m.width + pad * 2, h = 76;
      roundRectPath(g, cx - w / 2, cy - h / 2, w, h, h / 2);
      g.fillStyle = 'rgba(255,253,248,0.94)'; g.fill();
      g.lineWidth = 2.5; g.strokeStyle = 'rgba(93,74,48,0.22)'; g.stroke();
      g.fillStyle = '#4a3f2f';
      g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(text, cx, cy + 2);
      g.restore();
    }

    // 画布坐标 → 合成屏坐标（drift 参数与 drawComposite 一致）
    function mapPt(px, py, cx, cy, z, cardW) {
      const dw = cardW * z, dh = (H / W) * dw;
      return { x: cx - dw / 2 + (px / W) * dw, y: cy - dh / 2 + (py / H) * dh };
    }

    function drift(t) {
      const k = clamp01(t / payload.huntEnd);
      return { z: 1.02 + 0.08 * k, cx: 540 - 20 * k, cy: 960 + 10 * k };
    }

    // 揭晓 zoom punch：推近该区域再拉回（0.28 推 / 0.34 停 / 0.28 拉），返回当前合成变换
    function revealCam(t) {
      const d = drift(t);
      let act = null;
      for (const mk of marks) if (t >= mk.t && t < mk.t + payload.revealDur) act = mk;
      if (!act) return { ...d, act: null };
      const u = (t - act.t) / payload.revealDur;
      const zi = u < 0.31 ? easeInOut(u / 0.31) : u < 0.62 ? 1 : 1 - easeInOut((u - 0.62) / 0.38);
      // 目标缩放：圈椭圆屏高≈620px（小物件多推、大物件少推），clamp 保证不糊
      const zT = Math.max(1.35, Math.min(act.ry < 72 ? 2.3 : 1.8, 620 / (2 * act.ry * 1.042)));
      const dw = payload.cardW * zT, dh = (H / W) * dw;
      // 让 mark 中心落屏 (540, 880)，并 clamp 卡片不滑出画面
      let cxT = 540 - (act.cx / W) * dw + dw / 2;
      let cyT = 880 - (act.cy / H) * dh + dh / 2;
      const cxLo = dw >= CW ? CW - dw / 2 : dw / 2;
      const cxHi = dw >= CW ? dw / 2 : CW - dw / 2;
      const cyLo = dh >= CH ? CH - dh / 2 : dh / 2;
      const cyHi = dh >= CH ? dh / 2 : CH - dh / 2;
      cxT = Math.max(cxLo - 30, Math.min(cxHi + 30, cxT));
      cyT = Math.max(cyLo - 30, Math.min(cyHi + 30, cyT));
      return {
        z: d.z + (zT - d.z) * zi,
        cx: d.cx + (cxT - d.cx) * zi,
        cy: d.cy + (cyT - d.cy) * zi,
        act,
      };
    }

    // 红圈椭圆描边动画（画在房间画布上，随合成变换自动跟随）；揭晓窗口后衰减到 0.35 避免旧圈挤乱 punch 画面
    function drawMarks(actx2, t) {
      for (const mk of marks) {
        if (t < mk.t) continue;
        const p = clamp01((t - mk.t) / 0.4);
        const sweep = -Math.PI / 2 + Math.PI * 2 * p;
        const pulse = 1 + 0.03 * Math.sin((t - mk.t) * 5);
        const fade = t < mk.t + payload.revealDur ? 1 : Math.max(0.35, 1 - (t - mk.t - payload.revealDur) / 0.45);
        actx2.save();
        actx2.globalAlpha = fade;
        actx2.lineWidth = 11; actx2.strokeStyle = 'rgba(255,255,255,0.45)';
        actx2.beginPath();
        actx2.ellipse(mk.cx, mk.cy, mk.rx * pulse, mk.ry * pulse, 0, -Math.PI / 2, sweep);
        actx2.stroke();
        actx2.lineWidth = 6.5; actx2.strokeStyle = '#ff3b3b';
        actx2.beginPath();
        actx2.ellipse(mk.cx, mk.cy, mk.rx * pulse, mk.ry * pulse, 0, -Math.PI / 2, sweep);
        actx2.stroke();
        actx2.restore();
      }
    }

    function drawComposite(t, bctx2) {
      bctx2.setTransform(1, 0, 0, 1, 0, 0);
      bctx2.clearRect(0, 0, CW, CH);
      bctx2.fillStyle = '#f5efe2';
      bctx2.fillRect(0, 0, CW, CH);
      const { z, cx, cy, act } = revealCam(t);
      const dw = payload.cardW * z, dh = (H / W) * dw;
      const dx = cx - dw / 2, dy = cy - dh / 2;
      bctx2.save();
      bctx2.shadowColor = 'rgba(93,74,48,0.20)';
      bctx2.shadowBlur = 46; bctx2.shadowOffsetY = 20;
      roundRectPath(bctx2, dx, dy, dw, dh, 30);
      bctx2.fillStyle = '#fffdf8'; bctx2.fill();
      bctx2.shadowColor = 'transparent';
      bctx2.save();
      roundRectPath(bctx2, dx, dy, dw, dh, 30); bctx2.clip();
      bctx2.imageSmoothingQuality = 'high';
      bctx2.drawImage(A, dx, dy, dw, dh);
      bctx2.restore();
      bctx2.lineWidth = 2.5; bctx2.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx2, dx + 1.25, dy + 1.25, dw - 2.5, dh - 2.5, 29); bctx2.stroke();
      bctx2.restore();

      // 开场字幕（0.2–2.4s）
      const capA = clamp01((t - 0.15) / 0.4) * clamp01((2.5 - t) / 0.4);
      pillLight(bctx2, 'I hid 5 things in this room.', 540, 170, '600 50px system-ui, sans-serif', 36, capA);
      pillLight(bctx2, 'You have 10 seconds.', 540, 258, '600 44px system-ui, sans-serif', 32, capA * 0.95);

      // 大数字倒计时（hunt 期间）
      if (t >= payload.huntStart && t < payload.huntEnd) {
        const n = Math.ceil(payload.huntEnd - t);
        const tn = payload.huntEnd - n; // 本数字起始时刻
        const p = clamp01((t - tn) / 0.18);
        const k = 0.72 + 0.28 * easeOutBack(p);
        const fade = clamp01((payload.huntEnd - t) / 0.25);
        bctx2.save();
        bctx2.globalAlpha = fade;
        bctx2.translate(540, 400); bctx2.scale(k, k);
        bctx2.font = '900 190px system-ui, sans-serif';
        bctx2.textAlign = 'center'; bctx2.textBaseline = 'middle';
        bctx2.strokeStyle = 'rgba(30,22,10,0.8)'; bctx2.lineWidth = 16;
        bctx2.strokeText(String(n), 0, 0);
        bctx2.fillStyle = n <= 3 ? '#ff5a4a' : '#4a3f2f';
        bctx2.fillText(String(n), 0, 0);
        bctx2.restore();
      }

      // found 计数（右上放大 + 5 进度点）——揭晓期常驻
      let found = 0;
      for (const mk of marks) if (t >= mk.t) found++;
      if (found > 0 && t < payload.endCapAt + 0.5) {
        const fa = clamp01((t - payload.huntEnd) / 0.3);
        bctx2.save();
        bctx2.globalAlpha = fa;
        bctx2.font = '800 54px system-ui, sans-serif';
        const label = 'found  ' + found + ' / 5';
        const m = bctx2.measureText(label);
        const w = m.width + 56, h = 88;
        const bx = CW - w - 36, by = 44;
        roundRectPath(bctx2, bx, by, w, h, 22);
        bctx2.fillStyle = 'rgba(255,253,248,0.94)'; bctx2.fill();
        bctx2.lineWidth = 3; bctx2.strokeStyle = 'rgba(93,74,48,0.25)'; bctx2.stroke();
        bctx2.fillStyle = '#4a3f2f';
        bctx2.textAlign = 'left'; bctx2.textBaseline = 'middle';
        bctx2.fillText(label, bx + 28, by + h / 2 + 1);
        for (let i = 0; i < 5; i++) {
          bctx2.beginPath();
          bctx2.arc(bx + 40 + i * 46, by + h + 26, 11, 0, Math.PI * 2);
          bctx2.fillStyle = i < found ? '#ff3b3b' : 'rgba(74,63,47,0.22)';
          bctx2.fill();
        }
        bctx2.restore();
      }
      // 揭晓短文字：仅当前 punch 窗口内的一处（修复 v1 相邻文字压盖），跟随 punch 相机
      if (act) {
        const sp = mapPt(act.cx, act.cy + act.ry + 30, cx, cy, z, payload.cardW);
        const p = clamp01((t - act.t - 0.1) / 0.18) * clamp01((act.t + payload.revealDur - 0.12 - t) / 0.2);
        bctx2.save();
        bctx2.globalAlpha = p;
        bctx2.font = '700 52px system-ui, sans-serif';
        const m = bctx2.measureText(act.text);
        const w = m.width + 48, h = 76;
        const bx = Math.max(24, Math.min(CW - w - 24, sp.x - w / 2));
        const by = Math.min(CH - h - 40, Math.max(250, sp.y));
        roundRectPath(bctx2, bx, by, w, h, 16);
        bctx2.fillStyle = 'rgba(28,20,10,0.84)'; bctx2.fill();
        bctx2.fillStyle = '#ffe9c9';
        bctx2.textAlign = 'center'; bctx2.textBaseline = 'middle';
        bctx2.fillText(act.text, bx + w / 2, by + h / 2 + 1);
        bctx2.restore();
      }

      // 结尾字幕
      if (t >= payload.endCapAt) {
        const p = clamp01((t - payload.endCapAt) / 0.35);
        bctx2.save();
        bctx2.globalAlpha = p;
        bctx2.font = '800 74px system-ui, sans-serif';
        bctx2.textAlign = 'center'; bctx2.textBaseline = 'middle';
        bctx2.strokeStyle = 'rgba(30,22,10,0.75)'; bctx2.lineWidth = 12;
        bctx2.strokeText('how many did you find?', 540, 1660);
        bctx2.fillStyle = '#fff6e6';
        bctx2.fillText('how many did you find?', 540, 1660);
        bctx2.restore();
      }

      // 开场白场淡入
      if (t < 0.5) { bctx2.fillStyle = `rgba(245,239,226,${1 - t / 0.5})`; bctx2.fillRect(0, 0, CW, CH); }
    }

    window.__renderFrame = (t) => {
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      drawMarks(actx, t);
      drawComposite(t, bctx);
      return B.toDataURL('image/jpeg', 0.92);
    };
    window.__vsReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects, marks };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 程序化音效：tick + found 双音 + whoosh + 收尾和弦 ==================== */
function buildWav() {
  const SR = 44100;
  const N = Math.ceil(TOTAL * SR);
  const clamp01 = (v) => Math.max(0, Math.min(1, v));
  const L = new Float32Array(N);
  const Rch = new Float32Array(N);
  let seed = 99133;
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
  // ① 极低房间底噪
  addTone(0, TOTAL, 0.028, () => [noise() * 0.5, noise() * 0.5]);
  // ② 开场 whoosh（噪声 + 下滑正弦）
  addTone(0.35, 0.55, 0.3, (tt) => {
    const env = Math.sin(Math.PI * clamp01(tt / 0.55));
    const f = 700 - 520 * (tt / 0.55);
    const s = noise() * 0.6 * env + Math.sin(2 * Math.PI * f * tt) * 0.5 * env;
    return [s * 0.8, s * 0.8];
  });
  // ③ 倒计时 tick（每秒一记，最后一声高八度）+ 最后 3 秒心跳加速渐强
  for (let k = 0; k < 10; k++) {
    const t0 = HUNT_START + k;
    const f = k === 9 ? 1975 : 1046;
    addTone(t0, 0.05, k === 9 ? 0.34 : 0.28, (tt) => {
      const env = Math.exp(-tt * 55) * Math.min(1, tt / 0.001);
      const s = Math.sin(2 * Math.PI * f * tt) * env + Math.sin(2 * Math.PI * f * 2 * tt) * env * 0.2;
      return [s, s];
    });
  }
  {
    // 心跳 lub-dub：7.6s 起，间隔 0.45→0.28 渐密、增益 0.2→0.42 渐强
    let tL = 7.6;
    let k = 0;
    while (tL < HUNT_END - 0.15) {
      const g = 0.2 + 0.22 * k / 5;
      const f = 55 + 3 * k;
      addTone(tL, 0.22, g, (tt) => {
        const env = Math.exp(-tt * 18) * Math.min(1, tt / 0.004);
        return [Math.sin(2 * Math.PI * f * tt) * env, Math.sin(2 * Math.PI * f * tt) * env];
      });
      addTone(tL + 0.16, 0.18, g * 0.7, (tt) => {
        const env = Math.exp(-tt * 22) * Math.min(1, tt / 0.004);
        return [Math.sin(2 * Math.PI * f * 0.9 * tt) * env, Math.sin(2 * Math.PI * f * 0.9 * tt) * env];
      });
      tL += Math.max(0.28, 0.45 - k * 0.035);
      k++;
    }
    // time's up 闷响
    addTone(HUNT_END, 0.4, 0.44, (tt) => {
      const env = Math.exp(-tt * 9) * Math.min(1, tt / 0.003);
      const f = 90 - 30 * (tt / 0.4);
      return [Math.sin(2 * Math.PI * f * tt) * env, Math.sin(2 * Math.PI * f * tt) * env];
    });
  }
  // ③b 每处揭晓 zoom punch whoosh（推近上扫 / 拉回下扫）
  REVEALS.forEach((rv) => {
    addTone(rv.t, 0.3, 0.13, (tt) => {
      const env = Math.sin(Math.PI * clamp01(tt / 0.3));
      const f = 300 + 900 * (tt / 0.3);
      const s = noise() * 0.5 * env + Math.sin(2 * Math.PI * f * tt) * 0.4 * env;
      return [s * 0.7, s * 0.7];
    });
    addTone(rv.t + 0.58, 0.3, 0.1, (tt) => {
      const env = Math.sin(Math.PI * clamp01(tt / 0.3));
      const f = 1100 - 800 * (tt / 0.3);
      const s = noise() * 0.5 * env + Math.sin(2 * Math.PI * f * tt) * 0.4 * env;
      return [s * 0.7, s * 0.7];
    });
  });
  // ④ 揭晓 found：双音上行（E5→A5；第五处加第三音 C#6）
  REVEALS.forEach((rv, i) => {
    addTone(rv.t, 0.1, 0.36, (tt) => { const env = Math.exp(-tt * 18) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 659 * tt) * env, Math.sin(2 * Math.PI * 659 * tt) * env]; });
    addTone(rv.t + 0.1, 0.16, 0.36, (tt) => { const env = Math.exp(-tt * 14) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 880 * tt) * env, Math.sin(2 * Math.PI * 880 * tt) * env]; });
    if (i === 4) addTone(rv.t + 0.2, 0.3, 0.3, (tt) => { const env = Math.exp(-tt * 11) * Math.min(1, tt / 0.003); return [Math.sin(2 * Math.PI * 1108.7 * tt) * env, Math.sin(2 * Math.PI * 1108.7 * tt) * env]; });
  });
  // ⑤ 结尾柔和和弦 C5-E5-G5
  addTone(END_CAP_AT + 0.05, 1.0, 0.24, (tt) => {
    const env = Math.min(1, tt / 0.03) * Math.exp(-tt * 3);
    const s = Math.sin(2 * Math.PI * 523.25 * tt) + Math.sin(2 * Math.PI * 659.25 * tt) * 0.9 + Math.sin(2 * Math.PI * 783.99 * tt) * 0.7;
    return [s * env * 0.45, s * env * 0.45];
  });
  // master：软限幅 + 峰值归一化到 -4dB + 尾部淡出
  const fade = Math.floor(0.5 * SR);
  for (let i = 0; i < N; i++) {
    const g = i > N - fade ? (N - i) / fade : 1;
    L[i] = Math.tanh(L[i]) * g; Rch[i] = Math.tanh(Rch[i]) * g;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) peak = Math.max(peak, Math.abs(L[i]), Math.abs(Rch[i]));
  const norm = peak > 0 ? 0.62 / peak : 1;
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
  rmSync(FRAME_DIR, { recursive: true, force: true });
  mkdirSync(FRAME_DIR, { recursive: true });
  const t0 = Date.now();
  freePort();
  console.log(`[prep] 启动 vite (port ${VITE_PORT})…`);
  const vite = await startVite();
  let browser;
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器（首次 import 含 vite 转换，稍等）…');
    const init = await page.evaluate(sdPageInit, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，片长 ${TOTAL.toFixed(2)}s @${FPS}fps`);
    console.log('[init] 揭晓圈位：' + init.marks.map((m) => `${m.id}@(${Math.round(m.cx)},${Math.round(m.cy)})`).join(' '));
    if (jsErrors.length > 0) console.log(`[warn] 初始化期 console error ×${jsErrors.length}：${jsErrors[0]}`);

    const nFrames = Math.round(TOTAL * FPS);
    console.log(`[render] 逐帧渲染 ${nFrames} 帧…`);
    for (let f = 0; f < nFrames; f++) {
      const t = f / FPS;
      const dataUrl = await page.evaluate((tt) => window.__renderFrame(tt), t);
      if (typeof dataUrl !== 'string' || !dataUrl.startsWith('data:image/jpeg')) {
        throw new Error(`第 ${f} 帧返回异常：${String(dataUrl).slice(0, 80)}`);
      }
      writeFileSync(path.join(FRAME_DIR, `frame_${String(f + 1).padStart(5, '0')}.jpg`), Buffer.from(dataUrl.split(',')[1], 'base64'));
      if ((f + 1) % 40 === 0) console.log(`  … ${f + 1}/${nFrames}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    }
    const errs = jsErrors.filter((e) => !/favicon/i.test(e));
    if (errs.length > 0) console.log(`[warn] 渲染期 console/pageerror ×${errs.length}（首条：${errs[0]}）`);

    console.log('[audio] 合成音效 WAV…');
    writeFileSync(path.join(OUT_DIR, 'audio.wav'), buildWav());

    console.log('[encode] ffmpeg 合成 MP4…');
    const outMp4 = path.join(OUT_DIR, 'spotdiff-v2.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧：hunt 全景（难度自查）+ 每处 punch 停留帧
    for (const [sec, name] of [[5.0, 'probe-1-hunt'], ...REVEALS.map((rv, i) => [rv.t + 0.45, `probe-r${i + 1}-${rv.id}`])]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 放大裁剪：两处"难"的藏点在 hunt 全景下能否肉眼辨认（1080 宽自查，坐标按 drift 映射手算）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=400:360:571:1021,scale=800:720:flags=neighbor', path.join(OUT_DIR, 'qa-zoom-tiny.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=400:360:420:940,scale=800:720:flags=neighbor', path.join(OUT_DIR, 'qa-zoom-two.png')]);
    // hero 帧：第一处 punch（衣柜倒置推近）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(REVEALS[0].t + 0.45), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'spotdiff-v2-hero.png')]);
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
