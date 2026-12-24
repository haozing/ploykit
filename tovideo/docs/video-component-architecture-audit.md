# 视频组件化架构与代码审计报告

> 审计对象：`tovideo/`、`example/internal/video/` 及其真实装配、渲染和样例。
>
> 对照文档：[C4 架构文档](video-capability-c4-architecture.md)、[视频工作室 PRD](video-studio-product-requirements.md)。
>
> 审计日期：2026-12-03。
>
> 审计性质：代码现状与产品方向评审，**不修改代码，不把目标建议写成既有能力**。

## 1. 执行结论

### 1.1 一句话结论

**“Agent 写确定性的语义组件，IR 按节拍组合组件”这个方向是对的，而且当前代码已经证明了窄路径可行；但当前实现更准确的名字是“不可变动画资产嵌入”，尚不是完整的“可参数化、可编排、可换肤的组件调用平台”。**

基础架构不需要推翻：

- `tovideo` 的编译核心、Artifact、Pack、Provider 和宿主隔离是较强的。
- Go 的项目事务、渲染快照、异步队列、配额补偿、权限和实际出片能力是较强的。
- 已有真实 30 秒、150 BPM、900 帧的四幕作品，以及不同 BPM 的分段拼接，证明“组件 + 节拍 + 宿主”能够落地。

真正需要补强的是 **组件语义在两条链之间的传递**：

```text
tovideo 的 NodeDefinition 很接近完整组件：
inputs / slots / variants / anchors / events / style / layout / motion
                              │
                              ▼
                编译成不可变 ArtifactBundle
                              │
                              ▼
Go 的 NodeRef 只保留：
manifestKey / bundleKey / hashes / viewport / FPS / frameCount /
atFrame|atBeat / x,y / asset,font bindings
                              │
                              ▼
组件退化为“有内部时间线的动画资产”，而不是带 props 和事件的组件实例
```

### 1.2 对核心问题的直接回答

| 问题 | 审计结论 |
|---|---|
| 各模块是否高内聚、低耦合？ | **tovideo 编译层较好；Go 渲染治理较好；Go 应用服务和组件模型中等偏弱；跨语言组件语义耦合没有被真正解开。** |
| 能力是否重叠？ | 有。IR/Artifact、时间线、布局、风格、动效、字幕、音频、宿主、MCP 多套并存。部分是合理的宿主验证，部分是实际重复建设。 |
| 架构和代码是否干净？ | **不是大泥球，但还不够称为干净的组件化架构。** 有明确边界和测试，亦有巨型服务、全局桥接、业务依赖泄漏、注释漂移和两条语义链。 |
| Agent 写确定视频段，IR 调用形成节奏视频，能否满足？ | **窄义可以满足，广义组件调用不能完全满足。** 当前可按帧/节拍摆放 NodePackage，但不能传 props、读取组件事件、宿主变换、统一切换风格或透明替换变体。 |
| 能否在规则束缚下尽量发挥 Agent 智力？ | 可以，而且“语义自由 + 确定性编译 + 有界宿主 + 视觉反馈”是正确方向。但应让 Agent 写语义计划，而不是主要手写底层 IR 像素和动画原子。 |
| 元素、布局、风格、动效能否分离？ | tovideo 在编译阶段大体做到；Go 原生 IR 主要是“字段分组”，不是独立可替换契约；跨两条链没有统一的四维模型。 |
| 能否提炼一套视频组件？ | 可以，tovideo 的 Pack 已是良好起点。当前需要补的是组件源码目录、实例模型、统一元数据和 Go 消费工作流，而不是再发明第三套组件协议。 |
| 能否轻松切换风格？ | **当前不轻松。** 原生模板需重新合成且可能覆盖手工修改；Node 必须重新编译变体；没有统一 StyleProfile 和一键切换操作。 |
| 能否简单扩展元素和布局？ | tovideo 通过 Pack 相对容易；Go 需要同时修改 IR 校验、模板/Go 代码、Projector、timeline builder、MCP/前端和测试，成本较高。 |
| 这种方式真的能做好视频吗？ | **能做好特定类型的运动图形短片，但不能保证任意题材、任意审美的高质量视频。** 好片取决于组件设计、字体、素材、节奏、视觉评审和迭代，不取决于协议本身。 |

### 1.3 审计决策

- **保留并演进，不建议重写。** 现有 Artifact ABI 和 Go 渲染链是有价值的资产。
- 若目标只是“剧本卡片 + 少量语义节点 + 节奏出片”，当前已接近可用，先修正确性问题即可。
- 若目标是“Agent 自由创作可复用组件、IR 灵活编排、统一切换风格”，当前应判定为 **需要修改后再承诺**，不能用现有 NodeRef 证明该目标已经完成。
- 最重要的改造不是增加更多原语，而是补齐 **ComponentDefinition / ComponentSource / ComponentInstance / ComponentEvent / StyleVariant** 之间的关系。

---

## 2. 审计方法、证据与判断等级

### 2.1 审计范围

本次检查覆盖：

- 两份已有文档的模块划分与能力表述。
- tovideo 的编译器、Pack SDK、Catalog v2、NodeDefinition、slots、Style、Motion、Free Scene、Video Composer 和宿主适配。
- Go 的 IR、scriptgen/template/effects、NodeRef、NodePackage、Projector、Node Consumer、Render Worker、capx、MCP 与真实装配。
- 已有样片、分镜、测试和实际帧图，包括四幕 `film-01`、自由场景、音乐可视化和多 BPM medley。

### 2.2 判断等级

| 标记 | 含义 |
|---|---|
| **代码确认** | 可由当前实现直接证明，包括具体调用顺序和字段缺失 |
| **样例观察** | 由现有分镜、测试数据、MP4 或帧图得到的有限观察，不等同全面审美验收 |
| **架构判断** | 基于代码结构作出的影响分析，需要结合产品目标验证 |
| **改造建议** | 目标设计和优先级建议，不是当前已实现功能 |

本次未重跑全量数据库、Chrome/ffmpeg 实渲，也未组织统一的人类视觉评审。对 FPS/尺寸覆盖的问题，审计给出的是**代码路径确认**，并明确列出需要补的实渲回归，而不宣称本轮已复现所有视觉结果。

### 2.3 严重度定义

| 等级 | 含义 |
|---|---|
| **P0 目标阻断/正确性** | 会阻断所讨论的组件化目标，或可能造成节奏/画面错误，应优先处理 |
| **P1 核心能力缺口** | 直接限制组件复用、节奏编排、换肤、扩展或好片质量 |
| **P2 维护性与体验债** | 不立即阻断窄路径，但会提高演进成本、性能风险或使用摩擦 |
| **优点** | 已被代码证明应保留的设计，不建议在重构中破坏 |

---

## 3. 当前功能模块的内聚与耦合评价

### 3.1 总体评价矩阵

| 模块 | 内聚评价 | 耦合评价 | 结论 |
|---|---|---|---|
| `node-compiler/contract` | 纯 DTO、版本、诊断、JSON、Rational、组件元数据，内聚强 | 几乎无内部依赖 | **优秀，保留** |
| `node-compiler/compiler` | 只负责装配、密封和递归编译 | 依赖各层但作为唯一组合根合理 | **良好** |
| `node-compiler/solver` | style/layout/spatial/temporal/motion 分工明确 | 依赖 contract/scene/context/registry，不依赖宿主 | **良好** |
| `node-pack-sdk` + packs | 负责注册、声明和版本一致性 | 只能接触 definitions/algorithms/shapes，边界清晰 | **良好，组件扩展的正确位置** |
| `video-composer` | 只负责场景级时间线、转场、字幕和音频计划 | 只调用公开 NodeCompiler API | **良好，但与 Go 未连通** |
| `free-scene(-sanitize)` | 专注不可信 SVG → 静态资产/节点包 | 依赖编译器公开接口，无渲染/上传副作用 | **良好，是视觉自由度的关键补充** |
| `hyperframes-adapter` / 参考宿主 | 专注 Artifact 消费 | 通过公开 DTO 隔离求解器 | **合理，属于验证性重叠** |
| Go `IR + Validate + Resolve*` | IR 聚合、字段校验、锚点和节拍统一 | 文件较大，字段和规则持续集中增长 | **领域一致，但契约过重** |
| Go `scriptgen/template/effects` | 分卡、版式、主题、命名动效各自有边界 | 最终都展开成扁平 IR，模板/主题/动效来源不再可逆 | **生成期良好，实例期正交性不足** |
| Go `ProjectService` | 视频项目应用入口统一 | 同时负责项目、素材、TTS 派生、渲染提交、目录、文件授权 | **过多改变理由，建议拆分** |
| Go `NodePackageLoader + NodeRef` | 校验和嵌入职责清晰 | 丢失 definition/inputs/variants/events，语义接口过窄 | **组件化主要瓶颈** |
| Go `Projector + timeline-builder + node-consumer` | 同一投影供预览/渲染，职责可理解 | 原生 IR 与 Node 使用两套时间/绘制模型，Node 每帧全量重绘 | **合理但复杂且性能敏感** |
| Go `render.Worker + Reconciler` | 状态机、补偿和恢复高度内聚 | 通过全局 runtime/snapshot/cancel 环境连接 | **业务状态机强，装配方式一般** |
| `platform/capx` | 只负责 Chrome 截帧和 ffmpeg 工具 | 不拥有 IR/组件语义 | **良好** |
| Studio 前端 | 项目、脚本、预览和渲染工作流集中 | 与 MCP 能力不对等，类型和工具面未完全覆盖 Node | **产品面不完整，不是独立组件编辑器** |

