# 部署清单：2026-11-14 SEO 批（blog 教程 + /online 承接 + /templates 词面）

性质：**正式上线部署物料**。本文只做本地准备与命令编排，不含任何已执行的生产操作。
数据源：`docs/seo-page-plan-2026-11-14.md`（工单 1–4）· `docs/seo-review-2026-11-14.md`（GSC 首轮复盘 P0）· 部署 runbook 记忆 `sticker-scene-deploy-runbook.md`（2026-11-10/11-12 实操验证）· 仓库代码查证（全部 file:line 见文中）。

---

## 1. 发布内容清单（四块）

### ① feat(blog)：教程文 + /blog 索引 + footer 入口 + 迁移 1019 + 渲染器升级

| 项 | 位置 | 说明 |
|---|---|---|
| 教程文种子 | `internal/blog/content/how-to-make-your-own-stickers.md`（2197 词，`wc -w` 实测）+ `internal/blog/blog.go:19-20` go:embed、`blog.go:97-115` Seed | slug `how-to-make-your-own-stickers`，标题 `How to Make Your Own Stickers: Print, Cut and Stick (A Complete Guide)`；`ON CONFLICT (slug) DO NOTHING`（blog.go:108-109） |
| /blog 索引页 | `web/src/pages/BlogIndex.tsx`（新增）+ `web/src/routes-table.tsx:247`（`render:'static'`）+ Loader `blog.ListSummaries`（`internal/blog/blog.go:60-76`） | Loader 双侧注册：运行期 `cmd/app/renderx.go` `registerBlogLoaders`（约 :181-228），构建期 `cmd/render/main.go:164-177`；`RegisterDep("/blog", "/blog/:slug")` 文章增删连带失效索引 |
| footer 入口 | `web/src/lib/site.ts` `SITE_NAV_FOOTER` 新增 `{ to: '/blog', label: 'Blog' }` | 全站页脚内链（工单 1 的孤儿页解法之一）；BlogPost 文内另加 "More sticker guides" 回链 |
| 迁移 1019 | `cmd/app/migrations/1019_blog_demo_posts_removal.{up,down}.sql` | 见下 |
| BlogPost 渲染器 | `web/src/pages/BlogPost.tsx`（BlogBlocks）+ `web/src/lib/blogContent.ts`（markdown 子集解析：h2/h3/列表/管道表格/行内链接与加粗）+ `web/tests/blog-content.test.ts` | React 文本节点渲染，raw HTML 永不解释 |

**迁移 1019 语义**：
- **up**：`DELETE FROM blog_post WHERE slug IN ('hello-renderx', 'quickjs-inside')`——两篇中文 demo（59 词孤儿薄页，GSC 复盘 P0-1）物理删行。种子清单已同步移除（blog.go:91-96 历史注记），但 `ON CONFLICT DO NOTHING` 只插不删，存量行必须靠这条迁移删。sitemap 的 blog 枚举正是 `blog.List`（renderx.go `RegisterPaths("/blog/:slug")`），行删即不再枚举。
- **down**：把两篇 demo 原文逐字回填（`INSERT … ON CONFLICT (slug) DO NOTHING`），还原到迁移前状态。
- **不可回退点**：up 删的是**数据行**不是 schema——技术上 down 可回填，但回填正是我们要下架的东西（见 §6 回滚预案：down 实际上是反产物，回滚场景**不要跑 down**）。

### ② feat(online)：/online 承接 `create a sticker`

- `web/src/pages/OnlinePage.tsx`：正文新增节 **"Create a sticker — a single one or a whole scene"**（工单 2，目标词 create a sticker 2400/KD33）；meta description 改为 "Create a sticker or a whole 2.5D scene online for free — no sign-up. …"。title 不动（`Online Sticker Maker — Free, No Sign-up` 天然含头部词，工单 5 零成本对齐）。

