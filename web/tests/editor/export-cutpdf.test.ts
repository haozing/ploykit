/**
 * 工厂刀模 PDF 集成测试（print-pack P2 后半；docs/11-print-pack-research.md
 * §2.4/§3.6/§3.7/§7 CutContour 专色矢量刀线）。夹具链与 export-paper/export-pdf
 * 三层法同款：mock-dom（必须最先 import 装 window/document）→ loadScene/
 * deriveFaces/validateRequired → 色块轨（纹理轨不喂清单）→ buildStickerExport
 * Bundle 真包。
 *
 * 断言法沿用 export-pdf.test.ts 的 PDF 探测写法（@cantoo/pdf-lib 权威回读：
 * decodePDFRawStream 解压内容流 / doc.context 枚举间接对象），另加 cutPdf.ts
 * 单元级直测（cutLinePathsMm 纯函数——ImageData 形状假 alpha 构造，断言刀线
 * 几何包围盒/外内轮廓面积符号，node 环境零 DOM）：
 *  1) paper='a4' + board 300（场景 ≥2 billboard 件）：ZIP 含 factory/
 *     diecut-lines.pdf；页数 === billboard 件数；每页 MediaBox ≈ 该贴纸
 *     mm+10mm 余白（从 manifest sticker 设计尺寸推算，容差 1pt）；
 *  2) 刀线矢量存在：内容流含路径算子（m/l 至少两类）+ 专色着色算子（SCN——
 *     本实现实际走的 Separation 路；品红回落路对应 RG，另测 cutColorKind
 *     回显区分）+ 1pt 线宽（'1 w'）；
 *  3) 专色名：PDF 对象图能找到 /CutContour（context 枚举 + 页 Resources
 *     /ColorSpace /CS0 宽断言）；
 *  4) 刀线几何自洽：单元级直测 cutLinePathsMm——已知尺寸假 alpha 的路径包围
 *     盒 ≈ 贴纸盒（±0.01mm）、外轮廓/内孔鞋带面积符号相反（y 翻转后外<0）、
 *     阈值/简化参数行为；集成侧以"页数+MediaBox+路径算子"三件套兜底；
 *  5) 回归：paper 缺省 → 无 factory/diecut-lines.pdf、无任何 PDF 文件、
 *     manifest 无工厂刀模字段、贴纸无 cutPathNote、README 无刀模段。
 */
// 必须最先：先装 window/document（裸 side-effect import——命名 import 会被
// esbuild 当未使用整条摘除，mock 全局就不装了）
import './helpers/mock-dom';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  PDFArray,
  PDFDict,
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
import {
  buildStickerExportBundle,
  WHITE_BORDER_DESIGN_PX,
  type CatalogLookup,
  type StickerExportBundle,
} from '../../src/editor/export';
import { cutLinePathsMm, DIECUT_MARGIN_MM, startFactoryCutPdf, type CutLinePathMm } from '../../src/editor/cutPdf';
import { assetOf, type AssetPreset } from '../../src/editor/preset';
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
    id: 'sc_export_cutpdf',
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

const BOARD_MM = 300; // 板宽真源（与调用一致）

beforeAll(() => {
  OUT = mkdtempSync(join(tmpdir(), 'ls-export-cutpdf-'));
  // 注入房间壳（与 export-paper 同式走真实 setRoomShell 加载链，roomShellReady 快速 resolve）
  setRoomShell({ src: '/sprites/room_shell_B.png', x: 0, y: 0, w: 1280, h: 720, crop: [93.6, 24, 951.6, 805] });
  // 灰图出口硬堵配套：导出断言要求场景 sprite 有真身（见 inject-export-textures.ts）
  injectExportTextures(['asset_furn_sideboard', 'asset_furn_shelf', 'asset_furn_plant', 'asset_furn_chair']);
});

afterAll(() => {
  if (OUT !== '') rmSync(OUT, { recursive: true, force: true });
});

/* ==================== 通用小工具 ==================== */

interface CutManifest {
  canvas: { designWidth: number; designHeight: number };
  whiteBorderDesignPx: number;
  factoryPdf?: string;
  factoryPdfSpot?: 'CutContour' | 'magenta';
  stickers: Array<{
    file: string;
    designWidthPx: number;
    designHeightPx: number;
    cutPathNote?: string;
  }>;
}

function byNameOf(bundle: StickerExportBundle): Map<string, Uint8Array> {
  return new Map(bundle.files.map((f) => [f.name, f.bytes] as const));
}

