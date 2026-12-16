package renderx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSitemapCacheTTLGenerationRace pins the base-generation invariant: a
// request that fetched the old base cannot write its materialized slice into
// the cache after a concurrent request refreshed the base. The channel inside
// LastmodBatch holds request A mid-materialization while request B expires the
// TTL and refreshes the base; A must observe the generation change, retry with
// the new base, and never expose or cache URLs from the old snapshot.
func TestSitemapCacheTTLGenerationRace(t *testing.T) {
	var genMu sync.Mutex
	generation := 1
	setGeneration := func(g int) {
		genMu.Lock()
		generation = g
		genMu.Unlock()
	}

	reg := NewRegistry()
	reg.RegisterPaths("/guides/:slug", func(context.Context) ([]PagePath, error) {
		genMu.Lock()
		g := generation
		genMu.Unlock()
		if g == 1 {
			return []PagePath{
				{Params: Params{"slug": "a"}},
				{Params: Params{"slug": "b"}},
			}, nil
		}
		return []PagePath{
			{Params: Params{"slug": "c"}},
			{Params: Params{"slug": "d"}},
		}, nil
	})
	routes := []RouteSpec{{Path: "/guides/:slug", PageID: "guide", Render: ModeStatic}}

	entered := make(chan struct{})
	release := make(chan struct{})
	var firstCall atomic.Bool
	var lastmodCalls atomic.Int64
	opts := SitemapOptions{
		Registry:  reg,
		ShardSize: 1,
		CacheTTL:  time.Minute,
		LastmodBatch: func(context.Context, []SitemapQuery) (map[string]time.Time, error) {
			lastmodCalls.Add(1)
			if firstCall.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
			return nil, nil
		},
	}
	primary, shard := NewSitemapHandlers(routes, "https://example.com", opts)
	svc := primary.(*sitemapHandler).svc

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	// Request A: fetch base generation 1, then block inside materialization.
	doneA := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		shard.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemaps/sitemap-1.xml", nil))
		doneA <- rec
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("shard request A never entered materialization")
	}

	// Request B: expire the TTL and refresh the base while A is in flight.
	setGeneration(2)
	advance(2 * time.Minute)
	recB := httptest.NewRecorder()
	primary.ServeHTTP(recB, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	if recB.Code != http.StatusOK {
		t.Fatalf("index request B status = %d (%s)", recB.Code, recB.Body.String())
	}
	if !strings.Contains(recB.Body.String(), "/sitemaps/sitemap-2.xml") {
		t.Fatalf("index request B did not enumerate the new base:\n%s", recB.Body.String())
	}

	// Let A finish materializing the old base; it must retry against gen 2.
	close(release)
	var recA *httptest.ResponseRecorder
	select {
	case recA = <-doneA:
	case <-time.After(5 * time.Second):
		t.Fatal("shard request A did not finish after base refresh")
	}
	if recA.Code != http.StatusOK {
		t.Fatalf("shard request A status = %d (%s)", recA.Code, recA.Body.String())
	}
	bodyA := recA.Body.String()
	if strings.Contains(bodyA, "/guides/a") || strings.Contains(bodyA, "/guides/b") {
		t.Fatalf("stale shard response exposed the old base:\n%s", bodyA)
	}
	if !strings.Contains(bodyA, "/guides/c") {
		t.Fatalf("shard response A did not retry with the refreshed base:\n%s", bodyA)
	}

	// A's stale materialization must not have polluted the cache: the next
	// shard request hits the gen-2 cache (same URL set, no extra callback).
	recC := httptest.NewRecorder()
	shard.ServeHTTP(recC, httptest.NewRequest(http.MethodGet, "/sitemaps/sitemap-1.xml", nil))
	if recC.Code != http.StatusOK {
		t.Fatalf("shard request C status = %d (%s)", recC.Code, recC.Body.String())
	}
	bodyC := recC.Body.String()
	if strings.Contains(bodyC, "/guides/a") || strings.Contains(bodyC, "/guides/b") {
		t.Fatalf("cached shard slice still serves the old base:\n%s", bodyC)
	}
	if !strings.Contains(bodyC, "/guides/c") {
		t.Fatalf("cached shard slice missing refreshed base URL:\n%s", bodyC)
	}
	if got := lastmodCalls.Load(); got != 2 {
		t.Fatalf("LastmodBatch calls = %d, want 2 (stale attempt + one retry, then cache hit)", got)
	}
}
