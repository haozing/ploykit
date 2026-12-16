package renderx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// scaleSitemapInputs builds n static detail URLs through the Paths registry
// and counts Paths enumerations.
func scaleSitemapInputs(n int) ([]RouteSpec, *Registry, *atomic.Int64) {
	var pathsCalls atomic.Int64
	reg := NewRegistry()
	reg.RegisterPaths("/items/:slug", func(ctx context.Context) ([]PagePath, error) {
		pathsCalls.Add(1)
		out := make([]PagePath, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, PagePath{Params: Params{"slug": fmt.Sprintf("item-%04d", i)}})
		}
		return out, nil
	})
	routes := []RouteSpec{{Path: "/items/:slug", PageID: "item", Render: ModeStatic}}
	return routes, reg, &pathsCalls
}

func countURLTags(body string) int {
	return strings.Count(body, "<url>")
}

// TestSitemapIndexSkipsMaterializationAndShardMaterializesSlice pins the
// scaling contract: the sitemap index only enumerates base URLs (no lastmod/
// alternates callbacks at all), and one shard materializes exactly its own
// slice in one batch call.
func TestSitemapIndexSkipsMaterializationAndShardMaterializesSlice(t *testing.T) {
	const total = 1000
	const shardSize = 100
	routes, reg, pathsCalls := scaleSitemapInputs(total)
	updated := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)

	var lastmodCalls, altCalls atomic.Int64
	var batchLastmodCalls, batchAltCalls, batchLastmodQueries, batchAltQueries atomic.Int64
	opts := SitemapOptions{
		Registry:  reg,
		ShardSize: shardSize,
		Lastmod: func(context.Context, RouteSpec, string, Params) (time.Time, bool) {
			lastmodCalls.Add(1)
			return updated, true
		},
		Alternates: func(string) []SitemapAlternate {
			altCalls.Add(1)
			return nil
		},
		LastmodBatch: func(_ context.Context, queries []SitemapQuery) (map[string]time.Time, error) {
			batchLastmodCalls.Add(1)
			batchLastmodQueries.Add(int64(len(queries)))
			out := make(map[string]time.Time, len(queries))
			for _, q := range queries {
				out[q.Location] = updated
			}
			return out, nil
		},
		AlternatesBatch: func(_ context.Context, queries []SitemapQuery) (map[string][]SitemapAlternate, error) {
			batchAltCalls.Add(1)
			batchAltQueries.Add(int64(len(queries)))
			out := make(map[string][]SitemapAlternate, len(queries))
			for _, q := range queries {
				out[q.Location] = []SitemapAlternate{{Hreflang: "en", Href: q.Location}}
			}
			return out, nil
		},
	}
	primary, shard := NewSitemapHandlers(routes, "https://example.com", opts)

	index := body(t, get(t, primary, "/sitemap.xml"))
	if !strings.Contains(index, "<sitemapindex") {
		t.Fatalf("primary in sharded mode should serve sitemapindex, got:\n%s", index)
	}
	if got := strings.Count(index, "<sitemap>"); got != total/shardSize {
		t.Errorf("index shard count = %d, want %d", got, total/shardSize)
	}
	if n := lastmodCalls.Load(); n != 0 {
		t.Errorf("index must not call Lastmod, got %d", n)
	}
	if n := altCalls.Load(); n != 0 {
		t.Errorf("index must not call Alternates, got %d", n)
	}
	if n := batchLastmodCalls.Load(); n != 0 {
		t.Errorf("index must not call LastmodBatch, got %d", n)
	}
	if n := batchAltCalls.Load(); n != 0 {
		t.Errorf("index must not call AlternatesBatch, got %d", n)
	}
	if n := pathsCalls.Load(); n != 1 {
		t.Errorf("index Paths enumeration = %d, want 1", n)
	}

	shardBody := body(t, get(t, shard, "/sitemaps/sitemap-1.xml"))
	if got := countURLTags(shardBody); got != shardSize {
		t.Errorf("shard 1 url count = %d, want %d", got, shardSize)
	}
	if !strings.Contains(shardBody, "<loc>https://example.com/items/item-0000</loc><lastmod>2026-12-16</lastmod>") {
		t.Errorf("shard 1 first entry missing lastmod:\n%s", shardBody)
	}
	if !strings.Contains(shardBody, `xmlns:xhtml="http://www.w3.org/1999/xhtml"`) {
		t.Errorf("shard 1 missing xhtml namespace:\n%s", shardBody)
	}
	if n := batchLastmodCalls.Load(); n != 1 {
		t.Errorf("shard LastmodBatch calls = %d, want 1", n)
	}
	if n := batchAltCalls.Load(); n != 1 {
		t.Errorf("shard AlternatesBatch calls = %d, want 1", n)
	}
	if n := batchLastmodQueries.Load(); n != shardSize {
		t.Errorf("LastmodBatch query entries = %d, want %d", n, shardSize)
	}
	if n := batchAltQueries.Load(); n != shardSize {
		t.Errorf("AlternatesBatch query entries = %d, want %d", n, shardSize)
	}
	if n := lastmodCalls.Load(); n != 0 {
		t.Errorf("per-URL Lastmod should not run when batch covers the slice, got %d", n)
	}
	if n := altCalls.Load(); n != 0 {
		t.Errorf("per-URL Alternates should not run when batch covers the slice, got %d", n)
	}
}

