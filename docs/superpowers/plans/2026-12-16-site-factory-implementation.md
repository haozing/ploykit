# 零摩擦上站流水线（Site Factory）实施计划

> **For agentic workers:** 按任务顺序执行，逐项勾选 checkbox；每个任务独立提交、独立验证。本文件是唯一实施规格。

**Goal:** 让「上一个新站」的边际成本降到「域名钱 + AI 跑腿」：人只做看站、选词、判断与反馈；装配、内容、部署、SEO 回流全部由框架能力 + 生成器完成。落地形态是 **`example` 保留为全量接线见证 + 新增 `app` 组合库 + 新增 `content` 可选域 + 新增 `templates/site` 薄模板与 `ploykit` 生成器 + 框架外的 GSC 控制面**，而不是把 `example` 裁成模板。

**Architecture:** 三层分工——
1. **框架层**（`platform/*` + 业务域，不动）：renderx 渲染/SEO 引擎、settings、identity、audit、admin、notify。
2. **组合层**（新增顶层 `app/`，与 `provisioning` 同先例）：把 `example/cmd/app` 里的运行时外壳 + 域装配抽成库；提供 `app.Full`（全量）与 `app.Site`（站点）两个 profile，域以 `Feature` 挂载清单表达。
3. **模板层**（`templates/site/` + `cmd/ploykit`）：薄模板只含 `site.yaml`、~50 行 `main.go`、~15 行 `cmd/render`、web 壳、deploy 样板；`ploykit new-site` 实例化，`ploykit site upgrade` 按文件归属升级；CI 每次生成一个临时站跑构建+预渲染+冒烟（fresh-site gate）。
4. **运营层**（框架外独立 Go module `factory/`）：GSC 数据拉取与机会清单（不进 `platform/*` 与域层）。

**Tech Stack:** Go 1.26+、PostgreSQL（pgx/pgmigrate/River）、React 19 + TanStack Router + Vite、`@ploykit/{ui,runtime,hooks,client,vite}`、wazero+QuickJS（renderx）、Docker + Caddy、GitHub Actions。

**前置基线（输入，不是本计划产物）:** 工作树里已存在但未提交的 `identityhttp.Deps.PasswordOnly`、`@ploykit/hooks` `useJsonLd`、`@ploykit/runtime` `installDomCompatGuard`、renderx JSON-LD head 例外——Phase 0 Task 0.1 先收口并发版，后续阶段依赖它们。

**执行状态（2026-12-16，分支 `feat/site-factory`）：** 全部阶段的任务代码已落地并本地验证通过。未执行项仅限需要外部环境的动作：
- 发版（`git push` + tag / npm OIDC 发布）尚未执行（需用户确认后推送；`published-site` 门禁等待首次 tag 运行）。
- 本机 Docker 引擎不可用：`site-template` / `published-site` CI job、`scripts/site-up.sh` 与 `make fresh-site` 的容器链路已做语法/脚本/本地等价构建验证，未在本机执行 `docker compose`。
- Phase 7 的「每站月度运维耗时记录」为运营指标（模板 README 已声明），无代码产物；「触发后再评估」项保持 defer。
- 本地验证：根 `go build/vet/test ./...`（capx 用 `CAPX_TEST_CHROME` 指定 Chrome）、example `go test -short ./...` + fidelity（冷启动/预渲染）、`internal/arch`、`content`/`app`/`admin`/`identity` DB 车道、`@ploykit/ui` vitest 1077、`cmd/ploykit` + `versions`、`templates/site` 构建、`python tools/check_api.py`（191/191）、`python tools/check_docs_language.py` 全绿。

**审计复审修复（2026-12-16 第二轮）：** 外部审计确认 7 项问题（trusted proxies 未入中间件链、模板 uploads 无持久卷、manifest 路径越界、factory 快照 SSRF、site-up 管理员失败误判、部分快照覆盖、sitemap 分片规模放大）全部属实并已修复：
- `6bcbea2` 审计 #1：trusted proxies 贯穿限流/allowlist/ClientMetadata/AccessLog + 非法 CIDR 门禁
- `5c11a21` 审计 #2/#5：`uploads` 命名卷 + 重建容器后上传校验；site-up 仅对明确重复账号继续且校验 `promoted=true`
- `63102c3` 审计 #3：manifest 路径校验 + upgrade 全部 I/O 限站点根内（含符号链接逃逸）
- `04dd158` 审计 #4/#6：factory 同源/重定向/私网拨号守卫 + 完整性状态（部分失败保留旧快照）
- `eb865a9` / `ad41722` 审计 #7：sitemap 共享 service、索引不做 lastmod/alternates、分片只物化本区间、批量查询 + 规模计数测试
- `8857e7c` DoD：100 条程序化内容实际生成 sitemap 并运行 `AuditRoutes`（110 页，0 issue）
- `19ea819` DoD：10 站 fleet 一次升级演练（407ms，10 升级/10 部署/二次幂等）

---

## 0. 成功判据（可测）

| 判据 | 度量方式 |
|---|---|
| 空目录 → 可访问站点：**一条 AI 会话执行命令完成**（人只提供域名/DNS 与判断；不需要人手工编辑 env 或执行命令） | fresh-site CI 跑站点自带 `scripts/site-up.sh`：生成 secrets → `docker compose up`（app + postgres + caddy）→ 等 health → `app admin create` → 经 Caddy HTTPS/HTTP2 `curl` 全通 |
| 上站模板可跨版本升级且不丢本地改动 | e2e fixture：模板 v1 生成 → 用户改主题/页面 → 模板 v2（新增文件 + 改模板文件 + 改生成规则）→ `site upgrade`：未改文件更新、改过文件产出 `.ploykit-new` 并报告、answers 迁移 |
| 一批内页可无人值守上线 | 一个 AI 会话 ingest 100 条 → 发布 → 缓存失效 → sitemap 含全部 → 构建审计通过 |
| 框架演进不会悄悄弄坏模板 | 每次 PR 的 `site-template` CI job 必跑（真实 Docker 镜像 + compose 全链路，含 Caddy） |
| 已发布版本能生成可运行站点 | Phase 3 后的 `published-site` job：**不带 `--local`**，从 npm registry / Go proxy 解析已发版本生成、构建、冒烟 |
| `example` 仍是唯一全量接线见证 | Phase 1 前后路由快照不变；Phase 3 content 切换按 Task 3.2 的显式 breaking-change 清单更新 `expectedRouteCount`/openapi；fidelity 冷启动与预渲染全绿 |
| 内容/SEO 数据能回流 | `factory seo opportunities` 输出可排序清单（striking distance / 低 CTR / 吞并 / 缺口 / 衰减） |

---

## 1. 目标项目画像

本项目不是单一产品，是一组持续产出的站。站点分三类，`app.Site` 必须同时覆盖三类的最小公倍数：

| 站型 | 形态 | 典型页面 | 后台 | 变现 |
|---|---|---|---|---|
| **A 工具站** | 一个可交互工具 + SEO 落地页 | `/`（工具）、`/pricing`、`/about`、FAQ、对比页 | 站长后台（设置/内容），无用户账号 | 广告/联盟（Pro 计费不在本期 Site——billing 以 workspace 为主体，见 §4.1 边界） |
| **B 内容站** | AI 写稿 + 人审阅 + 发布 | 列表/文章/标签/分页/多语言 | 单/少数管理员，密码门，审阅队列 | 广告/联盟/导流 |
| **C 程序化内页站** | 工具或主题作 hub，数据集 × 模板批量生成长尾内页 | `/guides/...`、`/compare/a-vs-b`、`/tools/<slug>` | 同 B + 集合/模板声明 | 同 A/B |

**三类共需**：renderx（SSG + 运行期 SSR + sitemap/robots/IndexNow + SEO 审计）、`content` 域（AI 摄取→审阅→发布→301→多语言→缓存失效）、`PasswordOnly` identity + 精简 admin + settings + audit、单二进制 + 一条命令部署 + 健康检查、GSC 数据回流（框架外）。
**三类不需要**：多租户 workspace、webhooks、SSO、schedule、视频工作室、强档 authorization、个人工作区 provisioning。这些保留在 `example`（`app.Full`）。

---

## 2. 现状证据（以代码为准）

### 2.1 已具备（不重做）

| 资产 | 证据 |
|---|---|
| 渲染/SEO 引擎 | `platform/renderx`：SSR/prerender、LayeredCache、invalidation graph、`SitemapHandler`/`RobotsHandler`/`IndexNow`、`AuditSEO`、`useSEO`、`useJsonLd`（工作树） |
| AI 内容能力（目前在产品代码里） | `example/internal/blog` 16 个 Go 文件 4,704 行；8 条公开路由、12 条 API、迁移 `1004`/`1016`、`BlogAdmin.tsx`、4 个公开页 |
| 无注册入口的门 | `identityhttp.Deps.PasswordOnly`（工作树）——`/auth/login`、session/me、change-password、confirm-password、MFA、sessions、PAT 保留，其余 404 |
| 无头建用户（未暴露） | `identity/app/service_adminops.go:117` `AccountService.AdminCreateUser`（无邮件、绕注册门、`OnRegisterTx`）；`admin/bootstrap.go:29` `BootstrapPlatformAdmin`（0→1） |
| 管理员验证 meta（设置已存、未注入） | `settings/keys.go:319` `Store.SiteVerificationMeta`、`settings/verify_meta.go:68` `ParseVerificationMeta`；`AdminSettingsPage.tsx:411` 可改；**无任何代码注入 HTML** |
| 生产体检 | `platform/devx/checks.go` 11 项（仅报告，不阻塞启动） |
| MCP 内核 | `platform/mcpx` + `devx.RegisterTools` 6 个工具；产品侧可注册（example 有 `provision_dev_tenant`、video 29 个工具） |
| 部署 | `example/Dockerfile`、`example/docker-compose.yml`、`example/Makefile` |

### 2.2 缺口与证据

