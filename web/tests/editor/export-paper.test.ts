/**
 * 纸张载体模式集成测试（print-pack 波次2；docs/11-print-pack-research.md §3/§5）。
 *
 * 断言法沿用 export.smoke.test.ts 的三层法（ZIP 契约含 python zipfile 权威解包 /
 * mock-dom 像素级 PNG 解码 / manifest 数值 toBeCloseTo），夹具链与 smoke 同款：
 * loadScene → deriveFaces → validateRequired，纹理轨不喂清单 → 色块轨（内容像素
 * = 目录色，断言完全确定；mock 最近邻光栅无 AA——颜色判定用精确相等，几何断言
 * 用容差/计数）。
 *
 * 用例与任务书测试清单的对应 + 两处已声明偏差：
 *  ① 页面方向：背景页与网格页均断言 3508×2480（A4 横放 IHDR 顺序）。任务书写的
 *     "2480×3508" 是竖放序——但 effectiveScale≈0.9567 只有横放可印区（287mm 宽）
 *     才成立（docs/11 §3.3 背景恒横放），网格页方向由 paper.chooseGridOrientation
 *     给出（A4 两向容量 104 平局 → 取 landscape），故按设计权威断言横放，
 *     {2480,3508} 尺寸集不变；
 *  ② 家用贴纸"首个内容色像素距边 ≈4mm×0.9567"：2026-11-13 起留白透明、浅灰
 *     虚线沿外缘（虚线有段/空，单点可能落空档），故虚线用全周扫描计数判定，
 *     4mm 断言按留白厚度语义测"首个内容色像素距边"（与波1 diecut-cutline.test
 *     的带几何一致）。
 *
 * 其余锚点：paper='' / 缺省 → 文件名清单与现役 smoke 完全一致 + manifest 无纸张
 * 字段（回归锚）；factory/ 与扁平包逐字节一致；网格页目标像素宽 = manifest
 * fraction × 板宽 × effectiveScale × pxPerMm（容差 2px，§3.3 单一换算真源）；
 * 校验条/格线像素计数；tiling 页数与页脚 100% 语义（fillText 捕获——mock 光栅
 * 不渲染文字）；Σ网格页贴纸 + unplaced === billboard 件数（含超大件 unplaced）。
 */
import { MockCtx } from './helpers/mock-dom'; // 必须最先：先装 window/document，再加载应用模块
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { inflateSync } from 'node:zlib';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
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
import { assetOf, type AssetPreset } from '../../src/editor/preset';
import { setRoomShell } from '../../src/editor/renderer';
import { injectExportTextures } from './inject-export-textures';

const HERE = dirname(fileURLToPath(import.meta.url));
const CHECK_ZIP_PY = join(HERE, 'helpers', 'check_zip.py');
let OUT = ''; // 每次运行的临时目录（zip/expected.json 落这里，跑完即清）

/* ---- 页脚文字捕获：mock 光栅 fillText 是 no-op（不产像素），把调用文本记下
 *  供页脚标注断言（缩放比/拼接 i/n/100% 语义）。仅本文件生效（vitest 每文件
 *  独立模块注册表，不泄漏进 smoke）。 ---- */
const fillTextCalls: string[] = [];
MockCtx.prototype.fillText = function (...args: unknown[]): void {
  if (typeof args[0] === 'string') fillTextCalls.push(args[0]);
};

/* ==================== 夹具：七点几何 + billboard 场景（与 smoke 同源） ==================== */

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
    id: 'sc_export_paper',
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

/** 超大件场景（§3.2 超整页兜底）：4 件常规 + 1 件巨型（A4 可印区装不下） */
const GIANT_SCENE_DOC = {
  schemaVersion: 3,
  scene: {
    id: 'sc_export_paper_giant',
    projectionMode: 'perspective',
    geometry: { points: SEVEN_POINTS },
    items: [
      ...SCENE_DOC.scene.items,
      { id: 'it_giant', assetId: 'asset_furn_giant', renderMode: 'billboard', x: 640, y: 400, wPx: 1200, aspectPx: 1.5 },
    ],
    recycleBin: { entries: [] },
  },
};

/** 货架目录（色块颜色互异且避开裁剪线灰 #999999 / 格线灰 / 纯白 / 纯黑） */
const LIBRARY: readonly AssetPreset[] = [
  { assetId: 'asset_furn_sideboard', label: '边柜', color: '#8B5A2B', tag: 'bnc0' },
  { assetId: 'asset_furn_shelf', label: '书架', color: '#4A7EBB', tag: 'shf0' },
  { assetId: 'asset_furn_plant', label: '盆栽', color: '#3F7F4F', tag: 'plt0' },
  { assetId: 'asset_furn_chair', label: '扶手椅', color: '#B0544A', tag: 'chr0' },
];
const LIBRARY_GIANT: readonly AssetPreset[] = [
  ...LIBRARY,
  { assetId: 'asset_furn_giant', label: '巨型挂毯', color: '#705089', tag: 'gnt0' },
];
const catalogLookup: CatalogLookup = (assetId) => assetOf(LIBRARY, assetId);
const catalogLookupGiant: CatalogLookup = (assetId) => assetOf(LIBRARY_GIANT, assetId);

