# 视频组件架构整改第二轮全面交付审计报告

> 审计日期：2026-12-05
> 审计基线：实施计划 + `video-component-delivery-audit-2026-12-04.md` 的 22 项问题
> 当前 HEAD：`f6e678698827ce71747b6b9540d9f3c0e514ed0f`
> 结论：**修复有效，但仍不予发布、不予关闭整改；本轮还引入了发布恢复与时间语义回归。**

## 0. 执行摘要

本轮相对上次审计修改 237 个文件，增加 91,007 行、删除 1,059 行。其中实现、测试和文档约 76 个文件、11,207 行新增；组件库生成资产约 159 个文件、79,772 行新增。提交标题和产物数量均不能直接视为验收证据。

### 0.1 总体判定

| 范围 | 结果 |
|---|---|
| 上一轮 22 项问题 | **4 已实现并关闭 / 15 部分 / 3 缺失或未关闭** |
| 实施计划 21 个任务 | **6 已实现 / 14 部分 / 1 缺失** |
| 本轮新问题清单 | **P0 2 项 / P1 10 项 / P2 5 项** |
| 旧问题取证覆盖率 | **22/22，100%** |
| 证据强度 | **强证据 9 项 / 中等证据 13 项；没有仅靠类型或注释判定的项目** |
| 发布建议 | **Request Changes：P0 未清零，真实视觉门与完整端到端验收未成立** |

可以明确关闭的旧问题：

1. **P0-03 动态子组件缓存错误**：递归判断、资产 cache key、缓存关闭对照和随机 seek 均已实现，真实 Chrome 测试通过。
2. **P1-12 工程门禁问题**：TypeScript、宿主隔离和 EOF 问题已修复，本轮相关命令通过。
3. **P1-13 服务拆分**：RenderService 已承接提交、查询、取消，AssetService 已承接上传，ProjectService façade 只做转发。
4. **P2-05 diff 卫生**：本轮 `git diff --check 8ced530..HEAD` 通过。

仍不能发布的核心原因：

- **已发布变体可能缺少 artifact，且真实 PostgreSQL 重放无法修复。** 本轮已用真实 DB 复现。
- **生产组合根没有接入 Reviewer。** 无视觉图像的纯函数检查仍可直接让变体 published。
- **Tempo 普通 moment 修复引入回归。** Tempo-only 的普通 bar/beat moment 会错误读取旧 BeatGrid。
- **自动组件选择可能选中完全不同的 Definition。** 只按 style/viewport/FPS 在整个工作区选 hash 最小者。
- **组件库的 102/102 只是 Node/free-scene 编译和单帧生成。** 原生双比例没有实编译，所有人工/Agent 视觉结论仍为 pending。
- **SceneSpec、包分发和 UI 的主路径仍有断点。** 资产导出、WARN override、原生横屏、组件布局与作者源同步未闭合。

---

## 1. 审计范围、规则与环境

### 1.1 两份基准文档

1. `docs/superpowers/plans/2026-12-03-video-component-architecture-remediation.md`
2. `tovideo/docs/video-component-delivery-audit-2026-12-04.md`

辅助核对：closeout、PRD、C4、OpenAPI、组件库 manifest/reviews/artifacts 和当前代码。

### 1.2 Git 范围

| 项目 | 值 |
|---|---|
| 上轮 HEAD / 本轮基线 | `8ced530b9afd3f73d629f82ee221ef9ef9120530` |
| 本轮 HEAD | `f6e678698827ce71747b6b9540d9f3c0e514ed0f` |
| 比较范围 | `8ced530..f6e6786` |
| 提交数 | 22（含 merge） |
| 总 diff | 237 文件，+91,007 / −1,059 |
| 实现与文档 diff | 76 文件，+11,207 / −1,050 |
| 组件库生成资产 diff | 159 文件，+79,772 / −66 |
| 初始工作区 | 仅 `docs/superpowers/` 未跟踪 |

### 1.3 判定与证据纪律

- **已实现**：主路径和关键分支有行为代码及可执行测试或真实复现命令。
- **部分**：有实现，但异常、降级、租户、生产装配或视觉验收仍缺。
- **缺失**：要求的主体行为没有实现，或修复后该验收目标仍不成立。
- **无法验证**：代码之外所需环境或外部证据不足；不用于掩盖代码中已经确认的问题。
- 临时复现测试执行后均删除，不作为产品测试文件提交。
- 本轮只审计，不修改实现代码。

### 1.4 特殊验证边界

组件库脚本会主动删除并重建已入库的 `artifacts/`、`reviews/` 和汇总报告。为保护当前交付证据，本轮没有直接在工作区重跑全量生成器；改为审查脚本、现有报告、102 张实际 golden，并独立运行编译器、宿主隔离和 Go/Chrome 测试。这个限制不会被写成“全矩阵本轮已复跑”。

