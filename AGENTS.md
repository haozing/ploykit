# ploykit example 产品

基于 ploykit 的产品模板：Go 后端 + React SSR 前端，单二进制交付。框架侧规则见 ploykit 仓库 AGENTS.md。

## 工作区

- `web/src/`：前端——SSR 双入口 `entry-client.tsx` / `entry-server.tsx`，路由 `routes.tsx`，页面 `pages/`
- `web/src/editor/`：Canvas2D 编辑器本体（vanilla TS，零框架；2026-11-08 自 layerscape 迁入，上游已冻结，**此处即唯一真相源**）。改编辑器/引擎先读它的模块头注释：入口 `boot.ts`（URL 参数路由：`?template=<id>` / `?task=<taskId>` / `?doc=<id>`，`?project=` 已退役——见 docs/adr-themes-db-2026-11-10.md）、工厂 `main.ts`（createEditor/applyProject）、引擎 vendored 于 `editor/constraints/`（**非 workspace 包**，勿再建独立包名）。`/editor` 是 CSR 路由（`EditorPage.tsx` 内嵌骨架 + `?task=` 进度卡），Go 侧 `mux.Handle("GET /editor", csrShell)` 深链豁免照 docs/ploykit/rendering.md §4.5
- `web/tests/`：编辑器 + 引擎单测（`cd web && npm test`；根目录无 package.json，`-w` 形态跑不了）；`web/scripts/print-walkthrough.mjs`：导出坞黑盒走查
- `internal/`：产品业务逻辑（范本：`internal/task/`）
- `internal/theme/`：统一模板域（themes 表真源 + 种子器 + Registry + 公开/工作区路由），契约 `internal/theme/model.go`
- `cmd/app/main.go`：组合根，**加新域/改装配先读它**；`cmd/render/`：SSR 构建器

## 禁区

- 框架迁移内嵌于 ploykit（`migrations.FS`）改不了；产品迁移在 `cmd/app/migrations/`，从 **1001** 起编号（现有 1001–1017，以目录最大号为准）
- `web/dist/`、`cmd/app/frontend/`（构建产物）、`renderx-cache/`、`node_modules/` 勿手改
- 缺框架能力 → 去 ploykit 仓库改框架，勿在产品里绕过

## 命令

- `make db-up`（Postgres）/ `make db-down`
- `make backend`（Go :8080）；`make frontend`（Vite :5173 热更新）
- `make build`：四步链 themeexport（themes 表→`data/theme-export` JSON 快照，需 dev DB）→ vite build → `cmd/render` prerender（多根查找：快照优先、assets 回退）→ go:embed → go build（docs/ploykit/rendering.md §4.5、docs/adr-themes-db-2026-11-10.md Phase 3）
- `go run ./cmd/themeexport -out data/theme-export`：手动重导模板快照（DATABASE_URL 必需）

## 参考

`cmd/app/main.go` 是全部域组装方式的唯一完整范例；页面接入以 `web/src/routes.tsx` 为现状事实（overrides 槽位机制未落地，勿引用）。模板域架构（存储边界/URL 协议/晋升语义/迁移路线）见 docs/adr-themes-db-2026-11-10.md——改模板域前先读它。
