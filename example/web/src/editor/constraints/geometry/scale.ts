/** 透视缩放/局部比例尺（docs/07 §4.2）。owner: B2（Wave 2）—— perspectiveScale 已由集成者预实现（解锁并行 B3），B2 审查强化 */
import type { Face, Vec2 } from '../types';
import { applyH } from './homography';
import { EPS_PX } from './eps';
import { dist, v2 } from './vec2';

/**
 * 局部比例尺（每 UV 单位的屏幕像素数）：H 雅可比中心差分（d=1e-4），J 元素含 1/w² 因子。
 * 等距面（仿射）退化为常数。用于：拖拽恒屏宽反解 w/h、snap 阈值 8px→UV 换算（§4.4）。
 * 实现：∂/∂u 与 ∂/∂v 方向各取中心差分，用屏幕距离/（2d）得该方向每 UV 单位的像素长度
 * （kU/kV 为方向导数模长，恒正；比逐分量雅可比更贴合"阈值换算/恒屏宽"用途且无旋转耦合）。
 *
 * B2 审查结论（2026-11，保持实现不动）：与 §4.2 伪代码逐句一致（中心差分 + 模长/(2d)）；
 * 边界处理对称——u/v 先统一内收到 [d, 1−d] 再取 ±d，u=0 与 u=1 行为镜像
 * （都返回内缩 d 处的比例尺，不外推出 [0,1]²，避免射影外推在消失线侧失真）；
 * 剖分端点 uc+d ≤ 1−d+d = 1 恰不越界。面内 |w| ≥ 0.05 由 §4.1 判据③保证
 * （w 线性于 (u,v)，凸四边形上极值在角点取得），故结果恒有限。
 */
export function perspectiveScale(f: Face, u: number, v: number): { kU: number; kV: number } {
  const d = 1e-4;
  // 剖面固定另一参数，取中心差分；clamp01 防止越出 [0,1] 后外推失真
  const uc = Math.min(Math.max(u, d), 1 - d);
  const vc = Math.min(Math.max(v, d), 1 - d);
  const pU0 = applyH(f.h, uc - d, vc);
  const pU1 = applyH(f.h, uc + d, vc);
  const pV0 = applyH(f.h, uc, vc - d);
  const pV1 = applyH(f.h, uc, vc + d);
  const kU = dist(v2(pU0.x, pU0.y), v2(pU1.x, pU1.y)) / (2 * d);
  const kV = dist(v2(pV0.x, pV0.y), v2(pV1.x, pV1.y)) / (2 * d);
  return { kU, kV };
}

/** 屏幕域线性插值 a→b（弦采样用；p = a + t·(b−a)，t∈[0,1]） */
const lerpV = (a: Vec2, b: Vec2, t: number): Vec2 => ({
  x: a.x + t * (b.x - a.x),
  y: a.y + t * (b.y - a.y),
});

