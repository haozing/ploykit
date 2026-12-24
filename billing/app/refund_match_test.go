package app

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
)

func TestAmountMismatch_TrialDaysDoesNotSkipNonZeroCheck(t *testing.T) {
	order := domain.Order{AmountCents: 9900, Currency: "USD", TrialDays: 14}
	assert.False(t, amountMismatch(order, domain.PaymentEvent{AmountCents: 0, Currency: "USD"}),
		"trial session amount_total=0 remains allowed")
	assert.True(t, amountMismatch(order, domain.PaymentEvent{AmountCents: 100, Currency: "USD"}),
		"a trial-days plan must still reject a mismatched non-zero payment")
	assert.False(t, amountMismatch(order, domain.PaymentEvent{AmountCents: 9900, Currency: "usd"}))
}

func TestSubscriptionRefundMatches_DoesNotDowngradeUpgradedPlan(t *testing.T) {
	repo := newFakeRepo()
	repo.wsSub["ws_1"] = subState{ref: "sub_1"}
	repo.wsPlan["ws_1"] = "team"
	svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{}, nil, nil, nil)
	order := domain.Order{ID: "ord_old", WorkspaceID: "ws_1", PlanCode: "pro"}

	matched, curSub, err := svc.subscriptionRefundMatches(context.Background(), repo, order,
		domain.PaymentEvent{SubscriptionRef: "sub_1"})
	require.NoError(t, err)
	assert.Equal(t, "sub_1", curSub)
	assert.False(t, matched, "refund of an old pro order must not downgrade a workspace now on team")

	repo.wsPlan["ws_1"] = "pro"
	matched, _, err = svc.subscriptionRefundMatches(context.Background(), repo, order,
		domain.PaymentEvent{SubscriptionRef: "sub_1"})
	require.NoError(t, err)
	assert.True(t, matched, "same plan + same subscription still downgrades on refund")
}
