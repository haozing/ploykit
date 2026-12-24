# GEO → Agent → 商业闭环：完整代码与交付审计报告

- **审计日期：** 2026-12-17
- **分支：** `feat/geo-agent-commerce-loop`
- **代码基线：** `HEAD 4e9428c`（`v0.40.0`）之后的当前工作区改动
- **需求基线：** `docs/superpowers/plans/2026-12-17-geo-agent-commerce-loop.md`、ADR 0020、ADR 0021
- **审计方式：** 静态调用链审查、数据库迁移审查、前端与 SSR 审查、契约对照、真实 Go/Node/PostgreSQL/Chrome 验证、公开发布包内容核验
- **最终结论：** **Request Changes，不建议按当前状态合并或发布**

## 1. 执行摘要

本次更新已经把主要骨架搭起来：订单用途持久化、订单状态与权益同事务履约、持久积分钱包、月度额度与钱包组合扣费、MCP Observer 与结构化错误、首次触点归因、AI crawler 指标、动态 GEO 页面检查、内容模板和 `llms.txt` 生成均有真实代码与测试。

但“主路径存在”尚不等于商业闭环可发布。本次共记录 **21 项发现**：

| 级别 | 数量 | 含义 |
|---|---:|---|
| P1 阻断 | 9 | 涉及标准 DB 门禁、资金/额度一致性、核心安全契约、购买主链路或发布可用性 |
| P2 重要 | 9 | 涉及边界条件、恢复能力、前端语义、幂等输入绑定与长期性能 |
| P3 次要 | 3 | 测试设计、格式和文档一致性问题 |

最关键的结论：

1. **标准全量 DB 门禁存在可独立复现失败。** 新增 `057–059` 后，`content.TestMigration056UpDown` 仍只回滚一步，导致测试确定性失败。
2. **任务与视频的失败补偿仍有永久扣费窗口。** 任务创建是两事务；视频先写 `released_at` 再独立返还，首次返还失败不会被恢复。
3. **目录、Checkout、实际发积分没有完全同源。** 管理端可造成展示 900、实际发放 450；Checkout 也绕过了 `sellable_intervals`。
4. **积分包缺少真实购买 UI。** 公开定价页跳转“联系我们”，工作区账单页又过滤一次性商品，用户无法从界面完成计划所述闭环。
5. **归因 cookie 可伪造。** 当前只是 Base64 JSON，登录补写所依赖的 `first_seen_at <= user.created_at` 不构成服务端证明。
6. **video MCP 的未知错误仍可能泄露原始错误文本。** 平台的安全错误封装已存在，但实际适配器保留了原样透传路径。
7. **当前非本地站点生成存在发布断链。** 模板 `0.1.4` 引用了公开 `@ploykit/ui@2.14.0` 中不存在的 `content-extras`。

## 2. 范围与方法

### 2.1 改动范围

- 110 个已跟踪文件发生变化，约 `+4829/-640` 行。
- 未跟踪文件中，本次功能相关内容包括 Go 源码/测试、3 个框架迁移、1 个产品迁移、模板 `0.1.4` 快照与归档、ADR 和工具脚本。
- 工作区另有 753 个 `tovideo` 未跟踪报告产物；它们不属于本计划的需求或生产调用链，未用作本次交付判定证据。
- 生成模板、嵌入副本与历史快照以源文件、漂移测试和生成/升级测试核验；业务源码按真实调用链逐段审查。

### 2.2 审计维度

- 正确性：订单状态机、退款、幂等、FEFO、跨月、失败返还、滑动窗口、租约。
- 安全：PAT scope、workspace/role、防跨租户读取、cookie 完整性、错误脱敏、缓存隐私、SQL 参数化。
- 架构：`platform/*` 零业务依赖、组合层跨域接线、迁移编号、example 真实消费路径。
- 前端：SSR 原始 HTML、水合、套餐过滤、购买入口、FAQ/facts/JSON-LD。
- 性能：钱包历史增长、每请求 SQL 数、同步观测开销。
- 交付：需求覆盖、测试质量、OpenAPI/客户端类型、生成器升级链、发布包一致性。

### 2.3 严重级别

- **P1：** 合并或发布前必须关闭。
- **P2：** 应在公开上线前关闭；如延期，必须有明确负责人、触发条件和回归测试。
- **P3：** 可随下一轮整理，但不应继续积累。

## 3. 已确认的良好实现