// TestSitemapShardsMaterializeOnlyOwnSliceNoCache uses per-URL callbacks and
// CacheTTL=0: each shard request materializes only its slice, so 10 shard
// requests materialize 1000 URLs total (not 10 x 1000). Base enumeration runs
// per request without cache (documented zero-TTL behavior) but never calls the
// materialization callbacks for out-of-range URLs.
func TestSitemapShardsMaterializeOnlyOwnSliceNoCache(t *testing.T) {
	const total = 1000
	const shardSize = 100
	const shardCount = total / shardSize
	routes, reg, pathsCalls := scaleSitemapInputs(total)
	updated := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)

	var lastmodCalls, altCalls atomic.Int64
	opts := SitemapOptions{
		Registry:  reg,
		ShardSize: shardSize,
		CacheTTL:  0,
		Lastmod: func(_ context.Context, _ RouteSpec, location string, _ Params) (time.Time, bool) {
			lastmodCalls.Add(1)
			return updated, true
		},
		Alternates: func(location string) []SitemapAlternate {
			altCalls.Add(1)
			return []SitemapAlternate{{Hreflang: "en", Href: location}}
		},
	}
	primary, shard := NewSitemapHandlers(routes, "https://example.com", opts)
	_ = primary

	start := time.Now()
	seenURLs := 0
	for n := 1; n <= shardCount; n++ {
		body := body(t, get(t, shard, fmt.Sprintf("/sitemaps/sitemap-%d.xml", n)))
		urls := countURLTags(body)
		seenURLs += urls
		wantCalls := int64(n * shardSize)
		if got := lastmodCalls.Load(); got != wantCalls {
			t.Fatalf("after shard %d: Lastmod calls = %d, want %d", n, got, wantCalls)
		}
		if got := altCalls.Load(); got != wantCalls {
			t.Fatalf("after shard %d: Alternates calls = %d, want %d", n, got, wantCalls)
		}
		if urls != shardSize {
			t.Errorf("shard %d url count = %d, want %d", n, urls, shardSize)
		}
	}
	elapsed := time.Since(start)
	if seenURLs != total {
		t.Errorf("sum of shard URLs = %d, want %d", seenURLs, total)
	}
	if got := lastmodCalls.Load(); got != total {
		t.Errorf("total Lastmod calls = %d, want %d (not %d)", got, total, shardCount*total)
	}
	if got := altCalls.Load(); got != total {
		t.Errorf("total Alternates calls = %d, want %d (not %d)", got, total, shardCount*total)
	}
	if got := pathsCalls.Load(); got != shardCount {
		t.Errorf("TTL=0 Paths enumerations = %d, want %d (base list per request, documented)", got, shardCount)
	}
	// Slow enough to measure elapsed materialization; log for scale reports.
	if elapsed <= 0 {
		t.Fatalf("elapsed must be positive")
	}
	t.Logf("10 shards x %d URLs, TTL=0: Lastmod=%d Alternates=%d Paths=%d elapsed=%s",
		shardSize, lastmodCalls.Load(), altCalls.Load(), pathsCalls.Load(), elapsed)
}

