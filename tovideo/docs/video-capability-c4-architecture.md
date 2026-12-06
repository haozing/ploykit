# 视频能力 C4 架构文档

> 范围：`tovideo/` 与 `example/internal/video/`；为说明真实装配和运行边界，补充引用 `example/cmd/app/main.go`、`platform/capx/`、产品迁移及 Studio 前端。
>
> 文档性质：**代码现状（as-is）**，不是目标架构或规划文档。结论以当前源码为准；README/注释仅作为导航，若与代码不一致，以代码为准。
>
> 基准日期：2026-12-03。路径均相对 ploykit 仓库根目录。
>
> 图示约定：采用 C4 的抽象层级和边界表达，图形使用通用 Mermaid，不依赖 C4-PlantUML 插件。

## 1. 架构摘要

这套视频能力不是一个单体渲染器，而是 **一个视频能力域、两条独立交付链、四类版本化契约**：

1. **语义编译链（TypeScript）**：`Node Intent → Node Artifact v9 / ArtifactBundle`；进一步可组成 `Video Intent → Video Artifact 1`。核心负责语义校验、布局/空间/时间/动效求解和确定性产物，不负责产品项目、租户、配额或持久化。
2. **产品渲染链（Go）**：`Video IR schema 1 → 自包含 HTML → Headless Chrome PNG 帧 → ffmpeg MP4 → 私有存储 → 授权下载`。Go 负责项目、权限、审计、配额、任务状态、取消、恢复与交付。
3. **两条链的唯一在线产品交点**是 `NodePackageManifest 1 + ArtifactBundle 9 + reference-svg-v9@1`。Go 可以把编译好的 Node Package 当作 IR 的一种 `node` 元素嵌入，但**不调用 Node.js，不消费 `VideoArtifact`，也不运行 tovideo 的编译器或扩展包代码**。
4. **tovideo 自己还有参考/外部宿主链**：Node Artifact 可走 SVG/resvg 或 WAAPI 后端；Video Artifact 可转换为 HyperFrames HTML 工程。它们证明产物的宿主独立性，但不是 Go 产品渲染链的隐式依赖。

可将整体概括为：

```text
                    语义创作与编译（独立 Node.js 工具链）
Node Intent ──→ Node ArtifactBundle + Manifest ──→ 参考 SVG / WAAPI 宿主
      │                         │
      │                         └── 经上传、哈希与能力校验 ──┐
      ▼                                                    ▼
Video Intent ──→ Video Artifact ──→ HyperFrames       Go Video IR.node
                                                           │
浏览器 / Agent ──→ Go 项目与 IR ──→ HTML Projector ──→ Chrome 帧
                                                           │
                                      River 状态机 ──→ ffmpeg ──→ MP4
```

### 1.1 关键架构判断

| 判断 | 代码证据 | 架构含义 |
|---|---|---|
| Node 编译核心是独立库，不是渲染服务 | `tovideo/node-compiler/src/compiler/create-compiler.ts:95`；`tovideo/node-compiler/package.json:67` | 可在 CLI、MCP、不同宿主中复用；核心无运行时第三方依赖 |
| 编译器在构造时冻结“世界” | `tovideo/node-compiler/src/compiler/create-compiler.ts:122` | 已创建编译器不会被后续注册改变，保证重放与能力目录稳定 |
| Artifact 是跨语言 ABI | `tovideo/node-compiler/src/contract/artifact.ts:36`；`example/internal/video/app/node_artifact_v9.go:136` | TypeScript 与 Go 通过严格 JSON 契约解耦，而非共享实现 |
| Go 有自己的 IR 与时间线 | `example/internal/video/app/ir.go:649`；`example/internal/video/app/timeline-builder.js:757` | `VideoArtifact` 与 Go IR 不是同一模型，不能假定功能自动互通 |
| Go 只嵌入 Node Package | `example/internal/video/app/node_ir.go:13`；`example/internal/video/app/node_ingest.go:65` | 集成粒度是“节点”，不是“整部 VideoArtifact 视频” |
| 预览与正式渲染共用 Projector | `example/internal/video/app/projector.go:31`；`example/internal/video/render/render_pipeline.go:60` | 主要差异仅是资源解析策略：授权 URL 或 data URI |
| 正式渲染是异步状态机 | `example/internal/video/app/service.go:1344`；`example/internal/video/render/worker.go:162` | 提交与执行分离，必须处理幂等、取消、重试、孤儿和配额补偿 |
| capx 是可选构建/运行能力 | `example/internal/video/render/render_pipeline.go:1`；`example/internal/video/render/stub.go:1` | 默认构建无 Chrome 依赖；`capx` 构建且工具可用时才可正式出片 |

### 1.2 非目标与易误读点

- **不是**“Go 通过 RPC 调用 tovideo 编译”。当前没有任何这类运行时调用。
- **不是**“Node Intent 与 Go IR 是同一份 JSON”。前者是语义求解输入，后者是产品可编辑、可持久化、可直接投影的画布模型。
- **不是**“所有 tovideo 能力都被 Go 宿主支持”。Go 的 Node Consumer 是明确的 `reference-svg-v9@1` 子集。
- **不是**“相同 Artifact 在所有操作系统、浏览器、字体下像素一致”。确定性承诺有明确环境边界，详见第 13.4 节与第 14 章。
- **不是**“TTS/WhisperX 已在 example 生产装配中启用”。适配器存在，但当前 `main.go` 未注入 `Ports.Synth` 或 `Ports.Aligner`，默认走估算词表。
- **不是**“HyperFrames 是 Go 出片的内部组件”。它是 tovideo 的外部宿主适配方向。

---

## 2. C4 Level 1：系统上下文

### 2.1 系统上下文图

```mermaid
flowchart LR
    User["视频创作者<br/>[Person]"]
    Agent["编排 Agent / MCP Client<br/>[Person or Software System]"]
    PackDev["组件包 / 后端扩展开发者<br/>[Person]"]
    Ops["部署运维人员<br/>[Person]"]

    subgraph VideoSystem["视频能力系统 [Software System]"]
        Studio["Ploykit Video Studio<br/>项目、IR、权限、渲染、交付"]
        ToVideo["tovideo<br/>语义节点编译、扩展包、宿主适配"]
    end

    Browser["用户浏览器<br/>React Studio + preview player"]
    PG[("PostgreSQL<br/>业务行、River job、配额、审计")]
    Store[("私有对象存储<br/>素材、Node Package、MP4、缩略图")]
    Chrome["Headless Chrome<br/>确定性 seek 与 PNG 截帧"]
    FFmpeg["ffmpeg<br/>编码、混音、字幕、成品抽帧"]
    Resvg["resvg<br/>真实测量与参考光栅化"]
    HyperFrames["HyperFrames<br/>外部 HTML 视频宿主"]
    Edge["Edge + WAAPI<br/>第二语义验证后端"]
    TTS["可选 TTS HTTP 服务"]
    Aligner["可选 WhisperX / Aligner HTTP 服务"]

    User -->|"编辑、预览、渲染、下载"| Browser
    Browser -->|"REST / WebSocket"| Studio
    Agent -->|"video_* MCP tools"| Studio
    Agent -->|"compile/freeze/review MCP tools<br/>独立 stdio server"| ToVideo
    PackDev -->|"packs、providers、hosts"| ToVideo
    Ops -->|"build tag、env、外部工具"| Studio

    Studio -->|"SQL / 同事务入队"| PG
    Studio -->|"读写私有对象"| Store
    Studio -->|"HTML + FrameSpec"| Chrome
    Chrome -->|"PNG 帧流"| FFmpeg
    Studio -->|"mux / subtitles / extract"| FFmpeg
    Studio -->|"可选：HTTP 合成/对齐<br/>当前 example 未接线"| TTS
    Studio -->|"可选：已有配音对齐<br/>当前 example 未接线"| Aligner

    ToVideo -->|"manifest + bundle<br/>严格数据契约"| Store
    Store -->|"Node Package<br/>上传后嵌入 IR"| Studio
    ToVideo -->|"Artifact → SVG/PNG"| Resvg
    ToVideo -->|"VideoArtifact → HTML 工程"| HyperFrames
    ToVideo -->|"Artifact → paused WAAPI"| Edge
```

### 2.2 参与者与外部系统职责

| 元素 | 主要职责 | 与系统的交互 |
|---|---|---|
| 视频创作者 | 创建项目、编辑脚本、选择模板/主题、预览、提交渲染、下载 | React Studio → REST；`video:<projectID>` WebSocket 订阅；iframe `postMessage` 播放控制 |
| 编排 Agent | 进行创意决策、调用确定性工具、读取 IR/图像反馈、迭代 | Go `video_*` MCP；tovideo 编译/冻结/评审 MCP，二者是不同 server |
| 扩展开发者 | 新增 Node Definition、算法、Shape、Provider 或宿主 | 通过 `node-pack-sdk` 和编译器 SPI；不能修改已密封编译器世界 |
| 运维人员 | 选择构建标签、配置 Chrome/ffmpeg、队列、存储、超时和可选服务 | `capx` 构建标签及环境变量；capx 不可用不影响主服务启动 |
| PostgreSQL | 项目/渲染/资产所有权记录；River 队列；配额和审计基础设施 | pgx；渲染提交在单事务中写业务行、River job、配额和审计 |
| 对象存储 | 私有保存素材、Node Package、成片、缩略图 | 当前 example 装配 `storagex.NewLocal`；接口允许其他后端，但不能据此认定已接线 S3 |
| Headless Chrome | 对同一 HTML 时间线进行绝对 seek 和 PNG 截图 | capx/chromedp；warm pool；渲染逐帧走查，预览可直接 seek |
| ffmpeg | PNG → H.264；音频混流；字幕；成品抽帧 | 本地子进程，无 cgo；由 context 控制取消 |
| resvg | 与最终参考光栅化一致的文本测量；SVG → PNG | tovideo Provider、参考渲染器、authoring review |
| HyperFrames | 消费 Video Artifact 生成的离线 HTML 工程 | 独立外部 Apache-2.0 项目；不是 Go 内部依赖 |
| TTS / Aligner | 产生真实配音和词级时间戳 / 对已有音频强制对齐 | `example/internal/video/adapters/tts/tts.go:28`、`example/internal/video/adapters/aligner/aligner.go:26` 的 HTTP 契约；应用服务有降级矩阵 |

### 2.3 系统职责边界

**Ploykit Video Studio 负责“产品闭环”**：身份与工作区、项目和 IR、素材、配额、审计、实时反馈、任务生命周期、浏览器/FFmpeg 执行、成片授权交付。

**tovideo 负责“语义编译与可移植产物”**：受限创作语言、定义和算法扩展、确定性求解、Artifact 严格解析与哈希、自由 SVG 固化、参考宿主和创作观察。

**二者共同拥有的是契约，不是运行时**：`NodePackageManifest 1`、`ArtifactBundle 9`、`reference-svg-v9@1`、canonical JSON 与双哈希规则。

---

## 3. C4 Level 2：容器视图

C4 的“容器”在此指可部署/可运行的应用、进程、数据库或浏览器运行时，而不是 Docker 的同义词。当前 example 并未要求每个框都是独立容器镜像。

### 3.1 产品容器图

```mermaid
flowchart TB
    SPA["React Video Studio<br/>[Browser Application]"]
    Agent["Agent / MCP Client"]

    subgraph GoProc["example Go 应用进程 [Container]"]
        HTTP["HTTP Adapter<br/>16 条 /api/video 路由"]
        MCP["Go MCP Adapter<br/>29 个 video_* tools"]
        App["ProjectService + IR<br/>[Application Core]"]
        Compose["scriptgen / template / effects<br/>纯合成与目录"]
        NodeGate["Node Package Loader<br/>严格校验与绑定"]
        Projector["HTML Projector<br/>GSAP + builder + node consumer"]
        Worker["River Render Worker<br/>状态机 + capx pipeline"]
        Reconciler["Reconciler + Orphan Sweep<br/>漂移与僵尸恢复"]
        Cancel["Cancel Bridge<br/>行 CAS + 进程内 context cancel"]
    end

    Player["preview.html Player<br/>[Browser / Headless Browser Document]"]
    PG[("PostgreSQL<br/>video_project / video_render / video_asset / river_job")]
    Store[("storagex Local<br/>data/video/assets")]
    Tmp[("临时工作目录<br/>data/video/tmp")]
    Chrome["Chrome warm pool<br/>默认 1 实例"]
    FFmpeg["ffmpeg 子进程"]
    WS["WebSocket Hub<br/>video:<projectID>"]
    TTS["可选 TTS / Aligner<br/>当前 main 未注入"]

    Agent -->|"REST / PAT MCP"| HTTP
    Agent -->|"video_* tools"| MCP
    SPA -->|"REST"| HTTP
    SPA <-->|"订阅与状态帧"| WS
    SPA <-->|"iframe + postMessage"| Player

    HTTP --> App
    MCP --> App
    App --> Compose
    App --> NodeGate
    App --> Projector
    Projector --> Player
    NodeGate --> Store
    App -->|"FOR UPDATE / optimistic lock"| PG
    App -->|"quota + render + job + audit<br/>ONE TX"| PG
    App -->|"after commit"| WS

    Worker -->|"fetch snapshot / guarded update"| PG
    Worker --> Projector
    Projector -->|"零网络 HTML"| Chrome
    Chrome -->|"PNG stream"| FFmpeg
    Worker -->|"临时音频/SRT/中间片"| Tmp
    Worker -->|"output.mp4 + thumb.png"| Store
    Worker --> Reconciler
    HTTP --> Cancel
    MCP --> Cancel
    Cancel -->|"状态 CAS / 配额释放"| PG
    Cancel -.->"同进程取消信号"| Worker
    Worker -->|"进度与终态"| WS
    App -.-> TTS
```

