/**
 * golden 基线测试 —— docs/07 §2.6(测试架构:golden fixtures 与浮点容差比较)、
 * §6(MVP 档 golden 门槛:≥12 场景,本文件先交付 7 个不依赖管线的几何/序列化基线,
 * 第 8 个"固定拖拽脚本回放"场景由 B4 的 runPipeline 落地后自动启用,见文末 B4_READY)。
 * owner: B5(属性测试/golden 基线/回放)
 *
 * ---------------------------------------------------------------------------
 * 基线再生成机制(UPDATE_GOLDEN=1):
 *   - Git Bash / Linux / macOS: UPDATE_GOLDEN=1 npx vitest run tests/golden
 *   - Windows cmd:              set UPDATE_GOLDEN=1 && npx vitest run tests/golden
 *   - Windows PowerShell:        $env:UPDATE_GOLDEN='1'; npx vitest run tests/golden
 *   重生成后请 diff 审查 fixtures/golden/*.json——基线变更=引擎输出契约变更,
 *   必须能说出"为什么变了"(实现修正/契约变更),禁止盲目重生成消红(§2.6)。
 *   正常模式(不设环境变量)逐场景与基线对比,任何数值漂移都会失败。
 *
 * 浮点容差政策(§2.6"浮点按 §3.5 容差比较",任务约定):
 *   坐标/H 矩阵元素/深度键统一四舍五入到 1e-9(round9)后再深比较——
 *   UV 域幅值 ~1,绝对容差 1e-9 即相对容差(§3.5"UV 域已归一化");
 *   屏幕系 1e-9 px 远小于亚像素噪声下限 0.5px(§4.9 EPS 政策表),同机运行
 *   本可逐位一致,round9 只为免疫跨平台/JS 引擎的最后几位 ulp 差异。
 *
 * 回放(范围 C,§2.6"操作脚本"最小实现):
 *   拖拽脚本(指针序列)存 fixtures/golden/drag-frames.ops.json,由本文件内嵌
 *   字面量在 UPDATE_GOLDEN=1 时写出;正常模式从文件读取并逐帧 runPipeline 回放,
 *   产出 RenderPacket 序列与 drag-frames.json 基线对比。取舍说明:docs/07 §2.3
 *   设想的独立 apps/cli 回放宿主尚不存在,把"ops fixture + 逐帧执行 + golden 比对"
 *   内联在测试中已完整覆盖 §2.6 的回放语义(输入序列可复现、输出可比对),
 *   且零额外宿主代码;待 apps/cli 落地后该逻辑可原样搬迁(报告已注明)。
 * ---------------------------------------------------------------------------
 */
import { describe, it, expect } from 'vitest';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { CANVAS, makeGeometry, makeItem, makeScene, SEVEN_POINTS } from '../fixtures/scene7';
import { deriveFaces, hitTestFace, hitTestFaceStable } from '../../../src/editor/constraints/geometry/faces';
import { applyH } from '../../../src/editor/constraints/geometry/homography';
import { perspectiveScale } from '../../../src/editor/constraints/geometry/scale';
import { clampToFace } from '../../../src/editor/constraints/constraints/clamp';
import { computeDepthKey, computeDrawOrder } from '../../../src/editor/constraints/depth/depth';
import { serializeScene } from '../../../src/editor/constraints/serialize/scene';
import { runPipeline } from '../../../src/editor/constraints/pipeline/run';
import type {
  AnchorClamp,
  DecalItem,
  Face,
  FaceId,
  Scene,
  SceneItem,
  Vec2,
} from '../../../src/editor/constraints/types';

/* ==================== 基线目录 / UPDATE_GOLDEN 开关 ==================== */

// 2026-11-08 迁移：引擎 vendored 于 web/src/editor/constraints（原包根的 src/ 与
// fixtures/ 在新布局分居两处，锚点拆成两个常量）
const HERE = dirname(fileURLToPath(import.meta.url));
const ENGINE_ROOT = join(HERE, '..', '..', '..', 'src', 'editor', 'constraints');
const GOLDEN_DIR = join(HERE, '..', 'fixtures', 'golden');
const UPDATE = process.env['UPDATE_GOLDEN'] === '1';

