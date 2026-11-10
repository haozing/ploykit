/** 管线集成测试（docs/07 §2.4/§5.1/§5.2）——fixtures/scene7 + deriveFaces 造真实三面，
 *  九模块真串：每条用例都经 runPipeline 全管线（含首尾 required 断言）。
 *  owner: B4（Wave 2）
 *
 *  场景 id 全部互异（历史约定保留）：管线无跨帧吸附状态（刀4 去状态化），
 *  用例间不复用 id 仍可保证输出可读性与用例独立。
 */
import { describe, expect, it } from 'vitest';
import { runPipeline, rotateItem, rotateItemAroundCenter } from '../../../src/editor/constraints/pipeline/run';
import { rebindFace } from '../../../src/editor/constraints/pipeline/rebind';
import { deriveFaces } from '../../../src/editor/constraints/geometry/faces';
import { applyH } from '../../../src/editor/constraints/geometry/homography';
import { hitTestItem } from '../../../src/editor/constraints/geometry/faces';
import { anchorPoint } from '../../../src/editor/constraints/constraints/clamp';
import { solveSnap } from '../../../src/editor/constraints/snap/solve';
import { perspectiveScale } from '../../../src/editor/constraints/geometry/scale';
import { validateRequired } from '../../../src/editor/constraints/constraints/validate';
import { computeDepthKey, computeDrawOrder } from '../../../src/editor/constraints/depth/depth';
import { EPS_UV } from '../../../src/editor/constraints/geometry/eps';
import { loadScene, serializeScene } from '../../../src/editor/constraints/serialize/scene';
import { makeBillboardItem, makeGeometry, makeItem, makeScene } from '../fixtures/scene7';
import type {
  BillboardItem,
  DecalItem,
  DragCtx,
  PipelineContext,
  PipelineResult,
  Scene,
  SceneItem,
  Snapshot,
  Vec2,
} from '../../../src/editor/constraints/types';

/* ---------- 共享真实三面（§3.2 归属 + §4.1 H 缓存，模块级一次派生） ---------- */
const FACES = deriveFaces(makeGeometry(), 'perspective');

/* ---------- 工具 ---------- */

/** snap 关：隔离出被测阶段（clamp/传播/断言）。【精简 2026-11-05·刀2】options
 *  只剩 snapEnabled——collisionEnabled/collisionMode 已随碰撞阶段删除。 */
const OPTS_OFF: PipelineContext['options'] = {
  snapEnabled: false,
};
/** snap 开（MVP 默认） */
const OPTS_ALL: PipelineContext['options'] = {
  snapEnabled: true,
};

function dragCtx(
  scene: Scene,
  itemId: string,
  pointer: Vec2,
  options: PipelineContext['options'],
): PipelineContext {
  return {
    scene,
    faces: FACES,
    drag: { itemId, frame: { pointer, modifiers: { alt: false, shift: false, ctrl: false } } },
    options,
  };
}

function staticCtx(scene: Scene, options: PipelineContext['options'] = OPTS_OFF): PipelineContext {
  return { scene, faces: FACES, drag: null, options };
}

/** 按id取物品（泛型形态收窄：缺省 DecalItem——本文件 decal 用例居多的历史约定；
 *  billboard 用例以 findItem<BillboardItem> 显式收窄） */
const findItem = <T extends SceneItem = DecalItem>(s: Scene, id: string): T => {
  const it = s.items.find((i) => i.id === id);
  if (it === undefined) throw new Error(`物品 ${id} 不在场景中`);
  return it as T;
};

/** §4.3 面内包含（EPS 贴边容忍，§4.9 EPS 政策表） */
const inFace = (it: DecalItem): boolean =>
  it.u >= -EPS_UV &&
  it.u + it.w <= 1 + EPS_UV &&
  it.v >= -EPS_UV &&
  it.v + it.h <= 1 + EPS_UV;

/** RenderPacket 全部角点有限（§4.9：管线输出绝不放 NaN/Inf） */
const cornersAllFinite = (r: PipelineResult): boolean => {
  for (const rp of r.render.items) {
    for (const c of rp.cornersScreen) {
      if (!Number.isFinite(c.x) || !Number.isFinite(c.y)) return false;
    }
  }
  return true;
};

/* ==================== 1. 静止帧 ==================== */

describe('管线集成 · 静止帧（drag===null，§2.4 退化路径）', () => {
  it('合法场景：render 与 scene 一致、lastValid 不 bump seq（只有合法变更才推进）', () => {
    const pic = makeItem({ id: 'pic', faceId: 'A', mountType: 'wall', u: 0.2, v: 0.3, w: 0.2, h: 0.2 });
    const cab = makeItem({ id: 'cab', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.2, w: 0.3, h: 0.25 });
    const scene = makeScene({ id: 'sc_static', items: [pic, cab] });
    const lastValid: Snapshot = { seq: 7, scene };

    const r = runPipeline(staticCtx(scene), lastValid);

    expect(r.scene).toBe(scene);                 // 原样采用，不复制不回滚
    expect(r.lastValid.seq).toBe(7);             // 静止帧不 bump
    expect(r.lastValid.scene).toBe(scene);
    expect(r.render.frameId).toBe(7);            // frameId = 当前 seq
    expect(r.render.items.map((i) => i.itemId)).toEqual([...computeDrawOrder(scene, FACES)]);
    expect(r.render.highlights).toEqual([]);     // 无交互 → 无高亮
    expect(cornersAllFinite(r)).toBe(true);
  });

  it('非法场景（NaN 位姿）：回滚 lastValid，渲染其 scene', () => {
    const good = makeScene({ id: 'sc_static_bad' });
    const dirty = makeScene({
      id: 'sc_static_bad',
      items: [makeItem({ id: 'bad', faceId: 'C', u: Number.NaN })],
    });
    const lastValid: Snapshot = { seq: 2, scene: good };

    const r = runPipeline(staticCtx(dirty), lastValid);

    expect(r.scene).toBe(good);
    expect(r.lastValid).toBe(lastValid);
    expect(r.render.frameId).toBe(2);
  });
});

