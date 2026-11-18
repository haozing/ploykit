.PHONY: db-up db-down backend frontend build release clean test test-fast test-db sync-templates

# ---- Test lanes (carried with every product cloned from this template) ----
# Gating discipline (docs/ploykit/testing-strategy.md rule 8, zijianfang proposal 三):
#   test-fast is the DAILY lane (-short): heavy lanes self-skip via
#   `if testing.Short() { t.Skip("short: <reason>") }` — the reason string is
#   mandatory and review-grepable. CONTRACT / REGRESSION ANCHORS ARE NEVER
#   GATED — a fast path that skips its contract tests has no reason to exist.
#   Fast-path determinism: two test-fast runs must yield byte-identical
#   PASS/SKIP sets; per-test wall-clock guards need load headroom (hostile
#   CI neighbors cause false failures otherwise).
test:
	go test -p 1 -timeout 1500s ./...

test-fast:
	go test -short -p 1 -timeout 300s ./...

# Full lane against the dev database (make db-up first). Framework/product
# suites are DB-gated: they self-skip without TEST_DATABASE_URL.
test-db:
	TEST_DATABASE_URL=postgres://pk:pk@localhost:5439/pk?sslmode=disable \
	go test -p 1 -timeout 1500s ./...

db-up:
	docker compose up -d postgres 2>/dev/null || docker run -d --name ploykit-pg \
		-e POSTGRES_USER=pk -e POSTGRES_PASSWORD=pk -e POSTGRES_DB=pk \
		-p 5439:5432 postgres:16-alpine

db-down:
	docker rm -f ploykit-pg 2>/dev/null || true

backend:
	DATABASE_URL=postgres://pk:pk@localhost:5439/pk?sslmode=disable \
	AUTH_SECRET=dev-pepper DEV_CODE=000000 \
	go run ./cmd/app

frontend:
	cd web && npx vite --port 5173

# 模板 blob 资产同步：assets/templates/<id>/（盘上 blob 真源）→ web/public/templates/<id>/
# （静态伺服缓存）。模板结构 JSON 不再伺服（真源在 themes 表，运行时走
# /api/v1/templates*，见 docs/adr-themes-db-2026-11-10.md）。只同步已上架模板
# （status=draft 跳过），白名单 blob 集，内容相同（sha256）不重拷。
# build 已内嵌本步骤，此 target 供手动补拷/预检。
sync-templates:
	node tools/sync-templates.mjs

