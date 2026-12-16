# ploykit example 产品

基于 ploykit 框架的示例产品：Go 后端 + React SSR 前端，单二进制交付。它演示框架全部业务域
（identity / workspace / billing / quota / admin / notify / audit / analytics / webhooks /
schedule / settings）、横切层（authz）与平台件的端到端接线，既是新产品的起点模板，也是框架
回归测试的载体。

前置条件：Go、Node.js（前端构建）、Docker（Postgres 16）。

## 开发模式（前端热更新）

```bash
# 终端 1：启动数据库（首次需要）
make db-up

# 终端 2：启动 Go 后端（:8080）
make backend

# 终端 3：启动前端热更新（:5173，代理 API 到 :8080）
make frontend
```

打开 http://localhost:5173 开发。改前端代码即时生效（热更新），改后端代码重启终端 2。

## 生产模式（单二进制）

```bash
make build    # vite build → prerender → embed → go build → app.exe
./app.exe     # 打开 http://localhost:8080
```

## 测试

```bash
# 仓库根目录（框架 + example 全量验证；DB 集成测试在未配置数据库时自动 Skip）
make verify

# 带 Postgres 的全量测试
make -C example db-up
make test-db

# 前端组件测试
make verify-ui

# API 契约检查（docs/openapi.yaml ↔ 路由注册）
python tools/check_api.py
```

## 敏感操作与 step-up（两条路，ADR 0011/0013）

example 同时示范 step-up 的两条路，**同一操作只挂一条**（双挂载 = 永远过不去的
双重挑战）：

- **计算型（强档）**：`workspace.delete` / `workspace.transfer_ownership` /
  `token.create`（PAT 创建，AAL2 级：要求密码与 MFA 双新鲜）走
  `internal/authorization` 的目录评估器——闭集 catalog + 路由 resolver + 事务内
  facts。challenge 投影为 403 `E_REAUTH_REQUIRED`，客户端按 `details.factor`
  （`password` → `POST /auth/confirm-password`；`mfa` → `POST /auth/verify-mfa`）
  完成验证后重试原请求。
- **静态路由级（简单档）**：角色权限设置/重置路由仍走
  `webx.RequireRecentAuth(15m)`（窗口是产品策略，逐挂载点显式传）。
- MFA（TOTP + 一次性备份码）端点：`POST /auth/mfa/enroll|enable|disable|
  regenerate-backup-codes`、`GET /auth/mfa/status`、`POST /auth/verify-mfa`。
  密钥经 sealx 封存——`PLOYKIT_SEAL_KEY` 未配置时注册被拒（能力缺席而非降级）；
  MFA 设置变更（disable / regenerate）挂密码 step-up 守卫。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| DATABASE_URL | postgres://pk:pk@localhost:5432/pk | PostgreSQL |
