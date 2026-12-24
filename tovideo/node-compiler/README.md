# 语义动画节点编译器（Semantic Node Compiler）

> 输入 Agent 的受限 **Node Intent**，输出可序列化、可重放的 **Node Artifact**。
> 架构依据：[`../reports/agent-semantic-node-compiler-architecture.md`](../reports/agent-semantic-node-compiler-architecture.md)

这是一个**节点编译器**，不是视频编辑器、动画引擎或渲染器：

```text
Node Intent + Node Context
          │
          ▼
    Node Compiler
          │
          ▼
    Node Artifact
```

- 核心不执行动画、不调用渲染后端、不依赖 DOM/浏览器。
- 动画与渲染通过 **SPI**（`AssetProvider` / `MeasurementProvider` / `AnimationBackend` / `RenderBackend`）交给外部项目适配。
- 已实现架构文档 §16 的**阶段 0–5**：契约骨架、Primitive 与空间求解、Timeline 与 Motion Plan、hand-drawn 风格与版本化、黑盒子子节点组合、SPI 一致性套件。真实 WAAPI/Canvas 后端与 PNG Golden 仍属外部验收。

## 快速开始

```bash
cd node-compiler
npm install
npm run build            # 先构建：scripts/verify-dist.ts 只消费 dist
npm run typecheck        # tsc --noEmit（含 scripts，因此需要先 build）
npm test                 # 48 个测试文件 / 447 个用例
npm run demo             # 单节点：flow + overlay 语义示例 + examples/out/artifact.json
npm run demo:composition # 黑盒子组合：2 个子节点 + SVG 帧 + composition-bundle.json
npm run verify:artifact  # 结构校验 + JSON 往返
# 认证模式（给受信 hash 才证明文件未被篡改）：
npm run verify:artifact -- examples/out/artifact.json --expect-hash <artifactHash>
# Bundle 用 bundleHash（覆盖全部子 Artifact，替换子内容也会改变）
npm run verify:artifact -- examples/out/composition-bundle.json --expect-hash <bundleHash>
# dist 入口 conformance（不 import src，复验审计反例）
npm run verify:dist
# 同输入重复编译的字节一致性；--matrix 会再跑 9 个不同 TZ/LANG 的冷进程
npm run determinism:repeat
npm run determinism:matrix
# Agent 产品面：JSON Schema / 诊断目录 / 示例库 / MCP
npm run agent:install
npm run agent:verify            # 12 个示例：schema + 编译断言
npm run agent:verify:schema     # 只跑 schema
npm run agent:mcp:selftest      # MCP stdio 端到端自测（三个 server：无清单 / 装 pack + register_component / 坏清单）
node agent-surface/generate-schema.mjs # 从 studio-default@4 Catalog 重新生成 intent.schema.json（需先 build）
# 真实渲染闭环：Artifact → SVG → PNG → MP4（需要 ffmpeg；首次先装依赖）
npm run render:install
npm run render:artifact         # renderer/out/artifact/out.mp4
npm run render:bundle           # renderer/out/composition-bundle/out.mp4
npm run render:check            # 两次独立渲染，逐帧 raw RGBA 必须一致
npm run render:measure-check    # 真实 resvg 测量器：编译期换行 vs 最终光栅化
npm run verify:render           # build + typecheck + 确定性 + 真实测量自检
npm run trial:language          # 3 个真实场景的语义表达力试跑
# 第二个后端：msedge + DOM/SVG + WAAPI（需要系统 Edge）
npm run waapi:install
npm run waapi:artifact          # 9 个采样帧 + 语义对比（artifact）
npm run waapi:bundle            # 12 个采样帧 + 递归 bundle 对比
npm run waapi:selftest
npm run verify:waapi            # build + Track A 渲染 + WAAPI 语义自测
```

> CI：`.github/workflows/ci.yml` 按“`node-compiler/` 自身是仓库根”编写；如果 Git 根是上层 `D:\code\tovideo`，需要把该文件移到根 `.github/workflows/`，并给 job 加 `defaults.run.working-directory: node-compiler`。

## 语言 v5：Agent 不写像素

`Node Intent` 的几何全部由布局求解器推导。默认是文档流：

```ts
const intent = {
  specVersion: '5',
  nodeId: 'hello',
  // 省略 layout 即为 { mode: 'flow', direction: 'column', gap: 16, padding: 24 }
  children: [
    { id: 'title', type: 'text', text: '你好，世界', textStyle: 'title', role: 'title' },
    { id: 'card', type: 'rect', fill: 'accent', size: { height: 180 }, radius: 16 },
    { id: 'label', type: 'text', text: '语义布局', textStyle: 'body',
      place: { within: 'card', at: 'top-left', inset: 20 } },
  ],
  relations: [
    { id: 'flow', type: 'connect', from: { ref: 'card' }, to: { ref: 'label' } },
  ],
  motions: [
    { preset: 'fade-in', target: ['title', 'card', 'label'] },
    { preset: 'draw', target: 'flow', after: ['card.enter.end'] },
  ],
};
```

规则：

- `layout.mode`：`flow`（默认）、`overlay`、`free`。
  - `flow`：按 `direction`（`row` / `column`）、`gap`、`padding`、`align`、`justify` 排布。
  - `overlay`：子项用 `place` 叠放；`within` 只能引用更早声明的兄弟。
  - `free`：像素逃生门；每个非 path 子项必须给 `frame`，且禁止 `size` / `place`。
- `size`：`'auto' | 'fill' | 'small' | 'medium' | 'large' | { width, height }`，单轴取值 `'auto' | 'fill' | 'small' | 'medium' | 'large' | number`。`small/medium/large` 是相对当前内容盒短边的有序档位（比例由 Style 的 `tokens.layout.sizeScale` 声明），不是固定像素；矩形没有内容尺寸时由 `blockHeight` 兜底。
- `path` 是自定位几何（points 即节点坐标），不参与流布局。
- 颜色 `fill` / `stroke` 只接受闭集 token（`text` / `stroke` / `accent` / `surface` / `background` / `muted`）或严格 `#rrggbb`；`url()`、`var()`、表达式一律拒绝。
- 文本不写字号/字体，只写 `textStyle`（`display` / `title` / `body` / `label` / `caption`），由 Style 版本化解析。
- 动效 `flash-in` 是带不变量（末帧可见、脉冲数受限）的语义预设；`yellow-hand-drawn` 是可替换的黄色手绘 Style。布局实现由 Algorithm Set 的 `layout` 家族选择（默认 `flow-overlay@v2`），Agent 不写实现名。
- `type: "group"` 是布局容器：有自己的 `layout`（flow）、`size`/`place`，子项在其内容盒内排布；group 本身不可绘制。
- `place: { between: [a, b] }` 把元素放进两个 flow 兄弟之间的间隙（例如两卡之间的 VS）。
- `connect` 可带 `label: { text, align, side }`；标签随 `draw` 进度显现，末帧仍可见。
- 间距/圆角/描边可用语义 token：`gap/padding: tight|normal|loose`、`radius: none|card|pill`、`strokeWidth: hairline|regular|bold`；Style 拥有具体数值，Artifact 只存数字。

## 最小示例

