# 视频组件架构整改第三轮审计报告

> 审计日期：2026-12-05  
> 分支：`video-component-remediation`  
> HEAD：`f6e678698827ce71747b6b9540d9f3c0e514ed0f`  
> 审计对象：**上述 HEAD 加当前未提交工作区**，而不是一个不存在的 `HEAD..HEAD` 改动集。  
> 工作方式：只审计；没有修改生产实现。定向复现使用临时测试，执行后删除。  
> 结论：**Request Changes。仍有 1 个 P0、7 个 P1、5 个 P2；不能宣布整改完成，也不能发布。**

## 0. 执行摘要

### 0.1 这轮修对了什么

与第二轮报告相比，以下改进有真实代码和测试支撑，不是只改文档：

- `CreateVariant` 已改为草稿落库、artifact 写入与回读、独立预览取证的发布前流程；编译不再直接发布。
- 生产组合根已接入 `GoReviewer`，编译 480 秒、评审 180 秒、节拍分析 120 秒的超时档真实存在。
- Tempo 普通 moment 已回到 `TempoMap.Frame`，不再错走旧 BeatGrid。
- 自动选择已经限定 Definition，能拒绝多来源歧义；普通非 beat-locked 组件不再被强制要求 Tempo 身份。
- Motion recipe 通过显式端口展开；未知 recipe 不再静默变成 fade。
- Node 与 go-ir 的真实导出/导入测试已经覆盖 artifact、资产、字体和 preview bytes。
- 同步项目替换现在会同步 SceneSpec 和 IR，不再无条件把 synced 改成 custom。
- 组件目录改由冻结 manifest 生成；UI 已有四区编辑、证据图片、WARN 理由和版本传递。
- 组件库报告从 102 个 Node/free-scene 编译记录，发展为 **21 个条目、124 个真实矩阵记录**；其中 22 个原生变体通过真实 Go/Chrome 管线。当前 artifact 与视觉结论的 SHA-256 经本轮独立脚本核对，未发现不一致。

### 0.2 为什么仍然不能发布

1. **发布门禁只复核了证据图片，没有复核被发布的 artifact。** 本轮已用 fake 和真实 PostgreSQL 各证明一次：证据生成后删除 bundle 或 manifest，视觉 PASS 仍然把行改成 published。这是 T3-01，P0。
2. **旧版 published 行的首次视觉评审可以被并发覆盖。** 两个服务实例、两条独立 PG 连接、两个不同结论都成功，最终只留一个。这是 T3-02，P1。
3. **Tempo 风格的相等判断使用指针地址。** 同一份 StyleProfile 经过 JSON clone 后，自动变体选择反而找不到匹配项。这是 T3-03，P1。
4. **synced 替换分支绕过了普通 IR 分支的 viewport/FPS 守卫。** 真实 PG 已接受一个本应拒绝的画幅变化。这是 T3-04，P1。
5. **原生组件的自定义 StyleProfile token 没有进入 artifact。** 原生编译实际只消费主题名；定向测试证明文字颜色 token 被忽略。这是 T3-05，P1。
6. **原生双比例仍没有交付。** 当前选择是“明确不支持横屏”，比虚假声明诚实，但计划中的双比例目标并未实现。这是 T3-06，P1。
7. **场景与成品评审没有生产调用方。** `ReviewScene`、`ReviewRender` 的适配器和测试存在，但没有真实 Recompose/Render 服务调用它们。这是 T3-13，P1。

Studio 的生产 schema 问题也不只是界面美化：原生 card 对象和 Node 数组参数不能由当前表单可靠生成，因此 T3-10 提升为 P1，而不是当作 P2 文案问题。

因此，本轮不能以“124/124”“21 条视觉 PASS”或“39 个前端测试通过”替代发布结论。

### 0.3 剩余问题清单

| ID | 级别 | 剩余问题 | 判定证据 |
|---|---|---|---|
| T3-01 | P0 | 视觉 PASS 前没有复核 artifact/binding，缺对象仍可 published | fake + 真实 PG 已复现 |
| T3-02 | P1 | pre-gate 首次视觉评审存在跨实例覆盖竞态 | 两条独立 PG 连接已复现 |
| T3-03 | P1 | Tempo StyleProfile 用指针比较，等值内容无法自动匹配 | 定向单测已复现 |
| T3-04 | P1 | synced 替换不执行普通路径的 viewport/FPS 与元素校验闭包 | 真实 PG 已复现 |
| T3-05 | P1 | 原生编译忽略 StyleProfile 的视觉与字阶 token | 定向单测已复现 |
| T3-06 | P1 | 原生横屏明确拒绝，计划要求的双比例未交付 | 代码、manifest、矩阵共同确认 |
| T3-07 | P2 | 成品视频从存储物化到临时文件仍无大小上限 | 行为代码确认 |
| T3-08 | P2 | “真实 DOM 计数”仍是 Go 手写镜像，没有浏览器 DOM 对拍门 | 代码与测试结构确认 |
| T3-09 | P2 | 远程/应用层 TempoMap 缺聚合校验；最终 Mutate 才兜底 | 行为代码确认 |
| T3-10 | P1 | Studio 的生产 schema、变体选择和 pre-gate 操作仍不完整 | 前后端代码共同确认 |
| T3-11 | P2 | 性能报告主要衡量参考渲染，不是产品出片性能验收 | 报告指标与采集代码确认 |
| T3-12 | P2 | 错误码、OpenAPI、C4、closeout 仍有事实漂移 | 代码与文档逐字确认 |
| T3-13 | P1 | 场景与成品评审只有适配器/测试，没有生产服务调用点 | 全 example 调用检索与组合根确认 |

**严重度口径**：P0 = 发布状态或安全边界失真，必须先修；P1 = 关键作者/节奏/替换语义错误或明确要求未交付；P2 = 资源边界、可维护性、界面与契约债务。P2 不代表可以留到“永不处理”，它们仍须进入关闭矩阵。