### 3.2 tovideo 是较干净的编译架构

以下不是 README 宣称，而是代码结构本身提供的证据：

1. **组合根清晰**：`createNodeCompiler` 在创建时构建 Catalog 并密封 definitions/algorithms/shapes，之后不可被后续注册改变，见 `tovideo/node-compiler/src/compiler/create-compiler.ts:122`。
2. **编译顺序清晰**：style → measurement → layout → children → spatial → temporal → motion → artifact，见 `tovideo/node-compiler/src/compiler/node.ts:105`。
3. **父子黑盒边界真实存在**：父节点只读取子 Boundary 和 hash，子节点按分配 viewport 重编译，见 `tovideo/node-compiler/src/contract/boundary.ts:41` 和 `tovideo/node-compiler/src/compiler/node.ts:375`。
4. **Pack 接口受限**：扩展只能接触三类注册表，不能顺手改 Provider、宿主或 resolved scene，见 `tovideo/node-pack-sdk/src/pack.ts:30`。
5. **Catalog 是冻结的公开能力面**：Catalog v2 已能携带 component metadata、inputs、slots、variants 和 boundary，见 `tovideo/node-compiler/src/registry/semantic-catalog.ts:56`。
6. **边界有自动检查**：此前执行 `npm run verify:boundaries` 已得到 12 个 workspace、10 条内部依赖边、0 violations。

这意味着：**组件定义与组件编译的底层并不混乱。真正的问题在组件实例进入 Go 产品后，语义没有继续传递。**

### 3.3 Go 更像“功能型领域单体”，不是纯 Clean Architecture

Go 侧的合理部分：

- `Mutate` 统一处理行锁、版本、IR 校验、资产引用、审计和提交后 WS，避免每个工具各写一套，见 `example/internal/video/app/service.go:385`。
- `scriptgen` 通过函数注入避免 `app ↔ scriptgen/template` 包环，见 `example/internal/video/app/compose.go:21`。
- capx 用 build tag 隔离，Worker 可用 fake 驱动状态机测试，见 `example/internal/video/render/worker.go:110`。
- `storagex`、authz、quota、audit、WS 都通过 Ports 或适配器注入，整体可测试性不错。

不够干净的部分：

1. **`ProjectService` 有过多改变理由。** 它同时负责项目 CRUD、资产上传和授权、TTS/Aligner 词表、模板/效果目录、剧本合成、渲染提交和文件访问。`service.go` 约 1938 行，`ir.go` 约 1853 行，已经不是“仅项目服务”的窄接口。
2. **存在业务包直接依赖。** `doc.go` 声称仅依赖 platform 并通过 Ports 适配 quota，但 `service.go` 直接 import `github.com/haozing/ploykit/quota`，用于 `quota.Period` 和 `quota.ErrIdemReplay`，见 `example/internal/video/app/service.go:26`、`example/internal/video/app/service.go:1380`。这削弱了“未来零 import rewrite 晋升”的承诺。
3. **接入层直接调用渲染基础设施。** HTTP/MCP 的取消操作直接调用 `videorender.CancelByUser`，而不是调用应用层用例，见 `example/internal/video/adapters/http/routes.go:264`、`example/internal/video/adapters/mcp/tools.go:442`。
4. **全局桥接削弱依赖方向。** `CapxRuntime`、`snapshotter`、`frameExtractor`、`cancelEnv` 都是包级可变状态，见 `example/internal/video/render/render_pipeline.go:44`、`example/internal/video/render/shared.go:145`、`example/internal/video/render/cancel.go:24`。它们解决了 build tag 装配问题，但引入公共耦合、测试隔离和多实例语义问题。
5. **注释与实际持续漂移。** HTTP 注释仍写 11/14 条路由而实际为 16 条；`doc.go` 依赖声明不完全成立；RenderParams 的 FPS 错误文案漏掉已支持的 18/20，见 `example/internal/video/app/service.go:148`。这不是单纯文字问题，而是增加架构理解成本。

**结论：Go 代码具有良好工程防御，但并非所有边界都如文档描述的那样干净。应逐步收敛，不宜一次性大拆重写。**

---

## 4. 能力重叠：哪些是合理的，哪些正在造成分裂

### 4.1 重叠清单

| 能力 | 第一条实现 | 第二条/更多实现 | 审计判断 |
|---|---|---|---|
| 视频描述 | Go IR schema 1 | Node Intent / Node Artifact、Video Intent / Video Artifact | **必要但需明确主从；当前没有统一作者层** |
| 布局 | Go template 的 cover/listicle/... 绝对布局 | tovideo flow/overlay/free + LayoutResolver | **重复且语义不同，无法互相替代** |
| 风格 | Go 内置 Theme，生成时写入颜色和字号 | tovideo StyleRef + StyleExpander + tokens | **重复，换肤模型不统一** |
| 动效 | Go ElementAnimation、Effect、命名 Motion recipe | tovideo MotionPreset/Track、Free Scene loop | **部分重复，配方来源在生成后丢失** |
| 时间线 | Go 普通元素窗口、AtFrame/AtBeat、BeatGrid | Node temporal DAG、Video Composer global timeline | **目的相同但窗口/事件规则不同** |
| 字幕 | Go Words → SRT | Video Composer captions | **重复，Go 不消费后者** |
| 音频 | Go voice/BGM + MuxAV | Video Composer audio plan/ducking | **重复，能力不互通** |
| 宿主 | Go capx + Node Consumer | SVG/resvg、WAAPI、HyperFrames | **主要是合理验证/多宿主，不应强行合并** |
| MCP | Go video_* 项目与渲染工具 | tovideo compile/freeze/measure、authoring review | **职责可分开，但缺少统一组件工作流** |
| 模板/组件目录 | Go `video_list_templates` | tovideo `describe_capabilities` + Catalog v2 | **两个目录，没有统一组件选择体验** |
| 视觉评审 | Go snapshot/preview/render_frames | authoring-review contact sheet/motion strip | **重复入口但未整合， coarse review 未进入 Go 闭环** |

### 4.2 最危险的不是重复代码，而是“同一概念多种真相”

以下概念当前存在多套含义：

- **组件**：Go template 卡片、Go `type=node`、tovideo NodeDefinition、Video Composer scene 并不是同一个抽象。
- **风格**：Go Theme 是生成参数，tovideo Style 是求解输入，NodePackage 又不携带可直接切换的 StyleRef。
- **动效**：Go 命名 Motion 在 compose 时展开为动画原子；tovideo preset 在编译时生成 tracks；之后都很难“只换 recipe 不改内容”。
- **节拍**：Go BeatGrid 是项目唯一网格，Node 内部时间线独立，Video Composer 又有全局场景窗口；跨层事件没有统一映射。
- **组件变体**：Catalog v2 声明 tones/densities/orientations，但 Artifact 不包含该元数据，Go 也没有变体解析规则。

因此，单纯删除“重复实现”并不能解决问题。正确顺序应是：**先确定作者层、渲染层和组件实例契约，再决定哪些实现可以合并。**

### 4.3 不建议强行合并的部分

- 不建议把 SVG/resvg、WAAPI 和 capx 合并成一个“万能渲染器”。它们用于发现不同宿主语义差异，是有价值的验证矩阵。
- 不建议让 Go 直接运行 tovideo Pack 代码。当前通过 Artifact 解耦是安全和可部署性的关键。
- 不建议把 `VideoArtifact` 和 Go IR 粗暴统一为一个 JSON。前者适合场景级离线编排，后者包含产品治理和可编辑画布，强行合并会扩大破坏面。
- 不建议把 `free-scene` 的自由 SVG 重新还原成语义元素。它的价值正是承载声明式词表难以表达的画面，但应把它定位为“静态视觉资产 + 可动节点”，而不是可换肤的源码。

---

## 5. 核心判断：当前“IR 调用组件”究竟是什么

### 5.1 当前已经成立的路径

当前可以可靠完成：