/**
 * B4 并行依赖探测:src/pipeline/run.ts 仍是 stub(含 TODO(B4))时,
 * 依赖 runPipeline 的回放场景自动 it.skip——不影响其余 7 个几何/序列化基线。
 * 探测方式与任务书一致(grep TODO(B4));一旦 B4 落地,本文件无需改动即自动启用。
 */
const B4_READY = !readFileSync(join(ENGINE_ROOT, 'pipeline', 'run.ts'), 'utf8').includes('TODO(B4)');
// it.skip 的链式类型与 it 本体不同名,取两者联合(仅用到 (name, fn, timeout) 签名)
type ItLike = typeof it | typeof it.skip;
const itPipeline: ItLike = B4_READY ? it : it.skip;

/* ==================== 数值容差工具(§2.6/§3.5) ==================== */

/** 单值四舍五入到 1e-9;同时把 −0 归一为 +0(toEqual 区分 ±0,基线写盘后 JSON 亦无 −0) */
function round9(x: number): number {
  const r = Math.round(x * 1e9) / 1e9;
  return r === 0 ? 0 : r;
}

/**
 * 深度递归 round9:对象键排序后重建(写盘与比较共用一条规范化路径,键序差异免疫)。
 * 非有限数(NaN/±Infinity)规范化为字符串标记 "<NaN>"/"<Infinity>"——为什么:
 * JSON.stringify 会把 NaN/Infinity 写成 null,基线读回后 null ≠ actual 的 NaN,
 * "拒绝式防御输入"类快照(NaN pose 期望 clampToFace 返回 null)会假失败;
 * 两侧(actual/重读的 baseline)都过本函数,标记幂等且 JSON 安全。
 */
function deepRound9(v: unknown): unknown {
  if (typeof v === 'number') {
    return Number.isFinite(v) ? round9(v) : `<${String(v)}>`;
  }
  if (Array.isArray(v)) return v.map(deepRound9);
  if (v !== null && typeof v === 'object') {
    const o: Record<string, unknown> = {};
    for (const k of Object.keys(v as Record<string, unknown>).sort()) {
      o[k] = deepRound9((v as Record<string, unknown>)[k]);
    }
    return o;
  }
  return v;
}

/* ==================== golden 框架 ==================== */

/**
 * 单个 golden 场景:build() 纯函数地由确定性输入构造 {input, expect};
 * UPDATE 模式写盘 fixtures/golden/<file>,正常模式读取并对比(round9 容差)。
 * 为什么 build 是函数而非前置常量:保证 UPDATE 与对比两条路径执行同一构造代码,
 * 杜绝"生成基线与被测计算走不同分支"的自证偏差。
 */
function goldenCase(
  name: string,
  file: string,
  build: () => { input: unknown; expect: unknown },
  itImpl: ItLike = it,
): void {
  itImpl(
    `golden:${name}(${file})`,
    () => {
      const built = build();
      const actual = { name, input: deepRound9(built.input), expect: deepRound9(built.expect) };
      const fp = join(GOLDEN_DIR, file);
      if (UPDATE) {
        // 再生成模式:写盘即通过(用法见文件头注释;git diff 审查后再提交)
        mkdirSync(GOLDEN_DIR, { recursive: true });
        writeFileSync(fp, `${JSON.stringify(actual, null, 2)}\n`, 'utf8');
        expect(existsSync(fp)).toBe(true);
        return;
      }
      expect(
        existsSync(fp),
        `基线文件缺失 ${file}:请先 UPDATE_GOLDEN=1 npx vitest run tests/golden 生成(用法见 golden.test.ts 文件头)`,
      ).toBe(true);
      const baseline = deepRound9(JSON.parse(readFileSync(fp, 'utf8')) as unknown);
      expect(actual).toEqual(baseline);
    },
    30000, // 拖拽回放场景含 10 帧 runPipeline;留裕量防慢机抖动
  );
}

