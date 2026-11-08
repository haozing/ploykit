/** §4.3 边界钳制单测（owner: A2）。覆盖文档"测试要点"1–7 与语义示例（左墙墙地交线 / B 面内角竖线）。
 *  【精简 2026-11-05·刀3】clampToSlot（槽域三态裁决）用例已随函数删除移除。 */
import { describe, expect, it } from 'vitest';
import * as fc from 'fast-check';
import {
  anchorPoint,
  applyResizeLimits,
  centeredRotationAnchor,
  clampToFace,
  rotFootprintAabb,
} from '../../../src/editor/constraints/constraints/clamp';
import type { AnchorClamp, Face, Mat3, Quad, Vec2 } from '../../../src/editor/constraints/types';
import { EPS_UV } from '../../../src/editor/constraints/geometry/eps';
import { makeItem } from '../fixtures/scene7';

/* ---------------- fixtures ---------------- */

/** 占位矩阵/四边形：clamp 模块不读 quad/H（UV 域已归一，§4.3），给最小合法值即可 */
const PLACEHOLDER_MAT: Mat3 = [1, 0, 0, 0, 1, 0, 0, 0, 1];
const PLACEHOLDER_QUAD: Quad = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];

/** 手工最小合法 Face（faceDepth=0 的 wall 面 = 左墙 A；quadVersion=1） */
const FACE_A: Face = {
  id: 'A',
  kind: 'wall',
  quad: PLACEHOLDER_QUAD,
  faceDepth: 0,
  h: PLACEHOLDER_MAT,
  hInv: PLACEHOLDER_MAT,
  quadVersion: 1,
};
const FACE_B: Face = { ...FACE_A, id: 'B' };
const FACE_C: Face = { ...FACE_A, id: 'C', kind: 'floor', faceDepth: 2 };

/** 文档 §4.3 示例："左墙物品左下角不越墙地交线" = anchor:'ll', n:(0,1), c:0 */
const HP_LL_SKirting: AnchorClamp = { anchor: 'll', n: { x: 0, y: 1 }, c: 0, level: 'required' };
/** 斜向半平面：n 归一化 (0.6,0.8)、c=−0.2（3√/5 直角三角形法向） */
const HP_SLANT: AnchorClamp = { anchor: 'll', n: { x: 0.6, y: 0.8 }, c: -0.2, level: 'required' };

/* ---------------- fast-check 生成器（固定 seed，确定性） ---------------- */

const arbCoord = fc.double({ min: -2, max: 3, noNaN: true });
/** 尺寸两档：常规档 + 近 1 档（覆盖 w>1−EPS 拒绝分支的采样）。
 *  fc3 的加权 frequency 已并入 oneof：条目形状 { weight, arbitrary } */
const arbSize = fc.oneof(
  { weight: 8, arbitrary: fc.double({ min: 1e-3, max: 0.98, noNaN: true }) },
  { weight: 2, arbitrary: fc.double({ min: 0.98, max: 1, noNaN: true }) },
);
const arbPose = fc.record({ u: arbCoord, v: arbCoord, w: arbSize, h: arbSize });
/** 小尺寸位姿（w,h ≤ 0.4）：保证斜向半平面与面内区间交集有裕量（一次投影必收敛，见实现注释） */
const arbPoseSmall = fc.record({
  u: arbCoord,
  v: arbCoord,
  w: fc.double({ min: 0.01, max: 0.4, noNaN: true }),
  h: fc.double({ min: 0.01, max: 0.4, noNaN: true }),
});

/** 半平面求值：dot(n, anchor) + c */
function hpValue(pose: { u: number; v: number; w: number; h: number }, hp: AnchorClamp): number {
  const a: Vec2 = anchorPoint(pose, hp.anchor);
  return hp.n.x * a.x + hp.n.y * a.y + hp.c;
}

/* ================= anchorPoint ================= */

describe('anchorPoint（§4.3 锚角坐标）', () => {
  it('五锚点坐标：ll/lr/ul/ur/center（用二进友好值做逐位精确断言）', () => {
    const it0 = { u: 0.125, v: 0.25, w: 0.25, h: 0.5 };
    expect(anchorPoint(it0, 'll')).toEqual({ x: 0.125, y: 0.25 });
    expect(anchorPoint(it0, 'lr')).toEqual({ x: 0.375, y: 0.25 });
    expect(anchorPoint(it0, 'ul')).toEqual({ x: 0.125, y: 0.75 });
    expect(anchorPoint(it0, 'ur')).toEqual({ x: 0.375, y: 0.75 });
    expect(anchorPoint(it0, 'center')).toEqual({ x: 0.25, y: 0.5 });
  });
});

/* ================= clampToFace ================= */

