/**
 * 测试助手：自包含最小软件光栅 Canvas 2D stub（node 环境 vitest 可用，零依赖）。
 *
 * 只覆盖 src/diecut.ts 实际用到的 API 面：
 *   document.createElement('canvas') / canvas.width / canvas.height /
 *   canvas.getContext('2d') / ctx.fillStyle / ctx.globalCompositeOperation /
 *   ctx.fillRect / ctx.drawImage（3 参与 5 参形式）；
 * 另附测试读像素用的 getImageData 与备用的 clearRect / putImageData。
 *
 * 合成模型：非预乘 RGBA 字节缓冲，逐像素浮点 Porter–Duff 合成后取整
 * （source-over / source-in / destination-out / dst-over 四算子）——source-over
 * 合成像素级正确。drawImage 为最近邻光栅（无抗锯齿）：目标坐标四舍五入到
 * 整数网格后逐像素最近采样。因此测试断言纪律是"颜色类别 / 带内计数"，不与
 * 浏览器 AA 结果逐位对照（docs/11 §5 同款纪律）。
 *
 * 用法：测试文件顶部 installMiniCanvas()（挂载 globalThis.document）；或用
 * createCanvas(w, h) 手工建画布。本文件自包含，不依赖任何其他测试助手。
 */

type RGBA = readonly [number, number, number, number];

/** 本 stub 支持的合成算子（diecut.ts 用 source-in / destination-out，其余是
 * source-over 家族最小闭环）。未列出的算子直接抛错——宁可响断也不静默错合成。 */
const SUPPORTED_COMPOSITE_OPS: ReadonlySet<string> = new Set([
  'source-over',
  'source-in',
  'destination-out',
  'dst-over',
]);

function parseRgbChannel(part: string): number {
  const v = part.endsWith('%') ? (Number.parseFloat(part) / 100) * 255 : Number.parseFloat(part);
  if (!Number.isFinite(v)) {
    throw new Error(`mini-canvas: 颜色通道不可解析 "${part}"`);
  }
  return Math.max(0, Math.min(255, Math.round(v)));
}

function parseAlphaChannel(part: string): number {
  const v = part.endsWith('%') ? Number.parseFloat(part) / 100 : Number.parseFloat(part);
  if (!Number.isFinite(v)) {
    throw new Error(`mini-canvas: 颜色 alpha 不可解析 "${part}"`);
  }
  return Math.max(0, Math.min(255, Math.round(v * 255)));
}

/** 解析 CSS 颜色子集：#rgb / #rgba / #rrggbb / #rrggbbaa / rgb() / rgba() /
 * transparent。其余写法（命名色等）抛错，保持最小面与确定性。 */
function parseColor(input: string): RGBA {
  const s = String(input).trim().toLowerCase();
  if (s === 'transparent') return [0, 0, 0, 0];
  if (s.startsWith('#')) {
    const hex = s.slice(1);
    if (hex.length === 3 || hex.length === 4) {
      const ch = hex.split('').map((c) => parseInt(c + c, 16));
      if (ch.every((v) => Number.isFinite(v))) {
        return [ch[0]!, ch[1]!, ch[2]!, hex.length === 4 ? ch[3]! : 255];
      }
    } else if (hex.length === 6 || hex.length === 8) {
      const r = parseInt(hex.slice(0, 2), 16);
      const g = parseInt(hex.slice(2, 4), 16);
      const b = parseInt(hex.slice(4, 6), 16);
      const a = hex.length === 8 ? parseInt(hex.slice(6, 8), 16) : 255;
      if ([r, g, b, a].every((v) => Number.isFinite(v))) return [r, g, b, a];
    }
  } else {
    const m = s.match(/^rgba?\(([^)]*)\)$/);
    if (m !== null) {
      const parts = m[1]!
        .trim()
        .split(/[\s,]+/)
        .filter((p) => p.length > 0);
      if (parts.length === 3 || parts.length === 4) {
        const a = parts.length === 4 ? parseAlphaChannel(parts[3]!) : 255;
        return [
          parseRgbChannel(parts[0]!),
          parseRgbChannel(parts[1]!),
          parseRgbChannel(parts[2]!),
          a,
        ];
      }
    }
  }
  throw new Error(
    `mini-canvas: 无法解析颜色 "${input}"（支持 #rgb/#rgba/#rrggbb/#rrggbbaa/rgb()/rgba()/transparent）`,
  );
}

/** 对 dst 缓冲 di 处像素做一次 op 合成（src 为非预乘 RGBA 字节）。结果取整
 * 写回；Uint8ClampedArray 自带 0–255 钳制。αo=0 时写透明黑（与预乘存储的
 * 真实 canvas 行为一致）。 */