function readManifest(bundle: StickerExportBundle): CutManifest {
  return JSON.parse(new TextDecoder().decode(byNameOf(bundle).get('manifest.json')!)) as CutManifest;
}

/** 页内容流文本（pdf-lib 保存时内容流走 FlateDecode——解码后断言矢量算子，
 *  探测写法与 export-pdf.test.ts 同款） */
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

/** 对象图（间接对象序列化文本）里能否找到指定 token（宽断言） */
function objectGraphContains(doc: PDFDocument, token: string): boolean {
  for (const [, obj] of doc.context.enumerateIndirectObjects()) {
    if (String(obj).includes(token)) return true;
  }
  return false;
}

/** pt → mm（25.4mm = 72pt） */
const ptToMm = (pt: number): number => (pt * 25.4) / 72;

/* ---- 单元级直测夹具：ImageData 形状假 alpha（contour.ts MaskLike 契约） ---- */

/** 按 opaque(x,y) 谓词构造 1px=1mm 的假 alpha 掩码（RGBA：不透明=白色） */
function maskOf(w: number, h: number, opaque: (x: number, y: number) => boolean, alpha = 255): { width: number; height: number; data: Uint8Array } {
  const data = new Uint8Array(w * h * 4);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      if (opaque(x, y)) {
        const i = (y * w + x) * 4;
        data[i] = 255;
        data[i + 1] = 255;
        data[i + 2] = 255;
        data[i + 3] = alpha;
      }
    }
  }
  return { width: w, height: h, data };
}

/** 折线包围盒（mm） */
function bboxOf(path: CutLinePathMm): { minX: number; minY: number; maxX: number; maxY: number } {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const p of path.points) {
    minX = Math.min(minX, p.x);
    minY = Math.min(minY, p.y);
    maxX = Math.max(maxX, p.x);
    maxY = Math.max(maxY, p.y);
  }
  return { minX, minY, maxX, maxY };
}

/* ==================== bundle 惰性缓存（跨用例复用，控制总时长） ==================== */

let a4Bundle: StickerExportBundle | undefined;
async function a4CutBundle(): Promise<StickerExportBundle> {
  if (a4Bundle === undefined) {
    a4Bundle = await buildStickerExportBundle(
      scene,
      faces,
      { scale: 1, paper: 'a4', boardWidthMm: BOARD_MM },
      catalogLookup,
    );
  }
  return a4Bundle;
}

async function loadCutPdfOf(bundle: StickerExportBundle): Promise<PDFDocument> {
  const bytes = byNameOf(bundle).get('factory/diecut-lines.pdf');
  expect(bytes, 'ZIP 内含 factory/diecut-lines.pdf').toBeDefined();
  return PDFDocument.load(bytes!);
}

/* ==================== 测试 ==================== */

