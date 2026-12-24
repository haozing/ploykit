// Package mcp exposes factory operations as Model Context Protocol tools over
// stdio. It uses the official Go SDK (github.com/modelcontextprotocol/go-sdk).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit-factory/internal/opps"
	"github.com/haozing/ploykit-factory/internal/service"
)

const (
	// DefaultName is the default MCP server name.
	DefaultName = "ploykit-factory"
	// DefaultVersion is the default MCP server version.
	DefaultVersion = "0.1.0"
)

// Backend is the subset of *service.Service the tools call. Tests supply a
// fake implementation.
type Backend interface {
	SyncGSC(ctx context.Context, siteRef string, opts service.SyncOptions) (service.SyncResult, error)
	SyncAllGSC(ctx context.Context, opts service.SyncOptions) ([]service.SyncResult, error)
	SnapshotContent(ctx context.Context, siteRef string, opts service.SnapshotOptions) (service.SnapshotResult, error)
	SnapshotAllContent(ctx context.Context, opts service.SnapshotOptions) ([]service.SnapshotResult, error)
	Opportunities(ctx context.Context, siteRef string, opts service.OpportunitiesOptions) (opps.Report, error)
	PageMetrics(ctx context.Context, siteRef string, opts service.PageMetricsOptions) (service.PageMetricsResult, error)
}

// ServerOptions identifies the MCP server.
type ServerOptions struct {
	Name    string
	Version string
}

func applyServerDefaults(opts ServerOptions) ServerOptions {
	if strings.TrimSpace(opts.Name) == "" {
		opts.Name = DefaultName
	}
	if strings.TrimSpace(opts.Version) == "" {
		opts.Version = DefaultVersion
	}
	return opts
}

// NewServer builds an MCP server with the factory tools registered.
func NewServer(backend Backend, opts ServerOptions) *sdk.Server {
	opts = applyServerDefaults(opts)
	s := sdk.NewServer(&sdk.Implementation{Name: opts.Name, Version: opts.Version}, nil)
	registerTools(s, backend)
	return s
}

// RunStdio serves the MCP tools over stdin/stdout until ctx is cancelled or
// the session ends. All human-readable logging must go to stderr so stdout
// stays a clean JSON-RPC stream.
func RunStdio(ctx context.Context, backend Backend, opts ServerOptions) error {
	s := NewServer(backend, opts)
	if err := s.Run(ctx, &sdk.StdioTransport{}); err != nil {
		return fmt.Errorf("mcp stdio server: %w", err)
	}
	return nil
}

