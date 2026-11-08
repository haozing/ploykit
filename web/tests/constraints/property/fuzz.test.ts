/**
 * 属性测试(fuzz)—— docs/07 §2.6(测试架构:随机 7 点布局 + 随机操作序列,
 * 不变式恒成立,每个 seed 可复现回归)、§6(MVP 档:随机拖拽 10⁴ 步级,不变式:
 * u,v∈[0,1]、无 NaN、depthKey 全序、序列化往返无损、required 失败回滚上一合法帧)、
 * §4.9(全管线 fuzz 要点:随机步后全部不变量通过)。
 * owner: B5(属性测试/golden 基线/回放)
 *
 * ---------------------------------------------------------------------------
 * 用例布局(10⁴ 步由多个 10²–10³ 步的 fast-check 用例累计,§6 MVP 档口径):
 *   不依赖 runPipeline(B4 stub 时即先落地可跑):
 *     F1 几何不变式 —— 随机合法 7 点 + H/H⁻¹ 往返(§4.1 测试要点:round-trip <1e-9)
 *     F2 clamp 不变式 —— §4.3 要点:随机 1000+ 次越界位姿 clamp 后 contains 恒成立/沿边滑动
 *     F3 场景生成器自证 —— 随机场景 validateRequired 全绿 + 序列化往返深相等(§2.6)
 *     F4 深度排序 —— 确定性(重复调用一致)、全序(无重复)、层序(墙先于地面,§4.8)
 *   依赖 runPipeline(B4 stub 时 it.skip,落地自动启用,见 B4_READY):
 *     P1/P2/P3 管线全不变式 —— 小(1–5)/中(6–15)/大(16–30)物品 × 随机帧序列
 *     P4 确定性重放 —— 同 seed 两次整序列,RenderPacket 逐位一致(含 frameId,§2.6)
 *     P5 性能 smoke —— 100 物品 × 100 拖拽帧,单帧 P50/P95 对照 §2.5 预算 0.8ms(非硬门槛)
 *
 * 可复现性(§2.6"每个 seed 可复现回归"):
 *   全部 fc.assert 固定 {seed};失败时 fast-check 输出 counterexample 与 seed,
 *   重放方式:把 counterexample 数据代入对应 property 回调单测,或直接以同 seed 重跑。
 *   P5 的随机源是注入的确定性 PRNG(mulberry32,固定 seed),零依赖可复现。
 * ---------------------------------------------------------------------------
 */
import { afterAll, describe, expect, it } from 'vitest';
import fc from 'fast-check';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { CANVAS, makeGeometry, makeItem, makeScene, SEVEN_POINTS } from '../fixtures/scene7';
import { deriveFaces, hitTestFace } from '../../../src/editor/constraints/geometry/faces';
import { applyH } from '../../../src/editor/constraints/geometry/homography';
import { clampToFace } from '../../../src/editor/constraints/constraints/clamp';
import { validateRequired } from '../../../src/editor/constraints/constraints/validate';
import { computeDepthKey, computeDrawOrder } from '../../../src/editor/constraints/depth/depth';
import { serializeScene, loadScene } from '../../../src/editor/constraints/serialize/scene';
import { runPipeline } from '../../../src/editor/constraints/pipeline/run';
import { EPS_UV } from '../../../src/editor/constraints/geometry/eps';
import type {
  Face,
  FaceId,
  MountType,
  PipelineContext,
  PipelineResult,
  Scene,
  SceneGeometry,
  SceneItem,
  SevenPointName,
  Snapshot,
  Vec2,
} from '../../../src/editor/constraints/types';

/* ==================== B4 并行依赖探测(与 golden.test.ts 同一策略) ==================== */

// 2026-11-08 迁移：引擎 vendored 于 web/src/editor/constraints（原包根的 src/ 与
// fixtures/ 在新布局分居两处，锚点拆成两个常量）
const HERE = dirname(fileURLToPath(import.meta.url));
const ENGINE_ROOT = join(HERE, '..', '..', '..', 'src', 'editor', 'constraints');
const B4_READY = !readFileSync(join(ENGINE_ROOT, 'pipeline', 'run.ts'), 'utf8').includes('TODO(B4)');
const itPipeline: typeof it | typeof it.skip = B4_READY ? it : it.skip;

/* ==================== 步数统计(报告实测口径) ==================== */

/** 各用例实际执行的不变式断言步数——afterAll 汇总打印,§6"10⁴ 步"的实测证据 */
const steps = { geometry: 0, clamp: 0, scene: 0, pipeline: 0 };

afterAll(() => {
  // 汇总而非硬断言:skip 的管线用例(B4 未落地)不计入,如实体现实测覆盖
  console.info(
    `[fuzz 步数统计] 几何=${steps.geometry} clamp=${steps.clamp} 场景生成器/序列化=${steps.scene} ` +
      `管线帧=${steps.pipeline} 合计=${steps.geometry + steps.clamp + steps.scene + steps.pipeline}` +
      (B4_READY ? '' : '(管线用例 blocked-by-B4,集成者补跑后计入)'),
  );
});