---

## 2. 本轮问题总览

| ID | 级别 | 问题 | 状态 |
|---|---|---|---|
| R-01 | P0 | published 先于 artifact 可用，真实 PG 重放无法恢复 | 已复现 |
| R-02 | P0 | 生产没有视觉 Reviewer，仍可无图像发布 | 代码确认 |
| R-03 | P1 | Tempo 普通 moment 错走旧 BeatGrid | 已复现 |
| R-04 | P1 | 自动选组件不看 Definition/Source | 已复现 |
| R-05 | P1 | 所有组件都被强制要求 Tempo 身份 | 已复现 |
| R-06 | P1 | 导出仍不带资产/字体，go-ir sidecar 不完整 | 代码确认 |
| R-07 | P1 | 原生组件不支持声明的横屏变体 | 代码确认 |
| R-08 | P1 | Motion recipe 名称被静默降为 fade | 代码确认 |
| R-09 | P1 | 组件库矩阵存在假阳性，视觉验收仍 pending | 代码与报告确认 |
| R-10 | P1 | DOM 预算仍是时长代理，内联读取可先于预算耗尽内存 | 代码确认 |
| R-11 | P1 | 编译超时、WARN override、节拍分析生产装配仍缺 | 代码确认 |
| R-12 | P1 | 真实 DB 全套测试红，发布服务级幂等未覆盖 | 已复现 |
| R-13 | P2 | Studio 仍是 JSON 工作台，不是完整分区作者界面 | 代码确认 |
| R-14 | P2 | 复合元素窗口、组件布局、Replace 同步 spec 未修 | 代码确认 |
| R-15 | P2 | Reviewer 接口、租户作用域和证据授权设计不一致 | 代码确认 |
| R-16 | P2 | 目录双真源与文档漂移 | 代码确认 |
| R-17 | P2 | 导入 MIME、绑定 SHA 和 preview 完整性仍有边界缺口 | 代码确认 |

---

## 3. P0：必须先修复

### R-01 published 先于 artifact 可用，失败后不能幂等恢复

**代码路径**

1. `example/internal/video/app/component_service.go:342-362` 先得到 PASS/WARN/FAIL 和最终状态。
2. `:364-389` 在 artifact 写入前执行 `PutVariant` 和 `ReviewAndPublish`。
3. `:400-423` 此后才写 bundle、manifest、IR snapshot。
4. `example/internal/video/adapters/components/pg_store.go:294-325` 对已发布行要求本次 review 与已存 review 完全一致。
5. 但 `component_service.go:324-330` 每次调用都生成新的 `CreatedAt: time.Now()`，因此同一输入的第二次评审报告天然不同。
6. fake 的 `ReviewAndPublish`（`component_service_test.go:196-218`）没有实现 PG 的“不同报告拒绝”分支，所以现有 `TestCreateVariantIsIdempotent` 会假性通过。

**真实 PostgreSQL 复现**

本轮临时测试执行了以下场景：

1. 第一次 `CreateVariant` 时注入 artifact 存储错误；
2. 读取真实数据库行；
3. 恢复存储，再次调用相同 Source/Style/Viewport/FPS；
4. 删除临时测试和数据库。

实际输出：

```text
row after artifact failure: status=published review_bytes=433
same variant replay must repair artifact storage, got ... already carries a different review report;
the stored verdict is immutable (persisted status=published)
```

**影响**

- 目录先看到 published，虽然 manifest probe 会把缺对象者标为 unavailable，但发布状态本身已经失真。
- Replace 会因 manifest 缺失拒绝，组件无法使用。
- 注释所承诺的“下一次 replay 修复对象”不成立；同一身份可能被永久卡住。
- 正常首次成功后的服务级 PG 重放也存在同样风险，不只是故障路径。

**修复要求**

- 最终 published 必须发生在全部必需 artifact 和绑定可读、可校验之后。
- 可先保存 draft/compiled，再写 artifact，最后 guarded publish；失败重试应能只补对象并复用已存评审。
- 评审的业务 verdict 与时间戳分离；幂等比较不能以每次新生成的 `CreatedAt` 破坏重放。
- 增加真实 PG 的 `ComponentService.CreateVariant` 测试，而不仅是固定 JSON 的 Repository 测试：正常重放、并发重放、bundle 失败、manifest 失败、恢复后 Replace。

### R-02 生产没有接入视觉门禁，仍可无图像发布

**代码证据**

