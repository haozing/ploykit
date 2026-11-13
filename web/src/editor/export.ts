/**
 * 导出高清素材包引擎（【导出专项 2026-11-05】一键产出工厂可打印裁剪的素材包 ZIP）。
 *
 * 职责：把用户摆好的贴纸场景（billboard 自由贴纸 + decal 贴面物）导出为
 * "背景图 + 逐件 die-cut 贴纸 + manifest 打印规格 + 中文 README" 的素材包：
 *  - full.png：成品图——复用 renderer.drawFrame（与屏幕渲染**同一绘制管线**：
 *    view={scale:1,offset 0,0}、dpr=scale、空选择/无 pending/无手柄/无手势预览），
 *    packet 由 runPipeline（drag:null、snapEnabled:true）取得，绘制序与屏幕一致；
 *    画完后经 transparentizeShellBackdrop 抠掉烘焙米黄底（【一纸绘制改版
 *    2026-11-06】成品展示统一透明底，可叠印任意底色）；
 *  - product.png：成品套图预览（【一纸绘制改版 2026-11-06 用户裁决】一张白纸
 *    上直接绘三样：透明成品效果图 / 透明背景 / 贴纸整齐格，无卡框无文字，仅
 *    右下角「N stickers」——预览是装饰语义、美观优先，不承担生产排版；生产件仍
 *    以下述 background/sticker_sheet/stickers 为准。与导出坞预览共用同一合成
 *    实现 composeProductSheetCanvas，见该段注释）；
 *  - sticker_sheet.png：贴纸切割排版总图（【修复 2026-11-06 用户验收①】独立
 *    可打印文件——与 stickers/ 同一 renderDieCutSticker 光栅化、同一导出倍率
 *    scale、同一网格装箱 packStickerSheetCanvas，预览压带在 product.png 下带、
 *    正式裁剪可直接打印本图）；
 *  - background.png：仅房间背景壳——复用 renderer.drawShellBackground
 *    （即 drawFaces 的壳绘制段，同一实现保证逐位一致），画完后经
 *    transparentizeShellBackdrop 把烘焙在房间轮廓外的米黄底 flood-fill 抠
 *    透明（alpha=0，可叠印任意底色；【修复 2026-11-06 用户验收②】，见该函数注释）；
 *  - stickers/<序号>_<label>_<assetId>.png：每件 billboard 物品一张裁剪贴纸——
 *    直立绘制（忽略 rotationDeg——那是摆放姿态；bake flipX 镜像）+ die-cut 透明留白
 *    （轮廓膨胀法，见 renderDieCutSticker）；decal 物品不产贴纸（随背景图印刷）；
 *  - manifest.json / README.txt：打印规格与中文说明。
 *  - scene.json（【2026-11-08 场景库往返】可选，opts.sceneJson 传入才入包）：
 *    调用方构造的信封化场景文档 JSON 文本原样入包——可在编辑器场景库导入
 *    还原编辑现场。
 *
 * 【2026-11-08 print-pack 波次2】纸张载体模式（opts.paper 传入，docs/11 §3）：
 * ZIP 分文件夹——根级 README/manifest/full/product + home-print/（背景页、
 * 贴纸网格页、家用档逐件贴纸，全局 effectiveScale 语义）+ factory/（现版产物
 * 原样，100% 语义）；paper 缺省/空串 = 扁平素材包逐字节不变（零回归）。
 * 换算真源纪律（§3.3）：一切家用 mm 从 fractionOfCanvasWidth × boardWidthMm ×
 * effectiveScale 推导，绝不从像素反推；纸张几何全部消费 paper.ts（波1 底座）。
 *
 * 【2026-11-08 print-pack P2 后半】纸张模式 ZIP 再追加 factory/diecut-lines.pdf
 * （工厂刀模：每贴纸一页 = 印刷图 + CutContour 专色矢量刀线；复用工厂档光栅，
 * alpha 轮廓矢量化与专色拼装全在 cutPdf.ts——见其文件头注）。扁平模式不产
 * 此件（零回归）。
 *
 * 纪律：本模块只做"导出编排 + 贴纸光栅化"，绝不计算物品位姿（位姿真源直读
 * item.x/y/wPx 与引擎投影同式；铁律 2）。屏幕渲染零改动（renderer.ts 仅追加导出）。
 */
import {
  runPipeline,
  type BillboardItem,
  type Face,
  type FaceId,
  type RenderPacket,
  type Scene,
  type Snapshot,
} from './constraints';
import type { AssetPreset } from './preset';
import { designCanvas } from './constraints';
import { awaitSprites, getTexture, getYawPlan } from './textures';
import { drawFrame, drawShellBackground, drawYawStrips, roomShellReady, type RenderExtras } from './renderer';
import { fallbackStrips, yawStrips } from './yaw';
import { buildZip } from './export-zip';
// die-cut 包边核心（轮廓膨胀法）抽到共享模块 ./diecut——货架白边缩略图的运行时
// 烘焙与导出贴纸同用一段算法、同一种边（计划 08 §3 步骤 2）；DIE_CUT_BLEED
// 留白色是导出工艺参数，留在本文件。【2026-11-08 print-pack 波次2】家用档留白+
// 浅灰虚线走 dieCutWrapWithCutLine（同源 48 方向盖印变体，docs/11 §2.3/§3.4）
import { DIE_CUT_DIRECTIONS, DIE_CUT_RING_RADII, dieCutWrap, dieCutWrapWithCutLine, type CutLineStyle } from './diecut';
// 纸张载体抽象（docs/11 §3.1–§3.3 波1 底座）：布局解析/页面几何/背景三路由/
// 网格占格居中装箱全部直接消费——本文件只做"渲染 + 编排"（§3.2 渲染层消费
// 同一份几何数据），绝不自算纸张几何。
import {
  chooseGridOrientation,
  gridDimensionsMm,
  packGridPages,
  pagePx,
  printableMm,
  resolvePrintLayout,
  routeBackground,
  type GridItem,
  type GridPage,
  type Orientation,
  type PrintLayout,
} from './paper';
// PDF 载体（docs/11 §3.6/§7 P2 前半）：纸张模式下 ZIP 追加 home-print/
// print-pages.pdf——本文件仍只做"编排 + 逐页把与 PNG 页同一份 mm 几何喂给
// builder"，矢量/位图混合排版全部在 printPdf.ts（流式：逐页 embed 即释放）。
import {
  startPaperPagesPdf,
  type PdfGridLinesMm,
  type PdfImageSource,
  type PdfRectMm,
} from './printPdf';
// 工厂刀模 PDF（docs/11 §2.4/§3.6/§7 P2 后半）：纸张模式下 ZIP 追加
// factory/diecut-lines.pdf——每贴纸一页（印刷图+CutContour 专色矢量刀线），
// 本文件只做"编排 + 复用工厂档光栅喂页 + 成品 mm 换算"，alpha 轮廓矢量化与
// 专色拼装全部在 cutPdf.ts（消费 contour.ts 底座；流式同 printPdf）。
import { DIECUT_LINES_PDF_PATH, startFactoryCutPdf } from './cutPdf';

/* ==================== 灰图出口硬堵（2026-11-11 works 灰块事故） ==================== */

/**
 * 断言场景引用的全部 sprite 都有真实纹理；缺即抛错拒导。
 *
 * 背景：awaitSprites 的契约是"落定即就绪"（加载失败也算落定），未请求过的
 * id 更是直接视作即落定——两条路都会掉进 renderer 的 #999999 色块降级轨
 * （renderer.ts 纹理未命中分支），且导出/预览照常成功。works 两作品的灰块
 * full.png 正是这么出仓并静默上架 gallery 的（2026-11-11 事故，重导出修复
 * 见 web/scripts/reexport-works.mjs）。导出与套图预览是产品资产出口，落定
 * 后必须校验纹理真身——缺即抛错（消息带缺图 id 清单），宁可失败不可出灰图。
 */
function assertSceneTexturesLoaded(sceneSpriteIds: ReadonlySet<string>): void {
  const missing = [...sceneSpriteIds].filter((id) => getTexture(id) === null);
  if (missing.length > 0) {
    throw new Error(
      `导出中止：${missing.length} 个贴纸贴图未加载成功（${missing.join('、')}）。` +
        '请检查网络后重试；若反复出现请反馈。',
    );
  }
}

/* ==================== 常量 ==================== */

/** die-cut 留白宽（设计像素）：8px ≈ 旧 1280 画布宽的 0.625%（画布已参数化，仅作量级锚点）；若背景按 500mm 宽
 *  印刷则留白 ≈ 3.1mm，落在行业标准 2–4mm 内（留白透明、不印底色，见
 *  DIE_CUT_BLEED）。字段名 whiteBorderDesignPx 保留（manifest 契约稳定）。 */
export const WHITE_BORDER_DESIGN_PX = 8;

/** manifest 的 mm 换算档位（键固定，对应常用背景打印宽度档：A3/KT 板等） */
const MM_BUCKETS = [300, 420, 500, 600] as const;

/* ---- 纸张载体模式工艺常量（docs/11 §2.3/§3.5/§3.6，print-pack 波次2） ---- */

/** 家用剪刀档留白（mm，虚线画在留白外缘）：设计 px = round(4 ÷ 板宽 × 画布宽)
 *  （【2026-11-10 画布参数化】画布宽 = designCanvas().width；量级同旧 1280 表：
 *  300mm 板→17px、420→12、500→10、600→9，docs/11 §2.3 表）。 */
const HOME_BORDER_MM = 4;
/** 家用档裁剪线色：浅灰 ≈40% 黑（禁纯黑——剪偏残留在留白上刺眼；禁彩色——
 *  跨机不稳，docs/11 §2.3）。留白本身透明（DIE_CUT_BLEED），白纸/透明不干胶
 *  都不印黄圈。 */
const CUT_LINE_COLOR = '#999999';
/** 家用档裁剪线物理线宽（mm）≈ 2px@300DPI（比印刷 0.25pt 惯例略粗，保证喷墨
 *  低质量档清晰）；实现按贴纸光栅的 px/mm 换算成光栅像素。 */
const CUT_LINE_WIDTH_MM = 0.17;
/** 家用页贴纸光栅倍率上限（docs/11 §6.1：rasterScale cap 8）。 */
const HOME_RASTER_SCALE_CAP = 8;
/** 打印页背景源光栅倍率上限：≈14M px 量级（旧 1280×720×4² 口径），守住移动端 canvas 面积
 *  上限（iOS ≈16.7M px，docs/11 §6.3）——不足部分页脚如实标注缩放，不阻塞。 */
const PAGE_BG_SOURCE_MAX_SCALE = 4;
/** 打印页页脚带高度（mm）：100mm 校验条 + 页码/缩放标注的预留带（网格页把它
 *  加进 gridLayout 安全边整带预留；背景页利用 16:9 背景在横放页的竖向富余；
 *  tiling 页背景铺满可印区，页脚带垫白板保证可读）。 */
const PAGE_FOOTER_MM = 12;
/** 校验条长度（mm）：页脚纯黑刻度条，打印后直尺实测，不足 100mm 即被缩放。 */
const CALIBRATION_RULER_MM = 100;

/** 导出侧渲染附加态：无 pending / 无手柄 / 无手势预览——纯成品帧 */
const EXPORT_EXTRAS: RenderExtras = {
  pendingFaceId: null,
  pendingDenied: false,
  handleTargetId: null,
  gesturePreview: null,
};

/* ==================== 对外 API ==================== */

/**
 * 货架目录查找器（计划 08 §3 步骤 5：assetOf 从模块 import 改注入）：
 * main 传 `(id) => catalog.get(id)`——目录真源随项目文档在 main 侧整体替换
 * （applyProject 重建 Map），导出引擎不持目录。消费点：贴纸光栅化的色块回落
 * （paintItemSource）与 manifest/文件名的 label 来源。
 */
export type CatalogLookup = (assetId: string) => AssetPreset | undefined;

export interface StickerExportOptions {
  /** 导出倍率：设计画布（当前文档画布）→ 输出 W*scale × H*scale */
  scale: number;
  /** 背景抠底容差（欧氏距离，输出像素逐像素判定）：【2026-11-06 波次2】改由
   *  调用方从项目文档 background.keyout.tolerance 读入（keyout 只放开 tolerance
   *  这一项；奶油底判定等其余阈值保持内置）。缺省/坏值回落 16——与现役
   *  room_shell_B 的实测校准值一致（容差 10–24 清除率稳定且零残留零泄漏）。 */
  backdropTolerance?: number;
  /** 打印纸张 id（paper.ts PAPER_SIZES）：【2026-11-08 print-pack 波次2】传入即
   *  启用"纸张载体模式"（home-print/ 纸张排版页 + factory/ 工厂对接件分文件夹）；
   *  '' / 缺省 = 现行为（扁平工厂素材包，零回归）。 */
  paper?: string;
  /** 板宽真源（300|420|500|600 mm）：纸张模式的 fit 路由与家用白边毫米换算都
   *  以它为唯一换算基准（manifest 的 mmWhenCanvasWidthMm 四档表不变）。缺省 300。 */
  /** 【2026-11-08 v2】板宽由纸张自动推导（横放可印区宽，任意正 mm）——运行时只校验有限正数 */
  boardWidthMm?: number;
  /** 白边档位：'factory'=现役 8 设计 px（默认，零回归）；'home'=家用剪刀档
   *  4mm@板宽（含浅灰裁剪线，见 docs/11 §3.4）。 */
  borderTier?: 'home' | 'factory';
  /** 信封化场景文档 JSON 文本（【2026-11-08 场景库往返】可选）：调用方构造
   *  { kind:'layerscape-scene-export', … } 信封后把文本传进来，本模块只负责
   *  原样 UTF-8 入包为 scene.json——语义归 main（export 不认识 ProjectDoc
   *  全貌，只管入包）；可在编辑器「🗂 我的场景 → ⬆ 导入」还原编辑现场。
   *  缺省/空串不入包（零回归）。 */
  sceneJson?: string;
}

export interface StickerExportBundle {
  /** 解包后的全部文件（PNG bytes / manifest.json / README.txt 的 TextEncoder bytes） */
  files: { name: string; bytes: Uint8Array }[];
  zipBytes: Uint8Array;
  zipName: string; // 如 sticker-pack-20261105-2230.zip
}

