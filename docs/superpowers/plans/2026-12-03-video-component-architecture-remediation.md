# 视频组件化架构全量修复实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在不推翻现有 tovideo 编译器和 Go 渲染链的前提下，修复审计发现的全部问题，形成“Agent 语义创作 → 组件源码与变体 → Go IR 节拍编排 → 可评审、可换肤、可扩展、可回滚的视频交付”闭环。

**Architecture:** 保留 `NodeDefinition/Pack/ArtifactBundle` 与 `Go IR/Projector/capx/River`，新增作者层 `SceneSpec + ComponentSource + ComponentVariant + StyleProfile`。编译只发生在作者/变体阶段，渲染只消费不可变 Artifact；Go IR 继续作为稳定渲染目标，不再承担全部作者语义。

**Tech Stack:** Go 1.x、PostgreSQL/pgx、River、React/TypeScript、Node.js 22+、npm workspaces、tovideo、GSAP、Chrome/chromedp、ffmpeg、resvg、Vitest、Go test、Playwright（现有 UI 测试工具）。

**Spec:** [`tovideo/docs/video-component-architecture-audit.md`](../../../tovideo/docs/video-component-architecture-audit.md)

## Global Constraints

- **先计划、后实现。** 本文档本身就是唯一实施规格；执行时逐项勾选，不得把“以后再说”当作完成。
- **保护用户现有工作区。** 当前仓库存在未提交修改。实现前创建独立 worktree/分支并记录其路径，禁止 `git reset --hard`、覆盖、删除或混入与本计划无关的变更。
- **兼容旧数据。** `IR.schemaVersion=1`、现有 `NodeRef`、NodePackage v9、`reference-svg-v9@1` 继续可读；新增字段必须 `omitempty` 或可选。旧项目默认 `SourceStatus=legacy`。
- **不在渲染帧内调用 Node.js。** 编译仅发生在组件创建、变体切换、SceneSpec 重编译；预览和正式渲染只读 Artifact。
- **不执行任意用户代码。** 新组件默认走 Definition/Pack/Declaration 或 free-scene sanitize；自定义代码只能经受信 Pack 评审、构建、测试后注册。
- **不合并两种时间语义。** 普通元素继续使用 `[StartFrame+1, EndFrame]`，Node 使用 `[S,S+N)`；统一通过 `TimeContract` 映射，禁止隐式换算。
- **FPS 是采样率，不是重定时。** `RenderParams.fps` 只改变 capx 采样与编码频率，IR/Node 的内部时间语义保持不变；重定时必须走 SceneSpec 重编译。
- **尺寸缩放与重排版分离。** 输出缩放保持 CSS 画布并统一 Scale；改变宽高比必须重新运行 SceneSpec/Node 布局，不得只修改 Chrome 视口。
- **保持产物不可变。** 旧 Artifact/Variant 不原地覆盖；换肤、换比例、换 props 都产生新 hash 和新变体，可回滚。
- **组件公开变体必须可验证。** 不允许仅凭 Catalog 声明就显示“支持”。无法编译或宿主不支持的变体必须 `available=false` 并给出原因。
- **保留安全边界。** 所有 key 必须属于当前工作区；禁止外部 URL、任意脚本、未 sanitize SVG、隐式网络访问和跨租户缓存。
- **不以 schema 合法代替视觉质量。** 组件发布同时要求契约、性能、宿主能力和真实视觉证据。
- **不扩大为专业 NLE。** 真人 footage、多视频轨、专业调色/混音仍是明确非目标；相关能力必须显式拒绝，不得伪装成 image node。
- **遵循仓库约束。** 产品迁移从 1001 起，本计划使用 1012/1013；不得修改 001–999 框架迁移，不得删除用户已有文件或 golden。
- **TDD。** 每项实现先写失败测试，确认失败原因正确，再写最小实现；每个任务独立审查、独立提交。
- **提交纪律。** 每个任务只提交自己的文件和测试；不得提交渲染临时文件、日志、`node_modules`、构建产物或意外变化的 golden。
- **完成定义。** 21 个任务和第 24 节全量追踪矩阵全部关闭后，才能宣称“审计问题全部修复”。

---

## 1. 审计覆盖总表

| 审计发现/问题 | 对应任务 | 最终证据 |
|---|---|---|
| F-01 FPS 语义不清 | Task 3 | 24/30/60fps 重采样测试、时长与关键帧不变、API 契约 |
| F-02 尺寸覆盖几何不一致 | Task 2 | inherit/scale/reflow 规则、四边与像素实渲 |
| F-03 Node public events 未进入节拍 | Task 7 | `hero.enter.end` 驱动原生元素/其他节点，精确帧断言 |
| F-04 节点无宿主变换 | Task 8 | translate/opacity/uniform scale 的宿主动画与 profile 校验 |
| F-05 单一 BeatGrid、复杂音乐结构不足 | Task 14 | 多段 TempoMap、变拍、可选音频分析适配器 |
| F-06 多套时间语义认知负担 | Task 1、3、7、14 | 统一 TimeContract canonical vectors |
| F-07 源码与版本合并策略缺失 | Task 4、6、10 | SourceStatus、patch/adopt、无损重编译与回滚 |
| F-08 Node 全量重绘与资源无总预算 | Task 16 | 静态子树缓存、总量预算、顺序/随机 seek 一致 |
| F-09 组件分发步骤过多 | Task 5、12 | 单包导入导出，source/manifest/bundle/assets/fonts/preview 一次校验 |
| F-10 authoring-review 未进入 Go 闭环 | Task 15 | ReviewReport 与 source/variant/render lineage 关联 |
| F-11 Studio 与 MCP 组件能力不一致 | Task 18 | 组件上传、替换、变体、预览的 UI/MCP 对等场景 |
| F-12 文档验收覆盖不足 | Task 19、20、21 | 组件库、API、PRD/C4/验收矩阵更新 |
| ComponentDefinition/Source/Artifact 混淆 | Task 4、5 | 三类对象独立 schema 与持久化 |
| Node 只能导入一次、无替换/回滚 | Task 6 | ReplaceComponent + RestoreVariant |
| Go Theme 重新 Compose 覆盖精修 | Task 9、10 | SceneSpec 驱动换肤，手工语义修改保留 |
| Node 无 StyleRef/变体管理 | Task 4、5、9 | StyleProfileHash + viewport + FPS 的 VariantID |
| Catalog variants 无真实开关 | Task 12、19 | 每个公开变体编译与视觉验收，未通过者 unavailable |
| 元素/布局/风格/动效未正交 | Task 9、10、11 | Content/Placement/Style/Motion 分离并 lowering |
| Go 扩展元素/布局多点修改 | Task 11 | LayoutRegistry 新增布局不改核心 switch |
| 多套 IR/时间/字幕/音频/宿主概念重叠 | Task 1、10、20 | 作者层统一，参考宿主明确非合并范围 |
| Agent 被低层像素工作淹没 | Task 11、13 | SceneSpec/Node Intent 主入口，raw IR 仅专家逃生门 |
| 自由视觉与可复用组件未分车道 | Task 13 | Definition 与 free-scene 两条受控路径 |
| 受信 Pack 扩展流程不清 | Task 13 | Pack 评审、测试、注册、发布清单 |
| 缺少统一组件目录 | Task 12 | native/node/free-scene 同一 ComponentCatalogEntry |
| 缺少精品组件库 | Task 19 | 20 个组件、双比例、变体、源码和 golden |
| ProjectService 多职责/直接 quota 依赖 | Task 17 | Asset/Render/Catalog/Word 服务拆分与架构测试 |
| 接入层直调 render、全局桥接 | Task 17 | RenderService.Cancel、依赖注入、无全局 runtime/cancelEnv |
| 注释/错误文案漂移 | Task 20 | 路由、FPS、协议和默认行为文档一致 |
| 本地状态限制多实例 | Task 17、21 | 无全局 runtime/cancel 状态，DB 终态一致，明确本地缓存边界 |
| 缺少统一视觉质量门槛 | Task 15、19、21 | 自动硬门槛 + 人工/Agent 评审记录 |
| footage/专业 NLE 边界可能被误用 | Task 1、20 | 显式非目标和 `unsupported capability` 验收 |

---

## 2. 目标文件结构

### 2.1 Go 作者层与应用服务

- Create `example/internal/video/app/component_models.go`：ComponentDefinition/Source/Variant/Instance、NodeEventWindow、HostTransform DTO 与校验。
- Create `example/internal/video/app/component_registry.go`：SourceRepository（含 variant 读写）、ComponentCompiler 接口。
- Create `example/internal/video/app/component_service.go`：创建变体、嵌入、替换、恢复变体用例。
- Create `example/internal/video/app/scene_spec.go`：SceneSpec、SourceStatus、作者真值合并与 lowering。
- Create `example/internal/video/app/style_profile.go`：StyleProfile、token 分类、hash 与 native 映射。
- Create `example/internal/video/app/time_contract.go`：普通元素、Node、子实例、采样 FPS、节拍事件映射。
- Create `example/internal/video/app/render_geometry.go`：inherit/scale/reflow 几何决策和输出尺寸计算。
- Create `example/internal/video/app/tempo_map.go`：多段 TempoMap 与旧 BeatGrid 兼容。
- Create `example/internal/video/app/asset_service.go`：提取素材上传、登记、引用与文件授权。
- Create `example/internal/video/app/render_service.go`：渲染提交、取消、状态查询和 RenderCanceler port。
- Create `example/internal/video/app/catalog_service.go`：模板/主题/效果/组件目录。
- Create `example/internal/video/app/review.go`：ReviewReport、ReviewCheck、质量门槛与 lineage。

### 2.2 Go 适配器与前端

- Create `example/internal/video/adapters/tovideo/compiler.go`：作者期 CLI 编译适配器，只执行固定可执行文件和参数。
- Create `example/internal/video/adapters/beat/analysis.go`：可选节拍分析 HTTP 适配器，手动 TempoMap 为默认。
- Create `example/internal/video/adapters/review/review.go`：Go snapshot/contact sheet 与 tovideo review 结果适配。
- Create `example/web/src/api/components.ts`：组件/变体/SceneSpec/评审 API 类型与调用。
- Create `example/web/src/pages/VideoComponentsPage.tsx`：组件导入、替换、变体、预览和评审页面。
- Modify `example/web/src/api/video.ts`：完整 IR/NodeRef/HostTransform 类型。
- Modify `example/web/src/pages/VideoStudioPage.tsx`：组件工作流入口与 raw IR 专家模式提示。

### 2.3 tovideo 作者期工具

- Create `tovideo/node-compiler/scripts/compile-component.mts`：读取 ComponentSource，编译并写出 source/manifest/bundle/asset-manifest/review。
- Create `tovideo/node-compiler/scripts/lib/component-source.ts`：source 校验、canonical hash、variant 身份和 provider 装配。
- Create `tovideo/node-compiler/tests/component-source.test.ts`：NodeSource/Variant 契约测试。
- Create `tovideo/node-compiler/tests/component-variants.e2e.test.ts`：双 inputs/双风格/双比例和公开事件端到端测试。

### 2.4 数据迁移与架构门禁

- Create `example/cmd/app/migrations/1012_video_component_source.up.sql` / `.down.sql`：组件源码与变体表。
- Create `example/cmd/app/migrations/1013_video_scene_spec.up.sql` / `.down.sql`：项目 SceneSpec 与 SourceStatus/sourceHash。
- Create `internal/arch/video_component_boundaries_test.go`：依赖方向、禁止直接 quota/render 导入和包级 runtime 状态的 AST 检查。

### 2.5 文档与契约

- Modify `tovideo/docs/video-capability-c4-architecture.md`：新作者层和运行边界。
- Modify `tovideo/docs/video-studio-product-requirements.md`：新组件/变体/换肤/节拍/验收用例。
- Create `tovideo/docs/video-component-architecture-remediation-closeout.md`：实际交付证据与审计关闭矩阵。
- Modify `docs/openapi.yaml`：组件/变体/SceneSpec/评审端点和 schema。
- Modify `example/cmd/app/main.go`：所有新能力的唯一组合根。

---

## 3. 执行顺序与依赖

```text
T1 基线/范围/TimeContract
 ├─ T2 输出几何修复
 └─ T3 FPS 重采样契约
     └─ T4 Source/Variant 模型与存储
         └─ T5 作者期编译与组件包
             ├─ T6 替换与回滚
             │   ├─ T7 公共事件
             │   │   └─ T8 宿主变换
             │   └─ T9 StyleProfile
             │       └─ T10 SceneSpec 与无损换肤
             │           └─ T11 LayoutRegistry/四维 lowering
             │           └─ T14 TempoMap/节拍分析
             └─ T12 统一目录与单包分发
                 └─ T13 Agent 双通道与受信 Pack
                     └─ T15 评审闭环
                         └─ T16 性能预算/静态缓存
                             └─ T19 精品组件库
 T17 服务拆分与 DI（T4 后并行）
 T18 组件 UI（T12 后）
 T20 API/文档（全部行为稳定后）
 T21 全量验收/发布/关闭审计（全部任务后）
```

每个阶段提交后都可独立回滚。T1–T3 未通过前不得开始组件源码改造；T10 未完成前不得宣称无损换肤；T15 未完成前不得批量发布组件；T21 未通过前不得宣称全部问题修复。

---

### Task 1: 建立兼容基线、范围矩阵与 TimeContract

**Files:**
- Create: `example/internal/video/app/time_contract.go`
- Create: `example/internal/video/app/time_contract_test.go`
- Create: `example/internal/video/app/remediation_test_helpers_test.go`
- Create: `tovideo/docs/video-component-architecture-remediation-closeout.md`
- Test: `example/internal/video/app/shared_canonical_vectors_test.go`
- Test: `example/internal/video/app/node_consumer_test.go`

**Interfaces:**
- Produces: `TimeContract`、`TemporalAnchor`、`OutputTiming`、`NonGoals`，后续所有时间/渲染任务使用同一组定义。
- Does not change runtime behavior in this task.

```go
type TimeContract struct {
    SourceFPS       int
    SamplingFPS     int
    DurationFrames  int
    OrdinaryWindows map[string][2]int // [start+1,end]
    NodeWindows     map[string][2]int // [start,end)
}

type OutputTiming struct {
    SourceFPS      int
    SamplingFPS    int
    OutputFPS      int
    DurationSec    float64
    OutputFrames   int
}

var NonGoals = []string{
    "live-action footage timeline",
    "professional color grading / audio workstation",
    "arbitrary JavaScript component execution",
}
```

- [x] **Step 1: 建立独立 worktree 并记录兼容基线**

Run: `git status --short && git worktree list`
Required: 记录当前修改，创建独立工作目录；不执行 reset/clean，不修改用户既有变更。

- [x] **Step 2: 写失败的 TimeContract 与范围测试**

```go
func TestTimeContractPreservesTwoWindowModels(t *testing.T) {
    tc := TimeContract{SourceFPS: 30, SamplingFPS: 60,
        OrdinaryWindows: map[string][2]int{"title": {1, 10}},
        NodeWindows: map[string][2]int{"hero": {0, 90}}}
    if tc.OrdinaryWindows["title"][0] != 1 { t.Fatal("ordinary start changed") }
    if tc.NodeWindows["hero"][1]-tc.NodeWindows["hero"][0] != 90 { t.Fatal("node duration changed") }
}

func TestFPSSamplingDoesNotRetime(t *testing.T) {
    got := OutputTiming{SourceFPS: 30, SamplingFPS: 60, OutputFPS: 60, DurationSec: 3, OutputFrames: 180}
    if got.DurationSec != 3 { t.Fatalf("duration = %v", got.DurationSec) }
}
```

Run: `go test ./example/internal/video/app -run 'TestTimeContract|TestFPSSampling'`
Expected: FAIL because `TimeContract`/`OutputTiming` are absent.

- [x] **Step 3: 实现契约与范围矩阵**

Implement the DTO above plus `NewOutputTiming(sourceFPS,samplingFPS int,durationSec float64) OutputTiming`，其帧公式为 `ceil(durationSec × samplingFPS)`；另以现有 snap tolerance 处理浮点误差。

在 closeout 文档写入：

- 普通元素与 Node 窗口不可互换。
- `params.fps` 是采样率，不重定时。
- footage、专业 NLE、任意 JS 为非目标，显式拒绝而非隐式扩展。
- VideoComposer/resvg/WAAPI/HyperFrames 保留为参考宿主，不与 Go 产品宿主强行合并。

