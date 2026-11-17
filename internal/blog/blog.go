package blog

import (
	"context"
	"embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// content 持有长文教程的正文真源（markdown 子集，渲染契约见
// web/src/lib/blogContent.ts —— h2/h3、列表、管道表格、行内链接与加粗）。
// 正文走文件而不是 Go 字符串切片：千词级内容在 .md 里可读、可 diff、可独立
// 评审；种子机制（下方 Seed，ON CONFLICT DO NOTHING）仍是唯一的写入路径，
// embed 只是把内容装进二进制的搬运方式（与 migrations.FS/frontendFS 同谱）。
//
//go:embed content/*.md
var content embed.FS

type Post struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// Summary 是列表页（/blog 索引）需要的行投影：不带正文——索引页不渲染
// content，没必要把它从 DB 搬进 props。
type Summary struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	CreatedAt time.Time `json:"created_at"`
}

const cols = `slug, title, excerpt, content, created_at`

func List(ctx context.Context, pool *pgxpool.Pool) ([]Post, error) {
	rows, err := pool.Query(ctx, `SELECT `+cols+` FROM blog_post ORDER BY created_at DESC, slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Post
	for rows.Next() {
		var p Post
		if err := rows.Scan(&p.Slug, &p.Title, &p.Excerpt, &p.Content, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListSummaries 是 /blog 索引 Loader 的数据源：与 List 同排序，只投影列表
// 页消费的四列。renderx.go 与 cmd/render 双侧注册 /blog Loader 时共用。
func ListSummaries(ctx context.Context, pool *pgxpool.Pool) ([]Summary, error) {
	rows, err := pool.Query(ctx,
		`SELECT slug, title, excerpt, created_at FROM blog_post ORDER BY created_at DESC, slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Summary
	for rows.Next() {
		var s Summary
		if err := rows.Scan(&s.Slug, &s.Title, &s.Excerpt, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func BySlug(ctx context.Context, pool *pgxpool.Pool, slug string) (Post, bool, error) {
	var p Post
	err := pool.QueryRow(ctx, `SELECT `+cols+` FROM blog_post WHERE slug = $1`, slug).
		Scan(&p.Slug, &p.Title, &p.Excerpt, &p.Content, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, false, nil
	}
	if err != nil {
		return Post{}, false, err
	}
	return p, true, nil
}

// Seed 把声明式内容灌进 blog_post（幂等：内容与库内一致时不写库；有差异时
// UPDATE 现存的 slug，created_at 保留不动）。
//
// 2026-11-17 语义变更（此前是 ON CONFLICT DO NOTHING）：DO NOTHING 意味着
// 改 internal/blog/content/*.md 对已上线的行**完全无效**——.md 从「真源」
// 退化成「首灌快照」，任何文案修订都得写迁移或换 slug。产品没有管理端，
// 也不打算有，那条保护保护的是一个不存在的写入方，反而制造了「改了不生效」
// 的静默陷阱。现在 .md 重新是唯一真源：改文件 → 重启进程 → DB 跟随。
// 显式迁移仍然是**删除**文章的唯一路径（种子只插/改自己清单里的 slug，
// 从不移除未列出的行）。
//
// 历史注记：这里曾种子过两篇中文框架自述 demo（hello-renderx、
// quickjs-inside，GSC 复盘判为孤儿薄页）。种子清单已删，但本函数只插不删——
// 存量 DB 里那两行由迁移 1019 负责移除（含 down 回填）。
//
// 返回值是本轮**真实变更**（新插或内容真改）的 slug 清单，供调用方做
// IndexNow 推送（cmd/app main.go：发布=改 .md+重新部署=启动期 Seed）——
// 无变更的例行重启返回空清单，天然零推送、不打扰引擎。
func Seed(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	type seedPost struct {
		slug, title, excerpt string
	}
	// excerpt ≤155 字符是 SEO description 预算；改文案时同步守住（blog_test.go
	// 有断言）。标题/H1/正文现在都可以随 .md 修订生效。
	seeds := []seedPost{
		{
			slug:    "how-to-make-your-own-stickers",
			title:   "How to Make Your Own Stickers: Print, Cut and Stick (A Complete Guide)",
			excerpt: "How to make your own stickers at home with a regular printer: pick the sticker paper, print the sheet, cut it four ways, and dodge the classic mistakes.",
		},
		{
			// nativity/popsicle 手工族（docs/research-nativity-popsicle-cluster-2026-11-16.md）：
			// 主词 popsicle stick nativity scene（US 110/KD13），SERP 全手工博客
			// 形态（材料清单+分步+变体+FAQ）。差异化 = 人物来自可打印模板而非手绘
			// （"Don't draw the figures — print them"）。cta 内嵌材料清单与 Step 1：
			// /templates/room_shell_nativity + print-sheet 直链（部署即公开 URL）。
			slug:    "popsicle-stick-nativity-scene",
			title:   "Popsicle Stick Nativity Scene — Free Printable Template",
			excerpt: "Build a popsicle stick nativity scene from a free printable template: print, cut, glue to craft sticks, and set the stable on the mantel.",
		},
	}
	var firstErr error
	var changed []string
	for _, s := range seeds {
		body, err := content.ReadFile("content/" + s.slug + ".md")
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		// WHERE：只有三列真变了才写库。无变化的例行重启不产生写放大与
		// WAL 抖动，也让「二次 Seed 幂等」在测试里可断言（rows affected == 0）。
		// RowsAffected：新插=1、真改=1、无变化=0——>0 即进 changed 清单。
		tag, err := pool.Exec(ctx,
			`INSERT INTO blog_post (slug, title, excerpt, content) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (slug) DO UPDATE
			   SET title = EXCLUDED.title,
			       excerpt = EXCLUDED.excerpt,
			       content = EXCLUDED.content
			   WHERE blog_post.title IS DISTINCT FROM EXCLUDED.title
			      OR blog_post.excerpt IS DISTINCT FROM EXCLUDED.excerpt
			      OR blog_post.content IS DISTINCT FROM EXCLUDED.content`,
			s.slug, s.title, s.excerpt, string(body),
		)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if tag.RowsAffected() > 0 {
			changed = append(changed, s.slug)
		}
	}
	return changed, firstErr
}
