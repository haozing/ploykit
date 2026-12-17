# GEO 发现 → Agent 转化 → 商业闭环实施计划

> **状态：** 待实施（2026-12-17 制定）。
> **基线：** `v0.40.0`（commit `4e9428c`，模板 `0.1.3`）。
> **执行约定：** 按 Phase / Task 顺序执行；每个**可合并交付单元**必须同时包含框架/平台变更与 example 真实接线及测试（内部可拆小提交供 review，但中间态不作为可合并交付物）；完成后勾选 checkbox。TDD：先写失败的契约测试/回归测试再实现。
> **文档语言：** 本文件是 `docs/superpowers/plans/` 下的过程文档；所有进入框架契约面的代码注释、`docs/*.md`、`AGENTS.md` 保持英文。

---

## 0. 目标与范围

### 0.1 目标

把已有的 SEO / 预渲染 / MCP / quota 底座串成一条**可验证的商业闭环**：

```text
被发现（GEO / AI crawler）
  → 内容被正确读取（HTML 事实 + 结构化数据）
  → 注册 / 创建 PAT
  → Agent 查余额、按额度规划任务
  → 任务顺利执行并返回可轮询进度
  → Checkout → 一次性购买 / 订阅
  → 权益发放、退款一致
  → 首次来源可归因到注册 / PAT / MCP / 付费 / 复购
```

### 0.2 范围

- **纳入：**
  - `billing` 公开套餐目录（价格 / 币种 / 权益同源）与 example 定价页接线。
  - 订单用途建模（`subscription` / `credit_pack` / `metered_overage`）与一次性购买（credit pack）完整生命周期：购买 → 发放 → 消耗 → 失败返还 → 退款 / 幂等。
  - `quota` 统一可用额度投影与 Agent 预检；持久 credit wallet 状态机与月度额度组合准入；`mcpx` 任务契约、错误退避、Observer 端口与工具调用观测。
  - 首次触点（first-touch）归因与 `注册 → PAT → MCP → 付费` 漏斗查询。
  - GEO 可观测性：AI 爬虫细分、公网 crawl 检查、可配置的正文/事实审计。
  - 站点模板内容增量：替代页 / 对比页 starter、FAQ / facts 自动渲染与 JSON-LD、可选 `/llms.txt`。
- **不纳入（边界）：**
  - 不把 billing 塞进 `app.Site`：`Site` 仍是单租户内容/工具站，无 workspace/billing；本计划涉及 billing / 一次性购买 / MCP 商业化的改动主要落在 `example` + `app.Full` + 框架域。
  - 不做内置访客分析大面板（沿用 `docs/visitor-analytics.md` 的边界）。
  - 不做自动提交目录、外链采购、GEO “评分魔法”、假评分/假用户数。
  - 不把 24 小时滑动预算硬塞进月度 `quota.Period`；先明确模型，必要时先产品侧实现。
  - 不把“800 字符”一类阈值写成所有页面的全局硬规则；审计检查必须可按路由/页面配置。

### 0.3 分层归属（实现前确认）

`框架层` ≠ `平台层` ≠ `模板层`。本计划跨四层落地，各层只放自己该放的东西：

| 能力 | 归属层与落点 |
|---|---|
| `PublicPlanCatalog` 数值投影、派生价格、MCP 报价数据源 | **框架域 `billing`**（`billing/app`）；不放模板（Site 无 billing） |
| `OnOrderPaidTx` / `OnOrderRefundedTx`、`OrderPurpose` 分派、订单事务化 | **框架域 `billing` + `billing/adapters/pgrepo`**；通用生命周期属于可复用域，具体 SKU 映射不放框架核心 |
| 持久 credit wallet（跨月）、`quota.Available` / `Remaining`、并发租约 | **框架域 `quota`**（+ 新框架迁移）；与产品无关的余额/扣费原语。24h 滑动预算首版先放 **example product**，验证后再决定是否吸收 |
| `mcpx.TaskView`、Observer 端口、错误映射、工具调用观测包装 | **平台层 `platform/mcpx`** 只定义 Observer/错误适配；app 组合层把 Observer 适配到 analytics（平台不得 import 业务域）；具体 video 工具字段与付费/免费限额在 **example** 接线 |
| first-touch 解析/cookie、归因持久化/查询基础 | **平台层 `platform/attribution` + 框架域 `analytics`**；具体漏斗报表/管理端卡片首版在 **example** 组合层，不在模板 |
| `AuditRoutes` 可配置正文/事实检查、AI crawler 细分指标 | **平台层 `platform/renderx` / `platform/metrics`**；定价页必须出现哪些价格事实由 **example/product 配置**提供 |
| billing ↔ quota hooks、billing ↔ render 失效 + IndexNow、identity `ChainHooks` 归因接线、`SaaSRuntime` 窄 accessor | **组合层 `app` + `example/cmd/app`**；跨域只允许在组合层连接，业务域之间不得横向 import；新增 accessor 按约定补 ADR note |
| 定价页 UI/loader、产品特性文案、示例币种/价格 seed、一次性 SKU 映射与购买 UI | **example（Full/SaaS 接线见证）**；产品侧页面与商品配置，不是 `templates/site` |
| video `QuotaPort.Remaining`、`video_get_render` 进度/退避字段、付费与免费并发/24h 限额、DB 租约首版 | **example `internal/video` + `cmd/app`**；稳定且出现第二消费者后再抽通用 `quota`/`mcpx` 能力 |
| site 页面的替代页/对比页 starter、FAQ / facts / `last_verified` 展示与 JSON-LD 文案、`/llms.txt` 输出内容 | **模板层 `templates/site`**（+ `cmd/ploykit/sitegen` 生成机制）；模板不承接 billing/credit/归因/MCP 商业漏斗 |
| 站点 `check-crawl` Make 目标、Cloudflare/WAF 排查文档、模板使用说明 | **模板工具链 `templates/site/tools` + README**；通用 UA 检查脚本放 `tools/check-ai-crawl.mjs` 供站点与 Full 产品共用 |

**一句话原则：**
- **可复用、产品无关的契约/原语 → 框架 `platform/*` 或业务域；**
- **跨域装配与接线 → `app` / `example/cmd/app`；**
- **具体产品页面、SKU、价格文案、视频任务、漏斗卡片 → `example`；**
- **`templates/site` 只做单租户内容/工具站模板与 GEO 内容最佳实践，不做 billing、积分、商业归因或公网 MCP 商业化。**

---

## 1. 成功判据（可测）

| # | 判据 | 验收方式 |
|---|---|---|
| 1 | 同一套餐在 HTML、`GET /api/billing/plans`、MCP 报价工具、实际 Checkout 中名称、价格（minor units）、币种、额度一致 | 同一测试夹具/DB 种子下四处值逐项相等；改价后四处同步变化 |
| 2 | `OrderPurpose=credit_pack` 订单不会被误当成订阅套餐变更；订阅/超额/手工语义保持 | 购买 credit_pack 后 workspace 的 `plan_code` / `subscription_ref` 不变；`metered_overage` 核销不发积分不改套餐；手动 monthly/yearly 核销仍不自动升级 |
| 3 | 一次性购买发放 / 退款 / 失败返还幂等且原子 | 重复 webhook、迟到支付复活、管理员补单、重复退款、**同 `channel_event_id` 首次写钱包失败后重试成功**：只发一次/只退一次/返还到原 lot；失败无部分提交与孤儿记录 |
| 4 | Agent 能读到准确剩余额度且旧 `Exceeded()` 语义不破 | 硬限额 `available = max(0, limit + granted - used - reserved)`（无限/soft/hard 标志明确）；`Exceeded()` 保持旧兼容；video `video_validate` / `get_account` 返回真实数字 |
| 5 | Agent 能看到进度并按退避轮询 | 长任务返回 `status/stage/current/total/poll_after_seconds/retryable`；429/503 错误带结构化 `retry_after_seconds`；配额耗尽是 `retryable=false` + 下一步操作 |
| 6 | 首次触点贯穿到收入且失败可收敛 | 模拟 `utm_source=chatgpt.com` 且无 Referer 的首次落地 → 注册 → PAT → MCP → 付费，漏斗查询按来源能看到计数；**首次注册归因写库失败 → 同浏览器下次登录补写成功** |
| 7 | 定价页原始 HTML 含全部事实 | `curl` `/pricing` 无 JS 也能看到 DB 当前套餐名、价格、币种、额度；构建期可达 |
| 8 | GEO 检查可执行 | 伪造 `OAI-SearchBot`/`ChatGPT-User`/`PerplexityBot`/`bingbot` UA 请求核心页全部 200；正文/事实检查按配置执行 |
| 9 | 既有边界不破 | `go test ./internal/arch` 绿；无新增 `allowlist.txt` 豁免；`python tools/check_api.py` 与 `check_docs_language.py` 绿 |
| 10 | 组合准入不误报 exhausted / 不双扣 | 月度额度耗尽但钱包可支付时不触发 `OnExhausted`；只有两者都不足才触发；单一幂等键重放不双扣；soft/hard 模式测试通过 |

---

## 2. 现状证据（已核查，作为实施输入）

### 2.1 已具备、不要重做