### 3.2 tovideo 容器/包图

```mermaid
flowchart TB
    Agent["Authoring Agent / 应用代码"]

    subgraph PublicFacade["tovideo npm 包 [Public Facade]"]
        Facade["packages/tovideo<br/>8 个公开 subpath"]
    end

    subgraph CompileWorld["编译世界 [Libraries / CLI / stdio MCP]"]
        Core["semantic-node-compiler<br/>Node Intent → Node Artifact 9"]
        PackSDK["node-pack-sdk<br/>显式有序 pack 组合"]
        Explainer["explainer-pack"]
        Editorial["editorial-diagram-pack"]
        Providers["measurement-resvg<br/>assets-local-svg"]
        FreeScene["free-scene + free-scene-sanitize<br/>AI SVG → hashed Node Package"]
        AgentMCP["agent-surface MCP<br/>compile / validate / describe /<br/>register / freeze / inspect / measure"]
        Review["authoring-review + MCP<br/>PASS/WARN/FAIL + 两张观察图"]
    end

    subgraph VideoWorld["视频级编排与宿主 [Libraries / CLI]"]
        Composer["video-composer<br/>Video Intent → Video Artifact 1"]
        HF["hyperframes-adapter<br/>Video Artifact → HTML 工程"]
        Ref["reference renderer<br/>Artifact → SVG → PNG → MP4"]
        WAAPI["backend-waapi<br/>Artifact → Edge DOM/SVG/WAAPI"]
    end

    NodePackage[("NodePackageManifest 1<br/>ArtifactBundle 9")]
    VideoArtifact[("Video Artifact 1")]
    HyperFrames["外部 HyperFrames"]
    Chrome["Chrome / Edge / ffmpeg"]

    Agent --> Facade
    Agent --> AgentMCP
    Agent --> Review
    Facade --> Core
    Facade --> Providers
    Facade --> FreeScene
    Facade --> Composer
    PackSDK --> Core
    Explainer --> PackSDK
    Editorial --> PackSDK
    AgentMCP --> Core
    AgentMCP --> PackSDK
    AgentMCP --> FreeScene
    Review --> Core
    Review --> Providers
    Core --> NodePackage
    FreeScene --> NodePackage
    Composer -->|"只调用公开 NodeCompiler API"| Core
    Composer --> VideoArtifact
    VideoArtifact --> HF --> HyperFrames
    NodePackage --> Ref --> Chrome
    NodePackage --> WAAPI --> Chrome
```

### 3.3 容器清单与运行形态

| 容器/包 | 技术与运行形态 | 责任 | 当前装配状态 |
|---|---|---|---|
| React Studio | React + `@ploykit/client`，浏览器 | 项目/脚本/模板/渲染面板；WS + 轮询兜底；iframe 播放 | 已接线，见 `example/web/src/pages/VideoStudioPage.tsx:36` |
| Go HTTP Adapter | Go `net/http`、`webx`、`authz` | REST、预览 HTML、上传、授权 Range 文件服务 | 已挂载，见 `example/internal/video/adapters/http/routes.go:69` |
| Go MCP Adapter | `modelcontextprotocol/go-sdk` | Agent 的编辑“手”和预览/成品“眼” | `PLOYKIT_MCP_ENABLED=1` 时注册 |
| ProjectService | Go + pgx | 唯一 IR 变更入口；项目、素材、渲染提交、权限与审计 | 已装配，见 `example/cmd/app/main.go:1284` |
| scriptgen/template/effects | Go 纯函数与嵌入 JSON | 剧本分卡、时间窗、版式、主题、命名动效展开为 IR 原子 | 通过函数注入，避免 `app` 反向依赖 |
| Node Package Loader | Go + `encoding/json` + storagex | 严格 v9 解码、双哈希、递归/能力/绑定校验 | 上传、嵌入、预览和渲染共用 |
| HTML Projector | Go `embed` + 固定 JS + HTML | IR → 自包含、可 seek 的播放器文档 | 预览与渲染共用 |
| Browser Player | 固定 GSAP 3.13 + builder + Node Consumer | 原生 IR 动画与 Node Artifact 逐帧重放 | 同源预览和 headless capture 均使用 |
| PostgreSQL | 独立数据库 | 持久化、行锁、唯一约束、River 队列和配额/审计 | 必需 |
| storagex | 当前为本地文件系统 | 内容寻址素材、Node Package、成片和缩略图 | `VIDEO_DATA_DIR`；默认 `data/video` |
| River Worker | 独立 `video` queue 的 Go worker | 快照执行、进度、终态、补偿、审计、WS | 与 API 同进程；`CAPX_RENDER_WORKERS` 默认 1 |
| Reconciler | Go 定时 worker | 业务行与 River job 漂移修复 | 默认每 5 分钟；另有启动 orphan sweep |
| capx Runtime | Go + chromedp + warm Chrome pool | 文档截帧、直接 seek、浏览器并发上限 | 仅 `capx` 构建；主装配未覆盖默认 PoolSize=1 |
| ffmpeg | 本地可执行文件 | 编码、混音、字幕、抽帧 | 由 capx 探测并调用 |
| semantic-node-compiler | TypeScript / Node.js 库 | 受限 Node Intent → 确定性 Node ArtifactBundle | 零运行时第三方依赖；可独立使用 |
| agent-surface MCP | Node.js stdio server | 编译、验证、能力发现、会话组件、自由场景与测量 | 独立于 Go MCP；只导入构建后的公开入口 |
| authoring-review | TypeScript + resvg + stdio MCP | 粗粒度创作观察，输出 contact sheet / motion strip | 独立 server；不做精确调参建议 |
| video-composer | TypeScript 库 | 多场景、转场、字幕、音频计划、全局时间线 | 只依赖公开 NodeCompiler API |
| hyperframes-adapter | TypeScript + GSAP + esbuild | Video Artifact → 无网络 HyperFrames 工程 | 外部交付方向，不是 Go renderer |
| reference renderer | TypeScript + resvg + ffmpeg CLI | Node Artifact → SVG/PNG/MP4；逐帧 RGBA 哈希 | 参考宿主与确定性验证工具 |
| backend-waapi | TypeScript + Playwright + Edge | 第二后端的语义一致性验证 | 测试/验证工具，不是产品服务 |
| `packages/tovideo` | TypeScript façade | 一个包名、8 个 subpath 的统一安装面 | 仅 re-export，不复制求解逻辑 |

### 3.4 两条交付链的协议断点

| 上游产物 | 下游消费者 | 是否进入 Go 产品链 | 说明 |
|---|---|---:|---|
| `NodeArtifact` | `ArtifactBundle` 的叶子 | 间接 | 单节点不含子 Artifact；父节点只存公共边界与哈希 |
| `ArtifactBundle 9` | Go Node Loader / 参考 SVG / WAAPI / HyperFrames | **是** | Go 要求配套 Manifest，并限制 consumer profile |
| `NodePackageManifest 1` | Go Node Loader | **是，必需** | 声明存储键、双哈希、视口、FPS、背景、资产、字体、事件与能力 |
| `VideoArtifact 1` | HyperFrames Adapter | **否** | 多场景视频级产物，Go IR 没有对应导入器 |
| Go `IR schemaVersion 1` | Go Projector / capx | 原生 | 产品自己的可编辑模型，与 Node Intent/Video Intent 不同 |
| HyperFrames HTML 工程 | 外部 HyperFrames | **否** | 独立宿主交付，不进入 capx 的隐式执行路径 |

---

## 4. C4 Level 3A：semantic-node-compiler 组件视图

### 4.1 组件及依赖方向

```mermaid
flowchart TB
    Intent["Node Intent + Node Context"]
    API["Public API<br/>createNodeCompiler / describeCapabilities"]
    Compiler["compiler<br/>唯一组合根；世界快照与密封"]
    Semantic["semantic<br/>结构、定义输入、引用、默认值、Catalog 语义"]
    Scene["scene<br/>Definitions / template / Scene Model / Boundary"]
    Registry["registry<br/>5 类算法注册表 + Algorithm Set + Catalog"]
    Context["context<br/>资产与测量快照、Resolution Context"]
    SPI["spi<br/>Asset / Measurement / Animation / Render ports"]
    Solver["solver<br/>style / layout / spatial / temporal / motion"]
    Artifact["artifact<br/>Boundary / Provenance / strict schema / hash / store"]
    Contract["contract<br/>纯 DTO、版本、诊断、Rational、JSON、安全词表"]
    Children["children<br/>递归黑盒子编译"]

    Intent --> API --> Compiler
    Compiler --> Semantic --> Scene
    Compiler --> Registry
    Compiler --> Context --> SPI
    Compiler --> Solver
    Compiler --> Artifact
    Compiler --> Children --> Compiler
    Semantic --> Contract
    Scene --> Contract
    Registry --> Contract
    Context --> Contract
    Solver --> Contract
    Solver --> Scene
    Solver --> Context
    Solver --> Registry
    Artifact --> Contract
```

依赖规则由 `tovideo/node-compiler/tests/layering.test.ts` 和仓库边界脚本守护。核心要点：

- `contract` 不依赖其他核心层。
- `solver` 不导入浏览器、渲染器、Pack 或宿主。
- `artifact` 只组装和校验产物，不重新求解。
- `compiler` 是唯一知道全流程的组合根；`video-composer` 只能看到其公开 API。
- 包级依赖由 `tovideo/scripts/check-boundaries.mjs:88` 检查：禁止相对路径逃逸、未声明依赖和绕过 `exports`。

### 4.2 组件职责表

| 组件 | 源位置 | 输入 → 输出 | 关键约束 |
|---|---|---|---|
| Public API | `tovideo/node-compiler/src/index.ts:14` | Intent + Context → `CompileResult` | 只暴露编译与公共 DTO；算法、SPI、Artifact 工具分 subpath |
| Compiler Root | `tovideo/node-compiler/src/compiler/create-compiler.ts:95` | Providers + Registries → 密封 `NodeCompiler` | 构造时创建 Catalog 并 seal definitions/algorithms/shapes；`compile()` 异常归一为诊断 |
| Node Orchestrator | `tovideo/node-compiler/src/compiler/node.ts:112` | 单个节点及递归子节点 | 顺序为 style → measurement → layout → children → solve → artifact |
| Semantic | `tovideo/node-compiler/src/semantic/compile-intent.ts` | 未信 Intent → `NodeSpec` | 严格字段、定义输入、引用、placement、语义目录校验 |
| Registry / Catalog | `tovideo/node-compiler/src/registry/semantic-catalog.ts` | 算法选择 + 定义 → 能力目录 | 只发布 Algorithm Set 选中的实现；目录外语义拒绝 |
| Context | `tovideo/node-compiler/src/context/resolution.ts` | 原始资产/文本 → 冻结快照 | 资产和测量必须先固定，再进入求解；测量带 identity/font fingerprint |
| Layout Refinement | `tovideo/node-compiler/src/compiler/layout-refinement.ts` | 初测 + 布局 → 最终槽宽文本测量 | 对变窄槽位有界重测/重解，不允许无界迭代 |
| Children | `tovideo/node-compiler/src/compiler/children.ts` | 子实例分配到的 frame → 子 Bundle | 按最终尺寸重新编译，而非缩放既有位图；父级只读公共 Boundary |
| Spatial | `tovideo/node-compiler/src/solver/spatial/resolve.ts` | Scene + Layout → Resolved Scene | 解析元素、关系、路径、障碍、运动包络和所需能力 |
| Motion Estimate | `tovideo/node-compiler/src/solver/pipeline/run.ts:104` | 路径长度/风格 → Motion Extent | 先估时，解决“路径长度影响时长、时长影响时间线”的依赖 |
| Temporal DAG | `tovideo/node-compiler/src/solver/temporal/timeline-dag.ts` | Timeline + Extents → frame windows/instants | 安全整数帧和 Rational；环、未知引用、越界显式失败 |
| Motion Compile | `tovideo/node-compiler/src/solver/pipeline/run.ts:142` | 已解窗口 → Motion Tracks | `before/after=hold`，当前 Artifact easing 为 `linear`；帧域被 clamp |
| Artifact Builder | `tovideo/node-compiler/src/artifact/build.ts:83` | Resolved Scene/Temporal/Motion → Node Artifact | 合并递归能力；canonicalize 后必须通过自身 validator 才返回 |
| SPI | `tovideo/node-compiler/src/spi/index.ts:42` | 宿主 Provider / Backend | 资产、测量、动画、渲染端口分离；有一致性检查套件 |

