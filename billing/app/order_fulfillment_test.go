package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

func newCreditPackOrder(id string) *domain.Order {
	return &domain.Order{
		ID: id, WorkspaceID: "ws_1", PlanCode: "pack_450",
		Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
		AmountCents: 4200, Currency: "CNY", Channel: "stripe", Status: domain.OrderPending,
	}
}

type bodyEventChannel struct {
	events map[string]domain.PaymentEvent
}

func (c *bodyEventChannel) Name() string { return "stripe" }
func (c *bodyEventChannel) CreateCheckout(context.Context, CheckoutRequest) (domain.CheckoutSession, error) {
	return domain.CheckoutSession{}, nil
}
func (c *bodyEventChannel) ParseWebhook(_ context.Context, req WebhookRequest) (domain.PaymentEvent, error) {
	return c.events[string(req.Body)], nil
}

func TestHandlePaid_CreditPackFulfillmentAndFaultInjection(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	repo.orders["ord_pack"] = newCreditPackOrder("ord_pack")

	var mu sync.Mutex
	attempts := 0
	var granted []string
	svc, reg := webhookSvc(repo, BillingHooks{
		OnOrderPaidTx: func(_ context.Context, _ pgx.Tx, order domain.Order) error {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			if attempts == 1 {
				return errors.New("injected wallet persistence failure")
			}
			granted = append(granted, order.ID)
			return nil
		},
	})
	event := domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_pack_1", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_pack", PaymentIntentRef: "pi_pack",
		AmountCents: 4200, Currency: "CNY",
	}

	// First attempt: hook fails inside the order transaction -> full rollback.
	err := fireWebhook(t, svc, reg, event)
	require.Error(t, err)
	assert.Equal(t, domain.OrderPending, repo.orders["ord_pack"].Status, "order stays pending")
	assert.Nil(t, repo.orders["ord_pack"].PaidAt)
	assert.Empty(t, repo.piAnchor, "payment intent anchor must roll back with the tx")
	assert.NotContains(t, repo.orders["ord_pack"].Metadata, "payment_intent")
	assert.Equal(t, "error", repo.events["stripe:evt_pack_1"], "event marked error in independent tx")
	assert.False(t, repo.processed["stripe:evt_pack_1"])
	assert.Empty(t, repo.changePlans, "credit_pack never touches the plan")
	assert.Empty(t, repo.setSubs, "credit_pack never writes subscription state")
	assert.Empty(t, granted, "no benefit persisted before failure")

	// Redelivery of the SAME channel_event_id reopens the error event and succeeds.
	require.NoError(t, fireWebhook(t, svc, reg, event))
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_pack"].Status)
	assert.NotNil(t, repo.orders["ord_pack"].PaidAt)
	assert.Equal(t, "pi_pack", repo.orders["ord_pack"].Metadata["payment_intent"])
	require.Len(t, granted, 1, "wallet granted exactly once")
	assert.Equal(t, "ord_pack", granted[0])
	assert.True(t, repo.processed["stripe:evt_pack_1"])
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	assert.Empty(t, repo.changePlans)
	assert.Empty(t, repo.setSubs)

	// Duplicate webhook with the SAME event id is ignored (no second grant).
	require.NoError(t, fireWebhook(t, svc, reg, event))
	assert.Len(t, granted, 1)

	// Duplicate webhook with a DIFFERENT event id is processed without re-fulfillment.
	dup := event
	dup.ChannelEventID = "evt_pack_2"
	require.NoError(t, fireWebhook(t, svc, reg, dup))
	assert.True(t, repo.processed["stripe:evt_pack_2"])
	assert.Len(t, granted, 1, "a second event for the same order cannot produce a second benefit")
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_pack"].Status)
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
}

