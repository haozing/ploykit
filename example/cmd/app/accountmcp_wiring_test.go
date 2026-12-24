package main

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/quota"
)

type fakeWalletBatch struct {
	calls int
	keys  []string
	bals  map[string]quota.CreditBalance
}

func (f *fakeWalletBatch) CreditBalances(_ context.Context, _ string, keys []string, _ time.Time) (map[string]quota.CreditBalance, error) {
	f.calls++
	f.keys = append([]string(nil), keys...)
	return f.bals, nil
}

func TestAccountWalletBalancesUsesBatchCallAndCarriesDebt(t *testing.T) {
	svc := &fakeWalletBatch{bals: map[string]quota.CreditBalance{
		"tasks_monthly": {Available: 0, Debt: 4},
		"workspaces":    {Available: 2},
		"empty":         {Available: 0, Debt: 0},
	}}
	w := accountWalletBalances{svc: svc, keys: []string{"empty", "tasks_monthly", "workspaces"}}
	out, err := w.CreditBalances(context.Background(), "ws-1")
	require.NoError(t, err)
	assert.Equal(t, 1, svc.calls, "wallet projection must use the batch CreditBalances API once")
	assert.Equal(t, []string{"empty", "tasks_monthly", "workspaces"}, svc.keys, "all configured keys requested in one call")
	assert.Len(t, out, 2, "zero-available/zero-debt keys are omitted")
	assert.Equal(t, "tasks_monthly", out[0].QuotaKey)
	assert.Equal(t, int64(0), out[0].Available)
	assert.Equal(t, int64(4), out[0].Debt, "debt-only key stays visible with its debt")
	assert.Equal(t, "workspaces", out[1].QuotaKey)
	assert.Equal(t, int64(2), out[1].Available)
}

func TestAccountWalletBalancesNilService(t *testing.T) {
	out, err := (accountWalletBalances{}).CreditBalances(context.Background(), "ws-1")
	require.NoError(t, err)
	assert.Nil(t, out)
}
