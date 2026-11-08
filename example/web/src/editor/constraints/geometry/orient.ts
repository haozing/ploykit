/** 精确方向判定与面四边形构造性校验（docs/07 §4.1/§4.9）。owner: A1 */
import { orient2d as robustOrient2d } from 'robust-predicates';
import { FaceGeometryError } from '../types';
import type { Quad, Vec2 } from '../types';

/** §4.1 判据②阈值：任三点 |orient2d| ≥ 1e-9 × 对角线² */
const COLLINEAR_REL_EPS = 1e-9;

/**
 * 精确 orientation 符号（封装 npm robust-predicates 的 orient2d）。
 * 返回值符号：>0 左转 / <0 右转 / ==0 共线（精确，无浮点误判）。
 *
 * 为什么用 robust 谓词而不是朴素叉积（§4.9 EPS 政策表）：凸性/共线这类
 * "符号翻转即改变行为"的判定，朴素 double 叉积在近共线时可能算错符号
 * （舍入使真值 0 变 ±1e-18 量级噪声）；robust-predicates 用自适应精度
 * 保证符号精确。注意包的入参是 6 个标量，这里做 Vec2 → 标量的解包。
 *
 * 为什么取负（符号归一）：实测安装的 robust-predicates v3.0.3 计算的是
 * (ay−cy)(bx−cx) − (ax−cx)(by−cy)，即标准叉积 (b−a)×(c−a) 的相反数
 * （顺时针为正，与其 README 声称的 counterclockwise-positive 相悖）。
 * 本模块契约（上方"">0 左转""）与 §4.1 凸性判据的表述均按标准数学约定，
 * 故封装时统一取负，使 orient2d 与朴素叉积同号（测试要点 7）。
 * 取负不影响精确性：0 仍是 0（至多 +0/−0 互换），符号判定语义不变。
 */
export function orient2d(a: Vec2, b: Vec2, c: Vec2): number {
  return -robustOrient2d(a.x, a.y, b.x, b.y, c.x, c.y);
}

/**
 * 面四边形构造性校验（初始化/几何变更时一次，不在帧内，§4.9）：
 * ① 凸性：四组相邻边叉积（orient2d）全同号；
 * ② 任三点不共线：|orient2d| ≥ 1e-9 × 对角线²。
 * 违例抛 FaceGeometryError（types.ts），错误消息含判据名（凸性/共线）。
 *
 * 对角线取法（§4.1 允许"两对角线长度均值或最大值"，此处取均值）：两条对角线
 * q0–q2、q1–q3 长度的算术平均——代表四边形整体尺度且对单条短对角线不敏感
 * （取最大值会在"一条对角线接近 0 的细长退化四边形"上放宽阈值，均值更保守）。
 *
 * 实现说明：quad 的 4 个"相邻三元组" (q0,q1,q2),(q1,q2,q3),(q2,q3,q0),(q3,q0,q1)
 * 恰好就是 C(4,3)=4 个三点组合，因此判据①与判据②共用同一组 orient2d 值，
 * 4 次精确谓词调用完成全部校验（谓词有自适应精度开销，能省则省）。
 */
export function assertValidQuad(quad: Quad): void {
  const [q0, q1, q2, q3] = quad;
  const orients = [
    orient2d(q0, q1, q2),
    orient2d(q1, q2, q3),
    orient2d(q2, q3, q0),
    orient2d(q3, q0, q1),
  ];

  // ① 凸性：须严格全同号。含 0（任何三点精确共线，含 NaN 的比较也落到 false）
  // 或异号（凹四边形）均判失败。
  const allPositive = orients.every((o) => o > 0);
  const allNegative = orients.every((o) => o < 0);
  if (!(allPositive || allNegative)) {
    throw new FaceGeometryError(
      `凸性判据失败：四组相邻边 orient2d 叉积不全同号（[${orients.map((o) => (Object.is(o, -0) ? 0 : o)).join(', ')}]），docs/07 §4.1`,
    );
  }

  // ② 任三点不共线：相对尺度阈值（§4.9 通用兜底 1e-9 × 幅值²，以对角线为尺度）。
  //    用 !(|o| >= t) 而非 |o| < t，使 NaN 输入也判失败而非漏过。
  const diag =
    (Math.hypot(q2.x - q0.x, q2.y - q0.y) + Math.hypot(q3.x - q1.x, q3.y - q1.y)) / 2;
  const threshold = COLLINEAR_REL_EPS * diag * diag;
  for (let i = 0; i < orients.length; i++) {
    const o = orients[i]!;
    if (!(Math.abs(o) >= threshold)) {
      throw new FaceGeometryError(
        `三点共线判据失败：三元组 ${ORIENT_TRIPLES[i]!} 的 |orient2d|=${Math.abs(o)} < 1e-9×对角线²（${threshold.toExponential(3)}），docs/07 §4.1/§4.9`,
      );
    }
  }
}

/** 判据②报错用的三元组顶点编号（与 orients 数组同序） */
const ORIENT_TRIPLES = ['q0q1q2', 'q1q2q3', 'q2q3q0', 'q3q0q1'] as const;