| 能力 | 证据 |
|---|---|
| SSR / 静态预渲染 / 运行时缓存 + SEO 构建体检 | `platform/renderx`、`cmd/render`、`app/prerender.go`；`--strict-seo` 运行期审计已有 title/description/canonical/JSON-LD/OG/重复检查 |
| sitemap / robots / IndexNow / 验证 meta | `platform/renderx/seo.go`；`app/site_content.go` 发布后失效缓存并推 IndexNow（`INDEXNOW_KEY`）；`site_verification_meta` 支持 `name|content` 对 |
| 内容 JSON-LD 与站点模板 | `packages/ui/src/pages/content/*`、`templates/site/web/src/lib/seo.ts`、`templates/site/web/src/templates/index.tsx`；`Entry.Data` + `data.schema` 可扩展 |
| AI 爬虫 UA 识别雏形 | `platform/metrics/traffic.go` 的 `ClassifyUA` 已包含 `OAI-SearchBot`、`ChatGPT-User`、`PerplexityBot`、`ClaudeBot`、`GPTBot`，但统一归入 `BotAI` |
| MCP 内核与作用域 | `platform/mcpx` 无状态挂载；`content/adapters/mcp` PAT scope 校验；`example/internal/video/adapters/mcp` 已有进度字段 `frames_done/frames_total` |
| quota 底层原语 | `quota.Reserve`（幂等、行锁、预留）、`quota.ConsumeWithTx`（调用方事务内扣费）、`quota.GrantTx`（事务内幂等发放）、`quota.GrantPeriodic` |
| 注册钩子 | `identity/hooks.go`：`AfterRegister` 覆盖 password、验证码 JIT、OAuth JIT、admin create；`OnRegisterTx` 只覆盖 password/admin create |
| 错误退避字段 | `platform/webx/apperr.go`：`Error.RetryAfter` / `NewRateLimitedRetry` 同时输出 `Retry-After` 与 `details.retry_after_seconds` |
| 分析事件模型 | `analytics/app/service.go`：`Event{WorkspaceID, UserID, Type, EntityType, EntityID, Payload}`；payload 已有 `redactx` 脱敏与 16KiB 限制 |

### 2.2 已确认的缺口（精确版）

| 缺口 | 证据 / 影响 |
|---|---|
| **定价页与计费目录两个真相** | `example/web/src/pages/StaticPages.tsx:85` 硬编码 `¥99/月`；`example/cmd/app/main.go` 的 `SeedPlans` 把 `free/pro` 名称改英文、币种改 `USD` 但不改价格；`example/cmd/app/migrations/1002_pro_price.up.sql` 写 `price_monthly_cents:9900`、`price_yearly_cents:99900`。实际 Checkout 是 `$99`，公开页却显示 `¥99`；`ListPlanViews`（`billing/app/service_planview.go`）未派生价格/特性文案；定价页不用 `GET /api/billing/plans` |
| **one_time 没有独立权益协议，且现有路径会误改套餐** | 类型/Stripe 支持 `IntervalOneTime`（`mode=payment`），但 `billing/app/service.go` 的 `handlePaid` 无 interval 分支：任何已付订单都 `ChangeWorkspacePlan` 到 `order.PlanCode`；`subscriptionExpiry` 的 `addInterval` 对 `one_time` 落到默认“加一个月”；`handleRefund` 无条件降级 `free`；`MarkOrderPaid`（管理员补单）只发 `billing.order_marked_paid` 事件；PayPal/Waffo 明确拒绝 `one_time` |
| **一次性积分不能直接复用月度 `quota.Grant`** | `quota.Period(now)` 是 `YYYY-MM`；`quota_grant` 按 period 存储，`consume`/`Check` 只读当前 period；积分包若跨月有效需要独立钱包/结转模型 |
| **quota 缺少统一 available 投影** | `quota.Status` 有 `Limit/Used/Granted/Reserved/Reservations/Period`，无 available；`Status.Exceeded()` 未计 `Reserved`；无限额度用 `limit < 0` 表示；`soft` 模式允许超限但无状态标志；video `Ports.Quota` 无 `Remaining`（对应 `docs/ROADMAP.md:66`） |
| **一次性购买尚无 `OnOrderPaidTx` / `OnOrderRefundedTx`** | `billing/app/hooks.go` 只有 `OnPlanChanged` / `OnPlanChangedTx` / `OnPaymentFailed` / `OnSubscriptionRenewed` / `OnMeteredOverage`；没有完整 order 载荷的 paid/refunded 事务钩子 |
| **没有 first-touch 归因** | 代码中无 UTM/Referer 首次触点采集；GA4 仅前端可选脚本；`AfterRegister` 是 post-commit 观测钩子且只带 `(ctx, userID)`，不是事务钩子，可能因 provisioning 失败在下次登录重放；analytics 事件无 first-touch 唯一键 |
| **没有 MCP 调用级观测** | `platform/mcpx` 无工具调用埋点；`content/video` 只有部分写操作手动 audit；access log 只看到 `POST /mcp`，看不到 tool name/耗时/结果；无法做 `PAT → 首次 MCP → 首次任务成功 → 付费` 漏斗 |
| **任务协议不统一** | `webx.Error.RetryAfter` 已有但 MCP tool 返回 `error` 经 SDK 序列化时不会自动映射 `retry_after_seconds`；video `video_get_render` 返回 `status/frames_done/frames_total/error/output_url`，无 `stage/poll_after_seconds/retryable/result_reuse` |
| **GEO 可观测性不足** | `platform/metrics` 把搜索/实时/训练 AI 爬虫合并 `BotAI`；无按 crawler 的白名单维度；`RobotsOptions` 只有 `Disallow` + `Extra []string`（原始行），无结构化 UA 策略/站点配置；没有公网 UA 检查脚本 |
| **构建期 SEO 审计缺事实/正文检查** | `platform/renderx/audit_routes.go` 只查 title/description/canonical/重复/JSON-LD/OG/noindex/render_error；没有按路由的正文长度/必需事实文本/薄页检查 |
| **24h 预算与多实例并发限制缺原语** | `quota` 只有月度周期；并发上限若用进程内 semaphore 不能覆盖多实例；尚无 DB 租约/滚动窗口预算的通用模式 |
| **`SaaSRuntime` accessor 冻结约束** | `app/runtime.go` 注释明确 getter 集合 frozen；新增只读 `BillingCatalog()` 之类 accessor 需要按仓库约定补 ADR note |

---

## 3. 关键决策（实施前必须遵守）

| 编号 | 决策 | 理由 |
|---|---|---|
| D1 | **价格数值真源 = `plan` 表**（`price_monthly_cents` / `price_yearly_cents` / `price_one_time_cents`、`currency`、`limits`）；产品展示文案（特性标签、退款说明）由产品侧按 code 映射并做启动校验，禁止定价页再手写价格 | 保证 HTML / API / MCP / Checkout 同源，避免再次出现 `¥99` vs `$99` |
| D2 | **一次性积分包使用独立的持久 credit wallet（跨月有效，直到消费/退款/返还）**，不复用月度 `quota_grant` 的 period 语义；若业务明确要“当月有效”，才显式使用月度 grant 并标注过期规则。钱包状态机必须明确：**append-only ledger 为事实源、lot 为带约束的剩余缓存**，FEFO 消耗、任务失败 Release 回原 lot、订单退款 Revoke 未消费部分 / 已消费策略显式 | 现有 `quota_grant` 按 `YYYY-MM` 读当前 period；且仅有 grant/spend 不足以保证失败返还与退款不变量 |
| D3 | **订单履约按持久化的 `OrderPurpose`（`subscription` / `credit_pack` / `metered_overage`）分派，不按 `order.Interval` 猜测**：`credit_pack` 不改变 workspace 套餐/订阅；`metered_overage` 核销不发积分、不改套餐；`subscription` 保持现有订阅路径；`handlePaid` / `handleRefund` / `MarkOrderPaid` / 退款统一按 purpose 分派。存量订单迁移按来源回填 purpose | `IntervalOneTime` 同时被 metered overage 使用（`InsertOverageOrder`），只看 interval 会把超额账单误判成积分包；且 `MarkOrderPaid`/退款路径容易漏 |
| D4 | **订单状态迁移、权益发放、支付事件 processed 标记在同一个数据库事务内完成**（`OnOrderPaidTx` / `OnOrderRefundedTx` 携带完整 `domain.Order`，订单 ID 做幂等）；失败时事务回滚，支付事件单独标记 error 可被同 `channel_event_id` 重试；同事务内不得只提交一半。Fault-injection 测试覆盖“首次钱包写失败→同事件重试成功且只发一次” | 防重复 webhook、迟到支付、退款交错、孤儿数据；只写“失败可重试”不足以验证半提交 |
| D5 | **first-touch 归因 = 服务端可校验的首次触点持久化 + 幂等 upsert**；采集用首次 cookie/请求上下文，注册时写入唯一约束表；`AfterRegister` 只负责首次尝试，**失败不得返回错误污染 provisioning（不得置 ProvisioningPending）**；`AfterLogin` 对“归因缺失且仍携带首次 cookie”做幂等补写（既有用户不追溯覆盖），并覆盖 cookie Secure / 缓存 / OAuth 流程 | `AfterRegister` 是 post-commit、可重放、只带 `(ctx,userID)`；且 `ChainHooks` 会把返回错误汇入 provisioning 状态 |
| D6 | **MCP 观测经 `platform/mcpx.Observer` 端口输出**：平台只定义端口与注册包装，由 `app` 组合层适配到 analytics 事件（结构化日志另走 logger，二者事件类型不同）；记录 tool name / outcome / duration / principal / workspace / request_id，**绝不记录参数或结果正文** | 平台层不得 import 业务域 analytics；避免把排障日志与漏斗事件混在一起 |
| D7 | **24h 预算是独立的滑动窗口/预算控制，不是月度 quota**；并发上限使用数据库租约/占用记录，不使用进程内 semaphore；组合准入（月度额度 + wallet）单一幂等键、单一事务，只有两者都不足才报 exhausted，且 `OnExhausted` 不得在事务内提前触发 | 多实例正确性 + 现有 `quota.Period` 只支持月；避免月度耗尽但钱包可扣时误报 exhausted |
| D8 | **构建期事实检查按路由配置且从 loader props/目录动态派生**：`PageChecks` 可注入动态 `Expected`/`RequiredTexts func(props)`，只检查渲染后的可见正文（排除 head、script/style、JSON-LD、`__PLOYKIT_PROPS__`）；支持 warn/fail 分级；不设全局“800 字符”硬阈值 | 静态必需文本无法跟 DB 改价同步；props 里存在但页面没渲染的文本不能算事实已对用户可见 |
| D9 | **GEO 工具不改渲染主链**；只在现有 `renderx`/metrics/模板上扩展 | SSR/prerender/JSON-LD 已经覆盖核心能力 |

