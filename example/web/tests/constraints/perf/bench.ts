/**
 * 临时剖析基准（铁律 1：先剖析后优化）——对七阶段管线各阶段单独计时，
 * 用数据定位热点；不进 vitest include（文件名非 *.test.ts），由 node 直跑：
 *   cd packages/constraints && npx tsx tests/perf/bench.ts   （或 npx vite-node）
 *
 * 场景与 P5（fuzz.test.ts）同构：100 物品（A/B 各 30 + C 40 + 10 子物）、
 * 100 拖拽帧、mulberry32(20261109) 同 seed 指针路径——保证剖析口径与 P5 一致，
 * 数字可直接对照 §2.5 预算表。
 *
 * 计时方法：performance.now() 只用于基准（铁律 5 允许）；每阶段在"复刻管线
 * 数据流"的 harness 内计时（阶段间以真实中间数据衔接，避免空转失真）。
 * 确定性：同 seed 同输出（PRNG 固定，逻辑路径无随机/时钟）。
 */
import { performance } from 'node:perf_hooks';
import { makeGeometry, makeScene } from '../fixtures/scene7';
import { deriveFaces } from '../../../src/editor/constraints/geometry/faces';
import { applyH } from '../../../src/editor/constraints/geometry/homography';
import { anchorPoint, clampToFace } from '../../../src/editor/constraints/constraints/clamp';
import { isMountAllowed } from '../../../src/editor/constraints/constraints/mount';
import { validateRequired } from '../../../src/editor/constraints/constraints/validate';
import { solveSnap } from '../../../src/editor/constraints/snap/solve';
import { buildPropagationGraph, propagate } from '../../../src/editor/constraints/relations/graph';
import { computeDepthKey, computeDrawOrder } from '../../../src/editor/constraints/depth/depth';
import { runPipeline } from '../../../src/editor/constraints/pipeline/run';
import type {
  DecalItem,
  Face,
  FaceId,
  DragCtx,
  Scene,
  SceneItem,
  Snapshot,
  Vec2,
} from '../../../src/editor/constraints/types';

/* ==================== mulberry32（与 fuzz.test.ts 同实现） ==================== */

