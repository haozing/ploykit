# 叠景贴纸工具站（tool-site）

AI 贴纸生成工具站：营销面（SSR 预渲染）+ 生成管线（Go，按类 5 图纸 × 6 件 = 30 件）+ Canvas2D 编辑器（CSR），单二进制交付。基于 ploykit 框架（`github.com/haozing/ploykit`，版本依赖，见 go.mod）。

> 【2026-11-08 仓库模式迁移】自 ploykit fork 克隆（产品住 `example/`）迁为**独立产品仓库**（shuijing 同款模式）：产品在根（`cmd/` + `internal/` + `web/`），框架走 go.mod 版本依赖 v0.24.1，npm 侧 `@ploykit/*` 全走 registry、`web/` 自带 lockfile。框架文档留存于 `docs/ploykit/`（含 rendering.md——`/editor` CSR 深链豁免的 §4.5 规则出处）。module 名暂为 `myproduct`（历史名），要改产品名改 go.mod module + internal import 前缀即可。

前置条件：Go 1.26、Node.js（前端构建）、Docker（Postgres 16）。

## 开发模式（前端热更新）

```bash
make db-up        # Postgres 16（:5439，容器名 ploykit-pg）
make backend      # Go 后端（默认 ADDR :8030）
make frontend     # vite :5173，/api /ws /uploads 等代理到 :8030（BACKEND 环境变量可改）
```

打开 http://localhost:5173 开发。Windows 快捷方式：`dev.bat`（杀旧 app.exe → 设环境变量 → 跑 app.exe）。

编辑器单独调（不启营销站）：`cd web && npx vite --port 5199 --host 127.0.0.1` → http://127.0.0.1:5199/editor

## 生产模式（单二进制）

```bash
make build    # vite build → prerender（--warm 首页/模板/gallery）→ precompress → embed → go build → app.exe
./app.exe     # 打开 http://localhost:8080（ADDR 可改）
```

## 测试

```bash
make test         # Go 全量（-p 1）
make test-fast    # 日常道（-short）
make test-db      # 带 Postgres 的全量（先 make db-up）
cd web && npm test        # 编辑器 + 引擎单测（355 绿）
node web/scripts/print-walkthrough.mjs    # 导出坞黑盒走查
```

## 目录地图

| 路径 | 职责 |
|---|---|
| `cmd/app/` | 组合根：全部域挂载、迁移（`cmd/app/migrations/` 1008+）、启动；`frontend/` 为 go:embed 构建产物（勿手改） |
| `cmd/render/` | SSR 预渲染器（build 链第二步；@ploykit 别名指向 `web/node_modules`） |
| `cmd/ogtool/` | 模板 OG 图生成 CLI |
| `internal/sticker/` | 生成管线核心域（任务/图纸/贴纸/ProjectDoc） |
| `internal/task/` | 任务 CRUD 域范本 |
| `assets/templates/` | 背景模板资产包（shell.png + template.json + project.template.json + og.jpg） |
| `web/src/` | 前端：SSR 双入口 + 路由 + 页面（营销站） |
| `web/src/editor/` | Canvas2D 编辑器本体（vanilla TS；2026-11-08 自 layerscape 迁入并冻结上游——本目录即唯一真相源；引擎 vendored 于 `editor/constraints/`） |
| `web/tests/` | 编辑器 + 引擎单测（vitest） |
| `web/scripts/print-walkthrough.mjs` | 导出坞黑盒走查（playwright-core + 本机 Chromium，5199 自起 vite） |
| `docs/ploykit/` | ploykit 框架文档留存（rendering.md / testing-strategy.md / openapi.yaml 等） |

## 关键环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| DATABASE_URL | postgres://pk:pk@localhost:5439/pk | PostgreSQL |
| AUTH_SECRET | dev-pepper | 验证码 HMAC |
| DEV_CODE | 000000 | 开发万能码（生产留空） |
| ADDR | :8030 | 监听地址 |
| PUBLIC_BASE_URL | 空 | 公开站点绝对源（prerender og 绝对化必需；未设置时 /sitemap.xml 不挂载） |
| WEBHOOK_ALLOW_PRIVATE_TARGET | 关 | 仅 dev：放行私网/环回 webhook 目标（生产务必关闭，防 SSRF） |

HIAPI（AI 生图通道）key 从仓库根 `.env` 读（loadDotEnv）；fake 模式启动须显式 `HIAPI_API_KEY=`；生产缺 key fail-fast。

## 开发计划文档（唯一事实源）

产品需求、API 契约（§6）、存储布局（§5.8）与里程碑定义在 layerscape 仓库（已冻结为存档）：**`D:\code\layerscape\docs\09-tool-site-dev-plan.md`**（docs/12 为页面规划与架构答疑）。契约改动以那边为准，本 README 只做指引。编辑器源码已随迁移落入本仓（`web/src/editor/`），layerscape 只作历史参考。
