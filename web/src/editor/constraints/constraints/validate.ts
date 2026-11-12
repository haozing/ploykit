/** required 断言集（docs/07 §4.3/§4.9）。owner: A3 —— 契约 stub 已替换为实现
 *  【精简 2026-11-05·刀2】clearance 约束求值链已删（ConstraintSpec/ClearanceConstraint
 *  随碰撞精简移除；存量档中 kind='clearance' 的元素由 serialize 载入时静默跳过）。
 *  【精简 2026-11-05·刀3】显式约束收官：ConstraintSpec/evaluateConstraint/
 *  violationKindOf 与 validateRequired 的显式约束循环（原 ① 段）已删——
 *  required 只剩隐式不变量（有限性/尺寸域/面内包含/mount 白名单/faces 齐全），
 *  scene.constraints 字段随 schema v2 迁移链退役。
 *  【精简 2026-11-05·盛放拆除】checkPlacement（placement 引用完整性）与
 *  checkFinite 的盛放字段段已删——SceneItem.placement/Scene.slots 随盛放机制
 *  整体退役，'propagation' 违例类别随之消失（types.ts）。 */
import type {
  ConstraintViolation,
  Face,
  FaceId,
  Scene,
  SceneItem,
} from '../types';
import { designCanvas } from '../types';
import { EPS_UV } from '../geometry/eps';
import { isMountAllowed } from './mount';

/* ---------------- 内部工具 ---------------- */

/** 统一构造 violation：保证 constraintId 命名约定一致（隐含不变量一律 'implicit:*'） */
function mkViolation(
  constraintId: string,
  itemId: string,
  kind: ConstraintViolation['kind'],
  message: string,
): ConstraintViolation {
  return { constraintId, itemId, kind, message };
}

/* ---------------- 隐含不变量（逐项，§4.9 构造性校验的帧内等价物） ---------------- */

/**
 * 不变量①全字段 Number.isFinite（§4.9："绝不放 NaN 进管线"），并补查渲染字段值域
 * （G3-P1-4 开源审计联动：防宿主"绕过 loadScene 直接构造对象"把坏值送进渲染）。
 *
 * kind 归类（ConstraintViolation 无 'finite' 专用成员，按"哪类几何判定的前提被破坏"归入最近的类）：
 * - 位姿类字段：decal u/v/rotationDeg/zBias → 'inside-face'（footprint/位姿判定的前提）；
 *   billboard x/y/zBias → 'inside-face'（画布位姿判定的前提，沿用同一类别）；
 * - 尺寸类字段：decal w/h → 'size-range'；billboard wPx → 'size-range'；
 * - 渲染字段 renderMode/aspectPx/anchorX/anchorY/liftPx → 'invalid-field'（types.ts 成员：
 *   这些字段不参与任何几何判定，归入几何类会误导排障；而 run.ts 对 aspectPx 做除法、
 *   对 anchorX/Y 做乘加，坏值会直接产出 NaN 屏幕坐标 → RenderPacket）。
 * 【自由贴纸模式 2026-11-05】billboard 位姿域 x/y/wPx（画布 px）；decal 域不变。
 */
