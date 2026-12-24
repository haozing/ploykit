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

func TestCreateCheckout_Purpose(t *testing.T) {
	t.Run("monthly → subscription", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{"price_monthly_cents": 9900}}
		var got CheckoutRequest
		reg := NewChannelRegistry()
		reg.Register(&reqCaptureChannel{name: "cap", req: &got,
			sess: domain.CheckoutSession{OrderID: "ord_pro", Channel: "cap", SessionRef: "cs_1", ExpiresAt: testNow.Add(time.Hour)}})
		svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, nil,
			func() time.Time { return testNow }, nil)

		_, err := svc.CreateCheckout(context.Background(), principal(), "ws_1", "pro", domain.IntervalMonthly, "cap")
		require.NoError(t, err)
		assert.Equal(t, domain.OrderPurposeSubscription, got.Order.Purpose)
		require.Contains(t, repo.orders, "ord_pro")
		assert.Equal(t, domain.OrderPurposeSubscription, repo.orders["ord_pro"].Purpose)
	})

	t.Run("yearly → subscription", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{"price_yearly_cents": 99000}}
		var got CheckoutRequest
		reg := NewChannelRegistry()
		reg.Register(&reqCaptureChannel{name: "cap", req: &got,
			sess: domain.CheckoutSession{OrderID: "ord_pro", Channel: "cap", SessionRef: "cs_1", ExpiresAt: testNow.Add(time.Hour)}})
		svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, nil,
			func() time.Time { return testNow }, nil)

		_, err := svc.CreateCheckout(context.Background(), principal(), "ws_1", "pro", domain.IntervalYearly, "cap")
		require.NoError(t, err)
		assert.Equal(t, domain.OrderPurposeSubscription, got.Order.Purpose)
	})

	t.Run("one_time → credit_pack", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pack"] = domain.Plan{Code: "pack", Limits: map[string]int{
			"price_one_time_cents": 4200, "tasks_monthly": 420,
		}}
		var got CheckoutRequest
		reg := NewChannelRegistry()
		reg.Register(&reqCaptureChannel{name: "cap", req: &got,
			sess: domain.CheckoutSession{OrderID: "ord_pack", Channel: "cap", SessionRef: "cs_1", ExpiresAt: testNow.Add(time.Hour)}})
		svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, nil,
			func() time.Time { return testNow }, nil).
			WithPlanCatalog(CatalogOptions{Offers: map[string]OfferSpec{
				"pack": {Purpose: OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 420},
			}})

		_, err := svc.CreateCheckout(context.Background(), principal(), "ws_1", "pack", domain.IntervalOneTime, "cap")
		require.NoError(t, err)
		assert.Equal(t, domain.OrderPurposeCreditPack, got.Order.Purpose)
		assert.Equal(t, domain.OrderPurposeCreditPack, repo.orders["ord_pack"].Purpose)
	})

	t.Run("unknown interval rejected before order creation", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{"price_monthly_cents": 9900}}
		reg := NewChannelRegistry()
		reg.Register(&reqCaptureChannel{name: "cap", req: &CheckoutRequest{}})
		svc := NewBillingService(repo, reg, Config{Currency: "CNY"}, BillingHooks{}, nil,
			func() time.Time { return testNow }, nil)

		_, err := svc.CreateCheckout(context.Background(), principal(), "ws_1", "pro", domain.BillingInterval("weekly"), "cap")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 400, we.Status)
		assert.Empty(t, repo.orders, "unknown interval must not create an order")
	})
}

func TestHandlePaid_CreditPack_RejectedBeforeMutation(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	repo.orders["ord_pack"] = &domain.Order{
		ID: "ord_pack", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
		AmountCents: 4200, Currency: "CNY", Channel: "stripe", Status: domain.OrderPending,
	}
	hooks := &hookTrace{}
	svc, reg := webhookSvc(repo, BillingHooks{
		OnPlanChanged: func(_ context.Context, ws, from, to string) error {
			hooks.planChanged = append(hooks.planChanged, [3]string{ws, from, to})
			return nil
		},
	})

	err := fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_pack", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_pack", PaymentIntentRef: "pi_pack", SubscriptionRef: "sub_pack",
		AmountCents: 4200, Currency: "CNY",
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrCreditPackFulfillmentUnsupported)

	o := repo.orders["ord_pack"]
	assert.Equal(t, domain.OrderPending, o.Status, "order stays pending (no silent paid)")
	assert.Nil(t, o.PaidAt)
	assert.Empty(t, repo.piAnchor, "no metadata mutation before the configuration error")
	assert.Empty(t, repo.changePlans, "credit_pack must not change the workspace plan")
	assert.Empty(t, repo.setSubs, "credit_pack must not write subscription_ref/plan_expires_at")
	assert.Empty(t, repo.clearCancelReqs, "credit_pack must not touch cancel bookkeeping")
	assert.Empty(t, hooks.planChanged)
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	assert.Equal(t, "error", repo.events["stripe:evt_pack"], "event marked error so redelivery is possible after wiring")
	assert.False(t, repo.processed["stripe:evt_pack"])
}