const scene = loadScene(SCENE_DOC);
const faces: Record<FaceId, Face> = deriveFaces(scene.geometry, scene.projectionMode);
validateRequired(scene, faces);

const giantScene = loadScene(GIANT_SCENE_DOC);
const giantFaces: Record<FaceId, Face> = deriveFaces(giantScene.geometry, giantScene.projectionMode);
validateRequired(giantScene, giantFaces);

beforeAll(() => {
  OUT = mkdtempSync(join(tmpdir(), 'ls-export-paper-'));
  // 注入房间壳（与 smoke 同式走真实 setRoomShell 加载链，roomShellReady 快速 resolve）
  setRoomShell({ src: '/sprites/room_shell_B.png', x: 0, y: 0, w: 1280, h: 720, crop: [93.6, 24, 951.6, 805] });
  // 灰图出口硬堵配套：导出断言要求场景 sprite 有真身（见 inject-export-textures.ts）
  injectExportTextures(['asset_furn_sideboard', 'asset_furn_shelf', 'asset_furn_plant', 'asset_furn_chair', 'asset_furn_giant']);
});

afterAll(() => {
  if (OUT !== '') rmSync(OUT, { recursive: true, force: true });
});

/* ==================== PNG 解码（mock 编码器输出；含 IHDR 快读） ==================== */

interface DecodedPng {
  width: number;
  height: number;
  /** (x,y) → [r,g,b,a] */
  px: (x: number, y: number) => [number, number, number, number];
  /** 第 y 行原始 RGBA 字节（大图逐像素扫描用，避免每像素分配数组） */
  row: (y: number) => Uint8Array;
}

function decodePng(bytes: Uint8Array): DecodedPng {
  expect(bytes[0]).toBe(0x89);
  expect(bytes[1]).toBe(0x50); // 'P'
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let off = 8;
  let width = 0;
  let height = 0;
  const idats: Uint8Array[] = [];
  let bitDepth = 0;
  let colorType = 0;
  // eslint-disable-next-line no-constant-condition
  while (true) {
    expect(off + 8).toBeLessThanOrEqual(bytes.length);
    const len = dv.getUint32(off);
    const type = String.fromCharCode(bytes[off + 4]!, bytes[off + 5]!, bytes[off + 6]!, bytes[off + 7]!);
    const data = bytes.subarray(off + 8, off + 8 + len);
    if (type === 'IHDR') {
      width = dv.getUint32(off + 8);
      height = dv.getUint32(off + 12);
      bitDepth = data[8]!;
      colorType = data[9]!;
    } else if (type === 'IDAT') {
      idats.push(data);
    } else if (type === 'IEND') {
      break;
    }
    off += 12 + len;
  }
  expect(bitDepth).toBe(8);
  expect(colorType).toBe(6); // RGBA
  expect(width).toBeGreaterThan(0);
  expect(height).toBeGreaterThan(0);
  let combined = new Uint8Array(0);
  for (const c of idats) {
    const next = new Uint8Array(combined.length + c.length);
    next.set(combined);
    next.set(c, combined.length);
    combined = next;
  }
  const raw = inflateSync(combined);
  const stride = 1 + width * 4;
  expect(raw.length).toBe(height * stride);
  const lines: Uint8Array[] = [];
  const un = new Uint8Array(width * 4);
  for (let y = 0; y < height; y++) {
    const ft = raw[y * stride]!;
    const line = raw.subarray(y * stride + 1, (y + 1) * stride);
    const prev = y > 0 ? lines[y - 1]! : new Uint8Array(width * 4);
    for (let x = 0; x < width * 4; x++) {
      const rawV = line[x]!;
      const a = x >= 4 ? un[x - 4]! : 0;
      const b = prev[x]!;
      const c = x >= 4 ? prev[x - 4]! : 0;
      let v: number;
      if (ft === 0) v = rawV;
      else if (ft === 1) v = rawV + a;
      else if (ft === 2) v = rawV + b;
      else if (ft === 3) v = rawV + ((a + b) >> 1);
      else {
        const p = a + b - c;
        const pa = Math.abs(p - a);
        const pb = Math.abs(p - b);
        const pc = Math.abs(p - c);
        v = rawV + (pa <= pb && pa <= pc ? a : pb <= pc ? b : c);
      }
      un[x] = v & 0xff;
    }
    lines.push(un.slice());
  }
  return {
    width,
    height,
    px: (x, y): [number, number, number, number] => {
      const i = x * 4;
      return [lines[y]![i]!, lines[y]![i + 1]!, lines[y]![i + 2]!, lines[y]![i + 3]!];
    },
    row: (y) => lines[y]!,
  };
}

