/** B1 三面派生与命中测试（docs/07 §3.2/§4.1/§4.9 归属本模块的测试要点 1-7） */
import { describe, expect, it } from 'vitest';
import fc from 'fast-check';
import type { FaceId, Quad, Vec2 } from '../../../src/editor/constraints/types';
import { FaceGeometryError } from '../../../src/editor/constraints/types';
import { applyH, solveAffine } from '../../../src/editor/constraints/geometry/homography';
import { deriveFaces, hitTestFace, hitTestFaceStable, hitTestItem } from '../../../src/editor/constraints/geometry/faces';
import { EPS_UV } from '../../../src/editor/constraints/geometry/eps';
import { makeGeometry, makeItem, makeScene, SEVEN_POINTS } from '../fixtures/scene7';

const SEED = 20261103; // 固定 seed：与 homography/orient.test 同策略，失败可复现（§2.6）

/** UV 单位方（与 faces.ts 内部约定一致的测试侧副本） */
const UNIT_SQUARE: Quad = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];

/** §3.2 归属表的期望 quad（唯一权威；逐点断言用） */
const EXPECT_QUADS: Record<FaceId, Quad> = {
  A: [
    SEVEN_POINTS.pOuterLeftBottom,
    SEVEN_POINTS.pInnerBottom,
    SEVEN_POINTS.pInnerTop,
    SEVEN_POINTS.pOuterLeftTop,
  ],
  B: [
    SEVEN_POINTS.pInnerBottom,
    SEVEN_POINTS.pOuterRightBottom,
    SEVEN_POINTS.pOuterRightTop,
    SEVEN_POINTS.pInnerTop,
  ],
  C: [
    SEVEN_POINTS.pNearCenter,
    SEVEN_POINTS.pOuterRightBottom,
    SEVEN_POINTS.pInnerBottom,
    SEVEN_POINTS.pOuterLeftBottom,
  ],
};

const FACE_IDS = ['A', 'B', 'C'] as const;

/** round-trip 采样：UV 4 角 + 中心（要点 1） */
const UV_SAMPLES: readonly Vec2[] = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
  { x: 0.5, y: 0.5 },
];

/* ---------------- 要点 1：SEVEN_POINTS 派生 ---------------- */

describe('deriveFaces·SEVEN_POINTS 派生（§3.2 归属表）', () => {
  const faces = deriveFaces(makeGeometry(), 'perspective');

  it('A/B/C quad 与 §3.2 表逐点相等（UV 角对应序）', () => {
    for (const id of FACE_IDS) {
      const q = faces[id].quad;
      const e = EXPECT_QUADS[id];
      for (let i = 0; i < 4; i++) {
        expect(q[i]!.x).toBe(e[i]!.x);
        expect(q[i]!.y).toBe(e[i]!.y);
      }
    }
  });

  it('kind/faceDepth/quadVersion 正确（§3.2/§4.8/任务契约）', () => {
    for (const id of ['A', 'B'] as const) {
      expect(faces[id].kind).toBe('wall');
      expect(faces[id].faceDepth).toBe(0);
    }
    expect(faces.C.kind).toBe('floor');
    expect(faces.C.faceDepth).toBe(2);
    for (const id of FACE_IDS) expect(faces[id].quadVersion).toBe(1);
  });

  it('h/hInv 全元素有限（§4.9 绝不放 NaN/Inf 进管线）', () => {
    for (const id of FACE_IDS) {
      for (const m of [faces[id].h, faces[id].hInv]) {
        for (let i = 0; i < 9; i++) expect(Number.isFinite(m[i])).toBe(true);
      }
    }
  });

  it('要点1 round-trip：每面 5 个 UV 点 h→hInv 回到原点（实测 max err ≈ 1.0e-15，阈值 1e-12 留裕度）', () => {
    for (const id of FACE_IDS) {
      const f = faces[id];
      for (const uv of UV_SAMPLES) {
        const fwd = applyH(f.h, uv.x, uv.y);
        expect(Number.isFinite(fwd.x)).toBe(true);
        expect(Number.isFinite(fwd.y)).toBe(true);
        const back = applyH(f.hInv, fwd.x, fwd.y);
        const err = Math.hypot(back.x - uv.x, back.y - uv.y);
        // 实测（SEVEN_POINTS 三面 × 5 采样点）max err = 1.007e-15：屏幕中转误差
        // ~1e-9 px（homography.test 要点1）反解回 UV 域再缩小 ~面宽倍；
        // 阈值 1e-12（任务上界 1e-6，此处收紧 6 个数量级仍留裕度）
        expect(err).toBeLessThan(1e-12);
      }
    }
  });

  it('补充：UV 四角经 h 恰映射到 quad 对应角（UV 角序契约，误差 <1e-9 px）', () => {
    for (const id of FACE_IDS) {
      const f = faces[id];
      for (let i = 0; i < 4; i++) {
        const m = applyH(f.h, UNIT_SQUARE[i]!.x, UNIT_SQUARE[i]!.y);
        expect(Math.hypot(m.x - f.quad[i]!.x, m.y - f.quad[i]!.y)).toBeLessThan(1e-9);
      }
    }
  });
});