func TestHandlePaid_MeteredOverage_MarksOrderOnly(t *testing.T) {
	repo := newFakeRepo()
	repo.wsPlan["ws_1"] = "pro"
	repo.orders["ord_ov"] = &domain.Order{
		ID: "ord_ov", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeMeteredOverage,
		AmountCents: 200, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
	}
	hooks := &hookTrace{}
	svc, reg := webhookSvc(repo, BillingHooks{
		OnPlanChanged: func(_ context.Context, ws, from, to string) error {
			hooks.planChanged = append(hooks.planChanged, [3]string{ws, from, to})
			return nil
		},
	})

	require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_ov", Type: domain.EventCheckoutCompleted,
		OrderID: "ord_ov", PaymentIntentRef: "pi_ov", AmountCents: 200, Currency: "CNY",
	}))
	assert.Equal(t, domain.OrderPaid, repo.orders["ord_ov"].Status)
	assert.NotNil(t, repo.orders["ord_ov"].PaidAt)
	assert.Empty(t, repo.changePlans, "overage must not change plan")
	assert.Empty(t, repo.setSubs, "overage must not write subscription state")
	assert.Empty(t, repo.clearCancelReqs)
	assert.Empty(t, hooks.planChanged)
	assert.Equal(t, "pro", repo.wsPlan["ws_1"])
	assert.True(t, repo.processed["stripe:evt_ov"])
}

func TestHandlePaid_InvalidPurpose_RejectedBeforeMutation(t *testing.T) {
	for _, purpose := range []domain.OrderPurpose{"", "unknown"} {
		t.Run("purpose="+string(purpose), func(t *testing.T) {
			repo := newFakeRepo()
			repo.orders["ord_1"] = &domain.Order{
				ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro",
				Interval: domain.IntervalMonthly, Purpose: purpose,
				AmountCents: 9900, Currency: "CNY", Channel: "stripe", Status: domain.OrderPending,
			}
			svc, reg := webhookSvc(repo, BillingHooks{})
			err := fireWebhook(t, svc, reg, domain.PaymentEvent{
				Channel: "stripe", ChannelEventID: "evt_bad_purpose", Type: domain.EventCheckoutCompleted,
				OrderID: "ord_1",
			})
			require.Error(t, err)
			assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)
			assert.Equal(t, domain.OrderPending, repo.orders["ord_1"].Status)
			assert.Empty(t, repo.changePlans)
			assert.Empty(t, repo.setSubs)
			assert.Equal(t, "error", repo.events["stripe:evt_bad_purpose"])
			assert.False(t, repo.processed["stripe:evt_bad_purpose"])
		})
	}
}

