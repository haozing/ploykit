
> 【vendored 注记（2026-11-08）】本目录是 layerscape packages/constraints 的**源码级拷贝**（非 npm 包、非 workspace 成员），由 web/src/editor/* 以相对路径 './constraints' 引用。上游 layerscape 已冻结，这里就是唯一真相源；npm install @layerscape/constraints 等发布流程一节仅存历史参考。
# @layerscape/constraints

叠景 Layerscape 的核心约束引擎：把"打开盒子"式的 2.5D 场景抽象成**左墙 A / 右墙 B / 地面 C** 三个凸四边形面（由屏幕上 7 个控制点连出），负责物品在面内的放置、拖拽、吸附、碰撞、联动传播、深度排序与每帧回滚。

- **零 DOM**：纯逻辑，可直接跑在 Node / Worker / 任何 JS 宿主里

叠景 Layerscape 的核心约束引擎：把"打开盒子"式的 2.5D 场景抽象成**左墙 A / 右墙 B / 地面 C** 三个凸四边形面（由屏幕上 7 个控制点连出），负责物品在面内的放置、拖拽、吸附、碰撞、联动传播、深度排序与每帧回滚。

- **零 DOM**：纯逻辑，可直接跑在 Node / Worker / 任何 JS 宿主里
- **确定性**：无随机源、无时钟，同一输入逐位一致
- **可序列化**：场景进出都是 JSON（`serializeScene` / `loadScene`）

设计规格：[docs/07-constraint-engine-design.md](../../docs/07-constraint-engine-design.md)（唯一权威，含 §3.1 类型契约与 §3.6 函数签名）。

## 安装

```bash
npm install @layerscape/constraints
```

要求 Node.js ≥ 18。同时提供 ESM 与 CJS 产物（`exports` 三件套：`types` / `import` / `require`）。

## 快速开始

下面这段 30 行左右的代码用 docs/07 §3.4 的 7 点坐标建出三面，放置一个地面物品，然后跑一帧拖拽管线：

```js
import { deriveFaces, runPipeline } from '@layerscape/constraints';

const points = {
  pInnerTop: { x: 640, y: 60 }, pInnerBottom: { x: 640, y: 260 },
  pOuterLeftTop: { x: 80, y: 90 }, pOuterLeftBottom: { x: 120, y: 330 },
  pOuterRightTop: { x: 1200, y: 90 }, pOuterRightBottom: { x: 1160, y: 330 },
  pNearCenter: { x: 640, y: 640 },
};
const geometry = { points };
const faces = deriveFaces(geometry, 'perspective');

const sofa = {
  id: 'sofa', assetId: 'sofa.png', mountType: 'floor', faceId: 'C',
  u: 0.3, v: 0.3, w: 0.25, h: 0.2, rotationDeg: 0,
};
const scene = {
  id: 'sc_demo', projectionMode: 'perspective', geometry,
  items: [sofa], slots: [], connectors: [], constraints: [],
  recycleBin: { entries: [] }, advancedMode: false,
};

const frame = { pointer: { x: 640, y: 450 }, modifiers: { alt: false, shift: false, ctrl: false } };
const ctx = {
  scene, faces, drag: { itemId: 'sofa', frame },
  options: { snapEnabled: true, collisionEnabled: true, collisionMode: 'soft' },
};

const r = runPipeline(ctx, { seq: 0, scene }); // lastValid：required 失败时回滚到它
console.log('frameId:', r.render.frameId);
console.log('drawOrder:', r.render.items.map((i) => i.itemId).join(','));
console.log('sofa uv:', r.scene.items[0].u.toFixed(4), r.scene.items[0].v.toFixed(4));
console.log('corner0:', JSON.stringify(r.render.items[0].cornersScreen[0]));
```

实跑输出（Node 22 / 本仓库 dist 产物）：

```text
frameId: 1
drawOrder: sofa
sofa uv: 0.0592 0.0842
corner0: {"x":611.6777308388656,"y":543.1366928183465}
```

## API 分档

### 第一档：宿主唯一入口（推荐只用这一层）

| 函数 | 说明 |
|---|---|
| `runPipeline(ctx, lastValid)` | 每帧管线：目标位姿 → mount 白名单 → 吸附 → clamp → 碰撞 → 传播 → 深度排序 → 投影输出；首尾 `required` 断言，失败整帧回滚 `lastValid` |
| `serializeScene(scene)` / `loadScene(doc)` | 场景 JSON 序列化 / 校验 + 迁移加载 |
| `deriveFaces(geometry, mode)` | 7 点 → 三面（含 `H` / `H⁻¹` 缓存与凸性断言） |

`PipelineContext` 只包含 `scene`、`faces`、`drag`（`{ itemId, frame: PointerFrame } | null`）与 `options`（吸附/碰撞开关与模式）。宿主不直接写 `scene`，一切变更经管线返回。

### 第二档：模块级函数（自定义交互时按需组合）

- **几何**：`computeHomography`、`solveAffine`、`applyH`、`hitTestFace`、`hitTestItem`、`perspectiveScale`
- **约束**：`clampToFace`、`clampHeightBand`、`isMountAllowed`、`validateRequired`、`rotateItem`
- **吸附 / 碰撞**：`solveSnap`、`solveGridSnap`、`resolveCollision`、`aabbMTV`
- **关系 / 深度**：`buildPropagationGraph`、`propagate`、`computeDepthKey`、`computeDrawOrder`
- **跨面 / 组合**：`rebindFace`、`groupMembersOf`、`moveGroup`

适合"只想要吸附不要碰撞""自己做命中测试"这类宿主；每个函数都是无状态纯函数（`runPipeline` 的 snap 滞回缓存例外，可用 `resetSnapStateCache()` 清空）。

### 第三档：数学基元与常量（内部实现，稳定性最低）

`v2`、`add`、`sub`、`dot`、`cross`、`len`、`dist`、`clamp01`、`orient2d`、`EPS_UV` / `EPS_PX` / `EPS_DEPTH`、`DEFAULT_HEIGHT_BAND`、`SNAP_*` 阈值等。它们随实现调整，不建议在应用代码里直接依赖。

完整导出见 `dist/index.d.ts`（75 个符号：函数 + 常量 + 错误类）。

## 已知取舍

- **`robust-predicates` 被打进产物**：该依赖只发 ESM，若不内联，CJS 消费方在 Node 18 上 `require()` 会直接失败。代价是两份产物各约 115 KB（gzip 约 30 KB）。
- **snap 滞回状态按 `scene.id` 跨帧缓存**：同一 `scene.id` 复用不同场景时会继承锁定目标；测试里应使用互异的 `id`，或在用例间调用 `resetSnapStateCache()`。
- **`quadVersion` 恒为 1**：`deriveFaces` 是纯派生，版本管理归宿主——7 点几何变更后需自行重新调用 `deriveFaces` 使 `H` 缓存失效。
- **默认软碰撞**：`collisionMode: 'soft'` 允许重叠并输出高亮，不强行分离；需要硬约束时显式传 `'hard'`。
- **无 UI / 无渲染**：`RenderPacket` 只给出屏幕坐标与层序，实际 drawImage 由宿主完成。
- **物理尺寸（mm）为可选能力**：未提供 `sizeMm` 时一切计算在归一化 UV 域完成。

## 贡献指南

```bash
npm install                 # 仓库根，npm workspaces
npm test                    # vitest run（354+ 用例）
npm run typecheck           # constraints
npm run typecheck -w apps/editor
npm run build -w packages/constraints
```

- 改动前先读 [docs/07](../../docs/07-constraint-engine-design.md)，类型契约在 §3.1，函数签名在 §3.6，改动需同步。
- 新增行为必须带测试（`tests/unit`、`tests/integration`、`tests/property`）；golden 文件在 `fixtures/golden/`。
- 保持三条纪律：core 零 DOM、确定性、进出 JSON 可序列化。
- 提交前跑 `npm test && npm run typecheck`，CI 会在 Node 18/20/22 上复跑。

## License

[MIT](./LICENSE) © 2026 Layerscape Contributors
