// Command factory is the standalone site-factory operator CLI and MCP server.
//
// It lives outside the ploykit framework module and never imports framework
// packages. Commands:
//
//	factory gsc sync [--site X] [--days N] [--start YYYY-MM-DD] [--end YYYY-MM-DD]
//	factory content snapshot [--site X] [--limit N] [--concurrency N] [--max-sitemaps N] [--max-sitemap-bytes N] [--allow-private] [--allow-empty]
//	factory seo opportunities --site X [--json|--md] [--top N] [--days N] [--as-of YYYY-MM-DD]
//	factory mcp
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/haozing/ploykit-factory/internal/config"
	"github.com/haozing/ploykit-factory/internal/gsc"
	"github.com/haozing/ploykit-factory/internal/mcp"
	"github.com/haozing/ploykit-factory/internal/opps"
	"github.com/haozing/ploykit-factory/internal/service"
	"github.com/haozing/ploykit-factory/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "factory:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	configPath, rest, err := extractConfig(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		printUsage(stdout)
		if len(rest) == 0 {
			return errors.New("missing command")
		}
		return nil
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	switch rest[0] {
	case "gsc":
		if len(rest) < 2 || rest[1] != "sync" {
			return errors.New("usage: factory gsc sync [--site X] [--days N] [--start DATE] [--end DATE]")
		}
		return runGCSSync(ctx, cfg, logger, rest[2:], stdout, stderr)
	case "content":
		if len(rest) < 2 || rest[1] != "snapshot" {
			return errors.New("usage: factory content snapshot [--site X] [--limit N] [--concurrency N] [--max-sitemaps N] [--max-sitemap-bytes N] [--allow-private] [--allow-empty]")
		}
		return runContentSnapshot(ctx, cfg, logger, rest[2:], stdout, stderr)
	case "seo":
		if len(rest) < 2 || rest[1] != "opportunities" {
			return errors.New("usage: factory seo opportunities --site X [--json|--md] [--top N]")
		}
		return runSEOOpportunities(ctx, cfg, logger, rest[2:], stdout, stderr)
	case "mcp":
		return runMCP(ctx, cfg, logger, rest[1:], stderr)
	default:
		return fmt.Errorf("unknown command %q (try: gsc sync, content snapshot, seo opportunities, mcp)", rest[0])
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `factory — site-factory GSC / SEO control plane (outside the ploykit framework)

Usage:
  factory [--config factory.yaml] <command>

Commands:
  gsc sync [--site X] [--days N] [--start YYYY-MM-DD] [--end YYYY-MM-DD]
      Fetch Google Search Console Search Analytics rows and upsert into gsc_daily.
  content snapshot [--limit N] [--concurrency N] [--max-sitemaps N] [--max-sitemap-bytes N] [--allow-private] [--allow-empty]
      Crawl /sitemap.xml pages into site_content_page for content-gap analysis.
      Partial crawls fail without replacing the previous snapshot; --allow-private
      disables the private/loopback IP guard for internal sites; --allow-empty
      permits a complete 0-page crawl to replace a non-empty snapshot.
  seo opportunities --site X [--json|--md] [--top N] [--days N] [--as-of YYYY-MM-DD]
      Compute striking distance, low CTR, cannibalization, content gap and decay.
  mcp
      Serve gsc_sync, content_snapshot, seo_opportunities and seo_page_metrics over MCP stdio.

Environment:
  FACTORY_DATABASE_URL       PostgreSQL connection URL (or database_url in config)
  GSC_SERVICE_ACCOUNT_JSON   Path to the Google service account JSON key file
  FACTORY_CONFIG             Default config path when --config is omitted`)
}

// extractConfig removes --config/-config flags anywhere in args and returns
// the config path (default FACTORY_CONFIG or factory.yaml) plus remaining args.
func extractConfig(args []string) (string, []string, error) {
	path := strings.TrimSpace(os.Getenv(config.EnvConfig))
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--config" || a == "-config":
			if i+1 >= len(args) {
				return "", nil, errors.New("--config requires a value")
			}
			path = args[i+1]
			i++
		case strings.HasPrefix(a, "--config="):
			path = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-config="):
			path = strings.TrimPrefix(a, "-config=")
		default:
			rest = append(rest, a)
		}
	}
	if path == "" {
		path = config.DefaultConfigPath
	}
	return path, rest, nil
}

func newService(ctx context.Context, cfg *config.Config, logger *slog.Logger, requireGSC bool) (*service.Service, func(), error) {
	dbURL := config.ResolveDatabaseURL(cfg)
	if strings.TrimSpace(dbURL) == "" {
		return nil, nil, errors.New("database URL is not configured: set FACTORY_DATABASE_URL or database_url in factory.yaml")
	}
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		return nil, nil, err
	}
	var client *gsc.Client
	saPath := config.ServiceAccountPath()
	if saPath != "" {
		c, err := buildGSCClient(saPath, logger)
		if err != nil {
			st.Close()
			return nil, nil, err
		}
		client = c
	} else if requireGSC {
		st.Close()
		return nil, nil, errors.New("GSC service account not configured: set " + config.EnvServiceAccountJSON)
	} else if logger != nil {
		logger.Warn("GSC service account not configured; gsc_sync is unavailable", "env", config.EnvServiceAccountJSON)
	}
	svc, err := service.New(service.Options{
		Config: cfg,
		Store:  st,
		GSC:    client,
		Logger: logger,
	})
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return svc, st.Close, nil
}