- [x] **Step 4: 运行基线与范围测试**

Run: `go test ./example/internal/video/app -run 'TestTimeContract|TestFPSSampling' && go test ./example/internal/video/app -run 'TestValidate|TestNode'`
Expected: PASS，且现有 Node/IR 测试无回归。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app/time_contract.go example/internal/video/app/time_contract_test.go example/internal/video/app/remediation_test_helpers_test.go tovideo/docs/video-component-architecture-remediation-closeout.md
git commit -m "docs(video): define temporal and component remediation contracts"
```

### Task 2: 修复输出尺寸与缩放/重排版几何

**Files:**
- Create: `example/internal/video/app/render_geometry.go`
- Create: `example/internal/video/app/render_geometry_test.go`
- Modify: `example/internal/video/app/service.go:93-174`
- Modify: `example/internal/video/render/render_pipeline.go:75-95`
- Modify: `platform/capx/renderer.go:68-121`
- Modify: `platform/capx/encode.go:135-158`
- Test: `platform/capx/encode_internal_test.go`
- Test: `example/internal/video/testdata/render_geometry_capx_test.go`

**Interfaces:**
- Consumes: Task 1 的 `OutputTiming` 和现有 `RenderParams`。
- Produces: `OutputMode`、`GeometryDecision`、`ResolveGeometry`、`OutputDimensions`。

```go
type OutputMode string
const (
    OutputInherit OutputMode = "inherit"
    OutputScale   OutputMode = "scale"
    OutputReflow  OutputMode = "reflow"
)

type GeometryDecision struct {
    Mode          OutputMode
    ViewportW     int
    ViewportH     int
    BitmapW       int
    BitmapH       int
    Scale         float64
    RequiresScene bool
}

func ResolveGeometry(ir *IR, p RenderParams) (GeometryDecision, error)
func (d GeometryDecision) OutputDimensions() (width, height int)
```

`RenderParams` 同时增加 `OutputMode OutputMode 'json:"output_mode,omitempty"'`，零值为 inherit；只有显式 `scale` 才允许改变输出尺寸，比例变化一律要求 SceneSpec reflow。

规则：

- `inherit`：仅当 width/height 为零或等于 IR meta 时接受。
- `scale`：要求目标宽高比与 IR 相同（绝对误差 ≤1e-9），CSS viewport 保持原尺寸，`Scale=min(targetW/metaW,targetH/metaH)`；最终宽高必须为偶数。
- `reflow`：禁止作为简单 RenderParams 执行，返回 `RequiresScene=true`；调用方必须走 Task 10 的 `RecomposeScene`，重新计算原生布局与 Node variants。
- 非偶数尺寸和比例不一致返回 `E_VIDEO_RENDER_PARAMS_INVALID`，不扣配额。

- [x] **Step 1: 写失败的几何与编码测试**

```go
func TestResolveGeometryScaleKeepsCSSViewport(t *testing.T) {
    ir := validIRWithNode(1080, 1920, 30)
    got, err := ResolveGeometry(ir, RenderParams{OutputMode: OutputScale, Width: 540, Height: 960})
    if err != nil { t.Fatal(err) }
    if got.ViewportW != 1080 || got.ViewportH != 1920 || got.Scale != 0.5 {
        t.Fatalf("unexpected geometry: %+v", got)
    }
    if w,h := got.OutputDimensions(); w != 540 || h != 960 { t.Fatalf("bitmap=%dx%d",w,h) }
}

func TestResolveGeometryRejectsAspectOverride(t *testing.T) {
    _, err := ResolveGeometry(validIRWithNode(1080,1920,30), RenderParams{Width:1920,Height:1080})
    if err == nil { t.Fatal("expected reflow-required error") }
}
```

Run: `go test ./example/internal/video/app -run TestResolveGeometry && go test ./platform/capx -run 'TestEncodePNGStreamArgs.*Scale'`
Expected: FAIL because geometry policy and scale-aware output dimensions are absent.

- [x] **Step 2: 实现几何策略与 capx 输出尺寸**

实现 `ResolveGeometry`，让 `capx.FrameSpec` 继续以原 CSS 尺寸作为 viewport，同时编码器使用 `GeometryDecision.OutputDimensions()` 得到的实际 bitmap 尺寸。

在 capx 增加：

```go
func (s FrameSpec) EncodedDimensions() (int, int) {
    scale := s.Scale
    if scale == 0 { scale = 1 }
    return even(int(float64(s.Width)*scale)), even(int(float64(s.Height)*scale))
}

func even(v int) int {
    if v%2 != 0 { return v + 1 }
    return v
}
```

`encodePNGStreamArgs` 使用编码尺寸校验及 scale filter，保持 `libx264/yuv420p` 和流式 PNG 不变。

- [x] **Step 3: 写 capx 实渲验证**

Run: `go test -tags capx ./example/internal/video/testdata -run 'TestRenderGeometry_(Half|Double|AspectReject)'`
Required cases:
- 1080×1920 → 540×960：四边完整、节点位置等比、输出 540×960。
- 1080×1920 → 2160×3840：无裁切、输出 2160×3840。
- 1080×1920 → 1920×1080：提交拒绝且无 quota/render row/job。
- Node 内文本不重排；比例变化必须走 `RequiresScene`。

- [x] **Step 4: 运行相关回归**

Run: `go test ./example/internal/video/app ./example/internal/video/render ./platform/capx && go test -tags capx ./example/internal/video/testdata -run 'TestRenderGeometry|TestFreeScene'`
Expected: PASS；无新 golden 被无意覆盖。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app/render_geometry.go example/internal/video/app/render_geometry_test.go example/internal/video/app/service.go example/internal/video/render/render_pipeline.go platform/capx/renderer.go platform/capx/encode.go platform/capx/encode_internal_test.go example/internal/video/testdata/render_geometry_capx_test.go
git commit -m "fix(video): separate output scaling from scene reflow"
```

### Task 3: 明确 FPS 重采样并冻结时间契约

**Files:**
- Modify: `example/internal/video/app/service.go:144-151`
- Modify: `example/internal/video/render/render_pipeline.go:75-88`
- Modify: `example/internal/video/app/timeline-builder.js:943-966`
- Create: `example/internal/video/testdata/render_fps_capx_test.go`
- Modify: `tovideo/docs/video-studio-product-requirements.md`

**Interfaces:**
- Consumes: Task 1 的 `OutputTiming` 和 Task 2 的几何策略。
- Produces: `SamplingPlan`、`BuildSamplingPlan`，供 pipeline 与 MCP/REST 文档共用。

```go
type SamplingPlan struct {
    SourceFPS     int
    OutputFPS     int
    DurationSec   float64
    OutputFrames  int
}

func BuildSamplingPlan(ir *IR, outputFPS int) SamplingPlan
```

- [x] **Step 1: 写失败的 FPS 重采样实渲测试**

```go
func TestNodeDurationIsStableAcrossOutputFPS(t *testing.T) {
    for _, fps := range []int{24,30,60} {
        got := BuildSamplingPlan(nodeIRWithFrames(90,30), fps)
        if got.SourceFPS != 30 || got.OutputFPS != fps { t.Fatalf("plan=%+v",got) }
        if got.DurationSec != 3 { t.Fatalf("fps=%d duration=%v",fps,got.DurationSec) }
        if got.OutputFrames != int(math.Ceil(3*float64(fps))) { t.Fatalf("frames=%d",got.OutputFrames) }
    }
}
```

Run: `go test ./example/internal/video/app -run TestNodeDurationIsStableAcrossOutputFPS`
Expected: FAIL until `BuildSamplingPlan` exists。

- [x] **Step 2: 实现 SamplingPlan 并修正文案**

- pipeline 从 `SamplingPlan` 取输出 FPS 和 OutputFrames；`BuildSamplingPlan` 在 `outputFPS<=0` 时继承 `ir.Meta.FPS`，与现有 normalize 规则一致。
- Projector/NodeRef/BeatGrid 继续使用 SourceFPS。
- 将 FPS 错误文案改为完整集合 `18,20,24,25,30,50,60`。
- 在 PRD 和 MCP 描述中明确“输出采样率”，禁止将其宣传为节点重定时。

- [x] **Step 3: 验证 24/30/60fps 的时长与关键动作**

Run: `go test -tags capx ./example/internal/video/testdata -run 'TestRenderFPS_(24|30|60)'`
Required:
- 同一个 90 帧、30fps、3 秒节点，输出时长均为约 3 秒。
- 输出帧数分别为 72/90/180（如采用 24/30/60）。
- enter 中点、complete、循环峰值的时间误差不超过一个输出帧。
- 不出现节点加速、减速或窗口截断。

- [x] **Step 4: 运行时间与节奏回归**

Run: `go test ./example/internal/video/app && go test -tags capx ./example/internal/video/testdata -run 'TestRenderFPS|TestMusicVisual|TestFilm01'`
Expected: PASS。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app/service.go example/internal/video/render/render_pipeline.go example/internal/video/app/timeline-builder.js example/internal/video/testdata/render_fps_capx_test.go tovideo/docs/video-studio-product-requirements.md
git commit -m "fix(video): define output fps as resampling without retiming"
```

### Task 4: 建立 ComponentDefinition/Source/Variant 与持久化模型

**Files:**
- Create: `example/internal/video/app/component_models.go`
- Create: `example/internal/video/app/style_profile.go`
- Create: `example/internal/video/app/component_registry.go`
- Create: `example/internal/video/adapters/components/pg_store.go`
- Create: `example/internal/video/adapters/components/pg_store_test.go`
- Create: `example/cmd/app/migrations/1012_video_component_source.up.sql`
- Create: `example/cmd/app/migrations/1012_video_component_source.down.sql`

**Interfaces:**
- Produces: 后续所有组件任务的统一 DTO 和存储接口；不得另起同义模型。

```go
type ComponentKind string
const (
    ComponentNative    ComponentKind = "native"
    ComponentNode      ComponentKind = "node"
    ComponentFreeScene ComponentKind = "free-scene"
)

type Viewport struct {
    Width  float64 `json:"width"`
    Height float64 `json:"height"`
}

type TempoSegment struct {
    ID          string  `json:"id"`
    StartFrame  int     `json:"startFrame"`
    BPM         float64 `json:"bpm"`
    BeatsPerBar int     `json:"beatsPerBar"`
    PhaseFrame  int     `json:"phaseFrame"`
}

type NodeEventWindow struct {
    Start int `json:"start"`
    End   int `json:"end"`
}

type HostTransform struct {
    Opacity   *ScalarTween `json:"opacity,omitempty"`
    Scale     *ScalarTween `json:"scale,omitempty"`
    Translate *PointTween  `json:"translate,omitempty"`
}

type ScalarTween struct {
    From           float64  `json:"from"`
    To             float64  `json:"to"`
    AtFrame        *int     `json:"atFrame,omitempty"`
    AtBeat         *BeatRef `json:"atBeat,omitempty"`
    DurationFrames int      `json:"durationFrames"`
    Easing         string   `json:"easing,omitempty"`
}

type PointTween struct {
    From           Point    `json:"from"`
    To             Point    `json:"to"`
    AtFrame        *int     `json:"atFrame,omitempty"`
    AtBeat         *BeatRef `json:"atBeat,omitempty"`
    DurationFrames int      `json:"durationFrames"`
    Easing         string   `json:"easing,omitempty"`
}

type ComponentDefinition struct {
    Ref          string         `json:"ref"` // e.g. hero-title@3
    Kind         ComponentKind  `json:"kind"`
    InputSchema  json.RawMessage `json:"inputSchema"`
    Slots        json.RawMessage `json:"slots,omitempty"`
    Variants     json.RawMessage `json:"variants"`
    Capabilities []string       `json:"capabilities"`
    Events       []string       `json:"events"`
    Anchors      []string       `json:"anchors"`
}

type SourceContext struct {
    AlgorithmSetVersion string          `json:"algorithmSetVersion"`
    Seed                int64           `json:"seed"`
    Assets              json.RawMessage `json:"assets"`
    Measurements        json.RawMessage `json:"measurements"`
}

type ComponentSource struct {
    ID            string          `json:"id"`
    WorkspaceID   string          `json:"workspaceId"`
    DefinitionRef string          `json:"definitionRef"`
    Kind          ComponentKind   `json:"kind"`
    Inputs        json.RawMessage `json:"inputs"`
    Context       SourceContext   `json:"context"`
    SourceHash    string          `json:"sourceHash"`
}

type ComponentVariant struct {
    ID                string                     `json:"id"`
    SourceID          string                     `json:"sourceId"`
    SourceHash        string                     `json:"sourceHash"`
    WorkspaceID       string                     `json:"workspaceId"`
    Style             StyleProfile               `json:"style"`
    Viewport          Viewport                   `json:"viewport"`
    FPS               int                        `json:"fps"`
    ConsumerProfile   string                     `json:"consumerProfile"`
    ArtifactKind      string                     `json:"artifactKind"` // node-bundle|go-ir
    IRSnapshot        json.RawMessage            `json:"irSnapshot,omitempty"`
    VariantHash       string                     `json:"variantHash"`
    ManifestKey       string                     `json:"manifestKey"`
    BundleKey         string                     `json:"bundleKey"`
    BundleHash        string                     `json:"bundleHash"`
    BundleBytesSHA256 string                     `json:"bundleBytesSha256"`
    Events            map[string]NodeEventWindow `json:"events"`
    Degraded          []string                   `json:"degraded,omitempty"`
    Status            string                     `json:"status"` // draft|published|rejected
    Review            json.RawMessage            `json:"review,omitempty"`
    ReviewOverrideReason string                  `json:"reviewOverrideReason,omitempty"`
}

type ComponentVariantManifest struct {
    ManifestVersion   string                     `json:"manifestVersion"` // 1
    ArtifactKind      string                     `json:"artifactKind"`    // go-ir
    SourceHash        string                     `json:"sourceHash"`
    VariantHash       string                     `json:"variantHash"`
    BundleHash        string                     `json:"bundleHash"`
    BundleBytesSHA256 string                     `json:"bundleBytesSha256"`
    Viewport          Viewport                   `json:"viewport"`
    FPS               int                        `json:"fps"`
    Events            map[string]NodeEventWindow `json:"events,omitempty"`
}

type SourceRepository interface {
    PutSource(context.Context, *ComponentSource) error
    Source(context.Context, string, string) (*ComponentSource, error)
    PutVariant(context.Context, *ComponentVariant) error
    Variant(context.Context, string, string) (*ComponentVariant, error)
    VariantByHash(context.Context, string, string) (*ComponentVariant, error)
}
```

`StyleProfile` 在本任务仅定义 DTO 与 hash，Task 9 实现 token 应用：

```go
type NodeStyleRef struct {
    Name    string `json:"name"`
    Version string `json:"version"`
}

type StyleProfile struct {
    Name       string           `json:"name"`
    Version    string           `json:"version"`
    Node       NodeStyleRef     `json:"node"`
    Visual     VisualTokens     `json:"visual"`
    Typography TypographyTokens `json:"typography"`
    Layout     LayoutTokens     `json:"layout"`
    Motion     MotionTokens     `json:"motion"`
}

type VisualTokens struct {
    Background string `json:"background"`
    Text       string `json:"text"`
    Accent     string `json:"accent"`
    Muted      string `json:"muted"`
    Surface    string `json:"surface"`
    Stroke     string `json:"stroke"`
}
type TypographyTokens struct {
    Family     string  `json:"family"`
    Weight     string  `json:"weight"`
    Scale      float64 `json:"scale"`
    LineHeight float64 `json:"lineHeight"`
}
type LayoutTokens struct {
    SafeMargin  float64 `json:"safeMargin"`
    Gap         float64 `json:"gap"`
    BlockHeight float64 `json:"blockHeight"`
    Small       float64 `json:"small"`
    Medium      float64 `json:"medium"`
    Large       float64 `json:"large"`
}
type MotionTokens struct {
    Mood           string         `json:"mood"`
    Enter          string         `json:"enter"`
    Exit           string         `json:"exit"`
    Easing         string         `json:"easing"`
    DurationFrames int            `json:"durationFrames"`
    Tempo          *TempoSegment  `json:"tempo,omitempty"`
}