/* ==================== 2. 拖拽闭环 · 家具落地 ==================== */

describe('管线集成 · 拖拽闭环（①→⑦ 全串）', () => {
  it('家具落地：C 面家具拖到面外远处 → contains 恒真、seq+1、corners 均有限', () => {
    const sofa = makeItem({ id: 'sofa', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.25, h: 0.2 });
    const scene = makeScene({ id: 'sc_floor', items: [sofa] });

    // 指针在 C 面 quad 远下方（未跨地平线 y≈149 → 反解合法但 v 深度为负，clamp 拉回）
    const r = runPipeline(dragCtx(scene, 'sofa', { x: 640, y: 2000 }, OPTS_ALL), { seq: 1, scene });

    const out = findItem(r.scene, 'sofa');
    expect(inFace(out)).toBe(true);              // 恒真不变量（§2.6 fuzz 同款）
    expect(out.v).toBeCloseTo(0, 12);            // 越下界 → 拉回 v=0
    expect(r.lastValid.seq).toBe(2);             // 合法提交 → seq+1
    expect(r.render.frameId).toBe(2);            // frameId = 新 seq
    expect(cornersAllFinite(r)).toBe(true);
  });

  it('① B1 w 守卫：指针跨消失线（C 面地平线上方）→ 反解无效，物品保持现位姿', () => {
    const rug = makeItem({ id: 'rug', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.2, h: 0.2 });
    const scene = makeScene({ id: 'sc_guard', items: [rug] });

    // C 面消失线 ≈ y149（faces.ts 推导）；(640,80) 在原点侧 = 与面质心异侧 → 守卫拒绝
    const r = runPipeline(dragCtx(scene, 'rug', { x: 640, y: 80 }, OPTS_OFF), { seq: 0, scene });

    const out = findItem(r.scene, 'rug');
    expect(out.u).toBeCloseTo(0.3, 12);          // 沿用现位姿，绝不产生镜像目标
    expect(out.v).toBeCloseTo(0.3, 12);
    expect(r.lastValid.seq).toBe(1);             // 无位移但仍是合法帧（§5.1 无回弹）
  });

  it('② mountType 白名单：floor 地毯挂在 A 墙（脏数据）→ 整帧拒绝', () => {
    const rug = makeItem({ id: 'rug', faceId: 'A', mountType: 'floor', u: 0.2, v: 0.2, w: 0.2, h: 0.2 });
    const dirty = makeScene({ id: 'sc_mount', items: [rug] });
    const good = makeScene({ id: 'sc_mount' });
    const lastValid: Snapshot = { seq: 4, scene: good };

    const pointer = applyH(FACES.A.h, 0.3, 0.3); // A 面内一点
    const r = runPipeline(dragCtx(dirty, 'rug', { x: pointer.x, y: pointer.y }, OPTS_OFF), lastValid);

    expect(r.scene).toBe(good);
    expect(r.lastValid.seq).toBe(4);             // seq 不变
    expect(r.render.frameId).toBe(4);
  });

  it('挂画拖到墙底（精简 2026-11-05：高度带已删，v 由 clamp 决定不再钳回带内）', () => {
    const pic = makeItem({ id: 'pic', faceId: 'A', mountType: 'wall', u: 0.25, v: 0.5, w: 0.2, h: 0.2 });
    const scene = makeScene({ id: 'sc_band', items: [pic] });

    // 指针落在 A 面 v≈0.02 处：目标 v<0 → clamp 至 0（面内下界），无高度带钳制
    const p = applyH(FACES.A.h, 0.35, 0.02);
    const r = runPipeline(dragCtx(scene, 'pic', { x: p.x, y: p.y }, OPTS_OFF), { seq: 1, scene });

    const out = findItem(r.scene, 'pic');
    expect(out.v).toBeCloseTo(0, 10); // clamp 面内下界即终值
    expect(r.lastValid.seq).toBe(2);
  });
});

/* ==================== 3. 联动传播 ==================== */

/* 【精简 2026-11-05·盛放拆除】原"联动-桌上杯"describe 块已随盛放机制整体删除：
 *  propagate 恒返回空更新表（graph.ts 恒等实现），"桌动杯随/联动失败回滚"语义
 *  不复存在（"杯子放桌上"由用户手动拖+置顶层级覆盖）。管线 ⑤⑥ 调用点保留，
 *  其恒空契约由 relations.test.ts 的恒空图/恒等传播用例守护。 */

/* ==================== 4. required 收尾断言 ==================== */

describe('管线集成 · required 收尾断言（§2.4 最后一行）', () => {
  it('scene 含 NaN 位姿物品 + drag 正常物品 → 回滚 lastValid.scene、seq 不变', () => {
    const hero = makeItem({ id: 'hero', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.2, h: 0.2 });
    const dirty = makeScene({
      id: 'sc_req',
      items: [hero, makeItem({ id: 'bad', faceId: 'C', u: Number.NaN, v: 0.4, w: 0.1, h: 0.1 })],
    });
    const valid = makeScene({
      id: 'sc_req',
      items: [hero, makeItem({ id: 'bad', faceId: 'C', u: 0.5, v: 0.4, w: 0.1, h: 0.1 })],
    });
    const lastValid: Snapshot = { seq: 3, scene: valid };

    const p = applyH(FACES.C.h, 0.5, 0.5);
    const r = runPipeline(dragCtx(dirty, 'hero', { x: p.x, y: p.y }, OPTS_ALL), lastValid);

    expect(r.scene).toBe(valid);                 // 丢弃本帧，回到上一合法
    expect(r.lastValid.seq).toBe(3);
    expect(r.render.frameId).toBe(3);
    expect(cornersAllFinite(r)).toBe(true);      // 渲染的是 lastValid.scene，无 NaN 角点
  });
});