- `example/cmd/app/main.go:1372-1380` 只创建 repo/compiler/service 和 ProjectMutator，没有 `WithReviewer`。
- 全仓库生产代码没有 GoReviewer 实例、EvidenceStore 实现或 ReviewScene/ReviewRender 调用点。
- `component_service.go:335-341` 在 reviewer nil 时保留纯函数报告；`review.go:217-240` 的 `AUTOMATED_PASS` 使该报告可直接 PASS。
- 因此生产路径与“无 reviewer 即 published”的单元 fake 路径相同。
- `adapters/review/review.go:69-93` 的 `ReviewComponent` 本身也不采集组件像素；更危险的是，只有 Snapshots 或 Store 缺失时才添加 DEFERRED WARN。如果两者都非 nil，反而得到 PASS、空 Images，仍没有任何图像。
- `tovideo/component-library/final-e2e-report.json:210-212` 明确写着所有视觉列 `pending`。
- `component_catalog.go:231-248` 对没有 review 的 published 行仍会默认可用；`ReviewAndPublish` 也没有强制 published 必须带非空视觉证据。

**结论**

上一轮 P0-04 没有关闭。现在的 PNG 合成和抽帧函数是局部工具改进，不是生产发布门。

**修复要求**

- 作者期必须能从一个 Source/Variant 构造独立预览并生成真实 contact sheet 和 motion strip，不能依赖“以后嵌入某个项目再看”。
- 发布必须要求证据非空、可解码、属于当前租户，并包含人工/Agent 视觉结论；FAIL/缺证据不可被普通 override 放行。
- 组合根接线之外，还要有真实 HTTP/MCP 的 Source→Compile→Evidence→Publish→Render 验收。

---

## 4. P1：主要正确性与交付缺陷

### R-03 Tempo 普通 bar/beat moment 回归

`example/internal/video/app/ir.go:490-515` 现在把所有 Tempo moment 都交给 `momentFrameAt`。但 `momentFrameAt` 的普通分支仍调用旧 `beatFrameAt(ir.Beats, ...)`，只有 NodeEvent/Word 应该走 IR 作用域解析。

本轮临时测试：

```text
TestAuditTempoOrdinaryMomentUsesTempoMap:
Tempo-only ordinary moment: frame=0 err=beats.bpm must be > 0, want 60
```

如果旧 Beats 与 Tempo 同时存在，还会得到旧 grid 的帧，而非 Tempo 段帧。现有 `tempo_style_unify_test.go` 重点覆盖 NodeEvent，没有覆盖普通 moment 的回归。

**修复**：Tempo 的 NodeEvent/Word 委托 IR 解析；普通 bar/beat moment 继续走 `TempoMap.Frame`。补 Tempo-only、Beats+Tempo 优先级、多段变拍与 OffsetFrames 测试。

### R-04 自动组件选择可能返回另一个 Definition

`example/internal/video/app/scene_spec.go:659-714` 的 `autoFindVariant`：

- 遍历整个工作区的 published variants；
- 只过滤 viewport、FPS、Style 和 segment；
- 不过滤 DefinitionRef、SourceID 或 inputs；
- 选 `VariantHash` 字典序最小者。

`ComponentInstance`（`:106-115`）也没有 DefinitionRef/SourceID 可用于匹配。Style 为空时甚至不进行风格过滤。

本轮临时测试让错误的 bar-chart hash 小于 hero-title hash，实际结果：

```text
auto lookup selected unrelated definition, variant=000000...0000
```

**影响**：Agent 省略 variantId 时可能得到完全错误的视觉组件，是比“明确报缺少变体”更危险的静默错误。

**修复**：在作者语义中携带 DefinitionRef/SourceID 或明确的 ComponentRef；自动查找必须限定同一组件定义与输入身份。无法唯一确定时应拒绝，不得用 hash 顺序猜测。

### R-05 普通非 loop 组件也被强制要求 Tempo 身份

`scene_spec.go:601-616` 在场景有 TempoMap 时默认把每个组件绑定第一段；`:626-654` 对任何 `Motion.Tempo == nil` 的变体都拒绝。没有“该 artifact 是否 beat-locked loop”的判断。

本轮临时测试：

```text
ordinary non-loop component must be reusable:
... variant ordinary was compiled against no tempo identity ...
```

计划明确要求：普通无 loop 组件可以复用，只有 beat-locked loop 必须按 segment 重编译。当前实现会把普通标题、图表等也排除。

**修复**：在 Definition/Artifact boundary 中显式声明 beat-lock 能力，只对真正 loop 强制 segment 身份；增加普通组件无 Tempo 可嵌入的对照测试。

### R-06 包导出和 go-ir sidecar 仍不完整

1. **资产/字体没有导出。** `component_bundle.go:125-184` 的 `ExportBundle` 只组装 source、variant 和 artifact，没有读取 `v.Assets/v.Fonts` 对应对象并填写 `bundle.Assets/Fonts`。
2. 对带绑定的变体，导出的 variant 仍声明 Assets/Fonts；导入时 `rebindVariantBindings`（`:629-689`）要求包内存在对应 inline bytes。因此“真实导出→跨租户导入”会失败，现有测试只测试手工构造的包，没有测试这个往返。
3. **go-ir manifest 错用。** `:166-179` 把 IR snapshot 同时填进 Manifest 和 Bundle；导入又把 Manifest 写到 `.variant.json`。最终 sidecar 是 IR，而不是 ComponentVariantManifest。
4. **原生 sidecar raw SHA 为空。** `adapters/tovideo/compiler.go:238-253` 先调用 `nativeVariantManifest`，之后才计算 raw SHA；`native.go:172-183` 因而从尚未填值的 row 复制空 `BundleBytesSHA256`。