---

## 4. 目标契约与新增/修改面

### 4.1 套餐目录与定价页

- 在 `billing/app` 增加只读投影（命名以最终 ADR 为准）：

```go
type PublicPlan struct {
    Code       string
    Name       string
    Currency   string
    Monthly    int // minor units, -1 = not sold at this interval/unsupported
    Yearly     int
    OneTime    int
    TrialDays  int
    Limits     map[string]int
    Features   []string // product-owned copy, validated against Code/Limits
    RefundNote string
}

type PublicPlanCatalog interface {
    List(ctx context.Context) ([]PublicPlan, error)
    Get(ctx context.Context, code string) (PublicPlan, bool, error)
}
```

- `GET /api/billing/plans` 复用同一投影（字段增量，更新 `docs/openapi.yaml` 与 `packages/client` 类型；保持旧 `code/name/currency/limits` 字段兼容）；明确 `SellableIntervals`（月付/年付/一次性）与一次性 offer 列表，BillingPage / admin change-plan 只展示可售订阅套餐，避免把 one_time offer 放进“切换套餐”下拉。
- 套餐可售性规则：`credit_pack` one_time offer 不进入订阅切换/续费/到期逻辑；`metered_overage` 不作为可购买 offer 暴露；订阅套餐若定价为 0/缺失必须标记 unsellable 而不是生成 0 元结账。
- MCP 账户/报价工具复用同一投影（见 Task 3.4a）。
- 管理员改价/改币种/改 limits 后，由 app 组合层触发 `/pricing` 缓存失效与 IndexNow 推送（billing 不得 import renderx；通过 `BillingAdminService` 的**事务提交后**回调/hook 完成）：
  - 回调必须是 post-commit 观测式、best-effort：失效或 IndexNow 失败只记录日志/指标，不得让管理员改价失败或回滚计费事务；
  - `renderx.Invalidate` 只处理进程内缓存/本地缓存；多实例部署需文档明确 TTL 收敛窗口，跨实例广播/消息总线不作为首版硬依赖，但测试需覆盖 TTL 到期后的新价格与旧 ETag 变化。
- `example` `/pricing` 改为 loader-backed SSR（或构建时 DB 参与的静态生成 + 失效后运行期重渲染）：
  - 原始 HTML 直接包含套餐名、价格、币种、额度；
  - 移除 `StaticPages.tsx` 的硬编码 `¥99` 与特性/价格双写；
  - 定价页**保持水合（`hydrate: 'load'` 或默认水合）以保留 GA4 采集**（example 营销页已有 GA4 依赖；不要改成 `hydrate:'none'` 导致定价页跳出/转化事件丢失）；
  - 示例默认币种/价格在 seed 中统一（`BILLING_CURRENCY` 与 plan seed 必须一致；当前 USD/CNY 冲突）；
  - 服务端 loader 与 `cmd/render` 构建路径都要有数据库不可用时的明确降级策略（不能静默输出空价格；构建期允许显式失败或使用构建快照，运行期返回可观测 503/缓存旧页，策略写入 ADR）。

### 4.2 订单用途、一次性购买与 credit wallet

#### 4.2.1 OrderPurpose（订单用途）状态模型

- `billing/domain.Order` 增加持久化字段 `Purpose`（类型 `OrderPurpose`：`subscription` / `credit_pack` / `metered_overage`），随 `order` 行落库（框架迁移，下一空闲编号，提供 `.up.sql`/`.down.sql`）；`one_time` 只是支付间隔，**不是用途分支依据**。
- 所有创建入口必须显式写 purpose：`CreateCheckout`（订阅套餐 → `subscription`；一次性积分包 offer → `credit_pack`）、`InsertOverageOrder` → `metered_overage`、管理员补单/手工创建路径不得留空；未知/空 purpose 创建时报错而非猜测。
- 存量订单迁移回填规则（backfill，写入迁移注释与测试）：
  - 来源可识别为 metered overage（如 overage 关联/配额扣费 ref/`InsertOverageOrder` 路径）→ `metered_overage`；
  - 其余 `interval='one_time'` 且非 overage → `credit_pack`（或按产品显式映射；迁移前由 ADR 确认存量分布）；
  - `monthly`/`yearly` → `subscription`；
  - 无匹配/空值记录使迁移失败并输出可审计清单，不静默默认成 `subscription`。
- 分派矩阵（`handlePaid` / `handleRefund` / `MarkOrderPaid` / 退款路径全部按 purpose）：

| Purpose | 首次 paid | 首次 refunded | 手工 MarkOrderPaid | 套餐/订阅影响 |
|---|---|---|---|---|
| `subscription` | 现有 `ChangeWorkspacePlan` + 订阅到期语义 + hooks | 现有降级到 free 语义（仅当当前订阅匹配时才降级） | 保持 `ROADMAP.md:75`：手工核销不发自动升级（仅记事件） | 有 |
| `credit_pack` | 订单 `pending→paid` + 同事务调用 `OnOrderPaidTx` 由产品侧发 wallet 积分 | 订单 `paid→refunded` + 同事务 `OnOrderRefundedTx` 回收/记账；**不得降级 workspace 套餐** | 按同一 `credit_pack` 履约路径发放（幂等） | 无；不写 `subscription_ref`/`plan_expires_at` |
| `metered_overage` | 仅标记订单 paid / 事件，无套餐/积分/订阅变更 | 仅标记 refunded / 事件，无套餐/积分变更 | 仅标记/事件 | 无 |

- 订阅续费/迟到复活（`canceled_by=expiry`）继续走 `subscription`；`subscriptionExpiry` 明确忽略非 `subscription` 订单，不得把 `one_time` 当一个月处理。
- `billing/app/hooks.go` 增加：

```go
OnOrderPaidTx func(ctx context.Context, tx pgx.Tx, order domain.Order) error
OnOrderRefundedTx func(ctx context.Context, tx pgx.Tx, order domain.Order) error
```

- 语义：仅在订单状态**首次**迁移到 `paid` / `refunded` 的同一事务内触发；调用方只按 purpose 执行对应履约；`OnOrderPaidTx` 返回 error 时订单状态、权益发放和 `payment_event` processed 标记一起回滚；订阅/续费/手动/迟到复活共用“是否首次权益生效”的 CAS 判断。

#### 4.2.2 支付/退款事务契约（必须可故障注入验证）

不变量（顺序执行、同一 DB 事务 `T`）：

1. 解析 `payment_event` 并定位 order；对 order 行加锁（`SELECT ... FOR UPDATE`）后检查状态。
2. 若订单尚未 paid：在同一事务 `T` 内完成 **order `pending→paid`（含 `canceled_by=expiry` 复活）CAS + purpose 对应履约（`ChangeWorkspacePlan` 或 `OnOrderPaidTx`）+ `MarkEventProcessed`**；任一失败整体回滚。
3. 若订单已 paid：不得再次执行履约或触发 wallet 发放；只为当前 `payment_event` 做 `MarkEventProcessed`（不同 event id 的重复通知也安全；同订单的第二份权益不得产生）。
4. 事务 `T` 失败后，在**独立事务**里 `MarkEventError`（保留 `channel_event_id` 可被同事件重投重新打开处理）；错误记录失败本身只记日志/指标返回可重试；绝不允许在 `T` 回滚后留下已扣额度、已发 lot 或已标 processed 的部分状态。
5. 退款：`paid→refunded` CAS + `OnOrderRefundedTx` + 事件 processed 同一事务；重复退款 event 幂等；迟到/重复 webhook 不重复调用履约；逾期关单后到达的支付仍按第 2 条复活并履约。
6. 管理员 `MarkOrderPaid` 也走同一事务化路径（manual 渠道），不得只在事务外发事件；若订单已 paid，返回明确幂等结果而非 409/重复发放。
7. 未注册 `OnOrderPaidTx`/`OnOrderRefundedTx` 时，`credit_pack` 履约必须返回显式配置错误（不能静默标 paid 丢权益）；`subscription`/`metered_overage` 按矩阵保持兼容。