---

## 1. 范围、基准与证据纪律

### 1.1 基准文档

1. `docs/superpowers/plans/2026-12-03-video-component-architecture-remediation.md`：21 个任务、全局约束和最终验收矩阵。
2. `tovideo/docs/video-component-delivery-audit-2026-12-05.md`：第二轮 R-01—R-17，以及它所覆盖的旧 22 项问题。

辅助证据：PRD、C4、OpenAPI、组件库 manifest/reviews/artifacts/performance、closeout、当前代码和真实执行结果。

### 1.2 版本范围

- 第二轮结束与本轮开始时的 HEAD 相同：`f6e678698827ce71747b6b9540d9f3c0e514ed0f`。
- 第三轮修复在工作区中，未形成新提交。
- 因此 `git diff f6e6786..HEAD` 为空，**不能用它审计本轮**。
- 本轮覆盖已跟踪 diff、新实现的未跟踪 Go/TS 文件、冻结组件库和组合根，不只审某几个新函数。
- 未用 reset、restore、clean 或删除用户已有工作区内容来保护现场。

### 1.3 判定规则

| 状态 | 含义 |
|---|---|
| 已实现 | 主路径和关键异常分支有实现，且有本轮可执行测试或真实行为证据 |
| 部分 | 主路径存在，但仍有已确认边界、生产装配、视觉或端到端缺口 |
| 缺失 | 文档要求的主体能力没有实现，或当前验收目标仍不成立 |
| 无法验证 | 需要的环境/外部材料不足；不能用这个状态掩盖已经定位的代码缺陷 |

代码存在、测试文件存在、注释写“已修复”、报告写 PASS，分别只是不同类型证据，不能相互冒充。

---

## 2. P0 与 P1 详细问题

### T3-01 [P0] 发布前没有复核 artifact，published 仍可与缺失对象共存

#### 代码事实

- `example/internal/video/app/component_publish.go:340-347` 在编译期写入并校验 artifact，这是正确进步。
- `example/internal/video/app/component_review.go:154-169` 在视觉结论提交时只执行 `VerifyEvidence` 与 digest 比对。
- `component_review.go:171-199` 随后直接调用 `ReviewAndPublish(...published...)`，**没有调用 `verifyArtifacts`**。
- `example/internal/video/app/review_gate.go:30-34` 明确说明 `ReviewAllowsPublish` 是纯结构检查，不读存储。
- `example/internal/video/adapters/components/pg_store.go:310-319` 的数据库发布门也只复核报告结构，不校验 bundle、manifest、资产或字体。

也就是说，`CreateVariant` 的 artifact 门是真的，但它保护的是“取证之前”；它没有保护“视觉评审之后、最终发布之前”。

#### 本轮复现

临时测试先创建完整 draft 和真实 PNG 证据，再分别删除 bundle/manifest，最后提交与当前证据匹配的 PASS：

```text
TestR3AuditVisualPublishRequiresCurrentArtifacts/bundle:
An error is expected but got nil.
visual evidence alone must not publish a missing artifact

TestR3AuditVisualPublishRequiresCurrentArtifacts/manifest:
An error is expected but got nil.

TestR3AuditVisualPublishRequiresCurrentArtifacts_RealPG:
An error is expected but got nil.
a valid evidence set cannot vouch for a missing bundle
```

真实 PG 测试使用真实 PostgreSQL 行、真实本地 storagex、真实评审服务；不是只在 fake 上推断。

#### 影响

- 数据库会把不可用的变体标为 published。
- Node 的 Replace 主要读取 manifest 和绑定；即便某次替换成功，真正加载缺失 bundle 时仍会失败。
- manifest 丢失会让目录和 Replace 的可用性判断与实际状态分叉。
- “published = 所有必需对象可读且可校验”的核心承诺仍不成立。

#### 必须修复

1. 在视觉提交的同一身份锁内，先执行 `verifyArtifacts`，再执行 `VerifyEvidence`，最后才允许 guarded publish。
2. PostgreSQL 守卫继续校验终态和评审版本；不能把“先查一次再更新”当作跨实例锁。
3. 增加真实 PG 故障测试：证据完成后删除/替换 bundle、manifest、资产、字体、go-ir snapshot 与 sidecar，预期全部拒绝，数据库保持 draft。
4. 再验证恢复：补齐对象、保持证据绑定、重新提交，不能产生第二身份或覆盖别人的终态。
5. 需要明确存储外部破坏不能被数据库事务永久消灭；发布后仍需在使用点/目录探测完整性。这里要修的是已证实的“发布前未复核”，不是承诺对象存储与数据库拥有不存在的全局事务。

### T3-02 [P1] pre-gate 首次视觉评审可被另一实例覆盖

#### 代码事实

- `pg_store.go:337-357` 发现已发布但没有视觉结论的旧行后，先比较自动报告，再执行第二次 UPDATE。
- 第二次 UPDATE 的条件只有 `status='published'`，见 `:349-354`，**没有 `review->'visual' IS NULL`**。
- `pg_store.go:375-388` 的旧行视觉 FAIL→rejected 同样只以 status 为条件。
- `example/internal/video/app/component_review.go:113-137` 使用服务实例内的 `identityLocks`；它不能协调另一个进程或另一个服务实例。

因此两个进程都能先看到“没有视觉结论”，再先后覆盖。FAIL 路径还可能把另一实例刚提交的 PASS 改成 rejected。

#### 本轮真实 PG 复现

为避免偶然时序，本轮测试做了以下控制：

- 创建 draft 后模拟一条历史 published、无 visual 的行。
- 两个 ComponentService，各自独立进程内锁，各持一条已预热的独立 PG 连接。
- 测试专用 PostgreSQL trigger 只在“首次 visual 写入”时短暂停留，稳定制造两个事务都已读到旧状态的合法调度。
- 两个 reviewer 提交不同 note。

实际输出：