/** 只读 IHDR（不解码像素）——多页尺寸断言用。PNG 签名 8B + 长度 4B → 类型在
 *  bytes[12..16)，宽高数据在 bytes[16..24)。 */
function readIhdr(bytes: Uint8Array): { width: number; height: number } {
  expect(bytes[0]).toBe(0x89);
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  expect(String.fromCharCode(bytes[12]!, bytes[13]!, bytes[14]!, bytes[15]!)).toBe('IHDR');
  return { width: dv.getUint32(16), height: dv.getUint32(20) };
}

/* ==================== 通用断言小工具 ==================== */

type Manifest = {
  paper?: { id: string; widthMm: number; heightMm: number; printMarginMm: number; dpi: number; gridCellMm: number };
  paperPrint?: {
    route: 'one-to-one' | 'scaled' | 'tiling';
    effectiveScale: number;
    effectiveBackgroundWidthMm: number;
    backgroundPages: number;
    stickerPages: number;
    calibrationRulerMm: number;
    unplacedStickers: string[];
    pagesX?: number;
    pagesY?: number;
    overlapMm?: number;
  };
  whiteBorderTier?: 'home' | 'factory';
  whiteBorderMm?: number;
  folders?: { homePrint: string[]; factory: string[] };
  stickers: Array<{
    file: string;
    assetId: string;
    label: string;
    fractionOfCanvasWidth: number;
    mmWhenCanvasWidthMm: Record<string, number>;
  }>;
  printNotes: string[];
};

function byNameOf(bundle: StickerExportBundle): Map<string, Uint8Array> {
  return new Map(bundle.files.map((f) => [f.name, f.bytes] as const));
}

function readManifest(bundle: StickerExportBundle): Manifest {
  return JSON.parse(new TextDecoder().decode(byNameOf(bundle).get('manifest.json')!)) as Manifest;
}

function readText(bundle: StickerExportBundle, name: string): string {
  return new TextDecoder().decode(byNameOf(bundle).get(name)!);
}

function bytesEqual(a: Uint8Array, b: Uint8Array): boolean {
  return Buffer.from(a.buffer, a.byteOffset, a.byteLength).equals(Buffer.from(b.buffer, b.byteOffset, b.byteLength));
}

/** 裁剪线浅灰判定（#999999=153；带宽留浏览器 AA，mock 下精确命中） */
function isCutGray(r: number, g: number, b: number): boolean {
  return (
    Math.abs(r - 153) <= 20 && Math.abs(g - 153) <= 20 && Math.abs(b - 153) <= 20 && Math.abs(r - g) <= 8 && Math.abs(g - b) <= 8
  );
}

const PPM = 300 / 25.4; // paper.ts pxPerMm 真源（300DPI）
const A4_LANDSCAPE = { width: Math.round(297 * PPM), height: Math.round(210 * PPM) }; // 3508×2480
const A3_LANDSCAPE = { width: Math.round(420 * PPM), height: Math.round(297 * PPM) }; // 4961×3508
const MARGIN_PX = Math.round(5 * PPM); // 59
const FOOTER_PX = Math.round(12 * PPM); // 142

interface ColorScan {
  /** 每色最大水平连续游程（px）＝内容目标像素宽 */
  maxRun: Map<string, number>;
  /** 本页出现过的颜色（assetId 集合） */
  present: Set<string>;
  /** 淡灰格线像素计数（r=g=b 且 200<r≤245：格线 10% 黑≈230，排除纯白/纯黑/裁剪线灰） */
  gridGrayCount: number;
  /** 页脚带内纯黑像素计数（校验条刻度） */
  footerBlackCount: number;
}

/**
 * 整页单趟扫描：色块游程（内容目标像素宽）/ 出现色集合 / 格线灰计数 / 页脚带
 * 纯黑计数。mock 最近邻光栅无 AA：色块与刻度均为精确色值。
 */