func buildGSCClient(path string, logger *slog.Logger) (*gsc.Client, error) {
	sa, err := gsc.LoadServiceAccount(path)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{Timeout: 60 * time.Second}
	return gsc.NewServiceAccountClient(sa, httpClient, gsc.DefaultTokenEndpoint, time.Now, logger), nil
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON: %w", err)
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

func runGCSSync(ctx context.Context, cfg *config.Config, logger *slog.Logger, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("gsc sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	siteRef := fs.String("site", "", "site key or domain (default: all configured sites)")
	days := fs.Int("days", 0, "days to sync ending at --end/yesterday (default from config)")
	start := fs.String("start", "", "start date YYYY-MM-DD")
	end := fs.String("end", "", "end date YYYY-MM-DD")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	svc, closeSvc, err := newService(ctx, cfg, logger, true)
	if err != nil {
		return err
	}
	defer closeSvc()

	opts := service.SyncOptions{Days: *days, Start: *start, End: *end}
	if *siteRef != "" {
		res, err := svc.SyncGSC(ctx, *siteRef, opts)
		if err != nil {
			if res.Site != "" {
				res.Error = err.Error()
				if writeErr := writeJSON(stdout, res); writeErr != nil {
					return writeErr
				}
			}
			return err
		}
		return writeJSON(stdout, res)
	}
	results, err := svc.SyncAllGSC(ctx, opts)
	if writeErr := writeJSON(stdout, results); writeErr != nil {
		return writeErr
	}
	return err
}

func runContentSnapshot(ctx context.Context, cfg *config.Config, logger *slog.Logger, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("content snapshot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	siteRef := fs.String("site", "", "site key or domain (default: all configured sites)")
	limit := fs.Int("limit", 0, "max pages to fetch (default from config)")
	concurrency := fs.Int("concurrency", 0, "parallel page fetches (default from config)")
	timeoutSeconds := fs.Int("timeout-seconds", 0, "per-request timeout in seconds (default from config)")
	maxSitemaps := fs.Int("max-sitemaps", 0, "max sitemap files to fetch (default from config)")
	maxSitemapBytes := fs.Int64("max-sitemap-bytes", 0, "max bytes per sitemap file, compressed and decompressed (default from config)")
	allowPrivate := fs.Bool("allow-private", false, "allow crawling private/loopback IPs (default false; or defaults.snapshot.allow_private)")
	allowEmpty := fs.Bool("allow-empty", false, "allow a complete 0-page crawl to replace a non-empty snapshot (default false)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *timeoutSeconds < 0 {
		return errors.New("--timeout-seconds must be >= 0")
	}
	svc, closeSvc, err := newService(ctx, cfg, logger, false)
	if err != nil {
		return err
	}
	defer closeSvc()

	opts := service.SnapshotOptions{
		Limit:           *limit,
		Concurrency:     *concurrency,
		MaxSitemaps:     *maxSitemaps,
		MaxSitemapBytes: *maxSitemapBytes,
		AllowPrivate:    *allowPrivate,
		AllowEmpty:      *allowEmpty,
	}
	if *timeoutSeconds > 0 {
		opts.Timeout = time.Duration(*timeoutSeconds) * time.Second
	}
	if *siteRef != "" {
		res, err := svc.SnapshotContent(ctx, *siteRef, opts)
		if err != nil {
			if res.Site != "" {
				res.Error = err.Error()
				if writeErr := writeJSON(stdout, res); writeErr != nil {
					return writeErr
				}
			}
			return err
		}
		return writeJSON(stdout, res)
	}
	results, err := svc.SnapshotAllContent(ctx, opts)
	if writeErr := writeJSON(stdout, results); writeErr != nil {
		return writeErr
	}
	return err
}

func runSEOOpportunities(ctx context.Context, cfg *config.Config, logger *slog.Logger, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("seo opportunities", flag.ContinueOnError)
	fs.SetOutput(stderr)
	siteRef := fs.String("site", "", "site key or domain (required)")
	jsonOut := fs.Bool("json", false, "output JSON (default)")
	mdOut := fs.Bool("md", false, "output Markdown")
	top := fs.Int("top", 0, "max opportunities per category (default 50)")
	days := fs.Int("days", 0, "analysis window in days (default 28)")
	asOf := fs.String("as-of", "", "end date YYYY-MM-DD (default yesterday in site timezone)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *jsonOut && *mdOut {
		return errors.New("--json and --md are mutually exclusive")
	}
	if strings.TrimSpace(*siteRef) == "" {
		return fmt.Errorf("--site is required (known sites: %s)", strings.Join(cfg.SiteKeys(), ", "))
	}
	svc, closeSvc, err := newService(ctx, cfg, logger, false)
	if err != nil {
		return err
	}
	defer closeSvc()

	report, err := svc.Opportunities(ctx, *siteRef, service.OpportunitiesOptions{
		Top:        *top,
		WindowDays: *days,
		AsOf:       *asOf,
	})
	if err != nil {
		return err
	}
	if *mdOut {
		_, err = fmt.Fprint(stdout, opps.RenderMarkdown(report))
		return err
	}
	return writeJSON(stdout, report)
}

func runMCP(ctx context.Context, cfg *config.Config, logger *slog.Logger, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	svc, closeSvc, err := newService(ctx, cfg, logger, false)
	if err != nil {
		return err
	}
	defer closeSvc()
	logger.Info("starting factory MCP server on stdio", "name", cfg.MCP.ServerName, "version", cfg.MCP.ServerVersion)
	return mcp.RunStdio(ctx, svc, mcp.ServerOptions{
		Name:    cfg.MCP.ServerName,
		Version: cfg.MCP.ServerVersion,
	})
}
