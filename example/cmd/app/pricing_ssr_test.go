package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/authz"
	billinghttp "github.com/haozing/ploykit/billing/adapters/http"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"

	"myproduct/internal/accountmcp"
	"myproduct/internal/pricing"
)

// mutablePlanReader is the shared fixture used by the HTML page, the public
// API, the catalog projection (future MCP quote source) and checkout.
type mutablePlanReader struct {
	plans []domain.Plan
	err   error
}

func (r *mutablePlanReader) ListPlans(context.Context) ([]domain.Plan, error) {
	if r.err != nil {
		return nil, r.err
	}
	return append([]domain.Plan(nil), r.plans...), nil
}

func (r *mutablePlanReader) GetPlan(_ context.Context, code string) (domain.Plan, bool, error) {
	if r.err != nil {
		return domain.Plan{}, false, r.err
	}
	for _, p := range r.plans {
		if p.Code == code {
			return p, true, nil
		}
	}
	return domain.Plan{}, false, nil
}

func (r *mutablePlanReader) setPrice(code string, monthly, yearly int) {
	for i := range r.plans {
		if r.plans[i].Code == code {
			r.plans[i].Limits["price_monthly_cents"] = monthly
			r.plans[i].Limits["price_yearly_cents"] = yearly
			return
		}
	}
}

// fixtureBillingRepo embeds the Repo interface and overrides only the methods
// CreateCheckout touches for the manual channel.
type fixtureBillingRepo struct {
	billingapp.Repo
	reader *mutablePlanReader
	order  domain.Order
}

func (r *fixtureBillingRepo) ListPlans(ctx context.Context) ([]domain.Plan, error) {
	return r.reader.ListPlans(ctx)
}
func (r *fixtureBillingRepo) GetPlan(ctx context.Context, code string) (domain.Plan, bool, error) {
	return r.reader.GetPlan(ctx, code)
}
func (r *fixtureBillingRepo) CreateOrder(_ context.Context, o domain.Order) (domain.Order, error) {
	o.ID = "ord_fixture"
	r.order = o
	return o, nil
}
func (r *fixtureBillingRepo) SetOrderChannelRefAndExpiry(context.Context, string, string, time.Time) error {
	return nil
}

func pricingFixturePlans() []domain.Plan {
	return []domain.Plan{
		{Code: "free", Name: "Free", Currency: "USD", SortNo: 1, Limits: map[string]int{
			"workspaces": 1, "tasks_monthly": 50,
		}},
		{Code: "pro", Name: "Pro", Currency: "USD", SortNo: 2, Limits: map[string]int{
			"price_monthly_cents": 9900, "price_yearly_cents": 99900,
			"workspaces": -1, "tasks_monthly": -1, "trial_days": 14,
		}},
		{Code: pricing.CreditPackCode, Name: pricing.CreditPackName, Currency: "USD", SortNo: 3, Limits: map[string]int{
			"price_one_time_cents": pricing.CreditPackPriceCents, "tasks_monthly": pricing.CreditPackAmount,
		}},
	}
}