```text
Agent / 组件作者写 Node Intent 或自由 SVG
        ↓
tovideo 在指定 viewport / FPS / style / provider / seed 下编译
        ↓
得到不可变 NodePackage（Manifest + ArtifactBundle + 双哈希）
        ↓
Go 严格校验并嵌入 IR，指定 x/y + atFrame/atBeat
        ↓
Node Consumer 在节点窗口内逐帧重放
        ↓
与 Go 原生元素、BeatGrid、voice/BGM 一起渲染 MP4
```

这条路径已经具备：

- 组件内部确定性时间线和动效。
- 组件原生 viewport、帧数、FPS 和半开宿主窗口。
- 递归子组件和父子 opacity。
- 资产/字体绑定及内容哈希。
- 节点与原生文字/形状/图片同屏。
- 节点按 `atFrame` 或 `atBeat` 进入。
- 预览、渲染、取消和成品交付。

**所以，“Agent 写确定视频段，IR 按拍调用”这个窄命题是成立的。**

### 5.2 但组件语义在边界上大量丢失

| tovideo 组件能力 | 当前证据 | 进入 Go NodeRef 后的结果 |
|---|---|---|
| Definition name/version | `NodeDefinition.name/version` | 不作为实例调用身份保存；NodeRef 只有包 key/hash |
| 公共 inputs schema | `NodeDefinition.inputs`，例如 title/question/tone | inputs 已烘进 Artifact，IR 不能传参或局部改参 |
| slots | v6 `NodeInstanceIntent.slots` | Go 没有 slot 选择和绑定概念 |
| variants | Catalog v2 `component.variants` | 元数据不进入 Artifact，更没有 Go 变体选择器 |
| public events | `boundary.events`，包含 enter/complete/step/reveal 等 | Manifest 虽携带 events，但 DescriptorFromManifest 不返回它们，BeatMoment 也无 node event 引用 |
| public anchors | `boundary.anchors` | Go 校验它们，但不用于原生 IR 布局或关系编排 |
| StyleRef | 编译 Context 中的 name/version | NodeRef 不保存，不能在 IR 中切换 |
| Layout | Node Intent/Definition 在编译期求解 | 已变成绝对 frame，Go 不再重排，这是正确的；但也意味着换布局必须重编译 |
| MotionPreset | 编译期变成 tracks | 已变成关键帧，IR 不能仅替换 recipe |
| 源 Node Intent/Context | 编译输入 | 不在上传契约中；Go 无法据此重新编译 |

关键证据：

- `NodeDefinition` 的 inputs、component metadata 和 boundary 很完整：`tovideo/node-compiler/src/scene/definitions.ts:52`。
- Catalog v2 明确说 component metadata 是 **definition metadata, not an Artifact field**：`tovideo/node-compiler/src/contract/component.ts:1`。
- Go 的 `NodeRef` 没有 definition/inputs/style/events：`example/internal/video/app/node_ir.go:13`。
- `DescriptorFromManifest` 只返回 key/hash/frameCount/FPS/viewport：`example/internal/video/app/node_package.go:161`。
- Go 对 events 的使用主要停留在 manifest/artifact 一致性校验：`example/internal/video/app/node_package.go:353`。

### 5.3 必须区分三种“组件”

当前讨论最容易混淆的是以下三件事：

1. **ComponentDefinition（组件定义）**：名字、版本、输入 schema、slots、variants、layout/style/motion 生成规则、公开 anchors/events。
2. **ComponentSource（可重编译源码）**：Definition ref + 实际 inputs + NodeContext + pack set + asset/measurement snapshots + style/seed。
3. **ComponentArtifact（可重放产物）**：编译后的 Bundle + Manifest + 双哈希，供宿主确定性消费。

当前 NodePackage 主要是第 3 类。它**不是完整的前两类源码包**。这带来几个直接后果：

- IR 可以引用产物，却不能像函数一样调用 `definition(inputs, style)`。
- 同一个组件改一句标题、换一个 tone、改一个 slot，都需要回到源 Intent 重新编译；如果源数据没另存，就无法可靠重建。
- 换 viewport 不是拉伸，而应在新的尺寸上重新编译；当前 Go 只接受原生 viewport，进一步说明需要“变体源码目录”。
- 组件库不能只存 bundle；还要存 definition/source、预览、能力、版本和变体索引。

**审计结论：现有桥接适合作为 Render ABI，不适合直接承担完整的 Component Authoring API。**

### 5.4 组件替换和迭代工作流不完整

`EmbedNode` 只追加新元素，重复元素 ID 会拒绝，见 `example/internal/video/app/node_service.go:26`。当前没有与“编译 → 上传 → 嵌入”同等清晰的“重新编译 → 上传变体 → 替换现有组件实例”的专用用例。

虽然全量 IR 或通用 upsert 可以作为低层逃生门，但 Agent 仍需自行处理：

- 原组件实例 ID 和项目版本。
- 新旧 bundle hash 和资产/字体绑定。
- atFrame/atBeat、x/y 和其他手工修改。
- 旧包与新包的兼容性和回滚。

因此当前闭环更像“导入一次”，不是流畅的“组件源码迭代”。

---

## 6. P0/P1 正确性与节奏风险

### F-01：FPS 覆盖是输出重采样，不是时间线重定时，必须显式写成契约

**等级：P1，代码路径确认；不是已证实的节点加速缺陷。**

初看容易产生一个误判：30fps 的 90 帧节点在 60fps 下会只剩 1.5 秒。继续追踪播放器后，这个例子**不成立**：

1. NodeRef 写入时要求 `ref.FPS == ir.Meta.FPS`，见 `example/internal/video/app/node_ir.go:149`。
2. 正式 pipeline 用 `params.FPS` 作为 capx 的采样/编码 FPS，见 `example/internal/video/render/render_pipeline.go:75`。
3. capx 以 `i / spec.FPS` 定位截图时间，见 `platform/capx/renderer.go:324`。
4. 但 Projector 和 timeline-builder 仍按 `ir.Meta.FPS` 计算 player frame，`onUpdate` 使用 builder 自己的 FPS，见 `example/internal/video/app/projector.go:355`、`example/internal/video/app/timeline-builder.js:943`。

因此，30fps 的节点在 60fps 输出下，capx 会以 60Hz 采样同一 3 秒运动，播放器仍以 30fps 的语义计算节点局部帧。输出帧数增加，但节点时长不应因此减半。24/60fps 是**重采样**，不是重新编排或改变组件时间线。

真正的问题是产品契约不够显眼：

- `RenderParams` 是否只允许改变输出采样率，还是也承诺重定时？当前代码实现的是前者。
- 如果调用方期待“按新 FPS 重新生成所有动画和节拍”，当前路径不会做这件事，也不应通过简单修改 `ref.FPS` 冒充。
- 非整数采样比下会出现重复/丢帧，需明确这是否符合输出质量预期。

建议：

- 在 API/PRD 中明确：`params.fps` 只改变 capx 采样和编码帧率，IR/Node 的时间语义不变。
- 必补测试：30fps 项目 + 30fps 节点，分别输出 24/30/60fps，验证实际时长、总输出帧数、节点起止时间和关键动作，而不是误断言节点被加速。
- 如果未来需要“重定时”，应另设操作并按新 FPS 重编译/重解 SceneSpec，不要复用输出采样参数。

### F-02：渲染尺寸覆盖与 Projector 画布不一致

**等级：P0，代码路径确认，需实渲回归固化。**

事实链：

1. Projector 的 `#stage` 固定为 `ir.Meta.Width × ir.Meta.Height`，见 `example/internal/video/app/projector.go:542`。
2. timeline-builder 没有根据输出尺寸对 stage 做缩放或响应式重排版。
3. 正式 pipeline 将 `params.Width/Height` 直接交给 `capx.FrameSpec`，见 `example/internal/video/render/render_pipeline.go:86`。
4. capx 用该尺寸设置浏览器 viewport 和截图区域，见 `platform/capx/renderer.go:238`、`platform/capx/renderer.go:344`。

当覆盖尺寸与原 IR 不同时，文档逻辑画布和捕获画布不同。较小尺寸可能裁切，较大尺寸可能留下额外背景；这不是组件重新布局，也不是等比缩放。

建议：

- 近期：若尺寸覆盖与 IR 不同，拒绝或明确只支持同比例，并在 capture 前统一 scale。
- 区分两种产品语义：
  - **输出缩放**：保持原 CSS 画布，用统一 Scale 生成目标位图。
  - **重新排版**：按新 viewport 重新运行原生 layout 和 Node compile，不能只改 Chrome 视口。
- 必补测试：9:16 → 16:9、1080×1920 → 540×960、原尺寸 ×2，检查四边、字体、节点位置和总像素，而不只检查 MP4 存在。

### F-03：节点公开事件没有进入宿主节拍编排

**等级：P1，代码确认。**