/* ==================== 场景公共工具 ==================== */

/** UV 四角(§3.1 quad 契约角序 (0,0)(1,0)(1,1)(0,1))——物品 footprint 的四角 */
const UV_CORNERS: readonly Vec2[] = [
  { x: 0, y: 0 },
  { x: 1, y: 0 },
  { x: 1, y: 1 },
  { x: 0, y: 1 },
];

/** 物品四角投影到屏幕(§2.4 阶段⑧ uvToScreen;实现经 applyH(f.h,·),见报告契约问题 1) */
function projectItemCorners(f: Face, it: Pick<DecalItem, 'u' | 'v' | 'w' | 'h'>): Vec2[] {
  return UV_CORNERS.map((c) => {
    const s = applyH(f.h, it.u + c.x * it.w, it.v + c.y * it.h);
    return { x: s.x, y: s.y };
  });
}

describe('golden 基线(§2.6/§6 MVP 档)', () => {
  /* ------------------------------------------------------------------ *
   * 场景 1:SEVEN_POINTS 空场景 deriveFaces 三面快照(quad + H/H⁻¹ + faceDepth)
   * 为什么:锁住 7 点→三面的派生契约(§3.2 归属表/§4.1 DLT)——A/B/C 的
   * quad 顶点序、深度基数(墙 0 / 地面 2)与单应矩阵的任何变化都是引擎级变更。
   * ------------------------------------------------------------------ */
  goldenCase('deriveFaces 三面(透视)', 'faces-derive-perspective.json', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    const snap = (f: Face): unknown => ({
      id: f.id,
      kind: f.kind,
      faceDepth: f.faceDepth,
      quadVersion: f.quadVersion,
      quad: f.quad,
      h: f.h,
      hInv: f.hInv,
    });
    return {
      input: { mode: 'perspective', points: SEVEN_POINTS },
      expect: { A: snap(faces['A']!), B: snap(faces['B']!), C: snap(faces['C']!) },
    };
  });

  /* ------------------------------------------------------------------ *
   * 场景 2:左墙挂画典型位姿投影四角 + 局部比例尺(§2.4 阶段⑧/§4.2)
   * 挂画取挂画高度带(§4.3,OQ-4 默认 vMin 0.12/vMax 0.78)内的典型位姿;
   * 另附 C 面家具一份——菱形面(无平行对边,§3.2)的透视形变最显著,
   * 是"真单应而非双线性"(ADR-2)回归的最敏感探针。
   * ------------------------------------------------------------------ */
  goldenCase('左墙挂画投影 + C 面家具投影', 'wall-painting-projection.json', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    const painting = { faceId: 'A' as const, u: 0.25, v: 0.55, w: 0.3, h: 0.2 };
    const cabinet = { faceId: 'C' as const, u: 0.35, v: 0.5, w: 0.2, h: 0.15 };
    const scalePainting = perspectiveScale(faces['A']!, painting.u + painting.w / 2, painting.v + painting.h / 2);
    const scaleCabinet = perspectiveScale(faces['C']!, cabinet.u + cabinet.w / 2, cabinet.v + cabinet.h / 2);
    return {
      input: { painting, cabinet, note: 'painting 带 wall-mount-layer 深度 ε;cabinet 地面菱形透视' },
      expect: {
        paintingCorners: projectItemCorners(faces['A']!, painting),
        paintingDepthWithEps: computeDepthKey(
          makeItem({ faceId: 'A', u: painting.u, v: painting.v, w: painting.w, h: painting.h, tags: ['wall-mount-layer'] }),
          faces['A']!,
        ),
        paintingDepthBare: computeDepthKey(
          makeItem({ faceId: 'A', u: painting.u, v: painting.v, w: painting.w, h: painting.h }),
          faces['A']!,
        ),
        paintingScale: scalePainting,
        cabinetCorners: projectItemCorners(faces['C']!, cabinet),
        cabinetScale: scaleCabinet,
      },
    };
  });

  /* ------------------------------------------------------------------ *
   * 场景 3:深度序列快照(§4.8/§6 验收"墙→挂画→地面物(面内远→近)")
   * 覆盖 §4.8 测试要点:"落地柜贴 A 墙 + 挂画挂 A 墙下部 → indexOf(cabinet)>
   * indexOf(painting)(柜更近、后绘制)";地面三件不同 v 验证等 u+v 深度键
   * (v 大=深处=先画)。depthKey 一并入基线,层序与键值双锁定。
   * ------------------------------------------------------------------ */
  goldenCase('深度排序序列(墙→挂画→地面)', 'floor-depth-order.json', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    const items: DecalItem[] = [
      makeItem({ id: 'painting', faceId: 'A', u: 0.2, v: 0.3, w: 0.25, h: 0.18, mountType: 'wall', tags: ['wall-mount-layer'] }),
      makeItem({ id: 'cabinet', faceId: 'A', u: 0.05, v: 0.0, w: 0.3, h: 0.85, mountType: 'any' }),
      makeItem({ id: 'f_far', faceId: 'C', u: 0.35, v: 0.75, w: 0.15, h: 0.1 }),
      makeItem({ id: 'f_mid', faceId: 'C', u: 0.5, v: 0.45, w: 0.15, h: 0.1 }),
      makeItem({ id: 'f_near', faceId: 'C', u: 0.2, v: 0.15, w: 0.15, h: 0.1 }),
    ];
    const scene = makeScene({ items });
    const drawOrder = computeDrawOrder(scene, faces);
    return {
      input: { items: items.map((x) => ({ id: x.id, faceId: x.faceId, u: x.u, v: x.v, w: x.w, h: x.h, tags: x.tags })) },
      expect: {
        drawOrder,
        depthKeys: Object.fromEntries(items.map((x) => [x.id, computeDepthKey(x, faces[x.faceId]!)])),
        // §4.8 测试要点的直接断言:柜更近(后绘制)→ 下标更大
        cabinetAfterPainting: drawOrder.indexOf('cabinet') > drawOrder.indexOf('painting'),
        groundSortedFarToNear:
          drawOrder.indexOf('f_far') < drawOrder.indexOf('f_mid') && drawOrder.indexOf('f_mid') < drawOrder.indexOf('f_near'),
      },
    };
  });

  /* ------------------------------------------------------------------ *
   * 【精简 2026-11-05·盛放拆除】原场景 4"盛放链传播(桌动杯随)"goldenCase 与
   * placement-propagate.json 基线已随盛放机制整体删除——propagate 恒等（恒空
   * 更新表），"桌动杯随"语义不复存在；恒空图/恒等传播契约由 relations.test.ts
   * 用例守护。
   * ------------------------------------------------------------------ */

  /* ------------------------------------------------------------------ *
   * 场景 5:满场景(20 物品三面混合)serializeScene JSON(§3.4/§5.8)
   * 覆盖:三面混合挂载、wall-mount-layer 标签、zBias、recycleBin 历史条目——
   * 序列化格式的全字段快照(§6 验收"screen 四边形与 golden 快照逐点一致"的文档面)。
   * ------------------------------------------------------------------ */
  goldenCase('20 物品满场景序列化', 'scene-serialize-full.json', () => {
    const scene = makeFullScene20();
    const doc = serializeScene(scene);
    return {
      input: { sceneId: scene.id, itemCount: scene.items.length, note: '构造细节见 golden.test.ts makeFullScene20' },
      expect: doc,
    };
  });

  /* ------------------------------------------------------------------ *
   * 场景 6:clampToFace 边界行为快照(§4.3:区间钳制/沿边滑动/半平面/拒绝)
   * 覆盖 §4.3 测试要点:"目标仅 u 越界时 |v′−v|<EPS(沿边滑动)";
   * 双轴越界滑向角点;半平面把合法区间的位姿推入;超尺寸/NaN 防御拒绝(null)。
   * ------------------------------------------------------------------ */
  goldenCase('钳制边界行为(沿边滑动/半平面/拒绝)', 'clamp-edge-slide.json', () => {
    const face = deriveFaces(makeGeometry(), 'perspective')['A']!;
    const halfPlane: AnchorClamp = { anchor: 'll', n: { x: 0, y: 1 }, c: -0.05, level: 'required' };
    interface ClampCase { name: string; pose: { u: number; v: number; w: number; h: number }; extra?: AnchorClamp[] }
    const cases: ClampCase[] = [
      { name: '仅 u 下越界(负)', pose: { u: -0.3, v: 0.4, w: 0.2, h: 0.2 } },
      { name: '仅 u 上越界', pose: { u: 0.95, v: 0.4, w: 0.2, h: 0.2 } },
      { name: '仅 v 下越界', pose: { u: 0.3, v: -0.5, w: 0.2, h: 0.2 } },
      { name: '仅 v 上越界', pose: { u: 0.3, v: 0.9, w: 0.2, h: 0.2 } },
      { name: '双轴越界(滑向角点)', pose: { u: -0.2, v: -0.1, w: 0.2, h: 0.2 } },
      { name: '贴边位姿(不动)', pose: { u: 0.8, v: 0.0, w: 0.2, h: 0.2 } },
      { name: '半平面 v≥0.05:区间合法但线越', pose: { u: 0.2, v: 0.0, w: 0.2, h: 0.2 }, extra: [halfPlane] },
      { name: '半平面 v≥0.05:已满足', pose: { u: 0.2, v: 0.3, w: 0.2, h: 0.2 }, extra: [halfPlane] },
      { name: '半平面+区间联合', pose: { u: -0.4, v: -0.2, w: 0.2, h: 0.2 }, extra: [halfPlane] },
      { name: '超尺寸(w>1)拒绝', pose: { u: 0.2, v: 0.2, w: 1.2, h: 0.2 } },
      { name: '非正尺寸拒绝', pose: { u: 0.2, v: 0.2, w: 0, h: 0.2 } },
      { name: 'NaN 防御拒绝', pose: { u: Number.NaN, v: 0.2, w: 0.2, h: 0.2 } },
    ];
    return {
      input: { faceId: face.id, cases },
      expect: {
        results: cases.map((c) => {
          const out = clampToFace(c.pose, face, c.extra);
          return {
            name: c.name,
            out,
            // §4.3 要点:仅 u 越界时 v 必须分轴保持(沿边滑动)——与 out 一同入基线
            vUnchangedWhenOnlyUOver: c.pose.v >= 0 && c.pose.v <= 1 - c.pose.h && !c.extra
              ? (out?.v ?? -1) === c.pose.v
              : null,
          };
        }),
      },
    };
  });

  /* ------------------------------------------------------------------ *
   * 场景 7:hitTestFace 命中快照(§4.1:三面内部/共享交线/面外/消失线镜像侧)
   * 三面共享点 pInnerBottom 与两条墙地交线中点是多面候选竞争点——锁定
   * "重投影误差最小 + FACE_ORDER 平局裁决"的确定性输出(§4.1 确定性 tie-break);
   * 末尾附 hitTestFaceStable 滞回两例(§4.9 enter 0.5px/exit 2px)。
   * ------------------------------------------------------------------ */
  goldenCase('面命中与滞回', 'hit-test-faces.json', () => {
    const faces = deriveFaces(makeGeometry(), 'perspective');
    const uvPoint = (fid: FaceId, u: number, v: number): Vec2 => {
      const s = applyH(faces[fid]!.h, u, v);
      return { x: s.x, y: s.y };
    };
    const mid = (a: Vec2, b: Vec2): Vec2 => ({ x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 });
    const probes: Array<{ name: string; p: Vec2 }> = [
      { name: 'A 内点', p: uvPoint('A', 0.25, 0.5) },
      { name: 'B 内点', p: uvPoint('B', 0.75, 0.5) },
      { name: 'C 内点', p: uvPoint('C', 0.5, 0.5) },
      { name: '三面公共内角 pInnerBottom', p: SEVEN_POINTS.pInnerBottom },
      { name: 'A/C 交线中点', p: mid(SEVEN_POINTS.pOuterLeftBottom, SEVEN_POINTS.pInnerBottom) },
      { name: 'B/C 交线中点', p: mid(SEVEN_POINTS.pInnerBottom, SEVEN_POINTS.pOuterRightBottom) },
      { name: '画布外左上', p: { x: -50, y: -50 } },
      { name: '画布外右下', p: { x: CANVAS.width + 70, y: CANVAS.height + 80 } },
      // 内竖边上方(x=640,y∈(60,260)):A/B 共享内竖边上的点,两候选重投影误差同量级
      // ——锁定 FACE_ORDER 平局裁决(A 先遍历者胜,§4.1 确定性 tie-break);
      // 该点同时在 C 面消失线(y≈149,见 faces.ts faceWSign 注释)另一侧,
      // C 的镜像候选必须被 w 同号判据排除,故结果不含 C。
      { name: '内竖边上方点(A/B 平局裁决)', p: { x: 640, y: 120 } },
    ];
    return {
      input: { probes: probes.map((x) => x.p) },
      expect: {
        hits: probes.map((x) => hitTestFace(x.p, faces)),
        // 滞回(§4.9):交线点在 C 的 2px exit 缓冲带内 → 保持 lastFace='C';
        // 同点从 null 进入 → 须深入 ≥0.5px,边界上 → 维持 null
        stable_keepC: hitTestFaceStable(probes[4]!.p, faces, 'C'),
        stable_enterFromNull: hitTestFaceStable(probes[4]!.p, faces, null),
        stable_switchFromOtherFace: hitTestFaceStable(uvPoint('A', 0.4, 0.6), faces, 'B'),
      },
    };
  });

  /* ------------------------------------------------------------------ *
   * 场景 8(依赖 B4):固定拖拽脚本 10 帧 RenderPacket 序列 = 回放(范围 C/§2.6)
   * ops 文件(drag-frames.ops.json)在 UPDATE 模式由内嵌字面量写出——指针序列
   * 是"录制"的输入数据,不是引擎输出,故不参与 round9 对比,只作为只读输入;
   * 基线(drag-frames.json)锁定逐帧 RenderPacket(frameId/items 层序/投影四角/
   * depthKey/highlights),即 §6 验收"G/W/T 屏幕四边形与 golden 快照逐点一致"。
   * B4 未落地(stub)时 itPipeline=it.skip,集成者补跑(任务书 blocked-by-B4 约定)。
   *
   * 【G4-P1-1 基线再生成（2026-11-04）】本基线随邻近门修复重生成了 drag-frames.json:
   * 旧基线里帧 0/1 把杯子吸到了 plant 的远端锚点(另一轴屏距 224~315px)、帧 4/5
   * 吸到了远端静态点(B:0#mid 115px / A:0#p1 233~291px)——正是"静态点全屏吸引带"
   * 缺陷的产物。修复后这些假吸附消失(guides/highlights 相应清空),杯子位姿在
   * 帧 0/1/4 分别回正 2.31/2.35/5.86px。其余帧逐位不变。
   * ------------------------------------------------------------------ */
  const OPS_FILE = 'drag-frames.ops.json';
  const REPLAY_OPS = {
    name: 'drag-frames',
    description: '固定拖拽脚本:拖动桌上的杯沿画布折线 9 帧(含 1 帧 Ctrl 禁 snap)+ 1 帧静止',
    dragItemId: 'cup',
    scene: makeReplayScene(),
    frames: [
      { pointer: { x: 700, y: 560 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 730, y: 530 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 770, y: 495 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 815, y: 450 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 860, y: 410 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 640, y: 520 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 560, y: 560 }, modifiers: { alt: false, shift: false, ctrl: true } },
      { pointer: { x: 500, y: 590 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { pointer: { x: 430, y: 610 }, modifiers: { alt: false, shift: false, ctrl: false } },
      { idle: true },
    ],
  } as const;

  goldenCase(
    '拖拽脚本回放 10 帧 RenderPacket',
    'drag-frames.json',
    () => {
      // 回放执行(§2.6 fixture 回放):逐帧 runPipeline,lastValid 链式滚动
      const ops = readReplayOps();
      const faces = deriveFaces(ops.scene.geometry, ops.scene.projectionMode);
      let lastValid = { seq: 0, scene: structuredClone(ops.scene) as Scene };
      let cur: Scene = lastValid.scene;
      const packets: unknown[] = [];
      for (const frame of ops.frames) {
        const drag =
          'idle' in frame
            ? null
            : { itemId: ops.dragItemId, frame: { pointer: frame.pointer, modifiers: frame.modifiers } };
        const result = runPipeline(
          { scene: cur, faces, drag, options: { snapEnabled: true } },
          lastValid,
        );
        packets.push(result.render);
        cur = result.scene;
        lastValid = result.lastValid;
      }
      return {
        input: { opsFile: OPS_FILE, frames: ops.frames.length, dragItemId: ops.dragItemId },
        expect: { frames: packets },
      };
    },
    itPipeline,
  );

  /** 读取回放 ops(UPDATE 模式下先落盘内嵌字面量,保证"测试读取文件执行"的回放语义) */
  function readReplayOps(): typeof REPLAY_OPS {
    const fp = join(GOLDEN_DIR, OPS_FILE);
    if (UPDATE) {
      mkdirSync(GOLDEN_DIR, { recursive: true });
      // as const 字面量 → 写盘(指针序列是录制输入,round9 不改变其整数值)
      writeFileSync(fp, `${JSON.stringify(deepRound9(REPLAY_OPS), null, 2)}\n`, 'utf8');
      return REPLAY_OPS;
    }
    expect(
      existsSync(fp),
      `回放脚本缺失 ${OPS_FILE}:请先 UPDATE_GOLDEN=1 npx vitest run tests/golden 生成`,
    ).toBe(true);
    return JSON.parse(readFileSync(fp, 'utf8')) as typeof REPLAY_OPS;
  }
});