/* ==================== 随机源 1:合法 7 点布局(§2.6"保持凸性的小扰动") ==================== */

/** 扰动幅度:±8px。为什么这么小:SEVEN_POINTS 各控制点间距 ≥ 数十像素,±8px 扰动
 *  几乎不可能破坏凸性/共线判据(§4.1 判据①②),filter 拒绝率≈0,生成效率高;
 *  更大扰动由 F1 的 filter 兜底排除,不追求覆盖率——管线 fuzz 的几何多样性
 *  重点是"每面 H 都略有不同"而非极端形状(极端形状属于 faces 单测的构造性用例)。 */
const JITTER_PX = 8;
const arbJitter = fc.double({ min: -JITTER_PX, max: JITTER_PX, noNaN: true });

/** 七点抖动 record 的显式形状(fc.Arbitrary 类型标注用;fast-check v3 无 fc.TypeOf) */
interface JitterRecord {
  readonly pInnerTop: { readonly x: number; readonly y: number };
  readonly pInnerBottom: { readonly x: number; readonly y: number };
  readonly pOuterLeftTop: { readonly x: number; readonly y: number };
  readonly pOuterLeftBottom: { readonly x: number; readonly y: number };
  readonly pOuterRightTop: { readonly x: number; readonly y: number };
  readonly pOuterRightBottom: { readonly x: number; readonly y: number };
  readonly pNearCenter: { readonly x: number; readonly y: number };
}

/** 七点抖动原始 record(键序固定,确定性) */
const arbJitterRecord: fc.Arbitrary<JitterRecord> = fc.record({
  pInnerTop: fc.record({ x: arbJitter, y: arbJitter }),
  pInnerBottom: fc.record({ x: arbJitter, y: arbJitter }),
  pOuterLeftTop: fc.record({ x: arbJitter, y: arbJitter }),
  pOuterLeftBottom: fc.record({ x: arbJitter, y: arbJitter }),
  pOuterRightTop: fc.record({ x: arbJitter, y: arbJitter }),
  pOuterRightBottom: fc.record({ x: arbJitter, y: arbJitter }),
  pNearCenter: fc.record({ x: arbJitter, y: arbJitter }),
});

/** 抖动 record → SceneGeometry(基准 SEVEN_POINTS + 抖动;逐点独立,保持 §3.2 拓扑) */
function jitterToGeometry(j: JitterRecord): SceneGeometry {
  const points = {} as Record<SevenPointName, Vec2>;
  for (const name of Object.keys(SEVEN_POINTS) as SevenPointName[]) {
    const base = SEVEN_POINTS[name];
    const d = j[name];
    points[name] = { x: base.x + d.x, y: base.y + d.y };
  }
  return { points };
}

/** 几何合法性预检:三面 quad 全部通过 assertValidQuad + DLT 判据(经 deriveFaces 全链) */
function geometryOk(g: SceneGeometry): boolean {
  try {
    deriveFaces(g, 'perspective');
    return true;
  } catch {
    return false;
  }
}

/* ==================== 随机源 2:随机物品(§2.6) ==================== */

/** 物品格子:mountType 与 faceId 的合法配对由构造保证(§4.3 白名单:
 *  wall→A/B、floor→C、any→任一面),避免生成器产出"必然 required 违例"的死场景。
 *  【自由贴纸模式 2026-11-05】生成器分叉：bb=true 的种子生成 billboard 自由贴纸
 *  （画布 px 位姿，无 faceId/mountType/rotationDeg——不进 face 路径），decal 种子
 *  照旧。≈25% 概率出现 billboard，两形态共享 zBias 维度。 */
interface ItemSeed {
  readonly bb: boolean;              // true=billboard 自由贴纸（画布 px 位姿）
  readonly mt: MountType;
  readonly wallFace: 'A' | 'B';      // mt='wall' 时的落点
  readonly anyFace: FaceId;          // mt='any' 时的落点
  readonly w: number;                // ∈(0,0.5](任务契约)
  readonly h: number;
  readonly u01: number;              // ∈[0,1] → u = u01·(1−w) 保证 contains
  readonly v01: number;
  readonly z: number | null;         // zBias(1/5 概率非空)
  readonly rot: number | null;       // 小旋转角(1/5 概率非空,MVP 默认 0)
  readonly tag: boolean;             // wall-mount-layer(仅墙面的物品,§4.8 挂画 ε)
}