tovideo 已支持 `enter/complete/step.*/reveal.*/state.*/series.*` 等公共事件，且事件是带 start/end 的窗口，见 `tovideo/node-compiler/src/contract/boundary.ts:6`。这是组件节奏接口最有价值的部分之一。

但 Go 当前：

- NodeRef 没有 events 字段。
- DescriptorFromManifest 丢弃事件。
- `BeatMoment` 只支持 `bar+beat` 或 `word`，没有 `node.event` 引用，见 `example/internal/video/app/ir.go:421`。
- 原生动画/效果无法声明“在 hero.enter.end 后 2 帧开始”。

因此组件之间只能靠开始帧和 frameCount 粗略串联，无法使用组件内部公开的语义节拍。组件作者精心发布的 `step.one`、`reveal.answer` 无法成为宿主编排语言。

**这会直接限制复杂节奏视频，而不是次要功能缺失。**

建议：

- 将组件事件提升为宿主时间线的一等引用，例如 `node:<elementID>.event:<name>.start/end`。
- 在嵌入时把 manifest events 映射为不可变事件快照，后续渲染只读取该快照。
- 允许 `BeatMoment` 增加 `nodeEvent`，并让原生动画、其他节点、字幕和音效都能引用。
- 校验事件必须属于组件声明的 public events，不能访问内部私有 id。

### F-04：节点没有宿主变换，组合运镜受限

**等级：P1，代码确认。**

`validateNodeRef` 明确禁止节点携带宿主动画，且要求原生 viewport，见 `example/internal/video/app/node_ir.go:122`。因此宿主只能指定 x/y 和开始位置，不能对已有组件统一执行：

- 整体淡入/淡出。
- 统一 scale 或镜头推进。
- 移动、旋转、groupScale。
- 与其他原生元素相同的动画原子。

`tovideo` 子实例有父级 transform，但那是 Node Artifact 内部组合，不是 Go 场景级组件实例。

这意味着“组件内部会动”可以做到，“宿主把多个组件当镜头演员统一调度”仍然困难。若需要镜头推进一个完整图解，只能提前把运镜编进 Node Artifact，再重新编译。

建议：增加受限 `HostTransform`（translate/opacity/uniform scale）而不是开放所有原生动效。均匀缩放是否允许必须由 consumer profile 明确，不能绕过 native viewport 规则造成模糊和文本重排。

### F-05：节拍模型能做单网格，不能直接做复杂音乐结构

**等级：P1，代码与样例共同确认。**

优点：Go 已有 `BeatGrid`、`BeatMoment`、`AtBeat`，可以把 BPM、命名 moment、word anchor 映射到帧，见 `example/internal/video/app/ir.go:405`。

限制：

- 每个 IR 只有一个 BeatGrid。
- 公式中每小节固定 `bar*4`，即固定四拍结构，见 `example/internal/video/app/ir.go:448`。
- 没有音频 beat detection、tempo map 或自动 phase 分析；BPM/phase/moments 需要作者或外部工具提供。
- 多 BPM medley 的现有做法是**每个 BPM 一个独立 IR/MP4，再由 ffmpeg 拼接**，而不是同一条项目时间线，见 `example/internal/video/testdata/music_visual_medley_capx_test.go:5`。
- Free Scene loop 要求整拍整数帧和整拍时长；某些 BPM 与 FPS 组合会被拒绝，防止漂移是正确的，但还缺少自动量化建议/选择。

**结论：固定 BPM、固定拍号的节奏短片可行；变速、变拍、自动跟歌尚未形成通用产品能力。**

### F-06：时间语义多轨并存，组合者认知负担高

**等级：P1，代码确认。**

当前至少存在：

- Go 普通元素 `[StartFrame+1, EndFrame]` 闭区间。
- Go Node `[S,S+N)` 半开窗口。
- Node 子实例 frameOffset 和结束后 hold last frame。
- Video Composer 的全局场景窗口与 transition overlap。
- scriptgen 的卡片窗口、交叉淡化和首末卡特殊规则。
- 秒到帧的 ceil、BeatFrame 的 round 等多种量化。

这些规则各有测试和存在理由，不能简单统一成一个窗口写法。但它们要求组件作者理解很多边界。每次引入新事件映射或 FPS 变化，都可能产生一帧或节奏漂移。

建议：建立一份机器可测的 **TimeContract**，包含 host frame、component local frame、seconds、beat frame、child frameOffset 和 render override 的映射，并为每种组合提供 canonical vectors，而不是只在注释里解释。

---

## 7. 元素、布局、风格、动效的分离程度

### 7.1 tovideo：分离较好，但不是“风格只是一层皮”

tovideo 在契约上确实有较好的职责划分：

- Element/Definition 负责内容和结构。
- LayoutResolver 负责 frame/flow/overlay/free。
- StyleExpander 负责颜色、字体、排版、间距、空间策略、动效节奏和能力。
- MotionPreset 负责按已解析窗口生成 tracks。
- ArtifactBuilder 只组装最终结果。

但 `ExpandedStyle` 明确包含 `tokens`、`spatial`、`motion`、`effects` 和 `degradations`，见 `tovideo/node-compiler/src/contract/style.ts:164`。也就是说：

**Style 是求解输入，不是渲染后可随意替换的 CSS 皮肤。**

这是合理的，因为：

- 字号、字体、行高改变会改变测量和换行。
- spacing/sizeScale 改变会改变 frame。
- obstacle padding 改变会影响关系路径。
- motion policy 改变会影响时间线。
- rough/line-boil 改变会声明不同宿主能力。

此外，具体组件仍可能在 template 里写死 `layout.mode:'free'`、frame 比例、motion preset 和 timeline 长度。例如 `heroTitleDefinition` 使用固定 90 帧和显式 motion，见 `tovideo/explainer-pack/src/narrative.ts:79`。Style 可以改变视觉 token，但不会自动把 pop-in 变成 slide-in，也不会把三秒组件变成六秒。

**结论：tovideo 是“编译阶段正交”，不是“所有维度在运行时可独立热切换”。**

### 7.2 Go 原生：生成时分离，生成后扁平化

Go 的生成阶段已经有分工：

- `template.Apply` 产生元素。
- `Theme` 提供颜色和字号。
- `effects.Registry` 展开命名动效。
- `scriptgen.computeWindows` 计算卡片窗口。

问题在于生成结果只保留扁平 IR：

- Theme 颜色被写入 Element.Color/Gradient 和 Effect.Params，见 `example/internal/video/app/scriptgen/compose.go:121`。
- 命名 Motion 被展开为 `ElementAnimation` 并 append 到元素，见 `example/internal/video/app/scriptgen/compose.go:97`。
- 模板把 x/y/w/h、StartFrame/EndFrame 全部写死到 Element，见 `example/internal/video/app/template/layout.go:33`。
- `Element.Animations` 内嵌在元素里，见 `example/internal/video/app/ir.go:328`。

所以：

- 换主题 = 用完整剧本重新 Compose。
- 换动效 = 重新 Compose。
- 换布局 = 重新 Compose 或手工改很多元素。
- 重新 Compose 又可能覆盖合成后的手工精细修改。

**当前 Theme/Motion 是“生成配方”，不是可独立替换的实例引用。**

### 7.3 Go Element 同时混合多种关注点

`Element` 同时携带：

- 内容：src/text。
- 几何：x/y/w/h/z。
- 时间窗口：startFrame/endFrame。
- 视觉样式：color/font/gradient/shadow/blend。
- 节点引用：NodeRef。
- 动画：Animations。

将动画内嵌在元素里并非天然错误，它能简化局部级联。但它不是“元素、布局、风格、动效可独立替换”的证据。尤其 `Effect` 又是另一套按词/帧/节拍触发的模型，与 ElementAnimation 和命名 Motion 并存，概念需要进一步收敛。

### 7.4 四维正交性结论

| 维度 | tovideo 当前 | Go 当前 | 跨系统是否统一 |
|---|---|---|---|
| 元素/内容 | Definition + inputs + primitives | Element + src/text/node | 不统一，Go NodeRef 不含 inputs |
| 布局 | LayoutResolver + allocated viewport + solver | 模板生成绝对 x/y/w/h；普通 IR 无 layout tree | 不统一，Go 无响应式组件布局 |
| 风格 | StyleRef + tokens + spatial/motion policy | Theme 在 compose 时烘成具体字段 | 不统一，缺少共享 StyleProfile |
| 动效 | MotionPreset + temporal DAG + tracks | Effect/ElementAnimation/命名 recipe + GSAP | 不统一，事件不能跨节点消费 |

---

## 8. 能否轻松切换风格

### 8.1 当前原生模板：只能“重新生成”，不能安全“换肤”

如果用户已经完成了手动精修，再选择新 Theme 重新 Compose，系统会把整份 IR 替换为新合成结果。`ComposeProject` 的主路径就是 composer 生成完整 IR 后 `*ir = composed`，见 `example/internal/video/app/compose.go:227`。