// TestSitemapSharedHandlersCacheTTL verifies the shared service caches the base
// snapshot once across the index and every shard, caches each materialized
// shard slice, and drops materialized slices when the base snapshot refreshes.
func TestSitemapSharedHandlersCacheTTL(t *testing.T) {
	const total = 1000
	const shardSize = 100
	const shardCount = total / shardSize
	routes, reg, pathsCalls := scaleSitemapInputs(total)
	updated := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)

	var lastmodCalls, altCalls atomic.Int64
	opts := SitemapOptions{
		Registry:  reg,
		ShardSize: shardSize,
		CacheTTL:  time.Minute,
		Lastmod: func(context.Context, RouteSpec, string, Params) (time.Time, bool) {
			lastmodCalls.Add(1)
			return updated, true
		},
		Alternates: func(string) []SitemapAlternate {
			altCalls.Add(1)
			return []SitemapAlternate{{Hreflang: "en", Href: "/x"}}
		},
	}
	primary, shard := NewSitemapHandlers(routes, "https://example.com", opts)
	svc := primary.(*sitemapHandler).svc
	cur := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return cur }

	getPaths := func(path string) string {
		if path == "/sitemap.xml" {
			return body(t, get(t, primary, path))
		}
		return body(t, get(t, shard, path))
	}

	index := getPaths("/sitemap.xml")
	if !strings.Contains(index, "<sitemapindex") {
		t.Fatalf("expected index:\n%s", index)
	}
	if n := pathsCalls.Load(); n != 1 {
		t.Fatalf("index Paths enumeration = %d, want 1", n)
	}
	if n := lastmodCalls.Load(); n != 0 {
		t.Fatalf("index must not materialize, Lastmod = %d", n)
	}

	for n := 1; n <= shardCount; n++ {
		b := getPaths(fmt.Sprintf("/sitemaps/sitemap-%d.xml", n))
		if got := countURLTags(b); got != shardSize {
			t.Errorf("shard %d url count = %d, want %d", n, got, shardSize)
		}
		if got := pathsCalls.Load(); got != 1 {
			t.Fatalf("after shard %d: Paths enumeration = %d, want 1 (shared base cache)", n, got)
		}
	}
	if got := lastmodCalls.Load(); got != total {
		t.Errorf("first round Lastmod calls = %d, want %d", got, total)
	}
	if got := altCalls.Load(); got != total {
		t.Errorf("first round Alternates calls = %d, want %d", got, total)
	}

	// Second round inside TTL: every handler request must hit the caches.
	for n := 1; n <= shardCount; n++ {
		_ = getPaths(fmt.Sprintf("/sitemaps/sitemap-%d.xml", n))
	}
	_ = getPaths("/sitemap.xml")
	if got := pathsCalls.Load(); got != 1 {
		t.Errorf("cached round Paths enumeration = %d, want 1", got)
	}
	if got := lastmodCalls.Load(); got != total {
		t.Errorf("cached round Lastmod calls = %d, want %d (no recompute)", got, total)
	}
	if got := altCalls.Load(); got != total {
		t.Errorf("cached round Alternates calls = %d, want %d (no recompute)", got, total)
	}

	// Expire the cache: the next shard refreshes the base once and
	// rematerializes ONLY its own slice, not the whole set.
	cur = cur.Add(2 * time.Minute)
	_ = getPaths("/sitemaps/sitemap-1.xml")
	if got := pathsCalls.Load(); got != 2 {
		t.Errorf("after TTL refresh Paths enumeration = %d, want 2", got)
	}
	if got := lastmodCalls.Load(); got != total+shardSize {
		t.Errorf("after refresh Lastmod calls = %d, want %d (only shard 1 rematerialized)", got, total+shardSize)
	}
}

