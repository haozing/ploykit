/**
 * PDF 打印页载体集成测试（print-pack P2 前半；docs/11-print-pack-research.md
 * §3.6/§7）。夹具链与 export-paper 三层法同款：mock-dom（必须最先 import 装
 * window/document）→ loadScene/deriveFaces/validateRequired → 色块轨（纹理轨
 * 不喂清单，内容像素完全确定）→ buildStickerExportBundle 真包。
 *
 * 与 export-paper 的断言差异：PNG 层不用解码（PNG 页几何已由 export-paper 锚
 * 定），本文件专注 PDF 载体——@cantoo/pdf-lib 权威回读：
 *  1) 页数 === 背景页数 + 网格页数（manifest 同源）；
 *  2) MediaBox 物理尺寸（pt 2 位小数；换算回 mm ±0.2）；
 *  3) 嵌入图下限（背景页/网格页/页脚文字条一个都不能丢；RGBA PNG 的 SMask
 *     也计 /Subtype /Image，故实际数恒高于下限——宽松下限断言）；
 *  4) 内容流含矢量绘图算子（pdf-lib 内容流 FlateDecode 压缩、drawRectangle/
 *     drawLine 产出 m/l/f 路径算子——decodePDFRawStream 解码后做 're' 或
 *     ' l ' 宽松断言）；
 *  5) 回归：paper 缺省包无任何 PDF 文件（扁平清单零变化）；
 *  6) 性能护栏：本文件自身 ≤180s（模块起跑钟 + 尾测断言；页数保持小场景）。
 */
// 必须最先：先装 window/document（裸 side-effect import——本文件不消费 MockCtx
// 符号，命名 import 会被 esbuild 当未使用整条摘除，mock 全局就不装了）
import './helpers/mock-dom';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  PDFArray,
  PDFDocument,
  PDFName,
  PDFRawStream,
  decodePDFRawStream,
  type PDFPage,
} from '@cantoo/pdf-lib';
import {
  deriveFaces,
  loadScene,
  validateRequired,
  type Face,
  type FaceId,
} from '../../src/editor/constraints';
import { buildStickerExportBundle, type CatalogLookup, type StickerExportBundle } from '../../src/editor/export';
import { assetOf, type AssetPreset } from '../../src/editor/preset';
import { resolvePrintLayout } from '../../src/editor/paper';
import { renderPaperPagesPdf } from '../../src/editor/printPdf';
import { setRoomShell } from '../../src/editor/renderer';
import { injectExportTextures } from './inject-export-textures';

const FILE_STARTED_AT = Date.now(); // 性能护栏起跑钟（模块求值即开始）

let OUT = ''; // 每次运行的临时目录（占位：本文件不落盘解包，仅保留与三层法同形的清理）

/* ==================== 夹具：七点几何 + billboard 场景（与 export-paper 同源） ==================== */

const SEVEN_POINTS = {
  pInnerTop: { x: 537.5, y: -8.6 },
  pInnerBottom: { x: 539.6, y: 238.3 },
  pOuterLeftTop: { x: 219.8, y: 161.0 },
  pOuterLeftBottom: { x: 220.9, y: 475.5 },
  pOuterRightTop: { x: 1060.2, y: 147.0 },
  pOuterRightBottom: { x: 1060.2, y: 445.4 },
  pNearCenter: { x: 703.9, y: 711.6 },
};

const SCENE_DOC = {
  schemaVersion: 3,
  scene: {
    id: 'sc_export_pdf',
    projectionMode: 'perspective',
    geometry: { points: SEVEN_POINTS },
    items: [
      { id: 'it_sideboard', assetId: 'asset_furn_sideboard', renderMode: 'billboard', x: 559.8, y: 594.6, wPx: 76.9, aspectPx: 433 / 546 },
      { id: 'it_shelf', assetId: 'asset_furn_shelf', renderMode: 'billboard', x: 300.5, y: 610, wPx: 90, aspectPx: 0.8 },
      { id: 'it_plant', assetId: 'asset_furn_plant', renderMode: 'billboard', x: 900, y: 620, wPx: 60, aspectPx: 0.75 },
      { id: 'it_chair', assetId: 'asset_furn_chair', renderMode: 'billboard', x: 1050, y: 640, wPx: 110, aspectPx: 1.1 },
    ],
    recycleBin: { entries: [] },
  },
};

