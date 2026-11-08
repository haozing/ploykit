/** EPS 政策与浮点工具（docs/07 §3.5 / §4.9；脚手架定稿） */

/** UV 域容差：UV 幅值 ~1，绝对容差即相对容差 1e-6 */
export const EPS_UV = 1e-6;
/** 通用相对兜底：1e-9 × 坐标幅值 */
export const EPS_REL = 1e-9;
/** 屏幕距离容差（亚像素无意义） */
export const EPS_PX = 0.5;
/** 挂画/墙装层深度偏移（§4.8） */
export const EPS_DEPTH = 1e-3;

/** UV 域浮点判等 */
export function eqUv(a: number, b: number, eps = EPS_UV): boolean {
  return Math.abs(a - b) <= eps;
}

/** 相对尺度比较：|a-b| ≤ eps × max(1, |a|, |b|) */
export function eqRel(a: number, b: number, eps = EPS_REL): boolean {
  return Math.abs(a - b) <= eps * Math.max(1, Math.abs(a), Math.abs(b));
}

/** 滞回工具（进入/离开不对称阈值，§4.9） */
export function hysteresis(active: boolean, value: number, enter: number, exit: number): boolean {
  return active ? value <= exit : value <= enter;
}
