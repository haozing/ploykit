/**
 * Node 环境的极简 DOM mock（导出冒烟测试专用基建；自 tmp/agent2_verify/mock-dom.ts
 * 移植扶正为正式测试件）。
 *
 * 必须在 import 应用模块（textures/renderer/preset/export）**之前** import 本文件：
 * ES module 静态 import 按语句序求值，把本文件放在测试文件第一条 import 即可保证
 * window/document/Image 先于应用模块顶层代码就位——textures/renderer 运行期需要
 * document.createElement('canvas') 与 new Image()，renderer 的壳图 onload 还会
 * window.dispatchEvent(new Event('resize'))。若应用模块先加载，任何运行期 DOM
 * 访问都会撞上 Node 缺失的全局。
 *
 * 光栅化 = 真实像素缓冲的软件实现（source-over 混合 / source-in 保形填色 /
 * clearRect / putImageData / drawImage 仿射最近邻采样），PNG 由 node zlib 编码
 * （filter=0）。足够验证：full.png IHDR 尺寸、贴纸 die-cut 奶油边（四角 alpha=0、
 * 边色/内容像素存在）、ZIP 字节可被 python zipfile 解出。**不是逐位渲染仿真**
 * （最近邻光栅与浏览器 AA 不逐位一致）——屏幕渲染回归由浏览器 E2E 把关。
 *
 * mock 约定：
 *  - new Image() 设 src 后微任务内 onload，naturalWidth/Height 缺省 64×64，
 *    像素为"无限纯色板"（drawImage 任意源矩形都采到同一不透明颜色，按 src
 *    哈希取色，便于区分资产）；
 *  - document.createElement('canvas') 返回 MockCanvas（toBlob/toDataURL 产
 *    真实 PNG 字节）。
 *
 * 【移植修正 2026-11-08】相对 tmp 原件的三处最小修正（让当前 export.ts/renderer/
 * diecut 全链路可跑，其余逐行保留）：
 *  1. 补 `putImageData`——export.ts 的 transparentizeShellBackdrop 走
 *     getImageData → 改 alpha → putImageData 回写，tmp 原件缺后者会静默丢改动；
 *  2. 合成口 `globalCompositeOperation` 直接纳管（tmp 原件内部叫 `gco`，而
 *     diecut.ts 写的是 `ctx.globalCompositeOperation = 'source-in'`——属性名
 *     对不上时 source-in 退化为 source-over，剪影保形填色失效）；
 *  3. 补 `window.dispatchEvent` 与缺省 `Event` 全局——renderer.ts 壳图 onload
 *     里 `window.dispatchEvent(new Event('resize'))`，Node 无前者会以未捕获
 *     异常炸掉微任务。
 */
/* eslint-disable @typescript-eslint/no-explicit-any */
import { deflateSync } from 'node:zlib';
import { crc32 } from '../../../src/editor/export-zip';

/* ==================== PNG 编码（mock canvas → bytes） ==================== */

const textEnc = new TextEncoder();

function pngChunk(type: string, data: Uint8Array): Uint8Array {
  const out = new Uint8Array(12 + data.length);
  const dv = new DataView(out.buffer);
  dv.setUint32(0, data.length);
  out.set(textEnc.encode(type), 4);
  out.set(data, 8);
  dv.setUint32(8 + data.length, crc32(out.subarray(4, 8 + data.length)));
  return out;
}

/** 8bit RGBA PNG（每行 filter=0） */
export function encodePng(w: number, h: number, rgba: Uint8ClampedArray): Uint8Array {
  const sig = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const ihdr = new Uint8Array(13);
  const dv = new DataView(ihdr.buffer);
  dv.setUint32(0, w);
  dv.setUint32(4, h);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // color type RGBA
  const stride = 1 + w * 4;
  const raw = new Uint8Array(h * stride);
  for (let y = 0; y < h; y++) {
    raw.set(rgba.subarray(y * w * 4, (y + 1) * w * 4), y * stride + 1); // 行首 filter=0
  }
  const idat = deflateSync(raw);
  return concatBytes([
    sig,
    pngChunk('IHDR', ihdr),
    pngChunk('IDAT', new Uint8Array(idat)),
    pngChunk('IEND', new Uint8Array(0)),
  ]);
}