function checkFinite(item: SceneItem): readonly ConstraintViolation[] {
  const pose: string[] = [];
  const size: string[] = [];
  if (item.renderMode === 'billboard') {
    if (!Number.isFinite(item.x)) pose.push('x');
    if (!Number.isFinite(item.y)) pose.push('y');
    if (item.zBias !== undefined && !Number.isFinite(item.zBias)) pose.push('zBias');
    if (!Number.isFinite(item.wPx)) size.push('wPx');
    // 【K 2026-11-05】billboard rotationDeg（旋转解禁）：渲染变换消费，非有限
    // → cos/sin 产出 NaN 画布变换 → 进 pose 类（与 decal rotationDeg 同类）
    if (item.rotationDeg !== undefined && !Number.isFinite(item.rotationDeg)) pose.push('rotationDeg');
    // 【2026-11-12】yawDeg（伪 3D 视角微调）：同为渲染变换消费（yaw.ts 位移场
    // 做三角函数），非有限 → NaN 缩放系数 → pose 类
    if (item.yawDeg !== undefined && !Number.isFinite(item.yawDeg)) pose.push('yawDeg');
  } else {
    if (!Number.isFinite(item.u)) pose.push('u');
    if (!Number.isFinite(item.v)) pose.push('v');
    if (!Number.isFinite(item.rotationDeg)) pose.push('rotationDeg');
    if (item.zBias !== undefined && !Number.isFinite(item.zBias)) pose.push('zBias');
    if (!Number.isFinite(item.w)) size.push('w');
    if (!Number.isFinite(item.h)) size.push('h');
  }
  const out: ConstraintViolation[] = [];
  if (pose.length > 0) {
    out.push(mkViolation(`implicit:finite:${item.id}`, item.id, 'inside-face',
      `物品 ${item.id} 位姿字段非有限：${pose.join('、')}`));
  }
  if (size.length > 0) {
    out.push(mkViolation(`implicit:finite:${item.id}`, item.id, 'size-range',
      `物品 ${item.id} 尺寸字段非有限：${size.join('、')}`));
  }

  /* G3-P1-4：渲染字段域（loadScene 首道闸之外的"绕过路径"第二道闸）。
   * 值域与 serialize/scene.ts 的 sanitizeItem 保持一致，避免两条校验路径漂移：
   * - decal：renderMode 枚举（undefined | 'decal'；运行时构造的坏值不路由任何
   *   分支，但会随序列化写出 → 下次 loadScene 拒载，帧内即报优于延迟爆炸）；
   * - billboard：aspectPx 有限正数（run.ts：heightPx = wPx / aspectPx，字符串/0/
   *   负数致 NaN）；anchorX/anchorY 有限且 ∈[0,1]（Math.min/max 钳制，NaN 会穿过）；
   *   ——三者是 billboard 自由贴纸的显示字段（DecalItem 无此域，类型联合保证）；
   * - liftPx（公共）：有限且 ∈[0,500]（rendering 偏移，负值/NaN 直达 drawImage 坐标）。 */
  const render: string[] = [];
  if (item.renderMode === 'billboard') {
    const aspectPx: unknown = item.aspectPx;
    if (aspectPx !== undefined) {
      if (typeof aspectPx !== 'number' || !Number.isFinite(aspectPx)) {
        render.push('aspectPx 非有限数');
      } else if (aspectPx <= 0) {
        render.push('aspectPx 非正数');
      }
    }
    for (const key of ['anchorX', 'anchorY'] as const) {
      const val: unknown = item[key];
      if (val === undefined) continue;
      if (typeof val !== 'number' || !Number.isFinite(val)) {
        render.push(`${key} 非有限数`);
      } else if (val < 0 || val > 1) {
        render.push(`${key}=${val} 超出 [0,1]`);
      }
    }
  }
  if (item.renderMode !== 'billboard') {
    const renderMode: unknown = item.renderMode;
    if (renderMode !== undefined && renderMode !== 'decal') {
      render.push(`renderMode=${String(renderMode)}（应为 'decal'|缺省）`);
    }
  }
  const liftPx: unknown = item.liftPx;
  if (liftPx !== undefined) {
    if (typeof liftPx !== 'number' || !Number.isFinite(liftPx)) {
      render.push('liftPx 非有限数');
    } else if (liftPx < 0 || liftPx > 500) {
      render.push(`liftPx=${liftPx} 超出 [0,500]`);
    }
  }
  // 【K 2026-11-05】billboard flipX：boolean 域（渲染 scale(-1,1) 开关）
  if (item.renderMode === 'billboard') {
    const flipX: unknown = item.flipX;
    if (flipX !== undefined && typeof flipX !== 'boolean') {
      render.push('flipX 非 boolean');
    }
  }
  if (render.length > 0) {
    out.push(mkViolation(`implicit:field:${item.id}`, item.id, 'invalid-field',
      `物品 ${item.id} 渲染字段非法：${render.join('、')}`));
  }
  return out;
}

/**
 * 不变量②尺寸真源域（上界留 EPS 贴边容忍，下界严格 >0）：
 * decal w,h∈(0,1]（§3.1 UV 域）；billboard wPx∈(0,画布宽]（设计画布 px，自由贴纸；
 * 【2026-11-10 画布参数化】画布宽 = designCanvas() 当前生效画布）。
 */