const arbItemSeed: fc.Arbitrary<ItemSeed> = fc.record({
  bb: fc.oneof({ weight: 1, arbitrary: fc.constant(true) }, { weight: 3, arbitrary: fc.constant(false) }),
  mt: fc.constantFrom('wall', 'floor', 'any'),
  wallFace: fc.constantFrom('A' as const, 'B' as const),
  anyFace: fc.constantFrom('A' as const, 'B' as const, 'C' as const),
  w: fc.double({ min: 0.02, max: 0.5, noNaN: true }),
  h: fc.double({ min: 0.02, max: 0.5, noNaN: true }),
  u01: fc.double({ min: 0, max: 1, noNaN: true }),
  v01: fc.double({ min: 0, max: 1, noNaN: true }),
  // "少量"zBias/旋转:加权 oneof 1:4(fast-check v3 无 fc.frequency,oneof 支持权重;
  // ≈20% 概率出现,丰富排序键/外接矩形路径)
  z: fc.oneof({ weight: 1, arbitrary: fc.integer({ min: -2, max: 2 }) }, { weight: 4, arbitrary: fc.constant<number | null>(null) }),
  // E3 扩维：旋转角从 [0,10) 小角扩展到 {0} ∪ [0,360) 全角域（1/8 概率非零，
  // 2/8 全角 + 6/8 零——保持多数物品无旋转以不冲淡既有路径覆盖）；
  // 全角域经管线旋转 clamp（交集域）/旋转外接矩形碰撞/投影真角全链路检验
  // 不变式（contains/有限性/绘制序/序列化往返）恒成立（铁律：只加维度不改既有断言）
  // （billboard 分支不消费 rot——自由贴纸 MVP 无旋转，种子域冗余无妨）
  rot: fc.oneof(
    { weight: 2, arbitrary: fc.double({ min: 0, max: 360, noNaN: true }) },
    { weight: 6, arbitrary: fc.constant<number | null>(null) },
  ),
  tag: fc.boolean(),
});

/** 场景束 = 抖动几何 + 物品表(由同一 record 派生,确定性)。
 *  【精简 2026-11-05·盛放拆除】placement 链生成器(arbLink/finalizeBundle 链段)
 *  与槽表已随盛放机制退役删除——随机场景恒为独立件集合。 */
interface SceneBundle {
  readonly geometry: SceneGeometry;
  readonly items: readonly SceneItem[];
}

const arbSceneBundle = (minItems: number, maxItems: number): fc.Arbitrary<SceneBundle> =>
  fc
    .record({
      geo: arbJitterRecord,
      seeds: fc.array(arbItemSeed, { minLength: minItems, maxLength: maxItems }),
    })
    .map((r): SceneBundle => finalizeBundle(r.geo, r.seeds))
    .filter((b) => geometryOk(b.geometry));

/**
 * 种子 → 场景束:
 * - decal：u = u01·(1−w)、v = v01·(1−h):footprint 必在面内(§4.3 区间钳制域)。
 * - billboard（自由贴纸）：x = u01×1280、y = v01×720 ∈ 画布域（required 合法域）；
 *   wPx = w×1280 ∈ (0,1280]（w≤0.5 ⇒ wPx≤640，天然在域内）。
 */
function finalizeBundle(
  geo: JitterRecord,
  seeds: readonly ItemSeed[],
): SceneBundle {
  const items: SceneItem[] = [];
  for (let i = 0; i < seeds.length; i++) {
    const s = seeds[i]!;
    if (s.bb) {
      items.push({
        id: `it_${i}`,
        assetId: 'asset_fuzz',
        renderMode: 'billboard',
        x: s.u01 * 1280,
        y: s.v01 * 720,
        wPx: s.w * 1280,
        zBias: s.z ?? undefined,
      });
      continue;
    }
    const faceId: FaceId = s.mt === 'wall' ? s.wallFace : s.mt === 'floor' ? 'C' : s.anyFace;
    const u = s.u01 * (1 - s.w);
    const v = s.v01 * (1 - s.h);
    items.push({
      id: `it_${i}`,
      assetId: 'asset_fuzz',
      mountType: s.mt,
      faceId,
      u,
      v,
      w: s.w,
      h: s.h,
      rotationDeg: s.rot ?? 0,
      zBias: s.z ?? undefined,
      tags: faceId !== 'C' && s.tag ? ['wall-mount-layer'] : undefined,
    });
  }
  return { geometry: jitterToGeometry(geo), items };
}

/** 杂物束 → Scene(makeScene 骨架 + 覆盖 geometry/items) */
function bundleToScene(b: SceneBundle): Scene {
  return makeScene({ id: 'sc_fuzz', geometry: b.geometry, items: [...b.items] });
}

/* ==================== 随机源 3:操作帧序列(拖拽/静止/Ctrl,§2.6) ==================== */

/** 操作种子:kind 由 r<7 判 drag(≈70% 拖拽帧);jump≈10% 大幅越界跳;指针游走 ±60px/帧 */
interface OpSeed {
  readonly kind: 'drag' | 'idle';
  readonly idx: number;        // 拖拽物品下标(运行时按 items.length 取模)
  readonly ctrl: boolean;
  readonly alt: boolean;
  readonly dx: number;
  readonly dy: number;
  readonly jump: boolean;
}

const arbOp: fc.Arbitrary<OpSeed> = fc
  .record({
    r: fc.integer({ min: 0, max: 9 }),
    idx: fc.nat(29),
    ctrl: fc.boolean(),
    alt: fc.boolean(),
    dx: fc.double({ min: -60, max: 60, noNaN: true }),
    dy: fc.double({ min: -60, max: 60, noNaN: true }),
    jr: fc.integer({ min: 0, max: 9 }),
  })
  .map((r) => ({
    kind: (r.r < 7 ? 'drag' : 'idle') as OpSeed['kind'],
    idx: r.idx,
    ctrl: r.ctrl,
    alt: r.alt,
    dx: r.dx,
    dy: r.dy,
    jump: r.jr === 0,
  }));