### ③ feat(templates)：词面前置 + 可打印资产（并行 agent 修改中，**以工作区最终态为准**）

- `web/src/pages/TemplatePickPage.tsx`：`TEMPLATE_PICK_TITLE = 'Free Printable Sticker Templates · Sticker Scene Maker'`（54 字符）+ H1 同步换词 + 新增可打印资产区（每模板一条 `print-sheet.webp` 直链，`lib/templates.ts` `printSheetUrl()` 首个消费者）+ description 重写。
- `web/src/pages/TemplateLandingPage.tsx`：title 公式迁入导出函数 `templateLandingTitle(name)` = `` `Printable Sticker Template — Free ${name}` ``（搜索轨词形占第 1–26 字符；scene 词面经 name 保留品牌位）+ eyebrow 行 + 新增 "How to print this template" 三步段（内链 /editor?template=、/templates、/online）。
- 契约由 `web/tests/seo-titles.test.ts` 钉住（长度预算 + 词形位置）。
- 现 DB 五个模板名（data/theme-export 快照实测）：Garden Cottage / Warm Cabin / Dino Kids Room / Gingerbread House / Nativity Stable **Sticker Scene** → 详情页 title 依次为 `Printable Sticker Template — Free <名>`。

### ④ chore

- `AGENTS.md`：web 测试命令修正为 `cd web && npm test`（根目录无 package.json，`-w myproduct-web` 形态跑不了）。
- `Makefile` build 的 warm 清单：写作时点为 `--warm=/,/templates,/templates/:id,/gallery,/gallery/:id,/blog`——**`/blog/:slug` 尚未在列**。硬门槛：**Makefile 最终态必须含 `/blog/:slug`**，否则教程页无构建产物（原因与证据见 §2.3 步骤 6）。并行 agent 落地后以工作区为准复核。

---

## 2. 部署前本地检查（全部通过才许进入 §3）

### 2.1 Go 三包测试（本批改动的三个 Go 包）

- [ ] `make db-up`（本机等价：`docker run -d --name ploykit-pg -e POSTGRES_USER=pk -e POSTGRES_PASSWORD=pk -e POSTGRES_DB=pk -p 5439:5432 postgres:16-alpine`，Docker Desktop WSL 假死的处理见 runbook 记忆）
- [ ] `TEST_DATABASE_URL=postgres://pk:pk@localhost:5439/pk?sslmode=disable go test ./internal/blog/...`
      —— `TestSeedAndList` 是本批核心守卫：种子幂等、demo slug 不复活、教程文 ≥1500 词 + 结构化标记（`internal/blog/blog_test.go:53-107`）。**无 TEST_DATABASE_URL 时整文件静默 skip，不算通过**。
- [ ] `go test ./cmd/app/...` —— `routes_contract_test.go` 已扩：/blog 与 /blog/:slug 纳入 Reconcile 对账、/blog 不进 robots Disallow（:321-368 附近）
- [ ] `go test ./cmd/render/...`
- [ ]（可选兜底）`go vet ./...`

### 2.2 web vitest

- [ ] `cd web && npm test`（vitest run，include `tests/**/*.test.ts`——编辑器 + 引擎 + 本批新增 blog-content / seo-titles 全在内）

### 2.3 全链构建 + prerender（本机无 make——按当前 Makefile build 目标手工逐步执行，runbook 2026-11-12 已全链验证过此法）

以下命令在工作区根（Git Bash）直接复制执行。**变量置顶**：

```bash
export DATABASE_URL=postgres://pk:pk@127.0.0.1:5439/pk?sslmode=disable
export PUBLIC_BASE_URL=https://www.stickerscenemaker.com
```

- [ ] 步骤 0：让 dev DB 先吃到 1019 + 教程种子（**prerender 前置条件**，见坑 1）：

