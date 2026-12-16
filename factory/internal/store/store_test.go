package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	url := os.Getenv("FACTORY_DATABASE_URL")
	if url == "" {
		url = os.Getenv("TEST_DATABASE_URL")
	}
	if url == "" {
		t.Skip("FACTORY_DATABASE_URL or TEST_DATABASE_URL not set; skipping database tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(st.Close)
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	site := fmt.Sprintf("test-%s-%d", strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-")), time.Now().UnixNano())
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = st.pool.Exec(c, `DELETE FROM gsc_daily WHERE site = $1`, site)
		_, _ = st.pool.Exec(c, `DELETE FROM site_content_page WHERE site = $1`, site)
	})
	return st, site
}

func TestEnsureSchemaIdempotent(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := st.EnsureSchema(ctx); err != nil {
			t.Fatalf("EnsureSchema run %d: %v", i, err)
		}
	}
}

func TestOpenRequiresURL(t *testing.T) {
	if _, err := Open(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty database URL")
	}
}

func countRows(t *testing.T, st *Store, table, site string) int {
	t.Helper()
	var n int
	q := fmt.Sprintf(`SELECT count(*) FROM %s WHERE site = $1`, table)
	if err := st.pool.QueryRow(context.Background(), q, site).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestUpsertDailyIdempotentAndDimensionKeys(t *testing.T) {
	st, site := testStore(t)
	ctx := context.Background()

	base := DailyRow{
		Site: site, Date: "2026-12-01", Query: "bead size", Page: "https://beadsize.com/",
		DimensionKey: "", Clicks: 1, Impressions: 10, CTR: 0.1, Position: 8,
	}
	n, err := st.UpsertDaily(ctx, []DailyRow{base})
	if err != nil || n != 1 {
		t.Fatalf("first upsert = %d, %v", n, err)
	}

	// Re-running with updated metrics must not create a second row.
	base.Clicks = 3
	base.Impressions = 12
	base.CTR = 0.25
	base.Position = 4
	n, err = st.UpsertDaily(ctx, []DailyRow{base})
	if err != nil || n != 1 {
		t.Fatalf("second upsert = %d, %v", n, err)
	}
	if got := countRows(t, st, "gsc_daily", site); got != 1 {
		t.Fatalf("rows after idempotent upsert = %d, want 1", got)
	}
	aggs, err := st.AggregateByQueryPage(ctx, site, "2026-12-01", "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(aggs) != 1 || aggs[0].Clicks != 3 || aggs[0].Impressions != 12 || aggs[0].Position != 4 {
		t.Fatalf("aggregate after upsert = %+v", aggs)
	}

	// Same query/page/date with different dimension_key must coexist.
	us := base
	us.DimensionKey = "country=USA"
	us.Country = "USA"
	us.Clicks = 2
	us.Impressions = 8
	us.Position = 9
	if _, err := st.UpsertDaily(ctx, []DailyRow{us}); err != nil {
		t.Fatal(err)
	}
	gbr := base
	gbr.DimensionKey = "country=GBR"
	gbr.Country = "GBR"
	gbr.Clicks = 1
	gbr.Impressions = 5
	gbr.Position = 3
	if _, err := st.UpsertDaily(ctx, []DailyRow{gbr}); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, st, "gsc_daily", site); got != 3 {
		t.Fatalf("rows with distinct dimension keys = %d, want 3", got)
	}
	aggs, err = st.AggregateByQueryPage(ctx, site, "2026-12-01", "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(aggs) != 1 {
		t.Fatalf("aggregates = %+v", aggs)
	}
	a := aggs[0]
	if a.Clicks != 6 || a.Impressions != 25 {
		t.Fatalf("summed clicks/impressions = %v/%v, want 6/25", a.Clicks, a.Impressions)
	}
	// weighted position = (4*12 + 9*8 + 3*5)/25 = 135/25 = 5.4
	if a.Position < 5.3999 || a.Position > 5.4001 {
		t.Fatalf("weighted position = %v, want 5.4", a.Position)
	}
}

func TestUpsertDailyDeduplicatesInput(t *testing.T) {
	st, site := testStore(t)
	ctx := context.Background()
	row := DailyRow{
		Site: site, Date: "2026-12-02", Query: "q", Page: "p",
		DimensionKey: "device=MOBILE", Device: "MOBILE", Clicks: 1, Impressions: 2, Position: 5,
	}
	dup := row
	dup.Clicks = 9
	n, err := st.UpsertDaily(ctx, []DailyRow{row, dup})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("upserted = %d, want 1", n)
	}
	if got := countRows(t, st, "gsc_daily", site); got != 1 {
		t.Fatalf("rows = %d, want 1", got)
	}
	aggs, err := st.AggregateByQueryPage(ctx, site, "2026-12-02", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if len(aggs) != 1 || aggs[0].Clicks != 9 {
		t.Fatalf("last duplicate should win: %+v", aggs)
	}
}