| 缺口 | 证据 |
|---|---|
| 没有站点模板/生成器 | `docs/ROADMAP.md:87`（new-web）、`:88`（bootstrap）均挂在「第二/第三个产品再触发」 |
| `example` 是最大面不是模板 | `example/cmd/app/main.go` 2,187 行、26 次 `Mount`、62 次构造；11 业务域 + legal + provisioning + authorization + video(192 文件)；~60 个 env |
| 版本漂移已发生 | `example/web/package.json`：`@ploykit/ui ^2.3.0`（实际 2.12.0）、`runtime ^0.11.0`（0.12.0）、`client ^0.7.6`（0.7.10）、未声明却 import `@ploykit/hooks`；`example/go.mod` require `v0.3.0` + `replace ../` |
| 部署链断 | `example/Dockerfile` 只 `go build`，不跑 vite/prerender；`.dockerignore` 排除 `example/web` 与 `**/dist`；`cmd/app/frontend/` 仅跟踪 `.placeholder` |
| 无头管理员不可用 | `BOOTSTRAP_ADMIN_EMAIL` 要求先注册用户再重启（`main.go:421-427`）；`AdminCreateUser` 无 HTTP/CLI 出口 |
| GSC 验证 meta 不生效 | `settings.Store.SiteVerificationMeta` 无生产调用方；`renderx.HandlerDeps.ShellMeta` 只作用于 SPA 壳（`platform/renderx/handler.go:153-168`），不碰 embed/cache/render 完整文档 |
| 无运行期 SEO 审计 | `cmd/render` 只审计构建期产物；Loader 页（博客/内页）不 warm 就没有审计（且生产不能 warm 进 embed，防复活下架内容） |
| 内容能力在产品代码里 | `example/internal/blog` 无法被其他站复用；`tools/check_api.py` 扫描路径写死 `example/internal/blog` |
| 无集合/程序化模板 | `blog_post` 无 `collection`、无 `data jsonb`；无多集合路由注册；无模板选择 |
| 无 feed | 无 RSS/Atom/JSON Feed |
| sitemap 能力有限 | `platform/renderx/seo.go` 单文件逐请求生成；无分片 index、无 hreflang alternates、无缓存 |
| 固定 GSC 无闭环 | `docs/rendering.md:655` 明确划在框架外；当前只有流量计数 + IndexNow 单向推送 |
| 测试/契约工具写死 example | `tools/check_api.py:42-47` 只扫 `example/**`；`internal/arch` A1–A6、`domainNames` 固定 11 域 |

---

## 3. 总体架构与边界

### 3.1 分层

```
站点仓库（生成物）                         框架仓库
┌──────────────────────────┐       ┌─────────────────────────────────────────┐
│ site.yaml（工厂契约）      │       │ platform/*      （不动）                 │
│ cmd/app    ~50 行         │──────▶│ 业务域          （不动）                 │
│ cmd/render ~15 行         │       │ app/            （新）组合库              │
│ internal/site/site.go     │       │ content/        （新）可选内容域           │
│ web/ 页面 + 主题           │       │ cmd/ploykit     （新）生成器/升级器        │
│ deploy/ Dockerfile+Caddy  │       │ templates/site/ （新）薄模板，go:embed     │
│ .ploykit-template.json    │       │                                         │
└──────────────────────────┘       │ example/        （保留）app.Full 见证      │
                                   │ factory/        （框架外独立 module）       │
                                   └─────────────────────────────────────────┘
```

### 3.2 依赖铁律（新增 A7）

- `app` 是**组合层**（顶层包，与 `provisioning` 同先例，ADR 0016）：可 import 全部业务域与 `platform/*`；`platform/*` 与业务域**不得** import `app`（否则形成环，A1/A3 已间接禁止，需 A7 显式钉死）。
- `content` 是可选业务域（与 `schedule`/`webhooks` 同级）：不 import identity，使用 `webx.Principal` / 闭包注入（A2）；不横向 import 其他业务域（A3）。
  - **审计端口**：`content` 定义自己的窄接口 `type AuditRecorder interface { Record(ctx, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) }`（与 `admin.Auditor`、`legal.Auditor` 同形），由 `app` 注入 `*audit.Recorder` 适配器。**不得**照搬 `example/internal/blog/http.go:16` 直接 import `audit`——那会同时违反 A3（content→audit 横向域依赖）。TDD：`internal/arch` A3 会直接变红，作为验收门禁。
- **admin 用户创建端口**：`adminhttp` 不得直接 import identity。在 `admin/app/ports_userops.go` 增 `UserCreator` 端口（`CreateUser(ctx, actor *webx.Principal, email, displayName, password string) (AdminUser, error)`），由 `admin/adapters/bridge`（已有 allowlist 的 admin→identity/app 桥接位，`bridge.NewUserOps`）实现；`adminhttp.UserOpsDeps` 接收该端口，`app` 注入。
- **首管理员原子性**：`identity/app` 增 `AdminCreateUser` 的事务内变体（`CreateUserWithPasswordTx` + 设 `is_platform_admin=true` 同一 tx；在外层用 `pg_advisory_lock(hashtext('ploykit_first_admin'))` 串行化 0→1 判定），CLI `app admin create` 先执行迁移再调用；并加并发测试（两个并发 CLI 只有一个成为 admin，另一个按参数决定报错或建普通用户）。
- `internal/arch/arch_test.go`：`domainNames` 加 `"content"`；新增规则 A7：`inScope: platform/业务域`，`forbidden: inTree(tgt, "app")`；`allowlist.txt` 不加新条目（组合层不是豁免）。
- `platform/*` 继续零业务依赖；`renderx` 不 import `content`/`app`/`settings`——验证 meta、集合等由 `app` 注入回调/参数。
- `factory/` 不 import 框架业务域；它只读 GSC API 与站点产物，用独立 `go.mod`。

### 3.3 关键决策（为什么不是别的路）

| 备选 | 否决理由 |
|---|---|
| 把 `example` 裁成模板 | `wiring discipline` 要求每个能力在 example 有消费者，example 只能涨；裁掉就没有全量接线见证，且所有契约路径要改指向 |
| 另手写一份薄模板 | 与 example 漂移、无测试覆盖（shelfware）；框架加能力它收不到 |
| 模板直接抄 example 产物 | 升级变成逐站 merge；文件归属不可分 |
| 把 GSC/排名放进框架 | 属于运营面；`docs/rendering.md:655` 边界正确；按产品验证属性 + 凭证，不属基础设施 |
| 单部署多站（renderx 站点维度） | 需连带 settings/路由/隔离/失效全改，等容器成本真压过运维成本再做（`ROADMAP.md:92`） |

---

## 4. 核心契约设计

### 4.1 `app` 组合库（顶层包 `github.com/haozing/ploykit/app`）

```go
package app

// Config 是运行时配置：值全部来自产品 main.go 读 env 后的填充（框架不碰 os.Getenv）。
// ValidateConfig(Production=true) 读取这里的安全相关字段（与 devx doctor 共用判定函数）。
type Config struct {
    Addr           string        // 默认 ":8030"
    DatabaseURL    string
    BaseURL        string        // PUBLIC_BASE_URL（绝对 origin；非法=禁用 sitemap/og 绝对化）
    SiteURL        string        // APP_URL（链接基址）
    Lang           string        // SITE_LANG
    Production     bool
    DevEnabled     bool
    MCPEnabled     bool
    Metrics        MetricsConfig // Enabled, Path, Token
    TrustedProxies string
    // 生产门禁 (ValidateConfig) 的输入，全部来自 env：
    AuthSecret     string        // AUTH_SECRET
    IPHashSecret   string        // IP_HASH_SECRET
    SealKey        string        // PLOYKIT_SEAL_KEY（或 PLOYKIT_MASTER_SECRET 派生）
    SecureCookie   bool          // SECURE_COOKIE
    DevCode        string        // DEV_CODE（生产必须空）
    AllowedEmails  []string
    Migrations     []fs.FS       // 产品迁移（框架迁移 app 自带）
    Frontend       FrontendSpec  // FS fs.FS（embed 产物根）, Root string（默认 "."）
}

// SiteConfig 是生成代码（internal/site/site.go）引用的站点声明：由 site.yaml 渲染得到，
// 不在运行时解析 yaml（避免双份真相）。
type SiteConfig struct {
    Name         string
    Domain       string
    Lang         string              // SITE_LANG
    DefaultLang  string              // CONTENT_DEFAULT_LANG（缺省 = Lang）
    MultiLang    bool                // /lang/:lang/... 路由族是否注册
    Collections  []content.Collection
    Integrations Integrations        // GA4/IndexNow 默认值（仍可由后台 settings 覆盖）
}

// Runtime：Feature 拿到的完整依赖面——不是只有 Mux/Pool/Settings。
// 产品 Feature 需要的每个对象必须有类型化 getter；禁止让 Feature 反向触碰 App 内部字段。
type Runtime interface {
    Config() Config
    Pool() *pgxpool.Pool
    Logger() *slog.Logger
    Mux() *webx.Mux
    Settings() *settings.Store
    Audit() AuditRecorder            // app 侧适配 *audit.Recorder（窄接口：Record/RecordTx，避免 Feature 依赖 audit 域）
    Authz() *authz.Authorizer
    Events() *events.Emitter
    Workers() WorkerRegistrar        // Add(w workers.Worker)
    Shutdown() ShutdownRegistrar     // OnShutdown(func(ctx context.Context) error)
    Render() RenderControl           // 路由/依赖注册（content 的 RouteRegistrar 在这里获得）、Invalidate、IndexNow
    MCP() MCPRegistrar               // OnMCP(func(*mcp.Server))；MCPEnabled=false 时不注册
}

// SaaSRuntime：Full 才有的域服务。Site 的 Feature 声明 Runtime；Full 的 Feature 声明 SaaSRuntime。
type SaaSRuntime interface {
    Runtime
    Workspace() WorkspaceRuntime    // Repo()（成员查询）
    Quota() *quota.Service
    Analytics() *analyticsapp.TrackService
    Webhooks() *webhooksapp.WebhookService
    Storagex() storagex.Store       // 产品对象存储（example: VIDEO_DATA_DIR/assets）
    Hub() *wsx.Hub
    WsMW() func(http.Handler) http.Handler
}

type App struct { /* pool, mux, settings, logger, workers, ... */ }

// New 构建但不监听；挂载顺序由 App 控制：core → Features → renderx/前端（最后，"/" 兜底）。
func New(ctx context.Context, cfg Config, profile Profile, opts ...Option) (*App, error)
func (a *App) Mux() *webx.Mux
func (a *App) Pool() *pgxpool.Pool
func (a *App) Settings() *settings.Store
func (a *App) Handler() http.Handler
func (a *App) Run(ctx context.Context) error // Listen+Shutdown+Drain（≥45s）

type Profile interface{ install(*App, Config) error }

func Full(opts FullOptions, extra ...SaaSFeature) Profile
func Site(opts SiteOptions, extra ...Feature) Profile

type Feature interface {
    Name() string
    Install(ctx context.Context, rt Runtime) error
}
type SaaSFeature interface {
    Name() string
    Install(ctx context.Context, rt SaaSRuntime) error
}
```

**垂直切片先于 FullOptions 定稿（审计 #2）：** 先让 example 的 `task`（需要 quota/analytics/authz/webhooks/events/quota releaser/wsMW：`example/internal/task/task.go:44-57`）与 `video`（需要 workspace/WS/storagex/quota/authz/audit/MCP/worker/多个渲染桥接：`example/internal/video/adapters/{http,mcp}` 的 Deps）以 `SaaSFeature` 形式通过 `Runtime` 装配并可测，再冻结 `FullOptions` / `Runtime` 的字段清单，最后才逐域搬 11 个框架域。若某个依赖型 getter 在 slice 中用不上，就不加进 Runtime（避免 Runtime 长成另一个 god object）。

**`SiteOptions`（显式、最小；不做 Billing/Schedule 开关）：**