func (s StyleProfile) Hash() string
func (s StyleProfile) NodeStyleRef() (name, version string)
```

- [x] **Step 1: 写失败的 schema/hash/迁移测试**

```go
func TestVariantIdentityChangesWithStyleViewportAndSource(t *testing.T) {
    base := validComponentSource()
    a := variantFor(base, "ink@1", Viewport{1080,1920}, 30)
    b := variantFor(base, "midnight@1", Viewport{1080,1920}, 30)
    c := variantFor(base, "ink@1", Viewport{1920,1080}, 30)
    if a.VariantHash == b.VariantHash || a.VariantHash == c.VariantHash || b.VariantHash == c.VariantHash {
        t.Fatal("variant identity is not discriminating")
    }
    if a.SourceHash != b.SourceHash { t.Fatal("source identity must not depend on style") }
}
```

Run: `go test ./example/internal/video/app -run 'TestVariantIdentity|TestComponentSourceHash' && go test ./example/cmd/app -run 'TestMigration1012'`
Expected: FAIL because DTO/table/hash do not exist。

- [x] **Step 2: 实现 DTO、hash 和 1012 迁移**

`sourceHash = sha256(canonicalJSON(definitionRef+kind+inputs+context))`。
`variantHash = sha256(sourceHash+style.Hash()+viewport+fps+consumerProfile)`。

`ArtifactKind=node-bundle` 用于 Node/FreeScene，沿用 NodePackage v9 与 nodes key；`ArtifactKind=go-ir` 用于原生模板，保存 canonical IR snapshot，并以 `video/<ws>/variants/<variantHash>.ir.json` 和 `.variant.json` 保存变体及 manifest。两种格式都保留 bundleHash/bundleBytesSha256，但不得把 go-ir 当作 Node Bundle 上传。
Canonical JSON 复用 Node canonical 规则，禁止依赖 Go map 随机顺序。

迁移至少包含：

- `video_component_source`：id/workspace_id/definition_ref/kind/inputs/context/source_hash/timestamps；`(workspace_id,source_hash)` 唯一。
- `video_component_variant`：id/source_id/source_hash/workspace_id/style/viewport/fps/consumer_profile/artifact_kind/ir_snapshot/variant_hash/manifest_key/bundle_key/bundle_hash/bundle_bytes_sha256/events/degraded/status/review/review_override_reason/created_at；`status` 为 draft/published/rejected，默认 draft，`(workspace_id,variant_hash)` 唯一，source_id 级联。
- 所有 workspace 外键与查询都带 tenant 谓词。

- [x] **Step 3: 实现 PostgreSQL Repository 与租户测试**

实现 PostgreSQL Repository 与租户测试，返回值均为防御性拷贝，调用方不得通过修改返回值改变存储中的 source/variant。

测试同 hash 幂等、同 source 多变体、跨工作区读取返回 not found、VariantByHash 不返回其他租户数据。

Run: `go test ./example/internal/video/adapters/components -run 'TestPGStore'`
Expected: PASS after implementation。

- [x] **Step 4: 运行迁移 up/down/up 和 app 回归**

Run: `go test ./example/cmd/app -run 'TestMigration1012|TestVideoMigrations' && go test ./example/internal/video/app`
Expected: PASS，既有视频迁移不受影响。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app/component_models.go example/internal/video/app/style_profile.go example/internal/video/app/component_registry.go example/internal/video/adapters/components example/cmd/app/migrations/1012_video_component_source.up.sql example/cmd/app/migrations/1012_video_component_source.down.sql
git commit -m "feat(video): add component source and variant persistence"
```

### Task 5: 实现作者期 tovideo 编译器与可重编译源码包

**Files:**
- Create: `tovideo/node-compiler/scripts/lib/component-source.ts`
- Create: `tovideo/node-compiler/scripts/compile-component.mts`
- Create: `tovideo/node-compiler/tests/component-source.test.ts`
- Create: `tovideo/node-compiler/tests/component-variants.e2e.test.ts`
- Create: `example/internal/video/adapters/tovideo/compiler.go`
- Create: `example/internal/video/adapters/tovideo/compiler_test.go`
- Create: `example/internal/video/app/component_service.go`
- Create: `example/internal/video/app/component_service_test.go`
- Modify: `example/cmd/app/main.go`

**Interfaces:**
- Consumes: Task 4 的 ComponentSource/StyleProfile/Viewport。
- Produces: `ComponentCompiler`、`CompiledVariant` 和固定 CLI 协议。

```go
type ComponentCompiler interface {
    Compile(ctx context.Context, source ComponentSource, style StyleProfile,
        viewport Viewport, fps int) (*CompiledVariant, error)
}

type CompiledVariant struct {
    SourceHash       string
    VariantHash      string
    ArtifactKind     string // node-bundle|go-ir
    IRSnapshot       []byte
    Manifest         []byte
    Bundle           []byte
    AssetManifest    []byte
    Events           map[string]NodeEventWindow
    Degraded         []string
}

func (s *ComponentService) CreateVariant(ctx context.Context, p *webx.Principal,
    source ComponentSource, style StyleProfile, viewport Viewport, fps int) (*ComponentVariant, error)
```

CLI 输入为 `--source <file> --style <file> --viewport <WxH> --fps <n> --asset-dir <dir> --out <dir>`；输出 `source.json/manifest.json/bundle.json/assets.json/review.json`。Go 只通过 `exec.CommandContext` 调用固定 `TOVIDEO_COMPILER_PATH` 与 `TOVIDEO_COMPILER_SCRIPT`，不拼接 shell 字符串。

- [x] **Step 1: 写失败的编译契约测试**

```ts
it('recompiles one source into two style variants without mutating the first', async () => {
  const source = heroSource({ title: 'Agent 创作' });
  const ink = await compileComponent(source, style('ink@1'), viewport(1080,1920), 30);
  const midnight = await compileComponent(source, style('midnight@1'), viewport(1080,1920), 30);
  expect(midnight.variantHash).not.toBe(ink.variantHash);
  expect(midnight.sourceHash).toBe(ink.sourceHash);
  expect(ink.manifest.background).toBe('transparent');
  expect(midnight.events.enter).toBeDefined();
});
```

Run: `npm test --workspace semantic-node-compiler -- --run component-source component-variants`
Expected: FAIL because the compiler CLI/source adapter is absent。

- [x] **Step 2: 实现 tovideo 编译 CLI**

- 用现有 `createNodeCompiler`、Pack SDK、measurement-resvg、assets-local-svg 和 `buildNodePackageTexts`。
- 根据 DefinitionRef 选择已注册 Definition，不执行 source 中的函数。
- 将 style/viewport/fps 纳入编译 context 和 variantHash。
- 写出原始 ComponentSource，确保后续可重编译；Artifact 不保存可变引用。
- 对 capabilities 做预检，video-frame-sampling/video-playback 返回明确 unsupported。

- [x] **Step 3: 实现 Go CLI 适配器与资源清理**

- 将 storagex 资产按 manifest 物化到临时目录，限制为现有单资产 64MiB。
- 使用 5 分钟编译超时，取消时杀进程并清理临时目录。
- `TOVIDEO_COMPILER_*` 未配置时返回 `E_COMPONENT_COMPILER_UNAVAILABLE`；预编译 NodePackage 导入仍可用。
- `ArtifactKind=go-ir` 的原生组件不调用 Node CLI，直接由 `lowerSceneDefault` 生成 IR snapshot 和 variant manifest；Node/FreeScene 才走 tovideo CLI。
- 校验 CLI 输出的双 hash、profile、events 和 bundle 大小，再由 `ComponentService.CreateVariant` 完成 source/variant 的幂等落库、资产登记和审计；Task 15 在该入口增加评审门。

- [x] **Step 4: 验证双 inputs/双风格/双比例与确定性**

Run: `npm test --workspace semantic-node-compiler -- --run component-source component-variants && go test ./example/internal/video/adapters/tovideo -run 'TestCompiler' && go test ./example/internal/video/app -run 'TestCreateVariant'`
Required:
- 同一 source 两次编译字节一致。
- 不同 inputs/style/viewport 产生不同 variantHash。
- 原始 source 可再次编译，events 完整。
- Go 未配置编译器时结构化降级，无临时文件残留。

- [x] **Step 5: 提交**

```bash
git add tovideo/node-compiler/scripts/lib/component-source.ts tovideo/node-compiler/scripts/compile-component.mts tovideo/node-compiler/tests/component-source.test.ts tovideo/node-compiler/tests/component-variants.e2e.test.ts example/internal/video/adapters/tovideo example/internal/video/app/component_service.go example/internal/video/app/component_service_test.go example/cmd/app/main.go
git commit -m "feat(video): compile component sources into immutable variants"
```

### Task 6: 实现组件替换、恢复旧变体与版本 lineage

**Files:**
- Modify: `example/internal/video/app/component_service.go`
- Modify: `example/internal/video/app/component_service_test.go`
- Modify: `example/internal/video/app/node_ir.go`
- Modify: `example/internal/video/app/node_service.go`
- Modify: `example/internal/video/adapters/mcp/node_tools.go`
- Modify: `example/internal/video/adapters/http/node_upload.go`

**Interfaces:**
- Consumes: Task 4 Repository、Task 5 ComponentCompiler、现有 Mutate。
- Produces: `ComponentService.Replace`、`RestoreVariant`、扩展 NodeRef。

```go
type NodeRef struct {
    ManifestKey       string             `json:"manifestKey"`
    BundleKey         string             `json:"bundleKey"`
    BundleHash        string             `json:"bundleHash"`
    BundleBytesSHA256 string             `json:"bundleBytesSha256"`
    SourceID          string             `json:"sourceId,omitempty"`
    VariantID         string             `json:"variantId,omitempty"`
    Events            map[string]NodeEventWindow `json:"events,omitempty"`
    AtFrame           *int               `json:"atFrame,omitempty"`
    AtBeat            *BeatRef           `json:"atBeat,omitempty"`
    FrameCount        int                `json:"frameCount"`
    FPS               int                `json:"fps"`
    ViewportW         float64            `json:"viewportW"`
    ViewportH         float64            `json:"viewportH"`
    Assets            []NodeAssetBinding `json:"assets,omitempty"`
    Fonts             []NodeFontBinding  `json:"fonts,omitempty"`
    Host              *HostTransform     `json:"host,omitempty"`
}

func (s *ComponentService) Replace(ctx context.Context, p *webx.Principal,
    projectID, elementID, variantID string, expectedVersion *int) (int, error)
func (s *ComponentService) RestoreVariant(ctx context.Context, p *webx.Principal,
    projectID, elementID, variantID string, expectedVersion *int) (int, error)
```

`HostTransform` 在本任务只声明指针，Task 8 实现。`SourceID/VariantID` 必须指向当前工作区且与 NodeRef 描述一致。替换保留 elementID、x/y、atFrame/atBeat、Host 和其他手工字段；版本只递增一次。

- [x] **Step 1: 写失败的替换与回滚测试**

```go
func TestReplacePreservesPlacementAndAllowsRollback(t *testing.T) {
    oldV, newV := variant("old"), variant("new")
    svc := newComponentServiceWithVariants(oldV,newV)
    version, err := svc.Replace(ctx, owner, "project", "hero", newV.ID, intp(4))
    if err != nil { t.Fatal(err) }
    if version != 5 { t.Fatalf("version=%d",version) }
    got := projectNodeRef("hero")
    if got.VariantID != newV.ID || got.AtFrame == nil || *got.AtFrame != 48 || got.ViewportW != 960 {
        t.Fatalf("placement lost: %+v",got)
    }
    if _,err := svc.RestoreVariant(ctx,owner,"project","hero",oldV.ID,intp(5)); err != nil { t.Fatal(err) }
    if projectNodeRef("hero").VariantID != oldV.ID { t.Fatal("rollback failed") }
}
```

Run: `go test ./example/internal/video/app -run 'TestReplacePreservesPlacementAndAllowsRollback|TestReplaceRejectsForeignVariant'`
Expected: FAIL because Replace/RestoreVariant are absent。

- [x] **Step 2: 实现替换与恢复**

- 在同一 Mutate 事务内校验 variant、工作区、元素存在性、expectedVersion 和 `status=published`；draft/rejected 只能用于诊断，不能嵌入。
- 更新 key/hash/events/frameCount/FPS/viewport，不重写 placement/Host；只有 `ArtifactKind=node-bundle` 才能写入 NodeRef，go-ir 只能进入 SceneSpec/native lowering。
- 旧 variant 只解除当前实例引用，不删除 Artifact。
- `RestoreVariant` 使用同一实现但记录 `video.component.restored` 审计。
- 添加 MCP `video_replace_component` 和 REST `PUT /api/video/projects/{id}/components/{elementID}/variant`。

- [x] **Step 3: 验证双入口、冲突与回滚**

Run: `go test ./example/internal/video/app -run 'TestReplace|TestRestoreVariant' && go test ./example/internal/video/adapters/mcp -run 'TestReplaceComponent' && go test ./example/internal/video/adapters/http -run 'TestReplaceComponent'`
Expected: PASS；版本冲突不覆盖、跨租户 variant 拒绝、重复替换幂等。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/component_service.go example/internal/video/app/component_service_test.go example/internal/video/app/node_ir.go example/internal/video/app/node_service.go example/internal/video/adapters/mcp/node_tools.go example/internal/video/adapters/http/node_upload.go example/internal/video/testdata/node_event_choreography_capx_test.go
git commit -m "feat(video): replace and restore component variants safely"
```

### Task 7: 将 Node public events 接入宿主节拍与依赖编排

**Files:**
- Modify: `example/internal/video/app/node_ir.go`
- Modify: `example/internal/video/app/node_package.go`
- Modify: `example/internal/video/app/ir.go:405-604`
- Create: `example/internal/video/app/node_events.go`
- Create: `example/internal/video/app/node_events_test.go`
- Modify: `example/internal/video/app/component_service.go`
- Modify: `example/internal/video/app/node-consumer.js`

**Interfaces:**
- Consumes: Task 4 的 `ComponentVariant.Events`、Task 6 的替换流程。
- Produces: `NodeEventWindow`、`NodeEventRef`、`ResolveNodeEvent`，供 TempoMap/SceneSpec 使用。

```go
// NodeEventWindow 已在 Task 4 声明，本任务只实现事件映射。
type EventBoundary string
const ( EventStart EventBoundary = "start"; EventEnd EventBoundary = "end" )

type NodeEventRef struct {
    ElementID string        `json:"elementId"`
    Name      string        `json:"name"` // enter, complete, step.one, reveal.answer...
    Boundary  EventBoundary `json:"boundary"`
}

func ResolveNodeEvent(ir *IR, ref NodeEventRef) (int, error)
```

`BeatMoment` 增加可选 `NodeEvent *NodeEventRef`。`momentFrame` 通过 `resolveNodeWindow` 得 S，再返回 `S + event.Start/End`。未声明事件、私有事件、实例不存在、边界非法均返回字段级错误。

- [x] **Step 1: 写失败的事件映射与顺序测试**

```go
func TestNativeAnimationStartsAfterPublicNodeEvent(t *testing.T) {
    ir := validIRWithNodeAtFrame(48)
    ir.Elements[0].Node.Events = map[string]NodeEventWindow{
        "enter": {Start:0,End:12}, "step.reveal": {Start:24,End:30},
    }
    ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{ID:"reveal", NodeEvent:&NodeEventRef{ElementID:"hero",Name:"step.reveal",Boundary:EventStart}})
    got, err := BeatFrame(ir, &BeatRef{Moment:"reveal",OffsetFrames:2})
    if err != nil || got != 74 { t.Fatalf("frame=%d err=%v",got,err) } // 48+24+2
}
```

Run: `go test ./example/internal/video/app -run 'TestNativeAnimationStartsAfterPublicNodeEvent|TestUnknownNodeEventRejected'`
Expected: FAIL because NodeEventRef/ResolveNodeEvent are absent。

- [x] **Step 2: 实现事件加载、映射和校验**

- DescriptorFromManifest/ComponentService 将 manifest events 转为不可变 `NodeRef.Events`。
- 新变体替换时整体替换事件快照，禁止手工伪造。
- BeatMoment/AtBeat/Node AtFrame 按 TimeContract 统一计算。
- `video_embed_node` 返回公开事件，便于 Agent 编排。
- Node Consumer 保持重放，不在每帧重新查询事件。

- [x] **Step 3: 验证原生元素、其他节点与字幕/音效触发**

Run: `go test ./example/internal/video/app -run 'TestNodeEvent|TestNativeAnimationStartsAfterPublicNodeEvent' && go test -tags capx ./example/internal/video/testdata -run 'TestNodeEventChoreography'`
Required:
- `hero.step.reveal.start +2` 驱动原生标题。
- `hero.complete.end` 驱动第二节点。
- 同一事件可驱动字幕/音效时刻。
- 未公开内部 ID、越界事件、错误 Boundary 均失败关闭。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/node_ir.go example/internal/video/app/node_package.go example/internal/video/app/ir.go example/internal/video/app/node_events.go example/internal/video/app/node_events_test.go example/internal/video/app/component_service.go example/internal/video/app/node-consumer.js example/internal/video/testdata/node_event_choreography_capx_test.go
git commit -m "feat(video): compose native and node timelines from public events"
```