/** 帧序列 + 初始指针(画布内) */
interface OpSeq {
  readonly ops: readonly OpSeed[];
  readonly px0: number;
  readonly py0: number;
}

const arbOpSeq = (minLen: number, maxLen: number): fc.Arbitrary<OpSeq> =>
  fc.record({
    ops: fc.array(arbOp, { minLength: minLen, maxLength: maxLen }),
    px0: fc.double({ min: 0, max: CANVAS.width, noNaN: true }),
    py0: fc.double({ min: 0, max: CANVAS.height, noNaN: true }),
  });

/* ==================== 不变式断言(§2.6/§6,每步) ==================== */

/** §3.1 UV 四角(quad 契约角序) */
const UV_CORNERS: readonly Vec2[] = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];

/**
 * 不变式 1:contains + 全字段有限(§2.6"u,v∈[0,1]、无 NaN/Inf";§4.9"绝不放 NaN 进管线")。
 * 含义:u∈[−EPS,1−w+EPS]、v∈[−EPS,1−h+EPS](footprint 含入容差的区间包含,§4.3)。
 * 【自由贴纸模式 2026-11-05】billboard 分支：x∈[0,1280]、y∈[0,720]、wPx∈(0,1280]
 * （画布域,与 validateRequired 的 billboard 不变量同域）。
 */
function assertContainsAndFinite(s: Scene, where: string): void {
  for (const it of s.items) {
    if (it.renderMode === 'billboard') {
      const nums = [it.x, it.y, it.wPx];
      if (it.zBias !== undefined) nums.push(it.zBias);
      expect(nums.every(Number.isFinite), `${where}:物品 ${it.id} 数值字段含 NaN/Inf`).toBe(true);
      expect(it.x, `${where}:物品 ${it.id} x<0(${it.x})`).toBeGreaterThanOrEqual(0);
      expect(it.x, `${where}:物品 ${it.id} x>1280(${it.x})`).toBeLessThanOrEqual(1280);
      expect(it.y, `${where}:物品 ${it.id} y<0(${it.y})`).toBeGreaterThanOrEqual(0);
      expect(it.y, `${where}:物品 ${it.id} y>720(${it.y})`).toBeLessThanOrEqual(720);
      expect(it.wPx, `${where}:物品 ${it.id} wPx∉(0,1280]`).toBeGreaterThan(0);
      expect(it.wPx, `${where}:物品 ${it.id} wPx>1280`).toBeLessThanOrEqual(1280);
      continue;
    }
    const nums = [it.u, it.v, it.w, it.h, it.rotationDeg];
    if (it.zBias !== undefined) nums.push(it.zBias);
    expect(nums.every(Number.isFinite), `${where}:物品 ${it.id} 数值字段含 NaN/Inf`).toBe(true);
    expect(it.w, `${where}:物品 ${it.id} w∉(0,1]`).toBeGreaterThan(0);
    expect(it.h, `${where}:物品 ${it.id} h∉(0,1]`).toBeGreaterThan(0);
    expect(it.w, `${where}:物品 ${it.id} w>1`).toBeLessThanOrEqual(1 + EPS_UV);
    expect(it.h, `${where}:物品 ${it.id} h>1`).toBeLessThanOrEqual(1 + EPS_UV);
    expect(it.u, `${where}:物品 ${it.id} u<−EPS(${it.u})`).toBeGreaterThanOrEqual(-EPS_UV);
    expect(it.u, `${where}:物品 ${it.id} u>1−w+EPS(${it.u})`).toBeLessThanOrEqual(1 - it.w + EPS_UV);
    expect(it.v, `${where}:物品 ${it.id} v<−EPS(${it.v})`).toBeGreaterThanOrEqual(-EPS_UV);
    expect(it.v, `${where}:物品 ${it.id} v>1−h+EPS(${it.v})`).toBeLessThanOrEqual(1 - it.h + EPS_UV);
  }
  for (const name of Object.keys(s.geometry.points) as SevenPointName[]) {
    const p = s.geometry.points[name];
    expect(Number.isFinite(p.x) && Number.isFinite(p.y), `${where}:几何点 ${name} 非有限`).toBe(true);
  }
}

/** 不变式 3:绘制序全序且稳定(§2.6/§4.8)——RenderPacket.items 顺序即绘制序 */
function assertDrawOrderTotal(result: PipelineResult, faces: Record<FaceId, Face>, where: string): void {
  const ids = result.render.items.map((r) => r.itemId);
  expect(new Set(ids).size, `${where}:绘制序含重复 itemId`).toBe(ids.length);
  expect(ids.length, `${where}:渲染包未覆盖全部物品`).toBe(result.scene.items.length);
  const idSet = new Set(result.scene.items.map((i) => i.id));
  for (const id of ids) expect(idSet.has(id), `${where}:渲染包含未知物品 ${id}`).toBe(true);
  // 绘制序与 computeDrawOrder(§3.6 唯一层序函数,元组键 (layer,zBias,depthKey,insertIndex))一致
  expect(ids, `${where}:渲染包顺序 ≠ computeDrawOrder`).toEqual([...computeDrawOrder(result.scene, faces)]);
}