/* ---------------- 要点 2：命中 ---------------- */

describe('hitTestFace（§4.1 命中/误差最小/tie-break）', () => {
  const faces = deriveFaces(makeGeometry(), 'perspective');

  it('明显在三面内部的屏幕点各命中对应面（面 quad 重心）', () => {
    // 三组重心均距本面边界 >100px、距邻面边界亦远（无多面候选歧义）
    expect(hitTestFace({ x: 370, y: 185 }, faces)).toBe('A'); // 左墙内部
    expect(hitTestFace({ x: 910, y: 185 }, faces)).toBe('B'); // 右墙内部
    expect(hitTestFace({ x: 640, y: 390 }, faces)).toBe('C'); // 地面内部
  });

  it('pInnerBottom（三面交界）：返回重投影误差最小的候选，且确定性一致（重复 100 次）', () => {
    const p = SEVEN_POINTS.pInnerBottom;
    const hit = hitTestFace(p, faces);
    expect(hit).not.toBeNull();
    expect(FACE_IDS).toContain(hit);

    // 行为断言（非实现复读）：独立算三面候选的重投影误差，返回面须为最小者
    const errs = new Map<FaceId, number>();
    for (const id of FACE_IDS) {
      const f = faces[id];
      const r = applyH(f.hInv, p.x, p.y);
      if (
        r.w > 1e-12 &&
        r.x >= -EPS_UV && r.x <= 1 + EPS_UV &&
        r.y >= -EPS_UV && r.y <= 1 + EPS_UV
      ) {
        const back = applyH(f.h, r.x, r.y);
        errs.set(id, Math.hypot(back.x - p.x, back.y - p.y));
      }
    }
    // 三面在 pInnerBottom 处共享角点，应至少有 2 面进入候选（误差 ~1e-10 平票带）
    expect(errs.size).toBeGreaterThanOrEqual(2);
    const minErr = Math.min(...errs.values());
    expect(errs.get(hit!)).toBe(minErr);

    for (let i = 0; i < 100; i++) expect(hitTestFace(p, faces)).toBe(hit);
  });

  it('交界邻域点（±3px 八方向）：非 null 且重复 20 次确定一致', () => {
    const c = SEVEN_POINTS.pInnerBottom;
    for (const [dx, dy] of [[3, 0], [-3, 0], [0, 3], [0, -3], [3, 3], [3, -3], [-3, 3], [-3, -3]] as const) {
      const p = { x: c.x + dx, y: c.y + dy };
      const hit = hitTestFace(p, faces);
      expect(hit).not.toBeNull();
      for (let i = 0; i < 20; i++) expect(hitTestFace(p, faces)).toBe(hit);
    }
  });

  it('空白区（远离三面）→ null', () => {
    expect(hitTestFace({ x: 640, y: 700 }, faces)).toBeNull(); // pNearCenter 下方 60px
    expect(hitTestFace({ x: 10, y: 10 }, faces)).toBeNull(); // 左上角空白
  });
});