func TestUpsertDailyEmpty(t *testing.T) {
	st, site := testStore(t)
	n, err := st.UpsertDaily(context.Background(), nil)
	if err != nil || n != 0 {
		t.Fatalf("empty upsert = %d, %v", n, err)
	}
	if got := countRows(t, st, "gsc_daily", site); got != 0 {
		t.Fatalf("rows = %d", got)
	}
}

func TestAggregateByQueryPageDateRange(t *testing.T) {
	st, site := testStore(t)
	ctx := context.Background()
	rows := []DailyRow{
		{Site: site, Date: "2026-12-01", Query: "early", Page: "/p", DimensionKey: "", Clicks: 1, Impressions: 10, Position: 5},
		{Site: site, Date: "2026-12-03", Query: "inside", Page: "/p", DimensionKey: "", Clicks: 2, Impressions: 20, Position: 6},
		{Site: site, Date: "2026-12-05", Query: "inside", Page: "/p", DimensionKey: "", Clicks: 3, Impressions: 30, Position: 8},
		{Site: site, Date: "2026-12-05", Query: "bigger", Page: "/q", DimensionKey: "", Clicks: 1, Impressions: 100, Position: 2},
		{Site: site, Date: "2026-12-10", Query: "late", Page: "/p", DimensionKey: "", Clicks: 4, Impressions: 40, Position: 1},
	}
	if _, err := st.UpsertDaily(ctx, rows); err != nil {
		t.Fatal(err)
	}
	aggs, err := st.AggregateByQueryPage(ctx, site, "2026-12-02", "2026-12-06")
	if err != nil {
		t.Fatal(err)
	}
	if len(aggs) != 2 {
		t.Fatalf("aggregates = %+v, want 2", aggs)
	}
	if aggs[0].Query != "bigger" || aggs[0].Impressions != 100 {
		t.Fatalf("order/values = %+v", aggs[0])
	}
	inside := aggs[1]
	if inside.Query != "inside" || inside.Clicks != 5 || inside.Impressions != 50 {
		t.Fatalf("inside = %+v", inside)
	}
	// weighted position = (6*20 + 8*30)/50 = 360/50 = 7.2
	if inside.Position < 7.1999 || inside.Position > 7.2001 {
		t.Fatalf("inside position = %v, want 7.2", inside.Position)
	}
	empty, err := st.AggregateByQueryPage(ctx, site, "2026-01-01", "2026-01-02")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty range = %#v, %v", empty, err)
	}
}

