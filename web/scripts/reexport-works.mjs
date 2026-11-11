#!/usr/bin/env node
/**
 * reexport-works.mjs —— works 灰块图黑盒重导出（一次性修复脚本，不入库基建）。
 *
 * 背景（2026-11-11 事故）：works 两作品的 full.png/product.png/thumbs 是在
 * sprite 清单未喂入的会话里导出的，渲染走了 #999999 色块降级轨——文件字节
 * 本身是灰块。本脚本用编辑器自身渲染管线重出图：
 *   1. playwright-core + 本机 Chromium（print-walkthrough.mjs 同款基建）headless
 *   2. 复用 vite dev（5199，已在跑则直接用）
 *   3. 第一个页面 context：往 IndexedDB layerscape-editor.docs 写 SceneDocRecord
 *      （doc = works project_doc 的 scene；persistence.ts:40 形状）
 *   4. 开 /editor?doc=<id>（boot 走 library 恢复 = normalizeProject → 全 sprite 加载）
 *   5. 等 __lsRenderCount 稳定 + 图片解码完成，从 #cv 抓 dataURL
 *   6. 像素多样性校验（防再次灰块：非透明像素中不同颜色 ≥ 50 种）
 *   7. 落盘 web/public/assets/works/<slug>/full.png（设计域 1280x720 2x=2560x1440 由
 *      canvas 原生分辨率决定，随视图当前 zoom——抓图前先点 view-pill 复位视口）
 *
 * 纪律：src/ 只读；只写 web/public/assets/works/ 下的图；不 commit。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const WEB_DIR = path.resolve(SCRIPT_DIR, '..');
const REPO = path.resolve(WEB_DIR, '..');
const VITE_PORT = 5199;
const APP = `http://127.0.0.1:${VITE_PORT}`;
const OUT = path.join(REPO, '.runtime', 'works-reexport');
mkdirSync(OUT, { recursive: true });

const WORKS = [
  {
    slug: 'warmth-showcase-room',
    docUrl: '/assets/works/warmth-showcase-room/project_doc.json',
    title: 'Warmth Showcase Room',
  },
  {
    slug: 'cream-candy-room',
    docUrl: '/assets/works/cream-candy-room/project_doc.json',
    title: 'Cream Candy Room',
  },
];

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
    console.log(`[prep] 端口 ${VITE_PORT} 被 PID ${pid} 占用，taskkill`);
    spawnSync('taskkill', ['/T', '/F', '/PID', pid], { shell: true });
  }
}

function chromiumPath() {
  const root = path.join(process.env.LOCALAPPDATA ?? '', 'ms-playwright');
  if (!existsSync(root)) throw new Error('找不到 ms-playwright Chromium 缓存');
  const dirs = require_fs_readdirSync(root).filter((d) => d.startsWith('chromium-')).sort();
  for (const d of dirs.reverse()) {
    const exe = path.join(root, d, 'chrome-win', 'chrome.exe');
    if (existsSync(exe)) return exe;
  }
  throw new Error('Chromium 缓存里没有可用的 chrome.exe');
}
// 顶层 await 环境里 require 不可用，用小 shim
import { readdirSync as _rd } from 'node:fs';
function require_fs_readdirSync(p) { return _rd(p); }

async function waitVite() {
  for (let i = 0; i < 60; i++) {
    try {
      const res = await fetch(`${APP}/`);
      if (res.ok) return;
    } catch { /* not yet */ }
    await new Promise((r) => setTimeout(r, 500));
  }
  throw new Error('vite 60s 未就绪');
}