/**
 * 每帧全部不变式(P 用例核心;§2.6/§6):
 *  1 contains/有限(assertContainsAndFinite,含 RenderPacket 数值);
 *  2 validateRequired(result.scene)===[] 或(违例时)scene === lastValid.scene(回滚);
 *  3 绘制序全序且稳定(assertDrawOrderTotal);
 *  4 序列化往返:serializeScene→JSON→loadScene 深相等;
 *  附:lastValid.scene 自身必须 required 全绿(Snapshot 契约:"合法落位后的场景")。
 */
function assertFrameInvariants(
  result: PipelineResult,
  lastValidIn: Snapshot,
  faces: Record<FaceId, Face>,
  step: number,
): void {
  const where = `step=${step}`;
  assertContainsAndFinite(result.scene, where);
  for (const rp of result.render.items) {
    for (const c of rp.cornersScreen) {
      expect(Number.isFinite(c.x) && Number.isFinite(c.y), `${where}:投影角含 NaN/Inf(${rp.itemId})`).toBe(true);
    }
    expect(Number.isFinite(rp.depthKey), `${where}:depthKey 非有限(${rp.itemId})`).toBe(true);
  }
  const violations = validateRequired(result.scene, faces);
  if (violations.length > 0) {
    // 回滚语义(§2.4):违例时返回 scene 必须逐字段等于传入的 lastValid.scene
    expect(result.scene, `${where}:required 违例(${violations[0]?.message})但未回滚 lastValid`).toEqual(
      lastValidIn.scene,
    );
  }
  expect(validateRequired(result.lastValid.scene, faces), `${where}:lastValid 快照自身违例`).toEqual([]);
  assertDrawOrderTotal(result, faces, where);
  const doc = serializeScene(result.scene);
  const back = loadScene(JSON.parse(JSON.stringify(doc)));
  expect(back, `${where}:序列化往返不深相等`).toEqual(result.scene);
}

/* ==================== 管线 harness(B4 落地后由 P 用例调用) ==================== */

/** 管线统一选项:MVP 默认(snap 开;collision 已随刀2 精简删除) */
const PIPE_OPTS = { snapEnabled: true } as const;

/**
 * 执行整条帧序列并逐帧断言(assert=true)或静默收集(assert=false,供 P4 双跑对比)。
 * 指针游走:harness 内累加(±60px/帧;jump 帧 ×8 放大,故意冲出面外——§2.6 要求
 * "指针在画布内随机游走,部分越界");drag 帧的物品按 idx 对 items.length 取模。
 * 返回每帧 RenderPacket 的 JSON 文本(确定性比较用,含 frameId)。
 */
function runFrames(b: SceneBundle, o: OpSeq, assert: boolean): string[] {
  // 【精简 2026-11-05·刀4】snap 去状态化后 solveSnap 无跨帧状态（原每遍回放前的
  // resetSnapStateCache 调用已删）——回放确定性由纯函数性质直接保证。
  const faces = deriveFaces(b.geometry, 'perspective');
  const scene0 = bundleToScene(b);
  if (assert) {
    // 生成器自证(§4.9 构造性校验语义):初始场景必须 required 全绿——
    // 否则第 0 帧就会"回滚到不合法快照",回滚不变式无从建立
    expect(validateRequired(scene0, faces), '生成器产出非法初始场景').toEqual([]);
    assertContainsAndFinite(scene0, 'init');
  }
  // 输入场景与快照场景各自独立深拷贝:防 runPipeline 就地改写 ctx.scene 时
  // 污染 lastValid 造成"回滚=同引用恒等"的假通过
  let lastValid: Snapshot = { seq: 0, scene: structuredClone(scene0) };
  let cur: Scene = structuredClone(scene0);
  let px = o.px0;
  let py = o.py0;
  const renders: string[] = [];
  for (let step = 0; step < o.ops.length; step++) {
    const op = o.ops[step]!;
    let drag: PipelineContext['drag'] = null;
    if (op.kind === 'drag') {
      const target = cur.items[op.idx % cur.items.length]!;
      px += op.jump ? op.dx * 8 : op.dx;
      py += op.jump ? op.dy * 8 : op.dy;
      drag = {
        itemId: target.id,
        frame: { pointer: { x: px, y: py }, modifiers: { alt: op.alt, shift: false, ctrl: op.ctrl } },
      };
    }
    const result = runPipeline({ scene: cur, faces, drag, options: PIPE_OPTS }, lastValid);
    if (assert) assertFrameInvariants(result, lastValid, faces, step);
    renders.push(JSON.stringify(result.render));
    cur = result.scene;
    lastValid = result.lastValid;
    steps.pipeline++;
  }
  return renders;
}

/* ==================== F1:几何不变式(不依赖管线,§4.1 测试要点) ==================== */

