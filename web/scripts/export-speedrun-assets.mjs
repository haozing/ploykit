#!/usr/bin/env node
/**
 * export-speedrun-assets.mjs —— 把 video-speedrun-v4.mjs「贴纸房间速通 any%」的视觉资产
 * 烘焙成 ploykit Video Studio 素材包（结构照抄 export-studio-assets.mjs）。
 *
 * 产物（.runtime/videos/speedrun-pilot/assets/）：
 *   base.jpg            t=0 整帧（v2：计时器数字行擦除版——盒+标签重画，数字留给原生 counter）
 *   placed-NN.png ×30   每件最终位姿（全量 landed − 去掉该件的差分提取）
 *   baloo.woff2         Baloo 2 Variable（v2 fontAssets 首战：计时器数字品牌字体）
 *   still-k.png ×7      WR 定格后整帧快照（礼花/CTA/金计时 stepped 近似）
 *   text-hook/go/penalty.png  三段字效区域裁剪
 *   manifest.json       IR 生成器所需全部时间轴常量 + composite 空间矩形
 *                      （v2：timers=[] 退役，timerShell 携带原生宿主几何/常量）
 *
 * 烘焙前必须已把 web/public/templates/room_shell_A/{shell.webp,shell-1448.webp}
 * 换成 0f3ef48~1 素墙壳（1448 档由旧壳 neighbor 上采样生成）。
 *
 * 用法：node web/scripts/export-speedrun-assets.mjs（vite 端口 5220）
 */
import { spawn, spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'speedrun-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5220;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;

/* ==================== 从 video-speedrun-v4.mjs 提取常量段 ==================== */
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-speedrun-v4.mjs'), 'utf8');
const sliceStart = SRC.indexOf('/* ==================== 时间轴');
const sliceEnd = SRC.indexOf('/* ==================== 页面内逐帧渲染器');
if (sliceStart < 0 || sliceEnd < 0 || sliceEnd <= sliceStart) throw new Error('常量段提取失败');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'speedrun');
const FRAME_DIR = path.join(OUT_DIR, 'frames');
const VITE_PORT = 5215;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
const DOC_URL = '/templates/room_shell_A/project.template.json';
const LAYOUT_FILE = path.join(ROOT, '.runtime', 'layouts', 'room_shell_A-cozy-full.json');
${SRC.slice(sliceStart, sliceEnd)}`;

globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;

const loadConstants = new Function(`${sliceSrc}
return {
  FPS, GO_AT, ITEM_START, STAGGER, DUR, DROP, RUN_END, MISTAKE_IDX, MISTAKE,
  PENALTY_AT, PENALTY, WR_FINAL, TIMER_SCALE, SPLITS, PB_SPLITS,
  CONFETTI2_AT, END_CAP_AT, FADE_OUT, TOTAL, CARD, PAYLOAD, ITEMS,
};`);
const C = loadConstants();
console.log(`[const] 片长 ${C.TOTAL.toFixed(2)}s | runEnd ${C.RUN_END.toFixed(2)}s | 惩罚 ${C.PENALTY_AT.toFixed(2)}s | splits ${C.SPLITS.map((s) => s.t.toFixed(2)).join('/')}`);

/* ==================== 提取 srPageInit 并注入 __bake 导出口 ==================== */
const vsStart = SRC.indexOf('async function srPageInit');
const vsEnd = SRC.indexOf('/* ==================== 程序化音效');
if (vsStart < 0 || vsEnd < 0) throw new Error('srPageInit 提取失败');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点标记未找到');
vsSrc = vsSrc.replace(INJECT_BEFORE, `window.__bake = {
  loadScene, runPipeline, R, scene0, faces, W, H,
  A, actx, bctx, B, payload, aspects, mapPt,
  itemState, itemsAt, drawComposite,
};
window.__vsReady = true;`);

/* ==================== 进程基建 ==================== */
function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  if (!existsSync(base)) throw new Error(`未找到 Chromium 缓存目录：${base}`);
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) for (const sub of ['chrome-win64', 'chrome-win']) {
    const exe = path.join(base, d, sub, 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('ms-playwright 下无可用 chrome.exe');
}
function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  const m = r.stdout.match(new RegExp(`127.0.0.1:${VITE_PORT}\\s.*LISTENING\\s+(\\d+)`));
  if (m) {
    console.log(`[prep] 端口 ${VITE_PORT} 被 pid ${m[1]} 占用，清理…`);
    spawnSync('taskkill', ['/PID', m[1], '/T', '/F'], { encoding: 'utf8' });
  }
}
function startVite() {
  freePort();
  return new Promise((resolve, reject) => {
    const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
      cwd: path.resolve(SCRIPT_DIR, '..'), shell: true, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let out = '', err = '';
    child.stdout.on('data', (d) => { out += d; });
    child.stderr.on('data', (d) => { err += d; });
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\n${out}\n${err}`)), 90_000);
    const tick = setInterval(() => {
      if (out.includes('ready in') || out.includes(String(VITE_PORT))) {
        clearInterval(tick); clearTimeout(timer); setTimeout(() => resolve(child), 500);
      }
    }, 300);
    child.on('exit', (code) => { clearInterval(tick); clearTimeout(timer); reject(new Error(`vite 提前退出（code=${code}）\n${err}`)); });
  });
}
function stopVite(child) {
  if (!child) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill();
}

