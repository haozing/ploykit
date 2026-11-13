/**
 * 工厂刀模 PDF（factory/diecut-lines.pdf）—— CutContour 专色矢量刀线
 * （【print-pack P2 后半 2026-11-08】docs/11-print-pack-research.md §2.4/§3.6/
 * §3.7、§7）。
 *
 * 职责边界：纸张载体模式（opts.paper 非空）下 ZIP 的工厂刀模件——**每张贴纸
 * 一页**，页面含两层：
 *  - 印刷层：贴纸成品图（透明留白、无可见线，即 renderDieCutStickerInto 的
 *    factory 档光栅）embedPng，按真实 mm 摆放——export.ts 复用**同一次**工厂档
 *    光栅结果喂进本层，绝不重复光栅化（docs/11 §6.6 单次光栅缓存纪律）；
 *  - 刀线层：对**裁切掩膜**（内容按留白宽膨胀的不透明剪影）的 alpha 通道描轮廓
 *    （contour.ts 裂缝边界跟踪，像素角点）→ RDP 简化（0.3mm 量级，见
 *    DEFAULT_SIMPLIFY_MM）→ **1pt 闭合矢量路径、无填充**。透明留白后印刷光栅
 *    alpha 只剩内容——刀线必须走掩膜才能保住 3–4mm 安全边（掩膜外缘=成品线，
 *    与工厂"刀线走留白外缘/重合"语义一致，docs/11 §2.3"线画在白边外缘=成品线"
 *    同款推论）；内孔轮廓（大件镂空）也描刀线（kiss-cut 镂空位语义，小孔早已
 *    被 dieCutWrap 留白桥合，见 export.ts renderDieCutSticker 注）。
 *
 * 页面配方：页尺寸 = 贴纸成品（含留白）真实 mm + 四周 DIECUT_MARGIN_MM(5mm) 余白；
 * MediaBox pt 2 位小数（与 printPdf 同纪律：物理尺寸内建，"比例正确"从用户
 * 责任变成格式责任，docs/11 §2.5）。
 *
 * mm 真源（§3.3 单一换算真源纪律）：本层**不做**设计→mm 换算——widthMm/
 * heightMm 由调用方（export.ts）从设计像素 × 板宽换算传入（与 manifest
 * mmWhenCanvasWidthMm 同式）；本层只做"光栅 px → 成品盒 mm"的线性映射，且
 * 印刷图与刀线**共用同一映射**（图 drawImage 进 [margin, margin+wmm]×… 矩形、
 * 刀线按 px/(mask 尺寸) × 成品 mm 同式换算）→ 刀线必与掩膜 alpha 边重合。
 *
 * 专色实现（尽力而为，取舍声明）：
 *  - 首选 @cantoo/pdf-lib **低层 API**拼装 Separation 色彩空间（该库无内建
 *    Separation 支持）：`[/Separation /CutContour /DeviceCMYK <</FunctionType 2
 *    /C0 [0 0 0 0] /C1 [0 0 0 1] /Domain [0 1]>>]` 注册为间接对象、每页
 *    Resources /ColorSpace /CS0 引用、内容流 `/CS0 CS 1 SCN` 专色描边
 *    （tint=1 → DeviceCMYK [0 0 0 1] = 100% K，刀线不参与印刷分色）；
 *  - 低层拼装**构造期失败**回落 **100% 品红 RGB 描边**（`1 0 1 RG`）——这是
 *    设计内行为不是 bug；回落时 export.ts 在 manifest/README 如实标注"刀线为
 *    纯品红，请工厂按轮廓转 CutContour 专色"。取舍：回落只覆盖构造期异常
 *    （对象图全是标准 PDF 对象，序列化确定性成功），构造期 try/catch 已把
 *    "低层 API 不稳定"的现实风险收口；两条路由由 manifest.factoryPdfSpot、
 *    内容流算子（SCN vs RG）双重可断言区分。
 *
 * 线宽与闭合：CUT_LINE_WIDTH_PT = 1pt（1pt = 25.4/72 mm ≈ 0.353mm，行业刀线
 * 惯例 0.25–1pt 区间）；每条轮廓 `m … l … h` 显式闭合（h=PDF closePath），全部
 * 子路径一次 `S` 描边，q/Q 包裹不泄漏图形状态。
 *
 * 内存纪律（同 printPdf 流式 builder）：addSticker 即 embed+addPage——像素拷
 * 入文档后调用方即可释放该件 canvas 引用；文档内只留压缩图片流（产物本体）。
 *
 * 可测性：cutLinePathsMm 为纯函数（ImageData 形状假 alpha 直接构造，node 测试
 * 可直测刀线几何——包围盒/外内轮廓面积符号），builder 只做"读 alpha → 纯函数 →
 * 算子序列化"的组装。
 */