故障注入测试（必做）：
- 同一 `channel_event_id`：先让钱包写入/DB 约束失败（fake hook 返回 error），事务回滚后订单非 paid、无 lot/ledger/额度变化、event 为 error；同事件重试成功 → 订单 paid 且钱包只发一次、event processed。
- 重复 webhook（同/不同 event id）、迟到支付复活、重复退款、并发退款/发货、manual 补单重复调用。

#### 4.2.3 Credit wallet 状态机与余额语义

`quota` 新增框架迁移（下一编号，如 `057_quota_credit`，以实际编号为准）：

- `quota_credit_lot`：`id/workspace_id/quota_key/amount/remaining/reason/ref_id/expires_at nullable/created_at`，约束 `CHECK (remaining >= 0 AND remaining <= amount)`、`UNIQUE(workspace_id, quota_key, reason, ref_id)` 或按 ADR 定的幂等键；
- `quota_credit_entry`（append-only ledger）：`id/workspace_id/quota_key/lot_id/kind(grant|spend|release|refund|expire|adjust)/amount/idempotency_key/ref_order_id/ref_key/created_at`，唯一幂等键；
- **事实源约定**：`quota_credit_entry` 是余额事实源；`quota_credit_lot.remaining` 是受行锁与 CHECK 保护的物化剩余量，只允许与同事务的 ledger entry 一同更新；提供对账函数/测试断言当前有效 lot `sum(remaining)` 与 ledger 推导余额一致（并定期/测试中运行）。
- 操作（全部事务内、带单一幂等键、`FOR UPDATE` 行锁）：
  - `CreditGrantTx`：创建 lot + `grant` entry；同一 `(workspace_id,key,reason,ref_id)` 重放返回既有结果，不重复发；
  - `CreditSpendTx`：按 **FEFO**（最早过期优先；同过期按创建时间/id 排序）跨 lot 扣减，写多笔 `spend` entry；余额不足整笔失败不部分扣；返回每 lot 分摊明细；
  - `CreditReleaseTx`：任务失败/取消/过期释放已 spend 到原 lot（先反查原 spend 分摊），写 `release` entry 并加回 `remaining`；幂等键防重复释放；若原 lot 已过期，按 ADR 规则不复活过期 lot（记账为到期损耗/仅记释放金额并返回说明，测试固定）；
  - `CreditRefundTx`：按原订单 `ref_id`/spend 分摊回收未消费部分写 `refund` entry；已消费部分默认**不追回**，返回 `consumed_amount` 与 `refunded_amount`，提供显式 `ClawbackConsumed` 策略（创建负向 adjustment/债务记录，禁止静默负余额或静默吞掉差额）；
  - `Expire`：消费前惰性跳过已过期 lot，并提供可选定时清理写 `expire` entry；默认不设过期（永久），过期策略为产品配置；
  - `CreditBalance(ctx, ws, key)`：返回可用余额（未过期 lot）、最早过期时间、按来源/过期聚合明细。
- 组合准入与月度额度：新增 `quota` 组合操作（名称以 ADR 为准，如 `ConsumeWithWalletTx` / `ConsumeAllocationTx`）：
  - 单一幂等键、单一事务、固定锁顺序（先月度 counter/reservation 再 wallet lot 或统一工作区锁，避免死锁），一次调用决定从 plan allowance 与 wallet 各扣多少；返回分摊明细与剩余可用；
  - 产品显式声明 `WalletPolicy`（`plan_first` / `wallet_first`）；soft 模式下必须明确该 quota key 是否允许 plan 超限绕过 wallet——**默认 soft 只放宽 plan 拒绝，不得跳过 wallet 应扣份额**，并有 soft/hard 双测；
  - 只有 plan 与 wallet 合计都不足才返回 exhausted；`OnExhausted`/`OnNearLimit` 只能在事务结果确定后触发（post-commit callback/事件），不能在 wallet 回退前或事务内提前触发；`ConsumeWithTx` 不隐式触发观测钩子，或明确返回 post-commit 句柄由调用方执行。
- 一次性商品首版：复用 `plan` 作为一次性 offer 行（带 `price_one_time_cents`），产品侧维护 `code -> {purpose, quota_key, amount}` 映射并在启动校验（避免修改 `plan` 框架表结构）；若第二产品需要动态多 SKU，再抽 `billing_sku`。offer 的 `purpose` 映射必须与订单一致。
- 渠道范围：Stripe + sim + manual 覆盖；PayPal/Waffo 对 `one_time` 保持明确拒绝并写进文档。

### 4.3 额度投影与 Agent 契约

- `quota.Status` 增加：

```go
type Status struct {
    Key       string
    Limit     int64
    Used      int64
    Granted   int64
    Reserved  int64
    Period    string
    Available int64     // 硬限额：max(0, limit + granted - used - reserved)
    Unlimited bool      // limit < 0
    Mode      string    // hard | soft
    OverLimit bool      // 实际 used 是否超过容量（soft 超限 / 硬限额已用满后为 true）
    Exhausted bool      // 当前是否已无法受理新任务（hard: used+reserved>=limit+granted；soft: false；infinite: false）
    ResetsAt  *time.Time
    Reservations []ReservationBrief
}
```

- 语义必须精确且与旧测试兼容：
  - `Status.Exceeded()` **保持现有语义不变**（`Limit >= 0 && Used >= Limit + Granted`，已被现有测试固定，不因 `Reserved` 改变）；不要改它来承担新投影。
  - `Available` 对无限额度可返回 0 并由 `Unlimited=true` 指示“无上限”；对有限额度扣除 `Used` 与 `Reserved`，永不为负。
  - `OverLimit` 标明实际使用是否越过容量（含 soft 超限）；`Exhausted` 区分 hard/soft/infinite 的“能否受理新任务”：hard 模式下 `used+reserved >= limit+granted` 为 true；soft 模式为 false（仍允许超限）；infinite 为 false。
  - `Remaining(ctx, wsID, key, now)` 作为便捷方法（对应 ROADMAP line 66），返回 `Available/Unlimited/Mode/Exhausted/ResetsAt`；并让 video 的 `QuotaPort` 暴露 `Remaining`。
- 异步任务返回统一：

```go
type TaskView struct {
    ID              string
    Status          string // queued|running|succeeded|failed|interrupted|cancelled
    Stage           string
    Current         int
    Total           int
    ProgressPercent int // 可选派生
    UpdatedAt       time.Time
    PollAfterSeconds int
    Retryable       bool
    Result          any
    Error           *TaskError
    ResultReuseHint string // 如：相同参数/幂等键可复用已完成结果
}
```

- MCP 错误契约：`platform/webx.Error` 目前只有 `Status/Code/Message/RetryAfter`，没有通用 `Details/Retryable`；不要假定它自带这些字段。`platform/mcpx` 定义独立 `ToolError`（`Code/Message/Retryable/RetryAfterSeconds/Details/NextAction`）及适配器 `ToolErrorFrom(err)`：
  - `429`（rate limit）与 `503` 此类暂态错误 → `retryable=true`，带 `retry_after_seconds`（来自 `webx.Error.RetryAfter`）与稳定的 `code`；
  - quota exhausted / billing required → `retryable=false`，`next_action` 指向购买 credit pack 或升级套餐，不引导无限重试；
  - 参数/鉴权/scope/未知错误 → 稳定错误码 + 脱敏 message，不把 Go 堆栈/SQL 文本放入 MCP tool result；
  - 用真实 MCP 传输层契约测试（stdio/HTTP 或 SDK 序列化路径）断言 `structuredContent`/error payload 中的 `retryable`、`retry_after_seconds`，而不是只测 Go 结构体。
- 准入顺序（示例标准）：

```text
解析校验
  → 预估成本 / quota.Available + wallet.CreditBalance 预检（只做快速拒绝）
  → 单一原子组合准入 ConsumeWithWalletTx/Reserve（幂等键 = 请求/任务 ID；plan + wallet 一次事务）
  → 并发租约（DB 表 + 唯一约束，多实例安全）
  → 插入任务/业务行（与扣费/租约同事务，或明确补偿且可恢复）
  → 提交后触发 post-commit 通知/投递事件/Worker
失败 → Release 预留 / 返还 wallet 到原 lot；清理租约与孤儿；不允许先生成草稿再撞限额
```

- 24h 滑动预算：先在 `example` 的 video/agent 路径落地（按小时桶或事件表 + 事务检查/扣减，明确时区与边界），验证后若第二产品复用再抽到 `quota`；不得把 `quota.Period` 硬改成日/24h 混用。

### 4.4 MCP 观测与归因

#### 4.4.1 MCP Observer 端口与工具调用观测

- `platform/mcpx` 只定义端口与注册包装，不 import analytics/业务域：

```go
type ToolCall struct {
    Tool            string
    Outcome         string // ok | error | timeout | scope_denied | ...
    Duration        time.Duration
    PrincipalSource string
    UserID          string
    WorkspaceID     string
    RequestID       string
    ErrorCode       string
}

type Observer interface {
    ToolCalled(ctx context.Context, call ToolCall)
}
```

- 注册包装器（命名以 ADR 为准，如 `mcpx.Instrument` / `AddToolObserved`）从请求上下文提取主体/request_id（不得读入工具参数或结果正文），在调用结束时产生 `ToolCall`；无 Observer 时零开销可运行。
- 在 `platform/mcpx` 迁移注册：`content/adapters/mcp`、`platform/devx/tools.go`、`example/internal/video/adapters/mcp` 的 `mcp.AddTool` 调用；未注册包装的工具在测试中可被检测到。
- `app` 组合层实现 `Observer` 适配器：把 `ToolCall` 写入 `analytics` 事件（新 event type，低基数、白名单字段），**另可**写结构化日志用于排障；两者是不同通道，日志不承担漏斗口径，analytics 事件不写参数正文。测试断言事件 payload 不含参数/结果样例。