虽然 Audio 会保留，但没有通用的“手工元素修改合并策略”。因此：

- 没精修时，重新 Compose 换主题是可接受的。
- 有精修时，重新 Compose 可能丢失工作。
- 当前没有 `SetTheme(themeRef)` 这样的独立产品操作。

### 8.2 当前 Node：必须重新编译，不能直接改包内颜色

Node Artifact 保存的是解析后的颜色、坐标、文本行、字体和 tracks。NodeRef 只保存 hash 和包引用，因此：

- 不能直接修改 `node.style`，没有该字段。
- 不能通过换 CSS theme 改变包内 token。
- 正确做法是保留 Node Intent/Context，使用另一个 StyleRef/AlgorithmSet 重新编译，再把新 bundle 作为变体替换。
- 改变字号/排版/spacing 时必须重测和重排，不能假装只换颜色。

**重新编译不是缺陷，而是正确的确定性机制；缺陷是缺少源码保留和变体管理。**

### 8.3 Catalog v2 variants 不等于已经有换肤开关

Catalog v2 已声明 tones/densities/orientations/states，且 knowledge-pilot 的 tone 确实进入 inputs，见 `tovideo/explainer-pack/src/knowledge-pilot.ts:83`。这是良好基础。

但需要区分：

- **声明变体**：Catalog 告诉 Agent 某组件有哪些语义选项。
- **解析变体**：把 tone/density/orientation 映射为 inputs/style/viewport/algorithm set。
- **编译变体**：生成不同 hash 的 Artifact。
- **选择变体**：IR 保存当前选择并可替换。

当前后三步没有统一的跨系统协议。某些模板输入有 tone，但不能据此推断所有 density/orientation 都已自动可用。每一个公开 variant 都需要组件级验收，而不是“目录里出现名字就算支持”。

### 8.4 推荐的 StyleProfile 分层

换肤不能只有一个 `theme` 字符串。建议拆成：

| 层 | 内容 | 切换成本 |
|---|---|---|
| Visual Tokens | 颜色、背景、描边、阴影、部分混合模式 | 原生元素可仅重投影；Node 仍需新 Artifact 以维护不可变性 |
| Typography Tokens | 字体、字号、行高、字重、letterSpacing | 必须重测/重排；Node 必须重编译 |
| Layout Tokens | 安全区、间距、尺寸档、网格、容器策略 | 必须重解布局 |
| Motion Tokens | easing、时长、stagger、pace、loop 规则 | 必须重解时间线和 tracks |
| Capability Profile | 允许的宿主能力、降级策略 | 必须重新校验所有变体 |

**可接受的工程事实：一键切换风格的用户操作可以简单，但底层实现不应假装所有风格切换都免费。**

---

## 9. 扩展元素和布局的成本

### 9.1 tovideo：扩展路径合理，但宿主能力必须同步

新增组件或布局通常可以：

1. 新建 Pack Definition/Algorithm。
2. 声明 manifest.provides 和 requiredProtocol。
3. 按顺序注册进 definitions/algorithms/shapes。
4. 通过 Catalog 暴露给 Agent。
5. 编译 Artifact 并由宿主按 requirements 校验。

这是比 Go 更成熟的扩展模型。但它不意味着“写一个 Pack 就所有宿主自动支持”：

- 新 primitive/capability 需要宿主实现。
- Go 只接受 `reference-svg-v9@1` 子集。
- video-frame-sampling/video-playback 在 Go 中直接拒绝。
- line-boil 只能静态降级。
- 新 events/anchors 如果希望参与 Go 节奏编排，还要补宿主映射。

### 9.2 Go：新增原生元素/布局是多点修改，不是轻插件

新增 Go 原生元素或布局通常需要同时修改：

- IR 类型、字段、封闭词表和 Validate。
- scriptgen/template 的角色与 catalog。
- Projector 的 elementMap/资源处理。
- timeline-builder 的 DOM 创建与动画。
- 安全/CSP/样式规则。
- MCP 输入输出、前端类型和页面。
- golden、canonical vectors、预览和 capx 实渲。

`template.Apply` 本身也是按 role 的 switch，见 `example/internal/video/app/template/layout.go:65`。新增布局需要写 Go renderer，而不是只向目录添加一条声明。

**结论：Go 可以扩展，但不能称为“简单扩展”。** 如果希望组件作者高频扩展，应该优先在 tovideo Pack 层扩展，再编译成 Go 可消费的 Artifact，而不是持续扩大 Go 原生 IR 类型。

### 9.3 不建议为 Go 再发明一套动态脚本插件

解决扩展成本不应变成“允许 Agent 上传 JS 到 Go 宿主执行”。当前固定 builder/consumer、hash CSP 和无网络是重要安全边界。

更好的选择：

- 声明式扩展走 tovideo Pack/Definition。
- 自由视觉走 sanitize 后的 free-scene。
- Go 只增加少量、稳定、经过审查的原生能力和宿主 transform。
- 新能力用 consumer profile 和 requirements 明确支持/拒绝，不做隐式执行。

---

## 10. 其他代码与运行问题

### F-07：组件更新没有源码与版本的合并策略

**等级：P1。**

重新 Compose、重新编译 Node 和手工编辑 IR 都可能发生，但当前没有统一的“作者源”合并规则。需要明确选择：

- **Source 为真值**：SceneSpec/Node Intent 是作者真值，IR 是派生只读结果；所有编辑都作用于 Source。
- **IR 为真值**：Source 只是生成历史，后续不可安全重建；换肤只能重新生成并放弃部分手工修改。

当前实际更接近第二种，但产品叙述容易让人以为第一种已经存在。建议明确并版本化 `sourceHash/sourceVersion/irVersion/packageHash` 的 lineage，避免换肤时静默丢稿。

### F-08：Node Consumer 每帧全量重建，复杂组件成本线性放大

**等级：P2，代码确认。**

`renderArtifact` 每帧计算状态、遍历所有元素/实例/关系，然后 `container.innerHTML=''` 重建 SVG，见 `example/internal/video/app/node-consumer.js:271` 和 `example/internal/video/app/node-consumer.js:368`。

这带来简单、确定、易于随机 seek 的优点，但成本约为：

```text
渲染节点数 × 每节点 SVG 元素数 × 帧数
```

Projector 还会把 bundle 和资产内联到 HTML，多个大节点会增加内存和文档体积。当前没有按整份 projected HTML 或全项目节点总量给出统一的资源预算。

建议：

- 静态复杂艺术优先 free-scene 固化为图片，宿主只做动画。
- 对节点设置数量、总元素数、总 HTML 字节和总内联资产字节预算。
- 性能不足时再引入按 frame 缓存静态子树、结构复用或 diff，不要先牺牲 seek 确定性。

### F-09：组件分发包含多个手工步骤，包不是完整交付单元

**等级：P2。**

Node 上传只接收 manifest 和 bundle。资产和字体需要另行上传，并在 embed 时逐项提供 key 和 SHA。这样的验证很严格，但组件跨工作区/环境分发时，调用方要管理许多文件和绑定。

建议有逻辑上的 ComponentBundle 交付描述：

- definition/source（可选但用于重编译）。
- manifest + bundle。
- 资产和字体的内容寻址清单。
- 变体与 viewport/FPS 索引。
- consumerProfile/capabilities。
- 预览和验证结果。

不必立刻改成zip格式，但目录和导入工具应把多步骤收敛为一次校验和一次引用。

### F-10：Go 的视觉评审与 tovideo authoring-review 没有产品级整合

**等级：P1。**

Go 有 `inspect/snapshot/preview_frames/render_frames`，tovideo 有 coarse `review_intent` 和 contact sheet/motion strip。后者当前没有进入 Go 的产品闭环，搜索结果没有发现 example 接线。

因此 Agent 可以在 Go 中看到图像，但缺少统一的：

- 组件选择前预览。
- 组件变体对比。
- 多场景 contact sheet。
- 一致的结构/安全区/节奏粗评审。
- 渲染前后的评审报告 lineage。

好视频需要“看”和“改”的循环，而不是仅提供截图工具就结束。

### F-11：Studio 与 MCP 的能力面不一致

**等级：P2。**

Go MCP 工具远多于浏览器可直接使用的精细编辑能力。前端 `VideoElement` 类型仍主要是 image/text/shape，API 没有 Node 上传封装，搜索结果未发现 `/api/video/nodes` 或 `type:'node'` 的前端消费。

因此“浏览器和 Agent 共享同一项目”是正确的，但“人类与 Agent 拥有相同组件编辑体验”并不成立。当前更像：

- 人类：项目、剧本、模板、预览和渲染控制台。
- Agent：主要精细编辑和语义组件作者。
- IR：二者的交换与协同契约。

PRD 后续应明确渠道差异，避免让人误以为 Studio 已是完整可视化组件编辑器。

