/**
 * dieCutWrapWithCutLine 单测（白边包边 + 可见裁剪线，docs/11 §2.3/§3.4 家用剪刀档）。
 *
 * 断言绑定 API 契约与像素几何（输出尺寸 / 颜色带 / 沿边扫描计数 / 轮廓采样
 * 交替性），不绑实现内部变量名。光栅来自 helpers/mini-canvas（最近邻 stub，
 * 无 AA、alpha 二值），颜色判定为精确相等；盖印坐标经四舍五入落整数网格，
 * 因此本文件所有采样点都按该确定性逐一手算核对（各用例注释给出算式）。
 *
 * 跳印步数换算纪律：每方向弧长 arc ≈ 2π×borderPx/DIE_CUT_DIRECTIONS，
 * segmentPx/gapPx ÷ arc 四舍五入为步数（段/空都钳 ≥1）。虚线用例取
 * borderPx=10 → arc≈1.309，dash {segmentPx:3, gapPx:13} → 段 2 步 / 空 10 步
 * （周期 12），在圆形轮廓上呈 4 划 4 空交替。
 */
import { describe, expect, it } from 'vitest';
import { dieCutWrap, dieCutWrapWithCutLine } from '../../src/editor/diecut';
import { createCanvas, installMiniCanvas } from './helpers/mini-canvas';

installMiniCanvas();

const CONTENT = '#0000ff'; // 内容蓝
const BORDER = '#eeeeee'; // 白边浅灰
const LINE = '#ff0000'; // 裁剪线红（与白边/内容互异，便于扫描判定）

type Pixel = readonly [number, number, number, number];

function ctxOf(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
  const ctx = canvas.getContext('2d');
  if (ctx === null) throw new Error('mini-canvas: getContext("2d") 返回 null');
  return ctx;
}

function pixelAt(ctx: CanvasRenderingContext2D, x: number, y: number): Pixel {
  const d = ctx.getImageData(x, y, 1, 1).data;
  return [d[0]!, d[1]!, d[2]!, d[3]!];
}

function hexRgb(hex: string): readonly [number, number, number] {
  const h = hex.replace(/^#/, '');
  if (h.length !== 6) throw new Error(`测试用色须为 #rrggbb：${hex}`);
  return [
    parseInt(h.slice(0, 2), 16),
    parseInt(h.slice(2, 4), 16),
    parseInt(h.slice(4, 6), 16),
  ];
}

function isColor(p: Pixel, hex: string): boolean {
  const [r, g, b] = hexRgb(hex);
  return p[0] === r && p[1] === g && p[2] === b && p[3] === 255;
}

const isTransparent = (p: Pixel): boolean => p[3] === 0;

function squareSrc(size: number): HTMLCanvasElement {
  const c = createCanvas(size, size);
  ctxOf(c).fillStyle = CONTENT;
  ctxOf(c).fillRect(0, 0, size, size);
  return c;
}

/** 异形：L 形（两矩形并集，含一个凹角）——膨胀/环带沿 alpha 轮廓而非外接矩形。 */
function lShapeSrc(size = 30, arm = 12): HTMLCanvasElement {
  const c = createCanvas(size, size);
  const ctx = ctxOf(c);
  ctx.fillStyle = CONTENT;
  ctx.fillRect(0, 0, arm, size);
  ctx.fillRect(0, 0, size, arm);
  return c;
}

/** 圆形：方向序 ↔ 轮廓位置一一对应，是跳印（虚线）判定的最小形状。
 * stub 无 arc 路径，按"像素中心距圆心 ≤ r"逐像素盖出确定性像素圆。 */
function discSrc(size = 40): HTMLCanvasElement {
  const c = createCanvas(size, size);
  const ctx = ctxOf(c);
  const r = size / 2;
  ctx.fillStyle = CONTENT;
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const dx = x + 0.5 - r;
      const dy = y + 0.5 - r;
      if (dx * dx + dy * dy <= r * r) ctx.fillRect(x, y, 1, 1);
    }
  }
  return c;
}

