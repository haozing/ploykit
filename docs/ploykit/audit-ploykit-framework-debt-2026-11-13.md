# ploykit 框架欠账审计——九会话逐个调研（2026-11-13）

**调研范围**：用户点名的 9 个 ZCode 会话（2026-11-09 ~ 2026-11-13），逐个提取与 ploykit 框架（D:\code\ploykit）相关的：局限、bug、绕过方案、"应去框架改但没改"的欠账、版本升级。所有"仍开放"项已于 2026-11-13 对照 ploykit 仓库现状（最新 tag **v0.27.0**，91197cf）逐条核实。

**结论先行**：9 个会话共挖出 **11 项框架相关事项**，其中 **4 项已修复发版**（v0.25.0/v0.25.1/v0.27.0）、**7 项仍开放**（1 项 P0、3 项 P1、3 项 P2/P3）。另有 6 个疑似项核实后归属产品侧或已结案，列入 §5 防混淆。2 个会话与 ploykit 完全无关。

---

## 1. 逐会话摘要

| # | 会话 | 主题 | ploykit 相关发现 | 状态 |
|---|------|------|------------------|------|
| 1 | sess_8816572e | 首页 SEO 合规性 | head 栅栏禁 script（JSON-LD 内联 body 绕过）；static 页 SSR 禁区；useSEO 无 keywords（裁定非缺陷）；**路由表 pageId 双侧组件名不一致静默失效**；框架能力未用（IndexNow/twitter:site/sitemap lastmod） | 大多合规遵守；pageId 脚枪 → §3.5 |
| 2 | sess_6849518e | 域名选择 | 无 | — |
| 3 | sess_9e6f956c | 首页样式优化对比 | useSEO canonical 相对路径欠账；营销页 301→CSR 空壳疑似 bug；curl.go 通道 vs Node fetch 挂死 | canonical → 已修（v0.27.0）；301 空壳 → 已结案（prerender embed 坑）；curl.go → 实为产品侧（§5） |
| 4 | sess_2d9e5dd1 | Vite 动态 import fetch 报错 | 部署窗口瞬断；HTML no-cache 头 + lazyPage 自愈两项框架加固（当时方案已定未落地） | **已落地发版**：v0.25.0 + v0.25.1（§2） |
| 5 | sess_3484b871 | 自定义主题多 Agent | **quota provisioning 不给存量工作区补发新 credit key**；**authz.Require 跨工作区端点静默失效**；admin 包名 http 冲突；quota key 前缀保留 | 前两项 → §3.1/§3.2（**仍开放**）；后两项 → §3.6/§3.7 |
| 6 | sess_83a2bdc1 | Logo 设计 | static/prerender 页读不到 URL query（§5.8 契约）；useSEO 绝对 URL 欠账 | query → §3.4；绝对 URL → 已修（v0.27.0） |
| 7 | sess_c3db7424 | EditorPage 动态 import 报错 | 同 #4 的落地会话：HTMLNoCache + lazy.ts 自愈 + example 接线，7 文件 | 已发版（v0.25.0）；遗留=发版流程坑 workspace `^` spec，v0.25.1 已修 |
| 8 | sess_913d2bc7 | GEO 审计 /templates | canonical 相对路径（唯一框架欠账，已修）；**BuildSSRBundle 不透传 Define**；**SignInModal 缺 translate="no"**；canonical 修复落地 v0.27.0 | canonical → 已修；后两项 → §3.3/§3.5（**仍开放**） |
| 9 | sess_15a4c90b | yaw 算法处理 | 无（"lazy chunk 验证坑"是 Vite 代码分割，非 ploykit lazyPage；ploykit-pg 只是容器名） | — |

---

## 2. 已修复发版（无需再动）

