/** 深度排序（docs/07 §4.8）。owner: A4
 *  【自由贴纸模式 2026-11-05】billboard（自由贴纸）深度键改为 2 + y/720
 *  （着地点设计画布 y；y 大=近=后绘，遮挡按屏幕 y 自动判定）；decal 路径逐位
 *  不变。BILLBOARD_STANDING_OFFSET（旧 G4-P1-3 立式层偏移，UV 中心锚语义）
 *  随 billboard 脱离三面约束退役——自由贴纸不再有 UV footprint。 */
import { EPS_DEPTH } from '../geometry/eps';
import { designCanvas } from '../types';
import type { DecalItem, Face, FaceId, FaceKind, Scene, SceneItem } from '../types';

/** 挂画/墙装装饰层标签（§4.8：该层 depthKey += EPS_DEPTH，恒后于墙基底绘制） */
const WALL_MOUNT_LAYER_TAG = 'wall-mount-layer';
/** zBias 钳制界（§4.8：整数档钳 ±64，1 档压制面内 dFace 全程）。只钳不取整：
 *  zBias 契约为整数（§3.1），取整会静默改值掩盖上游 bug，非整数输入排序仍确定。 */
const Z_BIAS_LIMIT = 64;

/**
 * UV 域矩形区间（u0<u1, v0<v1）。
 * 为什么不复用 collision 的 RectUv：§2.2 依赖纪律禁止六模块横向 import（depth 不得
 * import collision），形状同构的类型在本模块独立声明，协作数据由 pipeline 传递。
 */
export interface FootprintUv {
  readonly u0: number; readonly v0: number;
  readonly u1: number; readonly v1: number;
}

/**
 * 物品 UV 外接矩形 footprint（§4.3：(u,v) 为左下锚点、w,h>0 → 四角=[u,u+w]×[v,v+h]）。
 * depthKey/有效近缘都从 footprint 派生（§3.5：派生量每帧重算，不持久化）。
 * decal 专用（billboard 无 UV footprint——自由贴纸位姿域是画布 px）。
 */
export function footprintOf(item: DecalItem): FootprintUv {
  return { u0: item.u, v0: item.v, u1: item.u + item.w, v1: item.v + item.h };
}

/**
 * 有效深度参考点（§4.8"大件有效近缘"；decal 专用）：
 * 地面取 (min u, min v)（等 u+v 线为等深线，近缘=左下角）、墙面取 (min u, ...)
 * （墙面深度只沿 u 变化，§3.2）——与历史行为逐位一致。
 * 单物品的 footprint 各轴 min 恰为左下锚点 (u,v)，两种面别返回同值；
 * faceKind 形参保留为扩展点——多占位/组合体（§4.8"多占位/组合体取有效近缘"）接入
 * 时近缘需按面别对多成员 footprint 分别取 min，届时在本函数内扩展而非改调用方。
 */
export function effectiveNearEdge(item: DecalItem, _faceKind: FaceKind): { u: number; v: number } {
  const fp = footprintOf(item); // decal：单物品左下角天然是近缘（任务契约）
  return { u: fp.u0, v: fp.v0 };
}

/**
 * 深度键（小=远）：
 * - decal：depthKey = faceDepth + dFace (+ 挂画 ε)。
 *   · 墙面 dFace = 1 − u_ref（u=1 内角侧最远，§4.8 深度约定）；
 *   · 地面 dFace = 1 − (u_ref+v_ref)/2（菱形面等 u+v 线为等深线，§3.2）；
 *   · tags 含 'wall-mount-layer' +EPS_DEPTH（挂画层恒后于墙基底；ε=1e-3 ≪ 层间隙 1，
 *     不可能越层，§4.8 边界情况）。
 * - billboard（自由贴纸）：depthKey = 2 + y/720——y=着地点设计画布 y，
 *   y 大=靠屏幕下方=近=后绘（"越靠下越靠前"的遮挡直觉）；键域 [2,3] 与地面
 *   decal [2,3] 同域（重叠时按 y 排），墙层 decal [0,1] 恒先（见 computeDrawOrder
 *   的 layer 位次）。liftPx/zBias 不进键（纯渲染偏移/档位归排序元组其他位次）。
 * decal 分支的浮点运算路径与 G4-P1-3 之前逐位一致（铁律 2：既有 golden 全为 decal）。
 */
export function computeDepthKey(item: SceneItem, f: Face): number {
  if (item.renderMode === 'billboard') {
    return 2 + item.y / designCanvas().height; // 【2026-11-10 画布参数化】除数=当前文档画布高
  }
  const ref = effectiveNearEdge(item, f.kind);
  const dFace = f.kind === 'wall' ? 1 - ref.u : 1 - (ref.u + ref.v) / 2;
  const eps = item.tags?.includes(WALL_MOUNT_LAYER_TAG) ? EPS_DEPTH : 0;
  return f.faceDepth + dFace + eps;
}

