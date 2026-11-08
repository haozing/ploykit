/** §4.4 吸附求解单测（owner: B3）。覆盖文档"测试要点"全部可 headless 化条目：
 *  边距 7px 吸附 / 9px 不吸 / Ctrl 禁用 / 无效候选剔除 / fast-check 500 帧防振荡 /
 *  平价并列多参考线 / 物品边对边对齐 / 确定性。
 *  【精简 2026-11-05·刀4】snap 去状态化：滞回要点、锁族匹配、gap 等距吸附
 *  （genGapCandidates describe + T1-T4）、盛放槽磁吸 describe 与 GEN_GATE 宽门
 *  契约用例已随引擎删除；防振荡 fuzz 与 G4-P1-1 回归保留——邻近门
 *  SNAP_PROXIMITY_PX 是防方向反转的存留机制，本文件是其回归防线。
 *
 * 测试不 import deriveFaces（B1 并行开发中）：按 docs/07 §3.2 归属表从 SEVEN_POINTS
 * 手工构造三面 quad，h=computeHomography(单位方, quad)、hInv 换源重解（§4.1）。
 * 探测点顺序契约（§4.4 + DragCtx 注释）：probePtsScreen = [ll, lr, ur, ul, center]。
 *
 * 几何选位（关键，避免"巧合吸引子"污染断言）：G4-P1-1 修复后，点对候选在判轴
 * 前先过邻近门（SNAP_PROXIMITY_PX=24px：较小分量 ≤8px 阈值、另一轴分量 ≤24px），
 * 静态离散点不再以"dy≤8 但 dx 数百 px"的方式形成全屏吸引带。因此 align 场景的
 * 参考物必须放在探测点近旁（另一轴分量 ≤24px），旧版"固定行 v=0.45（屏幕纵向
 * 相距约 60px）"的摆位在新语义下不再产生候选——那正是被修复的远端吸引语义。
 * 静态线连续投影（沿轴 gap）不受邻近门约束，长边"贴线但沿边滑动"的吸附仍在。
 */
import { describe, expect, it } from 'vitest';
import * as fc from 'fast-check';
import { computeHomography, applyH } from '../../../src/editor/constraints/geometry/homography';
import {
  genItemAlignPoints,
  genStaticLinePoints,
  SNAP_PROXIMITY_PX,
  SNAP_THRESHOLD_PX,
} from '../../../src/editor/constraints/snap/candidates';
import { solveSnap } from '../../../src/editor/constraints/snap/solve';
import { anchorPoint, clampToFace } from '../../../src/editor/constraints/constraints/clamp';
import type { DecalItem, DragCtx, Face, FaceId, Quad, SceneItem, Vec2 } from '../../../src/editor/constraints/types';
import { SEVEN_POINTS, makeItem } from '../fixtures/scene7';

/* ==================== 手工构造三面（§3.2 归属表；不依赖 B1 deriveFaces） ==================== */

const UNIT_SQUARE: Quad = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];
const P = SEVEN_POINTS;

function buildFace(id: FaceId, kind: 'wall' | 'floor', quad: Quad, faceDepth: number): Face {
  return {
    id,
    kind,
    quad,
    faceDepth,
    h: computeHomography(UNIT_SQUARE, quad),
    hInv: computeHomography(quad, UNIT_SQUARE),
    quadVersion: 1,
  };
}

/** §3.2 归属表：quad 四点按 UV 角 (0,0)(1,0)(1,1)(0,1) 对应序 */
const FACES: Record<FaceId, Face> = {
  A: buildFace('A', 'wall', [P.pOuterLeftBottom, P.pInnerBottom, P.pInnerTop, P.pOuterLeftTop], 0),
  B: buildFace('B', 'wall', [P.pInnerBottom, P.pOuterRightBottom, P.pOuterRightTop, P.pInnerTop], 0),
  C: buildFace('C', 'floor', [P.pNearCenter, P.pOuterRightBottom, P.pInnerBottom, P.pOuterLeftBottom], 2),
};
const HA = FACES.A.h; // 主测面 A 的单应