func TestHandlePaid_LateRevivalAndTerminalCancel(t *testing.T) {
	t.Run("expiry-canceled order revives and fulfills once", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		order := newCreditPackOrder("ord_late")
		order.Status = domain.OrderCanceled
		repo.orders["ord_late"] = order
		repo.canceledBy = map[string]string{"ord_late": "expiry"}
		var paid []string
		auditor := &fakeAuditor{}
		reg := NewChannelRegistry()
		svc := NewBillingService(repo, reg, Config{}, BillingHooks{
			OnOrderPaidTx: func(_ context.Context, _ pgx.Tx, o domain.Order) error {
				paid = append(paid, o.ID)
				return nil
			},
		}, auditor, func() time.Time { return testNow }, nil)

		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_late_revive", Type: domain.EventCheckoutCompleted,
			OrderID: "ord_late", AmountCents: 4200, Currency: "CNY",
		}))
		assert.Equal(t, domain.OrderPaid, repo.orders["ord_late"].Status)
		assert.Equal(t, []string{"ord_late"}, paid)
		assert.True(t, repo.processed["stripe:evt_late_revive"])
		foundRevived := false
		for _, c := range auditor.calls {
			if c.action == "billing.order_revived_after_expiry" {
				foundRevived = true
			}
		}
		assert.True(t, foundRevived)
	})

	t.Run("user-canceled order stays canceled, no fulfillment", func(t *testing.T) {
		repo := newFakeRepo()
		order := newCreditPackOrder("ord_user_cancel")
		order.Status = domain.OrderCanceled
		repo.orders["ord_user_cancel"] = order
		repo.canceledBy = map[string]string{"ord_user_cancel": "user"}
		hookCalls := 0
		svc, reg := webhookSvc(repo, BillingHooks{
			OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error {
				hookCalls++
				return nil
			},
		})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_user_cancel", Type: domain.EventCheckoutCompleted,
			OrderID: "ord_user_cancel", AmountCents: 4200, Currency: "CNY",
		}))
		assert.Equal(t, domain.OrderCanceled, repo.orders["ord_user_cancel"].Status)
		assert.Zero(t, hookCalls)
		assert.True(t, repo.processed["stripe:evt_user_cancel"])
	})
}

func TestHandleRefund_CreditPackHooksIdempotencyAndRollback(t *testing.T) {
	t.Run("unregistered OnOrderRefundedTx fails explicitly before mutation", func(t *testing.T) {
		repo := newFakeRepo()
		order := newCreditPackOrder("ord_rf_no_hook")
		order.Status = domain.OrderPaid
		repo.orders[order.ID] = order
		svc, reg := webhookSvc(repo, BillingHooks{})
		err := fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_no_hook", Type: domain.EventRefundCreated,
			OrderID: order.ID,
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrCreditPackFulfillmentUnsupported)
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 503, we.Status)
		assert.Equal(t, domain.OrderPaid, repo.orders[order.ID].Status)
		assert.Equal(t, "error", repo.events["stripe:evt_rf_no_hook"])
		assert.False(t, repo.processed["stripe:evt_rf_no_hook"])
		assert.Empty(t, repo.changePlans)
		assert.Empty(t, repo.setSubs)
	})

	t.Run("duplicate refunds never re-run fulfillment", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_1"}
		order := newCreditPackOrder("ord_rf_dup")
		order.Status = domain.OrderPaid
		repo.orders[order.ID] = order
		var refundCalls int
		svc, reg := webhookSvc(repo, BillingHooks{
			OnOrderRefundedTx: func(_ context.Context, _ pgx.Tx, o domain.Order) error {
				refundCalls++
				assert.Equal(t, domain.OrderRefunded, o.Status)
				return nil
			},
		})
		evt := domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_dup1", Type: domain.EventRefundCreated,
			OrderID: order.ID,
		}
		require.NoError(t, fireWebhook(t, svc, reg, evt))
		assert.Equal(t, domain.OrderRefunded, repo.orders[order.ID].Status)
		assert.Equal(t, 1, refundCalls)
		assert.True(t, repo.processed["stripe:evt_rf_dup1"])
		assert.Empty(t, repo.changePlans, "credit_pack refund must not downgrade plan")
		assert.Empty(t, repo.setSubs)
		assert.Equal(t, "pro", repo.wsPlan["ws_1"])

		require.NoError(t, fireWebhook(t, svc, reg, evt))
		assert.Equal(t, 1, refundCalls, "same event id ignored")
		evt2 := evt
		evt2.ChannelEventID = "evt_rf_dup2"
		require.NoError(t, fireWebhook(t, svc, reg, evt2))
		assert.Equal(t, 1, refundCalls, "different event id for refunded order does not re-run hook")
		assert.True(t, repo.processed["stripe:evt_rf_dup2"])
		assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	})

	t.Run("refund hook failure rolls back status/event and retry succeeds once", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		order := newCreditPackOrder("ord_rf_fail")
		order.Status = domain.OrderPaid
		repo.orders[order.ID] = order
		attempts := 0
		var success []string
		svc, reg := webhookSvc(repo, BillingHooks{
			OnOrderRefundedTx: func(_ context.Context, _ pgx.Tx, o domain.Order) error {
				attempts++
				if attempts == 1 {
					return errors.New("injected refund persistence failure")
				}
				success = append(success, o.ID)
				return nil
			},
		})
		evt := domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_fail", Type: domain.EventRefundCreated,
			OrderID: order.ID,
		}
		require.Error(t, fireWebhook(t, svc, reg, evt))
		assert.Equal(t, domain.OrderPaid, repo.orders[order.ID].Status, "refund tx rolled back")
		assert.Equal(t, "error", repo.events["stripe:evt_rf_fail"])
		assert.False(t, repo.processed["stripe:evt_rf_fail"])
		assert.Empty(t, success)

		require.NoError(t, fireWebhook(t, svc, reg, evt))
		assert.Equal(t, domain.OrderRefunded, repo.orders[order.ID].Status)
		assert.Equal(t, []string{order.ID}, success, "hook succeeded exactly once")
		assert.True(t, repo.processed["stripe:evt_rf_fail"])
	})
}

