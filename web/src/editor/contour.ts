/**
 * alpha 轮廓矢量化纯模块 —— 工厂 CutContour 矢量刀线的地基（docs/11 §7 P2 后半前置）。
 *
 * 职责：RGBA 位图（只读 alpha）→ 全部闭合轮廓（外轮廓 + 内孔）的折线提取、
 * RDP 简化、SVG path 'd' 串化。零依赖、零 DOM：不 import 任何编辑器模块、
 * 不触 document/canvas，输入是 ImageData 形状的纯数据（node 测试可直接构造），
 * 集成方（CutContour）负责把输出换算到毫米/页面坐标。
 *
 * ── 坐标语义（集成方必读）──
 * 采用「裂缝边界跟踪」（crack following，marching squares 的等效边界跟踪变体）：
 * 前景按像素二值化，轮廓沿前景像素与背景像素的公共边（裂缝）行走，顶点全部
 * 落在**像素角点**上——整数坐标，范围 0..width / 0..height，y 向下（与
 * ImageData 同向）。因此：
 *   - 全不透明的 w×h 位图 → 外轮廓恰为 (0,0)→(w,0)→(w,h)→(0,h)；
 *   - px→毫米换算留给集成层（mm = px / dpi × 25.4），本模块不做单位假设。
 * （弃选 marching squares 角点均值方案：其 0.5 像素偏心与插值浮点会污染直边
 *   刀线；裂缝法输出天然落在整数角点，直边零抖动、天然不超界。）
 *
 * ── 绕向约定（集成方必读）──
 * 追踪始终保持「前景在行进方向右手侧」（屏幕坐标系，y 向下）。由此：
 *   - 外轮廓：鞋带面积 > 0（屏幕上顺时针）；
 *   - 内孔：鞋带面积 < 0（屏幕上逆时针），与外轮廓恒反相；
 *   - 集成方用鞋带面积符号即可判定 filled/hole，勿依赖轮廓输出顺序；
 *   - 若集成方把 y 翻成数学坐标系（y 向上），两种符号互换。
 *
 * ── 连通性 / 对角二义 ──
 * 前景按 8 连通、背景按 4 连通解释：角点处四条裂缝都是边界时（棋盘格二义），
 * 固定取「左转」——对角相接的两块前景连成一个连通域，其边界是一条在角点
 * 自接触（pinch）的闭合折线。选 8 连通是防裂缝：阈值化产生的对角前景链
 * （细斜线、45° 边）在 4 连通下会碎成大量互不相连的小回路（刀线断成数段），
 * 8 连通下仍是一条连续折线。代价是仅对角相触的两块前景共享一条 pinch 轮廓
 * ——对贴纸刀线（单一贴纸形状）这正是正确语义。
 *
 * ── 其他契约 ──
 *   - 每条轮廓首尾点相同（显式闭合标记）；输出顺序为扫描序（通常外轮廓在
 *     前，但这是实现细节不是契约——以外/孔判定请用面积符号）。
 *   - threshold：alpha ≥ threshold 记前景（默认 128）；抗锯齿灰边只由该阈值
 *     一刀切，不做双边矫正（规格如此）。
 *   - simplifyEpsilon：环形 RDP 简化容差（像素），默认 0 = **不简化**（规格：
 *     简化显式调 simplifyPolyline，或给 traceAlphaContours 传 simplifyEpsilon > 0；
 *     simplifyPolyline 自身 epsilon = 0 表示只吸收共线点）。
 *   - 性能：二值化 + 建边 + 追踪全流程 O(像素数)，600×600 量级贴纸无压力，
 *     未做优化工程。
 */

/** RGBA 位图（ImageData 形状）：data 为 RGBA 交错四元组，本模块只读每像素
 * 第 4 字节（alpha）。传普通 {width,height,data} 纯对象即可。 */
export interface MaskLike {
  width: number;
  height: number;
  data: ArrayLike<number>;
}

/** 像素角点坐标系（y 向下）中的点。trace 输出全为整数角点；简化后可带小数。 */
export interface Point {
  x: number;
  y: number;
}

export interface TraceOptions {
  /** alpha ≥ threshold 记前景（0..255），默认 128。 */
  threshold?: number;
  /** 环形 RDP 简化容差（像素）。默认 0 = 不简化；> 0 时等价于对每条输出
   * 轮廓调 simplifyPolyline（保持「首尾点相同」闭合契约）。 */
  simplifyEpsilon?: number;
}

const DEFAULT_THRESHOLD = 128;
const DEFAULT_SIMPLIFY_EPSILON = 0;