### 4.3 节点编译时序

```mermaid
sequenceDiagram
    autonumber
    participant Caller as Agent / Host
    participant Root as createNodeCompiler
    participant Node as compileNode
    participant Provider as Asset + Measurement SPI
    participant Solver as Layout / Spatial / Temporal / Motion
    participant Child as compileChildren
    participant Abi as Artifact Builder + Validator

    Caller->>Root: services + registries（一次性装配）
    Root->>Root: build catalogs；seal 全部注册表
    Caller->>Node: compile(intent, context)
    Node->>Node: context、Algorithm Set、Style 版本与 Catalog 校验
    Node->>Node: 可选 root definition template 展开 + semantic compile
    Node->>Provider: prepare assets + measure texts
    Provider-->>Node: frozen snapshots + identities
    Node->>Solver: style → layout → 有界文本重测/重解
    Node->>Child: 按最终 instance frame 递归编译
    Child-->>Node: ArtifactBundle[] + public boundaries
    Node->>Solver: spatial → motion estimate → temporal DAG → motion compile
    Solver-->>Node: resolved scene + tracks + requirements + diagnostics
    Node->>Abi: build artifact + inherited requirements + provenance
    Abi->>Abi: canonicalize + strict validate
    Abi-->>Caller: 成功才发布 artifact + children + diagnostics
```

补充两条容易遗漏的路径：

- 根定义带 template 时，若首轮文本截断，或定义显式要求测量反馈，编译器最多再做一次带测量结果的展开；失败仍返回诊断，不发布部分 Artifact，见 `tovideo/node-compiler/src/compiler/create-compiler.ts:153`。
- 父 Artifact 不包含子 Artifact 内容；`ArtifactBundle.children[i]` 与 `scene.instances[i]` 同序同数。父 Artifact 只记录子公共 Boundary 和 `boundaryHash`，因此子内部变化不必改变父哈希，见 `tovideo/node-compiler/src/contract/artifact.ts:27`。

### 4.4 Artifact 生产侧的确定性来源

确定性不是“没有随机数”一句话，而是一组输入固定机制：

1. Intent、Node Context、Definition/Shape 版本、Algorithm Set 与 Style 版本共同确定语义世界。
2. 注册表在编译器创建时密封；能力目录同时冻结。
3. 资产与测量在求解前形成快照，测量实现与字体指纹进入 provenance。
4. 时间统一为整数帧与 Rational；不使用墙钟决定画面。
5. 手绘等随机效果只从 `context.seed` 派生。
6. 输出经过 JSON-safe、canonicalization 和严格 schema 验证；序列化键顺序稳定并消除 `-0`。
7. 渲染后端必须检查 `requirements`，不允许缺少能力却声称成功。

---

## 5. C4 Level 3B：扩展、Video Composer 与参考宿主

### 5.1 Pack SDK 与开放词汇

```mermaid
flowchart LR
    Base["studio-default@4<br/>基础 Algorithm Set"]
    SDK["node-pack-sdk<br/>composeNodePacksWithReport"]
    EP["explainer-pack<br/>叙事 / 媒体 / 数据 / 图解定义"]
    EDP["editorial-diagram-pack<br/>编辑图解、关系与风格"]
    Custom["产品自定义 Pack"]
    World["node-packs@1<br/>组合后的 Algorithm Set"]
    Sealed["createNodeCompiler<br/>Seal + Catalog"]

    Base --> SDK
    EP --> SDK
    EDP --> SDK
    Custom --> SDK
    SDK --> World --> Sealed
```

Pack 只能接触 `algorithms`、`definitions`、`shapes` 三类注册表，收不到 Compiler、Provider、Resolved Scene 或视频级 Transition Registry，见 `tovideo/node-pack-sdk/src/pack.ts:30`。组合器负责：

- 校验 Pack manifest 与 Intent/Artifact 协议版本。
- 按调用方顺序显式注册，不做隐式发现或 import 副作用。
- 比较注册前后快照，确保 `manifest.provides` 与实际注册一一对应。
- 拒绝跨 Pack 语义重名、算法选择版本冲突和同名不同配置的 Algorithm Set。
- 从基础集合合并选择，生成默认 `node-packs@1`，但不在这里 seal；最终由 `createNodeCompiler` 密封，见 `tovideo/node-pack-sdk/src/compose.ts:308`。

`tovideo` 根工作区的可执行边界检查已确认：**12 个 workspace、10 条内部依赖边、0 violations**（2026-12-03 执行 `npm run verify:boundaries`）。

### 5.2 Video Composer 组件

| 组件 | 职责 | 关键代码 |
|---|---|---|
| Video Intent/Context 校验 | 严格校验场景、转场、音频、视口、Rational、算法集与 seed | `tovideo/video-composer/src/compiler/compile-scenes.ts:104` |
| Narration Provider | 在首个场景编译前准备并冻结配音时长和 cues | 同上 `:501` |
| Sequential Scene Compiler | 逐场景调用公开 `NodeCompiler.compile`，保留原始 ArtifactBundle | 同上 `:642` |
| Caption 处理 | 不重转写、不丢 cue；随最终场景窗口平移并避免转场重叠 | `tovideo/video-composer/src/compiler/create-video-compiler.ts:67`；`tovideo/video-composer/src/compiler/compile-scenes.ts:592` |
| Transition Registry/Solver | 计算相邻场景重叠，只从全局时长扣减一次 | `tovideo/video-composer/src/compiler/create-video-compiler.ts:128`；`tovideo/video-composer/src/solver/global-timeline.ts` |
| Audio Planner | 组合 narration 与创作音频，按实际 narration cue 做 music ducking | `tovideo/video-composer/src/compiler/create-video-compiler.ts:222`；`tovideo/video-composer/src/solver/audio-plan.ts` |
| Video Artifact ABI | 严格 schema、跨字段校验、canonical serialize/parse | `tovideo/video-composer/src/artifact/video.ts:493` |

核心时序为：

```text
冻结全部 narration snapshots
        ↓
逐场景 NodeCompiler.compile（场景只消费 narration extent）
        ↓
解析转场并重算全局 scene windows
        ↓
平移/裁剪 captions；生成 audio plan 与 ducking
        ↓
汇总 assets + provenance
        ↓
validateVideoArtifact 通过后才发布 VideoArtifact 1
```

**边界约束**：Composer 不读取 Node Compiler 的 solver、注册表或私有 Scene Model；它只使用 Node Artifact 的公开字段和 Bundle。Go 产品当前没有 `VideoArtifact` 导入器，因此这里的转场、字幕和音频计划不会自动变成 Go IR 的对应功能。

### 5.3 Free Scene：不可信 SVG 到可嵌入节点

```mermaid
flowchart LR
    SVG["AI 生成 SVG"]
    Validate["输入与宿主约束校验"]
    Sanitize["free-scene-sanitize<br/>allowlist + reference integrity + budgets"]
    Identity["读取 sanitized viewBox<br/>尺寸 / aspect / 坐标范围"]
    Compile["编译为单 image 节点<br/>可选 entrance / beat-locked loop"]
    Package["buildNodePackageTexts<br/>Manifest 1 + Bundle 9 + 双哈希"]
    Go["POST /api/video/nodes<br/>Go 再次完整校验"]

    SVG --> Validate --> Sanitize --> Identity --> Compile --> Package --> Go
```

关键安全与一致性措施：

- Sanitizer 先进行结构、元素/属性 allowlist、值语法、内部引用完整性、循环引用和资源预算检查；事件属性、外部引用、自由脚本/样式不进入冻结产物，见 `tovideo/free-scene-sanitize/src/validate.ts:61`。
- `freezeScene` 只使用 sanitize 后的字节计算资产身份、viewBox 和编译输入；它不渲染、不上传，见 `tovideo/free-scene/src/freeze.ts:57`。
- 单图节点固定 `background: transparent`，避免宿主猜测谁负责页面底色，见 `tovideo/free-scene/src/freeze.ts:177`。
- Manifest 同时携带语义 `bundleHash` 与实际存储字节的 `bundleBytesSha256`，两者不可互相替代，见 `tovideo/free-scene/src/node-package.ts:98`。
- 节奏循环要求每拍整数帧且节点时长为整拍；非整数网格在冻结时拒绝，而非出片时漂移。
- `freezeScene` 对宿主 FPS 集和最长 600 秒做前置约束；Go 仍在入口独立复核，信任不依赖上游“已经检查过”。

### 5.4 参考宿主与观察工具

| 宿主/工具 | 输入 | 处理 | 能力/限制 |
|---|---|---|---|
| Reference SVG Renderer | Node Artifact 或 Bundle | 严格 parse → 每帧 SVG → resvg PNG → 可选 ffmpeg MP4；记录 SVG 与 raw RGBA 哈希 | 支持 line-boil、affine、video-frame-sampling；不支持的能力显式拒绝，见 `tovideo/node-compiler/renderer/render.ts:33` |
| WAAPI Backend | 同一 Artifact/Bundle | DOM/SVG + 每 track 一条 paused WAAPI animation；绝对 seek | 用于验证几何/时间/动效语义，不承诺与 resvg 跨栈像素一致 |
| HyperFrames Adapter | Video Artifact 1 | 生成根 HTML、逐场景 paused GSAP timeline、字幕/音频、资产和 manifest | 无网络资源；路径限制在输出目录；未支持能力显式失败，见 `tovideo/hyperframes-adapter/src/write-project.ts:87` |
| Authoring Review | 单个 Node Intent + Context | 编译、选关键帧、生成 contact sheet 与 motion strip、粗检查 | 只给 PASS/WARN/FAIL；不输出像素调参建议，见 `tovideo/authoring-review/src/review.ts:204` |
| Agent Surface MCP | Intent/Artifact/SVG/组件声明 | `compile_intent`、`validate_artifact`、`describe_capabilities`、`register_component`、`freeze_scene`、`inspect_scene`、`measure_scene` | stdio；Pack manifest 可动态加载；只导入 dist 公共 API，见 `tovideo/node-compiler/agent-surface/mcp/server.mjs:158` |

---

## 6. C4 Level 3C：Go 应用核心与接入组件

### 6.1 应用组件图

```mermaid
flowchart TB
    REST["HTTP Routes"]
    MCP["video_* MCP Tools"]
    Auth["Authenticate / wsMW / authz.Require<br/>PAT scope + Membership.RoleOf + CanIn"]
    Service["ProjectService<br/>唯一 IR mutation entry"]
    IR["IR + Validate + ResolveAnchors + ResolveBeats"]
    Assets["Asset Registry + Content Addressing"]
    Node["NodeRef + Ingest + Loader"]
    Compose["ScriptComposer / CardSplitter<br/>Template / Theme / Effects Catalog"]
    Projector["Projector + Preview/DataURI Resolvers"]
    Submit["SubmitRender<br/>cap gate + params + snapshot"]
    Tx["PostgreSQL Transaction"]
    Ports["Ports<br/>Queue / WS / Audit / Quota / Membership /<br/>Store / Cap / Authz / Synth / Aligner"]

    REST --> Auth --> Service
    MCP --> Auth --> Service
    Service --> IR
    Service --> Assets
    Service --> Node
    Service --> Compose
    Service --> Projector
    Service --> Submit
    Service --> Tx
    Service --> Ports
    Submit --> Tx
    Node --> Projector
    IR --> Projector
```

### 6.2 Ports 与真实装配

`ProjectService` 的外部能力集中在 `example/internal/video/app/ports.go:132`，避免 HTTP/MCP 各自实现一套业务规则。

