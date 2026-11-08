/** 单应求解核心（docs/07 §4.1）。owner: A1 */
import { FaceGeometryError } from '../types';
import type { Mat3, Quad } from '../types';

/**
 * 4 对点 DLT 求真单应：Hartley 归一化 + 8×8 列主元高斯消元（行模板见 §4.1）。
 * 约定：Mat3 行主序、H[8]=1；src/dst 均 4 点按对应序。
 * 退化（三点共线等）由调用方先用 orient.assertValidQuad 保证；本函数仅做
 * 防御性奇异检查（§4.9"绝不放 NaN 进管线"）：归一化退化 / 主元≈0 / H[8]≈0
 * / 结果非有限 时抛 FaceGeometryError，保证宁可显式失败也不产出垃圾矩阵。
 *
 * 为什么先归一化再解（Hartley，§4.1）：屏幕系坐标量级 ~1e3，直接建 8×8 方程
 * 条件数极差（行元素跨 u∈[0,1] 与 x∈[0,1280] 三个数量级）；把两套点各自平移到
 * 质心、缩放到平均距离 √2 后，方程元素均为 O(1)，双精度即可稳定求解。
 */
export function computeHomography(src: Quad, dst: Quad): Mat3 {
  // ① 两套点各自 Hartley 归一化（平移质心 + 缩放平均距离至 √2，§4.1）
  const srcN = hartleyNormalize(src);
  const dstN = hartleyNormalize(dst);

  // ② 8×8 线性方程组，行模板取自 §4.1：
  //    [ u  v  1  0  0  0  -u·x  -v·x ] · h = x
  //    [ 0  0  0  u  v  1  -u·y  -v·y ] · h = y
  //    其中 (u,v) 为归一化 src 点、(x,y) 为归一化 dst 点，h 为 Ĥ 的前 8 个
  //    元素（Ĥ[8] 固定为 1，齐次尺度自由度被约束掉，恰好 8 未知数 8 方程）。
  const A: number[][] = [];
  const b: number[] = [];
  for (let i = 0; i < 4; i++) {
    const u = srcN.mapped[i]!.x;
    const v = srcN.mapped[i]!.y;
    const x = dstN.mapped[i]!.x;
    const y = dstN.mapped[i]!.y;
    A.push([u, v, 1, 0, 0, 0, -u * x, -v * x]);
    b.push(x);
    A.push([0, 0, 0, u, v, 1, -u * y, -v * y]);
    b.push(y);
  }

  // ③ 列主元高斯消元（列主元＝部分选主元，控制舍入放大，§4.1）
  const h = solveSquare(A, b);
  const hHat: Mat3 = [h[0]!, h[1]!, h[2]!, h[3]!, h[4]!, h[5]!, h[6]!, h[7]!, 1];

  // ④ 反归一化 H = T_dst⁻¹ · Ĥ · T_src（§4.1）：
  //    p̂_dst = Ĥ·p̂_src 且 p̂ = T·p，故 T_dst·p_dst = Ĥ·T_src·p_src。
  const H = mul3(invSimilarity(dstN.t), mul3(hHat, srcN.t));

  // ⑤ 归一化到 H[8]=1 契约（§3.1 Mat3 约定；H[8] 即 src 角 (0,0) 处的分母 w，
  //    合法凸四边形间映射 |w|≥0.05（§4.1 判据③），若 ≈0 说明映射跨消失线）
  const w00 = H[8]!;
  if (!Number.isFinite(w00) || Math.abs(w00) < 1e-12) {
    throw new FaceGeometryError(
      `computeHomography: H[8]=${w00} ≈ 0（分母 w(0,0) 退化，映射跨消失线），docs/07 §4.1`,
    );
  }
  const result: Mat3 = [
    H[0]! / w00,
    H[1]! / w00,
    H[2]! / w00,
    H[3]! / w00,
    H[4]! / w00,
    H[5]! / w00,
    H[6]! / w00,
    H[7]! / w00,
    1,
  ];
  for (const v of result) {
    if (!Number.isFinite(v)) {
      // §4.9：绝不放 NaN/Inf 进管线
      throw new FaceGeometryError('computeHomography: 解出非有限元素（输入退化？），docs/07 §4.9');
    }
  }
  return result;
}

