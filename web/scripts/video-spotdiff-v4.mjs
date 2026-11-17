#!/usr/bin/env node
/**
 * video-spotdiff-v4.mjs —— TikTok 概念片②「找茬 I Hid 5 Things」v4。
 *
 * v4 相对 v2 的改动（v4 三件套：精修布局 + 字效套件 + TikTok 安全区构图；概念/动画/节奏全保留）：
 * ① 布局：30 件位姿全部改用精修布局 .runtime/layouts/room_shell_A-cozy-full.json
 *    （按 assetId 对应取位姿，piece-19=遮阳伞/piece-20=野餐篮 按 assetId 矫正），落件/藏匿
 *    编排保留；5 处违和不变（倒置衣柜/伞插桌/悬浮柠檬树/极小边桌/重叠椅凳），伞的落点
 *    按新布局野餐桌实际位置（桌面 ≈(570,620)）重锚到 (596,632)。
 * ② 字效：抄自 typo-demo.mjs 套件（Baloo 2 + Nunito，FontFace 加载 +
 *    strokeTextMain/drawWordLine 原语），清除全部 system-ui 旧 pill：
 *    - 开场 02 hormozi_keyword「I HID 5 THINGS」（5 黄色关键词）+ Nunito 副行
 *    - 倒计时数字 04 highlight_box（黄底揭条 + Baloo 800 大数字，末 3 秒转红）
 *    - 每处揭晓短标签 05 sticker_badge（「UPSIDE DOWN.」等，粉底白字盖章）
 *    - found 计数白卡换 Baloo 800；结尾问句换 Baloo 800 描边字
 * ③ 安全区：白卡固定 x90 y250 w900 h805，drift/zoom punch 相机改为卡内房间图变换
 *    （punch 目标椭圆高 ≈470px 适配 900×805 卡窗）；found 计数从贴顶 y44 下移到 y262；
 *    揭晓徽章 clamp 进 y∈[260,1210] 且 y>840 时右缘 <900；结尾问句从 y1660 死区移到
 *    y≈950 字幕带；倒计时 y≈430 已在安全区。运镜节奏（0.28 推/0.34 停/0.28 拉）不变。
 *
 * FIX3 修复轮（美学审计 7/10，本组最弱）：
 * - P1 揭晓①红圈：按衣柜 bbox 收紧到 ~200×260（rx100/ry130），圆心右移 40px 后卡内 clamp
 *   → (852,705)；旧圈右缘 971>960 裁角、下弧 877>859 溢出卡外。
 * - P1 副标题：白字（对比 2.5:1）→ 深棕实色 #3a2d1c + 白描边；开场淡入 0.7s→0.3s 不吃钩子。
 * - P2 倒数便签缩小一档 + 白描边 + 硬阴影贴纸化；残圈 0.2s 完全消退（不再长期留 0.35 残影）；
 *   首枚徽章定锚卡内 (700,900)；「IT FLOATS.」→「NOT HOME.」。
 * - vite 端口统一 5215（串行渲染）。
 *
 * 分镜（不变）：开场字幕 + 10s 大数字倒计时（缓 drift）→ 每处 0.9s 揭晓 = zoom punch
 * 推近该区域（红圈椭圆 + 单条短文字随 punch 缩放）→ 结尾字幕。
 *
 * 用法：node web/scripts/video-spotdiff-v4.mjs（串行使用 vite :5214）
 * 产物：.runtime/videos/spotdiff/spotdiff-v4.mp4（+ frames/、probe-v4-*.png、audio.wav、hero 帧）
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
const VITE_PORT = 5215; // FIX3：v4 统一端口串行渲染（下方 spawn 字符串用同一常量插值，两处一致）
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_FILE = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');

/* ==================== 时间轴 ==================== */
const FPS = 18;
const HUNT_START = 0.6;
const HUNT_LEN = 10.0; // "You have 10 seconds"
const HUNT_END = HUNT_START + HUNT_LEN; // 10.6
const REVEAL_DUR = 0.9;
// 难度阶梯 易→难：倒置（一眼）→ 伞插桌 → 悬浮 → 极小 → 同点重叠（按 assetId 键控）
// FIX3 P2：第 3 处「IT FLOATS.」→「NOT HOME.」（悬浮柠檬树语感更贴切）
const REVEALS = [
  { assetId: 'piece-03', text: 'UPSIDE DOWN.' },
  { assetId: 'piece-19', text: 'ON THE TABLE.' },
  { assetId: 'piece-23', text: 'NOT HOME.' },
  { assetId: 'piece-07', text: 'SO TINY.' },
  { assetId: 'piece-09', text: 'TWO IN ONE.' },
].map((r, i) => ({ ...r, t: HUNT_END + REVEAL_DUR * i }));
const END_CAP_AT = HUNT_END + REVEAL_DUR * 5; // 15.1
const TOTAL = END_CAP_AT + 0.8; // 15.9s

