# 视频工作室产品需求文档（PRD）

> 产品名称：视频工作室（Video Studio）
>
> 文档版本：1.0
>
> 文档性质：**代码现状反演的产品基线与验收规格**，不是新功能许愿清单，也不是架构设计说明书。
>
> 适用读者：产品、交互设计、研发、测试、解决方案与运维人员。
>
> 关联文档：[视频能力 C4 架构文档](video-capability-c4-architecture.md)。
>
> 基准日期：2026-12-03。代码路径均相对 ploykit 仓库根目录。

## 1. 文档约定与产品假设

### 1.1 能力状态标签

本文用统一标签区分“产品已经能做什么”和“未来可以做什么”：

| 标签 | 含义 |
|---|---|
| **基线** | 当前代码已经实现并有明确入口，可作为当前版本验收要求 |
| **条件可用** | 代码已实现，但依赖构建标签、外部程序、环境开关或部署资源 |
| **降级** | 主能力不可用时，系统提供明确的替代结果；不得把替代结果描述成原生能力 |
| **未接线** | 适配器或接口存在，但当前 example 组合根没有启用，不能对终端用户承诺 |
| **候选** | 后续产品候选，不属于当前版本承诺，也没有通过本文暗示已经实现 |

### 1.2 需求语言

- “必须”“不得”表示当前基线的硬规则，可用测试或真实调用验收。
- “条件可用”必须在描述中同时写出前置条件和不可用行为。
- “建议”表示产品管理或运营建议，不代表代码已有相应埋点、报表或服务等级承诺。
- “候选”不参与当前版本验收，不得被排期人员默认纳入工作量已完成的范围。

### 1.3 已作出的产品假设

由于本次任务是依据既有代码形成产品文档，以下决策按当前实现归纳，而非新增需求：

1. 产品主体是 **浏览器 Video Studio + Agent MCP 工具面**，二者编辑同一个视频项目。
2. `tovideo` 是独立的语义节点创作/编译工具链，不作为 Go 服务的在线编译微服务描述。
3. 当前核心产物是 MP4；默认新项目画布为 1080×1920、30fps、10 秒，但不把“只支持竖屏”写成限制。
4. 当前没有离线编辑模式。断开网络时，不承诺继续编辑、上传、预览或渲染；已下载到本地的成片不在本产品管理范围内。
5. Agent 是外部创作与编排参与者，产品本身不提供“自动生成剧本”的大模型服务。
6. 多人/多 Agent 协作采用项目版本、乐观锁和变更通知，不是 CRDT 实时协同编辑。
7. 产品指标的目标数值尚未由业务方确认；本文只给出建议指标和埋点要求，不虚构既成 SLA。
8. 视觉稿、浏览器兼容矩阵、素材保留周期和公网部署服务等级需要另行评审，不影响本文对现有行为的定义。

---

## 2. 产品概述

### 2.1 一句话定位

视频工作室帮助内容创作者和编排 Agent **围绕同一份视频项目完成创作、视觉校验、受控渲染和成品交付**，让 Agent 不仅能“生成视频”，还能看见、检查、修改并验证视频。

### 2.2 要解决的问题

| 问题 | 当前产品回答 |
|---|---|
| 人类与 Agent 各自保存稿件，修改互相覆盖 | 统一视频项目与 IR；每次变更带项目版本，冲突时拒绝盲写 |
| Agent 能写参数，却看不见实际画面 | 提供 IR 检查、编码前单帧/多帧预览、编码后成品验帧 |
| 渲染耗时长、消耗配额，失败后才被发现 | 提交前检查能力与参数；先预览再渲染；渲染基于不可变快照异步执行 |
| 模板生成快，但精细创作困难 | 剧本自动合成与元素/动画/效果/音频精细编辑并存 |
| 高质量语义组件无法复用到产品 | tovideo 产出受版本和哈希约束的语义节点包，经校验后嵌入项目 |
| 降级或失败被包装成成功 | 明确展示词表来源、渲染状态、错误、静态降级和字幕降级 |
| 私有素材和成片仅凭链接即可访问 | 工作区、角色、PAT scope、资源所有权记录共同授权 |

### 2.3 产品价值

- **降低创作返工**：在消耗渲染配额前，通过项目检查和编码前预览发现问题。
- **提高 Agent 可用性**：Agent 的每次编辑都有结构化真值和图像真值反馈。
- **提高交付可信度**：渲染快照、状态机、配额补偿和成品验帧构成可追踪交付链。
- **复用语义资产**：同一个语义节点包可以经不同宿主消费，Go 产品按明确 profile 嵌入。
- **保护工作区资源**：配额、权限、租户隔离和取消机制共同防止无控制消耗。

### 2.4 产品原则

1. **一个项目，一份真值**：浏览器和 Agent 不建立各自的项目副本。
2. **先观察，后付费**：推荐在渲染前执行 `inspect` 与编码前预览。
3. **快照执行**：已提交的渲染不随后续项目编辑改变。
4. **显式降级**：估算词表、静态线条、软字幕、无渲染能力都必须可见。
5. **数据不是代码**：用户/IR/Artifact 不得转化为任意脚本执行。
6. **权限跟随资源**：项目、素材、Node Package、渲染和下载都受工作区约束。

---

## 3. 目标用户与角色

### 3.1 用户类型

| 用户类型 | 核心目标 | 主要入口 | 典型权限/前置条件 |
|---|---|---|---|
| 内容创作者 | 把剧本和素材做成可下载的视频 | React Video Studio | 工作区成员；编辑用 read/write，渲染需 owner/admin 或被授予 render |
| 编排 Agent | 进行创意决策、精细编辑和视觉迭代 | Go `video_*` MCP | PAT scope + 工作区角色双重允许 |
| 语义节点作者 | 创建可复用的图解、角色、卡片和自由 SVG 节点 | tovideo 库、CLI 或独立 stdio MCP | Node.js 22+；按宿主 profile 导出 |
| 工作区管理员 | 控制渲染成本、成员权限和异常任务 | Studio / MCP / 工作区管理 | owner/admin 默认拥有 video:render |
| 运维人员 | 提供渲染运行环境和资源保障 | 构建与部署配置 | `capx` 构建、Chrome、ffmpeg、数据库和存储 |

### 3.2 默认权限矩阵

| 能力 | owner | admin | member |
|---|---:|---:|---:|
| 查看项目、模板、效果、渲染状态 | 是 | 是 | 是 |
| 创建项目、编辑 IR、上传素材、合成、编码前预览 | 是 | 是 | 是 |
| 嵌入语义节点 | 是 | 是 | 是 |
| 提交/取消渲染 | 是 | 是 | **否，默认无 video:render** |
| 下载自己有权访问的素材/成片 | 是 | 是 | 是 |
| 平台管理员跨工作区管理 | 按平台策略例外 | 按平台策略例外 | 按平台策略例外 |

权限实现依据：`example/cmd/app/main.go:527`。自定义工作区角色可以覆盖默认矩阵，但 HTTP/MCP 必须调用同一个 Authorizer。

### 3.3 非目标用户

- 寻找完整非线性、多轨专业剪辑软件的剪辑师。
- 需要任意 HTML/JavaScript 插件或外部脚本执行的高级作者。
- 需要在语义节点内直接播放视频或进行视频帧采样的作者；Go 当前 profile 明确拒绝这些能力。
- 无网络环境下仍需完整创作的用户。

---

## 4. 领域术语

| 术语 | 产品定义 | 不应混淆为 |
|---|---|---|
| 视频项目 | 工作区内一份可编辑视频创作聚合，包含标题、IR、项目版本及关联素材/渲染 | 一个 MP4 文件 |
| IR | 视频项目的可编辑中间表示，描述剧本、词表、画布、元素、效果、节拍、音频和内嵌节点 | tovideo 的 Node Intent 或 Video Artifact |
| 项目版本 | 每次成功 IR 变更递增的乐观锁版本 | `IR.schemaVersion`；后者当前固定为 1 |
| 剧本合成 | 把剧本、模板、主题和动效选择转换为完整 IR 的操作 | 大模型自动写剧本 |
| 词表 | 带起止时间和来源的文本单元，用于锚定效果、动画和字幕 | 仅用于显示的纯字幕文本 |
| 原生元素 | Go IR 直接描述的 `image / text / shape` 画布元素 | 语义节点 |
| 语义节点包 | tovideo 产出的 Manifest、ArtifactBundle 及关联资产/字体绑定 | Video Artifact 整部视频 |
| 编码前预览 | 对当前 IR 投影进行单帧或多帧截图，尚未经过视频编码 | 最终 MP4 验帧 |
| 成品验帧 | 从已成功渲染的 MP4 抽取真实编码画面 | 编码前预览缓存 |
| 渲染 | 对某个项目 IR 快照和渲染参数的一次异步执行 | 保存项目或生成预览 |
| 渲染快照 | 提交时冻结的 IR 与参数，Worker 的执行真值 | 项目当前最新 IR |
| 项目版本冲突 | 调用方持有的 expected version 已落后，系统拒绝覆盖他人变更 | 渲染失败 |
| 降级 | 明确记录的替代结果，如估算词表、line-boil 静态化、burn→soft | 静默失败或完整原生能力 |
| 工作区 | 项目、权限、素材、渲染和配额的租户边界 | 单个项目 |

---

## 5. 产品范围

### 5.1 当前基线范围

| 模块 | 当前能力 | 状态 |
|---|---|---|
| 项目管理 | 创建、列表、读取、全量 IR 替换、删除；版本冲突保护 | 基线 |
| 剧本合成 | 分卡、词表派生、模板×主题×动效、时间窗、保留已有音频 | 基线 |
| 精细编辑 | 元素、位置、动画、效果、Meta、音频、节拍和全量 IR 编辑 | 基线 |
| 模板与主题 | 6 类模板、4 套主题、命名动效目录 | 基线 |
| 素材 | 图片、音频、WOFF2 字体、内容寻址、类型/魔数校验、项目归属 | 基线 |
| 语义节点 | Node Package 上传、严格校验、嵌入、预览和渲染 | 条件可用，受 profile 限制 |
| 自由 SVG | sanitize、固化、内容哈希、单图 Node Package | tovideo 工具链基线 |
| 项目检查 | 查看 IR、词锚解析结果、结构和资源校验 | 基线 |
| 编码前预览 | 自包含 HTML、单帧、2–6 帧批量、直接 seek、缓存 | 条件可用，依赖 capx |
| 异步渲染 | 快照、专用队列、进度、成功/失败/中断、幂等提交 | 条件可用，依赖 capx |
| 音频与字幕 | voice/BGM 混流、音量、SRT、burn/soft/none | 条件可用，依赖 ffmpeg；burn 可无 libass 降级 |
| 取消与恢复 | 用户取消、启动 orphan sweep、定时 Reconciler、一次性配额补偿 | 基线 |
| 成品交付 | MP4、首帧缩略图、授权 Range 下载、成品验帧 | 条件可用 |
| 协作通知 | IR/渲染 WebSocket；断线和无消息时轮询补偿 | 基线 |
| 多租户与审计 | 角色、PAT scope、资源所有权、审计事件 | 基线 |

### 5.2 条件、降级与未接线能力

| 能力 | 前置/当前行为 | 用户可见结果 |
|---|---|---|
| 正式渲染与编码前截图 | `capx` 构建标签 + 运行开关 + Chrome + ffmpeg | 不满足时渲染提交返回 `E_NOT_CONFIGURED`；项目编辑仍可使用 |
| capx 开关 | 当前与 `PLOYKIT_MCP_ENABLED` 共用 | 关闭 MCP 也会使 REST 渲染不可用，属于当前部署约束 |
| TTS | adapter 存在，当前 main 未注入 | 词表回退为 estimated；不得显示为真实 TTS 词表 |
| WhisperX/Aligner | adapter 存在，当前 main 未注入 | 不自动产生 aligner 词表 |
| libass 烧录字幕 | 本机 ffmpeg 无 libass | burn 自动降级 soft，并留下日志、审计和 WS note |
| line-boil | Go 无逐帧沸腾实现 | 接受符合条件的包，但返回 `degraded:["line-boil"]`，绘制静态粗糙路径 |
| 节点视频播放/采样 | Go Node Consumer 无 video 分支 | 上传/加载拒绝，不静默忽略 |
| S3 文件交付 | `FileServer` 抽象支持，当前 main 未装配 | 当前按 storagex Local 行为验收，不承诺预签名 URL |
| 远程渲染 | capx 有扩展边界，当前未消费 | 不承诺远程 worker 或分布式渲染池 |