```bash
DATABASE_URL=$DATABASE_URL AUTH_SECRET=dev-pepper go run ./cmd/app &
sleep 8 && curl -s -o /dev/null -w '%{http_code}\n' http://localhost:8030/healthz   # 200 即迁移+种子已完成
kill %1
```
（迁移与 blog.Seed 都在启动期、listen 之前完成——`cmd/app/main.go:407-419`，日志 `migrations applied` main.go:435；seed 灌入后即可停进程。）

- [ ] 步骤 1：`node tools/sync-templates.mjs`
- [ ] 步骤 2：`node tools/write-build-date.mjs`
- [ ] 步骤 3：`cd web && npm run build && cd ..`
- [ ] 步骤 4：`node tools/inject-font-preload.mjs web/dist`（vite build 之后、prerender 之前，Makefile :61）
- [ ] 步骤 5：`go run ./cmd/themeexport -out data/theme-export`（themes 表 → JSON 快照；本批未改 themes，产出应与上一版一致）
- [ ] 步骤 6（构建主验证点）：`go run ./cmd/render prerender --warm=/,/templates,/templates/:id,/gallery,/gallery/:id,/blog,/blog/:slug`

  逐项核对 prerender 日志：
  - [ ] `prerender done pages=20`（20 = `/` + `/templates` + 5×`/templates/:id` + `/gallery` + 2×`/gallery/:id` + `/online` `/pricing` `/privacy` `/terms` `/docs` `/about` + `/blog` + `/blog/how-to-make-your-own-stickers` + `/login` `/register`；由 routes-table 全部 `render:'static'` 路由 + 注册表 Paths 枚举推导）
  - [ ] page 列表同时含 `/blog` 与 `/blog/how-to-make-your-own-stickers`
  - [ ] **日志中不得出现 `prerender skipped: route has a Loader but is not in the --warm list`**——出现即 warm 清单漏了对应路由（ploykit v0.29.0 `platform/renderx/prerender.go:306-341`：带 Loader 的 static 路由不在 warm 清单 = 构建期跳过、只在首访运行期渲染，**没有构建产物也没有构建期 SEO 体检**）
  - [ ] `SEO 体检通过 pages=20`，且 missing_description / missing_canonical / duplicate_canonical 皆 0（missing_title 缺失会直接 exit 1 拦构建；其余三类是告警，非 0 时逐条核对再放行）
- [ ] 步骤 7：`node tools/precompress.mjs web/dist`
- [ ] 步骤 8：`rm -rf cmd/app/frontend && cp -r web/dist cmd/app/frontend && touch cmd/app/frontend/.placeholder`（禁区目录，只许构建链写入）
- [ ] 步骤 9（本地烟测，可选）：`CGO_ENABLED=0 go build -o app.exe ./cmd/app && DATABASE_URL=$DATABASE_URL AUTH_SECRET=dev-pepper ADDR=:8080 ./app.exe &` 后 `curl -s http://localhost:8080/blog | grep -o '<title>[^<]*</title>'` 与教程 slug 页 200——**不要带 PUBLIC_BASE_URL 本地起服**（P0-3 生产门槛：PUBLIC_BASE_URL 已设则缺 HIAPI_API_KEY 拒绝启动，`cmd/app/main.go:209-214, 1290-1294`）；ADDR 显式给 8080（main.go:1683 缺省是 8030，避免与 dev 惯例混淆）。完则 kill。
- [ ] 步骤 10（正式产物）：`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o app-linux ./cmd/app`（⚠️ 默认产物是 Windows PE，服务器是 Linux——runbook 铁律；产物名 `app-linux` 与服务器路径 `/opt/stickerscene/bin/app` 见 §3）

### 2.4 提交纪律

- [ ] 四块内容 + 本清单入库（commit 后再部署；二进制对应的 commit SHA 记进 §3 的部署记录行）

---

## 3. 部署命令序列（目标：ubuntu@43.166.250.146）