1. **订单履约事务边界清晰。** `billing/adapters/pgrepo/order_tx.go:73-153` 将订单行锁、状态 CAS、履约 callback 和 payment event processed 标记放进同一事务；退款对应实现位于同文件 `159-209`。
2. **支付失败重试有故障注入证据。** `TestCreditPackWiring_FailedGrantRollsBackAndRetriesDB` 覆盖首次钱包发放失败、事务回滚、同事件重试且只发一次。
3. **订单用途回填有失败保护。** `migrations/057_order_purpose.up.sql:26-61` 对不可分类记录抛出带样本的错误，并设置非空与枚举约束。
4. **钱包并发与跨月基础扎实。** `quota/credit_wallet.go` 使用工作区+额度键 advisory lock、lot 行锁、操作结果缓存与对账函数；独立 DB 复测中的并发不超卖、同键不双扣、FEFO、跨月均通过。
5. **旧额度谓词保持兼容。** `quota/quota.go:166-208` 保留 `Exceeded()` 原语义，并单独实现 `Available/Unlimited/Mode/OverLimit/Exhausted/ResetsAt`。
6. **MCP 平台边界正确。** `platform/mcpx` 不依赖 analytics；`app/mcp_observer.go:32-64` 在组合层适配，且平台真实传输测试覆盖结构化 `retryable/retry_after_seconds/next_action`。
7. **归因错误隔离和缓存处理到位。** 注册/登录写失败只记录，不污染 provisioning；设置首次 cookie 的文档响应使用 `private, no-store` 和 `Vary: Cookie`。
8. **账户 MCP 的租户检查完整。** `example/internal/accountmcp/tools.go:73-175` 同时检查 PAT、显式 scope、workspace credential scope、membership 与角色矩阵。
9. **GEO 检查具有真实可见 DOM 约束。** `platform/renderx/audit_routes.go:302-435` 排除 head/script/style/noscript/template 和隐藏行内样式，能识别 props-only 假阳性。
10. **生成器可选产物有升级测试。** `llms.txt` 的生成、禁用删除、manifest 记录和本地修改备份均有测试；14 个 crawler 工具 Node 测试全部通过。

## 4. P1 阻断问题

### P1-01：新增迁移后 `TestMigration056UpDown` 确定性失败

**证据**

- `content/migration_test.go:157` 固定调用 `Down(ctx, 1)`，随后 `159-160` 断言内容表不存在。
- 当前最新框架迁移已是 `migrations/059_quota_credit.up.sql`，所以 `Down(1)` 回滚的是 059，而不是 056。
- 独立复现命令：

```bash
TEST_DATABASE_URL='postgres://pk:pk@localhost:5437/pk?sslmode=disable' \
  go test ./content -run '^TestMigration056UpDown$' -count=1 -v
```

结果为 `content/migration_test.go:159-160` 两处 `Should be false` 失败。

**影响**

`make test-db` 不能判绿；计划 Task 6.2 的“DB 车道已验证”与当前代码实际结果不一致。

**建议与回归**

让测试按迁移标识或足够的回滚步数明确回滚到 056 之前，再重新 Up；增加一个防止“测试假定自己永远是最新迁移”的回归。修复后必须执行完整根模块 `make test-db`，不能只跑该单测。

### P1-02：任务扣费与任务落库不是同一事务，崩溃会丢失额度

**证据**

- `example/internal/task/task.go:312-319` 调用 `ConsumeWithWallet`，该方法在 `quota/credit_combined.go:168-189` 内自行提交事务。
- 随后 `example/internal/task/task.go:334-335` 才调用 `insertTask` 开启另一事务。
- 并发重复键路径 `341-349` 依赖 best-effort `release()`；释放失败只记录日志。

**可复现场景**

扣费提交后、任务插入前进程退出：没有任务行可供重试或协调器回收，但月度额度和钱包 lot 已扣。使用相同客户端幂等键重试会生成新的内部 task ID 和新的扣费键，还可能再扣一次。

**建议与回归**

将组合扣费、task 行、task number、事务事件放入同一数据库事务；并发唯一冲突应自然回滚第二次扣费。增加两段故障注入：扣费后模拟崩溃恢复，以及重复键时释放失败后的重试。

### P1-03：视频先标记“已释放”再执行释放，失败后永久失去补偿机会

**证据**