```text
accepted=2 errors=[<nil> <nil>]
two service instances must not both accept and overwrite a first visual verdict
```

数据库只保留其中一个 note。trigger 只是把已存在的竞态窗口变得可重复，不是产品依赖，也没有留入生产代码。

首次尝试曾遇到本机 Docker PG 连接瞬断；数据库无重启、无 OOM、连接数未耗尽。用独立预热连接重跑后才得到上述稳定产品复现，未把第一次的环境噪声算作通过或失败证据。

#### 修复要求

- 首次视觉评审的数据库写入必须是原子 CAS：`status='published' AND (review IS NULL OR review->'visual' IS NULL)`，FAIL 路径同样处理。
- 更新失败后重读并比较：相同结论是幂等重放；不同结论返回 409，绝不能返回最后一次写入当作正常成功。
- 自动报告一致性仍需保持，不得为修竞态而允许换掉自动 verdict。
- 测试必须是两个独立服务/连接、不同 PASS、PASS/FAIL、相同结论幂等，而不是只在同一服务锁内并发相同 note。

#### 同族多实例债务

当前并发编译测试共用同一服务锁。跨实例时，`createdNew` 在持久化前计算，而 `PutVariant` 的 `ON CONFLICT DO NOTHING` 没有向调用方返回“本次确实插入”的事实；创建审计的 exactly-once 因而没有完整证明。应补两个服务实例的相同内容创建测试，并明确由存储还是审计唯一键保证一次记录，不能靠进程内锁承诺全系统唯一。

### T3-03 [P1] Tempo 风格按指针地址比较，自动变体选择失效

#### 代码事实

`example/internal/video/app/scene_spec.go:824`：

```go
if style != (StyleProfile{}) && cand.Style != style {
    continue
}
```

`StyleProfile.Motion.Tempo` 是 `*TempoSegment`，见 `example/internal/video/app/style_profile.go:57-63`。Go 的结构体比较会比较指针地址，而不是 TempoSegment 的内容。

从 HTTP、canonical JSON clone 或 PostgreSQL 读出的相同内容，本来就会有不同地址。于是“所有字段完全相等”的 Tempo 风格会被错误排除。

#### 本轮复现

测试创建带 Tempo 的候选变体，将 SceneSpec 通过现有 `Clone()` 做 canonical JSON 深拷贝，再按相同 Definition、viewport、FPS、Style 自动选择：

```text
components[0].variantId: no published, visually reviewed variant of definition hero-title@3
matches this scene's style/viewport/fps (and segment tempo)
```

没有找错 Definition，而是**相同 Tempo 内容被误判为不匹配**。

#### 修复要求

- 按值比较，例如使用同一个 canonical StyleProfile hash 或明确的值相等函数；不要比较指针，也不要另写一套只比较部分字段的语义。
- 增加 clone、JSON marshal/unmarshal、真实 PG 读回、同值不同地址、不同 BPM/StartFrame/BeatsPerBar 的测试。
- 同时覆盖普通组件与 beat-locked loop，避免又把普通组件绑回 Tempo 身份。

### T3-04 [P1] synced 替换绕开普通 IR 分支的兼容性守卫

#### 代码事实

- 普通替换闭包位于 `example/internal/video/app/component_service.go:410-483`，其中 `:441-450` 拒绝新旧 viewport/FPS 不一致。
- 新分支 `example/internal/video/app/component_swap.go:49-56` 一旦 `swapInSpec` 处理了 synced spec，就直接返回。
- `component_swap.go:105-170` 修改 `VariantID`、重降层、写库，但**从不调用传入的 `fn`**，所以上述守卫根本不执行。
- `SceneSpec` 的绝对实例没有保存“旧 W/H”这一独立作者字段，重新 lowering 会采用新 variant 的 viewport，不会自动证明它与旧实例兼容。

#### 真实 PG 复现

在 synced 项目中，现有 hero 为 960×540，目标变体为 480×270。普通路径的合同要求 `E_VIDEO_VARIANT_VIEWPORT_MISMATCH`；当前替换实际成功：

```text
An error is expected but got nil.
the synced-spec swap must not bypass the incumbent viewport guard
```

#### 修复要求

- 不要把普通分支的校验函数留在一个新分支不会调用的闭包里。
- 在事务内、持有项目行锁时，读取旧实例、新变体与完整 SceneSpec，统一执行元素存在性、类型、Host、viewport/FPS、Definition/Source 和目标 artifact 的兼容性校验。
- 若产品确实允许通过“替换”改变画幅，必须把它定义成显式 reflow，并给出布局重算规则；不能一条路径拒绝、一条路径悄悄接受。
- 测试除 viewport/FPS 外，还要覆盖 Definition 不符、元素不存在、Host profile、draft/无视觉评审、旧版本冲突和恢复旧变体。

### T3-05 [P1] 原生编译忽略 StyleProfile token

#### 代码事实

`example/internal/video/adapters/tovideo/native.go`：

- `:77-88` 只从 `style.Name` 找模板主题。
- `:122-149` 使用该主题执行 `template.Apply`。
- 没有把 `style.Visual`、`style.Typography` 或 Layout/Motion token 映射到主题或输出元素，也没有调用现有 `ApplyNativeStyle`。

模板自身支持 `Theme.FontScale`，见 `example/internal/video/app/template/layout.go:153-156`；但当前原生编译得到的还是注册主题的默认值，而不是调用者 StyleProfile 中的 `typography.scale`。

#### 本轮复现

定向测试调用真实 `compileNative`，要求 `cover@1` 的 title 使用 `#010203`：

```text
a StyleProfile text token must reach the native artifact, not only change its hash
Should be true
```

也就是说，token 改变了 variant hash，却没有改变 artifact 中的相应文字颜色。

#### 影响与修复