**修复**：增加 exporter 的资产/字体读取和 SHA 复算；go-ir 分开存 IR 与 variant manifest；先计算完整 hash twin 再创建 sidecar。必须增加真实 ExportBundle→ImportBundle→Recompile/Render 往返测试。

### R-07 原生组件仍不支持声明的双比例

`adapters/tovideo/native.go:114-123` 要求 viewport 与模板固定画布完全相同。当前模板是 1080×1920，因此 manifest 中声明的 1920×1080 原生变体必然被拒绝。

同时：

- `componentDefinitionCatalog` 的 `mustPackVariants`（`main.go:2172-2183`）仍向所有 native 定义声明 portrait+landscape；
- 组件库 `verifyNative` 不执行任何 viewport/style 编译，只检查 templateKey 和 examples 文档；
- `native.go` 没有交叉验证 `source.DefinitionRef` 与 `inputs.templateKey`，API 调用方可让 catalog 身份和实际模板不一致。

**结论**：原生 go-ir 竖屏垂直切片已实现，但计划要求的“六原生模板双比例变体”未实现。应明确标 unavailable，或实现真正重排，而不是用契约检查记 PASS。

### R-08 Motion recipe 被静默降级为 fade

`scene_spec.go:733-805` 只检查 Enter/Exit 是不是 lowerCamel，然后无论 `popIn`、`riseIn`、`dissolveOut` 或其他合法字符串，都生成 `fadeIn/fadeOut`。

注释声称完整 recipe 解析在 compose 层，但 SceneSpec lowering 这条路径没有再调用 compose，因此实际行为就是**名字不同、视频同为 fade**。这违反“未支持能力显式拒绝，不静默降级”的约束，也说明 P1-06 只能部分关闭。

**修复**：把受信 MotionRegistry 作为 lowering 的显式依赖；支持的 recipe 按定义展开，未知/未支持名称返回 capability error。测试两种不同 Enter 必须产生不同动画，而不是只测“有动画”。

### R-09 组件库矩阵仍有假阳性，视觉验收未完成

正面进展：现有报告记录 102 个 Node/free-scene 编译变体、102 张本地 golden，source DefinitionRef 已固定版本，bar-chart 车道已纠正。

但脚本存在三个关键问题：

1. **golden 失败不变体失败。** `verify-component-library.mts:680-698` 仅记录 `goldenStatus=failed`，`record.status` 仍由 `result.ok`（编译结果）决定；`:821-826` 也不检查 golden 状态。因此 golden 全部失败仍可能 `VERIFY OK`。
2. **native 不是矩阵。** `:492-548` 不遍历 viewport/style，不编译、不渲染，却给每个 example 添加 `viewportRef=(go-lane)`、`status=pass`；最终 11 个“nativeContractChecks”与真实变体混在一起展示。
3. **视觉仍全 pending。** `writeReports`（`:841-903`）把每项 `humanVisualCheck` 和总视觉列都写为 pending，不能据此发布。

其他偏差：

- 计划是 20 个组件，脚本现在硬性要求 21（`:391-394`）；新增 chart@1/metric-card 属于范围变化，需要明确批准，而不是原清单逐项完成。
- golden 仅单帧且留在 gitignored `reports/`，没有持久化关键帧 golden 和 motion strip。
- `final-performance-report.json` 只有编译耗时与 wall time，没有帧/秒、峰值内存、临时磁盘或缓存前后成本，不能替代 T21 性能报告。

本轮抽查了 6 张真实长文本 golden。部分样本存在低对比、不自然断行风险；numbered-steps 的中帧有尚未显示文字的卡片，单帧无法判断是正常编舞还是视觉缺陷。这些样本进一步说明“编译 PASS”不能替代视觉验收，但不据此武断判全库视觉 FAIL。

### R-10 资源预算仍不完整，且硬门晚于大内存分配

- `node_budget.go:42-55` 仍用 `10 + FrameCount/10` 估计 DOM 元素，时长不是元素数量。
- `EnforceProjectedBudget`（`:108-131`）只接 HTML 和 inline bytes，没有真实递归 DOM 统计。
- `projector.go:71-88` 的 DataURIResolver 无 LimitReader，先把完整对象读入内存并 base64；`:445` 才执行总预算。超大对象或大量对象可在预算 verdict 前造成高内存/OOM。