```go
type SiteOptions struct {
    Site   SiteConfig          // 来自 site.yaml 生成物
    Notify *NotifyOptions      // 可选：SMTP/Resend（内容发布提醒等）；nil = 不发信
}
```

> **落地定稿（Task 4.1，2026-12-16）：** `SiteConfig.Collections` 已由占位类型替换为 `[]content.Collection`（占位 `app.Collection` 删除）。`SiteOptions` 保持恰好两个字段（`Site`、`Notify`）。`NotifyOptions` 最小化为 SMTP 配置：`SMTPHost/SMTPPort/SMTPUsername/SMTPPassword/SMTPFrom/Templates`；`Notify == nil` 时不建邮件通道（identity 用 no-op sender、settings test-email 503），非 nil 时用 SMTP sender（未显式配置 host 时回落到数据库/环境变量 `SMTP_*` 设置；仍为空则启动失败）。`Integrations.GA4` 作为 `ga4_measurement_id` 的 Default（仍可被后台 settings / `GA4_MEASUREMENT_ID` 覆盖）；`Integrations.IndexNow` / `GSCVerification` 仅为生成器契约保留，运行时分别由 `Config.IndexNowKey` 与内建 `site_verification_meta` 设置驱动。管理面走 `adminhttp.MountCore`（19 条核心路由：stats/users/status/admin/impersonate、完整 user-ops 含 `POST /api/admin/users`、audit、analytics）——不含 workspaces/orders/plans/billing/SSO/webhooks。

**边界拍板（审计 #8）：** `app.Site` 本期**不提供** `WithBilling` / `WithSchedule` 布尔开关。原因：`billing/adapters/http` 依赖 `WsMW` + `Authz`（`billing/adapters/http/routes.go:17-19`），且订单/订阅以 workspace 为主体；`schedule` 需要 `RegisterKind` 注册、River client/worker 与到期发布处理，都不是一个开关的能量。两者如要进站点，必须单独写完整依赖 profile 与端到端验收（放到 §9 非目标；触发条件：第一个站点真要收 Pro 费 / 定时发稿）。

**`FullOptions` / example 迁移：** `Full` 必然覆盖全部域，`example` 从 `main.go` 逐域切换到 `app.Full(app.FullOptions{ ...产品可调参数... }, productFeatures...)`；产品自有 `task`/`video`/`eventsdemo`/`content seed` 作为 `SaaSFeature`/`Feature` 传入。`example/cmd/app/renderx.go`、`frontend.go` 的可复用部分（中间件、AssetCacheManifest、`UnknownPathNotFound`/`MethodsNotAllowed` 默认、props-on-navigation、traffic 计数、健康检查、devx 挂载、MCP + 限流、优雅关闭）整体进 `app`；example 只留薄入口与产品参数。

**`app` 内部固定装配顺序（文档化，不允许乱序）：**
1. 日志（logx + logring）→ 配置校验 → DB 连接 → 框架迁移 → 产品迁移（`Config.Migrations []fs.FS`）→ `events.Migrate` → `audit.EnsurePartitions`
2. `settings.Bootstrap` → 注册内置 product keys（GA4 等由 Feature 注册）
3. identity（`PasswordOnly` 按 Profile）→ workspace/billing/... （Full）→ admin → audit → notify → webhooks → schedule → quota → analytics → legal
4. `Features`（content 域、产品自有）
5. HTTP 外壳：中间件链（见 AGENTS 坑册：`TimeoutExcept` 含 `/mcp` `/ws`、`BodyLimitExcept`、API gzip、CSRF、`Authenticate`、`PrincipalHolder`、TrustedProxies、AccessLog、SecurityHeaders）→ devx/MCP → `/healthz` `/readyz`（`webx.NewHealth` + 依赖探针）→ `/ws` → `/config`
6. 渲染与前端：embed FS → AssetCacheManifest/Precompressed/HTMLNoCache → `renderx.Handler`（`PrerenderFS` / `Cache` / `Renderer` / `Routes` / `LangFor` / `UnknownPathNotFound` / `MethodsNotAllowed` / `ExtraHead`）+ `/robots.txt` + `/sitemap.xml` + `/{key}.txt` + `/__renderx/props`
7. workers 注册 → `wk.Start` → listen → 信号 → `srv.Shutdown` → `wk.Drain(45s)`

**生产校验（`app.ValidateConfig`，与 devx doctor 共用判定函数，避免两套）：**
`Production=true` 时以下缺失/默认 → 启动失败（可用 `app.AllowInsecure()` 显式 opt-out，仅测试）：
`AUTH_SECRET` 空/等于 dev 默认；`IP_HASH_SECRET` 空；`DEV_CODE` 非空；`SECURE_COOKIE != true`；`PUBLIC_BASE_URL` 非法或空；`PLOYKIT_SEAL_KEY`/`PLOYKIT_MASTER_SECRET` 都空；`PLOYKIT_METRICS_ENABLED` 且 `PLOYKIT_METRICS_TOKEN` 空；`TRUSTED_PROXIES` 空。

**无头管理员（`app` 提供，CLI 与 HTTP 双出口；端口设计见 §3.2）：**

```
./app admin create --email <e> --password-stdin [--admin]   # 先迁移；事务内建用户 + （--admin 时）0→1 提权
./app migrate status                                         # 可选：查看迁移状态
```
- CLI 在 `app` 层组合 `identity.AccountService` + `admin`（`app` 可 import 业务域）：复用 `AdminCreateUser` 的完整路径与 hooks（含 `OnRegisterTx`/`AfterRegister`），**建用户与提权在同一 tx**，外层 `pg_advisory_lock` 串行化并发首管理员创建；测试覆盖「并发两个 CLI 只有一个成为 admin」「重复邮箱 409」「密码弱 400」。
- HTTP 侧：`POST /api/admin/users`（`adminhttp` 内，经 `UserOpsDeps.UserCreator` 端口，不直接 import identity）；前端 `AdminUsersPage` 增加“新建用户”按钮（可选，Phase 3 做）。
- 约束：`--password-stdin` 必填（不落 argv），密码走 `domain.PasswordOK`；失败信息不泄露是否存在。

**渲染层动态 head 注入（`platform/renderx` 小改，支撑 GSC 验证 + 站点级 meta；ETag 一并修）：**

```go
// HandlerDeps 增：
ExtraHead func(ctx context.Context, path string) []HeadEntry

// 行为：在响应层把 ExtraHead 注入每一个 HTML 文档（embed / cache / render / stale）
// 与 SPA 壳/404 壳（位于已有 ShellMeta 之后、页面 head 之前；走同一 renderHeadEntry 围栏）。
// 不进缓存键、不改缓存 HTML。Page 自己的同名 head 条目优先（与 InheritHead 合并规则一致）。
// ETag：serveHTML 的有效 ETag = hash(buildID + fingerprint + sha256(renderedExtraHead))；
// SPA 壳路径：当 ExtraHead/ShellMeta 非空时，壳响应不得把 If-None-Match/If-Modified-Since
// 直接交给 FileServer（它会回 304 且不经过注入器）——剥掉条件请求头或自算含注入摘要的 ETag。
// 结果：设置变化后，旧 If-None-Match 必须收到 200 + 新 head（六条路径均测）。
```
`app` 装配里给 `ExtraHead` 注入 `site_verification_meta`：`settings.SiteVerificationMeta` → `ParseVerificationMeta` → 重组 `<meta name content>`（永不原样反射用户输入）；为避免 embed 命中路径增加每请求 DB 查询，`app` 内存缓存该快照 ≤1s（原子快照 + 单飞刷新），改设置后 ≤1s 生效且无需重启。

### 4.2 `content` 域（框架可选域，迁移 056）

**表结构（`migrations/056_content.up.sql`，表名通用、遵守 `x_` 列合同）：**

```sql
CREATE TABLE content_entry (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    collection      text NOT NULL,
    slug            text NOT NULL,
    lang            text NOT NULL,
    translation_key text,
    status          text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published')),
    title           text NOT NULL,
    excerpt         text NOT NULL DEFAULT '',
    content         text NOT NULL DEFAULT '',
    body_format     text NOT NULL DEFAULT 'markdown' CHECK (body_format IN ('markdown','html')),
    seo_title       text NOT NULL DEFAULT '',
    keywords        text NOT NULL DEFAULT '',
    description     text NOT NULL DEFAULT '',
    cover_url       text NOT NULL DEFAULT '',
    tags            text[] NOT NULL DEFAULT '{}',
    template        text NOT NULL DEFAULT 'article',
    data            jsonb NOT NULL DEFAULT '{}'::jsonb,
    source          text NOT NULL DEFAULT '',
    external_id     text NOT NULL DEFAULT '',
    content_hash    text NOT NULL DEFAULT '',
    redirect_from   text[] NOT NULL DEFAULT '{}',
    published_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (collection, lang, slug)
);
CREATE UNIQUE INDEX uq_content_entry_source
    ON content_entry (collection, source, external_id, lang)
    WHERE external_id <> '';
CREATE UNIQUE INDEX uq_content_entry_translation
    ON content_entry (collection, translation_key, lang)
    WHERE translation_key IS NOT NULL AND translation_key <> '';

-- translation_key 约定（审计 #5）：NULL = 无翻译组；空字符串同样视为「无」，
-- 写入层归一化（'' → NULL），部分索引同时排除 NULL 与 ''——与 1016 的
-- WHERE translation_key <> '' 语义一致，第二条无翻译组内容不会撞唯一键。
CREATE INDEX idx_content_entry_pub
    ON content_entry (collection, lang, status, published_at DESC);
CREATE INDEX idx_content_entry_tags ON content_entry USING gin (tags);

CREATE TABLE content_redirect (
    collection text NOT NULL,
    lang       text NOT NULL,
    from_slug  text NOT NULL,
    to_slug    text NOT NULL,
    PRIMARY KEY (collection, lang, from_slug)
);
CREATE INDEX idx_content_redirect_to ON content_redirect (collection, lang, to_slug);
```

**Go API（`content/`）：**

