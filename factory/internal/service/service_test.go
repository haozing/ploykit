package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/haozing/ploykit-factory/internal/config"
	"github.com/haozing/ploykit-factory/internal/gsc"
	"github.com/haozing/ploykit-factory/internal/store"
)

type staticToken string

func (s staticToken) Token(context.Context) (string, error) { return string(s), nil }

func TestSyncSnapshotOpportunitiesAndMetrics(t *testing.T) {
	dbURL := dbURLForTest(t)
	ctx := context.Background()

	// Mock site serving sitemap + one HTML page; URL is needed when building config.
	var siteBase string
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/guides/bead-size</loc></url></urlset>`, siteBase)
		case "/guides/bead-size":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>Bead Size Guide</title><meta name="description" content="Find your bead size"><meta name="keywords" content="beads, jewelry"></head><body><h1>Bead Size</h1><p>How to choose the right bead size for your bracelet.</p></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer siteSrv.Close()
	siteBase = siteSrv.URL

	// Mock GSC API: token endpoint + searchAnalytics endpoint.
	var gscMu sync.Mutex
	gscCalls := 0
	gscSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_, _ = io.WriteString(w, `{"access_token":"svc-token","expires_in":3600,"token_type":"Bearer"}`)
		case strings.HasSuffix(r.URL.Path, "/searchAnalytics/query"):
			gscMu.Lock()
			gscCalls++
			gscMu.Unlock()
			if got := r.Header.Get("Authorization"); got != "Bearer svc-token" {
				t.Errorf("Authorization = %q", got)
			}
			var qr gsc.QueryRequest
			if err := json.NewDecoder(r.Body).Decode(&qr); err != nil {
				t.Errorf("decode query: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			rows := []gsc.ApiRow{
				{Keys: []string{"bead size", siteBase + "/guides/bead-size", qr.StartDate, "usa", "desktop"}, Clicks: 2, Impressions: 100, CTR: 0.02, Position: 9},
				{Keys: []string{"silver clasp", siteBase + "/missing", qr.StartDate, "gbr", "mobile"}, Clicks: 1, Impressions: 50, CTR: 0.02, Position: 5},
			}
			_ = json.NewEncoder(w).Encode(gsc.QueryResponse{Rows: rows})
		default:
			http.NotFound(w, r)
		}
	}))
	defer gscSrv.Close()

	siteKey := fmt.Sprintf("svc-test-%d", time.Now().UnixNano())
	cfgYAML := fmt.Sprintf(`
defaults:
  timezone: UTC
  days: 7
  window_days: 7
  chunk_days: 3
  dimensions: [country, device]
  snapshot:
    limit: 10
    timeout_seconds: 5
    allow_private: true
sites:
  - key: %s
    domain: svc.example
    base_url: %s
`, siteKey, siteBase)
	cfg, err := config.Parse([]byte(cfgYAML))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(st.Close)
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	gscClient := gsc.NewClient(staticToken("svc-token"), gscSrv.Client(), gscSrv.URL+"/webmasters/v3", quietLogger())
	svc, err := New(Options{
		Config: cfg,
		Store:  st,
		GSC:    gscClient,
		Logger: quietLogger(),
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}

	// 1. Sync 7 days ending yesterday (2026-12-15) in 3-day chunks.
	syncRes, err := svc.SyncGSC(ctx, siteKey, SyncOptions{Days: 7})
	if err != nil {
		t.Fatalf("SyncGSC: %v", err)
	}
	if syncRes.StartDate != "2026-12-09" || syncRes.EndDate != "2026-12-15" {
		t.Fatalf("sync window = %s..%s", syncRes.StartDate, syncRes.EndDate)
	}
	if syncRes.Chunks != 3 || syncRes.Rows != 6 || syncRes.Upserted != 6 {
		t.Fatalf("sync result = %+v", syncRes)
	}
	if gscCalls != 3 {
		t.Fatalf("gsc calls = %d, want 3 chunks", gscCalls)
	}

	// Re-running the same window is idempotent.
	if _, err := svc.SyncGSC(ctx, siteKey, SyncOptions{Days: 7}); err != nil {
		t.Fatalf("second SyncGSC: %v", err)
	}

	// 2. Snapshot content.
	snapRes, err := svc.SnapshotContent(ctx, siteKey, SnapshotOptions{})
	if err != nil {
		t.Fatalf("SnapshotContent: %v", err)
	}
	if snapRes.Pages != 1 || snapRes.Site != siteKey {
		t.Fatalf("snapshot result = %+v", snapRes)
	}

	// 3. Opportunities over the 7-day window ending 2026-12-15.
	report, err := svc.Opportunities(ctx, siteKey, OpportunitiesOptions{AsOf: "2026-12-15"})
	if err != nil {
		t.Fatalf("Opportunities: %v", err)
	}
	if report.Site != siteKey || report.Window.StartDate != "2026-12-09" || report.Window.EndDate != "2026-12-15" || report.Window.Days != 7 {
		t.Fatalf("report window = %+v", report.Window)
	}
	if report.ContentGap.Skipped != "" {
		t.Fatalf("content gap unexpectedly skipped: %q", report.ContentGap.Skipped)
	}
	foundGap := false
	for _, op := range report.ContentGap.Items {
		if op.Query == "silver clasp" {
			foundGap = true
		}
		if op.Query == "bead size" {
			t.Fatalf("matching query should not be a content gap: %+v", op)
		}
	}
	if !foundGap {
		t.Fatalf("expected silver clasp content gap, got %+v", report.ContentGap.Items)
	}
	foundStriking := false
	for _, op := range report.StrikingDistance {
		if op.Query == "bead size" {
			foundStriking = true
			// 7 days synced -> 3 rows for the query (one per chunk date) -> clicks 6.
			if op.Evidence.Clicks != 6 || op.Evidence.Impressions != 300 {
				t.Fatalf("striking evidence = %+v", op.Evidence)
			}
		}
	}
	if !foundStriking {
		t.Fatalf("expected bead size striking distance, got %+v", report.StrikingDistance)
	}

	// Top override is applied to the report thresholds.
	topReport, err := svc.Opportunities(ctx, siteKey, OpportunitiesOptions{AsOf: "2026-12-15", Top: 1})
	if err != nil {
		t.Fatal(err)
	}
	if topReport.Thresholds.Top != 1 {
		t.Fatalf("thresholds top = %d", topReport.Thresholds.Top)
	}

	// 4. Page metrics: site-relative path is normalized to the full URL.
	metrics, err := svc.PageMetrics(ctx, siteKey, PageMetricsOptions{
		Days: 7, Page: "/guides/bead-size", Limit: 10, AsOf: "2026-12-15",
	})
	if err != nil {
		t.Fatalf("PageMetrics: %v", err)
	}
	if metrics.Page != siteBase+"/guides/bead-size" {
		t.Fatalf("normalized page = %q", metrics.Page)
	}
	if len(metrics.Pages) != 1 {
		t.Fatalf("pages = %+v", metrics.Pages)
	}
	p := metrics.Pages[0]
	if p.Clicks != 6 || p.Impressions != 300 || p.Position != 9 {
		t.Fatalf("page metric = %+v", p)
	}
	if len(metrics.Queries) != 1 || metrics.Queries[0].Query != "bead size" {
		t.Fatalf("queries = %+v", metrics.Queries)
	}

	all, err := svc.PageMetrics(ctx, siteKey, PageMetricsOptions{Days: 7, AsOf: "2026-12-15"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Pages) != 2 || len(all.Queries) != 2 {
		t.Fatalf("all metrics = pages %d queries %d", len(all.Pages), len(all.Queries))
	}
}

func TestSnapshotContentPreservesSnapshotOnPartialFailure(t *testing.T) {
	dbURL := dbURLForTest(t)
	ctx := context.Background()

	var mu sync.Mutex
	failBad := true
	var siteBase string
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/b</loc></url></urlset>`, siteBase, siteBase)
		case "/a":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>A</title></head><body><h1>A</h1></body></html>`)
		case "/b":
			mu.Lock()
			failing := failBad
			mu.Unlock()
			if failing {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>B</title></head><body><h1>B</h1></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer siteSrv.Close()
	siteBase = siteSrv.URL

	siteKey := fmt.Sprintf("svc-partial-%d", time.Now().UnixNano())
	cfgYAML := fmt.Sprintf(`