| Port | 用途 | 当前 example 装配 |
|---|---|---|
| `Enqueue` | 在调用方事务中插入 River job | `videoEnqueuer` 包装专用 River client |
| `Publish` | 提交后发布 IR/渲染 WS 帧 | `videoPublishAdapter` 固定投递到 `video:<projectID>` |
| `Audit` | 同事务审计或提交后审计 | `audit.Recorder` |
| `Quota` | 渲染扣费与失败/取消补偿 | `quota.Service`；键 `video_renders_monthly` |
| `Membership` | 成员检查及 MCP 的角色恢复 | `workspacepg.Repo.GetMember` |
| `Authz` | 同一工作区角色矩阵 | `authz.Authorizer.CanIn` |
| `Store` | 素材、Node Package、成片读写 | `storagex.NewLocal` |
| `Cap` | 提交前判断渲染能力是否可用 | `capx.Runtime.Available()` |
| `Synth` | TTS 配音和词表 | **当前 main 未注入**；已有 HTTP adapter |
| `Aligner` | 已有配音的强制对齐 | **当前 main 未注入**；已有 HTTP adapter |

### 6.3 IR 聚合与校验

Go IR 是 `video_project.ir` 中的持久化聚合，顶层结构见 `example/internal/video/app/ir.go:649`：

| 字段 | 责任 |
|---|---|
| `schemaVersion` | 当前为 1；与数据库行级 `version` 乐观锁严格分离 |
| `meta` | FPS、画布宽高、时长；默认新项目为 30fps、1080×1920、10 秒 |
| `script` / `words` | 剧本与词级时间窗；来源为 `tts / aligner / manual / estimated` |
| `effects` | 词锚、显式帧或节拍锚的效果；保存 `resolvedFrom` 作为漂移证据 |
| `elements` | 原生 `image / text / shape` 以及外部 `node` 元素；含布局、窗口、样式和动画 |
| `fontAssets` | 注册品牌字体及宿主 family/weight，字节仍在 storagex |
| `beats` | BPM、相位、命名 moments；投影前统一解析成绝对帧 |
| `audio` | voice/BGM 的存储键、时长和音量；voice 可延长总帧数 |

主要资源边界见 `example/internal/video/app/ir.go:678`：

- 剧本最多 5000 字、词表 2000、效果 128、元素 200。
- 每元素最多 32 段动画；字体资产 16；渐变最多 8 个色标。
- IR 总大小上限 2 MiB。
- 项目 IR 的 `meta.width/height` 每边须为 360–2160，最长 600 秒，见 `example/internal/video/app/ir.go:907`。
- 可接受 FPS 为 18/20/24/25/30/50/60。

渲染时的尺寸覆盖使用另一组边界：`RenderParams.width/height` 每边须为 64–4096，且显式给出的总像素不超过 4096×4096，见 `example/internal/video/app/service.go:144`。不能把 RenderParams 的范围误写成项目 IR 的范围。

`Validate` 是写时严格门：结构、有限数、封闭词表、窗口、引用、音频时长、CSS 颜色/字体等都校验；所有变更最终还要通过资产存在性与工作区归属检查，见 `example/internal/video/app/ir.go:789` 和 `example/internal/video/app/service.go:545`。

### 6.4 统一变更事务

所有 IR 编辑走 `ProjectService.Mutate`，不是每个 MCP/HTTP 工具各写一份 SQL：

```mermaid
sequenceDiagram
    autonumber
    participant Face as HTTP / MCP
    participant Svc as ProjectService.Mutate
    participant DB as PostgreSQL
    participant Ports as Audit / Store / WS

    Face->>Svc: principal + projectID + expectedVersion + mutation fn
    Svc->>Svc: Membership（admin 例外）+ UUID 形状
    Svc->>DB: BEGIN；SELECT ir,version ... WHERE id AND workspace_id FOR UPDATE
    Svc->>Svc: expectedVersion 检查；执行 mutation fn
    Svc->>Svc: Validate + 资产引用/工作区校验
    Svc->>Svc: ResolveAll；回写 resolvedFrom
    Svc->>DB: UPDATE ir、version+1、updated_by/at
    Svc->>Ports: RecordTx（同事务审计）
    Svc->>DB: COMMIT
    Svc-->>Face: newVersion + resolutions
    Svc->>Ports: commit 后 video.ir.updated（失败只记日志）
```

实现证据：`example/internal/video/app/service.go:385`。这种顺序保证“数据库未提交而 WS 已通知”的窗口不存在；审计失败会回滚业务变更。

### 6.5 剧本合成、模板与命名动效

Go 产品有一条不依赖 tovideo 的“剧本 → IR”路径：

1. `scriptgen.SplitCards` 按空行、列表项和角色拆卡，限制卡片数量与文案边界。
2. `deriveWordsUnlocked` 按 **TTS → 已有 voice 的 Aligner → EstimateWords** 降级；外部调用不持有数据库行锁，见 `example/internal/video/app/service.go:1015`。
3. `scriptgen` 用词表和文本权重计算每卡窗口、最小停留和交叉淡化。
4. `template.Apply` 将模板 × 主题 × 卡片展开为原生 IR 元素，并检查安全区、对比度和几何约束。
5. `effects.Registry` 把 `popIn/riseIn/dissolveOut` 等命名配方展开为 `ElementAnimation` 原子；IR 不保存配方执行代码。
6. `ComposeProject` 在短事务内整体替换 IR；若新产物无 Audio，会保留旧音轨并必要时延长末尾窗口，见 `example/internal/video/app/compose.go:147`。

`app` 只定义 `ScriptComposer`、目录条目等函数契约，`main.go` 注入 `scriptgen.Prepare` 和 catalog，避免 `app ↔ scriptgen/template` 包环，见 `example/cmd/app/main.go:1298`。

### 6.6 REST 接口面

当前代码实际注册 16 条路由，均由 `wsMW + authz.Require + webx.P` 和服务端成员检查保护，见 `example/internal/video/adapters/http/routes.go:69`：

| 方法与路径 | 权限 | 用途 |
|---|---|---|
| `GET /api/video/projects` | `video:read` | 项目列表 |
| `POST /api/video/projects` | `video:write` | 创建项目 |
| `GET /api/video/projects/{id}` | `video:read` | 项目 + IR + version |
| `PUT /api/video/projects/{id}/ir` | `video:write` | 全量替换 IR，必须带 `expected_version` |
| `DELETE /api/video/projects/{id}` | `video:write` | 删除项目；活跃渲染时拒绝 |
| `GET /api/video/projects/{id}/preview.html` | `video:read` | 自包含预览，no-store + hash CSP |
| `POST /api/video/projects/{id}/renders` | `video:render` | 提交快照渲染，支持 `Idempotency-Key` |
| `POST /api/video/renders/{id}/cancel` | `video:render` | 取消 queued/running 渲染 |
| `GET /api/video/projects/{id}/renders` | `video:read` | 渲染历史 `{items:[...]}` |
| `GET /api/video/renders/{id}` | `video:read` | 单渲染状态与派生下载 URL |
| `POST /api/video/assets` | `video:write` | multipart 大素材上传，50 MiB 上限 |
| `POST /api/video/nodes` | `video:write` | 上传 manifest + bundle 两个 part |
| `GET /api/video/files/{key...}` | `video:read` | 三层授权的私有文件服务；本地支持 Range/HEAD |
| `GET /api/video/templates` | `video:read` | 模板和主题目录 |
| `POST /api/video/projects/{id}/compose` | `video:write` | 剧本 + 模板 + 主题 + motion → IR |
| `GET /api/video/effects` | `video:read` | 命名动效目录 |

### 6.7 MCP 接口面

Go MCP 与 tovideo MCP 是两套服务。当前代码注册 29 个 Go `video_*` 工具（`example/internal/video/adapters/mcp/tools.go` 28 个、`example/internal/video/adapters/mcp/node_tools.go` 1 个），操作产品数据库与渲染能力，按职责分为：

- **编辑与合成**：`video_create_project`、`video_set_script`、`video_compose`、`video_set_words`、`video_upsert_element`、`video_move_element`、`video_animate_element`、`video_add_effect_at_word`、`video_set_audio`、`video_set_meta`、`video_remove_element`、`video_delete_project`。
- **素材与节点**：`video_upload_asset`、`video_list_assets`、`video_embed_node`。
- **观察与校验**：`video_inspect`、`video_validate`、`video_list_elements`、`video_list_projects`、`video_list_templates`、`video_list_effects`。
- **图像反馈**：`video_snapshot_frame`（编码前单帧）、`video_preview_frames`（编码前 2–6 帧）、`video_render_frames`（成品 MP4 的 2–6 个时间点）。
- **渲染生命周期**：`video_render`、`video_cancel_render`、`video_get_render`、`video_list_renders`。
- **快捷编排**：`video_generate_video`，组合 create → compose → render submit → 可选轮询；它不是推荐的多步创作 Agent 的唯一入口。

工具先检查 PAT scope，再恢复工作区角色并调用相同 `authz` 角色矩阵；scope 本身不等于角色授权。默认角色为：owner/admin 拥有 read/write/render，member 只有 read/write，见 `example/cmd/app/main.go:527`。

---

## 7. C4 Level 3D：Node Package 接入组件

### 7.1 上传与嵌入时序

```mermaid
sequenceDiagram
    autonumber
    participant Author as Agent / 导出工具
    participant TS as tovideo / free-scene
    participant API as Go HTTP / MCP
    participant Ingest as IngestNodePackage
    participant Store as storagex
    participant Embed as video_embed_node
    participant DB as video_project.ir

    Author->>TS: Node Intent 或自由 SVG
    TS-->>Author: manifest.json + bundle.json + 资产/字体
    Author->>API: multipart manifest + bundle
    API->>Ingest: principal + 原始字节
    Ingest->>Ingest: 成员、大小、严格 schema、profile、派生 key
    Ingest->>Ingest: raw SHA + canonical semantic hash + 递归能力校验
    Ingest->>Store: 内容寻址、幂等写入；不覆盖不同字节
    Ingest-->>Author: manifestKey / bundleKey / degraded / alreadyExisted
    Author->>Embed: manifestKey + atFrame/atBeat + 资产/字体绑定
    Embed->>Store: Load：再次校验 package 与每个绑定字节哈希
    Embed->>DB: Mutate：NodeRef + 原生 viewport + 窗口 + 全量 IR 校验
    DB-->>Author: element_id + new project version
```

### 7.2 Go 加载器的信任边界

`NodePackageLoader.Load` 在每次预览/渲染使用时重新读取并验证，而不是只在上传时验证一次，见 `example/internal/video/app/node_package.go:190`：

- Manifest/Bundle 使用严格 JSON envelope，envelope 未知字段拒绝；Go 不解释的视觉 payload 保留为 `RawMessage`，由固定 Node Consumer 按 consumer profile 处理，不能把它理解为 Go 对所有视觉字段做了完整 schema 重写。
- `manifestVersion=1`、`artifactProtocol=9`、`consumerProfile=reference-svg-v9@1`。
- Manifest、NodeRef、Artifact 的 key、双哈希、frameCount、FPS、viewport、requirements、assets、fonts、anchors、events 相互一致。
- 所有 storage key 必须位于同一 `video/<workspace>/` 下，Node 键还必须位于 `/nodes/`。
- Bundle 原始字节 SHA-256 与 canonical JSON 语义哈希分别复算。
- 递归深度不超过 16；instances 与 children 数量一致；motion target、线性 hold、严格递增关键帧及帧域合法。
- 每个 Artifact 资产和字体都必须有且仅有一个绑定；绑定字节本身也做 SHA-256 校验。
- 单对象上限：Manifest 1 MiB、Bundle 16 MiB、每个资产/字体 64 MiB。

### 7.3 NodeRef 与时间窗口

`NodeRef` 是 Go IR 内的宿主描述，不是编译器输入，见 `example/internal/video/app/node_ir.go:13`：

- 引用 Manifest/Bundle 及双哈希。
- 记录 `frameCount`、整数 FPS、原生 viewport。
- `atFrame` 与 `atBeat` 必须且只能选择一个。
- 元素宽高必须等于原生 viewport；禁止普通 `startFrame/endFrame` 和宿主动画，内部动效由 Bundle 自己拥有。
- 宿主窗口为 **`[S, S+N)`**，`S=atFrame` 或 `BeatFrame(atBeat)`；节点首帧可见。
- 普通原生元素使用 **`[StartFrame+1, EndFrame]` 的闭区间语义**，二者不能混用，见 `example/internal/video/app/node_timing.go:5` 与 `example/internal/video/app/ir.go:218`。

