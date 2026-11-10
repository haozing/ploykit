# ADR · 模板域 DB 化：themes 表结构真源 + 盘上 blob + 全域 id 寻址

- **日期**：2026-11-10
- **状态**：Accepted
- **Supersedes**：docs/template-themes-art-prompt-2026-11-09.md 裁决 5 的**存储边界部分**（「公共模板走 assets 文件，数据库 = 用户私有主题」）。该文其余裁决——几何不变量/风格源/提示词纪律——不受影响。
- **实现契约**：`internal/theme/model.go`（唯一契约，五方 agent 照此实现；本 ADR 是其决策层记录，术语与契约对齐）。

## 背景

模板域现状按裁决 5 切成两个存储系统：公共模板 = `assets/templates/<id>/` 文件束（template.json / project.template.json / shell.png / og.jpg / refs/ …），由 Go 文件版 `TemplateRegistry` 读盘 + `sync-templates.mjs` 拷贝到 `web/public/templates/` 静态伺服；用户私有主题 = `user_themes` 表（迁移 1016）。两个世界的交界是一个「晋升仪式」：用户主题人审通过 → 搬文件进 assets + PR → `Registry.Reload()` 热更。

2026-11-10 第一性原理重审推翻了这一边界：**按受众（公共 vs 私有）切存储是病灶本身；正确切法是按数据性质切**——结构化内容进 DB，二进制 blob 留盘，URL 全域 id 寻址。重构由四个 agent 并行实现，本 ADR 固化其架构决策，防止回潮。

## 第一性原理分析

### 三种数据成分，三种归宿

一个「模板」不是单一性质的数据，拆开看是三种成分，各自有天然归宿：

| 成分 | 实例 | 性质 | 归宿 |
|---|---|---|---|
| **结构化内容** | template.json 清单（faces/sheets/refs）、ThemeSpec 规划产物、ProjectDoc 编辑器文档、status 状态 | JSON、需要查询/事务/归属/生命周期、被多个消费方投影 | **DB**（themes 表，jsonb 列） |
| **二进制资产** | shell.png / shell_white.png / og.jpg / refs/ / pack/ | 大体积、不可查询、天然按 id 键控的 blob | **磁盘**（`assets/templates/<id>/`，id 键控），build 期导出为 `web/public/templates/` 静态伺服缓存 |
| **生命周期与归属** | source（builtin/user）、status（draft/review/published）、workspace_id、配额/计数 | 状态机 + 租户关系，join/约束/RLS 的主场 | **DB**（同表列 + 部分索引 + RLS） |

裁决 5 的根本错误在于用**受众**（公共/私有）而不是**数据性质**来切存储——同一个「模板清单 JSON」仅仅因为「它现在是公共的」就被放进了文件系统，失去了查询、事务、租户归属与状态机承载；而用户主题一旦要晋升，就得在两套系统之间搬文件。

### 裁决 5 四条理由逐条审判

**① 文件束内聚（「模板是文件束的清单，JSON 跟资产走才内聚」）——本末倒置。** 清单 JSON 不是资产的附属品：它是结构化数据，天然要求查询、事务与状态承载；PNG 才是需要文件系统的二进制 blob。以「束」为单位选存储介质，是把**打包形态**（delivery format）当成了**数据性质**（data nature）。DB 化后束并未解体：blob 留盘按 id 键控，行内 jsonb 引用之，「内聚」由 id 命名空间承担，而非文件系统目录。

**② 双消费方（「一条文件链路全通，进库需为浏览器另开公开只读 API」）——工作量借口。** 公开只读 API 无论如何都要开：用户主题一旦存在（终局场景裁决 5 自己也无争议），浏览器就得能读到库里的模板数据——文件链路只服务 builtin 一侧。三个 GET 端点（list / detail / project_doc，见 `model.go` 端点契约）是一次性成本；「两套存储 + 搬文件晋升仪式 + sync 双写」是持续成本。拿一次性成本否定持续成本的消除，方向反了。

**③ 构建不绑库（「prerender 不依赖数据库」）——已被侵蚀，名存实亡。** 该论断实测于 2026-11-09，但 warm 清单里的 `/templates/:id`、`/gallery/:id` 等数据页的 Loader 在无库时以**空数据降级**——构建「成功」，预渲染产物却是空壳。剩下的事实只是「不报错」，不是「不依赖」。DB 化后把这一依赖显性化为硬要求（本地构建需 dev DB + 迁移已应用），换来的是预渲染产物与运行时数据**同源**：不再有「文件注册表数据 ≠ 库数据」的静默漂移。