// 违和变换（页面侧应用；flipDown=180° 头朝下"栽"进地板：y'=y，占据 [y, y+h]）
// v4：位姿取 cozy-full 后重校伞插桌锚点（新野餐桌面 ≈(570,620) → 伞着地 (596,632)），
// 其余违和目标点沿用 v2（在新区依然成立：悬浮/极小/同点重叠均为空地锚定）。
const ANOMALIES = [
  { assetId: 'piece-03', type: 'flipDown' },
  { assetId: 'piece-07', type: 'tiny', scale: 0.42, x: 700, y: 640 },
  { assetId: 'piece-09', type: 'move', x: 560, y: 560 },
  { assetId: 'piece-10', type: 'move', x: 560, y: 560 },
  { assetId: 'piece-23', type: 'move', x: 470, y: 470 },
  { assetId: 'piece-19', type: 'move', x: 596, y: 632, wPx: 100 },
];

/* ==================== 精修布局（cozy-full）→ 装配表 ==================== */
// 位姿取自 room_shell_A-cozy-full.json（按 assetId 对应）；落件顺序保留 v2 编排。
const LAYOUT = JSON.parse(readFileSync(LAYOUT_FILE, 'utf8'));
const POSE_BY_ASSET = new Map(LAYOUT.items.map((it) => [it.assetId, it]));
const ORDER_ASSETS = [
  '25', '28', '26', '27', '30', '29', '01', '02', '05', '06', '11', '07', '08', '04', '03',
  '20', '09', '10', '22', '12', '23', '24', '21', '19', '15', '16', '17', '14', '13', '18',
].map((n) => 'piece-' + n);
if (ORDER_ASSETS.length !== 30 || new Set(ORDER_ASSETS).size !== 30) throw new Error('编排序列异常');
const ITEMS = ORDER_ASSETS.map((assetId) => {
  const pose = POSE_BY_ASSET.get(assetId);
  if (!pose) throw new Error(`布局缺 assetId ${assetId}`);
  const { id, ...rest } = pose;
  return { id: 'i' + assetId.slice(6), assetId, ...rest };
});

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);
// v4 安全区构图：白卡固定（TikTok 安全区 y∈[240,1260]、右轨 x<900 仅 y>840）
const CARD = { x: 90, y: 250, w: 900, h: 805 };
const PAYLOAD = {
  docUrl: DOC_URL,
  docJson: RAW_DOC,
  total: TOTAL,
  card: CARD,
  huntStart: HUNT_START,
  huntEnd: HUNT_END,
  revealDur: REVEAL_DUR,
  reveals: REVEALS,
  endCapAt: END_CAP_AT,
  items: ITEMS,
  anomalies: ANOMALIES,
};

