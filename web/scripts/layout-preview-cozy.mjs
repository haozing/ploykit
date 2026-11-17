#!/usr/bin/env node
/**
 * layout-preview.mjs —— 布局静态预览器（「像真人摆的」房间布局库验证工具）。
 *
 * 与 video-sample.mjs 同一条引擎驱动链（loadScene → deriveFaces → runPipeline →
 * drawFrame），但**不做动画/音频/MP4**：直接把布局 JSON 里的全部物品以最终位姿
 * 一次性渲染，输出 1080×1920 竖屏合成 PNG（纸卡底、与视频观感一致）+ 960×859
 * 原始房间画布 PNG（缩小排查浮空/穿模用）。
 *
 * 用法：node web/scripts/layout-preview.mjs [layout-a.json layout-b.json ...]
 *   缺省读取 .runtime/layouts/room_shell_A-{cozy-full,airy,salon}.json，
 *   输出 .runtime/layouts/preview-<name>.png 与 raw-<name>.png。
 *
 * 纪律：src/ 只读；vite 端口 5208（与 video-sample 的 5199 隔离）。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..');
const ROOT = path.resolve(EDITOR_DIR, '..');
const LAYOUT_DIR = path.join(ROOT, '.runtime', 'layouts');
const VITE_PORT = 5208;
const PAGE_URL = `http://127.0.0.1:${VITE_PORT}/video-sample.html`;
const DOC_URL = '/templates/room_shell_A/project.template.json';

const DEFAULT_LAYOUTS = ['cozy-full', 'airy', 'salon'].map((n) =>
  path.join(LAYOUT_DIR, `room_shell_A-${n}.json`),
);

const RAW_DOC = JSON.parse(
  readFileSync(path.join(ROOT, 'assets', 'templates', 'room_shell_A', 'project.template.json'), 'utf8'),
);

/* ==================== 页面内静态渲染器（注入 evaluate） ==================== */
async function lpPageInit(payload) {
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

    function roundRectPath(g, x, y, w, h, r) {
      if (typeof g.roundRect === 'function') { g.beginPath(); g.roundRect(x, y, w, h, r); return; }
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
      g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r);
      g.closePath();
    }
    function pill(g, text, cx, cy, font, pad, alpha) {
      g.save(); g.globalAlpha = alpha;
      g.font = font;
      const m = g.measureText(text);
      const w = m.width + pad * 2, h = 76;
      roundRectPath(g, cx - w / 2, cy - h / 2, w, h, h / 2);
      g.fillStyle = 'rgba(255,253,248,0.92)'; g.fill();
      g.lineWidth = 2.5; g.strokeStyle = 'rgba(93,74,48,0.22)'; g.stroke();
      g.fillStyle = '#4a3f2f';
      g.textAlign = 'center'; g.textBaseline = 'middle';
      g.fillText(text, cx, cy + 2);
      g.restore();
    }

    // 静态合成：纸卡 + 房间 + 标签（与 video-sample drawComposite 的卡面几何一致，z=1 不缓推）
    window.__renderStatic = (title, subtitle) => {
      const items = payload.items.map((it) => ({ ...it, aspectPx: aspects[it.assetId] }));
      const doc = { schemaVersion: 4, scene: { ...scene0, items } };
      const sc = loadScene(doc);
      const result = runPipeline({ scene: sc, faces, drag: null, options: { snapEnabled: true } }, { seq: 0, scene: sc });
      actx.setTransform(1, 0, 0, 1, 0, 0);
      actx.clearRect(0, 0, W, H);
      R.drawFrame(actx, result.render, faces, sc, EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, 1);

      const CW = 1080, CH = 1920;
      bctx.setTransform(1, 0, 0, 1, 0, 0);
      bctx.clearRect(0, 0, CW, CH);
      bctx.fillStyle = '#f5efe2';
      bctx.fillRect(0, 0, CW, CH);
      const z = 1.0;
      const dw = 1000 * z, dh = (A.height / A.width) * dw;
      const cx = 540, cy = 930;
      const dx = cx - dw / 2, dy = cy - dh / 2;
      bctx.save();
      bctx.shadowColor = 'rgba(93,74,48,0.20)';
      bctx.shadowBlur = 46; bctx.shadowOffsetY = 20;
      roundRectPath(bctx, dx, dy, dw, dh, 30);
      bctx.fillStyle = '#fffdf8'; bctx.fill();
      bctx.shadowColor = 'transparent';
      bctx.save();
      roundRectPath(bctx, dx, dy, dw, dh, 30); bctx.clip();
      bctx.imageSmoothingQuality = 'high';
      bctx.drawImage(A, dx, dy, dw, dh);
      bctx.restore();
      bctx.lineWidth = 2.5; bctx.strokeStyle = 'rgba(93,74,48,0.16)';
      roundRectPath(bctx, dx + 1.25, dy + 1.25, dw - 2.5, dh - 2.5, 29); bctx.stroke();
      bctx.restore();
      pill(bctx, title, 540, 168, '700 52px system-ui, sans-serif', 34, 1);
      pill(bctx, subtitle, 540, 1802, '500 40px system-ui, sans-serif', 28, 1);
      bctx.save(); bctx.globalAlpha = 0.55;
      bctx.font = '500 27px system-ui, sans-serif';
      bctx.fillStyle = '#4a3f2f'; bctx.textAlign = 'center';
      bctx.fillText('made with sticker scene maker', 540, 1878);
      bctx.restore();
      return {
        composite: B.toDataURL('image/png'),
        raw: A.toDataURL('image/png'),
        count: items.length,
      };
    };
    /* 诊断导出（仅本脚本用）：每个物品的屏幕显示矩形 + 着地点/UV 四角。
     * billboard 与 renderer.ts billboardRectOf 同式；decal 用面 H 投影四角。 */
    window.__dumpProjection = () => {
      const out = [];
      for (const it of payload.items) {
        if (it.renderMode === 'billboard') {
          const aspect = aspects[it.assetId] ?? 1;
          const w = it.wPx, h = w / (aspect > 0 ? aspect : 1);
          const ax = it.flipX === true ? 1 - (it.anchorX ?? 0.5) : (it.anchorX ?? 0.5);
          const ay = it.anchorY ?? 1;
          const gx = it.x, gy = it.y - (it.liftPx ?? 0);
          out.push({
            id: it.id, assetId: it.assetId, kind: 'billboard',
            aspect, wPx: w, hPx: h, gait: { x: gx, y: gy },
            rect: { x0: gx - ax * w, y0: gy - ay * h, x1: gx + (1 - ax) * w, y1: gy + (1 - ay) * h },
          });
        } else {
          const f = faces[it.faceId];
          const map = (u, v) => {
            const w = f.h[6] * u + f.h[7] * v + f.h[8];
            return { x: (f.h[0] * u + f.h[1] * v + f.h[2]) / w, y: (f.h[3] * u + f.h[4] * v + f.h[5]) / w };
          };
          const corners = [[it.u, it.v], [it.u + it.w, it.v], [it.u + it.w, it.v + it.h], [it.u, it.v + it.h]].map(([u, v]) => map(u, v));
          out.push({ id: it.id, assetId: it.assetId, kind: 'decal', faceId: it.faceId, uv: { u: it.u, v: it.v, w: it.w, h: it.h }, corners });
        }
      }
      return out;
    };
    window.__lpReady = true;
    return { ok: true, canvas: { w: W, h: H }, aspects };
  } catch (e) {
    return { ok: false, error: (e && e.stack) || String(e) };
  }
}