HTML/inline 的最终字节门是有效改进，但 F-08 不能完全关闭。应在 loader/resolver 流式累计并提前拒绝，投影时保留最终复核；真实 DOM/递归元素也应有权威统计。

### R-11 生产装配与请求预算仍有缺口

已修复：VIDEO_COMPONENTS_V2、VIDEO_NODE_STATIC_CACHE、组件导入 128MiB body/180s 档。

仍缺：

- `main.go` 没有 `/api/video/components/compile` timeout 档，REST 默认 5 秒仍会先于作者期 5 分钟预算取消编译；
- 没有生产 Reviewer/EvidenceStore；
- 没有 EnergyV1/RemoteAnalyzer 的应用服务和组合根接线；
- HTTP/MCP compile 没有调用 `CreateVariantWithOverride`；`adapters/http/components.go:38-64` 不接收 override reason，UI 也没有该输入；
- energy-v1 仍以 ffmpeg `-t 600` 截断，但 TempoMap 没有 truncated 事实供 Review WARN。

因此“可发布”的运营路径仍不完整，尤其 WARN 合法放行无法通过真实接口完成。

### R-12 真实 DB 全套测试仍红，测试基建与 fixture 都需修

本轮真实 PostgreSQL 结果：

- components 包 11 个 DB 测试通过，包括 1014 up/down/up、租户绑定、固定报告的 ReviewAndPublish、恶意包导入。
- 独立短键库的核心 `TestIntegration_*` ProjectService 测试通过。
- 但整个 `internal/video/app` 在同一 DB 上运行失败：
  - `TestRecomposePreservesSemanticManualEdits` 与 `TestRawIRChangeRequiresAdoptBeforeRecompose` 的 `seedPublishedVariant` 没有将 fixture 改为 node-bundle，误入 go-ir 分支；
  - `TestMigration1013UpDownUp` 使用完整迁移键，其他 `newVideoEnv` 使用短键，共库后重复执行 1005，出现 `video_project already exists`。

后一类有历史测试基建原因，但标准全包 DB 命令仍必须可复跑。应统一 pgmigrate 记账，修正 fixture ArtifactKind，并加入 R-01 的服务级真实 PG 测试，避免 fake 与 SQL 语义分叉。

---

## 5. P2：架构、界面与契约问题

### R-13 Studio 仍不是计划中的完整作者界面

本轮已加入编译、导入导出、恢复、评审文本和 lineage，34 个前端测试、typecheck 和生产构建通过。

仍有：

- SceneSpec 只有整段 JSON textarea，没有 Content/Placement/Style/Motion 分区表单；
- Source/Style 也主要靠原始 JSON，不是组件 schema 驱动编辑；
- ReviewBlock 只显示证据图的 key 名称，不显示 contact sheet/motion strip 图像；
- plan/adopt 调用不传页面上已有的 expectedVersion，无法防止并发覆盖；
- WARN override 没有界面入口；
- 可用变体的 accepted WARN reason 没有在目录卡片中充分展示。

因此 F-11 是“API 与基础操作补齐”，不是 UI/MCP 完整对等。

### R-14 上一轮 P2-01 基本未修

- `layout_registry.go:173-180` 展开复合元素仍不继承 StartFrame/EndFrame；
- `applySceneLayouts` 仍只处理 `spec.Elements`，Components 不参与 slot/layout；
- Replace 仍通过通用 `Mutate`，`service.go:531-535` 会把 synced 项目改成 custom，而不是同步 spec 中的 variantID。

这继续阻碍“Agent 用语义布局与换肤，而非手填 X/Y 和 IDs”的目标。

### R-15 Reviewer 接口与租户/证据边界不一致

1. `app/review.go:90-94` 的 `Reviewer.ReviewRender(ctx, renderID)` 与 GoReviewer 的 `ReviewRender(ctx, workspaceID, renderID, durationSec)` 已不一致，没有编译期实现断言。
2. GoReviewer 的 ReviewScene 没有 workspace 参数，却用实例字段 `WorkspaceID` 生成 key；作为跨租户单例接入会写错租户或空前缀。
3. “tenant 前缀即可沿用文件授权”不成立：`AssetService.CanAccessKey` 只认 video_asset 或 `renders/` 记录，`video/<ws>/review/...` 没有自动授权记录。
4. FrameExtractor 的真实实现仍接收本地视频路径；GoReviewer 传 storage output key，还缺“从存储解析/物化为可读文件”的生产桥。
5. 短片 probe 时间可重复，scene 的 `duration-2` 可成为负帧；现有测试只覆盖常规时长。

在接生产前应重新统一端口，而不是只把 GoReviewer 填进 WithReviewer。

### R-16 目录和文档仍有双真源与漂移