```ts
import { createNodeCompiler } from 'semantic-node-compiler';
import { parseArtifact, serializeArtifact } from 'semantic-node-compiler/artifacts';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';

const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createFakeMeasurementProvider(),
  },
});

const intent = {
  specVersion: '5',
  nodeId: 'hello',
  children: [
    { id: 'a', type: 'rect', fill: 'accent', size: { width: 120, height: 80 } },
    { id: 'b', type: 'text', text: '你好，世界', textStyle: 'body' },
  ],
  relations: [
    { id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } },
  ],
  motions: [
    { preset: 'fade-in', target: ['a', 'b'] },
    { preset: 'draw', target: 'flow', after: ['a.enter.end', 'b.enter.end'] },
  ],
  timeline: { end: 60 },
};

const context = {
  viewport: { width: 640, height: 360 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

const result = await compiler.compile(intent, context);
if (!result.ok) {
  console.error(result.errors);
} else {
  const text = serializeArtifact(result.artifact); // 规范字节：键排序、无 -0
  const artifact = parseArtifact(text);            // 严格 ABI：未知字段/内嵌 children 都拒绝
  console.log(artifact.temporal.frameCount);
}
```

### 公开 API 表面（5 个 subpath）

`package.json#exports` 只暴露五个入口，避免 Agent、算法作者和外部后端共用同一个臃肿桶：

| subpath | 使用者 | 内容 |
| --- | --- | --- |
| `semantic-node-compiler` | Agent / 上层调用方 | `createNodeCompiler`、`NodeCompiler`（`compile` + `describeCapabilities`）、Intent、Node Context、Node Artifact / Bundle、Diagnostic、版本常量与纯契约工具 |
| `semantic-node-compiler/algorithms` | 算法开发者 | 五类注册表、`AlgorithmSet`、注册元数据（`semantics` 声明）、求解契约、受限词表、节点定义、默认算法工厂、几何/随机工具 |
| `semantic-node-compiler/artifacts` | 产物消费者 / 存储层 | `serializeArtifact` / `parseArtifact` / `validateArtifact` / `artifactHash`、Bundle 对应工具、内存与文件 Store |
| `semantic-node-compiler/spi` | 外部后端集成者 | `AssetProvider`、`MeasurementProvider`、`AnimationBackend`、`RenderBackend`、能力集工具与一致性套件 |
| `semantic-node-compiler/testing` | 契约测试 | 四个确定性 Fake、`createIdentityAssetResolver`、`artifactAssetIds` |

根入口**不**导出 `compileIntent`、`solveConnect`、注册表/定义注册表构造器、算法工厂、Fake、Artifact Store 或 `mapInstanceBoundary`；需要算法内部符号的测试可以深导入（例如 `../src/semantic/compile-intent.js`），公共 API 不提供这些路径。

`createNodeCompiler` 在构造时**冻结整个世界**：定义注册表、五类算法注册表和 Algorithm Set 都被封存，之后任何 `register` / `defineSet` 都抛 `DEFINITIONS_FROZEN` / `ALGORITHMS_FROZEN`。返回对象暴露 `compile(intent, context)` 与 `describeCapabilities(algorithmSetVersion)`，不暴露 `services` / `defaults`；`compile` 永不 reject，任何内部异常都归一成 `COMPILER_INTERNAL` 诊断。

### 语义声明与能力目录

五类算法注册表的每次注册都必须同时声明语义。`VersionedRegistry.register(name, version, value, metadata)` 的第 4 个参数形如：

```ts
{
  semantics: [
    { family: 'motion', name: 'flash-in', summary: '…', targets: ['element', 'instance', 'group'] },
  ],
}
```

- 主语义的 `name` 必须等于注册名，`family` 必须等于注册表 family；缺失抛 `RegistryError.code === 'SEMANTIC_DECLARATION_MISSING'`。
- 同一 family+name 重复声明抛 `SEMANTIC_CONFLICT`；不同 family 使用同名允许。
- Layout Resolver 可额外声明它支持的 `size`（`small/medium/large`）与 `placement` 词；这些词决定该 Algorithm Set 下 intent 的语义校验。
- `NodeDefinitionRegistry` 不需要手工声明 semantics：每个已注册版本都会自动生成 `definition` family 目录项（name / description / inputs / accepts），所有版本可被 Agent 发现。
- `createNodeCompiler` 在 seal 前为每个已定义的 Algorithm Set 构建一个 Catalog；**只发布该 Set 选中的实现版本**，Node Definition 是全 Set 共享的。Catalog 在构造时 clone + freeze，JSON-safe，seal 后不再变化。
- `compiler.describeCapabilities(algorithmSetVersion)` 返回 Catalog 的冻结副本；未知 Set 抛 `ALGORITHM_SET_NOT_FOUND`。MCP 的 `describe_capabilities` 返回同一 Catalog 与该 Set 对应的 Intent Schema。
- 运行期语义值（motion preset、relation type、size 刻度、placement anchor）按 Catalog 校验；目录外值报 `INTENT_SEMANTIC_UNKNOWN`。motion/relation family 没有选中实现时保留协议词表，由后续能力阶段报 `ALGORITHM_NOT_SELECTED`。`auto`/`fill` 是结构关键字，`free` 布局与显式 `frame` 是结构逃生门，不属于 Catalog 语义值。
- `style` 与 `definition` 名分别由 Algorithm Set 的 style 选择与定义注册表校验，保留 `STYLE_NOT_REGISTERED` / `DEFINITION_NOT_FOUND`。

职责边界：

- `src/contract/semantics.ts`：纯 DTO（`SemanticFamily` / `SemanticDeclaration` / `SemanticCapability` / `SemanticCapabilityCatalog`）与纯查询函数，只依赖 `contract/`，不 import `registry/` 或 `scene/`。
- `src/contract/inputs.ts`：`InputPropertyType` / `InputItemsSchema` / `InputPropertySchema` / `NodeInputSchema` 纯 DTO；`scene/definitions.ts` 只 import 并 re-export，依赖方向 `contract → scene` 永不反转。
- `src/registry/semantic-catalog.ts`：聚合五类算法注册表 + `NodeDefinitionRegistry`，构建、clone 和冻结 Catalog；不 import `solver/` 或任何后端；预留 `extraEntries` 扩展点供 Task 5 的 Shape Registry 接入，当前不包含形状实现。

## Agent 产品面（`agent-surface/`）

| 文件 | 用途 |
| --- | --- |
| `agent-surface/intent.schema.json` | v5 NodeIntent 的严格 JSON Schema（draft 2020-12），结构对象全部 `additionalProperties:false`；语义枚举由 `studio-default@4` Catalog 生成 |
| `agent-surface/diagnostics.md` | 184 个唯一诊断/异常码，按 phase 分组，含触发条件、path 形态与修复建议 |
| `agent-surface/generate-schema.mjs` | 调用 `describeCapabilities`，从 Catalog 重新生成 `intent.schema.json`（禁止手改语义枚举） |
| `agent-surface/examples/` | 12 个可执行示例（10 个合法 + 2 个非法），覆盖 flow/overlay/free、图片、path、hand-drawn、timeline、组合 |
| `agent-surface/verify.mjs` | 先跑 Ajv schema，再用 dist + Fake Provider 编译，断言结果与稳定错误码 |
| `agent-surface/mcp/server.mjs` | MCP stdio：`compile_intent` / `validate_artifact` / `describe_capabilities` / `register_component`，可接任意 MCP 客户端 |
| `agent-surface/mcp/world.mjs` | 世界装配：可选 pack 发现（经 `node-pack-sdk` 的 `composeNodePacksWithReport` 组合成**一个**算法集）；所有跨包依赖都是动态 import |
| `agent-surface/mcp/session.mjs` | 会话内声明式组件：`ComponentDeclaration@1` → 普通 `NodeDefinition`；重名拒绝、按 hash 幂等 |