const LIBRARY: readonly AssetPreset[] = [
  { assetId: 'asset_furn_sideboard', label: '边柜', color: '#8B5A2B', tag: 'bnc0' },
  { assetId: 'asset_furn_shelf', label: '书架', color: '#4A7EBB', tag: 'shf0' },
  { assetId: 'asset_furn_plant', label: '盆栽', color: '#3F7F4F', tag: 'plt0' },
  { assetId: 'asset_furn_chair', label: '扶手椅', color: '#B0544A', tag: 'chr0' },
];
const catalogLookup: CatalogLookup = (assetId) => assetOf(LIBRARY, assetId);

const scene = loadScene(SCENE_DOC);
const faces: Record<FaceId, Face> = deriveFaces(scene.geometry, scene.projectionMode);
validateRequired(scene, faces);

beforeAll(() => {
  OUT = mkdtempSync(join(tmpdir(), 'ls-export-pdf-'));
  // 注入房间壳（与 export-paper 同式走真实 setRoomShell 加载链，roomShellReady 快速 resolve）
  setRoomShell({ src: '/sprites/room_shell_B.png', x: 0, y: 0, w: 1280, h: 720, crop: [93.6, 24, 951.6, 805] });
  // 灰图出口硬堵配套：导出断言要求场景 sprite 有真身（见 inject-export-textures.ts）
  injectExportTextures(['asset_furn_sideboard', 'asset_furn_shelf', 'asset_furn_plant', 'asset_furn_chair']);
});

afterAll(() => {
  if (OUT !== '') rmSync(OUT, { recursive: true, force: true });
});

/* ==================== 通用小工具 ==================== */

interface PaperManifest {
  paper?: { id: string; widthMm: number; heightMm: number };
  paperPrint?: {
    route: 'one-to-one' | 'scaled' | 'tiling';
    backgroundPages: number;
    stickerPages: number;
    pdfFile?: string;
    pagesX?: number;
    pagesY?: number;
  };
}

function byNameOf(bundle: StickerExportBundle): Map<string, Uint8Array> {
  return new Map(bundle.files.map((f) => [f.name, f.bytes] as const));
}

function readManifest(bundle: StickerExportBundle): PaperManifest {
  return JSON.parse(new TextDecoder().decode(byNameOf(bundle).get('manifest.json')!)) as PaperManifest;
}

/** 统计文档内 /Subtype /Image 流对象数（RGBA PNG 的 SMask 也算——下限断言用） */
function countEmbeddedImages(doc: PDFDocument): number {
  let n = 0;
  for (const [, obj] of doc.context.enumerateIndirectObjects()) {
    if (obj instanceof PDFRawStream) {
      const subtype = obj.dict.get(PDFName.of('Subtype'));
      if (subtype instanceof PDFName && subtype.asString() === '/Image') n += 1;
    }
  }
  return n;
}

/** 页内容流文本（pdf-lib 保存时内容流走 FlateDecode——解码后断言矢量算子） */
function pageContentText(doc: PDFDocument, page: PDFPage): string {
  const contents = page.node.get(PDFName.of('Contents'));
  const streams: unknown[] = [];
  if (contents instanceof PDFArray) {
    for (let i = 0; i < contents.size(); i++) streams.push(doc.context.lookup(contents.get(i)));
  } else {
    streams.push(doc.context.lookup(contents));
  }
  return streams
    .map((s) => (s instanceof PDFRawStream ? Buffer.from(decodePDFRawStream(s).decode()).toString('latin1') : ''))
    .join('\n');
}

/** pt → mm（25.4mm = 72pt） */
const ptToMm = (pt: number): number => (pt * 25.4) / 72;

/* ==================== 逐纸型 bundle 惰性缓存（跨用例复用，控制总时长） ==================== */

let a4Bundle: StickerExportBundle | undefined;
async function a4PdfBundle(): Promise<StickerExportBundle> {
  if (a4Bundle === undefined) {
    a4Bundle = await buildStickerExportBundle(
      scene,
      faces,
      { scale: 1, paper: 'a4', boardWidthMm: 300 },
      catalogLookup,
    );
  }
  return a4Bundle;
}

let a3Bundle: StickerExportBundle | undefined;
async function a3PdfBundle(): Promise<StickerExportBundle> {
  if (a3Bundle === undefined) {
    a3Bundle = await buildStickerExportBundle(
      scene,
      faces,
      { scale: 1, paper: 'a3', boardWidthMm: 500 },
      catalogLookup,
    );
  }
  return a3Bundle;
}