describe('clampToFace（§4.3 区间+半平面钳制）', () => {
  it('要点1：随机 1000 组 {u,v,w,h}（u,v∈[−2,3]、w,h∈(0,1]）contains 恒成立；w>1−EPS 返回 null', () => {
    fc.assert(
      fc.property(arbPose, (p) => {
        const r = clampToFace(p, FACE_A);
        if (p.w > 1 - EPS_UV || p.h > 1 - EPS_UV) {
          // 物品宽/高大于面：区间为空 → required 拒绝信号
          expect(r).toBeNull();
        } else {
          expect(r).not.toBeNull();
          if (r !== null) {
            expect(r.u).toBeGreaterThanOrEqual(-EPS_UV);
            expect(r.u).toBeLessThanOrEqual(1 - p.w + EPS_UV);
            expect(r.v).toBeGreaterThanOrEqual(-EPS_UV);
            expect(r.v).toBeLessThanOrEqual(1 - p.h + EPS_UV);
          }
        }
        // 确定性：同输入两次调用逐位一致
        expect(clampToFace(p, FACE_A)).toEqual(r);
      }),
      { numRuns: 1000, seed: 41001 },
    );
  });

  it('要点1 分支（crafted）：w/h ≥ 1−EPS 邻域的拒绝与不拒绝边界', () => {
    expect(clampToFace({ u: 0.2, v: 0.2, w: 1, h: 0.5 }, FACE_A)).toBeNull();
    expect(clampToFace({ u: 0.2, v: 0.2, w: 0.5, h: 1 }, FACE_A)).toBeNull();
    expect(clampToFace({ u: 0.2, v: 0.2, w: 1 - 1e-7, h: 0.5 }, FACE_A)).toBeNull(); // w>1−EPS
    expect(clampToFace({ u: 0.2, v: 0.2, w: 0.5, h: 1 - 1e-7 }, FACE_A)).toBeNull(); // h>1−EPS
    // 恰在阈值之下（w=1−2EPS ≤ 1−EPS）：区间非空（宽 2EPS），不拒绝、钳到 [0,2EPS]
    const border = clampToFace({ u: 0.5, v: 0.5, w: 1 - 2 * EPS_UV, h: 0.25 }, FACE_A);
    expect(border).not.toBeNull();
    if (border !== null) {
      expect(border.u).toBeGreaterThanOrEqual(-EPS_UV);
      expect(border.u).toBeLessThanOrEqual(2 * EPS_UV + EPS_UV);
      expect(border.v).toBe(0.5); // v 本就合法（h=0.25 → v∈[0,0.75]），分轴独立不动
    }
  });

  it('要点2：目标仅 u 越界 → v 逐位不动（沿边滑动）', () => {
    const right = clampToFace({ u: 1.5, v: 0.5, w: 0.25, h: 0.25 }, FACE_A);
    expect(right).toEqual({ u: 0.75, v: 0.5 });
    const left = clampToFace({ u: -1.25, v: 0.5, w: 0.25, h: 0.25 }, FACE_A);
    expect(left).toEqual({ u: 0, v: 0.5 });
    const top = clampToFace({ u: 0.5, v: 1.5, w: 0.25, h: 0.25 }, FACE_A);
    expect(top).toEqual({ u: 0.5, v: 0.75 });
  });

  it('要点2：两轴同越界 → 收敛到角点侧（负向→(0,0)；正向→(1−w,1−h)）', () => {
    const neg = clampToFace({ u: -1, v: -1, w: 0.25, h: 0.25 }, FACE_A);
    expect(neg).toEqual({ u: 0, v: 0 });
    const pos = clampToFace({ u: 2, v: 2, w: 0.25, h: 0.25 }, FACE_A);
    expect(pos).toEqual({ u: 0.75, v: 0.75 });
  });

  it('要点2（属性）：v 为内点时任意 u 越界均有 v′ === v（分轴独立）', () => {
    fc.assert(
      fc.property(
        arbCoord,
        fc.double({ min: 0.2, max: 0.8, noNaN: true }),
        fc.double({ min: 0.01, max: 0.1, noNaN: true }),
        (u, v, h) => {
          const r = clampToFace({ u, v, w: 0.25, h }, FACE_A);
          expect(r).not.toBeNull();
          if (r !== null) expect(r.v).toBe(v); // v∈[0.2,0.8] ⊆ [0,1−h]，分轴钳制不触碰 v
        },
      ),
      { numRuns: 500, seed: 41002 },
    );
  });

  it('文档语义示例：左墙物品左下角不越墙地交线（ll + n=(0,1) + c=0 与 v 区间下界组合）', () => {
    // faceId:'A' 物品被拖到交线（v=0）以下：区间下界即交线，钳回 v=0，u 不动
    const item = makeItem({ faceId: 'A', u: 0.2, v: -0.3, w: 0.25, h: 0.5 });
    const r = clampToFace(item, FACE_A, [HP_LL_SKirting]);
    expect(r).toEqual({ u: 0.2, v: 0 });
    // 两轴同时越界 + 半平面：u→0、v→上界，ll 角 v≥0 自然满足
    const item2 = makeItem({ faceId: 'A', u: -0.4, v: 1.9, w: 0.25, h: 0.5 });
    const r2 = clampToFace(item2, FACE_A, [HP_LL_SKirting]);
    expect(r2).toEqual({ u: 0, v: 0.5 });
    expect(hpValue({ u: 0, v: 0.5, w: 0.25, h: 0.5 }, HP_LL_SKirting)).toBeGreaterThanOrEqual(-EPS_UV);
  });

  it('要点3：半平面 n=(0,1),c=0（墙地交线）任意随机位姿钳后 dot(n,ll)+c ≥ −EPS 恒成立', () => {
    fc.assert(
      fc.property(arbPose, (p) => {
        const q = clampToFace(p, FACE_A, [HP_LL_SKirting]);
        if (p.w > 1 - EPS_UV || p.h > 1 - EPS_UV) {
          expect(q).toBeNull();
          return;
        }
        expect(q).not.toBeNull();
        if (q === null) return;
        expect(q.v).toBeGreaterThanOrEqual(-EPS_UV); // dot((0,1),(u,v))+0 = v
        // 区间不变量同时保持
        expect(q.u).toBeGreaterThanOrEqual(-EPS_UV);
        expect(q.u).toBeLessThanOrEqual(1 - p.w + EPS_UV);
        expect(clampToFace(p, FACE_A, [HP_LL_SKirting])).toEqual(q); // 确定性
      }),
      { numRuns: 1000, seed: 41003 },
    );
  });

  it('要点3：斜向半平面 n=(0.6,0.8), c=−0.2 同断言（可行裕量尺寸，1 轮投影必收敛）', () => {
    fc.assert(
      fc.property(arbPoseSmall, (p) => {
        const q = clampToFace(p, FACE_A, [HP_SLANT]);
        expect(q).not.toBeNull();
        if (q === null) return;
        // 半平面不变量：0.6·x_ll + 0.8·y_ll − 0.2 ≥ −EPS
        expect(hpValue({ u: q.u, v: q.v, w: p.w, h: p.h }, HP_SLANT)).toBeGreaterThanOrEqual(-EPS_UV);
        // 区间不变量同时保持
        expect(q.u).toBeGreaterThanOrEqual(-EPS_UV);
        expect(q.u).toBeLessThanOrEqual(1 - p.w + EPS_UV);
        expect(q.v).toBeGreaterThanOrEqual(-EPS_UV);
        expect(q.v).toBeLessThanOrEqual(1 - p.h + EPS_UV);
        expect(clampToFace(p, FACE_A, [HP_SLANT])).toEqual(q); // 确定性
      }),
      { numRuns: 1000, seed: 41004 },
    );
  });

  it('要点3（crafted）：斜向半平面把左下角从原点侧推上合法线（一次投影、坐标精确）', () => {
    // ll=(0.125,0.25)：d = 0.075+0.2−0.2 = 0.075 ≥ 0 不动
    const ok = clampToFace({ u: 0.125, v: 0.25, w: 0.25, h: 0.25 }, FACE_A, [HP_SLANT]);
    expect(ok).toEqual({ u: 0.125, v: 0.25 });
    // ll=(0.0,0.125)：d = 0+0.1−0.2 = −0.1 → Δ = 0.1·(0.6,0.8) ≈ (0.06,0.08)，落在线上且仍在面内。
    // n=(0.6,0.8) 非二进精确值，位移结果用 1e-12 容差断言（§3.5 浮点判等走容差）
    const pushed = clampToFace({ u: 0, v: 0.125, w: 0.25, h: 0.25 }, FACE_A, [HP_SLANT]);
    expect(pushed).not.toBeNull();
    if (pushed !== null) {
      expect(pushed.u).toBeCloseTo(0.06, 12);
      expect(pushed.v).toBeCloseTo(0.205, 12);
      expect(hpValue({ u: pushed.u, v: pushed.v, w: 0.25, h: 0.25 }, HP_SLANT)).toBeGreaterThanOrEqual(-EPS_UV);
    }
  });

  it('要点4：半平面可行推动——只沿法线位移、正交轴不动', () => {
    // ll 角被要求 u ≥ 0.75（n=(1,0), c=−0.75）；w=0.0625 → u∈[0,0.9375] 可行
    const hp: AnchorClamp = { anchor: 'll', n: { x: 1, y: 0 }, c: -0.75, level: 'required' };
    const q = clampToFace({ u: 0.125, v: 0.5, w: 0.0625, h: 0.25 }, FACE_A, [hp]);
    expect(q).toEqual({ u: 0.75, v: 0.5 }); // v 逐位不动：位移只有法线分量
  });

  it('要点4：半平面与区间冲突（交集为空）→ 保守回退"该次半平面前结果"，区间恒不违反', () => {
    // ll 角被要求 v ≥ 0.8（n=(0,1), c=−0.8）但 h=0.5 → v∈[0,0.5]，交集为空：
    // 迭代 4 轮仍违例 → 返回末轮半平面前结果 = 区间复核后的 (u0, 0.5)（实现注释一致的保守语义）
    const hp: AnchorClamp = { anchor: 'll', n: { x: 0, y: 1 }, c: -0.8, level: 'required' };
    const q = clampToFace({ u: 0.25, v: 0.25, w: 0.25, h: 0.5 }, FACE_A, [hp]);
    expect(q).toEqual({ u: 0.25, v: 0.5 });
    if (q !== null) {
      expect(q.u).toBeGreaterThanOrEqual(-EPS_UV);
      expect(q.u).toBeLessThanOrEqual(1 - 0.25 + EPS_UV);
      expect(q.v).toBeGreaterThanOrEqual(-EPS_UV);
      expect(q.v).toBeLessThanOrEqual(1 - 0.5 + EPS_UV);
    }
  });

  it('要点4：半平面把物品推向另一轴越界后仍可恢复（区间复核 + 迭代收敛）', () => {
    // ul 锚角被要求 y ≥ 0.9（n=(0,1), c=−0.9），h=0.125 → v∈[0,0.875]，ul_y = v+0.125 → v ≥ 0.775 可行
    const hp: AnchorClamp = { anchor: 'ul', n: { x: 0, y: 1 }, c: -0.9, level: 'required' };
    const q = clampToFace({ u: 0.25, v: 0, w: 0.25, h: 0.125 }, FACE_A, [hp]);
    expect(q).toEqual({ u: 0.25, v: 0.775 }); // v 被推到 0.9−h=0.775，恰在区间 [0,0.875] 内
  });

  it('多个 AnchorClamp 依次施加（正交半平面对 → 推到角点）', () => {
    const hps: readonly AnchorClamp[] = [
      { anchor: 'll', n: { x: 1, y: 0 }, c: -0.5, level: 'required' },
      { anchor: 'll', n: { x: 0, y: 1 }, c: -0.5, level: 'required' },
    ];
    const q = clampToFace({ u: 0.125, v: 0.125, w: 0.25, h: 0.25 }, FACE_A, hps);
    expect(q).toEqual({ u: 0.5, v: 0.5 });
  });

  it('文档语义示例：B 面 anchor=lr, n=(1,0), c=0（物品不越内角竖线；区间已隐含，半平面无位移）', () => {
    const hp: AnchorClamp = { anchor: 'lr', n: { x: 1, y: 0 }, c: 0, level: 'required' };
    const q = clampToFace({ u: 0.9, v: 0.25, w: 0.25, h: 0.25 }, FACE_B, [hp]);
    expect(q).toEqual({ u: 0.75, v: 0.25 }); // 区间钳 u→1−w=0.75；lr_x=1 → d=1 ≥ 0 无位移
  });

  it('防御性拒绝：非有限字段 / 非正尺寸 → null；零法线不发散（回退区间基线）', () => {
    expect(clampToFace({ u: NaN, v: 0.2, w: 0.25, h: 0.25 }, FACE_A)).toBeNull();
    expect(clampToFace({ u: 0.2, v: Infinity, w: 0.25, h: 0.25 }, FACE_A)).toBeNull();
    expect(clampToFace({ u: 0.2, v: 0.2, w: 0, h: 0.25 }, FACE_A)).toBeNull();
    expect(clampToFace({ u: 0.2, v: 0.2, w: 0.25, h: -1 }, FACE_A)).toBeNull();
    // 零法线 + c=−1：位移恒为 0 向量，4 轮后保守回退区间基线（不产出 NaN、不死循环）
    const zeroN: readonly AnchorClamp[] = [
      { anchor: 'll', n: { x: 0, y: 0 }, c: -1, level: 'required' },
    ];
    const q = clampToFace({ u: 0.5, v: 0.5, w: 0.25, h: 0.25 }, FACE_A, zeroN);
    expect(q).toEqual({ u: 0.5, v: 0.5 });
  });

  it('extra 为空数组与 undefined 行为一致（区间钳制即终值）', () => {
    const pose = { u: 1.5, v: -0.5, w: 0.25, h: 0.25 };
    expect(clampToFace(pose, FACE_A, [])).toEqual(clampToFace(pose, FACE_A, undefined));
    expect(clampToFace(pose, FACE_C, [])).toEqual({ u: 0.75, v: 0 });
  });

  it('确定性（要点7）：一批含越界/半平面/冲突位姿，两次调用结果逐位一致', () => {
    const hps: readonly AnchorClamp[] = [HP_SLANT, HP_LL_SKirting];
    const poses = [
      { u: 0.2, v: 0.2, w: 0.2, h: 0.2 },
      { u: -2, v: 3, w: 0.5, h: 0.1 },
      { u: 2.9, v: -2, w: 0.05, h: 0.9 },
      { u: 0, v: 0, w: 0.98, h: 0.98 },
      { u: 0.33, v: 0.1, w: 0.4, h: 0.4 },
    ];
    for (const p of poses) {
      const a = clampToFace(p, FACE_A, hps);
      const b = clampToFace(p, FACE_A, hps);
      expect(a).toEqual(b);
      if (a !== null && b !== null) {
        expect(a.u).toBe(b.u);
        expect(a.v).toBe(b.v);
      }
    }
  });
});

