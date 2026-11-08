/**
 * 纸张载体抽象（docs/11-print-pack-research.md §3.1/§3.2/§3.3，P0 波次落地）。
 *
 * 【底座纪律】纯数据 + 纯函数、零 import（不引 DOM、不引编辑器任何模块）——
 * 对齐 preset.ts 的可测性约束：vitest node 环境直测；后续波次（PNG 打印页渲染、
 * PDF 载体、ZIP 组包）消费本模块输出的同一份几何数据（§3.2"渲染层消费同一几何"）。
 *
 * 职责边界：
 *  - 纸张规格与打印布局解析（§3.1）；
 *  - 页面几何换算（整页 px / 可印区 mm / 网格规格 / 网格方向选择）；
 *  - 背景页三路由判定（§3.3：放得下 1:1 / ≥阈值等比微缩 / 更小 tiling）；
 *  - 网格占格居中装箱（§3.2：面积降序稳定排序 + first-fit-decreasing、整数格线
 *    取整、块内 contain-fit 居中、多页顺序填充、超整页件进 unplaced 绝不缩放）。
 * 不负责：渲染（canvas/PDF）、白边/裁剪线工艺、ZIP/manifest 组装（后续波次）。
 *
 * 单位纪律（§3.6）：mm↔px 换算真源是 pxPerMm = dpi/25.4；排版几何绝不依赖
 * CSS mm（96dpi 陷阱）；所有 px 坐标相对可印区原点。
 */

/* ---------------- §3.1 纸张规格 ---------------- */

/** 纸张规格：id 是布局解析的稳定键；尺寸/边距单位 mm（docs/11 §2.1 表）。 */
export interface PaperSpec {
  id: 'a4' | 'a3' | 'letter' | 'tabloid';
  label: string;
  widthMm: number;
  heightMm: number;
  defaultMarginMm: number;
}

/** 收录的四种纸张（Legal 不收录，docs/11 §2.1）。默认安全边：中/欧/日系 5mm、
 *  美系 6.35mm（0.25in 行业最稳值）——覆盖几乎所有家用机不可打印边 + 送纸歪斜余量。
 *  Letter 比 A4 矮 18mm，必须独立模板、不能当 A4 近似。 */
export const PAPER_SIZES: readonly PaperSpec[] = [
  { id: 'a4', label: 'A4', widthMm: 210, heightMm: 297, defaultMarginMm: 5 },
  { id: 'a3', label: 'A3', widthMm: 297, heightMm: 420, defaultMarginMm: 5 },
  { id: 'letter', label: 'US Letter', widthMm: 215.9, heightMm: 279.4, defaultMarginMm: 6.35 },
  { id: 'tabloid', label: 'US Tabloid', widthMm: 279.4, heightMm: 431.8, defaultMarginMm: 6.35 },
];

/** 打印 DPI 真源（§3.6：纸张页栅格自算 300DPI backing store，不走 CSS mm）。 */
export const PRINT_DPI = 300;

/** mm→px 换算系数（1in=25.4mm）。缺省 PRINT_DPI。 */
export function pxPerMm(dpi: number = PRINT_DPI): number {
  return dpi / 25.4;
}

/** 打印布局：一次解析、处处消费的几何上下文（可印区/网格/页尺寸都从它派生）。 */
export interface PrintLayout {
  paper: PaperSpec;
  marginMm: number;
  dpi: number;
  pxPerMm: number;
  cellMm: number;
}

/** 解析打印布局。未知 paperId throw Error；marginMm 缺省用纸张默认安全边；
 *  cellMm 缺省 20（§3.2：5mm 步进可调由调用方显式传）；dpi 缺省 300。 */
export function resolvePrintLayout(
  paperId: string,
  opts?: { marginMm?: number; cellMm?: number; dpi?: number },
): PrintLayout {
  const paper = PAPER_SIZES.find((p) => p.id === paperId);
  if (!paper) {
    throw new Error(`未知 paperId: ${JSON.stringify(paperId)}（可选 a4/a3/letter/tabloid）`);
  }
  const dpi = opts?.dpi ?? PRINT_DPI;
  return {
    paper,
    marginMm: opts?.marginMm ?? paper.defaultMarginMm,
    dpi,
    pxPerMm: pxPerMm(dpi),
    cellMm: opts?.cellMm ?? 20,
  };
}