/** A 面墙地交线（v=0 边 = quad 边 0：pOuterLeftBottom→pInnerBottom；§3.2） */
const WALL_FLOOR_A0 = { a: P.pOuterLeftBottom, b: P.pInnerBottom } as const;

/* ==================== 通用工具 ==================== */

/** 探测点装配（契约顺序 [ll, lr, ur, ul, center]，屏幕域）。
 *  decal 专用（snap 是三面 UV 域语义；billboard 自由贴纸不入 snap 路径）。 */
function probesOf(item: DecalItem): Vec2[] {
  const anchors = ['ll', 'lr', 'ur', 'ul', 'center'] as const;
  return anchors.map((a) => {
    const uv = anchorPoint(item, a);
    const s = applyH(HA, uv.x, uv.y);
    return { x: s.x, y: s.y };
  });
}

interface CtxOpts {
  sameFaceItems?: readonly DecalItem[];
  ctrl?: boolean;
}
function makeCtx(item: DecalItem, opts: CtxOpts = {}): DragCtx {
  return {
    dragged: item,
    face: FACES.A,
    faces: FACES,
    sameFaceItems: opts.sameFaceItems ?? [],
    probePtsScreen: probesOf(item),
    modifiers: { ctrl: opts.ctrl ?? false },
  };
}

/** 屏幕点到左墙地交线（A:0）的 y 轴有符号屏距（edge_y(p.x) − p.y，正=在线上方） */
function yGapToWallFloor(p: Vec2): number {
  const t = (p.x - WALL_FLOOR_A0.a.x) / (WALL_FLOOR_A0.b.x - WALL_FLOOR_A0.a.x);
  const y = WALL_FLOOR_A0.a.y + t * (WALL_FLOOR_A0.b.y - WALL_FLOOR_A0.a.y);
  return y - p.y;
}

/** 单调函数二分（50 轮，精度 ~1e-12，远超像素断言需要；保证测试确定性） */
function bisect(f: (x: number) => number, target: number, lo: number, hi: number): number {
  let a = lo;
  let b = hi;
  for (let i = 0; i < 50; i++) {
    const mid = (a + b) / 2;
    if (f(mid) < target) a = mid;
    else b = mid;
  }
  return (a + b) / 2;
}

/**
 * 场景 W（墙地交线边距组，要点 1/2/3/5/9 共用）：物品 u=0.02、w=0.08、h=0.04，
 * 二分求 v 使 ll 探测点到 A:0 交线的 y 距恰为 targetPx（该距随 v 单调增）。
 * 选位依据（见文件头"几何选位"）：探测点 x∈(128,178)、y∈(303,322) 干净带内，
 * 距最近吸引子（y=330/295 的静态点、(120,330) 端点）≥2px——竞争池内只有
 * 交线的 EDGE 投影候选（y 距 = targetPx 本身）。
 */
const WF_U0 = 0.02;
const WF_W = 0.08;
const WF_H = 0.04;
function vForGap(targetPx: number): number {
  return bisect(
    (v) => yGapToWallFloor(applyH(HA, WF_U0, v)),
    targetPx,
    0,
    0.5, // gap(0)=0、gap(0.5)≈80px，目标 ∈ (0,80) 必在界内
  );
}
/** 场景 W 物品工厂 */
function wfItem(gapPx: number): DecalItem {
  return makeItem({ id: 'drag', faceId: 'A', u: WF_U0, v: vForGap(gapPx), w: WF_W, h: WF_H });
}

/**
 * 场景 M（面中部对齐组，要点 6/7/8 共用）：物品 u=0.55、v=0.72、w=0.1、h=0.06，
 * 探测点屏幕坐标见下方 probes 常量（x∈419..472、y∈118..135）。
 * 参考物一律用 refAnchorAt 以"屏幕坐标"定点并放在探测点近旁——G4-P1-1 邻近门
 * 要求另一轴分量 ≤24px，旧版"异行 v=0.45（纵向约 60px）"摆位在新语义下不产生
 * 候选（那正是被修复的远端吸引语义）。
 */