// TestNewSitemapHandlersByteIdenticalToLegacyConstructors pins output parity
// between the shared-service constructors and the legacy single-service
// handlers in zero-value / single-file and sharded configurations.
func TestNewSitemapHandlersByteIdenticalToLegacyConstructors(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterPaths("/blog/:slug", func(ctx context.Context) ([]PagePath, error) {
		return []PagePath{{Params: Params{"slug": "hello"}}, {Params: Params{"slug": "world"}}}, nil
	})
	filter := func(route RouteSpec, location string, params Params) bool {
		return location != "/blog/world"
	}
	routes := seoTestRoutes()

	// Single-file (zero ShardSize).
	singleOpts := SitemapOptions{Registry: reg, Filter: filter}
	legacySingle := body(t, get(t, SitemapHandler(routes, "https://example.com", singleOpts), "/sitemap.xml"))
	newSingle, _ := NewSitemapHandlers(routes, "https://example.com", singleOpts)
	gotNewSingle := body(t, get(t, newSingle, "/sitemap.xml"))
	if gotNewSingle != legacySingle {
		t.Errorf("single-file output changed:\n--- legacy ---\n%s--- new ---\n%s", legacySingle, gotNewSingle)
	}

	// Sharded.
	shardOpts := SitemapOptions{Registry: reg, Filter: filter, ShardSize: 2}
	legacyPrimary := body(t, get(t, SitemapHandler(routes, "https://example.com", shardOpts), "/sitemap.xml"))
	legacyShard := SitemapShardHandler(routes, "https://example.com", shardOpts)
	newPrimary, newShard := NewSitemapHandlers(routes, "https://example.com", shardOpts)
	if got := body(t, get(t, newPrimary, "/sitemap.xml")); got != legacyPrimary {
		t.Errorf("index output changed:\n--- legacy ---\n%s--- new ---\n%s", legacyPrimary, got)
	}
	for n := 1; n <= 2; n++ {
		p := fmt.Sprintf("/sitemaps/sitemap-%d.xml", n)
		want := body(t, get(t, legacyShard, p))
		if got := body(t, get(t, newShard, p)); got != want {
			t.Errorf("shard %d output changed:\n--- legacy ---\n%s--- new ---\n%s", n, want, got)
		}
	}
}