build:
	# 模板 blob 资产同步须在 vite build 之前：vite 会把 web/public 整体打进 dist，
	# 先同步防漏拷（draft 模板自动跳过，详见 tools/sync-templates.mjs 头注释）。
	node tools/sync-templates.mjs
	# 构建日期常量（web/src/build-meta.ts）：vite / esbuild SSR 双构建链同源
	# 消费——renderx SSR bundle 是框架侧 esbuild 直构吃不到 vite define，
	# 见 tools/write-build-date.mjs 头注释（2026-11-12 发版实测坑）。
	node tools/write-build-date.mjs
	cd web && npm run build
	# 字体 preload 注入（2026-11-13 Lighthouse CLS 批）：首屏 latin 子集
	# （Baloo 2 / Geist）preload，消除 font-display:swap 引起的首绘换行位移。
	# 必须在 vite build 之后（woff2 名带内容哈希），prerender 之前（SSR head
	# 继承 dist/index.html —— 注入一次两处生效）。幂等。
	node tools/inject-font-preload.mjs web/dist
	# Phase 3 导出链（docs/adr-themes-db-2026-11-10.md）：prerender 前把 themes
	# 表已发布行导出为 JSON 快照（data/theme-export/<id>/{template,project.template}.json），
	# 幂等覆盖。需 DB：与下方 warm 同一依赖（make db-up 且迁移已应用）。
	DATABASE_URL=$${DATABASE_URL:-postgres://pk:pk@localhost:5439/pk?sslmode=disable} \
	go run ./cmd/themeexport -out data/theme-export
	# P1-8：prerender 必须拿到 og:* 绝对化基址（缺失即 exit 1 硬失败）；
	# 本地构建回落 http://localhost:8080，发布构建请显式传真实站点 origin。
	# DATABASE_URL（2026-11-18 僵尸页修复）：与 themeexport 同款显式回落——
	# cmd/render 早年自带 5437 回落（被另一项目容器占用的端口），曾从外库
	# 枚举已下架博文烘焙进产物；现回落已修 5439 且 prerender 前会跑迁移对齐，
	# 但构建 DB 与 themeexport 必须同库才一致，故这里同样显式声明。
	# warm 清单（docs/12 落地轮）：'/' 与 '/gallery'、'/gallery/:id' 有 Loader
	# （首页精选区/gallery 数据源）——不在 warm 里会被静默跳过构建期预渲染
	# （renderx：有 Loader 未 warm = 首访运行期渲染）。
	# 2026-11-10 模板域 DB 化（docs/adr-themes-db-2026-11-10.md）：warm 页面
	# （/templates、/templates/:id、/gallery* 等 Loader）现在读 themes 表——
	# 模板 JSON 不再来自文件注册表。构建期模板数据由 cmd/render 多根查找供给
	# （data/theme-export 快照优先、assets/templates 种子回退，见上一步
	# themeexport）。本地构建需先 make db-up 且迁移已应用，否则快照导出与
	# warm prerender 以空数据降级（模板页预渲染产物为空壳）。
	# 2026-11-14 SEO 工单 1（docs/seo-page-plan-2026-11-14.md）：/blog/:slug
	# 有 Loader（cmd/render 注册 Paths+Loader，按 blog_post 枚举）——不在 warm
	# 里教程页就只有首访运行期渲染，构建期不出静态 HTML。
	DATABASE_URL=$${DATABASE_URL:-postgres://pk:pk@localhost:5439/pk?sslmode=disable} \
	PUBLIC_BASE_URL=$${PUBLIC_BASE_URL:-http://localhost:8080} \
	go run ./cmd/render prerender --warm=/,/templates,/templates/:id,/gallery,/gallery/:id,/blog,/blog/:slug
	node tools/precompress.mjs web/dist
	rm -rf cmd/app/frontend
	cp -r web/dist cmd/app/frontend
	touch cmd/app/frontend/.placeholder
	CGO_ENABLED=0 go build -o app.exe ./cmd/app
	@echo "✅ 构建完成: ./app.exe (打开 http://localhost:8080)"

# 发布构建（2026-11-08 SEO 审计落地）：必须显式传真实站点 origin——
# build 的 localhost 回落只服务本地调试；release 缺参/传 localhost 即失败，
# 防止 og:image/og:url 指向 localhost 的产物被部署上线（分享卡全废）。
# 用法：make release PUBLIC_BASE_URL=https://www.stickerscenemaker.com
# 【2026-11-13 审计 P1-3】必须用 www 主域：canonical/sitemap/服务器 env 全是
# www（apex 301 归一）——release 的 og:url/og:image 绝对化基址若传 apex，产物
# 即 non-www（曾整批上线 non-www og 标签，与 canonical 身份分裂）。
release:
	@test -n "$$PUBLIC_BASE_URL" || { \
		echo "❌ release 需要 PUBLIC_BASE_URL=https://www.stickerscenemaker.com（本地调试请用 make build）"; exit 1; }
	@case "$$PUBLIC_BASE_URL" in *localhost*|*127.0.0.1*) \
		echo "❌ release 拒绝 localhost origin：$$PUBLIC_BASE_URL（本地调试请用 make build）"; exit 1;; esac
	@case "$$PUBLIC_BASE_URL" in https://stickerscenemaker.com|http://stickerscenemaker.com) \
		echo "❌ release 拒绝 apex origin：$$PUBLIC_BASE_URL——用 https://www.stickerscenemaker.com（canonical/sitemap/env 全是 www，apex 基址产出 non-www og 标签）"; exit 1;; esac
	$(MAKE) build

clean:
	rm -rf web/dist cmd/app/frontend app.exe renderx-cache