### Task 8: 实现受限 HostTransform 与组件级运镜

**Files:**
- Create: `example/internal/video/app/host_transform.go`
- Create: `example/internal/video/app/host_transform_test.go`
- Modify: `example/internal/video/app/node_ir.go`
- Modify: `example/internal/video/app/projector.go`
- Modify: `example/internal/video/app/node-consumer.js`
- Modify: `example/internal/video/app/timeline-builder.js`
- Create: `example/internal/video/testdata/host_transform_capx_test.go`

**Interfaces:**
- Consumes: Task 7 的事件与时间锚点。
- Produces: `HostTransform`、`ScalarTween`、`PointTween` 的校验、采样和 `HostProfile`；三个 DTO 已在 Task 4 声明，本任务不重复定义。

```go
type HostProfile struct {
    AllowTranslate     bool
    AllowOpacity       bool
    AllowUniformScale  bool
}

var DefaultHostProfile = HostProfile{AllowTranslate:true, AllowOpacity:true, AllowUniformScale:true}
```

`HostProfile` 是 Go 宿主配置，**不是** Artifact v9 requirement，也不改变 `reference-svg-v9@1`；每个 HostTransform 按 profile 拒绝未声明能力。

```go
type HostFrameState struct {
    Opacity    float64
    Scale      float64
    TranslateX float64
    TranslateY float64
}

func sampleHostTransform(t *HostTransform, frame int) HostFrameState
```

约束：opacity ∈[0,1]，uniform scale ∈[0.1,8]，durationFrames>0，atFrame/atBeat 必须且只能选择一个，easing 复用 validEasings，缩放绕组件中心。Scale 只改变宿主显示，不重排 Node 文本；profile 必须显式声明 uniform-scale 支持。

- [x] **Step 1: 写失败的 HostTransform 验证与视觉测试**

```go
func TestHostTransformSamplesCenteredUniformScale(t *testing.T) {
    tr := &HostTransform{Scale:&ScalarTween{From:1,To:2,AtFrame:intp(10),DurationFrames:10}}
    got := sampleHostTransform(tr,15)
    if got.Scale != 1.5 { t.Fatalf("scale=%v",got.Scale) }
    if got.Opacity != 1 || got.TranslateX != 0 { t.Fatal("default changed") }
}

func TestHostTransformRejectsNonUniformOrInvalid(t *testing.T) {
    if err := ValidateHostTransform(&HostTransform{Scale:&ScalarTween{From:1,To:0,AtFrame:intp(0),DurationFrames:10}}); err == nil {
        t.Fatal("scale zero must fail")
    }
}
```

Run: `go test ./example/internal/video/app -run 'TestHostTransform'`
Expected: FAIL because HostTransform/validation/sampler are absent。

- [x] **Step 2: 实现宿主变换与确定性采样**

- Projector 把 HostTransform 放入 nodePackage payload。
- Node Consumer 在根容器应用 translate/opacity/uniform scale；子 Artifact 不变。
- `sampleHostTransform` 与 GSAP 绝对 seek 同步，首前/末后 hold。
- `video_embed_node` 与 Replace 保留 HostTransform，但 variant 更换必须用同一 HostProfile 重新校验；旧 NodeRef 无 HostTransform 时行为不变。

- [x] **Step 3: 验证运镜、负向 seek 与能力拒绝**

Run: `go test ./example/internal/video/app -run 'TestHostTransform' && go test -tags capx ./example/internal/video/testdata -run 'TestHostTransform'`
Required:
- 组件整体从 (100,200) 移到 (300,400)。
- 透明度 0→1、scale 1→2，中心不漂移。
- 任意 seek 顺序画面一致。
- scale=0、非有限值、非法 easing、未声明 profile 均拒绝。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/host_transform.go example/internal/video/app/host_transform_test.go example/internal/video/app/node_ir.go example/internal/video/app/projector.go example/internal/video/app/node-consumer.js example/internal/video/app/timeline-builder.js example/internal/video/testdata/host_transform_capx_test.go
git commit -m "feat(video): add deterministic host transforms to node instances"
```

### Task 9: 建立统一 StyleProfile 与原生语义角色映射

**Files:**
- Modify: `example/internal/video/app/style_profile.go`
- Create: `example/internal/video/app/native_style.go`
- Create: `example/internal/video/app/native_style_test.go`
- Modify: `example/internal/video/app/ir.go:234-334`
- Modify: `example/internal/video/app/template/layout.go`
- Modify: `example/internal/video/app/scriptgen/compose.go`
- Modify: `tovideo/node-compiler/scripts/lib/component-source.ts`

**Interfaces:**
- Consumes: Task 4 的 StyleProfile DTO、Task 5 的编译器。
- Produces: `NodeStyleRef`、`ResolveNativeStyle`、`ApplyNativeStyle` 和 Element.Role。

```go
// NodeStyleRef 与 StyleProfile.Node 已在 Task 4 声明，本任务实现映射，不重复定义类型。

func (s StyleProfile) NodeStyleRef() (name, version string)
type ResolvedNativeStyle struct {
    Color, Fill, Background string
    FontFamily, FontWeight  string
    FontScale, LineHeight   float64
}

func ResolveNativeStyle(profile StyleProfile, role string) (ResolvedNativeStyle, error)
func ApplyNativeStyle(profile StyleProfile, element *Element) error
```

`Element` 增加 `Role string 'json:"role,omitempty"'`，取值 `title/body/label/data/background/accent/muted/decoration`。`IR` 增加可选 `Style *StyleProfile 'json:"style,omitempty"'`。旧 IR 的具体字段继续优先，新增 Role 只用于 SceneSpec lowering。

映射规则：

- 原生 Theme 与 tovideo StyleRef 不强行同名；`StyleProfile.Node` 显式指定映射，如 `ink@1 → default@1`。
- Visual tokens 只改颜色/描边/阴影。
- Typography/Layout tokens 必须触发重新测量/布局。
- Motion tokens 必须重解时间窗口，不得只改文字描述。
- Element 显式具体字段覆盖 token，未设置字段才由 Role 继承，保证旧 IR 行为不变。

- [x] **Step 1: 写失败的风格映射与继承测试**

```go
func TestNativeStyleUsesRoleAndPreservesExplicitOverride(t *testing.T) {
    p := StyleProfile{Name:"midnight",Version:"1",Node:NodeStyleRef{Name:"editorial-mcp",Version:"1"},
        Visual:VisualTokens{Background:"#000",Text:"#fff",Accent:"#3EC1D3"}}
    title := Element{Role:"title",Color:"#123456"}
    body := Element{Role:"body"}
    if err := ApplyNativeStyle(p,&title); err != nil { t.Fatal(err) }
    if err := ApplyNativeStyle(p,&body); err != nil { t.Fatal(err) }
    if title.Color != "#123456" || body.Color != "#fff" { t.Fatalf("override mismatch: %+v %+v",title,body) }
    if name,version := p.NodeStyleRef(); name != "editorial-mcp" || version != "1" { t.Fatal("node mapping lost") }
}
```

Run: `go test ./example/internal/video/app -run 'TestNativeStyle|TestStyleProfileHash'`
Expected: FAIL because Role/native style mapping is absent。

- [x] **Step 2: 实现风格映射和严格校验**

- 对 ColorToken、字体、safe margin、size scale、duration/easing 做封闭校验。
- `NodeStyleRef` 不存在时返回 capability error，不静默回退到不相关风格。
- scriptgen 注册六种模板时写入 Role，而非仅写具体颜色；具体颜色仍输出以保持当前 renderer 兼容。
- tovideo compiler 使用 `StyleProfile.Node`，而不是猜测原生 Theme 名称。

- [x] **Step 3: 验证视觉切换与重编译边界**

Run: `go test ./example/internal/video/app -run 'TestNativeStyle|TestStyleProfile' && npm test --workspace semantic-node-compiler -- --run component-variants`
Required:
- 同一 Role 在 ink/midnight 下得到不同 token，显式 override 不丢失。
- Typography/Layout 变化被标记为需要重排，而非走纯 CSS 换色路径。
- Node variant 的 styleRef 与 hash 同步变化，旧 variant 不变。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/style_profile.go example/internal/video/app/native_style.go example/internal/video/app/native_style_test.go example/internal/video/app/ir.go example/internal/video/app/template/layout.go example/internal/video/app/scriptgen/compose.go tovideo/node-compiler/scripts/lib/component-source.ts
git commit -m "feat(video): introduce style profiles and semantic element roles"
```

### Task 10: 建立 SceneSpec 作者真值与无损重编译

**Files:**
- Create: `example/internal/video/app/scene_spec.go`
- Create: `example/internal/video/app/scene_spec_test.go`
- Modify: `example/internal/video/adapters/http/routes.go`
- Modify: `example/internal/video/adapters/http/routes_test.go`
- Create: `example/cmd/app/migrations/1013_video_scene_spec.up.sql`
- Create: `example/cmd/app/migrations/1013_video_scene_spec.down.sql`
- Modify: `example/internal/video/app/service.go`
- Modify: `example/internal/video/app/compose.go`
- Modify: `example/internal/video/app/component_service.go`

**Interfaces:**
- Consumes: Task 4 Source/Variant、Task 9 StyleProfile、现有 IR/Mutate。
- Produces: `SceneSpec`、`SceneElement`、`ComponentInstance`、`SourceStatus`、`RecomposeScene`、`AdoptIR`。

```go
type SourceStatus string
const (
    SourceLegacy  SourceStatus = "legacy"
    SourceSynced  SourceStatus = "synced"
    SourceCustom  SourceStatus = "custom"
)

type SceneSpec struct {
    SchemaVersion int                    `json:"schemaVersion"`
    Meta          Meta                   `json:"meta"`
    Style         StyleProfile           `json:"style"`
    Beats         *BeatGrid              `json:"beats,omitempty"` // Task 14 upgrades to TempoMap
    Audio         *Audio                 `json:"audio,omitempty"`
    Elements      []SceneElement         `json:"elements"`
    Components    []ComponentInstance    `json:"components"`
    SourceHash    string                 `json:"sourceHash"`
}

type SceneElement struct {
    ID        string             `json:"id"`
    Type      string             `json:"type"`
    Role      string             `json:"role"`
    Content   json.RawMessage    `json:"content"`
    Placement PlacementSpec      `json:"placement"`
    Motion    []ElementAnimation `json:"motion,omitempty"`
}

type ComponentInstance struct {
    ID        string         `json:"id"`
    VariantID string         `json:"variantId"`
    X         float64        `json:"x"`
    Y         float64        `json:"y"`
    AtFrame   *int           `json:"atFrame,omitempty"`
    AtBeat    *BeatRef       `json:"atBeat,omitempty"`
    Host      *HostTransform `json:"host,omitempty"`
}

type PlacementSpec struct {
    Mode         string           `json:"mode"`
    Slot         string           `json:"slot"`
    X            float64          `json:"x"`
    Y            float64          `json:"y"`
    W            float64          `json:"w"`
    H            float64          `json:"h"`
    Z            int              `json:"z"`
    Constraints  json.RawMessage  `json:"constraints,omitempty"`
}

func (s *ProjectService) RecomposeScene(ctx context.Context, p *webx.Principal,
    projectID string, next SceneSpec, expectedVersion *int) (*IR, error)
func AdoptIR(ir *IR) (SceneSpec, error)
func lowerSceneDefault(spec SceneSpec, variants SourceRepository) (*IR, error)
```

`video_project` 增加 `scene_spec jsonb`、`source_hash text`、`source_status text NOT NULL DEFAULT 'legacy'`。

- [x] **Step 1: 写失败的无损换肤与 raw IR 冲突测试**

```go
func TestRecomposePreservesSemanticManualEdits(t *testing.T) {
    spec := validSceneSpec()
    spec.Elements[0].Placement.X = 333 // manual semantic edit after initial compose
    next := spec
    next.Style = midnightStyle()
    ir, err := svc.RecomposeScene(ctx,owner,"project",next,intp(7))
    if err != nil { t.Fatal(err) }
    if ir.Elements[0].X != 333 { t.Fatalf("manual placement lost: %v",ir.Elements[0].X) }
    if ir.Elements[0].Color != midnightStyle().Visual.Text { t.Fatal("style not applied") }
}

func TestRawIRChangeRequiresAdoptBeforeRecompose(t *testing.T) {
    markProjectSourceStatus("project",SourceCustom)
    _, err := svc.RecomposeScene(ctx,owner,"project",validSceneSpec(),intp(7))
    if !errors.Is(err,ErrSceneSourceConflict) { t.Fatalf("err=%v",err) }
}
```

Run: `go test ./example/internal/video/app -run 'TestRecomposePreservesSemanticManualEdits|TestRawIRChangeRequiresAdoptBeforeRecompose'`
Expected: FAIL because SceneSpec/SourceStatus/RecomposeScene are absent。

- [x] **Step 2: 实现 SceneSpec、AdoptIR 与重编译**

- 新 SceneSpec 先由 `lowerSceneDefault` 直接 lowering 为 IR，旧项目 SourceStatus=legacy；Task 11 再以注册表驱动的 `LowerScene` 替换调用，保持输出契约不变。
- 有 SceneSpec 后直接 raw IR 修改将状态置为 custom；Recompose 拒绝覆盖，必须先 `AdoptIR` 生成新的作者源。
- Recompose 从 next SceneSpec 而非原始剧本重新生成，先对 next 做 canonical JSON deep clone，再应用修改，确保旧 source/variant 不被原地改写；保留 next 中的手工语义修改。
- Node 组件按 Style/Viewport 查找或创建新 Variant，旧 Variant 保留。
- SourceHash、SourceStatus、IR、审计在同一事务更新，WS 仍在 commit 后。
- 挂载 `POST /api/video/projects/{id}/scene` 接收 SceneSpec，与 Task 13 的 `video_plan_scene` 共用 RecomposeScene。

- [x] **Step 3: 验证 legacy/custom/synced、冲突与回滚**

Run: `go test ./example/internal/video/app -run 'TestRecompose|TestAdoptIR|TestSceneSpec' && go test ./example/cmd/app -run 'TestMigration1013'`
Required:
- legacy 一次性 AdoptIR 后可重编译。
- custom 未 Adopt 前拒绝覆盖，不丢稿。
- 换肤/比例后旧 IR 和旧 Variant 可恢复。
- 项目 version、SourceHash、variantHash lineage 可解释。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/scene_spec.go example/internal/video/app/scene_spec_test.go example/internal/video/adapters/http/routes.go example/internal/video/adapters/http/routes_test.go example/cmd/app/migrations/1013_video_scene_spec.up.sql example/cmd/app/migrations/1013_video_scene_spec.down.sql example/internal/video/app/service.go example/internal/video/app/compose.go example/internal/video/app/component_service.go
git commit -m "feat(video): recompose scenes from versioned semantic sources"
```

### Task 11: 用 Element/Layout Registry 实现四维分离和低扩展成本

**Files:**
- Create: `example/internal/video/app/layout_registry.go`
- Create: `example/internal/video/app/element_registry.go`
- Create: `example/internal/video/app/layout_registry_test.go`
- Modify: `example/internal/video/app/scene_spec.go`
- Modify: `example/internal/video/app/template/template.go`
- Modify: `example/internal/video/app/template/layout.go`
- Modify: `example/cmd/app/main.go`

**Interfaces:**
- Consumes: Task 10 的 SceneSpec、Task 9 的 Role/StyleProfile。
- Produces: `ElementDefinition`、`LayoutDefinition`、两个显式注册表和 `LowerScene`。

```go
type ElementDefinition interface {
    Ref() string
    Validate(content json.RawMessage) error
    Lower(content json.RawMessage, placement PlacementSpec) ([]Element, error)
}