/* ---------------- 要点 3：退化防护 ---------------- */

describe('deriveFaces·退化防护（§4.1 判据①②③/§4.9 构造性校验）', () => {
  it('凹四边形（翻转 pInnerBottom 进 A 内部）→ FaceGeometryError（凸性判据）', () => {
    // A=[(120,330),(400,150),(640,60),(80,90)]：四组叉积异号（处理序 A 在前）
    const bad = makeGeometry({ pInnerBottom: { x: 400, y: 150 } });
    expect(() => deriveFaces(bad, 'perspective')).toThrowError(FaceGeometryError);
    expect(() => deriveFaces(bad, 'perspective')).toThrowError(/凸性/);
  });

  it('三点近共线（pInnerBottom 落在 pOuterLeftBottom→pInnerTop 线上偏 1e-7）→ FaceGeometryError（共线判据）', () => {
    // 构造：q1' = 线上 t=0.8 处 + 1e-7×左法向（保持 A 的旋向与凸性，仅判据②触发）：
    // |orient(q0,q1',q2)| = 1e-7×|q0q2| = 5.9e-5 < 1e-9×对角线² ≈ 2.7e-4
    const q0 = SEVEN_POINTS.pOuterLeftBottom;
    const q2 = SEVEN_POINTS.pInnerTop;
    const dx = q2.x - q0.x;
    const dy = q2.y - q0.y;
    const L = Math.hypot(dx, dy);
    const t = 0.8;
    const eps = 1e-7;
    const leftN = { x: -dy / L, y: dx / L }; // q0→q2 左法向（原 pInnerBottom 所在侧）
    const nearCollinear = makeGeometry({
      pInnerBottom: { x: q0.x + t * dx + eps * leftN.x, y: q0.y + t * dy + eps * leftN.y },
    });
    expect(() => deriveFaces(nearCollinear, 'perspective')).toThrowError(FaceGeometryError);
    expect(() => deriveFaces(nearCollinear, 'perspective')).toThrowError(/共线/);
  });

  it('极端透视（近边 18px / 远边 600px 发散梯形墙，远:近=33:1）→ FaceGeometryError，消息含面 id 与"消失线"（判据③）', () => {
    // 判据③的真实触发条件（§4.1"面不跨越消失线"）：quad 贴近/跨过消失线。
    // 发散梯形（近边窄、远边宽 33 倍）的 v=1 边贴近消失线，w(·,1)=18/600=0.03<0.05。
    // A 面等腰梯形：v=0 近边 [631,649] 宽 18px、v=1 远边 [340,940] 宽 600px
    const fanOut = makeGeometry({
      pOuterLeftBottom: { x: 631, y: 330 },
      pInnerBottom: { x: 649, y: 330 },
      pInnerTop: { x: 940, y: 60 },
      pOuterLeftTop: { x: 340, y: 60 },
    });
    expect(() => deriveFaces(fanOut, 'perspective')).toThrowError(FaceGeometryError);
    expect(() => deriveFaces(fanOut, 'perspective')).toThrowError(/A/);
    expect(() => deriveFaces(fanOut, 'perspective')).toThrowError(/消失线/);
  });

  it('对照：收窄梯形（近边 600px / 远边 18px）不触发判据③（w(0,0)=1 锚定，min|w|≈1 ≥ 0.05）', () => {
    // 正常透视（远小近大）的 w(四角)≈{1,1,33,33}：w(0,0)被 H[8]=1 契约锚定为 1，
    // 远角 w≈底宽/顶宽=33——分母远离 0，面不贴近消失线，判据③不触发属正确行为。
    // （近边端点 y 错开 20px，避免 C 面 q1q2q3 三点共线先触发判据②）
    const narrow = makeGeometry({
      pOuterLeftBottom: { x: 340, y: 340 },
      pInnerBottom: { x: 940, y: 320 },
      pInnerTop: { x: 649, y: 60 },
      pOuterLeftTop: { x: 631, y: 60 },
      pOuterRightBottom: { x: 1160, y: 360 },
    });
    expect(() => deriveFaces(narrow, 'perspective')).not.toThrow();
  });
});

