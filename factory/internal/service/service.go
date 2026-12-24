// Package service wires config, the Search Console client, the snapshot
// crawler and the PostgreSQL store into the operations exposed by the CLI and
// MCP tools.
package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/haozing/ploykit-factory/internal/config"
	"github.com/haozing/ploykit-factory/internal/gsc"
	"github.com/haozing/ploykit-factory/internal/opps"
	"github.com/haozing/ploykit-factory/internal/snapshot"
	"github.com/haozing/ploykit-factory/internal/store"
)

// Options configures a Service.
type Options struct {
	Config *config.Config
	Store  *store.Store
	GSC    *gsc.Client // optional; nil makes GSC sync fail with a clear message
	Logger *slog.Logger
	Now    func() time.Time
}

// Service implements the factory operations.
type Service struct {
	cfg    *config.Config
	st     *store.Store
	gsc    *gsc.Client
	logger *slog.Logger
	now    func() time.Time
}

// New builds a Service.
func New(opts Options) (*Service, error) {
	if opts.Config == nil {
		return nil, errors.New("service: config is required")
	}
	if opts.Store == nil {
		return nil, errors.New("service: store is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		cfg:    opts.Config,
		st:     opts.Store,
		gsc:    opts.GSC,
		logger: logger,
		now:    now,
	}, nil
}

// Config returns the loaded configuration.
func (s *Service) Config() *config.Config { return s.cfg }

// SyncOptions controls one GSC sync run.
type SyncOptions struct {
	// Days is the window length ending at End (default yesterday in the
	// site's timezone). Ignored when Start is set.
	Days  int
	Start string // YYYY-MM-DD
	End   string // YYYY-MM-DD
}

// SyncResult summarizes a sync run. Error is set on batch entries when that
// site failed while other sites in the same batch still ran.
type SyncResult struct {
	Site      string `json:"site"`
	Domain    string `json:"domain"`
	Property  string `json:"property"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	Rows      int    `json:"rows"`
	Upserted  int64  `json:"upserted"`
	Chunks    int    `json:"chunks"`
	Error     string `json:"error,omitempty"`
}

// SyncGSC fetches Search Analytics rows for one site and replaces them into
// gsc_daily per date chunk. Re-running the same window is idempotent and
// removes stale rows (including rows from a different dimension config).
func (s *Service) SyncGSC(ctx context.Context, siteRef string, opts SyncOptions) (SyncResult, error) {
	var res SyncResult
	if opts.Days < 0 {
		return res, errors.New("days must be >= 0")
	}
	site, err := s.cfg.SiteByRef(siteRef)
	if err != nil {
		return res, err
	}
	res.Site = site.Key
	res.Domain = site.Domain
	res.Property = site.Property
	if s.gsc == nil {
		return res, errors.New("GSC credentials not configured: set GSC_SERVICE_ACCOUNT_JSON to a service account key file")
	}
	loc, err := s.cfg.SiteTimezone(site)
	if err != nil {
		return res, err
	}
	end, err := s.resolveEndDate(loc, opts.End)
	if err != nil {
		return res, err
	}
	days := opts.Days
	if days <= 0 {
		days = s.cfg.Defaults.Days
	}
	var start time.Time
	if strings.TrimSpace(opts.Start) != "" {
		start, err = gsc.ParseDate(opts.Start)
		if err != nil {
			return res, err
		}
	} else {
		start = end.AddDate(0, 0, -(days - 1))
	}
	if end.Before(start) {
		return res, fmt.Errorf("end date %s is before start date %s", gsc.FormatDate(end), gsc.FormatDate(start))
	}
	chunks, err := gsc.DateChunks(start, end, s.cfg.Defaults.ChunkDays)
	if err != nil {
		return res, err
	}
	enabledDims := s.cfg.DimensionsFor(site)
	requestDims, err := gsc.RequestDimensions(enabledDims)
	if err != nil {
		return res, fmt.Errorf("site %q dimensions: %w", site.Key, err)
	}
	if err := s.st.EnsureSchema(ctx); err != nil {
		return res, err
	}
	res.StartDate = gsc.FormatDate(start)
	res.EndDate = gsc.FormatDate(end)

	for i, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		cStart, cEnd := gsc.FormatDate(chunk[0]), gsc.FormatDate(chunk[1])
		apiRows, err := s.gsc.Query(ctx, site.Property, gsc.QueryRequest{
			StartDate:  cStart,
			EndDate:    cEnd,
			Dimensions: requestDims,
			RowLimit:   s.cfg.Defaults.RowLimit,
		})
		if err != nil {
			return res, fmt.Errorf("site %q chunk %s..%s: %w", site.Key, cStart, cEnd, err)
		}
		mapped, err := gsc.BuildDailyRows(site.Key, requestDims, apiRows)
		if err != nil {
			return res, fmt.Errorf("site %q chunk %s..%s: %w", site.Key, cStart, cEnd, err)
		}
		storeRows := make([]store.DailyRow, 0, len(mapped))
		for _, r := range mapped {
			storeRows = append(storeRows, store.DailyRow{
				Site:         r.Site,
				Date:         r.Date,
				Query:        r.Query,
				Page:         r.Page,
				DimensionKey: r.DimensionKey,
				Clicks:       r.Clicks,
				Impressions:  r.Impressions,
				Position:     r.Position,
			})
		}
		// Replace the whole chunk atomically: rows from the previous dimension
		// granularity, and rows that disappeared from Search Console, are gone.
		upserted, err := s.st.UpsertDaily(ctx, site.Key, cStart, cEnd, storeRows)
		if err != nil {
			return res, fmt.Errorf("site %q chunk %s..%s: %w", site.Key, cStart, cEnd, err)
		}
		res.Chunks++
		res.Rows += len(apiRows)
		res.Upserted += upserted
		s.logger.Info("gsc chunk synced",
			"site", site.Key,
			"chunk", i+1,
			"chunks", len(chunks),
			"start_date", cStart,
			"end_date", cEnd,
			"api_rows", len(apiRows),
			"upserted", upserted)
	}
	s.logger.Info("gsc sync complete",
		"site", site.Key,
		"start_date", res.StartDate,
		"end_date", res.EndDate,
		"rows", res.Rows,
		"upserted", res.Upserted)
	return res, nil
}

// SyncAllGSC syncs every configured site in declaration order. A failure on
// one site is recorded in that site's result Error field and does not stop the
// remaining sites; the returned error lists the failed site keys.
func (s *Service) SyncAllGSC(ctx context.Context, opts SyncOptions) ([]SyncResult, error) {
	results := make([]SyncResult, 0, len(s.cfg.Sites))
	failed := make([]string, 0)
	for i := range s.cfg.Sites {
		site := &s.cfg.Sites[i]
		res, err := s.SyncGSC(ctx, site.Key, opts)
		if err != nil {
			if res.Site == "" {
				res.Site = site.Key
			}
			if res.Domain == "" {
				res.Domain = site.Domain
			}
			if res.Property == "" {
				res.Property = site.Property
			}
			res.Error = err.Error()
			failed = append(failed, site.Key)
			s.logger.Error("gsc sync failed", "site", site.Key, "error", err.Error())
		}
		results = append(results, res)
	}
	if len(failed) > 0 {
		return results, fmt.Errorf("gsc sync failed for sites: %s", strings.Join(failed, ", "))
	}
	return results, nil
}

// SnapshotOptions overrides the config defaults for one snapshot run.
type SnapshotOptions struct {
	Limit           int
	Concurrency     int
	Timeout         time.Duration
	UserAgent       string
	MaxBytes        int64
	MaxSitemaps     int
	MaxSitemapBytes int64
	AllowPrivate    bool
	AllowEmpty      bool
}

// SnapshotResult summarizes a content snapshot run. Error is set on batch
// entries when that site failed while other sites in the same batch still ran.
type SnapshotResult struct {
	Site            string `json:"site"`
	BaseURL         string `json:"base_url"`
	SitemapURL      string `json:"sitemap_url"`
	Pages           int64  `json:"pages"`
	Complete        bool   `json:"complete"`
	FailedPages     int    `json:"failed_pages,omitempty"`
	FailedSitemaps  int    `json:"failed_sitemaps,omitempty"`
	SkippedPages    int    `json:"skipped_pages,omitempty"`
	SkippedSitemaps int    `json:"skipped_sitemaps,omitempty"`
	Truncated       bool   `json:"truncated,omitempty"`
	FetchedAt       string `json:"fetched_at"`
	Error           string `json:"error,omitempty"`
}

// SnapshotContent crawls the site's sitemap and pages and replaces the
// site_content_page snapshot for the site. When the crawl is incomplete (page
// or child sitemap failures, rejected candidates, or a limit truncated it) the
// previous snapshot is preserved and an error is returned. A complete crawl
// that yields zero pages refuses to replace a non-empty snapshot unless
// AllowEmpty is set.
func (s *Service) SnapshotContent(ctx context.Context, siteRef string, opts SnapshotOptions) (SnapshotResult, error) {
	var res SnapshotResult
	if opts.Limit < 0 || opts.Concurrency < 0 || opts.Timeout < 0 || opts.MaxBytes < 0 ||
		opts.MaxSitemaps < 0 || opts.MaxSitemapBytes < 0 {
		return res, errors.New("snapshot limit, concurrency, timeout, max bytes and sitemap limits must be >= 0")
	}
	site, err := s.cfg.SiteByRef(siteRef)
	if err != nil {
		return res, err
	}
	res.Site = site.Key
	res.BaseURL = site.BaseURL
	res.SitemapURL = site.SitemapURL

	sc := s.cfg.Defaults.Snapshot
	crawlOpts := snapshot.Options{
		Limit:           pickInt(opts.Limit, sc.Limit),
		Concurrency:     pickInt(opts.Concurrency, sc.Concurrency),
		Timeout:         opts.Timeout,
		UserAgent:       pickString(opts.UserAgent, sc.UserAgent),
		MaxBytes:        pickInt64(opts.MaxBytes, sc.MaxBytes),
		MaxSitemaps:     pickInt(opts.MaxSitemaps, sc.MaxSitemaps),
		MaxSitemapBytes: pickInt64(opts.MaxSitemapBytes, sc.MaxSitemapBytes),
		SitemapURL:      site.SitemapURL,
		AllowPrivate:    opts.AllowPrivate || sc.AllowPrivate,
	}
	if crawlOpts.Timeout <= 0 {
		crawlOpts.Timeout = time.Duration(sc.TimeoutSeconds) * time.Second
	}
	if err := s.st.EnsureSchema(ctx); err != nil {
		return res, err
	}
	crawlRes, err := snapshot.CrawlDetailed(ctx, site.BaseURL, crawlOpts, s.logger)
	if err != nil {
		return res, err
	}
	if !crawlRes.Complete {
		res.Pages = int64(len(crawlRes.Pages))
		res.FailedPages = crawlRes.FailedPages
		res.FailedSitemaps = crawlRes.FailedSitemaps
		res.SkippedPages = crawlRes.SkippedPages
		res.SkippedSitemaps = crawlRes.SkippedSitemaps
		res.Truncated = crawlRes.Truncated
		s.logger.Warn("content snapshot incomplete; keeping previous snapshot",
			"site", site.Key,
			"pages", len(crawlRes.Pages),
			"failed_pages", crawlRes.FailedPages,
			"failed_sitemaps", crawlRes.FailedSitemaps,
			"skipped_pages", crawlRes.SkippedPages,
			"skipped_sitemaps", crawlRes.SkippedSitemaps,
			"truncated", crawlRes.Truncated)
		return res, fmt.Errorf("incomplete content snapshot for site %q: fetched %d pages, failed pages %d, failed sitemaps %d, skipped pages %d, skipped sitemaps %d, truncated %t; previous snapshot preserved (check sitemap host/domain, retry or raise snapshot limits)",
			site.Key, len(crawlRes.Pages), crawlRes.FailedPages, crawlRes.FailedSitemaps,
			crawlRes.SkippedPages, crawlRes.SkippedSitemaps, crawlRes.Truncated)
	}
	if len(crawlRes.Pages) == 0 && !opts.AllowEmpty && !sc.AllowEmpty {
		existing, err := s.st.ContentPages(ctx, site.Key)
		if err != nil {
			return res, err
		}
		if len(existing) > 0 {
			res.SkippedPages = crawlRes.SkippedPages
			res.SkippedSitemaps = crawlRes.SkippedSitemaps
			s.logger.Warn("empty content snapshot refused; keeping previous snapshot",
				"site", site.Key, "existing_pages", len(existing))
			return res, fmt.Errorf("refusing to replace non-empty content snapshot for site %q (%d pages) with a 0-page crawl; pass --allow-empty or set defaults.snapshot.allow_empty if the site is genuinely empty",
				site.Key, len(existing))
		}
	}
	now := s.now().UTC()
	storePages := make([]store.ContentPage, 0, len(crawlRes.Pages))
	indexByPath := make(map[string]int, len(crawlRes.Pages))
	exactByPath := make(map[string]bool, len(crawlRes.Pages))
	for _, p := range crawlRes.Pages {
		page := store.ContentPage{
			Site:        site.Key,
			Path:        p.Path,
			Title:       p.Title,
			Slug:        p.Slug,
			Tags:        p.Tags,
			TextSnippet: p.TextSnippet,
			Description: p.Description,
			H1:          p.H1,
			FetchedAt:   now,
		}
		if idx, exists := indexByPath[p.Path]; exists {
			exact := pageURLMatchesPath(p.URL, p.Path)
			s.logger.Warn("content snapshot duplicate path; keeping one page",
				"site", site.Key, "path", p.Path, "url", p.URL)
			if exact && !exactByPath[p.Path] {
				storePages[idx] = page
				exactByPath[p.Path] = true
			}
			continue
		}
		indexByPath[p.Path] = len(storePages)
		exactByPath[p.Path] = pageURLMatchesPath(p.URL, p.Path)
		storePages = append(storePages, page)
	}
	n, err := s.st.ReplaceSnapshot(ctx, site.Key, storePages)
	if err != nil {
		return res, err
	}
	res.Pages = n
	res.Complete = true
	res.FetchedAt = now.Format(time.RFC3339)
	s.logger.Info("content snapshot stored", "site", site.Key, "pages", n)
	return res, nil
}

// pageURLMatchesPath reports whether the final URL's path is identical to the
// canonical snapshot path (used to prefer non-canonicalized duplicates).
func pageURLMatchesPath(rawURL, pagePath string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p == pagePath
}

// SnapshotAllContent snapshots every configured site in declaration order. A
// failure on one site is recorded in that site's result Error field and does
// not stop the remaining sites; the returned error lists the failed site keys.
func (s *Service) SnapshotAllContent(ctx context.Context, opts SnapshotOptions) ([]SnapshotResult, error) {
	results := make([]SnapshotResult, 0, len(s.cfg.Sites))
	failed := make([]string, 0)
	for i := range s.cfg.Sites {
		site := &s.cfg.Sites[i]
		res, err := s.SnapshotContent(ctx, site.Key, opts)
		if err != nil {
			if res.Site == "" {
				res.Site = site.Key
			}
			if res.BaseURL == "" {
				res.BaseURL = site.BaseURL
			}
			if res.SitemapURL == "" {
				res.SitemapURL = site.SitemapURL
			}
			res.Error = err.Error()
			failed = append(failed, site.Key)
			s.logger.Error("content snapshot failed", "site", site.Key, "error", err.Error())
		}
		results = append(results, res)
	}
	if len(failed) > 0 {
		return results, fmt.Errorf("content snapshot failed for sites: %s", strings.Join(failed, ", "))
	}
	return results, nil
}

// OpportunitiesOptions controls one opportunity report.
type OpportunitiesOptions struct {
	Top        int
	WindowDays int
	AsOf       string // YYYY-MM-DD end date; default yesterday in site timezone
}

// Opportunities builds the five-category SEO opportunity report for a site.
func (s *Service) Opportunities(ctx context.Context, siteRef string, opts OpportunitiesOptions) (opps.Report, error) {
	if opts.Top < 0 {
		return opps.Report{}, errors.New("top must be >= 0")
	}
	if opts.WindowDays < 0 {
		return opps.Report{}, errors.New("window_days must be >= 0")
	}
	site, err := s.cfg.SiteByRef(siteRef)
	if err != nil {
		return opps.Report{}, err
	}
	loc, err := s.cfg.SiteTimezone(site)
	if err != nil {
		return opps.Report{}, err
	}
	end, err := s.resolveEndDate(loc, opts.AsOf)
	if err != nil {
		return opps.Report{}, err
	}
	windowDays := opts.WindowDays
	if windowDays == 0 {
		windowDays = s.cfg.Defaults.WindowDays
	}
	start := end.AddDate(0, 0, -(windowDays - 1))
	cur7Start := end.AddDate(0, 0, -6)
	prev7End := end.AddDate(0, 0, -7)
	prev7Start := end.AddDate(0, 0, -13)

	// Read-only path: the schema is created by write commands; do not run DDL
	// (or take the schema advisory lock) on every report.
	current, err := s.st.AggregateByQueryPage(ctx, site.Key, gsc.FormatDate(start), gsc.FormatDate(end))
	if err != nil {
		return opps.Report{}, err
	}
	cur7, err := s.st.AggregateByQueryPage(ctx, site.Key, gsc.FormatDate(cur7Start), gsc.FormatDate(end))
	if err != nil {
		return opps.Report{}, err
	}
	prev7, err := s.st.AggregateByQueryPage(ctx, site.Key, gsc.FormatDate(prev7Start), gsc.FormatDate(prev7End))
	if err != nil {
		return opps.Report{}, err
	}
	snapPages, err := s.st.ContentPages(ctx, site.Key)
	if err != nil {
		return opps.Report{}, err
	}

	toStats := func(rows []store.QueryPageAgg) []opps.QueryPageStat {
		out := make([]opps.QueryPageStat, 0, len(rows))
		for _, r := range rows {
			out = append(out, opps.QueryPageStat{
				Query:       r.Query,
				Page:        r.Page,
				Clicks:      r.Clicks,
				Impressions: r.Impressions,
				Position:    r.Position,
			})
		}
		return out
	}
	toSnapshot := func(rows []store.ContentPage) []opps.ContentPage {
		out := make([]opps.ContentPage, 0, len(rows))
		for _, r := range rows {
			out = append(out, opps.ContentPage{
				Path:        r.Path,
				Title:       r.Title,
				Description: r.Description,
				H1:          r.H1,
				Slug:        r.Slug,
				Tags:        r.Tags,
				TextSnippet: r.TextSnippet,
			})
		}
		return out
	}

	th := s.cfg.Defaults.Thresholds
	if opts.Top > 0 {
		th.Top = opts.Top
	}
	w := opps.Window{
		StartDate:          gsc.FormatDate(start),
		EndDate:            gsc.FormatDate(end),
		Days:               windowDays,
		DecayCurrentStart:  gsc.FormatDate(cur7Start),
		DecayCurrentEnd:    gsc.FormatDate(end),
		DecayPreviousStart: gsc.FormatDate(prev7Start),
		DecayPreviousEnd:   gsc.FormatDate(prev7End),
	}
	report := opps.BuildReport(opps.Data{
		Site:        site.Key,
		GeneratedAt: s.now().UTC(),
		Window:      w,
		Current:     toStats(current),
		Current7:    toStats(cur7),
		Previous7:   toStats(prev7),
		Snapshot:    toSnapshot(snapPages),
	}, th)
	return report, nil
}

// PageMetricsOptions controls the page-metrics lookup.
type PageMetricsOptions struct {
	Days  int
	Page  string
	Limit int
	AsOf  string
}

// PageMetricsResult is returned by the seo_page_metrics tool.
type PageMetricsResult struct {
	Site      string              `json:"site"`
	Domain    string              `json:"domain"`
	Property  string              `json:"property"`
	StartDate string              `json:"start_date"`
	EndDate   string              `json:"end_date"`
	Page      string              `json:"page,omitempty"`
	Pages     []store.PageMetric  `json:"pages"`
	Queries   []store.QueryMetric `json:"queries"`
}

// PageMetrics returns per-page and per-query metrics from gsc_daily. A page
// filter may be a full URL or a site-relative path (e.g. "/guides/foo"); it is
// normalized to the full URL form stored by Search Console.
func (s *Service) PageMetrics(ctx context.Context, siteRef string, opts PageMetricsOptions) (PageMetricsResult, error) {
	var res PageMetricsResult
	if opts.Days < 0 {
		return res, errors.New("days must be >= 0")
	}
	if opts.Limit < 0 {
		return res, errors.New("limit must be >= 0")
	}
	site, err := s.cfg.SiteByRef(siteRef)
	if err != nil {
		return res, err
	}
	loc, err := s.cfg.SiteTimezone(site)
	if err != nil {
		return res, err
	}
	end, err := s.resolveEndDate(loc, opts.AsOf)
	if err != nil {
		return res, err
	}
	days := opts.Days
	if days == 0 {
		days = s.cfg.Defaults.Days
	}
	start := end.AddDate(0, 0, -(days - 1))
	limit := opts.Limit
	if limit == 0 {
		limit = 50
	}
	pageFilter := strings.TrimSpace(opts.Page)
	if pageFilter != "" && !strings.HasPrefix(pageFilter, "http://") && !strings.HasPrefix(pageFilter, "https://") {
		if !strings.HasPrefix(pageFilter, "/") {
			pageFilter = "/" + pageFilter
		}
		pageFilter = strings.TrimRight(site.BaseURL, "/") + pageFilter
	}
	// Read-only path: no DDL on every page-metrics call.
	pages, err := s.st.PageMetrics(ctx, site.Key, gsc.FormatDate(start), gsc.FormatDate(end), pageFilter, limit)
	if err != nil {
		return res, err
	}
	queries, err := s.st.QueryMetrics(ctx, site.Key, gsc.FormatDate(start), gsc.FormatDate(end), pageFilter, limit)
	if err != nil {
		return res, err
	}
	if pages == nil {
		pages = []store.PageMetric{}
	}
	if queries == nil {
		queries = []store.QueryMetric{}
	}
	res = PageMetricsResult{
		Site:      site.Key,
		Domain:    site.Domain,
		Property:  site.Property,
		StartDate: gsc.FormatDate(start),
		EndDate:   gsc.FormatDate(end),
		Page:      pageFilter,
		Pages:     pages,
		Queries:   queries,
	}
	return res, nil
}

// resolveEndDate returns the requested date or yesterday in the site's
// timezone (Search Console data for today is incomplete).
func (s *Service) resolveEndDate(loc *time.Location, raw string) (time.Time, error) {
	if strings.TrimSpace(raw) != "" {
		return gsc.ParseDate(raw)
	}
	now := s.now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	return today.AddDate(0, 0, -1), nil
}

func pickInt(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func pickInt64(v, def int64) int64 {
	if v > 0 {
		return v
	}
	return def
}

func pickString(v, def string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return def
}