/* 方向编码（顺时针序）：E=0 S=1 W=2 N=3。屏幕系（y 向下）下面朝 d 行进时
 * 左手侧 = (d+3)&3 —— 对角二义角点取左转即前景 8 连通（见模块头注释）。 */
const DX = [1, 0, -1, 0];
const DY = [0, 1, 0, -1];

/** 4 位方向掩码 → 最低设置位的方向号（调用方保证掩码非 0）。 */
function firstDir(m: number): number {
  if ((m & 1) !== 0) return 0;
  if ((m & 2) !== 0) return 1;
  if ((m & 4) !== 0) return 2;
  return 3;
}

/** Uint8Array 读取兜底：把 noUncheckedIndexedAccess 的 |undefined 显式收敛为 0。 */
function u8(a: Uint8Array, i: number): number {
  return a[i] ?? 0;
}

/**
 * 提取全部闭合轮廓：外轮廓 + 内孔，每个前景连通域一条闭合折线。
 * 输出契约：首尾点相同（显式闭合）；外轮廓鞋带面积为正（屏幕顺时针）、
 * 内孔为负（屏幕逆时针）；顶点为整数像素角点（见模块头注释）。
 * 默认不做任何简化（simplifyEpsilon 缺省 0），返回原始裂缝折线——
 * 直边上每像素一个共线点；要瘦身请显式传 simplifyEpsilon > 0 或对输出
 * 逐条调 simplifyPolyline。
 */
export function traceAlphaContours(mask: MaskLike, opts?: TraceOptions): Point[][] {
  const w = mask.width;
  const h = mask.height;
  if (!(w > 0) || !(h > 0)) return []; // 空/退化掩码：无轮廓
  const threshold = opts?.threshold ?? DEFAULT_THRESHOLD;
  const epsilon = Math.max(0, opts?.simplifyEpsilon ?? DEFAULT_SIMPLIFY_EPSILON);

  /* 1) 二值化：alpha ≥ threshold 记前景；越界读按 0（画布外恒为背景）。 */
  const fg = new Uint8Array(w * h);
  for (let y = 0; y < h; y++) {
    const row = y * w;
    for (let x = 0; x < w; x++) {
      const a = mask.data[(row + x) * 4 + 3];
      if (a !== undefined && a >= threshold) fg[row + x] = 1;
    }
  }

  /* 2) 有向出边表：节点 = 像素角点 (0..w)×(0..h)，每条前景/背景裂缝按
   *    「前景在右手侧」定向为一条有向边，记入其起点角点的 4 位方向掩码。
   *    横裂缝（上像素 (x,y-1) / 下像素 (x,y) 之间，y ∈ 0..h）：
   *      下前景上背景 → 向东走（右手 = 南 = 前景）；反之为西。
   *    竖裂缝（西像素 (x-1,y) / 东像素 (x,y) 之间，x ∈ 0..w）：
   *      西前景东背景 → 向南走（右手 = 西 = 前景）；反之为北。 */
  const stride = w + 1;
  const out = new Uint8Array(stride * (h + 1));
  for (let y = 0; y <= h; y++) {
    for (let x = 0; x < w; x++) {
      const north = y > 0 && u8(fg, (y - 1) * w + x) === 1;
      const south = y < h && u8(fg, y * w + x) === 1;
      if (south && !north) out[y * stride + x] = u8(out, y * stride + x) | 1; // E，起点 (x,y)
      else if (north && !south) out[y * stride + x + 1] = u8(out, y * stride + x + 1) | 4; // W，起点 (x+1,y)
    }
  }
  for (let y = 0; y < h; y++) {
    for (let x = 0; x <= w; x++) {
      const west = x > 0 && u8(fg, y * w + x - 1) === 1;
      const east = x < w && u8(fg, y * w + x) === 1;
      if (west && !east) out[y * stride + x] = u8(out, y * stride + x) | 2; // S，起点 (x,y)
      else if (east && !west) out[(y + 1) * stride + x] = u8(out, (y + 1) * stride + x) | 8; // N，起点 (x,y+1)
    }
  }

  /* 3) 裂缝追踪：按扫描序找首个仍有未用出边的角点，沿边行走到环闭合。
   *    每条有向边恰好消费一次（出边定向 + 角点转向规则确定后，边集天然
   *    划分成若干不相交的闭合环）。 */
  const remaining = out.slice();
  const raw: Point[][] = [];
  for (let ny = 0; ny <= h; ny++) {
    for (let nx = 0; nx <= w; nx++) {
      let start = u8(remaining, ny * stride + nx);
      while (start !== 0) {
        raw.push(traceLoop(out, remaining, stride, nx, ny, firstDir(start)));
        start = u8(remaining, ny * stride + nx);
      }
    }
  }

  /* 4) 简化：epsilon ≤ 0（含默认 0）→ 原样返回，不做简化（规格：简化显式
   *    调 simplifyPolyline）；epsilon > 0 → 环形 RDP（保持「首尾点相同」）。 */
  return epsilon > 0 ? raw.map((c) => simplifyPolyline(c, epsilon)) : raw;
}

