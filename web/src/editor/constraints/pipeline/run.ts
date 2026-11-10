/** 每帧七阶段管线编排与集成（docs/07 §2.4/§3.6/§5.1/§5.2）。owner: B4（Wave 2）——全引擎收官模块
 *
 * 职责：把九个已交付模块按 §2.4 固定顺序串成每帧管线——
 *  ① 目标位姿（screenToUv 反解 + B1 w 守卫，物品中心跟随指针）
 *  ② mountType 白名单（异常数据防御，§5.1 阶段 1）
 *  ③ solveSnap（strong 级，可被 ④ 覆盖；§4.4）
 *  ④ clampToFace（required 一票否决；§4.3）
 *  ⑤ 联动传播 propagate + 逐子物 clamp（§4.6）
 *  ⑥ 深度排序 computeDrawOrder（§4.8）
 *  ⑦ 投影输出 RenderPacket（uvToScreen × 绘制序）
 *  【精简 2026-11-05·刀2】碰撞阶段（原 ⑤ resolveCollision，§4.5）已删：软碰撞
 *  不改位姿、硬推离与"自动排列"同属自动摆放语义，归用户品味（用户裁决）。
 * 首尾各一道 validateRequired 断言（无 drag 帧入口断言 / drag 帧收尾断言），
 * 任一 required 违例 → 整帧回滚 lastValid（§5.1 回滚点 R1："本次 pointermove 前的
 * 上一合法帧"）。
 *
 * 确定性（ADR-5/铁律 2）：无随机源、无时钟；全部遍历序固定；同 (ctx, lastValid)
 * 两次调用输出逐位一致（snap 无跨帧状态，刀4 去状态化——solveSnap 是纯函数）。
 */
import type {
  DecalItem,
  DragCtx,
  Face,
  FaceId,
  GuideLine,
  HighlightKind,
  PipelineContext,
  PipelineResult,
  RenderItemPacket,
  RenderPacket,
  Scene,
  SceneItem,
  SnapResult,
  Snapshot,
  Vec2,
} from '../types';
import { designCanvas } from '../types';
import { EPS_UV } from '../geometry/eps';
import { applyH } from '../geometry/homography';
import { EPS_DEPTH } from '../geometry/eps';
import { anchorPoint, centeredRotationAnchor, clampToFace } from '../constraints/clamp';
import { isMountAllowed } from '../constraints/mount';
import { validateRequired } from '../constraints/validate';
import { solveSnap } from '../snap/solve';
import { buildPropagationGraph, propagate } from '../relations/graph';
import { computeDrawOrder } from '../depth/depth';

/* ==================== 常量与跨帧状态 ==================== */

/** 探测点序契约（§4.4/B3 警告）：probePtsScreen[i] 对应 dragged footprint 锚角
 *  [ll, lr, ur, ul, center]——与 snap/solve.ts 的 PROBE_ANCHORS 严格同序，
 *  由本管线构造 DragCtx 时固化（宿主不参与，避免两端各写一份顺序约定）。 */
const PROBE_ANCHORS = ['ll', 'lr', 'ur', 'ul', 'center'] as const;

/** B1 警告的 w 幅值守卫系数：|w| < 0.05 × |面质心基准 w| → 反解目标无效。
 *  为什么需要：applyH(hInv,·) 在消失线另一侧 w 变号，反解出的 (u,v) 是镜像坐标，
 *  数值上"看起来合法"（有限、甚至可能落进 [0,1]），唯有 w 符号/幅值可辨；
 *  幅值下限防的是"贴着消失线、比例尺 1/w² 爆炸"的病态反解（§4.1 判据③的帧内等价物）。 */
const W_GUARD_RATIO = 0.05;

/* ==================== 几何辅助 ==================== */

/**
 * 带守卫的屏幕→UV 反解（B1 警告的落地，§4.1）：
 * 以面 quad 质心（凸性保证在面内、quad 的像有界 ⇒ 面内 w 恒非零不变号）处的 w
 * 为"正面基准"，指针反解结果需同时满足：两分量有限、与基准同号、幅值 ≥ 5% 基准。
 * 任一不满足 → 返回 null（调用方按"无效目标"处理，保持物品上一帧位姿）。
 *
 * 导出原因：rebindFace（§5.2 换绑）对落点做同一反解，共用同一守卫语义，
 * 避免两处各写一份阈值/基准定义而漂移。
 */
export function screenToUvGuarded(f: Face, p: Vec2): Vec2 | null {
  // 面质心基准 w：四角均值（凸四边形质心必在面内）
  const q = f.quad;
  const cx = (q[0]!.x + q[1]!.x + q[2]!.x + q[3]!.x) / 4;
  const cy = (q[0]!.y + q[1]!.y + q[2]!.y + q[3]!.y) / 4;
  const base = applyH(f.hInv, cx, cy);
  const r = applyH(f.hInv, p.x, p.y);
  if (!Number.isFinite(r.x) || !Number.isFinite(r.y)) return null; // §4.9 不放 NaN
  if (!Number.isFinite(base.w) || base.w === 0) return null; // 病态面（构造期本应拦截）
  if (Math.sign(r.w) !== Math.sign(base.w)) return null; // 消失线另一侧：镜像坐标
  if (Math.abs(r.w) < W_GUARD_RATIO * Math.abs(base.w)) return null; // 贴消失线：病态反解
  return { x: r.x, y: r.y };
}

