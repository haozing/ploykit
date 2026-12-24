package pgrepo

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

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
)

func orderTestUID(t *testing.T, repo *Repo, wsID string) string {
	t.Helper()
	var uid string
	require.NoError(t, repo.pool.QueryRow(context.Background(),
		`SELECT created_by FROM workspace WHERE id = $1`, wsID).Scan(&uid))
	return uid
}

func seedCreditPackOrder(t *testing.T, repo *Repo, wsID, channel string) domain.Order {
	t.Helper()
	_, err := repo.pool.Exec(context.Background(), `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ('pack_450', '450 任务积分包', '{"price_one_time_cents":1900,"tasks_monthly":450}'::jsonb, 3, 'USD')
		ON CONFLICT (code) DO NOTHING`)
	require.NoError(t, err)
	o, err := repo.CreateOrder(context.Background(), domain.Order{
		WorkspaceID: wsID, UserID: orderTestUID(t, repo, wsID),
		PlanCode: "pack_450", Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
		AmountCents: 4200, Currency: "USD", Channel: channel, Status: domain.OrderPending,
	})
	require.NoError(t, err)
	return o
}

func TestPayOrderTx_CreditPackFaultInjectionDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)

	order := seedCreditPackOrder(t, repo, ws, "stripe")
	evt := domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_db_tx_1", Type: domain.EventCheckoutCompleted,
		OrderID: order.ID, AmountCents: 4200, Currency: "USD",
	}
	var mu sync.Mutex
	attempts := 0
	hooks := app.BillingHooks{
		OnOrderPaidTx: func(ctx context.Context, tx pgx.Tx, o domain.Order) error {
			mu.Lock()
			attempt := attempts
			attempts++
			mu.Unlock()
			// Simulate wallet persistence inside the order transaction.
			if _, err := tx.Exec(ctx, `
				INSERT INTO quota_credit_lot (workspace_id, quota_key, amount, remaining, reason, ref_id)
				VALUES ($1, 'tasks_monthly', 450, 450, 'credit_pack', $2)`, o.WorkspaceID, o.ID); err != nil {
				return err
			}
			if attempt == 0 {
				return errors.New("injected failure after wallet write")
			}
			return nil
		},
	}
	ch := &stubChannel{event: evt}
	reg := app.NewChannelRegistry()
	reg.Register(ch)
	svc := app.NewBillingService(repo, reg, app.Config{Currency: "USD"}, hooks, nil,
		func() time.Time { return time.Now().UTC() }, nil)

	require.Error(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))

	// Transaction rolled back: order not paid, no wallet lot, event marked
	// error (not processed) in an independent transaction.
	got, ok, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPending, got.Status)
	var lotCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_lot WHERE ref_id = $1`, order.ID).Scan(&lotCount))
	assert.Zero(t, lotCount, "wallet lot inserted inside failed tx must roll back")
	var proc, procErr string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status, COALESCE(process_error, '') FROM payment_event
		WHERE channel='stripe' AND channel_event_id='evt_db_tx_1'`).Scan(&proc, &procErr))
	assert.Equal(t, "error", proc)
	assert.NotEmpty(t, procErr)
	assert.False(t, got.PaidAt != nil)

	// Same channel_event_id redelivery succeeds and grants exactly once.
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	got, ok, err = repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPaid, got.Status)
	require.NotNil(t, got.PaidAt)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_lot WHERE ref_id = $1`, order.ID).Scan(&lotCount))
	assert.Equal(t, 1, lotCount, "exactly one wallet lot after successful retry")
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_db_tx_1'`).Scan(&proc))
	assert.Equal(t, "processed", proc)

	// Duplicate same event id is ignored; different event id marks processed
	// without a second grant.
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	ch.event = evt
	ch.event.ChannelEventID = "evt_db_tx_2"
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM quota_credit_lot WHERE ref_id = $1`, order.ID).Scan(&lotCount))
	assert.Equal(t, 1, lotCount)
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_db_tx_2'`).Scan(&proc))
	assert.Equal(t, "processed", proc)
	var planCode string
	require.NoError(t, pool.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id=$1`, ws).Scan(&planCode))
	assert.Equal(t, "pro", planCode, "credit_pack must never touch workspace plan")
}

func TestPayOrderTx_LateRevivalDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "stripe")
	now := time.Now().UTC()
	require.NoError(t, repo.CancelOrder(ctx, order.ID, domain.OrderPending, "expiry", now))

	var paid []string
	ch := &stubChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_db_revive", Type: domain.EventCheckoutCompleted,
		OrderID: order.ID, AmountCents: 4200, Currency: "USD",
	}}
	reg := app.NewChannelRegistry()
	reg.Register(ch)
	svc := app.NewBillingService(repo, reg, app.Config{Currency: "USD"}, app.BillingHooks{
		OnOrderPaidTx: func(_ context.Context, _ pgx.Tx, o domain.Order) error {
			paid = append(paid, o.ID)
			return nil
		},
	}, nil, func() time.Time { return time.Now().UTC() }, nil)

	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	assert.Equal(t, []string{order.ID}, paid)
	got, ok, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPaid, got.Status)
	var canceledBy *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT canceled_by FROM "order" WHERE id=$1`, order.ID).Scan(&canceledBy))
	assert.Nil(t, canceledBy, "revival clears canceled_by")
}

