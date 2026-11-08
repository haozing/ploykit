/** 跨面换绑 rebindFace（docs/07 §4.2/§5.2、OQ-2）。owner: B4（Wave 2）
 *
 * §5.2 状态机的落位一步（pointerup 且 CrossFacePending 合法时由宿主调用）：
 *  ① faceId ← target；
 *  ② {u,v} = screenToUv(target, dropPoint) − (w/2, h/2)——与拖拽帧同一"中心跟随
 *     指针"锚定语义（run.ts ①），且此处减的是 **旧尺寸** 半宽高：任务书固定
 *     "先锚位、后重定标"的顺序，锚位在重定标之前以旧 w/h 定心；
 *  ③ w/h 重定标（OQ-2）：
 *     - (b) 物理守恒（两面都有 sizeMm 且调用方提供离面 from）：物品物理毫米宽
 *       = anchorPx（px）× 离面面 mm/px（sizeMm.widthMm / kU，kU 取离面时物品
 *       中心的局部比例尺，§4.2"pointerdown 记 anchorPx"的逆换算），再除以新面
 *       毫米宽 → 新 UV 宽。anchorPx 是屏幕意图，物理量经由离面比例尺还原；
 *     - (a) 屏幕连续（无 mm 数据的回退，OQ-2 倾向 (b) 无数据时回退 (a)）：
 *       w = anchorPx.w / kU(target, u, v)——"UV 尺寸 = 屏幕意图 / 局部比例尺"
 *       的乘性分解（§4.2 强制联动公式在换面瞬间的应用，保证视觉尺寸不突跳）。
 *
 * 返回新 DecalItem（decal 专用：跨面换绑是三面透视语义，billboard 自由贴纸
 * 无面概念不参与——宿主 pointermove 对 billboard 跳过换面整段）；**不做 clamp**（§5.2："随后照常执行 clamp"）——换绑产物是
 * "候选位姿"，合法性由调用方送回 runPipeline 走 ④ clamp/高度带/断言收尾裁决。
 *
 * 契约说明（列交付报告）：§3.6/任务书写 target: FaceId，但 screenToUv/
 * perspectiveScale 都需要 Face 对象（H 缓存与 sizeMm 挂在 Face 上）——此处
 * target 形参取 Face（宿主以 ctx.faces[targetId] 传入），语义与文档一致。
 */
import type { DecalItem, Face, SceneItem, Vec2 } from '../types';
import { perspectiveScale } from '../geometry/scale';
import { screenToUvGuarded } from './run';

/**
 * 换绑三步（§5.2）。纯函数：不修改入参，确定性（同输入逐位同输出）。
 *
 * @param item      被拖物品（decal，仍在旧面上、旧位姿的真源）
 * @param target    目标面 Face（含 h/hInv/sizeMm）
 * @param dropPoint 松手落点（屏幕像素）
 * @param anchorPx  拖拽锚定的屏幕尺寸意图（§4.2：pointerdown 时记 w·kU/h·kV）
 * @param from      可选离面 Face；提供且两面均有 sizeMm 时走物理守恒 (b)，
 *                  否则屏幕连续 (a)
 */
export function rebindFace(
  item: DecalItem,
  target: Face,
  dropPoint: Vec2,
  anchorPx: { w: number; h: number },
  from?: Face,
): DecalItem {
  // ①+② faceId 与锚位：落点反解走与拖拽帧同一 B1 w 守卫（跨消失线的落点是
  // 镜像坐标，宁可拒绝也不用）。守卫失败时的确定性回退：以新面中心定锚
  // （0.5−w/2, 0.5−h/2）——宿主正常流程落点必在目标面 quad 内（hitTest 保证），
  // 该回退只兜脏数据，不构成正常路径语义。
  const resolved = screenToUvGuarded(target, dropPoint);
  const u = resolved !== null ? resolved.x - item.w / 2 : 0.5 - item.w / 2;
  const v = resolved !== null ? resolved.y - item.h / 2 : 0.5 - item.h / 2;

  // ③ w/h 重定标：先按 (b)/(a) 分支计算，再统一防御（非有限/非正 → 保留旧尺寸：
  // 极端几何下比例尺退化时给出"可预期的保守值"，把非法性留给管线的 clamp/断言
  // 裁决，而不是产出 NaN 尺寸——§4.9 绝不放 NaN 进管线）。
  let w = item.w;
  let h = item.h;
  if (from !== undefined && from.sizeMm !== undefined && target.sizeMm !== undefined) {
    // (b) 物理守恒：mm = px × (mm/px)，mm/px = sizeMm / k（k 为 px/UV，§4.2）
    const kOld = perspectiveScale(from, item.u + item.w / 2, item.v + item.h / 2);
    const wMm = (anchorPx.w * from.sizeMm.widthMm) / kOld.kU;
    const hMm = (anchorPx.h * from.sizeMm.heightMm) / kOld.kV;
    const wNext = wMm / target.sizeMm.widthMm;
    const hNext = hMm / target.sizeMm.heightMm;
    if (Number.isFinite(wNext) && wNext > 0) w = wNext;
    if (Number.isFinite(hNext) && hNext > 0) h = hNext;
  } else {
    // (a) 屏幕连续：kU/kV 取新面 (u,v) 锚点处（任务书公式字面 kU(target,u,v)）
    const kNew = perspectiveScale(target, u, v);
    const wNext = anchorPx.w / kNew.kU;
    const hNext = anchorPx.h / kNew.kV;
    if (Number.isFinite(wNext) && wNext > 0) w = wNext;
    if (Number.isFinite(hNext) && hNext > 0) h = hNext;
  }

  // ① faceId 最后整体替换：一次展开构造全新对象（immutable，绝不改入参 item）
  return { ...item, faceId: target.id, u, v, w, h };
}
