/**
 * paper.ts 单测（docs/11-print-pack-research.md §3.1/§3.2/§3.3 契约 + §5 断言法）。
 *
 * 断言绑定 API 契约与几何不变量（可印区换算 / 格块互斥 / 居中对称 / 不丢件），
 * 不绑实现内部变量名。手算用例统一 dpi=25（pxPerMm≈0.9843，cell20 → cellPx≈19.685
 * 便于手工验算）；格线：line[1]=20, line[2]=39, line[3]=59。
 */
import { describe, expect, it } from 'vitest';
import {
  PAPER_SIZES,
  PRINT_DPI,
  pxPerMm,
  resolvePrintLayout,
  pagePx,
  printableMm,
  gridDimensionsMm,
  chooseGridOrientation,
  fitScaleForBackground,
  routeBackground,
  packGridPages,
  type GridItem,
  type GridPage,
  type Orientation,
} from '../../src/editor/paper';

/** 测试标配布局：A4 + 低 dpi（pxPerMm≈0.9843，手算友好）。 */
const L = (cellMm = 20) => resolvePrintLayout('a4', { cellMm, dpi: 25 });

/** ⑦ 同页两两互斥：格块（cellX/cellY+span）与像素矩形（半开区间）都不得重叠。 */
function assertPagesDisjoint(pages: readonly GridPage[]): void {
  for (const page of pages) {
    const ps = page.placements;
    for (let a = 0; a < ps.length; a++) {
      for (let b = a + 1; b < ps.length; b++) {
        const p = ps[a]!;
        const q = ps[b]!;
        const blockOverlap =
          p.cellX < q.cellX + q.spanX &&
          q.cellX < p.cellX + p.spanX &&
          p.cellY < q.cellY + q.spanY &&
          q.cellY < p.cellY + p.spanY;
        expect(blockOverlap, `page ${page.page}: #${p.id} 与 #${q.id} 格块重叠`).toBe(false);
        const pxOverlap =
          p.xPx < q.xPx + q.widthPx &&
          q.xPx < p.xPx + p.widthPx &&
          p.yPx < q.yPx + q.heightPx &&
          q.yPx < p.yPx + p.heightPx;
        expect(pxOverlap, `page ${page.page}: #${p.id} 与 #${q.id} 像素矩形重叠`).toBe(false);
      }
    }
  }
}

/** ⑥ 不丢件：Σ pages 内件数 + unplaced 数 === 输入件数。 */
function assertNoItemLoss(
  result: ReturnType<typeof packGridPages>,
  input: readonly GridItem[],
): void {
  const placedTotal = result.pages.reduce((n, p) => n + p.placements.length, 0);
  expect(placedTotal + result.unplaced.length).toBe(input.length);
}

describe('纸张规格与布局解析（§3.1）', () => {
  it('PAPER_SIZES 四种纸尺寸/默认边距精确值（docs/11 §2.1）', () => {
    expect(PAPER_SIZES.map((p) => p.id)).toEqual(['a4', 'a3', 'letter', 'tabloid']);
    const byId = new Map(PAPER_SIZES.map((p) => [p.id, p]));
    expect(byId.get('a4')).toMatchObject({ widthMm: 210, heightMm: 297, defaultMarginMm: 5 });
    expect(byId.get('a3')).toMatchObject({ widthMm: 297, heightMm: 420, defaultMarginMm: 5 });
    expect(byId.get('letter')).toMatchObject({
      widthMm: 215.9,
      heightMm: 279.4,
      defaultMarginMm: 6.35,
    });
    expect(byId.get('tabloid')).toMatchObject({
      widthMm: 279.4,
      heightMm: 431.8,
      defaultMarginMm: 6.35,
    });
  });

  it('pxPerMm(300)≈11.811；缺省用 PRINT_DPI=300', () => {
    expect(PRINT_DPI).toBe(300);
    expect(pxPerMm(300)).toBe(300 / 25.4);
    expect(pxPerMm(300)).toBeCloseTo(11.811, 3);
    expect(pxPerMm()).toBe(pxPerMm(PRINT_DPI));
  });

  it('resolvePrintLayout：默认 margin=纸张默认边、cell=20、dpi=300；覆盖生效', () => {
    const a4 = resolvePrintLayout('a4');
    expect(a4.paper.id).toBe('a4');
    expect(a4.marginMm).toBe(5);
    expect(a4.cellMm).toBe(20);
    expect(a4.dpi).toBe(300);
    expect(a4.pxPerMm).toBeCloseTo(11.811, 3);
    // margin=0 合法（只有 nullish 才回落默认）
    expect(resolvePrintLayout('a4', { marginMm: 0 }).marginMm).toBe(0);
    const letter = resolvePrintLayout('letter');
    expect(letter.marginMm).toBe(6.35);
    const custom = resolvePrintLayout('a4', { marginMm: 8, cellMm: 25, dpi: 150 });
    expect(custom.marginMm).toBe(8);
    expect(custom.cellMm).toBe(25);
    expect(custom.dpi).toBe(150);
    expect(custom.pxPerMm).toBeCloseTo(150 / 25.4, 12);
  });

  it('未知 paperId throw Error', () => {
    expect(() => resolvePrintLayout('b5')).toThrow(Error);
  });
});