/* ==================== 5. 渲染序 ==================== */

describe('管线集成 · 渲染序（⑥⑦，§4.8）', () => {
  it('墙挂画 + 地面柜混合：RenderPacket.items 顺序 == computeDrawOrder（墙→地面、面内远→近）', () => {
    const pic = makeItem({ id: 'pic', faceId: 'A', mountType: 'wall', u: 0.2, v: 0.3, w: 0.2, h: 0.2 });
    const cab = makeItem({ id: 'cab', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.5, w: 0.3, h: 0.25 });
    const mat = makeItem({ id: 'mat', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.1, w: 0.3, h: 0.2 });
    const scene = makeScene({ id: 'sc_order', items: [cab, mat, pic] }); // 乱序插入考验排序

    const r = runPipeline(staticCtx(scene), { seq: 0, scene });
    const order = r.render.items.map((i) => i.itemId);

    expect(order).toEqual([...computeDrawOrder(scene, FACES)]);
    // 层间隙：墙层(0.8) → 地面远柜(2.6) → 地面近垫(2.8)
    expect(order).toEqual(['pic', 'cab', 'mat']);
    expect(r.render.items[0]!.depthKey).toBeCloseTo(0.8, 10);
    expect(r.render.items[1]!.depthKey).toBeCloseTo(2.6, 10);
    expect(r.render.items[2]!.depthKey).toBeCloseTo(2.8, 10);
  });
});

/* ==================== 7. 确定性 ==================== */

describe('管线集成 · 确定性（ADR-5/铁律 2）', () => {
  it('同 (ctx,lastValid) 两次调用输出逐位一致（含 frameId；走 snap 吸附路径）', () => {
    const hero = makeItem({ id: 'hero', faceId: 'C', u: 0.3, v: 0.3, w: 0.1, h: 0.1 });
    const peer = makeItem({ id: 'peer', faceId: 'C', u: 0.3, v: 0.55, w: 0.1, h: 0.1 });
    const pic = makeItem({ id: 'pic', faceId: 'A', mountType: 'wall', u: 0.2, v: 0.3, w: 0.2, h: 0.2 });
    const scene = makeScene({ id: 'sc_det', items: [hero, peer, pic] });

    // 指针使 hero 目标 (0.3,0.45)：hero 的 ul 恰为 peer 的 ll → snap 距离 0 → 吸附发生
    // （刀4 去状态化：无滞回"锁定保持"分支，吸附目标由 guides 参考线表达）
    const p = applyH(FACES.C.h, 0.35, 0.5);
    const ctx = dragCtx(scene, 'hero', { x: p.x, y: p.y }, OPTS_ALL);
    const ctxJsonBefore = JSON.stringify(ctx.scene);

    const r1 = runPipeline(ctx, { seq: 0, scene });
    const r2 = runPipeline(ctx, { seq: 0, scene });

    expect(r2.render.frameId).toBe(r1.render.frameId);
    expect(JSON.stringify(r2)).toBe(JSON.stringify(r1)); // scene/render/lastValid 逐位一致
    // 吸附确实发生：guides 含指向 peer 的 align 参考线（胜者锚点由确定的浮点序裁决）
    const alignGuide = r1.render.guides.find((g) => g.kind === 'align');
    expect(alignGuide).toBeDefined();
    expect(JSON.stringify(ctx.scene)).toBe(ctxJsonBefore); // 管线不改写输入 ctx
  });
});

/* ==================== 8. 跨面换绑 rebindFace ==================== */

describe('管线集成 · rebindFace（§5.2 换绑三步，OQ-2）', () => {
  const A = FACES.A;
  const C = FACES.C;
  const pic = makeItem({ id: 'pic', faceId: 'A', mountType: 'any', u: 0.3, v: 0.4, w: 0.2, h: 0.2 });
  // anchorPx 按 §4.2 定义 = w/h × 离面（A）物品中心的局部比例尺
  const kA = perspectiveScale(A, 0.4, 0.5);
  const anchorPx = { w: 0.2 * kA.kU, h: 0.2 * kA.kV };
  const drop = applyH(C.h, 0.5, 0.5); // C 面中央松手
  const dropPt = { x: drop.x, y: drop.y };

  it('A→C（无 sizeMm）：屏幕连续重定标 (a) + 中心跟随落点（旧尺寸定心）+ 确定性', () => {
    const r = rebindFace(pic, C, dropPt, anchorPx);

    expect(r.faceId).toBe('C');
    expect(r).not.toBe(pic);
    expect(pic.faceId).toBe('A'); // 不改入参

    // 中心跟随：u + 旧w/2 == 落点反解（锚位先于重定标、用旧尺寸——任务书固定顺序）
    const ru = applyH(C.hInv, drop.x, drop.y);
    expect(r.u + pic.w / 2).toBeCloseTo(ru.x, 9);
    expect(r.v + pic.h / 2).toBeCloseTo(ru.y, 9);

    // (a) 屏幕连续：w'·kU(C,u,v) === anchorPx.w（公式互逆，构造级一致）
    const kC = perspectiveScale(C, r.u, r.v);
    expect(r.w * kC.kU).toBeCloseTo(anchorPx.w, 6);
    expect(r.h * kC.kV).toBeCloseTo(anchorPx.h, 6);
    expect(r.w).toBeGreaterThan(0);
    expect(r.h).toBeGreaterThan(0);

    // 确定性：纯函数，两次调用逐位一致
    const r2 = rebindFace(pic, C, dropPt, anchorPx);
    expect(JSON.stringify(r2)).toBe(JSON.stringify(r));
  });

  it('A→C（两面 sizeMm 齐且提供 from）：物理守恒 (b)', () => {
    const A2 = { ...A, sizeMm: { widthMm: 3000, heightMm: 2600 } };
    const C2 = { ...C, sizeMm: { widthMm: 3200, heightMm: 3200 } };
    const r = rebindFace(pic, C2, dropPt, anchorPx, A2);

    expect(r.faceId).toBe('C');
    // 手算：mmW = anchorPx.w × 3000 / kA.kU → w' = mmW / 3200（h 同理）
    expect(r.w).toBeCloseTo((anchorPx.w * 3000) / (kA.kU * 3200), 12);
    expect(r.h).toBeCloseTo((anchorPx.h * 2600) / (kA.kV * 3200), 12);
  });
});