```go
// 声明（产品/模板提供，来源 site.yaml 生成物）
type Collection struct {
    Key      string // "guides"
    BasePath string // "/guides"
    PageSize int    // 默认 12
    Tags     bool   // 是否启用 /tag/:tag
}

type RouteOptions struct {
    DefaultLang string
    SiteLang    string
    SiteURL     string
    MultiLang   bool         // true 才注册 /lang/:lang/... 四条；false 只注册默认语言 4 条
    Collections []Collection // 默认语言 4 条/collection；MultiLang 且 Tags 再 +4（tag）+3（list/detail 语言变体）
}

// 路由数对账表（审计 #5 的 Collection.Tags 歧义修正）：
//   默认语言（必注册，4 条/集合）：<base>、<base>/page/:n、<base>/:slug、<base>/tag/:tag
//   —— 注意：Tags=false 只影响标签页的「渲染策略」（tag 仍占位时返回 404/不生成 Paths），
//   不改变注册条数，保证 Go Registry 与前端路由表可以逐 pattern 对账。
//   MultiLang=true 时每集合再加 4 条 /lang/:lang/... 变体（共 8 条）。
//   前端路由表按同一公式生成（生成器与 RegisterRoutes 共用一个 count formula 的测试）。
func RouteCount(collections int, multiLang bool) int

// 与 blog 相同形状的共享注册缝（cmd/render 与运行时共用）
type RouteRegistrar interface {
    RegisterPaths(pattern string, fn renderx.PathsFn)
    RegisterLoader(pattern string, fn renderx.LoaderFn)
    RegisterDep(pagePattern, dependsOnPattern string)
}
func RegisterRoutes(reg RouteRegistrar, pool PoolFunc, opts RouteOptions) error

// Hooks（docs/api-index.md 登记，四语义标注；审计 #6）
// 统一变化事件：任何写操作（admin create/update/publish/unpublish/delete、ingest 写入）
// 都产生一次 OnChanged（commit 后，Observational），携带 old+new 全量快照。
type ChangeKind string
const (
    ChangeCreated     ChangeKind = "created"
    ChangeUpdated     ChangeKind = "updated"
    ChangePublished   ChangeKind = "published"
    ChangeUnpublished ChangeKind = "unpublished"
    ChangeDeleted     ChangeKind = "deleted"
)
type Change struct {
    Kind           ChangeKind
    Collection     string
    Lang           string
    Slug           string
    Status         string       // new 状态（delete 时为空）
    Tags           []string     // new tags
    OldTags        []string     // old tags（更新时）
    TranslationKey string
    OldTranslationKey string
    OldSlug        string
    NewSlug        string
    // 旧/新已发布 URL 集合由 app 侧的 OnChanged handler 计算：旧标签页、旧翻译组、
    // 列表页都通过 RegisterDep 依赖图清除（与 example main.go:1288-1365 同一逻辑）。
}
type Hooks struct {
    // OnChanged：commit 后触发。app 用它做 renderx.Invalidate（依赖图展开）+ IndexNow 推送；
    // 企业产品可再接通知。Observational：实现方不得返回 error 让业务失败。
    OnChanged func(ctx context.Context, c Change)
    // AfterIngestTx：事务内（Transactional 语义：返回 error 回滚整个 ingest）。
    // 只用于需要在同一 tx 写审计/扩展表的场景。语义标签与 docs/api-index.md 一致。
    AfterIngestTx func(ctx context.Context, tx pgx.Tx, e Entry) error
}
```

**规范哈希（审计 #5 修正）：** `CanonicalHash` 必须把归一化后的 `Template` 与 `Data`（`json.Marshal` 后排序键、`json.Valid`）纳入哈希输入——只改 `data` 或只改 `template` 的再次 ingest 必须被视为变更（新增测试：「仅改 data」「仅改 template」「data 键序不同 → 同哈希」）。

服务/HTTP 面（沿用 blog 已审计结论，仅泛化 `collection`）：
- `POST /api/content/{collection}/ingest`（Markdown+front matter 或 JSON；所有来源 `IsPlatformAdmin`；PAT `content:write` 仅第二道收窄；可选 `CONTENT_INGEST_USER_IDS`）
- `POST /api/content/{collection}/assets`（≤3MB；jpeg/png/webp/gif；存 storagex；cover 只许 `/uploads/` 或 `https://`）
- 管理面：`GET/POST /api/content/{collection}/admin/entries`、`GET/PUT/DELETE /api/content/{collection}/admin/entries/{id}`、`POST .../{id}/publish|unpublish`、`POST .../preview`、`POST .../assets`、`GET .../config`
- 公开路由：`<base>`、`<base>/page/:n`、`<base>/:slug`、`<base>/tag/:tag` 及 `/lang/:lang/...` 四个变体（`<base>` 可为 `/blog`、`/guides` 等）
- front matter 保留 `blog` 全字段并新增 `collection`（由路径决定，不允许覆盖）、`template`、`data`（对象，进 `data jsonb`）

**`@ploykit/ui` 新增：**
- `pages/content/ContentIndex.tsx`、`ContentEntry.tsx`、`ContentTag.tsx`（props 类型化；模板可 copy-to-adapt）
- `pages/admin/ContentAdminPage.tsx`（由 `BlogAdmin.tsx` 泛化：collection 参数、列表/编辑/预览/发布/下架/删除/翻译组/redirect_from/封面上传）
- 公开页 JSON-LD 迁到 `useJsonLd`（工作树钩子）；文章默认 `BlogPosting` + `BreadcrumbList`，`data.schema` 可覆盖/补充

**`example` 切换：** 删除 `example/internal/blog` 的 16 个 Go 文件；example 路由表用 UI 内容页薄包装保留 `/blog` 路径；`blog.Seed` 改用 `content` service 写 2 篇示例；`example/cmd/app/migrations` 的 `1004`/`1016` 标为历史（新库靠 056；老库迁移说明写在 example README）；`tools/check_api.py` 扫描路径由 `example/internal/blog` 改为 `content/adapters/http`（`*/adapters/http/*.go` 已自动覆盖，移除写死的 blog 行）。
可用性审计沿用：`ValidateFront` 长度/保留 slug/标签 ASCII ≤8/`redirect_from` ≤16、`NormalizeLang`、`CanonicalHash`、`IngestUpsert` 四分支（新/同哈希 unchanged/草稿覆盖/已发布 409）、301 归属冲突 409、下架/删除清理、`<2` 标签页 noindex、HTML 448KB 预算、body 64KB。

### 4.3 `site.yaml` 契约与生成物

```yaml
# site.yaml —— 工厂契约（生成器答案文件；人/AI 只改这里，重跑生成）
name: BeadSize
domain: beadsize.com          # → PUBLIC_BASE_URL / APP_URL
lang: en                      # → SITE_LANG
default_lang: en              # → CONTENT_DEFAULT_LANG（缺省=lang）
theme: default                # → web/src/theme.css（AI 后续可改）
collections:
  - key: guides
    base: /guides
    pageSize: 12
    tags: true
    templates: [article, comparison]
integrations:
  ga4: ""                     # 可空，后台/环境变量配置
  indexnow: true
  gsc_verification: ""        # 可空；也可后台配
pages: [home, pricing, about, docs]   # 生成样板页集合
```

生成器把 yaml 同时落成：
- `internal/site/site.go`（`var Site = app.SiteConfig{...}` + collections，**不运行时解析 yaml**，避免双份真相）
- `web/src/routes-table.tsx` 的集合段（`routeTable` 声明集合路由；`render: 'static'` + Loader 由 `content.RegisterRoutes` 对账）
- `web/src/lib/site-config.ts`（`SITE_NAME` / `SITE_LANG` / `ogLocale` 常量，替换 example 里硬编码的 `MyProduct`）

### 4.4 模板归属与升级（`.ploykit-template.json`）

```json
{
  "template": "site",
  "version": "0.1.0",
  "generated_from": "2026-12-16 commit abc1234",
  "answers": { "name": "BeadSize", "domain": "beadsize.com", "lang": "en", "...": "..." },
  "files": {
    "cmd/app/main.go": { "sha256": "…", "owner": "template" },
    "web/src/theme.css": { "sha256": "…", "owner": "site" },
    "site.yaml": { "sha256": "…", "owner": "answers" }
  }
}
```
升级算法（Copier/Cruft/Rails app:update 模式）：

**历史模板来源（审计 #4 修正）：** 每个发行版把自身模板快照嵌入 `cmd/ploykit/embedded/history/<template-version>/`（`go:embed`，构建时由脚本从 `templates/site` 生成；只保留最近 N 个 minor 或全量——体积小，全量保留）。`site upgrade` 从 `generated.version` 起沿版本链逐步重放（v1→v2→v3），每一步都是「上一版基线与新版本比较」，不再有「不支持跨版本」的退路。

1. **基线**：从 `history/<old>/` 取旧模板基线（逐个版本步进），与 target（最新）比较。
2. **文件状态**（三方判定，对 `owner: template` 文件）：
   - 当前 sha256 == 记录值 → 用户没改 → 覆盖为新模板版本。
   - 当前 sha256 != 记录值，且新模板该文件与旧基线相同 → 冲突无关（用户改过、模板未改）→ 保持不动。
   - 当前 sha256 != 记录值，且新模板该文件也变了 → 真冲突 → 不覆盖；写 `<file>.ploykit-new`（新模板内容）并打印合并提示；退出码 0 但报告冲突数（`--check` 非零）。
3. **`owner: answers` 文件**（`site.yaml`、`site.go`、`routes-table` 集合段）：
   - **`site.yaml`**：答案即真源 → 逐字段合并（用户新增/修改的字段保留；新模板新增的字段写入默认值；旧模板删除的字段报告后移除）。answers schema 按 `schema_version` 做迁移函数（`answers/migrate_v1_v2.go`），不兼容时失败并给出可读原因。
   - **生成物**（`internal/site/site.go`、`web/src/routes-table.tsx` 集合段）：**不当文本文件处理**——每次升级由「合并后的 answers」重新渲染生成。用户对这些文件的本地修改**不允许**（文件头生成注释 + 哈希校验：检测到漂移则告警并备份为 `.ploykit-local`，由用户把改动挪到 `theme.css`/pages/templates）。这样「answers 重渲染」与「不丢本地改动」不再冲突，因为定制点从生成物迁到了站点归属文件。
4. **模板新增文件** → 写入；**模板删除文件**（用户未改）→ 删除，改过则保留并报告。
5. **端到端 fixture（必须通过）**：v1 模板生成 → 用户改 `theme.css` + `pages/Home.tsx` + `site.yaml` → 发布 v2 模板（新增文件、改模板文件 `cmd/app/main.go`、改生成规则 routes 集合段）→ `site upgrade` → 断言：未改模板文件更新；改过的 `theme.css`/`Home.tsx` 保留；answers 已合并；`site.go` 按新答案重渲染；冲突报告为空；生成站点构建与 `site-template` 冒烟通过。
6. `ploykit site upgrade --check` 只报告不写盘（CI 用）。

### 4.5 MCP 工具（`content` + 站点）

| 工具 | scope | 说明 |
|---|---|---|
| `content_ingest` | `content:write` | 同 `/api/content/{collection}/ingest`：Markdown+front matter/JSON，返回 `{status, slug, id, unchanged}` |
| `content_list` | `content:read` | 管理列表（status/lang/collection 过滤、分页） |
| `content_preview` | `content:read` | 返回渲染后的 HTML 预览 |
| `content_publish` / `content_unpublish` | `content:write` | 发布/下架（触发缓存失效 + IndexNow + hooks） |
| `content_delete` | `content:write` | 删除（清理 301） |
| `site_indexnow_push` | `content:write` | 手动推指定 URL（沿用 example `/dev/indexnow` 逻辑，生产可用） |
| `site_doctor` | `dev:observe` | 复用 `run_doctor`（devx） |

