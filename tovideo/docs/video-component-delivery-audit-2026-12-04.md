# 视频组件架构整改交付审计报告

> 审计日期：2026-12-04
> 审计对象：`video-component-remediation` 分支当前实现，以及实施计划、closeout、PRD/C4 与验证资产
> 审计方式：逐任务交付追踪、源码审查、真实命令验证、真实渲染样本检查
> 结论：**不予关闭整改，不建议按“21 个任务全部修复”发布或验收。**

## 0. 执行摘要

这批改动不是“没有价值”：时间采样、输出缩放、Node 公共事件、受限 HostTransform、Source/Variant 数据模型、SceneSpec 三态机、注册表和依赖注入都有实际代码，多个单元测试及真实 Chrome 用例也确实通过。

但它也不是 closeout 所声明的“全量修复完成”。审计发现：

1. **组件发布主链路当前不可达。** 正常变体没有检查项时，`AggregateStatus` 返回 FAIL，`CreateVariant` 因而总是保持 draft；即使补上正常 PASS，状态与 review 又是在首次 `PutVariant` 之后才计算，数据库仍收不到最终发布结果。替换、目录和 SceneSpec 对 published 的要求因此无法通过真实生产流程满足。
2. **存在必须立即修复的正确性与租户安全问题。** 单包导入按包内原始 key 写存储，可写其他工作区甚至覆盖同名对象；静态缓存只检查根 artifact，会把动态子 artifact 的第一帧缓存下来。
3. **原生 go-ir、资产/字体绑定、单包格式、TempoMap 与宿主动画、Motion lowering 均有断链。** 数据模型已经建立，但关键行为没有闭合。
4. **“真实视觉质量门槛”没有交付。** 组件发布不调用真实视觉评审；contact sheet 是多张 PNG 直接拼接，并非有效图像；成品评审把 renderID 当文件路径；组件库没有 `reviews/`、golden、最终 e2e 或性能报告。
5. **实际组合根没有放开主作者入口。** 没有 `WithComponentsV2` 装配，SceneSpec HTTP/MCP 永远走默认关闭；`VIDEO_NODE_STATIC_CACHE=0` 没有生产读取点；Reviewer 和节拍分析器没有接入应用服务。
6. **存在可复现的工程门禁失败。** example TypeScript 检查失败；tovideo 宿主隔离测试失败；`git diff --check` 有两个 EOF 问题。真实 DB 与 race 在本轮受环境阻塞，不能宣称通过。

### 0.1 交付判定

| 维度 | 判定 |
|---|---|
| 21 个任务 | **5 已实现 / 15 部分 / 1 缺失 / 0 无法验证** |
| 严重问题 | **P0 4 项 / P1 13 项 / P2 5 项** |
| 编译与单元测试 | 多数通过，但关键路径存在 fake 与覆盖盲区 |
| 真实渲染 | 几何、FPS、事件、HostTransform、TempoMap、简单缓存用例通过；嵌套动态与完整矩阵未覆盖 |
| 真实数据库 | 本轮无法验证；无 DSN 的测试通过不能替代 DB 证据 |
| 视觉验收 | 未形成 20 组件的证据链，不能认定具备发布质量 |
| 最终建议 | **保留方向，停止“整改完成”声明，按第 9 节顺序继续修复** |

> “已实现”表示该任务主体行为有代码和相应证据，不表示整个视频能力可发布；“部分”表示存在实现但仍有明确需求缺口；“缺失”表示验收主体未交付；“无法验证”用于当前环境无法证明的项目，不用于掩盖代码中已经能确认的缺陷。

---

## 1. 审计范围、基线与证据规则

### 1.1 Git 范围

| 项目 | 值 |
|---|---|
| 分支 | `video-component-remediation` |
| 基线 | `0e92ea91df36c3a8c1d1e593036f6d71969a3f1f` |
| HEAD | `8ced530b9afd3f73d629f82ee221ef9ef9120530` |
| 比较范围 | `0e92ea9..8ced530` |
| 规模 | 149 个文件，19,744 行新增，1,059 行删除 |
| 提交 | 23 个提交（含 merge 与记录提交），对应 21 个计划任务 |
| 初始工作区 | 仅 `docs/superpowers/` 未跟踪；实现均已提交 |

提交存在只证明“有改动”，不证明任务验收成立。本报告没有以提交标题、计划中的 `[x]` 或 closeout 的自述替代代码和实际结果。

### 1.2 审计输入

- `docs/superpowers/plans/2026-12-03-video-component-architecture-remediation.md`
- `tovideo/docs/video-component-architecture-audit.md`
- `tovideo/docs/video-capability-c4-architecture.md`
- `tovideo/docs/video-studio-product-requirements.md`
- `tovideo/docs/video-component-architecture-remediation-closeout.md`
- 上述 Git 范围内 Go、TypeScript、JavaScript、SQL、React、OpenAPI 和验证脚本

### 1.3 证据等级

- **代码证据**：从实际调用顺序、条件分支和数据流可直接确定的结论。
- **测试证据**：本轮真实执行并通过的测试；不把测试文件存在当成执行结果。
- **真实渲染证据**：capx/Chrome 实际执行结果；区分单用例通过与全矩阵通过。
- **环境未验证**：DB、race、完整视觉矩阵等没有足够证据的项目，明确标注。
- **本轮边界**：没有修改实现代码；测试生成的临时帧已检查并清理，未删除用户已有文件。

---

## 2. 问题总览

| ID | 级别 | 问题 | 直接后果 |
|---|---|---|---|
| P0-01 | P0 | 正常变体无 PASS 路径，发布状态/review 还未正确持久化 | 真实流程无法产生可用 published 变体 |
| P0-02 | P0 | 单包导入按原始 key 写资产/字体 | 可跨工作区写入或覆盖对象；跨租户重编译也断链 |
| P0-03 | P0 | 静态缓存不递归判断子 artifact 动效 | 动态子组件被冻结在第一次缓存的画面 |
| P0-04 | P0 | 发布质量门没有真实视觉证据 | “技术 PASS/视觉验收后发布”的目标未实现 |
| P1-01 | P1 | store 缺失可继续返回变体，DB/存储/评审顺序不闭合 | 可产生只有记录、没有可用产物的结果 |
| P1-02 | P1 | go-ir 原生编译与 lowering 断链 | 六个原生组件不能进入统一变体体系 |
| P1-03 | P1 | 资产/字体没有随变体生成、导入、替换和场景降低 | 旧图/旧字体、缺绑定或无法渲染 |
| P1-04 | P1 | 单包格式、完整性、大小与 HTTP 限制不完整 | go-ir 错用 Node key，128MiB 目标不可达 |
| P1-05 | P1 | TempoMap 与 NodeEvent/HostTransform/分段变体不一致 | Tempo-only 项目报错、错帧或复用错误 loop |
| P1-06 | P1 | Style/Motion 多维模型未完全进入行为层 | 换风格、换动效不能可靠地重编译出预期结果 |
| P1-07 | P1 | 资源预算只有实例数可靠，其他轴为代理或未接 | 真实 DOM/HTML/内联资产可绕过预算 |
| P1-08 | P1 | 主开关、评审、分析器和 HTTP 时间预算未正确装配 | 主入口关闭；REST 编译被 5 秒预算中断 |
| P1-09 | P1 | Reviewer 适配器本身存在证据与输入错误 | contact sheet 无效、成品评审失败、证据不可访问 |
| P1-10 | P1 | Studio/MCP/前端模型未对齐 | UI 无法完成计划中的完整组件工作流 |
| P1-11 | P1 | 组件库只有源码和弱验证，没有交付矩阵与视觉资产 | 不能称“20 个精品已发布组件” |
| P1-12 | P1 | TypeScript 与 tovideo 宿主隔离门禁失败 | 当前交付不是干净、可独立复现的工具链 |
| P1-13 | P1 | 服务拆分只完成一部分 | RenderService 只有 Cancel，上传/提交/读取仍留在 façade |
| P2-01 | P2 | 布局/替换仍有语义缝隙 | 复合元素丢窗口；组件不参与布局；替换使 synced 变 custom |
| P2-02 | P2 | 统一目录缺声明源，availability 只看部分真值 | 未编译定义不可见，视觉可用性判断不足 |
| P2-03 | P2 | OpenAPI、PRD/C4、注释和实际行为漂移 | 调用方会按不存在或不完整的契约开发 |
| P2-04 | P2 | 测试与 closeout 存在自我确认和过度关闭 | 绿色单测不能覆盖真实链路，关闭声明失真 |
| P2-05 | P2 | 两处 `git diff --check` EOF 错误 | 工作区未满足基本提交卫生 |

