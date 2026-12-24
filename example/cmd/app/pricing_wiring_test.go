package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/app"

	"myproduct/internal/pricing"
)

func TestExampleBillingCurrencyDefaultAndOverride(t *testing.T) {
	t.Setenv("BILLING_CURRENCY", "")
	assert.Equal(t, "USD", exampleBillingCurrency(), "example default currency must be USD (matches plan 1002 cents 9900/99900 as $99/$999)")

	t.Setenv("BILLING_CURRENCY", " usd ")
	assert.Equal(t, "USD", exampleBillingCurrency(), "currency is trimmed/upper-cased for seeds/catalog/billing config")

	t.Setenv("BILLING_CURRENCY", "cny")
	assert.Equal(t, "CNY", exampleBillingCurrency())
}

func TestFullProfileOptionsUsesUnifiedBillingCurrencyAndCatalogCopy(t *testing.T) {
	t.Setenv("BILLING_CURRENCY", "")
	opts := fullProfileOptions(app.Config{}, nil)
	assert.Equal(t, "USD", opts.Billing.Currency)
	require.NotNil(t, opts.Billing.PlanCatalog.Copy)
	assert.Contains(t, opts.Billing.PlanCatalog.Copy, "free")
	assert.Contains(t, opts.Billing.PlanCatalog.Copy, "pro")
	assert.Equal(t, pricing.CatalogOptions().Copy, opts.Billing.PlanCatalog.Copy)

	t.Setenv("BILLING_CURRENCY", "EUR")
	opts = fullProfileOptions(app.Config{}, nil)
	assert.Equal(t, "EUR", opts.Billing.Currency)
}

func TestCreditPackSalesEnvFlagWiredIntoBillingOptions(t *testing.T) {
	// Default enabled when unset.
	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "")
	assert.True(t, exampleCreditPackSalesEnabled())
	opts := fullProfileOptions(app.Config{}, nil)
	require.NotNil(t, opts.Billing.CreditPackSalesEnabled)
	assert.True(t, *opts.Billing.CreditPackSalesEnabled, "default BILLING_CREDIT_PACK_ENABLED is enabled")
	require.NotNil(t, opts.Billing.PlanCatalog.CreditPackSalesEnabled)
	assert.True(t, *opts.Billing.PlanCatalog.CreditPackSalesEnabled)

	for _, v := range []string{"false", "0", "off"} {
		t.Setenv("BILLING_CREDIT_PACK_ENABLED", v)
		assert.False(t, exampleCreditPackSalesEnabled(), "value %q disables sales", v)
		opts = fullProfileOptions(app.Config{}, nil)
		require.NotNil(t, opts.Billing.CreditPackSalesEnabled)
		assert.False(t, *opts.Billing.CreditPackSalesEnabled)
		require.NotNil(t, opts.Billing.PlanCatalog.CreditPackSalesEnabled)
		assert.False(t, *opts.Billing.PlanCatalog.CreditPackSalesEnabled)
	}

	t.Setenv("BILLING_CREDIT_PACK_ENABLED", "true")
	assert.True(t, exampleCreditPackSalesEnabled())
}

func TestDefaultSeedPricesRenderAsUSD(t *testing.T) {
	// The product migration 1002 seeds pro with price_monthly_cents=9900 and
	// price_yearly_cents=99900; with the unified USD default these render as
	// $99.00 / $999.00 via the same money formatting the pricing loader uses.
	assert.Equal(t, "$99.00", pricing.FormatPrice(9900, "USD"))
	assert.Equal(t, "$999.00", pricing.FormatPrice(99900, "USD"))
}
