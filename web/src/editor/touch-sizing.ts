/**
 * 触屏可拖最小尺寸（2026-11-13 用户真机反馈：考虑手指大小，缩放要有最小程度，
 * 且该最小程度不能固定——页面放大缩小时必须跟着变）。
 *
 * 问题：旧下限 MIN_WPX=8 / MIN_SIZE_UV=0.02 都是**设计域常量**，与屏幕像素
 * 脱钩。在手机窄画布（view.scale≈0.29）下，8 设计 px 只有 ~2.3 CSS px——手指
 * 根本点不住，缩到最小后就再也抓不起来；反过来在放大到 4× 时又过于保守。
 *
 * 解法：下限以**手指屏宽（CSS px）**表达，再按当前 view.scale 反解成设计域
 * 下限——页面放大（scale↑）下限自动变小、缩小（scale↓）下限自动变大，正好
 * 是"永远适配手指"的语义：
 *
 *   minDesignPx = max(ABSOLUTE_MIN_DESIGN_PX, FINGER_MIN_CSS_PX / viewScale)
 *
 * ABSOLUTE_MIN 兜底：深放大时 fingerDesignPx 会趋近 0，不能让物品缩成数学上的
 * 一个点（保持原有 8 设计 px 的最低下限，不回归行为）。
 *
 * 纯函数无 DOM，单测覆盖（web/tests/editor/touch-sizing.test.ts）。
 */

/** 手指可稳定拖拽的最小屏幕尺寸（CSS px）。44 是 iOS HIG / Android 触控基线，
 *  略小于成人指腹宽；再小则拖拽起手点不住。 */
export const FINGER_MIN_CSS_PX = 44;

/** 设计域绝对下限（设计 px）——沿用旧 MIN_WPX=8，深放大时兜底不退回数学点。 */
export const ABSOLUTE_MIN_DESIGN_PX = 8;

/** UV 域绝对下限（沿用旧 MIN_SIZE_UV=0.02，面很小的场景兜底）。 */
export const ABSOLUTE_MIN_SIZE_UV = 0.02;

/**
 * 当前视图下物品的最小设计尺寸（设计 px）。
 * @param viewScale 合成视图 scale（renderer.ViewTransform.scale = fit × zoom）
 */
export function minItemDesignPx(viewScale: number): number {
  if (!Number.isFinite(viewScale) || viewScale <= 0) return ABSOLUTE_MIN_DESIGN_PX;
  return Math.max(ABSOLUTE_MIN_DESIGN_PX, FINGER_MIN_CSS_PX / viewScale);
}

/**
 * 面的设计域代表宽度（设计 px）：取 quad 上下两条边长的均值。
 * 透视下同一 UV 宽度在近端/远端对应的设计像素不同，均值是"该面上一个 UV 单位
 * 大致多少个设计像素"的稳定近似（不接受退化 quad：返回 0，调用方跳过约束）。
 *
 * quad 顶点序按引擎约定 (0,0)(1,0)(1,1)(0,1)：边 (0→1) 与 (3→2) 是"横"向。
 */
export function faceDesignWidth(quad: readonly { x: number; y: number }[]): number {
  if (quad.length !== 4) return 0;
  const [p00, p10, p11, p01] = quad as readonly [
    { x: number; y: number },
    { x: number; y: number },
    { x: number; y: number },
    { x: number; y: number },
  ];
  const top = Math.hypot(p10.x - p00.x, p10.y - p00.y);
  const bottom = Math.hypot(p11.x - p01.x, p11.y - p01.y);
  const w = (top + bottom) / 2;
  return Number.isFinite(w) && w > 0 ? w : 0;
}

/**
 * 面（decal）物品的最小 UV 尺寸：手指屏宽折算到该面的 UV 域。
 * 面宽未知（退化 quad）时回落到绝对下限。
 *
 * 上限保护：结果钳到 (0, 1]——UV 域尺寸上限是 1（整面），若手指下限超过整面
 * 说明该面在屏幕上太小、任何合法尺寸都抓不住，此时用 1 让引擎按原规则拒绝
 * 而非产生非法值。
 */
export function minDecalSizeUv(faceWidthDesignPx: number, viewScale: number): number {
  const targetPx = minItemDesignPx(viewScale);
  if (!Number.isFinite(faceWidthDesignPx) || faceWidthDesignPx <= 0) {
    return ABSOLUTE_MIN_SIZE_UV;
  }
  const uv = targetPx / faceWidthDesignPx;
  return Math.min(1, Math.max(ABSOLUTE_MIN_SIZE_UV, uv));
}