下面逐项给出证据、影响、复现方式和修复要求。

---

## 3. P0：阻断发布的问题

### P0-01 组件发布状态机实际上不可达，且最终状态未持久化

**代码证据**

1. `example/internal/video/app/component_service.go:250-268` 先执行 `AggregateChecks`，再依据 `RequirePublishable` 决定状态。
2. 对正常、无 degraded 的变体，`example/internal/video/app/review.go:209-225` 不产生任何检查项；`AggregateStatus` 在 `example/internal/video/app/review.go:46-64` 明确把空检查列表判为 FAIL。
3. 因此正常编译也进入 `derived.Status = VariantStatusDraft`。`GoReviewer` 在 `example/internal/video/adapters/review/review.go:45-53` 另行添加了 `AUTOMATED_PASS`，但 `CreateVariant` 并没有调用它。另一个同源问题是，`CreateVariant` 在 `:198-203` 得到带 hash 的 `stored` 后，`:250` 仍把调用方原始的 `source` 传给检查；API 允许省略的 `sourceHash` 会因此被误报为 lineage 缺失。
4. 即使之后把 PASS 路径补齐，`component_service.go:227-229` 已先调用 `PutVariant`，review/status 到 `:250-268` 才设置。
5. `example/internal/video/adapters/components/pg_store.go:220-250` 使用 `ON CONFLICT DO NOTHING`，重复调用也不会更新 review 或状态。
6. `component_service.go:260-268` 对 WARN/FAIL 都保留 draft，没有 FAIL→rejected；仓库中也没有生产 WARN override 的输入和更新路径。
7. `Replace` 在 `component_service.go:395-399` 只接受 published；`component_catalog.go:152-158` 同样只把 published 列为可用。

**影响**

- 当前不是“未经评审的组件被自动发布”，而是**所有正常编译结果都停在 draft**，真实 `CreateVariant → Replace/Catalog/SceneSpec` 无法闭环。
- 简单修复空列表 PASS 后，如果不同时调整持久化，响应对象和数据库会继续分叉。
- `component_service_test.go:145-167` 的 fake 固定存 draft，`:436-452` 又绕过正常流程直接塞 published fixture，恰好掩盖了这两个问题。

**最小复现**

用真实 PGStore 调用一次无 degraded 的 `CreateVariant`，再按返回 ID 重新读取：返回和数据库都不会是 published，review 也不是最终报告。整个 `CreateVariant` 的单元 fake 无法证明真实 SQL 行为。

**修复要求与必要测试**

- 先让编译和真实评审完成，再一次性写入最终状态；如果必须先建 draft，增加独立的、带状态前置条件的 `ReviewAndPublish` 仓库操作，而不是复用 `DO NOTHING` upsert。
- 幂等重放必须读取并返回数据库完整行，不能用刚计算的内存状态冒充已存状态。
- FAIL 必须持久化为 rejected；WARN override 必须同时持久化理由和报告，并有权限与审计。
- 新增真实 PostgreSQL 测试：PASS 发布并回读、FAIL 拒绝、WARN 无理由/有理由、同 hash 重放、发布失败后存储补偿、发布后 Replace。
- 保留“draft/rejected 不可嵌入”的反向测试。

### P0-02 单包导入可跨工作区写入，资产没有真正重绑

**代码证据**

- `example/internal/video/app/component_bundle.go:158-176` 只重绑 source/variant 的 workspace 和 Node key。
- `component_bundle.go:206-218` 却直接使用输入包的 `a.Key`、`f.Key` 调用 `store.Put`，没有当前工作区前缀校验，也没有重新派生 key。
- `verifyBundleBytes`（`:227-254`）只校验 base64、部分大小和 SHA，不校验 key 的租户归属。
- `platform/storagex/local.go:113-150` 对合法 key 通过原子 rename 写入；不同租户的合法前缀并不是存储后端的权限边界，同名对象可被替换。
- `Source.Context.Assets` 中原来的资产 key 没有随工作区重写，因此即使导入没有越权，后续按 source 重编译也会引用旧租户 key。

**影响**

一个有组件导入权限的工作区成员，可提交含 `video/<其他工作区>/...` 的包并写存储。文件读取授权可能随后挡住读取，但不能抵消对象被写入或覆盖的风险。导入后的“可重编译源码”也不是自包含的。

**修复要求与必要测试**

- 忽略输入包中的租户路径，根据当前 workspace、资产 ID、内容 SHA 重新派生所有 key；同步重写 source context、artifact 绑定及必要的引用。
- 拒绝外部 URL、路径穿越、冲突 assetID、同 ID 不同内容，以及任何未能完成重绑的包。
- 资产写入与 `video_asset` 授权登记必须形成可恢复的完整流程。
- 测试外国 key、同名已有对象不被覆盖、`../`、反斜杠、URL、重复 ID、跨租户重编译、失败后的重放与清理。

### P0-03 静态缓存会冻结动态子 artifact

**代码证据**

- `example/internal/video/app/node-consumer.js:300-303` 的 `isStaticBundle` 只看当前 artifact 的 `motion.tracks`。
- `:447-455` 在根 artifact 满足条件时直接命中缓存；`:465-489` 才递归渲染 `children`；`:499-501` 把包含子树的整张 SVG 缓存。
- 因此“根无 tracks、子有 tracks”的组合会被误判为静态，后续帧复用第一次渲染的子画面。

**影响**

这是实际画面错误，不是性能偏差。随机 seek 虽然“确定”，但确定地显示错误帧。