### F-12：文档对“组件化成熟度”的验收覆盖不足

**等级：P1。**

C4 对技术边界描述较准确，PRD 也已列出许多验收场景，但以下关键用例尚未形成明确验收：

- 含 Node 项目的 FPS 和尺寸覆盖。
- 同一 ComponentDefinition 的不同 props/variants。
- 组件替换、升级和回滚。
- Node public events 驱动原生动画/其他节点。
- 组件在 16:9、9:16、1:1 下的重编译与布局。
- 换肤后手工精修是否保留。
- 每个公开 variant 的真实视觉结果。
- 组件级审美标准、内容适配和视觉质量门槛。

因此，文档可以证明“工程闭环”，还不能证明“完整组件化创作闭环”。

---

## 11. 这种方式真的能做好视频吗

### 11.1 能，但首先要限定“做好哪类视频”

现有代码和样例已经证明，这套系统不仅能画简单卡片，还能：

- 用自由 SVG 构造角色、光束、电脑、手绘元素和完整场景。
- 把多个独立节点放在同一舞台，按拍进入、循环和退出。
- 用普通 IR 元素完成取景框收拢、印章、标题、计数器、光效等动作。
- 形成 30 秒、150 BPM、900 帧的四幕作品，见 `tovideo/examples/film-01/src/storyboard.md:1`。
- 处理不同 BPM 的独立片段并拼接成 medley。
- 对具体帧的位置、可见性、位移、颜色和节奏做自动断言，例如 `example/internal/video/testdata/film01_act4_check_test.go:182`。

抽样帧也显示出一个重要事实：**自由场景可以突破统一卡片模板，产生有个性的视觉内容。** 但不同 fixture 的视觉成熟度差异明显，有的接近完整作品，有的仍主要是技术验证场景。不能仅凭“成功编码 MP4”就给出统一商业审美评级。

### 11.2 适配度评估

| 视频类型 | 当前适配度 | 原因 |
|---|---|---|
| 剧本驱动的知识卡片/清单短片 | **较高** | 模板、主题、词表、分卡、字幕、预览都已具备 |
| 数据图解、流程图、产品解说 | **较高但依赖组件库** | tovideo Pack 和 Node 黑盒组合适合，需更多高质量组件与事件编排 |
| 音乐可视化、固定 BPM 节奏短片 | **可行** | BeatGrid、beat-locked loop、帧级验证已经成立 |
| 手绘角色、品牌小故事 | **可行但依赖素材和精修** | free-scene 允许个性视觉，宿主负责组合与节奏 |
| 同一内容多风格/多比例发布 | **当前不完整** | 缺少统一 StyleProfile、变体目录和安全换肤流程 |
| 变速歌曲、复杂音乐结构 | **有限** | 当前一个 IR 一个 BeatGrid，无 tempo map/自动音频分析 |
| 真人 footage、多视频轨剪辑 | **不适合当前 Go profile** | Go Node 不支持视频播放/采样，原生 Element 也不是通用视频轨 |
| 专业非线性编辑、复杂调色/混音 | **不适合** | 当前目标是确定性运动图形，不是专业 NLE |
| 任意长片、超大节点树和大量高帧率场景 | **需谨慎** | 浏览器逐帧与 Node 全量重绘成本明显 |

### 11.3 好视频不是由“确定性”自动产生的

确定性解决的是：同一输入可以重放、可以定位问题、可以可靠回归。它不直接解决：

- 标题是否好看。
- 画面是否有主次。
- 字体是否适合品牌。
- 动效是否克制。
- 节拍是否有呼吸感。
- 内容是否准确、有吸引力。
- 组件是否有足够的设计多样性。

`film-01` 的分镜本身就记录了从设想到实片的调整：某些动作被删除，某些角色改为轮流做主角，最后高潮从拍 72 调到拍 73，标题也被缩短，见 `tovideo/examples/film-01/src/storyboard.md:55`、`:92`、`:114`。这恰好说明：

**好片来自“语义设计 + 视觉反馈 + 反复修改”，不是一次编译成功。**

### 11.4 Agent 能否帮助做出好视频

Agent 最适合承担：

- 把创意拆解成叙事段落和镜头目标。
- 选择/组合组件并填写语义 inputs。
- 根据素材决定布局、强调、对比和节奏。
- 生成自由 SVG 以补足组件库的视觉空白。
- 观察 contact sheet、单帧、运动条和成品帧，解释问题并修改语义计划。
- 在不同风格/比例下生成和比较变体。

Agent 不应主要承担：

- 手工计算大量绝对坐标。
- 逐帧编写成百上千个动画原子。
- 自己实现浏览器/字体/编码差异。
- 绕过能力矩阵追求“更丰富”的不可渲染效果。
- 仅凭 schema 合法就宣布视觉成功。

**Agent 的智力应花在创意和判断上，确定性系统应花在求解和验证上。**

### 11.5 要稳定做出好片，需要四根支柱

| 支柱 | 当前状态 | 评价 |
|---|---|---|
| 组件库 | 有 Pack、模板、free-scene 和样例 | 有基础，但目录、源码、变体和实例语义未统一 |
| 风格系统 | Go Theme + tovideo Style + Catalog variants | 各自存在，缺少共享 StyleProfile 与安全切换 |
| 节奏编排 | BeatGrid、词锚、Node windows、Video Composer | 固定 BPM 可行，跨组件事件和复杂音乐结构不足 |
| 视觉评审 | Inspect、snapshot、preview/render frames、authoring review | 工具不少，尚未形成统一的组件级评审与升级流程 |

**只增强第一根或第三根，并不能自动做出好视频；第二根和第四根同样决定上限。**

---

## 12. 推荐的目标模型：保留渲染 ABI，补齐作者层

### 12.1 不建议推翻的两层

**保留 tovideo 的编译与 Artifact 层。** 它已经很好地解决语义校验、布局/时间求解、确定性、版本和宿主隔离。

**保留 Go 的 IR 与渲染治理。** 它已经解决项目、权限、配额、审计、异步渲染、存储和交付。

需要增加的是它们之上的 **Authoring Layer（作者层）**：

```mermaid
flowchart TB
    Agent["Agent：创意、内容、组合、判断"]
    Scene["SceneSpec：场景语义与节拍编排"]
    Catalog["Component Catalog + Component Source"]
    Variants["Variant Compiler<br/>tovideo compile + Go native lowering"]
    IR["Go IR：稳定渲染目标"]
    Packages["NodePackage：不可变渲染产物"]
    Projector["Projector + Node Consumer"]
    Render["capx + ffmpeg + River"]
    Review["Inspect / contact sheet / motion strip / render frames"]

    Agent --> Scene
    Scene --> Catalog
    Scene --> Variants
    Catalog --> Variants
    Variants --> IR
    Variants --> Packages
    IR --> Projector
    Packages --> Projector
    Projector --> Render
    Render --> Review
    Review --> Agent
```

这里最关键的原则是：

**IR 是渲染目标，不应继续膨胀成所有创作行为的唯一作者语言。**

### 12.2 建议的五个核心对象

| 对象 | 必备语义 | 当前缺口 |
|---|---|---|
| `ComponentDefinition` | name/version、inputs、slots、variants、boundary、capabilities、example | tovideo 已有大部分；Go 原生模板尚需映射 |
| `ComponentSource` | definitionRef、实际 inputs、NodeContext、pack set、styleRef、asset/font refs、sourceHash | 当前上传流程不保留，无法可靠重编译 |
| `ComponentVariant` | sourceHash + StyleProfile + viewport + FPS + consumerProfile → packageRef/artifactHash | 当前没有变体索引和生命周期管理 |
| `ComponentInstance` | instanceID、variantRef、x/y/slot、atFrame/atBeat、受限 HostTransform | 当前 NodeRef 只有其中一部分 |
| `SceneSpec` | canvas/FPS、elements、layout、styleProfile、motion refs、beats、audio、event bindings | 当前没有独立作者层，全部压进 IR |

这些对象不要求一次性全部塞入 IR v1。更稳妥的方式是：

- 用 sidecar Source/SceneSpec 保存作者信息。
- NodeRef 暂时只增加 `sourceRef/variantRef` 等可选引用。
- 旧 NodeRef 继续有效，新能力通过新作者层渐进接入。
- ArtifactBundle 和 Go IR 作为稳定渲染 ABI，避免频繁破坏。

### 12.3 作者真值必须有明确规则

建议选择：

**SceneSpec/ComponentSource 是生成和换肤的作者真值，IR 是派生结果。**

具体规则：

1. 普通内容、布局、风格、动效和节拍修改都先修改 SceneSpec。
2. 重新编译时，按语义操作保留手工修改，而不是从旧 IR 盲目覆盖。
3. 如果允许直接编辑 raw IR：
   - 将这次修改记录为结构化 patch；或
   - 明确标记 Source 已过期，禁止无审查地一键重编译覆盖。