#### 4.4.2 first-touch 归因

- `platform/attribution`（零业务依赖）：解析 `utm_source/medium/campaign/term/content`、`gclid`、Referer（只保留 hostname/origin），校验长度/字符，构造 `FirstTouch`；提供 cookie 名/读取/写入 helper（`HttpOnly`、`SameSite=Lax`、`Secure` 随 HTTPS/SecureCookie 配置、TTL 可配，首见时间 `first_seen_at` 随 cookie 保存）。
- `app`/`webx` 文档响应中间件：首次落地（无 first-touch cookie）写入 cookie；显式支持 `utm_source=chatgpt.com` 且无 Referer 的场景；已存在 cookie 不覆盖。
  - 缓存安全：带 `Set-Cookie` 的文档响应不得被共享缓存复用——明确使用 `Cache-Control: private`（或依赖 cookie 的 Vary/Cache Key 策略）并测试“缓存命中响应不会把一个用户的 first-touch cookie 发给另一个用户”；不把 query 原文或 IP 写入 cookie。
  - OAuth 跳转：cookie 必须能穿过 OAuth state/回调重定向（SameSite=Lax、路径/域名配置正确），有集成测试。
- `analytics` 域增加 first-touch 持久化（下一框架迁移，`user_attribution`，`user_id` 唯一，字段：source/medium/campaign/landing_path/referrer_host/first_seen_at；`INSERT ... ON CONFLICT (user_id) DO NOTHING`），提供 `RecordFirstTouch` / `GetFirstTouch` / 汇总查询；不覆盖后续访问；既有用户不追溯回填。
- 注册/登录联动（app 用 `ChainHooks` 组合，不覆盖 provisioning）：
  - `AfterRegister`（password、验证码 JIT、OAuth JIT）：从 request context/cookie 读取 first-touch 做幂等 upsert；无归因/admin create 跳过；**写入失败只记日志/指标并返回 nil**，不得把错误返回给 `ChainHooks`（避免污染 `ProvisioningPending` 或把注册判失败），原 first-touch cookie 保留供重试。
  - `AfterLogin`：归因已存在则 no-op；归因缺失且请求携带首次 cookie 且可证明该 cookie 早于/等于用户创建时间（如 `first_seen_at <= user.created_at`，必要时由 app 提供用户创建时间）时幂等补写——覆盖“注册时写库失败后同浏览器下次登录”的收敛；无法证明属于注册前触点的既有用户不补写/不追溯覆盖。写入失败同样只记日志、不阻断登录。
  - 测试：四种注册路径都落库；重复触发幂等；无归因/admin 不写；后续 UTM 不覆盖首次来源；**注册写入失败（fake 存储错误）→ 同浏览器 `AfterLogin` 补写成功且只一条**；既有用户不追溯；cookie 标志/缓存/OAuth 路径。
- 漏斗查询：第一版在 example/app 组合层做只读 admin 查询（或小卡片），跨表读 `user_attribution`、`user`/`personal_access_token`、MCP 工具事件、`order`/`payment_event`；不在业务域之间新增横向 import。

### 4.5 GEO 可观测与内容

- `platform/metrics`：保留 `BotAI` 兼容；新增白名单 crawler 维度（`oai_search`, `chatgpt_user`, `gptbot`, `perplexity_search`, `perplexity_user`, `claude_search`, `claude_user`, `claudebot`, `bingbot`, `googlebot` 等）与新的计数器/可选字段；禁止原始 UA、原始路径、query 作为无界标签。
- `RobotsOptions`：保持现有 `Disallow`/`Extra`，文档明确 Cloudflare Bot Preference Sync/WAF 的误杀排查；如需每站 AI 训练策略，用模板/site 配置生成 `Extra` 行，不在核心硬编码额外 UA 规则。
- 构建期：`AuditRoutesDeps` 增加可配置动态 `PageChecks`：
  ```go
  type PageCheck struct {
      Pattern    string // 路由模式
      MinBodyChars int
      Level      string // warn | fail
      // 动态事实从 loader props / 公共目录派生；不再写死静态 RequiredTexts
      RequiredTexts func(props json.RawMessage) []string
  }
  ```
  - 只检查渲染后的**可见正文根节点**：排除 `<head>`、`<script>`/`<style>`/`<noscript>`、JSON-LD 与 `__PLOYKIT_PROPS__` 数据脚本；`props` 中存在但未渲染到可见 DOM 的文本必须判为缺失（props-only 测试）。
  - 新增 issue kind（如 `thin_body` / `missing_required_text`）；example 定价页从 loader/catalog 派生价格/币种/套餐名；site 模板检查集合/关键页；不要全局硬编码 800；warn/fail 分级可配。
- 公网检查：新增 `tools/check-ai-crawl.mjs`（或 `ploykit site check-crawl`，最终定名）对配置 URL 依次用 `OAI-SearchBot`、`ChatGPT-User`、`PerplexityBot`、`bingbot` 请求，跟随重定向，断言最终 200 + 原始 HTML 正文/事实约束；文档写明 Cloudflare 安全事件是最终裁判。
- 内容模板：`templates/site` 增加替代页/对比页 starter（可继续复用 `Entry.Data`，不新增数据库字段）；`faqs` / `key_facts` / `last_verified` 约定并在 `@ploykit/ui` content 模板中渲染 FAQ + 自动产出 `FAQPage` JSON-LD；`/llms.txt` 作为模板生成器可选产物（从 `site.yaml` 生成，模板版本按发布规则 bump）。

---

## 5. 实施任务

### Phase 0 — 决策、ADR 与基线护栏

- [x] **Task 0.1 写 ADR（下一空闲编号，预计 0020+）**
  - ADR A：公开套餐目录 + 订单 `OrderPurpose` 状态模型 + 一次性购买/credit wallet 状态机与事务契约（含 D1–D4、lot/ledger 事实源、FEFO/Release/Refund/过期策略、渠道范围、存量订单 purpose 回填规则）。
  - ADR B：first-touch 归因 + MCP `Observer` 端口/任务协议（含 D5–D7、`AfterRegister`/`AfterLogin` 收敛与错误隔离、cookie Secure/缓存/OAuth、`ToolError` 可重试分类）。
  - 更新 `docs/ROADMAP.md`：把已触发的 `QuotaPort remaining` 与 `Declarative one_time purchase → quota grant` 标为执行中/移出 trigger 表（按仓库格式）。
  - 验收：`python tools/check_docs_language.py` 绿；新增 ADR 进入 `docs/adr/` 编号序列。
- [x] **Task 0.2 先固化“同源事实”预期一致性测试与基线**
  - 新增**预期一致性**回归测试：同一夹具/DB 种子下断言 example 定价页、`GET /api/billing/plans`、MCP 报价、Checkout 计算在币种/价格/limits 上**应当相等**（当前因硬编码红灯，Task 1/2 修绿）；不要写“断言当前不一致”的测试（修完反而会坏）。
  - 记录当前全量门禁基线（`go test -short ./...`、DB 车道、`npm test --workspaces`、example、`internal/arch`）。

### Phase 1 — PublicPlanCatalog 与定价页同源（P0）

- [x] **Task 1.1 `billing` 只读套餐目录投影**
  - 在 `billing/app` 新增 `PublicPlan` / `PublicPlanCatalog`（或 `CatalogService`），从 `plan` 表派生 `Monthly/Yearly/OneTime`（`PlanPriceCents` 同源）、`Limits`、`TrialDays`、`SellableIntervals`、`Features`（产品注入的 copy 映射，启动/first use 校验 code 存在、特性引用的 limit key 存在）。
  - `ListPlanViews` 保持旧字段兼容并补充派生价格/币种/特性字段；同步 `docs/openapi.yaml`、`tools/check_api.py`、`packages/client` 类型；公开目录/DTO 明确区分订阅套餐与一次性 offer，BillingPage/admin 切换套餐下拉按 `SellableIntervals` 过滤。
  - 单元测试：币种/价格/limits 派生；未定价 interval 返回 -1 或明确 unsupported；未知 code/copy 校验失败；one_time offer 不进入订阅切换候选；soft/hard 无关。
- [x] **Task 1.2 example 定价页改 loader/SSR，删除硬编码 `¥99`**
  - 在 example 注册 `/pricing` loader（运行期 SSR + renderx 缓存；若走静态预渲染需明确 DB 依赖与 fallback），组件从 loader props 渲染套餐名/价格/币种/额度/特性/退款说明；**保留 `hydrate: 'load'`（或默认水合）以确保 GA4 仍采集定价页交互/跳出**，不要改成 `hydrate:'none'`。
  - 修复 example 种子币种/价格：`BILLING_CURRENCY` 默认值、`SeedPlans` 的 `Currency`/`Limits` 与定价页同源（不再出现 CNY/USD 分裂）；校验 `price_*_cents` 的 minor unit。
  - 回归测试：原始 HTML（无 JS）含所有套餐事实；`GET /api/billing/plans` 与 HTML 同值；Checkout `planAmountCents` 与 HTML 同值；水合配置测试/构建断言仍保留 GA4；未配置 DB 时构建/启动行为符合 ADR 降级策略（不得静默空价格）。
