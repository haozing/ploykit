// Backend entry point for a generated site: env -> app.Config -> app.Site.
//
// The site declaration is compiled from site.yaml into internal/site/site.go;
// this file stays thin — no product domains, no hand-written route wiring. The
// app.Site profile mounts PasswordOnly identity, the admin core, the content
// domain, settings, health, and the render pipeline.
package main

import (
	"context"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/haozing/ploykit/app"

	"mysite/internal/site"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if isAdminCommand(os.Args) {
		os.Exit(runAdminCommand(ctx))
	}

	cfg := loadConfig()
	a, err := app.New(ctx, cfg, app.Site(app.SiteOptions{Site: site.Config()}))
	if err != nil {
		// app.New logs the concrete violation (and production config checks
		// print each key with its fix hint) before returning.
		os.Exit(1)
	}
	if err := a.Run(ctx); err != nil {
		os.Exit(1)
	}
}

// loadConfig builds the runtime Config from env. Shared by the server path and
// the headless `admin` subcommands (`admin create`) so both read the same
// DATABASE_URL / AUTH_SECRET / production gate inputs.
func loadConfig() app.Config {
	siteCfg := site.Config()
	production := false
	switch strings.ToLower(env("PRODUCTION", "false")) {
	case "1", "true":
		production = true
	}
	// The public origin is the default for links and for the browser origin
	// that submits session writes (CORS + CSRF trusted origin). Behind Caddy
	// on a site's own domain that is PUBLIC_BASE_URL / APP_URL (site-up writes
	// both); FRONTEND_ORIGIN overrides it for split-origin setups such as the
	// Vite dev server on :5173.
	publicBase := env("PUBLIC_BASE_URL", "")
	linkBase := env("APP_URL", publicBase)
	if linkBase == "" {
		linkBase = "http://localhost:8030"
	}
	frontendOrigin := env("FRONTEND_ORIGIN", linkBase)
	return app.Config{
		Addr:        env("ADDR", ":8030"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		BaseURL:     publicBase,
		SiteURL:     linkBase,
		Lang:        env("SITE_LANG", siteCfg.Lang),
		Production:  production,
		DevEnabled:  env("PLOYKIT_DEV_ENABLED", "") == "1",
		MCPEnabled:  env("PLOYKIT_MCP_ENABLED", "") == "1",
		Metrics: app.MetricsConfig{
			Enabled: env("PLOYKIT_METRICS_ENABLED", "true") != "false",
			Path:    env("PLOYKIT_METRICS_PATH", "/metrics"),
			Token:   env("PLOYKIT_METRICS_TOKEN", ""),
		},
		TrustedProxies:   env("TRUSTED_PROXIES", ""),
		AuthSecret:       os.Getenv("AUTH_SECRET"),
		IPHashSecret:     os.Getenv("IP_HASH_SECRET"),
		SealKey:          os.Getenv("PLOYKIT_SEAL_KEY"),
		MasterSecret:     os.Getenv("PLOYKIT_MASTER_SECRET"),
		SecureCookie:     env("SECURE_COOKIE", "false") == "true",
		DevCode:          os.Getenv("DEV_CODE"),
		Frontend:         app.FrontendSpec{FS: frontendFS, Root: "frontend"},
		LogLevel:         env("LOG_LEVEL", "info"),
		LogFormat:        env("LOG_FORMAT", ""),
		FrontendOrigin:   frontendOrigin,
		IndexNowKey:      env("INDEXNOW_KEY", ""),
		CacheDir:         env("RENDERX_CACHE_DIR", "renderx-cache"),
		RedisAddr:        env("REDIS_ADDR", ""),
		MCPRatePerUser:   envInt("PLOYKIT_MCP_RATE_PER_USER", 0),
		MCPServerName:    siteCfg.Name,
		MCPServerVersion: "0.1.0",
		DevDebugPool:     os.Getenv("DEV_DEBUG_POOL") == "1",
		Env:              os.Getenv,
	}
}
