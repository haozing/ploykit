# editorial-diagram-pack

跨场景的编辑图解原语。它把 Agent、MCP 与产品演示共同的“分栏、流程节点、协议节点、能力卡片、竖排标签、图标、回退/曲线连接、编辑配色”集中到一个共享 Pack，避免领域 Pack 重复实现。

## 公开 API

根入口 `editorial-diagram-pack`：

- `editorialDiagramPack`：manifest 名 `editorial-diagram`，版本 `1`。
- `editorialDefinitions()` / `editorialProvides()`：6 个定义与完整声明清单。
- 定义工厂：`comparisonSplitDefinition()`、`flowNodeDefinition()`、`protocolNodeDefinition()`、`capabilityCardDefinition()`、`verticalLabelDefinition()`、`iconDefinition()`。
- 关系算法：`createLoopBackResolver()`、`createCurvedConnectResolver()`；常量 `CURVED_CONNECT_SEGMENTS = 24`。
- 风格：`createEditorialMustardStyleExpander()`、`createEditorialMcpStyleExpander()`、`createEditorialProductStyleExpander()`，以及三个调色板/Recipe 常量。
- 布局工具：`splitColumns()`、`standardBoundary()`、`componentError()`。

## Manifest / provides

```json
{
  "name": "editorial-diagram",
  "version": "1",
  "requiredProtocol": { "intent": "5", "artifact": "8" },
  "provides": [
    "definition: comparison-split",
    "definition: flow-node",
    "definition: protocol-node",
    "definition: capability-card",
    "definition: vertical-label",
    "definition: icon",
    "relation: loop-back",
    "relation: curved-connect",
    "style: editorial-mustard",
    "style: editorial-mcp",
    "style: editorial-product"
  ]
}
```

`algorithms` 选择：

```ts
{
  relation: { 'loop-back': 'v1', 'curved-connect': 'v1' },
  style: {
    'editorial-mustard': '1',
    'editorial-mcp': '1',
    'editorial-product': '1',
  },
}
```

组合后它们进入 `node-packs@1`；基线 `studio-default@4` 的其它选择不变。

### 定义

| 定义 | 用途 | 输入 |
| --- | --- | --- |
| `comparison-split` | 两列等宽分栏，可选列标题 | `leftTitle?`、`rightTitle?` |
| `flow-node` | 圆角流程步骤卡片 | `label`（必填）、`tone`: default/accent/muted |
| `protocol-node` | 协议/枢纽节点 | `label`（必填）、`tone`: default/accent |
| `capability-card` | 标题 + 说明 + 可选图标的卡片 | `title`、`description`（必填）、`iconAsset?` |
| `vertical-label` | 逐字符竖排标签 | `text`（必填，≤12 字符）、`align`: center/start |
| `icon` | 圆形底色上的图标 | `asset`（必填）、`tone`: default/accent |

### 关系

- `loop-back@v1`：把 `algorithm: "loop-back"` 用在 `connect` 关系上，按 `preferred: above/below/left/right` 选择离开/进入侧；边距按 8 的步长递增，最多 128 次尝试，找不到不重叠路径时显式失败。
- `curved-connect@v1`：从目标公开锚点生成向外展开的三次曲线，控制点由受信算法决定，统一采样为 24 段 `SpatialPath.points`；候选顺序固定，优先避开节点内部。关系是否允许交叉由 Task 1 的 `crossing` 策略控制，不由本算法私自消除。

关系算法只产生普通 Path 点列、`strokePattern` / `markerEnd` / `crossing` 等受控字段；不增加贝塞尔后端 ABI。

### 风格

| 风格 | 背景 / 文本 / 强调 |
| --- | --- |
| `editorial-mustard@1` | 米白纸感、灰墨文本、芥末黄描边、成功绿 accent；serif、calm |
| `editorial-mcp@1` | 冷色高对比、蓝 accent；sans、normal |
| `editorial-product@1` | 中性产品配色、teal accent；sans、normal |

三种风格都通过 `StyleRecipe` 展开并做对比度检查，不修改核心 `StyleRecipe['palette']` 联合类型，也不改变结构语义。

## 组合示例

```ts
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';
import { mcpExplainerPack } from 'mcp-explainer-pack';

const context = createTestPackContext();
const report = composeNodePacksWithReport(
  [editorialDiagramPack, explainerPack, mcpExplainerPack],
  context,
);
```

在 Intent 中使用共享关系：

```ts
{
  id: 'retry-loop',
  type: 'connect',
  algorithm: 'loop-back',
  from: { ref: 'right-step-5' },
  to: { ref: 'right-step-2' },
  preferred: 'right',
  render: { markerEnd: 'arrow' },
}
```

## 命令

```bash
npm install
npm run build
npm run typecheck
npm test
```

## 资产规则

- `icon` 只接收图片资产 ID；`asset` 的像素不被运行时改色，`tone` 只影响圆形底座的描边/填充 token。
- 图标文件必须由宿主通过 `AssetProvider` 提供；本包不内置图标。
- `vertical-label` 不使用 `writing-mode` 或后端私有旋转，每个字符都是普通可测量的文本节点。

## 限制

- 只提供原语，不提供完整场景；Agent/MCP/Product 的叙事顺序由领域 Pack 决定。
- `loop-back` 的绕行边距有上限；极端拥挤布局会失败而不是静默画穿内容。
- `curved-connect` 固定 24 段采样；更平滑的曲线需要新版本算法，不在本版本参数化。
- 三种风格是固定 Palette；品牌级自定义风格应新增 StyleExpander，而不是修改本 Pack 的常量。