- `example/internal/video/render/store.go:63-75` 在终态 UPDATE 中先写 `released_at`，再返回一次性 release claim。
- `example/internal/video/render/worker.go:322-340` 随后才调用真实 `releaseQuota`。
- 返还错误在 `example/internal/video/render/store.go:101-107` 只记录日志。
- 协调器 `example/internal/video/render/reconciler.go:202-213` 在拿不到 claim 时直接返回；终态行也不再进入 drift 查询。
- 取消路径 `example/internal/video/render/cancel.go:57-81` 具有相同顺序。

**影响**

一次数据库瞬断、context 取消或进程中断即可形成“任务失败、用户看到已结束，但钱包/月度额度永久未返还”。现有测试覆盖重复释放，不覆盖“第一次释放失败后再次恢复”。

**建议与回归**

优先提供事务版组合释放，把终态、quota counter、wallet ledger/op、lease、budget 放在同一事务；或者拆分 `release_claimed_at` 与 `release_completed_at` 并实现可重试 outbox。必须增加 fail-once 后 reconciler 成功补还的 DB 测试。

### P1-04：offer 映射未与 plan limits 对账，展示额度可与实际发放不同

**证据**

- `billing/app/catalog.go:334-350` 只校验 offer purpose、非空 quota key 和正数 amount。
- 实际发放在 `app/wallet_wiring.go:55-63` 使用 `OfferSpec.Amount`。
- 公开页面和 API 的 limits 来自 plan 表；MCP 还在 `example/internal/accountmcp/tools.go:362-366` 单独输出映射里的 `Credits`。
- 管理端更新仅调用当前校验，见 `billing/app/service_adminops.go:243-250`。

**可复现场景**

`pack_450` 的 `plan.limits.tasks_monthly` 被改为 900，而产品映射仍为 450：目录/HTML 显示 900，MCP 同时携带 limits=900 与 credits=450，支付后钱包实际只发 450。

**建议与回归**

对 `credit_pack` 强制校验 `OfferSpec.Amount == plan.Limits[OfferSpec.QuotaKey]`，并确保 key 存在；管理端改 limits 和启动 Validate 共用该规则。增加“改 plan 数量后四表面与钱包发放一致”的测试。

### P1-05：Checkout 不执行目录的可售性约束

**证据**

- `billing/app/service.go:102-105` 仅按 interval 推导 purpose，`120-145` 只检查价格并创建订单。
- `billing/app/order_purpose.go:25-30` 把所有 `one_time` Checkout 都映射为 `credit_pack`。
- `billing/app/catalog.go:228-246` 的 `SellableIntervals` 只用于投影，没有被 `CreateCheckout` 调用。

**影响**

直接调用 API 可以为未映射的一次性 plan 创建 `credit_pack` 订单，支付后在没有履约映射时失败；声明为 one-time offer 的 plan 若同时有月付价格，也可绕过目录按订阅下单。UI 隐藏不能替代服务端授权与业务校验。

**建议与回归**

Checkout 读取同一 Catalog，要求请求 interval 明确可售，并由 offer 映射决定一次性用途；未映射、metered overage、错误 interval 一律在创建订单前拒绝。增加直接 API 绕过 UI 的契约测试。

### P1-06：归因 cookie 无完整性保护，注册前触点证明可伪造

**证据**

- `platform/attribution/cookie.go:82-98` 只是 JSON + Base64URL。
- `DecodeCookie` 在同文件 `103-124` 只验证格式、白名单和时间形状，没有 MAC/签名。
- `platform/attribution/hook.go:108-120` 直接信任 cookie 中的 `FirstSeenAt` 与 `user.created_at` 比较后补写。

**影响**

调用方可自行编码一个合法 cookie，伪造 source 和早于账号创建时间的 `first_seen_at`，给既有用户写入任意首次来源。字段白名单能控制内容形状，不能证明触点由服务端首次采集。

**建议与回归**

使用从服务端认证密钥派生的独立 HMAC key，对版本化 payload 签名并常量时间校验；修改 source 或时间必须使 cookie 失效。增加“伪造合法 JSON/Base64 不得补写”的集成测试。

### P1-07：video MCP 未知错误绕过安全封装，原始错误文本可进入工具结果

**证据**

