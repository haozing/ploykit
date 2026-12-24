package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

type fakePlanRenderControl struct {
	invalidated   []string
	invalidateErr error
	indexCalls    int
	indexDeps     renderx.IndexNowDeps
	indexURLs     []string
	indexErr      error
}

func (f *fakePlanRenderControl) RegisterPaths(string, renderx.PathsFn)   {}
func (f *fakePlanRenderControl) RegisterLoader(string, renderx.LoaderFn) {}
func (f *fakePlanRenderControl) RegisterDep(string, string)              {}
func (f *fakePlanRenderControl) Invalidate(_ context.Context, pattern string, _ renderx.Params) error {
	f.invalidated = append(f.invalidated, pattern)
	return f.invalidateErr
}
func (f *fakePlanRenderControl) IndexNow(_ context.Context, deps renderx.IndexNowDeps, urls []string) error {
	f.indexCalls++
	f.indexDeps = deps
	f.indexURLs = append([]string(nil), urls...)
	return f.indexErr
}

func discardPlanTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestPlanUpdateEffectsInvalidatesPricingAndPushesIndexNow(t *testing.T) {
	rc := &fakePlanRenderControl{}
	effects := planUpdateEffects{
		render:    rc,
		baseURL:   "https://example.com/",
		indexKey:  "test-index-key-1234",
		idxClient: &http.Client{},
		log:       discardPlanTestLogger(),
	}
	require.NoError(t, effects.planUpdated(context.Background(), "pro", domain.Plan{}, domain.Plan{}))

	assert.Equal(t, []string{"/pricing"}, rc.invalidated)
	require.Equal(t, 1, rc.indexCalls)
	assert.Equal(t, "test-index-key-1234", rc.indexDeps.Key)
	assert.Equal(t, "example.com", rc.indexDeps.Host)
	assert.Equal(t, []string{"https://example.com/pricing"}, rc.indexURLs)
}

func TestPlanUpdateEffectsSkipsIndexNowWithoutEgressClient(t *testing.T) {
	rc := &fakePlanRenderControl{}
	effects := planUpdateEffects{
		render:   rc,
		baseURL:  "https://example.com",
		indexKey: "test-index-key-1234",
		log:      discardPlanTestLogger(),
	}
	require.NoError(t, effects.planUpdated(context.Background(), "pro", domain.Plan{}, domain.Plan{}))
	assert.Equal(t, []string{"/pricing"}, rc.invalidated)
	assert.Zero(t, rc.indexCalls, "nil egress client must not fall back to the package default client")
}

func TestPlanUpdateEffectsBestEffortSwallowsFailures(t *testing.T) {
	rc := &fakePlanRenderControl{
		invalidateErr: errors.New("renderx service not registered"),
		indexErr:      errors.New("indexnow rejected"),
	}
	effects := planUpdateEffects{
		render:    rc,
		baseURL:   "https://example.com",
		indexKey:  "test-index-key-1234",
		idxClient: &http.Client{},
		log:       discardPlanTestLogger(),
	}
	require.NoError(t, effects.planUpdated(context.Background(), "pro", domain.Plan{}, domain.Plan{}),
		"invalidation/IndexNow failures are observational and never fail the admin update")
	assert.Equal(t, []string{"/pricing"}, rc.invalidated, "IndexNow runs even when invalidation fails")
	assert.Equal(t, 1, rc.indexCalls)
}

func TestPlanUpdateEffectsDegradesSilentlyWithoutIndexNowConfig(t *testing.T) {
	cases := []struct {
		name     string
		baseURL  string
		indexKey string
	}{
		{"no INDEXNOW_KEY", "https://example.com", ""},
		{"no PUBLIC_BASE_URL", "", "test-index-key-1234"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rc := &fakePlanRenderControl{}
			effects := planUpdateEffects{
				render:   rc,
				baseURL:  tc.baseURL,
				indexKey: tc.indexKey,
				log:      discardPlanTestLogger(),
			}
			require.NoError(t, effects.planUpdated(context.Background(), "pro", domain.Plan{}, domain.Plan{}))
			assert.Equal(t, []string{"/pricing"}, rc.invalidated)
			assert.Zero(t, rc.indexCalls)
		})
	}
}