function concatBytes(parts: readonly Uint8Array[]): Uint8Array {
  let n = 0;
  for (const p of parts) n += p.length;
  const out = new Uint8Array(n);
  let off = 0;
  for (const p of parts) {
    out.set(p, off);
    off += p.length;
  }
  return out;
}

/* ==================== MockCanvas / MockCtx ==================== */

type Mat = readonly [number, number, number, number, number, number]; // a b c d e f

function matMul(m: Mat, n: Mat): Mat {
  return [
    m[0] * n[0] + m[2] * n[1],
    m[1] * n[0] + m[3] * n[1],
    m[0] * n[2] + m[2] * n[3],
    m[1] * n[2] + m[3] * n[3],
    m[0] * n[4] + m[2] * n[5] + m[4],
    m[1] * n[4] + m[3] * n[5] + m[5],
  ];
}

interface Rgba {
  r: number;
  g: number;
  b: number;
  a: number;
}

function parseColor(s: unknown): Rgba {
  if (typeof s !== 'string') return { r: 128, g: 128, b: 128, a: 1 }; // 渐变对象等：示意灰
  const t = s.trim();
  if (t.startsWith('#')) {
    const hex = t.slice(1);
    if (hex.length === 3) {
      return {
        r: parseInt(hex[0]! + hex[0]!, 16),
        g: parseInt(hex[1]! + hex[1]!, 16),
        b: parseInt(hex[2]! + hex[2]!, 16),
        a: 1,
      };
    }
    return {
      r: parseInt(hex.slice(0, 2), 16),
      g: parseInt(hex.slice(2, 4), 16),
      b: parseInt(hex.slice(4, 6), 16),
      a: hex.length >= 8 ? parseInt(hex.slice(6, 8), 16) / 255 : 1,
    };
  }
  const m = /rgba?\(([^)]+)\)/.exec(t);
  if (m !== null) {
    const parts = m[1]!.split(',').map((x) => parseFloat(x.trim()));
    return { r: parts[0] ?? 0, g: parts[1] ?? 0, b: parts[2] ?? 0, a: parts[3] ?? 1 };
  }
  return { r: 0, g: 0, b: 0, a: 1 };
}

/** src 字符串 → 稳定的示意色（区分资产用） */
function colorFromSrc(src: string): Rgba {
  let hsh = 2166136261;
  for (let i = 0; i < src.length; i++) {
    hsh ^= src.charCodeAt(i);
    hsh = Math.imul(hsh, 16777619);
  }
  return { r: (hsh >>> 16) & 0xff, g: (hsh >>> 8) & 0xff, b: hsh & 0xff, a: 1 };
}

export class MockImage {
  width = 0;
  height = 0;
  decoding = 'async';
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  naturalWidth = 0;
  naturalHeight = 0;
  fill: Rgba = { r: 196, g: 130, b: 84, a: 1 };
  private _src = '';

  get src(): string {
    return this._src;
  }

  set src(v: string) {
    this._src = v;
    this.fill = colorFromSrc(v);
    queueMicrotask(() => {
      this.naturalWidth = this.width || 64;
      this.naturalHeight = this.height || 64;
      this.onload?.();
    });
  }

  /** decode() 预解码轨（2026-11-11 按需加载 audit §2.3 E）：textures.loadOneSprite
   *  优先 img.decode()——mock 里以微任务兑现（内存纯色板无真实解码）。调用方
   *  先设 src 再调 decode（微任务 FIFO 保证兑现时 natural 尺寸已就位）。 */
  decode(): Promise<void> {
    return new Promise((resolve) => {
      queueMicrotask(() => resolve());
    });
  }
}

export class MockBlob {
  constructor(private readonly bytes: Uint8Array) {}
  get size(): number {
    return this.bytes.length;
  }
  get type(): string {
    return 'image/png';
  }
  async arrayBuffer(): Promise<ArrayBuffer> {
    return this.bytes.slice().buffer;
  }
}