/**
 * 等距特化：仿射 6 参数（3 点定解，第 4 点做一致性残差校验，超差抛 Error）。
 * 返回的 Mat3 满足 H[6]=H[7]=0, H[8]=1。
 *
 * 为什么不解 8×8 而解两个 3×3（§4.1 等距特化路径）：仿射无除法（w≡1），
 * x/y 两分量各自线性于 (u,v,1)，两个 3×3 系统闭式可解、无条件数放大；
 * 第 4 点不参与求解、只做残差校验，恰好是"仿射可表达性"的判定器
 * （残差 > 1e-6 → dst 非仿射可表达，调用方应回退真单应）。
 */
export function solveAffine(src: Quad, dst: Quad): Mat3 {
  const [s0, s1, s2, s3] = src;
  const [d0, d1, d2, d3] = dst;

  // 系数矩阵 M 对 x/y 两个右端复用；solveSquare 就地消元，故各自传新副本
  const buildM = (): number[][] => [
    [s0.x, s0.y, 1],
    [s1.x, s1.y, 1],
    [s2.x, s2.y, 1],
  ];
  const [a, b, c] = solveSquare(buildM(), [d0.x, d1.x, d2.x]);
  const [d, e, f] = solveSquare(buildM(), [d0.y, d1.y, d2.y]);

  // 第 4 点一致性残差（dst 坐标系下的欧氏距离，§4.1）
  const px = a! * s3.x + b! * s3.y + c!;
  const py = d! * s3.x + e! * s3.y + f!;
  const residual = Math.hypot(px - d3.x, py - d3.y);
  if (!Number.isFinite(residual) || residual > 1e-6) {
    throw new Error(
      `solveAffine: 第 4 点仿射一致性残差 ${residual} 超过阈值 1e-6（dst 非仿射可表达，应走真单应），docs/07 §4.1`,
    );
  }
  return [a!, b!, c!, d!, e!, f!, 0, 0, 1];
}

/**
 * 应用 3×3 变换（H 或 H⁻¹ 均可传）：返回齐次结果含分母 w（命中测试判 w>0 用）。
 * 脚手架已实现（纯数学无歧义），勿改动。
 */
export function applyH(H: Mat3, x: number, y: number): { x: number; y: number; w: number } {
  const w = H[6]! * x + H[7]! * y + H[8]!;
  return {
    x: (H[0]! * x + H[1]! * y + H[2]!) / w,
    y: (H[3]! * x + H[4]! * y + H[5]!) / w,
    w,
  };
}

/* ==================== 内部辅助（可自由补充导出的内部组织，§铁律 3） ==================== */

/** Hartley 归一化结果：归一化变换 T（行主序）与其作用后的 4 点 */
interface Normalized {
  readonly t: Mat3;
  readonly mapped: readonly { x: number; y: number }[];
}

/**
 * Hartley 归一化（§4.1）：平移质心至原点、缩放平均距离至 √2。
 * 变换 T = [[k,0,-k·cx],[0,k,-k·cy],[0,0,1]]（相似变换，可解析求逆）。
 * mapped 直接按解析式计算（等价 T·p 但少两次乘法，避免矩阵乘的额外舍入）。
 */