- “换肤产生新 hash”成立，但“换肤改变实际视觉”不成立。
- 这与元素/布局/风格/动效正交的目标冲突，也使 `docs/api-conventions.md:328-334` 对原生字阶的描述不可信。
- 应在原生编译边界显式组合模板主题与 StyleProfile，定义主题字段、Role token、显式实例覆盖的优先级；字阶/排版变化必须重跑模板测量与布局，而不是事后拉伸。
- 至少用颜色、字阶、字重、背景、safe-margin 的真实 artifact/像素测试证明差异，不能只比较 hash。

### T3-06 [P1] 原生双比例仍未交付

#### 当前事实

- `native.go:127-136` 仍拒绝任何与模板固定画布不同的 viewport。
- `tovideo/component-library/manifest.json:42-49` 等六个原生条目只声明 portrait，并显式列出 landscape unsupported。
- `tovideo/component-library/final-e2e-report.json:30-61` 同样列出六个原生横屏不支持。
- 当前 22 个 native 矩阵记录都是竖屏；`verify-component-library.mts:1102-1121` 只遍历声明过的 viewport，不会对未声明的横屏做编译。

#### 审计判断

把“不支持”写清楚是正确修复，消除了目录虚假声明；但实施计划仍要求每个首批组件具备双比例，见计划的 Task 19 与最终验收清单。

因此这里有两个不同结论：

- **可用性诚实性：已实现。**
- **原生双比例产品目标：未交付。**

要关闭整个问题，必须二选一：实现真正的原生横屏重排、编译、证据与视觉评审；或者由需求所有者正式修改计划，承认 native portrait-only 的产品范围。不能一边保留“全部问题已修复”的声明，一边把未实现改名为边界。

### T3-13 [P1] 场景/成品评审没有生产服务调用点

`app/review.go:117-128` 定义了组件、场景、成品三类 EvidenceReviewer 方法；`adapters/review/review.go:141-256` 也实现了 `ReviewScene` 与 `ReviewRender`。但全 example 的直接调用检索显示：

- `ReviewScene` 的生产调用方不存在；`RecomposeScene`（`scene_spec.go:1199-1266`）只 lowering、校验和落库。
- `ReviewRender` 的直接调用都在 `adapters/review/review_test.go` 或接口/fake 声明中。
- `main.go:1392-1397` 虽然注入了带 Snapshots/Store/Frames 的 GoReviewer，实际组件服务只消费 `ReviewComponent`。
- `video_render_frames` 能读取真实 MP4 的帧，但“返回几张图”不等于生成、持久化并可追溯一份成品 ReviewReport。

这意味着组件发布评审已建立，但计划中的场景/成品评审仍停留在 adapter 和工具层。不能因有接口、测试和截图工具就写成完整闭环。

应明确场景评审与成品评审的产品语义：若是 advisory，提供真实的生成/读取服务与报告归属；若是发布门，接到 Recompose/Render 的相应状态机并定义失败处理。两条路都需要真实 HTTP/MCP + 浏览器/MP4 证据，不能只让测试直接调用 adapter。

---

## 3. P2 详细问题

### T3-07 成品抽帧物化无大小上限

`example/internal/video/app/stored_frames.go:50-72` 打开存储对象后使用普通 `io.Copy(tmp, src)`；读取到的 Object.Size 被忽略，也没有 LimitReader。大型或异常 MP4 会先占满临时磁盘，再进入抽帧。

这与已修的音频物化形成鲜明对比：`tempo_analysis.go:178-208` 已有明确的 256MiB 上限和超限拒绝。

建议复用同样的模式，但为成品视频定义独立预算：先利用可信元数据做早期拒绝，再用流式上限兜底，覆盖超限、清理、上下文取消和真实存储测试。不要把视频上限随意套成音频的数值。

同族记账边界：新增的 preview 也没有进入 `verifyBundleBytes` 的累计统计（`component_bundle.go:1121-1178`）。HTTP 的 128MiB body 门仍是外部兜底，所以这不是已证明的越界写漏洞；但“总包含所有已解码 payload”的内部协议没有完整执行，应把 preview 的大小与数量一起纳入，避免只在某一条接入层碰巧安全。

### T3-08 DOM 预算仍缺浏览器真值对拍

正面进展：

- `dom_count.go` 已替代 `10 + FrameCount/10` 的时长代理。
- `projector.go:107-139` 已流式 inline，并在 allowance 处停止读取。
- 投影期 DOM/字节预算、提前拒绝和大量边界测试真实存在。

剩余问题：

- `dom_count.go:9-20` 自己声明这是需要跟随两个 JS 文件手工同步的镜像模型。
- `dom_count_test.go:184-194` 的真实 fixture 只证明 Go 模型能读交付包，不等于浏览器真实 DOM 数一致。
- 没有对拍 `document.querySelectorAll('*').length`、嵌套实例、字体 style、effect host、首/中/末帧、静态缓存 on/off 的权威门禁。

目前没有发现一处已证实的少算，因此不把它夸大成 OOM 漏洞；但“权威真实 DOM”仍是未完全证明的能力。至少要用一组 canonical 文档在真实浏览器中对拍，并让 JS DOM 结构变化时测试失败，而不是要求开发者记得手工改 Go 镜像。

### T3-09 Tempo 分析结果缺聚合校验

- `adapters/beat/analysis.go:473-484` 的远程适配器只逐段检查 BPM、BeatsPerBar 和非负 StartFrame。
- 它没有拒绝重复 segment ID、乱序/重叠段、超出范围的 Confidence，也不把场景总帧域纳入检查。
- `app/tempo_analysis.go:140-160` 直接接受 provider 结果并交给返回或 Mutate。
- 真正完整的 `TempoMap.validate` 在 `tempo_map.go:209-259`，最终经 `ir.go:978` 的 IR Validate 才被调用。

好的一面是 Mutate 能阻止部分非法结果落库；所以这里不是“非法结果已经可持久化”的 P0。缺口在于 draft 契约不严、错误更晚才暴露，并且 provider、应用服务和 IR 校验没有共享同一入口。

