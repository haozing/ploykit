/**
 * A3 单测：required 断言集与挂载校验（docs/07 §4.3/§4.9）。
 * 覆盖任务"测试要点"1/2/5 与补充组（faces 齐全性）。
 * 【精简 2026-11-05·刀2】clampHeightBand 与 clearance 折中用例已随引擎精简移除。
 * 【精简 2026-11-05·刀3】显式约束收官：evaluateConstraint/半平面/level 过滤等
 * 显式约束用例已删——validateRequired 只剩隐式不变量（隐式用例全保留）。
 *
 * faces 构造说明：deriveFaces 是 B1 未完成的 stub（会 throw），而 validateRequired 只消费
 * faces 的 kind 与三面齐全性，故本文件用最小合法 Face（单位阵 h/hInv）自建，不依赖 B1。
 */
import { describe, expect, it } from 'vitest';
import { isMountAllowed } from '../../../src/editor/constraints/constraints/mount';
import { validateRequired } from '../../../src/editor/constraints/constraints/validate';
import { SEVEN_POINTS, makeItem, makeScene } from '../fixtures/scene7';
import type { ConstraintViolation, Face, FaceId, Mat3, Scene } from '../../../src/editor/constraints/types';

/* ---------------- 测试脚手架 ---------------- */

const IDENT: Mat3 = [1, 0, 0, 0, 1, 0, 0, 0, 1];

function makeFace(id: FaceId, kind: 'wall' | 'floor', faceDepth: number, quad: Face['quad']): Face {
  return { id, kind, quad, faceDepth, h: IDENT, hInv: IDENT, quadVersion: 1 };
}

/** 三面最小 Face：quad 按 §3.2 归属表取 SEVEN_POINTS，h/hInv 为单位阵（被测逻辑不消费投影） */
function makeFaces(): Record<FaceId, Face> {
  const p = SEVEN_POINTS;
  return {
    A: makeFace('A', 'wall', 0, [p.pOuterLeftBottom, p.pInnerBottom, p.pInnerTop, p.pOuterLeftTop]),
    B: makeFace('B', 'wall', 0, [p.pInnerBottom, p.pOuterRightBottom, p.pOuterRightTop, p.pInnerTop]),
    C: makeFace('C', 'floor', 2, [p.pNearCenter, p.pOuterRightBottom, p.pInnerBottom, p.pOuterLeftBottom]),
  };
}

/** 测试要点1 的合法场景：1 物品（挂画在 A 墙） */
function legalScene(): Scene {
  const painting = makeItem({
    id: 'painting', mountType: 'wall', faceId: 'A',
    u: 0.2, v: 0.3, w: 0.2, h: 0.2, // 中心 (0.3, 0.4)
  });
  return makeScene({ items: [painting] });
}

/** 在违例数组中找指定 kind 的第一条（测试只断言"含对应 kind"，不依赖输出顺序） */
function findByKind(vs: readonly ConstraintViolation[], kind: ConstraintViolation['kind']) {
  return vs.find(v => v.kind === kind);
}

/* ================= 测试要点1：合法场景全绿 ================= */

describe('测试要点1：合法场景', () => {
  it('1 物品 → validateRequired 返回空数组', () => {
    expect(validateRequired(legalScene(), makeFaces())).toEqual([]);
  });
});

/* ================= 测试要点2：隐式不变量违例（原"六类"的隐式半区） ================= */

describe('测试要点2：隐式不变量违例各构造一例', () => {
  it('footprint 越界（u=1.5）→ 含 kind=inside-face 的隐含违例', () => {
    const scene = makeScene({ items: [makeItem({ id: 'it_out', u: 1.5 })] });
    const vs = validateRequired(scene, makeFaces());
    const v = vs.find(x => x.kind === 'inside-face' && x.constraintId.startsWith('implicit:inside-face:'));
    expect(v).toBeDefined();
    expect(v?.itemId).toBe('it_out');
  });

  it('非有限值（u=NaN）→ 含 kind=inside-face 的隐含违例且 message 说明非有限', () => {
    const scene = makeScene({ items: [makeItem({ id: 'it_nan', u: Number.NaN })] });
    const vs = validateRequired(scene, makeFaces());
    const v = vs.find(x => x.constraintId === 'implicit:finite:it_nan');
    expect(v).toBeDefined();
    expect(v?.kind).toBe('inside-face');
    expect(v?.message).toContain('非有限');
  });

  it('尺寸超界（w=1.2）→ 含 kind=size-range 的隐含违例', () => {
    const scene = makeScene({ items: [makeItem({ id: 'it_big', w: 1.2 })] });
    const vs = validateRequired(scene, makeFaces());
    const v = vs.find(x => x.kind === 'size-range' && x.constraintId.startsWith('implicit:size:'));
    expect(v).toBeDefined();
    expect(v?.itemId).toBe('it_big');
  });

  it("mount 不匹配（mountType='floor' 的物品放在墙面 A）→ 含 kind=mount 的违例", () => {
    const scene = makeScene({
      items: [makeItem({ id: 'it_rug', mountType: 'floor', faceId: 'A', u: 0.2, v: 0.2 })],
    });
    const v = findByKind(validateRequired(scene, makeFaces()), 'mount');
    expect(v).toBeDefined();
    expect(v?.itemId).toBe('it_rug');
  });

  /* 【精简 2026-11-05·盛放拆除】placement 悬空/盛放数值非有限两用例已随
   * checkPlacement/'propagation' 类别退役删除。 */

  it('渲染字段坏值（renderMode 枚举错）→ kind=invalid-field（G3-P1-4 第二道闸）', () => {
    const scene = makeScene({
      items: [makeItem({ id: 'it_bad', renderMode: 'banana' as unknown as 'decal' })],
    });
    const v = findByKind(validateRequired(scene, makeFaces()), 'invalid-field');
    expect(v).toBeDefined();
    expect(v?.itemId).toBe('it_bad');
    expect(v?.message).toContain('renderMode');
  });
});

/* ================= 测试要点5：isMountAllowed 3×2 矩阵 ================= */

describe('测试要点5：isMountAllowed 矩阵全覆盖（3 mountType × 2 faceKind）', () => {
  it('wall/floor/any × wall/floor 六格', () => {
    expect(isMountAllowed('wall', 'wall')).toBe(true);
    expect(isMountAllowed('wall', 'floor')).toBe(false);
    expect(isMountAllowed('floor', 'wall')).toBe(false);
    expect(isMountAllowed('floor', 'floor')).toBe(true);
    expect(isMountAllowed('any', 'wall')).toBe(true);
    expect(isMountAllowed('any', 'floor')).toBe(true);
  });
});

/* ================= 补充：faces 齐全性 ================= */

describe('补充：faces 三面齐全检查', () => {
  it('缺 B 面 → 场景级违例（kind=mount，constraintId=implicit:faces）', () => {
    const scene = legalScene();
    const faces = makeFaces();
    const partial = { A: faces.A, C: faces.C } as Record<FaceId, Face>;
    const vs = validateRequired(scene, partial);
    const v = vs.find(x => x.constraintId === 'implicit:faces');
    expect(v).toBeDefined();
    expect(v?.message).toContain('B');
  });
});
