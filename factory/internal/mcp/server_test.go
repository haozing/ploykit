package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit-factory/internal/opps"
	"github.com/haozing/ploykit-factory/internal/service"
	"github.com/haozing/ploykit-factory/internal/store"
)

type fakeBackend struct {
	mu sync.Mutex

	syncCalls    []string
	syncOpts     []service.SyncOptions
	oppsCalls    []string
	oppsOpts     []service.OpportunitiesOptions
	metricsCalls []string
	metricsOpts  []service.PageMetricsOptions
	err          error
}

func (f *fakeBackend) SyncGSC(_ context.Context, siteRef string, opts service.SyncOptions) (service.SyncResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.syncCalls = append(f.syncCalls, siteRef)
	f.syncOpts = append(f.syncOpts, opts)
	if f.err != nil {
		return service.SyncResult{}, f.err
	}
	return service.SyncResult{
		Site:      siteRef,
		Domain:    "beadsize.com",
		Property:  "sc-domain:beadsize.com",
		StartDate: "2026-12-09",
		EndDate:   "2026-12-15",
		Rows:      42,
		Upserted:  42,
		Chunks:    1,
	}, nil
}

func (f *fakeBackend) Opportunities(_ context.Context, siteRef string, opts service.OpportunitiesOptions) (opps.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.oppsCalls = append(f.oppsCalls, siteRef)
	f.oppsOpts = append(f.oppsOpts, opts)
	if f.err != nil {
		return opps.Report{}, f.err
	}
	return opps.BuildReport(opps.Data{
		Site:        siteRef,
		GeneratedAt: time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC),
		Window: opps.Window{
			StartDate: "2026-11-18",
			EndDate:   "2026-12-15",
			Days:      28,
		},
	}, opps.Thresholds{}), nil
}

func (f *fakeBackend) PageMetrics(_ context.Context, siteRef string, opts service.PageMetricsOptions) (service.PageMetricsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metricsCalls = append(f.metricsCalls, siteRef)
	f.metricsOpts = append(f.metricsOpts, opts)
	if f.err != nil {
		return service.PageMetricsResult{}, f.err
	}
	return service.PageMetricsResult{
		Site:      siteRef,
		Domain:    "beadsize.com",
		Property:  "sc-domain:beadsize.com",
		StartDate: "2026-11-18",
		EndDate:   "2026-12-15",
		Page:      opts.Page,
		Pages: []store.PageMetric{
			{Page: "/guides/bead-size", Clicks: 5, Impressions: 100, CTR: 0.05, Position: 9},
		},
		Queries: []store.QueryMetric{
			{Query: "bead size", Page: "/guides/bead-size", Clicks: 5, Impressions: 100, CTR: 0.05, Position: 9},
		},
	}, nil
}

func connectClient(t *testing.T, b Backend) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	server := NewServer(b, ServerOptions{Name: "test-factory", Version: "9.9.9"})
	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "1.0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestListTools(t *testing.T) {
	cs := connectClient(t, &fakeBackend{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := map[string]string{}
	for _, tool := range res.Tools {
		got[tool.Name] = tool.Description
	}
	want := []string{"gsc_sync", "seo_opportunities", "seo_page_metrics"}
	if len(got) != len(want) {
		t.Fatalf("tools = %v, want %v", keys(got), want)
	}
	for _, name := range want {
		desc, ok := got[name]
		if !ok {
			t.Fatalf("missing tool %q (got %v)", name, keys(got))
		}
		if strings.TrimSpace(desc) == "" {
			t.Fatalf("tool %q has empty description", name)
		}
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func resultText(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("tool result has no content")
	}
	tc, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *TextContent", res.Content[0])
	}
	return tc.Text
}

func TestCallSEOOpportunities(t *testing.T) {
	fake := &fakeBackend{}
	cs := connectClient(t, fake)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "seo_opportunities",
		Arguments: map[string]any{"site": "beadsize", "top": 5, "window_days": 14, "as_of": "2026-12-15"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool returned error: %s", resultText(t, res))
	}
	var report opps.Report
	if err := json.Unmarshal([]byte(resultText(t, res)), &report); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if report.Site != "beadsize" || report.ContentGap.Skipped != "no content snapshot" {
		t.Fatalf("report = %+v", report)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.oppsCalls) != 1 || fake.oppsCalls[0] != "beadsize" {
		t.Fatalf("opps calls = %v", fake.oppsCalls)
	}
	opts := fake.oppsOpts[0]
	if opts.Top != 5 || opts.WindowDays != 14 || opts.AsOf != "2026-12-15" {
		t.Fatalf("opps opts = %+v", opts)
	}
}

func TestCallGCSSync(t *testing.T) {
	fake := &fakeBackend{}
	cs := connectClient(t, fake)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "gsc_sync",
		Arguments: map[string]any{"site": "beadsize.com", "days": 7},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool error: %s", resultText(t, res))
	}
	var out service.SyncResult
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatal(err)
	}
	if out.Site != "beadsize.com" || out.Rows != 42 || out.Upserted != 42 {
		t.Fatalf("result = %+v", out)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.syncCalls) != 1 || fake.syncCalls[0] != "beadsize.com" || fake.syncOpts[0].Days != 7 {
		t.Fatalf("sync calls = %v opts=%+v", fake.syncCalls, fake.syncOpts)
	}
}

