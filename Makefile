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

# 模板资产同步：assets/templates/<id>/（Go 注册表数据源）→ web/public/templates/<id>/
# （浏览器静态伺服源）。只同步已上架模板（status=draft 跳过），白名单文件集，
# 内容相同（sha256）不重拷。build 已内嵌本步骤，此 target 供手动补拷/预检。
sync-templates:
	node tools/sync-templates.mjs

build:
	# 模板资产同步须在 vite build 之前：vite 会把 web/public 整体打进 dist，
	# 先同步防漏拷（draft 模板自动跳过，详见 tools/sync-templates.mjs 头注释）。
	node tools/sync-templates.mjs
	cd web && npm run build
	# P1-8：prerender 必须拿到 og:* 绝对化基址（缺失即 exit 1 硬失败）；
	# 本地构建回落 http://localhost:8080，发布构建请显式传真实站点 origin。
	# warm 清单（docs/12 落地轮）：'/' 与 '/gallery'、'/gallery/:id' 有 Loader
	# （首页精选区/gallery 数据源）——不在 warm 里会被静默跳过构建期预渲染
	# （renderx：有 Loader 未 warm = 首访运行期渲染）。
	PUBLIC_BASE_URL=$${PUBLIC_BASE_URL:-http://localhost:8080} \
	go run ./cmd/render prerender --warm=/,/templates,/templates/:id,/gallery,/gallery/:id
	node tools/precompress.mjs web/dist
	rm -rf cmd/app/frontend
	cp -r web/dist cmd/app/frontend
	touch cmd/app/frontend/.placeholder
	CGO_ENABLED=0 go build -o app.exe ./cmd/app
	@echo "✅ 构建完成: ./app.exe (打开 http://localhost:8080)"

# 发布构建（2026-11-08 SEO 审计落地）：必须显式传真实站点 origin——
# build 的 localhost 回落只服务本地调试；release 缺参/传 localhost 即失败，
# 防止 og:image/og:url 指向 localhost 的产物被部署上线（分享卡全废）。
# 用法：make release PUBLIC_BASE_URL=https://stickerscenemaker.com
release:
	@test -n "$$PUBLIC_BASE_URL" || { \
		echo "❌ release 需要 PUBLIC_BASE_URL=https://<真实域名>（本地调试请用 make build）"; exit 1; }
	@case "$$PUBLIC_BASE_URL" in *localhost*|*127.0.0.1*) \
		echo "❌ release 拒绝 localhost origin：$$PUBLIC_BASE_URL（本地调试请用 make build）"; exit 1;; esac
	$(MAKE) build

clean:
	rm -rf web/dist cmd/app/frontend app.exe renderx-cache