/* ==================== 9. 性能 smoke（仅记录数值，不做断言门槛） ==================== */

describe('管线集成 · 性能 smoke（§2.5 预算表参照）', () => {
  it('100 物品拖拽帧耗时', () => {
    const items: SceneItem[] = [];
    // 60 件地面（10×6 网格）+ 20 左墙 + 20 右墙（留缝避免初始即大片重叠的失真）
    for (let i = 0; i < 60; i++) {
      items.push(makeItem({
        id: `c${i}`, faceId: 'C', mountType: 'floor',
        u: 0.05 + (i % 10) * 0.095, v: 0.05 + Math.floor(i / 10) * 0.15, w: 0.08, h: 0.08,
      }));
    }
    for (let i = 0; i < 20; i++) {
      items.push(makeItem({
        id: `a${i}`, faceId: 'A', mountType: 'wall',
        u: 0.05 + (i % 5) * 0.18, v: 0.1 + Math.floor(i / 5) * 0.2, w: 0.12, h: 0.12,
      }));
      items.push(makeItem({
        id: `b${i}`, faceId: 'B', mountType: 'wall',
        u: 0.05 + (i % 5) * 0.18, v: 0.1 + Math.floor(i / 5) * 0.2, w: 0.12, h: 0.12,
      }));
    }
    let scene = makeScene({ id: 'sc_perf', items });
    let lv: Snapshot = { seq: 0, scene };

    const N = 50;
    // [C1 性能专项] JIT 预热遍（与 fuzz.test.ts P5 同一理由）：V8 首遍以解释层执行，
    // 50 帧里的前 ~15 冷帧会把均值抬高 2-3 倍——§2.5 预算口径是交互稳态单帧。
    // 预热与计时遍指针路径逐位相同（同一公式）。
    for (let f = 0; f < N; f++) {
      const p = applyH(FACES.C.h, 0.4 + 0.001 * f, 0.45);
      const r = runPipeline(dragCtx(scene, 'c0', { x: p.x, y: p.y }, OPTS_ALL), lv);
      scene = r.scene;
      lv = r.lastValid;
    }
    // 预热已推进 scene/lv（50 帧合法提交）——计时遍从预热末态继续，指针回到
    // f=0 起点重新扫（0.4→0.449 的窄区间，位姿差异亚像素，帧型分布不变）。
    const t0 = performance.now();
    for (let f = 0; f < N; f++) {
      const p = applyH(FACES.C.h, 0.4 + 0.001 * f, 0.45);
      const r = runPipeline(dragCtx(scene, 'c0', { x: p.x, y: p.y }, OPTS_ALL), lv);
      scene = r.scene;
      lv = r.lastValid;
    }
    const dt = performance.now() - t0;

    expect(lv.seq).toBe(2 * N); // snap 软吸附不拒绝 → 全帧合法提交（预热 N 帧 + 计时 N 帧，C1 预热调整）
    console.info(
      `[perf smoke] 100 物品拖拽帧（snap 开）：${N} 帧共 ${dt.toFixed(2)}ms，` +
        `均值 ${(dt / N).toFixed(3)}ms/帧（§2.5 预算 P95≤0.80ms/帧、硬上限 1.0ms）`,
    );
  });
});

/* ==================== 11. 旋转全链路（E3，§3.1/§4.3/§5.6） ==================== */