/** 从 (sx,sy) 沿方向 d0 追踪一条闭合裂缝环，返回顶点序列（首尾点相同）。
 * 转向规则：唯一出边直取；棋盘格二义角点（出边两条）取左转 = 前景 8 连通。
 * 环闭合判据：按几何选出的下一条边已被消费 —— 由「边集划分成不相交环」
 * 可证这只发生在回到本环起点时（pinch 环中途重访起点会走另一对出边）。 */
function traceLoop(
  out: Uint8Array,
  remaining: Uint8Array,
  stride: number,
  sx: number,
  sy: number,
  d0: number,
): Point[] {
  const pts: Point[] = [{ x: sx, y: sy }];
  let x = sx;
  let y = sy;
  let d = d0;
  for (;;) {
    const here = y * stride + x;
    remaining[here] = u8(remaining, here) & ~(1 << d); // 消费当前边
    x += DX[d]!; // d ∈ 0..3 由构造保证（出边表只记 4 位方向）
    y += DY[d]!;
    pts.push({ x, y });
    const node = y * stride + x;
    const present = u8(out, node); // 几何出边集合（不随消费变化）
    if (present === 0) break; // 防御：闭合边界不会到达无出边角点
    let nd: number;
    if ((present & (present - 1)) === 0) {
      nd = firstDir(present); // 唯一出边，别无选择
    } else {
      const l = (d + 3) & 3; // 左转（见模块头注释：8 连通防裂缝）
      nd = (present & (1 << l)) !== 0 ? l : firstDir(present & ~(1 << l)); // 兜底分支按推导不可达
    }
    if ((u8(remaining, node) & (1 << nd)) === 0) break; // 下一边已被消费 → 环闭合
    d = nd;
  }
  return pts;
}

/**
 * Ramer–Douglas–Peucker 简化，闭合折线按**环形**处理：输入序列视为首尾相邻
 * 的环，首尾点不享有开放折线「端点必保留」的特权（除两个锚点外都可能被
 * 吸收）。环形 RDP 以 p0 与距 p0 最远的点为两个锚，把环拆成两段各做开放
 * RDP。若输入首尾点相同（显式闭合标记，如 traceAlphaContours 的输出），
 * 输出同样保持首尾点相同；垂距用**投影钳制到段内**的点到线段距离（投影在
 * 段内时按 |叉积|/弦长 计算，整数角点共线时叉积恰为 0，epsilon = 0 的共线
 * 吸收不受浮点噪声影响；投影在段外/退化段取到端点距离），避免无穷线垂距
 * 把端点外侧的离群点误判成共线吸收。
 */
export function simplifyPolyline(points: readonly Point[], epsilon: number): Point[] {
  const n = points.length;
  if (n === 0) return [];
  const eps = Math.max(0, epsilon);
  const first = points[0]!;
  const last = points[n - 1]!;
  const closed = n >= 2 && first.x === last.x && first.y === last.y;
  // 显式闭合的尾重复点先摘掉，环形化简后再补回，保持闭合契约。
  const ring: Point[] = closed ? points.slice(0, n - 1) : Array.from(points);
  const m = ring.length;
  if (m <= 2) {
    if (closed) ring.push({ x: ring[0]!.x, y: ring[0]!.y }); // closed ⇒ m ≥ 1
    return ring;
  }
  let far = 1;
  let best = -1;
  for (let i = 1; i < m; i++) {
    const p = ring[i]!;
    const d2 = (p.x - first.x) * (p.x - first.x) + (p.y - first.y) * (p.y - first.y);
    if (d2 > best) {
      best = d2;
      far = i;
    }
  }
  const out: Point[] = [];
  rdpOpen(ring, 0, far, eps, out, false);
  // far === m-1 时第一段已覆盖到末点，再跑第二段会重复压入末锚点。
  if (far < m - 1) rdpOpen(ring, far, m - 1, eps, out, true); // 末段到 m-1 收口，跨缝边 m-1→0 无中间候选点
  if (closed) out.push({ x: out[0]!.x, y: out[0]!.y });
  return out;
}