**现有测试为何没发现**

`example/internal/video/testdata/node_static_cache_capx_test.go:70-81` 只是同一份文档渲染两次，两次都走默认缓存开启；没有根静态/子动态矩阵，也没有真正比较 `VIDEO_NODE_STATIC_CACHE=0` 与开启结果。

**修复要求与必要测试**

- 只有根和全部后代都无 motion tracks 才能缓存整棵树；否则在正确的子树边界缓存或不缓存。
- cache key 还应覆盖影响输出的资产绑定，而不仅是 bundleHash/background/font/viewport。
- 新增根静态+子动态、根动态+子静态、多层嵌套、不同资产绑定、0/30/90 帧和随机 seek 的像素对拍。
- 真实执行缓存开/关对照，并直接断言 builds/hits，而不是只比较两次缓存开启的结果。

### P0-04 “真实视觉评审后发布”没有实现

**代码证据**

- `ComponentService` 没有 Reviewer 字段；`component_service.go:250-268` 只做 lineage、capability 和空的 ground 检查。
- `example/internal/video/adapters/tovideo/compiler.go:384-395` 虽收集了 CLI review，但 `CreateVariant` 不把它用于发布判断；CLI 又在 `tovideo/node-compiler/scripts/compile-component.mts:167-175` 明确写入 `visualEvidence: deferred-to-host`。
- `example/internal/video/app/review.go:144-185` 没有文本实际溢出、safe area、对比度、缺字、字幕重叠、闪烁或空白帧检查。
- `tovideo/component-library/reviews/` 不存在，20 个组件没有逐变体视觉评审记录。

**影响**

当前发布死锁反而掩盖了质量门缺失。如果只修复 PASS 与状态持久化，而不接真实评审，就会立刻变成“无视觉证据也可发布”。两种状态都不能接受。

**修复要求与必要测试**

- 组件、场景和成片都必须有与 sourceHash/variantHash/renderID 对应的真实图像证据。
- 发布至少要求编译契约、宿主能力、真实图像检查以及人工/Agent 视觉结论；技术 PASS 不能替代视觉 PASS。
- 缺证据、证据不可读、证据生成失败必须 FAIL，不能静默降级为 PASS/WARN。
- 用一组故意文字溢出、低对比、缺字、空白帧、闪烁和节拍漂移的样本验证门禁确实会拒绝。

---

## 4. P1：主要功能与工程缺陷

### P1-01 store nil 与产物落库顺序不闭合

`component_service.go:114-118` 的注释声称 store nil 会拒绝，`:237-244` 却只在 `s.store != nil` 时写 bundle/manifest，缺失时继续评审和返回。之后 `Replace` 在 `:410-412` 才拒绝，形成“创建看似成功、实际无法使用”的结果。

此外，DB 行先于 artifact 和最终评审写入，存储失败后虽有 draft 可修复的思路，但当前 upsert 不更新状态/评审，无法形成可靠恢复闭环。

**要求**：node-bundle 缺少 store 时在编译或任何 DB 写入前失败；明确 draft→artifact→review→publish 的状态和补偿顺序；测试 nil store、bundle 写失败、manifest 写失败、重放修复和并发同 hash。

### P1-02 原生 go-ir 编译与场景降低没有接上

- `example/internal/video/adapters/tovideo/compiler.go:156-164` 对 `ComponentNative` 无条件返回 `E_COMPONENT_COMPILER_UNAVAILABLE`，仍写着“pending Task 10”。
- `component_service.go:214-219` 只保存 IRSnapshot，`:237-244` 只对 Node bundle 写存储，没有写 go-ir 的 IR 与 variant manifest。
- `example/internal/video/app/scene_spec.go:372-394` 对所有已发布变体都读取 NodePackage manifest 并创建 `NodeRef`，没有 go-ir 分支。
- `LowerScene` 虽在 `layout_registry.go:120-185` 能生成 IR，但没有形成 native ComponentSource→go-ir Variant→SceneElement 的可复用闭环。

**要求**：实现独立的 native compiler，不调用 Node CLI；写 canonical IR、`.variant.json`、hash 与评审；SceneSpec 按 ArtifactKind 分别降低 go-ir 和 node-bundle，并做字节与视觉兼容测试。

### P1-03 资产和字体没有随变体正确流转

- `CompiledVariant`（`component_service.go:68-82`）没有资产/字体清单与绑定字段。
- CLI 产生 `assets.json`，但 `adapters/tovideo/compiler.go:344-395` 只读取 bundle、manifest 和 review，忽略资产清单。
- `CreateVariant` 只写 bundle/manifest；导出没有从 NodeRef/绑定清单收集资产和字体；`Replace` 在 `:482-487` 明确保留旧 `Assets`/`Fonts`；`lowerComponentInstance` 在 `scene_spec.go:377-392` 完全没有设置它们。

**影响**：替换可能保留旧图片/旧字体；新嵌入的组件即使 hash 正确也可能缺绑定；NodePackageLoader 最终可能拒绝，或者更糟的是显示错误资产。

**要求**：把 artifact 所需资产/字体及其 tenant binding 纳入编译结果、不可变变体元数据和包协议；替换时重新验证并绑定，不能无条件沿用。不同资产时必须重新生成一致绑定或明确拒绝，测试图片、字体、递归子 artifact 和跨租户场景。

### P1-04 单包导入导出仍不满足协议与安全约束

`example/internal/video/app/component_bundle.go` 存在以下独立问题：

1. `:111-125` 导出用 NodeBundleKeys 和 `||` 混合两种 artifact；go-ir 只填 manifest，没有完整 artifact。
2. `:175`、`:195-205` 导入一律使用 NodeBundleKeys，把 go-ir 也当 NodePackage 上传。
3. `MaxBundleBytes`（`:26-28`）没有实际累计检查；`readStoreObject`（`:256-263`）读到 cap+1 后不检查长度，大小限制失效。
4. `verifyBundleBytes` 没有复算 manifest/bundle 的 semantic hash 与 raw SHA，也没有严格验证编译 manifest。
5. 多变体只有一个 manifest/bundle 文档且存储固定取第一变体，协议不支持可靠的多变体包。
6. 导入没有 nil principal 防护，也没有真正的重新评审。
7. `example/cmd/app/main.go:1716-1717` 的 body 豁免只含 `/api/video/assets` 和 `/api/video/nodes`，组件导入仍受默认 1MiB 限制，无法交付计划的 128MiB 单包；`:1770-1776` 也没有大 body 对应的时间档。

**要求**：按 ArtifactKind 设计版本化包；每变体独立 artifact；完整校验 SHA、tenant key、单项与总大小；限制解码和落盘顺序；为 import 配置单层 body/timeout 策略，而不是嵌套限制。

### P1-05 TempoMap 没有统一所有时间消费者

至少有三条断链：