/* ---------------- 页面几何 ---------------- */

export type Orientation = 'portrait' | 'landscape';

/** 整页光栅尺寸（px）：纸边各自 round(mm×pxPerMm)——A4@300dpi → 2480×3508。
 *  宽高恒按纸张本征纵向语义（portrait），横放由消费方按 Orientation 换用。 */
export function pagePx(layout: PrintLayout): { widthPx: number; heightPx: number } {
  return {
    widthPx: Math.round(layout.paper.widthMm * layout.pxPerMm),
    heightPx: Math.round(layout.paper.heightMm * layout.pxPerMm),
  };
}

/** 指定方向的可印区（mm）：纸边按方向互换后四边各减 margin（§3.1 printableW/H）。 */
export function printableMm(
  layout: PrintLayout,
  o: Orientation,
): { widthMm: number; heightMm: number } {
  const w = layout.paper.widthMm - layout.marginMm * 2;
  const h = layout.paper.heightMm - layout.marginMm * 2;
  return o === 'landscape' ? { widthMm: h, heightMm: w } : { widthMm: w, heightMm: h };
}

/** 网格规格（§3.2）：可印区按 cellMm 切格，末尾不足一格的舍弃（floor）。
 *  A4 竖放 cell20 → 200×287mm → 10×14 格/页。 */
export function gridDimensionsMm(
  layout: PrintLayout,
  o: Orientation,
): { cols: number; rows: number; capacity: number } {
  const printable = printableMm(layout, o);
  const cols = Math.floor(printable.widthMm / layout.cellMm);
  const rows = Math.floor(printable.heightMm / layout.cellMm);
  return { cols, rows, capacity: cols * rows };
}

/** 网格方向选择：capacity 大者；平局取 landscape。 */
export function chooseGridOrientation(layout: PrintLayout): Orientation {
  const portrait = gridDimensionsMm(layout, 'portrait').capacity;
  const landscape = gridDimensionsMm(layout, 'landscape').capacity;
  return landscape >= portrait ? 'landscape' : 'portrait';
}

/* ---------------- §3.3 背景页路由 ---------------- */

/** 背景页 fit 缩放（§3.3）：背景恒横放，用 landscape 可印区；
 *  scale = min(1, printW/bgW, printH/bgH)，round 到 4 位小数——manifest 与页脚
 *  标注消费同值（§3.3 一致性纪律：单一换算真源）。 */
export function fitScaleForBackground(
  layout: PrintLayout,
  bgWidthMm: number,
  bgHeightMm: number,
): number {
  const printable = printableMm(layout, 'landscape');
  const scale = Math.min(1, printable.widthMm / bgWidthMm, printable.heightMm / bgHeightMm);
  return Math.round(scale * 10000) / 10000;
}

/** 背景页路由（§3.3 三分支）。 */
export type BackgroundRoute =
  | { kind: 'one-to-one'; scale: 1 }
  | { kind: 'scaled'; scale: number } // 阈值 ≤ scale < 1
  | { kind: 'tiling'; scale: 1; pagesX: number; pagesY: number; overlapMm: number };

/** 背景路由判定：放得下（scale≥1）→ one-to-one；scale ≥ scaledThreshold
 *  （默认 0.92）→ scaled 等比微缩；更小 → tiling（每页 100%，页间 overlapMm
 *  重叠，默认 10）。tiling 页数按每页 landscape 可印区去重叠的步进 ceil：
 *  pagesX = ⌈bgW / (printW − overlap)⌉（步进非正时退化为 1 页）。
 *  P0 只求数据正确，页渲染在后续波次。 */