### 5.3 明确不在当前范围

- 直接导入 `VideoArtifact` 到 Go 项目，或自动继承 video-composer 的多场景转场/音频计划。
- 任意第三方脚本、在线 HTML/JS 插件、未经 sanitize 的 SVG 执行。
- 自动剧本生成、素材生成大模型、在线素材市场。
- 多轨专业剪辑、关键帧曲线编辑器、CRDT 实时协同。
- WebM/GIF/MOV 等多格式导出。
- 当前已装配的对象存储 S3、远程 capx、跨实例即时取消和共享快照缓存。
- 承诺跨操作系统、浏览器、字体和 GPU 的像素级一致。
- 对失败任务无限自动重试；当前 River MaxAttempts 为 2，确定性失败会显式终止。

---

## 6. 核心产品体验

### 6.1 应用级能力与数据流

箭头表示调用或数据流，不表示继承；虚线表示条件能力或降级路径。

```mermaid
flowchart LR
    Creator["内容创作者"]
    Agent["编排 Agent"]
    NodeAuthor["语义节点作者"]

    Studio["React Video Studio"]
    HTTP["video HTTP Routes"]
    MCP["video_* MCP Tools"]
    Service["ProjectService"]
    IR[("Video Project / IR")]
    Preview["Projector + capx"]
    Render["River Worker + ffmpeg"]
    Store[("私有素材与成片")]
    ToVideo["tovideo compiler / free-scene"]
    Package[("NodePackageManifest + ArtifactBundle")]

    Creator --> Studio --> HTTP --> Service
    Agent --> MCP --> Service
    Service --> IR
    Service --> Preview
    Service --> Render
    Preview --> Store
    Render --> Store
    NodeAuthor --> ToVideo --> Package
    Package -->|"上传与校验"| Service
    Service -. "capx 不可用时保留 IR 检查" .-> IR
    Render -. "失败/取消时配额补偿" .-> IR
```

### 6.2 主创作闭环（含异常分支）

```mermaid
flowchart TD
    Start["创建或打开视频项目"] --> Choice{"选择创作方式"}
    Choice -->|"剧本合成"| Compose["剧本 + 模板 + 主题 + 动效"]
    Choice -->|"精细编辑"| Edit["元素 / 动画 / 效果 / 音频"]
    Choice -->|"语义节点"| Node["上传 Node Package + 绑定并嵌入"]
    Compose --> Validate{"IR 与资源校验通过？"}
    Edit --> Validate
    Node --> Validate
    Validate -->|"否"| Error["显示字段/版本/包错误；不提交本次变更"]
    Error --> Choice
    Validate -->|"是"| Saved["项目版本 +1；通知其他编辑者"]
    Saved --> Inspect["Inspect + 编码前预览"]
    Inspect --> PreviewOK{"预览能力可用？"}
    PreviewOK -->|"否"| InspectOnly["使用 IR/锚点真值继续；截图显示未配置"]
    PreviewOK -->|"是"| Frames["查看单帧或多帧"]
    InspectOnly --> Decision{"创意是否满足？"}
    Frames --> Decision
    Decision -->|"继续修改"| Choice
    Decision -->|"可以出片"| Submit["提交渲染 + 幂等键"]
    Submit --> Gate{"能力、权限、参数、配额通过？"}
    Gate -->|"否"| Reject["拒绝提交；不产生渲染行或重复扣费"]
    Reject --> Decision
    Gate -->|"是"| Running["queued → running；WS 或轮询跟踪"]
    Running --> Cancel{"用户取消？"}
    Cancel -->|"是"| Interrupted["interrupted；释放配额；通知"]
    Cancel -->|"否"| Result{"执行结果"}
    Result -->|"成功"| Deliver["output.mp4 + thumb；成品验帧与下载"]
    Result -->|"失败/超时"| Failed["failed/interrupted；释放配额；显示原因"]
    Failed --> Choice
    Interrupted --> Choice
```

### 6.3 两条创作路径的协同

**路径 A：剧本驱动。** 适合快速生成结构完整的短片。用户先选择模板、主题和动效，系统生成分卡、元素、时间窗和词锚效果，再进入精细编辑。

**路径 B：语义节点驱动。** 适合可复用图解、角色、数据叙事和自由 SVG。作者先在 tovideo 工具链编译并导出 Node Package，再经 Go 上传、校验和嵌入。节点进入项目后，宿主只负责位置与开始帧/节拍，内部画面和动效由节点包决定。

两条路径可以组合：一个项目既可有原生文本/形状/图片，也可有多个语义节点。它们共享项目版本、预览、渲染、权限和交付流程。

---

## 7. 功能需求与业务规则

### 7.1 项目管理

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| PRJ-001 | 用户必须能在当前工作区创建项目；标题 trim 后为 1–200 个字符 | 基线 | AC-01 |
| PRJ-002 | 新项目必须包含合法默认 IR：30fps、1080×1920、10 秒、版本 1 | 基线 | AC-01 |
| PRJ-003 | 项目列表和渲染历史为空时必须返回空集合，不得当作资源不存在 | 基线 | AC-02 |
| PRJ-004 | 读取单个不存在或跨工作区项目必须返回统一 404，不能泄露存在性 | 基线 | AC-03 |
| PRJ-005 | 全量 IR 替换必须要求 `expected_version`；其他编辑可携带该版本进行冲突检查 | 基线 | AC-04 |
| PRJ-006 | 成功变更必须增加项目版本、记录审计，并在提交后通知订阅者 | 基线 | AC-05 |
| PRJ-007 | queued/running/interrupted 关联渲染存在时不得删除项目 | 基线 | AC-28 |
| PRJ-008 | 删除项目后，其数据库关联授权必须级联失效；普通注册素材执行尽力物理清理 | 基线 | UC-10 |

### 7.2 剧本、模板与主题

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| CMP-001 | 用户必须能输入完整剧本并选择模板、主题和可选入出场动效，一次生成完整 IR | 基线 | AC-06 |
| CMP-002 | 内置模板必须包含 cover、listicle、feature、chart、quote、endcard；主题包含 ink、midnight、vigoro、pastel | 基线 | FR 目录验收 |
| CMP-003 | 合成必须根据词表或文本权重计算卡片窗口、最短停留和交叉淡化，不得只生成静态图片集合 | 基线 | UC-02 |
| CMP-004 | 词表派生顺序必须为 TTS → 已有 voice 的 Aligner → EstimateWords；当前未接线时使用 estimated | 降级 | AC-06 |
| CMP-005 | 外部 TTS/Aligner 调用不得持有项目行锁；期间 voice 变化时必须放弃旧对齐并降级 estimated | 基线 | UC-02 |
| CMP-006 | 重新合成必须整体替换 IR，但新产物无 Audio 时保留旧音轨；voice 更长时延长项目时长和末尾窗口 | 基线 | AC-07 |
| CMP-007 | 模板/主题 key 无效、剧本为空或超过 5000 字时必须拒绝并给出可操作错误 | 基线 | AC-08 |
| CMP-008 | 模板必须执行安全区和主题对比度约束；正文/强调对比度至少 4.5:1，辅助文字至少 3:1 | 基线 | UC-02 |

### 7.3 精细编辑与协作

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| EDT-001 | 用户/Agent 必须能新增或整体替换 image/text/shape 元素，并设置位置、尺寸、层级、窗口和样式 | 基线 | UC-03 |
| EDT-002 | 必须支持移动、缩放、旋转、淡入淡出、resize、groupScale、tilt、blur 等已注册动画原子 | 基线 | UC-03 |
| EDT-003 | 效果和动画必须支持词锚、显式帧或节拍锚；每次变更重新解析并回写 resolvedFrom | 基线 | AC-05 |
| EDT-004 | 必须支持 voice/BGM 挂载、时长和音量；voice 时长可延长全片帧数 | 基线 | UC-03 |
| EDT-005 | 不支持的类型、easing、颜色、字体或交叉字段组合必须在写入时拒绝，不得留给浏览器静默忽略 | 基线 | AC-08 |
| EDT-006 | 多入口变更必须共享同一个 ProjectService 和版本规则，MCP 不得绕过角色矩阵 | 基线 | AC-04、AC-21 |
| EDT-007 | 页面与 Agent 的变更必须通过 WS 提示刷新；WS 不可用时不能影响数据库真值 | 基线 | AC-05 |

### 7.4 素材与音频/字体

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| AST-001 | REST multipart 必须支持最大 50 MiB；MCP base64 原始字节最大 700 KiB | 基线 | AC-09 |
| AST-002 | 允许 PNG/JPEG/GIF/WebP/SVG、MP3/M4A/WAV、WOFF2；声明 MIME 必须与 magic bytes 一致 | 基线 | AC-09 |
| AST-003 | 上传必须位于 `video/<ws>/assets/<project>/<sha256>.<ext>`，同内容重复上传幂等 | 基线 | UC-04 |
| AST-004 | 新上传必须同时写 `video_asset` 所有权记录；登记失败则上传失败，不能提供公开可用对象 | 基线 | UC-04 |
| AST-005 | IR 中图片、音频、字体和 Node 绑定引用必须验证存在性和工作区归属 | 基线 | AC-09 |
| AST-006 | 文件下载必须同时通过 key 前缀、工作区成员、资源所有权三层检查；本地支持 Range/HEAD | 基线 | AC-22 |
| AST-007 | 外部 URL 不得作为素材源，SVG/HTML 直接下载必须为 attachment | 基线 | 安全验收 |

### 7.5 语义节点创作、导入与嵌入

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| NOD-001 | tovideo 必须把 Node Intent 编译为严格、可序列化、带版本和 provenance 的 ArtifactBundle | 基线（独立工具链） | tovideo 契约测试 |
| NOD-002 | 自由 SVG 必须先 sanitize 再固化为内容寻址的单图节点，不得执行原始脚本或外部引用 | 基线（独立工具链） | UC-05 |
| NOD-003 | Go 只接受 `manifestVersion=1`、`artifactProtocol=9`、`reference-svg-v9@1` 的 Node Package | 基线 | AC-10 |
| NOD-004 | 上传和每次使用时必须验证 raw bytes SHA、canonical bundleHash、递归结构、资产/字体绑定及同工作区 key | 基线 | AC-10 |
| NOD-005 | 嵌入必须指定 `atFrame` 或 `atBeat` 之一，使用原生 viewport，节点窗口为 `[S,S+N)` | 基线 | AC-11 |
| NOD-006 | 节点不得使用普通元素 startFrame/endFrame 或宿主动画；内部动效由 Bundle 决定 | 基线 | AC-11 |
| NOD-007 | line-boil 只能按契约静态降级并返回 degraded；video-frame-sampling/video-playback 必须拒绝 | 降级/拒绝 | AC-12 |
| NOD-008 | Node ingest/embed 不消耗渲染配额，但必须记录审计 | 基线 | UC-05 |
| NOD-009 | Video Artifact 不得被当作 Node Bundle 上传；当前不提供整片 VideoArtifact 导入 | 范围边界 | AC-13 |
| NOD-010 | Node 预览/渲染不得重新测量文本、重新换行、重新求解布局或执行产物逻辑 | 基线 | AC-11 |