describe('管线集成 · 旋转全链路（E3）', () => {
  it('旋转物品拖拽帧：clamp 交集域生效（外接矩形贴边）、required 全绿、投影四角 = 旋转真角', () => {
    // 0.2×0.2 物品 θ=30°：外接矩形 ≈ 0.2732 宽。指针拖到右缘附近 → 旋转 AABB 越右界被钳
    const rot = makeItem({ id: 'rot', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.2, h: 0.2, rotationDeg: 30 });
    const scene = makeScene({ id: 'sc_rot_drag', items: [rot] });
    const p = applyH(FACES.C.h, 0.85, 0.5); // 中心目标 (0.85,0.5) → 锚点目标 (0.75,0.4)：原矩形贴右缘、旋转 AABB 明显越界

    const r = runPipeline(dragCtx(scene, 'rot', { x: p.x, y: p.y }, OPTS_OFF), { seq: 0, scene });
    expect(r.lastValid.seq).toBe(1); // 合法提交（clamp 钳回而非拒绝）
    const rotN = findItem(r.scene, 'rot');
    expect(validateRequired(r.scene, FACES)).toEqual([]);

    // 旋转 AABB 右边 = u′ + rf.w −(rf.u−u′) 恰贴 1（交集域钳制，§4.3 ①）
    const rad = (30 * Math.PI) / 180;
    const c = Math.cos(rad), s = Math.sin(rad);
    const wC = 0.2 * c, hS = 0.2 * s, hC = 0.2 * c, wS = 0.2 * s;
    const umin = Math.min(0, wC, wC + hS, hS);
    const umax = Math.max(0, wC, wC + hS, hS);
    expect(rotN.u + umax - umin).toBeCloseTo(1, 9);

    // 投影四角 = 旋转真角（非外接矩形角）：四角 = 锚点 + R(θ)·局部角（UV 域四角公式
    // 直接复算投影期望值；透视下单应保线不保参数中点，故不做对角中点断言）。
    const rp = r.render.items[0]!;
    const anchorU = rotN.u, anchorV = rotN.v;
    const cornersUv = [
      [anchorU, anchorV],
      [anchorU + wC, anchorV - wS],
      [anchorU + wC + hS, anchorV - wS + hC],
      [anchorU + hS, anchorV + hC],
    ] as const;
    for (let i = 0; i < 4; i++) {
      const pr = applyH(FACES.C.h, cornersUv[i]![0], cornersUv[i]![1]);
      expect(rp.cornersScreen[i]!.x).toBeCloseTo(pr.x, 9);
      expect(rp.cornersScreen[i]!.y).toBeCloseTo(pr.y, 9);
    }
    // 旋转真角 ≠ 外接矩形角（旋转可见性的核心：θ=30 时两者必然可分）
    const aabbCorner = applyH(FACES.C.h, rotN.u + umax - umin, rotN.v);
    const same = rp.cornersScreen.some(
      (q) => Math.abs(q.x - aabbCorner.x) < 1e-6 && Math.abs(q.y - aabbCorner.y) < 1e-6,
    );
    expect(same).toBe(false);
  });

  it('θ=0 帧与历史输出逐位一致（同输入两次调用 JSON 级对比；snap 无跨帧状态，刀4）', () => {
    const plain = makeItem({ id: 'p', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.2, h: 0.2 });
    const s1 = makeScene({ id: 'sc_rot_zero', items: [plain] });
    const p = applyH(FACES.C.h, 0.5, 0.5);
    const r1 = runPipeline(dragCtx(s1, 'p', { x: p.x, y: p.y }, OPTS_ALL), { seq: 0, scene: s1 });
    const r2 = runPipeline(dragCtx(s1, 'p', { x: p.x, y: p.y }, OPTS_ALL), { seq: 0, scene: s1 });
    expect(JSON.stringify(r2)).toBe(JSON.stringify(r1));
  });

  it('rotateItem（§5.6 拒绝式）：面内合法旋转接受；越面拒绝返回 null；锚点与尺寸不动', () => {
    const it0 = makeItem({ id: 'r', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.2, h: 0.2 });
    // 合法：旋转后外接矩形（0.2×0.2 → ≈0.283）仍在面内且不越原区间域
    const ok = runPipelineRotateOk(it0);
    expect(ok).not.toBeNull();
    expect(ok!.rotationDeg).toBe(30);
    expect(ok!.u).toBe(it0.u);
    expect(ok!.w).toBe(it0.w);
    // 越面拒绝：贴右缘 + 大旋转角 → 外接矩形越右界
    const tight = makeItem({ id: 't', faceId: 'C', mountType: 'floor', u: 0.79, v: 0.3, w: 0.2, h: 0.2 });
    expect(rebindRejectRotate(tight, 45)).toBeNull();
    // 非有限拒绝（§4.9）
    expect(rebindRejectRotate(it0, Number.NaN)).toBeNull();
  });

  it('rotateItemAroundCenter（§5.6 拒绝式·绕视觉中心）：中心不动、尺寸不变；越面拒绝；θ0=θ1 退化为 rotateItem', () => {
    // 中心不动：旋转前后视觉中心（锚点 + R(θ)·(w/2,h/2)）重合
    const it0 = makeItem({ id: 'rc', faceId: 'C', mountType: 'floor', u: 0.3, v: 0.3, w: 0.2, h: 0.2, rotationDeg: 0 });
    const ok = rotateItemAroundCenter(it0, FACES.C, 30);
    expect(ok).not.toBeNull();
    expect(ok!.rotationDeg).toBe(30);
    expect(ok!.w).toBe(it0.w);
    expect(ok!.h).toBe(it0.h);
    const centerAt = (it: DecalItem): Vec2 => {
      const rad = (it.rotationDeg * Math.PI) / 180;
      const c = Math.cos(rad);
      const s = Math.sin(rad);
      return {
        x: it.u + (it.w / 2) * c + (it.h / 2) * s,
        y: it.v - (it.w / 2) * s + (it.h / 2) * c,
      };
    };
    const c0 = centerAt(it0);
    const c1 = centerAt(ok!);
    expect(c1.x).toBeCloseTo(c0.x, 12);
    expect(c1.y).toBeCloseTo(c0.y, 12);
    // 锚点必动（绕中心 ⇔ 锚点让位），且新位姿仍满足 required 区间不变量
    expect(ok!.u).not.toBe(it0.u);
    const violations = validateRequired(makeScene({ id: 'sc_rot_center', items: [ok!] }), FACES);
    expect(violations).toHaveLength(0);
    // 越面拒绝：贴右缘 + 大旋转角 → 居中换算后的外接矩形仍越界 → null（拒绝式同 rotateItem）
    const tight = makeItem({ id: 'rtc', faceId: 'C', mountType: 'floor', u: 0.79, v: 0.3, w: 0.2, h: 0.2 });
    expect(rotateItemAroundCenter(tight, FACES.C, 45)).toBeNull();
    // 非有限拒绝（§4.9）
    expect(rotateItemAroundCenter(it0, FACES.C, Number.NaN)).toBeNull();
    // θ0=θ1：锚点换算逐位不动，结果与 rotateItem 同值
    const same = rotateItemAroundCenter(it0, FACES.C, 0);
    expect(same!.u).toBe(it0.u);
    expect(same!.v).toBe(it0.v);
    expect(same!.rotationDeg).toBe(0);
  });
});