/**
 * 同面参考物（③ snap 专用）：同面、非自身、非锁定（§3.1 locked 不参与 snap）。
 * 【精简 2026-11-05·刀2】原"③⑤共用"（⑤ collision）已随碰撞阶段删除收窄为
 * ③ 专用；过滤语义不变。
 * 【精简 2026-11-05·盛放拆除】原盛放血缘剔除（placementKinIds：拖桌不吸桌上的
 * 杯）已随 placement 退役删除——参考物过滤只剩同面/非自身/非锁定三条件。
 * 【自由贴纸模式 2026-11-05】billboard 自由贴纸剔除：吸附是三面 UV 域语义，
 * billboard 无面无 UV 位姿，不参与（调用方 dragged 为 billboard 时根本不入
 * snap 路径——dragFrame 早退分支）。
 *
 * 【性能·C1】结果数组复用（调用方传入 + length=0 重填）。剩余纯计算（遍历 +
 * 比较）是数据量下界，无法再省而不改语义。
 */
function sameFaceRefsInto(
  scene: Scene,
  dragged: DecalItem,
  out: DecalItem[],
): void {
  out.length = 0;
  for (const it of scene.items) {
    if (it.renderMode === 'billboard') continue; // 自由贴纸：无面概念，不入 snap 参考
    if (it.faceId === dragged.faceId && it.id !== dragged.id && !it.locked) {
      out.push(it);
    }
  }
}

/* 【性能·C1】跨帧复用容器（§3.5 合法：容器不是"派生量缓存"而是分配复用——
 * 内容每帧从当前 scene 全量重算，帧首即被覆写，绝不跨帧读取旧值）。
 * 为什么放模块级：dragFrame 每帧一次调用，容器若放函数内联作用域就退化回
 * 每帧分配。单线程假设：宿主每帧串行调用（§3.6）。 */
const scratchSameFace: DecalItem[] = [];
function reuseSameFace(): DecalItem[] {
  return scratchSameFace;
}

/* 【性能·C1】传播图缓存（§4.6"仅拓扑变更时调用，每帧不重建"的落地，见 ⑤ 注释）：
 * 单槽缓存以 (scene.id + items 数组引用) 为键——immutable 更新
 * 风格下拓扑变更必然换数组引用；图对消费方只读。缓存的是"版本化派生量"
 * （拓扑结构的派生），符合 §3.5 缓存政策；不缓存任何位姿类状态。
 * 【精简 2026-11-05·刀3】connectorsRef 指纹已随 Connector 组删除移除。
 * 【精简 2026-11-05·盛放拆除】slotsRef 指纹已随 Scene.slots 退役移除。 */
const graphCache: {
  sceneId: string | null;
  itemsRef: readonly SceneItem[] | null;
  graph: ReturnType<typeof buildPropagationGraph> | null;
} = { sceneId: null, itemsRef: null, graph: null };

function propagationGraphFor(scene: Scene): ReturnType<typeof buildPropagationGraph> {
  if (
    graphCache.graph !== null &&
    graphCache.sceneId === scene.id &&
    graphCache.itemsRef === scene.items
  ) {
    return graphCache.graph; // 拓扑未变：同图复用（§3.5 版本化派生量缓存）
  }
  const g = buildPropagationGraph(scene);
  graphCache.sceneId = scene.id;
  graphCache.itemsRef = scene.items;
  graphCache.graph = g;
  return g;
}

/* ==================== 投影输出（§2.4 阶段⑥⑦·旧⑦⑧顺移） ==================== */

/**
 * RenderPacket 组装：items 按 computeDrawOrder 绘制序（远→近，数组尾=最近），
 * cornersScreen 为 footprint 四角经 applyH(face.h) 投影——四角序沿用 §3.1 Quad
 * 契约的 UV 参数序 (0,0)(1,0)(1,1)(0,1)（ll→lr→ur→ul），渲染端与几何端共用一种序。
 * drawOrder 已剔除 faceId 无效的物品（depth 模块防御），此处不再重复防御。
 *
 * 【性能·C1】原实现：① 每物品经 byId.get 的 Map 已可，但 depthKey 走
 * computeDepthKey（→ effectiveNearEdge → footprintOf 两个临时对象/物品）；
 * ② 每物品建一个 proj 闭包 + 4 次 applyH 各分配 {x,y,w}（w 分量渲染不用）。
 * 100 物品/帧 ≈ 400 个投影临时对象 + 100 闭包 + 200 近缘临时对象——是剖析中
 * 投影阶段 27% 与帧均 405KB 分配（GC 抖动 → P95 尾部）的主力。改为：
 * - byId Map 一次构建后按 id 直取（O(1)，原有）；
 * - 深度键与 depth.ts 同式内联（near=左下角，见 depth.ts computeDrawOrder 注释）；
 * - applyH 标量展开（分子分母同序，逐位一致），只留必需的 {x,y} 四角对象。
 */