应把完整的 map 校验抽成应用层可调用的显式函数，在返回 draft 前执行，再在 adopt 的 Mutate 中复核。补远程重复 ID、乱序、越界、置信度和项目总帧域测试。

### T3-10 [P1] Studio 的生产输入与旧数据操作仍不闭合

本轮 UI 改进是真实的，但仍有以下具体边界：

1. **生产 Node 输入 schema 只有键名。** `example/cmd/app/componentlibrary/library.go:165-175` 为每个 input 生成空对象；类型、required、默认值、数组 item 类型没有进入目录。
2. **结构化表单无法可靠构造数组/数值输入。** `VideoComponentsPage.tsx:569-575` 只有 schema 声明 array 时才初始化为数组；而生产 schema 恰好没有这些声明。flow-diagram、numbered-steps、bar-chart、sparkline 的 source 确实含数组输入。更严重的是，原生 schema 的 `card` 明确是 object，而表单没有 object 分支，默认会把它当字符串处理；这不是“界面还不够漂亮”，而是主流程无法可靠生成原生组件的合法输入。
3. **Source JSON 与表单是两套未同步状态。** `sourceText` 在 `:548` 之后独立维护，`setInput` 在 `:586-590` 用的是旧 `inputs`；粘贴新 Source 后再编辑表单会用旧状态覆盖。
4. **pre-gate published 行在 UI 上不能补评审。** `VariantReviewPanel` 在 `:194-225` 把所有非 draft 都当作 final；后端却专门允许旧 published 行补视觉结论。
5. **目录变体摘要没有行 ID。** `component_catalog.go:51-70` 只有 VariantHash，没有 VariantID。页面目录只能展示，不能选择目标变体；替换仍靠手填 ID。
6. **错误码不匹配。** 后端 `review_gate.go:217-218` 返回 `E_VIDEO_REVIEW_EVIDENCE_STALE`，前端 `VideoComponentsPage.tsx:55` 却识别 `E_REVIEW_EVIDENCE_STALE`，定制的重采提示不会触发。

这些问题不会让已有 39 个 UI 测试失效，因为测试使用了更完整的假 schema 和已编译后的行；它们是生产目录到真实作者界面的缺口。需要补一条从生产 Catalog 数据出发的测试，而不是继续只用理想化 fixture。

### T3-11 性能报告不是产品出片性能验收

`tovideo/component-library/final-performance-report.json:5-27` 已比上一轮完整，包含 wall time、参考帧数、内存、临时字节等。

但其自身说明：

- `framesPerSecond=0.9` 是 resvg 参考渲染的指标；
- 原生 Chrome 证据被单独计数，未与产品出片帧率合并；
- 没有真实完整 MP4 的端到端出片成本、静态缓存 on/off 成本对比，也没有可判定的产品性能预算；
- 本机整套矩阵 wall time 为 718,174ms，说明交付测试很重，但不能由此推导用户视频渲染速度。

所以 T21 的“保存指标”有进展，“产品性能可接受且没有未经评估的回退”仍未证明。应分别报告参考渲染、预览证据、完整 MP4 三种成本，并对产品路径给出明确预算与阈值。

### T3-12 文档和错误契约仍与代码不一致

具体漂移：

- `docs/api-conventions.md:303-305`、`docs/api-index.md:62`、前端注释仍写 `E_REVIEW_EVIDENCE_STALE`；真实后端是 `E_VIDEO_REVIEW_EVIDENCE_STALE`。
- `docs/openapi.yaml:7438-7444` 的 preview 只有 kind/key，未描述当前实现的 variantHash、SHA256、dataBase64；前端 `api/components.ts:226` 的 preview 类型也仍只有 kind/key。
- C4 的作者层主要是末尾追加段落，见 `video-capability-c4-architecture.md:1341-1346`；已有部署/生命周期段仍指向旧行号和旧描述，不能视作全篇已同步。
- closeout 的 `:336-359` 把 R-01、R-02、R-14 等写成已关闭，本轮却已复现对应缺口。
- closeout 的 `:401-420` 可以作为其当时环境的执行记录，但不能覆盖当前工作区，也不能抵消已存在的 P0/P1。
- `check_api.py` 通过只说明路由注册数量与文档一致，不证明上述字段和错误码一致。

closeout 应保留历史执行记录，但当前状态必须以最新审计为准；不得把“当时某条命令通过”写成“当前所有缺陷已关闭”。

---

## 4. 第二轮 R-01—R-17 关闭矩阵

| ID | 本轮判定 | 证据与剩余缺口 |
|---|---|---|
| R-01 发布顺序与恢复 | 部分 | 创建期 draft、回读、故障恢复已成立；最终视觉发布缺 artifact 复核，见 T3-01 |
| R-02 无生产视觉门 | 部分 | GoReviewer、证据、人工/Agent 结论、WARN override 已接生产；T3-01/T3-02 未关 |
| R-03 Tempo 普通 moment | 已实现 | `ir.go:490-526`；Tempo-only、双文档优先级与多段单测通过 |
| R-04 自动选择错 Definition | 部分 | Definition 与来源歧义已修；Tempo 风格指针比较产生新 miss，见 T3-03 |
| R-05 普通组件强制 Tempo | 已实现 | `scene_spec.go:735-761` 只对 manifest.BeatLocked 强制，普通/loop 对照测试通过 |
| R-06 资产/字体/sidecar 导出 | 已实现 | `component_bundle.go:137-275`；Node/go-ir 真实往返单测通过 |
| R-07 原生横屏 | 部分 | 目录已诚实标不支持；双比例目标仍未交付，见 T3-06 |
| R-08 Motion recipe 折叠 | 已实现 | `motion_port.go`、`scene_spec.go:877-970`、`main.go:1422-1424`；未知 recipe 显式拒绝 |
| R-09 组件库假阳性与视觉 | 部分 | golden/native/哈希门已修；原生双比例、独立视觉材料和产品性能仍未关 |
| R-10 DOM/内存预算 | 部分 | DOM 模型与流式 inline 有实质修复；T3-07/T3-08 未关 |
| R-11 装配、超时、分析 | 部分 | 编译超时、WARN、分析服务与 provider 接线已补；聚合校验见 T3-09 |
| R-12 真实 DB 与测试基建 | 部分 | 迁移记账、fixture、独立 rollback schema 已修；本轮新故障复现与全量结果见验证章节 |
| R-13 Studio 作者界面 | 部分 | 四区表单、图像、override、版本已补；生产 schema 与 pre-gate/选择路径见 T3-10 |
| R-14 布局与作者源同步 | 部分 | 复合窗口、组件布局、synced 保持已修；T3-04 的兼容性分叉未关 |
| R-15 Reviewer 端口与租户 | 已实现 | 编译期接口断言、显式 workspace、证据所属授权、存储物化均已实现；资源上限另列 T3-07 |
| R-16 目录双真源与文档 | 部分 | 冻结 manifest 生成目录已落地；schema 深度、C4、closeout 和错误码仍漂移 |
| R-17 MIME/SHA/preview 边界 | 已实现 | MIME 谎言拒绝、绑定 SHA 重算、preview bytes 往返与本地重审均有测试 |

