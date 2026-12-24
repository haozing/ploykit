package app

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

type sellabilityChannel struct{ name string }

func (c sellabilityChannel) Name() string { return c.name }
func (c sellabilityChannel) CreateCheckout(_ context.Context, req CheckoutRequest) (domain.CheckoutSession, error) {
	return domain.CheckoutSession{OrderID: req.Order.ID, Channel: c.name}, nil
}
func (c sellabilityChannel) ParseWebhook(context.Context, WebhookRequest) (domain.PaymentEvent, error) {
	return domain.PaymentEvent{}, nil
}

func checkoutSellabilityFixture() (*fakeRepo, *BillingService) {
	repo := newFakeRepo()
	repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{
		"price_monthly_cents": 9900, "price_yearly_cents": 99900,
		"workspaces": -1, "tasks_monthly": -1,
	}}
	repo.plans["monthly_only"] = domain.Plan{Code: "monthly_only", Limits: map[string]int{
		"price_monthly_cents": 1900, "tasks_monthly": 10,
	}}
	repo.plans["pack_450"] = domain.Plan{Code: "pack_450", Limits: map[string]int{
		"price_one_time_cents": 1900, "tasks_monthly": 450,
	}}
	repo.plans["unmapped_pack"] = domain.Plan{Code: "unmapped_pack", Limits: map[string]int{
		"price_one_time_cents": 490, "tasks_monthly": 100,
	}}
	repo.plans["overage"] = domain.Plan{Code: "overage", Limits: map[string]int{
		"price_one_time_cents": 100, "price_monthly_cents": 500,
	}}
	repo.plans["offer_with_monthly"] = domain.Plan{Code: "offer_with_monthly", Limits: map[string]int{
		"price_one_time_cents": 500, "price_monthly_cents": 990, "tasks_monthly": 25,
	}}
	opts := CatalogOptions{Offers: map[string]OfferSpec{
		"pack_450":           {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450},
		"overage":            {Purpose: OfferPurposeMeteredOverage, QuotaKey: "api_calls", Amount: 1},
		"offer_with_monthly": {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 25},
	}}
	reg := NewChannelRegistry()
	reg.Register(sellabilityChannel{name: "cap"})
	svc := NewBillingService(repo, reg, Config{Currency: "USD"}, BillingHooks{}, nil,
		func() time.Time { return testNow }, nil).
		WithPlanCatalog(opts)
	return repo, svc
}

func TestCreateCheckout_EnforcesCatalogSellability(t *testing.T) {
	ctx := context.Background()
	p := &webx.Principal{UserID: "usr_1", WorkspaceID: "ws_1"}

	t.Run("unmapped one_time rejected before order creation", func(t *testing.T) {
		repo, svc := checkoutSellabilityFixture()
		_, err := svc.CreateCheckout(ctx, p, "ws_1", "unmapped_pack", domain.IntervalOneTime, "cap")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 400, we.Status)
		assert.Empty(t, repo.orders)
	})

	t.Run("monthly-only plan yearly rejected before order creation", func(t *testing.T) {
		repo, svc := checkoutSellabilityFixture()
		_, err := svc.CreateCheckout(ctx, p, "ws_1", "monthly_only", domain.IntervalYearly, "cap")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 400, we.Status)
		assert.Empty(t, repo.orders)
	})

	t.Run("monthly-only plan monthly succeeds", func(t *testing.T) {
		repo, svc := checkoutSellabilityFixture()
		_, err := svc.CreateCheckout(ctx, p, "ws_1", "monthly_only", domain.IntervalMonthly, "cap")
		require.NoError(t, err)
		require.Contains(t, repo.orders, "ord_monthly_only")
		assert.Equal(t, domain.OrderPurposeSubscription, repo.orders["ord_monthly_only"].Purpose)
	})

	t.Run("one-time offer cannot be bought as monthly or yearly", func(t *testing.T) {
		for _, iv := range []domain.BillingInterval{domain.IntervalMonthly, domain.IntervalYearly} {
			t.Run(string(iv), func(t *testing.T) {
				repo, svc := checkoutSellabilityFixture()
				_, err := svc.CreateCheckout(ctx, p, "ws_1", "offer_with_monthly", iv, "cap")
				var we *webx.Error
				require.ErrorAs(t, err, &we)
				assert.Equal(t, 400, we.Status)
				assert.Empty(t, repo.orders)
			})
		}
	})

	t.Run("metered_overage never checkout-able", func(t *testing.T) {
		for _, iv := range []domain.BillingInterval{domain.IntervalOneTime, domain.IntervalMonthly} {
			t.Run(string(iv), func(t *testing.T) {
				repo, svc := checkoutSellabilityFixture()
				_, err := svc.CreateCheckout(ctx, p, "ws_1", "overage", iv, "cap")
				var we *webx.Error
				require.ErrorAs(t, err, &we)
				assert.Equal(t, 400, we.Status)
				assert.Empty(t, repo.orders)
			})
		}
	})

	t.Run("mapped credit_pack one_time succeeds with credit_pack purpose", func(t *testing.T) {
		repo, svc := checkoutSellabilityFixture()
		_, err := svc.CreateCheckout(ctx, p, "ws_1", "pack_450", domain.IntervalOneTime, "cap")
		require.NoError(t, err)
		require.Contains(t, repo.orders, "ord_pack_450")
		order := repo.orders["ord_pack_450"]
		assert.Equal(t, domain.OrderPurposeCreditPack, order.Purpose)
		assert.Equal(t, 1900, order.AmountCents)
	})

	t.Run("credit_pack cannot be bought as subscription interval", func(t *testing.T) {
		// Add a monthly price on the credit_pack plan: the offer mapping still
		// marks it one-time-only, so monthly/yearly must stay rejected.
		repo, svc := checkoutSellabilityFixture()
		pack := repo.plans["pack_450"]
		pack.Limits["price_monthly_cents"] = 9900
		repo.plans["pack_450"] = pack
		for _, iv := range []domain.BillingInterval{domain.IntervalMonthly, domain.IntervalYearly} {
			_, err := svc.CreateCheckout(ctx, p, "ws_1", "pack_450", iv, "cap")
			var we *webx.Error
			require.ErrorAs(t, err, &we)
			assert.Equal(t, 400, we.Status)
		}
		assert.Empty(t, repo.orders)
	})
}

