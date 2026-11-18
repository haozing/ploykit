#!/usr/bin/env node
/**
 * export-versus-assets.mjs —— 把「Two Rooms Enter」gingerbread vs dino 旗舰样片
 * （video-versus-v4.mjs）的视觉资产烘焙成 Video Studio IR 可消费的素材包。
 *
 * 与 export-studio-assets.mjs（单房间）的关键差异：
 *   - 双主题双页面：vsPageInit 在两个 page 各注入一份（模块级注册表互不可见，
 *     与原片两页架构一致）；每页一套壳/贴图/引擎实例。
 *   - 分屏几何：两卡各 505px 宽（cardL dx22 / cardR dx553，dy640），位姿矩形
 *     按 k = cardW / W 分别映射。
 *   - 无接触阴影（原片 __renderFrame 无阴影通道）——提取只做差分+洪泛。
 *   - 卡底含进度条轨道（drawSide(0.3)：无队名 pill、fill 为 0）——轨道烘进卡底，
 *     填充条由 IR 原生 shape 表达。
 *
 * 产物（.runtime/videos/versus-pilot/assets/）：
 *   card-g.png / card-d.png    两张空房卡（纸卡+房渲+描边+投影+进度轨道）
 *   g-XX.png / d-XX.png ×15/侧 成片位姿透明 PNG（rect 已映射 composite 空间）
 *   ui-*.png                    字效/UI 静态成品（cap/pill×2/vs/question/badge×2）
 *   manifest.json               IR 生成器所需全部常量与矩形
 */
import { spawn, spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'versus-pilot');
const ASSET_DIR = path.join(PILOT_DIR, 'assets');
const VITE_PORT = 5217;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const SRC = readFileSync(path.join(SCRIPT_DIR, 'video-versus-v4.mjs'), 'utf8');

/* ==================== 提取常量段与 vsPageInit ==================== */
const csStart = SRC.indexOf('/* ==================== 时间轴与装配表');
const csEnd = SRC.indexOf('async function vsPageInit');
if (csStart < 0 || csEnd < 0) throw new Error('常量段边界未找到');
const sliceSrc = `
const SCRIPT_DIR = ${JSON.stringify(path.resolve(SCRIPT_DIR, '..'))} + '/scripts';
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const OUT_DIR = path.join(ROOT, '.runtime', 'videos', 'versus');
const VITE_PORT = 5215;
const PAGE_URL = 'http://127.0.0.1:' + VITE_PORT + '/video-sample.html';
globalThis.__p = 1;
${SRC.slice(csStart, csEnd)}
return { FPS, PAIR_START, PAIR_STAGGER, R_OFFSET, DUR, TIME_AT, VOTE_AT, FADE_OUT, TOTAL,
         GINGER, DINO, PAYLOAD_L, PAYLOAD_R };`;
globalThis.path = path;
globalThis.readFileSync = readFileSync;
globalThis.existsSync = existsSync;
globalThis.mkdirSync = mkdirSync;
globalThis.readdirSync = readdirSync;
globalThis.writeFileSync = writeFileSync;
globalThis.rmSync = rmSync;
const C = new Function(sliceSrc)();
console.log(`[const] 片长 ${C.TOTAL}s @${C.FPS}fps | L=${C.PAYLOAD_L.items.length} 件 R=${C.PAYLOAD_R.items.length} 件 | VS@${C.TIME_AT} vote@${C.VOTE_AT}`);

const vsStart = SRC.indexOf('async function vsPageInit');
const vsEnd = SRC.indexOf('/* ==================== 程序化音效');
if (vsStart < 0 || vsEnd < 0) throw new Error('vsPageInit 边界未找到');
let vsSrc = SRC.slice(vsStart, vsEnd);
const INJECT_BEFORE = 'window.__vsReady = true;';
if (!vsSrc.includes(INJECT_BEFORE)) throw new Error('注入点未找到');
vsSrc = vsSrc.replace(INJECT_BEFORE, `window.__bake = {
  loadScene, runPipeline, R, scene0, faces, W, H, actx, A, EXTRAS,
  payload, aspects, bctx, B,
  drawSide, drawShared, drawOverlays, drawStickerPill, drawWordLine,
  strokeTextMain, roundRectPath, clamp01, easeOutCubic, easeOutBack, itemState,
};
window.__vsReady = true;`);