**④ git 审查（「PR 审查/diff/回滚 + Registry.Reload 热更」）——只适用人肉创作世界。** 它成立的前提是「模板内容经由人的编辑进入 git」。一旦主题内容由生成管线在运行时产出、由用户在编辑器里修改（这正是终局场景），内容根本不流经 git——git 至多审查种子 JSON 的变更。而晋升若仍是「搬文件 + PR」，运营人审就得在一个 git 工作流里验收 AI 产物，比 `UPDATE themes SET status='published'` 重得多，且无法承载 workspace 归属/配额/审批这些 DB 侧本已有的纪律。热更语义由 Registry 直查 DB 天然获得，`Reload()` 钩子随之退役。

## 新架构

```
 assets/templates/<id>/                themes 表（Postgres）── 结构真源
 ├── template.json ──┐                 id · workspace_id · source · status · name
 │   （启动期种子）   ├──── SeedBuiltin ──▶  source_text · manifest · spec · project_doc
 ├── project.template┘  （ON CONFLICT (id)   │                          （三个 jsonb 文档）
 │   .json                 DO NOTHING）      ├─▶ Registry（DB 背书投影）──▶ 生成管线 / 装配
 ├── shell.png ───────┐                      ├─▶ GET /api/v1/templates*（公开读）
 ├── og.jpg           ├─ blob 真源留盘        └─▶ /api/v1/themes*（工作区读写，GUC 通道）
 ├── refs/            │  （id 键控）
 └── pack/            │
                      │  build 期 sync-templates（blob 白名单，幂等覆盖）
                      └──────────────────▶ web/public/templates/<id>/（静态伺服缓存）
```

### themes 表 schema 摘要（照抄 `model.go` DDL 契约，迁移 1017）

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | text PK | 全域 id 寻址的锚点（builtin=资产目录名，user=生成 id） |
| `workspace_id` | uuid, nullable | NULL = 内置/全局；用户主题 = 所属工作区（`ON DELETE CASCADE`） |
| `source` | text CHECK | `builtin`（启动期种子）/ `user`（分析创建） |
| `status` | text CHECK | `draft` / `review` / `published`；用户私有行恒为 `review`（待晋升语义） |
| `name` | text | 展示名 |
| `source_text` | text | 用户原始输入；builtin 为空 |
| `manifest` | jsonb | template.json 原文（faces+sheets+refs；管线/列表 DTO 消费） |
| `spec` | jsonb, nullable | ThemeSpec 规划产物（用户主题必填、builtin 可空） |
| `project_doc` | jsonb, nullable | 编辑器 ProjectDoc（project.template.json 原文；builtin 必填） |
| `created_at` / `updated_at` | timestamptz | — |

配套：`idx_themes_ws_created`（workspace 维度）、`idx_themes_published`（公开列表）两个部分索引；RLS 照 1008 口径 ENABLE + FORCE + 单条 USING 策略。迁移 1017 同时 `DROP TABLE user_themes`（开发期弃兼容）。

### 可见性唯一规则与晋升语义

- **可见性唯一规则**（全路由共用，不再各写各的）：
  `行可见 ⇔ (workspace_id IS NULL AND status='published') OR workspace_id = 当期工作区`
  匿名公开读走前一支（无 GUC）；工作区读写走租户 GUC 通道（`pg.TenantExec`，1010 双保险纪律）且 SQL 显式带 workspace_id 谓词。
- **「公共 vs 私有」不再是两个存储系统**，只是同一张表上两组列值的差。
- **晋升 = `UPDATE themes SET status='published', workspace_id=NULL`**——一行 UPDATE，没有文件搬运、没有 PR、没有 Reload。回退同样是 UPDATE（status 改回 review/draft）。

### URL 协议：全域 id 寻址

| 参数 | 语义 |
|---|---|
| `?template=<id>` | 以已发布模板开编辑器：ProjectDoc 经 `GET /api/v1/templates/{id}/project_doc` 按 id 拉取（不再传文档 URL） |
| `?task=<taskId>` | 任务模式：进度卡轮询，终态取任务产出的 ProjectDoc（语义不变） |
| `?doc=<id>` | 打开库内文档（persistence 记录，语义不变） |