| 版本/commit | 内容 | 来源会话 |
|-------------|------|----------|
| **v0.25.0**（006183b） | `webx.HTMLNoCache` 中间件（2xx text/html 补 no-cache，内层显式策略优先）+ `runtime/lazy.ts` lazyPage chunk 抓取失败自愈（三浏览器错误消息识别 → reload 一次 + sessionStorage 10s 冷却防回环；顺手修 `Number(null)===0` 误判真 bug） | #4/#7 部署瞬断批 |
| **v0.25.1**（fc2ef9f） | runtime `^0.10.0` workspace spec 同步——0.x minor bump 必须同步 workspace `^` spec，否则 npm ci 锁文件失配（**发版流程坑，已修且 CHANGELOG 记档**） | #7 落地时踩到 |
| **v0.27.0**（91197cf） | canonical href 纳入 BaseURL 绝对化（`absolutizeSocial`→`absolutizeURL`，翻"相对合法不动"旧裁决；仅 PUBLIC_BASE_URL 设置时改写）。tool-site v0.25.1→v0.27.0 已消费（3f5e3bd），线上验证 18 页零 missing/duplicate canonical | #3/#6 的欠账 + #8 审计定案 |

---

## 3. 仍开放的框架欠账（已对照 v0.27.0 源码核实）

### 3.1 【P0】provisioning 缺"新 credit key 对存量工作区回填"机制

- **来源**：sess_3484b871（2026-11-10，themes_monthly 402 事件）
- **症状**：全新匿名工作区首次创建自定义主题即 402 "monthly theme quota exhausted"。
- **根因**（两层叠加）：
  1. `provisioning/personal.go` 的 `ensure()`：已建档工作区直接短路（`provisionedTx` 返回 true → return nil），credits 只在工作区**首次创建**时经 `GrantTx` 发一次（reason=`onboarding`，幂等键=ws.ID+":"+credit.Key）→ **迁移 1016 之后新加的 credit key 永远不会补发给存量工作区**。
  2. `reservation.go:181` 公式 `avail = plan.limit + grants - used - reserved`：free 套餐 plan.limits 无该 key（limit=0）、grants=0 → 直接 `E_QUOTA_EXHAUSTED`。
- **当时绕过**：tool-site 在创建路径做惰性补发（幂等、按 period 作用域）。**产品侧代偿，框架侧未动**。
- **2026-11-13 核实**：`provisioning/personal.go:89-130` 的 `ensure()` 仍是"provisioned 即短路"，**无任何回填路径**。quota 域已有 `GrantPeriodic`（`quota/periodic.go:24`，带 cycle 参数）疑似正解原语但 provisioning 未接。
- **建议修法**：`ensure()` 短路前对 `c.Credits` 逐 key 查当前周期 grants，缺者经 `GrantPeriodic`/`GrantTx` 补发（保持幂等键风格）；或提供 periodic backfill hook 让产品声明回填。切入点：`provisioning/personal.go` 的 `ensure()`。
- **为什么 P0**：任何产品"后加付费能力"都会撞上，且症状是用户可见的 402 而非报错日志——每换一个产品就要再绕一次。

### 3.2 【P1】authz.Require 在跨工作区端点上静默失效（fail-open 脚枪）

- **来源**：sess_3484b871（admin 主题审核端点 e2e）
- **症状/根因**：`authz.Require(Perm)` 依赖 wsMW 注入的 role 投影；admin 端点跨工作区、不挂 wsMW——**此挂法下权限门根本不工作**（不报错、不拦截）。当时同时发现"工作区 Owner ≠ 平台管理员"，按角色授权即提权漏洞。
- **当时绕过**：改挂 `adminhttp.PlatformAdminGuard`（认证+平台管理员标志+拒绝模拟会话+拒绝 PAT），与框架 billing/legal admin mount 同款。
- **建议修法**：`authz.Require` 在评估上下文缺 workspace role 投影时应 **fail-closed 显式报错**（"authz: no workspace context — Require() must sit behind wsMW or use PlatformAdminGuard"），而不是静默不生效。这是安全类脚枪，比一般易用性问题权重高。
- **附带文档化项**：`ploykit/admin/adapters/http` 包名是 `http`，消费方必须别名导入 `adminhttp "..."`（易踩；改名是 breaking，先在 godoc/AGENTS 记档即可）。