defaults:
  snapshot:
    limit: 10
    timeout_seconds: 5
    allow_private: true
sites:
  - key: %s
    domain: partial.example
    base_url: %s
`, siteKey, siteBase)
	cfg, err := config.Parse([]byte(cfgYAML))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(st.Close)
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, err := New(Options{
		Config: cfg,
		Store:  st,
		Logger: quietLogger(),
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}

	// Pre-populate a known-good snapshot.
	if _, err := st.ReplaceSnapshot(ctx, siteKey, []store.ContentPage{{
		Site:        siteKey,
		Path:        "/old",
		Title:       "Old page",
		Slug:        "old",
		Tags:        []string{"old"},
		TextSnippet: "old snippet",
	}}); err != nil {
		t.Fatalf("seed ReplaceSnapshot: %v", err)
	}

	// Partial crawl (one page 500) must fail and leave the old snapshot in place.
	res, err := svc.SnapshotContent(ctx, siteKey, SnapshotOptions{})
	if err == nil || !strings.Contains(err.Error(), "incomplete content snapshot") {
		t.Fatalf("err = %v, want incomplete snapshot error", err)
	}
	if res.Complete || res.FailedPages != 1 || res.Pages != 1 {
		t.Fatalf("result = %+v", res)
	}
	pages, err := st.ContentPages(ctx, siteKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Path != "/old" || pages[0].Title != "Old page" {
		t.Fatalf("snapshot after partial crawl = %+v, want unchanged /old", pages)
	}

	// Full crawl succeeds and replaces the snapshot.
	mu.Lock()
	failBad = false
	mu.Unlock()
	res, err = svc.SnapshotContent(ctx, siteKey, SnapshotOptions{})
	if err != nil {
		t.Fatalf("SnapshotContent full: %v", err)
	}
	if !res.Complete || res.Pages != 2 || res.FailedPages != 0 || res.FailedSitemaps != 0 || res.Truncated {
		t.Fatalf("result = %+v", res)
	}
	pages, err = st.ContentPages(ctx, siteKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].Path != "/a" || pages[1].Path != "/b" {
		t.Fatalf("snapshot after full crawl = %+v, want /a and /b", pages)
	}

	// A truncated crawl (limit 1) must be incomplete and preserve the snapshot.
	res, err = svc.SnapshotContent(ctx, siteKey, SnapshotOptions{Limit: 1})
	if err == nil || !strings.Contains(err.Error(), "truncated true") {
		t.Fatalf("err = %v, want incomplete truncated error", err)
	}
	if res.Complete || !res.Truncated || res.Pages != 1 {
		t.Fatalf("result = %+v", res)
	}
	pages, err = st.ContentPages(ctx, siteKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].Path != "/a" || pages[1].Path != "/b" {
		t.Fatalf("snapshot after truncated crawl = %+v, want unchanged /a /b", pages)
	}
}

func TestSyncGSCWithoutCredentials(t *testing.T) {
	cfg, err := config.Parse([]byte(`