### 7.6 项目检查与编码前预览

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| PRV-001 | 用户必须能读取当前 IR 和所有锚点解析结果，包括 exact/same_text/nearest/missing | 基线 | AC-14 |
| PRV-002 | 浏览器预览必须使用 no-store、固定脚本 hash CSP 的自包含 HTML | 基线 | 安全验收 |
| PRV-003 | 单帧预览必须支持 0-based frame；越界帧钳制到最后一帧并显式标记 | 条件可用 | AC-15 |
| PRV-004 | 批量预览必须支持 2–6 帧，去重、排序，并尽量复用同一文档/浏览器会话 | 条件可用 | AC-15 |
| PRV-005 | 预览缓存必须包含租户/项目/版本 scope、HTML digest、frame、尺寸、FPS、scale；LRU 32 张、TTL 5 分钟 | 条件可用 | AC-16 |
| PRV-006 | 无 capx 时截图必须返回 `E_NOT_CONFIGURED`；Inspect 仍可使用，不得伪造图像 | 降级 | AC-17 |
| PRV-007 | 图片和字体必须 ready 后才能截帧；节点或资源错误必须使截图/渲染失败，不得输出错误占位图 | 条件可用 | UC-06 |
| PRV-008 | 编码前预览和正式渲染必须共用 Projector，仅资源 URL 策略不同 | 基线 | AC-15 |

### 7.7 渲染提交、执行与取消

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| RND-001 | 提交者必须有 `video:render`，member 默认只有 read/write，不能通过快捷工具绕过 | 基线 | AC-21 |
| RND-002 | 提交前必须检查 capx 可用性；不可用时无配额、渲染行或 River job 副作用 | 条件可用 | AC-17 |
| RND-003 | 提交必须冻结 IR snapshot、params、frames_total、quota_period，并在单事务写配额/渲染行/job/审计 | 基线 | AC-18 |
| RND-004 | REST `Idempotency-Key` / MCP `request_id` 重试必须返回首次 render，不得重复扣费或重复执行 | 基线 | AC-19 |
| RND-005 | Worker 必须实现 queued/running/succeeded/failed/interrupted 状态，并对终态重复投递短路 | 基线 | AC-18 |
| RND-006 | 进度至少每 15 帧及最后一帧更新，并通过 WS 推送；前端断线时必须有轮询补偿 | 基线 | AC-05 |
| RND-007 | 失败或中断必须按原 quota_period 释放一次配额，`released_at` 防止重复释放 | 基线 | AC-23 |
| RND-008 | 用户必须能取消 queued/running 渲染；终态取消返回 409，不得复活任务 | 基线 | AC-20 |
| RND-009 | 启动和定时恢复必须处理 orphan、River 终态漂移及 30 分钟无进度僵尸行 | 基线 | UC-08 |
| RND-010 | 普通业务失败不得无限重试；River MaxAttempts=2，单任务内部预算为 5 分钟+1.5 秒/帧、最大 90 分钟 | 条件可用 | UC-07 |
| RND-011 | `video_generate_video(wait=true)` 轮询 10 分钟后仍在途时必须返回 poll_timeout 与 render_id，不得伪报失败或成功 | 基线 | AC-24 |

### 7.8 成片、字幕与验帧

| ID | 需求 | 状态 | 验收关联 |
|---|---|---|---|
| OUT-001 | 成功渲染必须写 `output.mp4` 和输出 key，首帧缩略图失败不得把主产物改为失败 | 条件可用 | AC-25 |
| OUT-002 | PNG 帧必须流式送入 ffmpeg，不得要求完整 PNG 序列先落盘 | 条件可用 | UC-07 |
| OUT-003 | voice/BGM 声明后无法读取必须失败，不得交付无声视频却标记成功 | 条件可用 | AC-25 |
| OUT-004 | 字幕必须支持 burn/soft/none；burn 无 libass 时降级 soft 并记录事实 | 降级 | AC-26 |
| OUT-005 | 成品验帧必须从 succeeded 的最终 MP4 抽取 2–6 个时间点，而不是复用编码前截图 | 条件可用 | AC-27 |
| OUT-006 | 成品和缩略图下载必须授权；跨租户/已删除/未登记资源统一表现为不可访问 | 基线 | AC-22 |
| OUT-007 | 成功行可带非致命降级 note，但状态字段才是执行真值 | 基线 | AC-26 |

---

## 8. 用例规格

以下用例中的“系统”指视频工作室及其条件能力。每个用例都明确输入、主路径、取消路径和错误路径；离开页面与显式取消不是同一语义。

### UC-01 创建视频项目

**Data：**
- 当前用户/PAT、工作区 ID。
- 项目标题 `title`。

**Primary course：**
1. 系统验证调用方在工作区内具有写权限。
2. 系统 trim 标题并验证长度为 1–200 个字符。
3. 系统生成项目 ID 和默认 IR：30fps、1080×1920、10 秒。
4. 系统保存项目，初始项目版本为 1。
5. 系统记录项目创建审计并返回项目。

**Cancel course：**
1. 调用方在响应前离开页面时，不提供“撤销创建”的隐式操作。
2. 若创建已经提交，项目保留；调用方可通过 UC-10 显式删除。

**Validation failed — error course：**
1. 系统返回 400，说明标题为空或超长，不创建项目。

**Permission denied — error course：**
1. 系统返回 403，不创建项目。

### UC-02 通过剧本合成项目

**Data：**
- 项目 ID、当前工作区和调用方。
- 完整剧本 `script`。
- 模板 `template`、主题 `theme`。
- 可选 `expected_version`。
- 可选 `motion.enter/enterParam/exit/exitParam`。
- 当前 IR 的 voice/BGM、已有词表及可选 TTS/Aligner 配置。

**Primary course：**
1. 系统读取项目和当前版本，若提供 expected version 则预检。
2. 系统在无项目行锁的情况下派生词表。
3. 系统按 TTS → Aligner → EstimateWords 选择首个可用结果，并记录 `words_source`。
4. 系统按剧本分卡，应用模板、主题、动效和词表窗口。
5. 系统保留需要保留的已有音轨，并在 voice 更长时延长总时长和末尾元素窗口。
6. 系统执行完整 IR、资产引用和版本校验。
7. 系统在短事务中保存 IR、递增版本和写审计，提交后发送变更通知。
8. 系统返回新版本、卡片摘要、词表来源和锚点解析结果。

**Estimated words — alternative course：**
1. TTS/Aligner 未接线、不可用或检测到 voice 已变化时，系统按剧本长度估算词表。
2. 系统返回 `words_source:"estimated"`，不把结果描述为真实语音对齐。

**Cancel course：**
1. 系统不提供独立的“合成取消”任务。
2. 调用方离开页面不会自动撤销已提交合成；调用方应重新读取项目版本，并通过下一次合成或编辑修正。

**Version conflict — error course：**
1. 系统返回 409 `E_VIDEO_VERSION_CONFLICT` 和当前版本信息，不覆盖他人变更。

**Invalid input — error course：**
1. 剧本为空、超过 5000 字、模板/主题未知、分卡或 IR 不合法时，系统返回 400 和字段原因，不提交变更。

**Composer unavailable — error course：**
1. 组合器未接线时，系统返回 503 `E_NOT_CONFIGURED`，不伪造合成结果。

### UC-03 精细编辑项目并协同

**Data：**
- 项目 ID、当前工作区、调用方和可选 expected version。
- 操作类型：全量 IR、元素 upsert、移动、动画、效果、Meta、音频或删除元素。
- 对应元素/动画/效果/音频/节拍字段。

**Primary course：**
1. 系统验证写权限、项目归属和输入结构。
2. 系统通过统一 Mutate 入口执行变更。
3. 系统验证所有元素、引用、窗口、动画、颜色、字体、音频和资源上限。
4. 系统重新解析所有词锚和节拍锚，并记录解析来源。
5. 系统保存 IR、递增版本、写审计并发送 `video.ir.updated`。
6. 系统返回新版本和受影响的解析结果；其他编辑入口刷新项目。

**Cancel course：**
1. 页面离开或 WS 断开不回滚已提交编辑。
2. 若调用方不想保留结果，必须基于最新版本执行一次新的编辑，而不是假设存在自动撤销。

**Version conflict — error course：**
1. 系统返回 409，不覆盖当前项目；调用方必须刷新后重新应用修改。

**Invalid reference — error course：**
1. 元素目标、素材 key、字体、音频或节点引用不存在/跨工作区时，系统返回 400 和具体字段，不提交变更。

**Anchor missing — error/alternative course：**
1. 明确要求存在的词锚缺失时，系统返回 `E_VIDEO_ANCHOR_NOT_FOUND`。
2. 对允许降级的锚点，系统返回 missing 解析事实，调用方必须在渲染前修复。

### UC-04 上传并引用素材

**Data：**
- 项目 ID、工作区、调用方。
- 文件名、声明 Content-Type、原始字节。
- 上传渠道：REST multipart 或 MCP base64。

**Primary course：**
1. 系统验证项目归属、写权限、渠道大小上限、MIME allowlist 和 magic bytes。
2. 系统计算内容 SHA-256 并生成内容寻址 key。
3. 系统将字节写入 storagex。
4. 系统写入 `video_asset` 所有权记录；同内容重复登记幂等。
5. 系统记录上传审计并返回 key、访问 URL 和大小。
6. 调用方在 IR 中引用该 key，系统再次验证引用和工作区。

**Cancel course：**
1. 调用方中断上传时，不返回成功结果。
2. 已完成的内容寻址写入不通过重复上传制造第二份逻辑资产；调用方只能删除项目或等待独立生命周期回收，不存在“上传取消即全量回滚”的承诺。

**Too large / unsupported — error course：**
1. 超过 REST 50 MiB 或 MCP 700 KiB 时，系统返回 `E_VIDEO_ASSET_TOO_LARGE`。
2. MIME 不允许或与文件头不符时，系统返回 `E_VIDEO_ASSET_UNSUPPORTED`，不登记资产。

**Registration failed — error course：**
1. 数据库或所有权登记失败时，系统返回上传失败。
2. storagex 与数据库不是单一原子事务；已写字节可能成为不可访问孤儿，但不得被当作成功资产交付。

### UC-05 导入并嵌入语义节点

**Data：**
- 工作区、调用方、Manifest JSON 和 ArtifactBundle JSON。
- 项目 ID、Manifest key、可选期望 Bundle key。
- `atFrame` 或 `atBeat` 之一、x/y、可选元素 ID 和 expected version。
- 每个 Artifact 资产的 assetId/storage key/SHA-256 绑定。
- 每个 Artifact 字体的 artifactFamily/storage key/family/weight/SHA-256 绑定。

**Primary course：**
1. 系统验证成员、包大小、严格 envelope、协议版本和 consumer profile。
2. 系统按当前工作区和 bundleHash 派生存储 key，拒绝调用方指定的跨租户 key。
3. 系统复算 raw bytes SHA 和 canonical semantic hash，并递归验证结构、motion、能力和 Manifest 一致性。
4. 系统幂等保存 Manifest/Bundle，返回 ingest 结果和 degraded。
5. 嵌入时，系统重新加载包并验证每个资产/字体绑定及实际字节哈希。
6. 系统验证 atFrame/atBeat、原生 viewport、FPS 和半开节点窗口。
7. 系统通过统一 Mutate 将 `NodeRef` 写入 IR，记录 embed 审计并返回元素 ID 和新版本。

**Static fallback — alternative course：**
1. 对带合法 `boil-polyline@v1` 声明的 line-boil 包，系统接受并返回 `degraded:["line-boil"]`。
2. 预览/渲染使用静态粗糙路径，不宣称逐帧沸腾。

**Cancel course：**
1. 上传或嵌入不消耗渲染配额，也不创建渲染任务。
2. 嵌入失败后，已接受的 content-addressed Node Package 可保留供重试；不存在自动删除上传包的隐式取消。

**Invalid package — error course：**
1. 协议/profile/hash/结构/绑定/工作区/窗口不符时，系统返回 `E_VIDEO_NODE_PACKAGE_INVALID` 或字段级 IR 错误，不写入项目。

**Unsupported capability — error course：**
1. 包含 video-frame-sampling、video-playback、未知能力或不满足静态降级条件的 line-boil 时，系统明确拒绝。
2. 系统不消费 VideoArtifact，不因文件包含 scenes 就把它视为合法 Node Bundle。