### 7.4 `reference-svg-v9@1` 能力矩阵

| Artifact capability | Go Node Consumer 行为 |
|---|---|
| `rect` / `ellipse` | 原生支持，按已解析 frame/style 绘制 |
| `text` / `text-metrics` | 原生支持，重放已定 lines；不重测、不重换行 |
| `image` | 原生支持；SVG `<image preserveAspectRatio="xMidYMid meet">` |
| `svg-path` / `stroke-draw` | 原生支持，折线/shape/关系路径与按弧长 draw progress |
| `rough-path` | 原生支持，因为粗糙几何已由编译器烘进 points |
| `affine-transform` | 原生支持，围绕 frame 中心按 translate → rotate → scale |
| `line-boil` | **记录的静态降级**：要求存在匹配的 `boil-polyline@v1` 声明；Go 不实现逐帧沸腾 |
| `video-frame-sampling` | **拒绝**，Node Consumer 没有 video 绘制分支 |
| `video-playback` | **拒绝** |
| 词表外能力或重复 required token | **拒绝** |

能力判定代码：`example/internal/video/app/node_package.go:453`。因此，“编译成功”不等于“任意宿主可渲染”；宿主能力校验是 ABI 的一部分。

---

## 8. C4 Level 3E：浏览器 Projector 与 Player

### 8.1 Projector 的两种资源策略

```mermaid
flowchart TB
    IR["Go IR + verified Node Packages"]
    Beat["ResolveBeats<br/>语义节拍 → 平面帧"]
    Resolver{"AssetResolver"}
    Preview["PreviewResolver<br/>/api/video/files/<key>"]
    Render["DataURIResolver<br/>storagex bytes → data URI"]
    HTML["自包含 HTML<br/>IR JSON + 固定脚本 + 固定字体 + Node payload"]
    CSP["Preview：no-store + script hash CSP"]
    Capx["Render：Chrome setDocumentContent<br/>无 HTTP serving"]

    IR --> Beat --> Resolver
    Resolver --> Preview --> HTML --> CSP
    Resolver --> Render --> HTML --> Capx
```

Projector 嵌入四类固定内容：vendored GSAP、`timeline-builder.js`、`node-consumer.js`、Noto Sans SC subset；品牌字体通过同一个 Resolver 处理，见 `example/internal/video/app/projector.go:19`。

预览 HTML 的安全边界：

- IR 放在不可执行的 `script[type=application/json]` 数据块，并对 JSON/`</script>` 闭合做转义。
- 可执行 inline script 是固定字节，CSP 用其 SHA-256 精确放行；hash 无法计算时拒绝提供预览。
- 响应包含 `default-src 'none'`、受限 img/font/media、`frame-ancestors 'self'`、`base-uri 'none'`、`form-action 'none'`、`nosniff` 和 `Cache-Control: no-store`，见 `example/internal/video/adapters/http/routes.go:178`。

### 8.2 Timeline Builder

`timeline-builder.js` 负责原生 IR：

- 创建 `window.__timelines.main = gsap.timeline({paused:true})`，同时暴露 `window.__player.seek/play/pause/durationFrames`。
- 总帧数使用与 Go 相同的 `ceil(max(meta, voice) × fps)` 和 `1e-9` 相对 snap，避免浮点误差多出一帧。
- 用零时长 `set` 和明确起始态保证任意 seek 方向都得到同一画面，不依赖播放过程中才触发的回调。
- `ready` 等待 `document.fonts.ready` 与所有 `img.decode()`；资源/节点异常通过 `window.__player.error` 使 capx 失败关闭。
- `onUpdate` 根据 timeline 当前时间重放 Node Consumer，因此 capx 直接 `tl.pause(t,false)` 也不会绕过节点渲染。
- 预览 iframe 通过受限 `postMessage` 接收 seek/play/pause，并向 Studio 回传状态。

### 8.3 Fixed Node Consumer

`node-consumer.js` 只消费公开 Bundle，不含编译器、Provider、网络、`eval` 或任意产物脚本，见 `example/internal/video/app/node-consumer.js:1`：

- 对每个 motion track 做分段线性采样和首末 hold。
- 每帧根据目标 host frame 重绘 SVG，元素、实例、关系和 track 状态都是帧的纯函数。
- 文本使用 Artifact 已确定的 lines；资产和字体由 Go 绑定后注入。
- 递归实例使用 `frameOffset` 换算局部帧，父子 opacity 相乘；子时间线结束后保持末帧。
- 页面背景只由根 Manifest 的 `background: page` 显式决定；递归子节点永远不画整页底色。
- 任一节点渲染异常会清空节点内容并设置 `window.__player.error`，不会把错误文本当作一帧继续交付。

---

## 9. C4 Level 3F：异步渲染与 capx 组件

### 9.1 渲染组件图

```mermaid
flowchart TB
    Submit["SubmitRender"]
    Cap["CapAvailable<br/>无副作用前置门"]
    Params["RenderParams validate/normalize"]
    Snapshot["IR Snapshot + FramesTotal"]
    Tx["ONE PostgreSQL TX<br/>quota + video_render + river_job + audit"]
    Queue["River queue: video<br/>kind: video_render"]
    Worker["Worker.Work<br/>终态短路 + CAS + progress"]
    Budget["renderJobBudget<br/>5min + 1.5s/frame，cap 90min"]
    Projector["DataURI Projector<br/>+ NodePackageLoader"]
    Chrome["capx LocalChromeRenderer<br/>RenderFrames / SeekFrames"]
    Pipe["os.Pipe + FrameWriter<br/>PNG stream"]
    Encode["EncodePNGStream<br/>H.264 / yuv420p"]
    Mux["MuxAV<br/>voice + BGM + volumes"]
    Sub["SRT → burn / soft / none<br/>burn 无 libass 时记录降级 soft"]
    Store["output.mp4 + thumb.png"]
    Observe["Audit + WS + logs"]
    Recover["Cancel / SweepOrphans / Reconciler"]

    Submit --> Cap --> Params --> Snapshot --> Tx --> Queue --> Worker
    Worker --> Budget --> Projector --> Chrome --> Pipe --> Encode --> Mux --> Sub --> Store
    Worker --> Observe
    Recover --> Worker
    Recover --> Observe
```

### 9.2 提交事务与幂等

`SubmitRender` 的顺序是架构不变量，见 `example/internal/video/app/service.go:1344`：

1. 成员/平台管理员检查。
2. `CapAvailable()`；不可用直接 `503 E_NOT_CONFIGURED`，**在 quota、render row、job 之前失败**。
3. 纯参数校验；不支持的 FPS、越界尺寸/面积或 BGM 音量在副作用前拒绝。奇数 width/height 则在执行阶段由 `capx.FrameSpec.Validate` 拒绝，见 `platform/capx/renderer.go:104`；此时按 Worker 失败与配额补偿路径处理。
4. 读取项目和可选 `expectedVersion`，规范化 FPS/尺寸/字幕默认值。
5. 计算 `quota_period`、`renderID` 和 `DurationFrames`。
6. **同一事务**中：
   - `ConsumeWithTx` 扣一个 `video_renders_monthly`；
   - 插入 `video_render(status=queued, ir_snapshot, params, frames_total, submission_key, quota_period)`；
   - `river.InsertTx` 插入 `video_render` kind、`video` queue 的 job；
   - `RecordTx(video.render.created)`。
7. 提交后才返回 queued render。

幂等由两层保证：

- Quota 的 idempotency key 重放时，读取并返回首次 render，不重复扣费。
- `(workspace_id, submission_key)` 的部分唯一索引防止无 quota port 或竞争条件下的重复行；唯一冲突也回读首次 render。

因此，“配额已扣但没有任务”“任务已建但没有配额”“任务已建但没有 River job”不会由正常提交路径产生。

### 9.3 Worker 状态机

```mermaid
stateDiagram-v2
    [*] --> queued: SubmitRender commit
    queued --> running: Worker guarded UPDATE
    running --> succeeded: pipeline + output stored
    running --> failed: deterministic failure / budget / validation
    queued --> failed: Reconciler: river discarded/cancelled
    running --> failed: Reconciler / boot orphan sweep
    queued --> interrupted: user cancel
    running --> interrupted: user cancel / execution context canceled
    interrupted --> failed: Reconciler closes residual drift
    succeeded --> [*]
    failed --> [*]
    interrupted --> [*]
```

关键语义：

- `Work` 一开始读取 `video_render.ir_snapshot`，后续项目编辑不会改变在途渲染。
- `succeeded/failed/interrupted` 在执行入口直接短路，防止 River at-least-once 重试重复渲染、重复上传或重复释放配额。
- 状态 UPDATE 使用行锁和允许状态集合；输掉终态竞争的尝试返回 `ErrTerminalSkip`，不能复活已完成任务。
- 每 15 帧及最后一帧持久化进度并发送 `video.render.updated`。
- 普通确定性失败在已完成 `fail()` 后用 `river.JobCancel` 标记不再重试；执行 context 被取消则标记 interrupted 并返回取消错误。
- 单任务内部预算为 `5min + 1.5s × frames`，最大 90 分钟；预算超时时用脱离已取消 context 的短 context 完成失败持久化。
- `released_at` 在终态 CAS 中作为一次性补偿凭证；只有赢得 claim 的执行者可以释放配额，且释放目标是提交时冻结的 `quota_period`，不是“当前月份”，见 `example/internal/video/render/store.go:35`。

### 9.4 正式出片流水线

`capx` 构建下的实际处理顺序见 `example/internal/video/render/render_pipeline.go:46`：

1. **快照验证**：Worker 再跑一次 `videoapp.Validate`，防止旧客户端/旧快照绕过新规则。
2. **资源物化**：图片、Node 资产和字体经 `DataURIResolver` 内联；voice/BGM 写入临时文件，声明但无法读取的音轨是硬错误。
3. **投影**：`Projector.HTML` 生成包含原生 IR、Node Bundle、固定 GSAP/builder/consumer 和字体的零网络文档。
4. **逐帧捕获**：`capx.RenderFrames` 对 `window.__timelines.main` 依次 seek；每次 capture 前检查 player error。
5. **流式编码**：PNG 经长度前缀 `FrameWriter` 和 `os.Pipe` 直接进入 `EncodePNGStream`，无需落完整 PNG 序列；编码 goroutine 的 panic 会转为错误，避免击垮整个 API/worker 进程。
6. **音频混流**：按 IR 的 voice/BGM 音量及可选 BGM override 调 `MuxAV`。
7. **字幕**：`Words → SRT`；`burn` 用 libass，`soft` 用 mov_text，`none` 不加字幕。`burn` 遇到无 libass 时降级为 soft，并通过日志、审计 meta 和 WS note 明确记录。
8. **交付**：写 `video/<ws>/renders/<renderID>/output.mp4`；再从**最终编码产物**抽取首帧写 `thumb.png`，缩略图失败仅警告，不影响已成功的主产物。
9. **终态**：更新 succeeded、审计 `video.render.completed`、发送终态 WS。

默认 `!capx` 构建只编译 stub：保留 Worker 状态机与可观察失败，但不包含 chromedp 依赖，见 `example/internal/video/render/stub.go:11`。

### 9.5 取消、孤儿与漂移恢复

| 机制 | 触发 | 行为 | 配额与通知 |
|---|---|---|---|
| 用户取消 | REST/MCP cancel，状态 queued/running | 同事务风格 CAS 为 interrupted；若 Worker 在同进程，调用注册的 cancel func 中断 capture/encode | `released_at` 防重复；按原 period 释放；审计与 WS；见 `example/internal/video/render/cancel.go:43` |
| 执行取消 | drain、JobTimeout、用户 context | 用 `context.WithoutCancel` 的短补偿 context 写 interrupted 和释放配额 | 记录 interrupted 审计；返回执行取消错误 |
| 启动 orphan sweep | 进程启动时，running 且超过 10 分钟未更新 | 批量标记 failed | 同样一次性 claim、period-fixed release 和审计 |
| Reconciler：River 终态漂移 | 每 5 分钟发现 business queued/running/interrupted，但 job discarded/cancelled | 标记 failed | 释放、审计、WS；见 `example/internal/video/render/reconciler.go:268` |
| Reconciler：僵尸 running | River 仍 running，但业务行 30 分钟无进度 | 标记 failed，错误说明 stale | 同上；每轮最多 500 行 |

取消注册表是**进程内**优化：跨进程取消仍可通过数据库终态阻止后续完成，但若要多实例部署，应把“跨实例立即中断浏览器”视为独立设计工作，不能假定当前内存 registry 能广播。

### 9.6 编码前预览与编码后验帧