/* ==================== 进程基建（复用 video-sample 模式，端口 5208） ==================== */
function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  if (r.status !== 0 && !r.stdout) return;
  const pids = new Set();
  for (const line of r.stdout.split('\n')) {
    if (!line.includes(`:${VITE_PORT}`) || !line.includes('LISTENING')) continue;
    const pid = line.trim().split(/\s+/).pop();
    if (pid && pid !== '0' && pid !== '4') pids.add(pid);
  }
  for (const pid of pids) {
    console.log(`[prep] 端口 ${VITE_PORT} 被 PID ${pid} 占用，taskkill /T /F`);
    spawnSync('taskkill', ['/PID', pid, '/T', '/F'], { encoding: 'utf8' });
  }
}

function startVite() {
  const child = spawn('npx vite --port 5208 --strictPort --host 127.0.0.1', {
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
    child.stderr.on('data', (c) => {
      err += c;
    });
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

function loadLayout(file) {
  const layout = JSON.parse(readFileSync(file, 'utf8'));
  if (!layout || !Array.isArray(layout.items)) throw new Error(`${file}: 缺少 items 数组`);
  if (layout.theme && layout.theme !== 'room_shell_A') throw new Error(`${file}: theme 必须为 room_shell_A`);
  const known = new Set(RAW_DOC.assets.map((a) => a.id));
  for (const it of layout.items) {
    if (!known.has(it.assetId)) throw new Error(`${file}: 未知 assetId ${it.assetId}`);
    if (it.renderMode === 'billboard') {
      if (![it.x, it.y, it.wPx].every((v) => typeof v === 'number' && Number.isFinite(v))) {
        throw new Error(`${file}: billboard ${it.id} 缺少数值位姿`);
      }
    } else if (it.renderMode === 'decal') {
      if (it.faceId !== 'A' && it.faceId !== 'B' && it.faceId !== 'C') throw new Error(`${file}: decal ${it.id} faceId 非法`);
      if (![it.u, it.v, it.w, it.h].every((v) => typeof v === 'number' && Number.isFinite(v))) {
        throw new Error(`${file}: decal ${it.id} 缺少数值 UV`);
      }
      if (it.rotationDeg === undefined) it.rotationDeg = 0;
    } else {
      throw new Error(`${file}: ${it.id} renderMode 非法（billboard|decal）`);
    }
  }
  const uniq = new Set(layout.items.map((it) => it.id));
  if (uniq.size !== layout.items.length) throw new Error(`${file}: id 重复`);
  return layout;
}

function toPayload(layout) {
  return {
    docUrl: DOC_URL,
    docJson: RAW_DOC,
    items: layout.items.map((it) => (it.renderMode === 'billboard'
      ? { ...it, renderMode: 'billboard' }
      : { ...it, renderMode: 'decal', rotationDeg: it.rotationDeg ?? 0 }),
    ),
  };
}

/* ==================== 主流程 ==================== */
async function main() {
  const files = process.argv.slice(2).length > 0 ? process.argv.slice(2) : DEFAULT_LAYOUTS;
  const layouts = files.map((f) => ({ file: path.resolve(f), data: loadLayout(path.resolve(f)) }));
  mkdirSync(LAYOUT_DIR, { recursive: true });
  freePort();
  console.log(`[prep] 启动 vite (port ${VITE_PORT})…`);
  const vite = await startVite();
  let browser;
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });
    const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
    const jsErrors = [];
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('console', (m) => {
      if (m.type() === 'error') jsErrors.push(`console: ${m.text()}`);
    });
    await page.goto(PAGE_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    console.log('[init] 注入静态渲染器…');

    for (const { file, data } of layouts) {
      const name = data.name || path.basename(file, '.json').replace(/^room_shell_A-/, '');
      const payload = toPayload(data);
      const init = await page.evaluate(lpPageInit, payload);
      if (!init.ok) throw new Error(`${name} 页面初始化失败：\n${init.error}`);
      if (process.env.COZY_DUMP === '1') {
        const proj = await page.evaluate(() => window.__dumpProjection());
        const dbgPath = path.join(LAYOUT_DIR, `_polish_tmp`, `${name}.debug.json`);
        mkdirSync(path.dirname(dbgPath), { recursive: true });
        writeFileSync(dbgPath, JSON.stringify({ name, aspects: init.aspects, projection: proj }, null, 2));
        console.log(`[dump] projection → ${dbgPath}`);
      }
      const out = await page.evaluate(
        ({ title, subtitle }) => window.__renderStatic(title, subtitle),
        {
          title: `${name} · ${data.items.length} stickers`,
          subtitle: data.caption || 'a room someone actually lives in',
        },
      );
      if (!out.composite.startsWith('data:image/png')) throw new Error(`${name} 渲染返回异常`);
      const compositePath = path.join(LAYOUT_DIR, `preview-${name}.png`);
      const rawPath = path.join(LAYOUT_DIR, `raw-${name}.png`);
      writeFileSync(compositePath, Buffer.from(out.composite.split(',')[1], 'base64'));
      writeFileSync(rawPath, Buffer.from(out.raw.split(',')[1], 'base64'));
      console.log(`[ok] ${name}: ${out.count} 件 → ${compositePath}`);
      console.log(`       raw → ${rawPath}`);
    }
    const errs = jsErrors.filter((e) => !/favicon/i.test(e));
    if (errs.length > 0) console.log(`[warn] console/pageerror ×${errs.length}（首条：${errs[0]}）`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