- [x] **Task 1.3 管理员改价触发失效 + IndexNow**
  - `BillingAdminService.AdminUpdatePlan` 增加可注入的**事务提交后**回调/hook（不 import renderx；事务失败不得触发）；app 组合层把回调接到 example 的 `RenderControl.Invalidate("/pricing", ...)` 与 IndexNow 推送（复用 `renderx.IndexNow`；无 `INDEXNOW_KEY` 时静默降级）。
  - 回调为 best-effort 观测式：失效/推送失败记日志/指标，不回滚改价事务、不向管理员返回失败；测试断言失败不阻断改价。
  - `renderx.Invalidate` 只覆盖进程内/本地缓存；文档写明多实例 TTL 收敛窗口（可配置），测试覆盖 TTL 到期后新价格可见与 ETag 变化；不在首版引入跨实例广播硬依赖。
  - 验收：HTTP 改价后，下一次 `/pricing`（同实例立即可见 / 多实例在 TTL 窗口内）返回新价格；旧 ETag 失效；IndexNow 调用可测（fake client/记录 URL）。
  - 依赖：Task 1.1、1.2。

### Phase 2 — 一次性购买（credit pack）独立权益协议（P0）

- [x] **Task 2.1 `OrderPurpose` 建模 + 存量回填 + one_time 不误改套餐（首个可合并切片）**
  - `billing/domain`/repo 增加持久化 `OrderPurpose`（`subscription` / `credit_pack` / `metered_overage`），框架迁移新增列 + 回填（规则见 §4.2.1，含可审计失败清单与 `.down.sql`）；所有 `CreateCheckout`/`InsertOverageOrder`/手工补单创建点显式写入 purpose，未知/空值拒绝创建。
  - 重构 `handlePaid` / `handleRefund` / `MarkOrderPaid` 按 purpose 分派（见 §4.2.1 矩阵）：`subscription` 保持现有 `ChangeWorkspacePlan`/订阅到期/退款降级；`credit_pack` 不改套餐/不写订阅字段（wallet 未接线前销售入口保持不可售/显式拒绝，防止 paid 后丢权益）；`metered_overage` 只标记状态/事件；`subscriptionExpiry` 忽略非 `subscription`。
  - 不做 hooks/wallet；先补齐 purpose 分支与现有语义回归。示例侧接真实读取路径（admin/订单 API 返回 purpose、BillingPage 不把 one_time offer 当订阅切换项；OpenAPI/`packages/client` 同步）。
  - 测试：迁移回填分类（含拒绝空/未知）、credit_pack 不改套餐/不写 subscription_ref、metered_overage 核销无套餐/积分变更、订阅路径不回退、手工 monthly/yearly 仍不自动升级、过期逻辑忽略 one_time。
- [x] **Task 2.2 事务化订单履约 + credit wallet + example credit pack 真实接线（一个可合并交付单元，内部可拆 commits）**
  - **硬门禁：** 按 wiring discipline，本单元必须同时包含框架能力与 example 真实消费链路才允许合并；禁止先合没有消费者的事务 hook/wallet 中间态（可拆 2.2a/2.2b/2.2c commits 供 review，但 PR/合并单元完整交付）。
  - **2.2a `quota` wallet 状态机与组合准入（§4.2.3）**：新增迁移 lot/entry/约束/幂等索引；`CreditGrantTx`/`CreditSpendTx`（FEFO）/`CreditReleaseTx`（失败/取消返还原 lot）/`CreditRefundTx`（未消费回收、已消费策略显式）/过期/`CreditBalance`/对账函数；组合准入 `ConsumeWithWalletTx`（单一幂等键、plan+wallet 单事务、显式 `WalletPolicy`、soft 模式不吞 wallet、`OnExhausted` post-commit）。
    - 测试：并发扣除不超卖、幂等重放、部分消费/退款、失败释放回原 lot、跨月持久、过期、lot/ledger 对账、组合准入 plan 不足但 wallet 足够不触发 exhausted、两者不足才触发、soft/hard、单键重放不双扣。
  - **2.2b `billing` 事务化履约（§4.2.2）**：
    - `billing/app/hooks.go` 增加 `OnOrderPaidTx`、`OnOrderRefundedTx`（完整 `domain.Order`），更新 `docs/api-index.md` 英文 hook 表（含 error/rollback 语义）。
    - repo 补齐事务化方法（如 `PayOrderTx` / `RefundOrderTx` 带 callback 或等价事务对象），将 **order 状态 CAS + purpose 履约 + `payment_event` processed 标记** 收敛进同一事务；失败后独立事务 `MarkEventError` 保留同 `channel_event_id` 可重试；已 paid 订单的重复事件只标 processed 不再履约；迟到复活、manual `MarkOrderPaid` 同路径；未注册 hook 的 credit_pack 报显式错误。
    - 测试（含故障注入）：同 `channel_event_id` 首次钱包写失败→事务回滚无部分状态→同事件重试成功且只发放一次；重复/不同 event id、迟到支付复活、管理员补单、重复退款、并发退款/发货幂等。
  - **2.2c example credit pack 真实消费与接线**：
    - 产品侧声明式 `code -> {quota_key, amount, offer copy}` 映射并在启动时与 `plan` offer 行/limits 校验；example 增加一次性 offer 种子（如 `pack_450`，带 `price_one_time_cents`）并在 `PublicPlanCatalog`/定价页展示（Task 1.2 同源，PublicPlan 区分一次性 offer）。
    - app 组合层用 `OnOrderPaidTx`/`OnOrderRefundedTx` 连接 billing 与 quota wallet（billing/quota 互不 import）；Stripe + sim + manual 路径；产品带钱包消费的真实入口（扣费/任务提交经组合准入或 wallet 扣减；可在 example 的 video 或专用示例任务中消费）必须在一个交付单元内落地并有集成测试，确保钱包不是“只发不用”。
    - 验收：sim 渠道下单 → paid → wallet 增加 → 消费 → 任务失败释放 → 退款回收（不改订阅套餐）；重复事件/管理员补单/退款幂等；HTML/API/MCP/Checkout 价格一致；`order.purpose` 正确分派。
  - 依赖：Task 2.1、1.1；Task 2.2 是 2.1 之后的整体切片。

### Phase 3 — Agent 可理解的额度、任务协议与 MCP 观测（P1）

- [x] **Task 3.1 `quota.Status` available 投影（不改旧 `Exceeded()`）+ video 接入**
  - 扩展 `quota.Status`（`Available`, `Unlimited`, `Mode`, `OverLimit`, `Exhausted`, `ResetsAt`，语义见 §4.3）；**`Exceeded()` 保持旧语义**（`Limit >= 0 && Used >= Limit+Granted`，不把 `Reserved` 加进旧方法，避免破坏现有固定测试）；提供 `Remaining`/`Available` 查询投影；更新 quota HTTP usage API 与 `packages/client` 类型。
  - `example/internal/video/app/ports.go` 的 `QuotaPort` 增加 `Remaining`，`video_validate` 返回真实剩余额度（替换 `quota: unknown`）；对应 ROADMAP line 66 的触发项。
  - 测试：硬限额、无限额度、soft 超限、reserved 扣减 Available、赠送 grant、跨周期重置时间、`Exceeded()` 旧测试逐条保持绿；现有配额/视频测试不回归。
- [x] **Task 3.2 MCP 工具调用观测（Observer 端口）**
  - `platform/mcpx` 增加 `Observer` 端口与统一工具注册包装/拦截（记录 tool_name、outcome、duration_ms、principal source/user_id/workspace_id、request_id、error code；**绝不记录 args/result 正文**）；平台层不 import analytics；迁移 content/devx/video 的注册调用。
  - `app` 组合层实现 Observer 适配器写入 analytics 事件（新 event type）；结构化日志另走 logger 用于排障，不与漏斗事件混用；工具名/outcome 是有限集合，不把参数塞入标签。
  - 测试：成功/失败/超时/scope 拒绝四类调用产生正确记录；断言事件 payload 与日志不含敏感参数样例；未包装注册可在测试中检出。
- [x] **Task 3.3 统一 TaskView / `mcpx.ToolError` 映射 / 长任务协议**
  - 已完成 `mcpx.TaskView` / `ToolError` / transport 契约测试与 `video_get_render` 投影（stage 由 render 状态派生、current/total 复用 frames 计数；未新增 stage 列）。
  - 新增 `mcpx.TaskView`（字段见 §4.3）；按 §4.3 定义独立 `mcpx.ToolError` 与 `ToolErrorFrom(err)` 适配器（不假设 `webx.Error` 有 Details/Retryable）：429/503 → `retryable=true` + `retry_after_seconds`（取 `webx.Error.RetryAfter`）；quota exhausted/billing required → `retryable=false` + `next_action`（购买积分包/升级套餐）；其他错误稳定 code/message，无内部堆栈。
  - 升级 example video `video_get_render` 返回 `TaskView` 字段（保留旧字段兼容窗口）：`stage/current/total/poll_after_seconds/retryable/result_reuse`；worker 处理阶段写入 progress/stage。
  - 测试：前端/Agent 轮询拿到进度与退避；真实 MCP 传输层契约测试（SDK 序列化后的 tool result/error）验证 `retryable`/`retry_after_seconds`；429/503 可重试、配额耗尽不可重试且带下一步；已成功结果按幂等键复用提示。
