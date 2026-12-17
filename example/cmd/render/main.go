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
	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/renderx"

	"myproduct/internal/contentcfg"
	"myproduct/internal/pricing"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 || os.Args[1] != "prerender" {
		fmt.Fprintf(os.Stderr, "用法: %s prerender [--warm=/blog/:slug,...] [--strict-seo]\n", os.Args[0])
		os.Exit(2)
	}
	var warm []string
	strictSEO := false
	for _, arg := range os.Args[2:] {
		const flag = "--warm="
		switch {
		case arg == "--strict-seo":
			strictSEO = true
		case strings.HasPrefix(arg, flag):
			for _, p := range strings.Split(strings.TrimPrefix(arg, flag), ",") {
				if p = strings.TrimSpace(p); p != "" {
					warm = append(warm, p)
				}
			}
		default:
			fmt.Fprintf(os.Stderr, "未知参数 %q\n", arg)
			os.Exit(2)
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		log.Error("getwd", "err", err)
		os.Exit(1)
	}
	siteLanguage := siteLang()
	defaultLang := contentDefaultLang()
	// Runtime route audit (AuditRoutes) renders Loader-backed pages against
	// the database, so it runs only when DATABASE_URL is configured. The file
	// audit of prerendered artifacts above it always runs unchanged.
	auditRoutes := strings.TrimSpace(os.Getenv("DATABASE_URL")) != ""
	if strictSEO && !auditRoutes {
		log.Warn("--strict-seo 未生效：运行期 SEO 审计仅在 DATABASE_URL 已设置时运行")
	}

	err = app.Prerender(ctx, app.PrerenderConfig{
		WebDir:      filepath.Join(wd, "web"),
		PackagesDir: filepath.Join(wd, "..", "packages"),
		BaseURL:     os.Getenv("PUBLIC_BASE_URL"),
		Lang:        siteLanguage,
		LangFor:     contentLangFor(defaultLang, siteLanguage),
		Warm:        warm,
		Log:         log,
		AuditRoutes: auditRoutes,
		StrictSEO:   strictSEO,
		PageChecks: []renderx.PageCheck{{
			Pattern:       pricing.Path,
			RequiredTexts: pricing.RequiredTexts,
			Level:         renderx.AuditLevelFail,
		}},
		Register: func(reg *renderx.Registry, baseURL string) error {
			if err := content.RegisterRoutes(reg, db, content.RouteOptions{
				DefaultLang: defaultLang,
				SiteLang:    siteLanguage,
				SiteURL:     baseURL,
				MultiLang:   true,
				Collections: contentcfg.Collections(),
			}); err != nil {
				return err
			}
			// /pricing is Loader-backed (runtime SSR). The DB is resolved lazily:
			// a build without --warm=/pricing or DATABASE_URL never touches it;
			// an explicit warm/audit render fails loudly when the DB is missing.
			currency := strings.ToUpper(strings.TrimSpace(envOr("BILLING_CURRENCY", "USD")))
			pricing.Register(reg, func(ctx context.Context) (billingapp.PlanReader, error) {
				pool, err := db(ctx)
				if err != nil {
					return nil, err
				}
				return billingpg.New(pool), nil
			}, currency, log)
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
	lang := content.NormalizeLang(envOr("SITE_LANG", "zh-CN"))
	if !content.ValidLang(lang) {
		slog.Warn("SITE_LANG 非法，回落到 zh-CN", "value", lang)
		return "zh-CN"
	}
	return lang
}

func contentDefaultLang() string {
	raw := envOr("CONTENT_DEFAULT_LANG", "")
	if raw == "" {
		raw = envOr("BLOG_DEFAULT_LANG", siteLang())
	}
	lang := content.NormalizeLang(raw)
	if !content.ValidLang(lang) {
		slog.Warn("CONTENT_DEFAULT_LANG 非法，回落到站点语言", "value", lang)
		return siteLang()
	}
	return lang
}

// contentLangFor picks <html lang> per path: a language-prefixed content page
// uses its own language, an unprefixed content page uses the default content
// language, and every non-content page keeps SITE_LANG.
func contentLangFor(defaultLang, site string) func(string) string {
	return func(path string) string {
		for _, col := range contentcfg.Collections() {
			prefix := col.BasePath + "/lang/"
			if strings.HasPrefix(path, prefix) {
				rest := strings.TrimPrefix(path, prefix)
				if i := strings.IndexByte(rest, '/'); i > 0 {
					if lang := rest[:i]; content.ValidLang(lang) {
						return lang
					}
				} else if content.ValidLang(rest) {
					return rest
				}
				return defaultLang
			}
			if path == col.BasePath || strings.HasPrefix(path, col.BasePath+"/") {
				return defaultLang
			}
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
