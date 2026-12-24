package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/renderx"
)

type testRegistrar struct {
	pattern string
	loader  renderx.LoaderFn
}

func (r *testRegistrar) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	r.pattern = pattern
	r.loader = fn
}

func newTestRegistrar() *testRegistrar { return &testRegistrar{} }

type fixtureReader struct {
	plans []domain.Plan
	err   error
}

func (r *fixtureReader) ListPlans(context.Context) ([]domain.Plan, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.plans, nil
}

func (r *fixtureReader) GetPlan(_ context.Context, code string) (domain.Plan, bool, error) {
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

func fixturePlans() []domain.Plan {
	return []domain.Plan{
		{Code: "free", Name: "Free", Currency: "USD", SortNo: 1, Limits: map[string]int{
			"workspaces": 1, "tasks_monthly": 50,
		}},
		{Code: "pro", Name: "Pro", Currency: "USD", SortNo: 2, Limits: map[string]int{
			"price_monthly_cents": 9900, "price_yearly_cents": 99900,
			"workspaces": -1, "tasks_monthly": -1, "trial_days": 14,
		}},
		{Code: CreditPackCode, Name: CreditPackName, Currency: "USD", SortNo: 3, Limits: map[string]int{
			"price_one_time_cents": CreditPackPriceCents, "tasks_monthly": CreditPackAmount,
		}},
	}
}

func TestLoadPropsDerivesDisplayFromPlanTable(t *testing.T) {
	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "true")
	props, err := LoadProps(context.Background(), &fixtureReader{plans: fixturePlans()}, "USD")
	require.NoError(t, err)
	require.Len(t, props.Plans, 2)
	require.Len(t, props.Offers, 1, "the seeded one-time credit pack is a separate offer card, not a subscription plan")

	pack := props.Offers[0]
	assert.Equal(t, CreditPackCode, pack.Code)
	assert.Equal(t, "$19.00", pack.OneTimeDisplay)
	assert.Equal(t, []string{"one_time"}, pack.SellableIntervals)
	assert.Equal(t, []string{"450 次任务额度，跨月有效", "一次性购买，不改变当前套餐"}, pack.Features)

	free := props.Plans[0]
	assert.Equal(t, "Free", free.Name)
	assert.Equal(t, "USD", free.Currency)
	assert.Equal(t, "", free.MonthlyDisplay, "missing price interval has no display")
	assert.Equal(t, []string{"1 个工作区", "每月 50 个任务", "社区支持"}, free.Features)
	assert.Equal(t, []Limit{
		{Key: "tasks_monthly", Value: 50, Display: "50"},
		{Key: "workspaces", Value: 1, Display: "1"},
	}, free.Limits)

	pro := props.Plans[1]
	assert.Equal(t, "$99.00", pro.MonthlyDisplay)
	assert.Equal(t, "$999.00", pro.YearlyDisplay)
	assert.Equal(t, "", pro.OneTimeDisplay)
	assert.Equal(t, []string{"monthly", "yearly"}, pro.SellableIntervals)
	assert.Equal(t, 14, pro.TrialDays)
	assert.Equal(t, []Limit{
		{Key: "tasks_monthly", Value: -1, Display: "不限"},
		{Key: "trial_days", Value: 14, Display: "14"},
		{Key: "workspaces", Value: -1, Display: "不限"},
	}, pro.Limits)
	assert.Contains(t, pro.RefundNote, "取消")
}

func TestLoaderReturnsErrorOnCatalogFailure(t *testing.T) {
	boom := errors.New("db down")
	loader := Loader(&fixtureReader{err: boom}, "USD", nil)
	_, err := loader(context.Background(), nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, boom, "loader must surface the failure, never return empty props")
}

func TestRegisterUsesLazyProviderAndPropagatesProviderErrors(t *testing.T) {
	reg := newTestRegistrar()
	providerErr := errors.New("connect refused")
	Register(reg, func(context.Context) (billingapp.PlanReader, error) {
		return nil, providerErr
	}, "USD", nil)
	require.NotNil(t, reg.loader)
	assert.Equal(t, Path, reg.pattern)
	_, err := reg.loader(context.Background(), nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, providerErr)

	reg2 := newTestRegistrar()
	readPlans := &fixtureReader{plans: fixturePlans()}
	Register(reg2, func(context.Context) (billingapp.PlanReader, error) {
		return readPlans, nil
	}, "USD", nil)
	props, err := reg2.loader(context.Background(), nil)
	require.NoError(t, err)
	got, ok := props.(PageProps)
	require.True(t, ok)
	require.Len(t, got.Plans, 2)
}