type LayoutDefinition interface {
    Ref() string
    Apply(elements []SceneElement, canvas Meta) ([]SceneElement, error)
}

type ElementRegistry struct { /* ordered, sealed at composition root */ }
type LayoutRegistry struct { /* ordered, sealed at composition root */ }

func (r *LayoutRegistry) Register(def LayoutDefinition) error
func (r *ElementRegistry) Register(def ElementDefinition) error
func LowerScene(spec SceneSpec, elements *ElementRegistry,
    layouts *LayoutRegistry, variants SourceRepository) (*IR, error)
```

六个现有模板迁移为注册定义，不删除旧 `template.Apply` 包装。`LowerScene` 顺序固定为：content validation → layout → style → motion → component variants → IR Validate，并输出 `ArtifactKind=go-ir` 的 canonical IR variant。Go 原生类型仍只使用稳定 image/text/shape/node；高级元素通过 composition 降低，禁止脚本插件。

- [x] **Step 1: 写失败的“新增布局/元素不改核心”测试**

```go
func TestLayoutAndElementRegistrationAvoidCoreSwitchChanges(t *testing.T) {
    elements := NewElementRegistry()
    layouts := NewLayoutRegistry()
    if err := elements.Register(twoLineBadgeDefinition{}); err != nil { t.Fatal(err) }
    if err := layouts.Register(twoColumnLayoutDefinition{}); err != nil { t.Fatal(err) }
    spec := validSceneSpecWithBadge("two-line-badge","two-column")
    ir, err := LowerScene(spec,elements,layouts,nil)
    if err != nil { t.Fatal(err) }
    if len(ir.Elements) != 2 || ir.Elements[0].Role != "title" { t.Fatalf("unexpected lowering: %+v",ir.Elements) }
}
```

Run: `go test ./example/internal/video/app -run 'TestLayoutAndElementRegistrationAvoidCoreSwitchChanges|TestLowerSceneOrder'`
Expected: FAIL because registries/LowerScene are absent。

- [x] **Step 2: 实现注册表和现有模板适配**

- 以现有 `template.Apply` 包装六个 LayoutDefinition，不改变旧输出。
- 提供 `twoLineBadgeDefinition` 和 `twoColumnLayoutDefinition` 作为新增扩展示例，不修改 `template/layout.go` 的 switch。
- 注册表在 main 构造后 seal，禁止运行时隐式发现。
- 将 `RecomposeScene` 从 Task 10 的 `lowerSceneDefault` 切换到注册表驱动的 `LowerScene`，保持输入/输出契约和已有 golden 一致。
- LowerScene 保留 Content/Placement/Style/Motion 四组输入，最后再合成扁平 IR。

- [x] **Step 3: 验证旧模板字节兼容与新扩展示例**

Run: `go test ./example/internal/video/app/template && go test ./example/internal/video/app -run 'TestLayoutAndElementRegistrationAvoidCoreSwitchChanges|TestLowerSceneOrder|TestBuiltinLayoutParity'`
Expected: PASS；六个旧模板 golden 不变，新 badge/two-column 不需要修改核心 switch。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/layout_registry.go example/internal/video/app/element_registry.go example/internal/video/app/layout_registry_test.go example/internal/video/app/scene_spec.go example/internal/video/app/template example/cmd/app/main.go
git commit -m "refactor(video): lower semantic scenes through element and layout registries"
```

### Task 12: 统一组件目录、真实变体状态与单包导入导出

**Files:**
- Create: `example/internal/video/app/component_catalog.go`
- Create: `example/internal/video/app/component_bundle.go`
- Create: `example/internal/video/app/component_bundle_test.go`
- Create: `example/internal/video/adapters/http/components.go`
- Create: `example/internal/video/adapters/http/components_test.go`
- Modify: `example/internal/video/adapters/mcp/node_tools.go`
- Modify: `example/cmd/app/main.go`

**Interfaces:**
- Consumes: Task 4 Source/Variant、Task 5 编译器、Task 11 的注册表。
- Produces: `ComponentCatalogEntry`、`ComponentBundle`、统一目录和导入导出 API。

```go
type ComponentCatalogEntry struct {
    Definition   ComponentDefinition `json:"definition"`
    Available    bool                `json:"available"`
    Reason       string              `json:"reason,omitempty"`
    Variants     []VariantSummary    `json:"variants"`
    PreviewKey   string              `json:"previewKey,omitempty"`
}

type VariantSummary struct {
    VariantHash string   `json:"variantHash"`
    Style       string   `json:"style"`
    Viewport    Viewport `json:"viewport"`
    FPS         int      `json:"fps"`
    Available   bool     `json:"available"`
    Reason      string   `json:"reason,omitempty"`
}

type ComponentBundle struct {
    BundleVersion int                `json:"bundleVersion"` // 1
    Source        ComponentSource    `json:"source"`
    Variants      []ComponentVariant `json:"variants"`
    Manifest      json.RawMessage    `json:"manifest"`
    Bundle        json.RawMessage    `json:"bundle"`
    Assets        []BundledAsset     `json:"assets"`
    Fonts         []BundledFont      `json:"fonts"`
    Preview       []BundledPreview   `json:"preview"`
}

type BundledAsset struct {
    AssetID  string `json:"assetId"`
    Key      string `json:"key"`
    MIMEType string `json:"mimeType"`
    SHA256   string `json:"sha256"`
    DataBase64 string `json:"dataBase64"`
    Data     []byte `json:"-"`
}

type BundledFont struct {
    ArtifactFamily string `json:"artifactFamily"`
    Family         string `json:"family"`
    Weight         string `json:"weight,omitempty"`
    Key            string `json:"key"`
    SHA256         string `json:"sha256"`
    DataBase64     string `json:"dataBase64"`
    Data           []byte `json:"-"`
}

type BundledPreview struct {
    Kind string `json:"kind"` // contact-sheet|motion-strip|frame
    Key  string `json:"key"`
}

type ImportResult struct {
    Source   ComponentSource    `json:"source"`
    Variants []ComponentVariant `json:"variants"`
}
```

API：

- `GET /api/video/components`
- `POST /api/video/components/compile`
- `PUT /api/video/projects/{id}/components/{elementID}/variant`
- `GET /api/video/components/{variantID}/export`
- `POST /api/video/components/import`

- [x] **Step 1: 写失败的目录真实性与单包往返测试**

```go
func TestCatalogDoesNotPublishUnverifiedVariant(t *testing.T) {
    catalog := buildCatalogWithUnsupportedDensity()
    entry := catalog.Entry("question-hook@2")
    if entry.Available { t.Fatal("unverified variant must not be available") }
    if entry.Reason == "" { t.Fatal("missing capability reason") }
}

func TestComponentBundleRoundTripRebindsWorkspaceWithoutChangingArtifact(t *testing.T) {
    in := validComponentBundle()
    out, err := importComponentBundle(ctx, wsB, in)
    if err != nil { t.Fatal(err) }
    if out.Source.WorkspaceID != wsB { t.Fatal("workspace not rebound") }
    if out.Variants[0].BundleHash != in.Variants[0].BundleHash { t.Fatal("artifact identity changed") }
    if out.Variants[0].ManifestKey == in.Variants[0].ManifestKey { t.Fatal("tenant key was not re-derived") }
}
```

Run: `go test ./example/internal/video/app -run 'TestCatalogDoesNotPublishUnverifiedVariant|TestComponentBundleRoundTrip'`
Expected: FAIL because catalog/bundle are absent。

- [x] **Step 2: 实现统一目录与单包分发**

- 目录聚合 native registry、tovideo describeCapabilities、free-scene。
- 每个公开变体必须编译并通过 capability/preview 检查；失败时 `available=false` 并给原因。
- 单包包含 source/manifest/bundle/assets/fonts/preview/variants；资产和字体原始字节用 `dataBase64` 携带，导入时解码并逐个复算 SHA-256，不能只传 key 让目标环境自行寻找。
- 跨工作区导入只重新派生 tenant key 和新 source/variant ID，语义 bundleHash 不变。
- 导出路径禁止穿越，包大小复用现有限额并加总包上限 128MiB。

- [x] **Step 3: 验证 API、租户隔离和一次性导入**

Run: `go test ./example/internal/video/app -run 'TestCatalog|TestComponentBundle' && go test ./example/internal/video/adapters/http -run 'TestComponents'`
Expected: PASS；一次导入完成所有绑定，不再要求调用方逐个上传资产/字体。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/component_catalog.go example/internal/video/app/component_bundle.go example/internal/video/app/component_bundle_test.go example/internal/video/adapters/http/components.go example/internal/video/adapters/http/components_test.go example/internal/video/adapters/mcp/node_tools.go example/cmd/app/main.go
git commit -m "feat(video): unify component catalog and bundle distribution"
```

### Task 13: 建立 Agent 双通道创作与受信 Pack 工作流

**Files:**
- Create: `example/internal/video/adapters/mcp/component_tools.go`
- Create: `example/internal/video/adapters/mcp/component_tools_test.go`
- Modify: `example/internal/video/adapters/tovideo/compiler.go`
- Create: `tovideo/docs/trusted-pack-development.md`
- Create: `tovideo/node-pack-sdk/tests/trusted-pack-workflow.test.ts`
- Modify: `example/cmd/app/main.go`

**Interfaces:**
- Consumes: Task 10 的 `RecomposeScene`、Task 5 的 ComponentCompiler、Task 12 的目录。
- Produces: `video_plan_scene`、`video_compile_component`、`video_freeze_scene` 和受信 Pack 流程。

```go
type planSceneIn struct {
    ProjectID       string          `json:"project_id"`
    Scene           SceneSpec       `json:"scene"`
    ExpectedVersion *int            `json:"expected_version,omitempty"`
    WorkspaceID     string          `json:"workspace_id,omitempty"`
}

type compileComponentIn struct {
    Source   ComponentSource `json:"source"`
    Style    StyleProfile    `json:"style"`
    Viewport Viewport        `json:"viewport"`
    FPS      int             `json:"fps"`
}

type freezeSceneIn struct {
    Name       string     `json:"name"`
    SVG        string     `json:"svg"`
    Viewport   Viewport   `json:"viewport"`
    FrameCount int        `json:"frame_count"`
    FPS        int        `json:"fps"`
    Motion     string     `json:"motion,omitempty"`
    Beat       *embedBeatIn `json:"beat,omitempty"`
}
```

- [x] **Step 1: 写失败的 Agent 工作流测试**

```go
func TestAgentCanPlanInsteadOfWritingPixels(t *testing.T) {
    in := planSceneIn{ProjectID:"project",Scene:validSceneSpecWithLayout("hero","editorial-two-column")}
    got := runToolViaTransport(t,deps,"video_plan_scene",in,"video:write")
    if got.IsError { t.Fatalf("plan failed: %+v",got) }
    if projectIR().Elements[0].Role != "title" { t.Fatal("semantic role not lowered") }
}

func TestFreezeSceneNeverExecutesScript(t *testing.T) {
    got := runToolViaTransport(t,deps,"video_freeze_scene",freezeSceneIn{Name:"hero",SVG:`<svg onload="alert(1)"><script>alert(1)</script></svg>`},"video:write")
    if !got.IsError { t.Fatal("unsafe SVG must fail") }
}
```

Run: `go test ./example/internal/video/adapters/mcp -run 'TestAgentCanPlanInsteadOfWritingPixels|TestFreezeSceneNeverExecutesScript'`
Expected: FAIL because the three tools are absent。

- [x] **Step 2: 实现三类 Agent 工具与双通道**

- `video_plan_scene` 接收语义 SceneSpec，走 RecomposeScene；raw IR 仅保留专家操作并返回 `sourceStatus` 提示。
- `video_compile_component` 用 Source+Style+Viewport 创建/复用 Variant，返回 variantHash、events、degraded 和 review。
- `video_freeze_scene` 只调用 `freezeScene` sanitize/compile，拒绝脚本、外部引用和非法能力，产物进入同一 ComponentSource/Variant 管线。
- 明确自由视觉不等于可换肤源码；若需长期维护，引导沉淀为 Definition。

- [x] **Step 3: 写受信 Pack 开发清单并验证**

文档必须包含：定义/inputs/slots/variants/boundary、注册顺序、能力声明、canonical vectors、双宿主验证、golden、性能预算、发布与弃用策略。

Run: `npm test --workspace node-pack-sdk -- --run trusted-pack-workflow && go test ./example/internal/video/adapters/mcp -run 'TestAgentCanPlan|TestFreezeScene'`
Expected: PASS；无任意 JS 上传执行路径。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/adapters/mcp/component_tools.go example/internal/video/adapters/mcp/component_tools_test.go example/internal/video/adapters/tovideo/compiler.go tovideo/docs/trusted-pack-development.md tovideo/node-pack-sdk/tests/trusted-pack-workflow.test.ts example/cmd/app/main.go
git commit -m "feat(video): add semantic agent authoring and trusted pack workflows"
```

### Task 14: 实现多段 TempoMap、变拍与可插拔音频节拍分析

**Files:**
- Create: `example/internal/video/app/tempo_map.go`
- Create: `example/internal/video/app/tempo_map_test.go`
- Create: `example/internal/video/adapters/beat/analysis.go`
- Create: `example/internal/video/adapters/beat/analysis_energy.go`
- Create: `example/internal/video/adapters/beat/analysis_test.go`
- Create: `example/internal/video/adapters/beat/analysis_energy_test.go`
- Modify: `example/internal/video/app/ir.go:405-604`
- Modify: `example/internal/video/app/scene_spec.go`
- Modify: `example/internal/video/app/projector.go`
- Create: `example/internal/video/testdata/tempo_map_capx_test.go`
- Modify: `example/cmd/app/main.go`

**Interfaces:**
- Consumes: Task 7 的 NodeEventRef、Task 10 的 SceneSpec。
- Produces: `TempoMap`、`TempoSegment`、`BeatAnalysisProvider` 和旧 BeatGrid 兼容转换。

```go
type TempoMap struct {
    Segments     []TempoSegment `json:"segments"`
    Moments      []BeatMoment   `json:"moments,omitempty"`
    AnalysisMode string         `json:"analysisMode,omitempty"` // manual|energy-v1|remote
    Estimated    bool           `json:"estimated"`
    Confidence   float64        `json:"confidence,omitempty"`
}

// TempoSegment 已在 Task 4 声明，本任务实现多段映射，不重复定义。
type BeatAnalysisProvider interface {
    Analyze(ctx context.Context, audioKey string) (*TempoMap, error)
}

func (t *TempoMap) Frame(ref BeatRef, sourceFPS int) (int, error)
func FromLegacyBeatGrid(grid *BeatGrid) *TempoMap
```

`BeatRef` 增加 `Segment string 'json:"segment,omitempty"'`；空 Segment 表示包含目标位置的段或首段。IR 新增 `Tempo *TempoMap 'json:"tempo,omitempty"'`，旧 `Beats` 继续有效；`Tempo != nil` 时优先。旧 BeatGrid 转为单段、四拍、ID=`default`。

`ComponentInstance` 同步增加可选 `Segment string 'json:"segment,omitempty"'`，`StyleProfile.Motion` 增加可选 `Tempo *TempoSegment 'json:"tempo,omitempty"'`。含 beat-locked loop 的组件按 segment 编译变体，variantHash 包含该 tempo；不同 BPM 的 loop 不得共用未重编译的 Variant。

- [x] **Step 1: 写失败的多段节拍测试**

```go
func TestTempoMapChangesBPMWithoutChangingNodePackage(t *testing.T) {
    tm := &TempoMap{Segments:[]TempoSegment{
        {ID:"a",StartFrame:0,BPM:120,BeatsPerBar:4},
        {ID:"b",StartFrame:120,BPM:150,BeatsPerBar:4},
    }}
    a, err := tm.Frame(BeatRef{Segment:"a",Bar:intp(1),Beat:float64p(0)},30)
    if err != nil || a != 60 { t.Fatalf("a=%d err=%v",a,err) } // 30fps, 120bpm, bar 1 = 60f
    b, err := tm.Frame(BeatRef{Segment:"b",Bar:intp(0),Beat:float64p(0)},30)
    if err != nil || b != 120 { t.Fatalf("b=%d err=%v",b,err) }
    next, err := tm.Frame(BeatRef{Segment:"b",Bar:intp(1),Beat:float64p(0)},30)
    if err != nil || next != 132 { t.Fatalf("next=%d err=%v",next,err) } // 120+12
}
```

