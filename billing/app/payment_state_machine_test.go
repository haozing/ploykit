package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

// A real payment arriving for a previously failed order must be honored
// (failed -> paid revival), mirroring the expiry-canceled revival: a
// retryable checkout failure must not swallow the later successful charge.
func TestHandlePaid_FailedOrderRevivedByLatePayment(t *testing.T) {
	repo := newFakeRepo()
	repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{"price_monthly_cents": 9900}}
	repo.orders["ord_f"] = &domain.Order{
		ID: "ord_f", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
		Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
		Channel: "stripe", Status: domain.OrderFailed,
	}
	aud := &fakeAuditor{}
	reg := NewChannelRegistry()
	svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, aud,
		func() time.Time { return testNow }, nil)
	reg.Register(&fakeChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_failed_revive", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_f", SubscriptionRef: "sub_1", AmountCents: 9900, Currency: "CNY",
	}})

	require.NoError(t, svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{}))
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_f"].Status)
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	assert.True(t, repo.processed["stripe:evt_failed_revive"])
	found := false
	for _, c := range aud.calls {
		if c.action == "billing.order_revived_after_failed" {
			found = true
		}
	}
	assert.True(t, found, "failed revival must leave an audit trail")
}

// A refund that overtakes its payment event must not be consumed on the
// pending order; the channel retry redelivers it after payment and then the
// refund is applied exactly once.
func TestHandleRefund_BeforePaymentRetriesThenApplies(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	repo.orders["ord_1"] = &domain.Order{
		ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
		Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
		Channel: "stripe", Status: domain.OrderPending, ChannelRef: "cs_1",
	}
	svc, reg := webhookSvc(repo, BillingHooks{})
	refund := domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_rf_early", Type: domain.EventRefundCreated,
		OrderID: "ord_1", AmountCents: 9900, Currency: "CNY",
	}

	// Refund arrives first: retryable error, event marked error, order untouched.
	err := fireWebhook(t, svc, reg, refund)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRefundBeforePayment)
	assert.Equal(t, domain.OrderPending, repo.orders["ord_1"].Status)
	assert.False(t, repo.processed["stripe:evt_rf_early"])
	require.Contains(t, repo.eventErrors, "stripe:evt_rf_early")
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])

	// Payment event arrives and fulfills.
	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_pay_late", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_1", SubscriptionRef: "sub_1", AmountCents: 9900, Currency: "CNY",
	}))
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_1"].Status)
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])

	// Same refund event redelivered (same id): recovered and applied once.
	require.NoError(t, fireWebhook(t, svc, reg, refund))
	assert.Equal(t, domain.OrderRefunded, repo.orders["ord_1"].Status)
	assert.Equal(t, "free", repo.wsPlan["ws_1"])
	assert.True(t, repo.processed["stripe:evt_rf_early"])
}

// A partial refund or a currency-mismatched refund is not a full refund: the
// order must stay paid and the entitlement must stay intact.
func TestHandleRefund_PartialAndCurrencyMismatchDoNotRevoke(t *testing.T) {
	tests := []struct {
		name    string
		event   domain.PaymentEvent
		wantAud string
	}{
		{
			name: "partial refund below order amount",
			event: domain.PaymentEvent{
				Channel: "stripe", ChannelEventID: "evt_rf_partial", Type: domain.EventRefundCreated,
				OrderID: "ord_1", AmountCents: 1000, Currency: "CNY",
			},
			wantAud: "billing.refund_partial_ignored",
		},
		{
			name: "currency mismatch",
			event: domain.PaymentEvent{
				Channel: "stripe", ChannelEventID: "evt_rf_ccy", Type: domain.EventRefundCreated,
				OrderID: "ord_1", AmountCents: 9900, Currency: "USD",
			},
			wantAud: "billing.refund_currency_mismatch",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			repo.wsPlan["ws_1"] = "pro"
			repo.wsSub["ws_1"] = subState{ref: "sub_1"}
			repo.bySub["sub_1"] = "ws_1"
			repo.orders["ord_1"] = &domain.Order{
				ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
				Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
				Channel: "stripe", Status: domain.OrderPaid, Metadata: map[string]any{"subscription_ref": "sub_1"},
			}
			aud := &fakeAuditor{}
			reg := NewChannelRegistry()
			svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, aud,
				func() time.Time { return testNow }, nil)
			reg.Register(&fakeChannel{event: tt.event})

			require.NoError(t, svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{}))
			assert.Equal(t, domain.OrderPaid, repo.orders["ord_1"].Status, "partial/mismatched refund must not mark refunded")
			assert.Equal(t, "pro", repo.wsPlan["ws_1"], "entitlement must remain")
			assert.Empty(t, repo.changePlans)
			assert.True(t, repo.processed[tt.event.Channel+":"+tt.event.ChannelEventID])
			found := false
			for _, c := range aud.calls {
				if c.action == tt.wantAud {
					found = true
				}
			}
			assert.True(t, found, "audit %s", tt.wantAud)
		})
	}
}