实现：`content/adapters/mcp/tools.go`（`content` 域自持，由 `app` 在 `MCPEnabled` 时注册），与 `video` 的 MCP 同风格（PAT-only、`requireToolScope`、`resolveWorkspace` 不需要——站点是单租户：工具有效范围是整个站点，按 `IsPlatformAdmin` 或 PAT owner 校验）。

### 4.6 最小环境变量集（站点模板 `.env.example`，≤10 个）

| 变量 | 必需 | 说明 |
|---|---|---|
| `DATABASE_URL` | 是 | |
| `PUBLIC_BASE_URL` | 是 | `https://domain`（sitemap/og/canonical 绝对化） |
| `APP_URL` | 是 | 同域名或内网地址（链接/邮件） |
| `AUTH_SECRET` | 是 | 验证码/会话 HMAC 密钥（随机 32+ 字节） |
| `IP_HASH_SECRET` | 是 | 生产强制 |
| `PLOYKIT_SEAL_KEY` | 是 | 敏感设置加密 |
| `PRODUCTION` | 是 | `true` |
| `SECURE_COOKIE` | 是 | `true` |
| `TRUSTED_PROXIES` | 是 | Caddy/反代地址或 CIDR |
| `ADDR` | 否 | 默认 `:8030` |

可选（后台 settings 可配，env 兜底）：`GA4_MEASUREMENT_ID`、`SITE_VERIFICATION_META`、`RESEND_API_KEY`/`RESEND_FROM`、`SMTP_*`、`INDEXNOW_KEY`、`SITE_LANG`、`PLOYKIT_METRICS_TOKEN`、`PLOYKIT_MCP_ENABLED`、`BLOG_INGEST_USER_IDS`→`CONTENT_INGEST_USER_IDS`。

**「人工步数 0」的口径（审计 #9 修正）：**
- 定义：**一条 AI 会话**（不是人手工敲命令）执行完 `./scripts/site-up.sh`：生成随机 secrets 写入 `.env`（若不存在）→ `docker compose up -d --wait`（app + postgres + caddy）→ 轮询 `/readyz` → `app admin create --email <来自 brief> --password-stdin --admin`（密码由脚本生成并打印一次）。人只提供域名/DNS 与 brief。
- **Caddy 必须进 compose**：`deploy/docker-compose.yml` 含 `caddy` 服务（80/443、`Caddyfile` 挂载、数据卷、依赖 app 健康）；`Caddyfile` 支持 `SITE_DOMAIN` 环境变量（本地/CI 用 `http://localhost` 或自签 / `tls internal`），CI 断言经 Caddy 的 `curl -I --http2` 返回 HTTP/2。Postgres 有健康检查与数据卷，app `depends_on: condition: service_healthy`。
- fresh-site CI 必须**构建真实镜像并启动完整 compose**（不得直接跑宿主机二进制绕开 Docker/Caddy）；CI 不预注入 env 文件——走脚本生成路径，只是在 CI 用 `PRODUCTION=false` 或 `tls internal` 的测试 profile。

### 4.7 `factory/`（框架外独立 module）

```
factory/go.mod                     # module github.com/haozing/ploykit-factory
factory/cmd/factory/main.go        # sync | opportunities | mcp
factory/internal/gsc/              # Search Analytics API 客户端（service account JWT）
factory/internal/store/            # pgx：gsc_daily 日表（可复用同一 Postgres 的独立库/表）
factory/internal/opps/             # 机会清单算法（纯函数 + 测试）
factory/internal/mcp/              # gsc_sync / seo_opportunities / seo_pages 工具
```

- 配置 `factory.yaml`：站点清单 + GSC property（`sc-domain:beadsize.com`）+ service account 密钥路径（不进仓库）。
- 日表主键固定 `(site, date, query, page, dimension_key)`：`dimension_key` 由启用的可选维度（country/device）规范化拼成（未启用时为空串），避免「一处含 country/device、一处不含」的 upsert 覆盖矛盾（审计）。
- 机会算法：
  - striking distance：`8 ≤ position ≤ 20 && impressions ≥ 50`
  - 低 CTR：按位置区间预期 CTR 阈值，`clicks/impressions` 低于阈值
  - cannibalization：同 query 多 page
  - gap：有 impressions 的 query 在站点内容里无匹配页（标题/slug/标签/正文关键词）——需要内容快照：`factory content snapshot --site` 从站点导出的公开索引（`/sitemap.xml` + 各页 `title/description/h1` + `content_entries` 只读导出端点，或直接读站点 DB 只读账号）；快照存 `site_content_page(site, path, title, slug, tags, text_snippet)`，gap 只在快照非空时计算（无快照时该节输出 `skipped: no content snapshot`）
  - decay：近 7 天 vs 前 7 天点击/曝光下降 > 30%
- 输出 JSON + Markdown 两种；`--top 50`。
- 边界：GSC/排名不进 `platform/*` 与任何域；renderx 不感知。

---

## 5. 分阶段任务清单

> 阶段顺序修正（审计 #1）：**先有 `app` 骨架，再落「最后 1 米」**；模板与部署样板只在 `app` + `content` 就位之后存在。每个阶段结束都有一个可验证的产物。

### Phase 0 — 收口工作树、发版、renderx 渲染层核心改动

#### Task 0.1 — 收口工作树并发布

- [ ] 提交当前未提交工作：`PasswordOnly`、`useJsonLd`、`installDomCompatGuard`、renderx JSON-LD head 例外、`docs/` 同步。
- [ ] `make verify`、`make verify-ui`、`cd example && go build ./... && go test -short ./...` 全绿。
- [ ] bump 版本并按 `release.yml` 流程发版（npm 五包 + Go tag），确保后续生成器引用的基线版本存在。

**Acceptance:** 工作树干净（除本计划及无关既有文件）；发版 tag 存在。

#### Task 0.2 — renderx `ExtraHead` + 条件请求正确性（只改 `platform/renderx`，不接业务）

- [ ] `HandlerDeps.ExtraHead func(ctx context.Context, path string) []HeadEntry`（签名与 §4.1 一致）；在 embed / cache / render / stale 完整文档路径上于 `</head>` 前注入（页面自身同名条目优先，走 `renderHeadEntry` 围栏）。
- [ ] SPA 壳 / 404 壳：把 `ExtraHead` 与 `ShellMeta` 合并进 `shellMetaWriter` 的注入串（同一围栏）；当注入串非空时，剥掉发往 SPA 处理器的 `If-None-Match`/`If-Modified-Since`，或自算含注入摘要的 ETag——保证设置变化后旧条件请求收 200。
- [ ] `serveHTML` 的 ETag：`hash(buildID + fingerprint + sha256(renderedExtraHead))`（只影响 ETag，不进缓存键、不改缓存 HTML 字节）。
- [ ] 测试：六路径（embed/cache/render/stale/spa/404）注入生效；「设置变化 + 旧 If-None-Match → 必须 200 且 head 更新」；同 key 页面优先；XSS 围栏；`ExtraHead=nil` 时输出字节与 ETag 与现状完全一致（回归测试）。
- [ ] `docs/platform-api-index.md`、`docs/rendering.md` 记录 `ExtraHead` 与 ETag 规则。

**Acceptance:** 仅靠 renderx 单测可验证以上全部；example 行为零变化（零值路径字节不变）。

---

### Phase 1 — `app` 组合库骨架 + 两个垂直切片 + `app.Full`

#### Task 1.1 — `app` 包框架：Config / Runtime / 中间件外壳

- [ ] 新建 `app/`：`config.go`（`Config` 含 §4.1 的全部生产门禁输入、`SiteConfig`、`ValidateConfig` 的纯函数核心）、`runtime.go`（`Runtime` / `SaaSRuntime` / `Feature` / `SaaSFeature` `/` `Profile`）、`app.go`（`New`/`Run`/`Mux`/`Pool`/`Settings`/`Handler`、固定装配顺序）、`middleware.go`（标准链）、`health.go`（`/healthz` `/readyz`）、`renderx.go`（embed FS、AssetCacheManifest/Precompressed/HTMLNoCache、`renderx.Handler` 默认值、robots/sitemap/IndexNow/`__renderx/props`、traffic 计数）、`devx.go`、`workers.go`（含 `Drain(45s)` 顺序）。
- [ ] `Runtime` 的 getter 只包含本阶段外壳真正提供的对象（Config/Pool/Logger/Mux/Settings/Audit/Authz/Events/Workers/Shutdown/Render/MCP）——域服务 getter 在 Task 1.2 的切片中被证明需要才加。
- [ ] 从 `example/cmd/app/{main,renderx,frontend}.go` 迁移外壳逻辑，行为逐字节一致；`example` 的 `main.go` 先以 `app.New(...)` 包住外壳、域装配暂留 example。
- [ ] `internal/arch`：新增 A7 规则（`platform/*` 与业务域不得 import `app`）；`domainNames` 暂不加 `content`。
- [ ] `tools/check_api.py`：把 `/config` `/healthz` `/readyz` `/debug/pool` `/ws` 扫描行迁到 `app/*.go`（保留 example 侧直到 Task 1.3 迁完）；总路由数对账不变。
- [ ] 测试：`app` 单测（配置校验纯函数、中间件顺序、health、优雅关闭）；example `routes_contract_test.go` `expectedRouteCount == 190` 不变；`internal/fidelity` 全绿。

**Acceptance:** 行为零变化；`app` 有独立单测；A7 生效。

#### Task 1.2 — 两个垂直切片（先定 `Runtime`，再定 `FullOptions`）

- [ ] **切片 1 `task`**：`example/internal/task` 改为 `app.SaaSFeature`（`Install(ctx, rt SaaSRuntime)`），用到的依赖按 `example/internal/task/task.go:44-57` 显式进入 `SaaSRuntime`：`Quota()`、`Analytics()`、`Authz()`、`Webhooks()`、`Events()`、`WsMW()`、以及 `QuotaReleaser`（`Runtime`/SaaS 端口）。断言 7 条路由与现快照一致。
- [ ] **切片 2 `video`**：`example/internal/video` 的 HTTP + MCP + worker 装配改为 `SaaSFeature`，用到的依赖：`Workspace()`、`Hub()`、`Storagex()`、`Quota()`、`Authz()`、`Audit()`、`MCP()`（`OnMCP` 注册 29 工具）、`Workers()`（render runner/reconciler）、`Shutdown()`（render pool）、以及 render 桥接构造（`video.Mount` 所需）。断言 video 路由数与现快照一致。
- [ ] 把两个切片暴露出的、无法用现有 getter 表达的依赖写成清单，决定是加压型 getter 还是把构造放进 Feature 内部（**优先后者**）。
- [ ] 冻结 `Runtime`/`SaaSRuntime` 字段清单（写入 §4.1 代码块）；未用到的 getter 不加。
- [ ] 测试：两个切片各自的装配测试（路由集、MCP 工具数、worker 注册数、关闭钩子调用）。