function buildRenderPacket(
  scene: Scene,
  faces: Record<FaceId, Face>,
  frameId: number,
  highlights: readonly HighlightKind[],
  guides: readonly GuideLine[] = [],   // §4.4 第二遍产物透传（契约补，C2 报告缺口）
): RenderPacket {
  const byId = new Map<string, SceneItem>();
  for (const it of scene.items) byId.set(it.id, it);
  const order = computeDrawOrder(scene, faces);
  const items: RenderItemPacket[] = new Array(order.length);
  for (let k = 0; k < order.length; k++) {
    const id = order[k]!;
    const it = byId.get(id)!; // drawOrder 只含 scene.items 中的 id（computeDrawOrder 契约）
    /* 【自由贴纸模式 2026-11-05】billboard 投影分支（早于 face 查找——billboard
     * 无 faceId，画布域位姿不依赖三面几何）：
     * 着地点屏幕位 = (x, y − liftPx)（liftPx 纯渲染抬升，见 SceneItemBase 注释）；
     * 显示宽 = wPx（真源直读，不再经 UV 比例尺换算）；显示高 = 宽 ÷ aspectPx
     * （缺省 1）；显示矩形左上 = 着地点 − (anchorX×宽, anchorY×高)（缺省
     * (0.5,1) 底边中点）。深度键 = 2 + y/720（见 depth.ts computeDepthKey 注释）。
     * cornersScreen = 竖立屏幕矩形四角（tl/tr/br/bl），宿主 drawImage 直绘。 */
    if (it.renderMode === 'billboard') {
      const widthPx = it.wPx;
      const aspect = it.aspectPx ?? 1;
      const heightPx = widthPx / (aspect > 0 ? aspect : 1);
      const anx = Math.min(Math.max(it.anchorX ?? 0.5, 0), 1);
      const any = Math.min(Math.max(it.anchorY ?? 1, 0), 1);
      // 【K 2026-11-05】flipX 镜像语义：翻转后着地像素 = (1−anchorX, anchorY)——
      // 显示矩形左上随 anchorXeff 平移（未翻转时 axEff===anx，逐位不变）
      const axEff = it.flipX === true ? 1 - anx : anx;
      const gx = it.x;
      const gy = it.y - (it.liftPx ?? 0);
      const tlx = gx - axEff * widthPx;
      const tly = gy - any * heightPx;
      const cornersScreen = new Array<Vec2>(4);
      cornersScreen[0] = { x: tlx, y: tly };
      cornersScreen[1] = { x: tlx + widthPx, y: tly };
      cornersScreen[2] = { x: tlx + widthPx, y: tly + heightPx };
      cornersScreen[3] = { x: tlx, y: tly + heightPx };
      items[k] = {
        itemId: id,
        cornersScreen: cornersScreen as unknown as [Vec2, Vec2, Vec2, Vec2],
        depthKey: 2 + it.y / designCanvas().height,
        billboard: {
          anchorScreen: { x: gx, y: gy },
          widthPx,
          heightPx,
          topLeftScreen: { x: tlx, y: tly },
        },
      };
      continue;
    }
    const f = faces[it.faceId]!;
    const h = f.h;
    // 深度键内联：与 computeDepthKey 逐位同式（§4.8；decal 近缘=左下角锚点）。
    // 【E3 旋转论证】rotationDeg 不进深度键——§4.8 近缘语义是"UV 包围盒左下"，
    // 而旋转约定（clamp.ts rotFootprintAabb）以**锚点 (u,v) 为不动点**，旋转后
    // 物品的 UV 外接矩形左下角虽然会变，但位姿真源锚点不变 ⇒ 近缘语义仍取
    // UV 锚点（任务书 §4.8"旋转不改变近缘语义——近缘仍取 UV 包围盒左下"的
    // 落地解释：以位姿真源锚点为近缘，即旋转前的包围盒左下；旋转可见性全部
    // 归投影四角表达，深度键逐位稳定还保证旋转编辑不引发绘制序抖动）。
    // （【自由贴纸模式】原 G4-P1-3 billboard 深度段（中心锚+立式层偏移）已随
    // billboard 脱离三面约束退役——自由贴纸键=2+y/720，见上方 billboard 分支。）
    const refU = it.u;
    const refV = it.v;
    const dFace = f.kind === 'wall' ? 1 - refU : 1 - (refU + refV) / 2;
    const depthKey = f.faceDepth + dFace + (it.tags?.includes('wall-mount-layer') ? EPS_DEPTH : 0);
    // 四角投影标量展开（applyH 同式；UV 角序 (0,0)(1,0)(1,1)(0,1)，§3.1 Quad 契约）。
    // 【E3 旋转接线】rotationDeg≠0 时四角 = 锚点 + R(θ)·局部四角再投影（旋转可见性
    // 的核心：cornersScreen 契约不变——仍是四角屏幕点，但四角是旋转矩形的真角而非
    // 外接矩形角）；θ=0 走原轴对齐路径逐位不变（分支而非统一式：R·局部角在 θ=0
    // 虽数学相等，但浮点运算序不同，铁律 2 要求缺省路径逐位守护 golden 基线）。
    // 旋转式与 clamp.rotFootprintAabb 同一约定（顺时针为正，UV 平面内）：
    // R(θ)·(x,y) = (x·cosθ + y·sinθ, −x·sinθ + y·cosθ)。
    const h6 = h[6]!, h7 = h[7]!, h8 = h[8]!;
    const cornersScreen = new Array<Vec2>(4);
    if ((it.rotationDeg ?? 0) === 0) { // G1-P2-5：缺字段旧档判空，防 NaN 四角
      const u1 = it.u + it.w;
      const v1 = it.v + it.h;
      const project = (x: number, y: number): Vec2 => {
        const w = h6 * x + h7 * y + h8;
        return { x: (h[0]! * x + h[1]! * y + h[2]!) / w, y: (h[3]! * x + h[4]! * y + h[5]!) / w };
      };
      cornersScreen[0] = project(it.u, it.v);
      cornersScreen[1] = project(u1, it.v);
      cornersScreen[2] = project(u1, v1);
      cornersScreen[3] = project(it.u, v1);
    } else {
      const rad = (it.rotationDeg * Math.PI) / 180;
      const c = Math.cos(rad);
      const s = Math.sin(rad);
      const wC = it.w * c;
      const wS = it.w * s;
      const hC = it.h * c;
      const hS = it.h * s;
      // 四局部角 (0,0)(w,0)(w,h)(0,h) 旋转后加锚点（与 Quad 角序一一对应）
      const px = [it.u, it.u + wC, it.u + wC + hS, it.u + hS];
      const py = [it.v, it.v - wS, it.v - wS + hC, it.v + hC];
      const project = (x: number, y: number): Vec2 => {
        const w = h6 * x + h7 * y + h8;
        return { x: (h[0]! * x + h[1]! * y + h[2]!) / w, y: (h[3]! * x + h[4]! * y + h[5]!) / w };
      };
      cornersScreen[0] = project(px[0]!, py[0]!);
      cornersScreen[1] = project(px[1]!, py[1]!);
      cornersScreen[2] = project(px[2]!, py[2]!);
      cornersScreen[3] = project(px[3]!, py[3]!);
    }
    items[k] = {
      itemId: id,
      cornersScreen: cornersScreen as unknown as [Vec2, Vec2, Vec2, Vec2],
      depthKey,
    };
  }
  return { frameId, items, highlights, guides };
}