function compositePixel(
  dst: Uint8ClampedArray,
  di: number,
  sr: number,
  sg: number,
  sb: number,
  sa: number,
  op: string,
): void {
  const as = sa / 255;
  const dr = dst[di]!;
  const dg = dst[di + 1]!;
  const db = dst[di + 2]!;
  const ad = dst[di + 3]! / 255;
  let ro = 0;
  let go = 0;
  let bo = 0;
  let ao = 0;
  switch (op) {
    case 'source-over': {
      ao = as + ad * (1 - as);
      if (ao > 0) {
        ro = (sr * as + dr * ad * (1 - as)) / ao;
        go = (sg * as + dg * ad * (1 - as)) / ao;
        bo = (sb * as + db * ad * (1 - as)) / ao;
      }
      break;
    }
    case 'source-in': {
      // out = src × αd：颜色取源色，alpha 相乘
      ao = as * ad;
      if (ao > 0) {
        ro = sr;
        go = sg;
        bo = sb;
      }
      break;
    }
    case 'destination-out': {
      // out = dst × (1 − αs)：颜色保持目标色
      ao = ad * (1 - as);
      if (ao > 0) {
        ro = dr;
        go = dg;
        bo = db;
      }
      break;
    }
    case 'dst-over': {
      ao = ad + as * (1 - ad);
      if (ao > 0) {
        ro = (dr * ad + sr * as * (1 - ad)) / ao;
        go = (dg * ad + sg * as * (1 - ad)) / ao;
        bo = (db * ad + sb * as * (1 - ad)) / ao;
      }
      break;
    }
  }
  dst[di] = Math.round(ro);
  dst[di + 1] = Math.round(go);
  dst[di + 2] = Math.round(bo);
  dst[di + 3] = Math.round(ao * 255);
}

class MiniImageData {
  readonly data: Uint8ClampedArray;
  readonly width: number;
  readonly height: number;

  constructor(data: Uint8ClampedArray, width: number, height: number) {
    this.data = data;
    this.width = width;
    this.height = height;
  }
}

class MiniContext2D {
  private readonly canvasRef: MiniCanvas;
  private fillStyleRaw = '#000000';
  private gco = 'source-over';

  constructor(canvas: MiniCanvas) {
    this.canvasRef = canvas;
  }

  get canvas(): MiniCanvas {
    return this.canvasRef;
  }

  get fillStyle(): string {
    return this.fillStyleRaw;
  }

  set fillStyle(value: string) {
    parseColor(value); // 先验证，坏值抛错不静默
    this.fillStyleRaw = String(value);
  }

  get globalCompositeOperation(): string {
    return this.gco;
  }

  set globalCompositeOperation(value: string) {
    if (!SUPPORTED_COMPOSITE_OPS.has(value)) {
      throw new Error(
        `mini-canvas: 不支持的 globalCompositeOperation "${value}"（支持：${[
          ...SUPPORTED_COMPOSITE_OPS,
        ].join(', ')}）`,
      );
    }
    this.gco = value;
  }

  clearRect(x: number, y: number, w: number, h: number): void {
    this.forEachPixel(x, y, w, h, (dst, di) => {
      dst[di] = 0;
      dst[di + 1] = 0;
      dst[di + 2] = 0;
      dst[di + 3] = 0;
    });
  }

  fillRect(x: number, y: number, w: number, h: number): void {
    const [sr, sg, sb, sa] = parseColor(this.fillStyleRaw);
    const op = this.gco;
    this.forEachPixel(x, y, w, h, (dst, di) => compositePixel(dst, di, sr, sg, sb, sa, op));
  }

  /** 最近邻光栅：目标坐标四舍五入到整数网格，逐像素按缩放比最近采样源像素。 */
  drawImage(image: MiniCanvas, dx: number, dy: number, dw?: number, dh?: number): void {
    const sw = image.width;
    const sh = image.height;
    const dstW = dw === undefined ? sw : Math.round(dw);
    const dstH = dh === undefined ? sh : Math.round(dh);
    if (dstW <= 0 || dstH <= 0 || sw === 0 || sh === 0) return;
    const dxi = Math.round(dx);
    const dyi = Math.round(dy);
    const op = this.gco;
    const src = image.pixels;
    const dst = this.canvasRef.pixels;
    const cw = this.canvasRef.width;
    const ch = this.canvasRef.height;
    const x0 = Math.max(0, dxi);
    const y0 = Math.max(0, dyi);
    const x1 = Math.min(cw, dxi + dstW);
    const y1 = Math.min(ch, dyi + dstH);
    for (let y = y0; y < y1; y++) {
      const sy = Math.min(sh - 1, Math.max(0, Math.floor(((y - dyi) * sh) / dstH)));
      for (let x = x0; x < x1; x++) {
        const sx = Math.min(sw - 1, Math.max(0, Math.floor(((x - dxi) * sw) / dstW)));
        const si = (sy * sw + sx) * 4;
        compositePixel(
          dst,
          (y * cw + x) * 4,
          src[si]!,
          src[si + 1]!,
          src[si + 2]!,
          src[si + 3]!,
          op,
        );
      }
    }
  }