它只 import `dist` 公开入口，不依赖 `src`。图片示例需要 `assets` 参数（`mimeType` + `intrinsicSize`），因为公开 API 只接受宿主注入的 Provider。`describe_capabilities({ algorithmSetVersion })` 返回该 Set 的 Catalog 与匹配的 Intent Schema；目录外语义值在编译器路径上报 `INTENT_SEMANTIC_UNKNOWN`。

### MCP：装入 pack 与声明式组件

**装入 pack（可选）。** 不设环境变量时，MCP 世界只有 4 个内置定义（`bar-chart, card, freeform, sparkline`）。设了 `TOVIDEO_PACK_MANIFEST` 后，server 动态 import 清单里的全部 pack，用 `composeNodePacksWithReport` 按清单顺序组合成**一个**算法集（`node-packs@1`），`compile_intent` 与 `describe_capabilities` 都用这个世界：

```bash
# 1) 生成清单（从真实的 pack 对象读出，不手抄）
npx tsx scripts/build-pack-manifest.mts            # -> artifacts/pack-manifest.json
npx tsx scripts/build-pack-manifest.mts --check    # 只校验，不写

# 2) 启动 MCP（值可以是清单文件的绝对路径，或仓库根）
TOVIDEO_PACK_MANIFEST=<本仓根目录> node agent-surface/mcp/server.mjs
```

- `node-compiler` 包保持自包含：不静态 import 任何兄弟 pack；`node-pack-sdk` 与各 pack 都只在设了环境变量时按文件路径动态加载。
- 加载失败**不会静默**：stderr 打印 `[mcp] packs: FAILED ...`，并且工具返回里带 `packLoadError: { code, message, pack?, manifestPath }`；世界退回只有内置定义的状态。
- 装了 pack 后，context 里的 `algorithmSetVersion` 应填 `node-packs@1`（合成集）。`describe_capabilities` 不带参数即描述服务器默认集合，并在返回里给出 `defaultAlgorithmSetVersion`。

`describe_capabilities` 返回里与 pack 相关的字段：

| 字段 | 含义 |
| --- | --- |
| `packsLoaded` | `true` 仅当清单里每个 pack 都已组合进本集合。`false` 表示目录**不是**完整生产词汇表 |
| `packs` | `[{ name, version, definitions: [...] }]`，每个 pack 一行 |
| `packLoadError` | 仅加载失败时出现 |
| `sessionComponents` | 本会话用 `register_component` 注册的组件 `[{ name, version, declarationHash, algorithmSetVersion }]` |
| `defaultAlgorithmSetVersion` | 服务器默认集合，`compile_intent` 的 context 应当使用 |

**`register_component`（声明式组件入口）。** 把一份纯数据声明注册为本进程会话内的可用 definition，之后 `compile_intent` 可以用 `definition: <声明名>` 编译：

```jsonc
// 入参：{ declaration: ComponentDeclaration@1, algorithmSetVersion?: string }
{
  "specVersion": "1",
  "name": "chapter-marker",
  "version": "1",
  "inputs": {
    "properties": { "kicker": { "type": "string" }, "title": { "type": "string", "required": true } },
    "additionalProperties": false
  },
  "template": {
    "layout": { "mode": "free", "padding": 0 },
    "children": [
      { "id": "rule",   "type": "rect", "frame": { "x": 48, "y": "vh-96", "width": 96, "height": 6 }, "radius": "pill", "fill": "accent", "role": "decoration" },
      { "id": "kicker", "type": "text", "text": "$inputs.kicker ?? \"\"", "textStyle": "label", "frame": { "x": 48, "y": 48, "width": "vw-96", "height": 36 }, "role": "label" },
      { "id": "title",  "type": "text", "text": "$inputs.title", "textStyle": "title", "frame": { "x": 48, "y": 96, "width": "vw-96", "height": "vh-220" }, "role": "title" }
    ],
    "motions": [
      { "id": "rule-in", "preset": "fade-in", "target": "rule" },
      { "id": "text-in", "preset": "fade-in", "target": ["kicker", "title"] }
    ],
    "timeline": { "end": 48 }
  }
}
```

- 声明最终变成一个普通的 `NodeDefinition`，走正常编译：核心的全部门禁（封闭词汇、输入 schema、引用、布局、严格完全性）原样生效。
- 只允许 Intent v5 原语：`rect | ellipse | text | path | image | video | shape`。不允许嵌套节点、group、slot。
- 表达式只有两种，其它一律拒绝：frame 长度 `<base>` 或 `<base><±整数>`（base ∈ `vw|vh`）；文本 `$inputs.<key>` 或 `$inputs.<key> ?? ""`。
- 预算（硬编码）：children ≤ 64、单个字符串 ≤ 2000、`inputs` 顶层属性 ≤ 32。
- 身份：`declarationHash = sha256(stableStringify(declaration))`，与对象键顺序无关。
- 名字不能与任何已有 definition 重名（内置 / pack / 会话内）；**不覆盖**。同一 `declarationHash` 重复注册是幂等的（返回 `alreadyRegistered: true`）。
- 注册只在本 server 进程内有效；重启即清空。

返回：成功 `{ ok: true, alreadyRegistered, name, version, declarationHash, algorithmSetVersion, diagnostics: [] }`；失败 `{ ok: false, diagnostics: [...] }`，诊断码见 `agent-surface/diagnostics.md` 的「扩展层诊断码」一节。有两类拒绝不在 `register_component` 发生，而在 `compile_intent`：

- **frame 越出 viewport** → `DECLARATION_FRAME_OUTSIDE`。声明是纯数据，注册时不知道 viewport，所以只能在模板展开时判定。
- **未知输入键** → `DEFINITION_UNKNOWN_INPUT`（核心码）。把未知键放进**调用输入**里才会触发；这是核心对 `NodeInputSchema` 的校验，声明层不另造一套。

## 真实渲染后端（`renderer/`）

`renderer/` 是一个独立的外部后端，用来证明 Artifact 足以驱动真实输出：

```text
Node Artifact / ArtifactBundle
        │  renderer/svg.ts（只消费 dist 公开协议）
        ▼
   SVG（逐帧）
        │  @resvg/resvg-js
        ▼
 frame-0000.png … + manifest.json（每帧 raw RGBA SHA-256）
        │  ffmpeg（可选 --video）
        ▼
      out.mp4
```