describe('输出尺寸契约（与 dieCutWrap 完全一致）', () => {
  it('矩形内容：(w+2b)×(h+2b)', () => {
    const src = squareSrc(20);
    const b = 6;
    const out = dieCutWrapWithCutLine(src, b, BORDER, { color: LINE, widthPx: 2 });
    const ref = dieCutWrap(src, b, BORDER);
    expect(out.width).toBe(20 + b * 2);
    expect(out.height).toBe(20 + b * 2);
    expect(out.width).toBe(ref.width);
    expect(out.height).toBe(ref.height);
  });

  it('异形内容（L 形 alpha 轮廓）：尺寸仍只由内容画布与 borderPx 决定', () => {
    const src = lShapeSrc(30, 12);
    const b = 5;
    const out = dieCutWrapWithCutLine(src, b, BORDER, { color: LINE, widthPx: 2 });
    expect(out.width).toBe(30 + b * 2);
    expect(out.height).toBe(30 + b * 2);
  });
});

describe('白边回归（borderColor 填充带 + 内容不被破坏）', () => {
  // 正方形 12×12、b=6、线宽 2 → 输出 24×24、内容 [6,18)。环带半径 [5,7]，
  // 画布把 >6 的外半环裁掉：距外缘 0 为线、[1,5] 为白边、[6,18) 为内容。
  it('borderColor 填充带存在，且非线区与 dieCutWrap 逐点一致', () => {
    const src = squareSrc(12);
    const b = 6;
    const ctx = ctxOf(dieCutWrapWithCutLine(src, b, BORDER, { color: LINE, widthPx: 2 }));
    const ref = ctxOf(dieCutWrap(src, b, BORDER));
    // 环带内缘以里的白边抽样（距内容 1~4px：掏空模按 rInner=5 盖印，必被掏空）
    const ringSamples: Array<[number, number]> = [
      [2, 12], [3, 12], [12, 2], [12, 3], [21, 12], [20, 12], [12, 21], [12, 20],
    ];
    for (const [x, y] of ringSamples) {
      expect(isColor(pixelAt(ctx, x, y), BORDER), `白边带 (${x},${y})`).toBe(true);
      expect(pixelAt(ctx, x, y), `与 dieCutWrap 一致 (${x},${y})`).toEqual(pixelAt(ref, x, y));
    }
  });

  it('内容像素未被破坏：中心点与抽样点保持源色', () => {
    const src = squareSrc(12);
    const ctx = ctxOf(dieCutWrapWithCutLine(src, 6, BORDER, { color: LINE, widthPx: 2 }));
    for (const [x, y] of [[12, 12], [8, 8], [15, 16], [6, 6], [17, 17]] as Array<[number, number]>) {
      expect(isColor(pixelAt(ctx, x, y), CONTENT), `内容 (${x},${y})`).toBe(true);
    }
  });

  it('线确实叠印在白边之上：dieCutWrap 同点是白边，叠线后变线色', () => {
    const src = squareSrc(12);
    const ref = ctxOf(dieCutWrap(src, 6, BORDER));
    const ctx = ctxOf(dieCutWrapWithCutLine(src, 6, BORDER, { color: LINE, widthPx: 2 }));
    // 四边中点最外圈像素：掏空模 rInner=5 的盖印距最远只到 6−5=1px 处，
    // 距外缘 0 的像素永不掏空；外环 rOuter=7 盖印必覆盖 → 该像素为线色。
    for (const [x, y] of [[0, 12], [12, 0], [23, 12], [12, 23]] as Array<[number, number]>) {
      expect(isColor(pixelAt(ref, x, y), BORDER), `dieCutWrap 同点 (${x},${y}) 应为白边`).toBe(true);
      expect(isColor(pixelAt(ctx, x, y), LINE), `叠线后 (${x},${y}) 应为线色`).toBe(true);
    }
  });

  it('widthPx=0 退化为纯白边（无可见线）', () => {
    const ctx = ctxOf(dieCutWrapWithCutLine(squareSrc(12), 6, BORDER, { color: LINE, widthPx: 0 }));
    expect(isColor(pixelAt(ctx, 0, 12), BORDER), '左缘最外圈应为白边').toBe(true);
    expect(isColor(pixelAt(ctx, 12, 0), BORDER), '上缘最外圈应为白边').toBe(true);
  });
});