describe('F1 几何 fuzz:deriveFaces + H/H⁻¹ 往返 + 命中(§4.1/§2.6)', () => {
  it(
    '随机合法 7 点:四角重投影 <1e-6px、内点 round-trip <1e-9、中心命中本面',
    () => {
      const arbInner = fc.record({
        u: fc.double({ min: 0.01, max: 0.99, noNaN: true }),
        v: fc.double({ min: 0.01, max: 0.99, noNaN: true }),
      });
      fc.assert(
        fc.property(arbSceneBundle(1, 1).map((b) => b.geometry), fc.array(arbInner, { minLength: 10, maxLength: 10 }), (g, pts) => {
          const faces = deriveFaces(g, 'perspective');
          for (const fid of ['A', 'B', 'C'] as const) {
            const f = faces[fid]!;
            // (a) quad 契约:单位方四角经 H 恰落 quad 四顶点(§3.2 对应序)
            for (let i = 0; i < 4; i++) {
              const s = applyH(f.h, UV_CORNERS[i]!.x, UV_CORNERS[i]!.y);
              const err = Math.hypot(s.x - f.quad[i]!.x, s.y - f.quad[i]!.y);
              expect(err, `面 ${fid} 角 ${i} 重投影误差 ${err}`).toBeLessThan(1e-6);
              steps.geometry++;
            }
            // (b) 内点 round-trip(§4.1 测试要点:H⁻¹(H(p))−p < 1e-9)
            for (const p of pts) {
              const s = applyH(f.h, p.u, p.v);
              const back = applyH(f.hInv, s.x, s.y);
              expect(Math.abs(back.x - p.u), `面 ${fid} round-trip.u`).toBeLessThan(1e-9);
              expect(Math.abs(back.y - p.v), `面 ${fid} round-trip.v`).toBeLessThan(1e-9);
              steps.geometry++;
            }
            // (c) 面中心命中本面(三面不重叠,中心点唯一归属)
            const c = applyH(f.h, 0.5, 0.5);
            expect(hitTestFace({ x: c.x, y: c.y }, faces), `面 ${fid} 中心命中`).toBe(fid);
            steps.geometry++;
          }
        }),
        { seed: 20261101, numRuns: 60 },
      );
    },
    120000,
  );
});

/* ==================== F2:clamp 不变式(不依赖管线,§4.3 测试要点) ==================== */

describe('F2 clamp fuzz:随机越界位姿钳后 contains 恒成立(§4.3)', () => {
  it(
    '随机 1200 次位姿(含大幅越界):钳后 footprint⊆面;分轴沿边滑动;有限输入不返回 null',
    () => {
      const face: Face = deriveFaces(makeGeometry(), 'perspective')['A']!;
      const arbPose = fc.record({
        w: fc.double({ min: 0.01, max: 0.99, noNaN: true }),
        h: fc.double({ min: 0.01, max: 0.99, noNaN: true }),
        u: fc.double({ min: -0.5, max: 1.5, noNaN: true }),
        v: fc.double({ min: -0.5, max: 1.5, noNaN: true }),
      });
      fc.assert(
        fc.property(arbPose, (p) => {
          const out = clampToFace(p, face);
          steps.clamp++;
          if (out === null) {
            // §4.3 契约:null 仅是"区间为空/防御输入"的拒绝信号;
            // 本用例 w,h≤0.99 且字段有限 → null 即缺陷
            expect(p.w > 1 - EPS_UV || p.h > 1 - EPS_UV, `有限输入被拒:${JSON.stringify(p)}`).toBe(true);
            return;
          }
          expect(out.u, `u 钳后越下界(${JSON.stringify(p)})`).toBeGreaterThanOrEqual(-EPS_UV);
          expect(out.u, `u 钳后越上界(${JSON.stringify(p)})`).toBeLessThanOrEqual(1 - p.w + EPS_UV);
          expect(out.v, `v 钳后越下界(${JSON.stringify(p)})`).toBeGreaterThanOrEqual(-EPS_UV);
          expect(out.v, `v 钳后越上界(${JSON.stringify(p)})`).toBeLessThanOrEqual(1 - p.h + EPS_UV);
          // 沿边滑动(§4.3 测试要点):仅一轴越界时另一轴分轴独立、原值保持
          if (p.u >= 0 && p.u <= 1 - p.w) expect(out.u, `u 原合法却被动(${JSON.stringify(p)})`).toBe(p.u);
          if (p.v >= 0 && p.v <= 1 - p.h) expect(out.v, `v 原合法却被动(${JSON.stringify(p)})`).toBe(p.v);
        }),
        { seed: 20261102, numRuns: 1200 },
      );
    },
    120000,
  );
});

/* ==================== F3:场景生成器自证 + 序列化往返(不依赖管线,§2.6/§3.4) ==================== */