- `template` 是 `Artifact → SVG`，不 import `src`，也不复用 `examples/svg-adapter.ts`。
- 确定性判据是**每帧 raw RGBA 的 SHA-256**，不是 PNG/MP4 字节；`render:check` 会做两次独立渲染并逐帧比较。
- 目前验证：demo 90 帧 → `out.mp4`（3.000s / h264 / 960×540 / 30fps）；composition bundle 120 帧 → 4.000s；hand-drawn bundle 含逐帧 `line-boil` 也可复现。
- 渲染器遇到不支持的 capability 会显式失败，不会静默降级。
- **真实测量器**：`renderer/measurement.ts` 用同一个 resvg 引擎测文本宽度；`render:measure-check` 独立光栅化每一行，断言 Artifact 宽度与像素 ink 宽度一致（当前 0px 误差），并检查 `provenance.measurement` 与真实 font fingerprint。
- 局限：跨机器像素不承诺一致；image 只画占位（Artifact 没有图片字节/URL）；字重/基线不在 Artifact 中；空格 advance 用前缀哨兵推导，极端字体组合可能有 1–2px 误差。

### 协议 v3–v9 已补（2026-11-19 / 2026-11-20）

真实渲染暴露的缺口里，第一批已经在 **Artifact Protocol v3** 补齐：

- **G2 MotionTrack easing**：每个 track 现在必须声明 `easing`，闭集目前只有 `linear`（分段线性、区间外 hold）。两个后端不再猜曲线；遇到未知曲线显式失败。
- **G5 页面背景**：`scene.style.background` 是具体 `#rrggbb`，由 Artifact 决定；Track A 不再画透明底，WAAPI 也不再硬编码白底。
- **G7 缺 track 默认值**：协议明确 opacity = 1、progress = 1、translate = 0、scale = 1、rotation = 0。
- **G8 帧域**：可渲染帧是 `[0, frameCount - 1]`；`frameCount` 是数量，不是最后索引。
- **G10 ABI 交叉校验**：`validateArtifact` 校验每个 track 的 target 必须指向真实 element/instance/relation；`.opacity` 指向 element/instance，`.progress` 指向 relation，transform 属性指向 element/instance 且不能指向 relation。伪造 target、未知属性、非正 scale 会被解析器拒绝。
- **G11 Transform Motion ABI（Task 2）**：`MotionProperty` 增加 `translateX/translateY/scaleX/scaleY/rotation`；变换原点固定为元素 frame 中心，合成顺序固定为 `translate → rotate → scale`。`sampleMotionPlan` / `sampleMotionTrack` 按 `before/after = hold` 确定性采样；SVG 与 WAAPI 后端共用同一采样器，WAAPI 把同一 target 的五个属性合并成一条 paused 动画。带 transform track 的 Artifact 必须声明 `affine-transform` 能力；缺能力的后端显式拒绝。
- **G1 文本度量 provenance（v4）**：`MeasurementProvider` 必须提供 `identity()`（id / version / fontFingerprint）；`MeasurementSnapshot` 必须回显；`PlanProvenance.measurement` 记录实际测量实现与字体指纹。identity 抛错/形状非法报 `MEASUREMENT_PROVIDER_INVALID`，回显不一致报 `MEASUREMENT_IDENTITY_MISMATCH`。

`ARTIFACT_PROTOCOL_VERSION` 已升到 `'9'`（v7 增加 shape provenance 与 relation parts；v8 把关系渲染策略 `strokePattern` / `markerEnd` / `crossing` 作为必填字段写入 Artifact；v9 记录 line-boil 算法 id；Intent 同时升到 v5），严格解析器不接受旧产物。两个后端都必须先通过 `validateArtifact`。

### Artifact 8：关系渲染策略与每关系算法覆盖

关系在 Intent 侧有两层扩展，均不引入像素或后端私有参数：

- `algorithm?: string`：可选的关系算法名，默认取 `type`。Pack 可注册更丰富的关系实现（例如 `loop-back`、`curved-connect`），Agent 仍然只写语义名。
- `render?: { strokePattern?: 'solid' | 'dashed'; markerEnd?: 'none' | 'arrow'; crossing?: 'allow' | 'avoid' }`：受控渲染策略；省略字段分别取 `solid` / `none` / `avoid`。

编译后每个 `ResolvedRelation` 都显式携带 `strokePattern`、`markerEnd`、`crossing`，并进入 Artifact 8。虚线使用统一 dash pattern `6 4`；箭头由编译器按路径末端切线生成几何，后端不得自行改变方向；`crossing: 'allow'` 表示有意保留线线交叉（如 MCP 混乱接线），`avoid` 表示尝试更换候选路径。旧 v7 Artifact 必须重新编译，Adapter 不会静默补默认值。

### Artifact 9：line-boil 算法 id

`scene.style.lineBoil` 现在必须带 `algorithm`，当前闭集只有 `boil-polyline@v1`：

```json
"lineBoil": { "algorithm": "boil-polyline@v1", "amplitude": 1.2, "cadence": 3 }
```

参考渲染器实现该算法，遇到其他 id 显式拒绝；WAAPI 不实现任何 boil 算法，仍显式拒绝含 `lineBoil` 的 Artifact。v8 产物必须重新编译，Adapter 不会猜一个 wobble 算法。

### 领域组件的迁移位置

核心不再包含 `node-compiler/src/scene/explainer/`。22 个叙事/媒体/数据/图解定义位于 `explainer-pack`，通过 `createExplainerDefinitions()` 或 `explainerPack` 注册；编辑器图解原语（`comparison-split`、`flow-node`、`protocol-node`、`capability-card`、`vertical-label`、`icon`、`loop-back`、`curved-connect`、三种 `editorial-*` 风格）位于 `editorial-diagram-pack`。核心只保留通用 `freeform` / `card` / `bar-chart` / `sparkline` 定义和协议级注册表。

### 协议规则与仍待补的缺口

- **G3 图片 fit**：`contain | cover | fill` 已由 Artifact 表达；参考渲染器统一映射为**居中**裁剪（`contain → xMidYMid meet`、`cover → xMidYMid slice`、`fill → none`）。尚未表达 `align/focalPoint`，需要非居中裁剪时再加。
- **G4 line-boil 算法 id**：已由 Artifact 9 关闭（`boil-polyline@v1`，未知 id 被严格 schema 拒绝）。
- **G6 父实例 opacity**：协议规则是 **group opacity**——父实例 opacity 先作用在整个子组上，再与子节点自身 opacity 相乘；两个后端都按此实现。
- **G9 relation linecap/linejoin**：连接线固定使用 `round` cap / `round` join；`markerEnd` / `strokePattern` / `crossing` 已由 Artifact 8 显式控制。需要 butt/miter 时再加字段。
- **仍缺**：文本度量的字重/基线不在 Artifact 中；真实 MeasurementProvider 仍需与最终光栅化一致。

## 第二后端：WAAPI 一致性（`backend-waapi/`）

`backend-waapi/` 用**完全不同的后端**消费同一份 Artifact：msedge headless + DOM/SVG，每个 motion track 变成一条 WAAPI 动画（`fill:'both'`、`easing:'linear'`、全部 `pause()`），seek 只改 `animation.currentTime`，不逐帧重排 DOM。

```bash
npm run waapi:install
npm run waapi:artifact   # 9 帧采样 + Track A 对比
npm run waapi:bundle     # 12 帧采样 + 递归 bundle 对比
```

验收口径：