describe('工厂刀模 PDF（print-pack P2 后半）', () => {
  it(
    "paper='a4' + board 300（≥2 billboard 件）：ZIP 含 factory/diecut-lines.pdf；页数 === billboard 件数；每页 MediaBox ≈ 该贴纸 mm+10mm（±1pt）；manifest/贴纸条目指路",
    { timeout: 300_000 },
    async () => {
      const bundle = await a4CutBundle();
      const m = readManifest(bundle);

      /* 包结构与 manifest 契约：刀模件入 factory/，manifest 指路 */
      const names = bundle.files.map((f) => f.name);
      expect(names).toContain('factory/diecut-lines.pdf');
      expect(m.factoryPdf).toBe('factory/diecut-lines.pdf');
      // 场景 4 件全 billboard（spec 下限 ≥2）
      expect(m.stickers.length).toBe(4);
      expect(m.stickers.length).toBeGreaterThanOrEqual(2);
      // 每贴纸 cutPathNote 指向对应页（文件名引用即可，无逐点坐标）
      m.stickers.forEach((s, i) => {
        expect(s.cutPathNote, `stickers[${i}].cutPathNote`).toContain('factory/diecut-lines.pdf');
        expect(s.cutPathNote!).toContain(`第 ${i + 1} 页`);
      });

      const doc = await loadCutPdfOf(bundle);
      const pages = doc.getPages();
      expect(pages.length).toBe(m.stickers.length);

      /* 每页 MediaBox = 该贴纸成品 mm（设计尺寸含白边 × 板宽换算，manifest 同源）
       * + 四周 5mm 余白（DIECUT_MARGIN_MM）；页序 = billboards 顺序 = stickers 序 */
      const designW = m.canvas.designWidth;
      for (let i = 0; i < pages.length; i++) {
        const s = m.stickers[i]!;
        const wMm = ((s.designWidthPx + 2 * WHITE_BORDER_DESIGN_PX) / designW) * BOARD_MM;
        const hMm = ((s.designHeightPx + 2 * WHITE_BORDER_DESIGN_PX) / designW) * BOARD_MM;
        const expectWpt = (wMm + 2 * DIECUT_MARGIN_MM) * (72 / 25.4);
        const expectHpt = (hMm + 2 * DIECUT_MARGIN_MM) * (72 / 25.4);
        const { width, height } = pages[i]!.getSize();
        expect(Math.abs(width - expectWpt), `第 ${i + 1} 页宽 ${width}pt ≈ ${expectWpt.toFixed(2)}pt`).toBeLessThanOrEqual(1);
        expect(Math.abs(height - expectHpt), `第 ${i + 1} 页高 ${height}pt ≈ ${expectHpt.toFixed(2)}pt`).toBeLessThanOrEqual(1);
        // 换算回 mm 自洽（余白语义直接可读）
        expect(ptToMm(width)).toBeCloseTo(wMm + 10, 1);
        expect(ptToMm(height)).toBeCloseTo(hMm + 10, 1);
      }
    },
  );

  it(
    '刀线矢量存在：每页内容流含路径算子（m/l 至少两类）+ 专色着色算子（本实现走 Separation → SCN；回落路为品红 RG）+ 1pt 线宽',
    { timeout: 300_000 },
    async () => {
      const bundle = await a4CutBundle();
      const doc = await loadCutPdfOf(bundle);
      const pages = doc.getPages();
      for (let i = 0; i < pages.length; i++) {
        const text = pageContentText(doc, pages[i]!);
        expect(text.length, `第 ${i + 1} 页内容流非空`).toBeGreaterThan(0);
        // 路径算子至少两类：m（moveto）+ l（lineto）恒在（h/闭合由 closePath 出）
        expect(/\bm\b/.test(text), `第 ${i + 1} 页缺 m 算子`).toBe(true);
        expect(/\bl\b/.test(text), `第 ${i + 1} 页缺 l 算子`).toBe(true);
        // 本实现实际走的专色路：/CS0 CS 1 SCN（品红回落路对应 '1 0 1 RG'，
        // 两条路由 manifest.factoryPdfSpot + 此处算子双重区分）
        expect(/\/CS0 CS\b/.test(text), `第 ${i + 1} 页缺专色色彩空间算子 CS`).toBe(true);
        expect(/\bSCN\b/.test(text), `第 ${i + 1} 页缺专色着色算子 SCN`).toBe(true);
        expect(text.includes('1 0 1 RG'), `第 ${i + 1} 页不该走品红回落`).toBe(false);
        // 1pt 线宽（docs/11 §3.6 刀线惯例）
        expect(/(^|\s)1 w(\s|$)/.test(text), `第 ${i + 1} 页缺 1pt 线宽`).toBe(true);
        // 无填充：刀线段只描边（无 f/f*/B 填充算子跟在刀线路径后——宽断言：专色
        // 块内不含 fill 算子即可，页面里嵌入图用 Do 不产 f）
        expect(/\bf\*?\b/.test(text), `第 ${i + 1} 页不应有填充算子`).toBe(false);
      }
    },
  );

  it(
    '专色名：PDF 对象图能找到 /CutContour（Separation 数组间接对象）；每页 Resources /ColorSpace /CS0 引用它',
    { timeout: 300_000 },
    async () => {
      const bundle = await a4CutBundle();
      const m = readManifest(bundle);
      expect(m.factoryPdfSpot).toBe('CutContour'); // 本实现走专色路（如实回显）
      const doc = await loadCutPdfOf(bundle);

      // 对象图宽断言：间接对象序列化文本含 /CutContour（[/Separation /CutContour …]）
      expect(objectGraphContains(doc, '/CutContour'), '对象图缺 /CutContour 专色名').toBe(true);

      // 页 Resources：每页 ColorSpace 字典有 CS0 键（指向专色数组间接对象）
      const pages = doc.getPages();
      for (let i = 0; i < pages.length; i++) {
        const resources = pages[i]!.node.Resources();
        expect(resources, `第 ${i + 1} 页 Resources 缺失`).toBeDefined();
        const csDict = resources!.lookupMaybe(PDFName.of('ColorSpace'), PDFDict);
        expect(csDict, `第 ${i + 1} 页 Resources 缺 /ColorSpace`).toBeDefined();
        expect(csDict!.get(PDFName.of('CS0')), `第 ${i + 1} 页 /ColorSpace 缺 /CS0`).toBeDefined();
      }
    },
  );

  it(
    '刀线几何自洽（cutLinePathsMm 单元直测，1px=1mm 假 alpha）：整块外轮廓包围盒=成品盒且面积<0；内缩矩形包围盒随形；环形=外+孔双轮廓符号相反；阈值/简化参数行为',
    { timeout: 120_000 },
    async () => {
      /* 整块不透明：外轮廓包围盒 = 成品盒；y 翻转后外轮廓鞋带面积 < 0 */
      const full = cutLinePathsMm(maskOf(40, 30, () => true), 40, 30);
      expect(full.length).toBe(1);
      const fullBbox = bboxOf(full[0]!);
      expect(fullBbox.minX).toBeCloseTo(0, 3);
      expect(fullBbox.minY).toBeCloseTo(0, 3);
      expect(fullBbox.maxX).toBeCloseTo(40, 3);
      expect(fullBbox.maxY).toBeCloseTo(30, 3);
      expect(full[0]!.signedAreaMm2).toBeCloseTo(-1200, 1); // 40×30 外轮廓（y 向上系）

      /* 内缩矩形（10..30 × 10..20）：刀线包围盒随形（±1mm 规格的严量级 0.01） */
      const inset = cutLinePathsMm(maskOf(40, 30, (x, y) => x >= 10 && x < 30 && y >= 10 && y < 20), 40, 30);
      expect(inset.length).toBe(1);
      const insetBbox = bboxOf(inset[0]!);
      expect(insetBbox.minX).toBeCloseTo(10, 3);
      expect(insetBbox.minY).toBeCloseTo(10, 3);
      expect(insetBbox.maxX).toBeCloseTo(30, 3);
      expect(insetBbox.maxY).toBeCloseTo(20, 3);
      expect(inset[0]!.signedAreaMm2).toBeCloseTo(-200, 1); // 20×10

      /* 环形（中央镂空 10×6）：外轮廓 + 内孔两条，包围盒各随形、面积符号相反 */
      const donut = cutLinePathsMm(
        maskOf(40, 30, (x, y) => !(x >= 15 && x < 25 && y >= 12 && y < 18)),
        40,
        30,
      );
      expect(donut.length).toBe(2);
      const outer = donut.find((p) => p.signedAreaMm2 < 0);
      const hole = donut.find((p) => p.signedAreaMm2 > 0);
      expect(outer, '缺外轮廓（面积<0）').toBeDefined();
      expect(hole, '缺内孔（面积>0）').toBeDefined();
      const outerBbox = bboxOf(outer!);
      const holeBbox = bboxOf(hole!);
      expect(outerBbox.maxX - outerBbox.minX).toBeCloseTo(40, 3);
      expect(holeBbox.minX).toBeCloseTo(15, 3);
      expect(holeBbox.minY).toBeCloseTo(12, 3);
      expect(holeBbox.maxX).toBeCloseTo(25, 3);
      expect(holeBbox.maxY).toBeCloseTo(18, 3);
      expect(hole!.signedAreaMm2).toBeCloseTo(60, 1); // 10×6 内孔

      /* 阈值：alpha=100（低于缺省 128）无轮廓；显式 threshold=100 时有 */
      const faint = maskOf(20, 20, () => true, 100);
      expect(cutLinePathsMm(faint, 20, 20).length).toBe(0);
      expect(cutLinePathsMm(faint, 20, 20, { threshold: 100 }).length).toBe(1);

      /* 简化：simplifyEpsilonMm=0（不简化）直边保留逐像素共线点（周长+闭合标记）；
       * 缺省 0.3mm 吸收共线点只剩角点（6 = 4 角点 + 1 个环形锚点（环形 RDP 的
       * 末锚 ring[m−1]=(0,1)，紧邻起点 1px，垂距超 epsilon 保留）+ 首尾闭合标记） */
      const raw = cutLinePathsMm(maskOf(40, 30, () => true), 40, 30, { simplifyEpsilonMm: 0 });
      expect(raw[0]!.points.length).toBe(141); // 2×(40+30)+1
      const simplified = cutLinePathsMm(maskOf(40, 30, () => true), 40, 30);
      expect(simplified[0]!.points.length).toBe(6); // 4 角点 + 环形末锚 + 闭合标记
    },
  );

  it(
    'cutMaskCanvas 决定刀线几何：印刷光栅只剩内容 alpha 时，刀线仍按"内容+留白"掩膜包围盒（不缩到图案边）',
    { timeout: 120_000 },
    async () => {
      /** 100×100 画布上画一个实心矩形（print 内容 30..70 / mask 留白 15..85） */
      const rectCanvas = (x: number, y: number, w: number, h: number, color: string): HTMLCanvasElement => {
        const c = document.createElement('canvas');
        c.width = 100;
        c.height = 100;
        const ctx = c.getContext('2d') as CanvasRenderingContext2D;
        ctx.fillStyle = color;
        ctx.fillRect(x, y, w, h);
        return c;
      };
      const parsePathBboxPt = (text: string): { minX: number; maxX: number } => {
        const xs: number[] = [];
        for (const m of text.matchAll(/(-?\d+(?:\.\d+)?) (-?\d+(?:\.\d+)?) (?:m|l)\b/g)) {
          xs.push(Number.parseFloat(m[1]!));
        }
        expect(xs.length).toBeGreaterThan(3);
        return { minX: Math.min(...xs), maxX: Math.max(...xs) };
      };
      const toMm = (pt: number): number => (pt * 25.4) / 72;

      const print = rectCanvas(30, 30, 40, 40, '#0000ff');
      const mask = rectCanvas(15, 15, 70, 70, '#000000');

      /* 带掩膜：刀线包围盒 = 15..85 px → 1.5..8.5mm（10mm 成品盒）→ 页内 6.5..13.5mm */
      const withMask = await startFactoryCutPdf();
      await withMask.addSticker({ canvas: print, cutMaskCanvas: mask, widthMm: 10, heightMm: 10 });
      const docMask = await PDFDocument.load(await withMask.finish());
      const bboxMask = parsePathBboxPt(pageContentText(docMask, docMask.getPages()[0]!));
      expect(toMm(bboxMask.minX)).toBeCloseTo(6.5, 0);
      expect(toMm(bboxMask.maxX)).toBeCloseTo(13.5, 0);

      /* 不带掩膜：回退印刷光栅 alpha = 30..70 px → 3..7mm → 页内 8..12mm */
      const noMask = await startFactoryCutPdf();
      await noMask.addSticker({ canvas: print, widthMm: 10, heightMm: 10 });
      const docNoMask = await PDFDocument.load(await noMask.finish());
      const bboxNoMask = parsePathBboxPt(pageContentText(docNoMask, docNoMask.getPages()[0]!));
      expect(toMm(bboxNoMask.minX)).toBeCloseTo(8, 0);
      expect(toMm(bboxNoMask.maxX)).toBeCloseTo(12, 0);
    },
  );

  it(
    '回归：paper 缺省 → 无 factory/diecut-lines.pdf、无任何 PDF 文件；manifest 无工厂刀模字段、贴纸无 cutPathNote、README 无刀模段',
    { timeout: 300_000 },
    async () => {
      const bundle = await buildStickerExportBundle(scene, faces, { scale: 1 }, catalogLookup);
      const names = bundle.files.map((f) => f.name);
      expect(names).not.toContain('factory/diecut-lines.pdf');
      expect(names.some((n) => n.toLowerCase().endsWith('.pdf'))).toBe(false);
      const m = readManifest(bundle);
      expect(m.factoryPdf).toBeUndefined();
      expect(m.factoryPdfSpot).toBeUndefined();
      expect(m.stickers.length).toBe(4);
      for (const s of m.stickers) expect(s.cutPathNote).toBeUndefined();
      const readme = new TextDecoder().decode(byNameOf(bundle).get('README.txt')!);
      expect(readme).not.toContain('diecut-lines.pdf');
      expect(readme).not.toContain('CutContour');
    },
  );

  it(
    'README（纸张模式）：工厂刀模段写明用途与专色（CutContour）；cutColorKind 回显专色路',
    { timeout: 300_000 },
    async () => {
      const bundle = await a4CutBundle();
      const readme = new TextDecoder().decode(byNameOf(bundle).get('README.txt')!);
      expect(readme).toContain('factory/diecut-lines.pdf');
      expect(readme).toContain('工厂刀模页');
      expect(readme).toContain('CutContour');
      expect(readme).toContain('1pt');
      // 品红回落说明句在专色路下不出现（两条路 README 文案可区分）
      expect(readme).not.toContain('纯品红');
    },
  );

  it(
    '性能护栏：本测试文件自身 ≤240s（模块起跑钟到此测完的墙钟）',
    { timeout: 300_000 },
    async () => {
      const elapsed = Date.now() - FILE_STARTED_AT;
      expect(elapsed, `本文件墙钟 ${elapsed}ms`).toBeLessThanOrEqual(240_000);
    },
  );
});