sites:
  - key: a
    domain: a.example
`))
	if err != nil {
		t.Fatal(err)
	}
	// Store is required by New, but SyncGSC fails on missing GSC before touching DB.
	svc := &Service{cfg: cfg, now: time.Now}
	_, err = svc.SyncGSC(context.Background(), "a", SyncOptions{})
	if err == nil || !strings.Contains(err.Error(), "GSC credentials not configured") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveEndDateAndOptions(t *testing.T) {
	cfg, err := config.Parse([]byte(`
defaults:
  timezone: UTC
sites:
  - key: a
    domain: a.example
`))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{cfg: cfg, now: func() time.Time { return time.Date(2026, 12, 16, 23, 30, 0, 0, time.UTC) }}
	loc, err := cfg.SiteTimezone(&cfg.Sites[0])
	if err != nil {
		t.Fatal(err)
	}
	end, err := svc.resolveEndDate(loc, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := end.Format(gsc.DateLayout); got != "2026-12-15" {
		t.Fatalf("default end = %s, want 2026-12-15", got)
	}
	if got, _ := svc.resolveEndDate(loc, "2026-12-01"); got.Format(gsc.DateLayout) != "2026-12-01" {
		t.Fatalf("explicit end = %v", got)
	}
	if _, err := svc.resolveEndDate(loc, "bad"); err == nil {
		t.Fatal("expected error for invalid as-of date")
	}
	if pickInt(0, 5) != 5 || pickInt(3, 5) != 3 || pickString("", "d") != "d" || pickInt64(0, 7) != 7 {
		t.Fatal("pick helpers broken")
	}
}

func TestNegativeOptionsRejected(t *testing.T) {
	cfg, err := config.Parse([]byte(`