| AUTH_SECRET | dev-pepper | 验证码 HMAC |
| DEV_CODE | 000000 | 开发万能码（生产留空） |
| RESEND_API_KEY / RESEND_FROM | 空 | Resend HTTP 邮件通道（优先于 SMTP）：两者齐备才启用；也可在后台"系统"页改配（settings.RegisterKeys 注册键，API key 密封落库，改后重启生效） |
| WEBHOOK_ALLOW_PRIVATE_TARGET | 关 | 仅 dev：放行私网/环回 webhook 目标（本地接收端 E2E 需要；生产务必保持关闭，防 SSRF） |
| DEV_DEBUG_POOL | 关 | 仅 dev：/debug/pool 免认证（默认须平台管理员；生产勿开） |
| AUDIT_RETENTION_MONTHS | 12 | audit_event 分区保留月数（ADR 0009：合规惯例下限 12；有更长留存义务的行业向上调，勿向下） |
| ANALYTICS_RETENTION_MONTHS | 12 | analytics_event 分区保留月数（埋点无留存义务，可下调至 6 甚至更短） |
| PUBLIC_BASE_URL | 空 | 公开站点绝对源（如 https://example.com）。未设置时 /sitemap.xml 不挂载（robots.txt 仍服务并省略 Sitemap 行）——占位域名比错的域名更糟 |
| SITEMAP_SHARD_SIZE | 0 | >0 时 /sitemap.xml 在 URL 数超过该值后输出 `<sitemapindex>`，分片挂在 `/sitemaps/sitemap-<n>.xml`（默认前缀 `/sitemaps`）；0 保持单文件 `<urlset>`（零值行为逐字节不变） |
| SITEMAP_CACHE_TTL | 0 | 正 Go duration（如 `30s`/`5m`）时缓存共享的 sitemap 基础快照与按分片物化的结果（`/sitemap.xml` 与分片共享同一 service/缓存）；0（默认）保持逐请求生成。非法/负值告警并按 0 处理 |
| PLOYKIT_METRICS_ENABLED | true | /metrics 总开关（`false` 完全关闭）。公开面流量计数（bot×tier×status）经 /metrics 出口，无独立开关 |
| PLOYKIT_METRICS_PATH / PLOYKIT_METRICS_TOKEN | /metrics / 空 | 指标出口路径与可选 bearer 门（token 不匹配答 404） |
| AUTH_MAX_FAILURES_PER_IP | 空（关闭） | 跨账号的按 IP 登录失败上限（15 分钟窗口内失败次数）：拦住"一个密码喷洒多个账号"，单账号限流看不见这一形态。**只在 `TRUSTED_PROXIES` 配好后再开**——代理未受信时所有访客共用一个指纹，开了会把全站登录锁死。显式填 0 等价于关闭（envInt 不接受 0，会告警后回落默认） |

## AI 内容（content 域，示例 collection：blog）

内容能力由框架可选域 `content` 提供（ADR 0019）：example 只声明一个 collection
`blog`（`Key: blog`、`BasePath: /blog`、`PageSize: 12`、`Tags: true`，启用
`MultiLang`），公开页/路由/301/多语言/标签与 AI 摄取都由框架域承接。AI 通过 REST
摄取 Markdown 草稿，平台管理员在 `/admin/blog` 审阅（渲染预览 + 少量修改）后发布；
公开页由 renderx 运行期 SSR。没有富文本编辑器/媒体库：AI 直接交 Markdown，图片走
asset 上传端点。

- **表与迁移**：新表由框架迁移 `056` 建（`content_entry` / `content_redirect`）；
  example 的 `1004`/`1016` 仅保留为旧 blog 历史迁移，新代码不再读写 `blog_post`，新库靠 056。
- **摄取**：`POST /api/content/blog/ingest`（`{collection}` 来自路径，example 的
  collection 固定为 `blog`），**平台管理员**（PAT 继承其 owner 的管理员位）；
  PAT 的 `content:write` scope 只是第二道收窄，不是授权。非管理员服务账号只能通过
  `CONTENT_INGEST_USER_IDS=<userID,...>` 显式放行（兼容旧名 `BLOG_INGEST_USER_IDS`）。
  `Content-Type: text/markdown` 时正文为 YAML front matter + Markdown；
  `application/json` 时为 `{"front": {...}, "content": "..."}`。
- **图片**：`POST /api/content/blog/assets`（同样授权；multipart `file`；≤3MB；
  jpeg/png/webp/gif），返回的 `url` 直接写进 Markdown/封面。
- **审阅/发布**：`/admin/blog`（平台管理员；管理接口为
  `/api/content/blog/admin/{config,entries,entries/{id},preview,assets}`，条目按 UUID
  编辑，前端路由 `/admin/blog/edit/:id`）。发布/下架/删除会触发 `OnChanged` 失效
  renderx 缓存（并可选推送 IndexNow）；已发布条目**不接受 ingest 覆盖**
  （409 `E_ALREADY_PUBLISHED`），要先在管理台下架，或在管理台直接改。