import {
  PDFDict,
  PDFDocument,
  PDFName,
  PDFNumber,
  PDFOperator,
  PDFOperatorNames,
  closePath,
  lineTo,
  moveTo,
  popGraphicsState,
  pushGraphicsState,
  setLineWidth,
  setStrokingRgbColor,
  stroke,
  type PDFPage,
  type PDFRef,
} from '@cantoo/pdf-lib';
// alpha 轮廓矢量化纯模块（docs/11 §7 P2 后半前置底座）：像素角点坐标 0..width、
// 外轮廓鞋带面积>0（屏幕系 y 向下）/内孔<0、首尾点相同（显式闭合标记）。
import { traceAlphaContours, type MaskLike, type Point } from './contour';

/* ==================== 常量 ==================== */

/** ZIP 内刀模件的规范路径（export.ts / manifest / README 共用同一字符串真源） */
export const DIECUT_LINES_PDF_PATH = 'factory/diecut-lines.pdf';

/** mm → pt（1pt = 1/72in = 25.4/72 mm；与 printPdf 同式） */
const MM_TO_PT = 72 / 25.4;

/** 刀线四周余白（mm）：工厂刀模页惯例给足上下料余量（导出供测试按"成品 mm+
 *  2×余白"推算 MediaBox，同一常量真源） */
export const DIECUT_MARGIN_MM = 5;

/** 刀线线宽 1pt（=25.4/72 mm ≈ 0.353mm，docs/11 §3.6 工厂 CutContour 惯例） */
const CUT_LINE_WIDTH_PT = 1;

/** 刀线简化容差（mm）：RDP 简化前按光栅 px/mm 换算成像素 epsilon（0.3mm 量级
 *  ——直边零抖动、曲线段减点不失形；1pt 线宽本身 ≈0.35mm，比它细的偏差不可辨） */
const SIMPLIFY_EPSILON_MM = 0.3;

/** Separation 专色名（工厂刀模行业标准名，精确大小写）；页面 Resources 内的
 *  色彩空间资源键（任意合法名，取 CS0 惯例） */
const SPOT_NAME = 'CutContour';
const SPOT_CS_KEY = 'CS0';

/* ==================== 类型 ==================== */

/** 一张待排刀模的贴纸：工厂档印刷光栅（透明留白、无可见线）+ 成品真实 mm */
export interface CutPdfStickerSource {
  /** factory 档印刷光栅画布（与 factory/stickers/ 同一次光栅结果，复用不重 raster） */
  canvas: HTMLCanvasElement;
  /** 裁切掩膜（可选）：内容按留白宽膨胀后的不透明剪影，刀线沿它的 alpha 外缘描。
   *  透明留白后印刷光栅 alpha 只剩内容，必须用掩膜才能保住 3–4mm 安全边；
   *  缺省回退印刷光栅 alpha（旧调用方零回归）。尺寸须与 canvas 一致。 */
  cutMaskCanvas?: HTMLCanvasElement;
  /** 成品（含留白）物理宽 mm——调用方从设计像素×板宽换算（mm 真源在调用方） */
  widthMm: number;
  /** 成品（含留白）物理高 mm */
  heightMm: number;
}

/** 一条刀线折线（成品盒内 mm 坐标，**y 向上**——已从光栅的 y 向下翻转到 PDF
 *  页面同向）；points 首尾点相同（继承 contour.ts 闭合契约） */