/* ==================== 进程基建（同族脚本模式） ==================== */
function findChromium() {
  const base = path.join(process.env.LOCALAPPDATA || '', 'ms-playwright');
  if (!existsSync(base)) throw new Error(`未找到 Chromium 缓存目录：${base}`);
  const dirs = readdirSync(base).filter((d) => /^chromium-\d+$/.test(d)).sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  for (const d of dirs) {
    for (const sub of ['chrome-win64', 'chrome-win']) {
      const exe = path.join(base, d, sub, 'chrome.exe');
      if (existsSync(exe)) return exe;
    }
  }
  throw new Error('ms-playwright 下无可用 chrome.exe');
}
function startVite() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  const m = r.stdout.match(new RegExp(`127.0.0.1:${VITE_PORT}\\s.*LISTENING\\s+(\\d+)`));
  if (m) spawnSync('taskkill', ['/PID', m[1], '/T', '/F'], { encoding: 'utf8' });
  return new Promise((resolve, reject) => {
    const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
      cwd: path.resolve(SCRIPT_DIR, '..'), shell: true, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let out = '', err = '';
    child.stdout.on('data', (d) => { out += d; });
    child.stderr.on('data', (d) => { err += d; });
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\n${out}\n${err}`)), 90_000);
    const tick = setInterval(() => {
      if (out.includes('ready in')) { clearInterval(tick); clearTimeout(timer); setTimeout(() => resolve(child), 500); }
    }, 300);
    child.on('exit', (code) => { clearInterval(tick); clearTimeout(timer); reject(new Error(`vite 退出 code=${code}\n${err}`)); });
  });
}
function stopVite(child) {
  if (!child) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill();
}

/* ==================== 页面侧烘焙函数（每页注入一份） ==================== */
const BAKE_FNS = () => {
  const Bk = window.__bake;
  const { loadScene, runPipeline, R, scene0, faces, actx, W, H, EXTRAS, payload, aspects, cardL, cardR } = Bk;
  const card = payload.side === 'L' ? payload.cardL : payload.cardR;
  const kMap = payload.cardW / W;

  function renderSubset(items) {
    const states = items.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
    const doc = { schemaVersion: 4, scene: { ...scene0, items: states } };
    const sc = loadScene(doc);
    const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
    actx.setTransform(1, 0, 0, 1, 0, 0);
    actx.globalCompositeOperation = 'source-over';
    actx.globalAlpha = 1;
    actx.clearRect(0, 0, W, H);
    R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);
    return actx.getImageData(0, 0, W, H);
  }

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

  // 逐件透明提取：差分 + 外域洪泛（低对比内部不抠穿）+ 边缘带分数 alpha
  window.__bakeItem = (i) => {
    const it = payload.items[i];
    const withItem = renderSubset([it]);
    const shell = renderSubset([]);
    const N = W * H;
    const dArr = new Uint8Array(N);
    for (let p = 0; p < N; p++) {
      const q = p * 4;
      let d = 0;
      for (let c = 0; c < 3; c++) {
        const dd = Math.abs(withItem.data[q + c] - shell.data[q + c]);
        if (dd > d) d = dd;
      }
      dArr[p] = d;
    }
    const outside = new Uint8Array(N);
    const stack = [];
    for (let x = 0; x < W; x++) { stack.push(x); stack.push((H - 1) * W + x); }
    for (let y = 0; y < H; y++) { stack.push(y * W); stack.push(y * W + W - 1); }
    while (stack.length > 0) {
      const p = stack.pop();
      if (outside[p] || dArr[p] > 6) continue;
      outside[p] = 1;
      const x = p % W;
      if (x > 0) stack.push(p - 1);
      if (x < W - 1) stack.push(p + 1);
      if (p >= W) stack.push(p - W);
      if (p < N - W) stack.push(p + W);
    }
    const edge = new Uint8Array(N);
    for (let y = 0; y < H; y++) for (let x = 0; x < W; x++) {
      const p = y * W + x;
      if (outside[p]) continue;
      let near = false;
      for (let dy = -1; dy <= 1 && !near; dy++) for (let dx = -1; dx <= 1 && !near; dx++) {
        const nx = x + dx, ny = y + dy;
        if (nx < 0 || ny < 0 || nx >= W || ny >= H) { near = true; break; }
        if (outside[ny * W + nx]) near = true;
      }
      if (near) edge[p] = 1;
    }
    const out = document.createElement('canvas'); out.width = W; out.height = H;
    const octx = out.getContext('2d');
    const O = octx.createImageData(W, H);
    let minX = W, minY = H, maxX = -1, maxY = -1;
    for (let p = 0; p < N; p++) {
      const q = p * 4;
      const d = dArr[p];
      let aItem;
      if (outside[p]) aItem = 0;
      else if (edge[p]) aItem = Math.max(0.35, Math.min(1, d / 60));
      else aItem = 1;
      if (aItem < 0.02) continue;
      O.data[q + 3] = Math.round(aItem * 255);
      for (let c = 0; c < 3; c++) {
        let col;
        if (aItem >= 1) col = withItem.data[q + c];
        else col = (withItem.data[q + c] - shell.data[q + c] * (1 - aItem)) / aItem;
        O.data[q + c] = Math.max(0, Math.min(255, Math.round(col)));
      }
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
    return {
      dataUrl: cropDataUrl(out, bbox),
      rect: { x: card.dx + bbox.x * kMap, y: card.dy + bbox.y * kMap, w: bbox.w * kMap, h: bbox.h * kMap },
    };
  };

  // 卡底：素房渲 + drawSide(0.3)（纸卡+描边+投影+轨道；队名 pill 在 0.3s 未出现、fill=0）
  window.__bakeCard = () => {
    renderSubset([]);
    const { bctx, drawSide, B } = Bk;
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    drawSide(bctx, card, payload.side === 'L' ? 'TEAM GINGER' : 'TEAM DINO',
      payload.side === 'L' ? '#ffb59a' : '#b9d8b0', 0.3);
    const pad = 55;
    const bbox = {
      x: Math.max(0, Math.round(card.dx - pad)), y: Math.max(0, Math.round(card.dy - pad)),
      w: Math.min(1080, Math.round(card.dx + payload.cardW + pad)) - Math.max(0, Math.round(card.dx - pad)),
      h: Math.min(1920, Math.round(card.dy + card.dh + pad + 30)) - Math.max(0, Math.round(card.dy - pad)),
    };
    return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
  };

  // UI 静态成品：清屏后调闭包绘制，扫描 bbox（composite 空间）
  window.__bakeUI = (kind) => {
    const { bctx, strokeTextMain, drawWordLine, drawStickerPill } = Bk;
    bctx.setTransform(1, 0, 0, 1, 0, 0);
    bctx.globalCompositeOperation = 'source-over';
    bctx.globalAlpha = 1;
    bctx.clearRect(0, 0, 1080, 1920);
    if (kind === 'cap') strokeTextMain('two rooms enter.', 540, 300, '600 50px "Nunito Variable"', '#fffdf8', 6, 1);
    else if (kind === 'pillL' || kind === 'pillR') {
      const c = payload.side === 'L' ? payload.cardL : payload.cardR;
      bctx.save();
      bctx.translate(c.dx + payload.cardW / 2, c.dy - 88);
      drawStickerPill(payload.side === 'L' ? 'TEAM GINGER' : 'TEAM DINO',
        payload.side === 'L' ? '#ffb59a' : '#b9d8b0',
        payload.side === 'L' ? -0.035 : 0.035, 1, 1);
      bctx.restore();
    } else if (kind === 'vs') {
      bctx.save();
      bctx.translate(540, 930);
      bctx.beginPath(); bctx.arc(0, 0, 70, 0, Math.PI * 2);
      bctx.fillStyle = '#12172a'; bctx.fill();
      bctx.lineWidth = 6; bctx.strokeStyle = '#ffd66a'; bctx.stroke();
      bctx.font = '900 58px "Baloo 2 Variable"';
      bctx.fillStyle = '#ffd66a'; bctx.textAlign = 'center'; bctx.textBaseline = 'middle';
      bctx.fillText('VS', 0, 2);
      bctx.restore();
    } else if (kind === 'question') {
      drawWordLine('TEAM GINGER or TEAM DINO?', 540, 1100, '800 42px "Baloo 2 Variable"',
        (i) => (i === 1 ? '#ffb59a' : i === 4 ? '#b9d8b0' : '#ffffff'), 8, 1, null, 1);
    } else if (kind === 'badgeG' || kind === 'badgeD') {
      bctx.save();
      bctx.translate(kind === 'badgeG' ? 274 : 785, 1216);
      drawStickerPill(kind === 'badgeG' ? 'TEAM GINGER' : 'TEAM DINO',
        kind === 'badgeG' ? '#ffb59a' : '#b9d8b0',
        kind === 'badgeG' ? -0.05 : 0.05, 1, 1);
      bctx.restore();
    } else throw new Error('unknown ui ' + kind);
    const img = bctx.getImageData(0, 0, 1080, 1920);
    const bbox = scanBbox(img.data, 1080, 1920, 8);
    if (!bbox) return { empty: true };
    return { dataUrl: cropDataUrl(bctx, bbox), rect: bbox };
  };
  return { ok: true };
};

/* ==================== 主流程 ==================== */
async function main() {
  rmSync(ASSET_DIR, { recursive: true, force: true });
  mkdirSync(ASSET_DIR, { recursive: true });
  const t0 = Date.now();
  const initFn = new Function('payload', `return (${vsSrc})(payload);`);
  const vite = await startVite();
  let browser;
  const manifest = {
    generatedAt: new Date().toISOString(),
    fpsOriginal: C.FPS, total: C.TOTAL, dur: C.DUR,
    pairStart: C.PAIR_START, pairStagger: C.PAIR_STAGGER, rOffset: C.R_OFFSET,
    timeAt: C.TIME_AT, voteAt: C.VOTE_AT, fadeOut: C.FADE_OUT,
    cardW: C.PAYLOAD_L.cardW, cardL: C.PAYLOAD_L.cardL, cardR: C.PAYLOAD_R.cardR,
    canvasL: { x: C.GINGER.canvas.x, y: C.GINGER.canvas.y },
    canvasR: { x: C.DINO.canvas.x, y: C.DINO.canvas.y },
    items: [], ui: {}, order: null,
  };
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });

    for (const side of ['L', 'R']) {
      const page = await context.newPage();
      const payload = side === 'L' ? C.PAYLOAD_L : C.PAYLOAD_R;
      const jsErrors = [];
      page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
      await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
      const init = await page.evaluate(initFn, payload);
      if (!init.ok) throw new Error(`[${side}] 页面初始化失败：\n${init.error}`);
      console.log(`[${side}] init ok：画布 ${init.canvas.w}×${init.canvas.h}，${init.count} 件`);
      await page.evaluate(BAKE_FNS);

      // 1) 卡底（含轨道）
      const cardR_ = await page.evaluate(() => window.__bakeCard());
      const cardFile = `card-${side.toLowerCase()}.png`;
      writeFileSync(path.join(ASSET_DIR, cardFile), Buffer.from(cardR_.dataUrl.split(',')[1], 'base64'));
      manifest[`card_${side.toLowerCase()}`] = { file: cardFile, rect: cardR_.rect };

      // 2) 逐件位姿
      for (let i = 0; i < payload.items.length; i++) {
        const r = await page.evaluate((idx) => window.__bakeItem(idx), i);
        if (r.empty) { console.warn(`[warn] ${side} item ${i} 空`); continue; }
        const file = `${side.toLowerCase()}-${String(i + 1).padStart(2, '0')}.png`;
        writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
        const it = payload.items[i];
        manifest.items.push({
          idx: manifest.items.length, side, id: it.id, assetId: it.assetId,
          mode: it.renderMode === 'billboard' ? 'bb' : 'decal',
          start: Number(it.start.toFixed(3)), land: Number((it.start + C.DUR).toFixed(3)),
          file, rect: r.rect, rotationDeg: it.rotationDeg ?? 0,
        });
      }

      // 3) UI（L 页出 pillL；R 页出 pillR；cap/vs/question/badges 用 R 页——字体相同）
      const uis = side === 'R'
        ? ['cap', 'pillR', 'vs', 'question', 'badgeG', 'badgeD']
        : ['pillL'];
      for (const kind of uis) {
        const r = await page.evaluate((w) => window.__bakeUI(w), kind);
        if (r.empty) { console.warn(`[warn] ui ${kind} 空`); continue; }
        const file = `ui-${kind}.png`;
        writeFileSync(path.join(ASSET_DIR, file), Buffer.from(r.dataUrl.split(',')[1], 'base64'));
        manifest.ui[kind] = { file, rect: r.rect };
      }
      if (side === 'R') manifest.order = await page.evaluate(() =>
        window.__bake.payload.items.map((it) => it.id));

      // 4) 文本几何（v2 实验数据，2026-11-18）：cap 一行 / question 逐词的
      //    measureText 宽与中心（字体已加载，与原片 strokeTextMain/drawWordLine
      //    同一闭包）。cap：Nunito 600 50px 居中 (540,300)；question：Baloo 800
      //    42px 居中 (540,1100)，词色 i==1 橙 #ffb59a / i==4 绿 #b9d8b0 / 其余白。
      if (side === 'R') {
        const probe = await page.evaluate(() => {
          const { bctx } = window.__bake;
          const capText = 'two rooms enter.';
          bctx.font = '600 50px "Nunito Variable"';
          const capW = bctx.measureText(capText).width;
          const qText = 'TEAM GINGER or TEAM DINO?';
          const qFont = '800 42px "Baloo 2 Variable"';
          bctx.font = qFont;
          const spaceW = bctx.measureText(' ').width;
          const ws = qText.split(' ').map((w) => ({ w, width: bctx.measureText(w).width }));
          const total = ws.reduce((s, x) => s + x.width, 0) + spaceW * (ws.length - 1);
          let x = 540 - total / 2;
          const wordRects = ws.map((word, i) => {
            const cx = x + word.width / 2;
            x += word.width + spaceW;
            return { text: word.w, cx, w: word.width };
          });
          return {
            cap: { text: capText, font: '600 50px', size: 50, cx: 540, cy: 300, w: capW },
            question: { font: qFont, size: 42, cy: 1100, spaceW, total, wordRects },
          };
        });
        manifest.textGeom = probe;
      }

      jsErrors.length > 0 && console.warn(`[warn] ${side} console ×${jsErrors.length}: ${jsErrors[0]}`);
      await page.close();
    }

    // 5) 品牌字体（fontAssets，照 export-speedrun-assets 首战配方）：Baloo 2
    //    Variable 拷入资产目录，family 遮蔽 "Noto Sans SC Sub"（.el-text 字体栈
    //    第一名）→ 声明规则赢。已知限制如实保留：.el-text 锁 400 字重（原片
    //    question 800/cap 600 均偏细）、无 textAlign、cap 原片 Nunito（遮蔽后
    //    cap 也走 Baloo 字形——字体差记录在案）、无描边/投影（text 无 stroke）。
    {
      const fontSrc = path.join(ROOT, 'web', 'node_modules', '@fontsource-variable', 'baloo-2', 'files', 'baloo-2-latin-wght-normal.woff2');
      copyFileSync(fontSrc, path.join(ASSET_DIR, 'baloo.woff2'));
      manifest.fontAsset = {
        file: 'baloo.woff2', key: 'video/versus/baloo.woff2',
        family: 'Noto Sans SC Sub', weight: '1 1000',
      };
    }

    writeFileSync(path.join(PILOT_DIR, 'manifest.json'), JSON.stringify(manifest, null, 2));
    console.log(`[done] 资产包 → ${ASSET_DIR}（${((Date.now() - t0) / 1000).toFixed(0)}s），items=${manifest.items.length}`);
  } finally {
    await browser?.close();
    stopVite(vite);
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