func TestRefundOrderTx_CreditPackIdempotencyDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "stripe")
	now := time.Now().UTC()
	require.NoError(t, repo.UpdateOrderStatus(ctx, order.ID, domain.OrderPending, domain.OrderPaid, now))

	var refundCalls atomic.Int64
	ch := &stubChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_db_rf_1", Type: domain.EventRefundCreated,
		OrderID: order.ID,
	}}
	reg := app.NewChannelRegistry()
	reg.Register(ch)
	svc := app.NewBillingService(repo, reg, app.Config{Currency: "USD"}, app.BillingHooks{
		OnOrderRefundedTx: func(ctx context.Context, tx pgx.Tx, o domain.Order) error {
			refundCalls.Add(1)
			_, err := tx.Exec(ctx, `
				INSERT INTO quota_credit_entry (workspace_id, quota_key, lot_id, kind, amount, idempotency_key, ref_key)
				SELECT $1, 'tasks_monthly', id, 'adjust', 0, $2, $2
				FROM quota_credit_lot WHERE workspace_id = $1 LIMIT 1`, o.WorkspaceID, "refund-probe-"+o.ID)
			return err
		},
	}, nil, func() time.Time { return time.Now().UTC() }, nil)

	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	assert.Equal(t, int64(1), refundCalls.Load())
	got, _, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderRefunded, got.Status)
	assert.NotNil(t, got.RefundedAt)

	// Same event id ignored; different event id idempotent (already refunded).
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	ch.event = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_db_rf_2", Type: domain.EventRefundCreated,
		OrderID: order.ID,
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	assert.Equal(t, int64(1), refundCalls.Load())
	var proc string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_db_rf_2'`).Scan(&proc))
	assert.Equal(t, "processed", proc)
	var planCode string
	require.NoError(t, pool.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id=$1`, ws).Scan(&planCode))
	assert.Equal(t, "pro", planCode, "credit_pack refund must not downgrade plan")
}

func TestMarkOrderPaid_CreditPackHookDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "manual")

	var calls atomic.Int64
	svc := app.NewBillingService(repo, app.NewChannelRegistry(), app.Config{Currency: "USD"}, app.BillingHooks{
		OnOrderPaidTx: func(ctx context.Context, tx pgx.Tx, o domain.Order) error {
			calls.Add(1)
			_, err := tx.Exec(ctx, `
				INSERT INTO quota_credit_lot (workspace_id, quota_key, amount, remaining, reason, ref_id)
				VALUES ($1, 'tasks_monthly', 450, 450, 'credit_pack', $2)`, o.WorkspaceID, o.ID)
			return err
		},
	}, nil, func() time.Time { return time.Now().UTC() }, nil)

	require.NoError(t, svc.MarkOrderPaid(ctx, nil, order.ID))
	assert.Equal(t, int64(1), calls.Load())
	got, _, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderPaid, got.Status)

	// Repeated manual redemption: idempotent, no second hook/grant.
	require.NoError(t, svc.MarkOrderPaid(ctx, nil, order.ID))
	assert.Equal(t, int64(1), calls.Load())
	var lots int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_lot WHERE ref_id=$1`, order.ID).Scan(&lots))
	assert.Equal(t, 1, lots)
	var planCode string
	require.NoError(t, pool.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id=$1`, ws).Scan(&planCode))
	assert.Equal(t, "pro", planCode, "manual credit_pack redemption must not change plan")
}

func TestOrderTx_ConcurrentRefundAndPaidEventDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "stripe")
	now := time.Now().UTC()
	require.NoError(t, repo.UpdateOrderStatus(ctx, order.ID, domain.OrderPending, domain.OrderPaid, now))

	var paidCalls, refundCalls atomic.Int64
	ch := &testBodyChannel{events: map[string]domain.PaymentEvent{
		"pay": {
			Channel: "stripe", ChannelEventID: "evt_db_conc_pay", Type: domain.EventCheckoutCompleted,
			OrderID: order.ID, AmountCents: 4200, Currency: "USD",
		},
		"refund": {
			Channel: "stripe", ChannelEventID: "evt_db_conc_refund", Type: domain.EventRefundCreated,
			OrderID: order.ID,
		},
	}}
	reg := app.NewChannelRegistry()
	reg.Register(ch)
	svc := app.NewBillingService(repo, reg, app.Config{Currency: "USD"}, app.BillingHooks{
		OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error {
			paidCalls.Add(1)
			return nil
		},
		OnOrderRefundedTx: func(context.Context, pgx.Tx, domain.Order) error {
			refundCalls.Add(1)
			return nil
		},
	}, nil, func() time.Time { return time.Now().UTC() }, nil)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs[0] = svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{Body: []byte("pay")})
	}()
	go func() {
		defer wg.Done()
		errs[1] = svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{Body: []byte("refund")})
	}()
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Zero(t, paidCalls.Load(), "already-paid order must not re-run paid fulfillment")
	assert.Equal(t, int64(1), refundCalls.Load(), "refund fulfillment runs once")
	got, _, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderRefunded, got.Status)
	for _, id := range []string{"evt_db_conc_pay", "evt_db_conc_refund"} {
		var proc string
		require.NoError(t, pool.QueryRow(ctx, `
			SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id=$1`, id).Scan(&proc))
		assert.Equal(t, "processed", proc, "event %s", id)
	}
}

type testBodyChannel struct {
	events map[string]domain.PaymentEvent
}

func (c *testBodyChannel) Name() string { return "stripe" }
func (c *testBodyChannel) CreateCheckout(context.Context, app.CheckoutRequest) (domain.CheckoutSession, error) {
	return domain.CheckoutSession{}, nil
}
func (c *testBodyChannel) ParseWebhook(_ context.Context, req app.WebhookRequest) (domain.PaymentEvent, error) {
	return c.events[string(req.Body)], nil
}

// A late paid event for a previously failed order revives it to paid
// (failed -> paid CAS) and fulfills exactly once (C-018).
func TestPayOrderTx_FailedOrderRevivalDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "stripe")
	require.NoError(t, repo.UpdateOrderStatus(ctx, order.ID, domain.OrderPending, domain.OrderFailed, time.Now().UTC()))

	var paid atomic.Int64
	ch := &stubChannel{event: domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_db_failed_revive", Type: domain.EventCheckoutCompleted,
		OrderID: order.ID, AmountCents: 4200, Currency: "USD",
	}}
	reg := app.NewChannelRegistry()
	reg.Register(ch)
	svc := app.NewBillingService(repo, reg, app.Config{Currency: "USD"}, app.BillingHooks{
		OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error {
			paid.Add(1)
			return nil
		},
	}, nil, func() time.Time { return time.Now().UTC() }, nil)

	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{}))
	assert.Equal(t, int64(1), paid.Load())
	got, ok, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, domain.OrderPaid, got.Status)
}

// A refund event that arrives before the payment event must not be consumed:
// the event stays retryable until the order is paid, then the redelivery
// refunds it (C-021).
func TestRefundOrderTx_RefundBeforePayment_RetryableDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "stripe")

	ch := &testBodyChannel{events: map[string]domain.PaymentEvent{
		"pay": {
			Channel: "stripe", ChannelEventID: "evt_db_rbp_pay", Type: domain.EventCheckoutCompleted,
			OrderID: order.ID, AmountCents: 4200, Currency: "USD",
		},
		"refund": {
			Channel: "stripe", ChannelEventID: "evt_db_rbp_rf", Type: domain.EventRefundCreated,
			OrderID: order.ID, AmountCents: 4200, Currency: "USD",
		},
	}}
	reg := app.NewChannelRegistry()
	reg.Register(ch)
	var refundHook atomic.Int64
	svc := app.NewBillingService(repo, reg, app.Config{Currency: "USD"}, app.BillingHooks{
		OnOrderPaidTx: func(context.Context, pgx.Tx, domain.Order) error { return nil },
		OnOrderRefundedTx: func(context.Context, pgx.Tx, domain.Order) error {
			refundHook.Add(1)
			return nil
		},
	}, nil, func() time.Time { return time.Now().UTC() }, nil)

	// Refund first: retryable error, order stays pending, event marked error.
	err := svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{Body: []byte("refund")})
	require.Error(t, err)
	assert.ErrorIs(t, err, app.ErrRefundBeforePayment)
	got, _, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderPending, got.Status)
	var proc string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_db_rbp_rf'`).Scan(&proc))
	assert.Equal(t, "error", proc)
	assert.Zero(t, refundHook.Load())

	// Payment arrives, then the same refund event is redelivered -> refunded once.
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{Body: []byte("pay")}))
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", app.WebhookRequest{Body: []byte("refund")}))
	got, _, err = repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderRefunded, got.Status)
	assert.Equal(t, int64(1), refundHook.Load())
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_db_rbp_rf'`).Scan(&proc))
	assert.Equal(t, "processed", proc)
}