/* ==================== 回滚（§5.1 R1） ==================== */

/**
 * 整帧拒绝：返回上一合法快照的 scene、其渲染（frameId=该快照 seq，宿主可据此
 * 判定"这一帧什么都没发生"），lastValid 原样透传（seq 不变）。
 * 拖拽全程不回弹、不产出中间态（§5.1）——拒绝 = 本帧丢弃，物品停在 lastValid 位姿。
 */
function rollback(ctx: PipelineContext, lastValid: Snapshot): PipelineResult {
  return {
    scene: lastValid.scene,
    render: buildRenderPacket(lastValid.scene, ctx.faces, lastValid.seq, []),
    lastValid,
  };
}

/* ==================== 无 drag 帧（静止断言帧） ==================== */

/**
 * 静止帧：宿主未在拖拽（ctx.drag===null），管线退化为"required 断言 + 重投影"。
 * - 断言失败 → 回滚（与 drag 帧同一 R1 语义：脏场景绝不进入渲染）；
 * - 通过 → 原样采用 ctx.scene，lastValid.scene 指向它但 **seq 不 bump**：
 *   seq 语义是"发生了合法变更"的单调计数（§3.1 Snapshot），静止帧没有任何写入，
 *   bump 会让宿主的帧去重/撤销栈把"没动"也当成一次变更。
 */
function staticFrame(ctx: PipelineContext, lastValid: Snapshot): PipelineResult {
  if (validateRequired(ctx.scene, ctx.faces).length > 0) {
    return rollback(ctx, lastValid);
  }
  return {
    scene: ctx.scene,
    render: buildRenderPacket(ctx.scene, ctx.faces, lastValid.seq, []),
    lastValid: { seq: lastValid.seq, scene: ctx.scene },
  };
}

/* ==================== 七阶段 drag 帧（§2.4/§5.1） ==================== */

