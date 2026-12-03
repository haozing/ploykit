# 视频组件架构整改：closeout 执行记录

日期：2026-12-03

本文是《视频组件架构整改计划》（`docs/superpowers/plans/2026-12-03-video-component-architecture-remediation.md`）的配套 closeout，按其 §22.3 逐任务记录执行证据（commit SHA / 修改文件 / 失败测试证据 / 通过命令与结果 / 审查结论 / 是否引入新降级 / 回滚方式 / 未决问题）。验收结论只写"通过 / 未通过 + 证据"，禁止"基本完成""理论上可以"。文档随任务推进持续追加。

## Task 1 写入的整改范围与边界（plan Task 1 Step 3）

1. **普通元素与 Node 窗口不可互换。** 普通元素的时间窗口是闭区间 `[StartFrame+1, EndFrame]`（端点帧归属前一个画面，见 `example/internal/video/app/ir.go` Element 注释）；Node 元素的宿主窗口是半开区间 `[S, S+N)`（`S = atFrame/atBeat` 解析帧，`N = node.frameCount`，见 `node_timing.go`）。两套窗口模型并存于 `TimeContract`（`OrdinaryWindows` / `NodeWindows` 两个独立 map），禁止隐式换算；任何互相映射必须走后续任务显式新增的映射 helper。`TestTimeContractPreservesTwoWindowModels` 固定这一语义。
2. **`params.fps` 是采样率，不是重定时。** `RenderParams.fps` 只改变 capx 采样与编码频率（`OutputTiming.OutputFPS` 等于采样率），IR 与 Node 的内部时间语义不随其改变；重定时必须走 SceneSpec 重编译，不存在"改 fps 让片子变快变慢"的路径。`TestFPSSamplingDoesNotRetime` 固定这一语义。
3. **footage、专业 NLE、任意 JS 为非目标，显式拒绝而非隐式扩展。** `NonGoals`（`time_contract.go`）列出三项明确拒绝的能力：真人 footage 时间线、专业调色/混音工作站、任意 JavaScript 组件执行。请求这些能力时必须按名单具名拒绝，不得伪装成 image node 或静默降级。
4. **VideoComposer/resvg/WAAPI/HyperFrames 保留为参考宿主，不与 Go 产品宿主强行合并。** 参考宿主（tovideo 侧的 VideoComposer、measurement-resvg、WAAPI 动效、HyperFrames 导出）继续作为规格与验证的参照系；Go 产品宿主（capx 消费者）只对齐契约与帧公式（如 `snapToInteger`/`FRAME_SNAP` 的容差一致性），不做宿主实现层面的合并。

## Task 1 执行记录（§22.3）

| 项目 | 内容 |
| --- | --- |
| Task ID | Task 1：建立兼容基线、范围矩阵与 TimeContract |
| commit SHA | `856f9eeb7d1fb98caf0844dd2e6ba7b49ad43e25`（唯一提交，message `docs(video): define temporal and component remediation contracts`；哈希行回填后 amend 一次，最终哈希以 `git log --oneline -1` 为准） |
| 修改文件 | 新增 `example/internal/video/app/time_contract.go`、`example/internal/video/app/time_contract_test.go`、`example/internal/video/app/remediation_test_helpers_test.go`、`tovideo/docs/video-component-architecture-remediation-closeout.md`（本文件）；无其他改动 |
| 失败测试证据（实现前） | `cd example && go test ./internal/video/app -run 'TestTimeContract\|TestFPSSampling'` → `internal\video\app\time_contract_test.go:11:8: undefined: TimeContract`、`time_contract_test.go:23:9: undefined: OutputTiming`、`FAIL myproduct/internal/video/app [build failed]`（失败原因正确：类型未定义） |
| 通过测试命令与结果 | ① `cd example && go test ./internal/video/app -run 'TestTimeContract\|TestFPSSampling'` → 2/2 PASS（`ok myproduct/internal/video/app`）；② `cd example && go test ./internal/video/app -run 'TestValidate\|TestNode'` → `ok`（54 个顶层测试函数全部 PASS，含子测试，现有 Node/IR 测试无回归）；③ `cd example && go build ./... && go vet ./internal/video/...` → 无告警；④ 附加：`cd example && go test ./internal/video/app`（全包）→ `ok` |
| 审查结论 | 通过。契约为纯 DTO + 构造函数，零运行时行为变更：`NewOutputTiming` 复用 `DurationFrames` 的单一帧公式 `snapAndCeil(durationSec × samplingFPS)`（`frameSnapTolerance = 1e-9`，`service.go`），浮点噪声（如 125/60 落在 125 上方一丝）被 snap 吸收、真实分数仍向上取整——已用临时 scratch 测试验证 125/60→125 帧、3s@60→180 帧，并逐 fps（18/20/24/25/30/50/60）与逐 start（0/1/30/500）验证 fixture IR 通过 `Validate`、节点窗口解析为 `[start, start+90)`；scratch 文件验证后已删除，未入库。两条窗口模型在 `TimeContract` 中以独立字段并存，无换算代码。fixture 语义与 §22.1 一致：非空 `Beats=&BeatGrid{BPM:120,Bars:64,Moments:[]BeatMoment{}}`。 |
| 是否引入新降级 | 否。本任务不改变任何运行时行为、不加新依赖、不动迁移与 golden。 |
| 回滚方式 | 本任务为单一自包含提交（message 固定 `docs(video): define temporal and component remediation contracts`，四个文件均为新增，无交叉依赖）。回滚：`git revert $(git log --format=%H --grep='define temporal and component remediation contracts' -1)`，revert 即整体移除四文件（哈希现查现用，避免本文件哈希行回填导致的 amend 漂移）。 |
| 未决问题 | ① plan Task 1 Interfaces 行提到的 `TemporalAnchor` 在 Task 1 规格中无结构定义，本任务未定义（不凭空发明语义），留给首个使用它的任务落地；② `intp` 未在本任务 helper 文件中重复定义——`ir_test.go:235` 已有同包同名定义，重复声明无法编译，helper 文件头已注明复用；③ §22.1 其余 helper（validComponentSource / variant / variantFor / validSceneSpec 系列 / validComponentBundle / midnightStyle）依赖 T4/T10/T12 才存在的类型，按本任务禁令未引用，后续任务必须扩展 `remediation_test_helpers_test.go` 补齐，禁止另起同名 fixture；④ plan 中的 Run 命令写作仓库根形式（`go test ./example/...`），因 example 是独立 Go module，实际执行形式为 `cd example && go test ./internal/video/app ...`，后续任务照此执行。 |

### Step 1 备注（worktree 基线）

plan Task 1 Step 1（建立独立 worktree 并记录兼容基线）由编排者完成：基线修改已全部入库、分支 `video-component-remediation` 已建立。本任务在分支上直接执行，未执行 reset/clean，未触碰任何既有变更；`docs/superpowers/` 保持 untracked，未纳入提交。
