#!/usr/bin/env node
/**
 * print-walkthrough.mjs —— 「小屋摆摆」导出坞纸张模式端到端黑盒走查（仓库暂无
 * playwright 基建，本脚本用 playwright-core + 本机 Chromium 缓存跑一次性走查）。
 *
 * 用法（仓库根或任意目录）：
 *   node example/web/scripts/print-walkthrough.mjs（tool-site，cwd=example/web）
 *
 * 流程：
 *   1. 自查并清理 5199 端口残留 → spawn vite（--strictPort）→ stdout 就绪即继续
 *   2. playwright-core chromium（executablePath 指向 %LOCALAPPDATA%\ms-playwright
 *      最新 chromium，不依赖版本匹配）headless 打开 ?project=mini.json
 *   3. 检查表 a–e：三新 section 默认值 / radio 切换 + console error / 导出下载 /
 *      ZIP 条目 + manifest.paperPrint / diecut-lines.pdf 顺带验头
 *   4. 退出码 = 失败项数；人类可读报告 → stdout + %TEMP%\print-walkthrough\report.md
 *
 * 纪律：src/ 只读；本脚本只做观测与断言，不改任何业务代码。
 */
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readdirSync, statSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pw from 'playwright-core';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EDITOR_DIR = path.resolve(SCRIPT_DIR, '..'); // example/web（vite 根）
const OUT_DIR = path.join(process.env.TEMP || os.tmpdir(), 'print-walkthrough');
// 注意：?project= 的值是**项目文档 URL**（boot.ts 原样 fetch，无裸文件名补全）——
// 裸 `?project=mini.json` 会 fetch /mini.json → SPA fallback HTML → 启动报错框。
// 必须给路径：/projects/mini.json（public/projects/mini.json）。
const APP_URL = 'http://127.0.0.1:5199/editor?project=/projects/mini.json';
const VITE_PORT = 5199;
const EXPORT_TIMEOUT_MS = 180_000;

/** ---------- 走查结果收集 ---------- */
const results = [];
function record(id, name, pass, detail = '') {
  results.push({ id, name, pass, detail });
  const tag = pass ? 'PASS' : 'FAIL';
  console.log(`${tag}  [${id}] ${name}`);
  if (detail) console.log(detail.split('\n').map((l) => `      ${l}`).join('\n'));
}
const jsErrors = []; // 全程 console error / pageerror（报告用）
const allConsole = []; // 全程 console（摘要用，只记 error/warning）
const httpErrors = []; // 全程 HTTP >=400 响应（给 "Failed to load resource" 定位 URL）
const setupNotes = []; // 准备阶段记录（报告用）

/** ---------- 端口预检：旧 vite 残留会占口（strictPort 直接失败），先杀 ---------- */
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
    console.log(`[prep] 端口 ${VITE_PORT} 被 PID ${pid} 占用（旧 vite 残留），taskkill /T /F`);
    spawnSync('taskkill', ['/PID', pid, '/T', '/F'], { encoding: 'utf8' });
  }
  if (pids.size > 0) {
    const t0 = Date.now();
    while (Date.now() - t0 < 5000) {
      const chk = spawnSync('netstat', ['-ano'], { encoding: 'utf8' });
      if (!chk.stdout.split('\n').some((l) => l.includes(`:${VITE_PORT}`) && l.includes('LISTENING'))) return;
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 300); // 同步 sleep
    }
  }
}

/** ---------- 起 vite（子进程，stdout 就绪即继续） ---------- */
function startVite() {
  const child = spawn('npx vite --port 5199 --strictPort --host 127.0.0.1', {
    cwd: EDITOR_DIR,
    shell: true, // Windows 下 npx 是 .cmd，必须 shell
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
      reject(new Error(`vite 提前退出（code=${code}）\nstdout:\n${out}\nstderr:\n${err}`));
    });
  });
}

function killTree(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  // shell:true 包了 cmd.exe → 必须 /T 杀整棵树；taskkill 直接 exec（无 shell）不吃 Git Bash 的路径转义
  const r = spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { encoding: 'utf8' });
  if (r.status !== 0) child.kill('SIGKILL');
}