type cancellingChannel struct {
	fakeChannel
	cancelled []string
	cancelErr error
}

func (c *cancellingChannel) CancelSubscription(_ context.Context, ref string) error {
	c.cancelled = append(c.cancelled, ref)
	return c.cancelErr
}

// A payment that lands on a user/admin-canceled order is ignored for
// fulfillment, but the buyer must not keep getting charged: the channel
// subscription is cancelled and the incident is audited.
func TestHandlePaid_CanceledOrderStopsFutureCharges(t *testing.T) {
	repo := newFakeRepo()
	repo.orders["ord_c"] = &domain.Order{
		ID: "ord_c", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
		Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
		Channel: "stripe", Status: domain.OrderCanceled,
	}
	repo.canceledBy = map[string]string{"ord_c": "user"}
	aud := &fakeAuditor{}
	reg := NewChannelRegistry()
	svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, aud,
		func() time.Time { return testNow }, nil)
	ch := &cancellingChannel{fakeChannel: fakeChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_canceled_paid", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_c", SubscriptionRef: "sub_late", AmountCents: 9900, Currency: "CNY",
	}}}
	reg.Register(ch)

	require.NoError(t, svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{}))
	assert.Equal(t, domain.OrderCanceled, repo.orders["ord_c"].Status, "user cancel stays terminal")
	assert.Equal(t, []string{"sub_late"}, ch.cancelled, "orphan subscription must be cancelled to stop billing")
	found := false
	for _, c := range aud.calls {
		if c.action == "billing.late_payment_on_canceled_order" {
			found = true
		}
	}
	assert.True(t, found, "late payment on canceled order must be audited")
}