**统计：6 已实现 / 11 部分 / 0 缺失 / 0 无法验证。** 这里的“没有缺失”不表示全部完成：原生双比例作为 R-07 的交付目标仍是部分，整体 T21 仍缺失。

证据分布：**强证据 11 项**（本轮可执行测试、真实 PG 或真实故障复现）；**中等证据 6 项**（行为代码、生产装配或交付报告）。没有任何项目仅凭接口或注释关闭。

---

## 5. 原 22 项问题的覆盖映射

| 原问题 | 当前判定 | 本轮关联 |
|---|---|---|
| P0-01 发布状态不可达/不持久 | 部分 | T3-01；恢复改善但最终发布仍漏 artifact 门 |
| P0-02 包跨租户 key 写入 | 已实现 | key 重派生、外部 key 不信任、PG 租户测试 |
| P0-03 动态子组件缓存错误 | 已实现 | 动态递归、缓存关闭与随机 seek 继续实渲验证 |
| P0-04 无真实视觉发布门 | 部分 | 生产门已接；T3-01/T3-02 与真实浏览器 HTTP/MCP 证据边界仍在 |
| P1-01 nil store 与产物顺序 | 部分 | 创建期已修；T3-01 是最终发布剩余窗口 |
| P1-02 go-ir 原生闭环 | 部分 | 竖屏闭环已有；T3-05/T3-06 未关 |
| P1-03 资产字体流转 | 已实现 | 绑定持久化、导出字节、导入重绑、Replace/lowering 均有覆盖 |
| P1-04 单包协议 | 部分 | v2 逐变体、双 hash 与往返已覆盖；新增 preview 尚未计入累计包预算，见 T3-07 |
| P1-05 Tempo 消费统一 | 部分 | 普通 moment 已修；T3-03 与时间规格说明仍需处理 |
| P1-06 Style/Motion 行为 | 部分 | Motion 已修；原生 token 仍被忽略 |
| P1-07 真实资源预算 | 部分 | 流式 inline 已修；T3-07/T3-08 未关 |
| P1-08 组合根与请求预算 | 部分 | 编译/评审/分析档已接；T3-09 的 provider 校验仍弱 |
| P1-09 Reviewer 适配器 | 部分 | 图像合成、组件预览、租户/物化已修；完整生产视觉证据仍需补齐 |
| P1-10 Studio/MCP 对齐 | 部分 | MCP 工作流真实存在；Studio 的生产 schema/旧数据路径见 T3-10 |
| P1-11 组件库 | 部分 | 124 矩阵与 verdict 一致；原生双比例、性能与独立视觉证据仍不完整 |
| P1-12 TS/宿主隔离/EOF | 已实现 | tovideo build/test/boundary/isolation 实际通过 |
| P1-13 服务职责拆分 | 已实现 | 架构测试与双标签构建/vet 通过 |
| P2-01 布局与作者源缝隙 | 部分 | 主问题改善；T3-04 的替换校验仍分叉 |
| P2-02 目录声明与可用性 | 部分 | 声明生成已修；输入 schema 与变体选择能力仍不足 |
| P2-03 契约/文档漂移 | 部分 | OpenAPI 路由一致；错误码、preview、C4/closeout 未对齐 |
| P2-04 测试与 closeout 自我确认 | 部分 | 新测试增多，但 closeout 的完成声明与本轮复现冲突 |
| P2-05 diff/文件卫生 | 已实现 | `git diff --check` 无 whitespace 错误；临时审计文件已删除 |

22/22 均已取证。此表只用于防止旧问题漏审，不把多个旧问题合并后宣称“数量变少就是已解决”。

---

## 6. 实施计划 21 个任务矩阵

