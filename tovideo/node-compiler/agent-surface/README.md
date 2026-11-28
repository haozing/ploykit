# Agent Surface — semantic-node-compiler v5

给 Agent 使用者（以及写 Agent 的人）的产品面：**JSON Schema + 诊断码目录 + 可编译示例 + 可执行验证 + 最小 MCP 工具面**。

本目录独立自包含：自己的 `package.json` / `node_modules` / 脚本 / 示例。除本目录外不修改任何文件。

## 目录

```text
agent-surface/
├── README.md                       本文件
├── package.json                    独立依赖：ajv + @modelcontextprotocol/sdk
├── package-lock.json
├── intent.schema.json              v5 NodeIntent 的 draft 2020-12 严格 Schema（语义枚举由 Catalog 生成）
├── diagnostics.md                  184 个唯一诊断/异常码的目录（按 phase 分组）
├── generate-schema.mjs             从所选 Catalog 重新生成 intent.schema.json
├── verify.mjs                      可执行验收：schema + 编译 + 断言，PASS/FAIL 表
├── examples/                       12 个 intent JSON（10 合法 + 2 故意非法）
│   ├── 01-connect-fade-draw.json
│   ├── 02-document-flow-overlay.json
│   ├── 03-row-fill-split.json
│   ├── 04-image-text-icon-path.json
│   ├── 05-hand-drawn.json
│   ├── 06-explicit-timeline-windows.json
│   ├── 07-card-composition-free.json
│   ├── 10-hero-flash-yellow.json
│   ├── 11-relation-label.json
│   ├── 12-bar-chart.json
│   ├── 08-invalid-mixed-frames.json
│   └── 09-invalid-free-layout.json
└── mcp/
    ├── server.mjs                  MCP stdio server（compile_intent / validate_artifact / describe_capabilities）
    └── selftest.mjs                spawn server 的端到端自测
```

所有脚本只 import 编译器的公开入口：

```js
../dist/index.js        // createNodeCompiler（含 describeCapabilities）
../dist/testing.js      // createFakeAssetProvider / createFakeMeasurementProvider
../dist/artifacts.js    // validateArtifact / validateBundle / artifactHash / bundleHash
```

**没有任何脚本 import `../src/**`。** MCP server 会额外 import 本目录的 `generate-schema.mjs` 来生成对应 Catalog 的 Intent Schema；该生成器自身也只消费 `../dist/**`。

## 快速开始

```bash
cd node-compiler/agent-surface
npm install          # 安装 ajv 与 @modelcontextprotocol/sdk（只装在本目录）
node generate-schema.mjs # 按 studio-default@4 Catalog 重新生成 intent.schema.json（根目录需先 build）
npm run verify       # 12 个示例：schema + 编译 + 语义断言
npm run mcp:selftest # 端到端验证 MCP server（含 describe_capabilities）
```

前置条件：仓库已构建（根目录 `npm run build` 产出 `dist/`），Node ≥ 22。

当前实测结果：

```text
example                            schema        compile  notes
---------------------------------  ------------  -------  -----
01-connect-fade-draw.json          PASS          PASS     diagnostics: SPATIAL_ANCHOR_AUTO
02-document-flow-overlay.json      PASS          PASS     no diagnostics
03-row-fill-split.json             PASS          PASS     no diagnostics
04-image-text-icon-path.json       PASS          PASS     no diagnostics
05-hand-drawn.json                 PASS          PASS     diagnostics: SPATIAL_ANCHOR_AUTO
06-explicit-timeline-windows.json  PASS          PASS     no diagnostics
07-card-composition-free.json      PASS          PASS     diagnostics: MOTION_ENVELOPE_CLIPPED
08-invalid-mixed-frames.json       PASS (rejects) PASS     expected codes: INTENT_PAINT_INVALID, INTENT_UNKNOWN_FIELD, LAYOUT_FRAME_NOT_ALLOWED, PATH_LAYOUT_FORBIDDEN
09-invalid-free-layout.json        PASS (rejects) PASS     expected codes: LAYOUT_FIELD_NOT_APPLICABLE, LAYOUT_FRAME_REQUIRED

schema rule checks: 19/19 passed
12 example(s), 0 failure(s).
```

`MOTION_ENVELOPE_CLIPPED` 是**警告**：`card` 组件在 free 布局下铺满子视口，overshoot 必然被裁；这正是 `degraded:true` 的合法用法。

## Agent 使用顺序（推荐）

### 1. 先读 schema

把 `intent.schema.json` 加进工具上下文或直接作为生成约束。它会在写代码前挡掉：

