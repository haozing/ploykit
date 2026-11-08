/** 吸附候选生成（docs/07 §4.4）。owner: B3（Wave 2）—— 契约常量 + 候选点生成。
 *  【精简 2026-11-05·刀4】snap 去状态化：gap 等距候选（V1/E1 genGapCandidates）、
 *  盛放槽锚点候选（波 3 磁吸 genSlotCandidates）与滞回锁定一并删除——候选只剩
 *  static（静态线离散点）与 align（同面参考物锚点）两类点对候选 + solve.ts 的
 *  静态线连续投影；SNAP_PROXIMITY_PX 邻近门（G4-P1-1）保留：它是防方向反转的
 *  存留机制（回归测试锁定，tests/unit/snap.test.ts G4-P1-1 用例）。 */
import type { DecalItem, Face, FaceId, Quad, SceneItem, Vec2 } from '../types';
import { applyH } from '../geometry/homography';
import { anchorPoint, type Anchor } from '../constraints/clamp';

/** 屏幕系阈值（体验恒定，§4.4） */
export const SNAP_THRESHOLD_PX = 8;

/**
 * 点对候选的邻接近似界（G4-P1-1）。
 *
 * §4.4 的判轴规则只保证"闭合较小缺口"（|dx|<|dy| → x 轴，否则 y 轴），并不
 * 保证参考点在视觉上邻近：一个 dx 数百 px、dy≈0 的远端静态点会被判成 y 轴候选，
 * 36 个静态点的 y 值因此把全屏切成水平吸引带（探测点只要 dy≤8 就被吸走）。
 * 判轴前要求"较小分量 ≤ 阈值 且 另一轴分量 ≤ 本界"，把点对候选限制在真正
 * 相邻的参考点之间。
 *
 * 取 24px = 3×SNAP_THRESHOLD_PX 的理由：
 *  - 覆盖"两个角/两点看着很近"的手抖与一阶投影换算误差量级；
 *  - 远小于物品典型屏幕尺寸（~50–300px），无关的远端参考点不会进入竞争；
 *  - "贴线但沿另一轴有距离"的合法吸附（如物品吸到很长的墙地交线上任意位置）
 *    由静态线连续投影候选（solve.ts axisGap 路径）承担，该路径不受本门限约束，
 *    因此这里收紧不会削弱长边吸附能力。
 */
export const SNAP_PROXIMITY_PX = 24;

/**
 * 候选参考点（屏幕域）：solveSnap 竞争的基本单元。
 * 为什么带 source/edge 等元数据而不只给坐标：GuideLine 生成（两遍法第二遍）
 * 需要"点的来源"——渲染需要知道静态线原边（全边高亮）或参考物 id（按物品去重）；
 * source 同时是跨帧稳定的来源标识（'static:faceId:edgeIdx' / 'align:itemId:anchor'）。
 */
export interface SnapRefPoint {
  /** 屏幕域坐标（px） */
  readonly screen: Vec2;
  /** 候选类别（刀4 收窄：'static'=静态线离散点 / 'align'=同面参考物锚点） */
  readonly kind: 'static' | 'align';
  /** 来源标识：'static:faceId:edgeIdx' | 'align:itemId:anchor'（GuideLine 通道） */
  readonly source: string;
  /** kind='align' 时的来源物品 id（GuideLine 按物品去重用） */
  readonly itemId?: string;
  /** kind='static' 时的原边两端点（GuideLine 全边高亮判定用） */
  readonly edge?: readonly [Vec2, Vec2];
}

/** 静态线遍历序固定 A→B→C：确定性 tie-break 不依赖 Record 键插入序（§2.6） */
const STATIC_FACE_ORDER: readonly FaceId[] = ['A', 'B', 'C'];
/** 参考物锚点序（与探测点序一致，§4.4：4 角 + 中心） */
const ALIGN_ANCHORS: readonly Anchor[] = ['ll', 'lr', 'ur', 'ul', 'center'];

