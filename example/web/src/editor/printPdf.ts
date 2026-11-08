/**
 * 纸张载体模式 PDF 打印页生成层（docs/11-print-pack-research.md §3.6/§7，P2 前半）。
 *
 * 职责边界：把与 PNG 打印页**同一份**语义数据（同 PrintLayout / routeBackground /
 * packGridPages / 家用档贴纸光栅）重组为多页 PDF，由 export.ts 作为
 * home-print/print-pages.pdf 入 ZIP；PNG 页保留不动（备用单页图）。本层不做
 * 场景绘制、不 rasterize 贴纸、不自算任何纸张几何——只消费调用方逐页喂进来的
 * mm 矩形（§3.2"渲染层消费同一几何"，PDF 版不另起炉灶）。
 *
 * 页面配方（docs/11 §3.6）：
 *  - 物理尺寸内建：pt = mm×72/25.4、方向 landscape（与 PNG 页一致）、MediaBox
 *    精确 2 位小数——"比例正确"从用户责任变成格式责任（§2.5 竞品经验），
 *    打印默认 100% 即物理正确（README 仍建议确认"实际大小"，防驱动缩放）；
 *  - 矢量元素（drawLine/drawRectangle，打印无限清晰）：网格页淡灰格线（10% 黑）、
 *    100mm 校验条（纯黑基线 + 主 5mm/次 2.5mm 刻度）、tiling 重叠对齐短刻、
 *    页脚白垫带；
 *  - 位图元素（embedPng + drawImage 按目标 mm 尺寸）：背景图 / 逐件贴纸光栅
 *    （与 PNG 页共用同一次光栅结果，绝不重复光栅化）；**中文页脚文字条**
 *    （"A4 · 缩放 96% · 目标 287×161mm"等）在 300DPI 小 canvas 上画好整体
 *    embedPng 嵌入。为什么文字走位图：StandardFonts 只有 WinAnsi 字形，中文
 *    必乱码；嵌入 CJK 字体体积不可接受——文字是"说明"、刻度是"量具"，量具
 *    必须矢量无限清晰，说明由浏览器画好后按位图所见即所得（刻度线仍走矢量）。
 *
 * 坐标纪律（§3.6）：一切几何从 mm 出发换算 pt（MM_TO_PT），绝不把 PNG 页的
 * px 坐标当 pt 用；plan 内矩形一律"页左上原点、y 向下"（与 PNG 页页内坐标同
 * 语义），本层统一翻转到 PDF 的左下原点坐标系。
 *
 * 内存纪律（§3.6 逐页生成即释放）：addPage 即 embed+addPage——embedPng 立刻
 * 拷贝像素，调用方 await 返回后即可释放 plan 引用的 canvas（embed 缓存用
 * WeakMap：防同一 canvas 重复嵌入，但不延长 canvas 生命周期）；PDF 文档内只
 * 留压缩图片流（产物本体，不可避免）。
 *
 * 与任务书建议 API 的差异（均在此声明）：
 *  1. PdfPagePlan.canvas: HTMLCanvasElement → images: PdfImageSource[]（canvas
 *     + 页内 mm 目标矩形，另带可选矢量载荷 gridLines/marks）：PDF 页是
 *     "矢量 + 多位图"的分层重组而非整页位图——单一 canvas 表达不了"格线/刻度
 *     必须矢量"，背景页/网格页的位图主体也分别对应源背景图与逐件贴纸光栅
 *     （同一份光栅结果）而非整页画布；
 *  2. 新增流式 builder（startPaperPagesPdf → addPage×N → finish）：export.ts
 *     逐页"画布→编码 PNG→喂 PDF→释放"，整包数组形态会攒住全部页 canvas
 *     （A3@300DPI 单页 ≈70MB RGBA，docs/11 §6.3）；任务书形态的
 *     renderPaperPagesPdf(pages, layout, meta) 保留为便捷 wrapper（内部同一
 *     builder），两者产物逐字节同管线；
 *  3. meta 拆两半：rulerMm/footerMm（页脚几何）在 start 给定——页脚随 addPage
 *     逐页绘制；paperLabel/route/scalePct/pageCount 在 finish 给定——pageCount
 *     = 背景页+网格页总数，此时才可知。renderPaperPagesPdf 的 meta 仍是任务书
 *     整包形态（内部自动拆分）。
 */