- 未知字段（所有结构对象 `additionalProperties:false`）；
- 错误枚举（layout mode、role、textStyle、paint token…）；
- 非法 paint（CSS/URL/短 hex）；
- free 布局缺 `frame` / flow 布局多 `frame`；
- path 带 `size/place/frame`；
- 非 flow 布局带 `direction/align/justify`；
- duration 的四个来源同时出现等。

### 2. 写 intent

从 `examples/` 里挑最近的骨架改。最重要的 v5 规则：

| 规则 | 写法 |
| --- | --- |
| 默认文档流 | 省略 `layout`：column、gap 16、padding 24、align stretch |
| 不写坐标 | 用 `size`（`auto`/`fill`/`small`/`medium`/`large`/数值）与 `place`（`at/within/between/inset/offset`） |
| 覆盖层 | `layout.mode:"overlay"`，或 flow 中给个别子项加 `place`（会脱离流） |
| 像素逃生门 | `layout.mode:"free"` + 每个非 path 子项必须有 `frame`，且禁止 `size/place` |
| 自定位图形 | `path` 只给 `points`（节点坐标），不参与流 |
| 分区嵌套 | `type:"group"` + 自己的 `layout`（flow）；组内可用 `between` 表达“两卡之间” |
| 组合复用 | `node-instance` + `definition` + `inputs`；内置 `card`/`bar-chart`/`sparkline` 可直接用 |
| 颜色 | token（`text/stroke/accent/surface/background/muted`）或 `#rrggbb` |
| 文本 | 只写 `textStyle`（`display/title/body/label/caption`）与 `align`，不写字号字体 |
| 动效 | `fade-in`/`flash-in` 目标元素/实例/group（展开到叶子）；`draw` 目标 **relation** |
| 标注 | relation 的 `label:{text,align,side}`；标签随 draw 进度显现 |
| 语义 token | `gap/padding`: tight/normal/loose；`radius`: none/card/pill；`strokeWidth`: hairline/regular/bold |
| 时间 | `after`/`with` 糖、显式 `windows`/`instants`/`end`、`quantize` |

### 3. 本地验证

```bash
node verify.mjs                 # 全量：schema + 编译 + 断言
node verify.mjs --schema-only   # 只跑 schema 检查
```

失败退非零，输出逐例 PASS/FAIL。把新示例加进 `verify.mjs` 的 `CASES` 表即可获得回归保护。

### 4. 通过 MCP 调用

```bash
node mcp/server.mjs
```

MCP 客户端配置示例：

```json
{
  "mcpServers": {
    "semantic-node-compiler": {
      "command": "node",
      "args": ["<本仓路径>/tovideo/node-compiler/agent-surface/mcp/server.mjs"]
    }
  }
}
```

工具 1：`compile_intent`

```json
{
  "intent": { "specVersion": "5", "nodeId": "hello", "children": [] },
  "context": {
    "viewport": { "width": 960, "height": 540 },
    "frameRate": { "numerator": 30, "denominator": 1 },
    "styleRef": { "name": "default", "version": "1" },
    "algorithmSetVersion": "studio-default@4",
    "seed": 42
  },
  "assets": {
    "chart.png": { "mimeType": "image/png", "intrinsicSize": { "width": 640, "height": 360 } }
  },
  "includeArtifact": false
}
```

返回（文本 JSON）：

- 成功：`{ ok:true, nodeId, frameCount, frameRate, elements, relations, instances, windows, instants, motionTracks, boundary, assets, requirements, style, provenance, diagnostics, children }`；`includeArtifact:true` 时另带完整 `artifact` 与 `artifactHash`。
- 失败：`{ ok:false, errors:[Diagnostic…], diagnostics:[Diagnostic…] }`；`isError` 仍为 false（这是可预期的业务失败，不是工具崩溃）。

工具 2：`validate_artifact`

```json
{ "text": "<artifact 或 bundle 的 JSON 文本>" }
```

或 `{ "artifact": { … }, "bundle": false }`。返回 `{ ok, kind, hash?, diagnostics }`。JSON 解析失败返回 `ARTIFACT_INVALID_JSON`；ABI/跨字段问题返回 `ARTIFACT_*`（见 `diagnostics.md` §4）。

工具 3：`describe_capabilities`

```json
{ "algorithmSetVersion": "studio-default@4" }
```

返回：