/** ---------- 最新版 Chromium（chrome-win64 / chrome-win 两种布局都认） ---------- */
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
  throw new Error(`ms-playwright 下无可用 chrome.exe（扫描了 ${dirs.join(', ') || '空'}）`);
}

/** ---------- python（python → py -3 回落），-I 隔离运行（ZIP 是不受信产物） ---------- */
function runPython(args) {
  let lastErr = '';
  for (const exe of ['python', 'py']) {
    const argv = exe === 'py' ? ['-3', ...args] : args;
    const r = spawnSync(exe, argv, { encoding: 'utf8', windowsHide: true });
    if (r.status === 0 && r.stdout) return r.stdout;
    if (r.error && r.error.code === 'ENOENT') continue; // 没这个解释器，试下一个
    lastErr = `(${exe}) status=${r.status} stderr=${(r.stderr || '').trim()}`;
    if (r.error) continue; // 其它 spawn 失败也换下一个
    throw new Error(`python 执行失败：${lastErr}`);
  }
  throw new Error(`无可用 python：${lastErr}`);
}

const PY_INSPECT = `
import json, sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
names = z.namelist()
pdf_headers = {}
for n in names:
    if n.endswith('.pdf'):
        with z.open(n) as f:
            pdf_headers[n] = f.read(5).decode('latin-1', 'replace')
manifest = None
if 'manifest.json' in names:
    manifest = json.loads(z.read('manifest.json').decode('utf-8'))
print(json.dumps({'names': names, 'pdfHeaders': pdf_headers, 'manifest': manifest}))
`;

/** ---------- DOM 状态读取 ---------- */
async function readDockState(page) {
  return page.evaluate(() => {
    const radio = (sel) => {
      const el = document.querySelector(sel);
      return el ? { found: true, checked: !!el.checked } : { found: false, checked: false };
    };
    const labels = {
      paperEmpty: radio('label[data-paper=""] input'),
      paperA4: radio('label[data-paper="a4"] input'),
      scale2: radio('label[data-scale="2"] input'),
      scale3: radio('label[data-scale="3"] input'),
      // 【2026-11-08 v2】白边档/板宽已从 UI 撤除（随纸张自动推导，见 exportPanel.ts
      // 文件头）——读数保留但断言只盯纸张+倍率两个交互面。
      tierFactory: radio('label[data-tier="factory"] input'),
      tierHome: radio('label[data-tier="home"] input'),
      board300: radio('label[data-board="300"] input'),
      board420: radio('label[data-board="420"] input'),
    };
    const sectionTexts = [...document.querySelectorAll('#export-dock-panel .exdock-label')]
      .map((e) => (e.textContent || '').trim());
    const panel = document.querySelector('#export-dock-panel');
    return {
      labels,
      sectionTexts,
      panelOpen: panel ? panel.getAttribute('data-open') : null,
      mainBtnDisabled: document.querySelector('#btn-export-pack')?.disabled ?? null,
      mainBtnTitle: document.querySelector('#btn-export-pack')?.title ?? null,
    };
  });
}

