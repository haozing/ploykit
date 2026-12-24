package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

// ApplySubscriptionTx implements SubscriptionTxRepo on the in-memory fake with
// the same ordering as pgrepo: plan change (and its transactional hook) first,
// then subscription ref, cancel flag, and event processed marker; any error
// leaves the previously committed state untouched.
func (f *fakeRepo) ApplySubscriptionTx(_ context.Context, ws string, _ time.Time, opts SubscriptionTxOpts, onPlanChangedTx func(pgx.Tx, string, string) error) (SubscriptionTxResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	from, ok := f.wsPlan[ws]
	if !ok {
		from = "free"
	}
	to := opts.TargetPlan
	if to == "" && opts.UpgradeFromOrderID != "" && from == "free" {
		if o, ok := f.orders[opts.UpgradeFromOrderID]; ok && o.PlanCode != "" && o.PlanCode != from {
			to = o.PlanCode
		}
	}
	if to == "" {
		to = from
	}
	res := SubscriptionTxResult{FromPlan: from, ToPlan: to, Changed: to != from}
	if res.Changed {
		if f.changePlanErr != nil {
			return SubscriptionTxResult{}, f.changePlanErr
		}
		if onPlanChangedTx != nil {
			if err := onPlanChangedTx(nil, from, to); err != nil {
				return SubscriptionTxResult{}, err
			}
		}
		f.changePlans = append(f.changePlans, changePlanCall{ws: ws, to: to, actor: opts.Actor, reason: opts.Reason})
		f.wsPlan[ws] = to
	}
	if old, ok := f.wsSub[ws]; ok && old.ref != "" {
		delete(f.bySub, old.ref)
	}
	if opts.SubscriptionRef == "" {
		f.setSubs = append(f.setSubs, setSubCall{ws: ws, ref: ""})
		delete(f.wsSub, ws)
	} else {
		f.setSubs = append(f.setSubs, setSubCall{ws: ws, ref: opts.SubscriptionRef, expiresAt: opts.ExpiresAt})
		f.wsSub[ws] = subState{ref: opts.SubscriptionRef, expiresAt: opts.ExpiresAt}
		f.bySub[opts.SubscriptionRef] = ws
	}
	if opts.ClearCancelRequested {
		f.clearCancelReqs = append(f.clearCancelReqs, ws)
		delete(f.wsCancelReq, ws)
	}
	if opts.Event != nil {
		key := opts.Event.Channel + ":" + opts.Event.ChannelEventID
		f.processed[key] = true
		f.events[key] = "processed"
	}
	return res, nil
}

func TestHandleRenewed_PriceDriftDoesNotBlockRenewal(t *testing.T) {
	repo := newFakeRepo()
	repo.bySub["sub_1"] = "ws_1"
	repo.wsPlan["ws_1"] = "pro"
	repo.orders["ord_1"] = &domain.Order{
		ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
		Status: domain.OrderPaid, AmountCents: 9900, Currency: "CNY",
	}
	// Catalog price moved to 1990 but the order snapshot (and the channel
	// charge) is still 9900: the renewal must be honored, and the drift is
	// audited for the operator.
	repo.plans["pro"] = domain.Plan{Code: "pro", Currency: "CNY", Limits: map[string]int{"price_monthly_cents": 1990}}
	svc, reg := webhookSvc(repo, BillingHooks{})
	auditor := svc.auditor.(*fakeAuditor)

	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_drift", Type: domain.EventSubscriptionRenewed,
		SubscriptionRef: "sub_1", OrderID: "ord_1", AmountCents: 9900, Currency: "CNY",
	}))
	require.Len(t, repo.setSubs, 1, "catalog price drift must not block a charged renewal")
	assert.True(t, repo.processed["stripe:evt_drift"])
	found := false
	for _, c := range auditor.calls {
		if c.action == "billing.plan_price_drift" {
			found = true
			assert.Equal(t, 9900, c.meta["order_amount_cents"])
			assert.Equal(t, 1990, c.meta["plan_price_cents"])
		}
	}
	assert.True(t, found, "catalog drift must be audited as billing.plan_price_drift")
}