| 任务 | 判定 | 当前结论 |
|---|---|---|
| T1 TimeContract | 部分 | 两类时间窗口与输出时钟已有；`TemporalAnchor` 仍是规格未定义项，不能靠新增名字假装关闭 |
| T2 输出几何 | 已实现 | Half/Double/拒绝规则由定向实渲复核 |
| T3 FPS 重采样 | 已实现 | 24/30/60 采样测试与真实出片复核 |
| T4 Source/Variant 存储 | 已实现 | 模型、租户 SQL、迁移与真实 PG 读写已有证据 |
| T5 作者期编译 | 部分 | Node/free-scene/native 竖屏可编译；T3-01/T3-05/T3-06 未关 |
| T6 替换与回滚 | 部分 | synced 保持已修；T3-04 的画幅守卫被绕过 |
| T7 Node events | 已实现 | 公共事件与 fail-closed 单测、真实 Chrome 回归覆盖 |
| T8 HostTransform | 已实现 | 三轴、profile、事件锚与 seek 有真实回归 |
| T9 StyleProfile | 部分 | Node/native SceneSpec token 有实现；原生 variant 编译忽略 token |
| T10 SceneSpec | 部分 | 三态与 lowering 已有；T3-03/T3-04 影响作者真值一致性 |
| T11 Registry | 已实现 | 复合窗口、组件布局、注册扩展示例与 parity 已有测试 |
| T12 目录/单包 | 部分 | 包协议改善明显；目录 schema/选择与发布恢复仍需补齐 |
| T13 Agent 双通道/Pack | 部分 | HTTP/MCP 工具与受信 Pack 流程已有；Tempo 选择和真实视觉闭环仍未完全成立 |
| T14 TempoMap/分析 | 部分 | 普通 moment 与分析服务改善；T3-03/T3-09 未关 |
| T15 视觉评审 | 部分 | 生产门已接；T3-01/T3-02 是发布阻断项 |
| T16 预算/缓存 | 部分 | 缓存正确性、流式 inline 改善；T3-07/T3-08 与性能口径未关 |
| T17 服务/DI | 已实现 | 依赖方向、实例注入和生命周期架构门保持通过 |
| T18 Studio/MCP | 部分 | 39 个前端测试通过；生产 schema、旧数据、真实视觉交互仍有缺口 |
| T19 精品组件库 | 部分 | 21 条目、124 记录与 verdict 一致；原生双比例和产品级验收未完成 |
| T20 API/文档/closeout | 部分 | API/指南已补充；T3-12 的事实漂移必须清理 |
| T21 全量验收 | 缺失 | P0/P1 未清零，race 不可用，完整生产闭环与性能验收不成立 |

**统计：7 已实现 / 13 部分 / 1 缺失。** 数字不是完成度百分比；P0/P1 优先于任务数量。

---

## 7. 架构清洁度与产品思路复核

### 7.1 变得更好的地方

- 作者层 Source/Variant、Node Artifact、go-ir 两条车道的职责比上一轮清楚。
- `MotionRecipes`、`EvidenceReviewer`、`ComponentMutator` 都通过端口注入，没有把上层依赖偷渡回 app。
- Reviewer 改成显式 workspace 参数，消除了跨租户单例状态；证据授权有 owning-row 依据，不再只信 key 前缀。
- 冻结 manifest→Go 目录的生成关系消除了手写目录双真源。
- 服务拆分、双标签构建、宿主隔离仍有工程证据。

### 7.2 仍不干净的地方

- **同一发布不变量散在编译、人工提交和 SQL 三层，却没有覆盖最后一步。**
- **同一替换用例有 IR 与 SceneSpec 两套规则。** 新分支绕开旧闭包，而不是抽出共同校验。
- **风格相等、时间身份与存储序列化没有统一值语义。** 指针比较说明这个问题已经变成行为错误。
- **手写 Go DOM 模型与浏览器 DOM 构造是长期双真源风险。**
- `VideoComponentsPage.tsx` 已达到 1004 行，目录、导入导出、评审、SceneSpec 表单仍集中在一个文件；短期可测试，长期应按职责拆分，而不是继续把新功能堆进页面。

### 7.3 “Agent 写组件、IR 编排节奏”这个方向是否有问题

**方向本身没有问题。** 组件封装确定性视觉，Agent 处理意图、内容与语义编排，IR 负责稳定执行，这条路线仍然成立。

但当前实现还不能证明“约束下最大化 Agent 智力”已经成立：

- Agent 不该猜 ID、哈希和存储 key，但 Studio 的部分路径仍要求手工 ID/JSON。
- Agent 不应得到另一个 Definition，当前已修；也不应因 Tempo 指针地址不同而得到假 miss，当前仍有 T3-03。
- Agent 写出的风格必须真实影响画面，T3-05 目前违背这一点。
- IR 约束不能因走 SceneSpec 而绕过，T3-04 当前违背这一点。
- 视觉评审不是一串 PASS 字段，必须是可查看、可追溯、不可被并发覆盖的真实证据流程。

“能否做好视频”不能只用组件矩阵回答。组件真实、时间正确、风格可控、整片可评审、出片性能可接受，缺一项都不能声称产品闭环已经做好。

---

## 8. 建议修复顺序

1. **先修 T3-01。** 把 artifact/binding 复核接到最终发布前，并补真实 PG 的缺失/篡改/恢复矩阵。
2. **再修 T3-02。** 用数据库原子条件守住首次视觉结论；覆盖不同 PASS 和 PASS/FAIL 的跨实例竞争。T3-13 同时明确场景/成品评审是 advisory 还是发布门，并补真实生成、读取与归属服务。
3. **修 T3-03/T3-04。** 用统一值语义与事务内共同校验消除作者源分叉。
4. **修 T3-05，并对 T3-06 做明确选择。** 要么交付原生双比例，要么正式修改范围；不能继续在 closeout 中含糊关闭。
5. **清资源与 provider 边界。** 处理 T3-07/T3-08/T3-09，给真实 DOM 和完整 TempoMap 建立权威对拍。
6. **修 Studio 生产路径。** 真正导出输入 schema、同步 Source/表单、支持 pre-gate 评审、让目录变体可选择，并统一错误码。
7. **最后修文档与验收。** 只记录当前可复跑结果，重新跑全量 DB、capx、真实 HTTP/MCP+浏览器、完整 MP4、包往返、迁移回滚和组件库。
8. **P0/P1 清零之前，不再增加组件数量。** 新组件和更多报告不能修复状态机与时间语义。

---

## 9. 本轮实际验证记录

### 9.1 已通过的通用门禁