function dragFrame(ctx: PipelineContext, lastValid: Snapshot): PipelineResult {
  const { scene, faces, options } = ctx;
  const drag = ctx.drag!; // 调用方已按 drag===null 分流（runPipeline 入口）

  // 被拖物查找：不存在（宿主 bug/物品刚被删）或锁定（§5.5"锁定件跳过一切写操作"）
  // → 本帧拒绝。不做更"聪明"的降级：拖拽目标缺失属于宿主状态错乱，静默忽略会掩盖 bug。
  const item = scene.items.find((it) => it.id === drag.itemId);
  if (item === undefined || item.locked) return rollback(ctx, lastValid);

  /* ==================== billboard 自由贴纸分支（2026-11-05 早退） ====================
   * 立式物品脱离三面约束（用户裁决"自由贴纸模式"）：画布任意位置拖放、
   * 着地点=松手位置。七阶段中：
   *  ① 目标：target = pointer——宿主已把抓取偏移合成进喂入指针（pointer=
   *    实际指针+grabOffset=着地点合成位），引擎直接采纳；clamp ∈ [0,1280]×[0,720]
   *    （DESIGN_CANVAS 画布域，无 face 域概念）；
   *  ② mount 白名单：跳过（billboard 无 mountType——无面即无类别-面白名单）；
   *  ③ snap：跳过（V1 无屏幕空间吸附——吸附候选全在面 UV 域/其屏幕投影上生成，
   *    自由贴纸不落面，无域可吸附；留待 V2 需求再扩展）；
   *  ④ face clamp：跳过（无面；画布钳制已并入 ①）；
   *  ⑤ 碰撞/传播：billboard 无 UV footprint、无 placement（盛放已拆）→ 恒等
   *    （传播图仍走恒空缓存路径，管线⑥调用点形状不变）；
   *  ⑥⑦ 深度/投影：billboard 键 = 2 + y/720（见 depth.ts），投影见
   *    buildRenderPacket billboard 分支；guides/highlights 恒空。
   * 收尾 required 断言照常（x/y 画布域 + 全字段有限，见 validate.ts）。 */
  if (item.renderMode === 'billboard') {
    // 【2026-11-10 画布参数化】钳制域 = 当前文档画布（setDesignCanvas 注入）
    const canvas = designCanvas();
    const tx = Math.min(canvas.width, Math.max(0, drag.frame.pointer.x));
    const ty = Math.min(canvas.height, Math.max(0, drag.frame.pointer.y));
    const draggedNew: SceneItem = { ...item, x: tx, y: ty }; // immutable 替换（真源不可变纪律）
    // ⑤ 传播：图恒空（buildPropagationGraph 恒等实现）→ propagate 恒空表（A5 契约）
    const graph = propagationGraphFor(scene);
    if (graph.error !== null) return rollback(ctx, lastValid);
    const itemsAfterDrag: readonly SceneItem[] = scene.items.map((it) =>
      it.id === draggedNew.id ? draggedNew : it,
    );
    const sceneNew: Scene = { ...scene, items: itemsAfterDrag };
    // 收尾断言（§2.4 最后一行）：required 全绿才提交（seq+1 = frameId）
    if (validateRequired(sceneNew, faces).length > 0) return rollback(ctx, lastValid);
    const newSeqBb = lastValid.seq + 1;
    return {
      scene: sceneNew,
      render: buildRenderPacket(sceneNew, faces, newSeqBb, [], []),
      lastValid: { seq: newSeqBb, scene: sceneNew },
    };
  }

  const face = faces[item.faceId];
  if (face === undefined) return rollback(ctx, lastValid); // faceId 脏数据：无面可依

  /* ① 目标位姿（§3.5"禁止位置累积"：每帧由指针一次性反解，不做跨帧 +=）
   *    拖拽锚定语义（任务书固化）：物品中心跟随指针——
   *    target(u,v) = 反解结果 − (w/2, h/2)；(u,v) 是左下角锚点（§3.1），故减半宽高。
   *    反解经 B1 w 守卫（screenToUvGuarded）：无效（跨消失线/贴消失线/NaN）→ 沿用
   *    物品现位姿——指针飞出可用域时物品"停在原地"，绝不产生镜像位姿。 */
  let targetU = item.u;
  let targetV = item.v;
  const resolved = screenToUvGuarded(face, drag.frame.pointer);
  if (resolved !== null) {
    targetU = resolved.x - item.w / 2;
    targetV = resolved.y - item.h / 2;
  }

  /* ② mountType 白名单（§5.1 阶段 1）：正常数据下物品必然挂在合法面（载入/落位时
   *    已校验），此处是对"绕过管线写入的脏数据"的帧内防御——不匹配即整帧拒绝，
   *    绝不带着违约位姿继续走 ③–⑦。 */
  if (!isMountAllowed(item.mountType, face.kind)) return rollback(ctx, lastValid);

  /* ③ snap（§4.4，strong 级）：options.snapEnabled 且未按 Ctrl（临时禁用，§5.6）。
   *    DragCtx 装配：dragged=目标位姿下的物品副本（探测点/无效候选剔除都以
   *    "物品现在被拖到哪"为基准，而非拖拽前旧位姿）；probePtsScreen 按 PROBE_ANCHORS
   *    序投影 5 锚点。
   *    nudge 叠加于目标位姿——随后 ④ clamp 一票否决兜底（§4.3 顺序语义）。
   *    【性能·C1】sameFace scratch 用复用容器（见 sameFaceRefsInto 注释）；
   *    probePtsScreen 5 点手写展开（PROBE_ANCHORS.map+闭包 → 顺序数组，
   *    锚点序契约不变）。同输入同输出，仅降分配。 */
  const sameFace = reuseSameFace();
  sameFaceRefsInto(scene, item, sameFace);
  let snapResult: SnapResult | null = null; // guides 透传用（契约补）：保留本帧求解产物
  if (options.snapEnabled && !drag.frame.modifiers.ctrl) {
    const draggedAtTarget: SceneItem = { ...item, u: targetU, v: targetV };
    const probePtsScreen: Vec2[] = new Array(PROBE_ANCHORS.length);
    for (let i = 0; i < PROBE_ANCHORS.length; i++) {
      const p = anchorPoint(draggedAtTarget, PROBE_ANCHORS[i]!);
      const s = applyH(face.h, p.x, p.y);
      probePtsScreen[i] = { x: s.x, y: s.y };
    }
    const snapCtx: DragCtx = {
      dragged: draggedAtTarget,
      face,
      faces,
      sameFaceItems: sameFace,
      probePtsScreen,
      modifiers: { ctrl: drag.frame.modifiers.ctrl }, // 分支内恒 false，原样透传保语义
    };
    const snap = solveSnap(snapCtx);
    targetU += snap.nudge.x;
    targetV += snap.nudge.y;
    snapResult = snap;

  }

  /* ④ clamp（§4.3，required 一票否决）。
   *    区间为空（物品宽/高 > 面）→ null：整帧拒绝（§5.1 R0/R1：保持上一合法
   *    位姿，拖拽中不回弹）。【精简 2026-11-05】advancedMode 居中降级与挂画
   *    高度带已随"自动排列→手动排列"转型删除（用户裁决）：唯一错误=数学上
   *    无意义（出面/NaN），摆放高度归用户品味。
   *    【E3 旋转接线】第 4 参传 item.rotationDeg（§3.1 位姿真源）：
   *    clamp 内部取"原锚点区间 ∩ 旋转 AABB"交集域钳制——旋转后四角在面内
   *    （§4.3）且 required 区间不变量恒成立（validateRequired 契约冻结不读旋转）。
   *    rotationDeg=0 时 clamp 逐位走原路径（铁律 2）。
   *    【自由贴纸模式 2026-11-05】原"billboard 锚点语义"段（立式贴纸以中心点+
   *    极小尺寸走 clampToFace、锚点回推）已随 billboard 早退分支退役——自由
   *    贴纸钳画布域 [0,1280]×[0,720]（分支 ①内），此处恒为 decal footprint 路径。 */
  const clamped = clampToFace(
    { u: targetU, v: targetV, w: item.w, h: item.h },
    face,
    undefined,
    item.rotationDeg,
  );
  if (clamped === null) return rollback(ctx, lastValid);
  const u = clamped.u;
  const v = clamped.v;
  let draggedNew: SceneItem = { ...item, u, v }; // immutable 替换（真源不可变纪律）

  /* ⑤ 联动传播（§4.6）：先把 ①–④ 的最终 dragged 写入 scene 副本（propagate 的
   *    A5 契约：movedIds 物品须已是新位姿，函数只算下游），再沿拓扑序传播。
   *    建图 error（环）→ 拒绝（§4.6"环拒绝必须事务性"）；每个被传播子物再过
   *    clampToFace，null（子物尺寸放不进面等）→ 整帧拒绝——§4.6"联动失败回滚
   *    R1"：联动链动不了就不动，绝不留下中间态。
   *    【性能·C1】传播图缓存：graph.ts 头注约定"仅拓扑变更时调用，每帧不重建
   *    （§4.6）"——图的输入是 items 的 id 集（拓扑结构），与位姿 (u,v) 无关；
   *    拖拽帧只改位姿不改拓扑，同一 scene.id 下逐帧重建是浪费。缓存键做保守
   *    指纹：items 数组的对象引用（被宿主替换/增删即失效——immutable 更新风格下
   *    引用变化是变更的必要信号）。图对象只读消费，复用不产生串扰。确定性：
   *    同 scene 指纹 → 同图 → 同传播结果（§2.6）。
   *    【精简 2026-11-05·刀3】原"⑤前 组路径判定 + moveGroup 整组分支"已随
   *    Connector 组删除退役。
   *    【精简 2026-11-05·盛放拆除】placement 边（唯一边来源）随盛放机制拆除——
   *    本阶段恒为单物路径：图恒空（buildPropagationGraph 恒等实现）、propagate
   *    恒返回空表、下方写回循环不触发（保留调用点与结构，管线⑥形状不变）。 */
  const graph = propagationGraphFor(scene);
  if (graph.error !== null) return rollback(ctx, lastValid);

  /* 【性能·C1】单物路径的 map（全量一份数组，无传播更新时下方写回复用） */
  const itemsAfterDrag: readonly SceneItem[] = scene.items.map((it) =>
    it.id === draggedNew.id ? draggedNew : it,
  );
  /* 【性能·C1】两次 items.map 合一：原实现先 map 出 sceneAfterDrag（全量 110 槽
   * 数组），propagate 后再 map 一遍（又一个全量数组）把子物更新写回——第二次
   * map 在"无传播更新"（被拖物无子物，多数帧）时是纯恒等复制。改为：
   * - 无更新：items 数组直接复用（sceneAfterDrag.items 即最终 items，不再拷）；
   * - 有更新：仅当 map 真的产出不同元素才采用新数组（写回时逐元素判等）。
   * 语义不变：最终 items 元素逐位同值（相同替换规则、相同顺序），Scene 其余
   * 字段浅共享策略与原实现一致（真源不可变纪律靠"不写入"保证，见 A5 注释）。 */
  const sceneAfterDrag: Scene = { ...scene, items: itemsAfterDrag };
  const updates = propagate(graph, sceneAfterDrag, [draggedNew.id]);
  const clampedUpdates = new Map<string, SceneItem>();
  for (const [id, upd] of updates) {
    // Map 迭代序 = propagate 的拓扑插入序 → 确定性（§2.6）
    if (upd.renderMode === 'billboard') continue; // 自由贴纸无面（恒不触发：updates 恒空表）
    const f = faces[upd.faceId];
    if (f === undefined) return rollback(ctx, lastValid); // 脏 faceId 防御
    /* G3-P1-1 修复（开源审计）：传播子物钳制必须传 rotationDeg——两参调用使旋转
     * 子物按未旋转锚点域判合法，旋转 AABB 越面位姿可提交进真源（E3 缺口+
     * 本漏传的组合曾同时绕过 clamp 与 required 两道防线）。与 ④/⑤ 的旋转
     * 交集域语义对齐（clamp.ts 第 4 参契约）。 */
    const c = clampToFace(upd, f, undefined, upd.rotationDeg);
    if (c === null) return rollback(ctx, lastValid);
    clampedUpdates.set(id, { ...upd, u: c.u, v: c.v });
  }
  let itemsNew: readonly SceneItem[];
  if (clampedUpdates.size === 0) {
    itemsNew = itemsAfterDrag; // 无子物更新：恒等，免一次全量 map 拷贝
  } else {
    let changed = false;
    const mapped = new Array<SceneItem>(itemsAfterDrag.length);
    for (let i = 0; i < itemsAfterDrag.length; i++) {
      const it = itemsAfterDrag[i]!;
      const upd = clampedUpdates.get(it.id);
      if (upd !== undefined) {
        mapped[i] = upd;
        changed = true;
      } else {
        mapped[i] = it;
      }
    }
    itemsNew = changed ? mapped : itemsAfterDrag;
  }
  const sceneNew: Scene = { ...sceneAfterDrag, items: itemsNew };

  /* ⑥⑦ 深度 + 投影（§4.8）：高亮装配。
   *    - 【精简 2026-11-05·刀4】snap 高亮（{type:'snap',target}）已删：吸附目标
   *      由 guides 参考线表达（两遍法产物原样透传）；
   *      collision 高亮已随刀2 精简删除；
   *    - 【精简 2026-11-05·盛放拆除】slot-preview 高亮已删（唯一发射方
   *      findDropTargets 随盛放机制整体退役）——drag 帧恒空高亮（渲染反馈全归
   *      guides 与壳自渲染）。 */
  const highlights: HighlightKind[] = [];
  /* guides 透传（契约补）：本帧 snap 求解的第二遍参考线原样带给宿主 */
  const guides = snapResult !== null ? snapResult.guides : [];

  /* 断言收尾（§2.4 最后一行）：required 全绿才提交新 Snapshot（seq+1 = frameId）；
   * 任一违例 → 回滚（渲染 lastValid.scene，frameId=其 seq）。 */
  if (validateRequired(sceneNew, faces).length > 0) return rollback(ctx, lastValid);
  const newSeq = lastValid.seq + 1;
  return {
    scene: sceneNew,
    render: buildRenderPacket(sceneNew, faces, newSeq, highlights, guides),
    lastValid: { seq: newSeq, scene: sceneNew },
  };
}