服务器事实（全部来自 runbook 记忆 `sticker-scene-deploy-runbook.md`，2026-11-10 实操验证；`site-launch-visual-refresh-plan.md` 补充端口）：SSH `ubuntu@43.166.250.146`（`~/.ssh/id_ed25519` 免密，**不是** lanhua-key.pem）· sudo NOPASSWD · systemd 服务 `stickerscene.service` · ExecStart `/opt/stickerscene/bin/app` · env 文件 `/opt/stickerscene/stickerscene.env`（root:600）· 服务监听 **127.0.0.1:8070**（env ADDR；**勿探 8030**——8030 是本地 dev 端口）· Caddy 前置终结 TLS · 服务器**不留 prerender 快照**（已 embed 进二进制），只 ship 单文件。部署时顺手 `systemctl cat stickerscene` 确认 unit 未漂移（如有出入以输出为准，勿凭记忆改服务配置）。

### 3.1 上传与原子替换

```bash
# 本地（Git Bash，工作区根）
scp -i ~/.ssh/id_ed25519 app-linux ubuntu@43.166.250.146:/opt/stickerscene/bin/app.new

# 服务器
ssh ubuntu@43.166.250.146
chmod +x /opt/stickerscene/bin/app.new
sudo cp -a /opt/stickerscene/bin/app /opt/stickerscene/bin/app.prev-20261114   # 回滚锚点，务必先做
sudo mv /opt/stickerscene/bin/app.new /opt/stickerscene/bin/app                # 原子替换
sudo systemctl restart stickerscene
```

### 3.2 迁移 1019 与 blog 种子何时应用（查证结论）

**都是新二进制重启（systemctl restart）时自动应用，listen 之前，无任何手动 DB 步骤：**

- 产品迁移启动期自动应用：`cmd/app/main.go:126-127`（`//go:embed migrations/*.sql`）→ `main.go:411-414` `pgmigrate.Up(ctx, pool, productMigrations, "migrations")`，失败 `os.Exit(1)`（= 服务起不来，systemd 显示 failed，不会带旧数据静默服务）。框架迁移同法 `main.go:407-410`。listen 在其后：`main.go:1683-1691`。
- blog 教程种子启动期自动灌入：`main.go:416-419` `blog.Seed(ctx, pool)`（紧随迁移、先于 listen；失败同样拒绝启动）→ `internal/blog/blog.go:97-115`，`INSERT … ON CONFLICT (slug) DO NOTHING`。
- **themes 不需要重种子**。证据链：① 本批 `git status` 对 `assets/`、`internal/theme/`、`tools/sync-templates.mjs`、`web/public/templates/` 全部零改动（主题资产 JSON 一个字节没动）；② 主题种子每次启动照跑但幂等无操作——`main.go:1311-1320`（`SeedBuiltinFromDir`，"ON CONFLICT DO NOTHING——DB 即真源，重启不改写已存在行"）；③ runbook 记忆：重种子仅在"资产 JSON 变更后"需要（`DELETE FROM themes WHERE source='builtin'` 再 boot）——本批不满足触发条件。结论：**restart 即完成全部数据面动作，无额外 DB 命令**。

### 3.3 重启后服务器侧即验

```bash
sudo journalctl -u stickerscene -n 60 --no-pager | grep -E "migrations applied|listening|ERROR"
# 期望两行：migrations applied（main.go:435）+ listening addr=127.0.0.1:8070（main.go:1686）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8070/healthz          # 200（注意端口是 8070）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8070/readyz           # 200（db+workers 探针）
```

---

## 4. 部署后线上验证清单（逐条 curl，全部通过才算上线完成）

> 营销页缓存 `max-age=60, SWR=300`（runbook）：刚部署完若有旧缓存，等 ≤60s 或加随机 query 重试。所有命令从本地 Git Bash 直接跑（经 Caddy 走公网 443）。