func TestHandleRenewed_OrderSnapshotMismatchAuditedNotBlocked(t *testing.T) {
	repo := newFakeRepo()
	repo.bySub["sub_1"] = "ws_1"
	repo.wsPlan["ws_1"] = "pro"
	repo.orders["ord_1"] = &domain.Order{
		ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
		Status: domain.OrderPaid, AmountCents: 9900, Currency: "CNY",
	}
	repo.plans["pro"] = domain.Plan{Code: "pro", Currency: "CNY", Limits: map[string]int{"price_monthly_cents": 9900}}
	svc, reg := webhookSvc(repo, BillingHooks{})
	auditor := svc.auditor.(*fakeAuditor)

	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_short", Type: domain.EventSubscriptionRenewed,
		SubscriptionRef: "sub_1", OrderID: "ord_1", AmountCents: 990, Currency: "CNY",
	}))
	require.Len(t, repo.setSubs, 1, "money was already charged: rights follow the payment")
	assert.True(t, repo.processed["stripe:evt_short"])
	found := false
	for _, c := range auditor.calls {
		if c.action == "billing.amount_mismatch" {
			found = true
		}
	}
	assert.True(t, found, "an amount matching neither snapshot nor catalog must be audited")
}

func TestAdminCancel_LocalFailureKeepsStateAndLogs(t *testing.T) {
	repo := &cfgRepo{fakeRepo: newFakeRepo()}
	ch := &cfgChannel{name: "stripe", configured: true}
	subFixture(repo, "stripe", "ws_1")
	repo.changePlanErr = errors.New("db down")
	svc, aud, _ := newCancelSvc(repo, ch)

	err := svc.AdminCancelSubscription(context.Background(), principal(), "ws_1")
	require.Error(t, err)
	assert.Equal(t, []string{"sub_1"}, ch.cancelCalls)
	assert.Empty(t, repo.changePlans, "no partial plan write on tx failure")
	assert.Empty(t, repo.setSubs, "no partial subscription clear on tx failure")
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	assert.Empty(t, aud.calls)
}

func TestHandleWebhook_SubscriptionPaymentFailedFiresHook(t *testing.T) {
	t.Run("order resolved by OrderID → hook fires, order stays paid", func(t *testing.T) {
		repo := newFakeRepo()
		repo.orders["ord_1"] = &domain.Order{
			ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
			Purpose: domain.OrderPurposeSubscription, Status: domain.OrderPaid,
			AmountCents: 9900, Currency: "CNY", Channel: "stripe",
		}
		var fired []string
		svc, reg := webhookSvc(repo, BillingHooks{
			OnPaymentFailed: func(_ context.Context, ws, orderID, reason string) error {
				fired = append(fired, ws+":"+orderID+":"+reason)
				return nil
			},
		})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_cpf",
			Type: domain.EventSubscriptionPaymentFailed, OrderID: "ord_1", SubscriptionRef: "sub_1",
		}))
		require.Len(t, fired, 1)
		assert.Equal(t, "ws_1:ord_1:renewal payment failed", fired[0])
		assert.Equal(t, domain.OrderPaid, repo.orders["ord_1"].Status, "historical paid order must not be mutated")
		assert.True(t, repo.processed["stripe:evt_cpf"])
	})

	t.Run("subscription ref only → workspace found via subscription_ref", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_2"] = "pro"
		repo.bySub["sub_2"] = "ws_2"
		repo.wsSub["ws_2"] = subState{ref: "sub_2", expiresAt: testNow.AddDate(0, 1, 0)}
		var fired []string
		svc, reg := webhookSvc(repo, BillingHooks{
			OnPaymentFailed: func(_ context.Context, ws, orderID, _ string) error {
				fired = append(fired, ws+":"+orderID)
				return nil
			},
		})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_cpf2",
			Type: domain.EventSubscriptionPaymentFailed, SubscriptionRef: "sub_2",
		}))
		require.Len(t, fired, 1)
		assert.Equal(t, "ws_2:", fired[0])
		assert.True(t, repo.processed["stripe:evt_cpf2"])
	})
}

type failingParseChannel struct {
	err error
}

func (c *failingParseChannel) Name() string { return "flaky" }
func (c *failingParseChannel) CreateCheckout(context.Context, CheckoutRequest) (domain.CheckoutSession, error) {
	return domain.CheckoutSession{}, nil
}
func (c *failingParseChannel) ParseWebhook(context.Context, WebhookRequest) (domain.PaymentEvent, error) {
	return domain.PaymentEvent{}, c.err
}

func TestHandleWebhook_VerificationUnavailableIs503(t *testing.T) {
	reg := NewChannelRegistry()
	reg.Register(&failingParseChannel{err: webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable, "verification down")})
	svc := NewBillingService(newFakeRepo(), reg, Config{}, BillingHooks{}, nil,
		func() time.Time { return testNow }, nil)
	err := svc.HandleWebhook(context.Background(), "flaky", WebhookRequest{})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusServiceUnavailable, we.Status)
	assert.Equal(t, webx.CodeUnavailable, we.Code)
}