/** 开放折线 RDP（下标 i..j，含端点）：取 [i+1,j-1] 中距弦最远且 > eps 的点
 * 分裂递归；否则整段吸收为两端点。skipFirst 供两段拼接时省去重复锚点。 */
function rdpOpen(
  pts: readonly Point[],
  i: number,
  j: number,
  eps: number,
  out: Point[],
  skipFirst: boolean,
): void {
  if (j - i < 2) {
    if (!skipFirst) out.push({ ...pts[i]! });
    out.push({ ...pts[j]! });
    return;
  }
  const a = pts[i]!;
  const b = pts[j]!;
  let maxD = -1;
  let maxK = -1;
  for (let t = i + 1; t < j; t++) {
    const d = segmentDistance(pts[t]!, a, b);
    if (d > maxD) {
      maxD = d;
      maxK = t;
    }
  }
  if (maxD > eps) {
    rdpOpen(pts, i, maxK, eps, out, skipFirst);
    rdpOpen(pts, maxK, j, eps, out, true);
  } else {
    if (!skipFirst) out.push({ ...a });
    out.push({ ...b });
  }
}

/** 点到线段距离：投影落在段内时取垂距 |叉积|/弦长（整数共线点叉积恰为 0，
 * epsilon = 0 的共线吸收因此不受浮点噪声影响）；投影落在段外取到较近端点
 * 的距离（钳制语义，避免无穷线垂距把端点外侧的离群点误判成共线吸收）；
 * 零长段取到端点距离。 */
function segmentDistance(p: Point, a: Point, b: Point): number {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const l2 = dx * dx + dy * dy;
  if (l2 === 0) return Math.hypot(p.x - a.x, p.y - a.y);
  const t = ((p.x - a.x) * dx + (p.y - a.y) * dy) / l2;
  if (t <= 0) return Math.hypot(p.x - a.x, p.y - a.y);
  if (t >= 1) return Math.hypot(p.x - b.x, p.y - b.y);
  const cross = (p.x - a.x) * dy - (p.y - a.y) * dx;
  return Math.abs(cross) / Math.sqrt(l2);
}

/**
 * 轮廓序列 → SVG path 'd' 串。每条轮廓一段 'M x,y L x,y … Z'（Z 显式闭合，
 * 输入里首尾重复的闭合标记点不再输出，由 Z 顶替）；多条轮廓以单空格拼接。
 * 数值格式契约：toFixed(precision) 后去小数尾零（'0.50'→'0.5'、'10.00'→'10'、
 * '-0'→'0'）；相邻点在**按 precision 取整后**去重（亚精度抖点不进刀线）；
 * precision 默认 2，负数按 0 处理。空序列或空轮廓返回 ''（跳过）。
 */
export function contoursToSvgPath(
  contours: readonly (readonly Point[])[],
  opts?: { precision?: number },
): string {
  const precision = Math.max(0, Math.floor(opts?.precision ?? 2));
  const parts: string[] = [];
  for (const contour of contours) {
    const pts = emitPoints(contour, precision);
    if (pts.length === 0) continue;
    const body = pts.map((p) => `${fmtNum(p.x, precision)},${fmtNum(p.y, precision)}`).join(' L ');
    parts.push(`M ${body} Z`);
  }
  return parts.join(' ');
}

/** 单条轮廓的输出点列：按取整结果做相邻去重；首尾相同的闭合标记不再输出。 */
function emitPoints(contour: readonly Point[], precision: number): Point[] {
  const scale = Math.pow(10, precision);
  const round = (v: number): number => Math.round(v * scale) / scale;
  const same = (a: Point, b: Point): boolean => round(a.x) === round(b.x) && round(a.y) === round(b.y);
  const n = contour.length;
  if (n === 0) return [];
  const closed = n >= 2 && same(contour[0]!, contour[n - 1]!);
  const end = closed ? n - 1 : n;
  const list: Point[] = [];
  for (let i = 0; i < end; i++) {
    const p = contour[i]!;
    const prev = list[list.length - 1];
    if (prev !== undefined && same(prev, p)) continue;
    list.push({ x: round(p.x), y: round(p.y) });
  }
  while (list.length > 1 && same(list[0]!, list[list.length - 1]!)) list.pop(); // 跨缝重复
  return list;
}

/** 数值格式（契约见 contoursToSvgPath 头注释）：定点 + 去尾零 + '-0' 归零。 */
function fmtNum(v: number, precision: number): string {
  let s = v.toFixed(precision);
  if (s.indexOf('.') >= 0) s = s.replace(/0+$/, '').replace(/\.$/, '');
  return s === '-0' ? '0' : s;
}