export class MockCtx {
  buf: Uint8ClampedArray;
  canvas: MockCanvas;
  private mat: Mat = [1, 0, 0, 1, 0, 0];
  private stack: { mat: Mat; gco: string; fill: unknown; stroke: unknown }[] = [];
  /** 与真实 canvas 同名（diecut.ts/renderer 直接赋值本属性；读取点在 fillRect） */
  globalCompositeOperation = 'source-over';
  fillStyle: unknown = '#000000';
  strokeStyle: unknown = '#000000';
  lineWidth = 1;
  globalAlpha = 1;
  font = '10px system-ui';
  textAlign = 'left';
  textBaseline = 'alphabetic';
  private path: { x: number; y: number }[] = [];

  constructor(canvas: MockCanvas) {
    this.canvas = canvas;
    this.buf = new Uint8ClampedArray(canvas.width * canvas.height * 4);
  }

  private ensureBuf(): void {
    const need = this.canvas.width * this.canvas.height * 4;
    if (this.buf.length !== need) this.buf = new Uint8ClampedArray(need);
  }

  /* --- 状态栈 --- */
  save(): void {
    this.stack.push({
      mat: this.mat,
      gco: this.globalCompositeOperation,
      fill: this.fillStyle,
      stroke: this.strokeStyle,
    });
  }
  restore(): void {
    const s = this.stack.pop();
    if (s !== undefined) {
      this.mat = s.mat;
      this.globalCompositeOperation = s.gco;
      this.fillStyle = s.fill;
      this.strokeStyle = s.stroke;
    }
  }
  setTransform(a: number, b: number, c: number, d: number, e: number, f: number): void {
    this.mat = [a, b, c, d, e, f];
  }
  transform(a: number, b: number, c: number, d: number, e: number, f: number): void {
    this.mat = matMul(this.mat, [a, b, c, d, e, f]);
  }
  translate(x: number, y: number): void {
    this.transform(1, 0, 0, 1, x, y);
  }
  scale(x: number, y: number): void {
    this.transform(x, 0, 0, y, 0, 0);
  }
  rotate(rad: number): void {
    const c = Math.cos(rad);
    const s = Math.sin(rad);
    this.transform(c, s, -s, c, 0, 0);
  }

  private invMap(px: number, py: number): { x: number; y: number } {
    const [a, b, c, d, e, f] = this.mat;
    const det = a * d - b * c;
    if (det === 0) return { x: NaN, y: NaN };
    const X = px - e;
    const Y = py - f;
    return { x: (d * X - c * Y) / det, y: (-b * X + a * Y) / det };
  }

  /* --- 位图操作 --- */
  clearRect(x: number, y: number, w: number, h: number): void {
    this.ensureBuf();
    this.rasterRect(x, y, w, h, (i) => {
      this.buf[i] = 0;
      this.buf[i + 1] = 0;
      this.buf[i + 2] = 0;
      this.buf[i + 3] = 0;
    });
  }

  fillRect(x: number, y: number, w: number, h: number): void {
    this.ensureBuf();
    const col = parseColor(this.fillStyle);
    this.rasterRect(x, y, w, h, (i) => {
      const dstA = this.buf[i + 3]! / 255;
      const srcA = col.a * this.globalAlpha;
      if (this.globalCompositeOperation === 'source-in') {
        // 保形填色：结果 = 填充色 × 既有 alpha（dieCutWrap 剪影依赖此语义）
        this.buf[i] = col.r;
        this.buf[i + 1] = col.g;
        this.buf[i + 2] = col.b;
        this.buf[i + 3] = Math.round(dstA * srcA * 255);
        return;
      }
      // source-over 混合
      const outA = srcA + dstA * (1 - srcA);
      if (outA <= 0) {
        this.buf[i + 3] = 0;
        return;
      }
      for (let k = 0; k < 3; k++) {
        const src = [col.r, col.g, col.b][k]!;
        const dst = this.buf[i + k]!;
        this.buf[i + k] = Math.round((src * srcA + dst * dstA * (1 - srcA)) / outA);
      }
      this.buf[i + 3] = Math.round(outA * 255);
    });
  }