function checkSizeRange(item: SceneItem): ConstraintViolation | null {
  if (item.renderMode === 'billboard') {
    const maxWpx = designCanvas().width;
    const badPx = item.wPx <= 0 || item.wPx > maxWpx;
    return badPx
      ? mkViolation(`implicit:size:${item.id}`, item.id, 'size-range',
          `物品 ${item.id} 显示宽超出 (0,${maxWpx}]：wPx=${item.wPx}`)
      : null;
  }
  const bad = item.w <= 0 || item.w > 1 + EPS_UV || item.h <= 0 || item.h > 1 + EPS_UV;
  return bad
    ? mkViolation(`implicit:size:${item.id}`, item.id, 'size-range',
        `物品 ${item.id} 尺寸超出 (0,1]：w=${item.w}, h=${item.h}`)
    : null;
}

/**
 * 不变量③"位姿在合法域内"：
 * - decal：所在面内（§4.3 区间钳制域，footprint ⊆ [0,1]²，地毯/挂画必须完整贴合面）；
 * - billboard（自由贴纸）：着地点 ∈ 设计画布域（【2026-11-10 画布参数化】
 *   designCanvas() 当前生效画布；钳制域=画布域，与 dragFrame billboard 分支的
 *   clamp 一致；图片主体可悬出画布边缘是合法视觉）。
 */
function checkInsideFace(item: SceneItem): ConstraintViolation | null {
  if (item.renderMode === 'billboard') {
    const cv = designCanvas();
    const badX = item.x < 0 || item.x > cv.width;
    const badY = item.y < 0 || item.y > cv.height;
    return badX || badY
      ? mkViolation(`implicit:inside-face:${item.id}`, item.id, 'inside-face',
          `物品 ${item.id} 着地点越出画布域：x=${item.x}, y=${item.y}（合法域 [0,${cv.width}]×[0,${cv.height}]）`)
      : null;
  }
  const badU = item.u < -EPS_UV || item.u > 1 + EPS_UV;
  const badV = item.v < -EPS_UV || item.v > 1 + EPS_UV;
  return badU || badV
    ? mkViolation(`implicit:inside-face:${item.id}`, item.id, 'inside-face',
        `物品 ${item.id} 在面 ${item.faceId} 上footprint越界：u=${item.u}, v=${item.v}, w=${item.w}, h=${item.h}`)
    : null;
}

/** 不变量④mountType 与所在面 kind 匹配（§4.3 白名单，isMountAllowed 纯查表）。
 *  billboard 自由贴纸无 mountType（无面即无白名单）——跳过。 */
function checkMount(item: SceneItem, face: Face): ConstraintViolation | null {
  if (item.renderMode === 'billboard') return null;
  return !isMountAllowed(item.mountType, face.kind)
    ? mkViolation(`implicit:mount:${item.id}`, item.id, 'mount',
        `物品 ${item.id} mountType='${item.mountType}' 与所在面 ${item.faceId}（kind='${face.kind}'）不匹配（§4.3 白名单）`)
    : null;
}

/* ---------------- required 断言集 ---------------- */

export function validateRequired(
  scene: Scene,
  faces: Record<FaceId, Face>,
): readonly ConstraintViolation[] {
  const out: ConstraintViolation[] = [];

  // 隐含不变量：逐物品（顺序循 scene.items，输出确定）。
  for (const item of scene.items) {
    out.push(...checkFinite(item));
    const vSize = checkSizeRange(item);
    if (vSize) out.push(vSize);
    const vInside = checkInsideFace(item);
    if (vInside) out.push(vInside);
    if (item.renderMode === 'billboard') continue; // 自由贴纸无面：mount 校验不适用
    const face = faces[item.faceId];
    if (face) {
      // 面缺失时不重复报 mount：三面齐全检查已覆盖该结构性缺陷。
      const vMount = checkMount(item, face);
      if (vMount) out.push(vMount);
    }
  }

  // 场景级：faces 三面齐全（A/B/C 为闭集，§3.1）。
  // kind 借用 'mount'：面配置完整性是挂载/面内校验的共同前提，无独立枚举成员（已记入报告）。
  const missing = (['A', 'B', 'C'] as const).filter(id => !faces[id]);
  if (missing.length > 0) {
    out.push(mkViolation('implicit:faces', scene.id, 'mount',
      `faces 三面不齐全：缺少 ${missing.join('、')}（挂载与面内校验均无法进行）`));
  }

  return out;
}
