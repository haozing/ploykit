# README-TOOL-SITE.md — 工具站（贴纸生成）产品说明

## 项目定位

tool-site 是基于 ploykit（v0.24.1）多租户全栈底座的「AI 贴纸生成工具站」：用户在 `/templates` 挑选房间背景模板（如「暖色小屋」room_shell_B），后端经 hiapi 通道按左墙/右墙/地板三个面各 18 个槽位批量生成贴纸素材，前端 Canvas2D 编辑器（复用 layerscape 的 editor + constraints 包）完成摆放与导出。产品代码全部位于 `example/`（Go 后端 + React SSR 前端），模板资产在 `example/assets/templates/`。

## 环境要求

- Go 1.26+（本仓库开发机为 1.27.0）
- Node.js 22+（前端 Vite 构建）
- PostgreSQL 16+（`example/docker-compose.yml` / `Makefile db-up` 已提供 16/17 镜像，本地只装 Docker 即可）

## 快速开始（Windows + Git Bash）

```bash
cd example

# 1. 起 Postgres（首次自动建 pk/pk 库，端口 5437）
make db-up              # 或：docker compose up -d postgres

# 2. 迁移：无需单独执行——后端启动时自动跑全部迁移（cmd/app/main.go 的 pgmigrate.Up）

# 3. 起后端 :8080（Windows CMD 双击 dev.bat；或 Git Bash 手动带环境变量）
#    变量清单见 example/.env.example（占位模板，无真实值）
./dev.bat               # CMD 内执行；或 make backend

# 4. 起前端 :5173 热更新（另开终端）
cd web && npm install && npx vite --port 5173
```

环境变量不落盘自动加载：`.env.example` 只是权威清单，Windows 开发在 `dev.bat` 内设置，docker 部署在 `docker-compose.yml` 内设置。**严禁把真实密钥（HIAPI_API_KEY、AUTH_SECRET 等）提交进仓库**——`.gitignore` 已忽略 `.env`。

## 目录地图（example/）

| 路径 | 职责 |
|---|---|
| `cmd/app/` | 组合根：全部域挂载、迁移、启动（加新域先读它） |
| `cmd/render/` | SSR 预渲染器（build 三步链） |
| `cmd/ogtool/` | OG 图生成 CLI：壳图 → 居中裁切 1200:630 → jpeg q85（`go run ./cmd/ogtool -in x.png -out x.jpg`） |
| `internal/task/` | 产品域范本：任务 CRUD + 软删除 + 归属校验（新增域照抄此结构） |
| `internal/blog/` | 博客/内容域（SEO 文章） |
| `internal/authorization/` | 严格授权档（自包含，不 import 其他包） |
| `internal/devtenant/` | 开发期租户 Ensure（幂等种子：用户 + 所属工作区） |
| `internal/devtools/` | 开发调试端点 |
| `internal/eventsdemo/` | 事务性事件（River）演示域 |
| `internal/fidelity/` | 冷启动真机 e2e 测试道（测试专用，非运行时） |
| `assets/templates/` | 背景模板资产包（shell.png + template.json + project.template.json + og.jpg） |
| `web/src/` | 前端：SSR 双入口 + 路由 + 页面 |
| `web/src/editor/` | Canvas2D 编辑器本体（vanilla TS，2026-11-08 自 layerscape 整体迁入并冻结上游——本目录即唯一真相源）：createEditor 工厂 + boot 启动路由（?doc=/?project=/?task=）+ 多文档场景库（persistence/libraryDrawer）+ 打印导出（cutPdf/printPdf/export-zip）；引擎 vendored 于 `editor/constraints/`（非 workspace 包）；`?task=` 生成进度卡 `TaskProgressCard.tsx`/`task-api.ts` 是 tool-site 侧集成层 |
| `web/tests/` | 编辑器 + vendored 引擎单测（vitest：`npm test -w myproduct-web`；355 绿） |
| `web/scripts/print-walkthrough.mjs` | 导出坞黑盒走查（playwright-core + 本机 Chromium，5199 自起 vite；`node scripts/print-walkthrough.mjs`） |

## 模板资产约定

每个模板目录（`example/assets/templates/<id>/`）包含：`shell.png`（1152x864 房间壳图）、`template.json`（§4.2 schema：id/name/previewUrl/projectDocBase/faces 18x3）、`project.template.json`（编辑器 ProjectDoc 底稿，七点几何照 ProjectDoc 契约）、`og.jpg`（1200x630，ogtool 产出）。`room_shell_A` 尚缺七点实测（`status: draft`，几何字段为 null，**不得伪造**），补测后才能上架。

## 开发计划文档（唯一事实源）

跨仓库引用说明：本产品的需求、API 契约（§6）、存储布局（§5.8）与里程碑定义在 layerscape 仓库的开发计划文档中，路径为 **`D:\code\layerscape\docs\09-tool-site-dev-plan.md`**（相对 layerscape 仓库根：`docs/09-tool-site-dev-plan.md`）。本仓库不持有该文档副本，改动契约以那边为准；本 README 只做指引，不复制内容。

> 【2026-11-08 迁移注记】layerscape 已冻结为存档：其编辑器（apps/editor + packages/constraints）整体迁入本仓库 `example/web/src/editor/`（引擎 vendored 于其 `constraints/` 子目录，workspace 成员 `example/constraints` 同日拆除）。此后编辑器的一切改动直接在本仓库进行，layerscape 仓库只作历史参考；docs/09 契约仍有效，但"仓库位置"类描述以本节为准。