/* ================= applyResizeLimits ================= */

describe('applyResizeLimits（§4.3 顺序①：尺寸极值 + 纵横比锁）', () => {
  it('无 lockAspect：min/max 各轴独立钳制', () => {
    const limits = { minW: 0.1, maxW: 1, minH: 0.1, maxH: 1 };
    expect(applyResizeLimits(0.5, 2, limits)).toEqual({ w: 0.5, h: 1 });
    expect(applyResizeLimits(0.01, 0.01, limits)).toEqual({ w: 0.1, h: 0.1 });
    expect(applyResizeLimits(2, 0.05, limits)).toEqual({ w: 1, h: 0.1 });
    expect(applyResizeLimits(0.5, 0.5, limits)).toEqual({ w: 0.5, h: 0.5 }); // 带内不动
  });

  it('要点5：非法 limits（min>max / 任一 ≤0 / 非有限）与非有限输入 → null', () => {
    expect(applyResizeLimits(0.5, 0.5, { minW: 0.6, maxW: 0.5, minH: 0.1, maxH: 1 })).toBeNull();
    expect(applyResizeLimits(0.5, 0.5, { minW: 0.1, maxW: 1, minH: 0.5, maxH: 0.4 })).toBeNull();
    expect(applyResizeLimits(0.5, 0.5, { minW: 0, maxW: 1, minH: 0.1, maxH: 1 })).toBeNull();
    expect(applyResizeLimits(0.5, 0.5, { minW: 0.1, maxW: 1, minH: 0.1, maxH: -1 })).toBeNull();
    expect(applyResizeLimits(0.5, 0.5, { minW: NaN, maxW: 1, minH: 0.1, maxH: 1 })).toBeNull();
    expect(applyResizeLimits(NaN, 0.5, { minW: 0.1, maxW: 1, minH: 0.1, maxH: 1 })).toBeNull();
    expect(applyResizeLimits(0.5, 0, { minW: 0.1, maxW: 1, minH: 0.1, maxH: 1 })).toBeNull();
  });

  it('要点5（属性）：lockAspect 下 1000 组任意 (w,h)——比例保持 <1e-9 且落界限内；比例不可行 → null', () => {
    const arbLimits = fc
      .record({
        minW: fc.double({ min: 0.02, max: 0.3, noNaN: true }),
        spanW: fc.double({ min: 0.05, max: 0.7, noNaN: true }),
        minH: fc.double({ min: 0.02, max: 0.3, noNaN: true }),
        spanH: fc.double({ min: 0.05, max: 0.7, noNaN: true }),
      })
      .map(({ minW, spanW, minH, spanH }) => ({ minW, maxW: minW + spanW, minH, maxH: minH + spanH }));
    const arbWH = fc.record({
      w: fc.double({ min: 0.01, max: 1.5, noNaN: true }),
      h: fc.double({ min: 0.01, max: 1.5, noNaN: true }),
    });
    fc.assert(
      fc.property(arbWH, arbLimits, (wh, L) => {
        const r = applyResizeLimits(wh.w, wh.h, { ...L, lockAspect: true });
        const ratio = wh.w / wh.h;
        // w 的可行区间（闭式）：[max(minW, r·minH), min(maxW, r·maxH)]
        const lo = Math.max(L.minW, ratio * L.minH);
        const hi = Math.min(L.maxW, ratio * L.maxH);
        if (lo > hi) {
          expect(r).toBeNull(); // 比例与界限矛盾：拒绝式（§5.6 resize 拒绝式）
          return;
        }
        expect(r).not.toBeNull();
        if (r === null) return;
        expect(r.w).toBeGreaterThanOrEqual(L.minW - 1e-12);
        expect(r.w).toBeLessThanOrEqual(L.maxW + 1e-12);
        expect(r.h).toBeGreaterThanOrEqual(L.minH - 1e-12);
        expect(r.h).toBeLessThanOrEqual(L.maxH + 1e-12);
        expect(Math.abs(r.w / r.h - ratio)).toBeLessThan(1e-9); // 比例逐位级保持
        expect(applyResizeLimits(wh.w, wh.h, { ...L, lockAspect: true })).toEqual(r); // 确定性
      }),
      { numRuns: 1000, seed: 41005 },
    );
  });

  it('lockAspect（crafted）：超限按短边收缩、低限抬升、比例不可行拒绝', () => {
    // 等比超限：1×1 → 双双触顶 0.5×0.5
    expect(
      applyResizeLimits(1, 1, { minW: 0.1, maxW: 0.5, minH: 0.1, maxH: 0.5, lockAspect: true }),
    ).toEqual({ w: 0.5, h: 0.5 });
    // 2:1 宽扁形 w=1,h=0.5：h 先触顶（短边）→ w 随比例收到 0.6，h=0.3
    expect(
      applyResizeLimits(1, 0.5, { minW: 0.05, maxW: 0.6, minH: 0.05, maxH: 0.4, lockAspect: true }),
    ).toEqual({ w: 0.6, h: 0.3 });
    // 低限抬升：0.01×0.01（1:1）→ 抬到 minW 0.5 → 0.5×0.5
    expect(
      applyResizeLimits(0.01, 0.01, { minW: 0.5, maxW: 1, minH: 0.05, maxH: 1, lockAspect: true }),
    ).toEqual({ w: 0.5, h: 0.5 });
    // 比例不可行：1:1 但 [0.5,1]×[0.1,0.2] 容不下任何正方形 → null
    expect(
      applyResizeLimits(1, 1, { minW: 0.5, maxW: 1, minH: 0.1, maxH: 0.2, lockAspect: true }),
    ).toBeNull();
  });
});


