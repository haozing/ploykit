/**
 * 内容感知命中（2026-11-15 贴纸点击缺陷修复）——宿主侧命中收窄层。
 *
 * 缺陷（用户报告，生产在线）：画布点击/拖拽的命中判定打在贴纸显示矩形（=裁后
 * 内容 bbox）上。trimSprite（textures.ts）已把每张贴纸裁到内容 bbox——bbox 外
 * 的留白已不可点——但 **bbox 内部的像素级透明区**（树冠 V 口、bbox 角、2px PAD）
 * 仍按整矩形判定。后果：①点到物品周围透明空白也选中它；②相邻物品时更近物品
 * （绘制序靠后）的透明 bbox 区"挡住"后放物品内容的点击（z 序同档、矩形重叠区
 * 被先放者吃掉）。
 *
 * 为什么是"bbox 内透明"而不是"原始矩形 vs 裁后矩形"（调查结论，修前必读）：
 * billboard 物品的显示宽高比 aspectPx 在加载后由 getSpriteAspect（trim 实测值）
 * 校正（correctAspectsFromMeasured / addItemAt 两处），绘制 drawImage 的也是裁后
 * canvas——**显示矩形已经是裁后内容 bbox**，trim offset 不进任何运行时几何。
 * 因此"用 offset 映射原始矩形→裁后矩形"无错位可修；真正的可见/可点错位只有
 * bbox 内透明。修法 = alpha 掩膜采样（trimSprite 扫描像素时顺带产出，零额外
 * getImageData），命中点透明则拒收并继续找下一层。
 *
 * 架构纪律（为什么引擎 hitTestItem 不直接改）：
 *  - constraints/ 是 vendored 引擎（上游冻结、产品内唯一真相源）——引擎契约
 *    "hitTest* 只懂几何，不懂纹理"（§2.2 依赖纪律：geometry 为最底层不得反向
 *    依赖宿主纹理模块）。内容感知是宿主能力，落宿主侧薄层；
 *  - 复用引擎矩形语义取"候选"（绘制序/旋转/翻转/提升/遮挡全随引擎），再按
 *    掩膜收窄——"透明拒收"语义 = 剔除该候选后对剩余 drawOrder 重新走引擎
 *    hitTestItem（不是逐物品重写引擎数学，零复制零漂移风险）；
 *  - 无掩膜（贴图未加载/trim 失败/getImageData 不可用的测试环境/全透明图
 *    ——trimSprite 对全透明图返回 null，缓存存原图）→ 矩形语义原样：色块轨
 *    所画即矩形，所见即所点，行为与修前逐位一致。
 *
 * 性能：命中路径与修前同数量级——每候选一次掩膜双线性采样（O(1)）；掩膜是
 * 加载期一次性产物（Uint8 降采样，非整幅 ImageData 常驻）。
 */
import { applyH, EPS_UV, hitTestItem, type FaceId, type Scene, type Vec2 } from './constraints';
import { getSpriteHitMask, type SpriteHitMask } from './textures';

/* ==================== billboard：命中点 → 内容归一坐标 ==================== */

/**
 * billboard 命中点 → 内容归一坐标（cx,cy ∈ [0,1]，相对裁后内容 bbox）。
 * 逆变换与引擎 hitTestItem billboard 分支 / renderer.drawItemBillboard 变换路径
 * 逐位同约定：着地点 g=(x, y−liftPx)、显示矩形左上 = g − anchorXeff×(w,h)；
 * rotationDeg≠0 时先把指针逆旋转回矩形局部系（canvas 同约定 R(−θ)）；
 * flipX 时局部 x 镜像（内容轴 = 翻转前的图片轴）。
 * 返回 null = 点在显示矩形（局部 [0,w]×[0,h]）外——不参与掩膜判定。
 *
 * 容差 −0.5px：与引擎矩形判定同款（亚像素触点可命中）。
 */
export function billboardContentUV(
  item: Scene['items'][number] & { renderMode: 'billboard' },
  p: Vec2,
): { cx: number; cy: number } | null {
  const widthPx = item.wPx;
  const aspect = item.aspectPx ?? 1;
  const heightPx = widthPx / (aspect > 0 ? aspect : 1);
  const anx = Math.min(Math.max(item.anchorX ?? 0.5, 0), 1);
  const any = Math.min(Math.max(item.anchorY ?? 1, 0), 1);
  const gy = item.y - (item.liftPx ?? 0);
  const rot = item.rotationDeg ?? 0;
  const flipped = item.flipX === true;
  const axEff = flipped ? 1 - anx : anx;
  let lx: number;
  let ly: number;
  if (rot === 0) {
    // 轴对齐（flipX 一并在此收口）：lx/ly 直接反解为**内容像素坐标**——
    // flipX 正向渲染 p.x = x + axEff·w − u（内容镜像），故 u = x − p.x + axEff·w；
    // 未翻转 p.x = (x − anx·w) + u → u = p.x − x + anx·w（anx === axEff）。
    // 与引擎 hitTestItem 同分支结构（rot=0 未翻转用 anx；其余用 axEff），锚点
    // 任意值下精确（不走"显示 x 取镜像"的 shortcut——那只在 anchorX=0.5 成立）。
    lx = flipped ? item.x - p.x + axEff * widthPx : p.x - (item.x - anx * widthPx);
    ly = p.y - (gy - any * heightPx);
  } else {
    // 旋转：与引擎逆变换同式（R(−θ) 转置 + 锚点像素加回，锚点取翻转语义；
    // 引擎式里 flipped 取 -mx 已完成内容镜像——lx 直接就是内容像素坐标）
    const rx = p.x - item.x;
    const ry = p.y - gy;
    const rad = (rot * Math.PI) / 180;
    const c = Math.cos(rad);
    const s = Math.sin(rad);
    const mx = rx * c + ry * s; // 逆旋转 R(−θ)：[c,−s;s,c]⁻¹ = 转置
    const my = -rx * s + ry * c;
    lx = (flipped ? -mx : mx) + axEff * widthPx;
    ly = my + any * heightPx;
  }
  if (lx < -0.5 || lx > widthPx + 0.5 || ly < -0.5 || ly > heightPx + 0.5) return null;
  return {
    cx: lx / widthPx,
    cy: ly / heightPx,
  };
}