1. **NodeEvent moment**：`example/internal/video/app/tempo_map.go:143-171` 对 Moment 只取 `m.Bar/m.Beat`，不处理 `m.NodeEvent`。`ir.go:1483-1525` 又只验证旧 `ir.Beats.Moments`，不验证 Tempo moments。Tempo-only 的节点事件可能落到 segment 起点，而不是公共事件帧。
2. **HostTransform**：`example/internal/video/app/host_transform.go:259-264` 先要求 `ir.Beats != nil`，再调用 `BeatFrame`。Tempo-only 场景即使 `BeatFrame` 本身支持 Tempo，Host 的 atBeat 仍被拒绝。
3. **分段 loop 变体**：`tempo_map.go:20-24` 注释提到 `ComponentInstance.Segment`，但 `scene_spec.go:95-105` 的实际结构没有该字段，lowering 也没有按 segment 查找/重编译变体。Style.Motion.Tempo 参与 hash 不等于执行链已实现。

**要求**：所有节拍入口共用 `ResolveTempo/BeatFrame`，Tempo moments 做完整校验；删除 Host 对旧 grid 的硬依赖；落实 segment 身份与重编译。新增 Tempo-only Host、Tempo moment 驱动第二节点、非法/循环事件、不同 BPM loop 不复用的测试。

### P1-06 Style/Motion 分离主要停留在 DTO 和 hash

- `native_style.go:238-253` 的 `RequiresNativeRelayout`、`RequiresMotionRecompute` 只有标记函数，没有驱动实际执行。
- `scene_spec.go:312-317` 只应用 Visual/Typography 的部分字段，未把 Motion.Enter/Exit/Easing/DurationFrames 降为动画；Layout tokens 也未成为通用布局输入。
- `scene_spec.go:319-394` 只按调用方给出的 `variantID` 读取，没有按计划根据 Style/Viewport 查找或创建新 Variant。
- `template/builtin_layouts.go:47-65` 主要使用 `Style.Name` 重新跑模板，不能证明任意 StyleProfile tokens 都能切换。

**影响**：Content/Placement/Style/Motion 在结构上可分开填写，但修改 Motion 可能只是改 hash，并不改变视频；换比例和换肤仍需要人工编译、挑选变体 ID。

**要求**：定义并实现四个维度的 lowering 顺序；排版必须重测重排，动效必须重算时间窗口，Node 变体必须自动查找或创建，并保证旧变体不变。

### P1-07 资源预算没有覆盖声明的真实资源

- `node_budget.go:42-55` 用 `10 + FrameCount/10` 估计 DOM 元素，时长不是元素数的可靠代理。
- `:97-105` 的 HTML 只计算 IR JSON 长度，不是最终投影 HTML；`projector.go` 没有对应的预算统计调用。
- `MaxInlineAssetBytes` 没有生产数据流支撑；计划中“128MiB+1 HTML、512MiB+1 内联资产在 Chrome 前拒绝”未实现。
- `closeout` 自身也承认这些轴未接，不能同时把 F-08 关闭。

**要求**：在 NodePackageLoader/Projector 的实际递归展开、payload 和内联位置累计真实值，提交时尽早拒绝，投影时再做权威硬门。补充四个阈值边界及嵌套包测试，并保存实际性能报告。

### P1-08 组合根与请求预算使主路径不可用

- `ProjectService.ComponentsV2On` 在 `scene_spec.go:416-418` 对 nil 默认 false；`example/cmd/app/main.go:1293-1398` 没有 `WithComponentsV2` 调用。因此即使设置 `VIDEO_COMPONENTS_V2=1`，SceneSpec HTTP/MCP 仍关闭。
- `projector.go:183-192` 只有 `staticCacheDefault=true`；注释提到的 `WithStaticCache` 不存在，仓库中没有 `VIDEO_NODE_STATIC_CACHE` 的生产读取。
- 没有生产 GoReviewer、Reviewer 接口注入或评审 API；`adapters/beat` 只在适配器与测试中出现，没有应用服务和组合根调用。
- `adapters/tovideo/compiler.go:205` 用请求 context 派生 5 分钟编译预算，但 `main.go:1770-1776` 没有 `/api/video/components/compile` 超时档，REST 默认 5 秒会先取消真实编译。现有 Node 编译测试单例约 7–11 秒，说明这不是理论边界。

**要求**：集中完成开关、Reviewer、分析 provider、静态缓存配置装配；编译路由设置与作者期任务一致的独立超时和取消语义，不能用异步任务的名义掩盖请求被中止。

### P1-09 Reviewer 实现存在多处实质性错误

- `adapters/review/review.go:43-63` 的 ReviewComponent 不生成任何图像，`VariantLookup` 没有实际用途。
- `:146-169` 把多张 PNG 字节 `append` 到同一数组，宣称 contact sheet；拼接结果不是一个合法 PNG，也没有缩放或拼图。
- `:93-97` 快照或写证据失败被忽略；`:119-124` 写证据失败也被忽略。
- `ReviewRender` 在 `:103-139` 只取 0.5s 和 1.0s，不是首/中/尾帧；还把 renderID 直接交给 `ExtractFrame`。真实实现 `render/snapshot.go:435-448` 的参数是视频文件路径，并不会按 renderID 查询 output key。
- `video/review/<id>/...` 不含 workspace 前缀，也没有生产 `EvidenceStore` 或授权登记，无法满足现有文件访问规则。

**要求**：用真实图像合成库生成有效 contact sheet/motion strip；先按租户与 render 记录解析 output key；失败关闭；证据注册到当前租户可授权读取的位置；用真实 PNG 解码和 MP4 验证，而非 `[]byte("frame-png")` fake。

### P1-10 Studio、MCP 和前端类型并未对等

`VideoComponentsPage.tsx` 的实际 API 调用只有 list、replace、adopt（`:35`、`:44`、`:59`）。页面只有目录展示和手填 project/element/variant ID 的替换表单，没有：

- 单包导入/导出；
- Source/Style/Viewport/FPS 编译；
- 恢复旧变体；
- contact sheet/motion strip/ReviewReport；
- SceneSpec 内容、Placement、Style、Motion 分区编辑；
- Studio 编辑页完整 lineage。

`example/web/src/api/components.ts:190-197` 没有传 restore；`example/web/src/api/video.ts:42-61` 的 VideoElement 仍只有 image/text/shape，没有 NodeRef、Role、HostTransform；`:166-175` 没有 `output_mode`。后端 `handleGet`（`adapters/http/routes.go:159-167`）也不返回 sourceStatus/sceneSpec，页面无法可靠初始化三态提示。

MCP 侧虽有工具注册，但发布状态、主开关和 go-ir 问题使其不能形成对等闭环；SceneSpec 还以 JSON 字符串传递，增加 Agent 使用成本。

### P1-11 组件库不是计划要求的已验收组件库

`tovideo/scripts/verify-component-library.mts` 本轮确实输出 `VERIFY OK: 20/20 entries verified`，但脚本只证明：

- 20 个 manifest 条目和 source 文件存在；
- Node/free-scene 的第一种风格、第一种视口、默认输入可编译/冻结；
- native 只有非空 templateKey，未调用 Go lowering 或实渲；
- 没有持久化每个变体的 bundle、preview、review 或 golden。