```json
{
  "ok": true,
  "algorithmSetVersion": "studio-default@4",
  "catalog": {
    "catalogVersion": "1",
    "algorithmSetVersion": "studio-default@4",
    "entries": [
      {
        "family": "motion",
        "name": "flash-in",
        "summary": "Short pulse entrance that ends fully visible.",
        "targets": ["element", "instance", "group"],
        "implementation": { "name": "flash-in", "version": "v1" }
      }
    ]
  },
  "intentSchema": { "$schema": "https://json-schema.org/draft/2020-12/schema", "…": "与 catalog 同步的语义枚举" }
}
```

`intentSchema` 在上例中只展示形状；实际返回的是完整 draft 2020-12 Schema 对象。

- `catalog` 是所选 Algorithm Set 的完整语义目录，包含 `layout` / `size` / `placement` / `relation` / `temporal` / `motion` / `style` / `definition` 各 family 的条目；`definition` 条目由已注册 Node Definition 的 name/description/inputs/accepts 自动生成。
- `intentSchema` 是与该 Catalog 匹配的 Intent Schema：motion preset、relation type、size 刻度、placement anchor、style 名与 definition 名的枚举都由 Catalog 生成。
- 未知 Algorithm Set 返回 `{ ok:false, error:{ code:"ALGORITHM_SET_NOT_FOUND", message } }`，不会抛出工具崩溃。

> 使用期观察 `review_intent` 不在本 server 内，而由独立的 `authoring-review` MCP server 提供。这样 `node-compiler` 仓库保持自包含，不依赖兄弟目录；Agent 同时配置两个 MCP server 即可。

与 `intent.schema.json` 的关系：仓库中的 `intent.schema.json` 是 `studio-default@4` 的静态快照，由 `generate-schema.mjs` 生成；MCP 工具按请求的 Algorithm Set 用同一生成器返回对应 Schema。**Agent 必须使用所选 Catalog 发布的语义值**：写入目录外的 motion preset / relation type / size 刻度 / placement anchor 时，编译器返回 `INTENT_SEMANTIC_UNKNOWN`（若先过 Schema，则在 Ajv 枚举校验阶段失败）。`free` 布局与显式 `frame` 仍是结构逃生门，不属于 Catalog 语义值；style 名与 definition 名分别报 `STYLE_NOT_REGISTERED` / `DEFINITION_NOT_FOUND`。

## Schema 覆盖范围

已覆盖（结构规则与 `src/contract/intent.ts`、`src/semantic/validate.ts`、`src/contract/vocabulary.ts`、`src/contract/style.ts` 对齐；语义枚举由所选 Algorithm Set 的 Catalog 生成）：

- 根：`specVersion:"5"`、`nodeId`、`definition`、`inputs`、`layout`、`children`、`relations`、`timeline`、`motions`、`style`、`motionMood`；
- `layout`：`mode` 必填；非 flow 禁止 `direction/align/justify`；`gap/padding` 0..4096；
- `children`：按 `type` 的判别联合（rect/ellipse/text/image/path/node-instance），每种独立闭集；
- `size`：裸关键字或 `{width,height}`，单轴 `auto|fill|small|medium|large|number(0,16384]`；`auto`/`fill` 是结构关键字，`small/medium/large` 由 Catalog 的 `size` family 发布，是相对内容盒短边的有序档位；
- `place`：`at`（Catalog `placement` family；`studio-default@4` 为 9 锚点）、`within`、`inset`(0..4096)、`offset{x,y}`；
- `paint`：6 个 token 或 `^#[0-9a-fA-F]{6}$`；
- `frame`：x/y 有限数，width/height (0,16384]；
- `textStyle` / `align` / `fit` / `role`；
- `relations`：`type` 来自 Catalog `relation` family（`studio-default@4` 为 `connect` / `callout` / `highlight-region` / `compare-bracket`）、`from/to{ref,anchor}`、`avoid`、`avoidFrames`、`stroke`、`strokeWidth`(0,64]、`label`；`algorithm` / `render` 已在编译器契约中，但尚未写入静态 Schema 结构（见上节）；
- `motions`：`preset` 来自 Catalog `motion` family（`studio-default@4` 为 `fade-in`/`draw`/`flash-in`）、target（string|string[]）、`after/with`（互斥）、`window`（与 after/with/duration 互斥）、duration 四选一、minFrames/maxFrames；
- `style`：根与 node-instance 的样式名来自 Catalog `style` family；
- `definition`：根与 node-instance 的定义名来自 Catalog `definition` family（默认 `freeform`/`card`/`bar-chart`/`sparkline`）；
- `timeline`：windows（三选二组合、`for` 四选一）、instants、extents、end、quantize；
- `temporalRef`：整数帧、`"start"`、点分名、`{op,refs}`、`{base,offsetFrames}` 的递归 oneOf；
- 按布局模式的条件规则：free 下非 path 必须有 frame 且禁止 size/place；flow/overlay 禁止 frame；path 永远禁止 size/place/frame。