  strokeRect(): void {
    /* 示意：不描边（测试不依赖描边像素） */
  }

  drawImage(src: unknown, ...rest: number[]): void {
    this.ensureBuf();
    const a0 = rest[0]!;
    const a1 = rest[1]!;
    let sx = 0;
    let sy = 0;
    let sw = 0;
    let sh = 0;
    let dx = 0;
    let dy = 0;
    let dw = 0;
    let dh = 0;
    // 源矩形补全（2026-11-13）：2 参/4 参形式的画布语义是"取**全源**缩放到
    // 目标矩形"——此前 sx/sy/sw/sh 恒 0，采样坍缩到源 (0,0) 一个像素：源 (0,0)
    // 不透明时整块目标被刷成单色、透明时整次调用静默无效。旧导出走
    // restampCutLine 的全 9 参盖印绕开此坑；透明留白改版退役该兜底后，mock
    // 必须如实补全源矩形（dieCutWrap 盖印 / dieCutWrapWithCutLine 线层合成
    // 都依赖 2/4 参 canvas→canvas 逐像素采样）。
    const srcW = (src as MockCanvas | MockImage).width || (src as MockImage).naturalWidth || 0;
    const srcH = (src as MockCanvas | MockImage).height || (src as MockImage).naturalHeight || 0;
    if (rest.length === 2) {
      dx = a0;
      dy = a1;
      dw = srcW;
      dh = srcH;
      sx = 0;
      sy = 0;
      sw = srcW;
      sh = srcH;
    } else if (rest.length === 4) {
      dx = a0;
      dy = a1;
      dw = rest[2]!;
      dh = rest[3]!;
      sx = 0;
      sy = 0;
      sw = srcW;
      sh = srcH;
    } else {
      sx = a0;
      sy = a1;
      sw = rest[2]!;
      sh = rest[3]!;
      dx = rest[4]!;
      dy = rest[5]!;
      dw = rest[6]!;
      dh = rest[7]!;
    }
    if (!(dw > 0) || !(dh > 0)) return;
    const isSolid = src instanceof MockImage;
    const sCanvas = src instanceof MockCanvas ? src : null;
    const sCtx = sCanvas !== null ? (sCanvas.getContext('2d') as MockCtx | null) : null;
    // 变换后 dest 四角 bbox（仿射下精确）
    const corners = [
      [dx, dy],
      [dx + dw, dy],
      [dx + dw, dy + dh],
      [dx, dy + dh],
    ].map(([px, py]) => {
      const m = this.mat;
      return [m[0] * px! + m[2] * py! + m[4], m[1] * px! + m[3] * py! + m[5]];
    });
    const minX = Math.max(0, Math.floor(Math.min(...corners.map((c) => c[0]!))));
    const maxX = Math.min(this.canvas.width - 1, Math.ceil(Math.max(...corners.map((c) => c[0]!))));
    const minY = Math.max(0, Math.floor(Math.min(...corners.map((c) => c[1]!))));
    const maxY = Math.min(this.canvas.height - 1, Math.ceil(Math.max(...corners.map((c) => c[1]!))));
    for (let py = minY; py <= maxY; py++) {
      for (let px = minX; px <= maxX; px++) {
        const q = this.invMap(px + 0.5, py + 0.5); // 设计坐标
        const u = (q.x - dx) / dw;
        const v = (q.y - dy) / dh;
        if (u < 0 || u >= 1 || v < 0 || v >= 1) continue;
        let sr: number;
        let sg: number;
        let sb: number;
        let sa: number;
        if (isSolid) {
          const f = (src as MockImage).fill;
          sr = f.r;
          sg = f.g;
          sb = f.b;
          sa = f.a;
        } else if (sCtx !== null) {
          const ix = Math.min(sCanvas!.width - 1, Math.max(0, Math.floor(sx + u * sw)));
          const iy = Math.min(sCanvas!.height - 1, Math.max(0, Math.floor(sy + v * sh)));
          const si = (iy * sCanvas!.width + ix) * 4;
          const sbuf = sCtx.buf;
          sr = sbuf[si] ?? 0;
          sg = sbuf[si + 1] ?? 0;
          sb = sbuf[si + 2] ?? 0;
          sa = (sbuf[si + 3] ?? 0) / 255;
        } else {
          continue;
        }
        const i = (py * this.canvas.width + px) * 4;
        const dstA = this.buf[i + 3]! / 255;
        const srcA = sa * this.globalAlpha;
        // 合成口：diecut.ts 的线层掏空（destination-out 的 canvas→canvas
        // drawImage）依赖此分支——2026-11-13 起导出贴纸留白透明，不再有
        // restampCutLine 的 source-over 兜底，mock 必须真实支持掏空。
        if (this.globalCompositeOperation === 'destination-out') {
          const outA = dstA * (1 - srcA);
          this.buf[i + 3] = Math.round(outA * 255);
          continue;
        }
        const outA = srcA + dstA * (1 - srcA);
        if (outA <= 0) continue;
        for (let k = 0; k < 3; k++) {
          const s = [sr, sg, sb][k]!;
          const d = this.buf[i + k]!;
          this.buf[i + k] = Math.round((s * srcA + d * dstA * (1 - srcA)) / outA);
        }
        this.buf[i + 3] = Math.round(outA * 255);
      }
    }
  }