- [ ] 健康面：
```bash
curl -sS -o /dev/null -w '%{http_code}\n' https://www.stickerscenemaker.com/healthz    # 200
curl -sS -o /dev/null -w '%{http_code}\n' https://www.stickerscenemaker.com/readyz     # 200
```
- [ ] /blog 索引页 200 + title + 预渲染 tier：
```bash
curl -sS https://www.stickerscenemaker.com/blog | grep -o '<title>[^<]*</title>'
# 期望：Blog — DIY Sticker Guides & Tutorials · Sticker Scene Maker
curl -sSI https://www.stickerscenemaker.com/blog | grep -i 'x-renderx-tier\|HTTP/'
# 期望 X-Renderx-Tier: embed（预渲染产物在位；若是其它 tier 值 = warm 清单漏了 /blog，回 §2.3 步骤 6）
```
- [ ] 教程页 200 + title + 词数 + canonical：
```bash
curl -sS -o /dev/null -w '%{http_code}\n' https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers   # 200
curl -sS https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers | grep -o '<title>[^<]*</title>'
# 期望：How to Make Your Own Stickers: Print, Cut and Stick (A Complete Guide)
curl -sS https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers | grep -o '<link rel="canonical"[^>]*>'
# 期望含 https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers
curl -sS https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers \
  | perl -0pe 's/<script\b.*?<\/script>//gs; s/<style\b.*?<\/style>//gs; s/<[^>]+>/ /g' | wc -w
# 期望 ≥1500（源文 2197 词；rendered 文本近似值，显著低于 1500 = 教程正文没渲出来）
curl -sSI https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers | grep -i x-renderx-tier   # embed（前提 warm 含 /blog/:slug）
```
- [ ] /templates 新 title + H1 + 资产直链区：
```bash
curl -sS https://www.stickerscenemaker.com/templates | grep -o '<title>[^<]*</title>'
# 期望：Free Printable Sticker Templates · Sticker Scene Maker
curl -sS https://www.stickerscenemaker.com/templates | grep -o 'Grab a printable sticker template sheet'
curl -sS https://www.stickerscenemaker.com/templates | grep -oE '/templates/[a-z_0-9]+/print-sheet\.webp' | sort -u
# 期望 5 条（room_shell_A/room_shell_B/room_shell_dino/room_shell_gingerbread/room_shell_nativity）
curl -sS -o /dev/null -w '%{http_code}\n' https://www.stickerscenemaker.com/templates/room_shell_A/print-sheet.webp   # 200
```
- [ ] /online 新节 + 新 description：
```bash
curl -sS https://www.stickerscenemaker.com/online | grep -o 'Create a sticker — a single one or a whole scene'
curl -sS https://www.stickerscenemaker.com/online | grep -o '<meta name="description"[^>]*>'
# 期望 description 以 "Create a sticker or a whole 2.5D scene online for free" 起手
```
- [ ] sitemap.xml：含 /blog 与教程 slug，**不含**两篇 demo；总数核对：
```bash
curl -sS https://www.stickerscenemaker.com/sitemap.xml | grep -c '<loc>'    # 期望 20（20 − 2 demo + /blog 索引 + 教程页）
curl -sS https://www.stickerscenemaker.com/sitemap.xml | grep -c '/blog/how-to-make-your-own-stickers'   # ≥1
curl -sS https://www.stickerscenemaker.com/sitemap.xml | grep -c '/blog</loc>'                           # ≥1（索引页在列）
curl -sS https://www.stickerscenemaker.com/sitemap.xml | grep -cE 'hello-renderx|quickjs-inside'         # 0（迁移 1019 生效的直接读数）
```
- [ ] robots.txt：Sitemap 指针在位、/blog 未被 Disallow：
```bash
curl -sS https://www.stickerscenemaker.com/robots.txt
# 期望含 Sitemap: https://www.stickerscenemaker.com/sitemap.xml；
# Disallow 清单 = /api/ /uploads/ /app /account /settings /admin /dev/ /editor（cmd/app/renderx.go:26），不得出现 /blog
```
- [ ] 两个模板详情页新 title 公式：
```bash
curl -sS https://www.stickerscenemaker.com/templates/room_shell_A | grep -o '<title>[^<]*</title>'
# 期望：Printable Sticker Template — Free Garden Cottage Sticker Scene
curl -sS https://www.stickerscenemaker.com/templates/room_shell_nativity | grep -o '<title>[^<]*</title>'
# 期望：Printable Sticker Template — Free Nativity Stable Sticker Scene
curl -sS https://www.stickerscenemaker.com/templates/room_shell_nativity | grep -o 'How to print this template'
```
- [ ] 回归抽检（改动未波及面）：`/` 与 `/gallery` 200 且 `X-Renderx-Tier: embed`；`/editor` 壳页 `Cache-Control: no-cache`（runbook 验证口径）。

