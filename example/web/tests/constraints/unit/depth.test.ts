/** 深度排序单测（docs/07 §4.8 测试要点 6–10 + 防御分支）。owner: A4
 *  【自由贴纸模式 2026-11-05】billboard 深度段重写为 y 键（2 + y/720）用例——
 *  旧 G4-P1-3 立式层偏移（UV 中心锚 +BILLBOARD_STANDING_OFFSET）随 billboard
 *  脱离三面约束退役。 */
import { describe, expect, it } from 'vitest';
import { computeDepthKey, computeDrawOrder, effectiveNearEdge } from '../../../src/editor/constraints/depth/depth';
import { makeBillboardItem, makeScene, makeItem } from '../fixtures/scene7';
import type { FaceId, SceneItem } from '../../../src/editor/constraints/types';
import type { Face, Mat3, Quad } from '../../../src/editor/constraints/types';

/* Face 最小合法对象：深度模块只读 kind/faceDepth，quad/h 用单位阵占位（不参与计算） */
const IDENT: Mat3 = [1, 0, 0, 0, 1, 0, 0, 0, 1];
const UNIT_QUAD: Quad = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];
const makeFace = (id: FaceId, kind: 'wall' | 'floor', faceDepth: number): Face => ({
  id, kind, quad: UNIT_QUAD, faceDepth, h: IDENT, hInv: IDENT, quadVersion: 0,
});
/** 三面标准 faceDepth 布局（§4.8：A/B=0 墙层、C=2 地面层，层间隙 1 保证总层序） */
const faces: Record<FaceId, Face> = {
  A: makeFace('A', 'wall', 0),
  B: makeFace('B', 'wall', 0),
  C: makeFace('C', 'floor', 2),
};
const orderOf = (...items: SceneItem[]): readonly string[] =>
  computeDrawOrder(makeScene({ items }), faces);

describe('computeDepthKey（§4.8 深度约定）', () => {
  it('墙 dFace=1−u；地 dFace=1−(u+v)/2；faceDepth 计入', () => {
    // 墙 A：u=0.3 → 0 + (1−0.3) = 0.7
    expect(computeDepthKey(makeItem({ faceId: 'A', u: 0.3, v: 0.5 }), faces.A)).toBeCloseTo(0.7, 12);
    // 墙 B 同构（faceDepth 同为 0）
    expect(computeDepthKey(makeItem({ faceId: 'B', u: 0.3, v: 0.5 }), faces.B)).toBeCloseTo(0.7, 12);
    // 地 C：u=0.2,v=0.4 → 2 + (1−0.3) = 2.7
    expect(computeDepthKey(makeItem({ faceId: 'C', u: 0.2, v: 0.4 }), faces.C)).toBeCloseTo(2.7, 12);
  });

  it("大件取有效近缘（非中心）：0.9×0.9 大柜 (0.05,0.05) → dFace=1−0.05（中心语义会是 0.5）", () => {
    const big = makeItem({ faceId: 'C', u: 0.05, v: 0.05, w: 0.9, h: 0.9 });
    expect(computeDepthKey(big, faces.C)).toBeCloseTo(2.95, 12);
    // 墙面大件同理：近缘取 min(u)（=锚点 u）
    const bigWall = makeItem({ faceId: 'A', u: 0.05, v: 0.05, w: 0.9, h: 0.9 });
    expect(computeDepthKey(bigWall, faces.A)).toBeCloseTo(0.95, 12);
  });

  it("tags 含 'wall-mount-layer' → +EPS_DEPTH（恰 1e-3，只破平局、不越层）", () => {
    const plain = makeItem({ faceId: 'A', u: 0.5, v: 0.2 });
    const tagged = makeItem({ faceId: 'A', u: 0.5, v: 0.3, tags: ['wall-mount-layer'] });
    expect(computeDepthKey(tagged, faces.A) - computeDepthKey(plain, faces.A)).toBeCloseTo(1e-3, 15);
  });
});