// Renewal anchoring must work without OrderID (e.g. PayPal SALE.COMPLETED
// missing custom_id) by resolving the order through its channel_ref, and the
// historical PI anchors must survive later renewals so an older-period refund
// still resolves the order.
func TestHandleRenewed_AnchorsPaymentIntentAndKeepsHistory(t *testing.T) {
	t.Run("anchor without OrderID via channel_ref", func(t *testing.T) {
		repo := newFakeRepo()
		repo.orders["ord_p"] = &domain.Order{
			ID: "ord_p", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
			Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
			Channel: "stripe", Status: domain.OrderPending, ChannelRef: "SUB-1",
		}
		repo.byRef["stripe:SUB-1"] = "ord_p"
		svc, reg := webhookSvc(repo, BillingHooks{})

		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "PAYMENT.SALE.COMPLETED:WH-1", Type: domain.EventSubscriptionRenewed,
			SubscriptionRef: "SUB-1", ChannelRef: "SUB-1", PaymentIntentRef: "SAL-1",
			AmountCents: 9900, Currency: "CNY",
		}))
		assert.Equal(t, "SAL-1", repo.orders["ord_p"].Metadata["payment_intent"])
		assert.Equal(t, "SUB-1", repo.orders["ord_p"].Metadata["subscription_ref"])
		assert.Equal(t, "ord_p", repo.byPI["SAL-1"])
	})

	t.Run("older PI anchor still resolves after a newer renewal", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_1"}
		repo.bySub["sub_1"] = "ws_1"
		repo.orders["ord_1"] = &domain.Order{
			ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
			Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
			Channel: "stripe", Status: domain.OrderPaid, Metadata: map[string]any{"subscription_ref": "sub_1"},
		}
		svc, reg := webhookSvc(repo, BillingHooks{})
		for _, pi := range []string{"SAL-OLD", "SAL-NEW"} {
			require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
				Channel: "stripe", ChannelEventID: "renewed:" + pi, Type: domain.EventSubscriptionRenewed,
				OrderID: "ord_1", SubscriptionRef: "sub_1", PaymentIntentRef: pi,
				AmountCents: 9900, Currency: "CNY",
			}))
		}
		assert.Equal(t, "ord_1", repo.byPI["SAL-OLD"], "old PI anchor must survive renewal overwrite")
		assert.Equal(t, "ord_1", repo.byPI["SAL-NEW"])
		assert.Equal(t, "SAL-NEW", repo.orders["ord_1"].Metadata["payment_intent"], "latest scalar anchor")

		// Refund of the older period resolves only through the history anchor.
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_old_period", Type: domain.EventRefundCreated,
			PaymentIntentRef: "SAL-OLD", AmountCents: 9900, Currency: "CNY",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_1"].Status)
		assert.Equal(t, "free", repo.wsPlan["ws_1"])
	})

	t.Run("subscription_ref metadata fallback resolves refund without order id", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_1"}
		repo.bySub["sub_1"] = "ws_1"
		repo.orders["ord_1"] = &domain.Order{
			ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
			Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
			Channel: "stripe", Status: domain.OrderPaid, Metadata: map[string]any{"subscription_ref": "sub_1"},
		}
		svc, reg := webhookSvc(repo, BillingHooks{})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_sub_only", Type: domain.EventRefundCreated,
			SubscriptionRef: "sub_1", AmountCents: 9900, Currency: "CNY",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_1"].Status)
		assert.Equal(t, "free", repo.wsPlan["ws_1"])
	})
}

// failEvent must persist the error marker even when the request context has
// already been cancelled (client disconnect / timeout), otherwise the event
// stays 'received' and redeliveries are treated as duplicates.
func TestFailEvent_UsesDetachedContext(t *testing.T) {
	repo := newFakeRepo()
	repo.getOrderErr = context.Canceled
	svc, reg := webhookSvc(repo, BillingHooks{})
	reg.Register(&fakeChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_canceled_ctx", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_1",
	}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := svc.HandleWebhook(ctx, "stripe", WebhookRequest{})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	require.Contains(t, repo.eventErrors, "stripe:evt_canceled_ctx",
		"MarkEventError must run on a context detached from the cancelled request")
	assert.False(t, repo.processed["stripe:evt_canceled_ctx"])
}

// CancelPendingOrder must revoke the channel checkout BEFORE flipping the
// local row: a payment completing in between then hits a pending row and is
// honored rather than landing on a terminal canceled order.
type observingCancelChannel struct {
	fakeChannel
	repo   *fakeRepo
	order  string
	seenAt []domain.OrderStatus
}

func (c *observingCancelChannel) CancelCheckout(_ context.Context, _ string) error {
	c.seenAt = append(c.seenAt, c.repo.orders[c.order].Status)
	return nil
}

func TestCancelPendingOrder_ChannelCancelPrecedesLocalCAS(t *testing.T) {
	repo := newFakeRepo()
	repo.orders["ord_x"] = &domain.Order{
		ID: "ord_x", WorkspaceID: "ws_1", PlanCode: "pro", Channel: "stripe",
		Status: domain.OrderPending, ChannelRef: "cs_cancel_me",
	}
	reg := NewChannelRegistry()
	svc := NewBillingService(repo, reg, Config{}, BillingHooks{},
		&fakeAuditor{}, func() time.Time { return testNow }, nil)
	ch := &observingCancelChannel{repo: repo, order: "ord_x"}
	reg.Register(ch)

	require.NoError(t, svc.CancelPendingOrder(context.Background(),
		&webx.Principal{UserID: "u1", WorkspaceID: "ws_1"}, "ord_x"))
	assert.Equal(t, []domain.OrderStatus{domain.OrderPending}, ch.seenAt,
		"channel checkout must be revoked while the order is still pending")
	assert.Equal(t, domain.OrderCanceled, repo.orders["ord_x"].Status)
	assert.Equal(t, "user", repo.canceledBy["ord_x"])
}

