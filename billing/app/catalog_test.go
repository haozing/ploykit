package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
)

type catalogRepo struct {
	plans []domain.Plan
	err   error
}

func (r *catalogRepo) ListPlans(context.Context) ([]domain.Plan, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.plans, nil
}

func (r *catalogRepo) GetPlan(_ context.Context, code string) (domain.Plan, bool, error) {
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

func TestCatalogDerivesPricesCurrencyAndLimits(t *testing.T) {
	repo := &catalogRepo{plans: []domain.Plan{
		{Code: "free", Name: "Free", Currency: "USD", SortNo: 1, Limits: map[string]int{"workspaces": 1, "tasks_monthly": 50}},
		{Code: "pro", Name: "Pro", Currency: "USD", SortNo: 2, Limits: map[string]int{
			"price_monthly_cents": 9900, "price_yearly_cents": 99900, "workspaces": -1, "tasks_monthly": -1, "trial_days": 14,
		}},
		{Code: "legacy", Name: "Legacy", Currency: "", SortNo: 3, Limits: map[string]int{"workspaces": 2}},
	}}
	catalog := NewCatalogService(repo, "EUR", CatalogOptions{})

	plans, err := catalog.List(context.Background())
	require.NoError(t, err)
	require.Len(t, plans, 3)

	free := plans[0]
	assert.Equal(t, -1, free.Monthly, "missing price key → -1 (not sold)")
	assert.Equal(t, -1, free.Yearly)
	assert.Equal(t, -1, free.OneTime)
	assert.Empty(t, free.SellableIntervals, "zero/missing subscription price is unsellable")
	assert.True(t, free.IsSubscriptionPlan(), "free tier stays a subscription candidate")

	pro := plans[1]
	assert.Equal(t, "USD", pro.Currency, "plan currency wins")
	assert.Equal(t, 9900, pro.Monthly)
	assert.Equal(t, 99900, pro.Yearly)
	assert.Equal(t, -1, pro.OneTime)
	assert.Equal(t, 14, pro.TrialDays)
	assert.Equal(t, map[string]int{"price_monthly_cents": 9900, "price_yearly_cents": 99900, "workspaces": -1, "tasks_monthly": -1, "trial_days": 14}, pro.Limits)
	assert.Equal(t, []string{"monthly", "yearly"}, pro.SellableIntervals)
	assert.True(t, pro.IsSubscriptionPlan())

	legacy := plans[2]
	assert.Equal(t, "EUR", legacy.Currency, "empty plan currency falls back to catalog default (same as checkout)")

	got, ok, err := catalog.Get(context.Background(), "pro")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, pro, got)

	_, ok, err = catalog.Get(context.Background(), "missing")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestCatalogZeroPriceIsUnsellable(t *testing.T) {
	repo := &catalogRepo{plans: []domain.Plan{{
		Code: "free_priced", Name: "Free", Currency: "USD",
		Limits: map[string]int{"price_monthly_cents": 0, "price_yearly_cents": 0},
	}}}
	plans, err := NewCatalogService(repo, "USD", CatalogOptions{}).List(context.Background())
	require.NoError(t, err)
	require.Len(t, plans, 1)
	assert.Equal(t, 0, plans[0].Monthly, "explicit zero price is preserved")
	assert.Equal(t, 0, plans[0].Yearly)
	assert.Empty(t, plans[0].SellableIntervals, "zero-priced checkout is never sellable")
}

func TestCatalogProductCopyValidation(t *testing.T) {
	plans := []domain.Plan{{
		Code: "pro", Name: "Pro", Currency: "USD",
		Limits: map[string]int{"price_monthly_cents": 9900, "workspaces": -1},
	}}
	valid := CatalogOptions{Copy: map[string]PlanCopy{
		"pro": {
			Features: []PlanFeature{
				{Text: "Unlimited workspaces", LimitKey: "workspaces"},
				{Text: "Priority support"},
			},
			RefundNote: "Cancel anytime.",
		},
	}}
	catalog := NewCatalogService(&catalogRepo{plans: plans}, "USD", valid)
	got, err := catalog.List(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []string{"Unlimited workspaces", "Priority support"}, got[0].Features)
	assert.Equal(t, "Cancel anytime.", got[0].RefundNote)

	t.Run("unknown plan code in copy fails", func(t *testing.T) {
		opts := CatalogOptions{Copy: map[string]PlanCopy{"ghost": {Features: []PlanFeature{{Text: "x"}}}}}
		_, err := NewCatalogService(&catalogRepo{plans: plans}, "USD", opts).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown plan code")
	})

	t.Run("feature referencing missing limit key fails", func(t *testing.T) {
		opts := CatalogOptions{Copy: map[string]PlanCopy{
			"pro": {Features: []PlanFeature{{Text: "Unlimited seats", LimitKey: "seats"}}},
		}}
		_, err := NewCatalogService(&catalogRepo{plans: plans}, "USD", opts).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing limit key")
	})

	t.Run("empty feature text fails", func(t *testing.T) {
		opts := CatalogOptions{Copy: map[string]PlanCopy{
			"pro": {Features: []PlanFeature{{Text: "  "}}},
		}}
		_, err := NewCatalogService(&catalogRepo{plans: plans}, "USD", opts).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty feature")
	})
}

func TestCatalogOfferSellability(t *testing.T) {
	plans := []domain.Plan{
		{Code: "pro", Name: "Pro", Currency: "USD", Limits: map[string]int{"price_monthly_cents": 9900}},
		{Code: "pack_100", Name: "Pack 100", Currency: "USD", Limits: map[string]int{
			"price_one_time_cents": 990, "tasks_monthly": 100,
		}},
		{Code: "pack_unmapped", Name: "Unmapped", Currency: "USD", Limits: map[string]int{
			"price_one_time_cents": 490,
		}},
		{Code: "overage", Name: "Overage", Currency: "USD", Limits: map[string]int{
			"price_one_time_cents": 100,
		}},
	}
	opts := CatalogOptions{Offers: map[string]OfferSpec{
		"pack_100": {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 100},
		"overage":  {Purpose: OfferPurposeMeteredOverage, QuotaKey: "api_calls", Amount: 1},
	}}
	cat := NewCatalogService(&catalogRepo{plans: plans}, "USD", opts)
	got, err := cat.List(context.Background())
	require.NoError(t, err)
	byCode := map[string]PublicPlan{}
	for _, p := range got {
		byCode[p.Code] = p
	}

	assert.Equal(t, []string{"monthly"}, byCode["pro"].SellableIntervals)
	assert.Equal(t, []string{"one_time"}, byCode["pack_100"].SellableIntervals)
	assert.False(t, byCode["pack_100"].IsSubscriptionPlan(), "one_time offer is not a subscription plan")
	assert.Empty(t, byCode["pack_unmapped"].SellableIntervals, "one_time price without offer mapping is not sellable")
	assert.Empty(t, byCode["overage"].SellableIntervals, "metered_overage is never exposed as purchasable")

	t.Run("invalid offer mapping fails", func(t *testing.T) {
		bad := CatalogOptions{Offers: map[string]OfferSpec{
			"pack_100": {Purpose: "bogus", QuotaKey: "tasks_monthly", Amount: 100},
		}}
		_, err := NewCatalogService(&catalogRepo{plans: plans}, "USD", bad).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid purpose")
	})

	t.Run("unknown offer plan code fails", func(t *testing.T) {
		bad := CatalogOptions{Offers: map[string]OfferSpec{
			"ghost": {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 10},
		}}
		_, err := NewCatalogService(&catalogRepo{plans: plans}, "USD", bad).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown plan code")
	})
}

func TestCatalogValidationAndErrors(t *testing.T) {
	t.Run("negative price below -1 rejected", func(t *testing.T) {
		repo := &catalogRepo{plans: []domain.Plan{{
			Code: "bad", Limits: map[string]int{"price_monthly_cents": -2},
		}}}
		_, err := NewCatalogService(repo, "USD", CatalogOptions{}).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "minor-unit integer")
	})

	t.Run("repo error propagates", func(t *testing.T) {
		boom := errors.New("db down")
		_, err := NewCatalogService(&catalogRepo{err: boom}, "USD", CatalogOptions{}).List(context.Background())
		require.ErrorIs(t, err, boom)
	})

	t.Run("nil repo fails loudly", func(t *testing.T) {
		_, err := NewCatalogService(nil, "USD", CatalogOptions{}).List(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not configured")
	})
}

func TestCatalogCreditPackOfferConsistency(t *testing.T) {
	ctx := context.Background()
	offer := OfferSpec{Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450}
	plan := func(tasks int) domain.Plan {
		return domain.Plan{
			Code: "pack_450", Name: "Pack", Currency: "USD",
			Limits: map[string]int{"price_one_time_cents": 1900, "tasks_monthly": tasks},
		}
	}

	t.Run("matching plan limit passes all surfaces", func(t *testing.T) {
		cat := NewCatalogService(&catalogRepo{plans: []domain.Plan{plan(450)}}, "USD",
			CatalogOptions{Offers: map[string]OfferSpec{"pack_450": offer}})
		require.NoError(t, cat.Validate(ctx))
		pub, ok, err := cat.Get(ctx, "pack_450")
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, 450, pub.Limits["tasks_monthly"])
		assert.Equal(t, []string{"one_time"}, pub.SellableIntervals)
		require.NoError(t, ValidateCreditPackOffer(plan(450), offer))
	})

	t.Run("amount mismatch rejected by list, get, validate and helper", func(t *testing.T) {
		cat := NewCatalogService(&catalogRepo{plans: []domain.Plan{plan(900)}}, "USD",
			CatalogOptions{Offers: map[string]OfferSpec{"pack_450": offer}})
		_, err := cat.List(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not match plan limit tasks_monthly=900")
		err = cat.Validate(ctx)
		require.Error(t, err)
		_, _, err = cat.Get(ctx, "pack_450")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not match plan limit")
		require.Error(t, ValidateCreditPackOffer(plan(900), offer))
	})

	t.Run("missing quota key in plan rejected", func(t *testing.T) {
		p := domain.Plan{Code: "pack_450", Name: "Pack", Currency: "USD",
			Limits: map[string]int{"price_one_time_cents": 1900}}
		cat := NewCatalogService(&catalogRepo{plans: []domain.Plan{p}}, "USD",
			CatalogOptions{Offers: map[string]OfferSpec{"pack_450": offer}})
		_, err := cat.List(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing plan limit")
	})
}

func TestBillingServiceCatalogIntegration(t *testing.T) {
	plan := domain.Plan{Code: "pro", Name: "Pro", Currency: "USD", SortNo: 2, Limits: map[string]int{
		"price_monthly_cents": 9900, "price_yearly_cents": 99900, "workspaces": -1, "tasks_monthly": -1,
	}}
	base := newFakeRepo()
	base.plans["pro"] = plan
	repo := &plansRepo{fakeRepo: base, plans: []domain.Plan{plan}}
	svc := NewBillingService(repo, NewChannelRegistry(), Config{Currency: "USD"}, BillingHooks{}, nil,
		func() time.Time { return testNow }, nil).
		WithPlanCatalog(CatalogOptions{Copy: map[string]PlanCopy{
			"pro": {Features: []PlanFeature{{Text: "Unlimited tasks", LimitKey: "tasks_monthly"}}, RefundNote: "30-day policy"},
		}})

	views, err := svc.ListPlanViews(context.Background())
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, []string{"Unlimited tasks"}, views[0].Features)
	assert.Equal(t, "30-day policy", views[0].RefundNote)
	assert.Equal(t, 9900, views[0].Monthly)
	assert.Equal(t, []string{"monthly", "yearly"}, views[0].SellableIntervals)

	public, err := svc.ListPublicPlans(context.Background())
	require.NoError(t, err)
	require.Len(t, public, 1)
	assert.Equal(t, views[0].Features, public[0].Features)
	got, ok, err := svc.GetPublicPlan(context.Background(), "pro")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, public[0], got)
	require.NoError(t, svc.ValidatePlanCatalog(context.Background()))

	t.Run("invalid copy fails validation", func(t *testing.T) {
		bad := NewBillingService(repo, NewChannelRegistry(), Config{Currency: "USD"}, BillingHooks{}, nil,
			func() time.Time { return testNow }, nil).
			WithPlanCatalog(CatalogOptions{Copy: map[string]PlanCopy{
				"ghost": {Features: []PlanFeature{{Text: "x"}}},
			}})
		err := bad.ValidatePlanCatalog(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown plan code")
		_, err = bad.ListPlanViews(context.Background())
		require.Error(t, err)
	})
}
