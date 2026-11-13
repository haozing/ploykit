/**
 * 导出素材包引擎冒烟测试（apps/editor/tests 正式基建；自
 * tmp/agent2_verify/export.smoke.test.ts 移植扶正，vitest + node 环境 + mock DOM）。
 *
 * 三层断言法（docs/11-print-pack-research.md §5）沿用：
 *  ① ZIP 契约：文件名清单 + python zipfile 权威解包逐字节比对（node 侧
 *     execFileSync('python') 回落 'py -3'，脚本 tests/helpers/check_zip.py）；
 *  ② PNG 像素级：mock-dom 自带 PNG 编码 → 测试内解码读 IHDR 尺寸 / 四角
 *     alpha / 奶油边带（最近邻光栅与浏览器 AA 不逐位一致——边缘断言一律
 *     容差/计数，不断言精确像素位置）；
 *  ③ manifest 数值：mm 换算 toBeCloseTo。
 *
 * 【移植修复 2026-11-08】对照当前 export.ts 的三处陈旧点：
 *  1. buildStickerExportBundle 新增第 4 参 catalog（计划 08 §3 步骤 5 参数化），
 *     且 preset 写死数据已搬家（makeInitialScene 只产零物品骨架）——测试自建
 *     场景/目录，按产线载入链 loadScene → deriveFaces → validateRequired 注入；
 *  2. 包结构新增 product.png / sticker_sheet.png（一纸绘制改版 2026-11-06），
 *     ZIP 清单断言同步；贴纸边色纯白 → 暖奶油 #FAEFD2（用户验收⑩），像素
 *     断言由"白边"改"奶油边"；
 *  3. 旧第 3 用例 renderFullPreviewDataUrl 已删除——改写为对现役等价 API
 *     renderProductSheetPreview 的等价断言（见该用例内注释）。
 *
 * 注意：mock DOM 是像素级软件光栅，不承诺与浏览器逐位一致——屏幕渲染回归由
 * 编排者 E2E 把关；本测试锁定 API 契约与纯逻辑（ZIP 结构/尺寸数学/白边几何）。
 */
import './helpers/mock-dom'; // 必须最先：先装 window/document/Image/Event，再加载应用模块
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
  renderProductSheetPreview,
  WHITE_BORDER_DESIGN_PX,
  type CatalogLookup,
} from '../../src/editor/export';
import { assetOf, type AssetPreset } from '../../src/editor/preset';
import { buildZip, crc32 } from '../../src/editor/export-zip';
import { setRoomShell } from '../../src/editor/renderer';
import { injectExportTextures } from './inject-export-textures';

const HERE = dirname(fileURLToPath(import.meta.url));
const CHECK_ZIP_PY = join(HERE, 'helpers', 'check_zip.py');
let OUT = ''; // 每次运行的临时目录（zip/expected.json 落这里，跑完即清）

/* ==================== 夹具：七点几何 + 4 件 billboard（项目文档注入式） ====================
 * 【2026-11-06 波次2】preset 数据已搬家（ASSET_LIBRARY → 项目文档 JSON），
 * makeInitialScene 只产零物品骨架——本测试按 main.applyProject 的产线载入链
 * 自建场景：loadScene（形状校验+迁移）→ deriveFaces（构造性校验）→
 * validateRequired（必选断言）。物品 1 的数值沿用旧演示场景的「边柜」
 * （wPx 76.9、aspectPx 433/546、着地点 (559.8, 594.6)），保住原冒烟测试的
 * manifest 断言锚点；七点几何取自现役项目文档 public/projects/demo.json（真实
 * 合法透视几何）。目录/背景壳由测试充当宿主注入——与产线 main 同式。
 * 纹理轨不喂清单（不调 initSprites）→ getTexture 未命中 → 色块轨：贴纸内容
 * = 目录色，像素断言因此完全确定。
 * ========================================================================= */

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
    id: 'sc_export_smoke',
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

/** 货架目录（测试充当宿主注入；色块颜色刻意避开奶油边色 #FAEFD2 与纯白） */
const LIBRARY: readonly AssetPreset[] = [
  { assetId: 'asset_furn_sideboard', label: '边柜', color: '#8B5A2B', tag: 'bnc0' },
  { assetId: 'asset_furn_shelf', label: '书架', color: '#4A7EBB', tag: 'shf0' },
  { assetId: 'asset_furn_plant', label: '盆栽', color: '#3F7F4F', tag: 'plt0' },
  { assetId: 'asset_furn_chair', label: '扶手椅', color: '#B0544A', tag: 'chr0' },
];
const catalogLookup: CatalogLookup = (assetId) => assetOf(LIBRARY, assetId);