/**
 * 静态线离散点（§4.4 候选生成——"静态线"条目）：
 * - 每面 quad 的 4 条边（3 面 × 4 = 12 条）。三条共享交线（A/C 左墙地交线、
 *   B/C 右墙地交线、A/B 内竖边）分别是两面 quad 的公共边，天然各出现两次
 *   （来源标识含 faceId，故不去重）；
 * - 每边离散为 [端点, 中点]：两端点 + 中点共 3 点/边，合计 3×4×3 = 36 点；
 * - 全部为屏幕域坐标（quad 本就是屏幕四边形，无需投影）。
 *
 * 地面地平线（horizon）：V1 能力（§6 矩阵），MVP 不生成。
 * 接入点：由 groundClosedFormScale（§4.2，B2）派生 yh，在其上离散端点+中点后
 * 追加到本函数输出（source 建议 'static:horizon'）。
 *
 * 【性能·版本化派生量缓存（§3.5 缓存政策）】36 点只由 faces 的 quad 决定——
 * 是纯粹的"版本化派生量"（quad 变 → quadVersion/quad 引用变 → 缓存失效），
 * 不含任何物品位姿类跨帧状态，属于 §3.5 唯一合法缓存类别。剖析（C1 基准，
 * tests/perf/bench.ts）：solveSnap 占单帧 34%，其中静态点生成每帧重建
 * 36 个对象 + 36 个 source 字符串是稳定热点。键设计：以三个 quad 的对象引用
 * 组成复合键——quad 是 deriveFaces 每次重建的新数组（faces.ts 无 quad 缓存），
 * 引用相等 ⇔ 同一批派生结果；比按 quadVersion 数字做键更严（quadVersion 恒 1，
 * 数字键区分不了不同几何），且单槽缓存（只存最近一份）天然防内存膨胀。
 * 确定性：返回的数组/对象只读使用（solve.ts 不改写），同 faces 同引用返回，
 * 不同 faces 各自重算——同输入同输出不受影响（P4 逐位一致仍成立）。
 */
/** 单槽缓存槽位（最近一次的键 → 结果） */
const staticPtsSlot: {
  a: Quad | null;
  b: Quad | null;
  c: Quad | null;
  out: SnapRefPoint[] | null;
} = { a: null, b: null, c: null, out: null };

export function genStaticLinePoints(faces: Record<FaceId, Face>): SnapRefPoint[] {
  // 三面 quad 引用组成复合键：任一面几何变更 → deriveFaces 重建 quad → 引用不等 → 重算
  const fa = faces.A;
  const fb = faces.B;
  const fc = faces.C;
  const qa = fa?.quad ?? null;
  const qb = fb?.quad ?? null;
  const qc = fc?.quad ?? null;
  if (
    staticPtsSlot.out !== null &&
    staticPtsSlot.a === qa && staticPtsSlot.b === qb && staticPtsSlot.c === qc
  ) {
    return staticPtsSlot.out; // 命中：静态点集合与 faces 派生量逐位一致（§3.5 合法缓存）
  }
  const out: SnapRefPoint[] = [];
  for (const fid of STATIC_FACE_ORDER) {
    const f = faces[fid];
    if (!f) continue; // 防御：faces 缺面（脏数据）时跳过而非抛错
    for (let i = 0; i < 4; i++) {
      const a = f.quad[i]!;
      const b = f.quad[(i + 1) % 4]!;
      const mid: Vec2 = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
      const source = `static:${fid}:${i}`;
      const edge = [a, b] as const; // 3 点共享同一 edge 元数据（GuideLine 用）
      out.push({ screen: a, kind: 'static', source, edge });
      out.push({ screen: b, kind: 'static', source, edge });
      out.push({ screen: mid, kind: 'static', source, edge });
    }
  }
  staticPtsSlot.a = qa;
  staticPtsSlot.b = qb;
  staticPtsSlot.c = qc;
  staticPtsSlot.out = out;
  return out;
}

/**
 * 同面参考物对齐点（§4.4 候选生成——"参考点"条目）：参考物 4 角 + 中心，
 * UV→applyH(face.h)→屏幕。参考物 faceId 与 dragged 相同才参与——DragCtx 契约
 * （decal 专用：billboard 自由贴纸无 UV 位姿，在管线入口已不入 snap 路径）
 * 已由调用方保证（sameFaceItems 注释），此处防御性再过滤：跨面参考不参与
 * （§4.4 边界情况：UV 参系不同），被拖物自身也兜底剔除。
 */
export function genItemAlignPoints(
  dragged: DecalItem,
  face: Face,
  sameFaceItems: readonly DecalItem[],
): SnapRefPoint[] {
  const out: SnapRefPoint[] = [];
  for (const it of sameFaceItems) {
    if (it.faceId !== dragged.faceId) continue; // 防御：跨面参考（§4.4）
    if (it.id === dragged.id) continue; // 防御：自身（契约本已剔除）
    for (const a of ALIGN_ANCHORS) {
      const uv = anchorPoint(it, a);
      const s = applyH(face.h, uv.x, uv.y);
      if (!Number.isFinite(s.x) || !Number.isFinite(s.y)) continue; // §4.9 不放 NaN 进管线
      out.push({
        screen: { x: s.x, y: s.y },
        kind: 'align',
        source: `align:${it.id}:${a}`,
        itemId: it.id,
      });
    }
  }
  return out;
}