> **Runtime/SaaSRuntime 冻结（2026-12-16，Task 1.2）：** §4.1 的 getter 清单以 `task` + `video` 两个垂直切片实际消费为准（`SaaSRuntime` = `Workspace/Quota/Analytics/Webhooks/Storagex/Hub/WsMW`；未用到的 `Identity/Billing/Notify/Admin` 已移除）；后续新增 getter 需 ADR 附注。

**Acceptance:** `task` 与 `video` 都能经 `SaaSFeature` 装配且行为不变；`Runtime` 字段清单不再变动（后续改动需 ADR 附注）。

#### Task 1.3 — `app.Full` 逐域迁移 + `app.Prerender`

- [ ] 实现 `Full(opts FullOptions, extra ...SaaSFeature)`：按固定顺序装配 11 域 + legal + provisioning + authorization；每域一个 `app/feature_<domain>.go`，参数经 `With*/Options` 注入。
- [ ] `example/cmd/app/main.go` 逐域切换（strangler；每个域一个 commit）：每提交一次，`routes_contract_test.go`（190）与 fidelity 必须绿。
- [ ] `example` 只保留：env → `app.Config`/`FullOptions`、产品 `SaaSFeature`（task/video/eventsdemo/content seed）、`app.New`/`Run`。
- [ ] `cmd/render` 的可复用部分迁成 `app.Prerender(ctx, app.PrerenderConfig) error`（`platform/renderx` 不能 import 业务域）；example 与模板的 `cmd/render` 只剩参数组装。
- [ ] 测试：`app.Full` 装配测试断言 11 域全部 Mount、路由数 == 190、`WithBillingChannel` 等注入点；example `main.go` ≤ 600 行。

**Acceptance:** example 不再手写任何框架域接线；全部既有测试绿；路由契约快照不变。

#### Task 1.4 — 文档、边界与漂移清理

- [ ] `docs/architecture.md`：§2.4 加 `app/`；§4 加 A7；§6 加「Full / Site 两种装配」。
- [ ] `docs/agent-native.md` 更新；`AGENTS.md` Navigation 加 `app/`、Hard constraints 加 A7 一行。
- [ ] ADR 0018：`app` 组合层（顶层包原因、A7、Feature + Runtime 契约、为何 `Runtime` 按访问器而不是字段）。
- [ ] 漂移修复：`example/web/package.json` 版本对齐（ui/runtime/client/hooks/vite 从单一 manifest；补 `@ploykit/hooks`）；`example/go.mod` 更新陈旧 require；`example/AGENTS.md` 迁移号 1001–1016。
- [ ] `make verify`、`make verify-ui`、`python tools/check_docs_language.py` 全绿。

**Acceptance:** 文档与代码一致；无陈旧版本号。

---

### Phase 2 — 最后 1 米（建立于 `app` 之上）

#### Task 2.1 — 无头管理员

- [ ] `identity/app` 增事务内首管理员创建：`CreateFirstAdminTx`（`CreateUserWithPasswordTx` + 设 `is_platform_admin=true` 同 tx），外层 `pg_advisory_lock(hashtext('ploykit_first_admin'))` 串行化 0→1 判定；复用 `domain.PasswordOK`；调用 `OnRegisterTx`（失败回滚）与 `AfterRegister`（commit 后）。
- [ ] `admin/app/ports_userops.go` 增 `UserCreator` 端口；`admin/adapters/bridge` 实现（走 `identity/app`，不违反 A2/A3）；`adminhttp.UserOpsDeps.UserCreator` 接收，`POST /api/admin/users` 挂在其下（`PlatformAdminGuard`；body `{email, password, display_name}`）。
- [ ] `app` 提供 CLI 入口（example/模板的 `cmd/app/admin.go` 调它）：`./app admin create --email <e> --password-stdin [--admin]`；**先执行迁移**再创建；密码从 stdin 读、不落 argv；失败不泄露邮箱是否存在。
- [ ] `@ploykit/ui` `AdminUsersPage` 加“新建用户”按钮 + Dialog（`POST /api/admin/users`）。
- [ ] `docs/openapi.yaml` 同步；`tools/check_api.py` 通过（`expectedRouteCount` +1 并注释）。
- [ ] 测试：空库 CLI 建管理员 → `PasswordOnly` `/auth/login` 成功 → `/admin` 可达；并发两个 CLI 只有一个成为 admin；重复邮箱 409；弱密码 400；非 admin 调 `POST /api/admin/users` 403；`internal/arch` A2/A3 绿（确认无 adminhttp→identity 直接 import）。

**Acceptance:** 空库 → 一条命令建管理员 → 登录 → `/admin` 可达，无需先注册、无需重启。

#### Task 2.2 — 生产配置 fail-fast

- [ ] `devx` 暴露可复用的判定函数（`devx.CheckConfig` 或把 11 个 check 的判定抽到 `platform/devx/configcheck.go`）；`app.ValidateConfig(cfg, prod)` 调它，不复制逻辑。
- [ ] `app.New` 在 `Production=true` 时校验，不通过 → 逐条打印修复提示 → 返回错误（`main` 退出 1）；`app.AllowInsecure()` 仅测试用。
- [ ] 测试：表驱动每项缺失/默认失败（AUTH_SECRET、IP_HASH_SECRET、DEV_CODE 非空、SECURE_COOKIE、PUBLIC_BASE_URL、SEAL_KEY、METRICS_TOKEN、TRUSTED_PROXIES）；非 prod 放行；`AllowInsecure` 放行。

**Acceptance:** 仅缺任一项时均有可读错误并拒绝启动；非生产行为不变。

#### Task 2.3 — `site_verification_meta` 注入（基于 Task 0.2 的 `ExtraHead`）

- [ ] `app` 装配 `ExtraHead`：`settings.SiteVerificationMeta` → `ParseVerificationMeta` → 重组 `<meta name content>`（不反射原文）；内存快照缓存 ≤1s（原子快照 + 单飞刷新，读失败用上一份值并 warn）；无效存储值 warn 不输出。
- [ ] 测试：管理台写入后（≤1s）embed 层 `/`、运行期 SSR 层 `/blog/hello`、SPA 壳 `/app` 三处 `curl | grep` 命中；关闭后消失；旧 `If-None-Match` 收 200 且新 head；页面自 emit 同名 meta 时页面优先；XSS 值被拒。

**Acceptance:** 保存后无需重启三层均可见，且条件请求语义正确。

---

### Phase 3 — `content` 域上提

#### Task 3.1 — 迁移 056 + `content` 域骨架

- [ ] `migrations/056_content.up.sql` / `.down.sql`（§4.2 表结构；`translation_key` 部分索引 `WHERE translation_key IS NOT NULL AND translation_key <> ''`；`pgmigrate` 禁止内嵌 BEGIN/COMMIT）。
- [ ] `content/` 包：`collection.go`、`entry.go`（`Card`/`Detail`/`AdminRow`，列表永不 SELECT content）、`store.go`（查询/写入/发布/下架/删除/翻译组/标签/幂等 upsert/301 生命周期）、`render.go`（goldmark + `SanitizeHTML` 自 blog 移植）、`validate.go`（长度/保留 slug/标签/语言/`CanonicalHash` 含 `template`+`data`）、`ingest.go`、`redirect.go`、`routes.go`（`RouteCount` 公式 + `RegisterRoutes`）、`http.go`（ingest/assets/admin）、`hooks.go`（`Change`/`OnChanged`/`AfterIngestTx`）。
- [ ] **审计端口**：`content` 定义窄 `AuditRecorder` 接口，由 `app` 注入 `*audit.Recorder` 适配器——**不 import `audit`**（A3 门禁）。
- [ ] `content/adapters/mcp/tools.go`（§4.5 工具集）。
- [ ] 测试：从 blog 移植的测试套件（http/ingest/redirect/render/routes/store/upgrade）全绿；新增「仅改 data 必须重新入库」「仅改 template 必须重新入库」「data 键序不同同哈希」「两条无翻译组内容不冲突」「更新已发布内容触发 `OnChanged(updated)` 且旧标签/旧翻译组/列表页都失效」。
- [ ] `internal/arch`：`domainNames` 加 `"content"`；A2/A3 绿。
- [ ] `docs/api-index.md` 登记 content hooks（四语义）；`docs/openapi.yaml` 同步；ADR 0019（content 域边界：不是 CMS）。

**Acceptance:** content 域测试全绿；056 可 up/down；`go test ./content/...` 无 identity/audit import。

#### Task 3.2 — 集合化、example 切换与显式契约变更清单

- [ ] 路由按 `Collection.BasePath` 通用化；`MultiLang` 控制 `/lang/:lang/...` 变体；`Tags=false` 时 tag 仍注册但 Loader 返回 404 且 Paths 返回空（`RouteCount` 公式见 §4.2）；`RegisterRoutes` 遍历多个 collection。
- [ ] `data jsonb` + `template` 字段入库/校验/进 Loader props（列表不带）。
- [ ] `example` 切换：删除 `example/internal/blog`；接线改 `content`（blog collection，base `/blog`，MultiLang=true）；seed 用 content service；公开页改薄包装 `@ploykit/ui` `Content*`；`blog-seo.tsx` JSON-LD 迁 `useJsonLd`。
- [ ] **显式 breaking-change 清单**：本任务是 example API 路径唯一变更窗口——`/api/blog/ingest|assets` → `/api/content/{collection}/ingest|assets`；`/api/admin/blog/*` → `/api/content/{collection}/admin/*`；同步 `docs/openapi.yaml`、`@ploykit/client`、`tools/check_api.py`（删 `example/internal/blog` 扫描行）、`example/cmd/app/routes_contract_test.go` 的 `expectedRouteCount`（旧值 190 → 新值，逐项注释）。`example/cmd/app/migrations` 的 1004/1016 保留不删（仅历史），README 写明新库靠 056。
- [ ] 测试：example fidelity（预渲染 + 冷启动）对 `/blog/...` 绿；`curl /blog` SSR；发布→失效→重渲染 e2e；多 collection 路由与 sitemap 对账。

**Acceptance:** example 中 blog Go 代码 < 200 行；content 承接全部原 blog 行为；契约清单里的每项都有对应测试/注释。

#### Task 3.3 — `@ploykit/ui` 内容页面 + MCP 工具

- [ ] `pages/content/ContentIndex.tsx`、`ContentEntry.tsx`、`ContentTag.tsx`（props 类型 + 主题槽；hreflang、薄标签 noindex、breadcrumb、JSON-LD via `useJsonLd`）。
- [ ] `pages/admin/ContentAdminPage.tsx`（泛化 `BlogAdmin.tsx`：collection prop、列表/编辑/预览/发布/下架/删除/翻译组/redirect_from/上传）。
- [ ] MCP 工具注册进 `app`（`MCPEnabled` 时）；测试：非管理员 PAT 403、管理员 PAT 成功、scope 收窄、ingest→publish→preview→delete。
- [ ] example 注册 content MCP（reverse clause 见证）；`docs/platform-api-index.md` 更新。