- `example/internal/video/adapters/mcp/tools.go:1622-1627` 在 `videoToolErrorResult` 返回 nil 时把原始 `err` 交给 SDK。
- `videoToolErrorResult` 在同文件 `1638-1649` 对普通错误明确返回 nil。
- `example/internal/video/adapters/mcp/mcp_protocol_test.go:87-88` 还固定了普通错误继续透传的行为。
- 服务层存在大量原始数据库/存储错误返回，例如 `example/internal/video/app/service.go:1476-1484`、`1628-1635`。

**影响**

SQL、关系名、存储路径和运行时细节可进入 MCP tool result；同时这些错误没有稳定 code、retryable 和 next_action，违反 ADR 0021 的未知错误脱敏契约。

**建议与回归**

参数错误先转换为明确 typed validation error；其余所有非空错误最终必须经过 `mcpx.ToolErrorResult`。通过真实 MCP transport 投入包含伪造 SQL 标识的错误，断言只返回 `E_INTERNAL/internal tool error` 且敏感子串不存在。

### P1-08：模板 0.1.4 的非本地生成站点引用未发布 UI 文件

**证据**

- `versions.json:2-8` 已把 template 升为 `0.1.4`，但仍固定 Go `v0.40.0` 和 `@ploykit/ui ^2.14.0`。
- `templates/site/web/src/templates/index.tsx:8-16` 新增引用 `@ploykit/ui/pages/content/content-extras` 及新的 props helper。
- 对公开包执行 `npm pack @ploykit/ui@2.14.0 --dry-run --json --silent`，文件清单中 `has_content_extras=false`。
- `cmd/ploykit/internal/sitegen/newsite.go:128-148` 的非本地路径直接使用这些已发布版本。

**影响**

当前 CLI 生成的普通站点会在依赖安装/构建时找不到新模块；本地 monorepo 测试通过不能覆盖该发布断链。

**建议与回归**

在同一发布单元中 bump UI 包、锁文件、versions manifest 和必要的 Go module 版本；新增真实非 `--local` new-site → npm install → build 门禁，禁止使用工作区源码替代已发布包。

### P1-09：积分包没有用户可执行的购买入口

**证据**

- `example/web/src/pages/StaticPages.tsx:156-161` 对所有付费项目只渲染 `/about` 的“联系我们”。
- `packages/ui/src/pages/workspace/BillingPage.tsx:158-160` 只保留订阅候选；Checkout 状态与提交逻辑 `27`、`173-183` 也只支持 monthly/yearly。
- example web 中没有另一条一次性积分包 Checkout 页面或按钮。

**影响**

计划 §0.3 和 Task 2.2c 要求的“购买 UI → 支付 → 发放 → 消费”无法由真实用户从界面完成；目前只有后端/API/测试链路。

**建议与回归**

在 BillingPage 增加独立 one-time offer 区，按渠道能力提交 `interval=one_time`；公开定价页应链接到该购买流程。补一条浏览器级 sim/manual 购买、钱包可见、任务消费的端到端测试。

## 5. P2 重要问题