### Artifact 8/9 与关系扩展

当前协议为 Intent `5` / Node Artifact `9` / Video Artifact `1`；默认 Algorithm Set 仍是 `studio-default@4`。Artifact v8 把每条关系的渲染策略提升为必填字段：

- `algorithm?: string`（Intent 侧）：关系算法覆盖名，默认取关系的 `type`。它允许 Pack 注册 `loop-back`、`curved-connect` 等语义实现，而不新增核心关系种类。
- `render?: { strokePattern?: 'solid' | 'dashed'; markerEnd?: 'none' | 'arrow'; crossing?: 'allow' | 'avoid' }`（Intent 侧）：省略字段分别取 `solid` / `none` / `avoid`。
- Artifact 的 `scene.relations[]` 必须显式携带 `strokePattern` / `markerEnd` / `crossing`；v7 产物会被拒绝，需要重新编译。
- Artifact v9 起 `scene.style.lineBoil.algorithm` 是必填字段（当前闭集只有 `boil-polyline@v1`）；v8 产物会被拒绝。不支持该算法的后端必须显式拒绝，不能猜一个 wobble 算法。
- 虚线 dash pattern 固定为 `6 4`；箭头几何由编译器按末端切线生成，后端不得改变方向；`crossing: 'allow'` 表示有意交叉。

`intent.schema.json` 的**语义枚举**由 `generate-schema.mjs` 从 Catalog 生成。本次在 Artifact 8 升级后重新执行：

```bash
cd node-compiler && npm run build && node agent-surface/generate-schema.mjs
# generated .../intent.schema.json from studio-default@4 (48 entries)
```

生成前后文件无差异。注意：该静态 Schema 的**结构性**关系字段仍是手写快照，当前只声明 `type` / `from` / `to` / `avoid` / `avoidFrames` / `stroke` / `strokeWidth` / `label`，尚未列出 `algorithm` / `render` 以及 `callout` / `highlight-region` / `compare-bracket` 的 `target` / `text` / `preferred` / `shape`。因此：

- 直接用 TypeScript 构造 Node Intent（Pack 或应用内部）时，这些字段由编译器结构校验与类型系统接受；
- 若先把 Intent 过一遍 Ajv `intent.schema.json`，当前快照会以 `additionalProperties: false` 拒绝这些扩展字段。

补齐静态 Schema 属于结构契约变更，应在专门任务中同步 `verify.mjs` 的 schema 规则用例，不与语义枚举生成混在一起。

### 已知限制（Schema 表达不了、由编译器兜底）

1. **`inputs` 是唯一开放 map**：根 `inputs` 与 `node-instance.inputs` 按 `JsonObject` 契约允许任意 JSON 值（`additionalProperties` 指向 `jsonValue`），其键集随后由 Node Definition 的输入 schema 校验（`DEFINITION_*` 诊断）。其余所有结构对象都是 `additionalProperties:false`。
2. **跨字段数值比较**：`maxFrames >= minFrames` 无法用纯 draft 2020-12 表达；编译期报 `INTENT_RANGE`。
3. **引用存在性 / 唯一性**：`place.within`、relation 端点、motion target、timeline 引用、重复 id 由编译器检查（`UNKNOWN_REFERENCE`、`DUPLICATE_ID`、`PLACEMENT_ORDER_INVALID` 等）。
4. **业务约束**：`draw` 只能指 relation、`fade-in` 只能指元素（`MOTION_TARGET_KIND`）；free 布局的 frame 必填在 schema 中已表达，但“子项是否在 viewport 内”需要测量后才知道（`SPATIAL_ELEMENT_OUTSIDE`）。
5. **布局可行性**：`LAYOUT_OVERFLOW` 依赖文本测量/样式 `blockHeight`，schema 只能保证字段合法，不能保证放得下。
6. **定义可用性**：静态 `intent.schema.json` 的 `definition` 枚举来自 `studio-default@4` 的 Catalog（`freeform`/`card`/`bar-chart`/`sparkline`）。宿主自定义定义需调用 `describe_capabilities` 获取对应 Catalog+Schema，或重新生成静态 Schema；定义是否带 template、能否作为黑盒子实例化仍由 `DEFINITION_NOT_FOUND` / `DEFINITION_NOT_INSTANTIABLE` 等诊断给出。
7. **裸时间名**：实现的结构校验要求字符串引用含 1–2 个点（`intro.end`），裸窗口/instant 名（`mid`）会被 `INVALID_TEMPORAL_REF` 拒绝；schema 的 pattern 与实现一致。用数字帧、`X.start/X.end` 或 `{base,offsetFrames}`。
8. **样式版本**：Intent 只能写名称；版本由 Algorithm Set 决定。`STYLE_VERSION_MISMATCH` 只能由 context 校验产生。