function scanPage(
  png: DecodedPng,
  colors: ReadonlyArray<readonly [string, readonly [number, number, number]]>,
  footerBandTop: number,
  footerBandBottom: number,
): ColorScan {
  const maxRun = new Map<string, number>(colors.map(([id]) => [id, 0]));
  const curRun = new Map<string, number>(colors.map(([id]) => [id, 0]));
  const present = new Set<string>();
  let gridGrayCount = 0;
  let footerBlackCount = 0;
  const resetAll = (): void => {
    for (const [id] of colors) curRun.set(id, 0);
  };
  for (let y = 0; y < png.height; y++) {
    const row = png.row(y);
    for (let x = 0; x < png.width; x++) {
      const i = x * 4;
      const r = row[i]!;
      const g = row[i + 1]!;
      const b = row[i + 2]!;
      const a = row[i + 3]!;
      if (y >= footerBandTop && y < footerBandBottom && r === 0 && g === 0 && b === 0 && a === 255) footerBlackCount += 1;
      if (a === 255 && r === g && g === b && r > 200 && r <= 245) gridGrayCount += 1;
      let hit: string | undefined;
      for (const [id, [cr, cg, cb]] of colors) {
        if (a === 255 && r === cr && g === cg && b === cb) {
          hit = id;
          break;
        }
      }
      if (hit === undefined) {
        resetAll();
        continue;
      }
      present.add(hit);
      const cur = (curRun.get(hit) ?? 0) + 1;
      curRun.set(hit, cur);
      if (cur > (maxRun.get(hit) ?? 0)) maxRun.set(hit, cur);
      for (const [id] of colors) {
        if (id !== hit) curRun.set(id, 0);
      }
    }
  }
  return { maxRun, present, gridGrayCount, footerBlackCount };
}

/* ==================== 期望常量 ==================== */

const FLAT_NAMES = [
  'full.png',
  'product.png',
  'sticker_sheet.png',
  'background.png',
  'stickers/1_边柜_asset_furn_sideboard.png',
  'stickers/2_书架_asset_furn_shelf.png',
  'stickers/3_盆栽_asset_furn_plant.png',
  'stickers/4_扶手椅_asset_furn_chair.png',
  'manifest.json',
  'README.txt',
];
const STICKER_SUFFIXES = [
  '1_边柜_asset_furn_sideboard.png',
  '2_书架_asset_furn_shelf.png',
  '3_盆栽_asset_furn_plant.png',
  '4_扶手椅_asset_furn_chair.png',
];
const COLORS: ReadonlyArray<readonly [string, readonly [number, number, number]]> = [
  ['asset_furn_sideboard', [139, 90, 43]],
  ['asset_furn_shelf', [74, 126, 187]],
  ['asset_furn_plant', [63, 127, 79]],
  ['asset_furn_chair', [176, 84, 74]],
];

let flatBundle: StickerExportBundle; // paper:'' 的扁平包（回归锚 + factory 逐字节比对基准）
let a4Bundle: StickerExportBundle; // paper='a4' / board 300 / borderTier home

/* ==================== 测试 ==================== */