/* rotateItem 测试辅助（直调导出；主 import 在文件顶部） */
function runPipelineRotateOk(it: DecalItem): DecalItem | null {
  return rotateItem(it, FACES.C, 30);
}
function rebindRejectRotate(it: DecalItem, deg: number): DecalItem | null {
  return rotateItem(it, FACES.C, deg);
}

describe('管线集成 · billboard 自由贴纸（2026-11-05：画布 px 位姿、自由拖放）', () => {
  const chair = makeBillboardItem({
    id: 'bb_chair', x: 640, y: 500, wPx: 100,
    aspectPx: 591 / 959, // chair.png 内容宽高比
  });
  const scene = makeScene({ id: 'sc_bb', items: [chair] });
  const snap0: Snapshot = { seq: 0, scene };
  const packetOf = (r: PipelineResult) => r.render.items.find(x => x.itemId === 'bb_chair')!;

  it('投影：cornersScreen 为屏幕竖立矩形（着地点=(x, y−liftPx)、真源直读 wPx、无透视变形）', () => {
    const r = runPipeline({ scene, faces: FACES, drag: null, options: OPTS_OFF }, snap0);
    const p = packetOf(r);
    expect(p.billboard).toBeDefined();
    const bb = p.billboard!;
    const [c0, c1, c2, c3] = p.cornersScreen;
    // 竖立轴对齐矩形：上边 y 相等、下边 y=着地点 y
    expect(c0.y).toBeCloseTo(c1.y, 9);
    expect(c2.y).toBeCloseTo(c3.y, 9);
    expect(c2.y).toBeCloseTo(bb.anchorScreen.y, 9);
    expect(c3.y).toBeCloseTo(bb.anchorScreen.y, 9);
    // 宽=真源 wPx（不再经 UV 比例尺换算）；高=宽/aspectPx
    expect(bb.widthPx).toBe(100);
    expect(bb.heightPx).toBeCloseTo(100 / (591 / 959), 6);
    // 着地点 = (x, y − liftPx)；liftPx 缺省 0 → (640, 500)
    expect(bb.anchorScreen.x).toBeCloseTo(640, 9);
    expect(bb.anchorScreen.y).toBeCloseTo(500, 9);
    // 缺省图片内锚 (0.5,1)：左上 = 着地点 − 半宽 − 全高
    expect(bb.topLeftScreen.x).toBeCloseTo(640 - 50, 6);
    expect(bb.topLeftScreen.y).toBeCloseTo(500 - bb.heightPx, 6);
    expect(c0.x).toBeCloseTo(bb.topLeftScreen.x, 6);
    expect(c0.y).toBeCloseTo(bb.topLeftScreen.y, 6);
    expect(Math.abs(c2.y - c0.y)).toBeCloseTo(bb.heightPx, 6);
  });

  it('liftPx 抬升与非对称图片内锚点：矩形平移、着地点像素对准 (x, y−liftPx)', () => {
    /* 用户裁决："左下角的应该是桌子的腿那个最左最下的点"——腿尖 anchorX=0.33；
     * liftPx 垫高度（花瓶摆柜面观感）只移渲染矩形、不动位姿真源 x/y。 */
    const cab = makeBillboardItem({
      id: 'bb_cab', x: 700, y: 600, wPx: 120,
      aspectPx: 728 / 1288, anchorX: 0.33, anchorY: 1, liftPx: 40,
    });
    const sc = makeScene({ id: 'sc_bb3', items: [cab] });
    const r = runPipeline({ scene: sc, faces: FACES, drag: null, options: OPTS_OFF }, { seq: 0, scene: sc });
    const bb = r.render.items.find(x => x.itemId === 'bb_cab')!.billboard!;
    // 着地点 = (700, 600−40=560)；矩形左上 = 着地点 − 0.33×宽 − 1×高
    expect(bb.anchorScreen.x).toBeCloseTo(700, 9);
    expect(bb.anchorScreen.y).toBeCloseTo(560, 9);
    expect(bb.topLeftScreen.x).toBeCloseTo(700 - 0.33 * bb.widthPx, 6);
    expect(bb.topLeftScreen.y).toBeCloseTo(560 - bb.heightPx, 6);
    // 锚点像素（图片内 x=0.33 处、底边）恰在着地点：px = tl + 0.33×宽 / tl + 1×高
    expect(bb.topLeftScreen.x + 0.33 * bb.widthPx).toBeCloseTo(700, 6);
    expect(bb.topLeftScreen.y + bb.heightPx).toBeCloseTo(560, 6);
  });

  it('自由拖拽：pointer 到哪 x/y 到哪（着地点合成位直采）；画布边钳制 [0,1280]×[0,720]', () => {
    const sc = makeScene({ id: 'sc_bb_drag', items: [makeBillboardItem({ id: 'bb', x: 300, y: 300 })] });
    // 画布内目标：着地点精确跟随喂入指针（宿主已合成抓取偏移）
    const r1 = runPipeline(dragCtx(sc, 'bb', { x: 900, y: 650 }, OPTS_ALL), { seq: 0, scene: sc });
    const it1 = findItem<BillboardItem>(r1.scene, 'bb');
    expect(it1.x).toBe(900);
    expect(it1.y).toBe(650);
    expect(r1.lastValid.seq).toBe(1);
    // 越界目标：钳到画布角（无 face clamp、无收缩兜底）
    const r2 = runPipeline(dragCtx(sc, 'bb', { x: 2000, y: -500 }, OPTS_ALL), { seq: 0, scene: sc });
    const it2 = findItem<BillboardItem>(r2.scene, 'bb');
    expect(it2.x).toBe(1280);
    expect(it2.y).toBe(0);
    // 负方向同理
    const r3 = runPipeline(dragCtx(sc, 'bb', { x: -50, y: 900 }, OPTS_ALL), { seq: 0, scene: sc });
    const it3 = findItem<BillboardItem>(r3.scene, 'bb');
    expect(it3.x).toBe(0);
    expect(it3.y).toBe(720);
    expect(cornersAllFinite(r3)).toBe(true);
  });

  it('billboard 不参与 snap/面钳制：拖拽帧无 guides，指针飞越消失线另一位姿仍精确跟随', () => {
    const sc = makeScene({ id: 'sc_bb_nosnap', items: [makeBillboardItem({ id: 'bb', x: 300, y: 300 })] });
    // (640,80) 在 C 面消失线上方（decal 路径此处 w 守卫拒绝/物品停原地）——
    // billboard 无面域概念，指针到哪 x/y 到哪
    const r = runPipeline(dragCtx(sc, 'bb', { x: 640, y: 80 }, OPTS_ALL), { seq: 0, scene: sc });
    const it = findItem<BillboardItem>(r.scene, 'bb');
    expect(it.x).toBe(640);
    expect(it.y).toBe(80);
    expect(r.render.guides).toEqual([]); // V1 无屏幕空间吸附：无参考线
    expect(r.render.highlights).toEqual([]);
  });

  it('深度 y 排序：柜（y 小）先绘、杯（y 大）后绘=杯前；与地面 decal 同域按 y 排', () => {
    const cab = makeBillboardItem({ id: 'cab', x: 400, y: 300, wPx: 90 });
    const cup = makeBillboardItem({ id: 'cup', x: 700, y: 600, wPx: 40 });
    const sc = makeScene({ id: 'sc_bb_order', items: [cup, cab] }); // 插入序反向考验排序
    const r = runPipeline(staticCtx(sc), { seq: 0, scene: sc });
    expect(r.render.items.map(i => i.itemId)).toEqual(['cab', 'cup']);
    // 精确键值：2 + y/720
    expect(r.render.items[0]!.depthKey).toBeCloseTo(2 + 300 / 720, 12);
    expect(r.render.items[1]!.depthKey).toBeCloseTo(2 + 600 / 720, 12);
    // 与地面 decal 重叠：同 layer 键域 [2,3]，按各自键排（decal u=v=0.5 键 2.5 ↔ bb y=360 键 2.5 → insertIndex 兜底）
    const decal = makeItem({ id: 'dc', faceId: 'C', mountType: 'floor', u: 0.5, v: 0.5, w: 0.2, h: 0.2 });
    const bbFar = makeBillboardItem({ id: 'bbFar', x: 640, y: 100, wPx: 50 }); // 键 2.1389 < 2.5
    const sc2 = makeScene({ id: 'sc_bb_decal', items: [decal, bbFar] });
    const r2 = runPipeline(staticCtx(sc2), { seq: 0, scene: sc2 });
    expect(r2.render.items.map(i => i.itemId)).toEqual(['bbFar', 'dc']); // y 小（远）先绘
    // 墙层 decal（挂画 layer 0，键 ∈[0,1]）恒先于 billboard（layer 1，键 ∈[2,3]）
    const pic = makeItem({ id: 'pic', faceId: 'A', mountType: 'wall', u: 0.5, v: 0.5, w: 0.2, h: 0.2, tags: ['wall-mount-layer'] });
    const sc3 = makeScene({ id: 'sc_bb_wall', items: [cup, pic] });
    const r3 = runPipeline(staticCtx(sc3), { seq: 0, scene: sc3 });
    expect(r3.render.items.map(i => i.itemId)).toEqual(['pic', 'cup']);
  });

  it('billboard zBias 置顶/置底照常（±1 档压制 y 键差）；传播恒等、required 收尾断言有效', () => {
    const top = makeBillboardItem({ id: 'top', x: 400, y: 300, wPx: 50, zBias: 1 });
    const bottom = makeBillboardItem({ id: 'bottom', x: 400, y: 650, wPx: 50 });
    const sc = makeScene({ id: 'sc_bb_zbias', items: [bottom, top] });
    const r = runPipeline(staticCtx(sc), { seq: 0, scene: sc });
    expect(r.render.items.map(i => i.itemId)).toEqual(['bottom', 'top']); // zBias+1 后绘（压过 y 小）
    // 锁定件拖拽 → 整帧拒绝（回滚）
    const lockedSc = makeScene({ id: 'sc_bb_locked', items: [makeBillboardItem({ id: 'lb', x: 100, y: 100, locked: true })] });
    const good = makeScene({ id: 'sc_bb_locked' });
    const rl = runPipeline(dragCtx(lockedSc, 'lb', { x: 500, y: 500 }, OPTS_ALL), { seq: 3, scene: good });
    expect(rl.scene).toBe(good);
    expect(rl.lastValid.seq).toBe(3);
  });

  it('命中：hitTestItem 屏幕矩形分支——图片主体任意处可命中、矩形外不命中、liftPx 计入', () => {
    const r = runPipeline({ scene, faces: FACES, drag: null, options: OPTS_OFF }, snap0);
    const bb = packetOf(r).billboard!;
    // 图片上半部中点（着地点上方 3/4 高度处）
    const hitUpper = hitTestItem(
      { x: bb.anchorScreen.x, y: bb.anchorScreen.y - bb.heightPx * 0.75 },
      scene, computeDrawOrder(scene, FACES), FACES,
    );
    expect(hitUpper).toBe('bb_chair');
    // 着地点处也命中
    const hitFoot = hitTestItem(
      { x: bb.anchorScreen.x, y: bb.anchorScreen.y },
      scene, computeDrawOrder(scene, FACES), FACES,
    );
    expect(hitFoot).toBe('bb_chair');
    // 右侧远处不命中
    const miss = hitTestItem(
      { x: bb.anchorScreen.x + bb.widthPx, y: bb.anchorScreen.y - bb.heightPx / 2 },
      scene, computeDrawOrder(scene, FACES), FACES,
    );
    expect(miss).toBeNull();
    // liftPx 抬升后命中区随矩形上移
    const liftSc = makeScene({ id: 'sc_bb_hit2', items: [makeBillboardItem({ id: 'lb', x: 640, y: 500, wPx: 100, liftPx: 60 })] });
    const order = computeDrawOrder(liftSc, FACES);
    expect(hitTestItem({ x: 640, y: 500 - 60 }, liftSc, order, FACES)).toBe('lb'); // 抬升后着地点
    expect(hitTestItem({ x: 640, y: 500 }, liftSc, order, FACES)).toBeNull();      // 原着地点已空
  });

  it('形态分派：decal 路径保持面钳制/吸附原样；billboard 序列化往返无损（v3 双形态）', () => {
    // decal 照旧：拖出面上 → clamp 拉回（billboard 分支不影响 decal 既有行为）
    const decal = makeItem({ id: 'dc', faceId: 'C', mountType: 'floor', u: 0.4, v: 0.5, w: 0.1, h: 0.09 });
    const scD = makeScene({ id: 'sc_d', items: [decal] });
    const far = applyH(FACES.C.h, 2.5, 2.5);
    const rD = runPipeline(dragCtx(scD, 'dc', far, OPTS_OFF), { seq: 0, scene: scD });
    const itemD = findItem(rD.scene, 'dc');
    expect(itemD.u).toBeGreaterThanOrEqual(-1e-6);
    expect(itemD.u + itemD.w).toBeLessThanOrEqual(1 + 1e-6);
    // billboard 序列化往返（v3 双形态同场景）
    const scMix = makeScene({
      id: 'sc_mix',
      items: [decal, makeBillboardItem({ id: 'bb2', x: 123.5, y: 456.7, wPx: 88, anchorX: 0.33, liftPx: 12, zBias: 3 })],
    });
    const doc = serializeScene(scMix);
    expect(doc.schemaVersion).toBe(4); // CURRENT_SCHEMA_VERSION（v4=画布重标定时代标记）
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    expect(back.items).toEqual(scMix.items);
  });
});

