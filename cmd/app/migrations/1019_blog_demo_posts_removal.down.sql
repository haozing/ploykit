-- 回填两篇 demo 原文（逐字取自移除前的 internal/blog/blog.go 种子，保证
-- down 可还原到本迁移之前的状态）。
INSERT INTO blog_post (slug, title, excerpt, content) VALUES
(
  'hello-renderx',
  '标记 static，得到完整 HTML',
  '在 routes.tsx 里给路由标上 render: ''static''，Go 侧注册一个 Loader——爬虫和用户拿到的就是带 <title> 与正文的服务端渲染 HTML，单二进制直出。',
  'ploykit 渲染层把『静态化』收敛成路由表里的一行配置：/blog/:slug 标记 render: ''static''，Go 侧注册 blog.BySlug 取数，其余交给框架。

构建期（cmd/render prerender）用 esbuild 把 entry-server.tsx 打成单文件 IIFE，喂进内嵌的 QuickJS 沙箱（wazero，零 CGo）渲染成 HTML；无 Loader 的页面（如首页）直接预渲染进 embed，有 Loader 的页面运行期按需渲染并落分层缓存。

你此刻看到的这篇页面，就是运行期现场渲染的产物：响应里有 <title>（useSEO 注入）、article 正文、__PLOYKIT_PROPS__ props script 和 hydrate 入口——零 Node 进程。'
),
(
  'quickjs-inside',
  '单二进制里的 QuickJS',
  '渲染引擎是 vendor 进 platform/renderx 的 QuickJS（wazero 移植）：启动 ~7ms、求值 ~53ms、单页渲染 ~1ms——CGO_ENABLED=0 之下唯一的单二进制 SSR 方案。',
  '为什么不用 Node sidecar：部署模型要求『make build 产出一个 app.exe』，进程内渲染是硬约束。

M0 三候选实测定版 Gaurav-Gosain/quickjs（buke API 的 wazero 移植）：内存上限有效、零 CGo、渲染 1.0ms median；fork 补了槽位泄漏/64KB 截断/ForceClose 三个补丁。

沙箱不注入 fetch/window/document——页面渲染期摸 window 会在构建期预渲染时爆炸（A1 断言），永不静默给爬虫发空页。数据一律走 Go Loader，渲染是 (组件, props) → HTML 的纯函数。'
)
ON CONFLICT (slug) DO NOTHING;