### 3.3 【P1】BuildSSRBundle 不透传 esbuild Define（SSR 侧构建期常量全灭）

- **来源**：sess_913d2bc7（GEO 修复批，`__BUILD_DATE__` 踩坑）
- **症状**：`BuildSSRBundle`（`platform/renderx/build.go:22`）不走 vite，esbuild `Define` 硬编码只有 `process.env.NODE_ENV` → vite `define` 注入的构建期常量（如 `__BUILD_DATE__`）在 SSR bundle 里是裸标识符 → ReferenceError → `ErrServerSuspense`，预渲染整页翻车。
- **当时绕过**：不动框架，改 `tools/write-build-date.mjs` 生成 `web/src/build-meta.ts` 生成式常量模块（vite/esbuild 双链同源），摘除 vite define。
- **2026-11-13 核实**：`build.go:27` 仍只有 `process.env.NODE_ENV`，**Define 不可注入**。
- **建议修法**：`BuildOptions` 增加 `Define map[string]string` 透传 esbuild（默认仍只带 NODE_ENV，向后兼容）。产品侧即可回到"vite define 单一配置"正路，不必人人写 codegen 脚本。
- **关联坑记档**：vite define 不达 esbuild SSR bundle 的完整细节在 tool-site 记忆 `geo-audit-fixes` 与 `tools/write-build-date.mjs` 头注释。

### 3.4 【P2】static/prerender 页读不到 URL query（渲染契约 §5.8）

- **来源**：sess_83a2bdc1（/templates 标签筛选 + 分页）
- **当时绕过**：筛选做客户端交互岛（占用"唯一零 JS 破例"名额）、分页客户端切片、标签前端映射表；注释里留了**留在框架契约内**的升级路径（`/templates/tag/:tag` 路径段路由 + RegisterPaths）。
- **现状定性**：这是刻意契约（prerender 静态性）而非 bug，文档已写清。**不急着改框架**；但两个可选改进值得记档：
  1. 官方把"静态页 + query 筛选"的标准解法（交互岛 / 路径段路由的取舍表）提进 `rendering.md`——现在是各产品自己悟；
  2. 若多个产品重复出现该需求，可评估 prerender 时按 query 白名单渲染多个变体的能力（成本高，暂缓）。
- **触发条件再议**：tool-site 模板量上来切路径段路由时顺手评估。

### 3.5 【P2】两处"静默失效"脚枪（可选 dev 期断言）

来自两个会话的同类观察——框架的约定靠纪律维持，违反时**零报错**：

1. **路由表 pageId 推导**（sess_8816572e）：客户端/服务端两份路由表组件名不一致（如 `Login` vs `RegisterPage`）→ 两侧推导出不同 pageId → 内嵌 pageId 兜底静默失效。当时靠"两侧组件名逐字一致"纪律。
2. **SignInModal 缺 `translate="no"`**（sess_913d2bc7）：用户翻译扩展注入导致弹层 Send code removeChild 崩溃（未结案，疑似环境因素），计划给 SignInModal 加 `translate="no"` 防御。**2026-11-13 核实：`packages/ui` 源码无该属性**。前置依赖=用户无痕窗口自检 Save to Cloud → Send code 流程的结果。

**建议**：① 路由表——dev 期（NODE_ENV!=production）对双侧 pageId 集合做 diff 断言，不一致即 console.error；② SignInModal translate="no"——低风险防御性属性，可与 ① 合并一个小批做。均非紧急。

### 3.6 【P3】quota credit key 前缀保留约束（price_/metered_）

- **来源**：sess_3484b871。billing 钩子保留前缀，产品自定义 key 撞上即冲突。
- **建议**：在 quota 公开 API 的 godoc（GrantTx/GrantPeriodic）与 `docs/platform-api-index.md` 记一行保留前缀清单——纯文档化，零代码。