const M_U = 0.55;
const M_V = 0.72;
const M_W = 0.1;
const M_H = 0.06;
function mItem(): DecalItem {
  return makeItem({ id: 'drag', faceId: 'A', u: M_U, v: M_V, w: M_W, h: M_H });
}

/** 探测点/锚点契约序（§4.4）：[ll, lr, ur, ul, center] */
const ANCHOR_SEQ = ['ll', 'lr', 'ur', 'ul', 'center'] as const;

/**
 * 参考物定点构造（w=0.18、h=0.3 的薄板）：二分使指定锚点的屏幕坐标落在
 * (targetX, targetY)。为什么用屏幕坐标而非固定 UV 行：G4-P1-1 邻近门以屏幕
 * 距离为准，测试必须能精确表达"与探测点相距 dx/dy 多少 px"。
 * 板件取 w=0.18/h=0.3 使各锚点屏幕间距分散（单锚定点时其余锚点远离探测点，
 * 不引入意外的同池候选）。
 */
function refAnchorAt(
  anchor: (typeof ANCHOR_SEQ)[number],
  targetX: number,
  targetY: number,
  id = 'ref',
  w = 0.18,
  h = 0.3,
): DecalItem {
  const at = (u: number, v: number): Vec2 => {
    switch (anchor) {
      case 'll': return applyH(HA, u, v);
      case 'lr': return applyH(HA, u + w, v);
      case 'ur': return applyH(HA, u + w, v + h);
      case 'ul': return applyH(HA, u, v + h);
      case 'center': return applyH(HA, u + w / 2, v + h / 2);
    }
  };
  // 外层对 v、内层对 u 双向二分：x 随 u 单调增；屏幕 y 随 v 单调减（v 向上、
  // 屏幕 y 向下，§3.2），故外层对 −y 二分以复用升序二分器。
  const uFor = (v: number): number => bisect((u) => at(u, v).x, targetX, -0.5, 1.5);
  const v = bisect((vv) => -at(uFor(vv), vv).y, -targetY, -0.5, 1.5);
  return makeItem({ id, faceId: 'A', u: uFor(v), v, w, h });
}

/* ==================== candidates.ts 单元覆盖 ==================== */

describe('genStaticLinePoints（§4.4 静态线离散）', () => {
  it('3 面 × 4 边 × [端点,端点,中点] = 36 点，12 个来源标识各 3 点', () => {
    const pts = genStaticLinePoints(FACES);
    expect(pts).toHaveLength(36);
    const bySource = new Map<string, number>();
    for (const p of pts) bySource.set(p.source, (bySource.get(p.source) ?? 0) + 1);
    expect(bySource.size).toBe(12);
    for (const n of bySource.values()) expect(n).toBe(3);
  });

  it('墙地交线天然在内：static:A:0 含两端点与中点（附 edge 元数据）', () => {
    const pts = genStaticLinePoints(FACES).filter((p) => p.source === 'static:A:0');
    const screens = pts.map((p) => `${p.screen.x},${p.screen.y}`);
    expect(screens).toContain('120,330');
    expect(screens).toContain('640,260');
    expect(screens).toContain('380,295');
    expect(pts.every((p) => p.kind === 'static' && p.edge !== undefined)).toBe(true);
  });

  it('遍历序固定 A→B→C（确定性 tie-break，§2.6）：首个来源为 static:A:0', () => {
    expect(genStaticLinePoints(FACES)[0]!.source).toBe('static:A:0');
  });
});

