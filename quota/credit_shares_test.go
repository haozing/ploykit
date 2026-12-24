package quota

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputeCombinedShares_PlanFirst(t *testing.T) {
	cases := []struct {
		name            string
		amount          int64
		planAvail       int64
		walletAvail     int64
		soft            bool
		allowSoftBypass bool
		wantPlan        int64
		wantWallet      int64
		wantExhausted   bool
		wantOverrun     bool
		wantBypassed    bool
	}{
		{
			name: "hard plan covers all", amount: 3, planAvail: 10, walletAvail: 5,
			wantPlan: 3, wantWallet: 0,
		},
		{
			name: "hard plan insufficient wallet covers remainder", amount: 5, planAvail: 2, walletAvail: 10,
			wantPlan: 2, wantWallet: 3,
		},
		{
			name: "hard plan zero wallet covers all", amount: 4, planAvail: 0, walletAvail: 4,
			wantPlan: 0, wantWallet: 4,
		},
		{
			name: "hard both insufficient exhausted", amount: 5, planAvail: 2, walletAvail: 2,
			wantExhausted: true,
		},
		{
			name: "soft does not skip wallet share when plan available", amount: 4, planAvail: 1, walletAvail: 10,
			soft: true, wantPlan: 1, wantWallet: 3,
		},
		{
			name: "soft uses wallet before plan overrun", amount: 4, planAvail: 1, walletAvail: 1,
			soft: true, wantPlan: 3, wantWallet: 1, wantOverrun: true,
		},
		{
			name: "soft plan overrun covers shortfall when both below request", amount: 2, planAvail: 0, walletAvail: 0,
			soft: true, wantPlan: 2, wantWallet: 0, wantOverrun: true,
		},
		{
			name: "soft explicit bypass skips wallet", amount: 3, planAvail: 1, walletAvail: 50,
			soft: true, allowSoftBypass: true, wantPlan: 3, wantWallet: 0, wantOverrun: true, wantBypassed: true,
		},
		{
			name: "hard ignores soft bypass flag", amount: 5, planAvail: 1, walletAvail: 1,
			allowSoftBypass: true, wantExhausted: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := computeCombinedShares(tc.amount, tc.planAvail, tc.walletAvail,
				WalletPolicyPlanFirst, tc.soft, tc.allowSoftBypass)
			assert.Equal(t, tc.wantExhausted, got.Exhausted)
			if tc.wantExhausted {
				return
			}
			assert.Equal(t, tc.wantPlan, got.PlanShare)
			assert.Equal(t, tc.wantWallet, got.WalletShare)
			assert.Equal(t, tc.wantOverrun, got.PlanOverrun)
			assert.Equal(t, tc.wantBypassed, got.WalletBypassed)
			assert.Equal(t, int64(0), got.Shortfall)
			assert.Equal(t, tc.amount, got.PlanShare+got.WalletShare)
		})
	}
}

func TestComputeCombinedShares_WalletFirst(t *testing.T) {
	cases := []struct {
		name            string
		amount          int64
		planAvail       int64
		walletAvail     int64
		soft            bool
		allowSoftBypass bool
		wantPlan        int64
		wantWallet      int64
		wantExhausted   bool
		wantOverrun     bool
		wantBypassed    bool
	}{
		{
			name: "hard wallet covers all", amount: 3, planAvail: 10, walletAvail: 5,
			wantPlan: 0, wantWallet: 3,
		},
		{
			name: "hard wallet partial plan covers remainder", amount: 5, planAvail: 10, walletAvail: 2,
			wantPlan: 3, wantWallet: 2,
		},
		{
			name: "hard both insufficient exhausted", amount: 5, planAvail: 1, walletAvail: 2,
			wantExhausted: true,
		},
		{
			name: "soft wallet share kept, plan overrun covers remainder", amount: 5, planAvail: 1, walletAvail: 2,
			soft: true, wantPlan: 3, wantWallet: 2, wantOverrun: true,
		},
		{
			name: "soft explicit bypass plan takes all", amount: 5, planAvail: 0, walletAvail: 5,
			soft: true, allowSoftBypass: true, wantPlan: 5, wantWallet: 0, wantOverrun: true, wantBypassed: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := computeCombinedShares(tc.amount, tc.planAvail, tc.walletAvail,
				WalletPolicyWalletFirst, tc.soft, tc.allowSoftBypass)
			assert.Equal(t, tc.wantExhausted, got.Exhausted)
			if tc.wantExhausted {
				return
			}
			assert.Equal(t, tc.wantPlan, got.PlanShare)
			assert.Equal(t, tc.wantWallet, got.WalletShare)
			assert.Equal(t, tc.wantOverrun, got.PlanOverrun)
			assert.Equal(t, tc.wantBypassed, got.WalletBypassed)
			assert.Equal(t, tc.amount, got.PlanShare+got.WalletShare)
		})
	}
}

func TestConsumeWithWallet_ValidatesBeforeTransaction(t *testing.T) {
	svc := NewService(nil) // pool is never touched: validation fails first
	ctx := context.Background()
	base := CombinedConsumeRequest{
		WorkspaceID: "ws", Key: "tasks_monthly", Amount: 1,
		Policy: WalletPolicyPlanFirst, IdemKey: "k",
	}

	_, err := svc.ConsumeWithWallet(ctx, func() CombinedConsumeRequest {
		r := base
		r.Policy = "bogus"
		return r
	}())
	require.Error(t, err)

	_, err = svc.ConsumeWithWallet(ctx, func() CombinedConsumeRequest {
		r := base
		r.Amount = 0
		return r
	}())
	require.Error(t, err)

	_, err = svc.ConsumeWithWallet(ctx, func() CombinedConsumeRequest {
		r := base
		r.IdemKey = " "
		return r
	}())
	require.Error(t, err)

	_, err = svc.ConsumeWithWallet(ctx, func() CombinedConsumeRequest {
		r := base
		r.WorkspaceID = ""
		return r
	}())
	require.Error(t, err)
}