describe('实线（dash 缺省/null：每方向都盖）', () => {
  // 正方形 20×20、b=8、线宽 2 → 输出 36×36、内容 [8,28)。环带半径 [7,9]，
  // 画布把 >8 的外半环裁掉 → 可见线为距外缘 0~1px 的整圈。
  const b = 8;
  const w = 2;
  const size = 20;
  const outSize = size + b * 2; // 36
  const makeSolid = (dash?: { segmentPx: number; gapPx: number } | null): HTMLCanvasElement =>
    dieCutWrapWithCutLine(squareSrc(size), b, BORDER, { color: LINE, widthPx: w, dash });

  it('沿边中点扫描：线色仅在距外缘 [0, widthPx) 带内，四边都有', () => {
    const ctx = ctxOf(makeSolid());
    // 上边中点列扫描（x=18）：y=0 线、y∈[1,8) 白边、y≥8 内容
    const colYs: number[] = [];
    for (let y = 0; y < outSize; y++) {
      if (isColor(pixelAt(ctx, 18, y), LINE)) colYs.push(y);
    }
    expect(colYs, '列 x=18 线色像素应只在两条外缘').toEqual([0, outSize - 1]);
    for (let y = 1; y < b; y++) {
      expect(isColor(pixelAt(ctx, 18, y), BORDER), `上边白边 (18,${y})`).toBe(true);
    }
    expect(isColor(pixelAt(ctx, 18, b), CONTENT), '上边内容边界完好').toBe(true);
    // 左边中点行扫描（y=18，横向）：x=0 线、x∈[1,8) 白边、x≥8 内容
    const rowXs: number[] = [];
    for (let x = 0; x < outSize; x++) {
      if (isColor(pixelAt(ctx, x, 18), LINE)) rowXs.push(x);
    }
    expect(rowXs, '行 y=18 线色像素应只在两条外缘').toEqual([0, outSize - 1]);
    for (let x = 1; x < b; x++) {
      expect(isColor(pixelAt(ctx, x, 18), BORDER), `左边白边 (${x},18)`).toBe(true);
    }
    expect(isColor(pixelAt(ctx, b, 18), CONTENT), '左边内容边界完好').toBe(true);
    // 四边中点最外圈都有线色
    for (const [x, y] of [[18, 0], [0, 18], [outSize - 1, 18], [18, outSize - 1]] as Array<[number, number]>) {
      expect(isColor(pixelAt(ctx, x, y), LINE), `外缘 (${x},${y}) 应有线色`).toBe(true);
    }
  });

  it('角部连续：对角线上出现线色（线绕过圆角），画布角保持透明', () => {
    const ctx = ctxOf(makeSolid());
    expect(isTransparent(pixelAt(ctx, 0, 0)), '画布角 (0,0) 透明（白边圆角）').toBe(true);
    // 主对角线：环带在角部沿对角线位于距画布角 [b−rOuter/√2, b−rInner/√2] =
    // [1.6, 3.1]px 处，取 0~6px 窗口必有线色像素（实算 (2,2) 命中）。
    const hits = [0, 1, 2, 3, 4, 5, 6].filter((t) => isColor(pixelAt(ctx, t, t), LINE));
    expect(hits.length, `对角线线色像素 t=${hits}`).toBeGreaterThan(0);
    // 线色像素不得越过环带内缘（对角线上距角 5px 以内开始应是白边/内容）
    expect(isColor(pixelAt(ctx, 6, 6), BORDER), '对角线深处应为白边').toBe(true);
  });

  it('dash: null 与缺省等价（均实线）', () => {
    const a = ctxOf(makeSolid());
    const c = ctxOf(makeSolid(null));
    for (const [x, y] of [[18, 0], [0, 18], [35, 18], [18, 35], [2, 2]] as Array<[number, number]>) {
      expect(pixelAt(c, x, y), `dash:null (${x},${y})`).toEqual(pixelAt(a, x, y));
      expect(isColor(pixelAt(c, x, y), LINE), `dash:null 仍实线 (${x},${y})`).toBe(true);
    }
  });
});