/* ---------------- 要点 4：等距特化与自动降级 ---------------- */

describe('等距特化与仿射自动降级（§4.1 等距特化路径）', () => {
  /** 平行四边形化 7 点布局：A/B/C 的 quad 均为单位方的仿射像（对边向量相等）：
   *  A: IB−OLB=(520,−70)=IT−OLT；B: ORB−IB=(520,70)=ORT−IT；C: ORB−NC=(520,−70)=IB−OLB */
  const ISO_GEO = makeGeometry({
    pOuterLeftTop: { x: 80, y: 90 },
    pInnerTop: { x: 600, y: 20 }, // OLT + (520,−70)
    pOuterLeftBottom: { x: 120, y: 330 },
    pInnerBottom: { x: 640, y: 260 },
    pOuterRightTop: { x: 1120, y: 90 }, // IT + (520,70)
    pOuterRightBottom: { x: 1160, y: 330 },
    pNearCenter: { x: 640, y: 400 }, // ORB − (520,−70)
  });

  it('isometric 模式：三面 h[6]=h[7]=0（solveAffine 契约精确值）', () => {
    const faces = deriveFaces(ISO_GEO, 'isometric');
    for (const id of FACE_IDS) {
      expect(faces[id].h[6]).toBe(0);
      expect(faces[id].h[7]).toBe(0);
      expect(faces[id].hInv[6]).toBe(0);
      expect(faces[id].hInv[7]).toBe(0);
    }
  });

  it('perspective 模式同布局自动降级：h/hInv 与 solveAffine 逐元素逐位一致（Object.is）', () => {
    const faces = deriveFaces(ISO_GEO, 'perspective');
    const isoPts = ISO_GEO.points;
    // ISO 布局自身的 §3.2 归属 quad（非 SEVEN_POINTS 的 EXPECT_QUADS）
    const isoQuads: Record<FaceId, Quad> = {
      A: [isoPts.pOuterLeftBottom, isoPts.pInnerBottom, isoPts.pInnerTop, isoPts.pOuterLeftTop],
      B: [isoPts.pInnerBottom, isoPts.pOuterRightBottom, isoPts.pOuterRightTop, isoPts.pInnerTop],
      C: [isoPts.pNearCenter, isoPts.pOuterRightBottom, isoPts.pInnerBottom, isoPts.pOuterLeftBottom],
    };
    for (const id of FACE_IDS) {
      const quad = isoQuads[id];
      const directH = solveAffine(UNIT_SQUARE, quad);
      const directHInv = solveAffine(quad, UNIT_SQUARE);
      for (let i = 0; i < 9; i++) {
        expect(Object.is(faces[id].h[i], directH[i])).toBe(true);
        expect(Object.is(faces[id].hInv[i], directHInv[i])).toBe(true);
      }
      expect(faces[id].h[6]).toBe(0); // 已替换为仿射（非保留真单应）
    }
  });

  it('isometric 模式对非仿射布局（SEVEN_POINTS）→ FaceGeometryError（错误面统一）', () => {
    // C 面菱形无平行对边（§3.2），等距模式不可表达；须抛 FaceGeometryError 而非普通 Error
    expect(() => deriveFaces(makeGeometry(), 'isometric')).toThrowError(FaceGeometryError);
    expect(() => deriveFaces(makeGeometry(), 'isometric')).toThrowError(/仿射/);
  });

  it('对照：SEVEN_POINTS（真透视）在 perspective 模式下不降级（|h[6]|或|h[7]| ≥ 1e-7）', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    for (const id of FACE_IDS) {
      const degenerate =
        Math.abs(faces[id].h[6]!) < 1e-7 && Math.abs(faces[id].h[7]!) < 1e-7;
      expect(degenerate).toBe(false); // 三面均非平行四边形，须保留真单应
    }
  });

  it('ISO 布局两模式的命中一致（降级不改变拾取语义）', () => {
    const iso = deriveFaces(ISO_GEO, 'isometric');
    const persp = deriveFaces(ISO_GEO, 'perspective');
    // 三面重心附近采样：同一屏幕点两模式命中同面
    for (const id of FACE_IDS) {
      const q = iso[id].quad;
      const centroid = {
        x: (q[0]!.x + q[1]!.x + q[2]!.x + q[3]!.x) / 4,
        y: (q[0]!.y + q[1]!.y + q[2]!.y + q[3]!.y) / 4,
      };
      expect(hitTestFace(centroid, iso)).toBe(id);
      expect(hitTestFace(centroid, persp)).toBe(id);
    }
  });
});