4. 每次派生记录 `sourceHash/sourceVersion/irVersion/variantHashes`，支持回滚和解释“这一帧由什么生成”。

如果团队暂时不准备建立 Source 真值，至少要把“重新 Compose 会覆盖什么”写成产品规则，不能宣传为无损换肤。

### 12.4 四维分离的推荐表达

作者层可以把一个逻辑元素拆成四份引用，再在编译期合成：

```text
ContentSpec   —— 文本、图片、数据、组件 inputs、语义 role
PlacementSpec —— slot、约束、相对顺序、对齐、安全区、viewport
StyleRef      —— 颜色/字体/间距/纹理等风格配置
MotionRef     —— 何时出现、持续多久、easing、节拍和事件依赖
```

编译后仍然可以生成当前 Go `Element`。这样不必为了“架构纯洁”立即废除现有 Element，而是把分离放在 **可编辑、可替换的作者契约** 上。

---

## 13. 如何让 Agent 在束缚下最大化发挥智力

### 13.1 采用“宽语义、窄执行”的规则

| 层级 | 允许 Agent 做什么 | 不应允许什么 |
|---|---|---|
| 内容 | 写剧本、标题、数据、叙事结构、品牌语义 | 通过注入脚本或外部 URL 执行逻辑 |
| 组件 | 选择 definition、填 inputs、组合 slots、定义语义关系 | 未注册 definition、未声明私有内部 id 调用 |
| 布局 | 选择 flow/overlay/free、相对尺寸、对齐、比例、viewport | 默认情况下手算大量像素；free 只能作为受限逃生门 |
| 风格 | 选择 StyleProfile、tone、density、motion mood、品牌 token | 任意 CSS、未声明字体、低对比配色、无降级说明的能力 |
| 动效 | 选择 preset、窗口、beat/moment、事件依赖、seed | 非确定时间源、运行时随机、不可重放回调 |
| 自由视觉 | 用 free-scene 画新的角色和场景 | 原始脚本、外部引用、未 sanitize SVG |
| 扩展 | 新 Pack/Declaration 经审核后注册 | 生产环境直接执行 Agent 上传的任意代码 |

### 13.2 Agent 的工作循环应是“改计划”，不是“补像素”

推荐：

```text
创意目标
  → Agent 生成 SceneSpec / Node Intent
  → 编译与确定性诊断
  → contact sheet / motion strip / snapshot
  → Agent 解释视觉问题
  → 修改内容、组件、布局、风格或节奏
  → 重新编译并比较变体
  → 人工或规则门槛通过
  → 渲染与成品验帧
```

当前 Go 已支持很多“看”的能力，下一步是让 Agent 的修改尽量发生在语义层，而不是在 snapshot 后手工调整几十个 x/y/w/h。

### 13.3 用两条创作通道保留真正的灵活性

**通道 A：声明式组件。** 用于稳定、复用、可换肤、可验证的内容。NodeDefinition、Pack 和 slots 是主战场。

**通道 B：自由场景。** 用于独特角色、插画、品牌场景和声明式词表暂时表达不了的画面。free-scene 先 sanitize 再冻结，既保留创造力，又不开放脚本执行。

最好的组件体系不是强迫所有内容都变成同一个卡片，而是让：

- 可复用结构走组件。
- 独特视觉走 free-scene。
- 全局运镜和节奏走宿主。
- 需要长期维护的自由视觉再逐步沉淀成新的 Definition。

### 13.4 受信 Pack 是高级扩展的出口

真正复杂的新组件可能需要代码，而不仅是 JSON。应允许“组件作者/Agent 提议新 Pack → 代码评审 → 构建与契约测试 → 注册发布”的受信开发流程，而不是为了即时灵活取消这一边界。

这样既能让 Agent 参与新组件创造，也能避免生产宿主执行任意代码。

---

## 14. 一套可落地的视频组件库方案

### 14.1 不要先追求数量，先建立少量精品组件

建议首批只打磨 15–30 个组件：

| 类别 | 示例 |
|---|---|
| 叙事 | hero、section、quote、claim-evidence、endcard |
| 列表/卡片 | listicle、feature、comparison、concept-card |
| 数据 | bar-chart、sparkline、counter、progress |
| 图解 | flow-node、protocol-node、loop-back、callout |
| 媒体 | image feature、product frame、character/free-scene |
| 节奏 | bounce/pulse/flash loop、beat indicator、equalizer |
| 装饰 | underline、badge、stamp、spotlight、background |

每个组件必须带一套“组件身份证”：

- definition/version、inputs/defaults、slots。
- variants 及其真实解析方式。
- viewport/FPS/consumer capabilities。
- public events/anchors。
- source 和至少一个编译变体。
- 预览、contact sheet、motion strip。
- 正常/长文本/空输入/极端输入样例。
- 宿主支持/降级/拒绝矩阵。
- 性能预算和升级/弃用策略。

### 14.2 统一目录，而不是统一所有实现

当前 `video_list_templates` 和 `describe_capabilities` 可以在逻辑上统一为 `ComponentCatalogEntry`：

```text
id / version / kind(native|node|free-scene)
inputsSchema / slots / variants / constraints
supportedViewports / supportedFPS / requiredCapabilities
sourceRef / availableVariantRefs / previewRef
```

不要求 Go 原生模板立即改写成 tovideo Pack。可以先提供适配器，把六类 Go 模板暴露为 native source components；长期再决定是否共用更多定义。

### 14.3 组件变体是缓存和发布单位

建议把变体身份定义为：

```text
VariantID = hash(
  definitionRef + inputs + sourceContext +
  styleProfile + viewport + fps + consumerProfile +
  asset/measurement identities
)
```

这样可以同时获得：

- 相同输入可复现。
- 不同风格不覆盖旧产物。
- 多比例可缓存。
- 项目可回滚到旧变体。
- 组件库可以预编译常用变体，Agent 只编译个性部分。

### 14.4 风格切换的标准工作流

1. 读取 SceneSpec/ComponentSource，而不是只读扁平 IR。
2. 选择新的 StyleProfile。
3. 判断哪些 token 影响测量、布局或时间线。
4. 原生元素按需要重投影/重解；Node 按需要重新编译变体。
5. 重新校验所有 capabilities、字体、资产和降级。
6. 产生新项目版本和新 variant hashes，旧产物不原地篡改。
7. 对比预览，确认后提交。
8. 保留手工语义编辑；若 raw IR 已改，按第 12.3 节的过期/patch 规则处理。

---

## 15. 分阶段改造建议

### 阶段 0：先修正确性，不做大重写

目标：让现有窄路径可信。

- 处理 F-01：把 FPS 覆盖明确为输出重采样并补齐时长/关键动作回归；只有真正的重定时需求才走重新编译。
- 处理 F-02：明确输出缩放与重排版，修复尺寸覆盖。
- 为 Node + 非默认 FPS/尺寸建立实渲回归。
- 把“NodePackage 是不可变动画资产，不是组件源码”写清到 C4/PRD。
- 把当前支持/降级/拒绝矩阵整理成 Agent 可发现的能力说明。

**完成判据：** FPS 重采样不再被误读为节点重定时，尺寸覆盖不再造成未经声明的画布裁切/留白。

### 阶段 1：做一个组件 Vertical Slice，而不是先建大平台

建议选 `hero-title@3` 或 `question-hook@2`，只实现一条完整路径：

- 两个不同 inputs。
- 两个 StyleProfile。
- 两个 viewport/aspect。
- 一个公开 enter/complete 事件。
- 一个原生标题或角色由该事件触发。
- 一个受限 HostTransform。
- 一次组件替换/回滚。

为此需要最小实现：

- ComponentSource sidecar。
- variantRef 与组件替换用例。
- manifest events → 宿主 BeatMoment/事件绑定。
- NodeRef 的受限 HostTransform。
- 新旧 IR/NodeRef 的兼容与 canonical vectors。

**完成判据：** 同一组件源码能生成两种风格/比例，IR 能按公开事件编排，换肤不丢失手工语义修改。

### 阶段 2：形成 StyleProfile 与作者真值

- 把 Go Theme、tovideo StyleRef、Catalog variants 映射为统一的 StyleProfile。
- 分离 visual/typography/layout/motion/capability 五类 token。
- 明确 SceneSpec 与 raw IR patch 的主从和过期规则。
- 把“重新 Compose”升级为可解释的语义重编译，而非无条件覆盖。
- 为每个公开 variant 建立真实预览和验收。

### 阶段 3：统一组件目录与评审闭环

- 统一 Go 原生模板与 tovideo Pack 的逻辑目录。
- 把 contact sheet/motion strip 融入 Go 的 Agent 工作流。
- 增加组件替换、变体比较和项目级 contact sheet。
- 将视觉评审结果与 sourceHash/variantHash/renderID 关联。
- 优化组件分发，减少手工资产/字体绑定步骤。