func TestSitemapBatchFallbackAndErrorDegradation(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/a", PageID: "a", Render: ModeStatic},
		{Path: "/b", PageID: "b", Render: ModeStatic},
		{Path: "/c", PageID: "c", Render: ModeStatic},
		{Path: "/d", PageID: "d", Render: ModeStatic},
	}
	updated := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)

	t.Run("batch covers some entries, single fallback covers misses", func(t *testing.T) {
		var lastmodFallback, altsFallback []string
		opts := SitemapOptions{
			LastmodBatch: func(_ context.Context, queries []SitemapQuery) (map[string]time.Time, error) {
				if len(queries) != 4 {
					t.Errorf("LastmodBatch queries = %d, want 4", len(queries))
				}
				return map[string]time.Time{"/a": updated}, nil
			},
			AlternatesBatch: func(_ context.Context, queries []SitemapQuery) (map[string][]SitemapAlternate, error) {
				return map[string][]SitemapAlternate{
					"/a": {{Hreflang: "en", Href: "/a"}},
					// Present with nil means "handled, no alternates": no single
					// fallback for /b.
					"/b": nil,
				}, nil
			},
			Lastmod: func(_ context.Context, _ RouteSpec, location string, _ Params) (time.Time, bool) {
				lastmodFallback = append(lastmodFallback, location)
				if location == "/b" {
					return updated.Add(24 * time.Hour), true
				}
				return time.Time{}, false
			},
			Alternates: func(location string) []SitemapAlternate {
				altsFallback = append(altsFallback, location)
				if location == "/c" {
					return []SitemapAlternate{{Hreflang: "de", Href: "/de/c"}}
				}
				return nil
			},
		}
		h := SitemapHandler(routes, "https://example.com", opts)
		got := body(t, get(t, h, "/sitemap.xml"))
		for _, want := range []string{
			"<loc>https://example.com/a</loc><lastmod>2026-12-16</lastmod>",
			"<loc>https://example.com/b</loc><lastmod>2026-12-17</lastmod>",
			"<loc>https://example.com/c</loc>",
			"<loc>https://example.com/d</loc>",
			`hreflang="en" href="https://example.com/a"`,
			`hreflang="de" href="https://example.com/de/c"`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, `hreflang="en" href="https://example.com/b"`) {
			t.Errorf("/b was present in batch map as nil; must not get alternates:\n%s", got)
		}
		if len(lastmodFallback) != 3 {
			t.Errorf("Lastmod fallback called %d times (%v), want 3 (/b,/c,/d)", len(lastmodFallback), lastmodFallback)
		}
		if len(altsFallback) != 2 {
			t.Errorf("Alternates fallback called %d times (%v), want 2 (/c,/d)", len(altsFallback), altsFallback)
		}
	})

	t.Run("batch error warns and falls back to single callbacks", func(t *testing.T) {
		var warnings []string
		var lastmodCalls, altCalls int
		opts := SitemapOptions{
			Warn: func(format string, args ...any) {
				warnings = append(warnings, fmt.Sprintf(format, args...))
			},
			LastmodBatch: func(context.Context, []SitemapQuery) (map[string]time.Time, error) {
				return nil, errors.New("db down")
			},
			AlternatesBatch: func(context.Context, []SitemapQuery) (map[string][]SitemapAlternate, error) {
				return nil, errors.New("db down")
			},
			Lastmod: func(_ context.Context, _ RouteSpec, location string, _ Params) (time.Time, bool) {
				lastmodCalls++
				return updated, true
			},
			Alternates: func(location string) []SitemapAlternate {
				altCalls++
				return []SitemapAlternate{{Hreflang: "en", Href: location}}
			},
		}
		got := body(t, get(t, SitemapHandler(routes, "https://example.com", opts), "/sitemap.xml"))
		if len(warnings) != 2 {
			t.Errorf("warnings = %v, want 2 (LastmodBatch + AlternatesBatch)", warnings)
		}
		if lastmodCalls != 4 {
			t.Errorf("Lastmod fallback calls = %d, want 4", lastmodCalls)
		}
		if altCalls != 4 {
			t.Errorf("Alternates fallback calls = %d, want 4", altCalls)
		}
		if strings.Count(got, "<lastmod>2026-12-16</lastmod>") != 4 {
			t.Errorf("all 4 entries should carry fallback lastmod:\n%s", got)
		}
		if strings.Count(got, `rel="alternate"`) != 4 {
			t.Errorf("all 4 entries should carry fallback alternates:\n%s", got)
		}
	})

	t.Run("batch error with no single callbacks degrades to loc-only", func(t *testing.T) {
		var warnings []string
		opts := SitemapOptions{
			Warn: func(format string, args ...any) {
				warnings = append(warnings, fmt.Sprintf(format, args...))
			},
			LastmodBatch: func(context.Context, []SitemapQuery) (map[string]time.Time, error) {
				return nil, errors.New("db down")
			},
			AlternatesBatch: func(context.Context, []SitemapQuery) (map[string][]SitemapAlternate, error) {
				return nil, errors.New("db down")
			},
		}
		resp := get(t, SitemapHandler(routes, "https://example.com", opts), "/sitemap.xml")
		if resp.StatusCode != 200 {
			t.Fatalf("batch errors must never fail the sitemap, got %d", resp.StatusCode)
		}
		got := body(t, resp)
		if strings.Contains(got, "lastmod") || strings.Contains(got, "xhtml") {
			t.Errorf("no single callbacks: expected loc-only urlset:\n%s", got)
		}
		if len(warnings) != 2 {
			t.Errorf("warnings = %v, want 2", warnings)
		}
	})

	t.Run("batch misses with no single callbacks omit lastmod and alternates", func(t *testing.T) {
		opts := SitemapOptions{
			LastmodBatch: func(_ context.Context, _ []SitemapQuery) (map[string]time.Time, error) {
				return map[string]time.Time{"/a": updated}, nil
			},
			AlternatesBatch: func(_ context.Context, _ []SitemapQuery) (map[string][]SitemapAlternate, error) {
				return map[string][]SitemapAlternate{}, nil
			},
		}
		got := body(t, get(t, SitemapHandler(routes, "https://example.com", opts), "/sitemap.xml"))
		if strings.Count(got, "<lastmod>") != 1 {
			t.Errorf("only /a should have lastmod:\n%s", got)
		}
		if strings.Contains(got, "xhtml") {
			t.Errorf("no alternates expected:\n%s", got)
		}
	})
}