/**
 * 地面 C 闭式缩放（§4.2"中心线截面的梯形化"在菱形面上的落地）：由面菱形沿中心轴的
 * 近/远两组弦样本 (y,w) 反推地平线 y_h 与线性缩放模型 s(y)。
 *
 * 返回锚点 {yh, yb, wb}，消费方按 §4.2 计算缩放：
 *   s(y) = wb · (yh − y) / (yh − yb)
 * 自洽性：s(yb) = wb 精确成立（分子分母同值相消）；s 线性于 y ⇒ 在 (yh, yb) 区间严格单调，
 * 两样本点均在模型上（s(y_far)=w_far，线性插值封闭性）。
 *
 * 方法（§3.2 C 面 quad 约定：quad[0]=pNearCenter=UV(0,0) 近端、quad[1]=UV(1,0) 右缘、
 * quad[2]=pInnerBottom=UV(1,1) 远端、quad[3]=UV(0,1) 左缘）：
 *   中心轴 = quad[0]→quad[2]（u=v 线）；参数 t 处的弦 = 连接右缘 lerp(quad[0],quad[1],t)
 *   与左缘 lerp(quad[0],quad[3],t) 的线段，w(t)=弦长，y(t)=弦中点 y；
 *   取 t1=0.5 与 t2=1.0 两组样本，按屏幕 y 定近/远（y 向下，y 大=近，§3.1）；
 *   y_h = (y_near·w_far − y_far·w_near)/(w_far − w_near)，(yb,wb)=近样本对。
 *
 * 数学事实（B2 推导，决定了两个 null 判定的分工）：
 *   弦两端 r(t)=q0+t(q1−q0)、l(t)=q0+t(q3−q0) ⇒ r−l = t·(q1−q3)，
 *   故弦长 w(t) = t·|q1−q3| 严格线性于 t，且弦中点 = q0 + t·((q1+q3)/2 − q0) 亦线性于 t。
 *   于是 (y(t), w(t)) 两样本 (t=0.5, 1.0) 恰落在过 (y(0), w=0)=(q0.y, 0) 的直线上，
 *   线性外推的零宽点恒为 y_h ≡ quad[0].y（近端顶点，浮点误差 ~1e-10 px 量级）。
 *   推论①：|w_far − w_near| ≡ 0.5·|quad[1] − quad[3]|，除对角线长 <1px 的退化外
 *   永不小于 EPS——§4.2 文字"等距/近矩形 |w_t−w_b|<EPS → 禁用联动"的这一判定位
 *   在屏幕插值弦方案下识别不了等距，故等距判定改由下面的平行四边形检测承担
 *   （数学等价：quad 为平行四边形 ⇔ 存在仿射映射自单位方 ⇔ 等距特化路径，§4.1）；
 *   |Δw|<EPS_PX 判定保留为退化防御。推论②：yh 恒为 quad[0].y 本身仍正确履行
 *   "消费方线性模型锚点"的职责（模型由两真实弦样本标定，yh 只是解析零点）。
 *
 * 退化返回 null（联动禁用语义，§4.2）：非地面面 / 等距（平行四边形）/ 对角线近零 /
 * yh≈yb（模型分母退化，压扁几何；§4.9"绝不放 NaN 进管线"）。
 */
export function groundClosedFormScale(f: Face): { yh: number; wb: number; yb: number } | null {
  // ① 仅对地面菱形面有意义（§3.2）：id 与 kind 两个字段都做检查，任一标识地面即放行；
  //    墙面等其余面返回 null（消费方禁用闭式联动，退回 perspectiveScale 通用路径）
  if (f.id !== 'C' && f.kind !== 'floor') return null;

  const [q0, q1, q2, q3] = f.quad;

  // ② 等距判定（§4.2"等距/矩形地面 → s(y)≡w_b，禁用联动"）：
  //    对角线中点重合 ⇔ 平行四边形 ⇔ quad 为单位方的仿射像（§4.1 等距特化路径）。
  //    容差用 EPS_PX（屏幕像素量纲，亚像素无意义，§3.5/§4.9）。
  const midDeltaX = q0.x + q2.x - (q1.x + q3.x);
  const midDeltaY = q0.y + q2.y - (q1.y + q3.y);
  if (Math.hypot(midDeltaX, midDeltaY) < 2 * EPS_PX) return null;

  // ③ 两组弦样本（t1=0.5 近侧 / t2=1.0 对角线），w=弦长、y=弦中点 y（屏幕系）
  const chordAt = (t: number): { y: number; w: number } => {
    const r = lerpV(q0, q1, t); // 右缘（沿 quad[0]→quad[1] 边）
    const l = lerpV(q0, q3, t); // 左缘（沿 quad[0]→quad[3] 边）
    return { y: (r.y + l.y) / 2, w: dist(r, l) };
  };
  const s1 = chordAt(0.5);
  const s2 = chordAt(1);
  // 近/远按屏幕 y 判定：屏幕 y 向下（§3.1），y 大 = 近；平局（水平弦）任取一侧不影响公式
  const near = s1.y >= s2.y ? s1 : s2;
  const far = s1.y >= s2.y ? s2 : s1;

  // ④ 闭式地平线（§4.2）：由两组样本线性外推零宽点。
  //    |w_far−w_near|<EPS_PX 为退化防御（见头部"数学事实"推论①，正常凸面恒为 0.5·|对角线|）
  const dw = far.w - near.w;
  if (Math.abs(dw) < EPS_PX) return null;
  const yh = (near.y * far.w - far.y * near.w) / dw;

  // ⑤ s(y) 分母退化防御（§4.9）：yh≈yb 时 s 病态陡峭（压扁几何，如近端顶点与
  //    t=0.5 弦中点等高），宁可禁用联动也不产出极端值
  if (!Number.isFinite(yh) || Math.abs(yh - near.y) < EPS_PX) return null;

  return { yh, yb: near.y, wb: near.w };
}