func exampleModuleRootForPricing(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller failed")
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

type pricingSSRResource struct {
	pool   *renderx.EnginePool
	routes []renderx.RouteSpec
	err    error
}

var (
	pricingSSROnce sync.Once
	pricingSSR     *pricingSSRResource
)

func TestMain(m *testing.M) {
	code := m.Run()
	if pricingSSR != nil && pricingSSR.pool != nil {
		pricingSSR.pool.Close()
	}
	os.Exit(code)
}

func pricingSSREngine(t *testing.T) (*renderx.EnginePool, []renderx.RouteSpec) {
	t.Helper()
	if testing.Short() {
		t.Skip("short: SSR esbuild bundle build")
	}
	exampleDir := exampleModuleRootForPricing(t)
	web := filepath.Join(exampleDir, "web")
	if _, err := os.Stat(filepath.Join(web, "node_modules")); err != nil {
		t.Skip("web/node_modules missing — run npm install at the repo root first")
	}
	// One esbuild bundle + QuickJS pool per test binary: the bundle is a
	// read-only fixture shared by the pricing tests (it is closed in TestMain
	// after every test that uses it has finished).
	pricingSSROnce.Do(func() {
		res := &pricingSSRResource{}
		aliases := renderx.AppendTanstackAliases(
			renderx.DefaultSSRAliases(web, filepath.Join(exampleDir, "..", "packages")), web)
		bundle, err := renderx.BuildSSRBundle(renderx.BuildOptions{
			EntryPoints:   []string{filepath.Join("src", "entry-server.tsx")},
			AbsWorkingDir: web,
			NodePaths:     []string{filepath.Join(web, "node_modules")},
			Alias:         aliases,
		})
		if err != nil {
			res.err = fmt.Errorf("SSR bundle build: %w", err)
			pricingSSR = res
			return
		}
		pool, err := renderx.NewEnginePool(bundle, renderx.PoolOptions{
			Prelude:       renderx.TanstackPrelude(),
			RenderTimeout: 30 * time.Second,
		})
		if err != nil {
			res.err = fmt.Errorf("engine pool: %w", err)
			pricingSSR = res
			return
		}
		routes, err := pool.Routes(context.Background())
		if err != nil {
			pool.Close()
			res.err = fmt.Errorf("route audit: %w", err)
			pricingSSR = res
			return
		}
		res.pool, res.routes = pool, routes
		pricingSSR = res
	})
	require.NoError(t, pricingSSR.err)
	return pricingSSR.pool, pricingSSR.routes
}

func pricingPageID(t *testing.T, routes []renderx.RouteSpec) string {
	t.Helper()
	for _, r := range routes {
		if r.Path == pricing.Path {
			return r.PageID
		}
	}
	t.Fatalf("route table has no %s — is the route still registered in routes-table.tsx?", pricing.Path)
	return ""
}

var scriptTagRe = regexp.MustCompile(`(?s)<script[^>]*>.*?</script>`)

func visibleHTML(html string) string {
	return scriptTagRe.ReplaceAllString(html, "")
}

func renderPricingHTML(t *testing.T, eng *renderx.EnginePool, pageID string, props pricing.PageProps) string {
	t.Helper()
	raw, err := json.Marshal(props)
	require.NoError(t, err)
	ent, err := renderx.RenderOnce(context.Background(), eng, pageID, pricing.Path, raw, "zh-CN",
		renderx.ViteAssets{JS: []string{"/assets/entry-test.js"}}, renderx.HydrateLoad)
	require.NoError(t, err)
	return string(ent.HTML)
}

// TestPricingExpectedConsistencyAcrossHTMLAPIQuoteAndCheckout is the Task 0.2
// expected-consistency regression: from one fixture plan table, the rendered
// pricing HTML, GET /api/billing/plans, the PublicPlanCatalog projection (the
// MCP quote data source) and Checkout must agree on name, price (minor units),
// currency and limits — and must all move together after a price change. It
// asserts the expected equality (never "currently mismatched"), so it stays
// green after the implementation lands.
func TestPricingExpectedConsistencyAcrossHTMLAPIQuoteAndCheckout(t *testing.T) {
	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "true")
	eng, routes := pricingSSREngine(t)
	pageID := pricingPageID(t, routes)
	reader := &mutablePlanReader{plans: pricingFixturePlans()}

	checkAllSurfacesAgree(t, eng, pageID, reader)
	reader.setPrice("pro", 12900, 129900)
	checkAllSurfacesAgree(t, eng, pageID, reader)
}