/* ================= 全函数确定性（要点7） ================= */

describe('确定性（§2.6 单元测试约定 / ADR-5）', () => {
  it('要点7：anchorPoint / clampToFace / applyResizeLimits 同输入同输出', () => {
    const anchors: readonly ('ll' | 'lr' | 'ul' | 'ur' | 'center')[] = ['ll', 'lr', 'ul', 'ur', 'center'];
    const pose = { u: 0.3, v: -0.6, w: 0.45, h: 0.7 };
    for (const a of anchors) {
      expect(anchorPoint(pose, a)).toEqual(anchorPoint(pose, a));
    }
    const r1 = clampToFace(pose, FACE_A, [HP_SLANT]);
    const r2 = clampToFace(pose, FACE_A, [HP_SLANT]);
    expect(r1).toEqual(r2);
    const lim = { minW: 0.1, maxW: 0.9, minH: 0.1, maxH: 0.9, lockAspect: true };
    expect(applyResizeLimits(0.95, 0.4, lim)).toEqual(applyResizeLimits(0.95, 0.4, lim));
  });
});

/* ================= E3 旋转语义（§3.1 rotationDeg / §4.3 旋转钳制域） ================= */

describe('rotFootprintAabb（E3：旋转 footprint 外接矩形，§3.1"绕锚点"）', () => {
  it('θ=0 逐位等于输入（外接矩形退化）；θ=360 同 0；θ=45 手算值精确', () => {
    const it0 = { u: 0.2, v: 0.3, w: 0.4, h: 0.2, rotationDeg: 0 };
    const r0 = rotFootprintAabb(it0);
    expect(r0.u).toBe(0.2);
    expect(r0.v).toBe(0.3);
    expect(r0.w).toBe(0.4);
    expect(r0.h).toBe(0.2);
    // θ=360 旋回原位：cos/sin 在 2π 处的 1ulp 噪声不影响 min/max 结构（四角同扰动）
    const r360 = rotFootprintAabb({ ...it0, rotationDeg: 360 });
    expect(r360.u).toBeCloseTo(0.2, 12);
    expect(r360.w).toBeCloseTo(0.4, 9);
    // θ=45°：√2/2 缩放的手算界（w=h=0.2 时外接矩形是边长 0.2·√2 的旋转正方形）
    const s2 = Math.SQRT1_2; // √2/2
    const r45 = rotFootprintAabb({ u: 0, v: 0, w: 0.2, h: 0.2, rotationDeg: 45 });
    expect(r45.w).toBeCloseTo(0.2 * Math.SQRT2, 12);
    expect(r45.h).toBeCloseTo(0.2 * Math.SQRT2, 12);
    // 锚点不动点：θ=45 顺时针时 (w,0)→(w·s, −w·s) 向下伸出 → umin=0、vmin=−w·s
    expect(r45.u).toBeCloseTo(0, 12);
    expect(r45.v).toBeCloseTo(-0.2 * s2, 12);
  });

  it('约定锁定：顺时针为正（UV 平面 u 右 v 上）——θ=90 时局部 +u 轴 (w,0) 指向 v 负方向', () => {
    const r = rotFootprintAabb({ u: 0, v: 0, w: 0.4, h: 0.2, rotationDeg: 90 });
    // (w,0) → (0,−w)：外接矩形 w′=h=0.2、h′=w=0.4，且向下伸出（vmin=−w）
    expect(r.w).toBeCloseTo(0.2, 12);
    expect(r.h).toBeCloseTo(0.4, 12);
    expect(r.u).toBeCloseTo(0, 12);
    expect(r.v).toBeCloseTo(-0.4, 12);
    // 镜像核对：θ=−90 时向上伸出（逆时针）
    const rn = rotFootprintAabb({ u: 0, v: 0, w: 0.4, h: 0.2, rotationDeg: -90 });
    expect(rn.v).toBeCloseTo(0, 12);
    expect(rn.u).toBeCloseTo(-0.2, 12);
  });

  /* 【刀2 迁移】原 tests/unit/collision.test.ts 的 rotFootprintAabb oracle 属性用例
   * （itemFootprintRect 已随 collision/aabb.ts 删除）：独立按四角逐点复算 R(θ)
   * （与实现的标量展开互为 oracle——per-corner vs min/max 展开，非复制实现），
   * 锁定旋转约定与外接矩形结构不漂移。 */
  it('oracle：任意 θ 下 rotFootprintAabb == 四旋转角的逐点复算外接矩形（左下逐位、右上 ≤1ulp 表示差）', () => {
    fc.assert(
      fc.property(
        fc.record({
          u: fc.double({ min: -0.5, max: 1.5, noNaN: true }),
          v: fc.double({ min: -0.5, max: 1.5, noNaN: true }),
          w: fc.double({ min: 0.01, max: 0.9, noNaN: true }),
          h: fc.double({ min: 0.01, max: 0.9, noNaN: true }),
          rotationDeg: fc.double({ min: -180, max: 180, noNaN: true }),
        }),
        (p) => {
          // 独立 oracle：四局部角 (0,0)(w,0)(w,h)(0,h) 逐点施加
          // R(θ)·(x,y)=(x·cosθ+y·sinθ, −x·sinθ+y·cosθ)（顺时针为正，权威约定见上方头注）
          const rad = (p.rotationDeg * Math.PI) / 180;
          const c = Math.cos(rad);
          const s = Math.sin(rad);
          const corners: readonly [number, number][] = [
            [0, 0],
            [p.w, 0],
            [p.w, p.h],
            [0, p.h],
          ];
          const rx = corners.map(([x, y]) => x * c + y * s);
          const ry = corners.map(([x, y]) => -x * s + y * c);
          const umin = Math.min(...rx);
          const umax = Math.max(...rx);
          const vmin = Math.min(...ry);
          const vmax = Math.max(...ry);
          const r = rotFootprintAabb(p);
          // 左下角逐位一致（同式同序；±0 归一——oracle 四角 (0,0) 经 0·cos+0·sin
          // 可产出 −0，Math.min(-0,…)=-0 而实现字面量是 +0，数值等价非缺陷）；
          // 右上角允许 ≤1ulp（(u+umin)+(umax−umin) 与 u+umax 的浮点不结合差异，
          // 语义等价——幅值 1 处 1ulp=2.22e-16 ≪ EPS_UV 1e-6）
          const nz = (x: number): number => (x === 0 ? 0 : x); // −0 → +0
          expect(nz(r.u)).toBe(nz(p.u + umin));
          expect(nz(r.v)).toBe(nz(p.v + vmin));
          expect(Math.abs(r.u + r.w - (p.u + umax))).toBeLessThanOrEqual(4.5e-16);
          expect(Math.abs(r.v + r.h - (p.v + vmax))).toBeLessThanOrEqual(4.5e-16);
        },
      ),
      { seed: 42101, numRuns: 500 },
    );
  });

  it('锚点不动点属性：任意 θ 下旋转前后锚点都在外接矩形内且 (0,0) 局部角映射恒等', () => {
    fc.assert(
      fc.property(
        fc.record({
          u: fc.double({ min: -1, max: 2, noNaN: true }),
          v: fc.double({ min: -1, max: 2, noNaN: true }),
          w: fc.double({ min: 0.01, max: 1, noNaN: true }),
          h: fc.double({ min: 0.01, max: 1, noNaN: true }),
          rotationDeg: fc.double({ min: -720, max: 720, noNaN: true }),
        }),
        (p) => {
          const r = rotFootprintAabb(p);
          // 外接矩形包含锚点（锚点是不动点，必在旋转后凸包内）
          expect(r.u <= p.u + 1e-12 && p.u <= r.u + r.w + 1e-12).toBe(true);
          expect(r.v <= p.v + 1e-12 && p.v <= r.v + r.h + 1e-12).toBe(true);
          // 正尺寸不变量
          expect(r.w).toBeGreaterThan(0);
          expect(r.h).toBeGreaterThan(0);
          // θ 与 θ+360 旋转等价（模浮点 1e-9）
          const r2 = rotFootprintAabb({ ...p, rotationDeg: p.rotationDeg + 360 });
          expect(Math.abs(r2.u - r.u)).toBeLessThan(1e-9);
          expect(Math.abs(r2.v - r.v)).toBeLessThan(1e-9);
          expect(Math.abs(r2.w - r.w)).toBeLessThan(1e-9);
          expect(Math.abs(r2.h - r.h)).toBeLessThan(1e-9);
        },
      ),
      { seed: 42001, numRuns: 600 },
    );
  });
});