  /** 变换下光栅化一个设计坐标矩形（callback 对每个命中像素执行；null 回调=清零） */
  private rasterRect(
    x: number,
    y: number,
    w: number,
    h: number,
    pixel: (i: number) => void,
  ): void {
    const m = this.mat;
    const corners: Array<[number, number]> = [
      [x, y],
      [x + w, y],
      [x + w, y + h],
      [x, y + h],
    ].map(([px, py]) => [m[0] * px! + m[2] * py! + m[4], m[1] * px! + m[3] * py! + m[5]]);
    const minX = Math.max(0, Math.floor(Math.min(...corners.map((c) => c[0]!))));
    const maxX = Math.min(this.canvas.width - 1, Math.ceil(Math.max(...corners.map((c) => c[0]!))));
    const minY = Math.max(0, Math.floor(Math.min(...corners.map((c) => c[1]!))));
    const maxY = Math.min(this.canvas.height - 1, Math.ceil(Math.max(...corners.map((c) => c[1]!))));
    for (let py = minY; py <= maxY; py++) {
      for (let px = minX; px <= maxX; px++) {
        const i = (py * this.canvas.width + px) * 4;
        pixel(i);
      }
    }
  }

  getImageData(x: number, y: number, w: number, h: number): { width: number; height: number; data: Uint8ClampedArray } {
    this.ensureBuf();
    const out = new Uint8ClampedArray(w * h * 4);
    for (let row = 0; row < h; row++) {
      for (let col = 0; col < w; col++) {
        const sx = x + col;
        const sy = y + row;
        if (sx < 0 || sy < 0 || sx >= this.canvas.width || sy >= this.canvas.height) continue;
        const si = (sy * this.canvas.width + sx) * 4;
        const di = (row * w + col) * 4;
        out[di] = this.buf[si]!;
        out[di + 1] = this.buf[si + 1]!;
        out[di + 2] = this.buf[si + 2]!;
        out[di + 3] = this.buf[si + 3]!;
      }
    }
    return { width: w, height: h, data: out };
  }

  /** 【移植修正】getImageData 的回写伴侣（transparentizeShellBackdrop 改 alpha
   *  后回写画布）；逐像素拷贝、目标越界部分裁掉——与规范 putImageData 语义一致
   *  （不做混合，data 原样落位）。 */
  putImageData(img: { width: number; height: number; data: Uint8ClampedArray }, dx: number, dy: number): void {
    this.ensureBuf();
    for (let row = 0; row < img.height; row++) {
      for (let col = 0; col < img.width; col++) {
        const tx = dx + col;
        const ty = dy + row;
        if (tx < 0 || ty < 0 || tx >= this.canvas.width || ty >= this.canvas.height) continue;
        const si = (row * img.width + col) * 4;
        const di = (ty * this.canvas.width + tx) * 4;
        this.buf[di] = img.data[si]!;
        this.buf[di + 1] = img.data[si + 1]!;
        this.buf[di + 2] = img.data[si + 2]!;
        this.buf[di + 3] = img.data[si + 3]!;
      }
    }
  }