func TestPricingPageSSRSourceOfTruth(t *testing.T) {
	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "true")
	eng, routes := pricingSSREngine(t)
	pageID := pricingPageID(t, routes)

	t.Run("route projection stays static+hydrated", func(t *testing.T) {
		var found bool
		for _, r := range routes {
			if r.Path != pricing.Path {
				continue
			}
			found = true
			assert.Equal(t, renderx.ModeStatic, r.Render)
			assert.Equal(t, renderx.HydrateLoad, r.Hydrate, "/pricing must keep hydration for GA4")
		}
		require.True(t, found)
	})

	reader := &mutablePlanReader{plans: pricingFixturePlans()}
	props, err := pricing.LoadProps(context.Background(), reader, "USD")
	require.NoError(t, err)
	html := renderPricingHTML(t, eng, pageID, props)

	t.Run("raw HTML contains visible plan facts without JS", func(t *testing.T) {
		visible := visibleHTML(html)
		for _, want := range []string{
			"Free", "Pro", "$99.00", "$999.00", "USD", "tasks_monthly", "workspaces", "50",
			`data-plan-code="pro"`, `data-currency="USD"`, `data-monthly="9900"`, `data-yearly="99900"`,
			`data-limit-key="workspaces"`, `data-limit-value="-1"`,
		} {
			assert.Contains(t, visible, want)
		}
		for _, banned := range []string{"¥99", "¥0", "最多 5 名成员"} {
			assert.NotContains(t, visible, banned)
		}
	})

	t.Run("document keeps props script and hydration entry script", func(t *testing.T) {
		assert.Contains(t, html, `type="application/json" id="__PLOYKIT_PROPS__"`, "props script drives hydration")
		assert.Contains(t, html, `<script type="module" src="/assets/entry-test.js">`, "client entry injected")
	})

	t.Run("HTML, API, catalog projection, quote data source and checkout agree", func(t *testing.T) {
		checkAllSurfacesAgree(t, eng, pageID, reader)
	})

	t.Run("price change propagates to all surfaces", func(t *testing.T) {
		reader.setPrice("pro", 12900, 129900)
		checkAllSurfacesAgree(t, eng, pageID, reader)
		props2, err := pricing.LoadProps(context.Background(), reader, "USD")
		require.NoError(t, err)
		html2 := renderPricingHTML(t, eng, pageID, props2)
		visible2 := visibleHTML(html2)
		assert.Contains(t, visible2, "$129.00")
		assert.NotContains(t, visible2, "$99.00")
	})
}