---

## 5. GSC 动作（上线验证清单通过后立即做）

1. **重新提交 sitemap**：GSC → 站点 `stickerscenemaker.com` → 索引 → 站点地图 → 重新提交 `https://www.stickerscenemaker.com/sitemap.xml`（sitemap 内容变了：−2 demo、+索引页、+教程页）。
2. **对教程页"请求编入索引"**：GSC 顶栏 URL 检查 → 输入 `https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers` → 请求编入索引。/blog 索引页与 /templates、/online 新节靠 sitemap + 内链自然重抓即可（footer 入口 + BlogPost 回链 + /templates 资产区已构成内链网）。
3. **验证口径**（引用 `docs/seo-page-plan-2026-11-14.md` §4）：**发版后 28 天看 GSC**——工单 1/2/3 的目标词（how to make your own stickers / create a sticker / sticker template 族）展示从 0 起爬；模板详情页只看社媒轨指标，搜索展示涨跌不作为该轨依据。期间不要依单日数据调标题（`docs/seo-review-2026-11-14.md` §4 同口径）。
4. 顺手核对 GSC「索引编制 → 页面」报告里 hello-renderx / quickjs-inside 开始退场（P0-1 收口证据）。

---

## 6. 回滚预案

### 6.1 二进制回滚（第一选择，已备锚点）

```bash
ssh ubuntu@43.166.250.146
sudo cp -a /opt/stickerscene/bin/app.prev-20261114 /opt/stickerscene/bin/app
sudo systemctl restart stickerscene
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8070/healthz
```

**旧二进制兼容性（查证）**：pgmigrate.Up 只遍历自己 embed FS 里的版本号、对已记账版本一律跳过（ploykit v0.29.0 `platform/pgmigrate/migrate.go:162-196`；FS 里没有的已应用版本只在 `Status` 里标 orphan）。1019 只删数据行不加 schema，旧二进制启动无感。**回滚不需要跑任何迁移 down。**

### 6.2 迁移 1019 down 是否要跑——**不要**，两个原因

1. **跑 down 复活 demo 行**：down 逐字回填 hello-renderx / quickjs-inside（`1019_blog_demo_posts_removal.down.sql`）。sitemap 由运行期 DB 枚举（`cmd/app/renderx.go:123` SitemapHandler ← blog.List），行一回来薄页立即重新进 sitemap——正是本批要修的 P0。
2. **回滚旧二进制时 down 是冗余且无效的**：旧二进制的 blog.Seed 清单里仍含两篇 demo（`git show HEAD:internal/blog/blog.go` Seed 函数），每次启动 ON CONFLICT DO NOTHING 都会把被删的行**再插回来**。即：只要旧二进制在跑，demo 复活是既成事实，down 不 down 都一样。