- **语义断言是硬门槛**：几何 ≤1px、opacity ≤1e-6、relation progress ≤1e-3、实例 offset/父 opacity、WAAPI 动画数与 paused 状态。
- **像素差异只报告**：字体 fallback、抗锯齿、描边实现不同，不伪装成像素一致。
- 同帧重复截图必须字节稳定；不稳定的帧会记录而不是隐藏。

实际结果（Edge 157 / Windows / 960×540）：

| 输入 | 采样帧 | 语义检查 | 像素 MAE | diff>32 占比 |
| --- | --- | --- | --- | --- |
| `artifact.json` | 9/90 | **351/351 PASS** | 2.39 | 2.30% |
| `composition-bundle.json` | 12/120 | **654/654 PASS** | 1.85 | 1.36% |

差异归因：文本区域占主导（`"Inter, system-ui"` 在 Edge 与 resvg fontdb 的 fallback 不同，且示例行宽来自 Fake 测量器）；形状描边/圆角 AA 的 `>32` 仅 0.03%–0.38%。frame 0 全元素 opacity 为 0 时两边像素差为 0，反向验证了对比口径。

这证明：**Artifact 的几何、时间、动效与递归组合语义不依赖 Track A 的实现**；两个独立后端在语义上完全一致。它不证明跨浏览器/跨字体的像素一致，也不覆盖 `image` / `line-boil`（WAAPI 后端在启动前显式拒绝）。

## 模块与依赖规则

```text
src/
├── contract/    公共 DTO、语义声明/Catalog DTO、输入 Schema、版本、诊断、Rational、JSON 安全/规范化/严格 Schema、词表
├── spi/         资产/测量/动画/渲染协议 + 一致性套件（index.ts 为 SPI 桶）
├── registry/    五类算法注册表 + Algorithm Set + 语义能力目录（注册即冻结，不含默认实现）
├── semantic/    Intent 校验、整树 JSON 检查、引用/placement 校验、默认值归一、Catalog 语义值校验
├── scene/       通用 Node Definition（freeform/card/bar-chart/sparkline）、模板展开、Scene Model、Boundary 映射；领域解说组件已迁至 explainer-pack
├── context/     NodeContext、资产/测量快照与形状校验、Resolution Context
├── solver/      geometry / constraints / style / layout / spatial / temporal / motion / pipeline
├── artifact/    Artifact 组装、严格 Schema、边界、Provenance、序列化、内容寻址快照存储
├── compiler/    组合根：世界快照、装配默认算法、递归编译子节点（文件级无环）
├── index.ts     Agent API 桶
├── algorithms.ts Algorithm SDK 桶
├── artifacts.ts Artifact 工具桶
├── spi/index.ts Backend SPI 桶
└── testing.ts   SPI Fakes 桶
```

依赖方向（`tests/layering.test.ts` 会扫描 import 强制执行，并检测文件级运行时环）：

```text
contract   ← 不依赖任何核心模块
spi        → contract
scene      → contract
registry   → contract + scene
semantic   → contract + scene
context    → contract + spi
solver     → contract + scene + context + registry
artifact   → contract
compiler   → 全部（唯一组合根；node/children/compile 单向依赖）
algorithms → contract + scene + registry + solver（默认定义工厂来自 scene；默认算法集装配留在 compiler，不对外导出）
artifacts  → contract + artifact
spi/index  → contract + spi
testing    → contract + spi
index      → contract + compiler + semantic + scene + context + registry + solver + artifact + spi
```

默认算法（`connect@v1`、`timeline-dag@v1`、`fade-in@v1`、`draw@v1`、`default@v1`、`hand-drawn@v1`）由 `compiler/defaults.ts` **显式注册**，不存在 import 副作用自动注册。每个默认注册都携带 `metadata.semantics`；新增实现同样必须先声明其主语义，否则注册失败。

## 黑盒子子节点组合（阶段 4）

父节点只分配 Frame/Window，子节点独立编译；父节点只读取子节点的 **Public Node Boundary**，从不读取其内部 Scene Model。

```ts
const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createFakeMeasurementProvider(),
  },
});

const parent = await compiler.compile({
  specVersion: '5',
  nodeId: 'comparison',
  layout: { mode: 'free' },
  children: [
    { id: 'card-a', type: 'node-instance', definition: 'card',
      inputs: { title: '方案 A' }, frame: { x: 80, y: 150, width: 340, height: 220 } },
    { id: 'card-b', type: 'node-instance', definition: 'card',
      inputs: { title: '方案 B' }, frame: { x: 540, y: 150, width: 340, height: 220 },
      windowOffset: 12 },
  ],
  relations: [
    { id: 'flow', type: 'connect', from: { ref: 'card-a', anchor: 'right' }, to: { ref: 'card-b', anchor: 'left' } },
  ],
  motions: [
    { id: 'draw', preset: 'draw', target: 'flow', after: ['card-a.enter.end', 'card-b.enter.end'] },
  ],
  timeline: { end: 120 },
}, context);
```

组合规则：

- `definition` 必须已注册并带 `template`；模板是 `(inputs, viewport, measurements?, textStyles?) => NodeIntent` 的纯函数（`measurements` 只在截断重试时出现，`textStyles` 每轮都带——见"快照校验"）。
- 子节点在**分配到的尺寸**上重新编译（不是视觉拉伸）；不同 Frame 产生不同子 Artifact。
- `windowOffset` 平移子节点公开事件；父节点引用 `card-a.enter.end` 时得到映射后的局部帧。
- 父节点的 `scene.instances[].boundary` 是映射后的公共边界，`scene.instances[].boundaryHash` 是它的内容哈希；编译结果通过 `result.children` 返回 `ArtifactBundle[]`，顺序与 `scene.instances` 一一对应。
- 父节点只能用子节点声明的 anchors/events；未公开锚点报 `BOUNDARY_ANCHOR_MISSING`，内部 id 报 `UNKNOWN_REFERENCE`。
- 定义自引用报 `DEFINITION_CYCLE`；嵌套深度上限 `MAX_NODE_DEPTH = 8`。
- 父级 `fade-in` 作用于实例时是容器透明度，不遮蔽子节点自己的 `enter` 事件。
- **模板里的每个子元素都要被某个动效点名**：没有轨道的场景对象按协议默认值呈现（`opacity` 1、`progress` 1），即从第 0 帧起完全可见，会先于它所属的卡片出现——下划线、分隔线、标签、要点、说明文字、连线都出过这个问题（中间关键帧看不出来，只在运动条首帧现形）。元素类预设（`fade-in` / `slide-in` / `pop-in` / `stagger-in`）指向元素，`draw` 指向关系（连线），`after: ['<元素>.enter.end']` 让连线在上游卡片入场后再画。explainer-pack 的 `tests/motion-coverage.test.ts` 对组件库的全部 node 源做静态与编译产物两层核对。

### Artifact 与 Bundle 的区别