async function main() {
  // 复用优先：5199 已有 vite 实例（如开发者手动起的热更新服务）直接用，
  // 不杀不抢——杀掉外部实例属于破坏性行为。空闲才自起，结束只杀自己起的。
  const reuse = await (async () => {
    try { const r = await fetch(`${APP}/`); return r.ok; } catch { return false; }
  })();
  let vite = null;
  if (reuse) {
    console.log('[vite] 复用 5199 已有实例');
  } else {
    freePort();
    vite = spawn('npm', ['run', 'dev', '--', '--port', String(VITE_PORT), '--strictPort'], {
      cwd: WEB_DIR, shell: true, stdio: 'pipe',
    });
    vite.stdout.on('data', (d) => { if (String(d).includes('Local:')) console.log('[vite] ready'); });
    await waitVite();
  }
  try {
    const exe = chromiumPath();
    const browser = await pw.chromium.launch({ executablePath: exe, headless: true });

    for (const work of WORKS) {
      console.log(`\n===== ${work.slug} =====`);
      // 1) 先取 project_doc
      const docResp = await fetch(`${APP}${work.docUrl}`);
      if (!docResp.ok) throw new Error(`project_doc 拉取失败 ${docResp.status}`);
      const projectDoc = await docResp.json();
      const docId = `reexport-${work.slug}`;

      // 2) 种子页：写 IndexedDB（同源 + 同 context——playwright browser.newPage()
      //    每次新建隔离 context，IndexedDB 不跨 context 共享；这里每作品一个
      //    显式 context，种子页与编辑器页都在里面）
      const ctx = await browser.newContext({
        viewport: { width: 1600, height: 1000 },
        deviceScaleFactor: 2, // 2x 位图 → canvas 分辨率翻倍（≈原 2560 宽档）
      });
      const seed = await ctx.newPage();
      await seed.goto(`${APP}/editor`, { waitUntil: 'domcontentloaded' });
      const scene = projectDoc; // SceneDocRecord.doc = 完整项目文档（恢复 = normalizeProject(projectDoc) → applyProject，persistence.ts:38）
      await seed.evaluate(async ([id, title, scene]) => {
        const rec = {
          id, title,
          createdAt: Date.now(), updatedAt: Date.now(),
          origin: { kind: 'import', label: title },
          doc: scene,
          envelopeVersion: 1,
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
      }, [docId, work.title, scene]);
      await seed.close();

      // 3) 开 ?doc= 让编辑器自己加载渲染（同 context → 能读到种子库）
      const page = await ctx.newPage();
      page.on('console', (m) => { if (m.type() === 'error') console.log('[console.error]', m.text().slice(0, 160)); });
      await page.goto(`${APP}/editor?doc=${docId}`, { waitUntil: 'domcontentloaded' });
      // 等编辑器挂上 + 渲染若干帧（sprites 解码）
      await page.waitForSelector('#cv', { timeout: 60_000 });
      await page.waitForFunction(() => (window).__lsRenderCount >= 3, { timeout: 60_000 });
      // 等图片解码稳定：连续 2s 内 __lsRenderCount 不再增长
      await page.waitForFunction(() => {
        const w = window;
        w.__lastRC = w.__lastRC ?? w.__lsRenderCount;
        return new Promise((resolve) => setTimeout(() => resolve(w.__lsRenderCount === w.__lastRC), 1500));
      }, { timeout: 30_000 });

      // 3.5) 视口复位（view-pill = zoom1/pan0 → fit 全景，与原 full.png 构图一致）
      await page.evaluate(() => document.getElementById('view-pill')?.click());
      await page.waitForFunction(() => {
        const w = window;
        return new Promise((resolve) => setTimeout(() => resolve(true), 800));
      }, { timeout: 5_000 });

      // 4) 抓 canvas 像素 + 像素多样性校验
      const shot = await page.evaluate(async () => {
        const cv = document.getElementById('cv');
        // 直接抓 canvas 全分辨率位图
        const url = cv.toDataURL('image/png');
        // 页面内校验：抽 2000 点，统计非透明像素的颜色种类
        const ctx = cv.getContext('2d');
        const img = ctx.getImageData(0, 0, cv.width, cv.height);
        const colors = new Set();
        let opaque = 0;
        for (let i = 0; i < 2000; i++) {
          const p = (Math.random() * img.width * img.height) | 0;
          const r = img.data[p * 4], g = img.data[p * 4 + 1], b = img.data[p * 4 + 2], a = img.data[p * 4 + 3];
          if (a > 200) { opaque++; colors.add(`${r >> 3},${g >> 3},${b >> 3}`); }
        }
        return { url, width: cv.width, height: cv.height, opaque, distinct: colors.size };
      });
      console.log(`canvas ${shot.width}x${shot.height} | 不透明采样 ${shot.opaque}/2000 | 颜色种数 ${shot.distinct}`);
      if (shot.distinct < 50) {
        throw new Error(`像素多样性校验失败（distinct=${shot.distinct} < 50）——疑似仍为色块轨，拒绝落盘`);
      }

      // 5) 落盘（dataURL → png）
      const b64 = shot.url.split(',')[1];
      const file = path.join(OUT, `${work.slug}-full.png`);
      writeFileSync(file, Buffer.from(b64, 'base64'));
      console.log(`saved: ${file}`);
      await page.close();
      await ctx.close();
    }

    await browser.close();
    console.log('\n全部作品导出完成 → .runtime/works-reexport/（人工目检后再替换 public）');
  } finally {
    vite.kill();
    spawnSync('taskkill', ['/T', '/F', '/IM', 'node.exe', '/FI', `WINDOWTITLE eq vite-*`], { shell: true });
  }
}
main().catch((e) => { console.error('FATAL', e); process.exit(1); });