function mulberry32(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/* ==================== P5 同构场景构造（复制自 fuzz.test.ts P5） ==================== */

const PIPE_OPTS = { snapEnabled: true } as const;

function buildPerfScene(): { scene0: Scene; faces: Record<FaceId, Face> } {
  const rnd = mulberry32(20261109);
  const geometry = makeGeometry();
  const faces = deriveFaces(geometry, 'perspective');
  const items: DecalItem[] = [];
  const addFace = (fid: 'A' | 'B' | 'C', k: number): void => {
    const w = 0.05 + rnd() * 0.25;
    const h = 0.05 + rnd() * 0.25;
    const u = rnd() * (1 - w);
    const v = rnd() * (1 - h);
    const wall = fid !== 'C';
    items.push({
      id: `perf_${fid}_${k}`,
      assetId: 'asset_perf',
      mountType: wall ? (k % 2 === 0 ? 'wall' : 'any') : k % 3 === 0 ? 'floor' : 'any',
      faceId: fid,
      u, v, w, h,
      rotationDeg: 0,
      zBias: rnd() < 1 / 6 ? Math.floor(rnd() * 5) - 2 : undefined,
      tags: wall && k % 2 === 0 ? ['wall-mount-layer'] : undefined,
    });
  };
  for (let k = 0; k < 30; k++) addFace('A', k);
  for (let k = 0; k < 30; k++) addFace('B', k);
  for (let k = 0; k < 40; k++) addFace('C', k);
  return { scene0: makeScene({ id: 'sc_perf', geometry, items }), faces };
}

/* ==================== 帧序列生成（与 P5 同一指针路径） ==================== */

interface FrameInput {
  itemId: string;
  pointer: Vec2;
  ctrl: boolean;
}

function genFrames(items: readonly SceneItem[]): FrameInput[] {
  const rnd = mulberry32(20261109); // 注意：P5 里场景构造与帧序列共用一个 rnd 流，
  // 此处为对齐指针路径需先"耗掉"场景构造段的随机数——直接重放同一调用次数。
  // 简单起见：再跑一遍 buildPerfScene 的取数序列（不用于数据，只为推进 rnd 状态），
  // 但两处 rnd 独立会错位。P5 的 rnd 是单流连续使用，故这里复刻完整调用序：
  const faces = deriveFaces(makeGeometry(), 'perspective');
  void faces;
  // ——见 buildPerfSceneWithRnd——（实际做法：让 buildPerfScene 返回耗完状态后的 rnd）
  void rnd;
  return FRAME_FALLBACK(items);
}

/** 由 buildPerfScene 共享 rnd 流生成帧（真实路径，上面 genFrames 只是占位说明） */
function FRAME_FALLBACK(_items: readonly SceneItem[]): FrameInput[] {
  return [];
}

/**
 * 完整复刻 P5：场景与帧序列共用一个 rnd 流（先构造 110 物品，再游走指针）。
 * 返回 [scene0, frames]。
 */
function buildPerfSceneAndFrames(nFrames: number): { scene0: Scene; frames: FrameInput[] } {
  const rnd = mulberry32(20261109);
  const geometry = makeGeometry();
  const items: DecalItem[] = [];
  const addFace = (fid: 'A' | 'B' | 'C', k: number): void => {
    const w = 0.05 + rnd() * 0.25;
    const h = 0.05 + rnd() * 0.25;
    const u = rnd() * (1 - w);
    const v = rnd() * (1 - h);
    const wall = fid !== 'C';
    items.push({
      id: `perf_${fid}_${k}`,
      assetId: 'asset_perf',
      mountType: wall ? (k % 2 === 0 ? 'wall' : 'any') : k % 3 === 0 ? 'floor' : 'any',
      faceId: fid,
      u, v, w, h,
      rotationDeg: 0,
      zBias: rnd() < 1 / 6 ? Math.floor(rnd() * 5) - 2 : undefined,
      tags: wall && k % 2 === 0 ? ['wall-mount-layer'] : undefined,
    });
  };
  for (let k = 0; k < 30; k++) addFace('A', k);
  for (let k = 0; k < 30; k++) addFace('B', k);
  for (let k = 0; k < 40; k++) addFace('C', k);
  const frames: FrameInput[] = [];
  let px = 640;
  let py = 500;
  for (let f = 0; f < nFrames; f++) {
    const target = items[(f * 7) % items.length]!;
    px += (rnd() * 2 - 1) * 120;
    py += (rnd() * 2 - 1) * 90;
    frames.push({ itemId: target.id, pointer: { x: px, y: py }, ctrl: f % 9 === 0 });
  }
  return { scene0: makeScene({ id: 'sc_perf', geometry, items }), frames };
}

/* ==================== 阶段计时 harness（复刻 dragFrame 数据流） ==================== */

/**
 * 与 run.ts dragFrame 同构的分阶段计时：每帧依次执行 ①-⑦ 并逐段累加 ns 级时长。
 * 计时开销本身（performance.now 调用）会对总时长有少量膨胀（~每帧 10 次 × ~50ns），
 * 但各阶段相对占比可信；端到端 P95 以"整帧包裹计时"行单独给出（无阶段内插桩）。
 */
interface StageTimes {
  hitTest: number;      // ① 反解（screenToUvGuarded：质心基准 w + 指针反解）
  whitelist: number;    // ② mountType 白名单
  refs: number;         // ③前置 sameFaceRefs（同面/非自身/非锁定过滤；snap 专用）
  snap: number;         // ③ solveSnap（含候选生成/评分/滞回/两遍法）
  clamp: number;        // ④ clampToFace（高度带/collision 已随精简删除）
  propagate: number;    // ⑤ buildPropagationGraph + propagate + 子物 clamp
  depth: number;        // ⑥ computeDrawOrder
  project: number;      // ⑦ RenderPacket 四角投影 + depthKey
  validate: number;     // 首尾两道 validateRequired
  sceneCopy: number;    // 阶段⑥前后的 scene.items.map 不可变拷贝
  e2e: number;          // 端到端 runPipeline 整帧（独立无插桩遍）
}

function profileStages(nFrames = 100): StageTimes {
  const { scene0, frames } = buildPerfSceneAndFrames(nFrames);
  const faces = deriveFaces(scene0.geometry, 'perspective');
  const t: StageTimes = {
    hitTest: 0, whitelist: 0, refs: 0, snap: 0, clamp: 0,
    propagate: 0, depth: 0, project: 0, validate: 0, sceneCopy: 0, e2e: 0,
  };

  // 与 P5 相同的回放骨架：lastValid 深拷贝隔离、cur 逐帧推进
  let lastValid: Snapshot = { seq: 0, scene: structuredClone(scene0) };
  let cur: Scene = structuredClone(scene0);

  for (let f = 0; f < frames.length; f++) {
    const fr = frames[f]!;
    // —— 端到端整帧计时（另一遍独立跑，避免插桩污染）放本循环之外 ——
    let t0 = performance.now();

    /* ① 反解（run.ts screenToUvGuarded 内联展开以计时两段 applyH） */
    const item = cur.items.find((it) => it.id === fr.itemId)! as DecalItem; // P5 同构场景全 decal
    const face = faces[item.faceId]!;
    const q = face.quad;
    let tStage = performance.now();
    const cx = (q[0]!.x + q[1]!.x + q[2]!.x + q[3]!.x) / 4;
    const cy = (q[0]!.y + q[1]!.y + q[2]!.y + q[3]!.y) / 4;
    const base = applyH(face.hInv, cx, cy);
    const r = applyH(face.hInv, fr.pointer.x, fr.pointer.y);
    let targetU = item.u;
    let targetV = item.v;
    const ok =
      Number.isFinite(r.x) && Number.isFinite(r.y) &&
      Number.isFinite(base.w) && base.w !== 0 &&
      Math.sign(r.w) === Math.sign(base.w) &&
      Math.abs(r.w) >= 0.05 * Math.abs(base.w);
    if (ok) {
      targetU = r.x - item.w / 2;
      targetV = r.y - item.h / 2;
    }
    t.hitTest += performance.now() - tStage;

    /* ② 白名单 */
    tStage = performance.now();
    const allowed = isMountAllowed(item.mountType, face.kind);
    t.whitelist += performance.now() - tStage;
    if (!allowed) continue; // P5 场景不会走到（构造保证合法）

    /* ③前置 同面参考集 */
    tStage = performance.now();
    // 复刻 sameFaceRefs（盛放拆除后无血缘剔除段——byId Map 与 kin 闭包已随
    // placement 退役删除，只剩同面/非自身/非锁定过滤）
    const byId = new Map<string, SceneItem>();
    for (const it of cur.items) byId.set(it.id, it);
    const sameFace = cur.items.filter(
      (it) => it.renderMode !== 'billboard' && it.faceId === item.faceId && it.id !== item.id && !it.locked,
    ) as DecalItem[];
    t.refs += performance.now() - tStage;

    /* ③ snap（复刻 run.ts 的 DragCtx 装配 + solveSnap） */
    if (PIPE_OPTS.snapEnabled && !fr.ctrl) {
      const draggedAtTarget: DecalItem = { ...item, u: targetU, v: targetV };
      tStage = performance.now();
      const probePtsScreen = (['ll', 'lr', 'ur', 'ul', 'center'] as const).map((a) => {
        const p = anchorPoint(draggedAtTarget, a);
        const s = applyH(face.h, p.x, p.y);
        return { x: s.x, y: s.y };
      });
      const snapCtx: DragCtx = {
        dragged: draggedAtTarget,
        face,
        faces,
        sameFaceItems: sameFace,
        probePtsScreen,
        modifiers: { ctrl: false },
      };
      const snap = solveSnap(snapCtx);
      targetU += snap.nudge.x;
      targetV += snap.nudge.y;
      t.snap += performance.now() - tStage;
    }

    /* ④ clamp（高度带已随精简删除：摆放高度归用户品味） */
    tStage = performance.now();
    const clamped = clampToFace({ u: targetU, v: targetV, w: item.w, h: item.h }, face);
    let u: number;
    let v: number;
    if (clamped === null) {
      ({ u, v } = { u: (1 - item.w) / 2, v: (1 - item.h) / 2 }); // P5 会拒绝；构造保证不触发
    } else {
      ({ u, v } = clamped);
    }
    const draggedNew: SceneItem = { ...item, u, v };
    t.clamp += performance.now() - tStage;

    /* ⑤ 传播 + scene 拷贝 */
    tStage = performance.now();
    const graph = buildPropagationGraph(cur);
    const sceneAfterDrag: Scene = {
      ...cur,
      items: cur.items.map((it) => (it.id === draggedNew.id ? draggedNew : it)),
    };
    t.sceneCopy += performance.now() - tStage;
    tStage = performance.now();
    const updates = propagate(graph, sceneAfterDrag, [draggedNew.id]);
    const clampedUpdates = new Map<string, SceneItem>();
    for (const [id, upd] of updates) {
      if (upd.renderMode === 'billboard') continue; // 自由贴纸无面（updates 恒空，防御形状）
      const fc = faces[upd.faceId]!;
      const c = clampToFace(upd, fc);
      if (c !== null) clampedUpdates.set(id, { ...upd, u: c.u, v: c.v });
    }
    const sceneNew: Scene = {
      ...sceneAfterDrag,
      items: sceneAfterDrag.items.map((it) => clampedUpdates.get(it.id) ?? it),
    };
    t.propagate += performance.now() - tStage;

    /* ⑥⑦ 深度 + 投影 */
    tStage = performance.now();
    const order = computeDrawOrder(sceneNew, faces);
    t.depth += performance.now() - tStage;
    tStage = performance.now();
    const itemsRender = order.map((id) => {
      const it = byId2(sceneNew, id);
      const fc = faces[it.faceId]!;
      const proj = (pu: number, pv: number): Vec2 => {
        const rr = applyH(fc.h, pu, pv);
        return { x: rr.x, y: rr.y };
      };
      return {
        itemId: id,
        cornersScreen: [
          proj(it.u, it.v), proj(it.u + it.w, it.v),
          proj(it.u + it.w, it.v + it.h), proj(it.u, it.v + it.h),
        ] as [Vec2, Vec2, Vec2, Vec2],
        depthKey: computeDepthKey(it, fc),
      };
    });
    t.project += performance.now() - tStage;

    /* 断言 */
    tStage = performance.now();
    const violations = validateRequired(sceneNew, faces);
    t.validate += performance.now() - tStage;
    void violations;

    // 提交（与 dragFrame 相同的推进语义）
    cur = sceneNew;
    lastValid = { seq: lastValid.seq + 1, scene: sceneNew };
    void t0;
  }

  /* 端到端：独立第二遍（同一初始状态、同指针路径），整帧包裹计时 */
  let cur2: Scene = structuredClone(scene0);
  let lv2: Snapshot = { seq: 0, scene: structuredClone(scene0) };
  for (let f = 0; f < frames.length; f++) {
    const fr = frames[f]!;
    const t0 = performance.now();
    const result = runPipeline(
      {
        scene: cur2, faces,
        drag: { itemId: fr.itemId, frame: { pointer: fr.pointer, modifiers: { alt: false, shift: false, ctrl: fr.ctrl } } },
        options: PIPE_OPTS,
      },
      lv2,
    );
    const dt = performance.now() - t0;
    t.e2e += dt;
    frameTimes.push(dt);
    cur2 = result.scene;
    lv2 = result.lastValid;
  }
  return t;
}

const frameTimes: number[] = [];

function byId2(scene: Scene, id: string): DecalItem {
  const it = scene.items.find((x) => x.id === id);
  if (it === undefined) throw new Error(`bench: ${id} 不在场景中`);
  return it as DecalItem; // bench 场景全 decal（P5 同构）
}

/* ==================== 输出 ==================== */

function pct(x: number, total: number): string {
  return total > 0 ? `${((100 * x) / total).toFixed(1).padStart(5)}%` : '  n/a';
}

function main(): void {
  const N = 100;
  frameTimes.length = 0;
  // 预热 JIT（首轮含解释执行与 IC 塑形，先跑 1 遍丢弃）
  profileStages(N);
  frameTimes.length = 0;
  const t = profileStages(N);

  const stages: Array<[string, number]> = [
    ['① hitTest(反解+守卫)', t.hitTest],
    ['② 白名单', t.whitelist],
    ['③前置 sameFaceRefs', t.refs],
    ['③ snap(装配+solveSnap)', t.snap],
    ['④ clamp', t.clamp],
    ['⑤a scene不可变拷贝', t.sceneCopy],
    ['⑤b buildGraph+propagate', t.propagate],
    ['⑥ depth排序', t.depth],
    ['⑦ 投影RenderPacket', t.project],
    ['断言 validateRequired×1', t.validate],
  ];
  const stageTotal = stages.reduce((a, [, v]) => a + v, 0);
  const sorted = [...times_sorted()];
  const p50 = sorted[Math.floor(sorted.length * 0.5)]!;
  const p95 = sorted[Math.floor(sorted.length * 0.95)]!;

  console.log('================ 剖析结果（100 物品 × 100 拖拽帧，P5 同 seed 同指针路径） ================');
  console.log('阶段                          | 累计 ms | 均值 µs/帧 | 占阶段合计');
  console.log('----------------------------- | ------- | ---------- | ---------');
  for (const [name, v] of stages) {
    console.log(
      `${name.padEnd(29)} | ${v.toFixed(3).padStart(7)} | ${(v * 1000 / N).toFixed(1).padStart(10)} | ${pct(v, stageTotal)}`,
    );
  }
  console.log('----------------------------- | ------- | ---------- | ---------');
  console.log(
    `${'阶段合计(插桩帧)'.padEnd(29)} | ${stageTotal.toFixed(3).padStart(7)} | ${(stageTotal * 1000 / N).toFixed(1).padStart(10)} |   100%`,
  );
  console.log(
    `${'端到端 runPipeline(无插桩)'.padEnd(29)} | ${t.e2e.toFixed(3).padStart(7)} | ${(t.e2e * 1000 / N).toFixed(1).padStart(10)} |          `,
  );
  const sortedE2E = [...frameTimes].sort((a, b) => a - b);
  const ep50 = sortedE2E[Math.floor(sortedE2E.length * 0.5)]!;
  const ep95 = sortedE2E[Math.floor(sortedE2E.length * 0.95)]!;
  console.log(`端到端 P50=${ep50.toFixed(3)}ms  P95=${ep95.toFixed(3)}ms  （§2.5 预算 P95≤0.80ms）`);
  void p50; void p95;
}

function times_sorted(): number[] {
  return [...frameTimes].sort((a, b) => a - b);
}

void genFrames;
main();