function hartleyNormalize(pts: Quad): Normalized {
  const [p0, p1, p2, p3] = pts;
  const cx = (p0.x + p1.x + p2.x + p3.x) / 4;
  const cy = (p0.y + p1.y + p2.y + p3.y) / 4;
  let sumDist = 0;
  const centered = pts.map((p) => {
    const dx = p.x - cx;
    const dy = p.y - cy;
    sumDist += Math.hypot(dx, dy);
    return { x: dx, y: dy };
  });
  const meanDist = sumDist / 4;
  if (!Number.isFinite(meanDist) || meanDist <= 0) {
    // 四点全部重合（或含 NaN）：无法归一化，构造性退化
    throw new FaceGeometryError(
      'computeHomography: 四点重合/含非有限值，Hartley 归一化退化，docs/07 §4.1',
    );
  }
  const k = Math.SQRT2 / meanDist;
  const mapped = centered.map((p) => ({ x: p.x * k, y: p.y * k }));
  const t: Mat3 = [k, 0, -k * cx, 0, k, -k * cy, 0, 0, 1];
  return { t, mapped };
}

/** 相似归一化变换 T=[[k,0,-k·cx],[0,k,-k·cy],[0,0,1]] 的解析逆 [[1/k,0,cx],[0,1/k,cy],[0,0,1]] */
function invSimilarity(t: Mat3): Mat3 {
  const invK = 1 / t[0]!;
  return [invK, 0, -t[2]! * invK, 0, invK, -t[5]! * invK, 0, 0, 1];
}

/** 行主序 3×3 矩阵乘（反归一化 H = T_dst⁻¹·Ĥ·T_src 用） */
function mul3(a: Mat3, b: Mat3): Mat3 {
  const m = (r: number, c: number): number =>
    a[r * 3]! * b[c]! + a[r * 3 + 1]! * b[3 + c]! + a[r * 3 + 2]! * b[6 + c]!;
  return [
    m(0, 0), m(0, 1), m(0, 2),
    m(1, 0), m(1, 1), m(1, 2),
    m(2, 0), m(2, 1), m(2, 2),
  ];
}

/**
 * n×n 线性方程组：列主元高斯消元 + 回代（就地修改 A 与 b）。
 * 为什么列主元：DLT 归一化后元素 O(1) 但无主元的自然消元仍可能以小元做除数
 * 放大舍入；部分选主元（每列选 |最大| 行）是 O(n³) 内最廉价的条件数稳定手段。
 * 主元 < 1e-12（归一化坐标下）判定为（近）奇异——精确退化输入（三点共线）会
 * 落到此处，抛 FaceGeometryError 与 §4.1"求解即抛"的测试要点对齐。
 */
function solveSquare(A: number[][], b: number[]): number[] {
  const n = A.length;
  for (let col = 0; col < n; col++) {
    // 选列主元
    let pivotRow = col;
    let pivotAbs = Math.abs(A[col]![col]!);
    for (let r = col + 1; r < n; r++) {
      const v = Math.abs(A[r]![col]!);
      if (v > pivotAbs) {
        pivotAbs = v;
        pivotRow = r;
      }
    }
    if (!(pivotAbs > 1e-12)) {
      throw new FaceGeometryError(
        `computeHomography: 方程组奇异（第 ${col} 列主元 ${pivotAbs}），4 组点对应退化（如三点共线），docs/07 §4.1`,
      );
    }
    if (pivotRow !== col) {
      const tmpRow = A[pivotRow]!;
      A[pivotRow] = A[col]!;
      A[col] = tmpRow;
      const tmpB = b[pivotRow]!;
      b[pivotRow] = b[col]!;
      b[col] = tmpB;
    }
    // 消去下方各行
    const rowP = A[col]!;
    const pivot = rowP[col]!;
    for (let r = col + 1; r < n; r++) {
      const rowA = A[r]!;
      const factor = rowA[col]! / pivot;
      if (factor !== 0) {
        for (let c = col; c < n; c++) rowA[c] = rowA[c]! - factor * rowP[c]!;
        b[r] = b[r]! - factor * b[col]!;
      }
      rowA[col] = 0; // 显式置 0，不依赖消元恰好产生精确 0
    }
  }
  // 回代
  const x: number[] = new Array<number>(n).fill(0);
  for (let r = n - 1; r >= 0; r--) {
    let s = b[r]!;
    for (let c = r + 1; c < n; c++) s -= A[r]![c]! * x[c]!;
    x[r] = s / A[r]![r]!;
  }
  return x;
}