export function routeBackground(
  layout: PrintLayout,
  bgWidthMm: number,
  bgHeightMm: number,
  opts?: { scaledThreshold?: number; overlapMm?: number },
): BackgroundRoute {
  const threshold = opts?.scaledThreshold ?? 0.92;
  const overlapMm = opts?.overlapMm ?? 10;
  const scale = fitScaleForBackground(layout, bgWidthMm, bgHeightMm);
  if (scale >= 1) return { kind: 'one-to-one', scale: 1 };
  if (scale >= threshold) return { kind: 'scaled', scale };
  const printable = printableMm(layout, 'landscape');
  const stepW = printable.widthMm - overlapMm;
  const stepH = printable.heightMm - overlapMm;
  const pagesX = stepW > 0 ? Math.ceil(bgWidthMm / stepW) : 1;
  const pagesY = stepH > 0 ? Math.ceil(bgHeightMm / stepH) : 1;
  return { kind: 'tiling', scale: 1, pagesX, pagesY, overlapMm };
}

/* ---------------- §3.2 网格占格居中装箱 ---------------- */

/** 装箱输入件：px 尺寸由调用方换算给出（本模块不做 mm↔px 反推，职责分离）。 */
export interface GridItem {
  id: number;
  widthPx: number;
  heightPx: number;
}

/** 单件落位：(cellX,cellY)+span 是它占据的格块（格块互斥）；xPx/yPx 相对可印区
 *  原点、非负整数，是块内 contain-fit 居中结果；widthPx/heightPx 用原件尺寸
 *  （绝不缩放）。 */
export interface GridPlacement {
  id: number;
  page: number;
  cellX: number;
  cellY: number;
  spanX: number;
  spanY: number;
  xPx: number;
  yPx: number;
  widthPx: number;
  heightPx: number;
}

/** 一页排版：placements 顺序 = 装入顺序（面积降序 FFD）；cols/rows 为本页网格规格。 */
export interface GridPage {
  page: number;
  placements: GridPlacement[];
  cols: number;
  rows: number;
}

/** 整数格线数组：line[i] = round(i×cellPx)，每条格线单独 round（§3.2 坐标取整
 *  纪律——贴纸坐标取相邻格线差，多件排布累计误差为 0，不逐件 round）。 */
function buildLines(count: number, cellPx: number): number[] {
  const lines: number[] = [];
  for (let i = 0; i <= count; i++) lines.push(Math.round(i * cellPx));
  return lines;
}

/** 行优先、从左上起找第一个放得下的 spanX×spanY 全空块。 */
function firstFreeBlock(
  occ: readonly boolean[],
  cols: number,
  rows: number,
  spanX: number,
  spanY: number,
): { cellX: number; cellY: number } | undefined {
  for (let cellY = 0; cellY + spanY <= rows; cellY++) {
    for (let cellX = 0; cellX + spanX <= cols; cellX++) {
      let free = true;
      for (let y = cellY; y < cellY + spanY && free; y++) {
        for (let x = cellX; x < cellX + spanX; x++) {
          if (occ[y * cols + x]) {
            free = false;
            break;
          }
        }
      }
      if (free) return { cellX, cellY };
    }
  }
  return undefined;
}

function occupyBlock(
  occ: boolean[],
  cols: number,
  cellX: number,
  cellY: number,
  spanX: number,
  spanY: number,
): void {
  for (let y = cellY; y < cellY + spanY; y++) {
    for (let x = cellX; x < cellX + spanX; x++) occ[y * cols + x] = true;
  }
}

/** 网格占格居中装箱（§3.2，FFD）：
 *  1. 面积降序稳定排序（同积保持输入序）；
 *  2. 逐件扫页与格位（行优先从左上找第一个放得下的 spanX×spanY 空块），
 *     span = ⌈wPx/cellPx⌉ × ⌈hPx/cellPx⌉；现有页全放不下才开新页；
 *  3. 坐标取整：块原点 = line[cellX]（格线逐条 round），放置宽高用原件
 *     wPx/hPx，块内 contain-fit 居中：
 *     xPx = line[cellX] + round((line[cellX+spanX] − line[cellX] − wPx)/2)，
 *     并 clamp 保证 0 ≤ xPx 且 xPx+wPx ≤ line[cellX+spanX]（round 抖动 ≤1px 容差）；
 *  4. spanX>cols 或 spanY>rows 的件进 unplaced，绝不缩放（§3.2 超大兜底由
 *     调用方按背景同规则处理）。
 *  不丢件：Σ pages 内件数 + unplaced 数 === 输入件数（测试锚定）。 */