- **多语言**：`lang` 统一规范化为 `zh-CN` 形态（`zh-cn` 不会产生第二个语言）；
  默认语言取 `CONTENT_DEFAULT_LANG`（兼容旧名 `BLOG_DEFAULT_LANG`，缺省站点语言
  `SITE_LANG`，再缺省 `zh-CN`）；**首次部署后不要再改默认语言**（改默认语言需要数据
  迁移）。默认语言路径是 `/blog`、`/blog/:slug`、`/blog/tag/:tag`，其他语言是
  `/blog/lang/:lang/...`。`translation_key` 分组译文并生成 hreflang。
- **Feed**：`GET /blog/feed.xml`（RSS 2.0）、`GET /blog/feed.json`（JSON Feed 1.1），
  多语言另有 `/blog/lang/{lang}/feed.xml` 与 `/blog/lang/{lang}/feed.json`；只列已发布
  条目（按发布时间倒序，上限 `content.DefaultFeedLimit`），带 `Cache-Control: max-age=60`。
- **Sitemap**：`/sitemap.xml` 为详情页输出 `hreflang` 译文交替（含默认语言 URL 的
  `x-default`）；`SITEMAP_SHARD_SIZE>0` 时分片挂在 `/sitemaps/sitemap-<n>.xml`，
  分片只物化自己的那一段，lastmod/译文走批量查询（按 collection/lang 分组），
  `SITEMAP_CACHE_TTL>0` 时共享基础快照与分片缓存。
- **标签**：ASCII slug（`guides`、`bead-sizing`），≤8 个；标签归档页
  `/blog/tag/:tag`，少于 2 篇的页面输出 `robots: noindex, follow`。
- **301**：发布后可在管理台改 slug，旧 slug 自动 301；front matter 的
  `redirect_from`（≤16）在发布时同步进跳转表。下架会删除指向该文的跳转，重新发布
  恢复。`redirect_from` 已被**另一篇**文章声明时返回 409 `E_REDIRECT_CONFLICT`；
  旧 slug 被任意状态的文章占用时不会生成跳转（避免 301 到 404）。删除一篇
  临时占用旧 slug 的草稿时，其他文章仍声明的 301 会随 slug 释放自动恢复。
- **限制**：正文 ≤64KB；渲染后 HTML 超过 448KB 返回 413 `E_CONTENT_TOO_LARGE`；
  封面只接受 `/uploads/...` 或 `https://`（CSP 无 `http:`）。
- **缓存语义**：发布只清**本实例**缓存；其他实例/CDN 按
  `Cache-Control: max-age=60, stale-while-revalidate=300` 在 60 秒内收敛。
- **MCP**：`PLOYKIT_MCP_ENABLED=1` 时 example 注册 `content_ingest` /
  `content_list` / `content_preview` / `content_publish` / `content_unpublish` /
  `content_delete` 与 `site_indexnow_push` / `site_doctor`（PAT-only；平台管理员或
  allowlist 是边界，scope 仅收窄）。

示例：

```bash
curl -X POST http://localhost:8080/api/content/blog/ingest \
  -H "Authorization: Bearer $PAT" \
  -H "Content-Type: text/markdown" \
  --data-binary @article.md
```

```markdown
---
title: "How to Choose Bead Sizes"
slug: "how-to-choose-bead-sizes"
excerpt: "A practical sizing guide."
tags: [guides, sizing]
seo_title: "Bead Sizing Guide"
keywords: "bead size, wrist size"
description: "How to measure a wrist and choose beads."
cover: "/uploads/content/blog/assets/cover.jpg"
lang: "en"
translation_key: "bead-sizing"
external_id: "ai-topic-42-en"
redirect_from: ["old-bead-sizing"]
---

## Heading

Markdown body…
```

同一 `source`+`external_id`+`lang` 重投：内容 hash 相同返回 `unchanged`；草稿更新；
已发布返回 409。`source` 由凭证派生（`pat:<PATID>` / `admin:<userID>`），不读 front
matter——两个 agent 用同一个 external_id 也不会互相覆盖。`slug` 在草稿阶段可改，
发布后由管理台改并自动 301。
