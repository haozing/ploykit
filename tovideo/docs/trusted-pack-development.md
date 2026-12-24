# 受信 Pack 开发工作流（Trusted Pack Development）

> 组件定义扩展的唯一合规路径。任意 JS 在生产渲染环境**没有执行入口**——自定义视觉要么走 free-scene 冻结（一次性、不可换肤），要么走本工作流（评审、构建、测试、注册后成为一等 Definition）。

## 1. Definition / inputs / slots / variants / boundary

一个 Definition 声明**是什么**（而非一个实例）：

| 字段 | 语义 | 要求 |
|---|---|---|
| `definitionRef` | `name@version`（如 `hero-title@3`） | name 全小写连字符；version 递增，禁止回退 |
| `inputs` schema | 实例输入的类型与取值域 | 封闭校验：未知字段拒绝、超域拒绝；无隐式 any |
| `slots` | 内容插槽声明（标题/正文/数据的分位） | 每个槽有类型与数量界 |
| `variants` | 声明的风格/视口/帧率组合 | **声明 ≠ 可用**：每个公开变体必须编译+评审通过才 `available` |
| `capabilities` | 要求的宿主能力 | `video-frame-sampling` / `video-playback` 是宿主非目标，声明即永不可用 |
| `events` | 公开事件窗口（enter/complete/…） | 半开窗 `[start,end)`，落在组件自身帧窗口内；私有事件不进契约 |
| `boundary` | 组件渲染边界（自身帧数、视口内、无外部引用） | 越界内容编译期拒绝（strictTotality） |

## 2. 注册顺序（composition root 唯一装配点）

```
composeNodePacks([yourPack], { algorithms, definitions, shapes, ... })
```

1. Pack 在 **main.go 组合根**（Go 侧）/ **compiler 装配处**（TS 侧）显式注册——运行时无隐式发现。
2. 注册顺序 = 覆盖顺序（后注册者可覆盖同名字段集），同名 DefinitionRef 重复注册直接报错。
3. 注册后 seal；运行时代码不能再生长 Definition 集。

## 3. 能力声明

- 每个能力写进 `capabilities`；宿主在 ingest 与评审两处核对。
- 未声明能力被产物 requirements 携带 ⇒ 编译拒绝（CAPABILITY_UNSUPPORTED）。
- 声明了非目标能力 ⇒ Catalog `available=false` 且原因可见。

## 4. Canonical vectors（身份对齐）

- `sourceHash = sha256(canonicalJSON(definitionRef+kind+inputs+context))`
- `styleHash = sha256(canonicalJSON(styleProfile))`（Go 零值形态：缺省字段按零值参与哈希）
- `variantHash = sha256(sourceHash + styleHash + canonicalJSON(viewport) + fps + consumerProfile)`

canonical JSON = **键排序 + ECMAScript 数字格式**（`stableStringify`）；Go 侧同一规则在 `CanonicalBundleJSON`。两侧对同一固定向量的哈希字面量必须在测试里互钉（见 `component-source.test.ts` 的 pinned literals）。

## 5. 双宿主验证

一个 Definition 必须在**两个宿主**下验证通过才算发布：

1. **Node 编译宿主**（authoring 期）：`compileComponent` 产出五件套（source/manifest/bundle/assets/review），determinism 断言（同输入字节同输出）。
2. **Go 渲染宿主**（消费期）：NodePackage v9 ingest（哈希验证）+ capx 实渲 golden（关键帧像素对拍）。

只过单宿主的 Definition 是半成品，不得发布。

## 6. Golden

- 每个公开变体至少一组关键帧 golden（默认示例 + long-text 示例；允许空输入的加 empty-state）。
- golden 变更必须在 PR 里逐帧人工过目——**不允许"顺手覆盖"**。
- contact sheet / motion strip 存 `reviews/<ref>/`。

## 7. 性能预算

| 轴 | 预算 | 超限行为 |
|---|---|---|
| 节点实例/IR | 32 | 写入即拒（E 视频预算错） |
| 场景元素总量 | 5000 | 写入即拒 |
| 投影 HTML | 128 MiB | 写入即拒 |
| 内联资产 | 512 MiB | 投影期拒 |
| 编译时长 | 5 分钟 | 取消杀进程 |

组件自身应在 60fps@1080p 下不构成渲染热点（粗测：静态 bundle 必须可被静态缓存路径覆盖）。

## 8. 发布策略

1. 编译产物 born **draft**；自动评审（能力/lineage/地面检查）裁决：PASS→published、WARN→有文本理由才 published、FAIL→rejected 不可发布。
2. 视觉证据（contact sheet / 关键帧 golden）由宿主快照车道采集；`technical PASS 但视觉 FAIL` 不得发布。
3. 发布 = 变体 `status=published`；此后该行**不可变**——任何修改产生新 hash 新行。

## 9. 弃用策略

1. DefinitionRef 版本只增不减：弃用 = 新版本发布 + 旧版本标记 `deprecated:true`（Catalog 原因列可见）。
2. 旧变体行与旧 Artifact **永不删除**（已嵌入项目的回滚依赖它们）。
3. 移除注册 = 破坏性变更：需要主版本号跳跃 + 迁移说明（已有项目按 Raw 嵌入继续渲染）。

## 生产执行边界（验收声明）

生产渲染宿主（Go + capx）**不执行任何来自组件包的 JavaScript**：NodePackage 的 bundle 是编译期展开的声明式场景文档，消费端固定 consumer 只做确定性重放；作者期 Node CLI 只运行**已注册 Definition 的模板**，ComponentSource 文档是数据不是代码。任意脚本从提交到投影的每一条路径都以结构化拒绝收场（`CAPABILITY_UNSUPPORTED` / `FREE_SCENE_REJECTED` / ingest 哈希门）。