Run: `go test ./example/internal/video/app -run 'TestTempoMapChangesBPM|TestTempoMapRejectsOverlap|TestLegacyBeatGrid'`
Expected: FAIL because TempoMap is absent。

- [x] **Step 2: 实现 TempoMap 与兼容解析**

- 段必须按 StartFrame 排序、非重叠、BPM>0、BeatsPerBar>0、边界不超过 DurationFrames。
- 公式：segment.StartFrame + round((bar×BeatsPerBar+beat)×60/BPM×SourceFPS)+OffsetFrames。
- Node/public events 和原生动画共享同一 TempoMap，不允许每个元素私设第二套时钟。
- 将 `SceneSpec.Beats` 的类型由 `*BeatGrid` 改为 `*TempoMap`；`AdoptIR` 使用 FromLegacyBeatGrid 转换，IR 的旧 `Beats` 字段保持兼容。
- `lowerScene` 根据 `ComponentInstance.Segment` 选择包含匹配 Tempo 的 Variant；普通无 loop 组件可复用原 Variant，beat-locked loop 必须重编译，禁止仅改 BeatGrid 让旧循环“看似跟随”。

- [x] **Step 3: 实现本地 energy-v1 与可选远程分析**

本地 `EnergyV1Analyzer` 是实际可用的默认增强实现（`VIDEO_BEAT_ANALYSIS=energy-v1`）：

- 用固定 ffmpeg 可执行文件把音频解码为 mono/22050Hz/f32le PCM，禁止 shell 拼接；最多读取 600 秒并报告截断。
- 以 1024 样本窗、512 hop 计算 RMS 能量；用正能量差（positive energy flux）和 `median+2×MAD` 提取候选 onset。
- 在 60–200 BPM 做自相关候选评分，首强 onset 决定 phase；静音/长间隙划分 TempoSegment。
- 输出 `AnalysisMode=energy-v1`、`Estimated=true`、0–1 confidence；不得把估算当作音频真值，低置信度进入 Task 15 的 WARN 流程。

本地测试必须用代码生成 120/150BPM 点击 WAV，要求 BPM 误差≤1、phase 误差≤1 hop，并验证静音分段、空音频、非有限能量与超长输入。

远程增强：`POST {VIDEO_BEAT_ANALYSIS_URL}/analyze`，body `{"audio_key":"video/<ws>/..."}`，60 秒超时，响应限制 1MiB；严格校验段边界和帧率。未配置远程服务不影响 energy-v1/手工路径；远程不可用返回 `E_BEAT_ANALYSIS_UNAVAILABLE`，不伪称远程结果。

- [x] **Step 4: 验证同 IR 多 BPM、变拍与无自动拼接**

Run: `go test ./example/internal/video/app -run 'TestTempoMap|TestLegacyBeatGrid' && go test ./example/internal/video/adapters/beat && go test -tags capx ./example/internal/video/testdata -run 'TestTempoMap'`
Required:
- 同一 IR 前 120 帧 120BPM、后段 150BPM，转场帧精确。
- 同一 free-scene loop 在 120BPM 与 150BPM segment 下生成不同 variantHash，且各自 framesPerBeat 正确；旧 variant 不错误复用。
- 4/4 与 3/4 混用时按各段 BeatsPerBar 计算。
- 不再需要为每个 BPM 分 IR/MP4 再 concat。
- energy-v1 对合成点击音轨给出可重复估算和 confidence，人工可复核，不伪称专业 beat tracking。
- 旧 medley fixture 结果保持兼容。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app/tempo_map.go example/internal/video/app/tempo_map_test.go example/internal/video/adapters/beat example/internal/video/app/ir.go example/internal/video/app/scene_spec.go example/internal/video/app/projector.go example/internal/video/testdata/tempo_map_capx_test.go example/cmd/app/main.go
git commit -m "feat(video): support multi-segment tempo maps and beat analysis"
```

### Task 15: 接入组件/场景视觉评审与质量门槛

**Files:**
- Create: `example/internal/video/app/review.go`
- Create: `example/internal/video/app/review_test.go`
- Create: `example/internal/video/adapters/review/review.go`
- Create: `example/internal/video/adapters/review/review_test.go`
- Modify: `example/internal/video/app/component_service.go`
- Modify: `example/internal/video/app/service.go`
- Modify: `tovideo/node-compiler/scripts/compile-component.mts`
- Modify: `example/cmd/app/migrations/1012_video_component_source.up.sql`
- Modify: `example/cmd/app/migrations/1012_video_component_source.down.sql`

**Interfaces:**
- Consumes: Task 5 的编译输出、Task 12 的目录、Task 14 的 TempoMap、现有 Snapshot/RenderFrames。
- Produces: `Reviewer`、`ReviewReport`、`ReviewCheck`、`RequirePublishable`。

```go
type ReviewStatus string
const ( ReviewPass ReviewStatus="pass"; ReviewWarn ReviewStatus="warn"; ReviewFail ReviewStatus="fail" )

type ReviewCheck struct {
    Code     string       `json:"code"`
    Status   ReviewStatus `json:"status"`
    Message  string       `json:"message"`
    Ref      string       `json:"ref,omitempty"`
}

type ReviewReport struct {
    SourceHash  string        `json:"sourceHash"`
    VariantHash string        `json:"variantHash,omitempty"`
    RenderID    string        `json:"renderId,omitempty"`
    Status      ReviewStatus  `json:"status"`
    Checks      []ReviewCheck `json:"checks"`
    Images      map[string]string `json:"images"`
    CreatedAt   time.Time     `json:"createdAt"`
}

type Reviewer interface {
    ReviewComponent(ctx context.Context, source ComponentSource, variant ComponentVariant) (*ReviewReport,error)
    ReviewScene(ctx context.Context, projectID string, spec SceneSpec) (*ReviewReport,error)
    ReviewRender(ctx context.Context, renderID string) (*ReviewReport,error)
}

func RequirePublishable(report *ReviewReport, overrideReason string) error
```

`video_component_variant` 在同为 1012 的新迁移中增加 `review jsonb` 和 `review_override_reason text`（执行前直接完善未发布迁移，不追加编号）。

- [x] **Step 1: 写失败的评审门槛与 lineage 测试**

```go
func TestReviewFailBlocksComponentPublication(t *testing.T) {
    report := &ReviewReport{Status:ReviewFail,Checks:[]ReviewCheck{{Code:"TEXT_OVERFLOW",Status:ReviewFail}}}
    if err := RequirePublishable(report,""); err == nil { t.Fatal("FAIL must block") }
}

func TestReviewWarnNeedsExplicitReason(t *testing.T) {
    report := &ReviewReport{Status:ReviewWarn}
    if err := RequirePublishable(report,""); err == nil { t.Fatal("WARN needs reason") }
    if err := RequirePublishable(report,"accepted static line-boil for this host"); err != nil { t.Fatal(err) }
}

func TestReviewLineageLinksSourceVariantAndRender(t *testing.T) {
    report := reviewForVariant("hero", ReviewPass)
    if report.SourceHash == "" || report.VariantHash == "" { t.Fatal("missing lineage") }
}
```

Run: `go test ./example/internal/video/app -run 'TestReviewFail|TestReviewWarn|TestReviewLineage'`
Expected: FAIL because Reviewer/RequirePublishable are absent。

- [x] **Step 2: 实现评审报告与发布门槛**

自动检查至少覆盖：

- 文本/几何溢出、safe area、对比度、字体缺失、图像缺失。
- 字幕重叠、闪烁上限、未声明 capability/降级。
- Node event/TempoMap 帧域和节拍漂移；energy-v1 低置信度或截断分析必须标为 WARN，并附人工复核要求。
- 输出几何、空白帧、音轨缺失和最终 MP4 可抽帧。

发布规则：编译产物先为 draft；PASS 转 published；FAIL 转 rejected 且禁止嵌入；WARN 仅在有文本原因时转 published，override 与报告一起持久化。

- [x] **Step 3: 接入 tovideo review 与 Go 原生/成品评审**

- Node 编译 CLI 使用 authoring-review 生成 contact-sheet/motion-strip 和 review.json。
- Go 原生 SceneSpec 使用同一 Projector + SnapshotMulti 生成项目 contact sheet。
- 成品通过现有 `GetRender` 与 `video_render_frames` 读取真实 MP4 帧，不复用编码前缓存；Task 17 再将该调用迁移到 RenderService。
- `sourceHash/variantHash/renderID`、证据对象 key 和报告关联，图片存 storagex 而非 DB base64。

- [x] **Step 4: 运行评审与端到端验证**

Run: `go test ./example/internal/video/app -run 'TestReview' && go test ./example/internal/video/adapters/review && npm test --workspace authoring-review && go test -tags capx ./example/internal/video/testdata -run 'TestReview'`
Expected: PASS；FAIL 无法发布，WARN 有原因才可发布，报告可追溯到实际证据。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app/review.go example/internal/video/app/review_test.go example/internal/video/adapters/review example/internal/video/app/component_service.go example/internal/video/app/service.go tovideo/node-compiler/scripts/compile-component.mts example/cmd/app/migrations/1012_video_component_source.up.sql example/cmd/app/migrations/1012_video_component_source.down.sql
git commit -m "feat(video): gate component and scene delivery on visual review"
```

### Task 16: 增加 Node 总资源预算与静态子树缓存

**Files:**
- Create: `example/internal/video/app/node_budget.go`
- Create: `example/internal/video/app/node_budget_test.go`
- Modify: `example/internal/video/app/projector.go`
- Modify: `example/internal/video/app/node-consumer.js`
- Modify: `example/internal/video/app/node_consumer_test.go`
- Create: `example/internal/video/testdata/node_static_cache_capx_test.go`
- Modify: `example/cmd/app/main.go`

**Interfaces:**
- Consumes: 现有 NodePackageLoader、Projector 和 NodeConsumer。
- Produces: `NodeBudgets`、`CheckNodeBudget` 和静态 bundle 缓存。

```go
type NodeBudgets struct {
    MaxInstances       int
    MaxElements        int
    MaxProjectedHTML   int64
    MaxInlineAssetBytes int64
}

var DefaultNodeBudgets = NodeBudgets{
    MaxInstances: 32, MaxElements: 5000,
    MaxProjectedHTML: 128 << 20, MaxInlineAssetBytes: 512 << 20,
}
```

- [x] **Step 1: 写失败的预算与缓存正确性测试**

```go
func TestProjectorRejectsAggregateNodeBudget(t *testing.T) {
    ir := validIRWithNode()
    ir.Elements = append(ir.Elements, makeNodeElements(32)...)
    if err := CheckNodeBudget(ir, DefaultNodeBudgets); err == nil { t.Fatal("33 nodes must fail") }
}

func TestStaticBundleCacheIsSeekDeterministic(t *testing.T) {
    resetNodeConsumerStats()
    for _, f := range []int{80,0,40,0,80,20} { renderMountedStaticNode(f) }
    if got := nodeConsumerStats().StaticBuilds; got != 1 { t.Fatalf("static builds=%d",got) }
    if got := nodeConsumerStats().StaticHits; got != 5 { t.Fatalf("static hits=%d",got) }
    if serializedMountedNode() != canonicalStaticSVG() { t.Fatal("cached output changed") }
}
```

Run: `go test ./example/internal/video/app -run 'TestProjectorRejectsAggregateNodeBudget|TestStaticBundleCacheIsSeekDeterministic'`
Expected: FAIL because budgets/static cache are absent。

- [x] **Step 2: 实现预算和静态子树缓存**

- 在 Projector 写 HTML 前累计节点数、递归元素数、HTML 字节和内联资产字节；超限返回 `E_VIDEO_NODE_BUDGET_EXCEEDED`。
- `isStaticBundle` 仅在根及所有子 Artifact 都无 motion.tracks 时成立。
- 静态 SVG 以 bundleHash/background/font signature 为 key 缓存；每帧只更新 visibility，不重画静态 SVG。
- 动态 bundle 保持现有逐帧采样，缓存可通过 `VIDEO_NODE_STATIC_CACHE=0` 禁用。

- [x] **Step 3: 验证缓存命中、动态正确性和性能证据**

Run: `go test ./example/internal/video/app -run 'TestNodeBudget|TestStaticBundleCache' && go test -tags capx ./example/internal/video/testdata -run 'TestNodeStaticCache|TestFilm01|TestFreeScene'`
Required:
- 静态 bundle 连续 500 帧只构建一次，顺序/随机 seek 的 DOM/像素一致。
- 动态 bundle 不错误命中静态缓存。
- 超限在 Chrome 启动前失败。
- 提交前后性能报告，包含 HTML 字节、元素数和每帧平均成本，不以牺牲确定性换速度。

- [x] **Step 4: 提交**

```bash
git add example/internal/video/app/node_budget.go example/internal/video/app/node_budget_test.go example/internal/video/app/projector.go example/internal/video/app/node-consumer.js example/internal/video/app/node_consumer_test.go example/internal/video/testdata/node_static_cache_capx_test.go example/cmd/app/main.go
git commit -m "perf(video): budget node graphs and cache static artifact subtrees"
```

### Task 17: 拆分 Go 应用服务、消除直接依赖与全局桥接

**Files:**
- Create: `example/internal/video/app/asset_service.go`
- Create: `example/internal/video/app/render_service.go`
- Create: `example/internal/video/app/catalog_service.go`
- Create: `example/internal/video/app/word_service.go`
- Modify: `example/internal/video/app/ports.go`
- Modify: `example/internal/video/app/service.go`
- Modify: `example/internal/video/render/worker.go`
- Modify: `example/internal/video/render/render_pipeline.go`
- Modify: `example/internal/video/render/snapshot.go`
- Modify: `example/internal/video/render/cancel.go`
- Modify: `example/internal/video/app/render_cancel.go`
- Modify: `example/internal/video/adapters/http/routes.go`
- Modify: `example/internal/video/adapters/mcp/tools.go`
- Modify: `example/cmd/app/main.go`
- Create: `internal/arch/video_component_boundaries_test.go`

**Interfaces:**
- Consumes: 现有 ProjectService/WorkerDeps/ capx.Runtime。
- Produces: 拆分后的服务、扩展 QuotaPort、RenderCanceler 和显式 runtime bridge。

```go
type QuotaPort interface {
    ConsumeWithTx(context.Context, pgx.Tx, string, string, int64, time.Time, string) error
    ReleaseTx(context.Context, pgx.Tx, string, string, int64, string) error
    Release(context.Context, string, string, int64, time.Time) error
    Period(time.Time) string
    IsIdemReplay(error) bool
}

type RenderCanceler interface {
    CancelByUser(ctx context.Context, workspaceID, renderID, userID string) (bool, error)
}

func (s *RenderService) Cancel(ctx context.Context, p *webx.Principal, renderID string) (*Render, error)

type CancelRegistry interface {
    Register(renderID string, cancel context.CancelFunc)
    Cancel(renderID string) bool
}

type WorkerOption func(*Worker)
func WithPipeline(p pipeline) WorkerOption

// 仅存在于 capx build tag 文件中，避免无标签构建引入 chromedp：
type RenderRuntime interface {
    Renderer() (capx.Renderer, error)
    EncodePNGStream(context.Context, io.Writer, capx.FrameSpec, io.Reader, capx.EncodeOptions) error
    MuxAV(context.Context, io.Writer, string, string, string, float64, float64) error
    BurnSubtitles(context.Context, string, string, io.Writer) error
    SoftSubtitles(context.Context, string, string, io.Writer) error
    ExtractFrameAt(context.Context, string, float64, io.Writer) error
}

func NewCapxPipeline(rt RenderRuntime) pipeline
func NewCapxSnapshotter(rt RenderRuntime) Snapshotter
func NewRuntimeFrameExtractor(rt RenderRuntime) FrameExtractor
```

保留 `ProjectService` 作为兼容 façade，将素材、渲染、目录、词表职责委托给专门服务。HTTP/MCP 只调用 RenderService.Cancel，不再 import videorender。

- [x] **Step 1: 写失败的架构边界测试**