func TestCatalogCreditPackSalesDisabled(t *testing.T) {
	ctx := context.Background()
	p := &webx.Principal{UserID: "usr_1", WorkspaceID: "ws_1"}
	repo, _ := checkoutSellabilityFixture()
	disabledRepo, _ := checkoutSellabilityFixture()
	disabled := false
	opts := CatalogOptions{
		Offers: map[string]OfferSpec{
			"pack_450": {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450},
		},
		CreditPackSalesEnabled: &disabled,
	}

	catalog, err := NewCatalogService(&plansRepo{
		fakeRepo: repo,
		plans:    []domain.Plan{repo.plans["pro"], repo.plans["pack_450"]},
	}, "USD", opts).List(ctx)
	require.NoError(t, err)
	byCode := map[string]PublicPlan{}
	for _, plan := range catalog {
		byCode[plan.Code] = plan
	}
	assert.Empty(t, byCode["pack_450"].SellableIntervals, "disabled credit pack is unsellable in the catalog")
	assert.False(t, byCode["pack_450"].IsSubscriptionPlan())
	assert.Equal(t, []string{"monthly", "yearly"}, byCode["pro"].SellableIntervals, "subscription plans unaffected")

	reg := NewChannelRegistry()
	reg.Register(sellabilityChannel{name: "cap"})
	svc := NewBillingService(disabledRepo, reg, Config{Currency: "USD"}, BillingHooks{}, nil,
		func() time.Time { return testNow }, nil).
		WithPlanCatalog(opts)

	_, err = svc.CreateCheckout(ctx, p, "ws_1", "pack_450", domain.IntervalOneTime, "cap")
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	assert.Empty(t, disabledRepo.orders, "disabled credit pack checkout must not create an order")

	_, err = svc.CreateCheckout(ctx, p, "ws_1", "pro", domain.IntervalMonthly, "cap")
	require.NoError(t, err, "subscription checkout unaffected by credit-pack sales switch")
	assert.Equal(t, domain.OrderPurposeSubscription, disabledRepo.orders["ord_pro"].Purpose)

	overageOrder, created, err := svc.CreateOverageOrder(ctx, "ws_1", "2026-11", []OverageItem{
		{Dim: "tokens", Used: 10, Included: 0, UnitCents: 5},
	}, testNow)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, domain.OrderPurposeMeteredOverage, overageOrder.Purpose, "metered overage unaffected")
}

func TestCreditPackSalesDisabled_ExistingOrderPaidAndRefundHooksStillFire(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	order := newCreditPackOrder("ord_pack_existing")
	order.Status = domain.OrderPending
	repo.orders[order.ID] = order

	paidCalls, refundCalls := 0, 0
	svc, reg := webhookSvc(repo, BillingHooks{
		OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error {
			paidCalls++
			return nil
		},
		OnOrderRefundedTx: func(context.Context, pgx.Tx, domain.Order) error {
			refundCalls++
			return nil
		},
	})
	disabled := false
	svc.WithPlanCatalog(CatalogOptions{
		Offers: map[string]OfferSpec{
			"pack_450": {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450},
		},
		CreditPackSalesEnabled: &disabled,
	})

	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_pay_existing", Type: domain.EventCheckoutCompleted,
		OrderID: order.ID, AmountCents: order.AmountCents, Currency: order.Currency,
	}))
	assert.Equal(t, domain.OrderPaid, repo.orders[order.ID].Status)
	assert.Equal(t, 1, paidCalls, "existing credit_pack payment still fulfills with sales disabled")

	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_refund_existing", Type: domain.EventRefundCreated,
		OrderID: order.ID,
	}))
	assert.Equal(t, domain.OrderRefunded, repo.orders[order.ID].Status)
	assert.Equal(t, 1, refundCalls, "existing credit_pack refund hook stays registered with sales disabled")
}