export interface CutLinePathMm {
  points: Point[];
  /** 鞋带面积（mm²，y 向上坐标系）：外轮廓 < 0、内孔 > 0——contour.ts 屏幕
   *  系（y 向下）符号经 y 翻转后互换（模块头注释"若集成方把 y 翻成数学坐标系，
   *  两种符号互换"的直接落实），集成方按符号即可区分成品线/镂空线 */
  signedAreaMm2: number;
}

/** 专色着色实现（cutColorKind 回显，供 manifest/README 如实标注） */
export type CutColorKind = 'CutContour' | 'magenta';

/* ==================== 刀线几何（纯函数，node 测试可直测） ==================== */

/**
 * 光栅 alpha 通道 → 刀线折线序列（成品盒内 mm 坐标，y 向上）。
 * mask 为 ImageData 形状纯数据（只读 alpha，见 contour.ts MaskLike）；
 * [0, widthMm]×[0, heightMm] 为成品物理盒：mmX = pxX/maskW × widthMm、
 * mmY = heightMm − pxY/maskH × heightMm（y 翻转到页面同向）。
 * 全部闭合轮廓（外轮廓+内孔）都输出；退化环（<4 点，含闭合标记）剔除。
 * simplifyEpsilonMm 缺省 SIMPLIFY_EPSILON_MM（0.3mm→像素换算见常量注）；
 * threshold 透传 contour.ts（alpha ≥ 阈值记前景，缺省 128）。
 */
export function cutLinePathsMm(
  mask: MaskLike,
  widthMm: number,
  heightMm: number,
  opts?: { threshold?: number; simplifyEpsilonMm?: number },
): CutLinePathMm[] {
  if (!(widthMm > 0) || !(heightMm > 0) || !(mask.width > 0) || !(mask.height > 0)) return [];
  const epsMm = Math.max(0, opts?.simplifyEpsilonMm ?? SIMPLIFY_EPSILON_MM);
  // 像素 epsilon = 容差 mm × 光栅 px/mm（x 向；光栅近等比，x 向即可代表）
  const epsPx = epsMm * (mask.width / widthMm);
  const contours = traceAlphaContours(mask, {
    threshold: opts?.threshold,
    simplifyEpsilon: epsPx,
  }).filter((c) => c.length >= 4); // <4 点（含首尾闭合标记）= 退化零面积环

  const sx = widthMm / mask.width;
  const sy = heightMm / mask.height;
  return contours.map((c) => {
    const points = c.map((p) => ({ x: p.x * sx, y: heightMm - p.y * sy }));
    return { points, signedAreaMm2: shoelaceMm2(points) };
  });
}

/** 鞋带面积（y 向上系）：闭合标记点（首尾相同）不重复计边 */
function shoelaceMm2(pts: readonly Point[]): number {
  const n = pts.length;
  if (n < 3) return 0;
  const first = pts[0]!;
  const last = pts[n - 1]!;
  const end = first.x === last.x && first.y === last.y ? n - 1 : n;
  let a = 0;
  for (let i = 0; i < end; i++) {
    const p = pts[i]!;
    const q = pts[(i + 1) % end]!;
    a += p.x * q.y - q.x * p.y;
  }
  return a / 2;
}

/* ==================== 专色定义（低层 API，尽力而为） ==================== */

/** Separation 专色定义（色彩空间数组间接对象引用 + 资源键） */
interface SpotColorDef {
  readonly csKey: string;
  readonly ref: PDFRef;
}

/**
 * 拼装 Separation /CutContour 色彩空间并注册为文档间接对象：
 *   [/Separation /CutContour /DeviceCMYK
 *    <</FunctionType 2 /Domain [0 1] /C0 [0 0 0 0] /C1 [0 0 0 1]>>]
 * tint 函数取 2 型（指数插值）：t=0 → DeviceCMYK 全 0（纸白）、t=1 → 100% K
 * （刀线不参与印刷分色）。任何构造期异常 → null（调用方回落品红）。
 */