两条“眼睛”路径刻意分开：

| 路径 | 输入真值 | 实现 | 缓存/限额 |
|---|---|---|---|
| `video_snapshot_frame` / `video_preview_frames` | 当前项目 IR 的 HTML 投影，尚未编码 | capx `SeekFrames` 直接跳帧；不支持 direct seek 的 Renderer 回退逐帧 walk | 进程内 LRU 32 张、TTL 5 分钟；key 包含 tenant/project/version scope、HTML digest、frame、尺寸、FPS、scale；单次 MCP 2 分钟上限 |
| `video_render_frames` | 已成功 render 的最终 MP4 | storagex 物化临时 MP4，ffmpeg 按秒抽 PNG，随后删除临时文件 | 2–6 个时间点；必须 succeeded 且有 output；越界时间由 ffmpeg 错误显式返回 |

快照缓存不仅依赖调用方 version，还依赖实际 HTML 内容摘要和租户 scope，避免跨项目/跨租户串图，见 `example/internal/video/render/snapshot.go:36`。

---

## 10. C4 Level 4：关键代码与数据契约视图

C4 的 Level 4 不应变成逐行代码说明；本章只描述会跨模块、跨进程或跨语言传播的契约。

### 10.1 契约版本与兼容性矩阵

| 契约 | 当前版本 | 生产者 | 消费者 | 兼容策略 |
|---|---|---|---|---|
| Node Intent | 主常量 `5`；解析器接受 `5`、`6` | Agent / Pack / Free Scene | Node Compiler | 封闭词表；v6 是递归结构化 Props 的增量迁移；不适用定义输入版本时显式拒绝 |
| Node Artifact | `protocolVersion: "9"` | Node Compiler | ArtifactBundle、参考宿主、Go Loader | 严格 schema；旧 Artifact 重新编译，不静默补新字段 |
| ArtifactBundle | 递归 `artifact + children` | Node Compiler | 各 Node 宿主 | children 与 instances 同序同数；深度受限；子公共 Boundary 隔离父身份 |
| NodePackageManifest | `manifestVersion: "1"` | `buildNodePackageTexts` / Free Scene | Go Node Loader | 必须 `artifactProtocol: "9"` 和 `reference-svg-v9@1`；`background` 必填 |
| Video Intent | `specVersion: "1"` | 上层视频作者 | Video Composer | 严格场景/转场/音频字段 |
| Video Artifact | `protocolVersion: "1"` | Video Composer | HyperFrames Adapter | 严格 schema + 场景、帧率、视口、资产、字幕、转场、音频交叉校验；**Go 不消费** |
| Go Video IR | `schemaVersion: 1` | Studio / Agent / scriptgen | Go Projector / Worker | 写时严格；读取时通过 normalize 清理旧 row-version 痕迹；与项目行 version 分离 |
| NodeRef | Go IR 内嵌结构 | `video_embed_node` 或 IR 编辑 | Go Loader / Projector | 原生 viewport、FPS、双哈希、半开窗口、完整资产/字体绑定 |
| RenderArgs | `kind: "video_render"` | SubmitRender | River Worker | JSON 只含 `render_id`；执行真值从 DB snapshot 读取 |
| WS events | `video.ir.updated`、`video.render.updated` | Service / Worker / Reconciler | React Studio | 项目 scope 隔离；WS 丢失由重连失效与活跃渲染轮询补偿 |

版本常量证据：`tovideo/node-compiler/src/contract/version.ts:27`、`tovideo/video-composer/src/contract/video.ts:15`、`example/internal/video/app/ir.go:636`。

### 10.2 Node Artifact 与 Manifest 的逻辑模型

```mermaid
flowchart TB
    Bundle["ArtifactBundle"]
    Artifact["NodeArtifact 9"]
    Scene["scene<br/>viewport / elements / relations / instances / style"]
    Temporal["temporal<br/>frameRate / frameCount / windows / instants"]
    Motion["motion<br/>tracks / frameCount"]
    Boundary["boundary<br/>anchors / events / frameDomain / capabilities"]
    Assets["assets[]<br/>assetId / mimeType / hash / intrinsicSize / media?"]
    Provenance["provenance<br/>definition + algorithm + style + layout +<br/>context/assets/measurement identities"]
    Children["children[]<br/>递归 ArtifactBundle"]
    Manifest["NodePackageManifest 1<br/>keys + dual hashes + background +<br/>viewport/FPS/frames + requirements +<br/>assets/fonts/anchors/events"]
    Ref["Go NodeRef<br/>atFrame/atBeat + asset/font bindings"]

    Bundle --> Artifact
    Bundle --> Children
    Artifact --> Scene
    Artifact --> Temporal
    Artifact --> Motion
    Artifact --> Boundary
    Artifact --> Assets
    Artifact --> Provenance
    Bundle -. "identity + descriptive projection" .-> Manifest
    Manifest -. "placement + physical bytes" .-> Ref
```

双哈希不可混淆：

- `bundleHash = SHA256(stableStringify(bundle))`：语义身份，canonical JSON 对象键排序、数组保序、ECMAScript 数字/字符串形式。
- `bundleBytesSha256 = SHA256(actual bundleText bytes)`：实际存储字节完整性。
- Go 在 `example/internal/video/app/node_canonical.go:15` 独立实现 canonical JSON 与语义哈希，避免把“文件恰好一样”误当作“语义一定一致”，也避免只验证语义而接受存储字节被替换。

### 10.3 时间模型对照

| 模型 | 帧域/窗口 | 规则 |
|---|---|---|
| Node Artifact | 可渲染 `[0, frameCount-1]` | track keys 严格递增；线性插值；首前末后 hold；未声明属性用 opacity=1、progress=1、translate=0、scale=1、rotation=0 |
| Go 原生 Element | `[StartFrame+1, EndFrame]`，末端包含 | builder 用半帧 epsilon 的零时长 set 实现；未设置窗口则全片可见 |
| Go Node Element | `[S,S+N)` 半开 | `S=atFrame/BeatFrame`；局部帧 `hostFrame-S`；禁止普通元素窗口和宿主动画 |
| Node 子实例 | `parentLocal-frameOffset` | 子帧为负时不画；超过子末帧时保持末帧；父子 opacity 相乘 |
| Go 全片帧数 | `ceil(max(meta.durationSec,voice.durationSec) × fps)`，至少 1 | 乘积先按 `1e-9` 相对容差吸附到整数再 ceil；Go 与 JS 共用定义 |
| Video Artifact | 场景为全局半开窗口 | 相邻转场 overlap 只扣一次；字幕、音频窗口与总帧数使用同一求解结果 |

### 10.4 PostgreSQL 数据模型

```mermaid
erDiagram
    WORKSPACE ||--o{ VIDEO_PROJECT : owns
    VIDEO_PROJECT ||--o{ VIDEO_RENDER : snapshots
    VIDEO_PROJECT ||--o{ VIDEO_ASSET : registers
    WORKSPACE ||--o{ VIDEO_ASSET : scopes

    VIDEO_PROJECT {
        uuid id PK
        uuid workspace_id FK
        string title
        jsonb ir
        int version
        string created_by
        string updated_by
        timestamptz created_at
        timestamptz updated_at
    }
    VIDEO_RENDER {
        uuid id PK
        uuid project_id FK
        uuid workspace_id
        string status
        jsonb params
        jsonb ir_snapshot
        int frames_done
        int frames_total
        string output_key
        string error
        string submission_key
        string quota_period
        timestamptz released_at
        string created_by
        timestamptz finished_at
    }
    VIDEO_ASSET {
        uuid id PK
        uuid workspace_id FK
        uuid project_id FK
        string key UK
        string kind
        int bytes
        string sha256
        string content_type
        timestamptz created_at
    }
```

补充约束：

- `video_project`、`video_asset` 对工作区和项目使用外键级联；`video_render.project_id` 也级联，但有 queued/running/interrupted 时服务层拒绝删除项目，防止遗留 River job。
- `video_render.workspace_id` 是为配额、审计和列表查询做的反规范化，所有业务查询仍带 workspace 谓词。
- `(workspace_id, submission_key)` 唯一索引仅对非空 key 生效。
- River job 与 render 的关联是 `river_job.kind='video_render'` 且 `args->>'render_id'=video_render.id`，不是数据库外键；Reconciler 显式限定 kind，避免跨队列误修。
- `video_asset.kind` 实际使用 image/audio/font；迁移中的注释没有完全列出后续 font 扩展，以代码为准。
- Node manifest/bundle 采用 storagex 内容寻址，不单独建 Node 表；Go IR 中的 NodeRef 与对象哈希共同建立引用。

表结构证据：`example/cmd/app/migrations/1005_video_project.up.sql:3`、`example/cmd/app/migrations/1006_video_render.up.sql:2`、`example/cmd/app/migrations/1009_video_render_idem.up.sql:8`、`example/cmd/app/migrations/1011_video_asset.up.sql:10`。

### 10.5 对象存储布局

| 对象 | Key | 所有权/访问依据 |
|---|---|---|
| 上传素材 | `video/<ws>/assets/<projectID>/<sha256>.<ext>` | `video_asset` 行 + workspace；项目删除时显式批量清理 |
| Node Manifest | `video/<ws>/nodes/<bundleHash>.manifest.json` | Node Loader 的工作区、哈希和 Manifest 校验；不是通用上传下载对象 |
| Node Bundle | `video/<ws>/nodes/<bundleHash>.bundle.json` | 同上；供 Projector 服务端加载 |
| Node 资产/字体 | 由绑定提供的 `video/<ws>/...` key | 上传登记/物理存在校验 + Node Loader 对绑定字节 SHA 的复核 |
| 成片 | `video/<ws>/renders/<renderID>/output.mp4` | 对应 `video_render` 行 + workspace；授权 Range 下载 |
| 缩略图 | `video/<ws>/renders/<renderID>/thumb.png` | 与成片相同 render 命名空间和授权依据 |

素材采用内容寻址，同内容重复上传幂等；Node Package 也不覆盖同 key 下的不同字节。文件下载不是“知道 key 即可读”，而是第 13.1 节所述的三层授权。

---

## 11. C4 动态视图：典型端到端场景

### 11.1 Agent 主导的创作—预览—出片闭环

```mermaid
sequenceDiagram
    autonumber
    participant A as Agent
    participant M as Go video_* MCP
    participant S as ProjectService
    participant DB as PostgreSQL
    participant C as capx / Chrome
    participant Q as River Worker
    participant F as ffmpeg / Store

    A->>M: create_project + compose（或精细 IR 编辑）
    M->>S: PAT scope + role 检查后的调用
    S->>DB: 事务保存 IR + audit；commit 后 WS
    A->>M: inspect / validate
    M-->>A: IR + anchor resolutions / diagnostics
    A->>M: snapshot_frame / preview_frames
    M->>S: 读取当前 IR
    M->>C: 零网络 HTML + direct seek
    C-->>A: PNG base64（编码前真值）
    A->>M: render（确认创意后）
    M->>S: SubmitRender + request_id
    S->>DB: quota + render snapshot + River job + audit（ONE TX）
    M-->>A: render_id / queued
    Q->>DB: queued → running
    Q->>C: RenderFrames
    C->>F: PNG stream → encode/mux/subtitles → output.mp4
    Q->>DB: succeeded + output_key
    Q-->>A: WS progress/terminal；也可 get_render 轮询
    A->>M: render_frames
    M->>F: 从最终 MP4 抽帧
    F-->>A: 编码后真值 PNG
```

### 11.2 人类与 Agent 协作

- React Studio 与 MCP 调用同一个 `ProjectService`，不存在“Agent 私有项目格式”。
- IR 更新通过 `video.ir.updated` 通知浏览器重新获取项目和版本。
- 渲染进度优先走 `video.render.updated`；连接未开、订阅被拒或超过阈值无帧时，前端仅对活跃渲染每秒轮询，见 `example/web/src/pages/VideoStudioPage.tsx:36`。
- `expected_version` 防止浏览器和 Agent 互相盲写；冲突返回 `409 E_VIDEO_VERSION_CONFLICT`，调用方应刷新后重试，而不是强制覆盖。

---

## 12. 部署视图与运行配置

### 12.1 当前部署拓扑