func TestHandleRefund_PurposeMatrix(t *testing.T) {
	t.Run("credit_pack refund never downgrades plan or clears subscription", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsExists["ws_1"] = true
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_1", expiresAt: testNow.AddDate(0, 1, 0)}
		repo.orders["ord_pack"] = &domain.Order{
			ID: "ord_pack", WorkspaceID: "ws_1", PlanCode: "pro",
			Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
			Status: domain.OrderPaid, Currency: "CNY",
		}
		hooks := &hookTrace{}
		var refunded []domain.Order
		svc, reg := webhookSvc(repo, BillingHooks{
			OnOrderRefundedTx: func(_ context.Context, _ pgx.Tx, o domain.Order) error {
				refunded = append(refunded, o)
				return nil
			},
			OnPlanChanged: func(_ context.Context, ws, from, to string) error {
				hooks.planChanged = append(hooks.planChanged, [3]string{ws, from, to})
				return nil
			},
		})

		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_pack", Type: domain.EventRefundCreated,
			OrderID: "ord_pack", SubscriptionRef: "sub_1",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_pack"].Status)
		assert.Empty(t, repo.changePlans, "credit_pack refund must not downgrade")
		assert.Empty(t, repo.setSubs, "credit_pack refund must not write subscription state")
		assert.Empty(t, repo.clearCancelReqs)
		assert.Empty(t, hooks.planChanged)
		assert.Equal(t, "pro", repo.wsPlan["ws_1"])
		assert.Equal(t, "sub_1", repo.wsSub["ws_1"].ref)
		assert.True(t, repo.processed["stripe:evt_rf_pack"])
		require.Len(t, refunded, 1, "OnOrderRefundedTx must fire once inside the refund transaction")
		assert.Equal(t, "ord_pack", refunded[0].ID)
		assert.Equal(t, domain.OrderRefunded, refunded[0].Status)
	})

	t.Run("metered_overage refund only marks order refunded", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		repo.orders["ord_ov"] = &domain.Order{
			ID: "ord_ov", WorkspaceID: "ws_1", PlanCode: "pro",
			Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeMeteredOverage,
			Status: domain.OrderPaid, Currency: "CNY",
		}
		hooks := &hookTrace{}
		svc, reg := webhookSvc(repo, BillingHooks{
			OnPlanChanged: func(_ context.Context, ws, from, to string) error {
				hooks.planChanged = append(hooks.planChanged, [3]string{ws, from, to})
				return nil
			},
		})

		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_ov", Type: domain.EventRefundCreated,
			OrderID: "ord_ov",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_ov"].Status)
		assert.Empty(t, repo.changePlans)
		assert.Empty(t, repo.setSubs)
		assert.Empty(t, hooks.planChanged)
		assert.Equal(t, "pro", repo.wsPlan["ws_1"])
		assert.True(t, repo.processed["stripe:evt_rf_ov"])
	})
}