import { PDFDocument, rgb } from '@cantoo/pdf-lib';
import type { PDFImage, PDFPage } from '@cantoo/pdf-lib';
import type { Orientation, PrintLayout } from './paper';

/* ==================== 常量 ==================== */

/** mm → pt（1pt = 1/72in = 25.4/72 mm） */
const MM_TO_PT = 72 / 25.4;

/** 矢量线宽（mm）：格线 ≈1px@300DPI；校验条基线/主刻度 ≈2px——与 PNG 页脚同
 *  粗细口径（export.ts drawPageFooter 的 fillRect 像素值换算成物理 mm）。 */
const GRID_LINE_MM = 0.09;
const RULER_BASE_MM = 0.17;
const TICK_MAJOR_MM = 0.17;
const TICK_MINOR_MM = 0.09;

/** 页脚文字条光栅 DPI（与纸张页栅格同为 300DPI，docs/11 §3.6 换算纪律） */
const STRIP_DPI = 300;
/** 页脚文字条字号（px@300DPI，与 export.ts PNG 页脚 26px 同值——同一视觉口径） */
const STRIP_FONT_PX = 26;
/** 页脚字体栈（与 export.ts SHEET_FONT 同栈：中文回退 PingFang SC/微软雅黑） */
const STRIP_FONT = '"Baloo 2", "Nunito", "PingFang SC", "Microsoft YaHei", sans-serif';
/** 页脚提示文字与校验条右端的间距（mm，与 PNG 页脚 4mm 同值） */
const HINT_GAP_MM = 4;

/** 10% 黑格线（PNG 页 rgba(0,0,0,0.1) 叠白底的等效不透明灰） */
const GRID_GRAY = rgb(0.9, 0.9, 0.9);
const INK = rgb(0, 0, 0);
const PAPER_WHITE = rgb(1, 1, 1);

/* ==================== 类型 ==================== */

/** 页内矩形（mm，页左上原点、y 向下——与 PNG 页页内坐标同语义） */
export interface PdfRectMm {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** 位图主体：canvas（PNG bytes 由本层编码）+ 页内目标 mm 矩形 */
export interface PdfImageSource {
  canvas: HTMLCanvasElement;
  rectMm: PdfRectMm;
}

/** 网格页矢量格线（§3.2 淡灰格线）：origin 为格网左上角页内 mm 坐标 */
export interface PdfGridLinesMm {
  originXMm: number;
  originYMm: number;
  cols: number;
  rows: number;
  cellMm: number;
}

/**
 * 一页 PDF 打印计划（与同名 PNG 页同 layout/route/placement 数据源）：
 *  - kind/label：页面语义与页脚标注（label 与 PNG 页页脚同一字符串）；
 *  - images：位图主体（背景页=源背景图/tiling 窗口裁片；网格页=逐件家用档
 *    光栅——与 PNG 页共用同一次光栅结果）；
 *  - gridLines：网格页淡灰格线（矢量）；缺省 = 背景页（无格线）；
 *  - marks：tiling 重叠对齐短刻（矢量纯黑 mm 矩形）；缺省 = 无；
 *  - orientation：页面方向；缺省 landscape（§3.3 背景恒横放；网格页方向由
 *    paper.chooseGridOrientation 给出，现役四种纸张两向容量恒平局取横放，
 *    与 PNG 页一致）。
 */
export interface PdfPagePlan {
  kind: 'background' | 'grid';
  label: string;
  images: readonly PdfImageSource[];
  gridLines?: PdfGridLinesMm;
  marks?: readonly PdfRectMm[];
  orientation?: Orientation;
}

/** 页脚几何（start 时给定；校验条/垫带随每页 addPage 矢量绘制） */
export interface PaperPdfFooterGeom {
  /** 校验条长度 mm（export.ts CALIBRATION_RULER_MM） */
  rulerMm: number;
  /** 页脚带高 mm（export.ts PAGE_FOOTER_MM；带底=纸张安全边内缘） */
  footerMm: number;
}

/** 文档元信息（finish 时给定；pageCount=背景页+网格页总数，此时才可知） */
export interface PaperPdfDocMeta {
  paperLabel: string;
  route: string;
  scalePct: number;
  pageCount: number;
}

/** 任务书整包形态 meta（renderPaperPagesPdf 用）＝两半之和 */
export type PaperPdfMeta = PaperPdfDocMeta & PaperPdfFooterGeom;

/* ==================== 流式 builder（export.ts 消费的主 API） ==================== */

export class PaperPagesPdfBuilder {
  private constructor(
    private readonly doc: PDFDocument,
    private readonly layout: PrintLayout,
    private readonly footer: PaperPdfFooterGeom,
    private readonly embedded = new WeakMap<HTMLCanvasElement, PDFImage>(),
  ) {}

