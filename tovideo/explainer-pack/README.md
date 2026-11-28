# explainer-pack

通用解说组件包。它拥有原本属于 `node-compiler/src/scene/explainer/` 的领域 Node Definition（叙事、媒体、数据、图解），不贡献算法、形状、转场或风格。

核心编译器只保留协议级定义（`freeform`、`card`、`bar-chart`、`sparkline`）和注册表；任何解说语义都必须由本 Pack（或其它领域 Pack）显式注册。

## 公开 API

根入口 `explainer-pack`：

- `explainerPack`：`NodeExtensionPack`，manifest 名 `explainer`，版本 `1`。
- `createExplainerDefinitions()`：返回本 Pack 拥有的 22 个 `NodeDefinition`。
- `createExplainerDefinitionRegistry()`：便捷构造器，先包含核心默认定义，再注册这 22 个定义；适用于不经过 Pack 组装、直接注入 compiler 的旧调用方式。
- 每个定义工厂（`heroTitleDefinition()` 等）与相关常量。

## Manifest / provides

```json
{
  "name": "explainer",
  "version": "1",
  "requiredProtocol": { "intent": "5", "artifact": "8" },
  "provides": ["22 definition entries"]
}
```

`provides` 只包含 `family: "definition"` 条目。本 Pack 没有 `algorithms` 选择，因此不会改变 `studio-default@4` 的算法组合。

### 定义清单

| 分组 | 定义 | 输入 |
| --- | --- | --- |
| narrative | `hero-title` | `title`（必填）、`subtitle`、`eyebrow` |
| narrative | `section-title` | `title`（必填）、`kicker` |
| narrative | `key-message` | `message`（必填）、`detail` |
| narrative | `summary` | `title`（必填）、`points`（1–5） |
| narrative | `lower-third` | `name`（必填）、`role` |
| narrative | `bullet-list` | `items`（1–8） |
| narrative | `numbered-steps` | `steps`（2–5，发布 `step.one`…`step.five`） |
| narrative | `code-block` | `code`（必填）、`language`；只读，不执行 |
| media | `image-with-caption` | `asset`（必填）、`caption` |
| media | `screenshot` | `asset`（必填）、`caption` |
| media | `video-clip` | `asset`（必填）、`fit`、`mode`（video/poster）、`poster`（poster 必填） |
| media | `device-frame` | `asset`（必填） |
| media | `picture-in-picture` | `mainAsset`、`insetAsset`（均必填） |
| media | `camera-rig` | `asset`（必填）、`kind`（image/video）、`framing`（wide/medium/close） |
| data | `metric-card` | `label`、`value`（均必填）、`delta` |
| data | `line-chart` | `values`（2–24 个非负数）、`caption` |
| data | `comparison-table` | `headers`（1–4）、`rows`（1–12，扁平字符串数组） |
| data | `timeline` | `items`（1–8） |
| diagram | `process-steps` | `steps`（2–3） |
| diagram | `flow-diagram` | `steps`（2–4） |
| diagram | `comparison` | `leftTitle`、`rightTitle`（必填）、`leftPoints`/`rightPoints`（各 ≤3） |
| diagram | `annotated-image` | `asset`、`note`（均必填） |

所有定义都使用 `additionalProperties: false` 的输入契约。数组输入是标量数组；对象数组不属于 `NodeInputSchema`。

## 组合示例

```ts
import { createNodeCompiler } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';

const context = createTestPackContext();
const report = composeNodePacksWithReport([editorialDiagramPack, explainerPack], context);

const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createFakeMeasurementProvider(),
    algorithms: context.algorithms,
    definitions: context.definitions,
    shapes: context.shapes,
  },
});
```

也可以继续使用旧的便捷入口：

```ts
import { createExplainerDefinitionRegistry } from 'explainer-pack';

const compiler = createNodeCompiler({
  services: {
    definitions: createExplainerDefinitionRegistry(),
    assets: createFakeAssetProvider(),
    measurements: createFakeMeasurementProvider(),
  },
});
```

注意：`createExplainerDefinitionRegistry()` 不会注册 `editorial-diagram-pack` 的关系算法或风格。需要 `editorial-*` 风格或 `loop-back` / `curved-connect` 时使用 Pack 组合。

## 命令

```bash
npm install
npm run build
npm run typecheck
npm test
```

## 资产规则

- 定义只接收 `asset` / `mainAsset` / `insetAsset` 等 ID 字符串，不读取文件。
- 真实资产由宿主注入的 `AssetProvider` 解析；本包不携带媒体文件。
- `camera-rig` 的 `framing` 是语义裁剪档位，不是像素裁切参数；最终裁剪由后端决定。
- 测试使用 `createFakeMeasurementProvider`，文本换行来自测量器；生产必须换用与最终光栅化一致的真实测量器。

## video-clip 静态预览

`video-clip` 默认仍输出 `video` 元素（行为不变）。静态预览（resvg/gallery）用 `mode: 'poster'` 和独立的 `poster` 图像资产替换视频，不产生 `video` 元素、不需要视频能力，也不访问远程资源：

```ts
const clip = await compiler.compile({
  specVersion: '5',
  nodeId: 'intro',
  definition: 'video-clip',
  inputs: {
    asset: 'intro.mp4',      // 正式视频
    poster: 'intro.png',     // 静态预览图（本地资产 ID）
    mode: 'poster',
    fit: 'cover',
  },
}, context);
```

poster 模式缺少 `poster` 时以 `VIDEO_CLIP_POSTER_MISSING` 失败；`mode` 省略或为 `video` 时保持原有视频输出。

## 限制

- 只提供组件定义，不提供场景工厂、Video Intent、时间线或音频计划。
- 不注册任何算法；风格扩展由 `editorial-diagram-pack` 或调用方提供。
- `summary` / `bullet-list` 等数组上限是定义契约的一部分，超出会报 `DEFINITION_INPUT_*`。
- `comparison-table` 的 `rows` 是扁平字符串数组，不表达二维单元格；复杂表格需要新的定义或领域 Pack。