// checkAllSurfacesAgree asserts the same fixture produces identical numbers
// across HTML, GET /api/billing/plans (ListPlanViews), real accountmcp MCP
// tools over the in-memory MCP transport (billing_plans + get_account) and
// actual Checkout for both subscription and credit-pack purchases.
func checkAllSurfacesAgree(t *testing.T, eng *renderx.EnginePool, pageID string, reader *mutablePlanReader) {
	t.Helper()
	ctx := context.Background()
	repo := &fixtureBillingRepo{reader: reader}
	reg := billingapp.NewChannelRegistry()
	reg.Register(&billingapp.ManualChannel{InfoURL: "https://pay.example/manual"})
	svc := billingapp.NewBillingService(repo, reg, billingapp.Config{Currency: "USD"}, billingapp.BillingHooks{}, nil,
		func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) }, nil).
		WithPlanCatalog(pricing.CatalogOptions())

	views, err := svc.ListPlanViews(ctx)
	require.NoError(t, err)

	// GET /api/billing/plans served through the real billing HTTP mount.
	apiMux := webx.NewMux()
	billinghttp.Mount(apiMux, billinghttp.Deps{Svc: svc, Authz: authz.New(nil, nil)})
	rec := httptest.NewRecorder()
	apiMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/billing/plans", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var httpViews []billingapp.PlanView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &httpViews))
	require.Equal(t, views, httpViews, "GET /api/billing/plans must equal the service projection")

	// Real accountmcp MCP tools over the in-memory MCP transport: the quote
	// source is the same PublicPlanCatalog, not a test-side Catalog stand-in.
	offers := pricing.CatalogOptions().Offers
	mcpDeps := accountmcp.Deps{
		Catalog:    pricing.Service(reader, "USD"),
		Quota:      pricingFixtureQuota{},
		Membership: pricingFixtureMembership{},
		Offers:     offers,
		Currency:   "USD",
		Now:        func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) },
	}
	pat := &webx.Principal{
		UserID: "usr_fixture",
		Source: webx.SourcePAT,
		PATID:  "pat_fixture",
		Scope: &webx.CredentialScope{
			WorkspaceIDs: []string{"ws_fixture"},
			Permissions:  []string{accountmcp.ScopeRead},
		},
	}
	mcpCtx := webx.WithPrincipal(ctx, pat)
	plansOut := decodeAccountMCP[accountmcp.PlansOutput](t,
		accountMCPCall(t, mcpDeps, mcpCtx, accountmcp.ToolBillingPlans, nil))
	require.Equal(t, "USD", plansOut.Currency)

	quoteByCode := map[string]billingapp.PublicPlan{}
	creditsByCode := map[string]int{}
	for _, p := range plansOut.Plans {
		quoteByCode[p.Code] = p
	}
	for _, pack := range plansOut.Offers {
		quoteByCode[pack.Code] = pack.PublicPlan
		creditsByCode[pack.Code] = pack.Credits
		assert.Equal(t, "tasks_monthly", pack.QuotaKey)
		assert.Equal(t, pack.Limits["tasks_monthly"], pack.Credits,
			"MCP credit pack limits and credits must agree")
	}
	require.Len(t, quoteByCode, len(views), "MCP quote must cover every API/catalog plan and offer")

	accountOut := decodeAccountMCP[accountmcp.AccountOutput](t,
		accountMCPCall(t, mcpDeps, mcpCtx, accountmcp.ToolGetAccount, nil))
	require.Len(t, accountOut.CreditPacks, 1, "get_account lists the sellable credit pack")
	accountPack := accountOut.CreditPacks[0]
	assert.Equal(t, pricing.CreditPackCode, accountPack.Code)
	assert.Equal(t, pricing.CreditPackAmount, accountPack.Credits)
	assert.Equal(t, accountPack.Limits["tasks_monthly"], accountPack.Credits)

	props, err := pricing.LoadProps(ctx, reader, "USD")
	require.NoError(t, err)
	html := renderPricingHTML(t, eng, pageID, props)
	visible := visibleHTML(html)

	var proView billingapp.PlanView
	var proCatalog billingapp.PublicPlan
	var packView billingapp.PlanView
	var packCatalog billingapp.PublicPlan
	for _, v := range views {
		cp, ok := quoteByCode[v.Code]
		require.True(t, ok, "MCP quote missing plan %q", v.Code)
		assert.Equal(t, v.Code, cp.Code)
		assert.Equal(t, v.Name, cp.Name)
		assert.Equal(t, v.Currency, cp.Currency)
		assert.Equal(t, v.Monthly, cp.Monthly)
		assert.Equal(t, v.Yearly, cp.Yearly)
		assert.Equal(t, v.OneTime, cp.OneTime)
		assert.Equal(t, v.TrialDays, cp.TrialDays)
		assert.Equal(t, v.Limits, cp.Limits)

		// HTML card attributes carry the same numbers as API/catalog/MCP.
		assert.Contains(t, visible, `data-plan-code="`+v.Code+`"`)
		assert.Contains(t, visible, `data-currency="`+v.Currency+`"`)
		assert.Contains(t, visible, `data-monthly="`+itoa(v.Monthly)+`"`)
		assert.Contains(t, visible, `data-yearly="`+itoa(v.Yearly)+`"`)
		assert.Contains(t, visible, `data-one-time="`+itoa(v.OneTime)+`"`)
		assert.Contains(t, visible, v.Name)
		for key, val := range v.Limits {
			if strings.HasPrefix(key, "price_") {
				continue
			}
			assert.Contains(t, visible, `data-limit-key="`+key+`"`)
			assert.Contains(t, visible, `data-limit-value="`+itoa(val)+`"`)
		}
		switch v.Code {
		case "pro":
			proView, proCatalog = v, cp
		case pricing.CreditPackCode:
			packView, packCatalog = v, cp
			assert.Equal(t, cp.Limits["tasks_monthly"], creditsByCode[v.Code],
				"MCP billing_plans credits must equal the plan row limit")
			assert.Equal(t, cp.Limits["tasks_monthly"], accountPack.Credits,
				"MCP get_account credits must equal the plan row limit")
			assert.Equal(t, accountPack.PublicPlan.Limits, cp.Limits)
		}
	}

	require.Equal(t, "pro", proView.Code)
	// Checkout computes from the same plan row for a subscription interval.
	_, err = svc.CreateCheckout(ctx, &webx.Principal{UserID: "usr_fixture", WorkspaceID: "ws_fixture"},
		"ws_fixture", "pro", domain.IntervalMonthly, billingapp.ChannelManual)
	require.NoError(t, err)
	order := repo.order
	assert.Equal(t, proView.Monthly, order.AmountCents, "checkout amount == API monthly == catalog monthly")
	assert.Equal(t, proCatalog.Monthly, order.AmountCents)
	assert.Equal(t, proView.Currency, order.Currency, "checkout currency == API == catalog == HTML")
	assert.Equal(t, proCatalog.Currency, order.Currency)
	assert.Contains(t, visible, `data-monthly="`+itoa(order.AmountCents)+`"`)
	assert.Contains(t, visible, `data-currency="`+order.Currency+`"`)
	assert.Equal(t, proView.TrialDays, order.TrialDays)

	// Checkout for the one-time credit pack uses the same validated offer
	// mapping and plan row as the catalog/MCP surfaces.
	require.Equal(t, pricing.CreditPackCode, packView.Code)
	_, err = svc.CreateCheckout(ctx, &webx.Principal{UserID: "usr_fixture", WorkspaceID: "ws_fixture"},
		"ws_fixture", pricing.CreditPackCode, domain.IntervalOneTime, billingapp.ChannelManual)
	require.NoError(t, err)
	packOrder := repo.order
	assert.Equal(t, domain.OrderPurposeCreditPack, packOrder.Purpose)
	assert.Equal(t, packView.OneTime, packOrder.AmountCents, "credit pack checkout amount == API one_time == catalog == MCP")
	assert.Equal(t, packCatalog.OneTime, packOrder.AmountCents)
	assert.Equal(t, packView.Currency, packOrder.Currency)
	assert.Equal(t, packCatalog.Currency, packOrder.Currency)
	assert.Equal(t, packCatalog.Limits["tasks_monthly"], accountPack.Credits,
		"credit pack checkout uses the same plan row as MCP credits")
	assert.Contains(t, visible, `data-one-time="`+itoa(packOrder.AmountCents)+`"`)
	assert.Contains(t, visible, `data-plan-code="`+pricing.CreditPackCode+`"`)
}