describe('页面几何（pagePx / printableMm / grid / orientation）', () => {
  it('pagePx 整页像素：A4@300dpi=2480×3508，A3=3508×4961', () => {
    expect(pagePx(resolvePrintLayout('a4'))).toEqual({ widthPx: 2480, heightPx: 3508 });
    expect(pagePx(resolvePrintLayout('a3'))).toEqual({ widthPx: 3508, heightPx: 4961 });
  });

  it('printableMm：A4 portrait 200×287；landscape 287×200；margin 覆盖生效', () => {
    const a4 = resolvePrintLayout('a4');
    expect(printableMm(a4, 'portrait')).toEqual({ widthMm: 200, heightMm: 287 });
    expect(printableMm(a4, 'landscape')).toEqual({ widthMm: 287, heightMm: 200 });
    const wide = resolvePrintLayout('a4', { marginMm: 10 });
    expect(printableMm(wide, 'portrait')).toEqual({ widthMm: 190, heightMm: 277 });
    expect(printableMm(wide, 'landscape')).toEqual({ widthMm: 277, heightMm: 190 });
  });

  it('gridDimensionsMm：A4 portrait cell20 → 10×14 cap140；landscape 14×10', () => {
    const a4 = resolvePrintLayout('a4'); // cell 默认 20
    expect(gridDimensionsMm(a4, 'portrait')).toEqual({ cols: 10, rows: 14, capacity: 140 });
    expect(gridDimensionsMm(a4, 'landscape')).toEqual({ cols: 14, rows: 10, capacity: 140 });
  });

  it('chooseGridOrientation：取 capacity 大者，平局取 landscape', () => {
    const layout = resolvePrintLayout('a4'); // cell 20：portrait 10×14 vs landscape 14×10
    const capP = gridDimensionsMm(layout, 'portrait').capacity;
    const capL = gridDimensionsMm(layout, 'landscape').capacity;
    const expected: Orientation =
      capL > capP ? 'landscape' : capP > capL ? 'portrait' : 'landscape';
    expect(chooseGridOrientation(layout)).toBe(expected);
    // 平局情形：均匀边距下两向 capacity 恒等（乘法交换律）→ 按契约取 landscape
    expect(capP).toBe(capL);
    expect(chooseGridOrientation(layout)).toBe('landscape');
  });
});

describe('背景路由（§3.3）', () => {
  it('fitScaleForBackground：300×169 @A4 landscape → 287/300≈0.9567', () => {
    expect(fitScaleForBackground(resolvePrintLayout('a4'), 300, 169)).toBeCloseTo(0.9567, 4);
  });

  it('fitScaleForBackground：300×169 @A3 landscape → 1（one-to-one 上限，不放大）', () => {
    expect(fitScaleForBackground(resolvePrintLayout('a3'), 300, 169)).toBe(1);
  });

  it('fitScaleForBackground：600×337.5 @A3 landscape → 410/600≈0.6833', () => {
    expect(fitScaleForBackground(resolvePrintLayout('a3'), 600, 337.5)).toBeCloseTo(0.6833, 4);
  });

  it('routeBackground：300 板 @A3 → one-to-one（A3 是免缩放最小纸张）', () => {
    expect(routeBackground(resolvePrintLayout('a3'), 300, 169)).toEqual({
      kind: 'one-to-one',
      scale: 1,
    });
  });

  it('routeBackground：300 板 @A4 → scaled（≈0.9567，落在 [0.92,1)）', () => {
    const route = routeBackground(resolvePrintLayout('a4'), 300, 169);
    expect(route.kind).toBe('scaled');
    if (route.kind === 'scaled') {
      expect(route.scale).toBeCloseTo(0.9567, 4);
      expect(route.scale).toBeGreaterThanOrEqual(0.92);
      expect(route.scale).toBeLessThan(1);
    }
  });

  it('routeBackground：500×281.25 @A3 → tiling 2×2（overlap 10，页数据覆盖整幅）', () => {
    const layout = resolvePrintLayout('a3');
    const route = routeBackground(layout, 500, 281.25);
    expect(route.kind).toBe('tiling');
    if (route.kind === 'tiling') {
      expect(route.scale).toBe(1);
      expect(route.pagesX).toBe(2); // ⌈500/(410−10)⌉
      expect(route.pagesY).toBe(2); // ⌈281.25/(287−10)⌉
      expect(route.overlapMm).toBe(10);
      // 几何不变量：n 页步进铺排的总覆盖 ≥ 背景幅面
      const printable = printableMm(layout, 'landscape'); // 410×287
      const coverX = route.pagesX * printable.widthMm - (route.pagesX - 1) * route.overlapMm;
      const coverY = route.pagesY * printable.heightMm - (route.pagesY - 1) * route.overlapMm;
      expect(coverX).toBeGreaterThanOrEqual(500 - 1e-9);
      expect(coverY).toBeGreaterThanOrEqual(281.25 - 1e-9);
    }
  });

  it('routeBackground：scaledThreshold 可覆盖（0.99 时 300 板 @A4 改走 tiling）', () => {
    const route = routeBackground(resolvePrintLayout('a4'), 300, 169, { scaledThreshold: 0.99 });
    expect(route.kind).toBe('tiling');
    if (route.kind === 'tiling') {
      expect(route.overlapMm).toBe(10); // overlap 缺省不受 threshold 影响
    }
  });
});