sites:
  - key: a
    domain: a.example
`))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{cfg: cfg, now: time.Now}
	if _, err := svc.SyncGSC(context.Background(), "a", SyncOptions{Days: -1}); err == nil || !strings.Contains(err.Error(), "days") {
		t.Fatalf("negative sync days err = %v", err)
	}
	if _, err := svc.Opportunities(context.Background(), "a", OpportunitiesOptions{Top: -1}); err == nil || !strings.Contains(err.Error(), "top") {
		t.Fatalf("negative top err = %v", err)
	}
	if _, err := svc.Opportunities(context.Background(), "a", OpportunitiesOptions{WindowDays: -1}); err == nil || !strings.Contains(err.Error(), "window_days") {
		t.Fatalf("negative window days err = %v", err)
	}
	if _, err := svc.PageMetrics(context.Background(), "a", PageMetricsOptions{Days: -1}); err == nil || !strings.Contains(err.Error(), "days") {
		t.Fatalf("negative metric days err = %v", err)
	}
	if _, err := svc.PageMetrics(context.Background(), "a", PageMetricsOptions{Limit: -1}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("negative metric limit err = %v", err)
	}
	if _, err := svc.SnapshotContent(context.Background(), "a", SnapshotOptions{Limit: -1}); err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Fatalf("negative snapshot limit err = %v", err)
	}
}

func TestSnapshotContentRefusesEmptyOverwriteUnlessAllowed(t *testing.T) {
	dbURL := dbURLForTest(t)
	ctx := context.Background()

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sitemap.xml" {
			io.WriteString(w, `<urlset></urlset>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer siteSrv.Close()

	siteKey := fmt.Sprintf("svc-empty-%d", time.Now().UnixNano())
	cfgYAML := fmt.Sprintf(`
defaults:
  snapshot:
    limit: 10
    timeout_seconds: 5
    allow_private: true
sites:
  - key: %s
    domain: empty.example
    base_url: %s
`, siteKey, siteSrv.URL)
	cfg, err := config.Parse([]byte(cfgYAML))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = st.ReplaceSnapshot(c, siteKey, nil)
	})
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, err := New(Options{Config: cfg, Store: st, Logger: quietLogger(), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReplaceSnapshot(ctx, siteKey, []store.ContentPage{{
		Site: siteKey, Path: "/old", Title: "Old page", Slug: "old", TextSnippet: "old",
	}}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.SnapshotContent(ctx, siteKey, SnapshotOptions{AllowPrivate: true})
	if err == nil || !strings.Contains(err.Error(), "refusing to replace non-empty") {
		t.Fatalf("err = %v, want empty-overwrite refusal", err)
	}
	if res.Complete || res.Pages != 0 {
		t.Fatalf("result = %+v", res)
	}
	pages, err := st.ContentPages(ctx, siteKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Path != "/old" {
		t.Fatalf("snapshot after refused overwrite = %+v, want /old preserved", pages)
	}
	res, err = svc.SnapshotContent(ctx, siteKey, SnapshotOptions{AllowPrivate: true, AllowEmpty: true})
	if err != nil {
		t.Fatalf("SnapshotContent allow-empty: %v", err)
	}
	if !res.Complete || res.Pages != 0 {
		t.Fatalf("allow-empty result = %+v", res)
	}
	pages, err = st.ContentPages(ctx, siteKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 0 {
		t.Fatalf("snapshot after allow-empty = %+v, want empty", pages)
	}
}

func TestPageURLMatchesPath(t *testing.T) {
	cases := []struct {
		url, path string
		want      bool
	}{
		{"https://x.test/new", "/new", true},
		{"https://x.test/new?utm=1", "/new", true},
		{"https://x.test/old", "/new", false},
		{"https://x.test/", "/", true},
		{"https://x.test", "/", true},
	}
	for _, tc := range cases {
		if got := pageURLMatchesPath(tc.url, tc.path); got != tc.want {
			t.Errorf("pageURLMatchesPath(%q, %q) = %v, want %v", tc.url, tc.path, got, tc.want)
		}
	}
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func dbURLForTest(t *testing.T) string {
	t.Helper()
	url := strings.TrimSpace(config.ResolveDatabaseURL(nil))
	if url == "" {
		t.Skip("FACTORY_DATABASE_URL not set; skipping database tests")
	}
	return url
}