**结论**：二进制回滚 = 接受 P0-1 临时回潮（薄页回 sitemap，SEO 回退但无功能故障，教程页旧二进制也能伺服——/blog/:slug 路由旧版已有）；**不要执行 1019 down**（产品迁移无 CLI，down 本就要手工 psql，更没理由做）。恢复正确状态的办法是修复触发回滚的问题后重新部署新二进制：新二进制启动时迁移账面已含 1019（up 幂等跳过），但**被旧 seed 复活的 demo 行不会被再次删除**——需要一次性手工清理：`DELETE FROM blog_post WHERE slug IN ('hello-renderx','quickjs-inside');`（或给 1019 加"删行"补丁迁移再上）。此点写进 §7 风险。

### 6.3 静态资产缓存

- 营销 HTML `max-age=60, SWR=300`：回滚后旧 HTML 引用旧哈希资产，新二进制 embed 里没有 → ≤60s 窗口内可能短暂 404 个别 hashed 资源，SWR 窗口后自愈；无需清 Caddy 缓存（Caddy 只做 TLS/HTTP2 终结，无应用层缓存——runbook）。
- 前端产物随二进制 embed（服务器不留 dist），回滚即整体回到旧资产集，无需单独处理 `/templates/*/print-sheet.webp`（公开静态文件，回滚前后都在）。

---

## 7. 风险与注意

