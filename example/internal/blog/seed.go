package blog

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Seed inserts the two demo posts once. It is idempotent on (lang, slug):
// re-running never overwrites an edited post. Tags are ASCII slugs because
// tag archive URLs are path segments and renderx path params are ASCII-only.
func Seed(ctx context.Context, pool *pgxpool.Pool) error {
	posts := []struct {
		slug, title, excerpt, seoTitle, keywords string
		tags                                     []string
		content                                  string
	}{
		{
			slug:     "hello-renderx",
			title:    "标记 static，得到完整 HTML",
			seoTitle: "renderx：标记 static 得到完整 HTML",
			keywords: "renderx,ssr,静态页面",
			tags:     []string{"renderx", "ssr"},
			excerpt: "在 routes.tsx 里给路由标上 render: 'static'，Go 侧注册一个 Loader——" +
				"爬虫和用户拿到的就是带 <title> 与正文的服务端渲染 HTML，单二进制直出。",
			content: "ploykit 渲染层把『静态化』收敛成路由表里的一行配置：`/blog/:slug` 标记 `render: 'static'`，" +
				"Go 侧注册 `blog.BySlug` 取数，其余交给框架。\n\n" +
				"构建期（`cmd/render prerender`）用 esbuild 把 `entry-server.tsx` 打成单文件 IIFE，" +
				"喂进内嵌的 QuickJS 沙箱（wazero，零 CGo）渲染成 HTML；无 Loader 的页面（如首页）直接预渲染进 embed，" +
				"有 Loader 的页面运行期按需渲染并落分层缓存。\n\n" +
				"你此刻看到的这篇页面，就是运行期现场渲染的产物：响应里有 `<title>`（useSEO 注入）、" +
				"article 正文、`__PLOYKIT_PROPS__` props script 和 hydrate 入口——零 Node 进程。",
		},
		{
			slug:     "quickjs-inside",
			title:    "单二进制里的 QuickJS",
			seoTitle: "QuickJS in a single binary",
			keywords: "quickjs,wazero,ssr",
			tags:     []string{"renderx", "quickjs"},
			excerpt: "渲染引擎是 vendor 进 platform/renderx 的 QuickJS（wazero 移植）：启动 ~7ms、求值 ~53ms、" +
				"单页渲染 ~1ms——CGO_ENABLED=0 之下唯一的单二进制 SSR 方案。",
			content: "为什么不用 Node sidecar：部署模型要求『make build 产出一个 app.exe』，进程内渲染是硬约束。\n\n" +
				"M0 三候选实测定版 Gaurav-Gosain/quickjs（buke API 的 wazero 移植）：内存上限有效、" +
				"零 CGo、渲染 1.0ms median；fork 补了槽位泄漏/64KB 截断/ForceClose 三个补丁。\n\n" +
				"沙箱不注入 `fetch/window/document`——页面渲染期摸 `window` 会在构建期预渲染时爆炸（A1 断言），" +
				"永不静默给爬虫发空页。数据一律走 Go Loader，渲染是 (组件, props) → HTML 的纯函数。",
		},
	}
	for _, p := range posts {
		// Only rows that are still untouched seeds get tags/SEO filled in
		// (legacy databases from before 1016 are marked source='seed' by the
		// migration): once an admin edits tags, seo_title or the cover, the
		// WHERE stops matching and every restart leaves the post alone.
		if _, err := pool.Exec(ctx,
			`INSERT INTO blog_post
			 (slug, title, excerpt, content, status, published_at, description,
			  seo_title, keywords, tags, body_format, lang, source, updated_at)
			 VALUES ($1,$2,$3,$4,'published',now(),$3,$5,$6,$7,'markdown','zh-CN','seed',now())
			 ON CONFLICT (lang, slug) DO UPDATE
			   SET tags = EXCLUDED.tags,
			       seo_title = EXCLUDED.seo_title,
			       description = EXCLUDED.description,
			       cover_url = EXCLUDED.cover_url
			   WHERE blog_post.source = 'seed' AND blog_post.tags = '{}'
			     AND blog_post.seo_title = '' AND blog_post.cover_url = ''`,
			p.slug, p.title, p.excerpt, p.content, p.seoTitle, p.keywords, p.tags,
		); err != nil {
			return err
		}
	}
	return nil
}