/* ==================== 场景 5/回放用的确定性场景构造 ==================== */

/**
 * 20 物品三面混合满场景(显式字面量构造——代码即规格,不依赖任何随机源):
 * A 7 件(3 挂画带 wall-mount-layer、含 zBias ±1)、B 5 件、C 8 件
 * (sofa/rug 两件 floor 白名单、1 条回收站历史)。全部位姿经手工校验满足
 * u∈[0,1−w]、v∈[0,1−h]、mountType-面白名单(§4.3),即 validateRequired 全绿。
 * 【精简 2026-11-05·刀3】rug—sofa connector 与 sofa size-range 约束已随引擎
 * Scene 契约删除。
 * 【精简 2026-11-05·盛放拆除】桌+两杯双槽盛放链已随盛放机制删除——
 * scene-serialize-full.json 基线相应再生(slots/placement 两键消失,其余字段
 * 逐字节不变)。
 */
function makeFullScene20(): Scene {
  const A = (o: Partial<DecalItem>): DecalItem => makeItem({ faceId: 'A', ...o });
  const B = (o: Partial<DecalItem>): DecalItem => makeItem({ faceId: 'B', ...o });
  const C = (o: Partial<DecalItem>): DecalItem => makeItem({ faceId: 'C', ...o });
  const WMT = ['wall-mount-layer'] as const;
  const items: SceneItem[] = [
    A({ id: 'pa_painting1', mountType: 'wall', u: 0.15, v: 0.35, w: 0.25, h: 0.18, tags: [...WMT] }),
    A({ id: 'pa_painting2', mountType: 'wall', u: 0.55, v: 0.4, w: 0.2, h: 0.15, tags: [...WMT], zBias: 1 }),
    A({ id: 'pa_window', mountType: 'any', u: 0.78, v: 0.25, w: 0.15, h: 0.45 }),
    A({ id: 'pa_cabinet', mountType: 'any', u: 0.02, v: 0.0, w: 0.12, h: 0.8 }),
    A({ id: 'pa_lamp', mountType: 'wall', u: 0.4, v: 0.7, w: 0.08, h: 0.1, tags: [...WMT] }),
    A({ id: 'pa_shelf', mountType: 'any', u: 0.3, v: 0.15, w: 0.45, h: 0.06, zBias: -1 }),
    A({ id: 'pa_frame', mountType: 'wall', u: 0.86, v: 0.62, w: 0.09, h: 0.12, tags: [...WMT] }),
    B({ id: 'pb_painting', mountType: 'wall', u: 0.3, v: 0.45, w: 0.22, h: 0.16, tags: [...WMT] }),
    B({ id: 'pb_wardrobe', mountType: 'any', u: 0.75, v: 0.0, w: 0.18, h: 0.75 }),
    B({ id: 'pb_mirror', mountType: 'any', u: 0.1, v: 0.3, w: 0.15, h: 0.35 }),
    B({ id: 'pb_clock', mountType: 'wall', u: 0.5, v: 0.68, w: 0.1, h: 0.1, tags: [...WMT] }),
    B({ id: 'pb_rack', mountType: 'any', u: 0.05, v: 0.12, w: 0.8, h: 0.08 }),
    C({ id: 'desk', mountType: 'any', u: 0.3, v: 0.35, w: 0.4, h: 0.3 }),
    C({ id: 'cup1', mountType: 'any', u: 0.72, v: 0.62, w: 0.06, h: 0.06 }),
    C({ id: 'cup2', mountType: 'any', u: 0.66, v: 0.55, w: 0.05, h: 0.05 }),
    C({ id: 'sofa', mountType: 'floor', u: 0.1, v: 0.75, w: 0.35, h: 0.25 }),
    C({ id: 'rug', mountType: 'floor', u: 0.2, v: 0.2, w: 0.55, h: 0.3 }),
    C({ id: 'plant', mountType: 'any', u: 0.85, v: 0.7, w: 0.1, h: 0.12 }),
    C({ id: 'box', mountType: 'any', u: 0.55, v: 0.8, w: 0.12, h: 0.1 }),
    C({ id: 'lamp_floor', mountType: 'any', u: 0.02, v: 0.05, w: 0.08, h: 0.08 }),
  ];
  return makeScene({
    id: 'sc_golden_full',
    items,
    recycleBin: {
      entries: [
        {
          itemId: 'old_plant',
          reason: 'user-delete',
          item: makeItem({ id: 'old_plant', faceId: 'C', u: 0.4, v: 0.1, w: 0.1, h: 0.12 }),
          deletedAtSeq: 3,
        },
      ],
    },
  });
}