| 验证 | 实际结果 |
|---|---|
| `python tools/check_api.py` | 190 条文档路由与 190 条代码路由一致 |
| `python tools/check_docs_language.py` | 30 docs + 85 platform files 通过 |
| 根模块 `go build ./...` / `go vet ./...` | 通过 |
| 根模块固定 Chrome `go test -p 1 ./...` | 所有列出的包通过，包括 capx 与 internal/arch |
| example 默认/capx `go build`、`go vet` | 全部通过 |
| example 视频离线测试 | app、所有 adapters、render 全部通过；未设置 DSN 的 DB 测试按设计 skip |
| example 前端 Vitest | 7 个文件、39 个测试通过 |
| example 前端 `npm run check` / `npm run build` | 通过 |
| packages/ui 原生 Vitest | 93 个文件、977 个测试通过 |
| tovideo build/test/verify:boundaries/verify:host-isolation | 全部执行完成；隔离 core 70 文件/656 测试、SDK 6 文件/94 测试通过 |
| `git diff --check` | 无 whitespace 失败；只有现存的换行符转换警告 |

### 9.2 本轮新复现的失败

| 复现 | 结果 |
|---|---|
| 证据完成后删除 bundle，再视觉 PASS | fake 与真实 PG 均允许 published，T3-01 成立 |
| 证据完成后删除 manifest，再视觉 PASS | 允许 published，T3-01 成立 |
| 两个独立服务/连接同时补不同视觉结论 | 两个都成功，只保留一个，T3-02 成立 |
| 等值 Tempo StyleProfile 经 canonical clone 后自动选择 | 返回 no matching variant，T3-03 成立 |
| synced 项目从 960×540 换成 480×270 | 真实 PG 接受，未返回 viewport mismatch，T3-04 成立 |
| 原生 title 设置文字色 token | artifact 未采用该颜色，T3-05 成立 |

T3-04 的真实 PG 证据指 `video_project` 的真实行锁、事务更新与回读；变体夹具复用现有 fake SourceRepository/store。它证明的是生产 `ProjectService.swapInSpec` 绕过了守卫，不冒充一次额外的变体 SQL 测试。T3-01/T3-02 则使用了真实 PG Component Repository。

### 9.3 真实数据库与 capx 回归

| 验证 | 本轮结果 |
|---|---|
| 临时独立 PostgreSQL 容器中执行 `go test -p 1 -timeout 1800s -count=1 ./internal/video/... ./cmd/app/...` | 退出码 0；video、app、components、http、mcp、review、beat、tovideo、render、cmd/app、componentlibrary 等所有列出包均 `ok`，无测试包的目录正常标注 |
| 真实 PG 迁移与服务回归 | 上述套件通过，包含 1012/1013/1014、独立 schema rollback、Source/Variant、发布/评审、SceneSpec、HTTP/MCP 与恢复路径 |
| `TestIntegration_ValidateAssetRefs` | 在独立容器中通过；先前共享 Docker 端口上的失败来自 `pgconn.ConnectError`，不能归因于资产校验实现 |
| 定向 capx Host/NodeEvent/FPS/Tempo/静态缓存 | 14 个用例通过，含动态子组件、缓存关闭对照、随机 seek、24/30/60fps 与 Half/Double |
| 独立容器中的 `TestRenderGeometry_AspectReject` | 通过，真实验证了画幅拒绝与无副作用路径 |

旧的 `ploykit-pg:5439` 主机端口链路多次出现 `pgconn.ConnectError`，所以最终 DB 验收改用本轮新建的临时 PostgreSQL 容器，测试结束后删除该容器。没有用共享 `server-postgres-1:5437`，也没有改动共享 schema。

### 9.4 无法验证与未复跑边界

- `go test -race -p 1 ./internal/video/app ./internal/video/render ./internal/video/adapters/...` 已尝试；所有有测试的目标都在测试执行前出现 ThreadSanitizer `failed to allocate ... error code: 87`。**这不是 race 通过，也不是发现了产品 data race；当前无法给出 race 结论。**
- 没有在工作区直接重跑全量组件库生成器，因为它会删除并重建用户当前的 artifacts/reviews/reports。124 条记录与 21 条 verdict 的一致性由独立只读脚本检查，不能冒充本轮重新生成。
- 组件库 evidence PNG 是本地、gitignored 材料，本轮没有重新生成和逐张视觉复看；已核对记录中的 SHA 与 verdict 绑定关系，但没有把交付方的 Agent 结论说成本轮独立视觉验收。
- 新增 HTTP/MCP 验收使用真实 PG、真实 native compiler、真实 Reviewer，但截图桥和 render worker 是测试替身。真实 Chrome 由 native matrix 和独立 capx 用例覆盖，二者合起来仍不等于“完整生产 HTTP 服务中完成编译、视觉发布、真实出片、成品抽帧”的单一垂直切片。
- `ReviewScene`/`ReviewRender` 没有生产服务调用点，已由调用检索与组合根确认，见 T3-13；不是等待证明“可能已接”的未知项。现有 HTTP/MCP 验收止于提交渲染，完整生产闭环还需真实出片与成品报告。
- 本机 PG 有两次连接瞬断；已记录日志、连接数、无重启/无 OOM，并用预热连接区分环境问题与产品竞态。未把这些瞬断写成代码缺陷。

---

## 10. 最终意见

这轮不是“没有修复”。相反，发布草稿化、独立预览、真实包往返、Motion 展开、原生矩阵、目录生成和 Studio 表单都有实质进展。

但当前仍不能关闭整改：

- T3-01 直接破坏 published 的可信含义；
- T3-02—T3-05 破坏评审不可变性、时间身份、替换不变量和风格真值；
- T3-06 的原生双比例目标没有完成；
- T3-10 的 Studio 生产输入链路和 T3-13 的场景/成品评审仍未闭合；
- T3-07—T3-12 说明资源、界面、性能与文档还没有收敛。

**继续保持 Request Changes。** 下一轮的合格标准不是“再加几百个测试”，而是上述每一项都有可执行反证、生产路径证据和真实的最终验收；尤其要证明 `Source → Variant → Evidence → Review → Publish → SceneSpec/IR → Render → Export/Import → Rollback` 在同一个真实系统里没有换一条路径就换一套规则。