```go
func TestVideoAppDoesNotImportBusinessQuotaOrRender(t *testing.T) {
    assertImportsNotMatch(t, "example/internal/video/app",
        "github.com/haozing/ploykit/quota", "myproduct/internal/video/render")
}

func TestVideoAdaptersDoNotCallRenderDirectly(t *testing.T) {
    assertImportsNotMatch(t, "example/internal/video/adapters",
        "myproduct/internal/video/render")
}

func TestNoGlobalRenderRuntimeOrCancelEnv(t *testing.T) {
    assertNoPackageLevelVars(t, "example/internal/video/render",
        "CapxRuntime", "cancelEnv", "snapshotter", "frameExtractor", "renderCancels")
}
```

Run: `go test ./internal/arch -run 'TestVideoAppDoesNotImport|TestVideoAdaptersDoNotCall|TestNoGlobalRenderRuntime'`
Expected: FAIL on the current direct dependency and globals。AST 检查只分析生产文件；`*_test.go` 可继续使用 render fake 类型，不把测试依赖误判为生产耦合。

- [x] **Step 2: 拆分服务并注入所有运行时依赖**

- `service.go` 仅保留 ProjectService/Mutate/兼容委托；quota.Period/IsIdemReplay 通过 QuotaPort。
- `NewWorker(deps, WithPipeline(NewCapxPipeline(rt)))` 在 capx build 注入真实 pipeline；默认 build 不传 option，继续使用 stub，**不在无标签 WorkerDeps 引入 capx 类型**。
- Snapshotter/FrameExtractor 通过 `NewCapxSnapshotter` / `NewRuntimeFrameExtractor` 创建实例并直接传给 MCP Deps；不再读取全局槽。
- `videoapp.NewCancelRegistry()` 创建实例并同时注入 Worker 与 Canceler，删除包级 `renderCancels`；DB CAS 仍是跨实例真值，进程内 cancel 只做加速。
- `render.Canceler` 成为显式 struct，由 RenderService 调用。
- 移除 SetCapxRuntime/SetSnapshotter/SetCancelEnv、CapxRuntime/cancelEnv/snapshotter/frameExtractor/renderCancels 全局变量。
- 保持 build tag：默认实现返回 E_NOT_CONFIGURED，capx 实现由 main 注入。

- [x] **Step 3: 修正渲染生命周期装配**

- `JobTimeout`、`SoftStopTimeout`、`videoRunner.StopWait`、drain budget 全部使用同一个 `jobTimeout` 变量：`StopWait=jobTimeout+time.Minute`。
- 增加 `VIDEO_RENDER_ENABLED`，默认沿用 `mcpOn` 以兼容旧配置，但允许独立开启 REST 渲染。
- 将 runtime、worker、reconciler、snapshot、MCP tools 的依赖全部集中到 main 组合根。

- [x] **Step 4: 运行架构、竞态与现有服务回归**

Run: `go test ./internal/arch -run 'TestVideo' && go test -race ./example/internal/video/app ./example/internal/video/render ./example/internal/video/adapters/...`
Expected: PASS；无直接 quota/render 依赖、无全局 runtime/cancel 状态，现有 Worker/REST/MCP 测试通过。

- [x] **Step 5: 提交**

```bash
git add example/internal/video/app example/internal/video/render example/internal/video/adapters/http/routes.go example/internal/video/adapters/mcp/tools.go example/cmd/app/main.go internal/arch/video_component_boundaries_test.go
git commit -m "refactor(video): split application services and inject render runtime"
```

### Task 18: 实现 Studio 组件工作流与 MCP 能力对齐

**Files:**
- Create: `example/web/src/api/components.ts`
- Create: `example/web/src/pages/VideoComponentsPage.tsx`
- Create: `example/web/src/pages/VideoComponentsPage.test.tsx`
- Create: `example/web/src/api/components.test.ts`
- Modify: `example/web/src/api/video.ts`
- Modify: `example/web/src/pages/VideoStudioPage.tsx`
- Modify: `example/web/src/routes.tsx`
- Modify: `docs/openapi.yaml`

**Interfaces:**
- Consumes: Task 12 的目录/导入导出 API、Task 6 的替换 API、Task 10 的 SceneSpec、Task 15 的评审报告。
- Produces: `ComponentCatalogEntry` 前端类型、组件导入/编译/替换/恢复/评审/SceneSpec 编辑工作流。

```ts
export type SourceStatus = 'legacy' | 'synced' | 'custom'

export interface ComponentInstanceView {
  elementId: string
  definitionRef: string
  sourceId?: string
  variantId?: string
  sourceStatus: SourceStatus
  reviewStatus?: 'pass' | 'warn' | 'fail'
}

export const componentsApi = {
  list: () => api.get<{items: ComponentCatalogEntry[]}>('/api/video/components'),
  compile: (body: CompileComponentRequest) => api.post<ComponentVariant>('/api/video/components/compile', body),
  importBundle: (body: ComponentBundle) => api.post<ImportResult>('/api/video/components/import', body),
  replace: (projectId: string, elementId: string, variantId: string, expectedVersion?: number) =>
    api.put<{version: number}>(`/api/video/projects/${projectId}/components/${elementId}/variant`, {
      variant_id: variantId,
      ...(expectedVersion === undefined ? {} : {expected_version: expectedVersion}),
    }),
  plan: (projectId: string, scene: SceneSpec, expectedVersion?: number) =>
    api.post<VideoIR>(`/api/video/projects/${projectId}/scene`, {
      scene,
      ...(expectedVersion === undefined ? {} : {expected_version: expectedVersion}),
    }),
}
```

- [x] **Step 1: 写失败的 UI/API 合约测试**

```tsx
it('imports, compiles and replaces a component without hand-writing IR', async () => {
  render(<VideoComponentsPage />)
  await user.click(screen.getByRole('button',{name:'导入组件包'}))
  await user.selectOptions(screen.getByLabelText('风格'),'midnight@1')
  await user.selectOptions(screen.getByLabelText('画幅'),'1080x1920')
  await user.click(screen.getByRole('button',{name:'编译并替换'}))
  expect(await screen.findByText('组件已替换')).toBeInTheDocument()
  expect(screen.getByText('sourceHash')).toBeInTheDocument()
  expect(screen.getByText('variantHash')).toBeInTheDocument()
})

it('requires AdoptIR before overwriting custom source', async () => {
  render(<VideoComponentsPage />)
  expect(await screen.findByText('当前 IR 已被专家模式修改，请先采用为新的 SceneSpec')).toBeInTheDocument()
  expect(screen.getByRole('button',{name:'重新编译'})).toBeDisabled()
})
```

Run: `npx vitest run src/pages/VideoComponentsPage.test.tsx src/api/components.test.ts`（cwd `example/web`）
Expected: FAIL because page/API are absent。

- [x] **Step 2: 实现组件页面和 API 类型**

页面必须支持：

- 目录浏览、capability/degraded 提示、不可变体原因。
- 单包导入、Source/Style/Viewport/FPS 编译、替换和恢复旧变体。
- contact sheet/motion strip/ReviewReport 查看。
- SourceStatus=custom 时要求 AdoptIR，不允许一键覆盖。
- 原生 SceneSpec 的内容/Placement/Style/Motion 分区编辑；raw JSON 仅作为专家模式。

更新 `VideoElement`/`NodeRef`/`HostTransform` 类型，消除前端仅 image/text/shape 的模型缺口。

- [x] **Step 3: 加入路由与 UI/MCP 能力矩阵**

- 在 VideoStudioPage 增加“组件”入口和版本 lineage。
- 文档与页面同时标明：组件导入/编译/替换/恢复/评审/SceneSpec 在 UI 与 MCP 对等；受信 Pack 发布仅走开发流程；raw IR 是专家逃生门。
- 对 `sourceStatus`、version conflict、compiler unavailable、review warn/fail 提供具体动作，不只显示失败。

- [x] **Step 4: 运行组件 UI 与现有前端测试**

Run: `npx vitest run src/pages/VideoComponentsPage.test.tsx src/pages/VideoStudioPage.test.tsx src/api/components.test.ts src/api/video.test.ts`（cwd `example/web`）
Expected: PASS；无跨租户 key、无手工 hash 输入、无未审查 variant 被发布。

- [x] **Step 5: 提交**

```bash
git add example/web/src/api/components.ts example/web/src/api/components.test.ts example/web/src/pages/VideoComponentsPage.tsx example/web/src/pages/VideoComponentsPage.test.tsx example/web/src/api/video.ts example/web/src/pages/VideoStudioPage.tsx example/web/src/routes.tsx docs/openapi.yaml
git commit -m "feat(video): add studio component authoring and variant workflows"
```

### Task 19: 交付 20 个有源码、变体和视觉证据的精品组件

**Files:**
- Create: `tovideo/component-library/manifest.json`
- Create: `tovideo/component-library/native/`（6 个原生模板 source）
- Create: `tovideo/component-library/nodes/`（11 个 Node/Editorial source）
- Create: `tovideo/component-library/free-scene/`（3 个自由场景 source）
- Create: `tovideo/component-library/styles/ink@1.json`
- Create: `tovideo/component-library/styles/midnight@1.json`
- Create: `tovideo/component-library/reviews/`
- Create: `tovideo/scripts/verify-component-library.mts`
- Create: `tovideo/component-library/README.md`

**Interfaces:**
- Consumes: 全部 Source/Variant/Compiler/Catalog/Review/TempoMap 能力。
- Produces: 首批 20 个可直接被 Agent/Go/Studio 选择的组件包和 `library-manifest.json`。

首批清单：

1. cover、2. listicle、3. feature、4. chart、5. quote、6. endcard。
7. hero-title、8. section-title、9. question-hook、10. concept-card、11. claim-evidence、12. comparison-split、13. bar-chart、14. sparkline、15. flow-node、16. protocol-node、17. capability-card。
18. character（free-scene）、19. stage（free-scene）、20. beat-indicator（free-scene）。

每个条目必须包含：

```json
{
  "definitionRef": "hero-title@3",
  "kind": "node",
  "source": "nodes/hero-title/source.json",
  "viewports": ["1080x1920", "1920x1080"],
  "styles": ["ink@1", "midnight@1"],
  "capabilities": ["text", "text-metrics", "affine-transform"],
  "publicEvents": ["enter", "complete"],
  "examples": ["default", "long-text"],
  "review": "reviews/hero-title/review.json"
}
```

- [x] **Step 1: 写失败的组件库完整性检查**

```ts
it('ships 20 source-backed components with verified variants', async () => {
  const manifest = await readLibraryManifest()
  expect(manifest.components).toHaveLength(20)
  for (const entry of manifest.components) {
    expect(entry.source).toBeTruthy()
    expect(entry.viewports).toHaveLength(2)
    expect(entry.styles.length).toBeGreaterThanOrEqual(1)
    for (const variant of await compileDeclaredVariants(entry)) {
      expect(variant.review.status).not.toBe('fail')
      expect(variant.status).toBe('published')
      expect(variant.manifest.bundleHash).toMatch(/^[0-9a-f]{64}$/)
    }
  }
})
```

Run: `npx tsx tovideo/scripts/verify-component-library.mts`
Expected: FAIL because manifest/library/review artifacts are absent。

- [x] **Step 2: 迁移并编译 20 个组件**

- 六个 Go 原生模板通过 Task 11 的 native adapter 输出 source。
- 11 个 Node/Editorial 组件使用现有 Definition，不复制定义代码。
- 三个 free-scene 使用现有角色/舞台/拍点素材，重新 sanitize 和编译。
- 每个组件至少生成 1080×1920 与 1920×1080 两个变体；支持多风格的组件同时编译 ink/midnight。
- 每个变体包含 source/manifest/bundle/assets/fonts/preview/review；所有 key/hash 可重算。

- [x] **Step 3: 为每个变体补齐默认与长文本/边界验收**

- 默认示例与 long-text 示例；若允许空输入，另加 empty-state 示例，不强制制造空内容。
- 校验公开 events/anchors/capabilities 与 Catalog 声明一致。
- 组件库编译默认 `strictTotality=true`，文本截断、布局未收敛、子项越界和运动包络裁切默认拒绝；确有故意裁切的组件必须在源码中声明并由 Review override 说明，不能靠默认 warning 掩盖。
- 生成 contact sheet、motion strip、关键帧 golden 和 ReviewReport。
- 不支持视频播放的条目标注清晰，不通过改名绕过 profile。

- [x] **Step 4: 运行全库验证与视觉抽查**

Run: `npx tsx tovideo/scripts/verify-component-library.mts && npm test --workspaces --if-present && go test -tags capx ./example/internal/video/testdata -run 'TestComponentLibrary'`
Required:
- 20/20 source 可重编译，所有声明变体 available 或有明确 unavailable 原因。
- 无文本溢出、缺图、缺字、hash 错误或隐性降级。
- 对 20 个组件的 contact sheet 做人工/Agent 评审并记录结论；只有技术 PASS 但视觉 FAIL 的组件不得发布。

- [x] **Step 5: 提交**

```bash
git add tovideo/component-library tovideo/scripts/verify-component-library.mts
git commit -m "feat(video): publish twenty source-backed reviewed components"
```

### Task 20: 对齐 API、注释、PRD/C4 和审计关闭证据

**Files:**
- Modify: `docs/openapi.yaml`
- Modify: `docs/api-index.md`
- Modify: `docs/api-conventions.md`
- Modify: `tovideo/docs/video-capability-c4-architecture.md`
- Modify: `tovideo/docs/video-studio-product-requirements.md`
- Modify: `tovideo/docs/video-component-architecture-remediation-closeout.md`
- Modify: `example/internal/video/doc.go`
- Modify: `example/internal/video/adapters/http/routes.go`
- Modify: `example/internal/video/app/service.go`
- Modify: `example/internal/video/app/node_ir.go`
- Modify: `tovideo/component-library/README.md`

**Interfaces:**
- Consumes: Task 1–19 的实际 API、错误码、配置、状态机和验证结果。
- Produces: 最终对外契约和审计关闭矩阵。

新增/统一错误码：

- `E_COMPONENT_COMPILER_UNAVAILABLE`：作者期编译器未配置或调用失败。
- `E_SCENE_SOURCE_CONFLICT`：raw IR/custom 尚未 Adopt，不允许覆盖。
- `E_BEAT_ANALYSIS_UNAVAILABLE`：可选音频分析不可用，手工 TempoMap 仍有效。
- `E_VIDEO_NODE_BUDGET_EXCEEDED`：节点/元素/HTML/内联资产总预算超限。

- [x] **Step 1: 写失败的 API 与文档一致性检查**

```python
# tools/check_api.py 必须将以下路由视为已实现：
# GET /api/video/components
# POST /api/video/components/compile
# POST /api/video/components/import
# GET /api/video/components/{variantID}/export
# PUT /api/video/projects/{id}/components/{elementID}/variant
# POST /api/video/projects/{id}/scene
```

Run: `python tools/check_api.py && python tools/check_docs_language.py`
Expected: FAIL if any route/schema is missing on either side。

- [x] **Step 2: 更新所有对外契约与注释**

- OpenAPI 增加 ComponentSource/Variant/SceneSpec/ReviewReport/NodeEvent/HostTransform/TempoMap 和新错误码。
- C4 增加 Authoring Layer、SourceRepository、VariantCompiler 和编译仅在作者期的边界。
- PRD 增加：双 inputs/双风格/双比例、事件编排、无损换肤、替换回滚、TempoMap、评审、UI/MCP 对等和性能预算用例。
- 修正 doc.go 依赖声明、路由数量、FPS 文案、NodeRef/HostTransform 注释，删除已不存在的全局桥接描述。
- 明确 VideoComposer/参考宿主不与 Go 强行合并，footage/专业 NLE 仍为非目标。

-[x] **Step 3: 在 closeout 文档填写真实证据**

逐项列出：审计问题、修改文件、测试命令、实际结果、证据文件、遗留限制。不得只复制计划或把“应该通过”写成“已经通过”。

- [x] **Step 4: 运行契约和文档检查**

Run: `python tools/check_api.py && python tools/check_docs_language.py && git diff --check`
Expected: PASS；OpenAPI/实现一致，无注释描述旧行为。

- [x] **Step 5: 提交**

```bash
git add docs/openapi.yaml docs/api-index.md docs/api-conventions.md tovideo/docs/video-capability-c4-architecture.md tovideo/docs/video-studio-product-requirements.md tovideo/docs/video-component-architecture-remediation-closeout.md example/internal/video/doc.go example/internal/video/adapters/http/routes.go example/internal/video/app/service.go example/internal/video/app/node_ir.go tovideo/component-library/README.md
git commit -m "docs(video): align component contracts and remediation evidence"
```