/* ==================== 页面内逐帧渲染器（注入 evaluate） ==================== */
async function sdPageInit(payload) {
  try {
    // —— v4 字效套件字体（Baloo 2 展示字 + Nunito 正文，仓库内 @fontsource-variable） ——
    const fonts = [
      ['Baloo 2 Variable', '/node_modules/@fontsource-variable/baloo-2/files/baloo-2-latin-wght-normal.woff2'],
      ['Nunito Variable', '/node_modules/@fontsource-variable/nunito/files/nunito-latin-wght-normal.woff2'],
    ];
    for (const [fam, url] of fonts) {
      const face = new FontFace(fam, 'url(' + url + ')', { weight: '200 1000' });
      await face.load(); document.fonts.add(face);
    }
    for (const spec of ['800 58px "Baloo 2 Variable"', '800 50px "Baloo 2 Variable"', '800 160px "Baloo 2 Variable"', '600 40px "Nunito Variable"']) {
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
    const CW = 1080, CH = 1920;
    const C = payload.card;
    const RW = C.w - 24, RH0 = RW * (H / W);
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };
    const clamp01 = (t) => Math.max(0, Math.min(1, t));
    const easeOutBack = (t) => { const c1 = 1.70158, c3 = c1 + 1; return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2); };
    const easeInOut = (t) => t * t * (3 - 2 * t);

    // —— v4 字效原语（抄自 typo-demo.mjs，绑定合成画布） ——
    // FIX3：strokeColor 可选参数（副标题需深棕实色字 + 白描边，而非白字深描边）
    function strokeTextMain(text, cx, cy, font, fill, strokeW, alpha, strokeColor) {
      bctx.save(); bctx.globalAlpha = alpha;
      bctx.font = font; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
      bctx.lineJoin = 'round'; bctx.miterLimit = 2;
      bctx.shadowColor = 'rgba(0,0,0,0.45)'; bctx.shadowBlur = 14; bctx.shadowOffsetY = 3;
      bctx.lineWidth = strokeW; bctx.strokeStyle = strokeColor || '#171009';
      bctx.strokeText(text, cx, cy);
      bctx.shadowColor = 'transparent';
      bctx.fillStyle = fill; bctx.fillText(text, cx, cy);
      bctx.restore();
    }
    function wordsOf(text, font) {
      bctx.font = font;
      const parts = text.split(' ');
      const spaceW = bctx.measureText(' ').width;
      const ws = parts.map((w) => ({ w, width: bctx.measureText(w).width }));
      const total = ws.reduce((s, x) => s + x.width, 0) + spaceW * (ws.length - 1);
      return { ws, spaceW, total };
    }
    function drawWordLine(text, cx, cy, font, fillFn, strokeW, alpha, scaleFn, baseScale) {
      const { ws, spaceW, total } = wordsOf(text, font);
      let x = cx - total / 2;
      ws.forEach((word, i) => {
        const s = (scaleFn ? scaleFn(i) : 1) * (baseScale || 1);
        bctx.save();
        bctx.translate(x + word.width / 2, cy);
        bctx.scale(s, s);
        strokeTextMain(word.w, 0, 0, font, fillFn(i), strokeW, alpha);
        bctx.restore();
        x += word.width + spaceW;
      });
    }

    // —— 违和变换（应用后物品即"藏好"状态；按 assetId 键控） ——
    const items = payload.items.map((it) => {
      const an = payload.anomalies.find((a) => a.assetId === it.assetId);
      if (!an || it.renderMode !== 'billboard') return { ...it };
      const out = { ...it };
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
      const it = items.find((i) => i.assetId === rv.assetId);
      const aspect = aspects[it.assetId] || 1;
      const hPx = it.wPx / aspect;
      if (rv.assetId === 'piece-03') {
        // 栽头物品实际占位 [y, y+h]：视觉中心 y + h/2。
        // FIX3 P1：椭圆按衣柜 bbox 收紧到 ~200×260（探针实测视觉 bbox 155×273、中心 (872,705)；
        // 旧 rx=99/ry=172 → 右缘 971>960 裁角、下弧 877>859 溢出卡外）；圆心按审计右移 40px 后
        // 做卡内 clamp（rx+描边留白），最终 (852,705)。
        const HALO = 14; // 描边 6.5 + 白晕 11 的半径余量
        const rx = 100, ry = 130;
        const cx = Math.max(rx + HALO, Math.min(W - rx - HALO, it.x + 40));
        const cy = Math.max(ry + HALO, Math.min(H - ry - HALO, it.y + hPx / 2));
        return { ...rv, idx, cx, cy, rx, ry };
      }
      if (rv.assetId === 'piece-09') {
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

    // 画布坐标 → 合成屏坐标（v4：卡内房间图映射；cam = { cx, cy, z }）
    function mapPt(px, py, cam) {
      const dw = RW * cam.z, rh = RH0 * cam.z;
      return { x: cam.cx - dw / 2 + (px / W) * dw, y: cam.cy - rh / 2 + (py / H) * rh };
    }

    function drift(t) {
      const k = clamp01(t / payload.huntEnd);
      return { z: 1.02 + 0.08 * k, cx: 540 - 20 * k, cy: C.y + C.h / 2 + 10 * k };
    }

    // 揭晓 zoom punch：推近该区域再拉回（0.28 推 / 0.34 停 / 0.28 拉，节奏不变）；
    // v4 相机作用在卡内房间图上：目标椭圆屏高≈470px 适配 900×805 卡窗，且房间图恒覆盖卡窗。
    function revealCam(t) {
      const d = drift(t);
      let act = null;
      for (const mk of marks) if (t >= mk.t && t < mk.t + payload.revealDur) act = mk;
      if (!act) return { ...d, act: null };
      const u = (t - act.t) / payload.revealDur;
      const zi = u < 0.31 ? easeInOut(u / 0.31) : u < 0.62 ? 1 : 1 - easeInOut((u - 0.62) / 0.38);
      const zT = Math.max(1.5, Math.min(2.3, Math.sqrt(247 / act.ry)));
      const dw = RW * zT, rh = RH0 * zT;
      // mark 中心落屏 (540, 670)（卡窗中心略下），并 clamp 房间图覆盖卡窗
      let cxT = 540 - (act.cx / W) * dw + dw / 2;
      let cyT = 670 - (act.cy / H) * rh + rh / 2;
      const cxLo = C.x + C.w - 12 - dw / 2, cxHi = C.x + 12 + dw / 2;
      const cyLo = C.y + C.h - rh / 2, cyHi = C.y + rh / 2;
      cxT = Math.max(cxLo, Math.min(cxHi, cxT));
      cyT = Math.max(cyLo, Math.min(cyHi, cyT));
      return {
        z: d.z + (zT - d.z) * zi,
        cx: d.cx + (cxT - d.cx) * zi,
        cy: d.cy + (cyT - d.cy) * zi,
        act,
      };
    }

    // 红圈椭圆描边动画（画在房间画布上，随合成变换自动跟随）；
    // FIX3 P2：揭晓窗口后残圈 0.2s 内完全消退（旧：0.45s 衰减后长期停在 0.35 残影）
    function drawMarks(actx2, t) {
      for (const mk of marks) {
        if (t < mk.t) continue;
        const p = clamp01((t - mk.t) / 0.4);
        const sweep = -Math.PI / 2 + Math.PI * 2 * p;
        const pulse = 1 + 0.03 * Math.sin((t - mk.t) * 5);
        const fade = t < mk.t + payload.revealDur ? 1 : Math.max(0, 1 - (t - mk.t - payload.revealDur) / 0.2);
        if (fade <= 0) continue;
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
      const dw = RW * z, rh = RH0 * z;
      const dx = cx - dw / 2, dy = cy - rh / 2;
      bctx2.save();
      bctx2.shadowColor = 'rgba(93,74,48,0.20)';
      bctx2.shadowBlur = 46; bctx2.shadowOffsetY = 20;
      roundRectPath(bctx2, C.x, C.y, C.w, C.h, 30);
      bctx2.fillStyle = '#fffdf8'; bctx2.fill();
      bctx2.shadowColor = 'transparent';
      bctx2.save();
      roundRectPath(bctx2, C.x, C.y, C.w, C.h, 30); bctx2.clip();
      bctx2.imageSmoothingQuality = 'high';
      bctx2.drawImage(A, dx, dy, dw, rh);
      bctx2.restore();
      bctx2.lineWidth = 2.5; bctx2.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx2, C.x + 1.25, C.y + 1.25, C.w - 2.5, C.h - 2.5, 29); bctx2.stroke();
      bctx2.restore();

      // 开场 hormozi（FIX3：淡入压至 0.3s 不吃钩子；0.08–2.5s，字幕带 y≈930/1015 安全区；「5」黄色关键词）
      const capA = clamp01((t - 0.08) / 0.3) * clamp01((2.5 - t) / 0.4);
      if (capA > 0.01) {
        drawWordLine('I HID 5 THINGS', 540, 930, '800 58px "Baloo 2 Variable"',
          (i) => (i === 2 ? '#F7C204' : '#ffffff'), 4, capA,
          (i) => { const p = clamp01((t - 0.12 - i * 0.06) / 0.15); return p === 0 ? 0.001 : 0.86 + 0.14 * easeOutBack(p); }, 1);
        // FIX3 P1：副标题白字（对浅木地板对比 2.5:1）→ 深棕实色 + 白描边（对比 ≥4.5:1）
        strokeTextMain('you have 10 seconds.', 540, 1015, '600 40px "Nunito Variable"', '#3a2d1c', 4, capA * 0.95, 'rgba(255,253,248,0.92)');
      }

      // 大数字倒计时（hunt 期间；04 highlight_box：黄底揭条 + Baloo 800，末 3 秒转红）
      // FIX3 P2：便签贴纸化——缩小一档（160→136px 字号）+ 白描边 + 硬阴影
      if (t >= payload.huntStart && t < payload.huntEnd) {
        const n = Math.ceil(payload.huntEnd - t);
        const tn = payload.huntEnd - n; // 本数字起始时刻
        const p = easeInOut(clamp01((t - tn) / 0.26));
        const k = 0.72 + 0.28 * easeOutBack(clamp01((t - tn) / 0.18));
        const fade = clamp01((payload.huntEnd - t) / 0.25);
        bctx2.save();
        bctx2.globalAlpha = fade;
        bctx2.font = '800 136px "Baloo 2 Variable"';
        const tw = bctx2.measureText(String(n)).width;
        const bw = tw + 52, bh = 168, bx = 540 - bw / 2, by = 430 - bh / 2;
        bctx2.beginPath(); bctx2.rect(bx, by, bw * p, bh); bctx2.clip();
        bctx2.shadowColor = 'rgba(0,0,0,0.28)'; bctx2.shadowBlur = 0; bctx2.shadowOffsetX = 5; bctx2.shadowOffsetY = 6;
        roundRectPath(bctx2, bx, by, bw, bh, 16); bctx2.fillStyle = '#FFF3B0'; bctx2.fill();
        bctx2.shadowColor = 'transparent';
        bctx2.lineWidth = 6; bctx2.strokeStyle = '#ffffff';
        roundRectPath(bctx2, bx, by, bw, bh, 16); bctx2.stroke();
        const ta = clamp01((t - tn - 0.06) / 0.1);
        bctx2.globalAlpha = fade * ta;
        bctx2.fillStyle = n <= 3 ? '#c92a1e' : '#171009';
        bctx2.textAlign = 'center'; bctx2.textBaseline = 'middle';
        bctx2.fillText(String(n), 540, 433);
        bctx2.restore();
      }

      // found 计数（v4：右上 y262 入安全区；Baloo 800 白卡 + 5 进度点）
      let found = 0;
      for (const mk of marks) if (t >= mk.t) found++;
      if (found > 0 && t < payload.endCapAt + 0.5) {
        const fa = clamp01((t - payload.huntEnd) / 0.3);
        bctx2.save();
        bctx2.globalAlpha = fa;
        bctx2.font = '800 50px "Baloo 2 Variable"';
        const label = 'found  ' + found + ' / 5';
        const m = bctx2.measureText(label);
        const w = m.width + 56, h = 88;
        const bx = CW - w - 36, by = 262;
        roundRectPath(bctx2, bx, by, w, h, 22);
        bctx2.fillStyle = 'rgba(255,253,248,0.94)'; bctx2.fill();
        bctx2.lineWidth = 3; bctx2.strokeStyle = 'rgba(93,74,48,0.25)'; bctx2.stroke();
        bctx2.fillStyle = '#171009';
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
      // 揭晓短标签：仅当前 punch 窗口内的一处（05 sticker_badge 盖章，入安全区）
      // FIX3 P2：首枚「UPSIDE DOWN.」徽章定锚卡内 (700,900)——原 mapPt 跟随落点在卡片外缘
      if (act) {
        const sp = act.idx === 0
          ? { x: 700, y: 900 }
          : mapPt(act.cx, act.cy + act.ry + 30, { cx, cy, z });
        const pIn = clamp01((t - act.t - 0.1) / 0.2);
        const p = clamp01((t - act.t - 0.1) / 0.18) * clamp01((act.t + payload.revealDur - 0.12 - t) / 0.2);
        const s = 0.6 + 0.4 * easeOutBack(pIn);
        const rot = -0.17 + 0.11 * pIn;
        bctx2.save();
        bctx2.globalAlpha = p;
        bctx2.translate(sp.x, sp.y); bctx2.rotate(rot); bctx2.scale(s, s);
        bctx2.font = '800 40px "Baloo 2 Variable"';
        const bw = bctx2.measureText(act.text).width + 52, bh = 76;
        // 安全区 clamp：y∈[260,1210]；y>840 时右缘 <900（先平移后 clamp：以徽章中心回推）
        let bcx = 0, bcy = 0;
        const halfW = bw / 2 + 6, halfH = bh / 2 + 6;
        const cxMin = 24 + halfW - sp.x, cxMax = ((sp.y > 840 ? 890 : CW - 24) - halfW) - sp.x;
        const cyMin = 260 + halfH - sp.y, cyMax = 1210 - halfH - sp.y;
        bcx = Math.max(cxMin, Math.min(cxMax, 0));
        bcy = Math.max(cyMin, Math.min(cyMax, 0));
        bctx2.translate(bcx, bcy);
        bctx2.shadowColor = 'rgba(0,0,0,0.30)'; bctx2.shadowBlur = 0; bctx2.shadowOffsetX = 5; bctx2.shadowOffsetY = 6;
        roundRectPath(bctx2, -bw / 2, -bh / 2, bw, bh, 20); bctx2.fillStyle = '#FF8FA3'; bctx2.fill();
        bctx2.shadowColor = 'transparent';
        bctx2.lineWidth = 5; bctx2.strokeStyle = '#ffffff'; roundRectPath(bctx2, -bw / 2, -bh / 2, bw, bh, 20); bctx2.stroke();
        bctx2.fillStyle = '#ffffff'; bctx2.textAlign = 'center'; bctx2.textBaseline = 'middle';
        bctx2.fillText(act.text, 0, 2);
        bctx2.restore();
      }

      // 结尾问句（v4：从 y1660 死区移到字幕带 y≈950；Baloo 800 描边字）
      if (t >= payload.endCapAt) {
        const p = clamp01((t - payload.endCapAt) / 0.35);
        strokeTextMain('how many did you find?', 540, 950, '800 60px "Baloo 2 Variable"', '#fff6e6', 7, p);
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
  // ① 极低房间底噪（AUD2：全频白噪直出 + t=0 硬起振 click → 一阶低通 lp0.05 + 0.5s fade-in）
  {
    let lp = 0;
    addTone(0, TOTAL, 0.028, (tt) => {
      lp += 0.05 * (noise() - lp);
      const g = Math.min(1, tt / 0.5) * 0.5;
      return [lp * g, lp * g];
    });
  }
  // ② 开场 whoosh（噪声 + 下滑正弦）
  addTone(0.35, 0.55, 0.3, (tt) => {
    const env = Math.sin(Math.PI * clamp01(tt / 0.55));
    const f = 700 - 520 * (tt / 0.55);
    const s = noise() * 0.6 * env + Math.sin(2 * Math.PI * f * tt) * 0.5 * env;
    return [s * 0.8, s * 0.8];
  });
  // ③ 倒计时 tick（每秒一记，最后一声高八度 C7=2093；AUD2：旧 1975 实为大七度→改正八度）
  // + 最后 3 秒心跳加速渐强
  for (let k = 0; k < 10; k++) {
    const t0 = HUNT_START + k;
    const f = k === 9 ? 2093 : 1046;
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
    console.log('[init] 揭晓圈位：' + init.marks.map((m) => `${m.assetId}@(${Math.round(m.cx)},${Math.round(m.cy)}) r${Math.round(m.ry)}`).join(' '));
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
    const outMp4 = path.join(OUT_DIR, 'spotdiff-v4.mp4');
    runFfmpeg([
      '-y', '-loglevel', 'error',
      '-framerate', String(FPS), '-i', path.join(FRAME_DIR, 'frame_%05d.jpg'),
      '-i', path.join(OUT_DIR, 'audio.wav'),
      '-c:v', 'libx264', '-preset', 'medium', '-crf', '18', '-pix_fmt', 'yuv420p',
      '-c:a', 'aac', '-b:a', '256k', '-shortest', '-movflags', '+faststart',
      outMp4,
    ]);
    // 探针帧：hunt 全景（难度自查）+ 每处 punch 停留帧
    for (const [sec, name] of [[5.0, 'probe-v4-1-hunt'], ...REVEALS.map((rv, i) => [rv.t + 0.45, `probe-v4-r${i + 1}-${rv.assetId}`])]) {
      runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(sec), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, `${name}.png`)]);
    }
    // 放大裁剪：两处"难"的藏点在 hunt 全景下能否肉眼辨认（新布局坐标手算）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=400:360:543:680,scale=800:720:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-tiny.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '5.0', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=400:360:408:603,scale=800:720:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-two.png')]);
    // FIX3 放大裁剪：揭晓①红圈完整入卡 + 开场字幕对比度 + 便签贴纸化
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(REVEALS[0].t + 0.45), '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=900:810:90:245,scale=1260:1134:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-reveal1.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '1.3', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=780:230:150:895,scale=1560:460:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-subtitle.png')]);
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', '8.6', '-i', outMp4, '-frames:v', '1',
      '-vf', 'crop=420:260:330:295,scale=840:520:flags=neighbor', path.join(OUT_DIR, 'qa-v4-zoom-countdown.png')]);
    // hero 帧：第一处 punch（衣柜倒置推近）
    runFfmpeg(['-y', '-loglevel', 'error', '-ss', String(REVEALS[0].t + 0.45), '-i', outMp4, '-frames:v', '1', path.join(OUT_DIR, 'spotdiff-v4-hero.png')]);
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