describe('genItemAlignPoints（§4.4 参考点）', () => {
  const dragged = makeItem({ id: 'drag', faceId: 'A', u: 0.4, v: 0.3, w: 0.12, h: 0.12 });
  const refA = makeItem({ id: 'refA', faceId: 'A', u: 0.1, v: 0.1, w: 0.1, h: 0.1 });
  const refC = makeItem({ id: 'refC', faceId: 'C', u: 0.1, v: 0.1, w: 0.1, h: 0.1 });

  it('同面参考物 4 角+中心 = 5 点，坐标 = applyH(face.h, anchorPoint)；跨面/自身防御性过滤', () => {
    const pts = genItemAlignPoints(dragged, FACES.A, [refA, refC, dragged]);
    expect(pts).toHaveLength(5);
    expect(pts.every((p) => p.itemId === 'refA' && p.kind === 'align')).toBe(true);
    const expected = applyH(HA, 0.15, 0.15); // center 锚
    const center = pts.find((p) => p.source === 'align:refA:center');
    expect(center).toBeDefined();
    expect(Math.abs(center!.screen.x - expected.x)).toBeLessThan(1e-9);
    expect(Math.abs(center!.screen.y - expected.y)).toBeLessThan(1e-9);
  });

  it('锚点序固定 [ll,lr,ur,ul,center]，来源标识 align:itemId:anchor', () => {
    const pts = genItemAlignPoints(dragged, FACES.A, [refA]);
    expect(pts.map((p) => p.source)).toEqual([
      'align:refA:ll',
      'align:refA:lr',
      'align:refA:ur',
      'align:refA:ul',
      'align:refA:center',
    ]);
  });
});

/* ==================== solveSnap：§4.4 测试要点 1–9 ==================== */