### Task 21: 执行全量验收、性能复核、发布与审计关闭

**Files:**
- Modify: `tovideo/docs/video-component-architecture-remediation-closeout.md`
- Create: `tovideo/component-library/reviews/final-e2e-report.json`
- Create: `tovideo/component-library/reviews/final-performance-report.json`

**Interfaces:**
- Consumes: Task 1–20 的全部实现与证据。
- Produces: 最终可发布版本、回滚证明和审计关闭记录。

- [x] **Step 1: 运行框架与前端全部门禁**

Run:

```bash
make verify
make verify-ui
cd tovideo && npm run build && npm test && npm run verify:boundaries && npm run verify:host-isolation
python tools/check_api.py
```

Expected: 全部 PASS；没有跳过本计划新增测试。

- [x] **Step 2: 运行数据库与真实渲染验收**

Run:

```bash
make -C example db-up
make test-db
go test -tags capx ./example/internal/video/...
go test -race ./example/internal/video/app ./example/internal/video/render ./example/internal/video/adapters/...
npx tsx tovideo/scripts/verify-component-library.mts
```

Required scenarios:
- 旧剧本/旧 IR/旧 NodePackage 正常读取和出片。
- 同一 source 双 inputs/双风格/双比例可重编译，variant 可回滚。
- public event 驱动原生元素、第二节点和音效，精确到帧。
- HostTransform 与 TempoMap 在同一视频协同。
- raw IR custom 未 Adopt 时拒绝覆盖，Adopt 后可重编译。
- burn/soft/estimated/line-boil/capx 不可用的降级保持可见。
- 20 个组件均完成真实预览和评审，非仅编译。

- [x] **Step 3: 复核性能、资源清理与并发安全**

- 保存最终 HTML/元素/内联资产大小、帧/秒、峰值内存、临时磁盘报告。
- 验证静态缓存命中和动态 bundle 正确性；无未经评估的性能回退。
- 运行后检查 `git status`，删除本任务生成的临时文件；保留只有计划要求的 source/review/golden。
- 验证 33 节点、5001 元素、128MiB+1 HTML、512MiB+1 内联资产均在 Chrome 启动前拒绝。
- 验证默认无 capx 构建仍可启动，动态编译器未配置只影响动态变体创建。

- [x] **Step 4: 验证回滚与兼容路径**

- 在备份后按 1013 → 1012 执行 down migration，确认旧 IR/NodePackage 可用；随后 up 恢复并核对 source/variant hash。
- `VIDEO_COMPONENTS_V2=0` 时走旧路径；开启后走 SceneSpec 路径，项目数据不丢。
- `VIDEO_NODE_STATIC_CACHE=0` 时旧全量重绘与缓存开启结果一致。
- 回滚代码到上一提交后，旧字段被安全忽略，不发生启动失败。

- [x] **Step 5: 关闭审计矩阵并做最终发布评审**

只有以下条件全部满足才勾选完成：

- 21 个任务均独立提交且审查通过。
- 第 1 节覆盖总表每一项都有实际证据。
- `make verify`、`make verify-ui`、DB、capx、race、组件库、API 全部通过。
- 无 P0/P1 未决缺陷；无静默降级、跨租户泄漏、重复配额补偿。
- 最终 20 组件和 Vertical Slice 通过人工/Agent 视觉评审。
- closeout 文档中的“已验证”均可由实际命令和输出复核。

```bash
git add tovideo/docs/video-component-architecture-remediation-closeout.md tovideo/component-library/reviews/final-e2e-report.json tovideo/component-library/reviews/final-performance-report.json
git commit -m "test(video): close component architecture audit with end-to-end evidence"
```

---

## 22. 共享测试辅助、执行记录与提交规则

### 22.1 Task 1 必须同时建立的测试辅助

File: `example/internal/video/app/remediation_test_helpers_test.go`

以下 helper 供后续测试共享，禁止各任务复制含义不同但同名的 fixture：

```go
func validIRWithNode(width, height, fps int) *IR
func validIRWithNodeAtFrame(start int) *IR
func validComponentSource() ComponentSource
func variant(id string) ComponentVariant
func variantFor(source ComponentSource, style StyleProfile, viewport Viewport, fps int) ComponentVariant
func validSceneSpec() SceneSpec
func validSceneSpecWithLayout(definitionRef, layoutRef string) SceneSpec
func validSceneSpecWithBadge(elementRef, layoutRef string) SceneSpec
func validComponentBundle() ComponentBundle
func midnightStyle() StyleProfile
func intp(v int) *int
func float64p(v float64) *float64
```

`validIRWithNode`/`validIRWithNodeAtFrame` 必须同时初始化非空 `Beats=&BeatGrid{BPM:120,Bars:64,Moments:[]BeatMoment{}}`，避免事件测试被 nil grid 干扰；`validSceneSpec` 必须包含一个原生 title 和一个 hero 组件实例，确保换肤测试同时覆盖两条 lowering 路径。

Task 6 另外在 `component_service_test.go` 建立状态化 fake：

```go
func newComponentServiceWithVariants(variants ...ComponentVariant) *ComponentService
func projectNodeRef(elementID string) *NodeRef
```

Task 12 另外建立 `buildCatalogWithUnsupportedDensity()`；Task 16 在 JS 测试中建立 `resetNodeConsumerStats()`、`renderMountedStaticNode(frame)`、`serializedMountedNode()`、`canonicalStaticSVG()` 和 `nodeConsumerStats()`，只用于观察缓存，不进入生产全局状态。

### 22.2 基线 worktree 必须保留审计时的全部代码

当前审计基线包含已修改和未跟踪文件。执行 Task 1 时不得只从 HEAD 创建工作树而丢失这些文件，应按以下顺序操作：

```bash
# 在原工作区记录基线并生成补丁，不提交用户修改。
git status --short > ../video-audit-baseline.status
git diff --binary > ../video-audit-baseline.patch
git ls-files --others --exclude-standard > ../video-audit-baseline-untracked.txt

# 新建独立 worktree。
git worktree add ../ploykit-remediation -b video-component-remediation

# 应用已跟踪修改；未跟踪文件按清单逐项复制并逐一核对。
git -C ../ploykit-remediation apply ../video-audit-baseline.patch
# 使用安全的图形界面或脚本复制清单内文件，拒绝绝对路径和 ../ 逃逸。

# 确认审计时的修改和未跟踪文件都存在，再开始 Task 1。
git -C ../ploykit-remediation status --short
```

若补丁与 worktree 当前内容冲突，先停下来人工选择基线，不得用强制 checkout 覆盖。最终提交只包含本计划任务产生的修改，不包含 `../video-audit-baseline.*`。

### 22.3 每个任务的执行记录

在 closeout 文档为每个任务记录：

```text
Task ID / commit SHA / 修改文件 / 失败测试证据 / 通过测试命令与结果 /
人工或 Agent 审查结论 / 是否引入新降级 / 回滚方式 / 未决问题
```

禁止出现“基本完成”“理论上可以”“应该没影响”作为验收结论。每个任务未通过测试和审查前，不得开始依赖它的下游任务。

---

## 23. 回滚与数据兼容方案

### 23.1 特性开关

| 开关 | 默认与用途 | 回滚行为 |
|---|---|---|
| `VIDEO_COMPONENTS_V2` | Task 19 前默认 0；验收后开启 | 0 时继续使用旧 IR/旧 NodePackage/旧 Compose，忽略新作者层入口 |
| `VIDEO_RENDER_ENABLED` | 默认沿用 `mcpOn` | 可独立关闭渲染而不影响项目编辑和编译 |
| `VIDEO_NODE_STATIC_CACHE` | 默认 1 | 0 时恢复全量重绘，结果必须一致 |
| `TOVIDEO_COMPILER_PATH` / `TOVIDEO_COMPILER_SCRIPT` | 未配置不启用动态编译 | 仅动态变体创建返回 `E_COMPONENT_COMPILER_UNAVAILABLE`，预编译包继续可用 |
| `VIDEO_BEAT_ANALYSIS_URL` | 未配置不启用自动分析 | 手工 TempoMap 继续工作 |

### 23.2 代码回滚顺序

1. 关闭 `VIDEO_COMPONENTS_V2`，停止新组件/SceneSpec 写入。
2. 等待或取消在途渲染，按现有配额补偿规则收尾。
3. 回滚 UI、API、应用服务、编译适配器和静态缓存，保留旧 IR/Projector/capx。
4. 回滚数据库前先备份，并确认所有 `SourceSynced` 项目已转为可独立渲染的 IR。
5. 先执行 1013 down，再执行 1012 down；恢复时先 1012 up，再 1013 up，核对 hash。
6. 旧代码忽略新增可选字段，旧 `NodeRef` 和旧 IR 不得被强制迁移或删除。

### 23.3 各任务组回滚点

| 任务组 | 回滚点 |
|---|---|
| T1–T3 | 恢复旧尺寸/FPS 行为前保留新增拒绝规则；不得为兼容而恢复错误裁切 |
| T4–T6 | Source/Variant 表和变体包可保留为备份；项目 IR 必须能脱离它们渲染 |
| T7–T8 | 移除 NodeEvent/HostTransform 执行路径，旧 NodeRef 仍可重放 |
| T9–T12 | SourceStatus=legacy，禁用 SceneSpec 重编译和统一目录导入 |
| T13–T16 | 禁用新 Agent/TempoMap/评审/缓存；保留手工 TempoMap 和旧渲染 |
| T17 | 可独立回滚服务拆分，但保留依赖注入和停止窗口修正，避免重新引入全局状态 |
| T18–T19 | 隐藏新 UI/目录，旧组件包仍可读，不删除源码或用户项目 |
| T20–T21 | 文档只保留实际存在的能力，回滚后同步修订，而非留下未来承诺 |

---

## 24. 全量验收追踪清单（计划自审）

以下清单必须在 Task 21 逐项提供证据并勾选，不能只引用本计划：

- [x] **F-01**：24/30/60fps 只改变采样率，IR/Node 时长与关键动作稳定，文档不再把 FPS 当重定时。
- [x] **F-02**：输出 scale 四边完整、比例正确；比例改变只走 SceneSpec reflow，不再只改 Chrome 视口。
- [x] **F-03**：公开事件可驱动原生元素、第二节点、字幕和音效，私有/未知事件拒绝。
- [x] **F-04**：节点可执行受限 translate/opacity/uniform scale，任意 seek 确定，未声明 profile 被拒绝。
- [x] **F-05**：同一 IR 支持多段 BPM、变拍和节点事件；手工 TempoMap 不依赖外部分析服务。
- [x] **F-06**：普通元素、Node、子实例、采样、节拍和事件均有统一 TimeContract 与 canonical vectors。
- [x] **F-07**：SourceStatus、raw IR custom/Adopt、SourceHash/VariantHash/IR version 全链路可追踪，换肤不丢稿。
- [x] **F-08**：静态 bundle 只构建一次，动态 bundle 不被错误缓存；节点总量有硬预算。
- [x] **F-09**：单包一次导入包含 source/manifest/bundle/assets/fonts/preview，不再逐步手工绑定。
- [x] **F-10**：组件、场景、成品评审与 source/variant/render lineage 关联，FAIL 禁止发布。
- [x] **F-11**：UI 与 MCP 均可完成组件导入、编译、替换、恢复、评审和 SceneSpec 编辑。
- [x] **F-12**：C4、PRD、OpenAPI、注释和实际实现一致，新增验收场景真实执行。
- [x] **组件三态**：Definition/Source/Artifact 不再混淆，Source 可重编译，Artifact 可重放。
- [x] **替换与回滚**：组件替换保留 placement/Host，旧 Variant 可恢复且旧 Artifact 不被覆盖。
- [x] **风格**：原生 Role 和 tovideo StyleRef 有显式映射；排版/布局变化会重测重排，非纯换色伪装。
- [x] **变体**：所有公开变体都经编译和视觉验收；失败变体 `available=false` 且带原因。
- [x] **四维分离**：Content/Placement/Style/Motion 独立编辑，最终才 lowering 为 IR。
- [x] **扩展成本**：新增 badge 和 two-column 不修改核心 switch；旧六模板 golden 不变。
- [x] **概念重叠**：作者层统一，VideoComposer/参考宿主不被强行合并，字幕/音频职责清晰。
- [x] **Agent 智力**：主入口是 SceneSpec/Node Intent，Agent 不需手写大量像素和动画原子。
- [x] **双通道**：Definition 组件与 free-scene 自由视觉均受控，长期视觉可沉淀为 Definition。
- [x] **受信 Pack**：自定义代码必须评审、构建、测试、注册，生产无任意 JS 执行入口。
- [x] **统一目录**：native/node/free-scene 使用同一 ComponentCatalogEntry 和真实 availability。
- [x] **组件库**：20 个组件均有 source、双比例、变体、预览、golden 和 ReviewReport。
- [x] **服务内聚**：Asset/Render/Catalog/Word 职责拆分，ProjectService 仅为兼容 façade。
- [x] **依赖方向**：app 不直接 import quota/render；HTTP/MCP 不直调 render；架构测试通过。
- [x] **全局状态**：无 CapxRuntime/cancelEnv/snapshotter/frameExtractor/renderCancels 全局槽，所有 runtime 与取消 registry 显式注入。
- [x] **生命周期**：JobTimeout/SoftStop/StopWait/Drain 使用同一时间基数，capx 可独立开关。
- [x] **多实例语义**：DB 终态和配额补偿是一致真值，进程内 cancel/cache 不被误当共享状态。
- [x] **文档漂移**：路由数量、FPS 集合、NodeRef/HostTransform、配置和错误码一致。
- [x] **视觉质量**：自动硬门槛与人工/Agent 评审同时存在，技术 PASS 但视觉 FAIL 的组件未发布。
- [x] **非目标**：footage、专业 NLE、任意 JS 均有显式拒绝，未通过新组件名义偷扩范围。
- [x] **最终门禁**：`make verify`、`make verify-ui`、DB、capx、race、tovideo tests、API 检查全部通过。
- [x] **工作区干净**：无意外 golden 变更、日志、临时文件、node_modules 或构建产物进入提交。

---

## 25. 计划自审结果

### 25.1 覆盖检查

审计的 F-01–F-12、三态组件模型、替换回滚、StyleProfile/variants、四维分离、扩展成本、双通道、受信 Pack、统一目录、组件库、Go 服务职责、全局桥接、多实例、文档漂移、视觉质量和非目标均已映射到具体任务。Task 21 的追踪清单是最终关闭依据，任何未勾选项都意味着计划尚未完成。

### 25.2 类型与接口检查

- `SourceRepository` 同时提供 source 与 variant 读写；LowerScene 使用该统一接口。
- `ComponentCompiler` 只在作者期调用，返回 CompiledVariant，ComponentService 再持久化为 ComponentVariant。
- `StyleProfile.Node` 是显式 tovideo 映射，避免原生 Theme 与 tovideo StyleRef 错配。
- `NodeRef` 新增 SourceID/VariantID/Events/Host 均可选，旧 NodeRef 不需要迁移。
- `SceneSpec` 的 PlacementSpec 与现有 Element 的绝对几何是作者层与渲染层的不同结构，通过 LowerScene 转换，不直接混用。
- `OutputMode=inherit|scale|reflow` 与 GeometryDecision 的 Viewport/Bitmap/Scale 语义分离；reflow 不属于简单 RenderParams 执行。
- `TempoMap` 使用 SourceFPS，Node/Artifact 的 FPS 不变；无 loop 组件可复用原 hash，beat-locked loop 必须按 segment 重编译并产生新 hash。

### 25.3 不做的事

- 不重写 tovideo 编译器或 Go 渲染器。
- 不让 Go 每帧调用 Node.js。
- 不引入任意脚本插件或在线代码执行。
- 不把 Catalog 声明当成真实能力。
- 不把 20 个模板简单堆在一起冒充组件库。
- 不通过放弃手工 IR 修改来实现“无损换肤”。
- 不为了消灭重复而合并参考宿主或消灭 free-scene。
- 不用 mock 成功替代真实 MP4、真实帧图和人工/Agent 视觉评审。

本计划只允许在上述约束全部满足后进入生产发布评审。