/* ==================== 管线唯一入口（§3.6 契约，签名不得更改） ==================== */

/**
 * 管线唯一入口（宿主每帧调用）：drag===null 走静止断言帧，否则走七阶段；
 * required 断言失败 → 回滚 lastValid（返回其 scene，渲染其 RenderPacket）；
 * 成功 → 产出新 Snapshot（seq+1，frameId 同步）。跨面换绑 rebindFace 由宿主在
 * pointerup 时调用（§5.2 状态机），换绑结果再经本管线 clamp 落位——不在帧内。
 */
export function runPipeline(ctx: PipelineContext, lastValid: Snapshot): PipelineResult {
  if (ctx.drag === null) return staticFrame(ctx, lastValid);
  return dragFrame(ctx, lastValid);
}

/* ==================== rotate 手势入口（§5.6 拒绝式，E3/E4 接口） ==================== */

/**
 * 旋转拒绝式校验（§5.6"resize/rotate 为拒绝式：四角全部合法才接受，否则保持
 * 原值"）：rotationDeg ← newRotationDeg 后，旋转 footprint 外接矩形是否仍在
 * 面内（clampToFace 旋转交集域非空且**零修正**）。
 * - 合法 → 返回 rotationDeg 已替换的新 DecalItem（其余字段原样，immutable）；
 * - 越面/区间为空/非法输入 → 返回 null（调用方保持原值，§5.6 拒绝式语义）；
 *   传非有限 newRotationDeg 一律 null（§4.9 不放 NaN 进管线）。
 * decal 专用（旋转是三面 UV 域语义。【K 2026-11-05】billboard 旋转已解禁，但
 * 走宿主侧直接提交路径——纯视觉姿态恒合法、无面域可越，不经过本拒绝式函数，
 * 见 types.ts BillboardItem.rotationDeg 注释）。
 *
 * 为什么用 clampToFace 而非裸 rotFootprintAabb 判定：required 区间不变量
 * （validateRequired 按锚点）与旋转 AABB（旋转四角在面内）必须同时成立，
 * 交集域零修正 ⇔ 两者皆成立——与管线 ④ 的合法性定义严格一致（同一函数、
 * 同一域），不会出现"rotateItem 放行、管线 clamp 拉回"的语义分叉。
 *
 * 管线无独立 rotate 手势帧（§5.1 流程无此阶段）：壳层（E4 rotate 手柄）在
 * 手势结束时调用本函数，产物整体写入场景真源——与 §3.1"resize/rotate 拒绝式
 * 校验通过后整体写入"一致。零 DOM、纯函数、确定性。
 */