- `main.go:2080-2128` 手工复制 node/free-scene manifest 声明，只有 input key 占位，不是真实 Definition input schema；manifest 更新不会自动更新 Go 目录。
- native catalog 声明双比例，但 native compiler 拒绝横屏。
- `api-index.md`、`api-conventions.md` 仍没有本轮组件/SceneSpec 工作流。
- PRD 仍写“组件库 20/20”，当前脚本要求 21；README 结构段写 5 个 native，实际 manifest 是 6 个 native。
- closeout 的记录停在部分波次，不能代表当前 HEAD 的最终验收状态。

建议从冻结 manifest/Definition registry 生成目录，而不是维护第二份手写表；文档只记录实际可复跑结果。

### R-17 导入完整性仍有边界缺口

- `assetExtFor`（`component_bundle.go:541-578`）对已知 MIME 的 magic 不符返回扩展名 `mismatched`，没有拒绝；调用方仍写对象。
- `rebindVariantBindings`（`:653-679`）保留发送方 binding.SHA256，而不是使用已验证 inline bytes 的 SHA；可生成后续 Replace 才失败的绑定。
- Preview 仍是 key-only，导出没有真实 preview bytes，导入也没有重绑/重传证据，不能称 source/manifest/bundle/assets/fonts/preview 一次完整交付。

这些不重新打开上一轮“按外国 key 直接写”的 P0 漏洞，但说明包协议仍需收紧。

---

## 6. 上一轮 22 项问题关闭矩阵

| 旧 ID | 判定 | 本轮证据与结论 |
|---|---|---|
| P0-01 发布不可达/状态不持久 | 部分 | 正常状态落库已实现；真实 PG 的 artifact 失败与重放仍坏，见 R-01 |
| P0-02 包跨租户 key 写入 | 部分 | 直接越权写已修并有 PG 测试；真实导出缺资产导致完整往返未闭合 |
| P0-03 动态子组件冻结 | **已实现** | `node-consumer.js:307-317`；递归、关闭对照、随机 seek 实渲通过 |
| P0-04 无真实视觉发布门 | **缺失** | 生产无 Reviewer；库视觉全 pending；GoReviewer 组件分支可空图 PASS |
| P1-01 store nil/产物顺序 | 部分 | nil store 前置拒绝已修；published 仍先于 artifact，见 R-01 |
| P1-02 go-ir 原生闭环 | 部分 | 竖屏 compile/restore 已有；横屏拒绝、sidecar 与身份校验不全 |
| P1-03 资产字体流转 | 部分 | compile→row→Replace/lower 已接；ExportBundle 没带原始字节 |
| P1-04 单包协议 | 部分 | v2、逐变体、双 hash、总包限制已加；go-ir sidecar、preview、边界仍缺 |
| P1-05 Tempo 消费统一 | **缺失/回归** | NodeEvent/Host 改善，但普通 moment、普通组件和自动选择出现新错误 |
| P1-06 Style/Motion 行为 | 部分 | Motion 开始降层，但所有 recipe 静默变 fade；自动变体选择错误 |
| P1-07 真实资源预算 | 部分 | HTML/inline 最终门有效；DOM 代理和提前内存上限未解决 |
| P1-08 组合根与请求预算 | 部分 | V2/cache/import 门已接；Reviewer、beat、compile timeout/override 未接 |
| P1-09 Reviewer 适配器 | 部分 | PNG 拼图和首中尾函数改善；组件无图、生产桥与租户接口不闭合 |
| P1-10 Studio/MCP 对齐 | 部分 | 操作入口明显增加；分区编辑、图像、override、版本传递仍缺 |
| P1-11 组件库 | 部分 | 102 编译和本地 golden 有证据；native/视觉/性能与脚本假阳性未关 |
| P1-12 TS/宿主隔离/EOF | **已实现** | 本轮 typecheck、宿主隔离、diff-check 均通过 |
| P1-13 服务拆分 | **已实现** | Render/Asset 职责迁移完成，双标签构建与测试通过 |
| P2-01 布局与作者源缝隙 | **缺失** | 复合窗口、组件布局、Replace→custom 均未实质修复 |
| P2-02 目录声明与可用性 | 部分 | 声明注入、review、manifest probe 已有；双真源和不实变体声明仍在 |
| P2-03 契约/文档漂移 | 部分 | OpenAPI schema 明显补齐；辅助文档和库说明仍漂移 |
| P2-04 测试与 closeout 自我确认 | 部分 | 新测试很多，但 fake 忽略 PG 关键分支，真实全包 DB 仍红 |
| P2-05 EOF/diff 卫生 | **已实现** | 本轮 diff-check 通过 |

**覆盖率**：22/22 已取证。强证据 9 项，中等证据 13 项；没有“仅类型存在”或“仅注释声明”的关闭项。

---

## 7. 实施计划 21 任务矩阵