func TestHandlePaid_SubscriptionDuplicateDoesNotRefulfill(t *testing.T) {
	repo := newFakeRepo()
	repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{"price_monthly_cents": 9900}}
	repo.orders["ord_sub"] = &domain.Order{
		ID: "ord_sub", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
		Status: domain.OrderPending, Currency: "CNY", Channel: "stripe",
	}
	planChanged := 0
	svc, reg := webhookSvc(repo, BillingHooks{
		OnPlanChanged: func(context.Context, string, string, string) error {
			planChanged++
			return nil
		},
	})
	evt := domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_sub_1", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_sub", SubscriptionRef: "sub_1",
	}
	require.NoError(t, fireWebhook(t, svc, reg, evt))
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_sub"].Status)
	require.Len(t, repo.changePlans, 1)
	require.Len(t, repo.setSubs, 1)
	assert.Equal(t, 1, planChanged)

	dup := evt
	dup.ChannelEventID = "evt_sub_2"
	require.NoError(t, fireWebhook(t, svc, reg, dup))
	assert.Len(t, repo.changePlans, 1, "duplicate paid event must not re-apply plan change")
	assert.Len(t, repo.setSubs, 1, "duplicate paid event must not rewrite subscription expiry")
	assert.Equal(t, 1, planChanged)
	assert.True(t, repo.processed["stripe:evt_sub_2"])
}

func TestHandleRefund_SubscriptionTxHookRollsBack(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	repo.wsSub["ws_1"] = subState{ref: "sub_1"}
	repo.bySub["sub_1"] = "ws_1"
	repo.orders["ord_sub"] = &domain.Order{
		ID: "ord_sub", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
		Status: domain.OrderPaid, Currency: "CNY", Channel: "stripe",
	}
	fail := true
	planChanged := 0
	svc, reg := webhookSvc(repo, BillingHooks{
		OnPlanChangedTx: func(context.Context, pgx.Tx, string, string, string) error {
			if fail {
				return errors.New("injected refund tx hook failure")
			}
			return nil
		},
		OnPlanChanged: func(context.Context, string, string, string) error {
			planChanged++
			return nil
		},
	})
	require.Error(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_sub_rf_fail", Type: domain.EventRefundCreated,
		OrderID: "ord_sub", SubscriptionRef: "sub_1",
	}))
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_sub"].Status)
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	assert.Empty(t, repo.changePlans)
	assert.Zero(t, planChanged, "observational hook must not fire on rollback")
	assert.Equal(t, "error", repo.events["stripe:evt_sub_rf_fail"])

	fail = false
	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_sub_rf_fail", Type: domain.EventRefundCreated,
		OrderID: "ord_sub", SubscriptionRef: "sub_1",
	}))
	assert.Equal(t, domain.OrderRefunded, repo.orders["ord_sub"].Status)
	assert.Equal(t, "free", repo.wsPlan["ws_1"])
	require.Len(t, repo.changePlans, 1)
	assert.Equal(t, 1, planChanged)
}