它没有验证双比例、双风格、long-text、empty-state、真实发布状态或视觉质量。`strictTotality` 只是 manifest 字段，并未作为该验证流程的严格开关覆盖所有断言。

另外：

- `component-library/nodes/hero-title/source.json:3` 是 `hero-title@`，不是完整可重编译 DefinitionRef；验证脚本在 `:197-204` 临时改写版本，证明的是“改写后的输入可编译”，不是原始 source 可直接重编译。
- `manifest.json` 的 chart 项 `kind=native` 却指向 `nodes/bar-chart/source.json`，被 native 分支跳过真实编译。
- 计划中的若干条目用“最近邻”替代，且额外引入 metric-card；应明确这是范围变更，而不是原清单逐项交付。
- `reviews/`、`final-e2e-report.json`、`final-performance-report.json` 均不存在。

**结论**：可称“20 份源码条目和初步编译检查”，不能称“20 个有双比例变体、视觉证据并已发布的精品组件”。

### P1-12 当前工程门禁存在两个真实失败

1. **example TypeScript 失败**
   `example/web/src/pages/VideoStudioListPage.tsx:531-533` 给 Button 传 `asChild`，但当前 Button 类型不支持。实际 `npm run check` 返回 TS2322。Vite build 成功不能替代 typecheck。项目已有 Base UI `render` 写法可参考 `VideoStudioPage.tsx:817-822`。
2. **tovideo 宿主隔离失败**
   `npm run verify:host-isolation` 中 67 个测试文件通过，新增 `component-source` 与 `component-variants` 两个文件失败，原因是无法解析 `node-pack-sdk`。`node-compiler/scripts/lib/component-source.ts:37-52` 依赖 node-pack-sdk、explainer-pack、measurement-resvg、assets-local-svg、free-scene，但 `node-compiler/package.json` 没有这些独立交付依赖。

这不一定要求脚本退回“core 零依赖”，但必须把作者期组合工具放到有明确依赖的独立工具包，或调整隔离测试和交付边界，不能靠 monorepo hoisting 偶然成功。

### P1-13 服务拆分和全局配置治理未完全达到计划

正面证据：架构测试确认 app 不再直接 import quota/render，HTTP/MCP 不直调 render；默认和 capx 双构建通过；runtime、CancelRegistry 注入已落地；`main.go:1452-1485` 统一了渲染停止窗口，`VIDEO_RENDER_ENABLED` 也已独立。

但：

- `render_service.go` 只有 Cancel；SubmitRender 仍在 `service.go:986-1090`，GetRender/ListRenders 在 `:1177-1250`，上传仍在 `:1343` 起。
- Asset/Catalog/Word 服务多是对 parent 的包装，ProjectService 仍有 1520 行，并非计划所述仅保留轻量兼容 façade。
- `projector.go:192` 新增 `staticCacheDefault` 包级变量，且没有实例化配置。
- 架构测试只禁止特定变量名，不能代替对状态生命周期的审查。

**要求**：完成 RenderService 提交/查询/取消职责迁移，明确 façade 转发；配置通过 Projector 实例注入，保留 DB 为跨实例真值。

---

## 5. P2：语义、目录、文档与测试卫生

### P2-01 布局与作者源仍有缝隙

- `layout_registry.go:173-180` 展开复合元素时复制 Motion，却没有复制原 SceneElement 的 StartFrame/EndFrame，窗口会变成全时长。
- `applySceneLayouts` 只处理 `spec.Elements`，Components 不在布局模型中；ComponentInstance 仍要求 X/Y，Agent 仍需处理像素位置。
- Replace 通过通用 raw `Mutate`，`service.go:528-537` 会把 synced 项目改为 custom。一次正常组件替换后，后续 SceneSpec 重编译被迫先 Adopt，作者源没有同步更新 variantID。

建议把组件实例纳入 Placement/Slot 语义；替换应通过 SceneSpec 事务同步 spec+IR，或提供明确的受控语义 mutation，而不是把正常组件操作当专家 raw 修改。

### P2-02 统一目录缺声明定义和完整可用性判断

`component_service.go:544-547` 用 `NewComponentCataloger(s.repo, nil)`，没有注入 native registry、tovideo describeCapabilities 或 free-scene 定义。因此目录主要来自数据库已有变体，未编译的公开 Definition 不可见。`summarizeVariant` 只看 published 和非目标能力，不检查真实 review 或存储完整性。

应与不可变 Definition 目录连接，所有公开变体显示 available/unavailable 的真实原因，包括未编译、缺 artifact、评审失败、视觉未验收与宿主不支持。

### P2-03 契约与文档仍漂移

- OpenAPI 只有路由完整；`VideoComponentVariant`（`docs/openapi.yaml:6872-6899`）缺 IRSnapshot、Review、ReviewOverrideReason；没有完整 ReviewReport/StyleProfile/NodeEvent/HostTransform/TempoMap schema；RenderParams 缺 output_mode；SceneElement.type 还限制为 image/text/shape，未覆盖注册复合元素。
- `api-index.md`、`api-conventions.md` 没有本次 SceneSpec/组件工作流说明。
- `VideoComponentsPage.tsx:1-10` 的头部宣称导入、编译、恢复、评审等能力，页面实际没有。
- `routes.go:71-78` 同时保留“11 routes”和“14 contract routes”的旧注释，实际挂载远多于此。
- `platform/capx/renderer.go:81-82` 仍写“只有 snapshot 设置 Scale，render pipeline 为 0”，与当前 render pipeline 不符。
- PRD `:1575-1577` 仍把停止窗口和独立 capx 开关列为待办，`:1627` 又把独立 capx 开关列为候选，和当前 main 实现及新增用例互相矛盾。
- closeout `:278-282` 的“全部门禁/21 任务关闭”与自身 `:281` 承认的未执行视觉矩阵冲突，也与本轮真实失败冲突。

### P2-04 测试设计与 closeout 存在自我确认

主要盲区：

- fake repository 固定 draft，替换测试又直接构造 published；
- 没有真实 PG 的 CreateVariant→回读→Replace；
- bundle 测试只检查 workspace 字符串和 Node key，没有检查实际资产 key 是否重派生；
- Review 测试用普通字节冒充 PNG，未解码 contact sheet；
- 静态缓存测试没有做真实开/关或嵌套动态对照；
- Tempo 测试没有 Tempo-only Host 或 Tempo moment NodeEvent；
- UI 测试标题提“导入→编译→替换”，实际只有目录、替换和 adopt；
- closeout 将未执行的事项列为遗留限制，却仍勾选整个最终矩阵。

建议 closeout 只记录可复跑结果；每项“已实现”同时列出代码证据、真实执行、环境限制和未覆盖范围，不再把任务提交等同于验收通过。

### P2-05 基本提交卫生未通过

实际 `git diff --check 0e92ea9..HEAD` 返回：

- `example/internal/video/adapters/beat/analysis_test.go:234: new blank line at EOF`
- `example/internal/video/app/layout_registry_test.go:81: new blank line at EOF`

本轮测试产生的 `example/internal/video/testdata/node-event-choreography/` 已在检查后清理；没有发现 golden 被本批修改。