- 叶子 `NodeArtifact` 只描述一个节点，**不含子节点**；`validateArtifact` / `artifactHash` 面向单个 Artifact。
- `ArtifactBundle = { artifact, children: ArtifactBundle[] }` 递归携带直接子 Artifact；`children[i]` 始终对应 `artifact.scene.instances[i]`（同序同数）。`serializeBundle` / `parseBundle` / `validateBundle` 处理整个递归结构。
- 父 Artifact 中不含子 Artifact 内容，与子节点有关的只有 `scene.instances[].boundary` 与 `boundaryHash`。因此父 Artifact 的哈希不会被**子节点的内部实现**影响：子节点重新编译但公共边界不变时，父 Artifact 逐字节不变。

## 编译期契约（本轮协议修正）

### 定义注册表在 createNodeCompiler 时冻结

`createNodeCompiler` 会对注入（或内建）的 `NodeDefinitionRegistry` 调用 `seal()`。之后再 `register()` 任何定义（包括同一 name 的新 version）都会抛 `SceneError.code === 'DEFINITIONS_FROZEN'`，而不是静默改变一个已存在编译器的解析结果。需要更多定义时，在把 registry 交给编译器之前注册，或新建一个编译器。

### 协议版本固定为 ARTIFACT_PROTOCOL_VERSION

`artifact.protocolVersion` 始终等于 `ARTIFACT_PROTOCOL_VERSION`；`CompilerDefaults` 只包含 `definition` / `style` / `motionMood`，**不再接受 `protocolVersion`**。传输层不能用默认值声明自己实现的协议版本；`validateArtifact` / `parseArtifact` 会拒绝任何不等于当前常量的版本。

### 快照校验

资产与测量在求解前冻结，并校验快照确实对应当前请求：

- `PreparedAssetSnapshot` 应回显 `requestedIds`，排序后必须与当前请求一致；缺失时核心退化为用 `assets` 的键集合校验。提供了 `assetSnapshotRef` 时必须回显同一个 `snapshotRef`，否则报 `ASSET_SNAPSHOT_MISMATCH`。
- `MeasurementSnapshot` 的 `contextHash` 必须等于按 `measurementContextKey(request)` 算出的期望值；每个 `MeasuredText` 的 `fontFamily`（以及字号、行高等度量）必须与请求逐项一致，避免布局与最终光栅化使用两套字体度量。
- 首轮测量早于布局，`place.within` 的 `fill` 容器只能按根内容宽预判。布局解出后，编译器对“最终槽宽更窄且当前测得更宽”的文本按槽宽重测并重解；最多 2 次，收敛记 `TEXT_MEASUREMENT_REFINED`（info），未收敛记 `LAYOUT_MEASUREMENT_UNCONVERGED`（warning）。Artifact 里的 `content.lines` 来自最终一轮快照。
- `MeasuredText` 另带可选 `naturalWidth`（整段文本不折行的 ink 宽）与 `wrapSlack`（provider 在 `maxWidth` 内预留的换行预算：resvg 为 4，fake 为 0）。模板用 `naturalWidth + wrapSlack` 得到单行 frame 宽，`height` 得到文本块高；`width` 是已折行后的最宽行，不能反推自然宽度。旧快照缺这两个字段仍然通过 schema。
- 固定 frame 的模板反馈（有界重试）：根 intent 显式指定带 `template` 的定义、且没有 `children`/`layout` 时，若首次编译因 `TEXT_TRUNCATED` 失败，编译器把该次测量快照作为 `template({ measurements })` 再展开一次并重编；最多 1 次，仍失败按第二次错误原样返回，另记 `TEXT_MEASURE_RETRY_EXHAUSTED`（warning，`detail` 保留两次 `code@path`）。黑盒子子实例走同一规则（`children.ts` 内重展开，同一 instanceId/inputs/viewport、同一 seed/context），同样只重试 1 次。`onMeasurements` 在首轮 prepared 后与每次重测后回调，失败路径也会送出最后一轮快照。
- 模板输入的角色表 `textStyles`（每一轮展开都带，包括首轮）：该节点将被编译时所用 Style 的文字角色（已经乘过宿主字阶）。模板估算 frame、或按 `title → label → caption` 这样的角色阶梯挑选时，必须以这张表为准——pack 里写死的尺寸只属于某一个 Style 的某一个字阶。一次测量归属于哪个角色，用 `measured.fontSize === textStyles[role].fontSize` 识别。编译器此刻解析不了 Style（未注册、配方报错）时不带该字段，由后续 Style 阶段给出正式诊断，模板回退到自己的参考尺寸。
- 字阶 `NodeContext.typeScale`（宿主 StyleProfile 的 `typography.scale`；有限数 `(0, 4]`，可省略）：Style 展开之后、测量之前，乘到全部文字角色的 `fontSize` 上（保留四位小数），折行、布局与产物都按缩放后的度量求解。这与原生模板对 `Theme.FontScale` 的契约相同——改字阶就是重新测量、重新布局，绝不去缩放一个已求解的产物。省略或为 1 时编译结果与之前逐字节一致；子实例继承父级的字阶；设置时参与 `hashNodeContext`（未设置时不入哈希，已发布产物的 `contextHash` 不变）。

## hand-drawn 风格（阶段 3）

`style: "hand-drawn"` 展开为 `hand-drawn@v1`：

- 视觉令牌：墨色/纸底/手写字体栈；
- 空间策略：更大障碍间距、过冲余量；
- 求解效果：`roughPath` 由求解器**烘焙进 Artifact**（确定性种子 `seedFrom(context.seed, id)`），端点不动；
- 动态质感：`lineBoil` 以参数写入 `scene.style`，由后端按帧生成；
- 能力要求：`rough-path`、`stroke-draw`、`line-boil`；缺失 `line-boil` 时声明静态手绘降级。

`ResolvedScene.style` 是自描述的：

```ts
{
  stroke: 'rough', texture: 'paper', motionTexture: 'line-boil', seed: 42,
  roughPath: { amplitude: 2.5, segments: 10 },
  lineBoil: { amplitude: 1.2, cadence: 3 },
}
```

## Artifact 快照（阶段 3）

```ts
import { createFileArtifactStore } from 'semantic-node-compiler/artifacts';

const store = createFileArtifactStore({ directory: './.artifacts' });
const id = await store.save(artifact); // 内容寻址，id = artifactHash
const same = await store.load(id);     // 重新校验协议与哈希
```

- 同一 Artifact 二次保存幂等；旧文件不会被新算法覆盖。
- 加载时重算 hash，被篡改的文件报 `ARTIFACT_HASH_MISMATCH`。
- 记忆存储 `createMemoryArtifactStore()` 用于测试与进程内复用。
- 算法升级：注册 `connect@v2` 并定义 `studio-default@exp` 后，旧 Artifact 哈希与内容保持不变（见 `tests/versioning.test.ts`）。

## 编译流水线

```text
1. semantic   定义输入校验 → 结构校验 → 引用校验 → 默认值/语义名归一
2. style      在测量前解析风格（排版令牌、空间策略、动效节奏、能力）
3. context    AssetProvider.prepare + MeasurementProvider.measure（第一轮：按预判容器宽）
4. layout     v2 递归解出 group/child frame → 对最终槽宽更窄的文本按槽宽重测 → 有界重解（最多 2 次）
5. scene      expand → build（节点局部 Scene Model）
6. spatial    元素落位 → 障碍集 → connect 候选/评分 → Resolved Scene + 运动包络
7. motion     估计每个动效的 min/desired/max 帧数
8. temporal   以估计值为 Extent 解 Timeline DAG，发布全部命名 Window/Instant
9. motion     在已解析窗口内编译 Track（before/after = hold）
10. validate  空间、时间、动效与能力不变量
11. artifact  Boundary + Requirements + Diagnostics + Provenance
```