func TestMarkOrderPaid_CreditPackWithHookAndIdempotency(t *testing.T) {
	repo := newFakeRepo()
	order := newCreditPackOrder("ord_manual_pack")
	order.WorkspaceID = "11111111-1111-1111-1111-111111111111"
	order.Channel = ChannelManual
	repo.orders[order.ID] = order
	aud := &fakeAuditor{}
	emit := &emitCapture{}
	var paid []domain.Order
	svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{
		OnOrderPaidTx: func(_ context.Context, _ pgx.Tx, o domain.Order) error {
			paid = append(paid, o)
			return nil
		},
	}, aud, func() time.Time { return testNow }, nil).WithEventEmitter(emit.emit)

	require.NoError(t, svc.MarkOrderPaid(context.Background(), principal(), order.ID))
	assert.Equal(t, domain.OrderPaid, repo.orders[order.ID].Status)
	require.Len(t, paid, 1, "hook runs in the manual mark-paid transaction")
	assert.Equal(t, order.ID, paid[0].ID)
	assert.Equal(t, domain.OrderPurposeCreditPack, paid[0].Purpose)
	assert.Equal(t, domain.OrderPaid, paid[0].Status)
	require.Len(t, emit.events, 1)
	assert.Equal(t, KindOrderMarkedPaid, emit.events[0].Kind)
	require.Len(t, aud.calls, 1)
	assert.Equal(t, "billing.order_marked_paid", aud.calls[0].action)
	assert.Empty(t, repo.changePlans, "manual credit_pack redemption must not change plan")
	assert.Empty(t, repo.setSubs)

	// Repeated manual redemption is an explicit idempotent no-op.
	require.NoError(t, svc.MarkOrderPaid(context.Background(), principal(), order.ID))
	assert.Len(t, paid, 1, "no duplicate hook invocation")
	assert.Len(t, emit.events, 1, "no duplicate mark-paid event")
	assert.Len(t, aud.calls, 1, "no duplicate audit")
}

func TestMarkOrderPaid_CreditPackHookFailureRollsBack(t *testing.T) {
	repo := newFakeRepo()
	order := newCreditPackOrder("ord_manual_fail")
	order.WorkspaceID = "11111111-1111-1111-1111-111111111111"
	order.Channel = ChannelManual
	repo.orders[order.ID] = order
	aud := &fakeAuditor{}
	svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{
		OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error {
			return errors.New("injected wallet grant failure")
		},
	}, aud, func() time.Time { return testNow }, nil)

	require.Error(t, svc.MarkOrderPaid(context.Background(), principal(), order.ID))
	assert.Equal(t, domain.OrderPending, repo.orders[order.ID].Status, "order CAS rolls back")
	assert.Nil(t, repo.orders[order.ID].PaidAt)
	assert.Empty(t, aud.calls, "no audit on rolled-back redemption")
}

func TestHandleWebhook_ConcurrentRefundAndDuplicatePaid(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	order := newCreditPackOrder("ord_concurrent")
	order.Status = domain.OrderPaid
	repo.orders[order.ID] = order

	var paidHook, refundHook atomic.Int64
	reg := NewChannelRegistry()
	ch := &bodyEventChannel{events: map[string]domain.PaymentEvent{
		"pay": {Channel: "stripe", ChannelEventID: "evt_conc_pay", Type: domain.EventCheckoutCompleted,
			OrderID: order.ID, AmountCents: 4200, Currency: "CNY"},
		"refund": {Channel: "stripe", ChannelEventID: "evt_conc_refund", Type: domain.EventRefundCreated,
			OrderID: order.ID},
	}}
	reg.Register(ch)
	svc := NewBillingService(repo, reg, Config{}, BillingHooks{
		OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error {
			paidHook.Add(1)
			return nil
		},
		OnOrderRefundedTx: func(context.Context, pgx.Tx, domain.Order) error {
			refundHook.Add(1)
			return nil
		},
	}, &fakeAuditor{}, func() time.Time { return testNow }, nil)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs[0] = svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{Body: []byte("pay")})
	}()
	go func() {
		defer wg.Done()
		errs[1] = svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{Body: []byte("refund")})
	}()
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Zero(t, paidHook.Load(), "already-paid order never re-runs paid fulfillment")
	assert.Equal(t, int64(1), refundHook.Load(), "refund fulfillment runs exactly once")
	assert.Equal(t, domain.OrderRefunded, repo.orders[order.ID].Status)
	assert.True(t, repo.processed["stripe:evt_conc_pay"])
	assert.True(t, repo.processed["stripe:evt_conc_refund"])
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
}