  /** 建空文档并绑定布局/页脚几何（PDFDocument.create 异步，故工厂为 async） */
  static async start(layout: PrintLayout, footer: PaperPdfFooterGeom): Promise<PaperPagesPdfBuilder> {
    return new PaperPagesPdfBuilder(await PDFDocument.create(), layout, footer);
  }

  /**
   * 追加一页：矢量格线 → 位图主体（embed+drawImage）→ tiling 短刻 → 页脚
   * （白垫带 → 校验条矢量 → 文字条位图）——z 序与 PNG 页绘制序一致。
   * await 返回后调用方可立即释放 plan 引用的 canvas（像素已拷入文档）。
   */
  async addPage(plan: PdfPagePlan): Promise<void> {
    const o: Orientation = plan.orientation ?? 'landscape';
    // 页面物理尺寸（mm → pt，MediaBox 精确 2 位小数）：landscape = 纸张宽高互换
    const wMm = o === 'landscape' ? this.layout.paper.heightMm : this.layout.paper.widthMm;
    const hMm = o === 'landscape' ? this.layout.paper.widthMm : this.layout.paper.heightMm;
    const wPt = round2(wMm * MM_TO_PT);
    const hPt = round2(hMm * MM_TO_PT);
    const page = this.doc.addPage([wPt, hPt]);

    // mm（页左上原点、y 向下）→ pt（PDF 左下原点、y 向上）的统一翻转
    const xPt = (mmX: number): number => mmX * MM_TO_PT;
    const yTopPt = (mmY: number): number => hPt - mmY * MM_TO_PT; // mmY 处水平线的 PDF y

    /* 1) 网格页矢量格线（先画 = 被贴纸白边遮盖，与 PNG 页同序） */
    if (plan.gridLines) {
      const g = plan.gridLines;
      const left = xPt(g.originXMm);
      const right = xPt(g.originXMm + g.cols * g.cellMm);
      const top = yTopPt(g.originYMm);
      const bottom = yTopPt(g.originYMm + g.rows * g.cellMm);
      for (let i = 0; i <= g.cols; i++) {
        const x = xPt(g.originXMm + i * g.cellMm);
        page.drawLine({ start: { x, y: top }, end: { x, y: bottom }, thickness: GRID_LINE_MM * MM_TO_PT, color: GRID_GRAY });
      }
      for (let i = 0; i <= g.rows; i++) {
        const y = yTopPt(g.originYMm + i * g.cellMm);
        page.drawLine({ start: { x: left, y }, end: { x: right, y }, thickness: GRID_LINE_MM * MM_TO_PT, color: GRID_GRAY });
      }
    }

    /* 2) 位图主体：embedPng 后按目标 mm 尺寸 drawImage（y 翻转到左下原点） */
    for (const img of plan.images) {
      const pdfImg = await this.embedOf(img.canvas);
      const r = img.rectMm;
      page.drawImage(pdfImg, {
        x: xPt(r.x),
        y: yTopPt(r.y + r.h),
        width: r.w * MM_TO_PT,
        height: r.h * MM_TO_PT,
      });
    }

    /* 3) tiling 重叠对齐短刻（矢量纯黑，覆盖在位图上，与 PNG 页同序） */
    if (plan.marks) {
      for (const m of plan.marks) {
        page.drawRectangle({
          x: xPt(m.x),
          y: yTopPt(m.y + m.h),
          width: m.w * MM_TO_PT,
          height: m.h * MM_TO_PT,
          color: INK,
        });
      }
    }

    /* 4) 页脚（白垫带 → 校验条矢量刻度 → 文字条位图） */
    await this.drawFooter(page, plan.label, { wMm, hMm, hPt, xPt, yTopPt });
  }

