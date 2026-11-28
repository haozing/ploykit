# node-pack-sdk

节点扩展包（Node Extension Pack）的唯一组装协议。

它只负责：Pack Manifest 校验、显式注册顺序、协议与声明一致性检查、把各 Pack 的算法选择合并进一个组合 Algorithm Set。它不创建编译器、不注册默认实现、不 seal 注册表，也不提供运行时包加载。

本包**不感知任何视频宿主**：不依赖 `video-composer`，不提供转场注册表，也不包含 `transition` 语义族。视频级概念（场景顺序、转场、旁白、混音、MP4）属于宿主。

## 公开 API

根入口 `node-pack-sdk`：

- `composeNodePacks(packs, context)`：按调用方顺序注册，返回 Manifest 数组。
- `composeNodePacksWithReport(packs, context)`：同上，返回 `{ manifests, packOrder, algorithmSetVersion }` 只读报告。
- `DEFAULT_COMPOSED_ALGORITHM_SET_VERSION`：默认组合版本 `node-packs@1`。
- `PackError`：稳定的组装错误类型，`code` 以 `PACK_` 开头。
- 类型：`NodeExtensionPack`、`NodePackManifest`、`PackRegistrationContext`、`PartialAlgorithmSelections`、`AlgorithmFamily`。
- `ALGORITHM_FAMILIES`：`layout` / `relation` / `temporal` / `motion` / `style`。

子入口 `node-pack-sdk/testing`：

- `createTestPackContext(overrides?)`：创建一份全新的、未 seal 的注册上下文，包含核心默认定义、形状与算法集。

## Pack 契约

```ts
interface NodeExtensionPack {
  manifest: {
    name: string;
    version: string;
    description: string;
    requiredProtocol: { intent: '5'; artifact: '9' };
    provides: SemanticDeclaration[];
  };
  algorithms?: PartialAlgorithmSelections;
  register(context: PackRegistrationContext): void;
}
```

`requiredProtocol` 的类型由 `semantic-node-compiler` 的 `INTENT_SPEC_VERSION` / `ARTIFACT_PROTOCOL_VERSION` 推导：核心升协议时，Pack 的类型检查会失败，必须显式重新声明，而不是悄悄沿用旧值。

`PackRegistrationContext` 只暴露三个注册表：

- `algorithms`：五类算法注册表（layout / relation / temporal / motion / style）。
- `definitions`：Node Definition 注册表。
- `shapes`：Shape Definition 注册表。

上下文还可带 `baseAlgorithmSetVersion`（默认 `studio-default@4`）与 `algorithmSetVersion`（默认 `node-packs@1`）。Pack 永远拿不到编译器、Asset/Measurement Provider、转场注册表或已解析的世界。

`provides` 必须与实际注册一致。组合器在每次 `register()` 前后快照定义、形状与算法注册表，检查：

- 声明了但未注册：`PACK_DECLARATION_MISSING`。
- 注册了但未声明：`PACK_UNDECLARED_REGISTRATION`。
- 同名语义重复：`PACK_SEMANTIC_DUPLICATE`。

`algorithms` 只允许 additions/overrides，不允许删除基线选择。两个 Pack 选择同一 `family.name` 的不同版本会报 `PACK_ALGORITHM_SELECTION_CONFLICT`。组合结果写入 `algorithmSetVersion`；若同名 Set 已存在但选择不同，报 `PACK_ALGORITHM_SET_CONFLICT`。

## 组合示例

```ts
import { createNodeCompiler } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';
import { agentExplainerPack } from 'agent-explainer-pack';

const packs = createTestPackContext();
const report = composeNodePacksWithReport(
  [editorialDiagramPack, explainerPack, agentExplainerPack],
  packs,
);

const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createFakeMeasurementProvider(),
    algorithms: packs.algorithms,
    definitions: packs.definitions,
    shapes: packs.shapes,
  },
});

console.log(report.packOrder);            // ['editorial-diagram', 'explainer', 'agent-explainer']
console.log(report.algorithmSetVersion); // 'node-packs@1'
```

构造 `createNodeCompiler` 时会 seal 这些注册表；组合本身不 seal。每次编译请使用新的 Pack 上下文，因为注册表不能复用已 seal 的实例。

## 命令

```bash
npm install
npm run build
npm run typecheck
npm test
```

## 资产规则

本包不处理资产。Pack 的媒体只能通过 Artifact 中的 `AssetProvider` ID 引用；SDK 不读取文件、不解析 URL、不携带二进制。

## 限制

- 没有动态模块加载、远程包或按路径选择实现；Pack 必须在编译前显式传入并注册。
- 不做依赖图解析。`[editorialDiagramPack, explainerPack, agentExplainerPack]` 的顺序由调用方负责；顺序会进入报告，但不会自动推断。
- 不检查跨 Pack 的“运行期语义依赖”（例如某定义是否真的引用了另一个 Pack 的定义）；只检查注册与声明的一致性。
- 不提供版本选择或回滚。`algorithmSetVersion` 由组合上下文决定，同名冲突直接失败。
- 协议版本由核心常量推导；核心升级时必须重新声明并重新组合。