func TestHandleRefund_SubscriptionMatching(t *testing.T) {
	t.Run("current subscription matches refined event → downgrade + clear", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsExists["ws_1"] = true
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_1", expiresAt: testNow.AddDate(0, 1, 0)}
		repo.orders["ord_1"] = &domain.Order{
			ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPaid, Currency: "CNY",
		}
		hooks := &hookTrace{}
		svc, reg := webhookSvc(repo, BillingHooks{
			OnPlanChanged: func(_ context.Context, ws, from, to string) error {
				hooks.planChanged = append(hooks.planChanged, [3]string{ws, from, to})
				return nil
			},
		})

		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_match", Type: domain.EventRefundCreated,
			OrderID: "ord_1", SubscriptionRef: "sub_1",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_1"].Status)
		require.Len(t, repo.changePlans, 1)
		assert.Equal(t, "free", repo.changePlans[0].to)
		assert.Equal(t, "refund:ord_1", repo.changePlans[0].reason)
		require.Len(t, repo.setSubs, 1)
		assert.Equal(t, "", repo.setSubs[0].ref)
		assert.Equal(t, []string{"ws_1"}, repo.clearCancelReqs)
		require.Len(t, hooks.planChanged, 1)
		assert.Equal(t, [3]string{"ws_1", "pro", "free"}, hooks.planChanged[0])
		assert.True(t, repo.processed["stripe:evt_rf_match"])
	})

	t.Run("current subscription differs from refunded order → no downgrade", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsExists["ws_1"] = true
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_2", expiresAt: testNow.AddDate(0, 1, 0)}
		repo.orders["ord_old"] = &domain.Order{
			ID: "ord_old", WorkspaceID: "ws_1", PlanCode: "pro",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPaid, Currency: "CNY",
		}
		hooks := &hookTrace{}
		svc, reg := webhookSvc(repo, BillingHooks{
			OnPlanChanged: func(_ context.Context, ws, from, to string) error {
				hooks.planChanged = append(hooks.planChanged, [3]string{ws, from, to})
				return nil
			},
		})

		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_mismatch", Type: domain.EventRefundCreated,
			OrderID: "ord_old", SubscriptionRef: "sub_1",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_old"].Status)
		assert.Empty(t, repo.changePlans, "refund of an old subscription must not downgrade the new one")
		assert.Empty(t, repo.setSubs)
		assert.Empty(t, repo.clearCancelReqs)
		assert.Empty(t, hooks.planChanged)
		assert.Equal(t, "pro", repo.wsPlan["ws_1"])
		assert.Equal(t, "sub_2", repo.wsSub["ws_1"].ref)
		assert.True(t, repo.processed["stripe:evt_rf_mismatch"])
	})

	t.Run("event has no sub ref, order channel_ref matches current sub → downgrade + clear", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsExists["ws_1"] = true
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_1", expiresAt: testNow.AddDate(0, 1, 0)}
		repo.orders["ord_1"] = &domain.Order{
			ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro", ChannelRef: "sub_1",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPaid, Currency: "CNY",
		}
		svc, reg := webhookSvc(repo, BillingHooks{})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_channel_ref", Type: domain.EventRefundCreated,
			OrderID: "ord_1",
		}))
		require.Len(t, repo.changePlans, 1)
		assert.Equal(t, "free", repo.changePlans[0].to)
		require.Len(t, repo.setSubs, 1)
		assert.Equal(t, "", repo.setSubs[0].ref)
	})

	t.Run("same-plan newer paid subscription exists → old order refund does not downgrade", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsExists["ws_1"] = true
		repo.wsPlan["ws_1"] = "pro"
		repo.wsSub["ws_1"] = subState{ref: "sub_2", expiresAt: testNow.AddDate(0, 1, 0)}
		repo.orders["ord_old"] = &domain.Order{
			ID: "ord_old", WorkspaceID: "ws_1", PlanCode: "pro", ChannelRef: "cs_old",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPaid, Currency: "CNY", CreatedAt: testNow.Add(-48 * time.Hour),
		}
		repo.orders["ord_new"] = &domain.Order{
			ID: "ord_new", WorkspaceID: "ws_1", PlanCode: "pro", ChannelRef: "cs_new",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPaid, Currency: "CNY", CreatedAt: testNow.Add(-time.Hour),
		}
		svc, reg := webhookSvc(repo, BillingHooks{})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_old", Type: domain.EventRefundCreated,
			OrderID: "ord_old",
		}))
		assert.Equal(t, domain.OrderRefunded, repo.orders["ord_old"].Status)
		assert.Empty(t, repo.changePlans)
		assert.Empty(t, repo.setSubs)
		assert.Equal(t, "sub_2", repo.wsSub["ws_1"].ref)
	})

	t.Run("no recorded subscription and plan matches → legacy best-effort downgrade", func(t *testing.T) {
		repo := newFakeRepo()
		repo.wsPlan["ws_1"] = "pro"
		repo.orders["ord_1"] = &domain.Order{
			ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPaid, Currency: "CNY",
		}
		svc, reg := webhookSvc(repo, BillingHooks{})
		require.NoError(t, fireWebhook(t, svc, reg, domain.PaymentEvent{
			Channel: "stripe", ChannelEventID: "evt_rf_legacy", Type: domain.EventRefundCreated,
			OrderID: "ord_1",
		}))
		require.Len(t, repo.changePlans, 1)
		assert.Equal(t, "free", repo.changePlans[0].to)
		assert.Empty(t, repo.setSubs, "no event sub ref and no current sub ref → no subscription clear")
	})
}