describe('虚线（方向序取模跳印）', () => {
  // 圆盘 R=20 @ 40×40、b=10、线宽 4：环带半径 [8,12]，画布把 >10 的外半环
  // 裁掉 → 可见线为距内容 8~10px 的圈。dash {3,13} @ arc≈1.309 → 段 2 步 /
  // 空 10 步（周期 12）：盖印方向 {0,1,12,13,24,25,36,37}，轮廓上 4 划
  // （约 59°~64°）4 空（约 21°~36°）交替。
  const b = 10;
  const w = 4;
  const discR = 20;
  const center = b + discR; // 输出画布内圆心 (30, 30)
  const sampleRho = 9.95; // 距内容的采样距离：像素中心距 29.05~30.66，
  // 恒在掏空模最远 reach（中心距 ≤ 20+|(6,6)|=28.49）之外、外环 reach
  // （≥20+|(8,8)|=31.31）之内——采样环既不会被掏空也不会漏盖。
  const makeDash = (): HTMLCanvasElement =>
    dieCutWrapWithCutLine(discSrc(40), b, BORDER, {
      color: LINE,
      widthPx: w,
      dash: { segmentPx: 3, gapPx: 13 },
    });

  /** 沿轮廓每 2° 采样一点，返回"该点是否线色"。 */
  function sampleRing(canvas: HTMLCanvasElement): boolean[] {
    const ctx = ctxOf(canvas);
    const flags: boolean[] = [];
    const radius = discR + sampleRho;
    for (let k = 0; k < 180; k++) {
      const th = (Math.PI * 2 * k) / 180;
      const x = Math.min(2 * center - 1, Math.max(0, Math.round(center + radius * Math.cos(th))));
      const y = Math.min(2 * center - 1, Math.max(0, Math.round(center + radius * Math.sin(th))));
      flags.push(isColor(pixelAt(ctx, x, y), LINE));
    }
    return flags;
  }

  it('沿轮廓多点采样：有线色与无线色两类采样点并存（交替短划）', () => {
    const flags = sampleRing(makeDash());
    const lined = flags.filter(Boolean).length;
    expect(lined, `有线色采样数（应为约 4 划 ≈120 点）`).toBeGreaterThan(40);
    expect(flags.length - lined, `无线色采样数（应为约 4 空 ≈60 点）`).toBeGreaterThan(10);
  });

  it('同参数实线（dash 缺省）沿轮廓全部有线色', () => {
    const flags = sampleRing(
      dieCutWrapWithCutLine(discSrc(40), b, BORDER, { color: LINE, widthPx: w }),
    );
    const gaps = flags
      .map((f, i) => (f ? -1 : i))
      .filter((i) => i >= 0)
      .map((i) => Math.round((i * 360) / 180));
    expect(gaps, `实线不应出现无线色采样（缺失角度°：${gaps}）`).toEqual([]);
  });
});

describe('线宽带厚差异（widthPx=2 vs 4，扫描计数）', () => {
  // b=8：环带 [b−w/2, b+w/2] 的外半环被画布裁掉，可见线厚 = w/2
  // （w=2 → 1px；w=4 → 2px）。stub 无 AA，取整后计数确定。
  function countLineInColumn(widthPx: number): number {
    const ctx = ctxOf(
      dieCutWrapWithCutLine(squareSrc(20), 8, BORDER, { color: LINE, widthPx }),
    );
    let n = 0;
    for (let y = 0; y < 8; y++) if (isColor(pixelAt(ctx, 18, y), LINE)) n++;
    return n;
  }

  it('widthPx=2 → 可见线厚 1px；widthPx=4 → 2px，带厚差异可测', () => {
    const thin = countLineInColumn(2);
    const thick = countLineInColumn(4);
    expect(thin, 'widthPx=2 可见线厚（w/2=1px）').toBe(1);
    expect(thick, 'widthPx=4 可见线厚（w/2=2px）').toBe(2);
    expect(thick).toBeGreaterThan(thin);
  });
});