- [x] **Task 3.4a 账户/报价 MCP 工具**
  - 新增只读 MCP 工具（如 `get_account` / `billing_plans`，具体名以 ADR 为准）：返回 `PublicPlanCatalog`（含一次性 offer/可售 interval）、当前 workspace plan、quota `Available`/`Limits`/`Mode`/`ResetsAt` 与 wallet `CreditBalance`（如已接线）、可用 credit packs；PAT scope 校验；无参数或仅 workspace_id。
  - 测试：报价/余额与 HTTP/DB 同源；无 scope PAT 被拒；未登录/错误 workspace 不泄露其他租户数据。
- [x] **Task 3.4b 准入顺序 + DB 并发租约（example video 真实接线）**
  - example video 提交流程改为“解析 → 预检（Available + wallet 余额/预估成本）→ 单一幂等键组合准入（plan+wallet 单事务，见 §4.3）→ DB 并发租约 → 建任务/Worker 同事务或可恢复补偿 → 提交后投递”；移除“先写草稿后扣费”的路径；任何失败释放预留/返还原 lot/清理租约与孤儿。
  - 并发租约实现为 DB 记录/租约（租约 ID、workspace、kind、expires_at、唯一约束、到期回收 worker），覆盖多实例；不依赖进程内 semaphore；明确任务失败/取消/worker 崩溃的回收。
  - 测试：免费/付费限额差异（可配置 fixture）、并发竞争不超卖、幂等重试不重复扣、月度不足但钱包可扣时成功且不报 exhausted、失败/崩溃/取消返还与清理。
  - 依赖：Task 3.1、2.2。
- [x] **Task 3.4c 24h 滑动预算（先 example，后评估抽取）**
  - 在 example video/agent 路径落地 24h 滚动窗口（小时桶或事件表 + 事务检查/扣减，明确时区与边界）；配置化免费/付费预算；与月度 quota/wallet 组合准入一致处理失败返还。
  - 测试：窗口边界/时区、跨实例并发竞争不超卖、失败返还不占预算、跨天滚动释放。
  - 记录提升为框架通用 `quota` 原语的触发条件（第二消费者/规则成熟前不抽象）；不得把 `quota.Period` 硬改成 24h。
  - 依赖：Task 3.4b。

### Phase 4 — 首次触点归因与收入漏斗（P1）

- [x] **Task 4.1 `platform/attribution` 解析与首次 cookie 中间件**
  - 新增零业务依赖的 `platform/attribution`：解析 UTM/referrer（只保留 hostname/origin）、长度/字符白名单、`FirstTouch` 结构（含 `first_seen_at`）、cookie 读写与 `Capture` 中间件；`utm_source=chatgpt.com` + 无 Referer 明确支持；cookie `HttpOnly`、`SameSite=Lax`、`Secure` 随 HTTPS/SecureCookie 配置、TTL 可配。
  - 文档响应路径与 SPA 首次导航均能捕获（SSR 文档中间件 + 可选客户端 helper 兜底）；first-touch 一旦写入不覆盖；不存完整 URL query 之外敏感值；query 中的原始 UTM 只保留白名单字段。
  - 缓存安全：带 `Set-Cookie` 的文档响应标记 `Cache-Control: private`（或等价 per-cookie cache 策略）并测试共享缓存不会串 cookie；不要对 public/CDN 可缓存 HTML 无条件下发用户 cookie。
  - OAuth 流程：测试 first-touch cookie 能随 OAuth 重定向/state 流程保留并在回调注册时读取。
  - 单测：有/无 Referer、UTM 编码、恶意输入拒绝、已有 cookie 不覆盖、过期、Secure/缓存头、OAuth 路径。
- [x] **Task 4.2 first-touch 持久化与注册/登录收敛**
  - `analytics` 域新迁移（`user_attribution`，user_id 唯一；字段如 §4.4），实现幂等 `RecordFirstTouch`/`GetFirstTouch`；可选追加 analytics event。
  - app 组合层用 `ChainHooks` 把 attribution 接入 `IdentityHooks.AfterRegister`（不覆盖 provisioning 等现有 hook）：从 request context/cookie 读取首次触点 upsert；覆盖 password、验证码 JIT、OAuth JIT（首个落地 cookie 穿过 OAuth 流程）；admin create/无触点跳过；登录重放不重复写。**写入失败只记日志/指标并返回 nil，不污染 `ProvisioningPending`、不阻断注册**，保留 cookie 供重试。
  - 同时在 `IdentityHooks.AfterLogin` 做幂等补写：仅当归因缺失 + 请求仍携带首次 cookie + 可证明该 cookie 属于注册前触点（`first_seen_at <= user.created_at`，必要时由 app 提供用户创建时间）时写入；覆盖“注册写入失败→同浏览器下次登录补写”；既有用户（无注册前触点证据）不追溯/不覆盖；失败不阻断登录。
  - 测试：四种注册路径都落库；重复触发幂等；无归因/admin 不写入；后续 UTM 不覆盖首次来源；注册写入失败后同浏览器登录补写成功且仅一条；既有用户不追溯；`AfterRegister` 失败不产生重复记录/不污染 provisioning。
- [x] **Task 4.3 漏斗查询/管理端可见性**
  - 在 example/app 组合层新增只读查询（如 `GET /api/admin/acquisition?days=30`，先产品侧；不横向 import 业务域）：按 first-touch source/medium 展示注册数、已创建 PAT 用户数、MCP 活跃用户数、付费用户数、收入。
  - PAT 创建、订单 user_id、MCP Observer analytics 事件、首次任务成功事件打通；MCP 观测量不含参数正文。
  - 测试：SQL/集成测试覆盖 ChatGPT 来源用户链路（注册→PAT→MCP→付费，含归因失败补写场景）；现有 admin/analytics 页面不回归。
  - 依赖：Task 3.2、4.1、4.2。

### Phase 5 — GEO 可观测性与答案内容（P1/P2）

- [x] **Task 5.1 AI crawler 细分指标**
  - `platform/metrics` 保留 `BotAI` 兼容，增加白名单 crawler 维度/独立计数器（oai_search/chatgpt_user/gptbot/perplexity_search/perplexity_user/claude_search/claude_user/claudebot/bingbot/googlebot 等，具体集合以测试固定）。
  - 测试：UA 分类、未知 UA 不产生无界标签、`bot=ai` 旧系列仍可见；widget/仪表可查询。
- [x] **Task 5.2 构建期按路由动态事实审计**
  - `audit_routes.go` 增加动态 `PageChecks` 配置（`RequiredTexts func(props json.RawMessage) []string` / `Expected`，见 §4.5）与 `thin_body` / `missing_required_text` issue kinds；`AuditRoutesDeps` 传入；`--strict-seo` 的策略（哪些 fail/warn）写入文档与测试。
  - 可见正文提取只统计渲染后的可见根节点（排除 head、script/style/noscript、JSON-LD、`__PLOYKIT_PROPS__`）；测试必须包含“事实仅在 props/JSON-LD 而未渲染到可见 DOM → 判缺失”的 props-only 用例。
  - example 定价页从 loader/catalog props 动态派生套餐名、币种、价格；site 模板可按站点路由配置检查核心事实；不设置全局字符阈值。
- [x] **Task 5.3 公网 `check-ai-crawl` 工具与文档**
  - 新增 `tools/check-ai-crawl.mjs`（或 `ploykit` 子命令）：按 UA 请求配置的 URL 列表，跟随重定向，报告最终状态码、原始 HTML 长度与必须片段；输出机器可读 JSON 与人类摘要。
  - 模板/README 增加 Cloudflare Bot Preference Sync/WAF 误杀排查步骤；框架工具不声称能替代 Cloudflare Security Events。
  - 测试：mock HTTP server 覆盖 200/301/403/空壳 HTML/缺少事实文本；CLI 退出码。
- [x] **Task 5.4 内容 starter、FAQ/facts 与 `/llms.txt`（P2）**
  - `templates/site` 增加替代页/对比页内容示例（沿用 `Entry.Data`）；内容 UI 支持 `faqs`/`key_facts`/`last_verified` 的渲染与 `FAQPage` JSON-LD，不伪造评价/用户数。
  - `cmd/ploykit/sitegen` 生成可选 `web/public/llms.txt`（从 `site.yaml` 站名/域名/集合/页面清单），更新 `AnswersFiles`/manifest/upgrade 测试、模板快照与版本（按发布规则 bump template patch）。
  - 测试：UI 渲染/JSON-LD 解析测试；sitegen render/newsite/upgrade 测试；模板漂移测试。

### Phase 6 — 接线、文档、全量回归与发布

- [x] **Task 6.1 example 全量接线与文档**
  - 更新 `example/cmd/app`、`example/cmd/render`、example web routes/pages/billing 设置页展示；所有新能力按“wiring discipline”至少在 example 有一条真实路径。
  - 更新 `docs/api-index.md`（新 hooks）、`docs/openapi.yaml`、`docs/platform-api-index.md`、`docs/agent-native.md`、`docs/visitor-analytics.md`（归因边界）、`docs/architecture.md`（如需）、`docs/ROADMAP.md`（移出触发项/记录吸收条件）；新增 ADR。
  - 若新增框架迁移，确保 001–999 内且不修改/删除产品 `x_` 列契约。