| 任务 | 判定 | 当前结论 |
|---|---|---|
| T1 TimeContract | 部分 | TemporalAnchor 仍未落地，Tempo 消费者出现回归 |
| T2 输出几何 | 已实现 | Half/Double 实渲继续通过，拒绝规则保留 |
| T3 FPS 重采样 | 已实现 | 24/30/60 实渲继续通过 |
| T4 Source/Variant 存储 | 已实现 | 模型与 tenant SQL 完整，1014 绑定迁移实测通过；服务恢复另见 R-01 |
| T5 作者期编译 | 部分 | Node/free-scene 和 native 竖屏可编译，发布恢复/视觉/native 横屏未闭合 |
| T6 替换回滚 | 部分 | 新绑定会替换并验证；真实 SceneSpec fixture 红，synced 仍变 custom |
| T7 Node events | 已实现 | 事件编舞实渲通过；Tempo moment 的整合问题归 T14 |
| T8 HostTransform | 已实现 | 三轴、Tempo-only atBeat 和 seek 回归通过 |
| T9 StyleProfile | 部分 | token 模型保留，Motion recipe 语义仍被折叠 |
| T10 SceneSpec | 部分 | go-ir 恢复存在，但自动选错组件、DB fixture 红、Replace 不同步 spec |
| T11 Registry | 部分 | 注册机制保留，复合窗口与组件布局未修 |
| T12 目录/单包 | 部分 | v2 与声明目录有进展，真实导出往返和 preview 未完成 |
| T13 Agent 双通道/Pack | 部分 | 宿主隔离通过；生产视觉、freeze Motion/Beat、自动变体语义未闭合 |
| T14 TempoMap/分析 | 部分 | NodeEvent/Host 改善，普通 moment 回归；分析器无生产入口与截断事实 |
| T15 视觉评审 | 部分 | 图像工具改善，生产发布仍无图，人工/Agent 结论未接 |
| T16 预算/缓存 | 部分 | 缓存可关闭，DOM/内存预算仍不完整 |
| T17 服务/DI | 已实现 | Render/Asset 迁移完成，runtime/cancel 注入保持 |
| T18 Studio/MCP | 部分 | 34 前端测试通过，但完整作者体验与 override/图像未完成 |
| T19 精品组件库 | 部分 | 102 个机器编译变体，非完整双宿主/双比例/视觉发布矩阵 |
| T20 API/文档/closeout | 部分 | 路由和 schema 改进，文档未同步到当前行为 |
| T21 全量验收 | **缺失** | P0 未清零、DB 全套红、视觉 pending、最终性能指标不全 |

**统计**：6/21 已实现，14/21 部分，1/21 缺失。该比例不是发布就绪度；R-01/R-02 未解决前不能验收。

---

## 8. F-01—F-12 与架构目标复核

| 编号 | 判定 | 摘要 |
|---|---|---|
| F-01 FPS | 已实现 | 采样语义与三档实渲稳定 |
| F-02 几何 | 已实现 | 缩放/重排边界稳定 |
| F-03 Node events | 已实现 | 公开事件主路径通过；Tempo 整合另列 |
| F-04 HostTransform | 已实现 | 三轴与 seek 确定性通过 |
| F-05 TempoMap | 部分 | 多段基础可渲染，普通 moment 与 loop 选择存在回归 |
| F-06 时间认知 | 部分 | 统一入口被普通 moment 的旧 grid 分支破坏 |
| F-07 源码/lineage | 部分 | 三态机存在，发布恢复、自动身份和 Replace 同步未闭合 |
| F-08 性能预算 | 部分 | 缓存正确性提升，DOM/内存与性能报告不全 |
| F-09 单包分发 | 部分 | 安全 key 重派生有效，真实导出往返缺资产和 preview |
| F-10 评审闭环 | 部分 | 有图像函数，无生产发布闭环 |
| F-11 UI/MCP | 部分 | 基础操作对等增强，完整分区与视觉工作流未完成 |
| F-12 文档验收 | 部分 | 仍有多处契约与当前行为漂移 |

对最初产品思路的判断：

- **Agent 写确定组件、IR 做节奏编排的方向仍然成立。**
- **当前不能允许系统用 hash 顺序替 Agent 猜组件。** 这会把“受规则约束”变成“静默选错”。
- **元素/布局/风格/动效还不能称为完全正交。** Motion recipe 被折叠、Components 不进 Layout、Replace 破坏 synced 都是反例。
- **轻松换风格尚未成立。** 视觉证据、变体选择、原生比例、资产导出和 override 都会阻断自动化。
- **组件库已经有可复用的机器底座，但还不是经视觉验收的精品库。** 必须完成双宿主、运动过程与人工/Agent 评审。

---

## 9. 建议修复顺序

