/** relations 模块单测——docs/07 §4.6/§5.5 测试要点的 headless 化。owner: A5
 *  【精简 2026-11-05·刀3】组合边/组连带用例已随 Connector 组删除移除。
 *  【精简 2026-11-05·盛放拆除】placement 盛放边/传播/后代闭包用例已随盛放机制
 *  整体拆除移除——传播图恒空图、propagate 恒等（恒空更新表）、removeSubtree
 *  单件删除；本文件保留"恒空图/恒等传播"契约回归与 removeSubtree 单件删除用例。 */
import { describe, expect, it } from 'vitest';
import { buildPropagationGraph, propagate, removeSubtree } from '../../../src/editor/constraints/relations/graph';
import { makeItem, makeScene } from '../fixtures/scene7';
import type { Scene } from '../../../src/editor/constraints/types';

describe('buildPropagationGraph / propagate（盛放拆除后：恒空图/恒等传播）', () => {
  it('恒空图：topoOrder = items 出现序、edges 恒空、error 恒 null', () => {
    const scene = makeScene({
      items: [makeItem({ id: 'a' }), makeItem({ id: 'b' })],
    });
    const g = buildPropagationGraph(scene);
    expect(g.topoOrder).toEqual(['a', 'b']);
    expect(g.edges).toEqual([]);
    expect(g.error).toBeNull();
  });

  it('恒等传播：任意 movedIds 恒返回空更新表（无下游可点亮）', () => {
    const scene = makeScene({ items: [makeItem({ id: 'a' })] });
    const updates = propagate(buildPropagationGraph(scene), scene, ['a']);
    expect(updates.size).toBe(0);
  });
});

/* ---------- removeSubtree（盛放拆除后：单件删除） ---------- */

describe('removeSubtree（§5.5 删除：单件原子移除）', () => {
  it('删除目标件：items 恰剩其余、removed=[目标]、原子性（入参不变）', () => {
    const s = makeScene({
      items: [makeItem({ id: 't1' }), makeItem({ id: 't2' }), makeItem({ id: 't3' })],
    });
    const before = JSON.stringify(s);
    const { scene: ns, removed } = removeSubtree(s, 't1');

    expect(ns.items.map((i) => i.id)).toEqual(['t2', 't3']);
    expect(removed.map((i) => i.id)).toEqual(['t1']); // 单件删除：无连带闭包
    expect(ns.recycleBin).toEqual({ entries: [] }); // 不入回收站：入站归宿主（OQ-3(b)）
    // 原子性：入参 scene 不变
    expect(JSON.stringify(s)).toBe(before);
  });

  it('补充：rootId 不存在 → 抛错且不产生中间态（fail-fast）', () => {
    const s = makeScene({ items: [makeItem({ id: 't1' })] });
    expect(() => removeSubtree(s, 'nope')).toThrow(/nope/);
    expect(s.items).toHaveLength(1); // 原场景未被动过
  });
});