### 阶段 4：再考虑复杂节奏和规模化

- 只有真实产品需要时，才引入 tempo map、多 BeatGrid、变拍和音频分析。
- 对复杂组件做静态子树复用、节点预算和性能优化。
- 在语义稳定后，再拆 ProjectService、去全局桥接、补多实例渲染。
- 如果未来需要 footage，单独设计视频轨和 `video-playback` profile，不要把视频文件伪装成 image node。

---

## 16. 不建议走的路线

1. **不建议继续把 Go IR 无限扩成“万能 DSL”。** 它会更难校验、生成、预览和扩展，Agent 也会被迫处理低层细节。
2. **不建议让 Go 每帧调用 Node.js 编译。** 编译应在作者阶段和变体阶段发生，渲染只消费 Artifact。
3. **不建议让 Agent 上传任意 JS/TS 插件直接执行。** 安全和确定性会被破坏。
4. **不建议把所有内容都扁平化为 Go 原生元素。** 这会失去组件边界、版本和独立复用。
5. **不建议只增加更多模板就宣称完成组件库。** 模板数量不解决 props/events/variants/source 的缺失。
6. **不建议把 Catalog variants 当成已经实现的换肤开关。** 每个 variant 必须可编译、可预览、可验收。
7. **不建议把 raw IR 全部禁止。** 保留专家逃生门，但要有明确的源过期或 patch 规则。
8. **不建议用“ schema 合法 + 成功出片”替代视觉质量验收。** 技术正确不等于好看。

---

## 17. 改造后的验收标准

### 17.1 组件契约

- 同一 ComponentDefinition 至少在三个项目中以不同 inputs 复用，互不共享可变状态。
- ComponentSource、Variant、NodePackage、IR instance 之间可完整追踪。
- 任何组件替换都可回滚到旧 variant，旧 Artifact 不被原地修改。
- 公开 slots/variants 都有真实编译与预览，不只是目录声明。

### 17.2 布局与风格

- 同一内容在 16:9、9:16、1:1 下分别重编译，无文本溢出、非法裁切或未声明拉伸。
- 纯视觉切换不改变内容；几何/排版切换会明确触发重测和重排。
- 换肤后手工语义修改保留，raw IR 修改有明确合并或过期提示。
- 主题对比度、字体指纹和安全区继续通过既有门槛。

### 17.3 节奏

- 原生元素可以引用节点公开事件，例如 `hero.enter.end`，并精确落到目标帧。
- 节点内部循环与宿主 BeatGrid 不漂移。
- 非默认 FPS 必须保持原 IR/Node 时长并满足重采样预期；非默认尺寸要么被拒绝，要么通过统一缩放/重排版得到正确结果。
- 多 BPM 场景明确选择“分 IR 拼接”或“统一 tempo map”，不再依赖隐式行为。

### 17.4 视觉质量

建立自动检查与人工/Agent 评审两层：

**自动硬门槛：**

- 无非法溢出、未声明裁切、缺字、缺图、黑帧和无声成功。
- 对比度、字体、safe area、字幕碰撞和闪烁限制符合契约。
- 预览与正式投影同源，成品帧来自真实 MP4。
- 每个 variant 都有 golden 和宿主能力结果。

**视觉评审维度：**

- 信息主次、可读性、留白、对齐、风格一致性。
- 动效是否服务内容，是否有节奏和呼吸，而非越多越好。
- 品牌匹配、素材质量、个性与模板感。
- 首尾帧、转场、长文本和不同比例的实际效果。

**没有这些证据，只能说“能生成视频”，不能说“能稳定做好视频”。**

---

## 18. 最终判断

### 18.1 架构和代码是否干净

- `tovideo` 核心已经比较干净，有明确的契约层、组合根、Pack 边界、冻结世界、严格 Artifact 和验证。
- Go 的基础工程可靠，但 ProjectService、全局桥接、直接业务依赖和持续增长的 IR 使边界变模糊。
- 最大问题不是文件长或模块多，而是**组件定义、组件源码、组件实例、组件变体没有形成完整模型**。

### 18.2 这条思路有没有问题

**思路本身没有问题，而且很适合 Agent。** 它把 Agent 的强项（语义、组合、创意、判断）与编译器的强项（规则、布局、时间、重放）分开。

真正需要避免的是把这句话简化成：

> Agent 写 IR，IR 再调用另一个 IR，所以就是好视频。

更合理的是：

> Agent 写语义组件和场景计划；编译器生成不可变组件产物与 Go IR；IR 负责受约束的场景编排；预览和成品验帧驱动下一轮语义修改。

### 18.3 当前最准确的成熟度判断

| 层面 | 判断 |
|---|---|
| 确定性节点编译 | 强 |
| Artifact 跨语言契约 | 强 |
| Go 项目与渲染治理 | 强 |
| 固定 BPM 的组件组合出片 | 已证明可行 |
| 组件 inputs/slots/events 的作者层 | tovideo 强，Go 弱 |
| 组件实例与变体管理 | 弱 |
| 元素/布局/风格/动效独立替换 | tovideo 编译期较好，产品层未统一 |
| 无损换肤与多比例发布 | 尚未形成 |
| 组件库产品化 | 有起点，未闭环 |
| 稳定生产高质量任意视频 | 不能承诺 |

### 18.4 推荐的最终路线

**不要重写；先做一个组件的端到端证明。**

保留：

- NodeDefinition / Pack / Artifact。
- Go IR / Projector / capx / River / quota / audit。
- free-scene 和真实视觉回归。

优先补齐：

1. 尺寸正确性与 FPS 重采样契约。
2. ComponentSource 与 Variant。
3. Node public events 进入宿主节拍。
4. 受限 HostTransform 和组件替换。
5. StyleProfile 与无损换肤。
6. 统一目录和视觉评审闭环。

**如果能用同一个组件源码，在两种风格、两种比例下，通过公开事件完成一段节奏编排，并且换肤不丢稿、变体可回滚，那么这套方向就不仅是可行的，而且有机会形成一套真正有竞争力的 Agent 视频创作架构。**

---

## 19. 关键证据索引

| 主题 | 证据 |
|---|---|
| 编译器世界密封 | `tovideo/node-compiler/src/compiler/create-compiler.ts:122` |
| 编译阶段顺序 | `tovideo/node-compiler/src/compiler/node.ts:105` |
| Definition inputs/variants/boundary | `tovideo/node-compiler/src/scene/definitions.ts:52` |
| Catalog v2 组件元数据 | `tovideo/node-compiler/src/contract/component.ts:1`、`tovideo/node-compiler/src/registry/semantic-catalog.ts:56` |
| slots 与子组件样式 | `tovideo/node-compiler/src/contract/intent.ts:188` |
| 公开事件模型 | `tovideo/node-compiler/src/contract/boundary.ts:6` |
| Style 是求解输入 | `tovideo/node-compiler/src/contract/style.ts:164` |
| Go 模板扁平化生成 | `example/internal/video/app/scriptgen/compose.go:70`、`example/internal/video/app/template/layout.go:33` |
| 动效展开为 IR 原子 | `example/internal/video/app/scriptgen/compose.go:97`、`example/internal/video/app/scriptgen/motion.go:56` |
| NodeRef 实际语义 | `example/internal/video/app/node_ir.go:13` |
| Manifest 描述被裁剪 | `example/internal/video/app/node_package.go:161` |
| 节点禁止宿主动画 | `example/internal/video/app/node_ir.go:122` |
| FPS 覆盖路径 | `example/internal/video/app/service.go:103`、`example/internal/video/render/render_pipeline.go:75` |
| 尺寸覆盖路径 | `example/internal/video/app/projector.go:542`、`example/internal/video/render/render_pipeline.go:86`、`platform/capx/renderer.go:238` |
| BeatGrid 与 BeatMoment | `example/internal/video/app/ir.go:405` |
| 多 BPM 采用分 IR 拼接 | `example/internal/video/testdata/music_visual_medley_capx_test.go:5` |
| 真实四幕分镜与人工迭代 | `tovideo/examples/film-01/src/storyboard.md:29`、`:55`、`:92`、`:114` |
| Node 每帧全量重绘 | `example/internal/video/app/node-consumer.js:271`、`:368` |
| ProjectService 与业务依赖 | `example/internal/video/app/service.go:26`、`:385`、`:1380` |
| 全局渲染桥接 | `example/internal/video/render/render_pipeline.go:44`、`example/internal/video/render/shared.go:145`、`example/internal/video/render/cancel.go:24` |

以上证据支持本文的核心结论：**基础工程值得保留，组件作者层需要补齐；好视频需要持续的设计与评审，而不是仅有一个更大的 IR。**