  /** 画布外区域按规范补透明黑；不做合成（raw 语义）。 */
  getImageData(sx: number, sy: number, sw: number, sh: number): MiniImageData {
    const w = Math.max(0, Math.round(sw));
    const h = Math.max(0, Math.round(sh));
    const out = new Uint8ClampedArray(w * h * 4);
    const src = this.canvasRef.pixels;
    const cw = this.canvasRef.width;
    const ch = this.canvasRef.height;
    for (let j = 0; j < h; j++) {
      const py = sy + j;
      if (py < 0 || py >= ch) continue;
      for (let i = 0; i < w; i++) {
        const px = sx + i;
        if (px < 0 || px >= cw) continue;
        const si = (py * cw + px) * 4;
        const di = (j * w + i) * 4;
        out[di] = src[si]!;
        out[di + 1] = src[si + 1]!;
        out[di + 2] = src[si + 2]!;
        out[di + 3] = src[si + 3]!;
      }
    }
    return new MiniImageData(out, w, h);
  }

  putImageData(image: MiniImageData, dx: number, dy: number): void {
    const src = image.data;
    const dst = this.canvasRef.pixels;
    const cw = this.canvasRef.width;
    const ch = this.canvasRef.height;
    for (let j = 0; j < image.height; j++) {
      const py = dy + j;
      if (py < 0 || py >= ch) continue;
      for (let i = 0; i < image.width; i++) {
        const px = dx + i;
        if (px < 0 || px >= cw) continue;
        const si = (j * image.width + i) * 4;
        const di = (py * cw + px) * 4;
        dst[di] = src[si]!;
        dst[di + 1] = src[si + 1]!;
        dst[di + 2] = src[si + 2]!;
        dst[di + 3] = src[si + 3]!;
      }
    }
  }

  /** 重设位图尺寸时由 MiniCanvas 调用：上下文状态一并复位（真实 canvas 语义）。 */
  resetState(): void {
    this.fillStyleRaw = '#000000';
    this.gco = 'source-over';
  }

  private forEachPixel(
    x: number,
    y: number,
    w: number,
    h: number,
    fn: (dst: Uint8ClampedArray, di: number) => void,
  ): void {
    const x0 = Math.round(x);
    const y0 = Math.round(y);
    const x1 = Math.round(x + w);
    const y1 = Math.round(y + h);
    const dst = this.canvasRef.pixels;
    const cw = this.canvasRef.width;
    const ch = this.canvasRef.height;
    for (let py = Math.max(0, y0); py < Math.min(ch, y1); py++) {
      for (let px = Math.max(0, x0); px < Math.min(cw, x1); px++) {
        fn(dst, (py * cw + px) * 4);
      }
    }
  }
}

class MiniCanvas {
  private buf: Uint8ClampedArray;
  private ctxObj: MiniContext2D | null = null;
  private w: number;
  private h: number;

  constructor(w: number, h: number) {
    this.w = Math.max(0, Math.floor(Number(w) || 0));
    this.h = Math.max(0, Math.floor(Number(h) || 0));
    this.buf = new Uint8ClampedArray(this.w * this.h * 4);
  }

  get width(): number {
    return this.w;
  }

  set width(value: number) {
    this.w = Math.max(0, Math.floor(Number(value) || 0));
    this.resetBitmap();
  }

  get height(): number {
    return this.h;
  }

  set height(value: number) {
    this.h = Math.max(0, Math.floor(Number(value) || 0));
    this.resetBitmap();
  }

  /** 仅供本文件的 Context 读写像素缓冲（非 canvas 标准 API）。 */
  get pixels(): Uint8ClampedArray {
    return this.buf;
  }

  getContext(type: string): MiniContext2D | null {
    if (type !== '2d') return null;
    if (this.ctxObj === null) this.ctxObj = new MiniContext2D(this);
    return this.ctxObj;
  }

  /** 重设尺寸即重置位图与上下文状态（与真实 canvas 语义一致）。 */
  private resetBitmap(): void {
    this.buf = new Uint8ClampedArray(this.w * this.h * 4);
    this.ctxObj?.resetState();
  }
}

export function createCanvas(w: number, h: number): HTMLCanvasElement {
  return new MiniCanvas(w, h) as unknown as HTMLCanvasElement;
}

/** 把 mini-canvas 挂到 globalThis.document，使 src/diecut.ts 的
 * document.createElement('canvas') 在 node/vitest 下可用。可重复调用。 */
export function installMiniCanvas(): void {
  const g = globalThis as { document?: unknown };
  g.document = {
    createElement(tag: string): HTMLCanvasElement {
      if (String(tag).toLowerCase() === 'canvas') return createCanvas(300, 150);
      throw new Error(`mini-canvas: 仅支持 createElement('canvas')，收到 "${tag}"`);
    },
  };
}