### 3.7 【P3】useSEO 无 keywords 字段

- **来源**：sess_8816572e。裁定：现代 SEO 已弃用 meta keywords，**非缺陷，不建议加**。此处记档只为防止未来重复调研。

---

## 4. 顺带核实到的仓库状态（2026-11-13）

1. **ploykit 工作区有 521 行未提交改动**（cacheprefix 扩展、legal/wire、example frontend、新文件 `billing/planseed.go` + 测试）——是另一批进行中的框架工作（PlanSeed：产品声明式覆盖框架 plan 目录，根因=迁移 007 种子 free/pro 中文名 + `plan.currency` 列默认 CNY，非中文产品被迫手写 UPDATE）。与本审计无关，但**做 §3 任何一项前先处理/隔离这批改动**，避免同车污染。
2. **tool-site 的 git origin 误指向 ploykit 仓库**（`https://github.com/haozing/ploykit`）——产品仓库**不可 push**，部署走本地构建 + scp（见记忆 `sticker-scene-deploy-runbook`）。建议抽空改掉 remote 防误推。
3. ploykit tag 链健康：v0.24.1→v0.27.0 每版 CHANGELOG 与 tool-site 消费记录（go.mod v0.27.0）对齐。

---

## 5. 核实后排除的疑似项（防混淆）

| 疑似项 | 来源 | 排除理由 |
|--------|------|----------|
| curl.go 成熟通道 vs Node fetch 挂死（hiapi 跨境重试） | #3 | `curl.go` 在 tool-site `internal/providers/hiapi/`，**产品侧资产**非框架。真实待办是产品内部"Node 脚本复刻 Go 通道"的债，与 ploykit 无关 |
| `<html lang="zh-CN">` 硬编码英文站 | #1 | 产品侧传参（tool-site cmd/render + renderx.go + index.html），已修。框架侧壳继承机制本身已剥 lang（8eddf97） |
| 营销页 301→CSR 空壳 | #3 | 即记忆 `prerender-embed-pitfall`（embed 缺 dist/prerender/），构建链坑，已结案并有症状识别法 |
| GEO isPartOf 悬空 / 无 FAQPage / citations FAIL | #8 | 应用侧（WEBSITE_NODE 共享） / 刻意决策 / 噪音，均非框架 |
| "lazy chunk 验证坑" | #9 | Vite 路由级代码分割 + 部署验证方法论，非 ploykit lazyPage |
| IndexNow / twitter:site / sitemap lastmod 未用 | #1 | 框架已提供、产品未启用的采纳缺口，归产品 backlog |

---

## 6. 建议行动顺序（待拍板，本文档只记不实施）

| 优先级 | 事项 | 批次建议 |
|--------|------|----------|
| 1 | §3.1 provisioning 存量回填（含 GrantPeriodic 接线） | 独立批，先发 issue/计划 |
| 2 | §3.2 authz.Require fail-closed 报错 | 安全批，可与 §3.1 同车不同 commit |
| 3 | §3.3 BuildSSRBundle Define 透传 | 小批，tool-site 可回迁 build-meta 方案验证 |
| 4 | §3.5 路由表 dev 断言 + SignInModal translate="no" | 合并小批（translate 待用户自检结果定夺） |
| 5 | §3.4 static 页 query 官方取舍表进 rendering.md | 文档批，随下次框架 doc 改动顺车 |
| 6 | §3.6 quota 前缀 godoc 记档 | 随任意批顺车 |
| 0（前置） | §4.1 先处置 ploykit 工作区 521 行未提交改动 | 任何框架批之前 |

---

*调研方法：ReadSessionContext 逐会话提取 + ploykit@v0.27.0 源码核实（provisioning/personal.go、renderx/build.go、packages/ui、git log/tag）。九会话原文为唯一事实源，本文档所有"仍开放"判定均以 2026-11-13 仓库现状为准。*