describe('F3 场景生成器 fuzz:required 全绿 + 序列化往返(§2.6)', () => {
  it(
    '随机场景(1–30 物品+链):validateRequired===[] 且 serialize→JSON→load 深相等',
    () => {
      fc.assert(
        fc.property(arbSceneBundle(1, 30), (b) => {
          steps.scene++;
          const faces = deriveFaces(b.geometry, 'perspective');
          const scene = bundleToScene(b);
          expect(validateRequired(scene, faces), '生成器产出 required 违例').toEqual([]);
          assertContainsAndFinite(scene, 'F3');
          const doc = serializeScene(scene);
          const back = loadScene(JSON.parse(JSON.stringify(doc)));
          expect(back, '序列化往返不深相等').toEqual(scene);
        }),
        { seed: 20261103, numRuns: 60 },
      );
    },
    120000,
  );
});

/* ==================== F4:深度排序确定性与层序(不依赖管线,§4.8) ==================== */

describe('F4 深度排序 fuzz:全序/稳定/层间隙(§4.8)', () => {
  it(
    '随机场景:重复排序一致、无重复且全覆盖、排序键元组 (layer,zBias,depthKey,insertIndex) 非降',
    () => {
      fc.assert(
        fc.property(arbSceneBundle(1, 30), (b) => {
          steps.scene++;
          const faces = deriveFaces(b.geometry, 'perspective');
          const scene = bundleToScene(b);
          const o1 = computeDrawOrder(scene, faces);
          const o2 = computeDrawOrder(scene, faces);
          expect(o1, '同输入两次排序不一致').toEqual(o2); // 稳定(§2.6 确定性)
          expect(new Set(o1).size, '绘制序重复').toBe(o1.length); // 全序
          expect(o1.length, '绘制序未覆盖全部物品').toBe(scene.items.length);
          // 元组序非降(§4.8 排序键;depthKey 单独非降不成立——zBias 整数档优先)
          // 【自由贴纸模式】billboard：layer 恒 1、depthKey=2+y/720（不查 faces）
          const byId = new Map(scene.items.map((it) => [it.id, it]));
          const key = (id: string) => {
            const it = byId.get(id)!;
            const f = it.renderMode === 'billboard' ? faces.C : faces[it.faceId]!;
            return {
              layer: it.renderMode === 'billboard' ? 1 : (f.faceDepth >= 2 ? 1 : 0),
              zBias: Math.max(-64, Math.min(64, it.zBias ?? 0)),
              depthKey: computeDepthKey(it, f),
              insertIndex: scene.items.findIndex((x) => x.id === id),
            };
          };
          for (let i = 1; i < o1.length; i++) {
            const a = key(o1[i - 1]!);
            const c = key(o1[i]!);
            const le =
              a.layer < c.layer ||
              (a.layer === c.layer && a.zBias < c.zBias) ||
              (a.layer === c.layer && a.zBias === c.zBias && a.depthKey <= c.depthKey + 1e-9);
            expect(le, `相邻序违反元组键:${JSON.stringify(a)} → ${JSON.stringify(c)}`).toBe(true);
          }
        }),
        { seed: 20261104, numRuns: 60 },
      );
    },
    120000,
  );
});

/* ==================== P1–P5:管线 fuzz(B4 stub 时整体 skip,blocked-by-B4) ==================== */