function defineCutContourSpot(doc: PDFDocument): SpotColorDef | null {
  try {
    const tintTransform = doc.context.obj({
      FunctionType: 2,
      Domain: [0, 1],
      C0: [0, 0, 0, 0],
      C1: [0, 0, 0, 1],
    });
    const separation = doc.context.obj([
      PDFName.of('Separation'),
      PDFName.of(SPOT_NAME),
      PDFName.of('DeviceCMYK'),
      tintTransform,
    ]);
    return { csKey: SPOT_CS_KEY, ref: doc.context.register(separation) };
  } catch {
    return null; // 低层 API 拼装失败 → 品红回落（设计内行为，见文件头注）
  }
}

/** 把专色色彩空间挂进页面 Resources /ColorSpace（drawImage 已建 Resources；
 *  防御式返回 false = 本页回落品红） */
function attachSpotResources(page: PDFPage, spot: SpotColorDef): boolean {
  const resources = page.node.Resources();
  if (resources === undefined) return false;
  try {
    const key = PDFName.of('ColorSpace');
    const csDict = resources.lookupMaybe(key, PDFDict) ?? resources.context.obj({});
    csDict.set(PDFName.of(spot.csKey), spot.ref);
    resources.set(key, csDict);
    return true;
  } catch {
    return false;
  }
}

/* ==================== 流式 builder（export.ts 消费的主 API） ==================== */

/** 刀线层算子序列：专色（/CS0 CS 1 SCN）或品红（1 0 1 RG）+ 1pt + m/l/h 闭合
 *  子路径们 + 一次 S 描边，q/Q 包裹。坐标 round2(pt)（与 printPdf 同精度纪律） */
function cutLineOperators(
  paths: readonly CutLinePathMm[],
  spot: SpotColorDef | null,
  geom: { stickerXMm: number; stickerYMm: number; stickerWMm: number; stickerHMm: number; pageHMm: number },
): PDFOperator[] {
  const ops: PDFOperator[] = [pushGraphicsState()];
  if (spot !== null) {
    ops.push(PDFOperator.of(PDFOperatorNames.StrokingColorspace, [PDFName.of(spot.csKey)]));
    ops.push(PDFOperator.of(PDFOperatorNames.StrokingColorN, [PDFNumber.of(1)]));
  } else {
    // 回落：100% 品红 RGB（README 提示工厂按轮廓转 CutContour 专色）
    ops.push(setStrokingRgbColor(1, 0, 1));
  }
  ops.push(setLineWidth(CUT_LINE_WIDTH_PT));
  // 成品盒 mm → 页面 pt（左下原点、y 向上）：页面 y = (页高mm − (margin+成品盒y)) × MM_TO_PT
  const xPt = (mm: number): number => round2((geom.stickerXMm + mm) * MM_TO_PT);
  const yPt = (mm: number): number => round2((geom.pageHMm - (geom.stickerYMm + geom.stickerHMm - mm)) * MM_TO_PT);
  for (const path of paths) {
    const first = path.points[0];
    if (first === undefined) continue;
    ops.push(moveTo(xPt(first.x), yPt(first.y)));
    for (let i = 1; i < path.points.length; i++) {
      const p = path.points[i]!;
      ops.push(lineTo(xPt(p.x), yPt(p.y)));
    }
    ops.push(closePath()); // h：显式闭合（首尾重复标记点与 h 双保险，无害）
  }
  ops.push(stroke()); // 全部子路径一次描边（同一专色、无填充）
  ops.push(popGraphicsState());
  return ops;
}

export class FactoryCutPdfBuilder {
  private readonly doc: PDFDocument;
  /** 专色定义（start 时一次性拼装；null = 已回落品红） */
  private readonly spot: SpotColorDef | null;

  private constructor(doc: PDFDocument) {
    this.doc = doc;
    this.spot = defineCutContourSpot(doc);
  }

  /** 建空文档并尝试拼装 CutContour 专色（工厂异步方法，同 printPdf 惯例） */
  static async start(): Promise<FactoryCutPdfBuilder> {
    return new FactoryCutPdfBuilder(await PDFDocument.create());
  }

  /** 专色着色实现回显（'CutContour'=Separation 专色；'magenta'=品红回落） */
  get cutColorKind(): CutColorKind {
    return this.spot !== null ? 'CutContour' : 'magenta';
  }