**Acceptance:** `make verify-ui` 绿；MCP e2e：ingest→publish→`curl` 200 且缓存失效；非管理员 PAT 全部 403。

---

### Phase 4 — 站点模板 + 生成器 + 部署 + fresh-site CI

#### Task 4.1 — `app.Site` profile 与 `adminhttp` 核心子集

- [ ] `adminhttp.MountCore`：stats / users / user ops 核心（create/disable/reset/impersonate，经 `UserCreator` 与已有端口）/ audit / analytics / settings；**不含** workspaces/orders/billing channels/SSO/webhooks。`openapi.yaml` 标注归属；example 继续用 `Mount`（全量）。
- [ ] `app.Site(opts SiteOptions, ...Feature)` 装配：settings（含 `site_verification_meta`、GA4 等注册键）、identity(`PasswordOnly:true`)、`MountCore`、audit、content、frontend/renderx、health、devx（生产关闭）；`Notify` 可选；**不含 Billing/Schedule**（§4.1 边界拍板）。
- [ ] 测试：`app.Site` 装配测试断言路由集合**不含** `/api/workspaces`、`/api/billing`、orders、SSO、webhooks 等；`MountCore` 每条路由走 `PlatformAdminGuard`。

**Acceptance:** 路由集合断言通过；`SiteOptions` 仅含 `Site` 与可选 `Notify`。

#### Task 4.2 — `templates/site` 薄模板

- [ ] 目录：`site.yaml`、`cmd/app/{main.go,admin.go,frontend.go}`、`cmd/render/main.go`、`internal/site/site.go`（生成物）、`web/` 壳（`index.html`、`vite.config.ts`、`tsconfig.json`、`package.json`、`entry-{client,server}.tsx`、`routes.tsx`、`routes.server.tsx`、`routes-table.tsx`、`providers.tsx`、`shell.tsx`、`pages/{Home,Tool,StaticPages,NotFound}.tsx`、`theme.css`、`lib/site-config.ts` 生成物）、`deploy/{Dockerfile,Caddyfile,docker-compose.yml}`、`scripts/site-up.sh`、`.env.example`、`Makefile`、`AGENTS.md`、`README.md`。
- [ ] 模板 `README.md` 与 `scripts/site-up.sh` 写清「一条 AI 会话」流程（生成 secrets → compose up → 等 health → admin create），不要求人手工编辑 env 或敲命令。
- [ ] 模板 `AGENTS.md`：布局、命令、禁区、迁移号（产品迁移 1001 起，模板默认无）、指向 `app.Site`。
- [ ] `app.Site` 在模板中实际运行：手工 `go build ./...` 通过。

**Acceptance:** 模板目录可构建；`Site` 路由集合断言通过；脚本可在本地跑通。

#### Task 4.3 — 部署样板（修 Dockerfile / Caddy / compose / .dockerignore）

- [ ] `deploy/Dockerfile` 多阶段：node 构建 web → `cmd/render prerender` → `tools/precompress.mjs` → 拷入 `cmd/app/frontend` → Go 编译（站点模板不需要 `-tags capx`，默认 untagged；example 保留 capx）。
- [ ] `deploy/Caddyfile`：自动 HTTPS/HTTP2（`{$SITE_DOMAIN}`，本地/CI 可用 `tls internal`）、反代 app:8030、透传 `Vary: Accept-Encoding`、设 `X-Forwarded-Proto/Host`。
- [ ] `deploy/docker-compose.yml`：`app` + `postgres`（健康检查 + 数据卷）+ **`caddy`**（80/443、`Caddyfile` 挂载、数据卷、依赖 app 健康）；每站独立 database。
- [ ] `scripts/site-up.sh`：生成随机 secrets（不存在的 `.env`）→ `docker compose up -d --wait` → 轮询 `/readyz` → `app admin create --admin`（密码生成并打印一次）。
- [ ] 同步修 `example/Dockerfile`（前端构建阶段 + `.dockerignore` 不再排除所需上下文）；CI 断言 `docker build` 后 `/` 返回完整 SSR HTML。
- [ ] 测试：本地/CI `docker compose` 起全栈后 `/healthz` `/readyz` `/` `/robots.txt` `/sitemap.xml` 200；经 Caddy `curl -I --http2 https://…` 返回 HTTP/2；重启后数据仍存（卷）。

**Acceptance:** 干净 checkout `scripts/site-up.sh` 起站全通；Caddy HTTP/2 验证通过；example 镜像 SSR 不再为空壳。

#### Task 4.4 — `cmd/ploykit` 生成器与跨版本升级器

- [ ] `cmd/ploykit`（`new-site`、`site upgrade`、`version`）；模板从 `templates/site` 内嵌（`.tmpl` 处理 `go.mod`/`package.json` 避免嵌套 module 破坏 `go build ./...`）。
- [ ] `new-site <dir> [--brief site.yaml] [--local]`：渲染模板；写 `.ploykit-template.json`（版本/answers/每文件 sha256）；版本从单一 manifest 派生；`--local` 写 `replace` 与 npm `file:`；**默认（不带 `--local`）写已发布版本号**。
- [ ] 历史模板快照：发行构建时把 `templates/site` 快照嵌入 `cmd/ploykit/embedded/history/<version>/`（脚本生成 + `go:embed`），供 `site upgrade` 按版本链步进。
- [ ] `site upgrade`：按 §4.4 算法实现三方判定 + answers 合并 + 生成物重渲染 + `answers` schema 迁移；`--check` 只报告。
- [ ] 生成器单测：产物含预期文件/占位；版本渲染正确；`--local` 路径正确。
- [ ] **跨版本 e2e fixture（必须通过）**：v1 模板（fixture 目录）生成 → 用户改 `theme.css` + `pages/Home.tsx` + `site.yaml` → v2 模板（fixture：新增文件、改 `cmd/app/main.go`、改生成规则）→ `site upgrade` → 断言未改文件更新、改过文件保留、`.ploykit-new` 冲突报告、answers 合并、`site.go` 重渲染、生成站构建冒烟通过。

**Acceptance:** 跨版本 fixture 全绿；`ploykit new-site` 5 秒内完成；默认（已发布版本）与 `--local` 两种模式均可构建。

#### Task 4.5 — fresh-site CI 门禁 + 正式发版验收

- [ ] `.github/workflows/verify.yml` 新 job `site-template`：
  1. `go run ./cmd/ploykit new-site /tmp/site --local --brief tools/fixtures/site.yaml`
  2. 根 `npm run build`（packages dist）→ `/tmp/site` `npm install` → `npm run build`（vite）
  3. 在 `/tmp/site` 内 `docker compose build` 并 `scripts/site-up.sh`（真实镜像 + app + postgres + caddy；CI 用 `tls internal`/`PRODUCTION=false` 测试 profile，env 由脚本生成而非 CI 预注入）
  4. 冒烟脚本 `tools/site-smoke.sh`：经 Caddy 走 HTTPS/HTTP2：`/healthz` `/readyz` `/` `/robots.txt` `/sitemap.xml` 200；`/` 含 `<title>`；`/sitemap.xml` 含 `/guides` 与 `/`；content ingest → publish → `curl` 文章页 200；设置 `site_verification_meta` 后 curl grep（含旧 ETag 收 200）。
  5. 清理 `docker compose down -v`。
- [ ] 根 `make fresh-site` 本地一键复现（文档化）。
- [ ] 模板对账：生成器输出与 `templates/site` 源逐字节一致。
- [ ] **release gate（`published-site` job）**：`release.yml` 发版（含本次新增的 `app`、`content`、UI 页）后运行：不带 `--local` 从 Go proxy + npm registry 解析刚发布的版本执行 `new-site` → `docker compose build` → `site-up.sh` → 同一冒烟脚本。此为「正式用户生成站点引用的能力真实存在」的证明；**不得用 `--local` 替代**。

**Acceptance:** `site-template` 与 `published-site` 两个 job 绿；任何框架改动弄坏模板即红。

---

### Phase 5 — 内页规模化与 SEO 完备

#### Task 5.1 — 程序化集合与模板

- [ ] `site.yaml` 的 `collections[].templates` 渲染进 `internal/site/site.go` 与路由表。
- [ ] `web/src/templates/index.ts` 模板注册表（`article` 默认；`comparison`、`item` 示例）；`ContentEntry` 按 `props.template` 渲染；未注册模板回退 `article` 并告警。
- [ ] content detail loader props 增 `Template`；admin 可选 `template`；ingest front matter 校验。
- [ ] 测试：100 条 fixture ingest → publish → sitemap 数正确；`template: comparison` SSR 命中对应组件。

**Acceptance:** 一个脚本批量 ingest 100 条内页上线，sitemap/SSR/审计通过。

#### Task 5.2 — 内链与 hub

- [ ] detail props 增 `Related`（同 collection、标签交集、排除自身、≤5）、`Prev`/`Next`（published_at）、`Breadcrumbs`；`@ploykit/ui` 内容页渲染内链块。
- [ ] 列表页 `rel="prev"`/`rel="next"`；列表/标签页 hreflang alternates；`/<base>/tags` 标签总览（可选）+ 计数。
- [ ] 测试：props 纯函数单测；SSR 含 related/prev/next/alternate；无标签文章不报错。

**Acceptance:** 正文/列表/标签页内链与 alternates 齐全。

#### Task 5.3 — Feed / Sitemap 分片 / 运行期 SEO 审计

- [ ] content 提供 `/<base>/feed.xml` 与 `/<base>/feed.json`（已发布、按 lang；正确 Content-Type；`Cache-Control: max-age=60`）。
- [ ] `renderx.SitemapHandler`：`SitemapOptions{ShardSize, ShardPathPrefix, IndexPath, Alternates}`——**URL 契约**：`/sitemap.xml` 为 index（含 `<sitemapindex>` 指向 `${ShardPathPrefix}/sitemap-1.xml`…）；分片不足一条时保持现状单文件（零值兼容）；`app` 按 `ShardPathPrefix` 挂载分片路由（前缀 + 通配、只允许数字分片名）；`Alternates(path) []Alternate` 输出 `xhtml:link`；可选 TTL 缓存。
- [ ] `renderx.AuditRoutes(ctx, deps)`：对 Loader-backed 已发布内容内存渲染做 `AuditSEO`（不写 embed/不污染 PrerenderFS）；信号：JSON-LD 合法且唯一、og:title/og:image、noindex 标记、全站 title/description 重复检测；`cmd/render` 在有 `DATABASE_URL` 时调用，`--strict-seo` 可让缺描述/重复 title 失败。
- [ ] 测试：feed 合法 XML/JSON；分片 index 与 `/sitemap-1.xml` 路由可达；`AuditRoutes` 抓坏 JSON-LD/重复 title/缺描述；不污染 embed 目录；`ShardSize=0` 时输出与现状逐字节一致。

**Acceptance:** 发布 100 页后 sitemap index + 分片正确；构建审计覆盖全部已发布内页并抓到坏样本；feed 可解析。