describe('computeDrawOrder（§4.8 排序键元组）', () => {
  it('要点6：落地柜贴 A 墙 + 挂画挂 A 墙下部 + 地面物 → 墙层恒先于地面层；同层按 depthKey（挂画 +ε）', () => {
    const cabinet = makeItem({ id: 'cabinet', faceId: 'A', u: 0.5, v: 0.0, w: 0.3, h: 0.6 });
    const painting = makeItem({
      id: 'painting', faceId: 'A', u: 0.5, v: 0.15, w: 0.2, h: 0.2, tags: ['wall-mount-layer'],
    });
    const rug = makeItem({ id: 'rug', faceId: 'C', u: 0.3, v: 0.3, w: 0.4, h: 0.3 });
    const order = orderOf(cabinet, painting, rug);
    // 地面物品（layer 1）恒排两墙层物品之后（面基深间隙，§4.8）
    expect(order.indexOf('rug')).toBeGreaterThan(order.indexOf('painting'));
    expect(order.indexOf('rug')).toBeGreaterThan(order.indexOf('cabinet'));
    // 同层同 u：柜 vs 挂画按 depthKey 分胜负——挂画 +ε 后绘（紧随柜后）
    expect(order.indexOf('painting')).toBe(order.indexOf('cabinet') + 1);
    expect(order).toEqual(['cabinet', 'painting', 'rug']);
  });

  it('要点6 补充：ε 只破平局——真实 dFace 差异不被 ε 跨越；柜更近时柜后绘', () => {
    // 挂画 u=0.9（dFace 0.1+ε=0.101 远）vs 柜 u=0.5（0.5 近）→ 挂画先绘（远→近）
    const farPainting = makeItem({
      id: 'farPainting', faceId: 'A', u: 0.9, v: 0.1, tags: ['wall-mount-layer'],
    });
    const nearCabinet = makeItem({ id: 'nearCabinet', faceId: 'A', u: 0.5, v: 0.0, w: 0.3, h: 0.6 });
    expect(orderOf(farPainting, nearCabinet)).toEqual(['farPainting', 'nearCabinet']);
    // 文档 §4.8 用例形态：柜比挂画更近（u 更小 → dFace 更大）→ indexOf(柜) > indexOf(挂画)
    expect(orderOf(nearCabinet, farPainting).indexOf('nearCabinet'))
      .toBeGreaterThan(orderOf(nearCabinet, farPainting).indexOf('farPainting'));
  });

  it('要点7：地面两物 v 不同 → v 小（近相机）者后绘；大件取近缘 → 更近的小物后绘', () => {
    const far = makeItem({ id: 'far', faceId: 'C', u: 0.3, v: 0.8, w: 0.1, h: 0.1 });
    const near = makeItem({ id: 'near', faceId: 'C', u: 0.3, v: 0.2, w: 0.1, h: 0.1 });
    // 同 u：(u+v)/2 小 = 近 → dFace 大 → 后绘
    expect(orderOf(far, near)).toEqual(['far', 'near']);
    // 大件近缘 (0.05,0.05) vs 小物近缘 (0.01,0.01)：小物更近 → 后绘、盖在大件上
    const big = makeItem({ id: 'big', faceId: 'C', u: 0.05, v: 0.05, w: 0.9, h: 0.9 });
    const small = makeItem({ id: 'small', faceId: 'C', u: 0.01, v: 0.01, w: 0.1, h: 0.1 });
    const order = orderOf(big, small);
    expect(order).toEqual(['big', 'small']);
    expect(order.indexOf('small')).toBeGreaterThan(order.indexOf('big'));
  });

  it('要点8：zBias=+1 恒后绘（压制 dFace 差异）；zBias 钳 ±64', () => {
    // zBias+1 的物品深度极远（u=v=0.9 → dFace 0.1）仍恒后于同面 zBias=0 的极近物品
    const biased = makeItem({ id: 'biased', faceId: 'C', u: 0.9, v: 0.9, w: 0.05, h: 0.05, zBias: 1 });
    const plain = makeItem({ id: 'plain', faceId: 'C', u: 0.05, v: 0.05, w: 0.05, h: 0.05 });
    expect(orderOf(plain, biased)).toEqual(['plain', 'biased']);
    expect(orderOf(biased, plain)).toEqual(['plain', 'biased']); // 与插入序无关
    // 钳制：zBias=1000 ≡ 64、zBias=−1000 ≡ −64（同钳后同级 → 归 insertIndex 定序）
    const c2 = makeItem({ id: 'c2', faceId: 'C', u: 0.3, v: 0.3, zBias: -64 });
    const c1 = makeItem({ id: 'c1', faceId: 'C', u: 0.3, v: 0.3, zBias: -1000 });
    const c0 = makeItem({ id: 'c0', faceId: 'C', u: 0.3, v: 0.3, zBias: 0 });
    expect(orderOf(c2, c1, c0)).toEqual(['c2', 'c1', 'c0']); // c1 钳到 −64 与 c2 同级
    const p1000 = makeItem({ id: 'p1000', faceId: 'C', u: 0.3, v: 0.3, zBias: 1000 });
    const p64 = makeItem({ id: 'p64', faceId: 'C', u: 0.3, v: 0.3, zBias: 64 });
    expect(orderOf(p1000, p64)).toEqual(['p1000', 'p64']); // 1000 钳到 64：同级按插入序
    expect(orderOf(p64, p1000)).toEqual(['p64', 'p1000']);
    // 钳后 −64 恒先于 0 档（负档置后方向）
    expect(orderOf(c0, c1).indexOf('c1')).toBeLessThan(orderOf(c0, c1).indexOf('c0'));
  });

  it('要点9：稳定——同键/极近键重复排序 100 次次序不变（显式 insertIndex 末位键）', () => {
    const e1 = makeItem({ id: 'e1', faceId: 'C', u: 0.3, v: 0.3 });
    const e2 = makeItem({ id: 'e2', faceId: 'C', u: 0.3, v: 0.3 }); // 与 e1 键全同
    // 极近键（dFace 差 1e-13 ≪ EPS_UV=1e-6）：u 更大者 dFace 更小 → 恒先绘（确定，不抖动）
    const n1 = makeItem({ id: 'n1', faceId: 'A', u: 0.3, v: 0.2 });
    const n2 = makeItem({ id: 'n2', faceId: 'A', u: 0.3 + 1e-13, v: 0.2 });
    const scene = makeScene({ items: [n1, n2, e1, e2] });
    const expected = ['n2', 'n1', 'e1', 'e2']; // 墙层（n 组）先于地层面（e 组）；同键按插入序
    for (let i = 0; i < 100; i++) {
      expect(computeDrawOrder(scene, faces)).toEqual(expected);
    }
  });

  it('要点10：墙面深度沿 u——同墙 u=0.9（dFace=0.1 远）先绘、u=0.1 后绘', () => {
    const p9 = makeItem({ id: 'p9', faceId: 'A', u: 0.9, v: 0.2, w: 0.1, h: 0.1 });
    const p1 = makeItem({ id: 'p1', faceId: 'A', u: 0.1, v: 0.2, w: 0.1, h: 0.1 });
    expect(orderOf(p9, p1)).toEqual(['p9', 'p1']);
    expect(orderOf(p1, p9)).toEqual(['p9', 'p1']); // 与插入序无关，纯由深度决定
    // v 不参与墙面 dFace：同 u 不同 v → 同键 → 按插入序（体现"墙面深度只沿 u"）
    const a = makeItem({ id: 'a', faceId: 'A', u: 0.4, v: 0.1 });
    const b = makeItem({ id: 'b', faceId: 'A', u: 0.4, v: 0.8 });
    expect(orderOf(a, b)).toEqual(['a', 'b']);
  });

  it('防御：faceId 不在 faces → 该物品从绘制序剔除（视作排最后且忽略），不抛错', () => {
    const ok = makeItem({ id: 'ok', faceId: 'C', u: 0.2, v: 0.2 });
    const bad = makeItem({ id: 'bad', faceId: 'A', u: 0.2, v: 0.2 });
    const facesNoA = { C: faces.C } as unknown as Record<FaceId, Face>;
    const order = computeDrawOrder(makeScene({ items: [bad, ok] }), facesNoA);
    expect(order).toEqual(['ok']); // bad 被忽略（不参与、不阻断整帧）
  });
});