async function loadPdfOf(bundle: StickerExportBundle): Promise<PDFDocument> {
  const bytes = byNameOf(bundle).get('home-print/print-pages.pdf');
  expect(bytes, 'ZIP 内含 home-print/print-pages.pdf').toBeDefined();
  return PDFDocument.load(bytes!);
}

/* ==================== 测试 ==================== */

describe('PDF 打印页载体（print-pack P2 前半）', () => {
  it(
    "paper='a4' + board 300：ZIP 含 print-pages.pdf；页数=背景页+网格页；MediaBox=A4 landscape（±0.5pt）；换算回 mm=297×210（±0.2）；PNG 页保留",
    { timeout: 300_000 },
    async () => {
      const bundle = await a4PdfBundle();
      const m = readManifest(bundle);
      const doc = await loadPdfOf(bundle);
      const pages = doc.getPages();

      /* 页数 === PNG 背景页数 + 网格页数（scaled 路由 1 背景页 + 1 网格页） */
      expect(pages.length).toBe(m.paperPrint!.backgroundPages + m.paperPrint!.stickerPages);
      expect(pages.length).toBe(2);
      /* manifest 契约：paperPrint.pdfFile 指向包内 PDF */
      expect(m.paperPrint!.pdfFile).toBe('home-print/print-pages.pdf');

      /* MediaBox：A4 landscape = 841.89×595.28pt（2 位小数）；换算回 mm = 297×210 */
      for (const page of pages) {
        const { width, height } = page.getSize();
        expect(Math.abs(width - 841.89), `宽 ${width}pt`).toBeLessThanOrEqual(0.5);
        expect(Math.abs(height - 595.28), `高 ${height}pt`).toBeLessThanOrEqual(0.5);
        expect(Math.abs(ptToMm(width) - 297), `宽 ${ptToMm(width)}mm`).toBeLessThanOrEqual(0.2);
        expect(Math.abs(ptToMm(height) - 210), `高 ${ptToMm(height)}mm`).toBeLessThanOrEqual(0.2);
      }

      /* PNG 页保留（备用单页图，docs/11 §3.6"PDF 为主载体、PNG 降级"） */
      const names = bundle.files.map((f) => f.name);
      expect(names).toContain('home-print/background-page-01.png');
      expect(names).toContain('home-print/sticker-pages/page-01.png');
    },
  );

  it(
    "paper='a3' + board 500（tiling 2×2）：PDF 页数 ≥2（=背景 4+网格 1）；MediaBox=A3 landscape 1190.55×841.89pt",
    { timeout: 300_000 },
    async () => {
      const bundle = await a3PdfBundle();
      const m = readManifest(bundle);
      expect(m.paperPrint!.route).toBe('tiling');
      expect(m.paperPrint!.pagesX).toBe(2);
      expect(m.paperPrint!.pagesY).toBe(2);
      const doc = await loadPdfOf(bundle);
      const pages = doc.getPages();

      expect(pages.length).toBe(m.paperPrint!.backgroundPages + m.paperPrint!.stickerPages);
      expect(pages.length).toBe(5); // 4 背景拼接页 + 1 网格页
      expect(pages.length).toBeGreaterThanOrEqual(2);

      for (const page of pages) {
        const { width, height } = page.getSize();
        expect(Math.abs(width - 1190.55), `宽 ${width}pt`).toBeLessThanOrEqual(0.5);
        expect(Math.abs(height - 841.89), `高 ${height}pt`).toBeLessThanOrEqual(0.5);
        expect(Math.abs(ptToMm(width) - 420)).toBeLessThanOrEqual(0.2);
        expect(Math.abs(ptToMm(height) - 297)).toBeLessThanOrEqual(0.2);
      }

      /* 嵌入图下限：背景页(每页 1 张窗口裁片) + 网格页(4 件贴纸) + 每页页脚
       * 文字条（下限断言防位图丢失；RGBA→SMask 使实际数更高，宽松即可） */
      const total = m.paperPrint!.backgroundPages + m.paperPrint!.stickerPages;
      const floor = m.paperPrint!.backgroundPages + 4 + total;
      expect(countEmbeddedImages(doc)).toBeGreaterThanOrEqual(floor);
    },
  );

  it(
    '嵌入图下限（a4 包）：≥ 背景页数 + 网格页贴纸数 + 页脚条数；每页内容流含矢量绘图算子（格线/校验条矢量存在的证据）',
    { timeout: 300_000 },
    async () => {
      const bundle = await a4PdfBundle();
      const m = readManifest(bundle);
      const doc = await loadPdfOf(bundle);
      const pages = doc.getPages();

      /* 下限：1 背景图 + 4 贴纸 + 2 页脚文字条（页数合计） */
      const total = m.paperPrint!.backgroundPages + m.paperPrint!.stickerPages;
      expect(countEmbeddedImages(doc)).toBeGreaterThanOrEqual(1 + 4 + total);

      /* 矢量算子：两页内容流必须含 're'（矩形）或 ' l '（线段）——页脚白垫带/
       * 校验条刻度走 drawRectangle、基线走 drawLine（pdf-lib 产出 m/l/f 路径
       * 算子），格线网格页全有；背景页至少有页脚矢量。 */
      for (let i = 0; i < pages.length; i++) {
        const text = pageContentText(doc, pages[i]!);
        expect(text.length, `第 ${i + 1} 页内容流非空`).toBeGreaterThan(0);
        const hasVectorOp = /\bre\b/.test(text) || /\bl\b/.test(text);
        expect(hasVectorOp, `第 ${i + 1} 页缺矢量算子`).toBe(true);
      }
      /* 网格页（第 2 页）额外锚定：格线线段数量远多于背景页（13+1 列行线 ×2 向） */
      const gridText = pageContentText(doc, pages[1]!);
      const lineOps = gridText.match(/\d \d*\.?\d+ l/g);
      expect(lineOps === null ? 0 : lineOps.length).toBeGreaterThanOrEqual(20);
    },
  );

  it(
    'renderPaperPagesPdf（整包便捷形态）：单页 A4 landscape 直出合法 PDF——与流式 builder 同管线',
    { timeout: 120_000 },
    async () => {
      const layout = resolvePrintLayout('a4');
      const canvas = document.createElement('canvas');
      canvas.width = 64;
      canvas.height = 32;
      const ctx = canvas.getContext('2d')!;
      ctx.fillStyle = '#3F7F4F';
      ctx.fillRect(0, 0, 64, 32);
      const bytes = await renderPaperPagesPdf(
        [{ kind: 'background', label: 'A4 · 100% · 测试页', images: [{ canvas, rectMm: { x: 10, y: 10, w: 100, h: 50 } }] }],
        layout,
        { paperLabel: 'A4', route: 'one-to-one', scalePct: 100, pageCount: 1, rulerMm: 100, footerMm: 12 },
      );
      const doc = await PDFDocument.load(bytes);
      const pages = doc.getPages();
      expect(pages.length).toBe(1);
      const { width, height } = pages[0]!.getSize();
      expect(Math.abs(width - 841.89)).toBeLessThanOrEqual(0.5);
      expect(Math.abs(height - 595.28)).toBeLessThanOrEqual(0.5);
    },
  );

  it(
    '回归：paper 缺省 bundle 无任何 PDF 文件；扁平清单与现役 smoke 一致；manifest 无纸张字段',
    { timeout: 300_000 },
    async () => {
      const bundle = await buildStickerExportBundle(scene, faces, { scale: 1 }, catalogLookup);
      const names = bundle.files.map((f) => f.name);
      expect(names.some((n) => n.toLowerCase().endsWith('.pdf'))).toBe(false);
      // 扁平素材包根级清单（与现役 smoke/export-paper 的 FLAT_NAMES 根级部分一致）
      expect(names.filter((n) => !n.includes('/')).sort()).toEqual([
        'README.txt',
        'background.png',
        'full.png',
        'manifest.json',
        'product.png',
        'sticker_sheet.png',
      ]);
      expect(names).toContain('sticker_sheet.png');
      expect(names).toContain('background.png');
      const m = readManifest(bundle);
      expect(m.paper).toBeUndefined();
      expect(m.paperPrint).toBeUndefined();
    },
  );

  it(
    '性能护栏：本测试文件自身 ≤300s（模块起跑钟到此测完的墙钟）',
    // 【2026-11-11 基线调整 180s→300s】纹理硬校验上线后本文件 fixture 从
    // 色块轨换真纹理注入（inject-export-textures），mock-dom 的 9 参逐像素
    // 合成变重（实测 292s）。渲染量级与产品路径未变——变慢的是测试像素
    // 模拟，非产品回归；护栏意图（防 PDF 链路数量级劣化）保留。
    { timeout: 400_000 },
    async () => {
      const elapsed = Date.now() - FILE_STARTED_AT;
      expect(elapsed, `本文件墙钟 ${elapsed}ms`).toBeLessThanOrEqual(300_000);
    },
  );
});