func TestPlanUpdateEffectsTimeoutContextIsIndependent(t *testing.T) {
	rc := &fakePlanRenderControl{}
	effects := planUpdateEffects{
		render:    rc,
		baseURL:   "https://example.com",
		indexKey:  "test-index-key-1234",
		idxClient: &http.Client{},
		log:       discardPlanTestLogger(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, effects.planUpdated(ctx, "pro", domain.Plan{}, domain.Plan{}),
		"cancelled admin request must not abort post-commit invalidation/IndexNow")
	assert.Equal(t, []string{"/pricing"}, rc.invalidated)
	assert.Equal(t, 1, rc.indexCalls)
}

func TestBillingCatalogOptionsApplyCreditPackSalesFlag(t *testing.T) {
	disabled := false
	offer := billingapp.OfferSpec{
		Purpose: billingapp.OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450,
	}
	s := &fullState{opts: FullOptions{Billing: BillingOptions{
		PlanCatalog:            billingapp.CatalogOptions{Offers: map[string]billingapp.OfferSpec{"pack_450": offer}},
		CreditPackSalesEnabled: &disabled,
	}}}
	got := s.billingCatalogOptions()
	require.NotNil(t, got.CreditPackSalesEnabled)
	assert.False(t, *got.CreditPackSalesEnabled, "explicit BillingOptions switch wins")
	assert.Equal(t, offer, got.Offers["pack_450"])

	// nil BillingOptions switch keeps whatever gate PlanCatalog declared.
	s2 := &fullState{opts: FullOptions{Billing: BillingOptions{
		PlanCatalog: billingapp.CatalogOptions{CreditPackSalesEnabled: &disabled},
	}}}
	got2 := s2.billingCatalogOptions()
	require.NotNil(t, got2.CreditPackSalesEnabled)
	assert.False(t, *got2.CreditPackSalesEnabled)

	// Default (both unset) stays enabled.
	got3 := (&fullState{}).billingCatalogOptions()
	assert.Nil(t, got3.CreditPackSalesEnabled, "nil means enabled")
}

func featureBillingScratchPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	scratch := "app_feature_billing_" + uuid.NewString()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+scratch)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	pool, err := pgxpool.New(ctx, u.String())
	require.NoError(t, err)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))
	t.Cleanup(func() {
		pool.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.Exec(dropCtx, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", scratch))
		admin.Close()
	})
	return pool
}

type featureBillingChannel struct {
	events map[string]domain.PaymentEvent
}

func (c *featureBillingChannel) Name() string { return "stripe" }
func (c *featureBillingChannel) CreateCheckout(_ context.Context, req billingapp.CheckoutRequest) (domain.CheckoutSession, error) {
	return domain.CheckoutSession{
		OrderID: req.Order.ID, Channel: "stripe",
		SessionRef: "cs_" + req.Order.ID, ExpiresAt: time.Now().UTC().Add(time.Hour),
	}, nil
}
func (c *featureBillingChannel) ParseWebhook(_ context.Context, req billingapp.WebhookRequest) (domain.PaymentEvent, error) {
	return c.events[string(req.Body)], nil
}