/**
 * 构建素材包：等纹理与房间壳图就绪 → 跑一帧管线取绘制序 → 渲染 full /
 * background / 逐件贴纸 → 组 manifest 与 README → store-only ZIP。
 * catalog：货架目录查找器（main 注入，见 CatalogLookup）。
 * 场景几何非法时 runPipeline 抛错原样上抛（与壳"异常不崩溃"语义一致，由调用方接住）。
 */
export async function buildStickerExportBundle(
  scene: Scene,
  faces: Record<FaceId, Face>,
  opts: StickerExportOptions,
  catalog: CatalogLookup,
): Promise<StickerExportBundle> {
  const scale = opts.scale;
  if (!Number.isFinite(scale) || scale <= 0) {
    throw new Error(`导出倍率非法：${String(scale)}（需有限正数）`);
  }
  // 【2026-11-10 画布参数化】设计画布 = 当前文档画布（normalizeProject 注入；
  // 导出与屏幕同源，不再引用写死画布）。
  const cv = designCanvas();
  const backdropTol = resolveBackdropTolerance(opts.backdropTolerance);
  // sprite / 壳图均为异步加载：落定（成功+失败都算就绪）后再渲染，保证
  // getTexture/drawShellBackground 与屏幕就绪态一致。
  // 【2026-11-11 按需加载·audit H】贴图等待从"全清单落定"（texturesReady
  // 全批语义）收窄为"本场景 items 实际引用子集"（awaitSprites）：未用 sprite
  // 的 8s 超时不再拖住导出。纯等待不触发新拉取——场景 id 已由 main.applyProject
  // 批量 ensure（含此后 addItemAt 新落件的单张 ensure）；未请求过的 id 视作即
  // 落定（如测试不喂清单 → 色块轨，契约与旧版一致）。
  const sceneSpriteIds = new Set(scene.items.map((it) => it.assetId));
  await Promise.all([awaitSprites(sceneSpriteIds), roomShellReady()]);
  // 【2026-11-11 灰图出口硬堵】awaitSprites 只保证"落定"（失败也算落定），
  // 未请求过的 id 更是直接视作即落定——两条路都会掉进 renderer 的 #999999
  // 色块降级轨且导出照常成功（works 灰块事故根因：色块 full.png 静默上架）。
  // 导出是产品资产出口：落定后必须硬校验纹理真身，缺即拒导并列 id。
  assertSceneTexturesLoaded(sceneSpriteIds);

  // 一帧管线（与壳 initStore/runFrame 同式）：packet.items 数组序=绘制序（远→近）
  const result = runPipeline(
    { scene, faces, drag: null, options: { snapEnabled: true } },
    { seq: 0, scene } satisfies Snapshot,
  );
  const sceneOut = result.scene;

  /* --- full.png：成品图（与屏幕渲染同一 drawFrame） --- */
  const fullCanvas = drawExportCanvas(result.render, faces, sceneOut, scale, backdropTol);
  const fullPng = await canvasToPngBytes(fullCanvas);

  /* --- background.png：仅房间背景壳（×scale；壳绘制段与 drawFaces 同一实现，
   *  画完后 transparentizeShellBackdrop 抠掉烘焙米黄底，见 drawBackgroundCanvas） --- */
  const bgCanvas = drawBackgroundCanvas(scale, backdropTol);
  const bgPng = await canvasToPngBytes(bgCanvas);

  /* --- 可裁贴纸集合：billboard 物品（场景物品序=绘制序；decal 物品不产贴纸——
   *  它们随背景图印刷） --- */
  const billboards = sceneOut.items.filter((it): it is BillboardItem => it.renderMode === 'billboard');

  const files: { name: string; bytes: Uint8Array }[] = [];
  files.push({ name: 'full.png', bytes: fullPng });
  /* --- product.png：成品套图（单张排版图——上成品/中尺寸/下贴纸切割；与导出坞
   *  预览共用 composeProductSheetCanvas。排在 full.png 之后、生产文件之前，
   *  语义是"预览排版图"：给用户/工厂一眼看清整套货，正式生产仍以下述文件为准） --- */
  const productCanvas = composeProductSheetCanvas(result.render, faces, sceneOut, catalog, backdropTol).canvas;
  files.push({ name: 'product.png', bytes: await canvasToPngBytes(productCanvas) });
  /* --- 贴纸切割排版总图 + 逐件工厂档光栅（【print-pack 波次2】光栅化收敛为
   *  单次缓存（docs/11 §6.6）：同一内容画布同时供逐件文件、切割总图（虚线版）
   *  与工厂刀模掩膜消费。扁平模式的字节序为 sticker_sheet → background →
   *  stickers/…，与既有 smoke 契约逐字节一致） --- */
  const factoryBundles = billboards.map((it) =>
    renderDieCutStickerBundle(it, scale, catalog, {
      borderPx: Math.max(1, Math.round(WHITE_BORDER_DESIGN_PX * scale)),
      borderColor: DIE_CUT_BLEED,
      cutMask: true,
    }),
  );
  const sheetCanvas = packStickerSheetCanvas(
    factoryBundles.map((b) => b.sheetCanvas),
    Math.max(1, Math.round(cv.width * scale)),
  );
  const sheetPng = await canvasToPngBytes(sheetCanvas);
  const stickerEntries: { suffix: string; bytes: Uint8Array; bb: BillboardItem; label: string }[] = [];
  let seq = 0;
  for (const bb of billboards) {
    seq += 1;
    const label = catalog(bb.assetId)?.label ?? bb.assetId;
    stickerEntries.push({
      suffix: `${seq}_${sanitizeFilePart(label)}_${sanitizeFilePart(bb.assetId)}.png`,
      bytes: await canvasToPngBytes(factoryBundles[seq - 1]!.canvas),
      bb,
      label,
    });
  }

  /* --- 行为分岔（【2026-11-08 print-pack 波次2】docs/11 §3.7）：paper 缺省/空串
   *  = 现行为扁平工厂素材包（文件名清单与字节序零回归）；传入 paperId = 纸张
   *  载体模式（home-print/ 家用纸张页族 + factory/ 现版产物原样，分文件夹） --- */
  const paperId = typeof opts.paper === 'string' ? opts.paper.trim() : '';
  const encoder = new TextEncoder();
  // 【2026-11-08 场景库往返】可选 sceneJson：非空字符串才入包（缺省/空串不入
  // 包，扁平模式文件清单逐字节零回归）；入包点在两分支的 manifest.json 之前。
  const sceneJsonText =
    typeof opts.sceneJson === 'string' && opts.sceneJson.trim() !== '' ? opts.sceneJson : undefined;
  if (paperId === '') {
    /* ===== 扁平素材包（现行为，逐字节不变） ===== */
    files.push({ name: 'sticker_sheet.png', bytes: sheetPng });
    files.push({ name: 'background.png', bytes: bgPng });
    for (const e of stickerEntries) files.push({ name: `stickers/${e.suffix}`, bytes: e.bytes });
    const manifestStickers: ManifestSticker[] = stickerEntries.map((e) =>
      buildManifestSticker(e.bb, e.label, `stickers/${e.suffix}`),
    );
    const manifest: Manifest = {
      generatedAt: new Date().toISOString(),
      scale,
      canvas: {
        designWidth: cv.width,
        designHeight: cv.height,
        outWidth: Math.max(1, Math.round(cv.width * scale)),
        outHeight: Math.max(1, Math.round(cv.height * scale)),
      },
      whiteBorderDesignPx: WHITE_BORDER_DESIGN_PX,
      stickers: manifestStickers,
      stickerSheet: {
        file: 'sticker_sheet.png',
        stickerCount: manifestStickers.length,
        layoutNote: '网格对齐、尺寸保真（真实相对大小），与 stickers/ 一一对应',
      },
      backgroundNote: '透明底：房间轮廓外烘焙米黄底已抠除（alpha=0），可直接叠印在任何底色上',
      backgroundOnlyItems: ['挂画/地毯等贴面物随背景图印刷，非独立贴纸'],
      printNotes: [
        '300DPI 建议',
        '透明留白≈3mm@500mm 背景（不印底色；白纸/透明不干胶都干净）',
        'PNG 为 RGB，工厂印刷时会转 CMYK 略有色差',
        '轮廓切割：工厂沿贴纸留白外轮廓自动刀模；逐件 PNG 不画可见线，家用/预览才画浅灰虚线',
      ],
    };
    // 【2026-11-08 场景库往返】传了 sceneJson 才入包：scene.json（信封化场景
    // 文档，可经场景库导入还原编辑现场）+ manifest.scene 角色标注
    if (sceneJsonText !== undefined) {
      manifest.scene = { file: 'scene.json', note: SCENE_JSON_NOTE };
      files.push({ name: 'scene.json', bytes: encoder.encode(sceneJsonText) });
    }
    files.push({ name: 'manifest.json', bytes: encoder.encode(JSON.stringify(manifest, null, 2) + '\n') });
    files.push({ name: 'README.txt', bytes: encoder.encode(buildReadmeText(manifest)) });
  } else {
    /* ===== 纸张载体模式（docs/11 §3，设计权威） ===== */
    const boardWidthMm = opts.boardWidthMm ?? 300;
    if (!(Number.isFinite(boardWidthMm) && boardWidthMm > 0)) {
      throw new Error(`板宽非法：${String(boardWidthMm)}（需有限正数 mm）`);
    }
    // 未知 paperId 在此上抛（resolvePrintLayout 校验；与场景几何"异常不崩溃"
    // 语义一致，由调用方接住）
    const layout = resolvePrintLayout(paperId);
    const ppm = layout.pxPerMm;
    const bgHeightMm = (boardWidthMm * cv.height) / cv.width; // 16:9 背景物理高
    const route = routeBackground(layout, boardWidthMm, bgHeightMm);
    // 家用包全局唯一 effectiveScale（docs/11 §3.3 一致性纪律）：背景与所有贴纸
    // 同缩放（one-to-one/scaled=该值；tiling=1），贴纸贴上打印背景才不成比例失调
    const effectiveScale = route.scale;
    const effBgWmm = round1(boardWidthMm * effectiveScale);
    const effBgHmm = round1(bgHeightMm * effectiveScale);
    const paperLabel = layout.paper.label;
    const pctLabel = route.kind === 'scaled' ? `缩放 ${Math.round(effectiveScale * 100)}%` : '100%';

    /* --- PDF 打印页 home-print/print-pages.pdf（docs/11 §3.6/§7 P2 前半）：
     *  流式 builder——背景页们与网格页们按生成序逐页 addPage（页序=背景页们+
     *  贴纸网格页们），每页喂"与 PNG 页同一份"mm 几何/同一份贴纸光栅（PDF 版
     *  复用同一套布局与光栅，不另起炉灶）；页脚几何在 start 给定，文档元信息
     *  在 finish 给定（pageCount 此时才可知）。 --- */
    const printPdf = await startPaperPagesPdf(layout, { rulerMm: CALIBRATION_RULER_MM, footerMm: PAGE_FOOTER_MM });

    /* --- 背景页 home-print/background-page-XX.png（三路由渲染；逐页生成→编码→
     *  释放，绝不持有页数组——A3@300DPI 单页 ≈70MB RGBA，docs/11 §6.3） --- */
    let backgroundPages = 0;
    {
      // 页渲染源：目标像素超过导出倍率源分辨率时升档重光栅（上限见常量；仍不足
      // 则如实使用、页脚标注缩放，不阻塞——docs/11 §5 源分辨率纪律）
      const targetBgWpx = boardWidthMm * effectiveScale * ppm;
      const pageBgScale = Math.max(scale, Math.min(PAGE_BG_SOURCE_MAX_SCALE, Math.ceil(targetBgWpx / cv.width)));
      const bgPageSource = pageBgScale === scale ? bgCanvas : drawBackgroundCanvas(pageBgScale, backdropTol);
      if (route.kind === 'tiling') {
        const total = route.pagesX * route.pagesY;
        for (let row = 0; row < route.pagesY; row++) {
          for (let col = 0; col < route.pagesX; col++) {
            backgroundPages += 1;
            const label = `${paperLabel} · 拼接 ${backgroundPages}/${total} · 重叠 ${route.overlapMm}mm · 100%`;
            const drawn = drawTilingBackgroundPage(bgPageSource, layout, route, boardWidthMm, bgHeightMm, { row, col }, label);
            files.push({ name: `home-print/background-page-${pad2(backgroundPages)}.png`, bytes: await canvasToPngBytes(drawn.canvas) });
            await printPdf.addPage({ kind: 'background', label, images: drawn.pdfImages, marks: drawn.pdfMarks });
          }
        }
      } else {
        backgroundPages = 1;
        const label = `${paperLabel} · ${pctLabel} · 目标 ${fmtMm(effBgWmm)}×${fmtMm(effBgHmm)}mm · 第 1/1 页`;
        const drawn = drawFitBackgroundPage(bgPageSource, layout, route, boardWidthMm, bgHeightMm, label);
        files.push({ name: 'home-print/background-page-01.png', bytes: await canvasToPngBytes(drawn.canvas) });
        await printPdf.addPage({ kind: 'background', label, images: drawn.pdfImages });
      }
    } // bgPageSource 出块即释放

    /* --- 贴纸网格页 home-print/sticker-pages/page-XX.png（§3.2 占格居中装箱） ---
     * 页脚带从网格可印区整带预留（gridLayout 安全边 = 纸张边 + 页脚带高）——
     * 网格永不压校验条；manifest.paper.printMarginMm 仍如实记纸张安全边。 */
    const gridLayout = resolvePrintLayout(paperId, { marginMm: layout.marginMm + PAGE_FOOTER_MM });
    const orientation = chooseGridOrientation(gridLayout);
    const borderDesignPx = homeBorderDesignPx(boardWidthMm);
    const homeRasterScales: number[] = [];
    const gridItems: GridItem[] = billboards.map((bb, i) => {
      const w = bb.wPx > 0 ? bb.wPx : 1;
      const aspectRaw = bb.aspectPx ?? 1;
      const aspect = aspectRaw > 0 ? aspectRaw : 1;
      const designH = w / aspect;
      // 目标像素 = 物理 mm × pxPerMm；物理 mm 一律 fraction×板宽×effectiveScale
      // 推导（§3.3 单一换算真源：绝不从像素反推）。格块占格按"含白边整件"计
      // ——相邻件白边相接 = 内容间距 2×4mm（docs/11 §2.4 间距语义）。
      const contentWpx = (w / cv.width) * boardWidthMm * effectiveScale * ppm;
      const fullWpx = ((w + 2 * borderDesignPx) / cv.width) * boardWidthMm * effectiveScale * ppm;
      const fullHpx = ((designH + 2 * borderDesignPx) / cv.width) * boardWidthMm * effectiveScale * ppm;
      // 源光栅分辨率与 opts.scale 解耦（docs/11 §6.1）：改导出倍率不得改变纸张排版
      homeRasterScales.push(Math.min(HOME_RASTER_SCALE_CAP, Math.max(scale, Math.ceil(contentWpx / w))));
      return { id: i, widthPx: fullWpx, heightPx: fullHpx };
    });
    const packed = packGridPages(gridItems, gridLayout, orientation);
    // 家用档光栅只对落格件生成（unplaced 件在 home-print 整体省略，走 factory）
    const homeRasters = new Map<number, HTMLCanvasElement>();
    for (const page of packed.pages) {
      for (const pl of page.placements) {
        if (homeRasters.has(pl.id)) continue;
        homeRasters.set(
          pl.id,
          renderHomeDieCutSticker(billboards[pl.id]!, homeRasterScales[pl.id]!, catalog, boardWidthMm, effectiveScale),
        );
      }
    }
    for (const page of packed.pages) {
      const label = `${paperLabel} · ${pctLabel} · 贴纸排版 · 第 ${page.page + 1}/${packed.pages.length} 页`;
      const drawn = drawStickerGridPage(page, gridLayout, orientation, homeRasters, label, Math.round(layout.marginMm * ppm));
      files.push({ name: `home-print/sticker-pages/page-${pad2(page.page + 1)}.png`, bytes: await canvasToPngBytes(drawn.canvas) });
      // 网格页喂 PDF：placement 逐件矩形（同一 homeRasters 光栅，零重复光栅化）
      // + 淡灰格线几何（vector 在 printPdf 层绘制）
      await printPdf.addPage({
        kind: 'grid',
        label,
        orientation,
        images: drawn.pdfImages,
        gridLines: drawn.pdfGridLines,
      });
    }
    /* --- PDF 收口：home-print/print-pages.pdf（P2 前半）。PNG 页保留不动
     *  （备用单页图，docs/11 §3.6"PDF 为主载体、PNG 降级备用"）。 --- */
    files.push({
      name: 'home-print/print-pages.pdf',
      bytes: await printPdf.finish({
        paperLabel,
        route: route.kind,
        scalePct: Math.round(effectiveScale * 100),
        pageCount: backgroundPages + packed.pages.length,
      }),
    });

    /* --- 家用档逐件贴纸 home-print/stickers/…（4mm 透明留白 + 浅灰虚线）；
     *  unplaced 件（超整页）不出网格页、home-print 省略，README/manifest 指路
     *  factory 文件夹（docs/11 §3.2 超大兜底） --- */
    const unplacedFactoryFiles: string[] = packed.unplaced.map((g) => {
      const bb = billboards[g.id]!;
      const label = catalog(bb.assetId)?.label ?? bb.assetId;
      return `factory/stickers/${g.id + 1}_${sanitizeFilePart(label)}_${sanitizeFilePart(bb.assetId)}.png`;
    });
    let homeStickerCount = 0;
    for (let i = 0; i < billboards.length; i++) {
      const raster = homeRasters.get(i);
      if (raster === undefined) continue; // unplaced：home-print 里省略
      homeStickerCount += 1;
      files.push({ name: `home-print/stickers/${stickerEntries[i]!.suffix}`, bytes: await canvasToPngBytes(raster) });
    }

    /* --- factory/ 文件夹：现版产物原样（透明留白、无可见线、100% 语义） --- */
    files.push({ name: 'factory/sticker_sheet.png', bytes: sheetPng });
    files.push({ name: 'factory/background.png', bytes: bgPng });
    for (const e of stickerEntries) files.push({ name: `factory/stickers/${e.suffix}`, bytes: e.bytes });
    const manifestStickers: ManifestSticker[] = stickerEntries.map((e) =>
      buildManifestSticker(e.bb, e.label, `factory/stickers/${e.suffix}`),
    );

    /* --- factory/diecut-lines.pdf（【print-pack P2 后半】docs/11 §2.4/§3.6/§7：
     *  CutContour 专色矢量刀模——每贴纸一页（印刷图=工厂档光栅 embedPng 按真实
     *  mm 摆放 + 刀线=同一光栅 alpha 轮廓 1pt 闭合矢量，复用同一次光栅结果绝不
     *  重复光栅化）。成品（含白边）真实 mm 从设计像素×板宽换算（与 manifest
     *  mmWhenCanvasWidthMm 同式，§3.3 单一换算真源纪律：绝不从光栅像素反推）；
     *  alpha 轮廓矢量化与专色拼装全在 cutPdf.ts（专色拼装失败回落品红，
     *  cutColorKind 如实回显供 manifest/README 标注）。 --- */
    const perMm = boardWidthMm / cv.width;
    const stickerCutMm = billboards.map((bb) => {
      const aspectRaw = bb.aspectPx ?? 1;
      const aspect = aspectRaw > 0 ? aspectRaw : 1;
      return {
        wMm: (bb.wPx + 2 * WHITE_BORDER_DESIGN_PX) * perMm,
        hMm: (bb.wPx / aspect + 2 * WHITE_BORDER_DESIGN_PX) * perMm,
      };
    });
    let cutSpot: 'CutContour' | 'magenta' | undefined;
    if (billboards.length > 0) {
      const cutPdf = await startFactoryCutPdf();
      for (let i = 0; i < factoryBundles.length; i++) {
        const mm = stickerCutMm[i]!;
        await cutPdf.addSticker({
          canvas: factoryBundles[i]!.canvas,
          // 透明留白后印刷图 alpha 只剩内容，刀线改描"内容+留白"掩膜
          cutMaskCanvas: factoryBundles[i]!.cutMask,
          widthMm: mm.wMm,
          heightMm: mm.hMm,
        });
      }
      cutSpot = cutPdf.cutColorKind;
      files.push({ name: DIECUT_LINES_PDF_PATH, bytes: await cutPdf.finish() });
      // 每贴纸刀线页指引（文件名引用即可——逐点刀线坐标不进 manifest）
      manifestStickers.forEach((s, i) => {
        s.cutPathNote = `刀线：${DIECUT_LINES_PDF_PATH} 第 ${i + 1} 页（每贴纸一页）`;
      });
    }

    /* --- manifest.json / README.txt（纸张模式扩展字段，docs/11 §3.7） --- */
    const whiteBorderTier = opts.borderTier ?? 'factory';
    const manifest: Manifest = {
      generatedAt: new Date().toISOString(),
      scale,
      canvas: {
        designWidth: cv.width,
        designHeight: cv.height,
        outWidth: Math.max(1, Math.round(cv.width * scale)),
        outHeight: Math.max(1, Math.round(cv.height * scale)),
      },
      whiteBorderDesignPx: WHITE_BORDER_DESIGN_PX,
      whiteBorderTier,
      whiteBorderMm:
        whiteBorderTier === 'home'
          ? round1((borderDesignPx / cv.width) * boardWidthMm)
          : round1((WHITE_BORDER_DESIGN_PX / cv.width) * boardWidthMm),
      // 工厂刀模件（P2 后半）：billboard 为 0 时不产（cutSpot 缺省 → 字段缺省）
      ...(cutSpot !== undefined
        ? { factoryPdf: DIECUT_LINES_PDF_PATH, factoryPdfSpot: cutSpot }
        : {}),
      stickers: manifestStickers,
      stickerSheet: {
        file: 'factory/sticker_sheet.png',
        stickerCount: manifestStickers.length,
        layoutNote: '网格对齐、尺寸保真（真实相对大小），与 factory/stickers/ 一一对应',
      },
      backgroundNote: '透明底：房间轮廓外烘焙米黄底已抠除（alpha=0），可直接叠印在任何底色上',
      backgroundOnlyItems: ['挂画/地毯等贴面物随背景图印刷，非独立贴纸'],
      paper: {
        id: layout.paper.id,
        widthMm: layout.paper.widthMm,
        heightMm: layout.paper.heightMm,
        printMarginMm: layout.marginMm,
        dpi: layout.dpi,
        gridCellMm: layout.cellMm,
      },
      paperPrint: {
        route: route.kind,
        effectiveScale,
        effectiveBackgroundWidthMm: effBgWmm,
        backgroundPages,
        stickerPages: packed.pages.length,
        calibrationRulerMm: CALIBRATION_RULER_MM,
        unplacedStickers: unplacedFactoryFiles,
        pdfFile: 'home-print/print-pages.pdf',
        ...(route.kind === 'tiling' ? { pagesX: route.pagesX, pagesY: route.pagesY, overlapMm: route.overlapMm } : {}),
      },
      folders: {
        homePrint: [
          `家用打印机自印用（整张自切型不干胶 + 剪刀）：页面按全局缩放 ${pctLabel} 排版（paperPrint.effectiveScale）`,
          'background-page-XX.png＝背景页（页脚含 100mm 校验条；tiling 时按「拼接 i/n · 重叠」对齐）',
          'sticker-pages/page-XX.png＝贴纸网格排版页（淡灰格线、块内居中）',
          `stickers/＝家用档逐件贴纸（透明留白 ${String(round1((borderDesignPx / cv.width) * boardWidthMm))}mm + 浅灰虚线，共 ${homeStickerCount} 张）`,
        ],
        factory: [
          '工厂/文印店对接用（100% 语义，现版素材包原样：透明底、透明留白、无可见线）',
          'background.png / sticker_sheet.png / stickers/ 的对接与打印方法见本 README 第二、三节',
          ...(cutSpot !== undefined
            ? [
                `diecut-lines.pdf＝工厂刀模页（每贴纸一页：印刷图 + 1pt 矢量刀线，刀线沿透明留白外缘=成品线；`,
                cutSpot === 'CutContour'
                  ? '刀线为 CutContour 专色（Separation），可直接出刀模）'
                  : '刀线为纯品红（100% M）——请工厂按轮廓转为 CutContour 专色后出刀模）',
              ]
            : []),
        ],
      },
      printNotes: [
        '300DPI 建议',
        '透明留白≈3mm@500mm 背景（不印底色；白纸/透明不干胶都干净）',
        'PNG 为 RGB，工厂印刷时会转 CMYK 略有色差',
        '轮廓切割：工厂沿贴纸留白外轮廓自动刀模；逐件 PNG 不画可见线，家用/预览才画浅灰虚线',
        '家用打印：勿选「无边距/borderless」——驱动会擅自放大画面裁掉边缘，尺寸失真且易蹭墨',
        '家用打印：必须选「实际大小/100%」（勿选「适应页面」），打印后量页内校验条：应为 100mm，不足即被缩放',
      ],
    };
    // 【2026-11-08 场景库往返】同扁平分支：scene.json 入包 + manifest.scene 标注
    if (sceneJsonText !== undefined) {
      manifest.scene = { file: 'scene.json', note: SCENE_JSON_NOTE };
      files.push({ name: 'scene.json', bytes: encoder.encode(sceneJsonText) });
    }
    files.push({ name: 'manifest.json', bytes: encoder.encode(JSON.stringify(manifest, null, 2) + '\n') });
    files.push({ name: 'README.txt', bytes: encoder.encode(buildReadmeText(manifest)) });
  }

  /* --- ZIP（store-only） --- */
  const zipBytes = buildZip(files);
  return { files, zipBytes, zipName: stampZipName(new Date()) };
}