/* ---------------- 要点 5：面命中滞回 ---------------- */

describe('hitTestFaceStable（§4.9 enter 0.5px / exit 2px 滞回）', () => {
  const faces = deriveFaces(makeGeometry(), 'perspective');

  // A/C 交线 = 线段 pOuterLeftBottom→pInnerBottom（A 的 v=0 边，§3.2）
  const a = SEVEN_POINTS.pOuterLeftBottom;
  const b = SEVEN_POINTS.pInnerBottom;
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const L = Math.hypot(dx, dy);
  // 单位法向：(-dy,dx)/L 的 y 分量为正（屏幕向下）→ 指向 C 侧；负偏移为 A 侧
  const n = { x: -dy / L, y: dx / L };
  const linePt = (t: number): Vec2 => ({ x: a.x + t * dx, y: a.y + t * dy });
  const off = (p: Vec2, px: number): Vec2 => ({ x: p.x + px * n.x, y: p.y + px * n.y });

  it('要点5：A/C 交线两侧 ±0.5px 往返 100 组随机点列，lastFaceId 不闪烁（恒保持初始面）', () => {
    fc.assert(
      fc.property(fc.double({ min: 0.2, max: 0.8, noNaN: true }), (t) => {
        const base = linePt(t); // t∈[0.2,0.8]：距交线端点 >100px，最近边恒为交线
        // 交替跨线 ±0.5px（含更小抖动）：偏移量 < exit 2px 缓冲，两初始面均不切换
        for (const px of [0.5, -0.5, 0.5, -0.5, 0.3, -0.4, 0.5, -0.5]) {
          expect(hitTestFaceStable(off(base, px), faces, 'A')).toBe('A');
          expect(hitTestFaceStable(off(base, -px), faces, 'C')).toBe('C');
        }
      }),
      { numRuns: 100, seed: SEED },
    );
  });

  it('要点5：距边界 >2px 外正确切换（深入对侧 3px）', () => {
    const base = linePt(0.5);
    expect(hitTestFaceStable(off(base, 3), faces, 'A')).toBe('C');
    expect(hitTestFaceStable(off(base, -3), faces, 'C')).toBe('A');
  });

  it('滞回效果非巧合：1px 处普通命中已切 C，稳定版保持 A', () => {
    const base = linePt(0.5);
    expect(hitTestFace(off(base, 1), faces)).toBe('C'); // 无滞回：已切到 C
    expect(hitTestFaceStable(off(base, 1), faces, 'A')).toBe('A'); // 有滞回：exit 2px 内保持
  });

  it('enter 门槛 0.5px：lastFaceId=null 时须深入 ≥0.5px 才进入', () => {
    const base = linePt(0.5);
    expect(hitTestFaceStable(off(base, 0.3), faces, null)).toBeNull(); // 进入 0.3px：未达 enter
    expect(hitTestFaceStable(off(base, 0.6), faces, null)).toBe('C'); // 进入 0.6px：进入
  });

  it('死区：旧面已释放（>2px）但新面进入不足 0.5px → 维持 lastFaceId（Schmitt 不切换）', () => {
    // B/C 交线（右墙地交线）中点向 C 侧偏 0.4px：距 A ~260px（已释放）、深入 C 0.4px
    const bcMid = { x: (640 + 1160) / 2, y: (260 + 330) / 2 };
    const eDx = 1160 - 640;
    const eDy = 330 - 260;
    const eL = Math.hypot(eDx, eDy);
    const cSideN = { x: -eDy / eL, y: eDx / eL }; // y 分量为正 → C 侧
    const deadZone = { x: bcMid.x + 0.4 * cSideN.x, y: bcMid.y + 0.4 * cSideN.y };
    expect(hitTestFace(deadZone, faces)).toBe('C'); // 普通命中已是 C
    expect(hitTestFaceStable(deadZone, faces, 'A')).toBe('A'); // 进入不足 0.5px：不切换
  });

  it('远离所有面 → null（无论有无 lastFaceId）', () => {
    expect(hitTestFaceStable({ x: 640, y: 700 }, faces, null)).toBeNull();
    expect(hitTestFaceStable({ x: 640, y: 700 }, faces, 'A')).toBeNull(); // 距 A ~435px，已释放
  });

  it('脏 lastFaceId（faces 中不存在的面）入口归一为 null，不回传脏值', () => {
    // C 内部点 + 脏 lastFaceId：保持分支不可用（面不存在），enter 判定后正常命中 C
    expect(hitTestFaceStable({ x: 640, y: 390 }, faces, 'X' as unknown as FaceId)).toBe('C');
    // enter 不足 0.5px 处 + 脏 lastFaceId：不切换 → null（而非回传 'X'）
    const base = linePt(0.5);
    expect(hitTestFaceStable(off(base, 0.3), faces, 'X' as unknown as FaceId)).toBeNull();
  });
});