func TestCallSEOPageMetrics(t *testing.T) {
	fake := &fakeBackend{}
	cs := connectClient(t, fake)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "seo_page_metrics",
		Arguments: map[string]any{"site": "beadsize", "days": 28, "page": "/guides/bead-size", "limit": 10},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool error: %s", resultText(t, res))
	}
	var out service.PageMetricsResult
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatal(err)
	}
	if out.Site != "beadsize" || len(out.Pages) != 1 || out.Pages[0].Page != "/guides/bead-size" || len(out.Queries) != 1 {
		t.Fatalf("result = %+v", out)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.metricsCalls) != 1 || fake.metricsOpts[0].Page != "/guides/bead-size" || fake.metricsOpts[0].Days != 28 || fake.metricsOpts[0].Limit != 10 {
		t.Fatalf("metrics opts = %+v", fake.metricsOpts)
	}
}

func TestToolMissingSiteIsError(t *testing.T) {
	fake := &fakeBackend{}
	cs := connectClient(t, fake)
	for _, name := range []string{"gsc_sync", "seo_opportunities", "seo_page_metrics"} {
		// Missing property: the SDK schema rejects it before the handler runs.
		res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err == nil {
			if !res.IsError {
				t.Fatalf("%s: expected IsError for missing site", name)
			}
			if txt := resultText(t, res); !strings.Contains(txt, "site") {
				t.Fatalf("%s error text = %q", name, txt)
			}
		}
		// Empty string reaches the handler guard.
		res, err = cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: map[string]any{"site": "  "}})
		if err != nil {
			t.Fatalf("%s CallTool (empty site): %v", name, err)
		}
		if !res.IsError {
			t.Fatalf("%s: expected IsError for empty site", name)
		}
		if txt := resultText(t, res); !strings.Contains(txt, "site is required") {
			t.Fatalf("%s error text = %q", name, txt)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.syncCalls)+len(fake.oppsCalls)+len(fake.metricsCalls) != 0 {
		t.Fatal("backend must not be called when site is missing")
	}
}

func TestToolBackendErrorBecomesToolError(t *testing.T) {
	fake := &fakeBackend{err: errors.New("database down")}
	cs := connectClient(t, fake)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "seo_opportunities",
		Arguments: map[string]any{"site": "beadsize"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected IsError result")
	}
	txt := resultText(t, res)
	if !strings.Contains(txt, "database down") {
		t.Fatalf("error text = %q", txt)
	}
}

func TestDefaultServerOptions(t *testing.T) {
	s := NewServer(&fakeBackend{}, ServerOptions{})
	if s == nil {
		t.Fatal("nil server")
	}
	if DefaultName != "ploykit-factory" || DefaultVersion != "0.1.0" {
		t.Fatalf("defaults = %s/%s", DefaultName, DefaultVersion)
	}
}