describe('solveSnap（§4.4）', () => {
  it('要点1：边距 7px → 吸附墙地交线（吸后屏距 <0.5px）且 guides 含 static 线', () => {
    const item = wfItem(7);
    const ctx = makeCtx(item);
    const r = solveSnap(ctx);

    // nudge.y 负向（v 减小 = 向下拉向 v=0 交线）；x 轴无候选
    expect(r.nudge.y).toBeLessThan(0);
    expect(r.nudge.x).toBe(0);
    // 吸后 ll 到交线 y 距 < 0.5px（§4.4 验收标准）
    const v0 = item.v;
    const llAfter = applyH(HA, WF_U0, v0 + r.nudge.y);
    expect(Math.abs(yGapToWallFloor({ x: llAfter.x, y: llAfter.y }))).toBeLessThan(0.5);

    // guides：恰 1 条 static y 线 = 墙地交线整段（A:0 与 C:2 共享线按几何端点去重后
    // 单条；B:0 右侧交线被"另一轴交叠"过滤剔除——与被拖物屏幕范围无 x 交叠）
    expect(r.guides).toHaveLength(1);
    const g = r.guides[0]!;
    expect(g.kind).toBe('static');
    expect(g.axis).toBe('y');
    const ends = `${g.p1.x},${g.p1.y}|${g.p2.x},${g.p2.y}`;
    expect(ends === '120,330|640,260' || ends === '640,260|120,330').toBe(true);
  });

  it('要点2：距离 9px（无锁定态）→ nudge {0,0} 且无 guides', () => {
    const ctx = makeCtx(wfItem(9));
    const r = solveSnap(ctx);
    expect(r.nudge).toEqual({ x: 0, y: 0 });
    expect(r.guides).toHaveLength(0);
    expect(r.activeAxes).toEqual({ x: false, y: false });
  });

  it('要点3：Ctrl 按下 → 空结果（临时禁用；刀4 去状态化后无锁可清，弱化为空结果断言）', () => {
    const ctx = makeCtx(wfItem(7), { ctrl: true });
    const r = solveSnap(ctx);
    expect(r.nudge).toEqual({ x: 0, y: 0 });
    expect(r.guides).toHaveLength(0);
    expect(r.activeAxes).toEqual({ x: false, y: false });
  });

  it('要点4：无效候选剔除——候选 nudge 会被 clamp 修正（u+w 越 1）→ 该候选未被选中，输出与 clamp 无打架', () => {
    // 场景（面右上部）：被拖物 u+w=0.995（右缘距面右界 ~2.7px）。参考物 lr 锚
    // 放在被拖物 ll 探测点右侧 7px、纵向偏 23px（邻近门内 18≤24 的合法近旁摆放，
    // 不触发邻近门）——该对齐候选的 nudge 使 u+w≈1.008 > 1，clampToFace 修正量
    // ~1e-2 >> 1e-3 容差 → 剔除（下方白盒断言先证这一点）。
    // 结果断言取"结果无抖动位移"（§4.4 测试要点原文语义）：
    //  a) 输出位姿过 clampToFace 修正量 ≤1e-3（snap 与 clamp 不打架）；
    //  b) 被剔除候选的对齐目标未施加到 ll（ll 吸后 x ≠ 参考物右缘）。
    // 【G4-P1-1 调整】旧版用异行 v=0.45 的参考物（纵向 ~60px、靠"远距离判轴"才成
    // 候选），新语义下邻近门会先把它挡住、测试就失去被测对象；改为把参考物放到
    // 探测点近旁（同一条"越界 nudge 被剔除"语义，只是不再依赖远端判轴）。
    const wD = 0.04;
    const uD = 0.995 - wD;
    const vD = 0.65;
    const hD = 0.06;
    const dragged = makeItem({ id: 'drag', faceId: 'A', u: uD, v: vD, w: wD, h: hD });
    const probes = probesOf(dragged);
    const ref = refAnchorAt('lr', probes[0]!.x + 7, probes[0]!.y - 23, 'ref', 0.001, 0.001);
    const refLRX = applyH(HA, ref.u + ref.w, ref.v).x;

    // 白盒：ll↔ref.lr 候选的 nudge 换算（一阶屏差/kU）施加后确实被 clamp 修正 > 1e-3
    const kU = Math.abs(
      (applyH(HA, uD + 1e-4, vD).x - applyH(HA, uD - 1e-4, vD).x) / 2e-4,
    );
    const invalidNudge = 7 / kU;
    const clamped = clampToFace({ u: uD + invalidNudge, v: vD, w: wD, h: hD }, FACES.A);
    expect(clamped).not.toBeNull();
    expect(Math.abs(clamped!.u - (uD + invalidNudge))).toBeGreaterThan(1e-3); // 确会被修正

    const ctx = makeCtx(dragged, { sameFaceItems: [ref] });
    const r = solveSnap(ctx);

    // a) 无打架：输出位姿经 clampToFace 修正量 ≤ 1e-3
    expect(r.nudge.y).toBe(0);
    const uAfter = uD + r.nudge.x;
    const out = clampToFace({ u: uAfter, v: vD, w: wD, h: hD }, FACES.A);
    expect(out).not.toBeNull();
    expect(Math.abs(out!.u - uAfter)).toBeLessThanOrEqual(1e-3);

    // b) 被剔除候选的目标（ref 右缘）未施加：ll 吸后距 ref 右缘 > 0.5px
    const llAfterX = applyH(HA, uAfter, vD).x;
    expect(Math.abs(llAfterX - refLRX)).toBeGreaterThan(0.5);
  });

  it('要点5：防振荡——fast-check 500 帧随机拖拽（固定 seed），相邻帧 nudge 符号翻转次数 == 0', () => {
    // 物品在墙地交线上方 [0.5,12]px 游走（含 8px 阈值两侧：带外帧零位移、不计翻转），
    // 吸附帧 nudge.y 恒负（拉向交线）→ 无翻转；吸附态残差恒 <0.5px（§4.4 要点）。
    // 刀4 去状态化后滞回已删，防振荡完全由邻近门（G4-P1-1）+ 无效候选剔除承担。
    // 注：小间隙帧中 (120,330) 端点会产生"下拉越界"候选（v_after<0）——正是无效
    // 候选剔除（要点4 机制）保证其不参与竞争，本测试同时覆盖该协同路径。
    const offsetsArb = fc.array(
      fc.double({ min: 0.5, max: 12, noNaN: true }),
      { minLength: 100, maxLength: 100 },
    );
    const stats = fc.check(
      fc.property(offsetsArb, (offsets) => {
        let prevSign = 0;
        for (let f = 0; f < offsets.length; f++) {
          const item = wfItem(offsets[f]!);
          const ctx: DragCtx = {
            dragged: item,
            face: FACES.A,
            faces: FACES,
            sameFaceItems: [],
            probePtsScreen: probesOf(item),
            modifiers: { ctrl: false },
          };
          const r = solveSnap(ctx);
          // 断言①：相邻帧符号翻转 == 0（零位移帧不计翻转）
          const sign = Math.sign(r.nudge.y);
          if (sign !== 0 && prevSign !== 0) expect(sign).toBe(prevSign);
          if (sign !== 0) prevSign = sign;
          // 断言②：吸附帧 ll 残差 < 0.5px（§4.4 验收标准）
          if (sign !== 0) {
            const llAfter = applyH(HA, WF_U0, item.v + r.nudge.y);
            expect(Math.abs(yGapToWallFloor({ x: llAfter.x, y: llAfter.y }))).toBeLessThan(0.5);
          }
        }
      }),
      { seed: 0x00b3, numRuns: 5 }, // 5×100 = 500 帧，seed 固定可复现（§2.6）
    );
    expect(stats.failed).toBe(false);
  });

  it('要点6：平价并列——两参考物同屏距（对称布局）→ guides 两条 align、nudge 取共同对齐之一', () => {
    // 对称布局（屏幕坐标定点，G4-P1-1 邻近门内）：
    //   左参考 ll 锚 = 被拖物 ul 探测点 x −5px、纵向 +7px；
    //   右参考 lr 锚 = 被拖物 lr 探测点 x +5px、纵向 −7px。
    // 两参考物的最小候选 x 距均 = 5.0000px（二分标定 ~1e-12）→ 距差 <0.5px
    // 平价并列全部保留（§4.4）。纵向 ±7px 使 |dx|=5<|dy| 且另一轴分量 7≤24，
    // 越过邻近门。
    const dragged = mItem();
    const probes = probesOf(dragged);
    const ul = probes[3]!;
    const lr = probes[1]!;
    const refL = refAnchorAt('ll', ul.x - 5, ul.y + 7, 'refL'); // refL.ll 距 ul 5px
    const refR = refAnchorAt('lr', lr.x + 5, lr.y - 7, 'refR'); // refR.lr 距 lr 5px

    const ctx = makeCtx(dragged, { sameFaceItems: [refL, refR] });
    const r = solveSnap(ctx);

    // 两条 x 向 align 参考线同显（距差 <0.5px 并列全保留，按物品去重）
    const alignX = r.guides.filter((g) => g.kind === 'align' && g.axis === 'x');
    expect(alignX).toHaveLength(2);
    const guideAnchors = new Set(alignX.map((g) => `${g.p1.x},${g.p1.y}`));
    expect(guideAnchors.size).toBe(2); // 分属两件参考物

    // nudge 落向两个共同对齐之一（并列时胜者由固定遍历序 + 浮点尾差唯一决定，
    // 两侧皆合法——对称断言）：吸后某探测点 x 与"左参考 ll 锚或右参考 lr 锚"
    // 重合 <0.5px，且位移为 5px 量级的实质值
    expect(r.nudge.y).toBe(0);
    expect(Math.abs(r.nudge.x)).toBeGreaterThan(0.003);
    const refLLlX = applyH(HA, refL.u, refL.v).x;
    const refRLrX = applyH(HA, refR.u + refR.w, refR.v).x;
    const minGap = Math.min(
      ...ANCHOR_SEQ.map((a) => {
        const uv = anchorPoint(dragged, a);
        const s = applyH(HA, uv.x + r.nudge.x, uv.y);
        return Math.min(Math.abs(s.x - refLLlX), Math.abs(s.x - refRLrX));
      }),
    );
    expect(minGap).toBeLessThan(0.5);
  });

  it('要点8：物品对齐——两件同面物品边对边 6px → u 向对齐 nudge + align guide', () => {
    // 参考物右缘（lr 锚）在被拖物 ll 探测点左侧 6px、下方 7px（G4-P1-1 邻近门内：
    // |dx|=6<|dy|=7 ⇒ x 轴，另一轴分量 7≤24）。
    // 斜墙上不同 v 的等 u 值屏 x 有系统差，故"胜出探测点吸至参考右缘 <0.5px"
    // 对探测点集合取 min 断言（哪只探测点胜出由竞争决定，属实现内自由度）。
    const dragged = mItem();
    const ll = probesOf(dragged)[0]!;
    const ref = refAnchorAt('lr', ll.x - 6, ll.y - 7, 'ref');
    const refLRX = applyH(HA, ref.u + ref.w, ref.v).x;

    const ctx = makeCtx(dragged, { sameFaceItems: [ref] });
    const r = solveSnap(ctx);

    // u 向对齐：nudge.x 负（拉向参考物右缘）、nudge.y 为 0（该摆位无 y 候选）
    expect(r.nudge.x).toBeLessThan(0);
    expect(r.nudge.y).toBe(0);
    // 胜出探测点吸至参考右缘 <0.5px（边对边贴合）
    const minGap = Math.min(
      ...ANCHOR_SEQ.map((a) => {
        const uv = anchorPoint(dragged, a);
        const s = applyH(HA, uv.x + r.nudge.x, uv.y);
        return Math.abs(s.x - refLRX);
      }),
    );
    expect(minGap).toBeLessThan(0.5);

    // align 参考线：恰 1 条 x 向（参考物，按物品去重）
    const alignX = r.guides.filter((g) => g.kind === 'align' && g.axis === 'x');
    expect(alignX).toHaveLength(1);
    expect(Math.abs(alignX[0]!.p1.x - refLRX)).toBeLessThan(0.5);
  });

  it('要点9：确定性——同 ctx 两次调用结果逐位一致', () => {
    const item = wfItem(7);
    const ref = makeItem({ id: 'ref', faceId: 'A', u: 0.6, v: 0.4, w: 0.1, h: 0.1 });
    const r1 = solveSnap(makeCtx(item, { sameFaceItems: [ref] }));
    const r2 = solveSnap(makeCtx(item, { sameFaceItems: [ref] }));
    expect(r1).toEqual(r2);
    expect(JSON.stringify(r1)).toBe(JSON.stringify(r2)); // 逐位（键序+数值）
  });

  it('防御：探测点全 NaN → 空结果（§4.9 不放 NaN 进管线）', () => {
    const item = mItem();
    const bad: DragCtx = {
      ...makeCtx(item),
      probePtsScreen: [
        { x: Number.NaN, y: 0 },
        { x: Number.NaN, y: 0 },
        { x: Number.NaN, y: 0 },
        { x: Number.NaN, y: 0 },
        { x: Number.NaN, y: 0 },
      ],
    };
    const r = solveSnap(bad);
    expect(r.nudge).toEqual({ x: 0, y: 0 });
    expect(r.guides).toHaveLength(0);
  });

  it('防御：faces 缺面（脏数据）时静态候选跳过该面、不抛错', () => {
    const ctx = makeCtx(wfItem(7));
    const partial = { ...ctx, faces: { A: FACES.A } } as DragCtx;
    const r = solveSnap(partial); // 只剩 A 面：仍应吸附 A:0（不因缺 B/C 抛错）
    expect(r.nudge.y).toBeLessThan(0);
  });

  it('常量契约：SNAP_THRESHOLD_PX=8 / SNAP_PROXIMITY_PX=24（§4.9 政策表 + G4-P1-1 邻近门）', () => {
    expect(SNAP_THRESHOLD_PX).toBe(8);
    expect(SNAP_PROXIMITY_PX).toBe(24);
  });

  /* ==================== G4-P1-1 回归：邻近门（防方向反转的存留机制） ==================== */

  it('G4-P1-1 回归：v 从 0 扫到 0.12（240 帧），nudge.y 符号翻转 ≤1 次', () => {
    // 复现审计场景：u=0.2、w=0.03、h=0.02 的窄物品贴墙地交线拖动。修复前，
    // 36 个静态点的 y 值把全屏切成吸引带——探测点只要 dy≤8px 就有 y 候选（dx
    // 可达数百 px），随 v 扫动会交替命中不同静态点/不同探测点，nudge.y 符号反复
    // 翻转（实测旧实现同一扫参 10 次翻转）。修复后：邻近门砍掉远端候选 →
    // 全扫参翻转 ≤1 次（允许跨越参考边界的一次方向变化）。刀4 去状态化后锁族
    // 匹配已删，防方向反转完全由存留的邻近门承担——本用例即其回归防线。
    let prevSign = 0;
    let flips = 0;
    let snappedFrames = 0;
    const STEPS = 240;
    for (let i = 0; i <= STEPS; i++) {
      const v = (0.12 * i) / STEPS;
      const item = makeItem({ id: 'drag', faceId: 'A', u: 0.2, v, w: 0.03, h: 0.02 });
      const ctx: DragCtx = {
        dragged: item,
        face: FACES.A,
        faces: FACES,
        sameFaceItems: [],
        probePtsScreen: probesOf(item),
        modifiers: { ctrl: false },
      };
      const r = solveSnap(ctx);
      const sign = Math.sign(r.nudge.y);
      if (sign !== 0 && prevSign !== 0 && sign !== prevSign) flips++;
      if (sign !== 0) {
        prevSign = sign;
        snappedFrames++;
      }
    }
    expect(snappedFrames).toBeGreaterThan(0); // 扫参确实经过吸附区（非"全都不吸"假绿）
    expect(flips).toBeLessThanOrEqual(1);
  });

  it('G4-P1-1 回归：远端静态点不吸引（dx=400px/dy=5px 不成候选），近旁静态点仍吸引', () => {
    // 受控探测点：5 个探测点全部放到 (240,255) 附近。SEVEN_POINTS 中 y=260 的
    // 静态点 x=640（A:0#p1 / A:1#p0 / B:0#p0 / B:3#p1 / C:1#p1 / C:2#p0），
    // 与探测点构成 dx≈400、dy≈5——旧规则判 y 轴（|dx|>|dy|）且 gap=5≤8，会成为
    // 合法候选（全屏吸引带的直接成因）；邻近门要求另一轴分量 ≤24 → 全部拦下。
    const item = makeItem({ id: 'drag', faceId: 'A', u: 0.35, v: 0.2, w: 0.05, h: 0.04 });
    const far: Vec2[] = [
      { x: 240, y: 255 },
      { x: 250, y: 255 },
      { x: 260, y: 256 },
      { x: 270, y: 256 },
      { x: 280, y: 257 },
    ];
    const ctxFar: DragCtx = {
      dragged: item,
      face: FACES.A,
      faces: FACES,
      sameFaceItems: [],
      probePtsScreen: far,
      modifiers: { ctrl: false },
    };
    // 断言构造确实命中"旧判据会吸、新判据不吸"的区间：dy 在旧 8px 门内、
    // 另一轴分量远超邻近界（否则本用例会退化为无效对照）。
    expect(Math.abs(far[0]!.y - 260)).toBeLessThan(SNAP_THRESHOLD_PX);
    expect(Math.abs(far[0]!.x - 640)).toBeGreaterThan(SNAP_PROXIMITY_PX);
    const rFar = solveSnap(ctxFar);
    expect(rFar.nudge).toEqual({ x: 0, y: 0 });
    expect(rFar.guides).toHaveLength(0);
    expect(rFar.activeAxes).toEqual({ x: false, y: false });

    // 对照组：同一静态点 (640,260) 近旁 5px 的探测点仍能吸附（门限不是"关掉吸附"）
    const near: Vec2[] = [
      { x: 640, y: 255 },
      { x: 650, y: 255 },
      { x: 660, y: 256 },
      { x: 630, y: 256 },
      { x: 645, y: 257 },
    ];
    const ctxNear: DragCtx = {
      ...ctxFar,
      probePtsScreen: near,
    };
    const rNear = solveSnap(ctxNear);
    expect(rNear.nudge.y).not.toBe(0);
    expect(rNear.activeAxes.y).toBe(true);
  });
});

/* ==================== V1/E1：网格吸附（§6 矩阵"吸附：网格"行） ==================== */