func TestPageAndQueryMetrics(t *testing.T) {
	st, site := testStore(t)
	ctx := context.Background()
	rows := []DailyRow{
		{Site: site, Date: "2026-12-01", Query: "q1", Page: "/a", DimensionKey: "", Clicks: 10, Impressions: 100, CTR: 0.1, Position: 2},
		{Site: site, Date: "2026-12-01", Query: "q2", Page: "/a", DimensionKey: "", Clicks: 5, Impressions: 50, CTR: 0.1, Position: 4},
		{Site: site, Date: "2026-12-02", Query: "q1", Page: "/b", DimensionKey: "", Clicks: 20, Impressions: 200, CTR: 0.1, Position: 3},
		{Site: site, Date: "2026-12-02", Query: "q1", Page: "/a", DimensionKey: "", Clicks: 10, Impressions: 100, CTR: 0.1, Position: 6},
	}
	if _, err := st.UpsertDaily(ctx, rows); err != nil {
		t.Fatal(err)
	}
	pages, err := st.PageMetrics(ctx, site, "2026-12-01", "2026-12-02", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].Page != "/a" || pages[1].Page != "/b" {
		t.Fatalf("pages = %+v", pages)
	}
	if pages[0].Clicks != 25 || pages[0].Impressions != 250 || pages[0].CTR < 0.0999 || pages[0].CTR > 0.1001 || pages[0].Position < 3.9999 || pages[0].Position > 4.0001 {
		t.Fatalf("page /a = %+v", pages[0])
	}
	filtered, err := st.PageMetrics(ctx, site, "2026-12-01", "2026-12-02", "/b", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].Page != "/b" || filtered[0].Clicks != 20 {
		t.Fatalf("filtered pages = %+v", filtered)
	}
	missing, err := st.PageMetrics(ctx, site, "2026-12-01", "2026-12-02", "/missing", 10)
	if err != nil || missing == nil || len(missing) != 0 {
		t.Fatalf("missing page = %#v, %v", missing, err)
	}

	queries, err := st.QueryMetrics(ctx, site, "2026-12-01", "2026-12-02", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 3 {
		t.Fatalf("queries = %+v", queries)
	}
	if queries[0].Query != "q1" || queries[0].Page != "/a" || queries[0].Clicks != 20 || queries[0].Impressions != 200 {
		t.Fatalf("first query = %+v", queries[0])
	}
	// q1 on /a: weighted position = (2*100 + 6*100)/200 = 4
	if queries[0].Position < 3.9999 || queries[0].Position > 4.0001 {
		t.Fatalf("q1 /a position = %v", queries[0].Position)
	}
	pageQueries, err := st.QueryMetrics(ctx, site, "2026-12-01", "2026-12-02", "/b", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pageQueries) != 1 || pageQueries[0].Page != "/b" || pageQueries[0].Query != "q1" {
		t.Fatalf("page queries = %+v", pageQueries)
	}
	limited, err := st.QueryMetrics(ctx, site, "2026-12-01", "2026-12-02", "", 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limited queries = %+v, %v", limited, err)
	}
}

func TestReplaceSnapshotAndContentPages(t *testing.T) {
	st, site := testStore(t)
	ctx := context.Background()

	pages := []ContentPage{
		{
			Site: site, Path: "/guides/bead-size", Title: "Bead Size Guide", Slug: "bead-size",
			Tags: []string{"guides", "beads"}, TextSnippet: "How to pick bead size",
			Description: "Guide description", H1: "Bead Size", FetchedAt: time.Date(2026, 12, 16, 1, 2, 3, 0, time.UTC),
		},
		{
			Site: site, Path: "/about", Title: "About", Slug: "about",
			Tags: nil, TextSnippet: "About snippet",
		},
	}
	n, err := st.ReplaceSnapshot(ctx, site, pages)
	if err != nil || n != 2 {
		t.Fatalf("replace = %d, %v", n, err)
	}
	got, err := st.ContentPages(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("pages = %+v", got)
	}
	// Ordered by path: /about before /guides/bead-size.
	if got[0].Path != "/about" || got[1].Path != "/guides/bead-size" {
		t.Fatalf("order = %q, %q", got[0].Path, got[1].Path)
	}
	if got[0].Tags == nil || len(got[0].Tags) != 0 {
		t.Fatalf("nil tags should normalize to empty slice: %#v", got[0].Tags)
	}
	if got[0].FetchedAt.IsZero() {
		t.Fatal("zero FetchedAt should default to now")
	}
	guide := got[1]
	if guide.Title != "Bead Size Guide" || guide.Slug != "bead-size" || guide.Description != "Guide description" || guide.H1 != "Bead Size" {
		t.Fatalf("guide = %+v", guide)
	}
	if len(guide.Tags) != 2 || guide.Tags[0] != "guides" || guide.Tags[1] != "beads" {
		t.Fatalf("tags = %v", guide.Tags)
	}
	if !guide.FetchedAt.Equal(time.Date(2026, 12, 16, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("fetched_at = %v", guide.FetchedAt)
	}

	// Replacing with a smaller set removes stale pages.
	replacement := []ContentPage{{Site: site, Path: "/new", Title: "New", Slug: "new", TextSnippet: "new"}}
	if n, err := st.ReplaceSnapshot(ctx, site, replacement); err != nil || n != 1 {
		t.Fatalf("replacement = %d, %v", n, err)
	}
	got, err = st.ContentPages(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "/new" {
		t.Fatalf("after replacement = %+v", got)
	}

	// Replacing with empty snapshot clears the site.
	if n, err := st.ReplaceSnapshot(ctx, site, nil); err != nil || n != 0 {
		t.Fatalf("empty replace = %d, %v", n, err)
	}
	got, err = st.ContentPages(ctx, site)
	if err != nil || len(got) != 0 {
		t.Fatalf("after clear = %+v, %v", got, err)
	}
	if _, err := st.ReplaceSnapshot(ctx, "", nil); err == nil {
		t.Fatal("expected error for empty site")
	}
}