describe('clampToFace 第 4 参 rotationDeg（§4.3 旋转钳制域 = 原锚点区间 ∩ 旋转 AABB）', () => {
  it('rotationDeg=0/缺省：与两参调用逐位一致（铁律 2 的函数级守护）', () => {
    const poses = [
      { u: 0.3, v: 0.3, w: 0.2, h: 0.2 },
      { u: -0.5, v: 1.4, w: 0.3, h: 0.3 },
      { u: 0.99, v: 0.01, w: 0.2, h: 0.2 },
    ];
    for (const p of poses) {
      expect(clampToFace(p, FACE_A, undefined, 0)).toEqual(clampToFace(p, FACE_A));
      expect(clampToFace(p, FACE_A, [HP_SLANT], 0)).toEqual(clampToFace(p, FACE_A, [HP_SLANT]));
      expect(clampToFace(p, FACE_A, undefined, undefined)).toEqual(clampToFace(p, FACE_A));
    }
  });

  it('旋转越面被钳回：物品近右缘、θ=30 使外接矩形越右界 → u 收紧且 v 不动（分轴滑动）', () => {
    // w=h=0.2，θ=30°：外接矩形宽 = w·cos30+h·sin30 ≈ 0.2732，越出右缘的收紧量 ≈ 0.0732
    const p = { u: 1 - 0.2, v: 0.4, w: 0.2, h: 0.2 }; // 原 u=0.8 贴右缘
    const r = clampToFace(p, FACE_A, undefined, 30);
    expect(r).not.toBeNull();
    const rf = rotFootprintAabb({ ...p, rotationDeg: 30 });
    // 交集域上界：外接矩形右边 = u + rf.w −(rf.u−p.u) ≤ 1 → 钳后外接矩形右边恰好贴 1
    const rightEdge = r!.u + (rf.u - p.u) + rf.w;
    expect(rightEdge).toBeCloseTo(1, 9);
    expect(r!.v).toBe(p.v); // v 原合法且 v 轴不越 → 分轴独立原值保持
    // required 原域仍成立（validateRequired 契约一致性）
    expect(r!.u).toBeGreaterThanOrEqual(-EPS_UV);
    expect(r!.u + p.w).toBeLessThanOrEqual(1 + EPS_UV);
  });

  it('旋转外接矩形放不进面（θ=45 小方放不到 0.283 宽的剩余空间语义）→ 与原域空判定一致拒绝', () => {
    // w=h=0.3，θ=45：外接 ≈ 0.4243 放得进 [0,1]——改用构造：原 w=0.99 且旋转变大 → rot.w>1−EPS
    const p = { u: 0.005, v: 0.005, w: 0.98, h: 0.98 };
    expect(clampToFace(p, FACE_A, undefined, 0)).not.toBeNull(); // 原域放得进
    expect(clampToFace(p, FACE_A, undefined, 45)).toBeNull(); // 旋转域空 → required 拒绝信号
  });

  it('属性：任意旋转角下，钳后输出同时满足原锚点区间与旋转 AABB 区间（双域包含）', () => {
    fc.assert(
      fc.property(
        fc.record({
          u: fc.double({ min: -0.4, max: 1.4, noNaN: true }),
          v: fc.double({ min: -0.4, max: 1.4, noNaN: true }),
          w: fc.double({ min: 0.05, max: 0.5, noNaN: true }),
          h: fc.double({ min: 0.05, max: 0.5, noNaN: true }),
          rotationDeg: fc.double({ min: -90, max: 90, noNaN: true }),
        }),
        (p) => {
          const r = clampToFace(p, FACE_A, undefined, p.rotationDeg);
          if (r === null) {
            // null 仅当两域任一为空（w/h>1−EPS 族）——本生成器 w,h≤0.5 且旋转放大有限
            const rf = rotFootprintAabb(p);
            expect(rf.w > 1 - EPS_UV || rf.h > 1 - EPS_UV).toBe(true);
            return;
          }
          // 原锚点区间（required 不变量③，validateRequired 同判）
          expect(r.u).toBeGreaterThanOrEqual(-EPS_UV);
          expect(r.u).toBeLessThanOrEqual(1 - p.w + EPS_UV);
          expect(r.v).toBeGreaterThanOrEqual(-EPS_UV);
          expect(r.v).toBeLessThanOrEqual(1 - p.h + EPS_UV);
          // 旋转 AABB 区间（四角在面内，§4.3）
          const rf = rotFootprintAabb({ ...p, u: r.u, v: r.v });
          expect(rf.u).toBeGreaterThanOrEqual(-EPS_UV);
          expect(rf.u + rf.w).toBeLessThanOrEqual(1 + EPS_UV);
          expect(rf.v).toBeGreaterThanOrEqual(-EPS_UV);
          expect(rf.v + rf.h).toBeLessThanOrEqual(1 + EPS_UV);
        },
      ),
      { seed: 42002, numRuns: 800 },
    );
  });

  it('oracle：clamp 内部旋转域与 rotFootprintAabb 导出逐位一致（三处同式之一的权威互证）', () => {
    // 以紧贴边界的构造验证：钳后位姿的外接矩形右边 = rotFootprintAabb 预测值（逐位）
    const p = { u: 0.85, v: 0.3, w: 0.2, h: 0.1, rotationDeg: 20 };
    const r = clampToFace(p, FACE_A, undefined, 20)!;
    const rfAt = rotFootprintAabb({ ...p, u: r.u, v: r.v });
    expect(rfAt.u + rfAt.w).toBeCloseTo(1, 12);
    expect(rfAt.u).toBeCloseTo(r.u - (rotFootprintAabb(p).u - p.u), 15);
  });

  it('确定性：带旋转位姿两次调用逐位一致；防御：rotationDeg=NaN → null', () => {
    const p = { u: 0.5, v: -0.2, w: 0.3, h: 0.4 };
    expect(clampToFace(p, FACE_A, [HP_SLANT], 33)).toEqual(clampToFace(p, FACE_A, [HP_SLANT], 33));
    expect(clampToFace(p, FACE_A, undefined, Number.NaN)).toBeNull();
    expect(clampToFace(p, FACE_A, undefined, Number.POSITIVE_INFINITY)).toBeNull();
  });
});