func TestValidateFailsOnUnknownCopyOrMissingLimitKey(t *testing.T) {
	plans := fixturePlans()
	// Copy is valid against the fixture plan table.
	require.NoError(t, Validate(context.Background(), &fixtureReader{plans: plans}, "USD"))

	// A plan missing tasks_monthly makes the product copy invalid.
	broken := []domain.Plan{
		{Code: "free", Name: "Free", Currency: "USD", Limits: map[string]int{"workspaces": 1}},
		{Code: "pro", Name: "Pro", Currency: "USD", Limits: map[string]int{
			"price_monthly_cents": 9900, "workspaces": -1, "tasks_monthly": -1,
		}},
		{Code: CreditPackCode, Name: CreditPackName, Currency: "USD", Limits: map[string]int{
			"price_one_time_cents": CreditPackPriceCents, "tasks_monthly": CreditPackAmount,
		}},
	}
	err := Validate(context.Background(), &fixtureReader{plans: broken}, "USD")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing limit key")
}

func TestRequiredTextsDerivesVisiblePricingFactsFromProps(t *testing.T) {
	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "true")
	props, err := LoadProps(context.Background(), &fixtureReader{plans: fixturePlans()}, "USD")
	require.NoError(t, err)
	raw, err := json.Marshal(props)
	require.NoError(t, err)

	texts := RequiredTexts(raw)
	assert.Contains(t, texts, "Free")
	assert.Contains(t, texts, "Pro")
	assert.Contains(t, texts, "USD")
	assert.Contains(t, texts, "$99.00")
	assert.Contains(t, texts, "$999.00")
	assert.Contains(t, texts, "每月 50 个任务")
	assert.Contains(t, texts, "450 任务积分包")
	assert.Contains(t, texts, "$19.00")
	// Visible limit key/value text is part of the audit facts: the page renders
	// both the raw key and its display value, so dropping limits must fail.
	assert.Contains(t, texts, "tasks_monthly")
	assert.Contains(t, texts, "workspaces")
	assert.Contains(t, texts, "50")
	assert.Contains(t, texts, "不限")
	assert.Contains(t, texts, "14")
	assert.Contains(t, texts, "450")
	assert.Nil(t, RequiredTexts(nil))
	assert.Nil(t, RequiredTexts(json.RawMessage(`not-json`)))
}

func TestCreditPackSalesFlagEnvAndCatalogDisplay(t *testing.T) {
	ctx := context.Background()
	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "")
	assert.True(t, CreditPackSalesEnabled(), "default is enabled")
	assert.True(t, *CatalogOptions().CreditPackSalesEnabled)
	for _, v := range []string{"false", "0", "no", "OFF"} {
		t.Setenv("BILLING_CREDIT_PACK_ENABLED", v)
		assert.False(t, CreditPackSalesEnabled(), "value %q disables sales", v)
		assert.False(t, *CatalogOptions().CreditPackSalesEnabled)
	}
	for _, v := range []string{"true", "1", "yes", "on"} {
		t.Setenv("BILLING_CREDIT_PACK_ENABLED", v)
		assert.True(t, CreditPackSalesEnabled(), "value %q keeps sales enabled", v)
	}

	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "false")
	reader := &fixtureReader{plans: fixturePlans()}
	props, err := LoadProps(ctx, reader, "USD")
	require.NoError(t, err)
	require.Len(t, props.Plans, 2, "subscription plans unaffected")
	assert.Empty(t, props.Offers, "disabled credit pack is hidden from the offers list")

	catalog, err := Service(reader, "USD").List(ctx)
	require.NoError(t, err)
	for _, p := range catalog {
		if p.Code == CreditPackCode {
			assert.Empty(t, p.SellableIntervals, "disabled credit pack is unsellable in catalog projection")
		}
	}
}