describe('网格装箱 packGridPages（§3.2）', () => {
  it('span=⌈px/cellPx⌉：21px 宽占 2 格；19px 占 1 格（cellPx≈19.685 边界）', () => {
    const layout = L();
    const r21 = packGridPages([{ id: 1, widthPx: 21, heightPx: 10 }], layout, 'portrait');
    const p21 = r21.pages[0]!.placements[0]!;
    expect(p21.spanX).toBe(2); // 21 > line[1]=20？不——21 > cellPx≈19.685 → 2 格
    expect(p21.spanY).toBe(1);
    expect(p21.widthPx).toBe(21); // 放置宽高用原件尺寸
    expect(p21.heightPx).toBe(10);
    const r19 = packGridPages([{ id: 1, widthPx: 19, heightPx: 19 }], layout, 'portrait');
    const p19 = r19.pages[0]!.placements[0]!;
    expect(p19.spanX).toBe(1);
    expect(p19.spanY).toBe(1);
    const r20 = packGridPages([{ id: 1, widthPx: 20, heightPx: 20 }], layout, 'portrait');
    expect(r20.pages[0]!.placements[0]!.spanX).toBe(2); // 20 > 19.685 → 2 格
  });

  it('块内 contain-fit 居中：几何不等式断言（0 ≤ xPx、xPx+wPx ≤ 块缘、留白对称 ≤1px）', () => {
    const layout = L(); // cellPx≈19.685；line[1]=20, line[2]=39
    const { pages } = packGridPages([{ id: 1, widthPx: 21, heightPx: 10 }], layout, 'portrait');
    const p = pages[0]!.placements[0]!;
    const xEnd = Math.round(2 * 20 * (25 / 25.4)); // line[2]=39
    const yEnd = Math.round(1 * 20 * (25 / 25.4)); // line[1]=20
    expect(p.cellX).toBe(0);
    expect(p.cellY).toBe(0);
    expect(p.xPx).toBeGreaterThanOrEqual(0);
    expect(p.xPx + p.widthPx).toBeLessThanOrEqual(xEnd);
    expect(p.yPx).toBeGreaterThanOrEqual(0);
    expect(p.yPx + p.heightPx).toBeLessThanOrEqual(yEnd);
    // 块内居中：左右留白差 / 上下留白差 ≤1px（格线 round 抖动容差）
    expect(Math.abs(p.xPx - (xEnd - p.xPx - p.widthPx))).toBeLessThanOrEqual(1);
    expect(Math.abs(p.yPx - (yEnd - p.yPx - p.heightPx))).toBeLessThanOrEqual(1);
    // 坐标为非负整数（相对可印区原点）
    expect(Number.isInteger(p.xPx)).toBe(true);
    expect(Number.isInteger(p.yPx)).toBe(true);
  });

  it('面积降序：大件先落 page0；同积件保持输入序（稳定排序）', () => {
    const layout = L();
    const items: GridItem[] = [
      { id: 1, widthPx: 40, heightPx: 40 }, // 1600 最大，span 3×3
      { id: 2, widthPx: 20, heightPx: 20 }, // 400，span 2×2
      { id: 3, widthPx: 10, heightPx: 10 }, // 100，span 1×1
    ];
    const result = packGridPages(items, layout, 'portrait');
    expect(result.unplaced).toHaveLength(0);
    const page0 = result.pages[0]!;
    expect(page0.placements.map((p) => p.id)).toEqual([1, 2, 3]);
    expect(page0.placements[0]!.spanX).toBe(3);
    assertPagesDisjoint(result.pages);
    assertNoItemLoss(result, items);
    // 稳定排序：20×30 与 30×20 同积 600，输入序 7→8 不被排序打乱
    const tie: GridItem[] = [
      { id: 7, widthPx: 20, heightPx: 30 },
      { id: 8, widthPx: 30, heightPx: 20 },
      { id: 9, widthPx: 10, heightPx: 10 },
    ];
    const tieResult = packGridPages(tie, layout, 'portrait');
    expect(tieResult.pages[0]!.placements.map((p) => p.id)).toEqual([7, 8, 9]);
  });

  it('容量耗尽开新页：A4 cell60（3×4=12 格）装 13 件 → 12+1 两页；行优先顺序填充', () => {
    const layout = L(60); // portrait 可印 200×287mm → 3×4 格
    const items: GridItem[] = Array.from({ length: 13 }, (_, i) => ({
      id: i + 1,
      widthPx: 50, // 50 < cellPx≈59.06 → span 1×1
      heightPx: 50,
    }));
    const result = packGridPages(items, layout, 'portrait');
    expect(result.unplaced).toHaveLength(0);
    expect(result.pages).toHaveLength(2);
    expect(result.pages.map((p) => p.page)).toEqual([0, 1]);
    expect(result.pages[0]!.placements).toHaveLength(12);
    expect(result.pages[1]!.placements).toHaveLength(1);
    expect(result.pages[0]!.cols).toBe(3);
    expect(result.pages[0]!.rows).toBe(4);
    // 行优先从左上填：第 1 件 (0,0)，第 4 件换行 (0,1)；第 13 件开新页回 (0,0)
    expect(result.pages[0]!.placements[0]!).toMatchObject({ id: 1, cellX: 0, cellY: 0 });
    expect(result.pages[0]!.placements[3]!).toMatchObject({ id: 4, cellX: 0, cellY: 1 });
    expect(result.pages[1]!.placements[0]!).toMatchObject({ id: 13, cellX: 0, cellY: 0 });
    // 坐标非负整数
    for (const page of result.pages) {
      for (const p of page.placements) {
        expect(p.xPx).toBeGreaterThanOrEqual(0);
        expect(p.yPx).toBeGreaterThanOrEqual(0);
        expect(Number.isInteger(p.xPx)).toBe(true);
        expect(Number.isInteger(p.yPx)).toBe(true);
      }
    }
    assertPagesDisjoint(result.pages);
    assertNoItemLoss(result, items);
  });

  it('超整页件进 unplaced、绝不缩放；可放件正常落位', () => {
    const layout = L(); // A4 portrait cell20：10 列 × 14 行
    const items: GridItem[] = [
      { id: 1, widthPx: 21, heightPx: 21 }, // span 2×2，可放
      { id: 2, widthPx: 250, heightPx: 30 }, // spanX=⌈250/19.685⌉=13 > 10 列
      { id: 3, widthPx: 30, heightPx: 400 }, // spanY=⌈400/19.685⌉=21 > 14 行
      { id: 4, widthPx: 15, heightPx: 15 }, // span 1×1，可放
    ];
    const result = packGridPages(items, layout, 'portrait');
    expect(result.pages).toHaveLength(1);
    expect(result.pages[0]!.placements.map((p) => p.id)).toEqual([1, 4]); // 面积降序 441 > 225
    expect(result.unplaced.map((i) => i.id).sort()).toEqual([2, 3]);
    // 绝不缩放：unplaced 件尺寸原样返回
    const u2 = result.unplaced.find((i) => i.id === 2)!;
    const u3 = result.unplaced.find((i) => i.id === 3)!;
    expect(u2.widthPx).toBe(250);
    expect(u2.heightPx).toBe(30);
    expect(u3.widthPx).toBe(30);
    expect(u3.heightPx).toBe(400);
    // unplaced 件不出现在任何页
    for (const page of result.pages) {
      for (const p of page.placements) {
        expect([2, 3]).not.toContain(p.id);
      }
    }
    assertPagesDisjoint(result.pages);
    assertNoItemLoss(result, items);
  });

  it('空输入 → 无页无 unplaced', () => {
    const result = packGridPages([], L(), 'portrait');
    expect(result.pages).toEqual([]);
    expect(result.unplaced).toEqual([]);
  });
});