1. **生产监听 127.0.0.1:8070，勿探 8030**（8030 是本地 dev 端口；来源：记忆 `site-launch-visual-refresh-plan.md`"服务监听 127.0.0.1:8070, env ADDR"；主 runbook 记忆未记端口值，最终以 `/opt/stickerscene/stickerscene.env` 的 ADDR 为准——服务器侧验证命令一律用 8070，错了再查 env）。
2. **迁移不可逆点**：1019 up 物理删两行数据。down 文件存在且内容完整（逐字回填），但语义上是反产物（§6.2）。任何"想恢复 demo 文"的场景都应走 git 历史而非 down 迁移。
3. **seed 修订语义**：`blog.Seed` ON CONFLICT DO NOTHING（`internal/blog/blog.go:108-109`）——**教程文生产首灌之后，改 `internal/blog/content/*.md` 不会更新线上内容**（blog.go:91-96 注释明示：内容修订走新 slug 或显式迁移）。本次上线前把教程文定稿；后续修订要么换 slug 要么写删改迁移。
4. **prerender warm 清单是硬门槛**：`/blog/:slug` 不在 `--warm` 里 = 教程页无构建产物、构建期 SEO 体检不覆盖、首访运行期渲染（ploykit v0.29.0 `renderx/prerender.go:306-341` skip 逻辑）。验收信号：prerender 日志 pages=20 且 page 列表含教程 slug、无 "prerender skipped" 行；线上 `X-Renderx-Tier: embed`。写作时点 Makefile 只有 `/blog`——**并行 agent 落地后复核**。
5. **prerender 现在需要 DATABASE_URL**（新坑）：blog 两页 Loader 直连 DB（`cmd/render/main.go:133-177, 405-424`），缺省回落端口 **5437**，而 dev DB 在 **5439**——不带 DATABASE_URL 跑 prerender 会报"数据库连接（--warm 预热需要 DATABASE_URL）"硬失败。2026-11-12 的 runbook 链没这步依赖（那版 warm 无 blog）。§2.3 顶部 export 已覆盖。
6. **prerender 的 DB 前置状态**：构建机 dev DB 必须先应用 1019 + 教程种子（§2.3 步骤 0 起一次后端），否则 /blog/:slug Paths 枚举到旧数据（可能枚举出两篇 demo 或空列表）。
7. **回滚会复活 demo 文**（§6.2）：旧二进制 seed 每次启动重插两行。重新部署新二进制后须手工补一次 DELETE（§6.2 结论）。
8. **本批未修的已知问题**（GSC 复盘遗留，勿误认为本批回归）：`/login`、`/register` 仍在 sitemap（P0-2）；BlogPost 页 `ogSiteName` 仍是 'MyProduct'（历史残留，非本批范围）。
9. **goproxy/sumdb 延迟**：若部署前拉新依赖（本批 ploykit 已在 v0.29.0，无需拉新），goproxy.cn 对新 push 的 tag 有分钟级延迟，404 等 ~1min 重试（runbook）。
10. **【2026-11-14 实战教训】中断的 scp 会留僵尸 sftp-server → ETXTBSY crash-loop**：跨境链路对大文件上传有定点 RST（两次都在 13,317,120 字节断）。第一次 scp 中断后，服务器侧 sftp-server 仍以**写模式**持着 `app.new` 的 inode；后续 `cp+mv` 把这个仍被写句柄占着的 inode 改名成 `app`，systemd 每次 exec 都报 `Text file busy`（203/EXEC）crash-loop，**生产全停**。修法：`sudo fuser -v /opt/stickerscene/bin/app` 找持有者 → `sudo fuser -k` → restart。预防：**大文件上传后（尤其经历过中断的），替换前必查 `fuser -v` 无写持有者**。
11. **【2026-11-14 实战教训】跨境上传走 gzip+split 分片**：99MB 二进制直传必被 RST。`gzip -9`（97MB→54MB）→ `split -b 12M` → 逐片 scp（带重试循环，本例 5 片中 3 片首轮被断、重试全过）→ 服务器 `cat` 重组 → `md5sum` 双侧核对 → `gunzip -t` 完整性 → 再替换。
12. **【2026-11-14 实战教训】GSC URL 检查框的键入必须"清空+一次"**：`page_type` 超时的调用**流已部分送达**——同一 URL 打了三遍，GSC 把三倍拼接串当受检 URL，Google 实抓拼接路径得 404，导致"Indexing request rejected"假阴性（站点本身 200）。判别方法：提交前 `evaluate_script` 读输入框 value 确认只有一份；服务器日志里 path 重复拼接即此病。重试后 "Indexing requested" 正常过。
13. **【新增主题上架的隐藏步骤】服务器盘上必须有种子 JSON**：种子读的是**服务器磁盘** `assets/templates/<id>/{template.json, project.template.json}`（`main.go` SeedBuiltinFromDir），而贴纸 blob 走 embed——只发新二进制会得到 `seeds=5`（新主题行永远不入库，落地页 404）。完整步骤：`sudo mkdir -p /opt/stickerscene/assets/templates/<id> && sudo chown ubuntu:ubuntu …`（/opt root 属主，直 mkdir 会 Permission denied）→ scp 两份 JSON → restart → 日志验证 `seeds applied … seeds=6`。blob 静态文件（shell/pack/print-sheet 等）已随 `web/public` 进 embed，无需单独传。
14. **【坑】/opt 下 `chmod` 偶发 EPERM（瞬态）**：本批首次 chmod +x 报 "Operation not permitted"，原样重试即成功；另注意替换链必须用 `&&` 串联——本次 `;` 链里 chmod 失败后 mv 照跑，把**无执行位**的二进制换上线，服务又 crash-loop 一轮（二次 chmod + restart 恢复）。铁律：替换四步（cp/chmod/fuser 校验/mv）一律 `&&`，mv 前看 chmod 真的成功。

---

## 附：本清单写作时的查证基线

- 工作区 git 状态：本批 13 个修改文件 + 新增（1019 迁移、internal/blog/content/、blog_test.go、BlogIndex.tsx、blogContent.ts、blog-content/seo-titles 测试等）均未提交——部署前 commit（§2.4）。
- 依赖：`github.com/haozing/ploykit v0.29.0`（go.mod:7）。
- 教程文词数：`wc -w internal/blog/content/how-to-make-your-own-stickers.md` = 2197。
- 五模板名实测自 `data/theme-export/*/template.json` 的 name 字段。
- 预渲染页数推导：routes-table.tsx 全部 `render:'static'` 路由 × Paths 枚举（/templates/:id=5、/gallery/:id=2、/blog/:slug=1）= 20。