**`?project=<url>` 退役**：从「URL 寻址」（把文档地址塞进 query）改为「id 寻址」（query 只带 id，地址由服务端协议决定）。文档 URL 变成实现细节，可换存储、可换伺服面而不动链接。

### 兼容豁免清单（开发期明确不做）

| 豁免项 | 处置 |
|---|---|
| 旧 `?project=` 深链 | 不做 302/兼容映射，直接失效 |
| `user_themes` 旧表 | 迁移 1017 直接 DROP 重建为 themes（down 不恢复，开发期无回滚义务） |
| 文件版 `TemplateRegistry` | 删除，换 DB Registry（`model.go` Registry 契约）；`Registry.Reload()` 热更钩子随之退役 |

豁免的理由：产品尚在开发期，无外部存量链接义务；兼容层的成本（双读路径 + 渐废逻辑）超过收益。上线后再立的深链不受本清单保护。

## 迁移路线（三阶段）

- **Phase 1 — id 寻址 API**：`GET /api/v1/templates`、`/api/v1/templates/{id}`、`/api/v1/templates/{id}/project_doc` 由 themes 表供数（种子先行，`SeedBuiltin` 从 assets 读原文幂等种入）；编辑器入口切换 `?project=` → `?template=`；`sync-templates.mjs` 白名单剔除全部 `*.json`（本 ADR 落地的第一步已含）。
- **Phase 2 — 统一表 + 管线直写**：迁移 1017 建 themes、DROP user_themes；文件版 TemplateRegistry 退役换 DB Registry；生成管线在 S3/D0 汇编出 ProjectDoc 后**直写 themes 行**（`source=user, status=review`），不再落 assets——「运行时产物进 git/文件」的最后一条通道关闭。
- **Phase 3 — sync 反转为 DB→文件导出【Landed 2026-11-10（JSON 快照链）】**：`cmd/themeexport` 把 themes 已发布行（`ListPublished` 货架集，只导 manifest≠'{}' 的行）导出为文件快照 `data/theme-export/<id>/{template,project.template}.json`，`make build` 在 prerender 前执行；`cmd/render` 的 `dirTemplateSource` 改多根查找（快照根优先、assets 种子根回退，缺目录合法；图纸参考图跨根兜底）——构建期模板 JSON 与运行时 DB 同源，「种子文件漂移窗口」在预渲染面关闭。**未竟部分**：`sync-templates.mjs` 的 blob 导出源仍为 assets（blob 本体留盘 id 键控，JSON 已出伺服面，见 `tools/sync-templates.mjs` 头注释）。

## 后果与风险

- **构建需 dev DB 运行**：`make build` 的 prerender warm（`/templates`、`/templates/:id`、`/gallery*` 等 Loader）现在读 themes 表——本地构建需 `make db-up` 且迁移已应用，否则 warm 页面空数据降级（模板页预渲染产物为空壳）。这是把已被 ③ 侵蚀的隐性依赖显性化，不是新增依赖。
- **种子幂等语义**：`SeedBuiltin` 用 `ON CONFLICT (id) DO NOTHING`——DB 即真源，重启**不改写**已存在行；要重种子必须手动删行。副作用：改 assets 种子 JSON 后重启不生效。这是特性不是 bug（真源已迁 DB）；改种子 = 删行重种，或走运营 UPDATE 通道。
- **assets JSON 退役为种子源**：`template.json` / `project.template.json` 仍在 assets（种子输入），但运行时零消费（管线经 Registry 读 manifest，编辑器经 API 拉 project_doc）。风险：种子 JSON 与 DB 行存在漂移窗口（改了 JSON 忘了重种）；缓解：Phase 2 后评估种子 JSON 内嵌 `go:embed` 或直接删盘上副本，让「种子输入」也收敛到单一形态。
- **公开面收窄**：`web/public/templates/` 不再伺服任何 JSON；历史导出的 JSON 残留在盘上（git 层已退跟踪），可手动清理，运行时零消费。
- **正面后果**：晋升/回退/上架/下架全部收敛为 DB 状态变更；可见性规则单点化；预渲染与运行时同源；用户主题与内置模板共用同一套配额/审批/RLS 纪律。

## Revisit 点

- Phase 3 的导出面若出现「按租户公开页」（per-workspace public page）需求，与 renderx 静态页租户缓存（docs/ploykit/rendering.md §static 语义）合流评估。
- 「种子 JSON 是否保留盘上副本」在 Phase 2 收尾时重审（见上 assets JSON 条目）。