## 示例清单

| 文件 | 覆盖点 | 期望 |
| --- | --- | --- |
| `01-connect-fade-draw.json` | 最小两矩形 + connect + fade/draw，无 frame | ok（info: 自动锚点） |
| `02-document-flow-overlay.json` | 省略 layout 的文档流 + `place.within` 覆盖标签 | ok |
| `03-row-fill-split.json` | row 流，3 列 `width:"fill"` 平分 | ok |
| `04-image-text-icon-path.json` | image（fake asset 固有尺寸）+ text + path 图标 | ok |
| `05-hand-drawn.json` | `style:"hand-drawn"` + rough path/line-boil 能力 | ok |
| `06-explicit-timeline-windows.json` | 显式 windows/instants/`end:{op,refs}` | ok |
| `10-hero-flash-yellow.json` | `size:"large"` 方块居中 + `flash-in` + `yellow-hand-drawn`，无像素输入 | ok |
| `11-relation-label.json` | 两卡 connect + `label:"改进点"`，标签落在路径中点 | ok |
| `12-bar-chart.json` | `node-instance` 用 `bar-chart` 组件渲染 4 根柱子 | ok |
| `07-card-composition-free.json` | free 布局 + 两个 `card` 黑盒子实例 + 跨实例 draw | ok（warning: 子视口 overshoot 被裁） |
| `08-invalid-mixed-frames.json` | flow 中 frame、CSS/URL paint、path 带 size、未知字段 | fail，稳定返回 4 个错误码 |
| `09-invalid-free-layout.json` | free 缺 frame、free 带 size、free 带 place | fail，稳定返回 2 个错误码 |

非法示例的期望码（精确匹配）：

```text
INTENT_PAINT_INVALID
INTENT_UNKNOWN_FIELD
LAYOUT_FRAME_NOT_ALLOWED
PATH_LAYOUT_FORBIDDEN
```

## 诊断目录

`diagnostics.md` 由 `src/**` 全量扫描生成并人工核对，覆盖：

- 184 个唯一码（含编译期诊断、Artifact ABI 校验、SPI 一致性套件、宿主接线期异常）；
- 每条含：code、severity、触发条件、path 形态、修复建议；
- 按 phase 分组：intent(28) / definition(14) / layout(6) / boundary(17) / context(14) / spatial(9) / temporal(20) / motion(9) / capability(4) / backend(8)；
- 附录说明“抛出型”异常码（`SceneError`/`RegistryError`/`RationalError`/`ArtifactError`），它们不进入 `CompileResult`。

Agent 排查顺序见文末 §12。

## 需要主进程接线的脚本 / 依赖

本目录不修改根 `package.json`。如果希望从仓库根一键使用，建议主进程在根 `package.json` 增加：

```json
{
  "scripts": {
    "agent:install": "npm --prefix agent-surface install",
    "agent:verify": "node agent-surface/verify.mjs",
    "agent:mcp": "node agent-surface/mcp/server.mjs",
    "agent:mcp:selftest": "node agent-surface/mcp/selftest.mjs"
  }
}
```

依赖只在 `agent-surface/package.json`：

- `ajv@^8.17.1`（draft 2020-12，schema 校验）
- `@modelcontextprotocol/sdk@^1.32.2`（MCP stdio server/client）

根目录不需要新增依赖。`agent-surface/node_modules` 已安装好，可直接运行；CI 里先跑 `npm --prefix agent-surface ci`（或 `install`）。

## 维护约定

1. 修改结构规则（`src/contract/intent.ts`、`src/semantic/validate.ts`）后，先 `npm run build`，再 `node generate-schema.mjs` 重新生成 `intent.schema.json`；motion/relation/size/placement/style/definition 的语义枚举禁止手改，统一从 Catalog 生成。
2. 新增诊断码后，更新 `diagnostics.md` 并重跑 §13 的统计（可用源码扫描对比）。
3. 修改公开 dist 后，根目录 `npm run agent:verify`（或本目录 `npm run verify`）与 `npm run agent:mcp:selftest`（本目录 `npm run mcp:selftest`）是回归门禁；后者覆盖 `describe_capabilities`。
4. 本目录不 import `src/**`；如验证脚本需要新能力，优先通过 `dist` 的公开 subpath 暴露，而不是绕过边界。