### UC-06 检查项目并获取编码前预览

**Data：**
- 项目 ID、工作区、调用方。
- 单帧 frame 或 2–6 个 frame。
- 可选输出 width/height（必须成对）及由其确定的 scale。
- 可选仅 IR inspect，不启动浏览器。

**Primary course：**
1. 系统读取当前项目和版本，计算总帧数。
2. 系统将目标帧去重、排序，并将越界帧钳制到最后一帧且标记。
3. 系统复用正式渲染同一 Projector 生成零网络 HTML。
4. 系统按内容摘要、租户 scope、帧和几何查缓存。
5. 缓存未命中时，系统通过 capx 直接 seek 并截取 PNG；不支持 direct seek 时逐帧 walk。
6. 系统返回编码前 PNG、实际尺寸、帧号和缓存标记。

**Inspect fallback — alternative course：**
1. capx 不可用时，系统仍可通过 Inspect 返回 IR、版本和锚点解析结果。
2. 截图请求返回 `E_NOT_CONFIGURED`，不返回伪造空白图。

**Cancel course：**
1. 调用方取消请求或达到 2 分钟预览上限时，系统终止本次浏览器工作，不返回图像。
2. 取消预览不会取消独立的项目渲染，也不会删除其他有效缓存。

**Invalid geometry / render error — error course：**
1. 尺寸不完整、为奇数、越界或节点/资源/player 出错时，系统返回错误，不输出损坏帧。

### UC-07 提交渲染并跟踪执行

**Data：**
- 项目 ID、工作区、具有 render 权限的调用方。
- 可选 expected version。
- RenderParams：FPS（输出采样率，不重定时——只改变采样/编码频率与输出帧数，节点时长与动效节奏不变）、宽高、字幕模式、BGM 音量及兼容 burn_subtitles。
- REST Idempotency-Key 或 MCP request_id。

**Primary course：**
1. 系统检查成员、render 权限、capx 可用性和参数范围。
2. 系统读取项目并冻结 IR snapshot、规范化参数和总帧数。
3. 系统在单事务中扣配额、插入 queued render、插入 River job 并写审计。
4. 系统返回 render ID 和 queued 状态。
5. Worker 将状态改为 running，按快照执行投影、截帧、编码、混流和字幕。
6. 系统每 15 帧及最后一帧更新进度，并通过 WS 推送；前端在 WS 不可用时轮询。
7. 系统保存 MP4 和缩略图，更新 succeeded，写审计并发送终态通知。

**Idempotent replay — alternative course：**
1. 同一工作区和 submission key 重试时，系统返回首次 render。
2. 系统不重复扣费，不创建第二个渲染执行。

**Cancel course：**
1. 调用方关闭页面不会自动取消已提交渲染。
2. 需要停止时，调用方执行 UC-08；仅停止轮询不影响 Worker。

**Capability / quota / permission — error course：**
1. capx 不可用时返回 503 `E_NOT_CONFIGURED`，无提交副作用。
2. 配额不足时返回 402 `E_QUOTA_EXCEEDED`，不创建渲染行。
3. 无 render 权限时返回 403，快捷工具也必须执行同样检查。

**Execution failed — error course：**
1. IR、资源、浏览器、编码、音频、字幕或预算失败时，系统将 render 标为 failed/interrupted 并记录原因。
2. 系统按原 quota_period 释放一次配额，写审计并通知调用方。

### UC-08 取消渲染并处理异常残留

**Data：**
- Render ID、工作区、具有 render 权限的调用方。
- 系统内部另需 River job 状态、render 更新时间和 quota_period。

**Primary course（用户取消）：**
1. 系统确认 render 属于当前工作区且状态为 queued/running。
2. 系统通过 guarded update 将状态改为 interrupted，并认领一次性 release claim。
3. 系统按原 quota_period 释放配额，记录 interrupted 审计并推送 WS。
4. 若 Worker 位于同一进程，系统触发其 context cancel，停止截帧/编码。
5. 系统返回 interrupted；后续重复投递不得复活该任务。

**Recovery — alternative course：**
1. 启动时，系统清理超过 10 分钟未更新的 running orphan。
2. 定时 Reconciler 关闭 River 已 discarded/cancelled 的漂移行。
3. 定时 Reconciler 关闭 30 分钟无进度的僵尸 running 行。
4. 只有赢得 release claim 的恢复者执行配额补偿。

**Cancel course（取消操作的语义）：**
1. 取消一旦提交，不提供“反取消”。
2. 调用方离开页面不会撤销取消；若需要视频，必须基于项目快照重新提交新渲染。

**Not cancellable — error course：**
1. render 已为 succeeded/failed/interrupted、不存在或属于其他工作区时，系统返回 409 `E_VIDEO_RENDER_NOT_CANCELLABLE` 或相应不可访问结果，不改变状态。

### UC-09 下载成品并验帧

**Data：**
- Render ID 或其 output key、当前工作区和调用方。
- 可选 HTTP Range/HEAD。
- 成品验帧时的 2–6 个 time_sec。

**Primary course（下载）：**
1. 系统验证 key 前缀、工作区成员和 render 所有权记录。
2. 系统读取 output.mp4 或 thumb.png。
3. 本地存储下，系统返回完整内容或符合 Range 的 206 响应，支持视频拖动播放。

**Primary course（成品验帧）：**
1. 系统确认 render 为 succeeded 且 output key 存在。
2. 系统将 MP4 物化为临时文件。
3. 系统用 ffmpeg 抽取去重、排序后的 2–6 个真实编码帧。
4. 系统删除临时文件并返回 PNG 和 render 参数。

**Cancel course：**
1. 浏览器中止下载或验帧请求时，系统停止当前响应/抽帧，不改变 render 或存储对象。

**Not ready / not found — error course：**
1. render 未成功或没有 output 时，系统拒绝成品验帧。
2. 资源不存在、未登记、跨工作区或授权已级联失效时，系统返回不可访问结果，不泄露其他租户内容。

### UC-10 删除视频项目

**Data：**
- 项目 ID、工作区和具有写权限的调用方。

**Primary course：**
1. 系统验证项目归属和写权限。
2. 系统确认不存在 queued/running/interrupted 的关联渲染。
3. 系统收集普通注册素材 key。
4. 系统删除项目并级联删除渲染和资产所有权记录，记录删除审计。
5. 系统尽力 DeleteMulti 普通注册素材，之后这些对象不可再通过原授权访问。

**Cancel course：**
1. 删除提交后不可通过离开页面撤销。
2. 若需要保留项目，调用方必须在确认前取消 UI 操作；当前没有回收站需求。

**Active render — error course：**
1. 存在活跃/中断待恢复渲染时，系统返回 409 `E_VIDEO_RENDER_ACTIVE`，要求先完成或取消。

**Storage cleanup degraded — alternative course：**
1. 物理清理失败时，系统保留删除成功并记录警告。
2. 孤儿字节失去数据库授权，但可能需要独立 GC；渲染对象和可共享 Node Package 不由本用例保证全部物理删除。

---

## 9. 用户叙事与 BDD 验收标准

### 9.1 用户叙事

**Narrative 1：内容创作者从剧本交付短片**

> 作为一名工作区内容创作者，我希望用剧本、模板和素材生成并精细调整视频，这样我无需先掌握复杂剪辑软件，也能得到可预览、可下载的 MP4。

**Narrative 2：编排 Agent 进行可验证的创作迭代**

> 作为一名持有受限 PAT 的编排 Agent，我希望读取项目真值、修改 IR 并查看编码前/编码后图像，这样我能在每次创意决策后有证据地继续，而不是盲目生成参数。

**Narrative 3：语义节点作者复用高质量组件**

> 作为一名语义节点作者，我希望把 Node Intent 或自由 SVG 固化成受版本和哈希约束的节点包并嵌入项目，这样我能复用组件，同时明确宿主支持与降级边界。

**Narrative 4：管理员控制渲染成本和异常**

> 作为一名工作区管理员，我希望渲染有独立权限、幂等扣费、可取消并可恢复异常，这样我能避免重复收费、僵尸任务和无法解释的配额消耗。

### 9.2 验收场景

#### AC-01 创建默认项目

```gherkin
Given 当前调用方在工作区具有 video:write
When 调用方提交标题“产品三分钟介绍”
Then 系统创建项目并返回版本 1
And 默认 IR 为 30fps、1080×1920、10 秒
```

#### AC-02 空集合是成功而非 404

```gherkin
Given 当前工作区没有视频项目或项目没有渲染历史
When 调用方请求对应列表
Then 系统返回 200 和空 items
And 不返回项目/渲染不存在错误
```

#### AC-03 不存在与跨租户项目不可区分

```gherkin
Given 一个不存在项目 ID 和另一个工作区的真实项目 ID
When 当前调用方分别读取它们
Then 两种请求都表现为资源不可访问/不存在
And 不通过不同响应泄露另一个工作区的项目存在性
```

#### AC-04 版本冲突不覆盖他人修改

```gherkin
Given 浏览器和 Agent 都持有项目版本 3
And 浏览器已先成功保存为版本 4
When Agent 使用 expected_version=3 提交修改
Then 系统返回 409 E_VIDEO_VERSION_CONFLICT
And 项目保持浏览器保存的版本 4
```

#### AC-05 成功编辑产生版本、解析和通知

```gherkin
Given 一个包含词锚效果的项目
When Agent 修改剧本或效果并成功保存
Then 项目版本递增
And 系统重新计算 resolvedFrom
And 提交后订阅者收到 video.ir.updated
And 断开 WS 的客户端可通过重新查询获得同一真值
```

#### AC-06 无 TTS 时合成明确使用估算词表

```gherkin
Given 当前未注入 TTS/Aligner
And 用户选择有效剧本、listicle 模板和 ink 主题
When 用户执行剧本合成
Then 系统生成完整可校验 IR 和卡片窗口
And 响应包含 words_source="estimated"
And 不把词表描述为真实语音对齐
```

#### AC-07 重新合成不静默丢失音频

```gherkin
Given 项目已经挂载 voice 和 BGM
When 用户使用新剧本重新合成且新产物未自带音频
Then 新 IR 保留 voice 和 BGM
And 若 voice 更长，系统延长总时长和末尾窗口以避免黑尾
```

#### AC-08 非法输入在提交前给出字段错误

```gherkin
Given 用户输入空剧本、未知模板、非法 easing 或未注册素材 key
When 用户分别提交合成或编辑
Then 系统返回对应 400 错误和可操作字段信息
And 不提交本次项目变更
```

#### AC-09 素材渠道、类型和归属受控

```gherkin
Given 一个合法项目
When 用户通过 REST 上传超过 50 MiB 的文件、通过 MCP 上传超过 700 KiB 的文件、或上传伪造 PNG
Then 系统分别拒绝并返回对应素材错误
When 用户引用另一个工作区的真实素材 key
Then 系统仍拒绝该 IR 引用
```

#### AC-10 Node Package 双哈希和绑定必须一致

```gherkin
Given 一个 protocol 9、profile reference-svg-v9@1 的 Node Package
When Manifest 的 bundleHash、bundleBytesSha256、资产/字体绑定或工作区 key 被篡改
Then 系统拒绝上传或加载并给出具体校验原因
And 不把包写入项目
```

#### AC-11 节点使用原生 viewport 和半开窗口

```gherkin
Given 一个合法节点包，frameCount=90、FPS=30、viewport=960×540
When Agent 以 atFrame=30 嵌入节点
Then 节点宿主窗口为 [30,120)
And 第 30 帧可见且局部帧为 0
And 节点不得使用普通 startFrame/endFrame 或宿主动画
```

#### AC-12 节点能力按 profile 接受、降级或拒绝

```gherkin
Given 一个含合法 line-boil 声明的节点包
When 上传该包
Then 系统接受并返回 degraded=["line-boil"]
When 上传要求 video-frame-sampling 或 video-playback 的包
Then 系统明确拒绝且不静默忽略能力
```