/* ==================== 14. 自由贴纸深度（y 键 2+y/720；packet 内联段与 depth.ts 同源） ==================== */

describe('管线集成 · billboard 自由贴纸深度（y 键）与 packet 内联一致性', () => {
  /** 渲染包每条 depthKey 与 depth.ts 逐位同值——buildRenderPacket 内联段同步的硬约束 */
  const expectPacketKeysMatch = (r: PipelineResult, scene: Scene): void => {
    for (const rp of r.render.items) {
      const it = findItem(scene, rp.itemId) as SceneItem;
      const f = it.renderMode === 'billboard' ? FACES.C : FACES[it.faceId]!;
      expect(rp.depthKey).toBe(computeDepthKey(it, f));
    }
  };

  it('精确回归：地毯(decal u=v=0.35/0.55 键 2.55) + 柜(billboard y=612 键 2.85) → 序 [rug, cab]', () => {
    /* 自由贴纸模式（2026-11-05）：柜 y=612（屏幕下方=近）→ 键 2 + 612/720 = 2.85，
     * 后绘盖住键 2.55 的地毯（"柜立在地毯前"遮挡直觉）。插入序反向（cab 先入）
     * 证明渲染序由深度键决定，且与 computeDrawOrder 同源。 */
    const rug = makeItem({ id: 'rug', faceId: 'C', mountType: 'floor', u: 0.35, v: 0.55, w: 0.3, h: 0.4 });
    const cab = makeBillboardItem({ id: 'cab', x: 700, y: 612, wPx: 90, aspectPx: 728 / 1288 });
    const scene = makeScene({ id: 'sc_g4p13_rug_cab', items: [cab, rug] });
    const r = runPipeline(staticCtx(scene), { seq: 0, scene });
    const order = r.render.items.map((i) => i.itemId);

    expect(order).toEqual(['rug', 'cab']);
    expect(order).toEqual([...computeDrawOrder(scene, FACES)]); // 渲染序 == 绘制序（同源）
    expectPacketKeysMatch(r, scene);                             // 内联段与 depth.ts 逐位一致
    const kRug = computeDepthKey(rug, FACES.C);
    const kCab = computeDepthKey(cab, FACES.C);
    expect(kRug).toBeCloseTo(2.55, 12);
    expect(kCab).toBeCloseTo(2 + 612 / 720, 12);
    expect(kCab).toBeGreaterThan(kRug); // depthKey 升序=绘制序：y 大更"近"、后绘覆盖
  });

  it('y 小于 decal 等值域时反转：柜(y=100 键 2.139) 先绘于地面 decal(u=v=0.5 键 2.5)', () => {
    const dc = makeItem({ id: 'dc', faceId: 'C', mountType: 'floor', u: 0.5, v: 0.5, w: 0.2, h: 0.2 });
    const bb = makeBillboardItem({ id: 'bb', x: 640, y: 100, wPx: 50 });
    const scene = makeScene({ id: 'sc_bb_vs_decal', items: [dc, bb] });
    const r = runPipeline(staticCtx(scene), { seq: 0, scene });
    const order = r.render.items.map((i) => i.itemId);
    const idx = (id: string): number => order.indexOf(id);

    expect(order).toEqual([...computeDrawOrder(scene, FACES)]);
    expect(idx('bb')).toBeLessThan(idx('dc'));   // y 小（远）先绘
    expectPacketKeysMatch(r, scene);
  });
});
