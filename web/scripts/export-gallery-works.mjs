#!/usr/bin/env node
/**
 * export-gallery-works.mjs —— gallery 作品批量出图（2026-11-17 用户造景精选批）。
 *
 * 输入：.runtime/gallery-batch/docs/<uuid>.json（生产 projects 表拉出的 ProjectDoc）
 * 管线：黑盒驱动编辑器导出坞（print-walkthrough 同款基建）——
 *   1. vite dev (5199, 复用优先)
 *   2. 每作品一个 context：往 IndexedDB layerscape-editor.docs 写 SceneDocRecord
 *      （scene-only doc 先补模板基底 background/assets —— 2026-11-17 保存链路
 *      13/15 自带完整货架，2 个老 doc 需要补）
 *   3. 开 /editor?doc=<id> → 等渲染稳定 → view-pill 复位视口
 *   4. 点 #btn-export-pack → ZIP download（导出坞 assertSceneTexturesLoaded
 *      硬校验：纹理缺失拒导——灰块事故的硬堵出口，比抓屏更权威）
 *   5. python -I 解 ZIP 取 full.png（透明底成品图）/product.png/manifest.json
 *   6. 浏览器内后处理：full.png 扫 alpha 包围盒 → 裁切缩放 →
 *      full.webp 1280×1201（保透明，与既有 warmth/cream 口径一致）+
 *      card.webp 546×512（等比缩版封面）；thumbs/NN.png 256px（pack 源图缩放）
 *   7. 像素多样性校验（非透明像素颜色种数 ≥50，防灰块复发）
 *
 * 产物：.runtime/gallery-batch/out/<uuid>/{full.webp, card.webp, thumbs/, meta.json}
 * 纪律：web/src/ 只读；web/public/assets/works/ 只读（站点接入由主会话另行处理）。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readdirSync, writeFileSync, readFileSync, statSync, rmSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const WEB_DIR = path.resolve(SCRIPT_DIR, '..');
const REPO = path.resolve(WEB_DIR, '..');
const DOCS_DIR = path.join(REPO, '.runtime', 'gallery-batch', 'docs');
const OUT_DIR = path.join(REPO, '.runtime', 'gallery-batch', 'out');
const TMP_DIR = path.join(REPO, '.runtime', 'gallery-batch', 'tmp');
const VITE_PORT = 5199;
const APP = `http://127.0.0.1:${VITE_PORT}`;

/** 只跑指定 docId（前缀匹配），缺省全批——调试用：node export-gallery-works.mjs 01a1cf76 */
const ONLY = process.argv[2] || '';

/* ---------- 基建（print-walkthrough / reexport-works 同款） ---------- */