export function rotateItem(
  item: DecalItem,
  face: Face,
  newRotationDeg: number,
): DecalItem | null {
  if (!Number.isFinite(newRotationDeg)) return null; // §4.9 防御
  const probe = { u: item.u, v: item.v, w: item.w, h: item.h };
  const c = clampToFace(probe, face, undefined, newRotationDeg);
  if (c === null) return null; // 交集区间为空（旋转 AABB 比面大/原矩形比面大）
  // 零修正才接受（§5.6"四角全部合法才接受"）：clamp 拉动了即越面
  if (Math.abs(c.u - item.u) > EPS_UV || Math.abs(c.v - item.v) > EPS_UV) return null;
  return { ...item, rotationDeg: newRotationDeg };
}

/**
 * 绕**视觉中心**旋转（§5.6 拒绝式，宿主 rotate 手柄 UX 落位入口）：
 * rotateItem 的不动点是位姿锚点 (u,v)（左下角）——旋转手柄悬在物品顶边中点，
 * 绕角转的观感是"物品绕远角扫动、不跟手"。本函数用 centeredRotationAnchor
 * （clamp.ts，R(θ) 约定同源）把锚点换算到"中心不动"的等价位姿，再走与
 * rotateItem 逐字相同的 clampToFace 零修正裁决（同一合法性定义，无语义分叉）：
 * - 合法 → 返回锚点+rotationDeg 均已替换的新 DecalItem（视觉中心与旋转前重合）；
 * - 越面/区间为空/非法输入 → null（调用方保持原值）。
 * billboard 自由贴纸不经过本函数（纯视觉姿态恒合法，宿主直接提交，同 rotateItem）。
 */
export function rotateItemAroundCenter(
  item: DecalItem,
  face: Face,
  newRotationDeg: number,
): DecalItem | null {
  if (!Number.isFinite(newRotationDeg)) return null; // §4.9 防御
  const anchor = centeredRotationAnchor(item, newRotationDeg);
  const probe = { u: anchor.u, v: anchor.v, w: item.w, h: item.h };
  const c = clampToFace(probe, face, undefined, newRotationDeg);
  if (c === null) return null;
  // 零修正才接受（同 rotateItem：clamp 拉动了即越面）
  if (Math.abs(c.u - anchor.u) > EPS_UV || Math.abs(c.v - anchor.v) > EPS_UV) return null;
  return { ...item, u: anchor.u, v: anchor.v, rotationDeg: newRotationDeg };
}