为什么动效要分 `estimate` 与 `compile`：路径长度决定 draw 时长，时长又影响时间线总长。先估计、再解 DAG、最后编译，避免隐式循环与无界迭代。

## v1 受限词表

| 类别 | 支持 |
| --- | --- |
| 元素 | `rect` / `ellipse` / `text` / `image` / `path` |
| 关系 | `connect` / `callout` / `highlight-region` / `compare-bracket`；可选 `algorithm` 覆盖；可选 `render` 设置 `strokePattern` / `markerEnd` / `crossing`；锚点 `left/right/top/bottom/auto`；路径形状 `direct/elbow-x/elbow-y` |
| 时间 | `windows[{from|until|for}]`（三者取二）、`instants[{at}]`、`extents`、`end: {op:'latest'|'earliest', refs}`、`{base, offsetFrames}`、`'start'`、`X.start/X.end` |
| 动效 | `fade-in`、`draw`，支持 `after` / `with` 糖 |
| 风格 | `default`（`default@v1`）、`hand-drawn`（`hand-drawn@v1`）；`motionMood: calm/normal/lively` |
| 子节点 | `node-instance`（`definition` + `inputs` + `frame` + 可选 `windowOffset`/`style`） |
| 算法集 | `studio-default@4`（layout / relation / temporal / motion / style 五类选择） |

`after(A.enter, B.enter)` 的语义与概念文档一致：

```text
draw.start = latest(A.enter.end, B.enter.end)
```

`after` 里的裸引用默认取 `.end`，`with` 里的裸引用默认取 `.start`。

黑盒实例事件是子节点公开边界里的窗口：`child.step.one` 是窗口，`after(child.step.one)` 取窗口 `.end`，`with(child.step.one)` 取 `.start`。定义可用 `eventPatterns`（如 `step.*`）声明动态事件命名空间；模板实际生成的同名窗口会进入子节点边界，通配引用 `child.step.*` 展开为匹配事件的联合窗口（最早 `start`、最晚 `end`）。子边界没有发布的事件名（例如 2 步 `numbered-steps` 的 `step.three`）在引用时按 `UNKNOWN_REFERENCE` 拒绝，而不是回退到第 0 帧。

## 三处协议裁决（概念文档中的硬冲突）

1. **`boundary.events` 是窗口而不是瞬时点**
   概念文档写作 `Record<string, TemporalInstant>`，但公开引用语法是 `A.enter.end`。实现采用 `Record<string, TemporalWindow>`（半开区间）；无时长的事件取 `start === end`。否则 `after` 无法表达。

2. **`connect`（语义名）与 `connector`（场景角色）分离**
   Agent 只写 `type: "connect"`，它同时是注册表键；Scene Model 里关系节点的 `kind` 是 `"connector"`。两套名字各出现一次，由归一化映射。

3. **三层风格名互不替代**
   Intent 写 `style: "default"`；注册表存 `default@v1`；Algorithm Set 是 `studio-default@4`（算法组合版本，不是风格版本）。`PlanProvenance.styleVersion` 与 `algorithmSetVersion` 分别记录。

另外：`ResolvedScene.obstacles` 不只来自调用方 `avoid`，求解器会自动纳入语义重要内容（`title` / `label` / `data` 角色），与 §10.3 一致。

## 确定性与复现

- 同一 Intent + Node Context + 定义版本 + Algorithm Set → 逐字节相同的 Artifact；测试用 `toEqual` + `artifactHash` 双重断言。
- 随机只从 `context.seed` 派生（`createSeededRandom`），不使用 `Math.random` / 时钟。
- 时间使用安全整数帧 + 精确 Rational；秒→帧支持 `round/floor/ceil/error` 四种量化，`error` 会拒绝非整帧时长。
- 资产与测量在求解前冻结为快照，带内容哈希；求解器之后只读快照。
- 公共 DTO 经过 `assertJsonSafe`：拒绝 `undefined`、`NaN`、`Infinity`、函数、bigint、类实例与环。
- 输出 Artifact 必然通过真实 JSON 往返（`serializeArtifact` → `parseArtifact` deep equal）。

## 诊断与错误模型

```ts
type CompileResult =
  | { ok: true;  artifact: NodeArtifact; diagnostics: Diagnostic[] }
  | { ok: false; errors: Diagnostic[]; diagnostics: Diagnostic[] };
```

每条诊断包含：稳定 `code`、`phase`（intent/definition/boundary/context/spatial/temporal/motion/capability/backend）、节点局部 `path`、可选 `ref`、调用方 `message`、开发者 `detail`、`degraded`。

- 硬错误绝不返回“成功但语义已改变”的 Artifact。
- 软降级（如动效压缩）成功返回，但必须留下 `MOTION_COMPRESSED` 等 warning。
- `SPATIAL_NO_FEASIBLE_PATH`、`MOTION_WINDOW_TOO_SHORT`、`ASSET_UNAVAILABLE` 等均为显式失败。

## SPI 与 Fake

```ts
interface AssetProvider {
  prepare(input: { assetIds: string[]; snapshotRef?: string }): Promise<Outcome<PreparedAssetSnapshot>>;
}

interface MeasurementProvider {
  measure(request: MeasurementRequest): Promise<Outcome<MeasurementSnapshot>>;
}

interface AnimationBackend {
  capabilities(): CapabilitySet;
  createSession(input: AnimationSessionInput): AnimationSession | Promise<AnimationSession>;
}

interface RenderBackend {
  capabilities(): CapabilitySet;
  render(input: RenderInput): Promise<RenderResult>;
}
```

`src/testing.ts`（导入自 `semantic-node-compiler/testing`）提供四个确定性 Fake，用于契约测试与 demo：

- `createFakeAssetProvider`：并发 prepare 共享快照；未知资产返回 `failed` 而不是假装就绪。
- `createFakeMeasurementProvider`：确定性字体度量，支持 Unicode/换行/空文本；真实集成必须换成与最终光栅化一致的测量器。
- `createFakeAnimationBackend`：随机 seek 同帧一致，用于验证 Track 协议。
- `createFakeRenderBackend`：缺少 requirement 时显式拒绝（`SPI_UNSUPPORTED_CAPABILITY`）。

`HostTarget` 只出现在 SPI 调用边界，永远不会进入 Artifact。

### SPI 一致性套件与外部适配指南

`src/spi/contract-suite.ts` 提供可直接在外部项目运行的一致性检查：

```ts
import { checkAnimationBackendContract, checkRenderBackendContract } from 'semantic-node-compiler/spi';

const animation = await checkAnimationBackendContract(backend, artifact);
const render = await checkRenderBackendContract(renderBackend, artifact, assetResolver);
if (!animation.ok) console.error(animation.diagnostics);
```

检查内容：