| ID | 问题与证据 | 影响与建议 |
|---|---|---|
| P2-01 | **免费套餐与可售 interval 的前端语义不一致。** `packages/ui/src/pages/workspace/BillingPage.tsx:66-70` 对空 `sellable_intervals` 返回 false；服务端 `billing/app/service_planview.go:31-37` 明确把免费套餐视为订阅候选。UI 还在 `283-297` 允许切换所有周期，`356-360` 不检查当前 interval 是否可售。 | 免费卡会从真实 API 响应中消失；仅月付可售的 plan 仍可发起年付 Checkout。复用服务端候选语义，并按所选 interval 禁用按钮；补空数组 free 与 monthly-only 测试。 |
| P2-02 | **钱包幂等重放没有绑定请求参数。** `quota/credit_wallet.go:400-412`、`484-495` 与 `quota/credit_combined.go:235-247` 只按 workspace+key 取操作结果，不比较 amount、quota key、policy、ref 等。 | 同键不同请求会被当成成功重放，调用方可能把原操作结果误用于新业务。存储规范化请求哈希，参数不同返回 409；覆盖跨 quota key、跨金额、跨 policy。 |
| P2-03 | **过期 lot 会被误算为已消费并产生 clawback 债务。** `quota/credit_wallet.go:830-859` 用 `amount-remaining` 计算 consumed；`ExpireDueCredits` 在 `990-998` 把未消费 remaining 清零。 | 未消费但已到期的 10 积分在 ClawbackConsumed 退款时会被记为 10 债务。应按 ledger 的 spend/release 推导真实消费，排除 expire/refund/adjust；补“过期清理后退款”测试。 |
| P2-04 | **credit pack seed 每次启动覆盖管理员修改。** `example/cmd/app/creditpack_wiring.go:24-34` 每次声明固定价格与数量；`billing/planseed.go:31-35`、`61-75` 对声明字段执行右侧覆盖合并。 | 管理端改价/改额度在重启后被撤回。采用 insert-only 基线或明确字段所有权，并增加“管理员修改→重启→值仍保留”的测试。 |
| P2-05 | **租约续期把当前剩余总时长当作原始 TTL，过期时间持续膨胀。** `example/internal/video/render/release.go:34-48` 使用 `now + (expires_at-created_at)`，而每次更新后该差值增大。 | 初始 2h 的租约第一次续为 3h、下一次可到 5h，违背固定 TTL 注释并延长异常占用。向 worker 注入固定 TTL 或持久化原始 TTL，续期为 `now+TTL`；补连续多次续期测试。 |
| P2-06 | **请求取消时 MCP 观测事件可能丢失。** `platform/mcpx/observer.go:113` 传原请求 ctx；`app/mcp_observer.go:42-48` 同步 Track；`analytics/adapters/pgrepo/pgrepo.go:46-52` 用该 ctx 写库且接口不返回 DB 错误。 | 客户端取消或请求 deadline 后 INSERT 直接失败，取消/超时漏斗缺数据。使用 `context.WithoutCancel` 加短超时，并增加真实 DB 的取消观测测试；同时评估同步写库对工具延迟的影响。 |
| P2-07 | **render submission 幂等键未绑定 project/params。** `example/internal/video/app/service.go:1393-1401` 只按 workspace+submission key 返回旧行；`1530-1537` 查询没有 project 或请求指纹。 | 同键用于另一 project/参数时会返回旧 render，造成错误成功响应。保存并比较请求哈希，不同请求返回 409；任务创建 `example/internal/task/task.go:296-303` 也应采用相同规则。 |
| P2-08 | **ADR 要求的 credit-pack 独立开关未落地。** `example/cmd/app/main.go:224-226` 无条件 seed，`app/full.go:43-56` 的 BillingOptions 无销售/履约开关。 | 无法按 ADR 0020 §6 独立停用销售进行回滚。增加产品配置，至少能在不破坏存量退款的情况下关闭新 Checkout，并测试订阅/超额路径不受影响。 |
| P2-09 | **余额读取随历史 lot 线性膨胀，并被 usage API 放大。** `quota/credit_wallet.go:880-905` 读取全部 lot 后在 Go 过滤；`quota/adapters/http/usage.go:130-138` 对每个额度键重复调用，且每次余额还单独查询 debt。 | 长期钱包的已消费/过期 lot 越多，用量页 SQL 返回与排序越慢。把 remaining/expiry 条件下推到 SQL，提供一次查询多 key 的批量投影，并增加大量历史 lot 的 benchmark/查询计数测试。 |

## 6. P3 次要问题

| ID | 问题 | 建议 |
|---|---|---|
| P3-01 | **跨表面与 GEO 测试仍有替身。** `example/cmd/app/pricing_ssr_test.go:265-266` 用 Catalog 代表 MCP quote，`308-319` 只实际 Checkout pro；`example/internal/pricing/pricing.go:276-306` 的 RequiredTexts 未包含 limit key/value。 | 在同一 fixture 中调用真实 MCP transport 和 credit-pack Checkout；把额度文本纳入可见正文审计，避免 UI 停止渲染 limits 仍通过。 |
| P3-02 | **4 个改动文件被 `gofmt -l` 标出。** `example/internal/video/adapters/mcp/tools.go`、`example/internal/video/app/ports.go`、`example/internal/video/app/service_test.go`、`example/cmd/app/pricing_ssr_test.go`。前三者含对齐问题，后者主要是 CRLF/LF 差异。 | 统一 gofmt 与行尾；将格式化检查加入交付门禁。 |
| P3-03 | **若干注释已描述旧阶段。** `billing/app/order_purpose.go:13-18` 仍说钱包将在 Task 2.2 到来；`example/cmd/app/accountmcp_wiring.go:37-40` 仍说 Wallet 故意为 nil，实际 `55-58` 已接线；`app/feature_provisioning.go:10-12` 未提 attribution。 | 更新注释和过程文档状态，避免下一位维护者依据旧契约修改。 |