  /* --- 路径（示意：fill=包围盒填充 / stroke=no-op——测试不依赖路径像素） --- */
  beginPath(): void {
    this.path = [];
  }
  moveTo(x: number, y: number): void {
    this.path.push({ x, y });
  }
  lineTo(x: number, y: number): void {
    this.path.push({ x, y });
  }
  bezierCurveTo(x1: number, y1: number, x2: number, y2: number, x: number, y: number): void {
    this.path.push({ x: x1, y: y1 }, { x: x2, y: y2 }, { x, y });
  }
  quadraticCurveTo(x1: number, y1: number, x: number, y: number): void {
    this.path.push({ x: x1, y: y1 }, { x, y });
  }
  arc(x: number, y: number): void {
    this.path.push({ x, y });
  }
  ellipse(x: number, y: number): void {
    this.path.push({ x, y });
  }
  roundRect(x: number, y: number, w: number, h: number): void {
    this.path.push({ x, y }, { x: x + w, y: y + h });
  }
  rect(x: number, y: number, w: number, h: number): void {
    this.path.push({ x, y }, { x: x + w, y: y + h });
  }
  closePath(): void {}
  clip(): void {}
  fill(): void {
    // 包围盒近似填充（source-over）——仅示意
    if (this.path.length === 0) return;
    const xs = this.path.map((p) => p.x);
    const ys = this.path.map((p) => p.y);
    const minX = Math.min(...xs);
    const minY = Math.min(...ys);
    this.fillRect(minX, minY, Math.max(...xs) - minX, Math.max(...ys) - minY);
  }
  stroke(): void {}
  fillText(): void {}
  measureText(): { width: number } {
    return { width: 0 };
  }
  setLineDash(): void {}
  createLinearGradient(): { addColorStop(): void } {
    return { addColorStop(): void {} };
  }
  createRadialGradient(): { addColorStop(): void } {
    return { addColorStop(): void {} };
  }
}

export class MockCanvas {
  width = 300;
  height = 150;
  private ctx: MockCtx | null = null;

  getContext(type: string): MockCtx | null {
    if (type !== '2d') return null;
    if (this.ctx === null) this.ctx = new MockCtx(this);
    this.ctx.ensureBuf();
    return this.ctx;
  }

  toBlob(cb: (b: MockBlob | null) => void): void {
    const ctx = this.getContext('2d')!;
    const png = encodePng(this.width, this.height, ctx.buf);
    queueMicrotask(() => cb(new MockBlob(png)));
  }

  toDataURL(): string {
    const ctx = this.getContext('2d')!;
    return `data:image/png;base64,${Buffer.from(encodePng(this.width, this.height, ctx.buf)).toString('base64')}`;
  }
}

/* ==================== 全局安装 ==================== */

const g = globalThis as any;
if (typeof g.window === 'undefined' || g.__lsMockDom !== true) {
  g.window = globalThis;
  g.document = {
    createElement(tag: string): unknown {
      if (tag === 'canvas') return new MockCanvas();
      if (tag === 'img') return new MockImage();
      return { style: {}, appendChild(): void {}, remove(): void {} };
    },
    body: { appendChild(): void {}, removeChild(): void {} },
  };
  g.Image = MockImage;
  g.HTMLCanvasElement = MockCanvas;
  g.HTMLImageElement = MockImage;
  /* 【移植修正】renderer.ts 壳图 onload 会 window.dispatchEvent(new Event('resize'))：
   *  Node 无 dispatchEvent（微任务里 TypeError = 未捕获异常炸测试），Event 在旧
   *  Node 也可能缺——各补一个 no-op/极简版（只求不炸，resize 在 mock 里本无消费者）。 */
  if (typeof g.dispatchEvent !== 'function') {
    g.dispatchEvent = (): boolean => true;
  }
  if (typeof g.Event === 'undefined') {
    g.Event = class MockEvent {
      type: string;
      constructor(type: string) {
        this.type = type;
      }
    };
  }
  g.__lsMockDom = true;
}