#### AC-13 VideoArtifact 不能冒充 Node Bundle

```gherkin
Given 一个合法的 VideoArtifact 1 多场景文件
When 调用方将它作为 ArtifactBundle 上传
Then 系统按 Node Bundle 契约拒绝
And 不创建多场景 Go 项目或渲染任务
```

#### AC-14 Inspect 暴露锚点真值

```gherkin
Given 项目包含 exact、same_text、nearest、missing 等锚点状态
When Agent 调用 video_inspect
Then 系统返回当前 IR、项目版本和每个锚点的解析原因
And 无需启动 Chrome 或消耗渲染配额
```

#### AC-15 编码前预览与正式投影同源

```gherkin
Given 一个可渲染项目和可用 capx
When Agent 请求单帧或 2–6 帧预览
Then 系统使用与正式渲染相同的 Projector
And 返回真实 PNG、帧号、尺寸及必要的 frame_clamped 标记
And 不使用最终 MP4 或网络外部资源替代
```

#### AC-16 预览缓存不跨项目或租户串图

```gherkin
Given 两个项目具有相同 version、frame、尺寸和 FPS
When 分别生成预览
Then 缓存 key 仍因租户/项目 scope 或 HTML digest 不同而隔离
And 任何后续 IR 变化都不会命中旧画面缓存
```

#### AC-17 无 capx 时不产生渲染副作用

```gherkin
Given capx 未编译、未启用或 Chrome/ffmpeg 任一不可用
When 用户请求编码前截图
Then 系统返回 E_NOT_CONFIGURED，Inspect 仍可使用
When 用户提交正式渲染
Then 系统返回 E_NOT_CONFIGURED
And 不扣配额、不创建 render 行、不创建 River job
```

#### AC-18 渲染基于快照并报告进度

```gherkin
Given 用户在版本 5 提交渲染并成功入队
When 用户随后把项目编辑到版本 6
Then Worker 仍执行版本 5 的 IR snapshot
And 状态按 queued→running→succeeded/failed/interrupted 变化
And 进度每 15 帧及最后一帧更新
```

#### AC-19 重复提交不重复扣费

```gherkin
Given 一次携带 submission key K 的成功渲染提交
When 网络重试或 Agent 用同一 K 再次提交
Then 系统返回首次 render
And 配额只扣一次，River 只存在一个逻辑提交
```

#### AC-20 用户取消是显式操作

```gherkin
Given 一个 queued 或 running 渲染
When 有 render 权限的用户执行取消
Then 状态变为 interrupted
And 同进程浏览器工作被取消且原周期配额释放一次
When 用户仅关闭 Studio 页面而未执行取消
Then 渲染不因此自动停止
```

#### AC-21 member 不能通过快捷工具绕过 render 权限

```gherkin
Given member 具有 video:read 和 video:write，但没有 video:render
When member 调用 video_render 或 video_generate_video 的渲染阶段
Then 系统返回 403
And 不扣除渲染配额
And member 的项目编辑和编码前预览权限不被误判为渲染权限
```

#### AC-22 文件访问需要资源所有权

```gherkin
Given 一个知道完整 storage key 的调用方
When key 属于其他工作区、未登记或其项目已删除
Then 系统不返回文件字节并采用不可访问语义
When 调用方有权访问本地 MP4
Then 系统支持授权下载及 Range/HEAD
```

#### AC-23 失败与恢复只补偿一次且落到原周期

```gherkin
Given 渲染在原 quota_period 已扣费
When Worker 失败、用户取消、orphan sweep 和 Reconciler 竞争处理同一行
Then 只有 release claim 的获胜者释放配额
And 释放目标是原 quota_period 而不是处理时月份
And 后续重试不得重复释放或复活终态
```

#### AC-24 快捷工具等待超时不伪报终态

```gherkin
Given video_generate_video 已提交渲染且 wait=true
When 轮询约 10 分钟后任务仍在执行
Then 工具返回 stage="poll_timeout"、当前状态和 render_id
And 不返回 output_url，也不把任务标记为失败或成功
```

#### AC-25 音频缺失不得无声成功

```gherkin
Given IR 声明了 voice 或 BGM
When Worker 无法从 storagex 读取该音轨
Then 渲染失败并记录原因
And 不交付一个标记为 succeeded 的无声 MP4
```

#### AC-26 字幕降级可见且不改成功真值

```gherkin
Given 用户请求 burn 字幕但本机 ffmpeg 无 libass
When 其他渲染步骤成功
Then 系统交付带 mov_text 软字幕的视频
And 记录 burn→soft 降级 note
And render 状态为 succeeded 而不是 failed
```

#### AC-27 成品验帧来自最终 MP4

```gherkin
Given 一个 succeeded 渲染和最终 output.mp4
When Agent 请求 2–6 个 time_sec 的成品帧
Then 系统从最终 MP4 用 ffmpeg 抽帧
And 返回的画面可反映编码、字幕烧录和压缩结果
And 不复用编码前预览缓存
```

#### AC-28 活跃渲染阻止项目删除

```gherkin
Given 项目存在 queued、running 或 interrupted 的关联渲染
When 用户删除项目
Then 系统返回 409 E_VIDEO_RENDER_ACTIVE
And 项目及其授权记录保留，等待完成或取消后再删除
```

---

## 10. 领域模型规格

模型表描述产品边界上的逻辑字段。`optional` 表示可省略；空字符串、空集合和字段省略是不同状态，不得混用。

### 10.1 VideoProject

| Property | Type | 规则 |
|---|---|---|
| `id` | `UUID` | 项目唯一标识 |
| `workspace_id` | `UUID` | 所属工作区 |
| `title` | `String` | trim 后 1–200 字符 |
| `ir` | `IRObject` | 完整编辑真值；列表摘要可不返回 |
| `version` | `Int` | 从 1 开始，每次成功 IR 变更递增 |
| `script` | `String` | 遗留读取投影，当前通常为空；编辑真值必须使用 `ir.script` |
| `created_by` | `String` | 创建者用户 ID |
| `updated_by` | `String` | 最近变更者用户 ID |
| `created_at` | `Date`（ISO8601 String） | 创建时间 |
| `updated_at` | `Date`（ISO8601 String） | 最近变更时间 |

项目列表摘要只要求 `id/title/version/updated_at`；完整读取返回 `project/ir/version` 结构。`video_project.script` 已从数据库移除，见 `example/cmd/app/migrations/1010_video_drop_script_column.up.sql`，因此不得以顶层 `script` 替代 `ir.script`。

### 10.2 IR

| Property | Type | 规则 |
|---|---|---|
| `schemaVersion` | `Int` | 当前固定为 1，不是项目版本 |
| `meta` | `MetaObject` | 画布、FPS 和时长 |
| `script` | `String` | 完整剧本，最多 5000 字 |
| `words` | `[Word]` | 词表；Go 零值可能序列化为 null，客户端按空集合处理 |
| `effects` | `[Effect]` | 效果；Go 零值可能序列化为 null，客户端按空集合处理 |
| `elements` | `[Element]` | 原生元素和语义节点；Go 零值处理同上 |
| `fontAssets` | `[FontAsset]`（optional） | 品牌字体注册表，最多 16 |
| `beats` | `BeatGridObject`（optional） | BPM、相位和命名 moments |
| `audio` | `AudioObject`（optional） | voice/BGM 两轨 |

### 10.3 Meta

| Property | Type | 规则 |
|---|---|---|
| `fps` | `Int` | 18/20/24/25/30/50/60；输入 0 时默认 30 |
| `width` | `Int` | 项目 IR 每边 360–2160 |
| `height` | `Int` | 项目 IR 每边 360–2160 |
| `durationSec` | `Float` | >0 且 ≤600 秒；voice 可进一步延长有效帧数 |

渲染参数覆盖与 IR 使用不同尺寸规则：`RenderParams.width/height` 每边 64–4096，显式给出的总像素不超过 4096×4096，见 `example/internal/video/app/service.go:144`。

### 10.4 Word

| Property | Type | 规则 |
|---|---|---|
| `index` | `Int` | 词表顺序索引 |
| `text` | `String` | 原始文本单元 |
| `start` | `Float` | 开始秒，≥0 |
| `end` | `Float` | 结束秒，必须大于 start；相邻词不重叠 |
| `source` | `Enum` | `tts / aligner / manual / estimated` |

### 10.5 Element

| Property | Type | 规则 |
|---|---|---|
| `id` | `String` | 项目内唯一元素 ID |
| `type` | `Enum` | `image / text / shape / node` |
| `src` | `StorageKey`（optional） | image 的工作区内素材 key |
| `text` | `String`（optional） | 文本内容 |
| `x/y/w/h` | `Float` | 画布坐标和尺寸；node 必须为原生 viewport |
| `z` | `Int` | 层级 |
| `color/fontSize` | `String / Float`（optional） | 基础颜色与字号 |
| `startFrame/endFrame` | `Int`（optional） | 普通元素闭区间窗口；node 禁止使用 |
| `transformOrigin` | `String`（optional） | 受限 CSS transform-origin |
| `clip` | `ClipObject`（optional） | 固定相机窗口 |
| `mixBlendMode` | `Enum`（optional） | 允许的 CSS 混合模式 |
| `fontFamily/fontWeight` | `String / Float`（optional） | 已注册字体与字重 |
| `letterSpacing/lineHeight` | `Float`（optional） | 字距和行高 |
| `textAlign` | `Enum`（optional） | `left / center / right` |
| `strokeColor/strokeWidth` | `String / Float`（optional） | 文本描边或形状边框，须成对 |
| `textShadow` | `TextShadowObject`（optional） | 单个阴影/辉光声明 |
| `textGradient` | `GradientObject`（optional） | 渐变文字，不能与文字描边混用 |
| `textReveal` | `TextRevealObject`（optional） | 逐词/逐字入场编排 |
| `opacity` | `Float`（optional） | 0–1；零值缺省语义见代码，不用它表达所有隐藏场景 |
| `radius` | `Float`（optional） | 形状圆角；指针字段允许显式 0 |
| `gradient` | `GradientObject`（optional） | 形状渐变填充，最多 8 个色标 |
| `node` | `NodeRefObject`（optional） | type=node 时必填，其他类型不得携带 |
| `animations` | `[ElementAnimation]`（optional） | 每元素最多 32；node 禁止宿主动画 |

### 10.6 NodeRef

| Property | Type | 规则 |
|---|---|---|
| `manifestKey` | `StorageKey` | `video/<ws>/nodes/<hash>.manifest.json` |
| `bundleKey` | `StorageKey` | `video/<ws>/nodes/<hash>.bundle.json` |
| `bundleHash` | `SHA256Hex` | canonical semantic hash |
| `bundleBytesSha256` | `SHA256Hex` | 实际 bundle 字节 hash |
| `atFrame` | `Int`（optional） | 宿主开始帧；与 atBeat 二选一 |
| `atBeat` | `BeatRefObject`（optional） | 节拍锚；与 atFrame 二选一 |
| `frameCount` | `Int` | 正整数，决定 `[S,S+N)` |
| `fps` | `Int` | 正整数，必须与 `ir.meta.fps` 一致 |
| `viewportW/viewportH` | `Float` | 原生节点尺寸 |
| `assets` | `[NodeAssetBinding]`（optional） | JSON 可省略，但每个 Artifact 资产必须恰好一个绑定 |
| `fonts` | `[NodeFontBinding]`（optional） | JSON 可省略，但每个 Artifact 字体必须恰好一个绑定 |

### 10.7 RenderParams