- `capabilities()` 形状；
- `AnimationSession.frameCount` 必须等于 `artifact.temporal.frameCount`，随机 seek 可重复调用；
- `render()` 返回 `{ ok, frameCount }`；失败必须带 `error`；
- 缺少 `requirements` 却宣称成功 → `SPI_SILENT_DEGRADATION`（明确禁止静默降级）。

外部适配器的最小实现路径：

1. 读取 `artifact.scene`、`artifact.temporal`、`artifact.motion`；
2. 按 `motion.tracks` 采样（片段外 `before/after = hold`）；
3. 递归读取 `result.children`（或 `ArtifactBundle.children`），用 `scene.instances[i].frame` 平移、`frameOffset` 重定位帧；
4. 按 `requirements` 检查能力，缺失时拒绝或显式降级；
5. 不要重新测量文本、不要重新猜测路径位置、不要把 `HostTarget` 写回 Artifact。

可运行的参考实现：[examples/svg-adapter.ts](./examples/svg-adapter.ts)，只依赖 `NodeArtifact` 输出 SVG，包含轨道采样、hold 语义、draw 进度、手绘 line boil 与子 Artifact 递归。

## 测试

> 测试可以直接深导入内部模块（例如 `src/semantic/compile-intent.ts`、`src/contract/*`）来验证归一化结果与类型一致性；**发布包的 5 个入口从不暴露这些内部符号**。

| 文件 | 覆盖 |
| --- | --- |
| `contract.test.ts` | Rational、JSON 安全、稳定序列化 |
| `semantic.test.ts` | 默认值、引用、定义输入、实例校验、after/with 归一、语义/求解边界 |
| `spatial.test.ts` | 320×180 与 1920×1080、**200 组 seeded 布局**、障碍、显式锚点、文本测量、图片 contain、越界 |
| `temporal.test.ts` | 依赖链、from/until/for、四种量化、环、未知引用、latest/earliest、extent/motion 时长 |
| `motion.test.ts` | estimate/compile、窗口过短、压缩降级、hold 语义、路径长度→时长 |
| `hand-drawn.test.ts` | 风格展开、rough path 烘焙、line boil 参数、seed 可重放、path 元素粗糙化 |
| `refinement.test.ts` | **P0 回归**：placed/fill 文本按最终槽宽重测换行、无宽度溢出、已放得下不重测、不可折行的单字符溢出记为 `TEXT_OVERFLOW_RECORDED`（warning）、重测有界且确定 |
| `text-overflow-grading.test.ts` | 文本溢出分级：宽度折行/高度切字形 → `TEXT_TRUNCATED`(error)；不可折的单字符宽度溢出、仅裁 leading 的高度溢出 → `TEXT_OVERFLOW_RECORDED`(warning)，detail 轴/行数/裁切判定 |
| `flash-in.test.ts` | `flash-in@v1`：estimate 边界、脉冲键严格递增、末键可见、窗口不足降级、3 次/秒可访问性上限 |
| `yellow-hand-drawn.test.ts` | 黄色手绘 Style：调色板/字体/尺寸比例/rough/line-boil 能力、节奏随 mood、与 hand-drawn 的差异 |
| `semantic-size-layout.test.ts` | **v3 验收矩阵**：16:9 / 9:16 / 1:1 下 `large` 方块居中、尺寸秩序、text scale 只约束宽度、SIZE_CLAMPED、LayoutResolver 版本替换、风格替换不改结构、flash-in 时序 |
| `intent-v4.test.ts` | v4 契约：v3 拒绝、group 归一化/parentOf、group 动效展开、path-in-group、group endpoint、between 形状、label 校验、layout guard |
| `group-layout.test.ts` | 递归 group：标题+卡片行、auto 尺寸、两级嵌套、组内 within/center、free 根、空组/溢出/深度/auto-fill 冲突、确定性 |
| `group-refinement.test.ts` | 组内文本按最终槽宽重测、`textSlots` 来源、三层嵌套无溢出 |
| `between.test.ts` | row/column 间隙、start/end、fill、嵌套组、无间隙/溢出 |
| `relation-label.test.ts` | 标签测量/锚点/避障/overlap 降级/未放置、draw 显现规则、v6 schema、确定性 |
| `chart-components.test.ts` | `bar-chart`/`sparkline`：数组输入边界、视口过小、标签/数值、确定性 |
| `style-tokens.test.ts` | spacing/radius/stroke token 解析、旧 Style 无表报错、artifact 只存数字 |
| `artifact.test.ts` | JSON 往返、hash 稳定、boundary 根视口/根 enter、requirements、provenance、坏版本/NaN |
| `snapshot-store.test.ts` | 内容寻址保存、幂等、文件存储、篡改检测、路径穿越拒绝 |
| `versioning.test.ts` | 算法升级只影响新编译、旧 Artifact/快照不变、未定义算法集报错 |
| `composition.test.ts` | 子 Artifact 嵌入、公共锚点连接、事件映射、windowOffset、重编译非拉伸、未公开锚点、内部 id、定义环、能力合并 |
| `compile.e2e.test.ts` | 端到端、确定性、seed、坏意图、测量/资产/风格/动效失败、静态 1 帧 |
| `spi.test.ts` | Fake 端口契约、随机 seek、能力拒绝、Artifact 可序列化 |
| `contract-suite.test.ts` | 共享 SPI 一致性套件：帧数、抛错、静默降级、失败无诊断 |
| `svg-adapter.test.ts` | 参考适配器：轨道采样、draw 进度、hand-drawn 纸底与逐帧抖动 |
| `layering.test.ts` | §7 依赖方向（含 5 个 API 桶）、contract 叶子性（含 contract 不导入 registry/scene）、solver 不导入后端 |
| `semantic-catalog.test.ts` | 语义声明注册：缺失主语义、同 family+name 冲突、跨 family 同名；Catalog：只发布选中版本、definition 条目/多版本发现、JSON 往返、seal 后稳定、未知 Set、目录外语义报 `INTENT_SEMANTIC_UNKNOWN` |

## 仍未包含（下一阶段）

- **真实后端验收**：至少一个真实 WAAPI 或同级动画后端、一个真实 Canvas/DOM 渲染后端、一个真实字体测量 Provider。
- **视觉 Golden**：不同时间点 PNG Golden、长文本/多障碍/Unicode/递归子节点的实际光栅化检查。
- **多折点自动绕障**：`connect@v1` 仍只枚举「直连 + 单个折点」。
- **动态重排**：逐帧运行通用布局求解器、内容驱动的自动尺寸协商。
- **跨环境一致性**：跨浏览器/操作系统/字体的像素级一致，尚未承诺。

## 已知边界

- `connect@v1` 只枚举「直连 + 单个折点」，不做多折点自动绕障；无解时返回明确诊断，不静默降级。
- 空间求解是静态布局 + 动画变换；缩放影响字号/线宽/碰撞时必须重新编译（子节点实例已按分配尺寸重编译）。
- `image` 的 `cover` 依赖后端裁剪，核心只记录 `fit` 与内在尺寸。
- 核心测试默认注入 Fake 测量器；生产必须注入与最终光栅化一致的实现（参考 `renderer/measurement.ts`），否则布局与绘制会使用两套字体度量。
- `hand-drawn` 的 rough path 已烘焙进坐标；`line-boil` 仍需后端逐帧实现，Artifact 只携带参数与种子。