describe('纸张载体模式（print-pack 波次2）', () => {
  it(
    '回归锚：paper 缺省 / 空串 → 扁平素材包文件名清单与现役 smoke 完全一致，manifest 无纸张字段',
    { timeout: 300_000 },
    async () => {
      const omitted = await buildStickerExportBundle(scene, faces, { scale: 2 }, catalogLookup);
      const empty = await buildStickerExportBundle(scene, faces, { scale: 2, paper: '' }, catalogLookup);
      flatBundle = empty;
      for (const bundle of [omitted, empty]) {
        expect(bundle.zipName).toMatch(/^sticker-pack-\d{8}-\d{4}\.zip$/);
        expect(bundle.files.map((f) => f.name).sort()).toEqual([...FLAT_NAMES].sort());
        const manifest = readManifest(bundle);
        expect(manifest.paper).toBeUndefined();
        expect(manifest.paperPrint).toBeUndefined();
        expect(manifest.whiteBorderTier).toBeUndefined();
        expect(manifest.whiteBorderMm).toBeUndefined();
        expect(manifest.folders).toBeUndefined();
        expect(manifest.printNotes.length).toBe(4);
        expect(readText(bundle, 'README.txt')).not.toContain('家用打印指引');
      }
    },
  );

  it(
    "paper='a4' + board 300 + home 档：home-print/factory 两棵树；背景页横放 A4；route=scaled 0.9567；manifest 纸张字段；README 指引",
    { timeout: 300_000 },
    async () => {
      const bundle = await buildStickerExportBundle(
        scene,
        faces,
        { scale: 2, paper: 'a4', boardWidthMm: 300, borderTier: 'home' },
        catalogLookup,
      );
      a4Bundle = bundle;

      /* --- 包结构：根级 4 + home-print 7（1 背景页 + 1 网格页 + print-pages.pdf
       *  + 4 家用贴纸） + factory 7（含【P2 后半】diecut-lines.pdf） = 18。
       *  【P2 前半】print-pages.pdf / 【P2 后半】diecut-lines.pdf 均为"新增条目"
       *  式更新（docs/11 §3.6/§7；既有文件清单与断言语义零改动） --- */
      const names = bundle.files.map((f) => f.name);
      expect(names.length).toBe(18);
      expect(names.filter((n) => !n.includes('/')).sort()).toEqual(['README.txt', 'full.png', 'manifest.json', 'product.png']);
      expect(names).toContain('home-print/print-pages.pdf');
      expect(names).toContain('factory/diecut-lines.pdf');
      expect(names).toContain('home-print/background-page-01.png');
      expect(names).toContain('home-print/sticker-pages/page-01.png');
      for (const s of STICKER_SUFFIXES) {
        expect(names).toContain(`home-print/stickers/${s}`);
        expect(names).toContain(`factory/stickers/${s}`);
      }
      expect(names).toContain('factory/background.png');
      expect(names).toContain('factory/sticker_sheet.png');

      /* --- 页尺寸（IHDR）：横放 A4@300DPI（偏差①见文件头注） --- */
      const byName = byNameOf(bundle);
      const bgPage = readIhdr(byName.get('home-print/background-page-01.png')!);
      expect(bgPage.width).toBe(A4_LANDSCAPE.width);
      expect(bgPage.height).toBe(A4_LANDSCAPE.height);
      const gridPage = readIhdr(byName.get('home-print/sticker-pages/page-01.png')!);
      expect(gridPage.width).toBe(A4_LANDSCAPE.width);
      expect(gridPage.height).toBe(A4_LANDSCAPE.height);

      /* --- manifest 纸张字段（§3.7） --- */
      const m = readManifest(bundle);
      expect(m.paper).toEqual({ id: 'a4', widthMm: 210, heightMm: 297, printMarginMm: 5, dpi: 300, gridCellMm: 20 });
      expect(m.paperPrint!.route).toBe('scaled');
      expect(m.paperPrint!.effectiveScale).toBeCloseTo(0.9567, 4);
      expect(m.paperPrint!.effectiveBackgroundWidthMm).toBe(287); // round1(300×0.9567)
      expect(m.paperPrint!.backgroundPages).toBe(1);
      expect(m.paperPrint!.stickerPages).toBe(1);
      expect(m.paperPrint!.calibrationRulerMm).toBe(100);
      expect(m.paperPrint!.unplacedStickers).toEqual([]);
      expect(m.whiteBorderTier).toBe('home');
      expect(m.whiteBorderMm).toBe(4); // round1(17/1280×300)
      expect(m.folders!.homePrint.length).toBeGreaterThan(0);
      expect(m.folders!.factory.length).toBeGreaterThan(0);
      expect(m.printNotes.length).toBe(6);
      expect(m.printNotes.some((n) => n.includes('无边距'))).toBe(true);
      expect(m.printNotes.some((n) => n.includes('实际大小') && n.includes('100mm'))).toBe(true);
      // 工厂语义四档表保留不动
      expect(m.stickers.length).toBe(4);
      expect(m.stickers[0]!.file).toBe('factory/stickers/1_边柜_asset_furn_sideboard.png');
      expect(Object.keys(m.stickers[0]!.mmWhenCanvasWidthMm).sort()).toEqual(['300', '420', '500', '600']);
      // 换算真源一致性（docs/11 §5）：mm 表 × effectiveScale === effBg × fraction
      const s0 = m.stickers[0]!;
      expect(s0.mmWhenCanvasWidthMm['300']! * m.paperPrint!.effectiveScale).toBeCloseTo(
        m.paperPrint!.effectiveBackgroundWidthMm * s0.fractionOfCanvasWidth,
        1,
      );

      /* --- README 家用打印指引（§7） --- */
      const readme = readText(bundle, 'README.txt');
      expect(readme).toContain('家用打印指引');
      expect(readme).toContain('实际大小');
      expect(readme).toContain('100mm');
      expect(readme).toContain('整张自切');
      expect(readme).toContain('无边距');
      expect(readme).toContain('factory');

      /* --- 页脚标注（fillText 捕获）：A4 · 缩放 96% · 目标 287×… --- */
      const footers = fillTextCalls.filter((t) => t.includes('缩放 96%'));
      expect(footers.length).toBeGreaterThanOrEqual(1);
      expect(footers.some((t) => t.includes('目标 287×'))).toBe(true);
      expect(fillTextCalls.some((t) => t.includes('打印后请量：应为 100mm'))).toBe(true);

      /* --- ZIP 权威解包（python zipfile：含中文与子目录条目） --- */
      const zipPath = join(OUT, 'paper-a4.zip');
      writeFileSync(zipPath, bundle.zipBytes);
      const expectedPath = zipPath.replace(/\.zip$/, '.expected.json');
      writeFileSync(
        expectedPath,
        JSON.stringify(
          Object.fromEntries(bundle.files.map((f) => [f.name, Buffer.from(f.bytes.buffer, f.byteOffset, f.byteLength).toString('base64')])),
        ),
        'utf8',
      );
      let out: string;
      try {
        out = execFileSync('python', ['-I', CHECK_ZIP_PY, zipPath, expectedPath], { encoding: 'utf8' });
      } catch {
        out = execFileSync('py', ['-3', '-I', CHECK_ZIP_PY, zipPath, expectedPath], { encoding: 'utf8' });
      }
      expect(out).toContain('ZIP_OK');
    },
  );

  it(
    '网格页：页尺寸 3508×2480；每贴纸内容目标像素宽 = fraction×300×0.9567×pxPerMm（±2px）；校验条与淡灰格线像素存在',
    { timeout: 300_000 },
    async () => {
      const m = readManifest(a4Bundle);
      const png = decodePng(byNameOf(a4Bundle).get('home-print/sticker-pages/page-01.png')!);
      expect(png.width).toBe(A4_LANDSCAPE.width);
      expect(png.height).toBe(A4_LANDSCAPE.height);
      const scan = scanPage(png, COLORS, 2480 - MARGIN_PX - FOOTER_PX, 2480 - MARGIN_PX);
      // 每贴纸目标像素宽（内容区）：fraction × 板宽 × effectiveScale × pxPerMm（容差 2px）
      for (const st of m.stickers) {
        const expected = st.fractionOfCanvasWidth * 300 * m.paperPrint!.effectiveScale * PPM;
        const run = scan.maxRun.get(st.assetId) ?? 0;
        expect(run, `${st.assetId} 内容游程`).toBeGreaterThan(0);
        expect(Math.abs(run - expected), `${st.assetId} 目标像素宽 ${run} ≈ ${expected}`).toBeLessThanOrEqual(2);
      }
      // 100mm 校验条：页脚带纯黑像素带（基线 2px×1181 + 41 刻度）
      expect(scan.footerBlackCount).toBeGreaterThan(500);
      // 格线：10% 黑淡灰像素（14 条竖线×1890 + 9 条横线×3071，扣除被贴纸遮住部分）
      expect(scan.gridGrayCount).toBeGreaterThan(1000);
    },
  );

  it(
    '家用贴纸 PNG：透明留白厚 ≈4mm×0.9567（±1px）；浅灰虚线沿外缘；四角透明（偏差②见文件头注）',
    { timeout: 120_000 },
    async () => {
      const m = readManifest(a4Bundle);
      const png = decodePng(byNameOf(a4Bundle).get('home-print/stickers/1_边柜_asset_furn_sideboard.png')!);
      // 内容 231×291（rasterScale=3）+ 透明留白 51×2 → 333×393
      expect(png.width).toBe(333);
      expect(png.height).toBe(393);
      // 四角透明（留白外）
      for (const [cx, cy] of [[0, 0], [png.width - 1, 0], [0, png.height - 1], [png.width - 1, png.height - 1]] as const) {
        expect(png.px(cx, cy)[3]).toBe(0);
      }
      const mid = png.height >> 1;
      // 留白中部透明（旧白边/奶油边不得回归）
      expect(png.px(25, mid)[3]).toBe(0);
      // 浅灰虚线：沿外缘扫描（虚线有段/空，单点可能落空档——全周计数判定）
      let edgeGray = 0;
      const edge = 3;
      for (let y = 0; y < png.height; y += 2) {
        for (let d = 0; d < edge; d++) {
          const [l1, l2, l3, la] = png.px(d, y);
          if (la === 255 && isCutGray(l1, l2, l3)) edgeGray++;
          const [r1, r2, r3, ra] = png.px(png.width - 1 - d, y);
          if (ra === 255 && isCutGray(r1, r2, r3)) edgeGray++;
        }
      }
      for (let x = 0; x < png.width; x += 2) {
        for (let d = 0; d < edge; d++) {
          const [t1, t2, t3, ta] = png.px(x, d);
          if (ta === 255 && isCutGray(t1, t2, t3)) edgeGray++;
          const [b1, b2, b3, ba] = png.px(x, png.height - 1 - d);
          if (ba === 255 && isCutGray(b1, b2, b3)) edgeGray++;
        }
      }
      expect(edgeGray, `外缘虚线灰像素 ${edgeGray}`).toBeGreaterThan(10);
      // 留白厚度：首个内容色像素距边 ≈ 4mm×effectiveScale（按实测内容宽换算 mm/px）
      const [cr, cg, cb] = COLORS[0]![1];
      let firstX = -1;
      let lastX = -1;
      for (let x = 0; x < png.width; x++) {
        const [r, g, b, a] = png.px(x, mid);
        if (a === 255 && r === cr && g === cg && b === cb) {
          if (firstX < 0) firstX = x;
          lastX = x;
        }
      }
      expect(firstX).toBeGreaterThan(0);
      const contentPx = lastX - firstX + 1;
      const contentMm = m.stickers[0]!.fractionOfCanvasWidth * 300 * m.paperPrint!.effectiveScale;
      const expectedBorderPx = (4 * m.paperPrint!.effectiveScale) / (contentMm / contentPx);
      expect(Math.abs(firstX - expectedBorderPx), `留白 ${firstX}px ≈ ${expectedBorderPx.toFixed(1)}px`).toBeLessThanOrEqual(1);
    },
  );

  it(
    'factory/stickers 与现档一致：逐字节等于扁平包；透明留白几何（无奶油边、无可见线）',
    { timeout: 120_000 },
    async () => {
      const a4ByName = byNameOf(a4Bundle);
      const flatByName = byNameOf(flatBundle);
      // 现版产物原样（逐字节）
      expect(bytesEqual(a4ByName.get('factory/background.png')!, flatByName.get('background.png')!)).toBe(true);
      expect(bytesEqual(a4ByName.get('factory/sticker_sheet.png')!, flatByName.get('sticker_sheet.png')!)).toBe(true);
      for (const s of STICKER_SUFFIXES) {
        expect(bytesEqual(a4ByName.get(`factory/stickers/${s}`)!, flatByName.get(`stickers/${s}`)!)).toBe(true);
      }
      // 像素断言与 smoke 透明留白断言同款（工厂档：透明留白、无可见线）
      const png = decodePng(a4ByName.get('factory/stickers/1_边柜_asset_furn_sideboard.png')!);
      const border = Math.round(WHITE_BORDER_DESIGN_PX * 2); // 16 输出像素
      for (const [cx, cy] of [[0, 0], [png.width - 1, 0], [0, png.height - 1], [png.width - 1, png.height - 1]] as const) {
        expect(png.px(cx, cy)[3]).toBe(0);
      }
      const mid = png.height >> 1;
      // 留白中部透明：x=2（旧奶油边不得回归）+ 首个不透明像素落在留白内缘
      expect(png.px(2, mid)[3]).toBe(0);
      const firstOpaqueX = (fromRight: boolean): number => {
        for (let d = 0; d < border + 8; d++) {
          const x = fromRight ? png.width - 1 - d : d;
          if (png.px(x, mid)[3] > 0) return d;
        }
        return -1;
      };
      expect(firstOpaqueX(false)).toBeGreaterThanOrEqual(border - 1);
      expect(firstOpaqueX(false)).toBeLessThan(border + 8);
      expect(firstOpaqueX(true)).toBeGreaterThanOrEqual(border - 1);
      expect(firstOpaqueX(true)).toBeLessThan(border + 8);
      // 内容色块存在；全图无奶油色（2026-11-13 弃奶油边）
      let colored = 0;
      let cream = 0;
      for (let y = 0; y < png.height; y += 2) {
        for (let x = 0; x < png.width; x += 2) {
          const [r, g, b, a] = png.px(x, y);
          if (a === 255) {
            colored++;
            if (r >= 240 && g >= 225 && b >= 185 && b <= 250) cream++;
          }
        }
      }
      expect(colored).toBeGreaterThan(50);
      expect(cream).toBe(0);
      // 无可见线：外缘带无浅灰（工厂逐件不画线；家用/预览才画，docs/11 §2.3 分版）
      let grayInBand = 0;
      for (let d = 0; d < 6; d++) {
        const [r, g, b, a] = png.px(d, mid);
        if (a === 255 && isCutGray(r, g, b)) grayInBand += 1;
      }
      expect(grayInBand).toBe(0);
    },
  );

  it(
    "paper='a3' + board 500：route=tiling 2×2=4 页；每页 IHDR 4961×3508；页脚 100%+拼接 i/n+重叠 10mm；重叠对齐短刻存在",
    { timeout: 300_000 },
    async () => {
      const bundle = await buildStickerExportBundle(
        scene,
        faces,
        { scale: 1, paper: 'a3', boardWidthMm: 500, borderTier: 'home' },
        catalogLookup,
      );
      const m = readManifest(bundle);
      expect(m.paperPrint!.route).toBe('tiling');
      expect(m.paperPrint!.effectiveScale).toBe(1);
      expect(m.paperPrint!.effectiveBackgroundWidthMm).toBe(500);
      expect(m.paperPrint!.pagesX).toBe(2);
      expect(m.paperPrint!.pagesY).toBe(2);
      expect(m.paperPrint!.overlapMm).toBe(10);
      expect(m.paperPrint!.backgroundPages).toBe(4);

      const byName = byNameOf(bundle);
      for (let i = 1; i <= 4; i++) {
        const page = readIhdr(byName.get(`home-print/background-page-${String(i).padStart(2, '0')}.png`)!);
        expect(page.width).toBe(A3_LANDSCAPE.width);
        expect(page.height).toBe(A3_LANDSCAPE.height);
      }

      /* --- 页脚 100% 语义（每页标注文本断言；mock 光栅不渲染文字 → 捕获 fillText）---
       * 【P2】print-pages.pdf 的页脚文字条对同一批标注各补一次 fillText（PDF 页与
       * PNG 页共用同一 label 字符串，docs/11 §3.6）→ 4 PNG 页 + 4 PDF 页 = 8；
       * 逐页「拼接 i/4」语义断言（下方循环）保持原样。 --- */
      const tilingFooters = fillTextCalls.filter((t) => t.includes('拼接'));
      expect(tilingFooters.length).toBe(8);
      for (let i = 1; i <= 4; i++) {
        expect(tilingFooters.some((t) => t.includes(`拼接 ${i}/4`)), `拼接 ${i}/4`).toBe(true);
      }
      for (const t of tilingFooters) {
        expect(t).toContain('100%');
        expect(t).toContain('重叠 10mm');
      }

      /* --- 重叠对齐短刻：page-01 右缘带（页脚带以外）存在纯黑像素 --- */
      const page1 = decodePng(byName.get('home-print/background-page-01.png')!);
      const markLen = Math.round(6 * PPM);
      let black = 0;
      for (let y = MARGIN_PX; y < page1.height - MARGIN_PX - FOOTER_PX; y++) {
        const row = page1.row(y);
        for (let x = page1.width - MARGIN_PX - markLen; x < page1.width - MARGIN_PX; x++) {
          const i = x * 4;
          if (row[i] === 0 && row[i + 1] === 0 && row[i + 2] === 0 && row[i + 3] === 255) black += 1;
        }
      }
      expect(black).toBeGreaterThan(0);
    },
  );

  it(
    '不丢件：Σ(网格页贴纸数) + unplaced === billboard 件数（常规场景全落格 + 超大件进 unplaced 场景）',
    { timeout: 300_000 },
    async () => {
      /* --- 常规 A4 包：4 色全部出现在唯一网格页 --- */
      const m = readManifest(a4Bundle);
      const png = decodePng(byNameOf(a4Bundle).get('home-print/sticker-pages/page-01.png')!);
      const scan = scanPage(png, COLORS, 2480 - MARGIN_PX - FOOTER_PX, 2480 - MARGIN_PX);
      expect(scan.present.size, '4 件全部落格').toBe(4);
      expect(scan.present.size + m.paperPrint!.unplacedStickers.length).toBe(m.stickers.length);

      /* --- 超大件场景：巨型件超整页 → home-print 省略、unplacedStickers 指路 factory --- */
      const gBundle = await buildStickerExportBundle(
        giantScene,
        giantFaces,
        { scale: 1, paper: 'a4', boardWidthMm: 300, borderTier: 'home' },
        catalogLookupGiant,
      );
      const gm = readManifest(gBundle);
      expect(gm.stickers.length).toBe(5);
      expect(gm.paperPrint!.unplacedStickers).toEqual(['factory/stickers/5_巨型挂毯_asset_furn_giant.png']);
      const homeStickers = gBundle.files.filter((f) => f.name.startsWith('home-print/stickers/'));
      expect(homeStickers.length).toBe(4); // 巨型件在 home-print 省略
      const gByName = byNameOf(gBundle);
      expect(gByName.get('factory/stickers/5_巨型挂毯_asset_furn_giant.png')).toBeDefined();
      expect(readText(gBundle, 'README.txt')).toContain('请走');
      expect(readText(gBundle, 'README.txt')).toContain('factory 文件夹');
      // 网格页色计数：4 小件落格（巨型色不出现）+ unplaced 1 === 5
      const gColors: ReadonlyArray<readonly [string, readonly [number, number, number]]> = [
        ...COLORS,
        ['asset_furn_giant', [112, 80, 137]] as const,
      ];
      const gScan = scanPage(decodePng(gByName.get('home-print/sticker-pages/page-01.png')!), gColors, 2480 - MARGIN_PX - FOOTER_PX, 2480 - MARGIN_PX);
      expect(gScan.present.size).toBe(4);
      expect(gScan.present.has('asset_furn_giant')).toBe(false);
      expect(gScan.present.size + gm.paperPrint!.unplacedStickers.length).toBe(5);
    },
  );
});