  /** 文档元信息 + 序列化（页序=追加序：背景页们→贴纸网格页们，由调用方保证） */
  async finish(meta: PaperPdfDocMeta): Promise<Uint8Array> {
    this.doc.setTitle(`小屋摆摆 打印页 · ${meta.paperLabel} · ${meta.route} · 缩放 ${meta.scalePct}% · ${meta.pageCount} 页`);
    this.doc.setCreator('小屋摆摆 编辑器');
    return this.doc.save();
  }

  /** embedPng（WeakMap 缓存防同一 canvas 重复嵌入；不延长 canvas 生命周期） */
  private async embedOf(canvas: HTMLCanvasElement): Promise<PDFImage> {
    const cached = this.embedded.get(canvas);
    if (cached !== undefined) return cached;
    const img = await this.doc.embedPng(await canvasToPngBytes(canvas));
    this.embedded.set(canvas, img);
    return img;
  }

  /**
   * 页脚（与 export.ts drawPageFooter 同几何口径，全部 mm 出发换算 pt）：
   *  - 整带垫白（tiling 页背景铺满可印区时保证可读，矢量白矩形）；
   *  - 100mm 校验条：基线 drawLine + 主刻度每 5mm（高 3mm）/次刻度每 2.5mm
   *    （高 1.8mm）drawRectangle——量具必须矢量（打印无限清晰）；
   *  - 文字条位图：300DPI 小 canvas 上画提示文字（"打印后请量：应为 100mm…"）
   *    + 页脚标注（plan.label，右对齐），整体 embedPng 嵌入垫带右半区
   *    （StandardFonts 无 CJK 字形，见文件头注）。mock 光栅 fillText 为
   *    no-op → 文字条为空白位图（仍占一个嵌入图位，内容断言由浏览器场景
     *    承担；刻度/垫带是矢量，任何环境可量）。
   */
  private async drawFooter(
    page: PDFPage,
    label: string,
    geom: {
      wMm: number;
      hMm: number;
      hPt: number;
      xPt: (mmX: number) => number;
      yTopPt: (mmY: number) => number;
    },
  ): Promise<void> {
    const { wMm, hPt, xPt, yTopPt } = geom;
    const marginMm = this.layout.marginMm; // 带底=纸张真实安全边（与 PNG 页一致）
    const footerMm = this.footer.footerMm;
    const rulerMm = this.footer.rulerMm;
    const bandTopMm = geom.hMm - marginMm - footerMm;
    const baselineMm = bandTopMm + footerMm - 2.5; // 基线：带底上方 2.5mm

    /* 整带垫白（矢量） */
    page.drawRectangle({
      x: xPt(marginMm),
      y: hPt - (geom.hMm - marginMm) * MM_TO_PT,
      width: (wMm - marginMm * 2) * MM_TO_PT,
      height: footerMm * MM_TO_PT,
      color: PAPER_WHITE,
    });

    /* 校验条：基线（drawLine）+ 主/次刻度（drawRectangle） */
    page.drawLine({
      start: { x: xPt(marginMm), y: yTopPt(baselineMm) },
      end: { x: xPt(marginMm + rulerMm), y: yTopPt(baselineMm) },
      thickness: RULER_BASE_MM * MM_TO_PT,
      color: INK,
    });
    for (let i = 0; i * 2.5 <= rulerMm; i++) {
      const major = i % 2 === 0; // 每 5mm 主刻度、每 2.5mm 次刻度（与 PNG 页同式）
      const tickH = major ? 3 : 1.8;
      const tickW = major ? TICK_MAJOR_MM : TICK_MINOR_MM;
      page.drawRectangle({
        x: xPt(marginMm + i * 2.5),
        y: yTopPt(baselineMm),
        width: tickW * MM_TO_PT,
        height: tickH * MM_TO_PT,
        color: INK,
      });
    }

    /* 文字条位图（300DPI 小 canvas；垫带右半区 = 校验条右端 4mm 起 → 右安全边） */
    const stripXMm = marginMm + rulerMm + HINT_GAP_MM;
    const stripWMm = wMm - marginMm - stripXMm;
    if (stripWMm <= 10) return; // 页面过窄放不下文字条（防御，不阻塞量具）
    const ppmS = STRIP_DPI / 25.4;
    const stripWpx = Math.max(1, Math.round(stripWMm * ppmS));
    const stripHpx = Math.max(1, Math.round(footerMm * ppmS));
    const strip = createCanvas(stripWpx, stripHpx);
    const ctx = get2d(strip);
    ctx.fillStyle = '#FFFFFF';
    ctx.fillRect(0, 0, stripWpx, stripHpx);
    ctx.fillStyle = '#000000';
    ctx.font = `700 ${STRIP_FONT_PX}px ${STRIP_FONT}`;
    ctx.textBaseline = 'middle';
    ctx.textAlign = 'left';
    // 提示文字：基线上方 1.2mm（与 PNG 页脚同位；条左端即 strip 原点）
    ctx.fillText(`打印后请量：应为 ${rulerMm}mm，否则请改实际大小打印`, 0, Math.round((baselineMm - bandTopMm - 1.2) * ppmS));
    ctx.textAlign = 'right';
    // 页脚标注（A4 · 缩放 96% · … ）：带顶 3.2mm、右对齐到右安全边（同 PNG）
    ctx.fillText(label, stripWpx, Math.round(3.2 * ppmS));
    const stripImg = await this.doc.embedPng(await canvasToPngBytes(strip));
    page.drawImage(stripImg, {
      x: xPt(stripXMm),
      y: yTopPt(bandTopMm + footerMm),
      width: stripWMm * MM_TO_PT,
      height: footerMm * MM_TO_PT,
    });
  }
}

/** 建一个流式 PDF 打印页 builder（export.ts 主消费入口） */
export async function startPaperPagesPdf(layout: PrintLayout, footer: PaperPdfFooterGeom): Promise<PaperPagesPdfBuilder> {
  return PaperPagesPdfBuilder.start(layout, footer);
}

/* ==================== 便捷整包形态（任务书建议 API） ==================== */

/**
 * 整包数组形态：pages 已全部在手时一次产出 PDF（内部同一 builder、逐页
 * embed+addPage）。注意：本形态要求调用方自持 pages 里的全部 canvas 至返回
 * ——流式消费请用 startPaperPagesPdf（见文件头注差异 2）。
 */
export async function renderPaperPagesPdf(
  pages: readonly PdfPagePlan[],
  layout: PrintLayout,
  meta: PaperPdfMeta,
): Promise<Uint8Array> {
  const builder = await startPaperPagesPdf(layout, { rulerMm: meta.rulerMm, footerMm: meta.footerMm });
  for (const plan of pages) await builder.addPage(plan);
  return builder.finish({
    paperLabel: meta.paperLabel,
    route: meta.route,
    scalePct: meta.scalePct,
    pageCount: meta.pageCount,
  });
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
  if (ctx === null) throw new Error('Canvas 2D 上下文不可用，无法生成 PDF 打印页');
  return ctx;
}

/** canvas → PNG bytes（toBlob 异步编码；null 视为编码失败。与 export.ts 同实现
 *  ——不跨模块导出私有工具，保持两文件单向依赖 export → printPdf） */
async function canvasToPngBytes(canvas: HTMLCanvasElement): Promise<Uint8Array> {
  const blob = await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob(
      (b) => (b !== null ? resolve(b) : reject(new Error('canvas.toBlob 返回空（PNG 编码失败）'))),
      'image/png',
    );
  });
  return new Uint8Array(await blob.arrayBuffer());
}

const round2 = (n: number): number => Math.round(n * 100) / 100;