/* ---------------- 要点 6：物品拾取 ---------------- */

describe('hitTestItem（§4.1/§5.1 阶段 0：按绘制序拾取）', () => {
  const faces = deriveFaces(makeGeometry(), 'perspective');
  // C 面两物品：it_far=[0.3,0.6]²、it_near=[0.45,0.75]²，屏投影重叠区 [0.45,0.6]²
  const itFar = makeItem({ id: 'it_far', faceId: 'C', u: 0.3, v: 0.3, w: 0.3, h: 0.3 });
  const itNear = makeItem({ id: 'it_near', faceId: 'C', u: 0.45, v: 0.45, w: 0.3, h: 0.3 });
  const scene = makeScene({ items: [itFar, itNear] });

  /** UV 点 → 屏幕点（faces.C.h 正变换） */
  const uvToPx = (u: number, v: number): Vec2 => {
    const r = applyH(faces.C.h, u, v);
    return { x: r.x, y: r.y };
  };
  const overlapP = uvToPx(0.525, 0.525); // 重叠区中心

  it('要点6：屏投影重叠时拾取 drawOrder 靠后者（数组尾=最近）', () => {
    expect(hitTestItem(overlapP, scene, ['it_far', 'it_near'], faces)).toBe('it_near');
  });

  it('drawOrder 反转则拾取反转（序语义由调用方传入，尾=最近）', () => {
    expect(hitTestItem(overlapP, scene, ['it_near', 'it_far'], faces)).toBe('it_far');
  });

  it('指针空白（两物品区域外）→ null', () => {
    expect(hitTestItem(uvToPx(0.05, 0.05), scene, ['it_far', 'it_near'], faces)).toBeNull();
    expect(hitTestItem(uvToPx(0.9, 0.1), scene, ['it_far', 'it_near'], faces)).toBeNull();
  });

  it('faceId 无效的物品跳过（脏数据防御）', () => {
    const itBad = makeItem({
      id: 'it_bad',
      faceId: 'X' as unknown as FaceId, // 运行时脏数据（类型层无法表达，故断言绕过）
      u: 0.3,
      v: 0.3,
      w: 0.3,
      h: 0.3,
    });
    const scene2 = makeScene({ items: [itBad, itNear] });
    // 指针在 it_bad 的 UV 区域（与 it_near 重叠）：跳过 it_bad 命中 it_near
    expect(hitTestItem(overlapP, scene2, ['it_bad', 'it_near'], faces)).toBe('it_near');
    // 仅含无效 faceId 物品 → null
    expect(hitTestItem(overlapP, makeScene({ items: [itBad] }), ['it_bad'], faces)).toBeNull();
  });

  it('drawOrder 中的幽灵 id（已删物品）跳过', () => {
    expect(hitTestItem(overlapP, scene, ['it_ghost', 'it_far', 'it_near'], faces)).toBe('it_near');
  });
});