/** ---------- 主流程 ---------- */
async function main() {
  mkdirSync(OUT_DIR, { recursive: true });
  const shot = (name) => path.join(OUT_DIR, name);

  console.log(`[prep] 产物目录：${OUT_DIR}`);
  freePort();

  console.log('[prep] 启动 vite (port 5199, strictPort)…');
  const vite = await startVite();
  let browser;
  try {
    const executablePath = findChromium();
    console.log(`[prep] Chromium：${executablePath}`);
    browser = await pw.chromium.launch({ executablePath, headless: true });
    const context = await browser.newContext({
      viewport: { width: 1680, height: 950 },
      acceptDownloads: true,
    });
    const page = await context.newPage();
    page.on('console', (m) => {
      if (m.type() === 'error' || m.type() === 'warning') {
        const loc = m.location()?.url ?? '';
        const line = `[${m.type()}] ${m.text()}${loc ? ` @ ${loc}` : ''}`;
        allConsole.push(line);
        if (m.type() === 'error') jsErrors.push(line);
      }
    });
    page.on('pageerror', (e) => jsErrors.push(`pageerror: ${e.message}`));
    page.on('response', (r) => {
      if (r.status() >= 400) httpErrors.push(`HTTP ${r.status()} ${r.url()}`);
    });

    /* ---- 打开编辑器，等导出坞就绪 ---- */
    console.log(`[step] 打开 ${APP_URL}`);
    await page.goto(APP_URL, { waitUntil: 'domcontentloaded', timeout: 60_000 });
    // 就绪双保险：vite stdout 已就绪，但 HTTP 探活兜底（重跑更稳）
    for (let i = 0; i < 120; i++) {
      try {
        const r = await fetch('http://127.0.0.1:5199/');
        if (r.ok) break;
      } catch { /* 未就绪 */ }
      await page.waitForTimeout(500);
    }
    try {
      await page.waitForSelector('#export-dock-panel[data-open="true"]', { timeout: 60_000 });
    } catch (e) {
      // 快速诊断：boot 失败（如项目 JSON 加载错误）时把页面状态带出来
      const bodyText = await page.evaluate(() => document.body.innerText.slice(0, 500)).catch(() => '(evaluate 失败)');
      await page.screenshot({ path: shot('00-boot-failed.png') }).catch(() => {});
      throw new Error(
        `导出坞 60s 未就绪：${e.message}\n页面文本（前 500 字）：\n${bodyText}\n诊断截图：${shot('00-boot-failed.png')}`,
      );
    }

    /* ---- 准备：mini.json 场景为空（scene.items=[]，黑盒实测主按钮禁用）——
     * 走真实用户流：从左侧物品库逐卡点击上架（每资产 1 件），等主按钮解禁 ---- */
    {
      const btnReady = await page
        .waitForSelector('#btn-export-pack:not([disabled])', { timeout: 5_000 })
        .then(() => true)
        .catch(() => false);
      if (!btnReady) {
        const n = await page.locator('#asset-grid button.asset-card').count();
        if (n === 0) throw new Error('主按钮禁用且物品库货架为空——无法继续导出走查');
        console.log(`[setup] 场景无贴纸（主按钮禁用），从物品库上架 ${n} 件（每卡点击 1 次）…`);
        const cards = page.locator('#asset-grid button.asset-card');
        for (let i = 0; i < n; i++) await cards.nth(i).click({ timeout: 10_000 });
        await page.waitForSelector('#btn-export-pack:not([disabled])', { timeout: 30_000 });
        setupNotes.push(
          `mini.json scene.items 为空（黑盒实测：主按钮禁用态）。已按真实用户流从左侧物品库` +
            `点击上架 ${n} 件（#asset-grid .asset-card 每卡 1 次），主按钮解禁 → 导出走查继续。`,
        );
      } else {
        setupNotes.push('场景已有贴纸（主按钮直接可用），无需上架。');
      }
    }

    /* ---- a. 两个交互面（纸张+倍率）在场 + 默认值 ----
     * 【2026-11-08 v2 契约】白边档/板宽不对用户暴露（随纸张自动推导），
     * UI 只剩「📄 打印纸张」+「📐 导出倍率」两个 section。 */
    const st0 = await readDockState(page);
    await page.screenshot({ path: shot('01-default-dock.png') });
    {
      const d = [];
      let pass = true;
      const need = ['📄 打印纸张', '📐 导出倍率'];
      const missingSec = need.filter((t) => !st0.sectionTexts.some((s) => s.includes(t)));
      if (missingSec.length > 0) {
        pass = false;
        d.push(`缺少 section 标题：${missingSec.join(' / ')}（实际 labels：${JSON.stringify(st0.sectionTexts)}）`);
      } else {
        d.push(`section 标题在场：${need.join(' / ')}`);
      }
      const defChecks = [
        ['paper=""（工厂素材包）', st0.labels.paperEmpty, true],
        ['scale=2（默认 2×）', st0.labels.scale2, true],
      ];
      for (const [name, st, want] of defChecks) {
        if (!st.found) {
          pass = false;
          d.push(`${name}：radio 不存在`);
        } else if (st.checked !== want) {
          pass = false;
          d.push(`${name}：checked=${st.checked}，期望 ${want}`);
        } else {
          d.push(`${name}：默认选中 ✓`);
        }
      }
      if (st0.panelOpen !== 'true') d.push(`注意：panel data-open=${st0.panelOpen}（常开预期 true）`);
      d.push(`截图：${shot('01-default-dock.png')}`);
      record('a', '两个交互面在场且默认值正确（paper=""/scale=2）', pass, d.join('\n'));
    }

    /* ---- b. 切 paper=a4 → 切 scale=3（v2：纸张即切家用白边+板宽推导，无独立档位） ---- */
    {
      const d = [];
      let pass = true;
      const clickAndCheck = async (sel, key, wantChecked, unkey) => {
        await page.click(sel, { timeout: 10_000 });
        const st = await readDockState(page);
        if (!st.labels[key].checked) {
          pass = false;
          d.push(`${sel}：点击后 checked=false`);
        } else {
          d.push(`${sel} → checked=true ✓`);
        }
        if (unkey && st.labels[unkey].checked) {
          pass = false;
          d.push(`${sel}：旧选项 ${unkey} 仍 checked=true`);
        }
        return st;
      };
      await clickAndCheck('label[data-paper="a4"]', 'paperA4', true, 'paperEmpty');
      await clickAndCheck('label[data-scale="3"]', 'scale3', true, 'scale2');
      const stEnd = await clickAndCheck('label[data-paper="a4"]', 'paperA4', true, 'paperEmpty');

      // 全程 console error（favicon 404 这类资源噪音不算 JS 错误，但要在报告注明）
      const realErrors = jsErrors.filter(
        (t) => !/favicon/i.test(t) && !(/^Failed to load resource.*@ .*favicon/i.test(t)),
      );
      if (realErrors.length > 0) {
        pass = false;
        d.push(`console/pageerror（非 favicon 噪音）×${realErrors.length}：\n${realErrors.map((e) => `  - ${e}`).join('\n')}`);
        d.push(`HTTP >=400 响应：\n${httpErrors.map((e) => `  - ${e}`).join('\n') || '  （无）'}`);
      } else {
        d.push(`JS console error：0（全程原始 error ${jsErrors.length} 条，其中 favicon 类资源噪音 ${jsErrors.length - realErrors.length} 条）`);
      }
      d.push(`主按钮 title：${stEnd.mainBtnTitle}`);
      d.push(`截图：${shot('02-after-switch.png')}`);
      await page.screenshot({ path: shot('02-after-switch.png') });
      record('b', 'radio 切换生效（paper=a4 / scale=2→3）且无 JS console error', pass, d.join('\n'));
    }

    /* ---- c. 点导出 → 等 download（180s） ---- */
    let zipPath = '';
    let suggestedName = '';
    {
      const d = [];
      let pass = true;
      const dlPromise = page.waitForEvent('download', { timeout: EXPORT_TIMEOUT_MS });
      await page.click('#btn-export-pack', { timeout: 10_000 });
      await page.waitForTimeout(400); // 抓「正在生成…」busy 态
      const busyTxt = await page.evaluate(() => document.querySelector('#btn-export-pack')?.textContent ?? '');
      await page.screenshot({ path: shot('03-export-busy.png') });
      d.push(`点击后按钮文案：${busyTxt}（busy 态截图：${shot('03-export-busy.png')}）`);
      try {
        const download = await dlPromise;
        suggestedName = download.suggestedFilename();
        zipPath = path.join(OUT_DIR, 'pack.zip');
        await download.saveAs(zipPath);
        const sz = statSync(zipPath).size;
        d.push(`下载成功：${suggestedName} → ${zipPath}（${sz} bytes）`);
        await page.waitForSelector('#export-file-list .exdock-file', { timeout: 30_000 }).catch(() => {});
        await page.screenshot({ path: shot('04-after-export.png') });
        d.push(`导出坞文件清单截图：${shot('04-after-export.png')}`);
      } catch (e) {
        pass = false;
        await page.screenshot({ path: shot('03-export-timeout.png') });
        d.push(`下载超时/失败（${EXPORT_TIMEOUT_MS / 1000}s）：${e.message}\n超时截图：${shot('03-export-timeout.png')}`);
      }
      record('c', '#btn-export-pack 触发浏览器下载（ZIP 落盘）', pass, d.join('\n'));
    }

    /* ---- d. python zipfile 验 ZIP 条目 + manifest.paperPrint ---- */
    if (zipPath) {
      const d = [];
      let pass = true;
      try {
        const stdout = runPython(['-I', '-c', PY_INSPECT, zipPath]);
        const zip = JSON.parse(stdout);
        const names = zip.names;
        d.push(`ZIP 条目（${names.length}）：\n${names.map((n) => `  - ${n}`).join('\n')}`);

        const hasBg = names.some((n) => /^home-print\/background-page-\d+\.png$/.test(n));
        const hasStickerPg = names.includes('home-print/sticker-pages/page-01.png');
        const pdfName = 'home-print/print-pages.pdf';
        const hasPdf = names.includes(pdfName);
        const pdfHead = zip.pdfHeaders[pdfName] ?? '';
        const hasFactory = names.some((n) => n.startsWith('factory/'));
        const hasManifest = names.includes('manifest.json');

        if (!names.some((n) => n.startsWith('home-print/'))) {
          pass = false;
          d.push('FAIL：home-print/ 目录缺失');
        }
        if (!hasBg) {
          pass = false;
          d.push('FAIL：home-print/background-page-XX.png 缺失');
        }
        if (!hasStickerPg) {
          pass = false;
          d.push('FAIL：home-print/sticker-pages/page-01.png 缺失');
        }
        if (!hasPdf || !pdfHead.startsWith('%PDF')) {
          pass = false;
          d.push(`FAIL：${pdfName} ${hasPdf ? `文件头="${pdfHead}"（期望 %PDF 开头）` : '缺失'}`);
        } else {
          d.push(`${pdfName} 在场且 %PDF 头 ✓`);
        }
        if (!hasFactory) {
          pass = false;
          d.push('FAIL：factory/ 目录缺失');
        } else {
          d.push(`factory/ 在场（${names.filter((n) => n.startsWith('factory/')).length} 个文件）`);
        }
        if (!hasManifest) {
          pass = false;
          d.push('FAIL：manifest.json 缺失');
        }

        /* manifest.paperPrint 核对（mini+300mm板@A4 预期 route=scaled、effectiveScale≈0.9567；
         * 以 manifest 自身数值自洽为准，实际值报告中注明） */
        const pp = zip.manifest?.paperPrint;
        if (!pp) {
          pass = false;
          d.push('FAIL：manifest.paperPrint 缺失');
        } else {
          const routeOk = ['one-to-one', 'scaled', 'tiling'].includes(pp.route);
          const scaleOk = typeof pp.effectiveScale === 'number' && pp.effectiveScale > 0 && pp.effectiveScale <= 1.5;
          const pdfFileOk = pp.pdfFile === pdfName;
          const pagesOk = pp.backgroundPages >= 1 && pp.stickerPages >= 1;
          d.push(`paperPrint.route=${pp.route}（${routeOk ? '合法档位' : '非法'}；预期 scaled）`);
          d.push(`paperPrint.effectiveScale=${pp.effectiveScale}（${scaleOk ? '自洽' : '异常'}；预期≈0.9567）`);
          d.push(`paperPrint.backgroundPages=${pp.backgroundPages} stickerPages=${pp.stickerPages}（页数合计 ${pp.backgroundPages + pp.stickerPages}）`);
          d.push(`paperPrint.pdfFile=${pp.pdfFile}（${pdfFileOk ? '与 ZIP 条目一致 ✓' : '与 ZIP 条目不一致'}）`);
          d.push(`paperPrint.effectiveBackgroundWidthMm=${pp.effectiveBackgroundWidthMm} unplacedStickers=${JSON.stringify(pp.unplacedStickers ?? [])}`);
          if (!routeOk || !scaleOk || !pdfFileOk || !pagesOk) pass = false;
          if (pp.route !== 'scaled') d.push(`注意：route=${pp.route} ≠ 预期 scaled（按 spec 以 manifest 自洽为准，此处记录实际值）`);
          if (Math.abs(pp.effectiveScale - 0.9567) > 0.02) d.push(`注意：effectiveScale=${pp.effectiveScale} 偏离预期 0.9567（记录实际值）`);
        }
        d.push(`ZIP 文件名：${suggestedName}`);
      } catch (e) {
        pass = false;
        d.push(`python 校验失败：${e.message}`);
      }
      record('d', 'ZIP 内容（home-print/ 页族+PDF / factory/ / manifest.paperPrint）核对', pass, d.join('\n'));

      /* ---- e. factory/diecut-lines.pdf 顺带验头（可选，不出现不算失败） ---- */
      {
        const d2 = [];
        let pass2 = true;
        try {
          const stdout = runPython(['-I', '-c', PY_INSPECT, zipPath]);
          const zip = JSON.parse(stdout);
          const name = 'factory/diecut-lines.pdf';
          if (zip.names.includes(name)) {
            const head = zip.pdfHeaders[name] ?? '';
            if (head.startsWith('%PDF')) {
              d2.push(`${name} 在场且 %PDF 头 ✓（另一代理的工厂刀线 PDF 新产物）`);
            } else {
              pass2 = false;
              d2.push(`${name} 在场但文件头="${head}"（期望 %PDF 开头）`);
            }
          } else {
            d2.push(`${name} 未出现在本 ZIP（不算失败——该文件属另一代理的工厂刀线集成，未落地则注明）`);
          }
        } catch (e) {
          pass2 = false;
          d2.push(`校验失败：${e.message}`);
        }
        record('e', 'factory/diecut-lines.pdf 粗验 %PDF 头（可选项）', pass2, d2.join('\n'));
      }
    } else {
      record('d', 'ZIP 内容核对', false, 'c 项未拿到下载文件，跳过');
      record('e', 'factory/diecut-lines.pdf 粗验（可选项）', false, 'c 项未拿到下载文件，跳过');
    }

    await browser.close();
    browser = null;
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(vite);
  }

  /* ---- 汇总报告 ---- */
  const failed = results.filter((r) => !r.pass);
  const lines = [];
  lines.push('# 导出坞纸张模式走查报告（print-walkthrough）');
  lines.push('');
  lines.push(`- 时间：${new Date().toLocaleString('zh-CN', { hour12: false })}`);
  lines.push(`- 页面：${APP_URL}`);
  lines.push(`- 结论：${results.length - failed.length}/${results.length} 项通过，退出码 ${failed.length}`);
  lines.push('');
  lines.push('## 准备记录');
  lines.push('');
  for (const n of setupNotes) lines.push(`- ${n}`);
  lines.push('');
  lines.push('| # | 检查项 | 结果 |');
  lines.push('|---|--------|------|');
  for (const r of results) lines.push(`| ${r.id} | ${r.name} | ${r.pass ? 'PASS' : 'FAIL'} |`);
  lines.push('');
  for (const r of results) {
    lines.push(`## [${r.id}] ${r.name} —— ${r.pass ? 'PASS' : 'FAIL'}`);
    lines.push('```');
    lines.push(r.detail || '(无附加明细)');
    lines.push('```');
    lines.push('');
  }
  lines.push('## Console 汇总');
  lines.push('');
  lines.push(`全程 console/pageerror（error 级）：${jsErrors.length} 条`);
  for (const e of jsErrors) lines.push(`- ${e}`);
  lines.push('');
  lines.push(`HTTP >=400 响应：${httpErrors.length} 条`);
  for (const e of httpErrors) lines.push(`- ${e}`);
  const warns = allConsole.filter((l) => l.startsWith('[warning]'));
  if (warns.length > 0) {
    lines.push('');
    lines.push(`console warning：${warns.length} 条（前 10 条）`);
    for (const w of warns.slice(0, 10)) lines.push(`- ${w}`);
  }
  lines.push('');
  lines.push('截图产物：');
  for (const f of readdirSync(OUT_DIR)) if (f.endsWith('.png')) lines.push(`- ${path.join(OUT_DIR, f)}`);
  const report = lines.join('\n');
  writeFileSync(path.join(OUT_DIR, 'report.md'), report, 'utf8');
  console.log('\n========== 报告 ==========');
  console.log(report);
  console.log(`\n报告已写入：${path.join(OUT_DIR, 'report.md')}`);
  process.exit(failed.length);
}

main().catch((e) => {
  console.error('[fatal]', e);
  process.exit(99);
});