type pricingFixtureMembership struct{}

func (pricingFixtureMembership) IsMember(context.Context, string, string) (bool, error) {
	return true, nil
}

func (pricingFixtureMembership) RoleOf(context.Context, string, string) (string, bool, error) {
	return "owner", true, nil
}

type pricingFixtureQuota struct{}

func (pricingFixtureQuota) LimitsAndModeFor(context.Context, string) (quota.Limits, string, string, error) {
	return quota.Limits{"tasks_monthly": -1, "workspaces": -1}, "pro", quota.LimitModeHard, nil
}

func (pricingFixtureQuota) Remaining(_ context.Context, _, key string, _ time.Time) (quota.Status, error) {
	return quota.Status{Key: key, Limit: -1}, nil
}

func accountMCPCall(t *testing.T, deps accountmcp.Deps, ctx context.Context, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	s := mcp.NewServer(&mcp.Implementation{Name: "pricing-account-fixture"}, nil)
	accountmcp.RegisterTools(s, deps)
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go func() { _ = s.Run(runCtx, st) }()
	c := mcp.NewClient(&mcp.Implementation{Name: "pricing-test-client"}, nil)
	cs, err := c.Connect(runCtx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(runCtx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err, "tool execution errors come back as isError=true results, not transport errors")
	return res
}

func decodeAccountMCP[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	require.NotEmpty(t, res.Content)
	tc, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok, "want *mcp.TextContent, got %T", res.Content[0])
	require.False(t, res.IsError, "unexpected MCP tool error: %s", tc.Text)
	var out T
	require.NoError(t, json.Unmarshal([]byte(tc.Text), &out))
	return out
}

func itoa(v int) string {
	return strings.TrimSpace(strings.ReplaceAll(jsonNumber(v), "\"", ""))
}

func jsonNumber(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func getPricing(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, pricing.Path, nil))
	return rec
}