export function packGridPages(
  items: readonly GridItem[],
  layout: PrintLayout,
  o: Orientation,
): { pages: GridPage[]; unplaced: GridItem[] } {
  const { cols, rows } = gridDimensionsMm(layout, o);
  const cellPx = layout.cellMm * layout.pxPerMm;
  const lineX = buildLines(cols, cellPx);
  const lineY = buildLines(rows, cellPx);
  // 防越界读（noUncheckedIndexedAccess 友好；i ∈ 0..count 时数组恒命中）
  const lineOf = (lines: readonly number[], i: number): number =>
    lines[i] ?? Math.round(i * cellPx);

  // 面积降序稳定排序：显式 index 兜底同积序，不依赖引擎排序稳定性
  const order = items.map((item, index) => ({ item, index }));
  order.sort((a, b) => {
    const areaA = a.item.widthPx * a.item.heightPx;
    const areaB = b.item.widthPx * b.item.heightPx;
    return areaB - areaA || a.index - b.index;
  });

  const pages: { occ: boolean[]; placements: GridPlacement[] }[] = [];
  const unplaced: GridItem[] = [];

  for (const { item } of order) {
    const spanX = Math.ceil(item.widthPx / cellPx);
    const spanY = Math.ceil(item.heightPx / cellPx);
    // 超整页格数：进 unplaced，绝不缩放
    if (spanX > cols || spanY > rows) {
      unplaced.push(item);
      continue;
    }
    // FFD：逐现有页找空块，全放不下才开新页
    let target: { occ: boolean[]; placements: GridPlacement[] } | undefined;
    let spot: { cellX: number; cellY: number } | undefined;
    let pageIndex = 0;
    for (const page of pages) {
      spot = firstFreeBlock(page.occ, cols, rows, spanX, spanY);
      if (spot) {
        target = page;
        break;
      }
      pageIndex++;
    }
    if (!target || !spot) {
      // 新页必有空位（span ≤ cols/rows 已保证），从 (0,0) 起放
      target = { occ: new Array<boolean>(cols * rows).fill(false), placements: [] };
      pages.push(target);
      pageIndex = pages.length - 1;
      spot = { cellX: 0, cellY: 0 };
    }
    const xStart = lineOf(lineX, spot.cellX);
    const xEnd = lineOf(lineX, spot.cellX + spanX);
    const yStart = lineOf(lineY, spot.cellY);
    const yEnd = lineOf(lineY, spot.cellY + spanY);
    // 块内 contain-fit 居中（放置宽高用原件 px，不缩放）
    let xPx = xStart + Math.round((xEnd - xStart - item.widthPx) / 2);
    let yPx = yStart + Math.round((yEnd - yStart - item.heightPx) / 2);
    // 格线 round 抖动的 ≤1px 容差内 clamp：保证 0 ≤ xPx 且 xPx+wPx ≤ 块右缘
    if (xPx < 0) xPx = 0;
    if (xPx + item.widthPx > xEnd) xPx = xEnd - item.widthPx;
    if (xPx < 0) xPx = 0;
    if (yPx < 0) yPx = 0;
    if (yPx + item.heightPx > yEnd) yPx = yEnd - item.heightPx;
    if (yPx < 0) yPx = 0;
    target.placements.push({
      id: item.id,
      page: pageIndex,
      cellX: spot.cellX,
      cellY: spot.cellY,
      spanX,
      spanY,
      xPx,
      yPx,
      widthPx: item.widthPx,
      heightPx: item.heightPx,
    });
    occupyBlock(target.occ, cols, spot.cellX, spot.cellY, spanX, spanY);
  }

  return {
    pages: pages.map((page, i) => ({ page: i, placements: page.placements, cols, rows })),
    unplaced,
  };
}