| Property | Type | 规则 |
|---|---|---|
| `fps` | `Int`（optional） | **输出采样率**，取值 18/20/24/25/30/50/60；0/省略表示继承项目 FPS。fps 只改变 capx 的采样与编码频率（输出帧数 = 有效时长 × 输出 fps，向上取整；同一 3 秒片子在 24/30/60fps 下分别为 72/90/180 帧），**不重定时**：IR 与节点的内部时间语义（动画进度、节点窗口、节拍）不随 fps 改变，输出时长不变；让节点加速/减速必须重新走 SceneSpec 编译，不存在"调 fps 变快变慢"的路径 |
| `width` | `Int`（optional） | 0/省略表示继承；否则 64–4096 |
| `height` | `Int`（optional） | 0/省略表示继承；否则 64–4096 |
| `burn_subtitles` | `Bool`（optional，输入） | 旧兼容字段；规范化响应中始终出现 |
| `subtitle_mode` | `Enum`（optional） | `burn / soft / none`，优先于旧字段推导 |
| `bgm_volume` | `Float`（optional） | 0–1；覆盖 IR BGM 音量 |

### 10.8 VideoRender

| Property | Type | 规则 |
|---|---|---|
| `id` | `UUID` | 渲染 ID |
| `project_id` | `UUID` | 来源项目 |
| `workspace_id` | `UUID` | 工作区 |
| `status` | `Enum` | `queued / running / succeeded / failed / interrupted` |
| `params` | `RenderParamsObject` | 已规范化执行参数 |
| `frames_done` | `Int` | 已完成帧数 |
| `frames_total` | `Int` | 快照总帧数 |
| `output_key` | `String` | 成功时为存储 key；未产出时为空字符串 |
| `output_url` | `RelativeURL`（optional） | 有 output_key 时派生 |
| `thumb_url` | `RelativeURL`（optional） | 有 output_key 时派生；不保证缩略图物理存在 |
| `error` | `String` | 失败/中断原因，或成功时的非致命降级 note |
| `created_by` | `String` | 提交者 |
| `created_at` | `Date`（ISO8601 String） | 提交时间 |
| `updated_at` | `Date`（ISO8601 String） | 最近状态时间 |
| `finished_at` | `Date`（ISO8601 String，optional） | 终结时间；未完成时省略 |

### 10.9 VideoAsset

| Property | Type | 规则 |
|---|---|---|
| `id` | `UUID` | 资产登记 ID |
| `workspace_id` | `UUID` | 工作区 |
| `project_id` | `UUID` | 所属项目 |
| `key` | `StorageKey` | 全局唯一内容寻址 key |
| `kind` | `Enum` | `image / audio / font` |
| `bytes` | `Int64` | 原始字节数 |
| `sha256` | `SHA256Hex` | 原始内容哈希 |
| `content_type` | `MIME` | 已验证类型 |
| `created_at` | `Date`（ISO8601 String） | 登记时间 |

### 10.10 NodeIngestResult

| Property | Type | 规则 |
|---|---|---|
| `manifestKey` | `StorageKey` | 服务端派生 key |
| `bundleKey` | `StorageKey` | 服务端派生 key |
| `bundleHash` | `SHA256Hex` | 语义身份 |
| `frameCount` | `Int` | 节点帧数 |
| `viewportW/viewportH` | `Float` | 原生 viewport |
| `nodeId` | `String` | 节点逻辑 ID |
| `background` | `Enum` | `page / transparent` |
| `degraded` | `[String]`（optional） | 有降级时出现，如 `["line-boil"]` |
| `alreadyExisted` | `Bool` | 相同内容是否已存在且未重复写入 |

### 10.11 Template、Theme 与 CardInfo

**Template**

| Property | Type |
|---|---|
| `key` | `Enum`：cover/listicle/feature/chart/quote/endcard |
| `name` | `String` |
| `description` | `String` |
| `canvas_w/canvas_h` | `Int` |
| `fps` | `Int` |
| `safe_margin` | `Int` |
| `layout` | `String`，供 Agent 选择版式的结构摘要 |

**Theme**

| Property | Type |
|---|---|
| `key` | `Enum`：ink/midnight/vigoro/pastel |
| `name` | `String` |
| `bg/fg/accent/muted` | `HexColor` |
| `font_scale` | `Float`，内置当前均为 1.0 |

**CardInfo**

| Property | Type |
|---|---|
| `role` | `String`，卡片角色/版式 |
| `title` | `String`，卡片摘要标题 |

---

## 11. 核心 Payload Contracts

以下 JSON 是产品边界示例，字段名和状态码以当前代码为准。示例 ID 仅作形状说明。

### 11.1 创建项目

**Request**

`POST /api/video/projects`

```json
{
  "title": "产品三分钟介绍"
}
```

**201 RESPONSE**

```json
{
  "id": "6b3a7284-96f2-4e56-a6c5-bf3640d65d31",
  "workspace_id": "a1e09385-012b-4f4b-a4cc-33f038f98a10",
  "title": "产品三分钟介绍",
  "script": "",
  "ir": {
    "schemaVersion": 1,
    "meta": {
      "fps": 30,
      "width": 1080,
      "height": 1920,
      "durationSec": 10
    },
    "script": "",
    "words": null,
    "effects": null,
    "elements": null
  },
  "version": 1,
  "created_by": "user_123",
  "updated_by": "user_123",
  "created_at": "2026-12-03T10:00:00Z",
  "updated_at": "2026-12-03T10:00:00Z"
}
```

客户端应把 IR 中的 null 集合规范化为空集合；顶层遗留 `script` 不作为编辑真值。

### 11.2 剧本合成

**完整请求**

`POST /api/video/projects/{id}/compose`

```json
{
  "script": "三个理由选择视频工作室\n\n第一，创作和预览在同一个项目。\n第二，Agent 可以看见每一帧。\n第三，渲染成本清晰可控。",
  "template": "listicle",
  "theme": "ink",
  "expected_version": 1,
  "motion": {
    "enter": "fadeIn",
    "exit": "dissolveOut"
  }
}
```

**最小请求示例**（省略 expected version 和 motion）

```json
{
  "script": "三个理由选择视频工作室\n\n第一，创作和预览在同一个项目。\n第二，Agent 可以看见每一帧。\n第三，渲染成本清晰可控。",
  "template": "listicle",
  "theme": "ink"
}
```

**200 RESPONSE**（无 resolutions 时省略该字段）

```json
{
  "version": 2,
  "cards": [
    {
      "role": "cover",
      "title": "三个理由选择视频工作室"
    },
    {
      "role": "listicle",
      "title": "第一，创作和预览在同一个项目。"
    },
    {
      "role": "endcard",
      "title": "第三，渲染成本清晰可控。"
    }
  ],
  "words_source": "estimated"
}
```

### 11.3 上传素材

**Request**

`POST /api/video/assets`，`multipart/form-data`，包含 `project_id` 与 `file`。

**201 RESPONSE**

```json
{
  "key": "video/a1e09385-012b-4f4b-a4cc-33f038f98a10/assets/6b3a7284-96f2-4e56-a6c5-bf3640d65d31/2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824.png",
  "url": "/api/video/files/video/a1e09385-012b-4f4b-a4cc-33f038f98a10/assets/6b3a7284-96f2-4e56-a6c5-bf3640d65d31/2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824.png",
  "size": 182340
}
```

该 URL 不是公开链接，仍要求相同身份、工作区和资源所有权。

### 11.4 上传语义节点包

**Request**

`POST /api/video/nodes`，`multipart/form-data`，恰好包含 `manifest` 和 `bundle` 两个文件 part。

**201 RESPONSE：带显式降级**

```json
{
  "manifestKey": "video/a1e09385-012b-4f4b-a4cc-33f038f98a10/nodes/9b2d0f0ae0e49ad18b35817c61f53ae5b6e645f06c8e54208e13d0b6ee82bd2a.manifest.json",
  "bundleKey": "video/a1e09385-012b-4f4b-a4cc-33f038f98a10/nodes/9b2d0f0ae0e49ad18b35817c61f53ae5b6e645f06c8e54208e13d0b6ee82bd2a.bundle.json",
  "bundleHash": "9b2d0f0ae0e49ad18b35817c61f53ae5b6e645f06c8e54208e13d0b6ee82bd2a",
  "frameCount": 90,
  "viewportW": 960,
  "viewportH": 540,
  "nodeId": "capability-map",
  "background": "transparent",
  "degraded": ["line-boil"],
  "alreadyExisted": false
}
```

**201 RESPONSE：相同内容已存在，无降级字段**

```json
{
  "manifestKey": "video/a1e09385-012b-4f4b-a4cc-33f038f98a10/nodes/9b2d0f0ae0e49ad18b35817c61f53ae5b6e645f06c8e54208e13d0b6ee82bd2a.manifest.json",
  "bundleKey": "video/a1e09385-012b-4f4b-a4cc-33f038f98a10/nodes/9b2d0f0ae0e49ad18b35817c61f53ae5b6e645f06c8e54208e13d0b6ee82bd2a.bundle.json",
  "bundleHash": "9b2d0f0ae0e49ad18b35817c61f53ae5b6e645f06c8e54208e13d0b6ee82bd2a",
  "frameCount": 90,
  "viewportW": 960,
  "viewportH": 540,
  "nodeId": "capability-map",
  "background": "transparent",
  "alreadyExisted": true
}
```

### 11.5 提交渲染

**Request**

`POST /api/video/projects/{id}/renders`

Header：`Idempotency-Key: launch-product-video-v1`

```json
{
  "params": {
    "subtitle_mode": "soft",
    "bgm_volume": 0.25
  },
  "expected_version": 2
}
```

**201 RESPONSE：queued，output_url/thumb_url/finished_at 省略**

```json
{
  "id": "c6f7e3b8-95a1-4b6c-b5e3-41f7ebdc02ac",
  "project_id": "6b3a7284-96f2-4e56-a6c5-bf3640d65d31",
  "workspace_id": "a1e09385-012b-4f4b-a4cc-33f038f98a10",
  "status": "queued",
  "params": {
    "fps": 30,
    "width": 1080,
    "height": 1920,
    "burn_subtitles": false,
    "subtitle_mode": "soft",
    "bgm_volume": 0.25
  },
  "frames_done": 0,
  "frames_total": 300,
  "output_key": "",
  "error": "",
  "created_by": "user_123",
  "created_at": "2026-12-03T10:10:00Z",
  "updated_at": "2026-12-03T10:10:00Z"
}
```

### 11.6 查询成功渲染

`GET /api/video/renders/{id}`

**200 RESPONSE**

```json
{
  "id": "c6f7e3b8-95a1-4b6c-b5e3-41f7ebdc02ac",
  "project_id": "6b3a7284-96f2-4e56-a6c5-bf3640d65d31",
  "workspace_id": "a1e09385-012b-4f4b-a4cc-33f038f98a10",
  "status": "succeeded",
  "params": {
    "fps": 30,
    "width": 1080,
    "height": 1920,
    "burn_subtitles": false,
    "subtitle_mode": "soft",
    "bgm_volume": 0.25
  },
  "frames_done": 300,
  "frames_total": 300,
  "output_key": "video/a1e09385-012b-4f4b-a4cc-33f038f98a10/renders/c6f7e3b8-95a1-4b6c-b5e3-41f7ebdc02ac/output.mp4",
  "output_url": "/api/video/files/video/a1e09385-012b-4f4b-a4cc-33f038f98a10/renders/c6f7e3b8-95a1-4b6c-b5e3-41f7ebdc02ac/output.mp4",
  "thumb_url": "/api/video/files/video/a1e09385-012b-4f4b-a4cc-33f038f98a10/renders/c6f7e3b8-95a1-4b6c-b5e3-41f7ebdc02ac/thumb.png",
  "error": "",
  "created_by": "user_123",
  "created_at": "2026-12-03T10:10:00Z",
  "updated_at": "2026-12-03T10:12:00Z",
  "finished_at": "2026-12-03T10:12:00Z"
}
```

### 11.7 标准错误结构

错误 body's `details` 仅在存在时出现；通常错误码和 message 已足够。

**409 RESPONSE**

```json
{
  "error": "E_VIDEO_VERSION_CONFLICT",
  "message": "expected version mismatch (current 4)"
}
```

**400 RESPONSE**

```json
{
  "error": "E_VIDEO_IR_INVALID",
  "message": "elements[0].src: asset not registered (upload via video_upload_asset / POST /api/video/assets first)"
}
```

**503 RESPONSE**