## 7. 需求 → 实现 → 测试可追溯矩阵

判定口径：**已实现**需要主路径与关键分支直接证据；**部分**表示主路径存在但边界、异常或交付面未闭合；**缺失**表示计划要求的产品面不存在；**无法验证**表示当前环境不能取证。

| ID | 可判定需求 | 判定 | 实现与测试证据 | 未闭合项 |
|---|---|---|---|---|
| R1 | HTML、套餐 API、MCP quote、Checkout 的名称/价格/币种/额度同源 | 部分 | `TestPricingExpectedConsistencyAcrossHTMLAPIQuoteAndCheckout`；`billing/app/catalog.go:199-246` | P1-04、P1-05、P3-01 |
| R2 | OrderPurpose 隔离订阅、积分包、超额，不误改套餐 | 部分 | `billing/app/service.go:290-355`；`TestCreditPackWiring_EndToEndDB`；迁移 057 | P1-05 |
| R3 | 发放、退款、失败返还幂等且原子，可故障恢复 | 部分 | `billing/adapters/pgrepo/order_tx.go:73-209`；失败发款重试与钱包 DB 测试通过 | P1-02、P1-03、P2-03 |
| R4 | Agent 可读准确 Available/Remaining，旧 Exceeded 不变 | 已实现 | `quota/quota.go:129-240`；`quota/status_projection_test.go`；HTTP projection 测试 | 无阻断缺口 |
| R5 | 任务有进度/退避，MCP 429/503/quota 错误结构化且脱敏 | 部分 | `platform/mcpx/toolerror.go:70-129`；`TestToolErrorResultRealTransport`；video TaskView helper 测试 | P1-07、P2-06 |
| R6 | first-touch 贯穿注册/PAT/MCP/付费，失败可补写且不覆盖 | 部分 | attribution hook/middleware/analytics 测试；`TestOAuthFlow_CookiePreservedAcrossRedirectCallback`；acquisition DB 测试 | P1-06 |
| R7 | `/pricing` 原始 HTML 含当前套餐事实，DB 故障不静默空价 | 已实现 | `TestPricingPageSSRSourceOfTruth`；`TestPricingRuntimeCacheTTLInvalidationAndFallback` | 购买动作缺失另计 R11 |
| R8 | AI crawler 指标、公网检查脚本和按路由可见事实审计可执行 | 已实现 | `platform/metrics/traffic.go`；`platform/renderx/audit_routes.go`；14 个 Node 工具测试 | P3-01 为覆盖增强 |
| R9 | 架构、API、文档、构建和测试门禁通过 | 部分 | arch/API/docs/build/vet、前端与核心 DB 复测通过 | P1-01、P3-02 |
| R10 | 月度+钱包组合准入不误报、不双扣、并发安全 | 部分 | `quota/credit_combined.go:220-387`；`TestCombinedAdmission_*` 与 example 两实例测试通过 | P1-02、P2-02、P2-07 |
| R11 | example 有完整一次性购买 UI、真实消费与独立回滚开关 | 缺失 | 检索 example web 的 one_time/Checkout/ BillingPage；仅发现订阅 UI 与定价展示 | P1-09、P2-08 |
| R12 | 模板 starter/FAQ/facts/llms 与 new-site/upgrade/发布版本一致 | 部分 | UI、sitegen、upgrade、快照测试通过 | P1-08 |

### 覆盖率

- **需求条目取证覆盖率：12/12（100%）。**
- **判定分布：** 已实现 3、部分 8、缺失 1、无法验证 0。
- **证据强度：** 11 条含可执行测试或行为复现，1 条以路由/代码缺失检索和产品面证据判定。
- **附加环境无法验证项：** race、真实第三方渠道和公网 WAF，见第 9 节；它们不替代上述需求判定。

## 8. 实际验证结果