/* ==================== 自由贴纸模式：billboard y 键深度（2026-11-05） ==================== */

describe('自由贴纸：billboard 深度键 2 + y/720（遮挡按着地点屏幕 y 自动判定）', () => {
  it('精确键值：y=300 → 2.416...；y=720（画布底）→ 3.0；y=0（画布顶）→ 2.0', () => {
    const top = makeBillboardItem({ id: 'top', x: 400, y: 0, wPx: 50 });
    const mid = makeBillboardItem({ id: 'mid', x: 400, y: 300, wPx: 50 });
    const bot = makeBillboardItem({ id: 'bot', x: 400, y: 720, wPx: 50 });
    expect(computeDepthKey(top, faces.C)).toBeCloseTo(2, 12);
    expect(computeDepthKey(mid, faces.C)).toBeCloseTo(2 + 300 / 720, 12);
    expect(computeDepthKey(bot, faces.C)).toBeCloseTo(3, 12);
  });

  it('遮挡直觉：柜（y 小=靠上=远）先绘、杯（y 大=靠下=近）后绘=杯前（与插入序无关）', () => {
    const cab = makeBillboardItem({ id: 'cab', x: 400, y: 300, wPx: 90 });
    const cup = makeBillboardItem({ id: 'cup', x: 700, y: 600, wPx: 40 });
    expect(orderOf(cup, cab)).toEqual(['cab', 'cup']);
    expect(orderOf(cab, cup)).toEqual(['cab', 'cup']);
  });

  it('同 y 平局 → zBias 档位裁决（±64 钳同 decal）；再平局按 insertIndex（稳定）', () => {
    const a = makeBillboardItem({ id: 'a', x: 100, y: 400, wPx: 50 });
    const b = makeBillboardItem({ id: 'b', x: 900, y: 400, wPx: 50 });
    expect(orderOf(a, b)).toEqual(['a', 'b']); // 同键按插入序
    const biased = makeBillboardItem({ id: 'biased', x: 100, y: 100, wPx: 50, zBias: 1 });
    const plain = makeBillboardItem({ id: 'plain', x: 900, y: 650, wPx: 50 });
    // y=100 键 2.139 远于 y=650 键 2.903，但 zBias+1 档位压制深度差 → biased 后绘
    expect(orderOf(plain, biased)).toEqual(['plain', 'biased']);
    expect(orderOf(biased, plain)).toEqual(['plain', 'biased']);
    const clamp1 = makeBillboardItem({ id: 'c1', x: 0, y: 0, wPx: 50, zBias: -1000 });
    const clamp2 = makeBillboardItem({ id: 'c2', x: 0, y: 0, wPx: 50, zBias: -64 });
    expect(orderOf(clamp1, clamp2)).toEqual(['c1', 'c2']); // 钳到 −64 同级 → 插入序
  });

  it('层间隙：墙层挂画（layer 0，键 [0,1]）恒先于全部 billboard（layer 1，键 [2,3]）', () => {
    const painting = makeItem({ id: 'painting', faceId: 'A', u: 0.9, v: 0.2, tags: ['wall-mount-layer'] });
    const bb = makeBillboardItem({ id: 'bb', x: 640, y: 0, wPx: 40 }); // 键 2.0（最近的上缘）
    expect(orderOf(bb, painting)).toEqual(['painting', 'bb']);
    // 地面 decal（键 [2,3]）与 billboard 同层同域：按各自键排
    const rugNear = makeItem({ id: 'rug', faceId: 'C', u: 0.05, v: 0.05, w: 0.2, h: 0.2 }); // 键 2.95
    const bbFar = makeBillboardItem({ id: 'bbFar', x: 640, y: 0, wPx: 40 });               // 键 2.0
    expect(orderOf(rugNear, bbFar)).toEqual(['bbFar', 'rug']);
  });

  it('billboard 键不读 faces/faceId：脏 face 查表不影响（无面概念）；liftPx 不进键', () => {
    const bb = makeBillboardItem({ id: 'bb', x: 640, y: 360, wPx: 50, liftPx: 200 });
    expect(computeDepthKey(bb, faces.A)).toBe(computeDepthKey(bb, faces.C)); // face 无关
    expect(computeDepthKey(bb, faces.C)).toBeCloseTo(2.5, 12);               // liftPx 无感
    // 无效 faces 表下仍参与排序（decal 同表被剔除、billboard 保留）
    const decal = makeItem({ id: 'dc', faceId: 'A', u: 0.2, v: 0.2 });
    const order = computeDrawOrder(makeScene({ items: [decal, bb] }), { C: faces.C } as unknown as Record<FaceId, Face>);
    expect(order).toEqual(['bb']); // decal 的 A 面缺失被剔除；billboard 不查 faces
  });

  it('decal 路径逐位不变（铁律 2 守护）：键值与自由贴纸模式前的公式逐位相等', () => {
    // 地面：faceDepth + 1 − (u+v)/2；墙面：faceDepth + 1 − u——同一浮点运算次序
    const g = makeItem({ faceId: 'C', u: 0.35, v: 0.55, w: 0.3, h: 0.4 });
    expect(computeDepthKey(g, faces.C)).toBe(2 + (1 - (0.35 + 0.55) / 2));
    const w = makeItem({ faceId: 'A', u: 0.3, v: 0.5, w: 0.2, h: 0.2 });
    expect(computeDepthKey(w, faces.A)).toBe(0 + (1 - 0.3));
    // 大件 decal 仍取近缘（左下角）
    const big = makeItem({ faceId: 'C', u: 0.05, v: 0.05, w: 0.9, h: 0.9 });
    expect(computeDepthKey(big, faces.C)).toBe(2 + (1 - (0.05 + 0.05) / 2));
    // effectiveNearEdge：decal 左下锚点（逐位不变）
    expect(effectiveNearEdge(g, 'floor')).toEqual({ u: 0.35, v: 0.55 });
    expect(effectiveNearEdge(w, 'wall')).toEqual({ u: 0.3, v: 0.5 });
  });
});

/* 【精简 2026-11-05·盛放拆除】原"盛放层偏移（placement 子物 depthKey +1）"describe
 * 块已随 PLACEMENT_STANDING_OFFSET/SceneItem.placement 退役整体删除——同面任意
 * 两件物品的先后恒由 (zBias, depthKey, insertIndex) 元组键裁决（置顶层归壳）。 */