/* ---------------- 要点 7：确定性 ---------------- */

describe('确定性（§2.6 同输入同输出、逐位一致）', () => {
  it('deriveFaces 同输入两次调用全字段逐位一致（Object.is，含 ±0 区分）', () => {
    const f1 = deriveFaces(makeGeometry(), 'perspective');
    const f2 = deriveFaces(makeGeometry(), 'perspective');
    for (const id of FACE_IDS) {
      expect(f1[id].id).toBe(f2[id].id);
      expect(f1[id].kind).toBe(f2[id].kind);
      expect(f1[id].faceDepth).toBe(f2[id].faceDepth);
      expect(f1[id].quadVersion).toBe(f2[id].quadVersion);
      for (let i = 0; i < 4; i++) {
        expect(Object.is(f1[id].quad[i]!.x, f2[id].quad[i]!.x)).toBe(true);
        expect(Object.is(f1[id].quad[i]!.y, f2[id].quad[i]!.y)).toBe(true);
      }
      for (let i = 0; i < 9; i++) {
        expect(Object.is(f1[id].h[i], f2[id].h[i])).toBe(true);
        expect(Object.is(f1[id].hInv[i], f2[id].hInv[i])).toBe(true);
      }
    }
  });

  it('hitTestFace/hitTestItem 同输入多次调用逐位一致', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    const p = SEVEN_POINTS.pInnerBottom;
    const first = hitTestFace(p, faces);
    for (let i = 0; i < 50; i++) expect(hitTestFace(p, faces)).toBe(first);

    const it = makeItem({ id: 'it_1', faceId: 'A', u: 0.2, v: 0.2, w: 0.5, h: 0.5 });
    const scene = makeScene({ items: [it] });
    const pr = applyH(faces.A.h, 0.4, 0.4);
    const pick = { x: pr.x, y: pr.y };
    for (let i = 0; i < 50; i++) {
      expect(hitTestItem(pick, scene, ['it_1'], faces)).toBe('it_1');
    }
  });

  it('hitTestFaceStable 同输入多次调用逐位一致（含滞回各分支）', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    const samples: readonly Vec2[] = [
      { x: 370, y: 185 }, // A 内部（enter 分支）
      { x: 640, y: 390 }, // C 内部
      { x: 640, y: 700 }, // 空白（null 分支）
      SEVEN_POINTS.pInnerBottom, // 交界
    ];
    for (const p of samples) {
      for (const last of [null, 'A', 'B', 'C'] as const) {
        const r = hitTestFaceStable(p, faces, last);
        for (let i = 0; i < 20; i++) expect(hitTestFaceStable(p, faces, last)).toBe(r);
      }
    }
  });
});