```mermaid
flowchart TB
    subgraph Client["客户端机器"]
        Browser["React Studio + preview iframe"]
        MCPClient["MCP Client"]
    end

    subgraph AppHost["应用主机 / 当前 example"]
        Go["Go 单进程<br/>HTTP + MCP + River Worker + Reconciler"]
        Chrome["Chrome warm pool<br/>默认 PoolSize 1"]
        FFmpeg["ffmpeg 子进程"]
        Local[("本地 data/video<br/>assets + tmp")]
        Go --> Chrome
        Go --> FFmpeg
        Go --> Local
    end

    DB[("PostgreSQL<br/>业务 + River schema")]
    Browser -->|"HTTPS / WS（生产经代理）"| Go
    MCPClient -->|"PAT / MCP"| Go
    Go --> DB

    subgraph Authoring["独立创作/编译环境"]
        Node["Node.js 22+<br/>tovideo CLI / stdio MCP"]
        Resvg["resvg"]
        Edge["可选 Edge / WAAPI"]
        HF["可选 HyperFrames"]
        Node --> Resvg
        Node --> Edge
        Node --> HF
    end

    Node -->|"离线导出，经 API 上传"| Go
```

当前特征是：

- API、MCP、River Worker 和 Reconciler **同进程**，但队列和状态在 PostgreSQL 中，逻辑上可拆分。
- 本地对象目录和内存取消注册表/快照缓存使当前实例具有本地状态；多实例不是无条件水平扩展。
- Chrome 渲染并发同时受 River `MaxWorkers` 与 capx `PoolSize` 限制，两者默认都为 1；调大队列前必须同时评估浏览器内存和 ffmpeg CPU。
- tovideo 是独立 Node.js 22+ 工具链，可在开发机/CI/创作环境运行；Go 应用启动不依赖它。
- capx 只声明本地 Chrome 为当前已消费路径；remote renderer 扩展点不等于当前已部署的远程渲染服务，见 `platform/capx/capx.go:31`。

### 12.2 构建与可用性门

| 层级 | 条件 | 行为 |
|---|---|---|
| Go 构建标签 | 未加 `capx` | 使用 stub pipeline；业务可编译运行，实际渲染/截图报未配置 |
| 运行开关 | 当前 `capx.Config.Enabled=&mcpOn` | `PLOYKIT_MCP_ENABLED=1` 同时打开 Go MCP 和 capx 探测；因此它也会影响 REST 渲染可用性 |
| 工具探测 | Chrome 与 ffmpeg 均找到 | `Runtime.Available()` 才为 true；失败只记录 boot warning，不拖垮整个产品 readiness |
| 提交门 | `CapAvailable()==true` | 不满足时无 quota、render row 或 job 副作用 |
| Node 能力门 | Go 支持 `reference-svg-v9@1` 所需能力 | 不支持即拒绝；只有 line-boil 有显式静态降级 |

### 12.3 主要配置和资源预算

| 配置/常量 | 当前默认 | 作用 |
|---|---:|---|
| `VIDEO_DATA_DIR` | `data/video` | storagex 根目录为其下 `assets` |
| `VIDEO_TMP_DIR` | `data/video/tmp` | 音频、SRT、编码中间片等临时文件 |
| `CAPX_CHROME_PATH` / `CAPX_FFMPEG_PATH` | 空，自动探测 | 显式指定外部可执行文件 |
| `CAPX_RENDER_WORKERS` | 1 | 专用 `video` River queue 并发 |
| capx `PoolSize` | 1 | warm Chrome 实例和浏览器硬并发；main 未覆盖 |
| `CAPX_RENDER_JOB_TIMEOUT`（River client） | 95 分钟 | River JobTimeout 和 SoftStopTimeout；RescueStuckJobsAfter 再加 15 分钟 |
| Worker `renderJobBudget` | 5 分钟 + 1.5 秒/帧，最大 90 分钟 | 任务自身更精确的确定性超时 |
| River `MaxAttempts` | 2 | 队列级最大尝试；确定性业务失败通过 JobCancel 禁止重试 |
| `CAPX_RECONCILE_INTERVAL` | 5 分钟 | 漂移扫描周期 |
| `StaleAfter` | 30 分钟 | 无进度 running 的僵尸判定 |
| `OrphanAfter` | 10 分钟 | 启动时 running orphan 判定 |
| `ProgressEveryN` | 15 帧 | 进度 UPDATE + WS 频率 |
| 快照缓存 | 32 张、5 分钟 | 进程内 LRU/TTL |
| MCP 预览时限 | 2 分钟 | 单帧/批量编码前截图硬上限 |
| TTS / Aligner 调用时限 | 各 60 秒（接线后） | 外部词表派生；失败降级估算 |
| REST 素材 | 50 MiB | multipart 大素材；魔数与声明 MIME 必须一致 |
| MCP 素材 | 700 KiB 原始字节 | 控制 base64 后仍适应 `/mcp` body 限制 |
| Node 上传 | Manifest 1 MiB；Bundle 16 MiB | 流式 multipart 按 part 限读；另有资产 64 MiB、递归 16 层 |
| `TOVIDEO_PACK_MANIFEST` | 未设置则只含内建定义 | tovideo stdio MCP 的 Pack 清单入口 |
| `TOVIDEO_MEASUREMENT` | 默认真实测量 profile；可配置 fake | tovideo authoring MCP 的测量实现选择 |

### 12.4 当前配置中的一个明确不一致

代码当前把同一个 `CAPX_RENDER_JOB_TIMEOUT` 用在两处，但**未设置环境变量时的 fallback 不同**：

- River `JobTimeout` / `SoftStopTimeout` 默认 95 分钟：`example/cmd/app/main.go:1369`。
- `videoRunner.StopWait` 与独立 drain budget 默认 15 分钟 + 1 分钟：`example/cmd/app/main.go:1396` 和 `example/cmd/app/main.go:2018`。

因此默认配置下，River soft-stop 设计为 95 分钟，而外层停止等待约为 16 分钟；显式设置该环境变量时两边才使用同一个基数。此处是**代码现状观察，不是推荐的架构原则**。部署评审应单独确认这一窗口，不能只看注释中的“job-timeout sized”。

---

## 13. 横切架构：安全、可靠性与可观测性

### 13.1 多租户与授权链

| 层 | 控制 | 代码依据 |
|---|---|---|
| 身份 | 全局 Authenticate；REST `wsMW` 填充 workspace；MCP 从 PAT scope/显式 workspace 解析 | `example/internal/video/adapters/http/routes.go:63`；`example/internal/video/adapters/mcp/tools.go:115` |
| 角色 | owner/admin：read/write/render；member：read/write；自定义角色仍走同一 Authorizer | `example/cmd/app/main.go:527` |
| PAT | scope 必须允许 workspace 和 permission，但不是角色授权的替代品 | `example/internal/video/app/service.go:329` |
| 成员 | 服务层再次 `IsMember`；平台管理员按装配策略例外 | `example/internal/video/app/service.go:308` |
| 数据行 | 项目、渲染、资产查询带 `workspace_id`；跨租户 ID 与不存在尽量采用相同 404 | `example/internal/video/app/service.go:781` |
| 文件 key | 先解析 `video/<ws>/`，再检查成员，再检查 `video_asset` 或 `video_render` 所有权记录 | `example/internal/video/adapters/http/routes.go:308` |
| 文件存在性 | 外租户、未登记、已级联删除与不存在统一为 404，降低枚举泄漏 | 同上 |
| WebSocket | `video:<projectID>` 订阅解析项目工作区并做访问检查；未装配时 fail closed | `example/cmd/app/main.go:1002` |
| Node 包 | key 同工作区、双哈希、递归结构、能力和每个绑定字节都校验 | `example/internal/video/app/node_package.go:190` |

本地文件服务支持 Range/HEAD/If-Range，缓存为 `private,max-age=300`；SVG/HTML 以 attachment 下载，避免直接导航执行。S3 预签名是 `FileServer` 抽象支持的方向，但当前 main 没有装配该实现。

### 13.2 内容与执行安全

- 外部 URL 不作为图片、Node、字体或音频源；存储 key 必须属于当前工作区，缩小 SSRF 与跨租户引用面。
- 上传执行 MIME allowlist 和 magic-byte 一致性检查；REST/MCP 共用同一服务。
- 自由 SVG 先 sanitize，再作为图片数据使用；Node Artifact 永远是数据，Go/JS 宿主不执行其中的逻辑。
- 正式 render 文档通过 `Page.setDocumentContent` 注入，资源以 data URI 提供，不经业务 HTTP 服务；capx 会话还负责浏览器网络限制与 player error 检查。
- 预览以固定脚本 hash CSP、no-store、受限 source 和 `frame-ancestors 'self'` 提供服务。
- Projector 对用户文本采用 JSON/样式白名单和固定 DOM API，不把 Artifact 或 IR 当作任意 HTML/JS 注入。

### 13.3 审计、事件与真值来源

- IR 变更审计在同一事务，提交后 WS 只作为通知，不作为数据库真值。
- 渲染创建同事务审计；完成、失败、中断由 Worker/Reconciler/Cancel 记录。
- Node ingest 和 embed 是元数据操作，不消耗渲染 quota，但记录 hash、字节、帧数、资产/字体数、consumer profile 和 degraded。
- React 查询以 PostgreSQL 为真值；WS 用于即时更新，断线通过重连失效和轮询补偿。
- `error` 列在成功行可承载非致命降级 note，状态字段才驱动状态机；前端只应在 failed/interrupted 上把它当错误展示。

### 13.4 质量属性对照

| 质量属性 | 架构机制 | 明确边界 |
|---|---|---|
| 编译确定性 | 密封注册表、冻结 Provider 快照、seed、Rational、canonical JSON、严格 schema | Provider 的字体指纹等也属于输入；换 Provider/字体可改变 Artifact |
| 截帧确定性 | 固定 HTML、暂停 GSAP、绝对 seek、字体/图片 ready、data URI、无墙钟/随机 | capx 承诺同机同输入 PNG；不承诺跨机器/浏览器像素一致 |
| 参考后端验证 | raw RGBA hash、随机 seek、第二 WAAPI 后端语义对照 | MP4 字节、跨栈字体/AA 不作为统一像素判据 |
| 租户隔离 | workspace 行谓词、角色+PAT、文件所有权记录、Node key/绑定校验、租户化快照 cache | 多实例下的本地缓存/临时目录仍需独立运维控制 |
| 一致性 | Mutate 短事务、乐观锁、提交后 WS、渲染快照、提交原子事务 | 外部 TTS/存储调用刻意放到行锁外，并用版本/音轨漂移复核 |
| 可靠性 | 终态短路、状态 CAS、released_at 一次性补偿、period-fixed release、Reconciler、orphan sweep | 多实例立即取消和共享存储需要额外设计 |
| 可观测性 | 结构化错误码、诊断、审计、日志、WS、成品/预览两类图像反馈 | capx 是可选能力，不应让整个产品 readiness 随 Chrome/ffmpeg 失败 |
| 可扩展性 | Pack SDK、Provider SPI、宿主 Artifact、Go Ports、Resolver、pipeline build tag | 扩展必须遵守封闭协议；不能借扩展绕过能力或租户边界 |
| 性能 | PNG 流式编码、Chrome warm pool、直接 seek、快照 LRU、批量预览、每 15 帧进度 | 单帧浏览器成本高；River 与 Chrome pool 默认串行是保护而非无限吞吐设计 |

---

## 14. 当前架构限制与工程注意事项

这些是从代码直接得到的边界，不应在后续设计或演示中被忽略：

1. **Node 集成不等于 Video 集成。** Go 只能导入 Node Package；`video-composer` 的多场景转场、字幕、音频计划没有 Go 导入路径。若需整片互通，必须新增明确映射或宿主，不可把 VideoArtifact 当 Node Bundle 上传。
2. **两套时间线并存。** tovideo Motion Track 当前是线性 hold 模型；Go 原生 IR 使用 GSAP 和更丰富的 easing/动画原子。它们通过 Node Consumer 在 Go 内协同，但不共享全部语义。
3. **Go Node Consumer 是有限宿主。** line-boil 静态降级会出现在 ingest 结果；video-frame-sampling/video-playback 会拒绝。跨宿主 golden 必须记录这些差异，不能宣称无条件等价。
4. **像素确定性有环境边界。** 字体、浏览器、resvg/Chrome、GPU/软件光栅和 ffmpeg 都可能改变结果。强验证应选对契约：canonical Artifact、语义状态或同栈 raw RGBA，而非笼统比较 MP4 字节。
5. **TTS/Aligner 是“有适配器、未装配”。** 当前 example 的词表默认定为 estimated；上传真实 voice 与自动 forced alignment 不是同一回事。
6. **capx 与 MCP 开关耦合。** 当前 main 复用 `PLOYKIT_MCP_ENABLED` 作为 capx Enabled，因此关闭 MCP 也会让 REST 正式渲染不可用。若产品需要“只开 REST 渲染、不开 MCP”，应拆分配置，而不是修改文档绕过。
7. **本地状态限制水平扩展。** 当前 Local storagex、临时目录、进程内取消表和快照缓存是单实例友好的；River 在 DB 中并不自动解决这些共享状态。
8. **对象生命周期并不完全等同于数据库生命周期。** 项目删除会清理注册的普通素材；渲染对象和可共享的 Node Package 不因该方法全部物理删除。它们会失去相应访问凭证或仍被其他项目引用，需要独立 GC/保留策略。
9. **快捷工具有等待上限。** `video_generate_video(wait=true)` 最长轮询约 10 分钟，超时返回仍在途的 render_id 和 `poll_timeout`；这不是 Worker 渲染超时，也不代表任务失败。
10. **停止窗口存在第 12.4 节所述默认值差异。** 这是部署前需要确认的代码现状，不能用配置注释替代实际值。