---

## 6. 21 个实施任务逐项交付矩阵

| 任务 | 判定 | 已有实现与证据 | 未关闭项 |
|---|---|---|---|
| T1 基线/TimeContract | 部分 | 两种窗口、采样 FPS、NonGoals DTO 与测试存在 | TemporalAnchor 未落地；跨消费者契约仍有 T14 缺口 |
| T2 输出几何 | 已实现 | inherit/scale/reflow、capx 编码尺寸；Half/Double 实渲通过 | AspectReject 的 DB 无扣费/无 job 本轮未验证；旧注释待修 |
| T3 FPS 重采样 | 已实现 | SamplingPlan；24/30/60fps 实渲与关键动作通过 | MCP/前端字段说明归入 T18/T20 未补齐 |
| T4 Source/Variant 模型与存储 | 已实现 | DTO、canonical hash、1012、tenant SQL、防御性拷贝存在 | 本轮真实 DB 未复验；下游发布更新机制仍需另建 |
| T5 作者期编译 | 部分 | Node/free-scene CLI、五文件、固定 argv、22 个测试通过 | go-ir 未实现；资产清单未接；发布链路断；宿主隔离失败 |
| T6 替换/回滚 | 部分 | published/tenant/版本/manifest 门、restore 审计与 fake 测试存在 | 真实 published 无来源；资产保留错误；synced 变 custom |
| T7 Node public events | 已实现 | 公开事件校验、反伪造、原生/第二节点/字幕实渲通过 | TempoMap moment 的整合归 T14，仍有缺陷 |
| T8 HostTransform | 已实现 | 三轴、profile、确定性采样、负向 seek 实渲通过 | Tempo-only atBeat 归 T14；profile 目前只有默认全局值 |
| T9 StyleProfile | 部分 | Role、显式覆盖、Node StyleRef、hash 和部分 token 校验存在 | Typography/Layout/Motion 未完整执行，不是可验证换肤闭环 |
| T10 SceneSpec | 部分 | legacy/synced/custom、Adopt、事务和 deep clone 存在 | 主开关未接；go-ir 不支持；不自动创建变体；replace 不同步 spec |
| T11 Element/Layout Registry | 部分 | 注册/密封、六模板 parity、badge/two-column 示例存在 | go-ir variant 未输出；复合元素丢窗口；组件不参与布局 |
| T12 目录与单包 | 部分 | 目录 DTO、导入导出 API、部分 SHA/租户 SQL 存在 | 跨租户 key、go-ir 混用、大小限制、定义源和 HTTP body 均不完整 |
| T13 Agent 双通道/Pack | 部分 | plan/compile/freeze 工具和受信 Pack 文档存在 | 主开关关闭；freeze 成功链未验；Motion/Beat 输入缺；工具隔离失败 |
| T14 TempoMap/分析 | 部分 | 多段 BPM/变拍、energy-v1、远程适配器、Tempo 实渲存在 | NodeEvent/Host/segment 断链；无生产装配；600 秒截断未标 WARN |
| T15 视觉评审 | 部分 | ReviewReport、PASS/WARN/FAIL 纯函数和部分 fake 测试存在 | 无真实组件视觉评审；状态机不可达；contact sheet/成品输入/证据授权错误 |
| T16 预算与静态缓存 | 部分 | 实例数上限、简单缓存对照和预算错误码存在 | 子动态冻结；DOM/HTML/inline 轴未接；无开关与性能报告 |
| T17 服务拆分/DI | 部分 | 依赖方向、双 build tag、CancelRegistry、生命周期改进通过 | RenderService 只有 Cancel；上传/提交/读取未迁完；配置仍有包级变量 |
| T18 Studio/MCP 对齐 | 部分 | API 封装、目录/替换/Adopt 页面与 4 个页测存在 | 多数工作流未做；前端模型缺 Node；TypeScript 检查失败 |
| T19 20 个精品组件 | 部分 | 20 份 source、两种 style、初步编译脚本通过 | 无双比例矩阵、长文本、artifact、golden、review、发布与视觉验收 |
| T20 API/文档/closeout | 部分 | OpenAPI 路由 185/185；C4/PRD 增加新章节 | 字段 schema 不全；多文档漂移；closeout 关闭声明不真实 |
| T21 全量验收与关闭 | 缺失 | 本轮已补充大量单测和部分实渲 | final e2e/perf 报告缺失；DB/race/视觉未闭环；多个真实门禁失败 |

**覆盖率说明**：5/21（23.8%）任务主体实现，15/21（71.4%）部分实现，1/21（4.8%）验收任务缺失。这个数字不是代码覆盖率，也不代表可发布比例；P0/P1 未清零前不能把“部分实现”累计成“整改完成”。

---

## 7. 原始审计问题与关键能力追踪

### 7.1 F-01—F-12

| 编号 | 判定 | 审计结论 |
|---|---|---|
| F-01 FPS | 已实现 | 采样与源时钟分离，24/30/60 实渲通过；外部字段文档仍需补齐 |
| F-02 几何 | 已实现 | 半/双倍实渲通过，比例变更拒绝；DB 无扣费场景待补验 |
| F-03 Node events | 已实现 | 旧 BeatGrid 路径完整，真实事件编舞通过；TempoMap 问题单列 F-05 |
| F-04 HostTransform | 已实现 | 三轴和 seek 确定性通过；Tempo-only 与可配置 profile 未闭合 |
| F-05 TempoMap | 部分 | 多段 BPM 可渲染，NodeEvent、Host 和 loop segment 不一致 |
| F-06 时间认知 | 部分 | DTO 和公式有进步，但 Tempo moment 与普通/Host 消费者仍未统一 |
| F-07 源码与 lineage | 部分 | 三态机存在，发布状态不可达，替换会使 synced 失效，变体 lineage 不完整 |
| F-08 性能预算 | 部分 | 实例数和简单缓存存在，嵌套动态错误，真实预算和性能证据缺失 |
| F-09 单包分发 | 部分 | 有包格式与路由，但资产、go-ir、完整性、大小和 HTTP 链路不合格 |
| F-10 评审闭环 | 部分 | DTO 和纯门存在，真实图像、发布持久化和成品关联未闭环 |
| F-11 UI/MCP | 部分 | 工具和部分页面存在，完整工作流与类型未对齐 |
| F-12 文档验收 | 部分 | 路由数一致，字段、行为说明和验收证据不一致 |

### 7.2 其余计划追踪项