func TestMarkOrderPaid_PurposeDispatch(t *testing.T) {
	const wsID = "11111111-1111-1111-1111-111111111111"
	newManualSvc := func(t *testing.T, order *domain.Order, cap *emitCapture) (*BillingService, *fakeRepo, *fakeAuditor) {
		t.Helper()
		order.WorkspaceID = wsID
		repo := newFakeRepo()
		repo.wsPlan[order.WorkspaceID] = "free"
		repo.orders[order.ID] = order
		aud := &fakeAuditor{}
		svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{}, aud,
			func() time.Time { return testNow }, nil)
		if cap != nil {
			svc = svc.WithEventEmitter(cap.emit)
		}
		return svc, repo, aud
	}

	t.Run("credit_pack rejected without mutation or event", func(t *testing.T) {
		cap := &emitCapture{}
		svc, repo, aud := newManualSvc(t, &domain.Order{
			ID: "ord_pack", PlanCode: "pro", Channel: "manual",
			Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
			Status: domain.OrderPending, Currency: "CNY",
		}, cap)
		err := svc.MarkOrderPaid(context.Background(), principal(), "ord_pack")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrCreditPackFulfillmentUnsupported)
		assert.Equal(t, domain.OrderPending, repo.orders["ord_pack"].Status)
		assert.Empty(t, cap.events, "no marked-paid event for unfulfilled credit pack")
		assert.Empty(t, aud.calls)
		assert.Empty(t, repo.changePlans)
	})

	t.Run("subscription manual keeps event-only boundary (no auto-upgrade)", func(t *testing.T) {
		cap := &emitCapture{}
		svc, repo, aud := newManualSvc(t, &domain.Order{
			ID: "ord_sub", PlanCode: "pro", Channel: "manual",
			Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription,
			Status: domain.OrderPending, Currency: "CNY",
		}, cap)
		require.NoError(t, svc.MarkOrderPaid(context.Background(), principal(), "ord_sub"))
		assert.Equal(t, domain.OrderPaid, repo.orders["ord_sub"].Status)
		assert.Empty(t, repo.changePlans, "manual subscription redemption must not auto-upgrade")
		assert.Equal(t, "free", repo.wsPlan[wsID])
		require.Len(t, cap.events, 1)
		assert.Equal(t, KindOrderMarkedPaid, cap.events[0].Kind)
		require.Len(t, aud.calls, 1)
	})

	t.Run("metered_overage manual marks paid + event only", func(t *testing.T) {
		cap := &emitCapture{}
		svc, repo, aud := newManualSvc(t, &domain.Order{
			ID: "ord_ov", PlanCode: "pro", Channel: "manual",
			Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeMeteredOverage,
			Status: domain.OrderPending, Currency: "CNY",
		}, cap)
		require.NoError(t, svc.MarkOrderPaid(context.Background(), principal(), "ord_ov"))
		assert.Equal(t, domain.OrderPaid, repo.orders["ord_ov"].Status)
		assert.Empty(t, repo.changePlans)
		assert.Equal(t, "free", repo.wsPlan[wsID])
		require.Len(t, cap.events, 1)
		require.Len(t, aud.calls, 1)
	})

	t.Run("empty purpose rejected", func(t *testing.T) {
		cap := &emitCapture{}
		svc, repo, aud := newManualSvc(t, &domain.Order{
			ID: "ord_bad", PlanCode: "pro", Channel: "manual",
			Status: domain.OrderPending, Currency: "CNY",
		}, cap)
		err := svc.MarkOrderPaid(context.Background(), principal(), "ord_bad")
		require.Error(t, err)
		assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)
		assert.Equal(t, domain.OrderPending, repo.orders["ord_bad"].Status)
		assert.Empty(t, cap.events)
		assert.Empty(t, aud.calls)
	})
}

func TestSubscriptionExpiry_PurposeMatrix(t *testing.T) {
	repo := newFakeRepo()
	repo.plans["pro"] = domain.Plan{Code: "pro", Limits: map[string]int{"price_monthly_cents": 9900}}
	svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{}, nil,
		func() time.Time { return testNow }, nil)
	ctx := context.Background()

	tests := []struct {
		name  string
		order domain.Order
		want  time.Time
	}{
		{
			name:  "subscription monthly",
			order: domain.Order{PlanCode: "pro", Interval: domain.IntervalMonthly, Purpose: domain.OrderPurposeSubscription},
			want:  testNow.AddDate(0, 1, 0),
		},
		{
			name:  "subscription yearly",
			order: domain.Order{PlanCode: "pro", Interval: domain.IntervalYearly, Purpose: domain.OrderPurposeSubscription},
			want:  testNow.AddDate(1, 0, 0),
		},
		{
			name:  "subscription one_time ignored",
			order: domain.Order{PlanCode: "pro", Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeSubscription},
			want:  time.Time{},
		},
		{
			name:  "credit_pack one_time ignored",
			order: domain.Order{PlanCode: "pack", Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack},
			want:  time.Time{},
		},
		{
			name:  "metered_overage one_time ignored",
			order: domain.Order{PlanCode: "pro", Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeMeteredOverage},
			want:  time.Time{},
		},
		{
			name:  "empty purpose ignored",
			order: domain.Order{PlanCode: "pro", Interval: domain.IntervalMonthly},
			want:  time.Time{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := svc.subscriptionExpiry(ctx, tt.order, testNow)
			assert.True(t, got.Equal(tt.want), "got %v want %v", got, tt.want)
		})
	}

	assert.True(t, addInterval(testNow, domain.IntervalOneTime, 0).IsZero(), "one_time must not be treated as one month")
	assert.True(t, addInterval(testNow, domain.IntervalOneTime, 14).IsZero(), "one_time must not gain a trial-based subscription expiry")
}