```json
{
  "error": "E_NOT_CONFIGURED",
  "message": "render capability not configured"
}
```

结构来源：`platform/webx/respond.go:14`。产品 UI 应优先依据 `error` 分支，不要解析自然语言 message 判断业务类型。

### 11.8 文件下载

`GET /api/video/files/{key...}`

- 授权本地完整读取：`200 RESPONSE`，正文为实际文件字节。
- 合法 Range：`206 RESPONSE`，正文为请求区间，支持 MP4 拖动。
- HEAD：返回与 GET 对应的元信息，不返回正文。
- 未授权、未登记、跨工作区或不存在：不可访问，不返回文件字节。
- SVG/HTML：`Content-Disposition: attachment`。
- 当前本地响应缓存：`Cache-Control: private, max-age=300`，并带 `X-Content-Type-Options: nosniff`。

---

## 12. 错误、空态与降级的产品表达

### 12.1 错误码与用户动作

| 错误/状态 | 典型原因 | 产品应引导的动作 |
|---|---|---|
| `E_VIDEO_PROJECT_NOT_FOUND` | 项目不存在、ID 非法或不可访问 | 返回项目列表；不要引导重复创建同名项目 |
| `E_VIDEO_RENDER_NOT_FOUND` | 渲染不存在或不可访问 | 刷新渲染历史 |
| `E_VIDEO_VERSION_CONFLICT` | 其他入口已修改项目 | 获取最新 IR 和版本，重新应用修改；禁止强制覆盖 |
| `E_VIDEO_IR_INVALID` | 字段、引用、窗口、资源或上限不合法 | 按 message 中字段路径修正；不要只显示“保存失败” |
| `E_VIDEO_RENDER_PARAMS_INVALID` | FPS、尺寸、面积、音量不合法 | 修正渲染参数后重试 |
| `E_VIDEO_ANCHOR_NOT_FOUND` | 词锚找不到 | 修改剧本/词表或重新选择锚点 |
| `E_VIDEO_ASSET_TOO_LARGE` | 渠道大小超限 | 大文件改用 REST multipart，或压缩素材 |
| `E_VIDEO_ASSET_UNSUPPORTED` | MIME 不允许或伪造文件头 | 转换到支持格式，确保扩展名/声明与内容一致 |
| `E_VIDEO_NODE_PACKAGE_INVALID` | 协议、hash、profile、结构、绑定或 key 不合法 | 重新导出并重传；不要手工修改 hash 尝试绕过 |
| `E_NOT_CONFIGURED` | capx/合成器/存储未配置 | 继续编辑和 Inspect；联系运维启用能力后再渲染 |
| `E_QUOTA_EXCEEDED` | 当前周期渲染额度不足 | 等待下一周期或联系管理员，不要换幂等键重复尝试 |
| `E_FORBIDDEN` | 非成员、PAT scope 不足或角色不允许 | 切换工作区、调整 scope 或请求角色授权 |
| `E_VIDEO_RENDER_ACTIVE` | 项目仍有活跃/待恢复渲染 | 等待终态或先取消，再删除项目 |
| `E_VIDEO_RENDER_NOT_CANCELLABLE` | 渲染已终结或不可取消 | 刷新状态，不重复取消 |
| `poll_timeout` | 快捷工具等待达到 10 分钟 | 使用 render_id 继续查询；不是渲染失败 |

### 12.2 空态规则

| 空态 | 产品语义 |
|---|---|
| 无项目 | 200 空列表，展示“创建第一个视频项目” |
| 无渲染历史 | 200 `{items:[]}`，展示“尚未提交渲染” |
| 无素材 | 200 空集合，引导上传，不是项目不存在 |
| 无模板/主题（组合器未接线时） | 200 空目录；禁用相应选择并提示能力未配置 |
| 无词表 | 合法空集合；无词剧本不能伪造词锚，显式帧/节拍仍可使用 |
| 无字幕词或 subtitle_mode=none | 不生成 SRT，正常出片 |
| 无 output_key | 渲染尚未产出，下载和成品验帧不可用 |
| 无缩略图 | 主 MP4 仍可成功；缩略图区域显示不可用而不是 404 错误图标循环 |

### 12.3 降级展示规则

- `words_source=estimated` 必须可查，Agent 应把它作为视觉/时间评审依据，而非隐藏。
- Node ingest 的 `degraded` 必须保留到审计和用户反馈；静态 line-boil 不等于原生沸腾。
- burn→soft 必须留下日志、审计和 WS note；成功状态与降级事实同时成立。
- capx 不可用必须是结构化错误，不得以黑帧、空白 PNG 或永远 queued 代替。
- 没有真实 TTS/Aligner 时，不得通过文案暗示“AI 已完成语音对齐”。

---

## 13. 非功能需求

### 13.1 安全与隐私

| ID | 要求 | 验收方式 |
|---|---|---|
| NFR-SEC-01 | 所有项目/渲染/资产 SQL 必须带工作区边界，跨租户 ID 不得泄露存在性 | 多租户集成测试 |
| NFR-SEC-02 | HTTP 与 MCP 必须同时落实身份、PAT scope、工作区角色和资源权限 | 同一操作双入口权限矩阵 |
| NFR-SEC-03 | 文件必须经过前缀、成员和所有权三层校验；删除项目后授权必须失效 | 文件访问矩阵 |
| NFR-SEC-04 | 上传必须限制大小、MIME 和 magic bytes；外部 URL 不得成为渲染源 | 伪装文件/SSRF 用例 |
| NFR-SEC-05 | Node/Artifact 只能作为数据；Go/JS 不得执行其中逻辑 | 恶意包和脚本注入用例 |
| NFR-SEC-06 | 预览必须 no-store、固定脚本 hash CSP、限制 frame ancestors；渲染文档禁止网络 | CSP header 和浏览器网络检查 |
| NFR-SEC-07 | 快照缓存必须包含租户和内容身份，不能跨项目/租户串图 | 同 version 不同项目缓存测试 |

### 13.2 可靠性与一致性

- 所有 IR 写入必须经过统一事务、完整校验和版本控制；提交前不得发送 WS。
- 渲染提交必须原子完成配额、render row、River job 和审计。
- 所有终态写入者必须遵守 guarded update 与 `released_at` 一次性补偿。
- 失败补偿必须使用原 `quota_period`，特别是跨月恢复。
- 预览、提交、下载、取消和删除必须明确区分“客户端离开”与“服务器命令已提交”。
- 数据库是真值；WS、缓存和缩略图都不是独立真值来源。

### 13.3 性能与资源边界

当前硬边界来自代码，不是营销 SLA：

| 项目 | 当前边界 |
|---|---|
| IR | 2 MiB、200 元素、每元素 32 动画、128 效果、2000 词 |
| 视频内容 | `meta.durationSec` 最长 600 秒；voice 可延长有效帧数，当前 `validateAudio` 没有独立的 voice 时长上限，发布前必须补充资源预算评审；FPS 18/20/24/25/30/50/60 |
| 渲染队列 | 默认 1 worker，可调 `CAPX_RENDER_WORKERS` |
| Chrome | 默认 warm pool 1，具有独立硬并发上限 |
| 渲染内部预算 | 5 分钟 + 1.5 秒/帧，最大 90 分钟 |
| 编码前预览 | 单次 MCP 2 分钟；批量 2–6 帧；缓存 32 张/5 分钟 |
| 素材 | REST 50 MiB；MCP 700 KiB |
| Node Package | Manifest 1 MiB、Bundle 16 MiB、资产/字体各 64 MiB、递归 16 层 |
| 列表 | 项目最多 200、项目渲染历史最多 100、项目素材最多 200 |

正式性能验收必须另建短片、典型片和长片数据集，记录首预览时间、帧/秒、峰值内存、临时磁盘和成功率；不得用这些上限推导出实际体验时延。

### 13.4 可访问性与国际化边界

- 内置主题的正文/强调对比度 ≥4.5:1、辅助文字 ≥3:1，是**视频内容模板**要求，不等于整个 Studio UI 已通过 WCAG 审核。
- CJK 字幕支持每行最多 16 个 rune、最多 2 行、单 cue 最长 6 秒，并包含行首/行尾禁则。
- 当前文档不宣称多语言 UI、屏幕阅读器完整性或浏览器兼容矩阵；这些需要独立设计/测试验收。

### 13.5 可维护性与可扩展性

- 新语义能力必须优先通过 Pack/Artifact/宿主 profile 扩展，不得让 Agent 注入脚本。
- 新 Go 原生能力必须同时更新 IR 校验、Projector/builder、预览、渲染、错误和测试。
- 任何新降级都必须定义触发条件、用户可见事实、审计和回退后行为。
- 新增“适配器存在”不等于“功能已上线”；必须有 main 接线和真实端到端验证。

---

## 14. 产品指标与埋点建议

### 14.1 北极星指标（建议）

**每周完成至少一次成功渲染、且进行过至少一次成品验帧的视频项目数。**

该指标同时衡量“出片”和“验证交付”，避免只追求渲染调用量。当前代码未证明已有对应分析报表，需另行埋点。

### 14.2 漏斗与健康指标

| 阶段 | 建议指标 | 当前目标 |
|---|---|---|
| 项目创建 | 创建成功率、有效项目创建数 | 建立基线后确定 |
| 剧本合成 | 合成成功率、estimated/tts/aligner/manual 占比、平均重合成次数 | 建立基线后确定 |
| 精细编辑 | 版本冲突率、锚点 missing 率、每项目编辑次数 | 建立基线后确定 |
| 编码前预览 | 渲染前预览覆盖率、缓存命中率、预览失败率 | 建立基线后确定 |
| 渲染提交 | 提交成功率、能力拒绝率、配额拒绝率、幂等重放率 | 建立基线后确定 |
| 渲染执行 | 终态成功率、帧/秒、P50/P95 时长、失败原因分布 | 建立基线后确定 |
| 取消/恢复 | 取消成功率、orphan/reconciler 数量、僵尸恢复时长 | 建立基线后确定 |
| 成品交付 | 下载成功率、成品验帧率、缩略图缺失率 | 建立基线后确定 |
| 成本正确性 | 重复扣费/重复释放次数 | **必须为 0** |
| 安全 | 跨租户数据读取事件 | **必须为 0** |
| 降级透明度 | 无记录静默降级事件 | **必须为 0** |

### 14.3 建议事件属性

所有产品分析事件建议携带：工作区匿名标识、项目匿名标识、入口（ui/mcp）、模板、主题、词表来源、渲染状态、帧数、错误码和降级类型。不得把剧本正文、用户素材内容、PAT 或私有 storage key 明文送入第三方分析平台。

审计事件与产品分析事件不是一回事：现有 `video.*` 审计用于合规和故障追踪，不能直接推断已具备产品分析 Dashboard。

---

## 15. 验收、发布与回滚

### 15.1 发布前必须关闭的运营检查项

1. **停止窗口评审**：当前 River JobTimeout/SoftStopTimeout 默认 95 分钟，而外层 StopWait/DrainBudget 默认约 16 分钟，必须确认并统一预期，见 `example/cmd/app/main.go:1369` 与 `example/cmd/app/main.go:1396`。
2. **能力开关评审**：确认是否接受 `PLOYKIT_MCP_ENABLED` 同时控制 MCP 与 REST 渲染；若不接受，应先拆分配置。
3. **存储生命周期评审**：明确渲染对象、Node Package、普通素材和临时文件的保留/GC 策略。
4. **外部依赖评审**：记录 Chrome、ffmpeg、libass、字体和 Node.js/tovideo 的版本及部署位置。
5. **音轨资源边界评审**：`meta.durationSec` 虽限制为 600 秒，但 voice 可延长有效帧数，`validateAudio` 当前没有独立时长上限；必须确认是否增加限制及既有数据处理策略，见 `example/internal/video/app/ir.go:1514`。
6. **权限评审**：确认 member 是否继续无 render 权限，以及自定义角色是否保持双入口一致。
7. **降级文案评审**：estimated、line-boil、burn→soft、E_NOT_CONFIGURED 必须在 UI/Agent 文档中一致。