| 验证项 | 结果 | 说明 |
|---|---|---|
| `python tools/check_api.py` | 通过 | spec routes 192，code routes 192 |
| `go build ./...` | 通过 | 根模块 |
| `go vet ./...` | 通过 | 根模块 |
| 根模块 `go test ./...` | 分车道完成 | 首跑其余包通过、capx 5 例因未指定 Chrome 失败；随后用本机 Chrome 单独运行 `go test ./platform/capx` 通过 |
| `go test ./...`（example） | 通过 | 全部 example Go 包 |
| `npm test --workspaces --if-present` | 通过 | UI 104 个文件/1090 个测试、vite 14 个、example web 24 个及其余 workspace 全通过 |
| `npm run build --workspaces --if-present` | 通过 | 包含 TypeScript 声明、UI、Vite 生产构建 |
| `node --test tools/check-ai-crawl.test.mjs` | 通过 | 14/14 |
| `python tools/check_docs_language.py` | 通过 | 34 docs + 94 platform files |
| `git diff --check` | 通过 | 有既有 CRLF 提示，无 whitespace error |
| `gofmt -l`（改动 Go 文件） | 有输出 | 4 个文件，见 P3-02 |
| 根模块全量 DB 首跑 | **失败** | 独立可复现 `content.TestMigration056UpDown`，见 P1-01；capx 环境项已另行补过 |
| example 全量 DB，独立库、`-p 1` | 通过 | 含 cold-boot fidelity、task、video admission/render、acquisition；`EXAMPLE_DB_RC=0` |
| 核心后端 DB，独立库、`-p 1` | 通过 | billing 全部、quota 全部、analytics、app、migrations；`CORE_DB_RC=0` |
| 公开 npm 包内容核验 | **发现阻断** | `@ploykit/ui@2.14.0` 无 `content-extras`，见 P1-08 |
| `go test -race` 核心包 | 无法验证 | Windows CGo 编译阶段 `cgo.exe: exit status 2`，不是竞态断言失败 |

当前环境没有 `make`，因此 `make verify` 按 Makefile 原始命令逐项执行；数据库使用本地 Docker PostgreSQL，并在独立数据库中严格串行复测。并行迁移测试曾造成共享库干扰，这些受污染结果未计入缺陷；最终采用的 example 与核心 DB 结果来自独立数据库。

## 9. 尚需外部环境验证的项目

1. **竞态检测：** 需要可用 C 编译器/CGo 环境后重跑核心包 `-race`。
2. **真实支付渠道：** 本轮执行了单元、sim、manual 和 DB 路径，没有向真实 Stripe/PayPal/Waffo 发起支付或 webhook；需要 staging 凭据与测试账户。
3. **真实公网爬虫/WAF：** crawler 工具使用 mock server 验证，未对具体生产域名执行；需要提供目标 URL 与 Cloudflare Security Events 配合验收。
4. **完整 fresh-site 发布流水线：** 生成器与升级测试已执行，发布包断链已直接核验；修复 P1-08 后仍需跑完整非本地生成站点构建和部署 smoke。

## 10. 建议修复顺序与放行条件

### 第一批：先恢复资金正确性和标准门禁

1. P1-01：修复全量 DB 测试。
2. P1-02、P1-03：统一任务与视频的扣费/终态/返还事务边界。
3. P2-02、P2-03：补幂等请求绑定和过期退款账务边界。

### 第二批：闭合可售目录与真实购买闭环

1. P1-04、P1-05：Catalog、Checkout、AdminUpdatePlan、钱包发放使用同一组规则。
2. P1-09、P2-01、P2-04、P2-08：购买 UI、免费/周期语义、seed 持久性和回滚开关。
3. P2-07：绑定业务幂等键与请求指纹。

### 第三批：安全、观测与规模

1. P1-06、P1-07：cookie 完整性与 MCP 全量错误脱敏。
2. P2-05、P2-06：租约 TTL 和取消场景观测。
3. P2-09：钱包余额 SQL 下推与批量查询。

### 第四批：发布与文档

1. P1-08：协调 Go/npm/template/lockfile 版本并跑非本地生成站点。
2. P3-01～P3-03：补真实 MCP 一致性、格式化和注释。

### 最终放行条件

- 根模块与 example 的全量普通测试、全量 DB 测试、前端测试和生产构建均通过。
- 新增故障注入证明：任务扣费后崩溃可恢复；视频首次释放失败后可重试且只释放一次。
- 同一 fixture 下 HTML、HTTP、真实 MCP、Checkout 和实际 wallet grant 对订阅及 credit pack 均一致。
- 伪造归因 cookie 不能补写；真实 MCP transport 不泄露原始未知错误。
- 用户可从 UI 完成一次性购买、看到钱包并消费；销售开关可独立回滚。
- 使用发布清单中的公开版本完成非本地 new-site、安装、构建和 smoke。