function freePort() {
  const r = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
  if (!r.stdout) return;
  const pids = new Set();
  for (const line of r.stdout.split('\n')) {
    if (!line.includes(`:${VITE_PORT}`) || !line.includes('LISTENING')) continue;
    const pid = line.trim().split(/\s+/).pop();
    if (pid && pid !== '0' && pid !== '4') pids.add(pid);
  }
  for (const pid of pids) {
    console.log(`[prep] 端口 ${VITE_PORT} 被 PID ${pid} 占用，taskkill`);
    spawnSync('taskkill', ['/T', '/F', '/PID', pid], { shell: true });
  }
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

function startVite() {
  const child = spawn(`npx vite --port ${VITE_PORT} --strictPort --host 127.0.0.1`, {
    cwd: WEB_DIR, shell: true, stdio: ['ignore', 'pipe', 'pipe'],
  });
  return new Promise((resolve, reject) => {
    let out = '', err = '';
    const timer = setTimeout(() => reject(new Error(`vite 90s 未就绪\nstdout:\n${out}\nstderr:\n${err}`)), 90_000);
    child.stdout.on('data', (c) => { out += c; if (/Local:\s/.test(out) || /ready in/.test(out)) { clearTimeout(timer); resolve(child); } });
    child.stderr.on('data', (c) => { err += c; });
    child.on('exit', (code) => { clearTimeout(timer); reject(new Error(`vite 提前退出（code=${code}）\n${out}\n${err}`)); });
  });
}

function killTree(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill('SIGKILL');
}

/** python（python → py -3 回落）-I 隔离运行：ZIP 是不受信产物 */
function runPython(args) {
  for (const exe of ['python', 'py']) {
    const argv = exe === 'py' ? ['-3', '-I', ...args] : ['-I', ...args];
    const r = spawnSync(exe, argv, { encoding: 'utf8', windowsHide: true });
    if (r.status === 0 && r.stdout) return r.stdout;
    if (r.error && r.error.code === 'ENOENT') continue;
    if (r.error) continue;
    throw new Error(`python 失败: status=${r.status} stderr=${(r.stderr || '').trim()}`);
  }
  throw new Error('无可用 python');
}

/* ---------- 合并公式：scene-only doc 补模板基底 ---------- */

function templateDirFor(doc, docId) {
  // 1) doc 自带 assets[].src → /templates/<tpl>/pack/...
  const src = (doc.assets || [])[0]?.src || '';
  const m = src.match(/templates\/([^/]+)\//);
  if (m) return m[1];
  // 2) scene id → sc_tpl_<tplid>
  const sid = doc.scene?.scene?.id || '';
  if (sid.startsWith('sc_tpl_')) return sid.slice(7);
  // 3) 已知特例：马厩A（sc_nativity_A_*，贴纸全是 nativity piece）
  if (sid.startsWith('sc_nativity')) return 'room_shell_nativity';
  throw new Error(`无法判模板: ${docId} sid=${sid}`);
}

function mergeDoc(raw) {
  // recycleBin 归一（导出坞 scene.json 校验拒收两种历史残留）：
  //   * 历史形态 A：空数组 []（nativity-A 实测）——契约要求 {entries:[]} 对象，
  //     boot 深校验失败会静默落 demo（0 张贴纸→导出按钮禁用）；
  //   * 历史形态 B：{entries:[…]} 里有越界 item（ocean 实测 canvas 853 域外 y）
  //     ——导出期校验拒收「正在生成」。回收站不参与场景渲染/导出（产品语义），
  //     两种情况都直接归一成空回收站。
  if (raw.scene?.scene) {
    raw.scene.scene.recycleBin = { entries: [] };
  }
  if (Array.isArray(raw.assets) && raw.assets.length > 0 && raw.background) {
    return { doc: raw, tplDir: templateDirFor(raw, raw.scene?.scene?.id || '?') };
  }
  const tplDir = templateDirFor(raw, raw.scene?.scene?.id || '?');
  const tpl = JSON.parse(readFileSync(path.join(REPO, 'assets', 'templates', tplDir, 'project.template.json'), 'utf8'));
  if (!tpl.background || !Array.isArray(tpl.assets) || tpl.assets.length === 0) {
    throw new Error(`模板基底缺 background/assets: ${tplDir}`);
  }
  return {
    doc: { background: tpl.background, assetsBase: tpl.assetsBase, assets: tpl.assets, scene: raw.scene },
    tplDir,
  };
}

/* ---------- 主流程 ---------- */

async function main() {
  mkdirSync(OUT_DIR, { recursive: true });
  mkdirSync(TMP_DIR, { recursive: true });

  const docFiles = readdirSync(DOCS_DIR).filter((f) => /^\w{8}-.*\.json$/.test(f) && !f.endsWith('.meta.json'));
  const targets = [];
  for (const f of docFiles) {
    const docId = f.replace(/\.json$/, '');
    if (ONLY && !docId.startsWith(ONLY)) continue;
    const raw = JSON.parse(readFileSync(path.join(DOCS_DIR, f), 'utf8'));
    const { doc, tplDir } = mergeDoc(raw);
    targets.push({ docId, tplDir, doc, items: doc.scene?.scene?.items || [] });
  }
  console.log(`[prep] ${targets.length} 个作品待渲染（docs=${docFiles.length}${ONLY ? `，only=${ONLY}` : ''}）`);

  const reuse = await (async () => { try { const r = await fetch(`${APP}/`); return r.ok; } catch { return false; } })();
  let vite = null;
  if (reuse) console.log('[vite] 复用 5199 已有实例');
  else { freePort(); vite = await startVite(); console.log('[vite] 已启动'); }

  let browser;
  const summary = [];
  try {
    browser = await pw.chromium.launch({ executablePath: findChromium(), headless: true });

    for (const t of targets) {
      const label = `${t.docId.slice(0, 8)} (${t.tplDir}, ${t.items.length}件)`;
      console.log(`\n===== ${label} =====`);
      const meta = { docId: t.docId, tplDir: t.tplDir, itemsCount: t.items.length, files: [] };
      try {
        const out = await renderOne(browser, t, meta);
        summary.push({ id: t.docId, ok: true, ...out });
      } catch (e) {
        console.error(`[FAIL] ${label}: ${e.message}`);
        meta.error = e.message;
        writeFileSync(path.join(OUT_DIR, t.docId, 'meta.json'), JSON.stringify(meta, null, 2));
        summary.push({ id: t.docId, ok: false, error: e.message });
      }
    }
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }

  console.log('\n===== 汇总 =====');
  for (const s of summary) {
    console.log(`${s.ok ? 'OK  ' : 'FAIL'} ${s.id.slice(0, 8)} ${s.ok ? `${s.fullW}x${s.fullH} distinct=${s.distinct} thumbs=${s.thumbs}` : s.error}`);
  }
  const fails = summary.filter((s) => !s.ok).length;
  console.log(`\n${summary.length - fails}/${summary.length} 成功 → ${OUT_DIR}`);
  if (fails > 0) process.exit(1);
}

/** 单作品：种 IDB → 开编辑器 → 导出 ZIP → 图像后处理 → 落盘 */
async function renderOne(browser, t, meta) {
  const workOut = path.join(OUT_DIR, t.docId);
  rmSync(workOut, { recursive: true, force: true });
  mkdirSync(path.join(workOut, 'thumbs'), { recursive: true });
  const zipDir = path.join(TMP_DIR, t.docId);
  rmSync(zipDir, { recursive: true, force: true });
  mkdirSync(zipDir, { recursive: true });

  const ctx = await browser.newContext({
    viewport: { width: 1600, height: 1000 },
    deviceScaleFactor: 2,
    acceptDownloads: true,
  });
  // 导出登录软门绕过（EditorPage onExportGate：userRef.current!==null 放行）：
  // 路由拦截 /auth/me 返回已登录形状（isAnonymousMe=false 即非 null user）——
  // 零改码；本机无 Go 后端也成立（fulfill 不落代理）。
  await ctx.route('**/auth/me', (route) => route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify({ id: 'u_gallery_export', email: 'gallery-export@localhost', displayName: 'Gallery Export' }),
  }));
  // 登录态成立后 Provider 会拉工作区列表（同样需要真实会话）——伪造一个
  // owner 工作区（Workspace{id,slug,name,plan_code,created_at} + role/role_perms）。
  await ctx.route('**/api/workspaces', (route) => route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify([{
      id: 'w_gallery_export', slug: 'gallery-export', name: 'Gallery Export',
      plan_code: 'free', created_at: new Date().toISOString(),
      role: 'owner', role_perms: [],
    }]),
  }));
  try {
    // 1) 种子页：写 IndexedDB（doc 已含 background+assets，normalizeProject 直接吃）
    const seed = await ctx.newPage();
    await seed.goto(`${APP}/editor`, { waitUntil: 'domcontentloaded' });
    await seed.evaluate(async ([id, scene]) => {
      const rec = {
        id, title: 'gallery-export',
        createdAt: Date.now(), updatedAt: Date.now(),
        origin: { kind: 'import', label: 'gallery-export' },
        doc: scene, envelopeVersion: 1,
      };
      const db = await new Promise((resolve, reject) => {
        const req = indexedDB.open('layerscape-editor', 1);
        req.onsuccess = () => resolve(req.result);
        req.onerror = () => reject(req.error);
        req.onupgradeneeded = () => {
          const db = req.result;
          if (!db.objectStoreNames.contains('docs')) db.createObjectStore('docs', { keyPath: 'id' });
          if (!db.objectStoreNames.contains('meta')) db.createObjectStore('meta', { keyPath: 'key' });
        };
      });
      await new Promise((resolve, reject) => {
        const tx = db.transaction('docs', 'readwrite');
        tx.objectStore('docs').put(rec);
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
      });
      db.close();
    }, [t.docId, t.doc]);
    await seed.close();

    // 2) 开编辑器等渲染稳定
    const page = await ctx.newPage();
    const httpErrors = [];
    page.on('response', (r) => { if (r.status() >= 400) httpErrors.push(`HTTP ${r.status()} ${r.url()}`); });
    await page.goto(`${APP}/editor?doc=${t.docId}`, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    await page.waitForSelector('#cv', { timeout: 60_000 });
    await page.waitForFunction(() => (window).__lsRenderCount >= 3, { timeout: 60_000 });
    await page.waitForFunction(() => {
      const w = window;
      w.__lastRC = w.__lastRC ?? w.__lsRenderCount;
      return new Promise((resolve) => setTimeout(() => resolve(w.__lsRenderCount === w.__lastRC), 1500));
    }, { timeout: 30_000 });
    if (httpErrors.length > 0) throw new Error(`资源 40x: ${httpErrors.slice(0, 3).join('; ')}`);

    // 3) 导出坞导出（工厂档默认，full.png=透明底成品图；assertSceneTexturesLoaded 硬校验）
    await page.waitForSelector('#export-dock-panel[data-open="true"]', { timeout: 30_000 });
    const btnReady = await page
      .waitForSelector('#btn-export-pack:not([disabled])', { timeout: 30_000 })
      .then(() => true)
      .catch(() => false);
    if (!btnReady) {
      const title = await page.evaluate(() => document.querySelector('#btn-export-pack')?.title ?? '(no btn)');
      const cnt = await page.evaluate(() => (window).__lsRenderCount ?? -1);
      throw new Error(`导出按钮 30s 未解禁（title="${title}" renderCount=${cnt}）`);
    }
    const consoleErrs = [];
    page.on('console', (m) => {
      // panel.notify 落 console.info（st-notify 元素已删）——导出失败原因在这里
      const txt = m.text();
      if (m.type() === 'error') consoleErrs.push(txt.slice(0, 250));
      else if (txt.includes('[editor]')) consoleErrs.push(txt.slice(0, 250));
    });
    const dlPromise = page.waitForEvent('download', { timeout: 180_000 });
    await page.click('#btn-export-pack', { timeout: 10_000 });
    await page.waitForTimeout(1500);
    const busyTxt = await page.evaluate(() => document.querySelector('#btn-export-pack')?.textContent ?? '');
    console.log(`  busy after click: "${busyTxt}"`);
    let download;
    try {
      download = await dlPromise;
    } catch (e) {
      await page.screenshot({ path: path.join(TMP_DIR, 'export-timeout.png'), fullPage: true });
      const dockText = await page.evaluate(() => document.querySelector('#export-dock-panel')?.textContent?.slice(0, 400) ?? '(no dock)');
      throw new Error(`下载超时。busy="${busyTxt}" dock="${dockText}" console=${JSON.stringify(consoleErrs.slice(0, 5))} 截图=${path.join(TMP_DIR, 'export-timeout.png')}`);
    }
    const zipPath = path.join(zipDir, 'pack.zip');
    await download.saveAs(zipPath);
    console.log(`  zip ${statSync(zipPath).size} bytes`);

    // 4) python -I 解 ZIP（列 namelist + 抽 full/product/manifest）
    const listing = runPython(['-c',
      'import zipfile,sys,json;' +
      'z=zipfile.ZipFile(sys.argv[1]); names=z.namelist();' +
      'z.extractall(sys.argv[2]);' +
      'print(json.dumps(names))',
      zipPath, zipDir]);
    const names = JSON.parse(listing.trim().split('\n').pop());
    const fullPngPath = path.join(zipDir, 'full.png');
    if (!existsSync(fullPngPath)) throw new Error(`ZIP 无 full.png: ${names.join(',')}`);
    if (existsSync(path.join(zipDir, 'product.png'))) {
      // product.png 原件存档（详情页 productImage 本期不用，留档备用）
      meta.files.push('zip-product.png');
    }
    if (existsSync(path.join(zipDir, 'manifest.json'))) {
      // manifest 留档：打印信息/贴纸清单的原始真源
      writeFileSync(path.join(workOut, 'zip-manifest.json'), readFileSync(path.join(zipDir, 'manifest.json')));
    }

    // 5) 图像后处理页：页面内解码 full.png（Node 传 base64）→ 包围盒裁切 →
    //    full/card webp；thumbs 从 pack 源图缩 256px。
    const fullB64 = readFileSync(fullPngPath).toString('base64');

    // thumbs 源：assets[].src（doc 自带或模板基底，含 /templates/ 前缀，dev 直服）
    // 【.png → .webp】2026-11-11 WebP 化后伺服面只有 .webp（templates.ts
    // normalizeTemplateSrc 同款规则），老 doc 的 src 是 .png 引用须先迁移。
    const assetIds = t.items.map((it) => it.assetId);
    const srcMap = {};
    for (const a of t.doc.assets || []) {
      let src = a.src || '';
      if (src.startsWith('/templates/') && src.endsWith('.png')) src = src.slice(0, -4) + '.webp';
      srcMap[a.id] = src;
    }

    const out = await page.evaluate(async ([docId, fullB64, assetIds, srcMap]) => {
      const loadImg = (src) => new Promise((resolve, reject) => {
        const img = new Image();
        img.onload = () => resolve(img);
        img.onerror = () => reject(new Error('img load fail: ' + src));
        img.src = src;
      });

      // 5a) full.png 解码 → alpha 包围盒 → 裁切 → full.webp(1280×1201) + card.webp(546×512)
      const img = await loadImg('data:image/png;base64,' + fullB64);
      const c1 = document.createElement('canvas');
      c1.width = img.naturalWidth; c1.height = img.naturalHeight;
      const g1 = c1.getContext('2d', { willReadFrequently: true });
      g1.drawImage(img, 0, 0);
      const data = g1.getImageData(0, 0, c1.width, c1.height).data;
      let minX = c1.width, minY = c1.height, maxX = -1, maxY = -1;
      for (let y = 0; y < c1.height; y++) {
        for (let x = 0; x < c1.width; x++) {
          if (data[(y * c1.width + x) * 4 + 3] > 8) {
            if (x < minX) minX = x; if (x > maxX) maxX = x;
            if (y < minY) minY = y; if (y > maxY) maxY = y;
          }
        }
      }
      if (maxX < 0) throw new Error('full.png 全透明');
      const bw = maxX - minX + 1, bh = maxY - minY + 1;

      const drawScaled = (w, h, quality) => {
        const c = document.createElement('canvas');
        c.width = w; c.height = h;
        const g = c.getContext('2d');
        // 包围盒等比缩放居中到目标画布
        const s = Math.min(w / bw, h / bh);
        const dw = Math.round(bw * s), dh = Math.round(bh * s);
        g.drawImage(c1, minX, minY, bw, bh, Math.round((w - dw) / 2), Math.round((h - dh) / 2), dw, dh);
        return c.toDataURL('image/webp', quality);
      };
      const fullUrl = drawScaled(1280, 1201, 0.9);

      // 像素多样性校验（防灰块；在 full 画布上采样）
      const c2 = document.createElement('canvas');
      c2.width = 1280; c2.height = 1201;
      const g2 = c2.getContext('2d', { willReadFrequently: true });
      g2.drawImage(c1, minX, minY, bw, bh, 0, 0, 1280, 1201);
      const d2 = g2.getImageData(0, 0, 1280, 1201).data;
      const colors = new Set(); let opaque = 0;
      for (let i = 0; i < 3000; i++) {
        const p = (Math.random() * 1280 * 1201) | 0;
        const r = d2[p * 4], gg = d2[p * 4 + 1], b = d2[p * 4 + 2], a = d2[p * 4 + 3];
        if (a > 200) { opaque++; colors.add(`${r >> 3},${gg >> 3},${b >> 3}`); }
      }
      if (colors.size < 50) throw new Error(`像素多样性校验失败 distinct=${colors.size}`);

      // card：full 同包围盒再缩（与 full 同构，546×512）
      const cardUrl = drawScaled(546, 512, 0.8);

      // 5b) thumbs：pack 源图缩 256px PNG（assets[].src 即 /templates/<tpl>/pack/<id>.webp）
      const thumbs = [];
      const seen = new Map();
      let idx = 0;
      for (const aid of assetIds) {
        idx++;
        if (seen.has(aid)) { thumbs.push({ assetId: aid, idx, reuseOf: seen.get(aid) }); continue; }
        const src = srcMap[aid];
        if (!src) { thumbs.push({ assetId: aid, idx, error: 'no src' }); continue; }
        const ti = await loadImg(src);
        const s = 256 / ti.naturalWidth;
        const tc = document.createElement('canvas');
        tc.width = 256; tc.height = Math.round(ti.naturalHeight * s);
        tc.getContext('2d').drawImage(ti, 0, 0, tc.width, tc.height);
        seen.set(aid, idx);
        thumbs.push({ assetId: aid, idx, url: tc.toDataURL('image/png'), w: tc.width, h: tc.height });
      }
      return { fullUrl, cardUrl, thumbs, bw, bh, opaque, distinct: colors.size };
    }, [t.docId, fullB64, assetIds, srcMap]);

    // 6) 落盘
    const put = (name, dataUrl) => {
      writeFileSync(path.join(workOut, name), Buffer.from(dataUrl.split(',')[1], 'base64'));
      meta.files.push(name);
    };
    put('full.webp', out.fullUrl);
    put('card.webp', out.cardUrl);
    let thumbsSaved = 0;
    for (const th of out.thumbs) {
      if (!th.url) continue;
      writeFileSync(path.join(workOut, 'thumbs', String(th.idx).padStart(2, '0') + '.png'),
        Buffer.from(th.url.split(',')[1], 'base64'));
      thumbsSaved++;
    }
    meta.fullW = 1280; meta.fullH = 1201;
    meta.bbox = { w: out.bw, h: out.bh };
    meta.distinctColors = out.distinct;
    meta.thumbs = thumbsSaved;
    meta.itemsCount = t.items.length;
    writeFileSync(path.join(workOut, 'meta.json'), JSON.stringify(meta, null, 2));
    console.log(`  full 1280x1201 (bbox ${out.bw}x${out.bh}) distinct=${out.distinct} thumbs=${thumbsSaved}`);
    return { fullW: 1280, fullH: 1201, distinct: out.distinct, thumbs: thumbsSaved };
  } finally {
    await ctx.close();
    rmSync(zipDir, { recursive: true, force: true });
  }
}

main().catch((e) => { console.error('FATAL', e); process.exit(1); });