// Payment-intent anchors accumulate in metadata.payment_intents so an older
// renewal's refund still resolves the order after a newer renewal anchors its
// own sale id (C-019/C-024).
func TestOrderRefAnchors_HistoryAndSubscriptionLookupDB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)
	order := seedCreditPackOrder(t, repo, ws, "stripe")

	require.NoError(t, repo.SetOrderPaymentIntentRef(ctx, order.ID, "SAL-OLD"))
	require.NoError(t, repo.SetOrderPaymentIntentRef(ctx, order.ID, "SAL-NEW"))
	require.NoError(t, repo.SetOrderSubscriptionRef(ctx, order.ID, "SUB-1"))

	for _, pi := range []string{"SAL-OLD", "SAL-NEW"} {
		got, ok, err := repo.FindOrderByPaymentIntent(ctx, pi)
		require.NoError(t, err)
		require.True(t, ok, "PI %s must resolve", pi)
		assert.Equal(t, order.ID, got.ID)
	}
	got, ok, err := repo.FindOrderBySubscriptionRef(ctx, "SUB-1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, order.ID, got.ID)

	var metaRaw []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT metadata FROM "order" WHERE id=$1`, order.ID).Scan(&metaRaw))
	assert.Contains(t, string(metaRaw), `"SAL-OLD"`)
	assert.Contains(t, string(metaRaw), `"SAL-NEW"`)
}