### 15.2 必测环境矩阵

| 环境 | 必须验证 |
|---|---|
| 默认无 capx 构建 | 项目/IR/Inspect 可用；渲染与截图结构化拒绝；主服务健康 |
| capx + Chrome + ffmpeg，无 libass | 真实出片；burn→soft；成品验帧 |
| capx + Chrome + ffmpeg + libass | burn 原生烧录；与 soft/none 对照 |
| TTS/Aligner 未接线 | estimated 合成，UI/Agent 不伪报语音对齐 |
| TTS/Aligner 模拟服务（接线后） | 成功、超时、无效响应、voice 竞争变化、音频持久化 |
| 多工作区/多角色 | 项目、文件、Node、WS、渲染和 PAT scope 全部隔离 |
| WS 不可用 | 活跃渲染轮询补偿，最终状态与数据库一致 |
| 进程重启/Chrome 崩溃/任务超时 | 状态不复活、配额只补偿一次、Reconciler 能收尾 |
| 存储失败 | 上传不伪成功、音频不无声成功、输出不误标 succeeded |

### 15.3 发布策略建议

1. 先以 `CAPX_RENDER_WORKERS=1` 和 capx PoolSize=1 小流量开放。
2. 先覆盖 owner/admin 的内部创作团队，再评估是否向普通 member 开放 render。
3. 使用真实短片验证完整闭环，再逐步增加节点复杂度、片长和并发。
4. 上线初期重点观察浏览器内存、临时磁盘、帧/秒、僵尸行、配额补偿和降级率。
5. 任何协议升级都必须先验证旧 Artifact 的拒绝/迁移行为，不能静默替换内容身份。

### 15.4 回滚原则

- 回滚应用不得删除项目、渲染历史或审计记录。
- 在途渲染按实际 drain 配置完成或中断，并保证配额补偿一次。
- 新 Artifact 协议若已发布，旧宿主不得假装兼容；回滚编译器后仍应能读取旧版本已验证产物，或明确重新编译。
- 回滚到无 capx 时，产品应退回项目编辑/Inspect，而不是影响整个应用可用性。

### 15.5 当前版本 Definition of Done

- AC-01 至 AC-28 在相应环境全部有测试或真实调用证据。
- 至少一条“剧本合成 → 精细编辑 → 编码前预览 → 渲染 → 成品验帧 → 授权下载”真实链路通过。
- 至少一条“tovideo 导出 → Node 上传 → 嵌入 → 预览/渲染”真实链路通过。
- 权限、跨租户、重复提交、取消、版本冲突和失败补偿无高危缺陷。
- 所有降级都有用户/Agent 可读取的事实，未出现静默空白图或无声成功。
- 第 15.1 节运营检查项已有明确结论，而不是只引用代码注释。

---

## 16. 后续候选（非当前承诺）

| 优先级建议 | 候选方向 | 进入条件 |
|---|---|---|
| P1 | 独立 capx 开关、停止窗口统一、对象生命周期/GC | 属于生产 readiness，优先于扩大流量 |
| P1 | 第一方 TTS/Aligner 正式接线与供应商配置 | 明确供应商、成本、密钥、时延、音频资产归属和降级文案 |
| P1 | 产品分析埋点与渲染运营 Dashboard | 确认北极星指标、隐私边界和基线数据 |
| P1 | 完整空态/错误/降级 UI 文案与浏览器、可访问性矩阵 | 设计与前端共同验收 |
| P2 | VideoArtifact 与 Go IR 的整片互操作 | 先决定映射还是独立宿主；不得直接复用 Node 上传冒充支持 |
| P2 | 远程渲染、共享对象存储、跨实例即时取消与共享缓存 | 多实例架构方案、资源调度和数据一致性验证 |
| P2 | 项目版本历史、差异比较与回收站 | 明确版本保留、恢复、存储成本和权限 |
| P2 | 更多语义包和跨宿主 golden 覆盖 | 每个宿主显式声明支持/降级/拒绝 |
| P3 | 多格式导出、更丰富的时间线编辑、实时协同编辑 | 新产品需求与性能/交互设计，不从当前代码推导 |
| P3 | 在线 AI 剧本/素材生成服务 | 独立模型、内容安全、成本和供应商方案 |

---

## 17. 需求追踪与维护

### 17.1 需求到代码/测试的映射

| 需求域 | 当前代码证据 | 已有验证资产（本次未重跑） |
|---|---|---|
| 项目与版本 | `example/internal/video/app/service.go:385` | `example/internal/video/app/service_test.go`、`example/internal/video/app/service_db_test.go` |
| 剧本合成 | `example/internal/video/app/compose.go:208`、`example/internal/video/app/scriptgen/compose.go:178` | `example/internal/video/app/compose_test.go`、`example/internal/video/app/scriptgen/compose_test.go` |
| 模板与主题 | `example/internal/video/app/template/template.go:45`、`example/internal/video/app/template/layout.go:44` | `example/internal/video/app/template/template_test.go` |
| 动效配方 | `example/internal/video/app/effects/effects.go:114`、`example/internal/video/app/effects/expand.go:52` | `example/internal/video/app/effects/effects_test.go` |
| 素材与文件权限 | `example/internal/video/app/service.go:1688`、`example/internal/video/adapters/http/routes.go:308` | `example/internal/video/adapters/http/routes_test.go` |
| Node 上传与校验 | `example/internal/video/app/node_ingest.go:93`、`example/internal/video/app/node_package.go:190` | `example/internal/video/app/node_ingest_test.go`、`example/internal/video/app/node_package_test.go` |
| Node 浏览器消费 | `example/internal/video/app/node-consumer.js:271` | `example/internal/video/app/node_consumer_test.go`、`example/internal/video/app/shared_canonical_vectors_test.go` |
| tovideo 编译与 Pack | `tovideo/node-compiler/src/compiler/node.ts:112`、`tovideo/node-pack-sdk/src/compose.ts:313` | tovideo 各包测试与 `npm run verify:boundaries` |
| 预览与缓存 | `example/internal/video/render/snapshot.go:154`、`example/internal/video/app/projector.go:227` | `example/internal/video/render/snapshot_bridge_test.go` |
| 提交与幂等 | `example/internal/video/app/service.go:1344`、`example/cmd/app/migrations/1009_video_render_idem.up.sql:8` | `example/internal/video/app/service_db_test.go` |
| Worker 与配额补偿 | `example/internal/video/render/worker.go:169`、`example/internal/video/render/store.go:55` | `example/internal/video/render/worker_test.go` |
| 取消与恢复 | `example/internal/video/render/cancel.go:43`、`example/internal/video/render/reconciler.go:154` | `example/internal/video/render/reconciler_test.go` |
| 字幕与出片 | `example/internal/video/render/render_pipeline.go:104`、`example/internal/video/app/subtitle.go:121` | `example/internal/video/render/render_pipeline_subtitle_test.go` |
| MCP 双入口权限 | `example/internal/video/adapters/mcp/tools.go:115`、`example/internal/video/app/service.go:329` | `example/internal/video/adapters/mcp/tools_test.go`、`example/internal/video/adapters/mcp/node_tools_test.go` |

### 17.2 待产品负责人确认的开放决策

这些决策不影响本文描述代码现状，但影响下一版本排期：

1. 北极星指标的统计周期、目标值和报表负责人。
2. 正式浏览器兼容矩阵、移动端可用性和 Studio UI 可访问性等级。
3. TTS/Aligner 供应商、语言、音色、成本与数据出境要求。
4. 项目/素材/成片/Node Package 的保留期限和回收站需求。
5. member 是否始终无 render 权限，还是按套餐开放。
6. capx 与 MCP 是否拆分开关，以及停止窗口的目标值。
7. 是否投入 VideoArtifact 整片互操作，还是保持 Node 级集成。
8. 是否从单实例本地渲染升级为共享存储和远程渲染池。

### 17.3 文档维护规则

1. 新功能进入当前版本前，必须移出“候选”，补齐用户、数据、主路径、错误路径、取消路径和验收场景。
2. 修改权限、协议、状态机、配额、默认限制或降级时，必须同步更新本文，不得只更新架构文档。
3. 新适配器只有在 main 接线并完成真实场景后，才能从“未接线”改为“基线”或“条件可用”。
4. 每次发布前复核第 15 章，确保文档中的“已实现”均有当前代码和验证证据。
5. 产品文档只定义 WHAT 和验收规则；模块依赖、协议细节和部署内部结构由 C4 文档承接。


### UC-11 组件化创作闭环（remediation Task 19 批验收用例）

| # | 场景 | 验收 |
|---|---|---|
| UC-11a | Agent 用 video_plan_scene 提交 SceneSpec | 降低为 IR 且 spec+IR 同事务落库；手动语义修改（placement X=333）在换肤 Recompose 后存活 |
| UC-11b | 同一 Source 双风格/双视口编译 | variantHash 随 style/viewport/fps 变化；sourceHash 恒定；字节级确定性（同输入两次编译一致） |
| UC-11c | raw IR 修改后 Recompose | 409 E_SCENE_SOURCE_CONFLICT；Adopt 后可重编译且不丢稿 |
| UC-11d | 节点公开事件驱动原生元素 | `hero.enter.start +2` 帧级精确（实渲）；未公开事件/越界/错误 boundary 全部字段级拒绝 |
| UC-11e | HostTransform 运镜 | translate/opacity/uniform scale 任意 seek 顺序像素一致；scale 中心不漂移；profile 未声明能力拒绝 |
| UC-11f | 多段 TempoMap 变拍 | 单 IR 双段（120→150 BPM）转场帧精确；不再分 IR/MP4 concat |
| UC-11g | 评审门 | 编译产物 born draft；FAIL 不可发布且不可被文本理由覆盖；WARN 需显式理由并持久化 |
| UC-11h | 单包导入导出 | 解码复算每个内联字节；重派生 tenant key/新 ID；bundleHash 跨工作区不变；导入回 draft |
| UC-11i | 节点预算 | 33 实例写入即拒（E_VIDEO_NODE_BUDGET_EXCEEDED），Chrome 启动前 |
| UC-11j | 组件库 21 条目（基线 20 + `chart@1` 已批范围扩展：批准记录在 manifest 的 `scope.approvedExtensions`，`--strict` 在存在未批扩展时失败） | verify 全矩阵真实编译 **146/146**（node/free-scene 走 TS 编译器，native 走 Go 宿主真管线并出证据；r3 T3-06 起 native 条目声明并实编 **portrait + landscape 两块画布**，同一模板换画布重排）；每个变体有证据集与 sha256；**视觉验收是独立的一列**：`visual-verdicts.json` 记录结论并绑定证据，`--strict` 要求全部 reviewed-pass。2026-12-05 字阶整改后：node 条目用 `ink@2` / `midnight@2`（`typography.scale` = 2.0）；r3 后 native 车道消费 StyleProfile token（颜色/字阶/字重/行高/背景/安全边距，像素测试钉住），视觉复审结论见 README「视觉验收现状」。性能报告分三类成本（参考渲染 / 预览证据 / 完整 MP4）并带显式预算（r3 T3-11）。已知限制（bar-chart 12 柱样例的三字类目被省略）如实记录，详见 component-library/README.md |
| UC-11k | 场景 / 成品评审（**advisory**，r3 T3-13） | `POST/GET /api/video/projects/{id}/scene/review` 与 `POST/GET /api/video/renders/{id}/review`（MCP：`video_review_scene` / `video_get_scene_review` / `video_review_render` / `video_get_render_review`）生成并读回持久化报告（`video_review_report`：租户、项目版本、source_hash、证据 key + sha256 + digest）。场景评审拍当前 lowering 后的 IR（真实 Chrome contact sheet）；成品评审抽真实 MP4 的早/中/晚帧。二者都**不进入任何状态机**：Recompose 与渲染 worker 从不读取该表，FAIL 不阻塞出片；未成功的渲染返回 409 E_VIDEO_RENDER_NOT_SUCCEEDED |
