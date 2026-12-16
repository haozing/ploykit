package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/platform/renderx"
	"myproduct/internal/blog"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 || os.Args[1] != "prerender" {
		fmt.Fprintf(os.Stderr, "用法: %s prerender [--warm=/blog/:slug,...]\n", os.Args[0])
		os.Exit(2)
	}
	var warm []string
	for _, arg := range os.Args[2:] {
		const flag = "--warm="
		if !strings.HasPrefix(arg, flag) {
			fmt.Fprintf(os.Stderr, "未知参数 %q\n", arg)
			os.Exit(2)
		}
		for _, p := range strings.Split(strings.TrimPrefix(arg, flag), ",") {
			if p = strings.TrimSpace(p); p != "" {
				warm = append(warm, p)
			}
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		log.Error("getwd", "err", err)
		os.Exit(1)
	}
	siteLanguage := siteLang()
	defaultLang := blogDefaultLang()

	err = app.Prerender(ctx, app.PrerenderConfig{
		WebDir:      filepath.Join(wd, "web"),
		PackagesDir: filepath.Join(wd, "..", "packages"),
		BaseURL:     os.Getenv("PUBLIC_BASE_URL"),
		Lang:        siteLanguage,
		LangFor:     blogLangFor(defaultLang, siteLanguage),
		Warm:        warm,
		Log:         log,
		Register: func(reg *renderx.Registry, baseURL string) error {
			blog.RegisterRoutes(reg, db, blog.RouteOptions{
				DefaultLang: defaultLang,
				SiteLang:    siteLanguage,
				SiteURL:     baseURL,
				PageSize:    12,
			})
			return nil
		},
	})
	if err != nil {
		os.Exit(1)
	}
}

var (
	dbOnce sync.Once
	dbPool *pgxpool.Pool
	dbErr  error
)

func db(ctx context.Context) (*pgxpool.Pool, error) {
	dbOnce.Do(func() {
		url := os.Getenv("DATABASE_URL")
		if url == "" {
			url = "postgres://pk:pk@localhost:5437/pk?sslmode=disable"
		}
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		p, err := pgxpool.New(pingCtx, url)
		if err == nil {
			err = p.Ping(pingCtx)
		}
		if err != nil {
			dbErr = fmt.Errorf("数据库连接（--warm 预热需要 DATABASE_URL）: %w", err)
			return
		}
		dbPool = p
	})
	return dbPool, dbErr
}

func siteLang() string {
	lang := blog.NormalizeLang(envOr("SITE_LANG", "zh-CN"))
	if !blog.ValidLang(lang) {
		slog.Warn("SITE_LANG 非法，回落到 zh-CN", "value", lang)
		return "zh-CN"
	}
	return lang
}

func blogDefaultLang() string {
	lang := blog.NormalizeLang(envOr("BLOG_DEFAULT_LANG", siteLang()))
	if !blog.ValidLang(lang) {
		slog.Warn("BLOG_DEFAULT_LANG 非法，回落到站点语言", "value", lang)
		return siteLang()
	}
	return lang
}

// blogLangFor picks <html lang> per path: a language-prefixed blog page uses
// its own language, an unprefixed blog page uses BLOG_DEFAULT_LANG, and every
// non-blog page keeps SITE_LANG.
func blogLangFor(defaultLang, site string) func(string) string {
	return func(path string) string {
		const prefix = "/blog/lang/"
		if strings.HasPrefix(path, prefix) {
			rest := strings.TrimPrefix(path, prefix)
			if i := strings.IndexByte(rest, '/'); i > 0 {
				if lang := rest[:i]; blog.ValidLang(lang) {
					return lang
				}
			} else if blog.ValidLang(rest) {
				return rest
			}
			return defaultLang
		}
		if path == "/blog" || strings.HasPrefix(path, "/blog/") {
			return defaultLang
		}
		return site
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