/* ==================== decal：命中点 → 内容归一坐标 ==================== */

/**
 * decal 命中点 → 内容归一坐标（cx,cy ∈ [0,1]，相对 UV 外接矩形）。
 * 引擎 hitTestItem 的 decal 矩形判定在 rotationDeg≠0 时取**旋转外接矩形**
 * （保守超集）——本函数不做外接矩形预判，只做 R(−θ) 逆映射：指针反解回
 * UV 域局部坐标（绕锚点逆旋转），内容轴 = 未旋转的 UV 矩形轴；矩形内
 * （[0,w]×[0,h]，含 EPS_UV 边界带与引擎一致）给出 cx,cy，矩形外 null。
 * 顺带收益：外接矩形四角的"空隙误中"被掩膜拒收（超集收紧回真旋转矩形）。
 */
export function decalContentUV(
  item: Scene['items'][number] & { renderMode?: 'decal'; faceId: FaceId; u: number; v: number; w: number; h: number; rotationDeg: number },
  p: Vec2,
  hInv: readonly number[],
  epsUv: number,
): { cx: number; cy: number } | null {
  const r = applyH(hInv as never, p.x, p.y); // 齐次反解：指针 → UV 域
  if (!Number.isFinite(r.x) || !Number.isFinite(r.y)) return null;
  const rad = (item.rotationDeg ?? 0) * (Math.PI / 180);
  const c = Math.cos(rad);
  const s = Math.sin(rad);
  // 指针 UV − 锚点 → 未旋转局部系（R(−θ)：引擎 clamp.ts 顺时针约定的逆）
  const du = r.x - item.u;
  const dv = r.y - item.v;
  const lx = du * c + dv * s;
  const ly = -du * s + dv * c;
  if (lx < -epsUv || lx > item.w + epsUv || ly < -epsUv || ly > item.h + epsUv) return null;
  return { cx: lx / item.w, cy: ly / item.h };
}

/* ==================== 掩膜查询 + 候选收窄主入口 ==================== */

/**
 * 掩膜点查询（cx,cy ∈ [0,1]）：双线性采样 alpha 下采样图，>0 即有内容。
 * 越界（cx/cy 因 −0.5px 容差略越 [0,1]）钳到边缘采样——边缘带按内容边缘语义。
 */
export function maskHasContent(mask: SpriteHitMask, cx: number, cy: number): boolean {
  const x = Math.min(mask.gw - 1, Math.max(0, Math.floor(cx * mask.gw)));
  const y = Math.min(mask.gh - 1, Math.max(0, Math.floor(cy * mask.gh)));
  return mask.cells[y * mask.gw + x]! > 0;
}

/**
 * 内容感知物品拾取：引擎矩形语义的**透明拒收**收窄层。
 *
 * 流程（复用引擎矩形判定，零数学复制）：
 *  1. 对**全量 drawOrder** 跑一次引擎 hitTestItem 得首候选；候选无掩膜（未加载/
 *     色块轨）→ 矩形命中即返回（所见即所点，与修前逐位一致）；
 *  2. 有掩膜 → 命中点按内容归一坐标采样：有内容 → 返回该候选；
 *  3. 透明 → 把该候选从 drawOrder 剔除，重新走引擎 hitTestItem——递归到命中
 *     （下一层物品）或 null（全数透明拒收：点空白清选语义成立）。
 * 递归深度 ≤ drawOrder 长度，每次剔除一个候选（noUncheckedIndexedAccess 下
 * slice 重组，命中路径只发生一次，非命中路径每层 O(n) 一次数组复制可接受）。
 */
export function hitTestItemContentAware(
  p: Vec2,
  scene: Scene,
  drawOrder: readonly string[],
  faces: Record<FaceId, import('./constraints').Face>,
): string | null {
  let remaining = drawOrder;
  for (;;) {
    const hitId = hitTestItem(p, scene, remaining, faces);
    if (hitId === null) return null;
    const item = scene.items.find((it) => it.id === hitId);
    if (item === undefined) return hitId; // 防御：与引擎同款跳过语义不可能到这
    const mask = getSpriteHitMask(item.assetId);
    if (mask === null) return hitId; // 无掩膜：矩形语义原样（色块轨/未加载）
    let uv: { cx: number; cy: number } | null;
    if (item.renderMode === 'billboard') {
      uv = billboardContentUV(item, p);
    } else {
      const f = faces[item.faceId];
      if (f === undefined) return hitId; // 脏数据防御：与引擎跳过语义一致
      uv = decalContentUV(item, p, f.hInv, EPS_UV); // 引擎同款 UV 容差（§4.9 政策表）
    }
    if (uv === null) return hitId; // 矩形容差带内的边缘点（掩膜采样点略越界）
    if (maskHasContent(mask, uv.cx, uv.cy)) return hitId;
    // 透明拒收：剔除该候选，继续找下一层（用户看到的是更远物品的内容）
    const idx = remaining.indexOf(hitId);
    remaining = idx < 0 ? [] : [...remaining.slice(0, idx), ...remaining.slice(idx + 1)];
  }
}