/* ==================== 页面侧烘焙函数 ==================== */
async function bakePageFns(page) {
  return page.evaluate(() => {
    const Bk = window.__bake;
    const { loadScene, runPipeline, R, scene0, faces, actx, W, H, EXTRAS_PROXY, payload, aspects, bctx, B, mapPt, itemsAt } = Bk;
    // EXTRAS 在闭包内——drawFrame 需要它，重造一个（原值是全 null/false 常量）
    const EXTRAS = { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null };

    function cropDataUrl(canvas, bbox) {
      const src = canvas.canvas || canvas;
      const c = document.createElement('canvas');
      c.width = bbox.w; c.height = bbox.h;
      c.getContext('2d').drawImage(src, bbox.x, bbox.y, bbox.w, bbox.h, 0, 0, bbox.w, bbox.h);
      return c.toDataURL('image/png');
    }
    function scanBbox(data, w, h, thresh) {
      let minX = w, minY = h, maxX = -1, maxY = -1;
      for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
        if (data[(y * w + x) * 4 + 3] > thresh) {
          if (x < minX) minX = x; if (x > maxX) maxX = x;
          if (y < minY) minY = y; if (y > maxY) maxY = y;
        }
      }
      return maxX < 0 ? null : { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
    }

    // 渲染 items 子集到 A（设计画布域）
    function renderItems(items) {
      const sc = loadScene({ schemaVersion: 4, scene: { ...scene0, items } });
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.globalCompositeOperation = 'source-over';
      actx.globalAlpha = 1;
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
      return actx.getImageData(0, 0, W, H);
    }
    // t 时刻全部件（含 mistake 幽灵判定用原 itemsAt 语义）
    function statesAt(t, skipIdx) {
      const out = [];
      payload.items.forEach((it, i) => {
        if (i === skipIdx) return;
        if (it.mistake) {
          const m = it.mistake;
          if (t >= m.at && t < m.at + m.dur) {
            out.push(Bk.itemState({ ...it, x: m.x, y: m.y, start: m.at }, t));
            return;
          }
        }
        if (t >= it.start) out.push(Bk.itemState(it, t));
      });
      return out;
    }

    // 逐件透明提取：全量 landed − 去掉该件 的差分（件在壳上，diff 即件本体）
    window.__bakeItem = (i) => {
      const tLand = payload.runEnd + 1; // 全部落定后
      const full = renderItems(statesAt(tLand, -1));
      const rest = renderItems(statesAt(tLand, i));
      const N_PX = W * H;
      const out = document.createElement('canvas'); out.width = W; out.height = H;
      const octx = out.getContext('2d');
      const O = octx.createImageData(W, H);
      let minX = W, minY = H, maxX = -1, maxY = -1;
      for (let p = 0; p < N_PX; p++) {
        const q = p * 4;
        let d = 0;
        for (let c = 0; c < 3; c++) { const dd = Math.abs(full.data[q + c] - rest.data[q + c]); if (dd > d) d = dd; }
        if (d < 6) continue;
        const a = Math.min(1, d / 40);
        for (let c = 0; c < 3; c++) O.data[q + c] = full.data[q + c];
        O.data[q + 3] = Math.round(a * 255);
        const x = p % W, y = (p / W) | 0;
        if (x < minX) minX = x; if (x > maxX) maxX = x;
        if (y < minY) minY = y; if (y > maxY) maxY = y;
      }
      if (maxX < 0) return { empty: true, idx: i };
      octx.putImageData(O, 0, 0);
      const pad = 4;
      minX = Math.max(0, minX - pad); minY = Math.max(0, minY - pad);
      maxX = Math.min(W - 1, maxX + pad); maxY = Math.min(H - 1, maxY + pad);
      const bbox = { x: minX, y: minY, w: maxX - minX + 1, h: maxY - minY + 1 };
      // 设计画布 → composite（z 取 RUN_END 后的静止参考）
      const zRef = 1.0 + 0.06; // 近似末值（ease(1)=1）
      const RW = payload.card.w - 24, RH0 = RW * (859 / 960);
      const rw = RW * zRef, rh = RH0 * zRef;
      const cx = payload.card.x + payload.card.w / 2, cy = payload.card.y + payload.card.h / 2;
      const k = rw / W;
      return {
        dataUrl: cropDataUrl(out, bbox),
        rect: { x: cx - rw / 2 + bbox.x * k, y: cy - rh / 2 + bbox.y * (rh / 859), w: bbox.w * k, h: bbox.h * (rh / 859) },
      };
    };

    // 整帧/区域快照：渲 itemsAt(t) 进 A + drawComposite
    window.__bakeFrame = (t, bbox, format) => {
      const items = statesAt(t, -1);
      renderItems(items);
      const placed = payload.items.filter((it) => t >= it.start + payload.dur).length;
      Bk.drawComposite(t, placed);
      if (bbox) return { dataUrl: cropDataUrl(B, bbox) };
      return { dataUrl: B.toDataURL(format === 'jpeg' ? 'image/jpeg' : 'image/png', 0.92) };
    };
    window.__bakeScan = (t) => {
      // 扫描某区域非背景内容 bbox（用于字效定位核验）
      const items = statesAt(t, -1);
      renderItems(items);
      const placed = payload.items.filter((it) => t >= it.start + payload.dur).length;
      Bk.drawComposite(t, placed);
      return { ok: true };
    };
    return { ok: true };
  });
}

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(ASSET_DIR, { recursive: true, force: true });
  mkdirSync(ASSET_DIR, { recursive: true });
  const t0 = Date.now();

  const PAYLOAD = C.PAYLOAD;
  console.log('[prep] 启动 vite…');
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    total: C.TOTAL, runEnd: C.RUN_END, itemStart: C.ITEM_START, stagger: C.STAGGER, dur: C.DUR,
    goAt: C.GO_AT, penaltyAt: C.PENALTY_AT, endCapAt: C.END_CAP_AT, confetti2At: C.CONFETTI2_AT,
    fadeOut: C.FADE_OUT, wrFinal: C.WR_FINAL, splits: C.SPLITS, card: C.CARD,
    items: [], timers: [], stills: [], texts: {}, base: null,
  };
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('console', (m) => { if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`); });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });

    console.log('[init] 注入页面渲染器…');
    const initFn = new Function('initArgs', `return (${vsSrc})(initArgs);`);
    const init = await page.evaluate(initFn, PAYLOAD);
    if (!init.ok) throw new Error(`页面初始化失败：\n${init.error}`);
    console.log(`[init] ok：画布 ${init.canvas.w}×${init.canvas.h}，${PAYLOAD.items.length} 件`);

    console.log('[bake] 注入烘焙函数…');
    await bakePageFns(page);

    // 1) 底图 t=0（v2 改造：擦掉计时器数字行——原生 counter 宿主要画数字，
    //    底图里的 0:00.00 会双重绘制。壳=盒底+描边+any%/PB 标签行照原样重画，
    //    几何/颜色逐常量照抄 v4 drawComposite：tx672 ty262 tw384 th126 r16，
    //    底 rgba(8,12,26,0.9)，描边 3px rgba(93,255,155,0.55)，Nunito 700 24px。
    //    注意：still-k 定格帧里的金色计时器不动（整帧快照，runEnd 后接管）。）
    console.log('[bake] base.jpg（计时器数字行擦除版）…');
    const TIMER_BOX = { x: 660, y: 250, w: 410, h: 140 };
    {
      const baseR = await page.evaluate(() => window.__bakeFrame(0, null, 'jpeg'));
      const patched = await page.evaluate(async (dataUrl) => {
        const im = new Image();
        await new Promise((res, rej) => { im.onload = res; im.onerror = rej; im.src = dataUrl; });
        const c = document.createElement('canvas');
        c.width = im.width; c.height = im.height;
        const g = c.getContext('2d');
        g.drawImage(im, 0, 0);
        const tx = 672, ty = 262, tw = 384, th = 126, rr = 16;
        g.beginPath();
        if (typeof g.roundRect === 'function') g.roundRect(tx, ty, tw, th, rr);
        else {
          g.moveTo(tx + rr, ty);
          g.arcTo(tx + tw, ty, tx + tw, ty + th, rr); g.arcTo(tx + tw, ty + th, tx, ty + th, rr);
          g.arcTo(tx, ty + th, tx, ty, rr); g.arcTo(tx, ty, tx + tw, ty, rr);
          g.closePath();
        }
        g.fillStyle = 'rgba(8,12,26,0.9)'; g.fill();
        g.lineWidth = 3; g.strokeStyle = 'rgba(93,255,155,0.55)'; g.stroke();
        g.textBaseline = 'alphabetic';
        g.font = '700 24px "Nunito Variable"';
        g.fillStyle = '#7c86ab'; g.textAlign = 'left';
        g.fillText('any%', tx + 20, ty + 34);
        g.fillStyle = '#8b93b8'; g.textAlign = 'right';
        g.fillText('PB 0:31.02', tx + tw - 18, ty + 34);
        return c.toDataURL('image/jpeg', 0.92);
      }, baseR.dataUrl);
      writeFileSync(path.join(ASSET_DIR, 'base.jpg'), Buffer.from(patched.split(',')[1], 'base64'));
      manifest.base = { file: 'base.jpg', rect: { x: 0, y: 0, w: 1080, h: 1920 } };
      manifest.timerShell = {
        // 壳已烘进 base（无独立文件）；这里只携带原生宿主所需的几何/时间轴常量
        box: { x: 672, y: 262, w: 384, h: 126 },
        digitCenter: { x: 672 + 384 / 2, y: 262 + 92 },
        digitFontPx: 58, // Baloo 2 800 58px（原生 .el-text 定 400——字重差如实记录）
        itemStart: C.ITEM_START, runEnd: C.RUN_END, penaltyAt: C.PENALTY_AT,
        penalty: C.PENALTY, wrFinal: C.WR_FINAL,
        timerScale: (C.WR_FINAL - C.PENALTY) / (C.RUN_END - C.ITEM_START),
      };
      manifest.timers = []; // v1 步进快照链退役（字段保留空数组兼容旧读方）
    }

    // 2) 逐件位姿
    for (let i = 0; i < PAYLOAD.items.length; i++) {
      const r = await page.evaluate((idx) => window.__bakeItem(idx), i);
      if (r.empty) { console.warn(`[warn] item ${i} 空`); continue; }
      const file = `placed-${String(i).padStart(2, '0')}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      const it = PAYLOAD.items[i];
      manifest.items.push({
        idx: i, id: it.id, assetId: it.assetId,
        start: Number((it.start + (it.mistake ? 0 : 0)).toFixed(3)), land: Number((it.start + C.DUR).toFixed(3)),
        mistake: !!it.mistake,
        file, rect: r.rect,
      });
      if ((i + 1) % 10 === 0) console.log(`  … ${i + 1}/${PAYLOAD.items.length} 件`);
    }

    // 3) 计时器 v2：原生 counter 链（build-ir 侧）——不再烘 timer-k.png。
    //    壳（盒+标签）已在 base.jpg 擦除重画（见 1）；数字行留给原生 text 宿主。

    // 3b) 品牌字体（fontAssets 首战）：Baloo 2 Variable（原片计时器数字字体）
    //     从 web/node_modules 拷入资产目录；key video/speedrun/baloo.woff2，
    //     IR fontAssets 引用；消费走 family 遮蔽（.el-text 栈第一名
    //     "Noto Sans SC Sub" 同名注册、weight 1 1000 全区间覆盖——探针实证
    //     后声明规则赢，Noto 子集保持 unloaded）。
    {
      const fontSrc = path.join(ROOT, 'web', 'node_modules', '@fontsource-variable', 'baloo-2', 'files', 'baloo-2-latin-wght-normal.woff2');
      copyFileSync(fontSrc, path.join(ASSET_DIR, 'baloo.woff2'));
      manifest.fontAsset = {
        file: 'baloo.woff2', key: 'video/speedrun/baloo.woff2',
        family: 'Noto Sans SC Sub', weight: '1 1000',
      };
    }

    // 4) WR 定格整帧快照 ×7（礼花/CTA stepped）
    const stillTimes = [
      Number((C.RUN_END + 0.12).toFixed(3)),
      Number((C.RUN_END + 0.50).toFixed(3)),
      Number((C.RUN_END + 0.85).toFixed(3)),
      Number((C.RUN_END + 1.20).toFixed(3)),
      Number((C.RUN_END + 1.70).toFixed(3)),
      Number((C.RUN_END + 2.40).toFixed(3)),
      Number((C.RUN_END + 3.10).toFixed(3)),
    ];
    for (const [k, t] of stillTimes.entries()) {
      const r = await page.evaluate((tt) => window.__bakeFrame(tt, null, 'jpeg'), t);
      const file = `still-${k}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.stills.push({ file, rect: { x: 0, y: 0, w: 1080, h: 1920 }, at: t });
    }

    // 5) 字效三件（区域裁剪）
    const textJobs = [
      // [name, t, bbox]
      ['hook', 0.72, { x: 80, y: 890, w: 920, h: 130 }],
      ['go', 0.50, { x: 360, y: 320, w: 360, h: 200 }],
      ['penalty', 4.30, { x: 300, y: 740, w: 420, h: 160 }],
    ];
    for (const [name, t, bbox] of textJobs) {
      const r = await page.evaluate(({ tt, bb }) => window.__bakeFrame(tt, bb), { tt: t, bb: bbox });
      const file = `text-${name}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.texts[name] = { file, rect: bbox, refAt: t };
    }
    manifest.texts.hook.inAt = 0; manifest.texts.hook.outAt = C.ITEM_START + 0.75;
    manifest.texts.go.inAt = C.GO_AT - 0.05; manifest.texts.go.outAt = C.ITEM_START;
    manifest.texts.penalty.inAt = C.PENALTY_AT; manifest.texts.penalty.outAt = C.PENALTY_AT + 1.0;

    // 6) split 弹窗 ×4：每条在其时刻+0.2 后的左下角堆栈区裁剪（含下方已堆的条）
    //    栈顶 y=830 起、每条 62px；第 k 条裁到 y830..(830+(k+1)*62+8)
    for (const [k, s] of C.SPLITS.entries()) {
      const t = Number((s.t + 0.25).toFixed(3));
      const bbox = { x: 14, y: 822, w: 560, h: Math.round(62 * (k + 1) + 24) };
      const r = await page.evaluate(({ tt, bb }) => window.__bakeFrame(tt, bb), { tt: t, bb: bbox });
      const file = `split-${k}.png`;
      writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
      manifest.splitsBake = manifest.splitsBake || [];
      manifest.splitsBake.push({ file, rect: bbox, at: s.t, timer: s.timer, label: s.label });
    }

    writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
    console.log(`[done] 资产包 → ${ASSET_DIR}（${((Date.now() - t0) / 1000).toFixed(0)}s）`);
    if (jsErrors.length > 0) console.log(`[warn] console/pageerror ×${jsErrors.length}（首条：${jsErrors[0]}）`);
  } finally {
    await browser?.close();
    stopVite(vite);
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