/** 触发浏览器下载（Blob + 临时 <a download>；仅浏览器环境可用） */
export function downloadBytes(name: string, bytes: Uint8Array, mime: string): void {
  // TS 5.9 lib.dom 把 BlobPart 收窄为 ArrayBufferView<ArrayBuffer>；入参契约按
  // 通用 Uint8Array（ArrayBufferLike 底衬）声明，此处收窄安全（bytes 必为普通
  // ArrayBuffer 承载的实图数据，绝无 SharedArrayBuffer）。
  const blob = new Blob([bytes as unknown as BlobPart], { type: mime });
  const url = URL.createObjectURL(blob);
  try {
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
  } finally {
    // 立即 revoke 在部分浏览器会打断下载：延后回收
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
}

/* ==================== 成品套图（单张排版合成） ====================
 * 【一纸绘制改版 2026-11-06 用户裁决】"就像一张纸上绘制的"：去掉全部白卡
 * 分框 / 圆角裁切 / 卡间 gap / 中部尺寸文字，三样内容直接画在同一张纸面上，
 * 仅保留右下角极小「共 N 件」。三段纵排（整幅 900×900，与导出坞预览卡
 * aspect-ratio 1/1 对齐）：
 *  - 上：成品效果图（drawExportCanvas 透明化版，大、居中——full.png 同管线
 *    同透明化，"成品展示统一用透明图"）；
 *  - 中：背景图（drawBackgroundCanvas(1) 同一 transparentizeShellBackdrop 透
 *    明化，缩小居中——两者同轮廓，靠有无物品区分，不加文字标签）；
 *  - 下：物品贴纸整齐排列（透明留白贴纸 + 柔影，
 *    无描边框），统一格装饰网格；与生产件 sticker_sheet.png（packSticker
 *    SheetCanvas 尺寸保真网格）**刻意不同**：预览每件等比缩放到格内居中、
 *    小物件也放大到格宽、整齐美观优先、不保真实相对大小；生产语义"大小
 *    一致、数量一致才能贴图"只由生产件承载。空场景给引导文案。
 * 纸面用白纸：透明化后的房间（墙体奶白/地板木色 + 深木描边天然边界）与白纸
 * 对比清晰；奶油纸与墙体奶白太接近、对比不足。scale 恒为 1（给人看的预览）。
 * ================================================================ */

/** 成品套图取色（【2026-11-06 用户裁决】全部白底——垫色与描边均已删，纸上
 *  元素的立体感/轮廓统一由**柔影**承载（贴纸浮在纸上的 die-cut 质感））；
 *  ink-soft 仅剩「共 N 件」与空场景文案 */
const SHEET_PAPER = '#FFFFFF';
const SHEET_INK_SOFT = '#A98F6F';
/** 柔影（--ink 暖棕；贴纸自带透明留白 + 浅灰虚线，影落在留白外 = 标准 die-cut 观感） */
const STICKER_SHADOW_COLOR = 'rgba(107, 83, 53, 0.20)';
/** 标注字体栈（与 index.html body 同栈，画布内直接写 family） */
const SHEET_FONT = '"Baloo 2", "Nunito", "PingFang SC", "Microsoft YaHei", sans-serif';

/** 套图预览（悬浮放大用）：url=900×动态高 套图；h=画布高（热区按 contain-fit
 *  映射需要）；stickers=每张贴纸的独立 dataURL 与其在套图上的格位（sheet 坐标
 *  系）——导出坞据此铺热区层做划过放大 */
export interface ProductSheetPreview {
  url: string;
  h: number;
  stickers: { url: string; x: number; y: number; w: number; h: number }[];
}

/**
 * 成品套图预览（导出坞「套图预览」用，scale=1）：一张 900×900 套图 + 每张贴纸
 * 的独立 dataURL/格位（悬浮放大热区）。catalog/backdropTolerance 语义与
 * buildStickerExportBundle 相同（main 注入项目货架目录与背景抠底容差）。
 * 空场景（无 billboard）下部给引导文案，stickers 为空数组，整图仍是合法 PNG。
 */
export async function renderProductSheetPreview(
  scene: Scene,
  faces: Record<FaceId, Face>,
  catalog: CatalogLookup,
  backdropTolerance?: number,
): Promise<ProductSheetPreview> {
  // 【2026-11-11 按需加载·audit H】同 buildStickerExportBundle：等待收窄为
  // 场景引用子集（成功+失败都算落定；未请求过的 id 视作即落定，不触发拉取）。
  const sceneSpriteIds = new Set(scene.items.map((it) => it.assetId));
  await Promise.all([awaitSprites(sceneSpriteIds), roomShellReady()]);
  // 灰图出口硬堵（同 buildStickerExportBundle）：预览也不许出色块图。
  assertSceneTexturesLoaded(sceneSpriteIds);
  const result = runPipeline(
    { scene, faces, drag: null, options: { snapEnabled: true } },
    { seq: 0, scene } satisfies Snapshot,
  );
  const { canvas, cells, stickers } = composeProductSheetCanvas(
    result.render,
    faces,
    result.scene,
    catalog,
    resolveBackdropTolerance(backdropTolerance),
  );
  return {
    url: canvas.toDataURL('image/png'),
    h: canvas.height,
    stickers: cells.map((c, i) => ({
      url: stickers[i]!.toDataURL('image/png'),
      x: c.x,
      y: c.y,
      w: c.w,
      h: c.h,
    })),
  };
}

/** 成品套图画布合成（纯绘制、无异步；预览与 ZIP product.png 共用此实现，
 *  保证"面板所见 = ZIP 所得"；返回画布 + 每张贴纸光栅（与 cells 同序）+ 格位。
 *  【2026-11-06 用户验收⑪·紧凑长方形】排版规则（用户裁决："整体变成长方形，
 *  左右别留太大空白"——空行不再撑高画布）：
 *   - 下部固定 6 列，行数 = ceil(rest/6) **按实际件数自适应**（钳上限 5 行，
 *     超出部分不再绘制，容量 右4+下30）；空格留白不补位；
 *   - 右列固定"1 背景 + 4 贴纸"，贴纸格与下部**完全同尺寸**（128×128，2 列
 *     同格线 → colW=268 → 成品图宽=536）；右列总高（背景+14+2 行格=432.75）
 *     高于 16:9 成品图（301.5）→ 上部区高取较大者，成品图在左上垂直居中；
 *   - 整图高 H = 上部区 + 26 + 下部实际行数 + 纸边（rest=0 时只有上部区）。 */
function composeProductSheetCanvas(
  packet: RenderPacket,
  faces: Record<FaceId, Face>,
  scene: Scene,
  catalog: CatalogLookup,
  backdropTol: number,
): { canvas: HTMLCanvasElement; cells: SheetCellRect[]; stickers: HTMLCanvasElement[] } {
  const cv = designCanvas(); // 【2026-11-10 画布参数化】当前文档画布
  const W = 900;
  const PAD = 36; // 纸面外缘留白
  const GAP = 12;
  const COL_GAP = 24; // 成品图与右列的间距
  const contentW = W - PAD * 2; // 828
  const RIGHT_COLS = 2;
  const RIGHT_ROWS = 2;
  const BOTTOM_COLS = 6;
  const BOTTOM_MAX_ROWS = 5;

  const billboards = scene.items.filter((it): it is BillboardItem => it.renderMode === 'billboard');

  /* ---- 几何求解（右缘三线合一，全部由下部 6 列反推；格全区统一 128） ---- */
  const cell = (contentW - (BOTTOM_COLS - 1) * GAP) / BOTTOM_COLS; // = 128
  const colW = RIGHT_COLS * cell + GAP; // 右列宽（2 列贴纸同格线）= 268
  const colX = PAD + contentW - colW - COL_GAP; // 成品图可用右界=colX−COL_GAP
  const rightEdge = PAD + contentW;
  const bgH = (colW * cv.height) / cv.width; // 16:9 等比 ≈150.75
  const bgY = PAD;
  const gridTopY = bgY + bgH + 14;
  const rightGridH = RIGHT_ROWS * cell + (RIGHT_ROWS - 1) * GAP; // 右列 2 行格高 = 268
  const rightBottom = gridTopY + rightGridH; // 右列底 = 468.75
  // 上部区高 = 右列底 + 纸边（成品图在区内自适应放大并居中）
  const topH = rightBottom + PAD; // = 504.75
  const bottomY = topH + 26;
  const restCount = Math.max(0, billboards.length - RIGHT_COLS * RIGHT_ROWS);
  const restRows = restCount > 0
    ? Math.min(BOTTOM_MAX_ROWS, Math.ceil(restCount / BOTTOM_COLS))
    : 0;
  // 整图高：下部实际行数 + 纸边（rest=0 → 只有上部区，紧凑长方形）
  const H = bottomY + restRows * cell + Math.max(0, restRows - 1) * GAP + PAD;

  const canvas = createCanvas(W, H);
  const ctx = get2d(canvas);
  ctx.fillStyle = SHEET_PAPER;
  ctx.fillRect(0, 0, W, H);

  /* ---- 左上：成品效果图（【2026-11-06 用户验收⑨⑩】白边裁除+放大+整张贴纸化：
   *  渲染整幅后按房间本体包围盒裁到"墙面+地面"（cropEffectToRoom），再包一圈
   *  透明留白（【2026-11-13】去奶油边；留白不印色，纸面柔影落边外）——整张成品
   *  仍是一张"大贴纸"，contain-fit 放大到左上可用区（536×~433）最大尺寸 ---- */
  const croppedEffect = cropEffectToRoom(drawExportCanvas(packet, faces, scene, 1, backdropTol), faces);
  const effectBorder = 12; // 大贴纸留白宽（px）——大于单贴纸的 8，随本体尺寸成比例
  const wrappedEffect = dieCutWrap(croppedEffect, effectBorder, DIE_CUT_BLEED);
  const availEffectW = colX - COL_GAP - PAD; // = 536
  const availEffectH = topH - PAD * 2; // ≈432.75
  const fitK = Math.min(availEffectW / wrappedEffect.width, availEffectH / wrappedEffect.height);
  const effectW = wrappedEffect.width * fitK;
  const effectH = wrappedEffect.height * fitK;
  const effectX = PAD + (availEffectW - effectW) / 2;
  const effectY = PAD + (availEffectH - effectH) / 2;
  drawSoftShadowImage(ctx, wrappedEffect, effectX, effectY, effectW, effectH, 8);

  /* ---- 右上：背景图（柔影同语言；与成品图靠有无物品区分） ---- */
  drawSoftShadowImage(ctx, drawBackgroundCanvas(1, backdropTol), colX, bgY, colW, bgH, 5);

  if (billboards.length === 0) {
    // 空场景：下部中央给引导文案（与面板「先从左侧添加贴纸～」同语气），整图仍完整
    ctx.fillStyle = SHEET_INK_SOFT;
    ctx.font = `700 16px ${SHEET_FONT}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText('No cuttable stickers yet — add items and the cut list will appear here', W / 2, (bottomY + H - PAD) / 2);
    return { canvas, cells: [], stickers: [] };
  }
  const stickerCanvases = billboards.map((it) => renderPreviewDieCutSticker(it, 2, catalog)); // scale=2 防格内放大发糊
  const rightList = stickerCanvases.slice(0, RIGHT_COLS * RIGHT_ROWS);
  const restList = stickerCanvases.slice(RIGHT_COLS * RIGHT_ROWS);
  const cells: SheetCellRect[] = [];
  if (rightList.length > 0) {
    // 右上 2×2（与下部完全同尺寸的格）
    cells.push(...drawStickerCells(ctx, rightList, colX, gridTopY, colW, RIGHT_COLS, cell, cell, GAP));
  }
  if (restList.length > 0) {
    // 下部：其余贴纸（6 列固定；空格留白不补位；超出 30 件的部分不绘制）
    cells.push(...drawStickerCells(ctx, restList.slice(0, BOTTOM_COLS * BOTTOM_MAX_ROWS), PAD, bottomY, contentW, BOTTOM_COLS, cell, cell, GAP));
  }
  // 右下「共 N 件」（数量口径与 README/manifest 互为印证）
  ctx.fillStyle = SHEET_INK_SOFT;
  ctx.font = `700 12px ${SHEET_FONT}`;
  ctx.textAlign = 'right';
  ctx.textBaseline = 'alphabetic';
  ctx.fillText(`${billboards.length} stickers`, rightEdge, H - PAD + 12);
  return { canvas, cells, stickers: stickerCanvases };
}

/** 套图格位（sheet 坐标系；悬浮放大热区定位用） */
interface SheetCellRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

/**
 * 成品图裁边（【2026-11-06 二轮修复·线框直切】只留"墙面+地面"本体）：
 * 用户裁决——不再做 alpha 扫描+安全边，直接拿**背景线框数据**（三面 quad
 * 顶点范围，几何精确已知）切图：ceil/floor 向内取整成整数窗口后 drawImage。
 * 为什么退掉"alpha∩线框+6px 安全边"：壳图墙体外缘自带 1-2px 浅色高光线
 * （AI 绘制风格，位于线框外侧 1-2px；实测颜色距米黄底 ≈17.9 > 抠底容差 16，
 * flood-fill 抠不掉）——6px 安全边恰好把这条残线留在窗内，die-cut 包边再把它
 * 膨胀成留白竖条（用户截图的"两条竖线"，左 x 37-50 / 右 x 532-546）。
 * 线框恰在残线内侧：向内取整直切即排除残线，切线落在外墙实木边上
 * （左缘 x=220 实测 RGB(105,71,42) 纯木色），自身 AA 损失 ≤1px 且被包边
 * 覆盖。无面数据/空窗防御性原样返回整幅。
 */
function cropEffectToRoom(
  src: HTMLCanvasElement,
  faces: Record<FaceId, Face>,
): HTMLCanvasElement {
  // 房间本体包围盒（三面 quad 顶点范围；quad 即屏幕坐标）
  let rMinX = Infinity;
  let rMinY = Infinity;
  let rMaxX = -Infinity;
  let rMaxY = -Infinity;
  for (const face of Object.values(faces)) {
    for (const pt of face.quad) {
      if (pt.x < rMinX) rMinX = pt.x;
      if (pt.x > rMaxX) rMaxX = pt.x;
      if (pt.y < rMinY) rMinY = pt.y;
      if (pt.y > rMaxY) rMaxY = pt.y;
    }
  }
  if (!Number.isFinite(rMinX)) return src; // 无面数据防御
  // 线框直切（ceil/floor 向内取整；钳到画布——pInnerTop y 为负时顶边取 0）
  const minX = Math.max(0, Math.ceil(rMinX));
  const minY = Math.max(0, Math.ceil(rMinY));
  const maxX = Math.min(src.width - 1, Math.floor(rMaxX));
  const maxY = Math.min(src.height - 1, Math.floor(rMaxY));
  const w = maxX - minX + 1;
  const h = maxY - minY + 1;
  if (w <= 0 || h <= 0) return src; // 空窗防御
  const out = createCanvas(w, h);
  get2d(out).drawImage(src, minX, minY, w, h, 0, 0, w, h);
  return out;
}

/**
 * 纸上图片柔影绘制（【2026-11-06 用户验收⑤】黑框删除后的统一轮廓语言）：
 * 与贴纸同款柔影（暖棕、随尺寸自适应），白纸上的图/贴纸都"浮在纸上"。
 */
function drawSoftShadowImage(
  ctx: CanvasRenderingContext2D,
  img: HTMLCanvasElement,
  x: number,
  y: number,
  w: number,
  h: number,
  blur: number,
): void {
  ctx.save();
  ctx.shadowColor = STICKER_SHADOW_COLOR;
  ctx.shadowBlur = blur;
  ctx.shadowOffsetY = Math.max(2, Math.round(blur * 0.35));
  ctx.drawImage(img, x, y, w, h);
  ctx.restore();
}

/**
 * 白底排版上的贴纸绘制（【2026-11-06 用户验收②】柔影替代发丝描边）：
 * 旧 8 向盖印灰剪影有两个毛病——自带半透明地面阴影的贴纸（盆栽类）整片阴影
 * 被染成灰疙瘩，细线也偏生硬。改为 canvas 原生柔影（shadowBlur 沿 alpha 轮廓
 * 自然衰减，半透明像素按比例透光）：贴纸"浮在纸上"的标准 die-cut 观感，影落
 * 在边外。贴纸文件本身不变（生产件是透明留白 PNG）。
 */
function drawStickerOnPaper(
  ctx: CanvasRenderingContext2D,
  sticker: HTMLCanvasElement,
  x: number,
  y: number,
  w: number,
  h: number,
): void {
  ctx.save();
  const minSide = Math.max(24, Math.min(w, h));
  ctx.shadowColor = STICKER_SHADOW_COLOR;
  ctx.shadowBlur = Math.max(3, Math.round(minSide * 0.07));
  ctx.shadowOffsetY = Math.max(1, Math.round(minSide * 0.035));
  ctx.drawImage(sticker, x, y, w, h);
  ctx.restore();
}

/**
 * 统一格尺寸的贴纸单元铺排（【2026-11-06 用户验收④·一体分布排版】专用）：
 * cols 列、cellW/cellH 统一格（右上区与下部区共用同一尺寸），n 件按行铺满、
 * 格内 contain-fit 居中 + 柔影（drawStickerOnPaper）。
 * 上游（composeProductSheetCanvas）保证 stickers.length ≤ cols×可用行数 容量。
 * 返回每件的实际绘制矩形（sheet 坐标系，与入参同序）——悬浮放大热区定位用。
 */
function drawStickerCells(
  ctx: CanvasRenderingContext2D,
  stickers: readonly HTMLCanvasElement[],
  x: number,
  y: number,
  w: number,
  cols: number,
  cellW: number,
  cellH: number,
  gap: number,
): SheetCellRect[] {
  const rects: SheetCellRect[] = [];
  for (let i = 0; i < stickers.length; i++) {
    const s = stickers[i]!;
    const col = i % cols;
    const row = Math.floor(i / cols);
    const k = Math.min(cellW / s.width, cellH / s.height); // contain-fit
    const dw = s.width * k;
    const dh = s.height * k;
    const dx = x + col * (cellW + gap) + (cellW - dw) / 2; // 格内水平居中 → 列严格对齐
    const dy = y + row * (cellH + gap) + (cellH - dh) / 2; // 格内垂直居中 → 行严格对齐
    drawStickerOnPaper(ctx, s, Math.round(dx), Math.round(dy), Math.round(dw), Math.round(dh));
    rects.push({ x: dx, y: dy, w: dw, h: dh });
  }
  return rects;
}

/**
 * 白底贴纸切割排版画布（【修复 2026-11-06 用户验收①】网格对齐装箱，取代旧
 * 行式贪心——不同大小混排、行参差不齐观感乱；【2026-11-06 用户裁决】底色
 * 亚麻→白，贴纸立体感由柔影承载（drawStickerOnPaper）：
 *  - 尺寸保真：每件贴纸按光栅化原尺寸（wPx×scale 输出像素）绘制——"会印出
 *    多大就画多大"（物理尺寸 = manifest.mmWhenCanvasWidthMm），相对大小永不
 *    失真；最大件超 sheetWMax 或总高超 SHEET_H_MAX 时**整体**等比缩小重排
 *    （相对大小不变），绝不单件缩放、绝不丢件；
 *  - 网格对齐：列槽宽 = 全场最大件宽（任何一件无需缩放即可放下），行高 =
 *    行内最大件高；贴纸槽内水平居中、行带内垂直居中——列锚点严格等距、行带
 *    严格左对齐，整版横平竖直不参差；
 *  - 数量契约：大件先进排序后按索引逐件落格，每件恰好出现一次（placed ===
 *    传入数，断言兜底抛错）；
 *  - 画布宽按实际列数回收（少量贴纸不出大片留白）；底部小字标注件数
 *    （图内角落 + README 双保险）。
 * sheetWMax 是画布宽**上限**；成品套图下带（scale=1）与 ZIP sticker_sheet.png
 * （导出倍率 scale）共用本实现——同一装箱 → 预览=成品。
 */
function packStickerSheetCanvas(stickers: HTMLCanvasElement[], sheetWMax: number): HTMLCanvasElement {
  const PAD = 14;
  const GAP = 10;
  const ANNO_H = 18; // 底部件数标注带高度
  /* 【P1 修复 2026-11-06 代码审计沿用】中间画布高度上限：过高会撞浏览器 canvas
   * 上限（静默失效）；超限整体等比缩小重排而不是丢件。 */
  const SHEET_H_MAX = 3000;
  if (stickers.length === 0) {
    // 空场景：白底 + 引导文案（与 product 下带空场景同语气），仍是合法 PNG
    const empty = createCanvas(Math.max(120, sheetWMax), 120);
    const ectx = get2d(empty);
    ectx.fillStyle = SHEET_PAPER;
    ectx.fillRect(0, 0, empty.width, empty.height);
    ectx.fillStyle = SHEET_INK_SOFT;
    ectx.font = `700 16px ${SHEET_FONT}`;
    ectx.textAlign = 'center';
    ectx.textBaseline = 'middle';
    ectx.fillText('No cuttable stickers yet — add items and the cut list will appear here', empty.width / 2, empty.height / 2);
    return empty;
  }
  const contentWMax = Math.max(1, sheetWMax - PAD * 2);
  // 大件先进排（视觉稳定）；光栅化画布尺寸即真实输出像素，直接取用
  const sized = stickers.map((c) => ({ c, w: c.width, h: c.height }));
  sized.sort((a, b) => b.w * b.h - a.w * a.h);
  const maxW = Math.max(...sized.map((s) => s.w));
  // 全局等比系数：最大件超上限宽 → 缩到放进（总高超限再乘缩比，相对大小不变）
  const k0 = Math.min(1, contentWMax / maxW);
  const slotW = maxW * k0;
  const cols = Math.max(1, Math.min(sized.length, Math.floor((contentWMax + GAP) / (slotW + GAP))));
  const layout = (k: number): { rows: { s: (typeof sized)[number]; col: number }[][]; rowHs: number[]; sheetH: number } => {
    const rows: { s: (typeof sized)[number]; col: number }[][] = [];
    for (let i = 0; i < sized.length; i++) {
      const ri = Math.floor(i / cols);
      if (rows[ri] === undefined) rows[ri] = [];
      rows[ri]!.push({ s: sized[i]!, col: i % cols });
    }
    const rowHs = rows.map((row) => Math.max(1, ...row.map(({ s }) => s.h * k)));
    const sheetH = PAD * 2 + ANNO_H + rowHs.reduce((a, b) => a + b, 0) + GAP * Math.max(0, rows.length - 1);
    return { rows, rowHs, sheetH };
  };
  let k = k0;
  let laid = layout(k);
  if (laid.sheetH > SHEET_H_MAX) {
    k *= SHEET_H_MAX / laid.sheetH;
    laid = layout(k);
  }
  const sheetW = Math.round(Math.max(120, PAD * 2 + cols * slotW + (cols - 1) * GAP));
  const sheet = createCanvas(sheetW, Math.max(120, laid.sheetH));
  const ctx = get2d(sheet);
  ctx.fillStyle = SHEET_PAPER;
  ctx.fillRect(0, 0, sheet.width, sheet.height);
  const pitch = slotW + GAP;
  let y = PAD;
  let placed = 0;
  for (let r = 0; r < laid.rows.length; r++) {
    const row = laid.rows[r]!;
    const rowH = laid.rowHs[r]!;
    for (const { s, col } of row) {
      const w = s.w * k;
      const h = s.h * k;
      const x = PAD + col * pitch + (slotW - w) / 2; // 槽内水平居中 → 列中心严格等距
      drawStickerOnPaper(ctx, s.c, Math.round(x), Math.round(y + (rowH - h) / 2), Math.round(w), Math.round(h));
      placed += 1;
    }
    y += rowH + GAP;
  }
  // 数量契约自检：放入数必须等于传入数（索引落格恒成立，断言兜底）
  if (placed !== sized.length) {
    throw new Error(`切割排版丢件：放入 ${placed} !== 传入 ${sized.length}`);
  }
  // 底部小字标注件数（图内角落 + README 双保险）
  ctx.fillStyle = SHEET_INK_SOFT;
  ctx.font = `700 12px ${SHEET_FONT}`;
  ctx.textAlign = 'right';
  ctx.textBaseline = 'alphabetic';
  ctx.fillText(`${sized.length} stickers`, sheetW - PAD, sheet.height - PAD - ANNO_H + 13);
  return sheet;
}

/* ==================== 整帧渲染（full / background） ==================== */

/** 成品整帧：设计画布 ×scale 输出，drawFrame 与屏幕同参（view 1:1、dpr=scale）；
 *  画完后 transparentizeShellBackdrop 抠掉烘焙米黄底（容差由调用方从项目文档
 *  background.keyout.tolerance 读入，【波次2】参数化——见 StickerExportOptions。
 *  【一纸绘制改版 2026-11-06】full.png 与预览成品统一透明底——函数幂等：壳
 *  缺失时输入本就近乎全透明、边框环无不透明像素即原样返回；输入含烘焙底正是
 *  其探测前提） */
function drawExportCanvas(
  packet: RenderPacket,
  faces: Record<FaceId, Face>,
  scene: Scene,
  scale: number,
  backdropTol: number,
): HTMLCanvasElement {
  const cv = designCanvas(); // 【2026-11-10 画布参数化】当前文档画布
  const canvas = createCanvas(
    Math.max(1, Math.round(cv.width * scale)),
    Math.max(1, Math.round(cv.height * scale)),
  );
  const ctx = get2d(canvas);
  drawFrame(ctx, packet, faces, scene, EXPORT_EXTRAS, { scale: 1, offsetX: 0, offsetY: 0 }, scale);
  transparentizeShellBackdrop(canvas, backdropTol);
  return canvas;
}

/** 仅背景壳：同一输出尺寸，变换设为设计空间后画壳（letterbox 区外透明，
 *  与屏幕 drawFrame 的壳铺底视觉一致）；画完经 transparentizeShellBackdrop
 *  抠除烘焙米黄底（【修复 2026-11-06 用户验收②】只走导出路径，屏幕渲染
 *  不经过本函数，视觉零改动；容差参数化同上） */
function drawBackgroundCanvas(scale: number, backdropTol: number): HTMLCanvasElement {
  const cv = designCanvas(); // 【2026-11-10 画布参数化】当前文档画布
  const canvas = createCanvas(
    Math.max(1, Math.round(cv.width * scale)),
    Math.max(1, Math.round(cv.height * scale)),
  );
  const ctx = get2d(canvas);
  ctx.save();
  ctx.setTransform(scale, 0, 0, scale, 0, 0);
  drawShellBackground(ctx);
  ctx.restore();
  transparentizeShellBackdrop(canvas, backdropTol);
  return canvas;
}

/* ==================== 背景透明化（仅导出 background.png 的后处理） ====================
 * 【修复 2026-11-06 用户验收②】壳图 room_shell_B 在房间轮廓外烘焙着一圈米黄底
 * （≈#F9F2DE，与编辑器纸色不同），整块随 background.png 带出，打印不美观。
 * 用户两个候选方案里选「透明底」而非「垫编辑器背景色」：透明可叠印在任何卡纸/
 * 底色上（工厂通用），也与 stickers/ 的 die-cut 透明底语义一致；垫色则把成品
 * 锁死在一种底色纸上。实现为导出路径专属的边缘种子 flood-fill：从画布边框环
 * 采样不透明像素（左右缘是 letterbox 本就透明，样本实际来自绘制区的上/下边
 * 行——即源图 crop 的边缘），取量化众数为底色参考，容差 BFS 置 alpha=0。
 * 房间外轮廓是深木色描边，天然挡住渗漏（实测：底色↔房间侧最近色距 25.5，
 * 容差 16 有余量；容差 10–24 清除率稳定 45.7% 且零残留零泄漏）；抗锯齿过渡带
 * 中距底色 ≤16 的像素一并清掉，更深的属木框自身 AA 边，保留（自然裁切边）。
 * 幂等/安全：壳图超时未加载时边框环无不透明像素 → 直接返回（本就近乎全透明）；
 * 二次处理或异形壳（?shell= 替换）时环众数不再是米黄主导 → 直接返回。
 * ================================================================ */

/** 底色判定容差**缺省值**（欧氏距离，输出像素上逐像素判定）：兼顾抗压缩噪点/
 *  AA 边与距房间墙色（奶白）余量，探测依据见上方注释。【2026-11-06 波次2】
 *  参数化：调用方从项目文档 background.keyout.tolerance 读入（keyout 只放开
 *  tolerance 这一项，奶油底判定保持内置），坏值/缺省回落本常量。 */
const DEFAULT_BACKDROP_TOLERANCE = 16;
/** 环众数桶占比下限：底色必须在边框环占主导（实测 86%）才启动抠底——防二次
 *  处理（环上只剩房间色）与异形壳误伤 */
const BACKDROP_MODE_MIN_SHARE = 0.4;

/** 抠底容差归一：keyout.tolerance 可缺省/坏值（normalizeProject 对 keyout 只
 *  透传不深校验，深校验归消费方）——非有限正数一律回落实测校准缺省 16，绝不
 *  放坏数进像素判定（§4.9"绝不放 NaN 进管线"同款闸门）。 */
function resolveBackdropTolerance(raw: number | undefined): number {
  return typeof raw === 'number' && Number.isFinite(raw) && raw > 0
    ? raw
    : DEFAULT_BACKDROP_TOLERANCE;
}

/** 把画布上与边框环采样底色连通的烘焙背景置透明（房间轮廓外 alpha=0）；
 *  tolerance 由调用方传入（项目文档 background.keyout.tolerance，见上） */
function transparentizeShellBackdrop(canvas: HTMLCanvasElement, tolerance: number): void {
  const ctx = get2d(canvas);
  const w = canvas.width;
  const h = canvas.height;
  const img = ctx.getImageData(0, 0, w, h);
  const d = img.data;

  /* 1) 边框环不透明像素：底色参考与种子的唯一来源 */
  const ring: number[] = [];
  for (let x = 0; x < w; x++) {
    const top = x * 4;
    if (d[top + 3]! >= 250) ring.push(top);
    const bottom = ((h - 1) * w + x) * 4;
    if (d[bottom + 3]! >= 250) ring.push(bottom);
  }
  for (let y = 1; y < h - 1; y++) {
    const left = y * w * 4;
    if (d[left + 3]! >= 250) ring.push(left);
    const right = (y * w + (w - 1)) * 4;
    if (d[right + 3]! >= 250) ring.push(right);
  }
  if (ring.length === 0) return; // 壳图未加载：本就近乎全透明，无事可做（幂等）

  /* 2) 量化众数桶 → 底色参考；非米黄主导（二次处理/异形壳）即退出（幂等） */
  const buckets = new Map<number, { n: number; r: number; g: number; b: number }>();
  for (const i of ring) {
    const key = ((d[i]! >> 3) << 6) | ((d[i + 1]! >> 3) << 3) | (d[i + 2]! >> 3);
    const cur = buckets.get(key) ?? { n: 0, r: 0, g: 0, b: 0 };
    cur.n += 1;
    cur.r += d[i]!;
    cur.g += d[i + 1]!;
    cur.b += d[i + 2]!;
    buckets.set(key, cur);
  }
  let best = { n: 0, r: 0, g: 0, b: 0 };
  for (const v of buckets.values()) if (v.n > best.n) best = v;
  if (best.n < ring.length * BACKDROP_MODE_MIN_SHARE) return;
  const ref = { r: best.r / best.n, g: best.g / best.n, b: best.b / best.n };
  if (ref.r < 225 || Math.min(ref.r, ref.g, ref.b) < 170 || ref.r - ref.b < 15) return; // 非米黄底

  const tol2 = tolerance * tolerance;
  const near = (i: number): boolean => {
    if (d[i + 3]! < 250) return false; // 半透明像素不动（letterbox/AA 已是透明语义）
    const dr = d[i]! - ref.r;
    const dg = d[i + 1]! - ref.g;
    const db = d[i + 2]! - ref.b;
    return dr * dr + dg * dg + db * db <= tol2;
  };

  /* 3) 环种子 → 4-连通 BFS：容差内的连通底色一律置 alpha=0 */
  const visited = new Uint8Array(w * h);
  const queue = new Int32Array(w * h);
  let head = 0;
  let tail = 0;
  for (const i of ring) {
    const p = i >> 2;
    if (visited[p] === 0 && near(i)) {
      visited[p] = 1;
      queue[tail++] = p;
    }
  }
  while (head < tail) {
    const p = queue[head++]!;
    d[p * 4 + 3] = 0; // 连通底色 → alpha=0（RGB 保留，PNG 输出即透明）
    const x = p % w;
    const y = (p - x) / w;
    if (x > 0 && visited[p - 1] === 0 && near((p - 1) * 4)) { visited[p - 1] = 1; queue[tail++] = p - 1; }
    if (x < w - 1 && visited[p + 1] === 0 && near((p + 1) * 4)) { visited[p + 1] = 1; queue[tail++] = p + 1; }
    if (y > 0 && visited[p - w] === 0 && near((p - w) * 4)) { visited[p - w] = 1; queue[tail++] = p - w; }
    if (y < h - 1 && visited[p + w] === 0 && near((p + w) * 4)) { visited[p + w] = 1; queue[tail++] = p + w; }
  }
  ctx.putImageData(img, 0, 0);
}

/* ==================== die-cut 贴纸光栅化 ==================== */

/** die-cut 留白：透明（【2026-11-13 用户裁决】弃奶油边 #FAEFD2——白纸上呈
 *  黄色圈、透明不干胶上还会印黄边；留白只作为安全边，不印底色）。
 *  可见裁切线由 cutLine 承担：家用/预览画浅灰虚线；工厂逐件 PNG 不画线，
 *  刀模以 factory/diecut-lines.pdf 的矢量 CutContour 为准。 */
const DIE_CUT_BLEED = 'rgba(0, 0, 0, 0)';
/** 虚线裁切线段/空（mm）：2mm 段 / 1.5mm 空——喷墨低质量档也能读成"沿线剪"。 */
const CUT_LINE_DASH_MM = { segment: 2, gap: 1.5 } as const;
/** 预览/切割总图的虚线（设计 px，随光栅 scale 放大）：线宽 1.5 / 段 6 / 空 4。 */
const PREVIEW_CUT_LINE_WIDTH_DESIGN_PX = 1.5;
const PREVIEW_CUT_LINE_DASH_DESIGN_PX = { segment: 6, gap: 4 } as const;

/**
 * billboard 贴纸（die-cut 透明留白、直立绘制）——工厂档（8 设计 px 留白、
 * 无可见线；刀模 contcur 由 buildStickerExportBundle 另取 cutMask）：
 *  - 【2026-11-12 yaw 烘焙】yawDeg≠0 时贴纸素材按用户调整后的贴图导出
 *    （paintItemSource 走 drawYawStrips，与屏幕同源；刀模沿变形后轮廓）——
 *    伪 3D 是内容变形，直素材物理不可复现；rotationDeg 仍忽略（平面旋转
 *    实体贴纸转着贴即复现）；flipX 镜像照旧烘焙进像素；
 *  - 画布 = ceil(wPx*scale + 2*边) × ceil(heightPx*scale + 2*边)，边取
 *    WHITE_BORDER_DESIGN_PX×scale 输出像素；heightPx = wPx/aspectPx（物品实际
 *    值，缺省 1——与屏幕 billboard 显示高同式，导出不变形）；
 *  - 轮廓膨胀法见 dieCutWrap；sprite 内小孔洞被边自然桥合（外轮廓 die-cut
 *    的标准行为，工厂沿最外轮廓下刀）。
 *  - 纹理降级与屏幕一致（【波次2】收直两级）：真实 sprite（getTexture）→
 *    preset 色块（catalog().color / 灰）——原程序化纹理中间轨随参数化拆除。
 */
function renderDieCutSticker(item: BillboardItem, scale: number, catalog: CatalogLookup): HTMLCanvasElement {
  return renderDieCutStickerBundle(item, scale, catalog, {
    borderPx: Math.max(1, Math.round(WHITE_BORDER_DESIGN_PX * scale)),
    borderColor: DIE_CUT_BLEED,
    cutMask: true,
  }).canvas;
}

/** 预览/切割总图档：透明留白 + 浅灰虚线刀线（与家用档同语言；工厂逐件不画线）。 */
function renderPreviewDieCutSticker(item: BillboardItem, scale: number, catalog: CatalogLookup): HTMLCanvasElement {
  return renderDieCutStickerBundle(item, scale, catalog, {
    borderPx: Math.max(1, Math.round(WHITE_BORDER_DESIGN_PX * scale)),
    borderColor: DIE_CUT_BLEED,
    cutLine: previewCutLine(scale),
  }).canvas;
}

/** 预览/总图虚线样式：设计 px 随光栅 scale 放大（线宽/段/空都按同一倍率）。 */
function previewCutLine(scale: number): CutLineStyle {
  return {
    color: CUT_LINE_COLOR,
    widthPx: Math.max(1, Math.round(PREVIEW_CUT_LINE_WIDTH_DESIGN_PX * scale)),
    dash: {
      segmentPx: Math.max(3, Math.round(PREVIEW_CUT_LINE_DASH_DESIGN_PX.segment * scale)),
      gapPx: Math.max(2, Math.round(PREVIEW_CUT_LINE_DASH_DESIGN_PX.gap * scale)),
    },
  };
}

/** 家用档留白的设计像素宽：round(4 ÷ 板宽 × 1280)（docs/11 §2.3：300 板→17、
 *  420→12、500→10、600→9），随光栅倍率放大成输出像素。 */
function homeBorderDesignPx(boardWidthMm: number): number {
  return Math.round((HOME_BORDER_MM / boardWidthMm) * designCanvas().width);
}

/**
 * billboard 贴纸——家用剪刀档（【print-pack 波次2】docs/11 §2.3/§3.4）：
 * 透明 4mm@板宽留白（出血兼任）+ 浅灰虚线画在留白外缘（=成品线：剪偏往内
 * 吃留白安全、往外扩大留白无害）。裁剪线物理线宽/虚线段空按该件光栅的
 * px/mm（= 1280×rasterScale ÷ (板宽×effectiveScale)）换算成光栅像素。
 * rasterScale 由网格页消费点按目标像素独立决定（与 opts.scale 解耦，
 * docs/11 §6.1），逐件贴纸文件与网格页共用同一光栅（同工艺同像素）。
 */
function renderHomeDieCutSticker(
  item: BillboardItem,
  rasterScale: number,
  catalog: CatalogLookup,
  boardWidthMm: number,
  effectiveScale: number,
): HTMLCanvasElement {
  const pxPerMm = (designCanvas().width * rasterScale) / (boardWidthMm * effectiveScale);
  const borderPx = Math.max(1, Math.round(homeBorderDesignPx(boardWidthMm) * rasterScale));
  const cutWidthPx = Math.max(1, Math.round(CUT_LINE_WIDTH_MM * pxPerMm));
  return renderDieCutStickerBundle(item, rasterScale, catalog, {
    borderPx,
    borderColor: DIE_CUT_BLEED,
    cutLine: {
      color: CUT_LINE_COLOR,
      widthPx: cutWidthPx,
      dash: {
        segmentPx: Math.max(2, Math.round(CUT_LINE_DASH_MM.segment * pxPerMm)),
        gapPx: Math.max(2, Math.round(CUT_LINE_DASH_MM.gap * pxPerMm)),
      },
    },
  }).canvas;
}

/**
 * billboard 贴纸核心（档位参数化）：内容光栅化与镜像语义与旧实现逐语句一致，
 * 仅"边"按 tier 参数收尾——主产物 canvas 按 tier.cutLine 决定是否叠虚线；
 * sheetCanvas 恒为虚线版（切割总图/预览用；工厂逐件不画线时另出一份）；
 * cutMask 为内容按 borderPx 膨胀的不透明掩膜（工厂刀模 PDF 描线用，不入包）。
 */
function renderDieCutStickerBundle(
  item: BillboardItem,
  scale: number,
  catalog: CatalogLookup,
  tier: { borderPx: number; borderColor: string; cutLine?: CutLineStyle; cutMask?: boolean },
): { canvas: HTMLCanvasElement; sheetCanvas: HTMLCanvasElement; cutMask?: HTMLCanvasElement } {
  const wPx = item.wPx > 0 ? item.wPx : 1;
  const aspectRaw = item.aspectPx ?? 1;
  const aspect = aspectRaw > 0 ? aspectRaw : 1;
  const heightPx = wPx / aspect; // 与 billboardRectOf 同式（显示高 = 宽/aspectPx）
  const contentW = Math.max(1, Math.ceil(wPx * scale)); // 内容区输出像素
  const contentH = Math.max(1, Math.ceil(heightPx * scale));
  const borderPx = tier.borderPx; // 边输出像素
  const flip = item.flipX === true;

  /* 内容画布（整数化；flipX 负向镜像。
   * 【P1 修复 2026-11-06 导出一致性审计】镜像只在内容矩形内做——旧式在镜像
   * 空间内再做平移导致净位移 (−border, +border)：flip 物品边左/下 0px、右/上
   * 2×（工厂沿轮廓下刀会切进图案）。 */
  const content = createCanvas(contentW, contentH);
  const cctx = get2d(content);
  cctx.save();
  if (flip) {
    cctx.translate(contentW, 0); // 镜像：x → contentW − x（着地语义不变）
    cctx.scale(-1, 1);
  }
  paintItemSource(cctx, item, contentW, contentH, catalog);
  cctx.restore();

  // 【2026-11-13 留白透明】可见裁剪线只来自 dieCutWrapWithCutLine——线层是
  // "膨胀并集 − 内掏"的 destination-out 合成，必须真实掏空；旧 restampCutLine
  // 的 source-over 盖印兜底依赖"回填不透明边色"遮住内部盖印，留白透明后会把
  // 整圈留白染成线灰（真实浏览器同样中招），随本次裁决一并退役。mock-dom 的
  // drawImage 已补 destination-out 分支（见 tests/helpers/mock-dom.ts）。
  const canvas = tier.cutLine !== undefined
    ? dieCutWrapWithCutLine(content, borderPx, tier.borderColor, tier.cutLine)
    : dieCutWrap(content, borderPx, tier.borderColor);
  // 切割总图/预览恒用虚线版；tier 已画线时与主产物同 canvas（零额外光栅）
  const sheetCanvas = tier.cutLine !== undefined
    ? canvas
    : dieCutWrapWithCutLine(content, borderPx, tier.borderColor, previewCutLine(scale));
  // 工厂刀模掩膜：不透明黑剪影（只供 contour 读 alpha，永不入包）
  const cutMask = tier.cutMask === true ? dieCutWrap(content, borderPx, '#000000') : undefined;
  return { canvas, sheetCanvas, cutMask };
}

/** 物品素材源绘制（在当前变换下画到 (0,0,w,h)；两级降级与 renderer 同序） */
function paintItemSource(
  ctx: CanvasRenderingContext2D,
  item: BillboardItem,
  w: number,
  h: number,
  catalog: CatalogLookup,
): void {
  const sprite = getTexture(item.assetId); // 轨 1：真实 sprite 优先
  if (sprite !== null) {
    // 【2026-11-12 yaw 烘焙进贴纸素材】用户裁决：伪 3D 是内容变形（侧板带
    // 加宽/正面收窄），直素材物理上贴不出屏幕效果——打印素材必须按用户
    // 调整后的贴图导出（与屏幕 drawItemBillboard 同一 drawYawStrips，同源
    // 渲染）。rotationDeg 仍不烘焙（平面旋转实体贴纸转着贴即复现，非变形）。
    const yawDeg = item.yawDeg ?? 0;
    if (yawDeg !== 0) {
      const plan = getYawPlan(item.assetId);
      const strips = plan !== null ? yawStrips(plan, yawDeg) : fallbackStrips(sprite.width, yawDeg);
      drawYawStrips(ctx, sprite, strips, 0, 0, w, h);
      return;
    }
    ctx.drawImage(sprite, 0, 0, w, h);
    return;
  }
  ctx.fillStyle = catalog(item.assetId)?.color ?? '#999999'; // 轨 2：preset 色块（防御）
  ctx.fillRect(0, 0, w, h);
}

/* ==================== 纸张载体模式：打印页渲染（print-pack 波次2） ====================
 * 消费 paper.ts 的同一份几何（§3.2"渲染层消费同一几何"），本段不自算纸张数
 * 学；mm↔px 一律 layout.pxPerMm（300DPI 自算 backing store，不走 CSS mm，
 * docs/11 §3.6）。每页必备元素（§3.5）：100mm 校验条（页脚带，纯黑主刻度
 * 5mm/次刻度 2.5mm）+ 页码/缩放标注；mock 光栅不渲染文字（fillText 由真实
 * 浏览器承担），校验条刻度用 fillRect 保证任何环境下可量。
 * ================================================================ */

/** 整数 → 两位序号（background-page-01 / page-01） */
function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

/** mm 显示值（round1 去尾零：287.0 → "287"、161.44 → "161.4"） */
function fmtMm(mm: number): string {
  return String(round1(mm));
}

/**
 * 单个打印页的绘制产物：canvas（PNG 页）+ 同一页的 PDF 计划载荷（P2）。
 * pdfImages/pdfGridLines/pdfMarks 与 canvas **同源同算**——mm 几何就是本函数
 * 里 px 几何的换算真源（px = mm×pxPerMm），保证 print-pages.pdf 与同名 PNG 页
 * 几何完全一致（docs/11 §3.6"几何一致"纪律）。坐标口径：页内矩形 = 页左上
 * 原点、y 向下、单位 mm（printPdf 层统一翻转成 PDF 左下原点 pt）。
 */
interface PaperPageDraw {
  canvas: HTMLCanvasElement;
  /** 位图主体：背景页=源背景图（fit）或 tiling 窗口裁片；网格页=逐件家用档光栅 */
  pdfImages: PdfImageSource[];
  /** 网格页淡灰格线（可印区原点 + cols/rows×cellMm；printPdf 矢量绘制） */
  pdfGridLines?: PdfGridLinesMm;
  /** tiling 重叠对齐短刻（页内 mm 矩形；printPdf 矢量绘制） */
  pdfMarks?: PdfRectMm[];
}

/**
 * 背景页——one-to-one / scaled 路由（§3.3 路由 1/2）：横放整页白底，背景
 * drawImage 居中于可印区。目标像素先定死（背景 mm × pxPerMm × effectiveScale，
 * "先定目标 px 再缩放、禁止缩放后再 round"），源不足如实上采样、页脚标注。
 */
function drawFitBackgroundPage(
  src: HTMLCanvasElement,
  layout: PrintLayout,
  route: { kind: 'one-to-one' | 'scaled'; scale: number },
  boardWidthMm: number,
  bgHeightMm: number,
  footerLabel: string,
): PaperPageDraw {
  const portrait = pagePx(layout);
  const pageW = portrait.heightPx; // 背景恒横放（§3.3）
  const pageH = portrait.widthPx;
  const canvas = createCanvas(pageW, pageH);
  const ctx = get2d(canvas);
  ctx.fillStyle = '#FFFFFF';
  ctx.fillRect(0, 0, pageW, pageH);
  const ppm = layout.pxPerMm;
  const marginPx = Math.round(layout.marginMm * ppm);
  const printable = printableMm(layout, 'landscape');
  const targetW = boardWidthMm * route.scale * ppm; // 先定目标 px（禁止缩放后再 round）
  const targetH = bgHeightMm * route.scale * ppm;
  const dx = marginPx + (printable.widthMm * ppm - targetW) / 2; // 居中于可印区
  const dy = marginPx + (printable.heightMm * ppm - targetH) / 2;
  // 9 参 drawImage（mock-dom 只认 9 参的源逐像素采样；真实浏览器等价）
  ctx.drawImage(src, 0, 0, src.width, src.height, dx, dy, targetW, targetH);
  drawPageFooter(ctx, pageW, pageH, ppm, marginPx, footerLabel);
  /* PDF 计划（P2）：同一 mm 几何（targetW/targetH = 下方 mm × pxPerMm——PNG 页
   * 的 px 目标与 PDF 的 mm 目标是同一换算真源的两面） */
  const wMm = boardWidthMm * route.scale;
  const hMm = bgHeightMm * route.scale;
  return {
    canvas,
    pdfImages: [
      {
        canvas: src,
        rectMm: {
          x: layout.marginMm + (printable.widthMm - wMm) / 2,
          y: layout.marginMm + (printable.heightMm - hMm) / 2,
          w: wMm,
          h: hMm,
        },
      },
    ],
  };
}

/**
 * 背景页——tiling 路由（§3.3 路由 3，P0）：pagesX×pagesY 页横放、每页 100%、
 * 相邻页重叠 overlapMm。按可印区窗口对源图切窗 drawImage（窗口 mm 原点 =
 * 页序 × (可印区 − 重叠)，源窗口越界部分钳到源画布）；相邻页在重叠带画同
 * bg 位置的对齐短刻（重合即对正）。页脚标注「拼接 i/n · 重叠 Xmm · 100%」。
 */
function drawTilingBackgroundPage(
  src: HTMLCanvasElement,
  layout: PrintLayout,
  route: Extract<ReturnType<typeof routeBackground>, { kind: 'tiling' }>,
  boardWidthMm: number,
  bgHeightMm: number,
  pos: { row: number; col: number },
  footerLabel: string,
): PaperPageDraw {
  const portrait = pagePx(layout);
  const pageW = portrait.heightPx;
  const pageH = portrait.widthPx;
  const canvas = createCanvas(pageW, pageH);
  const ctx = get2d(canvas);
  ctx.fillStyle = '#FFFFFF';
  ctx.fillRect(0, 0, pageW, pageH);
  const ppm = layout.pxPerMm;
  const marginPx = Math.round(layout.marginMm * ppm);
  const printable = printableMm(layout, 'landscape');
  const stepW = printable.widthMm - route.overlapMm;
  const stepH = printable.heightMm - route.overlapMm;
  const winX = pos.col * stepW; // 本页窗口在背景 mm 坐标的原点
  const winY = pos.row * stepH;
  // 源窗口（源 px/mm 由源分辨率如实决定；越界钳制——末行/列窗口可伸出背景）
  const srcPpmX = src.width / boardWidthMm;
  const srcPpmY = src.height / bgHeightMm;
  const sx = winX * srcPpmX;
  const sy = winY * srcPpmY;
  const sw = Math.min(printable.widthMm * srcPpmX, src.width - sx);
  const sh = Math.min(printable.heightMm * srcPpmY, src.height - sy);
  const pdfImages: PdfImageSource[] = [];
  if (sw > 0 && sh > 0) {
    // 目标像素 = 可见背景 mm × pxPerMm（每页 100%，先定目标 px）
    ctx.drawImage(src, sx, sy, sw, sh, marginPx, marginPx, (sw / srcPpmX) * ppm, (sh / srcPpmY) * ppm);
    /* PDF 计划（P2）：tiling 窗口裁片（同一源窗口再裁一份，PNG 页与 PDF 各嵌
     * 自己需要的图；这是轻量 blit 而非贴纸级重复光栅化）——目标 mm 矩形 =
     * 可见背景 mm（margin 起），与 PNG 页目标逐值同源。 */
    const crop = createCanvas(sw, sh);
    get2d(crop).drawImage(src, sx, sy, sw, sh, 0, 0, crop.width, crop.height);
    pdfImages.push({
      canvas: crop,
      rectMm: { x: layout.marginMm, y: layout.marginMm, w: sw / srcPpmX, h: sh / srcPpmY },
    });
  }

  /* --- 重叠带对齐短刻（与相邻页画同一 bg 10mm 栅格位置 → 拼接重合成连续线）；
   *  同一矩形同时记入 pdfMarks（printPdf 层矢量重画） --- */
  ctx.fillStyle = '#000000';
  const pdfMarks: PdfRectMm[] = [];
  const mark = (xPx: number, yPx: number, wPx: number, hPx: number): void => {
    ctx.fillRect(xPx, yPx, wPx, hPx);
    pdfMarks.push({ x: xPx / ppm, y: yPx / ppm, w: wPx / ppm, h: hPx / ppm });
  };
  const markLen = Math.round(6 * ppm);
  const yFrom = Math.ceil(winY / 10) * 10;
  for (let by = yFrom; by <= winY + printable.heightMm; by += 10) {
    const py = marginPx + (by - winY) * ppm;
    if (pos.col > 0) mark(marginPx, py, markLen, 2); // 左邻页重叠带
    if (pos.col < route.pagesX - 1) mark(pageW - marginPx - markLen, py, markLen, 2);
  }
  const xFrom = Math.ceil(winX / 10) * 10;
  for (let bx = xFrom; bx <= winX + printable.widthMm; bx += 10) {
    const px = marginPx + (bx - winX) * ppm;
    if (pos.row > 0) mark(px, marginPx, 2, markLen); // 上邻页重叠带
    if (pos.row < route.pagesY - 1) mark(px, pageH - marginPx - markLen, 2, markLen);
  }

  drawPageFooter(ctx, pageW, pageH, ppm, marginPx, footerLabel);
  return { canvas, pdfImages, pdfMarks };
}

/**
 * 贴纸网格页（§3.2/§3.6）：横/竖按 chooseGridOrientation 整页白底 → 10% 黑
 * 1px 淡灰格线（可印区内整格）→ 每落格件按 placement 画家用档光栅（目标像素
 * = placement 几何，paper.ts 的块内居中坐标）→ 页脚（校验条 + 页码）。
 * placement 坐标相对网格可印区原点；页脚带在 gridLayout 安全边里整带预留，
 * 与网格永不重叠（realMarginPx = 纸张真实安全边，页脚带底 = 可印区底）。
 */
function drawStickerGridPage(
  page: GridPage,
  gridLayout: PrintLayout,
  orientation: Orientation,
  rasters: ReadonlyMap<number, HTMLCanvasElement>,
  footerLabel: string,
  realMarginPx: number,
): PaperPageDraw {
  const portrait = pagePx(gridLayout);
  const pageW = orientation === 'landscape' ? portrait.heightPx : portrait.widthPx;
  const pageH = orientation === 'landscape' ? portrait.widthPx : portrait.heightPx;
  const canvas = createCanvas(pageW, pageH);
  const ctx = get2d(canvas);
  ctx.fillStyle = '#FFFFFF';
  ctx.fillRect(0, 0, pageW, pageH);
  const ppm = gridLayout.pxPerMm;
  const marginPx = Math.round(gridLayout.marginMm * ppm);
  /* 淡灰格线（10% 黑、1px、可印区内整格）：每条格线单独 round（§3.2 坐标取整） */
  const { cols, rows } = gridDimensionsMm(gridLayout, orientation);
  const cellPx = gridLayout.cellMm * ppm;
  const gridW = Math.round(cols * cellPx);
  const gridH = Math.round(rows * cellPx);
  ctx.fillStyle = 'rgba(0, 0, 0, 0.1)';
  for (let i = 0; i <= cols; i++) ctx.fillRect(marginPx + Math.round(i * cellPx), marginPx, 1, gridH);
  for (let i = 0; i <= rows; i++) ctx.fillRect(marginPx, marginPx + Math.round(i * cellPx), gridW, 1);
  /* 贴纸（家用档光栅；透明留白让格线可见 = 留白相接的物理间距语义）。
   * 9 参 drawImage：mock-dom 只认 9 参的源逐像素采样（2/4 参只采源 (0,0)——
   * die-cut 贴纸的 (0,0) 是透明圆角，整张贴纸会画空）；真实浏览器等价。
   * PDF 计划（P2）：同一 raster 与同一 placement 几何逐件喂给 printPdf
   * （mm = px ÷ pxPerMm，同一换算真源；光栅零重复）。 */
  const pdfImages: PdfImageSource[] = [];
  for (const pl of page.placements) {
    const raster = rasters.get(pl.id);
    if (raster === undefined) continue; // 防御（homeRasters 先于页面构建，理论不缺）
    ctx.drawImage(
      raster,
      0,
      0,
      raster.width,
      raster.height,
      marginPx + pl.xPx,
      marginPx + pl.yPx,
      pl.widthPx,
      pl.heightPx,
    );
    pdfImages.push({
      canvas: raster,
      rectMm: {
        x: gridLayout.marginMm + pl.xPx / ppm,
        y: gridLayout.marginMm + pl.yPx / ppm,
        w: pl.widthPx / ppm,
        h: pl.heightPx / ppm,
      },
    });
  }
  drawPageFooter(ctx, pageW, pageH, ppm, realMarginPx, footerLabel);
  return {
    canvas,
    pdfImages,
    pdfGridLines: {
      originXMm: gridLayout.marginMm,
      originYMm: gridLayout.marginMm,
      cols,
      rows,
      cellMm: gridLayout.cellMm,
    },
  };
}

/**
 * 页脚带（每页必备元素，§3.5）：整带垫白（tiling 页背景铺满可印区时保证
 * 可读）→ 100mm 校验条（纯黑：基线 + 主刻度每 5mm 高 3mm / 次刻度每 2.5mm
 * 高 1.8mm）→ 校验条提示文字 + 页码/缩放标注（文字仅真实浏览器可见；刻度
 * 用 fillRect，任何环境可实测）。
 */
function drawPageFooter(
  ctx: CanvasRenderingContext2D,
  pageW: number,
  pageH: number,
  ppm: number,
  marginPx: number,
  label: string,
): void {
  const footerPx = PAGE_FOOTER_MM * ppm;
  const bandTop = pageH - marginPx - footerPx;
  ctx.fillStyle = '#FFFFFF';
  ctx.fillRect(marginPx, bandTop, pageW - marginPx * 2, footerPx);
  /* 100mm 校验条（纯黑） */
  const rulerLen = Math.round(CALIBRATION_RULER_MM * ppm);
  const baselineY = Math.round(bandTop + footerPx - 2.5 * ppm);
  ctx.fillStyle = '#000000';
  ctx.fillRect(marginPx, baselineY, rulerLen, 2);
  for (let i = 0; i * 2.5 <= CALIBRATION_RULER_MM; i++) {
    const major = i % 2 === 0; // 每 5mm 主刻度、每 2.5mm 次刻度
    const tickH = Math.round((major ? 3 : 1.8) * ppm);
    ctx.fillRect(marginPx + Math.round(i * 2.5 * ppm), baselineY - tickH, major ? 2 : 1, tickH);
  }
  /* 文字：提示 + 标注（mock 光栅 fillText 为 no-op——页脚文案断言由测试侧
   * 捕获 fillText 调用，浏览器/打印场景真实可见） */
  ctx.fillStyle = '#000000';
  ctx.font = `700 26px ${SHEET_FONT}`;
  ctx.textAlign = 'left';
  ctx.textBaseline = 'middle';
  ctx.fillText(
    '打印后请量：应为 100mm，否则请改实际大小打印',
    marginPx + rulerLen + Math.round(4 * ppm),
    baselineY - Math.round(1.2 * ppm),
  );
  ctx.textAlign = 'right';
  ctx.fillText(label, pageW - marginPx, Math.round(bandTop + 3.2 * ppm));
}

/* ==================== manifest / README ==================== */

/** scene.json 的角色说明文案（【2026-11-08 场景库往返】）：manifest.scene.note
 *  与 README 包内文件清单共用一段话——信封化场景文档可经场景库导入还原现场。 */
const SCENE_JSON_NOTE = '本场景的完整编辑数据（信封化 JSON），可在编辑器「🗂 我的场景 → ⬆ 导入」还原编辑现场';

interface ManifestSticker {
  file: string;
  assetId: string;
  label: string;
  designWidthPx: number;
  designHeightPx: number;
  placedPose: { x: number; y: number; rotationDeg: number; flipX: boolean; yawDeg: number };
  fractionOfCanvasWidth: number;
  mmWhenCanvasWidthMm: Record<string, number>;
  /** 刀线页指引（【P2 后半】仅纸张模式，manifest.factoryPdf 存在时定义）：该件
   *  在 factory/diecut-lines.pdf 中的页码（文件名引用即可——逐点刀线坐标不进
   *  manifest，刀线几何以 PDF 内矢量路径为权威）。扁平模式缺省（零回归）。 */
  cutPathNote?: string;
}

interface Manifest {
  generatedAt: string;
  scale: number;
  canvas: { designWidth: number; designHeight: number; outWidth: number; outHeight: number };
  whiteBorderDesignPx: number;
  stickers: ManifestSticker[];
  stickerSheet: { file: string; stickerCount: number; layoutNote: string };
  backgroundNote: string;
  backgroundOnlyItems: string[];
  printNotes: string[];
  /** scene.json 角色标注（【2026-11-08 场景库往返】）：opts.sceneJson 非空时存在
   *  ——信封化场景文档在包内的文件名与用途（可经场景库「⬆ 导入」还原编辑现场）；
   *  缺省 = 未入包（扁平模式旧字段集逐字节零回归）。 */
  scene?: { file: string; note: string };
  /* ---- 以下仅纸张载体模式存在（opts.paper 非空；扁平模式保持旧字段集，
   *  逐字节零回归）。docs/11 §3.7 manifest 扩展 ---- */
  /** 白边档位回显（'home'|'factory'；档位与 mmWhenCanvasWidthMm 四档表的工厂
   *  语义无关——home-print/factory 两文件夹实际白边档固定：家用档/工厂档）。 */
  whiteBorderTier?: 'home' | 'factory';
  /** 白边实际毫米（whiteBorderTier 档按 boardWidthMm 换算，round1）。 */
  whiteBorderMm?: number;
  /** 纸张载体（§3.1）。printMarginMm=纸张安全边（页脚带在网格布局里另计）。 */
  paper?: { id: string; widthMm: number; heightMm: number; printMarginMm: number; dpi: number; gridCellMm: number };
  /** 纸张模式打印语义（§3.3 一致性三规则）：route=背景路由；effectiveScale=
   *  家用包全局唯一缩放；effectiveBackgroundWidthMm=round1(板宽×缩放)；
   *  calibrationRulerMm=页内校验条长度；unplacedStickers=超整页件的 factory
   *  文件路径（该件已从 home-print 省略）；pagesX/pagesY/overlapMm 仅 tiling。 */
  paperPrint?: {
    route: 'one-to-one' | 'scaled' | 'tiling';
    effectiveScale: number;
    effectiveBackgroundWidthMm: number;
    backgroundPages: number;
    stickerPages: number;
    calibrationRulerMm: number;
    unplacedStickers: string[];
    /** PDF 打印页（docs/11 §3.6/§7 P2 前半）：与 PNG 页逐页同版式的多页 PDF
     *  （页序=背景页们+贴纸网格页们，几何/光栅同源；页面物理尺寸内建）。 */
    pdfFile?: string;
    pagesX?: number;
    pagesY?: number;
    overlapMm?: number;
  };
  /** 两个文件夹的用途说明数组（§3.7 folders）。 */
  folders?: { homePrint: string[]; factory: string[] };
  /** 工厂刀模 PDF（【P2 后半】docs/11 §7）：每贴纸一页（印刷图 + CutContour
   *  专色矢量刀线）；各件页码见 stickers[].cutPathNote。billboard 为 0 或扁平
   *  模式缺省（零回归）。 */
  factoryPdf?: string;
  /** 刀线着色实现回显（仅 factoryPdf 存在时定义）：'CutContour'=Separation
   *  专色；'magenta'=低层拼装失败回落 100% 品红（README 提示工厂转专色）。 */
  factoryPdfSpot?: 'CutContour' | 'magenta';
}

function buildManifestSticker(bb: BillboardItem, label: string, file: string): ManifestSticker {
  const cv = designCanvas(); // 【2026-11-10 画布参数化】当前文档画布
  const aspectRaw = bb.aspectPx ?? 1;
  const aspect = aspectRaw > 0 ? aspectRaw : 1;
  const designWidthPx = bb.wPx;
  const designHeightPx = designWidthPx / aspect;
  const fraction = designWidthPx / cv.width;
  const mm: Record<string, number> = {};
  for (const bucket of MM_BUCKETS) {
    mm[String(bucket)] = round1(fraction * bucket);
  }
  return {
    file,
    assetId: bb.assetId,
    label,
    designWidthPx: round2(designWidthPx),
    designHeightPx: round2(designHeightPx),
    placedPose: {
      x: round2(bb.x),
      y: round2(bb.y),
      rotationDeg: bb.rotationDeg ?? 0,
      flipX: bb.flipX === true,
      // 【2026-11-12 yaw】伪 3D 视角（纯摆放姿态，与 rotationDeg 同语义：
      // 贴纸光栅有意不烘焙姿态，摆回现场时由编辑器重放）
      yawDeg: bb.yawDeg ?? 0,
    },
    fractionOfCanvasWidth: round4(fraction),
    mmWhenCanvasWidthMm: mm,
  };
}

/** README.txt（中文打印说明：背景图 → 贴纸留白/刀模 → 对照 placedPose 摆回） */
function buildReadmeText(manifest: Manifest): string {
  const lines: string[] = [
    '小屋摆摆 · 高清素材包（工厂打印用）',
    '====================================',
    '',
    `生成时间：${manifest.generatedAt}`,
    `设计画布：${manifest.canvas.designWidth}×${manifest.canvas.designHeight}（导出倍率 ×${manifest.scale} → ${manifest.canvas.outWidth}×${manifest.canvas.outHeight} px）`,
    `die-cut 留白：${manifest.whiteBorderDesignPx} 设计像素（≈背景宽的 0.625%；透明留白不印底色，白纸/透明不干胶都干净）`,
    '',
    '一、包内文件',
    '  - full.png        成品整体效果图（透明底：房间轮廓外已抠空可叠印；房间背景 + 全部物品，与编辑器画面一致）',
    '  - product.png     成品套图预览（最终效果图 + 背景 + 尺寸标注 + 贴纸整齐排列；',
    '     预览为装饰排版，正式切割排版以 sticker_sheet.png / stickers/ 为准）',
    `  - sticker_sheet.png 贴纸切割排版总图（网格对齐、尺寸保真，共 ${manifest.stickers.length} 件；`,
    '     与 stickers/ 一一对应，可整图打印后沿浅灰虚线逐件裁剪）',
    '  - background.png  仅房间背景（透明底：房间轮廓外 alpha=0，可直接叠印在任何',
    '     底色上；挂画/地毯等贴面物已随此图印刷，见 manifest.backgroundOnlyItems）',
    `  - stickers/       逐件独立贴纸（透明底 PNG，透明留白、不画可见裁切线，共 ${manifest.stickers.length} 张）`,
    ...(manifest.factoryPdf !== undefined
      ? ['     工厂刀模见 factory/diecut-lines.pdf；家用裁切见 home-print/']
      : []),
    // 【P2 后半】工厂刀模页（仅纸张模式入包）：用途 + 专色/品红说明
    ...(manifest.factoryPdf !== undefined
      ? [
          `  - ${manifest.factoryPdf} 工厂刀模页（每贴纸一页：印刷图 + 1pt 闭合矢量刀线、`,
          manifest.factoryPdfSpot === 'magenta'
            ? '     无填充；刀线为纯品红（100% M）——请工厂按轮廓转 CutContour 专色）'
            : '     无填充；刀线为 CutContour 专色，可直接出刀模）',
        ]
      : []),
    '  - manifest.json   每张贴纸的尺寸/位姿/物理尺寸换算（机器可读）',
    // 【2026-11-08 场景库往返】scene.json 在包内时补一行说明（可拖进抽屉导入还原）
    ...(manifest.scene !== undefined
      ? [`  - ${manifest.scene.file}     ${manifest.scene.note}`]
      : []),
    '',
    '二、打印步骤',
    '  1. 背景图：background.png 透明底可叠印在任何卡纸/底色上，按目标宽度打印',
    '     （300/420/500/600mm 档位均可，建议写真或 UV 直印，300DPI 以上；',
    '     留白由图内透明区承载，可按需裁切）。',
    '  2. 贴纸：stickers/ 下每张 PNG 单独打印——透明留白在 500mm 宽背景下约 3mm，',
    '     满足 2–4mm 行业标准；留白不印底色，白纸呈纸白、透明不干胶保持透明。',
    '     每张贴纸的物理尺寸请查 manifest.json 中对应条目的 mmWhenCanvasWidthMm',
    '     （按你选定的背景打印宽度档取值），等比打印即可；也可整张打印',
    '     sticker_sheet.png（与 background.png 同比例打印）后沿浅灰虚线逐件裁剪。',
    // 【P2 后半】刀模页指引（仅纸张模式）：印刷图+刀线同页对位，专色/品红见包内文件一节
    ...(manifest.factoryPdf !== undefined
      ? [
          `     纸张模式另附 ${manifest.factoryPdf}：每贴纸一页（印刷图+刀线同页对位），`,
          '     刀线沿透明留白外缘（=成品线），各件页码见 manifest 各条目的 cutPathNote。',
        ]
      : []),
    '  3. 摆回：贴纸裁剪后对照 manifest.json 各条目的 placedPose（x/y 为贴纸着地',
    '     锚点在设计画布（manifest.canvas.designWidth×designHeight）上的坐标；rotationDeg/flipX 为摆放姿态，贴纸',
    '     本体已按直立无旋转裁出，摆放时再按该姿态旋转/镜像摆放）贴回背景图。',
    '',
    '三、注意事项',
    ...manifest.printNotes.map((n) => `  - ${n}`),
    '',
    ...(manifest.paperPrint !== undefined && manifest.paper !== undefined
      ? [
          '四、家用打印指引（home-print/ 文件夹）',
          '  1. home-print/ 给家用打印机自印（A4/A3 不干胶 + 剪刀）；factory/ 是给',
          '     工厂/文印店的原版素材包，两套文件独立使用、互不影响。',
          '  2. 打印设置必须选「实际大小 / 100%」，不要选「适应页面/按比例缩放」；',
          '     也不要开「无边距（borderless）」——驱动会擅自放大画面裁掉边缘，',
          '     尺寸失真且易蹭墨。',
          '  3. 每页页脚有一条 100mm 校验条：打印后用直尺量一下，不足 100mm 说明',
          '     被缩放，请改「实际大小」重新打印。',
          '  4. home-print/print-pages.pdf 是与上面 PNG 页逐页同版式的 PDF 打印页，',
          '     可直接打印（PDF 自带物理尺寸，仍建议确认「实际大小」）。',
          '  5. 不干胶请买「整张自切」型 A4 全张（勿买 Avery 等预裁格纸——格位',
          '     固定与自定义网格冲突）；贴纸已按网格排好版，沿页内浅灰裁剪线逐件',
          '     剪下即可（透明留白即剪裁余量）。',
          '  6. 背景页多于一页时按页脚「拼接 i/n · 重叠 10mm」标注对齐拼接：重叠',
          '     处上下两页的对齐短刻线重合即对正。',
          `  7. 超过单页可印区的贴纸（共 ${manifest.paperPrint.unplacedStickers.length} 件，清单见`,
          '     manifest.paperPrint.unplacedStickers）已从 home-print 省略，该件请走',
          '     factory 文件夹按工厂流程制作。',
          '',
        ]
      : []),
    '本包由「小屋摆摆」编辑器导出；full.png 为最终拼合效果预览，正式生产以',
    'background.png + stickers/ 为准。',
    '',
  ];
  return lines.join('\r\n');
}

/* ==================== 小工具 ==================== */

function createCanvas(w: number, h: number): HTMLCanvasElement {
  const c = document.createElement('canvas');
  c.width = Math.max(1, Math.round(w));
  c.height = Math.max(1, Math.round(h));
  return c;
}

function get2d(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
  const ctx = canvas.getContext('2d');
  if (ctx === null) throw new Error('Canvas 2D 上下文不可用，无法导出素材包');
  return ctx;
}

/** canvas → PNG bytes（toBlob 异步编码；null 视为编码失败） */
async function canvasToPngBytes(canvas: HTMLCanvasElement): Promise<Uint8Array> {
  const blob = await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob(
      (b) => (b !== null ? resolve(b) : reject(new Error('canvas.toBlob 返回空（PNG 编码失败）'))),
      'image/png',
    );
  });
  return new Uint8Array(await blob.arrayBuffer());
}

/** 文件名片段消毒：剔除路径分隔/系统保留字符（中文 label 原样保留） */
function sanitizeFilePart(s: string): string {
  const cleaned = s.replace(/[\\/:*?"<>|\u0000-\u001f]/g, '_').trim();
  return cleaned.length > 0 ? cleaned : 'item';
}

/** ZIP 文件名时间戳：sticker-pack-YYYYMMDD-HHMM.zip（本地时区） */
function stampZipName(d: Date): string {
  const p2 = (n: number): string => String(n).padStart(2, '0');
  return `sticker-pack-${d.getFullYear()}${p2(d.getMonth() + 1)}${p2(d.getDate())}-${p2(d.getHours())}${p2(d.getMinutes())}.zip`;
}

const round1 = (n: number): number => Math.round(n * 10) / 10;
const round2 = (n: number): number => Math.round(n * 100) / 100;
const round4 = (n: number): number => Math.round(n * 10000) / 10000;