/** 回放场景:6 件中等场景(桌、杯、挂画、柜、沙发、绿植)——覆盖墙/地/层序。
 *  【精简 2026-11-05·盛放拆除】杯的 placement 与槽已删——杯/桌均为独立件，
 *  拖杯帧不再有 slot-preview 高亮与盛放深度偏移，drag-frames.json 基线相应再生。 */
function makeReplayScene(): Scene {
  const items: SceneItem[] = [
    makeItem({ id: 'desk', faceId: 'C', u: 0.3, v: 0.35, w: 0.4, h: 0.3, mountType: 'any' }),
    makeItem({ id: 'cup', faceId: 'C', u: 0.72, v: 0.62, w: 0.06, h: 0.06, mountType: 'any' }),
    makeItem({ id: 'sofa', faceId: 'C', u: 0.1, v: 0.75, w: 0.35, h: 0.25, mountType: 'floor' }),
    makeItem({ id: 'plant', faceId: 'C', u: 0.85, v: 0.7, w: 0.1, h: 0.12, mountType: 'any' }),
    makeItem({ id: 'painting', faceId: 'A', u: 0.15, v: 0.35, w: 0.25, h: 0.18, mountType: 'wall', tags: ['wall-mount-layer'] }),
    makeItem({ id: 'cabinet', faceId: 'A', u: 0.02, v: 0.0, w: 0.12, h: 0.8, mountType: 'any' }),
  ];
  return makeScene({ id: 'sc_replay', items });
}