/**
 * 绘制序（远→近）：排序键元组 (layer, zBias, depthKey, insertIndex) 升序；
 * layer：decal=faceDepth≥2?1:0（墙层 0 / 地面层 1，OQ-7 zBias 面内局部）；
 * billboard（自由贴纸）恒 layer 1（画布域贴纸）——墙层 decal（layer 0，键 [0,1]）
 * 恒先于 billboard（键 [2,3]）✓；billboard 与地面 decal 同 layer 同键域 [2,3]，
 * 重叠时按 y 排（y 大=近=后绘，遮挡直觉正确）。
 * 稳定：同键保持场景插入序（显式 insertIndex 末位键，不依赖 sort 实现的稳定性）。
 *
 * 防御：decal 的 faceId 不在 faces（脏数据/换面中间态）→ 该物品视为"排最后且被
 * 忽略"——从绘制序中剔除而非抛错：深度排序在渲染路径上（§2.4 阶段⑦），单件脏
 * 数据不应阻断整帧输出；被剔除者自然不会被绘制（等效排在末尾被覆盖）。
 * billboard 无 faceId（画布域位姿），不查 faces。
 */
export function computeDrawOrder(scene: Scene, faces: Record<FaceId, Face>): readonly string[] {
  interface OrderKey {
    id: string;
    layer: number;      // 墙层 0 / 地面层 1（billboard 恒 1）：层间隙由键域保证（§4.8）
    zBias: number;      // 面内局部档，钳 ±64（billboard：y 键之上的置顶/置底档）
    depthKey: number;   // decal=faceDepth + dFace (+挂画 ε)；billboard=2 + y/720
    insertIndex: number; // 场景 items 数组下标（末位稳定键）
  }
  const keys: OrderKey[] = [];
  // 【性能·C1】keys 预分配精确容量 + 深度键内联计算：原实现对每物品调
  // computeDepthKey（→ effectiveNearEdge → footprintOf，各分配一个临时对象），
  // 100 物品 × 每帧 = 每帧 ~300 个短命对象纯为取 (u,v,标签)。
  // 内联后逐位同值：decal 的参考点=(item.u,item.v)（effectiveNearEdge 对 decal 恒返
  // 左下角，见其注释）、billboard 的键=2 + y/720（与 computeDepthKey 同式）、
  // dFace 按 f.kind 同式、tags 含 'wall-mount-layer' 同判——只是去掉对象打包/解包，
  // 数学路径与浮点次序完全一致（P4 逐位一致仍成立）。
  for (let insertIndex = 0; insertIndex < scene.items.length; insertIndex++) {
    const item = scene.items[insertIndex]!;
    /* 【自由贴纸模式】billboard 分支：画布域深度键 2 + y/720（见 computeDepthKey
     * 注释——墙层 decal [0,1] 恒先、地面 decal [2,3] 同域按 y 排）；zBias/insertIndex
     * 位次不变。 */
    if (item.renderMode === 'billboard') {
      keys.push({
        id: item.id,
        layer: 1,
        zBias: Math.max(-Z_BIAS_LIMIT, Math.min(Z_BIAS_LIMIT, item.zBias ?? 0)),
        depthKey: 2 + item.y / designCanvas().height,
        insertIndex,
      });
      continue;
    }
    const f = faces[item.faceId];
    if (!f) continue; // 见函数注释：未知面防御性忽略
    // depthKey = faceDepth + dFace（+挂画 ε）——与 computeDepthKey 同式内联；
    // decal 分支逐位保持历史近缘语义（refU/refV 直接取锚点，无额外算术）。
    const refU = item.u;
    const refV = item.v;
    const dFace = f.kind === 'wall' ? 1 - refU : 1 - (refU + refV) / 2;
    const eps = item.tags?.includes(WALL_MOUNT_LAYER_TAG) ? EPS_DEPTH : 0;
    keys.push({
      id: item.id,
      layer: f.faceDepth >= 2 ? 1 : 0,
      zBias: Math.max(-Z_BIAS_LIMIT, Math.min(Z_BIAS_LIMIT, item.zBias ?? 0)),
      depthKey: f.faceDepth + dFace + eps,
      insertIndex,
    });
  }

  // 元组逐级比较升序 = 绘制序（先远后近）。zBias 整数步长 1 ≫ dFace 值域 1.0 内的
  // 连续差异（§4.8），故 zBias 位次天然压制 depthKey 位次；insertIndex 兜底保证
  // 严格全序（无相等键 → 与 sort 稳定性无关的确定性输出）。
  keys.sort((p, q) => {
    if (p.layer !== q.layer) return p.layer - q.layer;
    if (p.zBias !== q.zBias) return p.zBias - q.zBias;
    if (p.depthKey !== q.depthKey) return p.depthKey - q.depthKey;
    return p.insertIndex - q.insertIndex;
  });
  // 【性能·C1】返回序只含 id：原 map((k)=>k.id) 再分配一个数组——push 到可变
  // 数组长度的成本相同但少一次中间闭包；输出类型不变（readonly string[]）。
  const order: string[] = new Array<string>(keys.length);
  for (let i = 0; i < keys.length; i++) order[i] = keys[i]!.id;
  return order;
}