---

### Phase 6 — GSC 数据闭环（框架外 `factory/`）

#### Task 6.1 — `factory` 骨架、GSC 同步与内容快照

- [ ] 独立 Go module `factory/`（不 import ploykit 业务域）；独立 CI job（根 `go test ./...` 不覆盖它）。
- [ ] `factory.yaml`（站点/属性/时区）；`GSC_SERVICE_ACCOUNT_JSON` 读密钥。
- [ ] `factory gsc sync`：拉取并写 `gsc_daily(site, date, query, page, dimension_key)`，`dimension_key` 由启用的 country/device 规范化拼成（未启用为空串）；按日幂等 upsert；重试与日志。
- [ ] `factory content snapshot --site`：拉站点 `/sitemap.xml` + 各页 `title/description/h1`（或站点只读 DB 导出）写 `site_content_page(site, path, title, slug, tags, text_snippet)`；只读、节流。
- [ ] 测试：mock API 解析；幂等 upsert；维度键冲突表；快照解析；非法配置报错。

**Acceptance:** 对一个上线站同步 7 天数据 + 生成内容快照；重复运行幂等。

#### Task 6.2 — 机会清单与 MCP

- [ ] `factory/internal/opps`：五类机会（striking distance / 低 CTR / cannibalization / gap / decay），gap 仅在有内容快照时计算（否则 `skipped`）；阈值可配；带 `evidence` 与建议动作。
- [ ] `factory seo opportunities --site <domain> [--json|--md] [--top 50]`。
- [ ] `factory mcp`：`gsc_sync`、`seo_opportunities`、`seo_page_metrics` 工具。
- [ ] 测试：五类算法表驱动（边界：0 曝光、position=8/20、多页同 query、无快照）。

**Acceptance:** 对 1 个站产出可排序机会清单；AI 据清单改 3 页并发布，无人工胶水。

---

### Phase 7 — fleet 与升级（后置，触发：≥5 个站）

- [ ] `fleet.yaml` + `ploykit fleet status`（health/version/template-version）。
- [ ] `ploykit fleet upgrade`：批量 `site upgrade --check` → 有更新逐个生成 diff → 构建 → 部署。
- [ ] 触发后再评估：renderx 站点维度（`ROADMAP.md:92`）、每语言缓存键（`:93`）、redisx 共享缓存、CDN purge。

**Acceptance:** 10 个站一次升级完成；单站运维边际耗时趋近 0。

---

## 6. 验收矩阵（Definition of Done）

| 判据 | 对应任务 | 证据 |
|---|---|---|
| 空目录 → 可访问站，一条 AI 会话完成 | 4.2–4.5 | `site-template` CI（真实 compose + Caddy HTTP/2）绿；`make fresh-site`；`scripts/site-up.sh` |
| 已发布版本可生成站点 | 4.5 | `published-site` job：非 `--local` 从 registry/proxy 生成并冒烟 |
| 模板跨版本升级不丢改动 | 4.4 | v1→v2 fixture（含 answers 合并、生成物重渲染、冲突报告） |
| example 仍是全量见证 | 1.1–1.3；3.2 | Phase 1 路由快照 190 不变；Phase 3 按 breaking-change 清单更新并注释；fidelity 绿 |
| 无头管理员可用 | 2.1 | 空库 CLI → 登录 e2e；并发首管理员测试；A2/A3 绿 |
| 生产配置 fail-fast | 2.2 | 表驱动测试 |
| 验证 meta 三层生效且 ETag 正确 | 0.2、2.3 | 六路径 + 旧 If-None-Match 收 200 测试 |
| 部署链完整（含 Caddy） | 4.3 | compose 冒烟 + HTTP/2 断言 |
| 内容能力框架化 | 3.1–3.3 | content 测试全绿（审计端口、Change 事件、hash 含 data/template）；example blog Go < 200 行；MCP e2e |
| 百页内页无人值守 | 5.1–5.3 | 100 条 fixture ingest→publish→sitemap index→审计 |
| GSC 闭环 | 6.1–6.2 | 7 天数据 + 快照 → 机会清单 → AI 改 3 页 |
| 边界不破 | 全程 | A1–A7 绿；`check_api.py` 零漂移；`check_docs_language.py` 绿；`factory/` 独立 CI |

---

## 7. 风险与对策

| 风险 | 对策 |
|---|---|
| `app` 挪 1,500 行接线破坏 example 行为 | strangler 逐域切换；每步跑路由契约快照（190）+ fidelity；不做一次性重写 |
| `Feature` 拿不到产品域依赖（task/video 失配） | 先做 task + video 两个垂直切片冻结 `Runtime`/`SaaSRuntime`，再定 `FullOptions`；getter 按需加 |
| `app` 长成 200 字段 god Config | Profile + Feature 挂载清单 + 按域 Options；`Runtime` 是访问器面，不是字段袋 |
| `app` 形成业务反向依赖 | A7 测试（`platform/*`/业务域不得 import `app`） |
| `content` 直接 import audit/identity | content 自带 `AuditRecorder` 窄接口；admin 走 `UserCreator` 端口由 bridge 实现；A2/A3 是门禁 |
| `content` 长成 CMS | 边界钉死：无编辑器/评论/媒体库/分类 CRUD；ADR 0019 |
| blog → content 迁移丢行为 | 测试套件整体移植；fidelity 对照；`expectedRouteCount` 更新逐项注释 |
| `translation_key` 空串撞唯一索引 | 写入归一化 ''→NULL + 部分索引 `WHERE translation_key IS NOT NULL AND translation_key <> ''`；测试两条无翻译组内容 |
| hash 漏 data/template 误判 unchanged | 哈希纳入归一化 template + data（键序归一）；测试仅改 data / 仅改 template |
| 更新已发布内容不失效缓存 | 统一 `Change`（old/new slug/tags/translationKey/status）+ `OnChanged`；更新也触发；旧标签/旧翻译组/列表页经依赖图清除 |
| `AfterIngest` 语义错标 | 拆为 `OnChanged`（commit 后 Observational）与 `AfterIngestTx`（Transactional，可回滚） |
| `ExtraHead` 导致错误 304 | ETag 纳入 ExtraHead 摘要；SPA 壳剥离条件请求头；六路径 + 旧 If-None-Match 测试 |
| `app.Site` 可选能力依赖闭包断裂 | 本期不做 Billing/Schedule 开关；它们需要 workspace/authz/ws 或 schedule 注册，另写完整 profile |
| 模板升级无法跨版本 | 嵌入历史模板快照沿版本链步进；answers schema 迁移；生成物由答案重渲染；跨版本 fixture 必过 |
| 生成物被用户手改 | 生成文件头带生成标记 + 哈希检测；漂移只告警并备份 `.ploykit-local`，定制点指向 theme/pages/templates |
| 「人工步数 0」口径失真 / CI 绕开部署 | 判据改为「一条 AI 会话执行脚本」；CI 真实构建镜像、跑完整 compose（含 Caddy）并经 HTTPS/HTTP2 冒烟 |
| 发布版本缺少新能力（`--local` 掩盖） | `published-site` release gate：不带 `--local` 从 registry/proxy 生成并构建冒烟 |
| fresh-site CI 漏检模板腐化 | 每次 PR 跑 `site-template` job；模板源码与生成器输出逐字节对账 |
| 生产 fail-fast 误伤本地/CI | 仅 `Production=true` 生效；`AllowInsecure()` 仅测试；文档给最小 env 集 |
| sitemap 分片路由/兼容性 | 零值保持单文件字节不变；分片子路由由 app 按 `ShardPathPrefix` 挂载并测试可达 |
| `AuditRoutes` 拖慢/误杀构建 | 仅 `DATABASE_URL` 存在时跑；`--strict-seo` 显式开启；不写 embed |
| GSC 凭证泄露 / 维度覆盖 | 密钥走 env/文件不进仓库；`dimension_key` 统一主键；gap 无快照时 skipped |
| factory 变框架依赖 / 无 CI | 独立 `go.mod`、独立 CI job、不 import 业务域 |
| Docker 上下文（.dockerignore）破坏镜像 | 修 Dockerfile 与 `.dockerignore` 同批；compose 冒烟进 CI |

---

## 8. 预估与排期

| 阶段 | 任务 | 粗估（人日） |
|---|---|---|
| Phase 0 | 0.1 收口发版 | 1 |
| | 0.2 renderx ExtraHead + ETag | 2 |
| Phase 1 | 1.1 app 外壳 | 3 |
| | 1.2 两个垂直切片（task/video） | 4 |
| | 1.3 app.Full + app.Prerender + example 迁移 | 8 |
| | 1.4 文档/漂移 | 2 |
| Phase 2 | 2.1 无头管理员（CLI + 端口 + 并发） | 3 |
| | 2.2 生产 fail-fast | 1 |
| | 2.3 验证 meta 注入接线 | 1 |
| Phase 3 | 3.1 056 + content 域骨架 | 7 |
| | 3.2 集合化 + example 切换 + breaking 清单 | 5 |
| | 3.3 UI 内容页 + MCP | 5 |
| Phase 4 | 4.1 app.Site + admin MountCore | 3 |
| | 4.2 模板 | 3 |
| | 4.3 部署样板（Docker/Caddy/compose/脚本） | 3 |
| | 4.4 生成器 + 跨版本升级器 | 5 |
| | 4.5 fresh-site CI + published-site gate | 3 |
| Phase 5 | 5.1 程序化集合/模板 | 4 |
| | 5.2 内链/hub | 3 |
| | 5.3 feed/sitemap/审计 | 5 |
| Phase 6 | 6.1 GSC 同步 + 内容快照 | 4 |
| | 6.2 机会清单 + MCP | 3 |
| Phase 7 | fleet | 后置 |
| **合计** | | **约 69 人日（不含 fleet）** |

并行：Phase 0.2 与 Phase 1.1 可并行；Phase 3.1（content 域）在 Phase 1 后半即可开工；Phase 6 只要有 1 个上线站即可开工，不依赖 Phase 4/5。

---

## 9. 明确不做（非目标）

- 不做富文本编辑器、媒体库、评论、分类 CRUD、页面构建器——内容永远是 Markdown + front matter + `data`。
- 不把 GSC/排名/搜索 API 放进 `platform/*` 或任何域；只放 `factory/`。
- 不做单部署多站（renderx 站点维度）——触发条件：容器/主机成本真压过运维复杂度（`ROADMAP.md:92`）。
- 不做每语言缓存键（`ROADMAP.md:93`）——站点默认单语言；多语言走不同路径已可用。
- 不做全站 UI 文案 i18n（`ROADMAP.md:108`）。
- 不做 fleet 自动化直到 ≥5 个站。
- 不做 Billing / Schedule 进 `app.Site`——触发条件：第一个站点真要收 Pro 费 / 定时发稿；届时各自写完整依赖 profile 与 e2e。
- 不把模板做成 example 的剪裁；模板与 example 共享的是 `app` 和 `content` 两个库件。