---

## 15. 架构决策记录（摘要）

| 决策 | 选择 | 主要收益 | 代价/约束 |
|---|---|---|---|
| 以 Artifact 而非跨语言 API 解耦 | JSON Bundle + Manifest + consumer profile | 编译器和宿主独立演进、独立部署、可测试 | 必须严格版本管理和双侧契约测试 |
| Go 保留自己的 IR | 产品画布/词锚/节拍/音频与 NodeRef 聚合 | 适合交互编辑、持久化和业务治理 | 与 Node/Video Intent 不是统一模型，需明确映射边界 |
| 编译器构造时密封世界 | definitions/algorithms/shapes/catalog 全部 freeze | 避免运行中注册改变历史结果 | 新词汇必须新建编译器世界 |
| 父子节点黑盒组合 | 父只读公共 Boundary + hash | 子实现可替换，父身份稳定 | Bundle 递归校验和宿主实现更复杂 |
| Pack 显式有序组合 | manifest + 三类注册表 + 选择冲突检查 | 无隐式发现、可审计、可复现 | 接入方需显式装配，不支持任意运行时插件 |
| 预览和渲染共用 Projector | 仅 AssetResolver 不同 | 降低“预览好看、出片不同”的漂移 | 所有资源必须走 Resolver，不能私开网络路径 |
| 浏览器只执行固定宿主脚本 | Artifact 仅数据；GSAP/builder/consumer 固定并 hash | 安全、可复现、可 CSP 放行 | 新视觉能力要改宿主并声明能力，不可让 Agent 注入代码 |
| 提交使用单事务 | quota + render + River + audit 原子提交 | 避免多种部分失败窗口 | 提交链路依赖共同数据库事务能力 |
| 渲染基于快照异步执行 | `ir_snapshot + params + renderID` | 编辑不干扰在途任务；可重试与审计 | 必须处理僵尸、取消、补偿和存储回收 |
| capx 构建标签隔离 | 默认 stub，`capx` 引入真实浏览器/编码链 | 默认构建轻，Worker 可独立测试 | 生产出片必须同时满足 build tag 与运行工具门 |
| 失败补偿一次性认领 | 状态 CAS + released_at + quota_period | 防重复释放和跨月错账 | 所有终态写入者必须遵守同一协议 |
| 可选能力显式降级 | capx/TTS/Aligner/libass/line-boil 均有具体行为 | 主产品可启动，能力缺口可诊断 | 不能把“降级”误报为完整能力；图像和 words_source 需展示事实 |

---

## 16. 扩展指南：变更应落在哪一层

| 需求类型 | 首选扩展点 | 必须同步检查 |
|---|---|---|
| 新语义组件/图解 | 新 Pack 或现有 Pack 的 Definition；需要时新增算法/Shape | manifest provides、协议版本、Catalog、密封前注册、跨宿主 requirements、golden |
| 新测量或资产来源 | `MeasurementProvider` / `AssetProvider` | identity、快照一致性、字体指纹、最终光栅一致性，不要把环境状态藏在未声明输入里 |
| 新 Node 宿主 | 只消费公开 Artifact/Bundle，实现 requirements | 不重测、不换行、不重求解；严格版本、哈希、任意 seek、显式不支持能力 |
| 新整片转场/音频策略 | `video-composer` 的 TransitionRegistry / AudioPolicy | 全局窗口只解一次、caption/audio 同步、Video Artifact cross-check；不会自动进入 Go |
| 新 Go 原生视觉能力 | IR 字段 + Validate + Projector/builder + 测试 | 数据迁移/兼容、REST/MCP 形状、预览与 capx、资源上限、安全白名单 |
| 新 Go 剧本模板/动效 | scriptgen/template/effects | 最终只产生合法 IR；目录注入、几何/对比度、命名配方到原子的展开测试 |
| 新外部 Node 资产类型 | Manifest/Artifact 协议 + Go Loader + Node Consumer + 上传 MIME | 协议版本升级、双哈希、能力词表、包大小、所有宿主显式支持或拒绝 |
| 新渲染后端 | 实现 capx Renderer/FrameSeeker 或独立宿主 |  readiness、绝对 seek、取消、资源限制、输出存储与当前本地状态假设 |
| 新视频领域外部服务 | Go Ports + adapter + main wiring | 未配置降级、超时、行锁外调用、审计、密钥管理、与 quota 的边界 |

---

## 17. 代码追踪与验证索引

### 17.1 视图到代码的追踪矩阵

锚点纪律（delivery audit r3, T3-12）：本表的 Go 锚点改为 **符号名**，不再写行号。
行号在每次批量改造后都会漂移（r3 复核时 `service.go:1344` 已经指向 BeatFrame），
而“文件 + 符号”可以用 grep 定位、不会随编辑失效；其余章节正文里的旧行号同理，
一律以符号为准。

| 视图 | 代码锚点（文件 · 符号） |
|---|---|
| Node 编译核心 | `tovideo/node-compiler/src/compiler/create-compiler.ts`（createNodeCompiler）、`tovideo/node-compiler/src/compiler/node.ts`（compileNode）、`tovideo/node-compiler/src/solver/pipeline/run.ts`（runPipeline） |
| Artifact ABI | `tovideo/node-compiler/src/contract/artifact.ts`、`tovideo/node-compiler/src/artifact/build.ts`、`tovideo/node-compiler/src/contract/version.ts` |
| Pack 与 Façade | `tovideo/node-pack-sdk/src/compose.ts`（composeNodePacks）、`tovideo/packages/tovideo/package.json` |
| Video Composer | `tovideo/video-composer/src/compiler/create-video-compiler.ts`、`tovideo/video-composer/src/compiler/compile-scenes.ts` |
| Free Scene | `tovideo/free-scene/src/freeze.ts`（freezeScene）、`tovideo/free-scene/src/node-package.ts`、`tovideo/free-scene-sanitize/src/validate.ts` |
| HyperFrames / Review | `tovideo/hyperframes-adapter/src/write-project.ts`、`tovideo/authoring-review/src/review.ts` |
| Go IR 与统一变更 | `example/internal/video/app/ir.go`（Validate）、`service.go`（ProjectService.Mutate）、`component_swap.go`（ProjectService.MutateComponent） |
| Go Node 接入 | `example/internal/video/app/node_ingest.go`（ProjectService.IngestNodePackage）、`node_package.go`（NodePackageLoader.LoadNodePackage）、`node_ir.go` |
| Player / DOM 预算 | `example/internal/video/app/projector.go`（Projector.HTML）、`dom_count.go`（irElementsDOM / nodeBundleDOM）、`timeline-builder.js`、`node-consumer.js` |
| 渲染提交与执行 | `example/internal/video/app/render_service.go`（RenderService.SubmitRender）、`render/worker.go`（Worker.Work）、`render/render_pipeline.go`（capxPipeline.Run / encodeAndUpload） |
| 恢复与补偿 | `render/store.go`、`render/cancel.go`（Canceler.CancelByUser）、`render/reconciler.go`（Reconciler.Run） |
| capx 外部工具 | `platform/capx/capx.go`（New）、`platform/capx/renderer.go`（Renderer）、`platform/capx/encode.go`（EncodePNGStream / ExtractFrameAt） |
| 组件作者层（r3 现状） | `example/internal/video/app/component_review.go`（SubmitVisualReview）、`component_publish.go`（ReviewAndPublishApplied）、`review_report.go`（advisory scene/render reviews）、`adapters/tovideo/native.go`（canvasFor）、`app/template/layout.go`（landscape / vh / vhAt） |
| 数据模型 | `example/cmd/app/migrations/` 下的 1005 / 1006 / 1009 / 1011 / 1012 / 1013 / 1015（编号即身份；bootstrap 用 pgmigrate 全链） |

### 17.2 已有验证资产

代码库已有的主要验证入口包括：

- tovideo：`npm run build`、`npm test`、`npm run verify:boundaries`、`npm run verify:host-isolation`；编译器另有 artifact/dist/determinism/render/WAAPI 验证脚本。
- Go：`example/internal/video/app` 的 IR、service、projector、Node Package、canonical vector 测试；`example/internal/video/render` 的 worker、reconciler、snapshot、pipeline 测试；HTTP/MCP 合约与权限测试。
- 跨语言：`example/internal/video/app/shared_canonical_vectors_test.go`、`example/internal/video/app/node_consumer_test.go`、`example/internal/video/app/node_ingest_test.go`，以及 `example/internal/video/testdata` 中的 declarative/free-scene/capx 实渲测试。
- 产品路由：`example/cmd/app/routes_contract_test.go` 与 `tools/check_api.py` 覆盖 OpenAPI 漂移；MCP `/mcp` 按项目约定不属于 OpenAPI 路由面。

本文编写过程中实际执行了：

```text
cd tovideo && npm run verify:boundaries
→ boundaries: 12 packages, 10 internal edges, 0 violations
```

未因撰写架构文档而重跑数据库集成、Chrome/ffmpeg 实渲或全量测试；因此第 17.2 节是“已有验证资产索引”，不是本次新增的运行结果声明。

### 17.3 文档维护规则

1. 修改协议版本、路由、状态机、能力矩阵、存储 key 或装配默认值时，必须同步更新本文对应章节。
2. 新增容器时，应同时更新系统上下文、容器清单、部署视图和追踪矩阵，避免只画内部组件而遗漏运行边界。
3. 新增能力时，分别回答“编译器能生成什么”“每个宿主能消费什么”“Go 是否接线”，不要把三者合并成一句“已支持”。
4. 文档中的“当前已接线”只能由 `main.go` 或可运行入口证明；仅有 interface、adapter、README 或测试 fixture 不等于生产装配。
5. 对降级必须记录触发条件、返回给调用方的事实和画面/行为差异；禁止把静态 fallback、估算词表或软字幕写成原生能力。


## 组件化作者层（remediation Task 4–19 落地后的边界）

- **作者层（authoring time）**：SceneSpec → 元素/版式注册表降低 → IR。编译（Node CLI / native lowering）只发生在变体创建；渲染只消费不可变 Artifact。ComponentSource（可重编译源）× StyleProfile × Viewport × FPS → Variant（variantHash 身份，born draft，评审门发布）。
- **SourceRepository**：Go 宿主的组件三对象持久化（1012 迁移）；目录可用性 = 变体行真值（Catalog 声明不是证据）。
- **compile boundary**：`TOVIDEO_COMPILER_*` 未配置时动态变体创建返回 `E_COMPONENT_COMPILER_UNAVAILABLE`；预编译包导入与原生模板不受影响。编译仅经 `exec.CommandContext` 调固定 CLI，无 shell 拼接。
- **参考宿主**：VideoComposer/resvg/WAAPI/HyperFrames 保留为参考实现，不与 Go 产品宿主强行合并；任意 JS 在生产渲染环境没有执行入口（受信 Pack 工作流见 docs/trusted-pack-development.md）。
- **r3（2026-12-05）后的当前事实**：组件发布门在 PASS 前复核整个 artifact 集合并对证据摘要做条件更新（跨实例 exactly-once）；synced 项目的变体替换在行锁内校验 viewport/FPS 与定义约束；原生通道消费 StyleProfile token（颜色/字阶/字重/行高/安全边距），并在同一模板上重排 1080×1920 与 1920×1080 两块画布；场景/成品评审是 **advisory**（`video_review_report` 持久化，HTTP/MCP 真实调用，不参与任何状态机门）；Studio 表单消费定义注册表导出的带类型 schema（数组项/对象/必填），Source JSON 与表单是同一份状态。验收口径以 `docs/video-component-delivery-audit-2026-12-05-r3.md` 与 closeout 的 r3 段落为准——本 C4 的早期章节描述的是改造前架构，行号可能漂移，以符号检索为准。
