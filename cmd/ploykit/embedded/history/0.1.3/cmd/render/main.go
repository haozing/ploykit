// Build-time prerender entry point for a generated site.
//
// Usage: go run ./cmd/render prerender [--warm=/guides/:slug,...] [--strict-seo]
//
// The Vite build must already exist (web/dist/.vite/manifest.json). Content
// loader-backed routes are only pre-rendered when listed in --warm; the route
// registry is otherwise reconciled against the frontend route table and those
// pages render on first request against DATABASE_URL.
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
	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/renderx"

	"mysite/internal/site"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 || os.Args[1] != "prerender" {
		fmt.Fprintf(os.Stderr, "usage: %s prerender [--warm=/guides/:slug,...] [--strict-seo]\n", os.Args[0])
		os.Exit(2)
	}
	var warm []string
	strictSEO := false
	for _, arg := range os.Args[2:] {
		const warmFlag = "--warm="
		switch {
		case arg == "--strict-seo":
			strictSEO = true
		case strings.HasPrefix(arg, warmFlag):
			for _, p := range strings.Split(strings.TrimPrefix(arg, warmFlag), ",") {
				if p = strings.TrimSpace(p); p != "" {
					warm = append(warm, p)
				}
			}
		default:
			fmt.Fprintf(os.Stderr, "unknown argument %q\n", arg)
			os.Exit(2)
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		log.Error("getwd", "err", err)
		os.Exit(1)
	}
	siteCfg := site.Config()
	// PUBLIC_BASE_URL drives canonical/og absolute URL rewriting during
	// prerender. Fall back to the site.yaml domain when the build environment
	// did not export it (Docker builds and plain `make build` both hit this)
	// so shipped static pages never lose their absolute URLs.
	baseURL := strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL"))
	if baseURL == "" && strings.TrimSpace(siteCfg.Domain) != "" {
		baseURL = "https://" + strings.TrimSpace(siteCfg.Domain)
	}
	// Runtime route audit (AuditRoutes) renders Loader-backed pages against the
	// database, so it runs only when DATABASE_URL is configured.
	auditRoutes := strings.TrimSpace(os.Getenv("DATABASE_URL")) != ""
	if strictSEO && !auditRoutes {
		log.Warn("--strict-seo has no effect without DATABASE_URL (runtime route audit is disabled)")
	}

	err = app.Prerender(ctx, app.PrerenderConfig{
		WebDir: filepath.Join(wd, "web"),
		// Standalone sites resolve @ploykit/* from npm (web/node_modules); the
		// SSR alias table expects a directory containing ui/client/runtime with
		// src/ (published packages ship src, and --local uses file: links).
		PackagesDir: filepath.Join(wd, "web", "node_modules", "@ploykit"),
		BaseURL:     baseURL,
		Lang:        envOr("SITE_LANG", siteCfg.Lang),
		LangFor:     app.SiteLangFor(siteCfg),
		Warm:        warm,
		Log:         log,
		AuditRoutes: auditRoutes,
		StrictSEO:   strictSEO,
		Register: func(reg *renderx.Registry, baseURL string) error {
			return content.RegisterRoutes(reg, db,
				app.SiteContentRouteOptions(siteCfg, baseURL))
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

// db opens DATABASE_URL lazily: a build without --warm and without
// AuditRoutes never touches the database.
func db(ctx context.Context) (*pgxpool.Pool, error) {
	dbOnce.Do(func() {
		url := strings.TrimSpace(os.Getenv("DATABASE_URL"))
		if url == "" {
			dbErr = fmt.Errorf("DATABASE_URL is required to enumerate content pages (--warm / runtime SEO audit)")
			return
		}
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		p, err := pgxpool.New(pingCtx, url)
		if err == nil {
			err = p.Ping(pingCtx)
		}
		if err != nil {
			dbErr = fmt.Errorf("database connection (content loaders need DATABASE_URL): %w", err)
			return
		}
		dbPool = p
	})
	return dbPool, dbErr
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