func TestCreditPackOfferConsistencyCatalogCheckoutAndWalletGrantDB(t *testing.T) {
	pool := featureBillingScratchPool(t)
	ctx := context.Background()
	repo := billingpg.New(pool)

	uid, ws := uuid.NewString(), uuid.NewString()
	_, err := pool.Exec(ctx, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, uid, uid[:8]+"@consistency.test")
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO workspace (id, slug, name, plan_code, created_by) VALUES ($1, $2, 'consistency', 'pro', $3)`,
		ws, "cp-"+ws[:12], uid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ('pack_450', '450 任务积分包', '{"price_one_time_cents":1900,"tasks_monthly":450}'::jsonb, 3, 'USD')
		ON CONFLICT (code) DO NOTHING`)
	require.NoError(t, err)

	log := discardPlanTestLogger()
	offer := billingapp.OfferSpec{
		Purpose: billingapp.OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450,
	}
	st := &fullState{
		a:   &App{log: log},
		now: func() time.Time { return time.Now().UTC() },
		opts: FullOptions{Billing: BillingOptions{
			Currency:    "USD",
			PlanCatalog: billingapp.CatalogOptions{Offers: map[string]billingapp.OfferSpec{"pack_450": offer}},
		}},
		quotaSvc: quota.NewService(pool),
	}

	events := map[string]domain.PaymentEvent{}
	ch := &featureBillingChannel{events: events}
	reg := billingapp.NewChannelRegistry()
	reg.Register(ch)
	svc := billingapp.NewBillingService(repo, reg, billingapp.Config{Currency: "USD"},
		st.billingHooks(), nil, st.now, log).
		WithPlanCatalog(st.billingCatalogOptions())

	// Surface 1: ListPublicPlans (MCP / public catalog projection).
	publicPlans, err := svc.ListPublicPlans(ctx)
	require.NoError(t, err)
	var pack billingapp.PublicPlan
	found := false
	for _, p := range publicPlans {
		if p.Code == "pack_450" {
			pack, found = p, true
		}
	}
	require.True(t, found)
	assert.Equal(t, 450, pack.Limits["tasks_monthly"])
	assert.Equal(t, 1900, pack.OneTime)
	assert.Equal(t, []string{"one_time"}, pack.SellableIntervals)

	// Surface 2: GetPublicPlan.
	gotPack, ok, err := svc.GetPublicPlan(ctx, "pack_450")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, pack, gotPack)

	// Surface 3: GET /api/billing/plans projection (ListPlanViews).
	views, err := svc.ListPlanViews(ctx)
	require.NoError(t, err)
	var packView billingapp.PlanView
	for _, v := range views {
		if v.Code == "pack_450" {
			packView = v
		}
	}
	require.Equal(t, "pack_450", packView.Code)
	assert.Equal(t, pack.Limits, packView.Limits)
	assert.Equal(t, pack.OneTime, packView.OneTime)
	assert.Equal(t, pack.SellableIntervals, packView.SellableIntervals)

	// Surface 4: Checkout produces a credit_pack order for the same price.
	p := &webx.Principal{UserID: uid, WorkspaceID: ws}
	sess, err := svc.CreateCheckout(ctx, p, ws, "pack_450", domain.IntervalOneTime, "stripe")
	require.NoError(t, err)
	order, ok, err := repo.GetOrder(ctx, sess.OrderID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPurposeCreditPack, order.Purpose)
	assert.Equal(t, packView.OneTime, order.AmountCents)

	// Actual wallet grant uses the validated plan limit amount.
	events["pay"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_consistency_pay",
		Type: domain.EventCheckoutCompleted, OrderID: order.ID,
		AmountCents: 1900, Currency: "USD",
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("pay")}))
	paidOrder, ok, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPaid, paidOrder.Status)
	bal, err := st.quotaSvc.CreditBalance(ctx, ws, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.Equal(t, int64(450), bal.Available, "wallet grant agrees with catalog limits and offer mapping")

	// Admin edit that breaks offer mapping consistency is rejected before write.
	admin := billingapp.NewBillingAdminService(svc, repo, st.now, log)
	_, err = admin.AdminUpdatePlan(ctx, p, "pack_450", billingapp.PlanUpdateInput{
		Name: "900 任务积分包", Currency: "USD", SortNo: 3,
		Limits: map[string]int{"price_one_time_cents": 1900, "tasks_monthly": 900},
	})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	storedPlan, ok, err := repo.GetPlan(ctx, "pack_450")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 450, storedPlan.Limits["tasks_monthly"], "rejected admin edit must not partially write")

	// Sales switch off: catalog marks the pack unsellable and new pack
	// Checkout is rejected, while the existing paid order still refunds
	// through the registered OnOrderRefundedTx hook.
	disabled := false
	st.opts.Billing.CreditPackSalesEnabled = &disabled
	svc.WithPlanCatalog(st.billingCatalogOptions())

	disabledPlans, err := svc.ListPublicPlans(ctx)
	require.NoError(t, err)
	for _, dp := range disabledPlans {
		if dp.Code == "pack_450" {
			assert.Empty(t, dp.SellableIntervals, "disabled credit pack is unsellable in catalog")
			assert.Equal(t, 450, dp.Limits["tasks_monthly"])
		}
	}
	_, err = svc.CreateCheckout(ctx, p, ws, "pack_450", domain.IntervalOneTime, "stripe")
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status, "disabled credit pack checkout rejected before order creation")
	var orderCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "order" WHERE plan_code='pack_450'`).Scan(&orderCount))
	assert.Equal(t, 1, orderCount, "disabled checkout must not create a new order")

	events["refund"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_consistency_refund",
		Type: domain.EventRefundCreated, OrderID: order.ID,
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("refund")}))
	refundedOrder, ok, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderRefunded, refundedOrder.Status, "existing paid order refunds with sales disabled")
	bal, err = st.quotaSvc.CreditBalance(ctx, ws, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.Zero(t, bal.Available, "refund revokes unspent credits with sales disabled")

	// Direct DB drift (bypassing admin validation) is also rejected at grant
	// time: the order rolls back to pending and the wallet is not topped up.
	_, err = pool.Exec(ctx, `UPDATE plan SET limits = limits || '{"tasks_monthly":900}'::jsonb WHERE code='pack_450'`)
	require.NoError(t, err)
	driftOrder, err := repo.CreateOrder(ctx, domain.Order{
		WorkspaceID: ws, UserID: uid, PlanCode: "pack_450",
		Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
		AmountCents: 1900, Currency: "USD", Channel: "stripe", Status: domain.OrderPending,
	})
	require.NoError(t, err)
	events["pay_drift"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_consistency_drift",
		Type: domain.EventCheckoutCompleted, OrderID: driftOrder.ID,
		AmountCents: 1900, Currency: "USD",
	}
	require.Error(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("pay_drift")}))
	driftAfter, ok, err := repo.GetOrder(ctx, driftOrder.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPending, driftAfter.Status, "inconsistent offer mapping must not mark order paid")
	bal, err = st.quotaSvc.CreditBalance(ctx, ws, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.Zero(t, bal.Available, "no unvalidated grant on drift")
}