  /**
   * 追加一页（每贴纸一页）：页尺寸=成品 mm+四周 5mm 余白 → 印刷层 embedPng 按
   * 真实 mm 摆放 → 刀线层（同一光栅 alpha → cutLinePathsMm → 1pt 闭合矢量）。
   * await 返回后调用方可释放 src.canvas 引用（像素已拷入文档，同 printPdf）。
   */
  async addSticker(src: CutPdfStickerSource): Promise<void> {
    if (!(src.widthMm > 0) || !(src.heightMm > 0)) {
      throw new Error(`贴纸成品尺寸非法：${String(src.widthMm)}×${String(src.heightMm)}mm（需有限正数）`);
    }
    const pageWMm = src.widthMm + DIECUT_MARGIN_MM * 2;
    const pageHMm = src.heightMm + DIECUT_MARGIN_MM * 2;
    const page = this.doc.addPage([round2(pageWMm * MM_TO_PT), round2(pageHMm * MM_TO_PT)]);

    /* 印刷层：成品图（含白边）按真实 mm 摆放（余白对称 → 左下即 margin） */
    const img = await this.doc.embedPng(await canvasToPngBytes(src.canvas));
    page.drawImage(img, {
      x: round2(DIECUT_MARGIN_MM * MM_TO_PT),
      y: round2(DIECUT_MARGIN_MM * MM_TO_PT),
      width: round2(src.widthMm * MM_TO_PT),
      height: round2(src.heightMm * MM_TO_PT),
    });

    /* 刀线层：裁切掩膜 alpha → mm 折线 → 1pt 闭合矢量（与图共用同一 px→mm
     * 映射，刀线与掩膜外缘重合）。掩膜缺省回退印刷光栅（旧调用方零回归）。
     * 透明留白后印刷光栅 alpha 只剩内容——必须用调用方给的掩膜，否则刀线
     * 会缩到图案边、3–4mm 安全边消失。 */
    const maskCanvas = src.cutMaskCanvas ?? src.canvas;
    if (maskCanvas.width !== src.canvas.width || maskCanvas.height !== src.canvas.height) {
      throw new Error(
        `裁切掩膜尺寸与印刷光栅不一致：${maskCanvas.width}×${maskCanvas.height} vs ${src.canvas.width}×${src.canvas.height}`,
      );
    }
    const paths = cutLinePathsMm(alphaMaskOf(maskCanvas), src.widthMm, src.heightMm);
    const spotUsable = this.spot !== null && attachSpotResources(page, this.spot);
    if (paths.length > 0) {
      page.pushOperators(
        ...cutLineOperators(paths, spotUsable ? this.spot : null, {
          stickerXMm: DIECUT_MARGIN_MM,
          stickerYMm: DIECUT_MARGIN_MM,
          stickerWMm: src.widthMm,
          stickerHMm: src.heightMm,
          pageHMm,
        }),
      );
    }
  }

  /** 序列化（页序=追加序=export.ts billboards 顺序） */
  async finish(): Promise<Uint8Array> {
    this.doc.setTitle(`小屋摆摆 工厂刀模 · 每贴纸一页 · 刀线 ${this.cutColorKind === 'CutContour' ? 'CutContour 专色' : '纯品红（请转专色）'}`);
    this.doc.setCreator('小屋摆摆 编辑器');
    return this.doc.save();
  }
}

/** 建一个流式工厂刀模 PDF builder（export.ts 消费入口，同 startPaperPagesPdf 惯例） */
export async function startFactoryCutPdf(): Promise<FactoryCutPdfBuilder> {
  return FactoryCutPdfBuilder.start();
}

/* ==================== 小工具 ==================== */

/** 光栅画布 → MaskLike（只读 alpha；与 contour.ts 输入契约对接） */
function alphaMaskOf(canvas: HTMLCanvasElement): MaskLike {
  const ctx = canvas.getContext('2d');
  if (ctx === null) throw new Error('Canvas 2D 上下文不可用，无法生成工厂刀模 PDF');
  return ctx.getImageData(0, 0, canvas.width, canvas.height);
}

/** canvas → PNG bytes（toBlob 异步编码；null 视为编码失败。与 export.ts/
 *  printPdf.ts 同实现——不跨模块导出私有工具，保持 export → cutPdf → contour
 *  单向依赖） */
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
