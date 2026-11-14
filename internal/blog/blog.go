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

// Seed 把声明式内容灌进 blog_post（幂等：已存在的 slug 不覆盖——线上手改
// 的标题/摘要不会被启动回滚；内容修订走新 slug 或显式迁移）。
//
// 历史注记：这里曾种子过两篇中文框架自述 demo（hello-renderx、
// quickjs-inside，GSC 复盘判为孤儿薄页）。种子清单已删，但 ON CONFLICT DO
// NOTHING 只插不删——存量 DB 里那两行由迁移 1019 负责移除（含 down 回填）。
func Seed(ctx context.Context, pool *pgxpool.Pool) error {
	const (
		tutorialSlug    = "how-to-make-your-own-stickers"
		tutorialTitle   = "How to Make Your Own Stickers: Print, Cut and Stick (A Complete Guide)"
		tutorialExcerpt = "How to make your own stickers at home with a regular printer: pick the sticker paper, print the sheet, cut it four ways, and dodge the classic mistakes."
	)
	tutorial, err := content.ReadFile("content/" + tutorialSlug + ".md")
	if err != nil {
		return err
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO blog_post (slug, title, excerpt, content) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (slug) DO NOTHING`,
		tutorialSlug, tutorialTitle, tutorialExcerpt, string(tutorial),
	); err != nil {
		return err
	}
	return nil
}