| 能力 | 判定 | 审计结论 |
|---|---|---|
| Definition/Source/Artifact 三态 | 部分 | 模型已拆，go-ir 与可重编译/可重放闭环未实现 |
| 替换与回滚 | 部分 | fake 证明基本字段更新，真实发布与资产绑定未解决 |
| Go Theme 无损换肤 | 部分 | SceneSpec 保留语义编辑有基础，自动变体与 Motion/Layout 行为未完成 |
| Node StyleRef/变体管理 | 部分 | hash 与映射存在，发布、查找、创建和目录管理未闭环 |
| Catalog 真实开关 | 部分 | published/capability 判断存在，缺视觉与 artifact 完整性真值 |
| 元素/布局/风格/动效正交 | 部分 | DTO 有分离，实际 lowering 尚未完全正交执行 |
| 原生扩展成本 | 部分 | 注册表有效，复合窗口与组件布局仍有问题 |
| 概念重叠 | 部分 | 作者层开始统一，RenderService/Catalog/时间消费者仍有重复职责 |
| Agent 语义创作 | 部分 | SceneSpec 工具存在但默认关闭；组件仍需手选 ID 和 X/Y，不能称低像素主入口 |
| Definition/free-scene 双通道 | 部分 | 两条编译车道存在，发布与成功端到端未验 |
| 受信 Pack | 部分 | 文档和注册治理测试存在，独立交付边界失败 |
| 统一组件目录 | 部分 | 行驱动目录存在，声明源为空 |
| 精品组件库 | 部分 | 源码和初检存在，验收资产主体未交付 |
| 服务内聚 | 部分 | 依赖方向改善，RenderService 与 façade 拆分不完整 |
| 接入层 DI | 已实现 | quota/render 依赖与指定 runtime/cancel 全局槽已移除，双标签构建通过 |
| 生命周期 | 已实现 | jobTimeout/StopWait/Drain 对齐，独立 render 开关存在 |
| 多实例语义 | 无法验证 | DB CAS 设计保留，但本轮真实 DB 未运行，不能给出集成结论 |
| 文档漂移 | 部分 | 多处明确不一致，见 P2-03 |
| 统一视觉质量 | 缺失 | 没有 20 组件真实视觉矩阵及人工/Agent 发布记录 |
| footage/NLE/任意 JS 边界 | 已实现 | 非目标与 capability 拒绝、sanitize、受信 Pack 原则存在；未发现任意用户 JS 执行入口 |
| 最终门禁 | 缺失 | TypeScript、宿主隔离、diff-check 失败；DB/race/视觉未闭环 |
| 工作区干净 | 部分 | 无 golden 变更，测试临时帧已清理；两个 EOF 错误仍在 |

---

## 8. 架构与“Agent 写组件、IR 编排节奏”路线的再判断

### 8.1 路线本身是对的，但当前实现还没有证明它

合理且值得保留的部分：

- 编译只在作者期，渲染只消费不可变 Artifact，避免渲染帧内运行 Node.js；
- Definition/Source/Variant 分离，使源码重编译、变体不可变和回滚有正确模型基础；
- Go IR 保留稳定渲染目标，Node 公共事件提供跨组件节奏锚点；
- Content/Placement/Style/Motion 作为作者维度，注册表作为扩展点，是减少 Agent 低层工作的正确方向；
- 受信 Pack 与 free-scene sanitize 分车道，比允许 Agent 上传任意 JS 安全得多。

但当前最关键的问题不是“模型名不统一”，而是**行为链没有闭合**：发布不可达、go-ir 不可用、资产不随变体、视觉无证据、主开关未接、Tempo 消费者不一致。此时不能说架构已经高内聚低耦合，只能说已经搭出了若干正确的边界骨架。

### 8.2 能否让 Agent 在规则束缚下发挥智力？

**可以，但要把规则放在“能力契约与编译/评审门”，而不是把 Agent 降级成手填 DTO 的工具。**

当前仍需 Agent/用户手选 variantID、处理 X/Y、理解 raw SceneSpec JSON 字符串、处理 draft/published 和 adopt 冲突，认知负担仍偏高。理想主路径应是：

1. Agent 选择 Definition，填写有 schema 约束的语义 inputs；
2. Agent 用 Role/Slot/Layout/Style/Tempo 表达意图，而不是逐像素布局；
3. 系统自动编译或选择匹配 Variant，重绑资产，返回可解释的 capability/degraded；
4. Agent 只用公开 events、beat moments 和 slots 编排；
5. 系统真实渲染并返回证据，Agent 根据视觉结果迭代，而不是只看 schema 合法就结束。

所以，当前“Agent 写确定组件，IR 负责节奏”的思路没有问题；问题是用大量底层 ID、key 和状态处理把主流程又推回给了 Agent。

### 8.3 元素、布局、风格、动效能否分离？能否轻松换风格和扩展？

- **模型层面可以，执行层尚未完成。** Motion 不能只做 hash；Layout 必须包括组件实例；Style 必须驱动真实变体；原生和 Node 都需要统一但不同实现的 lowering。
- **注册表扩展方向有效。** 新布局/复合元素无需核心 switch 是实质进步，但要补窗口继承、组件布局和视觉 parity。
- **轻松换风格尚未成立。** 如果每次都要人工调用编译、选择新 ID、处理资产、再替换并触发 custom，就不是低成本换肤。
- **组件库可以提炼，但不能靠改名凑 20 个。** 必须有独立源码、明确 inputs、双比例、真实资产、公开事件、视觉证据和长期版本治理。

### 8.4 这种方式真的能做好视频吗？

**能做好“规则明确、组件化、可重复生产的运动图形视频”，但当前这批实现还达不到可发布的精品视频系统。**

决定上限的不是 Agent 能否写一段 SVG，而是：

- 字体测量和文本排版是否可靠；
- 多比例是否真正重排，而不是缩放；
- 资产和字体是否可复现；
- 多组件的节拍、事件与动效是否统一；
- 失败能否被真实视觉证据发现；
- 组件是否经过默认、长文本、边界输入和双宿主验证；
- 人工/Agent 是否最终确认“看起来好”，而不只是“没有报错”。

目前的实测更适合作为确定性渲染底座和垂直切片。要完成精品化，仍需要组件设计质量、真实素材、视觉评审数据、性能数据和持续 golden 治理。不能用 20 个条目的数量代替质量。

---

## 9. 建议修复顺序与验收门槛

### 9.1 按依赖顺序修复

1. **先修发布状态机**：空检查语义、真实 reviewer 注入、review/status/override 持久化、幂等回读、真实 PG 测试。
2. **立即封堵导入越权**：所有 key 重派生、source/artifact 重绑、失败补偿、恶意包矩阵。
3. **修渲染正确性**：递归静态判断、cache key、真实开关、嵌套动态像素对拍。
4. **闭合原生与资产链**：go-ir compiler/manifest/lowering，资产字体从编译到替换的完整绑定。
5. **重做单包协议**：按 ArtifactKind、逐变体、完整 SHA、真实总包限制、HTTP body/timeout。
6. **统一时间与风格执行**：Tempo moment、Host、Segment，Motion/Layout 实际 lowering，自动查找/创建变体。
7. **接真实视觉评审**：有效图像、render output 解析、tenant evidence、失败关闭、人工/Agent 结论。
8. **完成组合根与服务边界**：ComponentsV2、静态缓存、分析器、Reviewer、RenderService 与配置实例化。
9. **补齐 UI/MCP/API**：全部工作流、Node 类型、output_mode、restore、sourceStatus、评审证据；修 TypeScript。
10. **重做组件库验收**：真实 20 项范围确认，双比例/风格/输入矩阵，持久化 artifact/golden/review/性能。
11. **修独立工具链与文档**：作者期工具包依赖与宿主隔离、OpenAPI schema、PRD/C4/注释、真实 closeout。
12. **最后执行完整发布验收**：DB、race、capx 全集、双 build tag、UI、tovideo、包安全、迁移 up/down/up、回滚和多实例。