describe('P 管线 fuzz:runPipeline 全不变式(§2.4/§2.6/§6)', () => {
  itPipeline(
    'P1 小场景(1–5 物品)× 40–110 帧:五类不变式每步成立',
    () => {
      fc.assert(
        fc.property(arbSceneBundle(1, 5), arbOpSeq(40, 110), (b, o) => {
          runFrames(b, o, true);
        }),
        { seed: 20261105, numRuns: 45 },
      );
    },
    300000,
  );

  itPipeline(
    'P2 中场景(6–15 物品)× 30–90 帧',
    () => {
      fc.assert(
        fc.property(arbSceneBundle(6, 15), arbOpSeq(30, 90), (b, o) => {
          runFrames(b, o, true);
        }),
        { seed: 20261106, numRuns: 32 },
      );
    },
    300000,
  );

  itPipeline(
    'P3 大场景(16–30 物品)× 25–65 帧',
    () => {
      fc.assert(
        fc.property(arbSceneBundle(16, 30), arbOpSeq(25, 65), (b, o) => {
          runFrames(b, o, true);
        }),
        { seed: 20261107, numRuns: 28 },
      );
    },
    300000,
  );

  itPipeline(
    'P4 确定性:同 seed 两次整序列,RenderPacket 逐位一致(含 frameId,§2.6)',
    () => {
      fc.assert(
        fc.property(arbSceneBundle(3, 10), arbOpSeq(40, 40), (b, o) => {
          const r1 = runFrames(b, o, true); // 第一遍带全部不变式断言
          const r2 = runFrames(b, o, false); // 第二遍静默收集
          expect(r1, '两次整序列 RenderPacket 不逐位一致').toEqual(r2);
        }),
        // endOnFailure: 收缩护栏——长渲染数组上的 toEqual 失败若放任收缩，
        // 嵌套生成器（场景×40 步操作）指数展开会打爆 tinypool worker
        // （本测试历史上因此"挂死"）。counterexample 已含 seed 足以定位回归。
        { seed: 20261108, numRuns: 20, endOnFailure: true },
      );
    },
    300000,
  );

  itPipeline(
    'P5 性能 smoke:100 物品 × 100 拖拽帧,总耗时与单帧 P50/P95(对照 §2.5 预算 0.8ms,非硬门槛)',
    () => {
      // 固定 seed 的确定性 PRNG(mulberry32):性能场景构造与指针路径完全可复现(§2.6)
      const rnd = mulberry32(20261109);
      const geometry = makeGeometry();
      const faces = deriveFaces(geometry, 'perspective');
      // 100 物品:A/B 各 30(wall/any 交替,墙面半数带 wall-mount-layer,1/6 带 zBias)
      // + C 40。【精简 2026-11-05·盛放拆除】原"前 10 宿主挂 10 个单层 placement 子物"
      // 段已删——本用例 rnd 流自洽（场景构造与指针路径同流，可复现性不受影响）。
      const items: SceneItem[] = [];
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
      const scene0 = makeScene({ id: 'sc_perf', geometry, items });
      expect(validateRequired(scene0, faces), '性能场景构造非法').toEqual([]);

      /* [C1 性能专项·JIT 预热遍] 同指针路径先跑一遍不计时：V8 首遍以解释/低优化
       * 层执行（冷帧耗 3-5 倍于热态），P5 的前 ~20 帧冷帧会把 P95 整体抬进预算外
       * （优化前实测 P95=1.80ms 的主要成分即首帧冷启动 + GC，node 热态同路径仅
       * ~0.3ms，见 tests/perf/bench.ts）。§2.5 预算语义是"交互稳态单帧"，冷启动
       * 属于应用启动成本、不是拖拽帧稳态——预热后再测才与预算同口径。
       * 预热指针增量 = 先于正式遍从同一 rnd 流预取 200 个数（100 帧 × dx/dy），
       * 正式遍改为消费预取数组——rnd 流总消耗与历史版本逐位一致（场景构造段
       * 未动，帧段同样 200 次），指针路径逐位不变。 */
      const warmDeltas: Array<{ dx: number; dy: number }> = [];
      for (let f = 0; f < 100; f++) {
        warmDeltas.push({ dx: (rnd() * 2 - 1) * 120, dy: (rnd() * 2 - 1) * 90 });
      }
      {
        let warmLv: Snapshot = { seq: 0, scene: structuredClone(scene0) };
        let warmCur: Scene = structuredClone(scene0);
        let wpx = 640;
        let wpy = 500;
        for (let f = 0; f < 100; f++) {
          const target = items[(f * 7) % items.length]!;
          const d = warmDeltas[f]!;
          wpx += d.dx;
          wpy += d.dy;
          const r = runPipeline(
            {
              scene: warmCur, faces,
              drag: { itemId: target.id, frame: { pointer: { x: wpx, y: wpy }, modifiers: { alt: false, shift: false, ctrl: f % 9 === 0 } } },
              options: PIPE_OPTS,
            },
            warmLv,
          );
          warmCur = r.scene;
          warmLv = r.lastValid;
        }
      }

      let lastValid: Snapshot = { seq: 0, scene: structuredClone(scene0) };
      let cur: Scene = structuredClone(scene0);
      let px = 640;
      let py = 500;
      const times: number[] = [];
      for (let f = 0; f < 100; f++) {
        const target = items[(f * 7) % items.length]!; // 轮换拖拽不同物品(含子物/挂画)
        const d = warmDeltas[f]!; // 预取的指针增量(见上：与历史 rnd 逐位一致的路径)
        px += d.dx;
        py += d.dy;
        const t0 = performance.now();
        const result = runPipeline(
          {
            scene: cur, faces,
            drag: { itemId: target.id, frame: { pointer: { x: px, y: py }, modifiers: { alt: false, shift: false, ctrl: f % 9 === 0 } } },
            options: PIPE_OPTS,
          },
          lastValid,
        );
        times.push(performance.now() - t0);
        cur = result.scene;
        lastValid = result.lastValid;
        steps.pipeline++;
      }
      const sorted = [...times].sort((a, b) => a - b);
      const p50 = sorted[Math.floor(sorted.length * 0.5)]!;
      const p95 = sorted[Math.floor(sorted.length * 0.95)]!;
      const total = times.reduce((a, b) => a + b, 0);
      // §2.6 步数计入;实测值打印供交付报告引用(§6 性能对照,不做硬门槛)
      console.info(
        `[perf smoke] 100 物品×100 拖拽帧:total=${total.toFixed(2)}ms P50=${p50.toFixed(3)}ms P95=${p95.toFixed(3)}ms(§2.5 预算 P95≤0.8ms)`,
      );
      // 防雪崩回归下限(远宽于 §2.5 预算,仅为捕获数量级劣化;正式门槛待 V2 性能门禁)
      expect(p95, '单帧 P95 超过防雪崩上限 50ms').toBeLessThan(50);
    },
    300000,
  );
});

/** mulberry32:32 位确定性 PRNG(为什么自实现而非 fc.sample:性能场景需要流式
 *  逐帧取随机数(指针路径/物品轮换),fc 的生成器按"整条序列"产出,流式注入更自然;
 *  mulberry32 足够均匀且实现极小、零依赖) */
function mulberry32(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