func registerTools(s *sdk.Server, backend Backend) {
	type syncInput struct {
		Site  string `json:"site,omitempty" jsonschema:"site key or domain from factory.yaml; omit to sync all configured sites"`
		Days  int    `json:"days,omitempty" jsonschema:"number of days to sync ending yesterday in the site timezone (default from config)"`
		Start string `json:"start,omitempty" jsonschema:"optional explicit start date YYYY-MM-DD (overrides days)"`
		End   string `json:"end,omitempty" jsonschema:"optional explicit end date YYYY-MM-DD (default yesterday)"`
	}
	sdk.AddTool(s, &sdk.Tool{
		Name: "gsc_sync",
		Description: "Fetch Google Search Console Search Analytics rows for a configured site (or all configured sites when site is omitted) " +
			"and atomically replace them into gsc_daily per date chunk. Re-running the same window is idempotent and clears stale rows. " +
			"Returns the date range and row counts, or an array of per-site results with an error field for failed sites.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in syncInput) (*sdk.CallToolResult, any, error) {
		opts := service.SyncOptions{
			Days:  in.Days,
			Start: in.Start,
			End:   in.End,
		}
		if strings.TrimSpace(in.Site) == "" {
			results, err := backend.SyncAllGSC(ctx, opts)
			if err != nil {
				out := jsonResult(results)
				out.IsError = true
				return out, nil, nil
			}
			return jsonResult(results), nil, nil
		}
		res, err := backend.SyncGSC(ctx, in.Site, opts)
		if err != nil {
			if res.Site != "" {
				res.Error = err.Error()
				out := jsonResult(res)
				out.IsError = true
				return out, nil, nil
			}
			return toolError(err.Error()), nil, nil
		}
		return jsonResult(res), nil, nil
	})

	type snapshotInput struct {
		Site            string `json:"site,omitempty" jsonschema:"site key or domain from factory.yaml; omit to snapshot all configured sites"`
		Limit           int    `json:"limit,omitempty" jsonschema:"maximum pages to fetch (default from config)"`
		Concurrency     int    `json:"concurrency,omitempty" jsonschema:"parallel page fetches (default from config)"`
		TimeoutSeconds  int    `json:"timeout_seconds,omitempty" jsonschema:"per-request timeout in seconds (default from config)"`
		MaxSitemaps     int    `json:"max_sitemaps,omitempty" jsonschema:"maximum sitemap files to fetch (default from config)"`
		MaxSitemapBytes int64  `json:"max_sitemap_bytes,omitempty" jsonschema:"maximum bytes per sitemap file (default from config)"`
	}
	sdk.AddTool(s, &sdk.Tool{
		Name: "content_snapshot",
		Description: "Crawl a configured site's public sitemap and HTML pages and atomically replace its site_content_page snapshot " +
			"(used by content_gap matching after publishing new pages). Incomplete crawls preserve the previous snapshot and return an error. " +
			"Omit site to snapshot all configured sites. The private-IP guard is controlled by server config only.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in snapshotInput) (*sdk.CallToolResult, any, error) {
		if in.TimeoutSeconds < 0 {
			return toolError("timeout_seconds must be >= 0"), nil, nil
		}
		opts := service.SnapshotOptions{
			Limit:           in.Limit,
			Concurrency:     in.Concurrency,
			MaxSitemaps:     in.MaxSitemaps,
			MaxSitemapBytes: in.MaxSitemapBytes,
		}
		if in.TimeoutSeconds > 0 {
			opts.Timeout = time.Duration(in.TimeoutSeconds) * time.Second
		}
		if strings.TrimSpace(in.Site) == "" {
			results, err := backend.SnapshotAllContent(ctx, opts)
			if err != nil {
				out := jsonResult(results)
				out.IsError = true
				return out, nil, nil
			}
			return jsonResult(results), nil, nil
		}
		res, err := backend.SnapshotContent(ctx, in.Site, opts)
		if err != nil {
			if res.Site != "" {
				res.Error = err.Error()
				out := jsonResult(res)
				out.IsError = true
				return out, nil, nil
			}
			return toolError(err.Error()), nil, nil
		}
		return jsonResult(res), nil, nil
	})

	type opportunitiesInput struct {
		Site       string `json:"site" jsonschema:"site key or domain from factory.yaml"`
		Top        int    `json:"top,omitempty" jsonschema:"max opportunities per category (default 50)"`
		WindowDays int    `json:"window_days,omitempty" jsonschema:"analysis window in days (default 28)"`
		AsOf       string `json:"as_of,omitempty" jsonschema:"end date YYYY-MM-DD (default yesterday in site timezone)"`
	}
	sdk.AddTool(s, &sdk.Tool{
		Name: "seo_opportunities",
		Description: "Compute the SEO opportunity report for a configured site from stored gsc_daily data and the content snapshot. " +
			"Categories: striking_distance, low_ctr, cannibalization, content_gap (skipped when no snapshot exists), decay. " +
			"Each opportunity includes numeric evidence and a suggested action.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in opportunitiesInput) (*sdk.CallToolResult, any, error) {
		if strings.TrimSpace(in.Site) == "" {
			return toolError("site is required"), nil, nil
		}
		rep, err := backend.Opportunities(ctx, in.Site, service.OpportunitiesOptions{
			Top:        in.Top,
			WindowDays: in.WindowDays,
			AsOf:       in.AsOf,
		})
		if err != nil {
			return toolError(err.Error()), nil, nil
		}
		return jsonResult(rep), nil, nil
	})

	type pageMetricsInput struct {
		Site  string `json:"site" jsonschema:"site key or domain from factory.yaml"`
		Days  int    `json:"days,omitempty" jsonschema:"number of days ending yesterday (default from config)"`
		Page  string `json:"page,omitempty" jsonschema:"optional page URL or site-relative path (e.g. /guides/foo) to filter by"`
		Limit int    `json:"limit,omitempty" jsonschema:"maximum rows per list (default 50)"`
		AsOf  string `json:"as_of,omitempty" jsonschema:"end date YYYY-MM-DD (default yesterday in site timezone)"`
	}
	sdk.AddTool(s, &sdk.Tool{
		Name: "seo_page_metrics",
		Description: "Query stored Google Search Console page and query metrics from gsc_daily for a configured site. " +
			"Returns top pages (or the requested page) with clicks, impressions, CTR and average position, plus top queries.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in pageMetricsInput) (*sdk.CallToolResult, any, error) {
		if strings.TrimSpace(in.Site) == "" {
			return toolError("site is required"), nil, nil
		}
		res, err := backend.PageMetrics(ctx, in.Site, service.PageMetricsOptions{
			Days:  in.Days,
			Page:  in.Page,
			Limit: in.Limit,
			AsOf:  in.AsOf,
		})
		if err != nil {
			return toolError(err.Error()), nil, nil
		}
		return jsonResult(res), nil, nil
	})
}

func jsonResult(v any) *sdk.CallToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return toolError(fmt.Sprintf("encode result: %v", err))
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(b)}}}
}

func toolError(msg string) *sdk.CallToolResult {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return &sdk.CallToolResult{
		IsError: true,
		Content: []sdk.Content{&sdk.TextContent{Text: string(b)}},
	}
}