const scene = loadScene(SCENE_DOC);
const faces: Record<FaceId, Face> = deriveFaces(scene.geometry, scene.projectionMode);
validateRequired(scene, faces); // 与 main.applyProject 载入链同序（billboard 场景应零违例）

beforeAll(() => {
  OUT = mkdtempSync(join(tmpdir(), 'ls-export-smoke-'));
  // 注入房间壳（demo.json 背景原样）：走真实 setRoomShell → ensureRoomShell
  // 加载链，roomShellReady() 才会快速 resolve——不注入则要等 10s 超时放行
  setRoomShell({ src: '/sprites/room_shell_B.png', x: 0, y: 0, w: 1280, h: 720, crop: [93.6, 24, 951.6, 805] });
  // 灰图出口硬堵配套：导出断言要求场景 sprite 有真身（见 inject-export-textures.ts）
  injectExportTextures(['asset_furn_sideboard', 'asset_furn_shelf', 'asset_furn_plant', 'asset_furn_chair']);
});

afterAll(() => {
  if (OUT !== '') rmSync(OUT, { recursive: true, force: true });
});

/* ==================== PNG 解码（读 mock 编码器输出） ==================== */

interface DecodedPng {
  width: number;
  height: number;
  /** (x,y) → [r,g,b,a] */
  px: (x: number, y: number) => [number, number, number, number];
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
  // 还原滤波（编码器只产 filter 0，但按规范实现 0–4 全解，保证解码可信）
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
    px: (x: number, y: number): [number, number, number, number] => {
      const i = x * 4; // lines[y] 是单行（每像素 4 字节）
      return [lines[y]![i]!, lines[y]![i + 1]!, lines[y]![i + 2]!, lines[y]![i + 3]!];
    },
  };
}

/* ==================== python zipfile 校验 ==================== */

function pythonVerifyZip(zipPath: string, expected: Record<string, string>): void {
  const expectedPath = zipPath.replace(/\.zip$/, '.expected.json');
  writeFileSync(expectedPath, JSON.stringify(expected), 'utf8');
  const args = ['-I', CHECK_ZIP_PY, zipPath, expectedPath];
  let out: string;
  try {
    out = execFileSync('python', args, { encoding: 'utf8' });
  } catch {
    out = execFileSync('py', ['-3', ...args], { encoding: 'utf8' });
  }
  expect(out).toContain('ZIP_OK');
}

function toB64Map(files: readonly { name: string; bytes: Uint8Array }[]): Record<string, string> {
  const map: Record<string, string> = {};
  for (const f of files) {
    map[f.name] = Buffer.from(f.bytes.buffer, f.bytes.byteOffset, f.bytes.byteLength).toString('base64');
  }
  return map;
}

/** 浅灰虚线判定（#999999 = (153,153,153)；容差带宽留给 mock 光栅/AA）。 */
function isLine(r: number, g: number, b: number): boolean {
  return Math.abs(r - 153) <= 6 && Math.abs(g - 153) <= 6 && Math.abs(b - 153) <= 6;
}

/* ==================== 测试 ==================== */

describe('export-zip（store-only ZIP）', () => {
  it('crc32 已知向量（IEEE）', () => {
    expect(crc32(new TextEncoder().encode('123456789'))).toBe(0xcbf43926);
    expect(crc32(new Uint8Array(0))).toBe(0);
  });

  it('两个小文件打包 → python zipfile 解包逐字节一致（含中文条目名）', { timeout: 60_000 }, () => {
    const enc = new TextEncoder();
    const files = [
      { name: 'hello.txt', bytes: enc.encode('你好 ZIP store-only') },
      { name: 'data/deep.bin', bytes: Uint8Array.from([0, 1, 2, 250, 255]) },
    ];
    const zip = buildZip(files, new Date(2026, 10, 5, 22, 30, 0));
    const zipPath = join(OUT, 'two-files.zip');
    writeFileSync(zipPath, zip);
    pythonVerifyZip(zipPath, toB64Map(files));
  });
});