### 9.2 必须新增或加强的回归测试

- 真实 PG：CreateVariant 后回读 status/review，再 Replace；同 hash 重放与 WARN/FAIL。
- 包安全：外国 key、已有对象覆盖、路径穿越、重复 ID、go-ir、总包超限、raw SHA 不符。
- 渲染：根静态/子动态、不同资产绑定、缓存开/关、随机 seek。
- 时间：Tempo-only Host、Tempo NodeEvent moment、4/4+3/4、不同 BPM loop 变体。
- 资产：不同图片/字体的替换、SceneSpec 新嵌入、递归子 artifact、跨租户导入。
- 视觉：真实 PNG 解码、文字溢出、缺字、低对比、空白帧、MP4 首中尾帧。
- UI：真实 API 的导入、编译、替换、恢复、评审、SceneSpec 编辑，以及 TypeScript 检查。
- 组件库：每个声明变体的 artifact 存在、hash 可复算、图片可解码、评审与 golden 可追溯。

### 9.3 允许重新宣称“整改完成”的必要条件

- P0/P1 全部关闭，P2 文档与格式问题清理；
- 真实数据库能产生并回读 published 变体，替换与回滚成功；
- 恶意包不能写其他租户，导入后源码可重编译；
- 嵌套动态组件缓存前后像素一致；
- native 与 node/free-scene 均能走 Source→Variant→Scene→Render；
- 每个公开变体有真实图像与评审，20 组件矩阵不是只跑单竖屏编译；
- UI/MCP 对等路径和完整类型通过；
- 根模块、example、UI、tovideo、宿主隔离、DB、race、capx、API、diff-check 全部有真实通过结果；
- closeout 删除一切无法复跑的“已验证”和“全部关闭”声明。

---

## 10. 本轮真实验证记录

### 10.1 已通过项目

| 验证 | 实际结果 | 证据边界 |
|---|---|---|
| 根 `go build ./... && go vet ./... && go test ./...` | 通过 | 根模块全量；`make` 不存在，按 Makefile 等价命令执行 |
| `python tools/check_api.py` | 185 spec / 185 code，通过 | 只证明路由漂移，不证明字段 schema 完整 |
| `python tools/check_docs_language.py` | 通过 | 不证明技术描述正确 |
| example 默认与 capx `go build`、`go vet` | 均通过 | 双 build tag 可编译 |
| example `go test -p 1 -timeout 1500s ./...` | 全部包通过 | 未设置 TEST_DATABASE_URL，DB 门控用例不能算已验证 |
| 视频 app/adapters/render 定向 Go 测试 | 通过 | 含 beat、components、review、tovideo、http、mcp |
| tovideo component-source/component-variants | 2 文件、22 测试通过 | Node/free-scene 作者期编译，不覆盖 Go 发布与视觉 |
| tovideo `npm test` | 全 workspace 命令通过 | monorepo 环境；隔离环境另有失败 |
| `npx tsx scripts/verify-component-library.mts` | 输出 20/20 | 仅是脚本实际覆盖范围，非完整组件验收 |
| example 前端 `npx vitest run` | 6 文件、24 测试通过 | 默认配置复跑通过；页面另有 React asChild warning |
| 框架 `packages/ui` Vitest | 93 文件、977 测试通过 | 对应 `make verify-ui` 的展开命令 |
| example `npm run build` | Vite 生产构建通过 | 后续独立 `npm run check` 失败 |
| tovideo `npm run build`、 `verify:boundaries` | 通过；12 包、10 边、0 violations | 宿主隔离是另一项检查，未通过 |

### 10.2 真实 Chrome/capx

下列用例在拆分执行后分别通过：

- `TestHostTransform_Capx`、`TestHostTransform_FailClosed`；
- `TestNodeEventChoreography_Capx`、`TestNodeEventChoreography_FailClosed`；
- `TestNodeStaticCache_PixelParity`、`TestNodeBudget_CapxRejected`；
- `TestRenderFPS_24`、`TestRenderFPS_30`、`TestRenderFPS_60`；
- `TestRenderGeometry_Half`、`TestRenderGeometry_Double`；
- `TestTempoMap_Capx`。

`TestRenderGeometry_AspectReject` 因 TEST_DATABASE_URL 未设置而 SKIP，不能算通过。第一次组合命令受工具 300 秒超时中止，TempoMap 随后单独补跑通过；报告没有把超时命令本身写成全绿。

本轮读取了节点事件测试生成的 frame-14 与 frame-61，能看到标题/字幕及后续节点变化，确认测试产物非空且与用例意图一致。这只是两个垂直切片帧，不是 20 组件视觉评审。

### 10.3 失败与无法验证项目

| 项目 | 真实结果 |
|---|---|
| example `npm run check` | **失败**：`VideoStudioListPage.tsx:531` 的 Button `asChild` TS2322 |
| tovideo `npm run verify:host-isolation` | **失败**：新增两个组件测试文件在隔离环境无法解析 node-pack-sdk；其余 67 文件通过 |
| `git diff --check 0e92ea9..HEAD` | **失败**：两个 EOF blank line |
| DB / migration / 真实发布回读 | **无法验证**：PostgreSQL 工具在审计中不可达，独立临时库未创建；没有在共享业务库上冒险执行 |
| race | **无法验证**：默认 ThreadSanitizer 分配失败，UCRT64 重试在 runtime/cgo 构建阶段 exit 2；没有实际 race 测试结论 |
| 全量 `./internal/video/... -tags capx` | 本轮只跑了整改相关用例，不能宣称整包全量通过 |
| 20 组件双比例/双风格/长文本与视觉评审 | 未执行、无资产，不能宣称完成 |
| 最终性能报告 | 不存在，不能宣称完成 |

早期前端全量测试曾因并发 worker 启动超时而没有执行任何测试；资源空闲后按默认配置全量通过。该过程与上述真实代码失败分开记录，避免把环境问题与产品缺陷混为一谈。

---

## 11. 最终审计意见

1. **不建议合并为“全量整改完成”版本。** 若分支仅作为持续开发分支，可以保留已有基础，但必须撤销 closeout 的完成语义。
2. **先修数据与画面正确性，再谈更多组件。** 当前增加更多 Definition、UI 卡片或文档数量，只会放大底层断链。
3. **不需要推翻整个架构。** Source/Variant、作者期编译、不可变 Artifact、Go IR、公共事件、注册表和依赖注入值得保留。
4. **需要把“模型存在”推进到“真实工作流成立”。** 尤其是发布、资产、原生变体、视觉证据、开关、Tempo 和完整验收。
5. **在 P0/P1 清零以前，任何“所有问题已修复”“20 个精品已发布”“全部门禁通过”的表述都没有事实依据。**