/* ---------------- centeredRotationAnchor（绕视觉中心旋转的等价锚点） ---------------- */

/** 视觉中心（旋转矩形对角线中点）= anchor + R(θ)·(w/2,h/2)，R(θ) 同 clamp.ts 权威约定 */
function visualCenter(it: { u: number; v: number; w: number; h: number; rotationDeg: number }): Vec2 {
  const rad = (it.rotationDeg * Math.PI) / 180;
  const c = Math.cos(rad);
  const s = Math.sin(rad);
  const hw = it.w / 2;
  const hh = it.h / 2;
  return { x: it.u + hw * c + hh * s, y: it.v - hw * s + hh * c };
}

describe('centeredRotationAnchor（宿主 rotate 手柄"中心不动"锚点换算）', () => {
  it('θ1=θ0：逐位返回原锚点（等价变换的不动性）', () => {
    const p = { u: 0.3, v: 0.4, w: 0.2, h: 0.15, rotationDeg: 37 };
    const a = centeredRotationAnchor(p, 37);
    expect(a.u).toBe(p.u);
    expect(a.v).toBe(p.v);
  });

  it('中心不变性：任意 θ0→θ1，换算后位姿的视觉中心与原中心重合（含已旋转起点）', () => {
    fc.assert(
      fc.property(
        fc.record({
          u: fc.double({ min: -0.5, max: 1.5, noNaN: true }),
          v: fc.double({ min: -0.5, max: 1.5, noNaN: true }),
          w: fc.double({ min: 0.05, max: 0.6, noNaN: true }),
          h: fc.double({ min: 0.05, max: 0.6, noNaN: true }),
        }),
        fc.double({ min: -170, max: 170, noNaN: true }),
        fc.double({ min: -170, max: 170, noNaN: true }),
        (p, deg0, deg1) => {
          const it0 = { ...p, rotationDeg: deg0 };
          const a1 = centeredRotationAnchor(it0, deg1);
          const c0 = visualCenter(it0);
          const c1 = visualCenter({ u: a1.u, v: a1.v, w: p.w, h: p.h, rotationDeg: deg1 });
          expect(c1.x).toBeCloseTo(c0.x, 12);
          expect(c1.y).toBeCloseTo(c0.y, 12);
        },
      ),
      { seed: 42003, numRuns: 500 },
    );
  });
});