describe('buildStickerExportBundle（素材包引擎）', () => {
  it(
    'scale=2：ZIP 可解、包结构契约、full/background 尺寸 2560×1440、贴纸透明留白、manifest 换算',
    { timeout: 240_000 },
    async () => {
      const bundle = await buildStickerExportBundle(scene, faces, { scale: 2 }, catalogLookup);

      /* --- 包结构契约（一纸绘制改版后共 10 个条目） --- */
      expect(bundle.zipName).toMatch(/^sticker-pack-\d{8}-\d{4}\.zip$/);
      const names = bundle.files.map((f) => f.name);
      expect(names.length).toBe(10);
      for (const root of ['full.png', 'product.png', 'sticker_sheet.png', 'background.png', 'manifest.json', 'README.txt']) {
        expect(names.filter((n) => n === root).length).toBe(1);
      }
      const stickerNames = names.filter((n) => n.startsWith('stickers/'));
      expect(stickerNames.length).toBe(4);
      expect(stickerNames[0]).toBe('stickers/1_边柜_asset_furn_sideboard.png');

      /* --- full.png / background.png 尺寸（IHDR；设计 1280×720 × scale 2） --- */
      const byName = new Map(bundle.files.map((f) => [f.name, f.bytes] as const));
      const full = decodePng(byName.get('full.png')!);
      expect(full.width).toBe(2560);
      expect(full.height).toBe(1440);
      const bg = decodePng(byName.get('background.png')!);
      expect(bg.width).toBe(2560);
      expect(bg.height).toBe(1440);

      /* --- product.png：单张排版套图（900 宽紧凑长方形；精确高度归预览 API 用例） --- */
      const product = decodePng(byName.get('product.png')!);
      expect(product.width).toBe(900);
      expect(product.height).toBeGreaterThan(400);

      /* --- sticker_sheet.png：切割排版总图（尺寸保真网格装箱；不锁死布局参数，
       *  只锁"装得下最大件 + 注 viable 尺寸"——最大件 252×232 + PAD 14×2） --- */
      const sheet = decodePng(byName.get('sticker_sheet.png')!);
      expect(sheet.width).toBeGreaterThanOrEqual(280);
      expect(sheet.height).toBeGreaterThanOrEqual(280);

      /* --- 贴纸 die-cut：透明留白（工厂逐件无可见线）+ 内容像素；奶油边已退役 --- */
      const border = Math.round(WHITE_BORDER_DESIGN_PX * 2); // 输出像素留白宽 = 16（字段名 whiteBorder 契约稳定）
      const first = decodePng(byName.get(stickerNames[0]!)!);
      const { width: sw, height: sh } = first;
      // 留白 16px 在四边 → 画布至少比内容大 32
      expect(sw).toBeGreaterThan(border * 2);
      expect(sh).toBeGreaterThan(border * 2);
      // 四角 alpha=0（透明留白外）
      for (const [cx, cy] of [[0, 0], [sw - 1, 0], [0, sh - 1], [sw - 1, sh - 1]] as const) {
        expect(first.px(cx, cy)[3]).toBe(0);
      }
      // 透明留白：左右边缘中点向内 2px 仍 alpha=0（旧奶油边不得回归）
      expect(first.px(2, sh >> 1)[3]).toBe(0);
      expect(first.px(sw - 3, sh >> 1)[3]).toBe(0);
      // 内容从留白内缘开始：首个不透明像素落在 [border-1, border+8)
      const firstOpaqueX = (fromRight: boolean): number => {
        for (let d = 0; d < border + 10; d++) {
          const x = fromRight ? sw - 1 - d : d;
          if (first.px(x, sh >> 1)[3] > 0) return d;
        }
        return -1;
      };
      const dLeft = firstOpaqueX(false);
      const dRight = firstOpaqueX(true);
      expect(dLeft).toBeGreaterThanOrEqual(border - 1);
      expect(dLeft).toBeLessThan(border + 8);
      expect(dRight).toBeGreaterThanOrEqual(border - 1);
      expect(dRight).toBeLessThan(border + 8);
      // 内容色块存在（#8B5A2B），且全图无奶油色（工厂逐件不画可见线）
      const [cr, cg, cb, ca] = first.px(border + 2, sh >> 1);
      expect(ca).toBe(255);
      expect([cr, cg, cb]).toEqual([0x8b, 0x5a, 0x2b]);
      let colored = 0;
      let cream = 0;
      for (let y = 0; y < sh; y += 2) {
        for (let x = 0; x < sw; x += 2) {
          const [r, g, b, a] = first.px(x, y);
          if (a === 255) {
            colored++;
            if (r >= 240 && g >= 225 && b >= 185 && b <= 250) cream++;
          }
        }
      }
      expect(colored).toBeGreaterThan(50);
      expect(cream).toBe(0);

      /* --- manifest.json --- */
      const manifest = JSON.parse(new TextDecoder().decode(byName.get('manifest.json')!)) as {
        generatedAt: string;
        scale: number;
        canvas: { designWidth: number; designHeight: number; outWidth: number; outHeight: number };
        whiteBorderDesignPx: number;
        stickers: Array<{
          file: string;
          assetId: string;
          label: string;
          designWidthPx: number;
          designHeightPx: number;
          placedPose: { x: number; y: number; rotationDeg: number; flipX: boolean };
          fractionOfCanvasWidth: number;
          mmWhenCanvasWidthMm: Record<string, number>;
        }>;
        stickerSheet: { file: string; stickerCount: number; layoutNote: string };
        backgroundOnlyItems: string[];
        printNotes: string[];
      };
      expect(manifest.scale).toBe(2);
      expect(manifest.canvas).toEqual({ designWidth: 1280, designHeight: 720, outWidth: 2560, outHeight: 1440 });
      expect(manifest.whiteBorderDesignPx).toBe(WHITE_BORDER_DESIGN_PX);
      expect(manifest.backgroundOnlyItems.length).toBeGreaterThan(0);
      expect(manifest.printNotes.length).toBe(4);
      expect(manifest.stickers.length).toBe(4);
      // 切割排版总图契约（2026-11-06 验收① 新增字段）
      expect(manifest.stickerSheet.file).toBe('sticker_sheet.png');
      expect(manifest.stickerSheet.stickerCount).toBe(4);
      const s0 = manifest.stickers[0]!;
      expect(s0.file).toBe(stickerNames[0]);
      expect(s0.label).toBe('边柜');
      expect(s0.assetId).toBe('asset_furn_sideboard');
      // 边柜 wPx=76.9、aspectPx=433/546 → 高 = 76.9×546/433 ≈ 96.97
      expect(s0.designWidthPx).toBeCloseTo(76.9, 2);
      expect(s0.designHeightPx).toBeCloseTo((76.9 * 546) / 433, 2);
      expect(s0.placedPose.x).toBeCloseTo(559.8, 2);
      expect(s0.placedPose.y).toBeCloseTo(594.6, 2);
      expect(s0.placedPose.rotationDeg).toBe(0);
      expect(s0.placedPose.flipX).toBe(false);
      expect(s0.fractionOfCanvasWidth).toBeCloseTo(76.9 / 1280, 4);
      const frac = 76.9 / 1280;
      expect(s0.mmWhenCanvasWidthMm['300']).toBeCloseTo(frac * 300, 1);
      expect(s0.mmWhenCanvasWidthMm['420']).toBeCloseTo(frac * 420, 1);
      expect(s0.mmWhenCanvasWidthMm['500']).toBeCloseTo(frac * 500, 1);
      expect(s0.mmWhenCanvasWidthMm['600']).toBeCloseTo(frac * 600, 1);
      expect(Object.keys(s0.mmWhenCanvasWidthMm).sort()).toEqual(['300', '420', '500', '600']);

      /* --- README.txt（中文打印说明；文案改为「透明留白」） --- */
      const readme = new TextDecoder().decode(byName.get('README.txt')!);
      expect(readme).toContain('小屋摆摆');
      expect(readme).toContain('透明留白');
      expect(readme).toContain('placedPose');
      expect(readme).toContain('sticker_sheet.png');

      /* --- ZIP 权威校验（python zipfile：CRC/条目/字节，含中文条目名） --- */
      const zipPath = join(OUT, 'bundle.zip');
      writeFileSync(zipPath, bundle.zipBytes);
      pythonVerifyZip(zipPath, toB64Map(bundle.files));
    },
  );

  it(
    'renderProductSheetPreview：套图预览 dataURL PNG（900 宽）+ 逐贴纸热区',
    { timeout: 120_000 },
    async () => {
      // 【陈旧断言修复】旧用例 renderFullPreviewDataUrl(scale=1 → 1280×720) 已随
      // 【一纸绘制改版 2026-11-06】整体退役（成品预览统一为"一张纸上的套图"，
      // 无卡框无文字）；现役等价 API 是 renderProductSheetPreview（导出坞
      // 「套图预览」与 ZIP product.png 共用 composeProductSheetCanvas）。断言点
      // 等价保留：dataURL 是合法 PNG + 画布尺寸契约 + 导出侧渲染可独立驱动。
      const preview = await renderProductSheetPreview(scene, faces, catalogLookup);
      expect(preview.url.startsWith('data:image/png;base64,')).toBe(true);
      const bytes = Uint8Array.from(Buffer.from(preview.url.slice('data:image/png;base64,'.length), 'base64'));
      const sheet = decodePng(bytes);
      expect(sheet.width).toBe(900);
      // 紧凑长方形套图（2026-11-06 用户验收⑪）：4 件 = 右列 2×2 占满 → 下部 0 行
      // → H = topH 504.75 + 26（分隔带） + 0 行 + 纸边 36 = 566.75 → round = 567
      expect(sheet.height).toBe(567);
      expect(preview.h).toBe(567);
      // 每张贴纸的独立 dataURL 与格位（导出坞悬浮放大热区层的数据契约）
      expect(preview.stickers.length).toBe(4);
      for (const s of preview.stickers) {
        expect(s.url.startsWith('data:image/png;base64,')).toBe(true);
        expect(s.w).toBeGreaterThan(0);
        expect(s.h).toBeGreaterThan(0);
        expect(s.x).toBeGreaterThanOrEqual(0);
        expect(s.y).toBeGreaterThanOrEqual(0);
        expect(s.x + s.w).toBeLessThanOrEqual(900);
        expect(s.y + s.h).toBeLessThanOrEqual(567);
      }
      // 预览档贴纸：透明留白 + 浅灰虚线（与工厂逐件"无可见线"区分；虚线像素
      // 计数须 > 0，内容色块仍存在，奶油色归零）
      const firstStickerBytes = Uint8Array.from(
        Buffer.from(preview.stickers[0]!.url.slice('data:image/png;base64,'.length), 'base64'),
      );
      const pst = decodePng(firstStickerBytes);
      let line = 0;
      let colored = 0;
      let cream = 0;
      for (let y = 0; y < pst.height; y += 2) {
        for (let x = 0; x < pst.width; x += 2) {
          const [r, g, b, a] = pst.px(x, y);
          if (a === 255) {
            if (isLine(r, g, b)) line++;
            else colored++;
            if (r >= 240 && g >= 225 && b >= 185 && b <= 250) cream++;
          }
        }
      }
      expect(line).toBeGreaterThan(10);
      expect(colored).toBeGreaterThan(50);
      expect(cream).toBe(0);
    },
  );

  it(
    'sceneJson：传入时 ZIP 含 scene.json（UTF-8 解回信封 kind/doc.background 成立 + manifest.scene/README 标注）；不传时不含（零回归）',
    { timeout: 120_000 },
    async () => {
      // 调用方（main）构造的信封——与产线 buildSceneEnvelopeText 同形状；
      // export 侧契约是"原样 UTF-8 入包"，不认识 ProjectDoc 全貌
      const envelopeText = JSON.stringify(
        {
          kind: 'layerscape-scene-export',
          envelopeVersion: 1,
          title: '冒烟场景',
          exportedAt: Date.now(),
          doc: { background: { id: 'bg_smoke', wall: '#F5EFE2' }, scene: { items: [] } },
        },
        null,
        2,
      );
      const withScene = await buildStickerExportBundle(
        scene,
        faces,
        { scale: 1, sceneJson: envelopeText },
        catalogLookup,
      );
      const namesWith = withScene.files.map((f) => f.name);
      expect(namesWith.filter((n) => n === 'scene.json').length).toBe(1);
      const byName = new Map(withScene.files.map((f) => [f.name, f.bytes] as const));
      // UTF-8 字节解回 JSON：信封 kind 与 doc.background 成立（抽屉导入识别分支的入口形状）
      const parsed = JSON.parse(new TextDecoder().decode(byName.get('scene.json')!)) as {
        kind: string;
        doc: { background?: unknown };
      };
      expect(parsed.kind).toBe('layerscape-scene-export');
      expect(parsed.doc.background).toBeDefined();
      // manifest.scene 角色标注（仿 stickerSheet 字段风格）
      const manifestWith = JSON.parse(new TextDecoder().decode(byName.get('manifest.json')!)) as {
        scene?: { file: string; note: string };
      };
      expect(manifestWith.scene?.file).toBe('scene.json');
      expect(manifestWith.scene?.note).toContain('导入');
      // README 包内文件清单带「导入」说明行
      const readmeWith = new TextDecoder().decode(byName.get('README.txt')!);
      expect(readmeWith).toContain('scene.json');
      expect(readmeWith).toContain('导入');

      /* --- 零回归：不传 sceneJson → 不含 scene.json、manifest 无 scene 字段 --- */
      const without = await buildStickerExportBundle(scene, faces, { scale: 1 }, catalogLookup);
      expect(without.files.some((f) => f.name === 'scene.json')).toBe(false);
      const manifestJson = without.files.find((f) => f.name === 'manifest.json')!.bytes;
      const manifestWithout = JSON.parse(new TextDecoder().decode(manifestJson)) as Record<string, unknown>;
      expect('scene' in manifestWithout).toBe(false);
    },
  );
});