func TestPricingRuntimeCacheTTLInvalidationAndFallback(t *testing.T) {
	eng, allRoutes := pricingSSREngine(t)
	reader := &mutablePlanReader{plans: pricingFixturePlans()}

	pricingRoutes := make([]renderx.RouteSpec, 0, 1)
	for _, r := range allRoutes {
		if r.Path == pricing.Path {
			pricingRoutes = append(pricingRoutes, r)
		}
	}
	require.Len(t, pricingRoutes, 1, "route table must declare /pricing")

	reg := renderx.NewRegistry()
	pricing.Register(reg, func(context.Context) (billingapp.PlanReader, error) {
		return reader, nil
	}, "USD", nil)
	require.NoError(t, reg.Reconcile(pricingRoutes))

	cache, err := renderx.NewLayeredCache(renderx.CacheConfig{
		BuildID: "pricing-test-build",
		// Wide TTL window: the test asserts "still cached" right after a
		// request on wall-clock time; 150ms left no headroom on a loaded CI
		// host (a GC pause could expire the entry between steps).
		TTL: 2 * time.Second,
	})
	require.NoError(t, err)
	h := renderx.Handler(renderx.HandlerDeps{
		Cache:    cache,
		Renderer: eng,
		Routes:   pricingRoutes,
		BuildID:  "pricing-test-build",
		Registry: reg,
	})

	// 1. Cold request renders synchronously with DB current price.
	first := getPricing(t, h)
	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, renderx.TierRender, first.Header().Get(renderx.HeaderTier))
	assert.Contains(t, first.Body.String(), "$99.00")
	etag1 := first.Header().Get("ETag")
	require.NotEmpty(t, etag1)

	// 2. Cache hit serves the same document/ETag without a re-render.
	second := getPricing(t, h)
	require.Equal(t, http.StatusOK, second.Code)
	assert.Equal(t, renderx.TierCache, second.Header().Get(renderx.HeaderTier))
	assert.Equal(t, etag1, second.Header().Get("ETag"))

	// 3. Price change is not visible within the TTL window (multi-instance
	// convergence window documented in docs/openapi.yaml).
	reader.setPrice("pro", 12900, 129900)
	withinTTL := getPricing(t, h)
	require.Equal(t, http.StatusOK, withinTTL.Code)
	assert.Contains(t, withinTTL.Body.String(), "$99.00", "TTL convergence window still serves old price")
	assert.Equal(t, etag1, withinTTL.Header().Get("ETag"))

	// 4. TTL expiry renders the new price and changes the ETag.
	time.Sleep(2300 * time.Millisecond)
	afterTTL := getPricing(t, h)
	require.Equal(t, http.StatusOK, afterTTL.Code)
	assert.Equal(t, renderx.TierRender, afterTTL.Header().Get(renderx.HeaderTier))
	assert.Contains(t, afterTTL.Body.String(), "$129.00")
	etag2 := afterTTL.Header().Get("ETag")
	assert.NotEqual(t, etag1, etag2, "ETag must change when rendered props change")

	// 5. Explicit invalidation (the admin-update post-commit callback path)
	// makes the next request see a new price immediately.
	reader.setPrice("pro", 14900, 149900)
	require.NoError(t, renderx.Invalidate(context.Background(), pricing.Path, nil))
	afterInvalidate := getPricing(t, h)
	require.Equal(t, http.StatusOK, afterInvalidate.Code)
	assert.Equal(t, renderx.TierRender, afterInvalidate.Header().Get(renderx.HeaderTier))
	assert.Contains(t, afterInvalidate.Body.String(), "$149.00")
	etag3 := afterInvalidate.Header().Get("ETag")
	assert.NotEqual(t, etag2, etag3)

	// 6. Database unavailable: stale cache still serves the last good page.
	reader.err = errors.New("db down")
	time.Sleep(2300 * time.Millisecond)
	stale := getPricing(t, h)
	require.Equal(t, http.StatusOK, stale.Code)
	assert.Equal(t, renderx.TierStale, stale.Header().Get(renderx.HeaderTier))
	assert.Equal(t, "no-cache", stale.Header().Get("Cache-Control"))
	assert.Contains(t, stale.Body.String(), "$149.00")

	// 7. Database unavailable with no stale copy never renders a silent empty
	// pricing page; the failure is an observable error.
	freshCache, err := renderx.NewLayeredCache(renderx.CacheConfig{BuildID: "pricing-test-build"})
	require.NoError(t, err)
	hNoCache := renderx.Handler(renderx.HandlerDeps{
		Cache:    freshCache,
		Renderer: eng,
		Routes:   pricingRoutes,
		BuildID:  "pricing-test-build",
		Registry: reg,
	})
	failed := getPricing(t, hNoCache)
	assert.GreaterOrEqual(t, failed.Code, 500)
	assert.Equal(t, renderx.TierError, failed.Header().Get(renderx.HeaderTier))
	assert.NotContains(t, failed.Body.String(), "$0.00")
}