func TestAdminCancelPendingOrder_RevokesChannelCheckout(t *testing.T) {
	repo := newFakeRepo()
	repo.orders["ord_a"] = &domain.Order{
		ID: "ord_a", WorkspaceID: "ws_1", PlanCode: "pro", Channel: "stripe",
		Status: domain.OrderPending, ChannelRef: "cs_admin_cancel",
	}
	reg := NewChannelRegistry()
	ch := &fakeCancelChannel{}
	reg.Register(ch)
	core := NewBillingService(repo, reg, Config{}, BillingHooks{}, &metaAuditor{},
		func() time.Time { return testNow }, nil)
	admin := NewBillingAdminService(core, &fakeAdminRepo{}, func() time.Time { return testNow }, nil)

	require.NoError(t, admin.AdminCancelPendingOrder(context.Background(),
		&webx.Principal{UserID: "op-1", IsPlatformAdmin: true}, "ord_a"))
	assert.Equal(t, []string{"cs_admin_cancel"}, ch.cancelRefs)
	assert.Equal(t, domain.OrderCanceled, repo.orders["ord_a"].Status)
	assert.Equal(t, "admin", repo.canceledBy["ord_a"])
}

type parseErrChannel struct {
	fakeChannel
	err error
}

func (c *parseErrChannel) ParseWebhook(context.Context, WebhookRequest) (domain.PaymentEvent, error) {
	return domain.PaymentEvent{}, c.err
}

// ParseWebhook failures distinguish signature/authenticity rejections (401)
// from payload / API-version contract errors (400); neither response echoes
// the underlying error text.
func TestHandleWebhook_ParseErrorClassification(t *testing.T) {
	tests := []struct {
		name       string
		parseErr   error
		wantStatus int
	}{
		{"signature failure -> 401", webx.NewValidation("stripe webhook verification failed: bad sig"), 401},
		{"payload/version failure -> 400", errors.New("stripe: webhook event rejected: API version mismatch"), 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := NewChannelRegistry()
			reg.Register(&parseErrChannel{err: tt.parseErr})
			svc := NewBillingService(newFakeRepo(), reg, Config{}, BillingHooks{}, &fakeAuditor{},
				func() time.Time { return testNow }, nil)
			err := svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{})
			var we *webx.Error
			require.ErrorAs(t, err, &we)
			assert.Equal(t, tt.wantStatus, we.Status)
			assert.NotContains(t, we.Message, "API version mismatch", "response must not leak internal parse errors")
		})
	}
}

// A fresh 'received' row held by another handler must answer a retryable error
// (never 200): acknowledging as duplicate would drop the event if the
// in-flight handler dies.
func TestHandleWebhook_InFlightEventReturnsRetryableError(t *testing.T) {
	repo := newFakeRepo()
	repo.orders["ord_1"] = &domain.Order{
		ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
		Purpose: domain.OrderPurposeSubscription, AmountCents: 9900, Currency: "CNY",
		Channel: "stripe", Status: domain.OrderPending,
	}
	repo.events["stripe:evt_inflight"] = "received"
	svc, reg := webhookSvc(repo, BillingHooks{})
	reg.Register(&fakeChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_inflight", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_1", AmountCents: 9900, Currency: "CNY",
	}})

	err := svc.HandleWebhook(context.Background(), "stripe", WebhookRequest{})
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 503, we.Status)
	assert.Equal(t, domain.OrderPending, repo.orders["ord_1"].Status, "in-flight event must not be processed concurrently")
	assert.Equal(t, "received", repo.events["stripe:evt_inflight"], "state stays owned by the in-flight handler")
}