- [x] **Task 6.2 回归门禁**
  - 已验证；`platform/capx` 的 5 个 Chrome 集成测试因本机未配置 `CAPX_TEST_CHROME` 无法启动浏览器，其余包/门禁全绿。
  - `go build ./...`、`go vet ./...`
  - `CAPX_TEST_CHROME=... go test -p 2 -short ./...`
  - DB 车道（`TEST_DATABASE_URL`）：`billing`、`quota`、`identity`、`analytics`、`app`、`example` 相关包
  - `npm test --workspaces --if-present`（含新客户端类型/UI 测试）
  - `example` 模块 `go test ./...` 与 fidelity
  - `go test ./internal/arch`、`python tools/check_api.py`、`python tools/check_docs_language.py`
  - 真实生成站点/构建/快照漂移测试（若改模板）
- [x] **Task 6.3 发布（需用户确认）**
  - 按仓库流程更新 `versions.json`/`package-lock.json`/`CHANGELOG.md`（并发/重发规则按现有 release 流程），commit + tag + push，跟踪 Release workflow 的 `publish` + `published-site`。
  - 已发布 v0.41.0（commit 77895c8，tag v0.41.0）：publish job 成功（@ploykit/client 0.7.12、@ploykit/ui 2.15.0；其余包跳过），published-site job 成功（真实 npm/Go registry 非本地生成站点 + Docker/Postgres/Caddy 栈 smoke）；另在 101.35.49.253 实机验证真实栈 smoke（HTTP/2、登录、上传、内容发布、ETag/verification meta）通过并清理测试资源。
  - 补发 v0.41.1（commit 16a9a23，tag v0.41.1，Go-only）：修复模板 0.1.4 snapshot 行尾归一与 credit wallet 时间戳 UTC 归一，master verify 与 Release publish + published-site 均成功（npm 包版本未变，全部跳过）。

---

## 6. 风险、未知项与回滚

| 风险/未知 | 处理 |
|---|---|
| 一次性积分跨月策略未定 | ADR 先拍板：默认永久钱包；若选择当月有效，在 catalog/API 显示过期规则，不能把月度 `quota_grant` 当永久余额 |
| 订单用途回填误判 | ADR 先核对存量数据分布；迁移按来源回填 `OrderPurpose`，无匹配/未知值使迁移失败并输出清单，不静默默认成 subscription；one_time 同时含 overage 与 credit_pack，不能按 interval 猜 |
| 退款/失败释放时积分已消费或原 lot 过期 | 明确默认策略（未消费回收、已消费不追回并返回明细；或 `ClawbackConsumed` 负向 adjustment，不静默负余额）；Release 回原 lot，过期 lot 按 ADR 固定记账，不复活；必须有测试与运营文案 |
| 旧 `Exceeded()` 语义兼容 | 保持现有 `Limit>=0 && Used>=Limit+Granted` 不变，不把 Reserved 塞进旧方法；新增 `Available/Unlimited/Mode/OverLimit/Exhausted` 与 `Remaining` 投影，现有 quota 固定测试全部保留 |
| 订单事务/hook 半提交 | order CAS + 履约 + event processed 同一事务；失败独立事务 MarkEventError；故障注入覆盖“同 event id 首次失败→重试只发一次”；无 hook 的 credit_pack 报错不静默 paid |
| PayPal/Waffo 不支持 one_time | 首版只承诺 Stripe/sim/manual；catalog 标注不可售渠道；不要在 UI 暴露会下 400 的支付按钮 |
| 定价页 loader 与构建期 DB / 水合 | 明确 `cmd/render` 数据库依赖和 fallback；CI fresh-site/published-site 必须覆盖（不能构建出空价格页）；保留 `hydrate:'load'` 以保 GA4 |
| 改价失效多实例 | `renderx.Invalidate` 仅本地/进程内；after-update 回调必须 post-commit、best-effort，失败不回滚改价；文档/TTL 收敛测试覆盖跨实例 |
| 归因 cookie 隐私/伪造/缓存泄露 | 只存最小字段、白名单校验、Secure/SameSite/Lax；带 Set-Cookie 文档响应不可被共享缓存复用（Cache-Control private 或等价策略）；不对内展示原始 IP |
| `AfterRegister`/`AfterLogin` 重放与污染 | `AfterRegister` 写入失败返回 nil（不污染 ProvisioningPending），保留 cookie；`AfterLogin` 仅在归因缺失且可证明 cookie 早于注册时补写；唯一约束 + ON CONFLICT DO NOTHING；既有用户不追溯 |
| MCP 观测放大事件量 / 越层依赖 | `mcpx.Observer` 端口由 app 适配 analytics；只记工具名/耗时/结果/主体，不记参数正文；排障日志与漏斗事件分离；指标标签白名单 |
| MCP 错误模型缺失 | `webx.Error` 无通用 Details/Retryable；用独立 `mcpx.ToolError` + adapter，429/503 可重试带 retry_after，quota exhausted 不可重试带 next_action；真实传输层测试 |
| GEO 动态事实审计误判/props 假阳性 | `PageChecks.RequiredTexts` 由 loader/catalog props 动态派生；只查可见正文根，排除 head/script/JSON-LD/`__PLOYKIT_PROPS__`；props-only 用例必须判缺失；warn/fail 分级 |
| 多实例并发准入 / 组合扣费 | DB 租约 + 单事务组合准入（plan+wallet）+ 固定锁顺序；崩溃租约到期回收；只有两者都不足才 exhausted，`OnExhausted` post-commit；压测并发与 soft 模式 |
| `SaaSRuntime` 冻结 | 新 accessor 必须补 ADR note；优先用产品注入/窄接口而不是把完整 service 暴露给 Features |
| 指标维度基数 | crawler 只保留白名单枚举，未知 UA 折叠为 `other`；不存 UA/path 原始值 |

**回滚策略：**
- 各 Phase 独立开关/兼容字段：`PublicPlanCatalog` 先 additive 新字段/新端点；`OnOrderPaidTx` 仅注册后生效；新迁移可回滚（每个 migration 提供 `.down.sql`）；附 feature flag/配置项（例如 example credit_pack 渠道开关）以便单独停用。
- 不改变既有订阅支付/退款语义；`OrderPurpose` 严格按持久化列隔离（不按 Interval 猜测），回滚时只关闭 credit_pack 销售/履约开关，订阅与 metered_overage 路径保持原行为。

---

## 7. 文件影响地图（预期）

| 区域 | 主要文件/包 |
|---|---|
| PlanCatalog / billing | `billing/app/*`（hooks、service、service_adminops、planview、catalog）、`billing/domain`、`billing/adapters/http`、`migrations/0xx_*`、`docs/openapi.yaml`、`packages/client/src/types.ts` |
| 订单用途 / 一次性购买 / credit wallet | `billing/domain`、`billing/app/service.go`、`service_markpaid.go`、`hooks.go`、`billing/adapters/pgrepo`、`quota/*`（credit wallet/组合准入）、新迁移（order.purpose/credit lot+entry）、`example/internal/...`、`example/cmd/app` |
| quota / Agent | `quota/quota.go`、`quota/reservation.go`、`quota/consume*`、`quota/adapters/http`、`example/internal/video/app/ports.go`、`example/internal/video/adapters/mcp/tools.go` |
| MCP 观测 / TaskView / ToolError | `platform/mcpx/*`（Observer 端口、ToolError、TaskView）、app Observer 适配器、`content/adapters/mcp/*`、`platform/devx/tools.go`、`example/internal/video/adapters/mcp/*`、`analytics` event types |
| 归因 | 新 `platform/attribution/*`、`analytics/*`、`identity` hook wiring（AfterRegister/AfterLogin） in `app`/`example`、新迁移、example admin 查询 |
| GEO | `platform/metrics/traffic.go`、`platform/renderx/audit_routes.go`、`platform/renderx/seo.go`（文档/必要时）、`tools/check-ai-crawl.mjs`、`templates/site/*`、`cmd/ploykit/internal/sitegen/*` |
| 文档 | `docs/adr/00xx-*.md`、`docs/api-index.md`、`docs/platform-api-index.md`、`docs/agent-native.md`、`docs/visitor-analytics.md`、`docs/ROADMAP.md`、模板 README |

---

## 8. 最小首切片（如果只做一轮）

按价值/风险排序，建议第一轮只做：

1. **Task 1.1 + 1.2 + 1.3 + 2.1**：定价目录投影 + example 定价页同源（保留 GA4 水合）+ 改价 post-commit 失效 + `OrderPurpose` 建模与回填、one_time 不误改套餐（先堵价格不一致与误改套餐两个真实缺陷；不含 hooks/wallet/销售 credit_pack）。
2. **Task 4.1 + 4.2 + 3.2**：first-touch 采集/持久化 + `AfterRegister` 幂等尝试 + `AfterLogin` 失败补写（错误隔离）+ MCP Observer 端口/app 适配（先让漏斗有数据，再谈报表）。
3. **Task 3.1**：`quota.Available/Exhausted` 投影 + `video` 接入（保留旧 `Exceeded()`；对应 ROADMAP 已触发项）。

第一轮之后的第二波优先做 **Task 2.2 整个可合并交付单元**（订单事务化 + credit wallet + example credit pack 真实消费/接线），再排 Task 3.3/3.4a–c、Task 4.3、GEO 三层工具与内容模板/`llms.txt`；每个可合并单元仍按本计划验收标准与 wiring discipline 完整交付。