1. **修 R-01**：artifact 可用后才能 published；真实 PG 服务级重放与故障恢复必须先绿。
2. **修 R-02/R-15**：统一 Reviewer 端口和租户作用域，真正生成组件证据，再接生产发布。
3. **修 R-03/R-04/R-05**：普通 Tempo moment、Definition 限定自动选择、非 loop 组件复用。
4. **修 R-06/R-17**：真实导出资产/字体、go-ir sidecar、MIME/SHA/preview 完整性，做跨租户往返。
5. **修 R-07/R-08**：原生双比例或显式 unavailable；MotionRegistry 正确展开或明确拒绝。
6. **修 R-09**：golden 失败必须失败；native 真编译；持久化 motion/golden；完成视觉评审与完整性能报告。
7. **修 R-10/R-11**：流式资源预算、编译 timeout、WARN override、分析 provider。
8. **修 R-12/R-13/R-14/R-16**：统一 DB 测试基建、完成 UI 分区与作者源同步、消除目录双真源。
9. 最后重新执行全量 DB、race、capx、组件库、UI、宿主隔离、迁移回滚和真实垂直切片；P0/P1 未清零不得重新勾选完成。

---

## 10. 本轮实际验证记录

### 10.1 已通过

| 验证 | 结果与边界 |
|---|---|
| 根模块固定 Chrome 标准验证 | check_api、docs language、build、vet、全量 test 全部通过 |
| example 视频 Go 测试 | app/adapters/render 全部通过（无 DSN 车道） |
| example 默认与 capx build/vet | 全部通过 |
| example 前端 Vitest | 6 文件、34 测试通过 |
| example `npm run check` | 通过 |
| example `npm run build` | 通过 |
| 框架 packages/ui | 93 文件、977 测试通过 |
| tovideo component-source/variants | 22 个定向测试通过 |
| tovideo 独立宿主隔离 | core 69 文件/640 测试，SDK 6 文件/94 测试通过 |
| tovideo build/test/boundaries | 全 workspace 命令通过 |
| PGStore 真实 DB | 11 个测试通过：1012/1014、绑定、发布转移、租户隔离、包导入 |
| ProjectService 核心真实 DB | 独立短键库 `TestIntegration_*` 通过 |
| capx 实渲 | Host、事件、FPS、几何、Tempo、动态子组件缓存、缓存关闭、随机 seek 全部通过 |
| `git diff --check 8ced530..HEAD` | 通过 |

### 10.2 已复现失败

| 验证 | 真实结果 |
|---|---|
| 服务级真实 PG 存储失败恢复 | 首次后行已 published；第二次因不同 review 被拒绝，R-01 成立 |
| Tempo 普通 moment | Tempo-only 返回 `beats.bpm must be > 0`，R-03 成立 |
| 普通组件 Tempo 身份 | 非 loop 无 Tempo 变体被拒绝，R-05 成立 |
| 自动组件选择 | 选中 hash 更小的无关 Definition，R-04 成立 |
| app 全包真实 DB | 两个 SceneSpec fixture 失败，另有短键/完整键迁移冲突，R-12 成立 |
| race | 本机 ThreadSanitizer 在测试前内存分配失败，不能给出 race 通过结论 |

### 10.3 环境与未复跑项目

- 根模块在显式固定 `CAPX_TEST_CHROME` 后，check_api、docs language、build、vet 和全量 test 均通过；默认自动浏览器选择在本机仍会启动失败，发布门禁需要固定可用浏览器。
- 全量框架 DB 测试在独立临时库执行，过程中出现 analytics 连接超时及默认 capx 浏览器启动失败；确认套件不可能全绿后，停止了其余与视频无关的长测试。因此它不是完整 DB 验收，也不计入视频功能通过证据。
- 组件库全矩阵生成器本轮未直接重跑，原因见 §1.4；已有 102/102 报告是交付方证据，不是本轮重新生成的结果。
- 所有临时复现测试、临时 DB 和本轮测试生成的节点事件 PNG 均已清理；未修改实现代码或用户已有 golden。

---

## 11. 最终审计意见

1. **本轮不是无效修复。** 缓存正确性、包 key 安全、绑定模型、原生竖屏编译、目录声明、Studio 操作、服务拆分和工具链都有实质进展。
2. **但不能以“修复了”替代验收。** R-01 已被真实 DB 证明，R-03/R-04/R-05 已被定向测试证明，R-02 由生产装配直接确定。
3. **先停止新的组件数量和文档扩张。** 继续生成更多 artifact 不会修复发布一致性、错误组件选择和视觉门缺失。
4. **完成标准是生产闭环，而非局部函数。** 必须证明 Source→Variant→Evidence→Publish→Scene→Render→Export/Import→Rollback 在真实 DB、真实存储和真实浏览器中成立。
5. **当前结论仍为 Request Changes。** P0 清零、P1 关键链路关闭、视觉评审不再是 pending、全量验收可复跑之后，才能重新声明整改完成。
