package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/quota"
)

func walletWiringScratchPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	scratch := "app_wallet_" + uuid.NewString()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+scratch)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	pool, err := pgxpool.New(ctx, u.String())
	require.NoError(t, err)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))
	t.Cleanup(func() {
		pool.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.Exec(dropCtx, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", scratch))
		admin.Close()
	})
	return pool
}

type wiringChannel struct {
	events map[string]domain.PaymentEvent
}

func (c *wiringChannel) Name() string { return "stripe" }
func (c *wiringChannel) CreateCheckout(context.Context, billingapp.CheckoutRequest) (domain.CheckoutSession, error) {
	return domain.CheckoutSession{}, nil
}
func (c *wiringChannel) ParseWebhook(_ context.Context, req billingapp.WebhookRequest) (domain.PaymentEvent, error) {
	return c.events[string(req.Body)], nil
}

func TestCreditPackWiring_EndToEndDB(t *testing.T) {
	pool := walletWiringScratchPool(t)
	ctx := context.Background()
	repo := billingpg.New(pool)

	uid, ws := uuid.NewString(), uuid.NewString()
	_, err := pool.Exec(ctx, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, uid, uid[:8]+"@wallet.test")
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO workspace (id, slug, name, plan_code, created_by) VALUES ($1, $2, 'wallet', 'pro', $3)`,
		ws, "wallet-"+ws[:12], uid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ('pack_450', '450 任务积分包', '{"price_one_time_cents":1900,"tasks_monthly":450}'::jsonb, 3, 'USD')
		ON CONFLICT (code) DO NOTHING`)
	require.NoError(t, err)

	log := slog.Default()
	st := &fullState{
		a:   &App{log: log},
		now: func() time.Time { return time.Now().UTC() },
		opts: FullOptions{
			Billing: BillingOptions{
				Currency: "USD",
				PlanCatalog: billingapp.CatalogOptions{
					Offers: map[string]billingapp.OfferSpec{
						"pack_450": {
							Purpose:  billingapp.OfferPurposeCreditPack,
							QuotaKey: "tasks_monthly",
							Amount:   450,
						},
					},
				},
			},
		},
		quotaSvc: quota.NewService(pool),
	}

	events := map[string]domain.PaymentEvent{}
	ch := &wiringChannel{events: events}
	reg := billingapp.NewChannelRegistry()
	reg.Register(ch)
	svc := billingapp.NewBillingService(repo, reg, billingapp.Config{Currency: "USD"}, st.billingHooks(),
		nil, st.now, log)

	createOrder := func(channel string) domain.Order {
		o, err := repo.CreateOrder(ctx, domain.Order{
			WorkspaceID: ws, UserID: uid, PlanCode: "pack_450",
			Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
			AmountCents: 1900, Currency: "USD", Channel: channel, Status: domain.OrderPending,
		})
		require.NoError(t, err)
		return o
	}
	balance := func() int64 {
		bal, err := st.quotaSvc.CreditBalance(ctx, ws, "tasks_monthly", time.Now().UTC())
		require.NoError(t, err)
		return bal.Available
	}
	assertPlanUntouched := func(label string) {
		t.Helper()
		var planCode string
		var subRef *string
		var expiresAt *time.Time
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT plan_code, subscription_ref, plan_expires_at FROM workspace WHERE id=$1`, ws).
			Scan(&planCode, &subRef, &expiresAt))
		assert.Equal(t, "pro", planCode, label+": plan_code must not change")
		assert.Nil(t, subRef, label+": subscription_ref must stay null")
		assert.Nil(t, expiresAt, label+": plan_expires_at must stay null")
	}

	// 1) Webhook (Stripe-shaped event) pays the order -> wallet granted.
	order1 := createOrder("stripe")
	events["pay1"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_wire_pay1", Type: domain.EventCheckoutCompleted,
		OrderID: order1.ID, AmountCents: 1900, Currency: "USD",
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("pay1")}))
	got, _, err := repo.GetOrder(ctx, order1.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderPaid, got.Status)
	assert.Equal(t, int64(450), balance())
	assertPlanUntouched("after webhook credit_pack paid")

	// Duplicate paid event with a different id: no second grant.
	ch.events["pay1dup"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_wire_pay1_dup", Type: domain.EventCheckoutCompleted,
		OrderID: order1.ID, AmountCents: 1900, Currency: "USD",
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("pay1dup")}))
	assert.Equal(t, int64(450), balance())
	assertPlanUntouched("after duplicate paid event")

	// 2) Manual order paid through MarkOrderPaid -> same fulfillment path.
	order2 := createOrder("manual")
	require.NoError(t, svc.MarkOrderPaid(ctx, nil, order2.ID))
	assert.Equal(t, domain.OrderPaid, func() domain.Order {
		o, _, err := repo.GetOrder(ctx, order2.ID)
		require.NoError(t, err)
		return o
	}().Status)
	assert.Equal(t, int64(900), balance())
	assertPlanUntouched("after manual credit_pack paid")
	require.NoError(t, svc.MarkOrderPaid(ctx, nil, order2.ID))
	assert.Equal(t, int64(900), balance(), "repeated manual mark-paid must not grant again")

	// 3) Spend 100 (FEFO consumes from order1's lot) then refund order1:
	// only the unconsumed 350 is revoked (consumed 100 is not clawed back).
	_, err = st.quotaSvc.CreditSpend(ctx, quota.CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 100, IdemKey: "spend-wire-1",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(800), balance())

	ch.events["refund1"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_wire_refund1", Type: domain.EventRefundCreated,
		OrderID: order1.ID,
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("refund1")}))
	got, _, err = repo.GetOrder(ctx, order1.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderRefunded, got.Status)
	assert.Equal(t, int64(800)-350, balance(), "unconsumed 350 revoked, consumed 100 not clawed back")
	assertPlanUntouched("after credit_pack refund")

	// Duplicate refund events (same and different id) are idempotent.
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("refund1")}))
	ch.events["refund1dup"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_wire_refund1_dup", Type: domain.EventRefundCreated,
		OrderID: order1.ID,
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("refund1dup")}))
	assert.Equal(t, int64(450), balance())
	assertPlanUntouched("after duplicate credit_pack refund")

	var lots int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM quota_credit_lot WHERE workspace_id=$1 AND ref_id=$2`, ws, order1.ID).Scan(&lots))
	assert.Equal(t, 1, lots, "duplicate refund must not duplicate lots/revocations")

	// 4) Refund order2 revokes its remaining 450.
	ch.events["refund2"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_wire_refund2", Type: domain.EventRefundCreated,
		OrderID: order2.ID,
	}
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("refund2")}))
	assert.Zero(t, balance())
	assertPlanUntouched("after refunding second pack")

	rec, err := st.quotaSvc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.True(t, rec.OK, "wallet ledger/lot reconciliation: %+v", rec.Mismatches)
}

func TestCreditPackWiring_FailedGrantRollsBackAndRetriesDB(t *testing.T) {
	pool := walletWiringScratchPool(t)
	ctx := context.Background()
	repo := billingpg.New(pool)

	uid, ws := uuid.NewString(), uuid.NewString()
	_, err := pool.Exec(ctx, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, uid, uid[:8]+"@walletfail.test")
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO workspace (id, slug, name, plan_code, created_by) VALUES ($1, $2, 'walletfail', 'pro', $3)`,
		ws, "wf-"+ws[:12], uid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ('pack_450', '450 任务积分包', '{"price_one_time_cents":1900,"tasks_monthly":450}'::jsonb, 3, 'USD')
		ON CONFLICT (code) DO NOTHING`)
	require.NoError(t, err)

	log := slog.Default()
	st := &fullState{
		a:   &App{log: log},
		now: func() time.Time { return time.Now().UTC() },
		opts: FullOptions{Billing: BillingOptions{
			Currency: "USD",
			PlanCatalog: billingapp.CatalogOptions{Offers: map[string]billingapp.OfferSpec{
				"pack_450": {Purpose: billingapp.OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 450},
			}},
		}},
		quotaSvc: quota.NewService(pool),
	}

	baseHooks := st.billingHooks()
	attempt := 0
	hooks := baseHooks
	hooks.OnOrderPaidTx = func(ctx context.Context, tx pgx.Tx, o domain.Order) error {
		if err := baseHooks.OnOrderPaidTx(ctx, tx, o); err != nil {
			return err
		}
		attempt++
		if attempt == 1 {
			return errors.New("injected failure after wallet grant")
		}
		return nil
	}

	events := map[string]domain.PaymentEvent{}
	ch := &wiringChannel{events: events}
	reg := billingapp.NewChannelRegistry()
	reg.Register(ch)
	svc := billingapp.NewBillingService(repo, reg, billingapp.Config{Currency: "USD"}, hooks, nil, st.now, log)

	order, err := repo.CreateOrder(ctx, domain.Order{
		WorkspaceID: ws, UserID: uid, PlanCode: "pack_450",
		Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeCreditPack,
		AmountCents: 1900, Currency: "USD", Channel: "stripe", Status: domain.OrderPending,
	})
	require.NoError(t, err)
	events["pay"] = domain.PaymentEvent{
		Channel: "stripe", ChannelEventID: "evt_wire_fault_1", Type: domain.EventCheckoutCompleted,
		OrderID: order.ID, AmountCents: 1900, Currency: "USD",
	}

	require.Error(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("pay")}))
	got, _, err := repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderPending, got.Status, "order CAS rolls back with wallet failure")
	var lots, entries int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_lot WHERE workspace_id=$1`, ws).Scan(&lots))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_entry WHERE workspace_id=$1`, ws).Scan(&entries))
	assert.Zero(t, lots, "no lot after rollback")
	assert.Zero(t, entries, "no ledger entry after rollback")
	bal, err := st.quotaSvc.CreditBalance(ctx, ws, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.Zero(t, bal.Available, "no balance after rollback")
	var proc string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_wire_fault_1'`).Scan(&proc))
	assert.Equal(t, "error", proc)

	// Same channel_event_id redelivery reopens the event and grants once.
	require.NoError(t, svc.HandleWebhook(ctx, "stripe", billingapp.WebhookRequest{Body: []byte("pay")}))
	got, _, err = repo.GetOrder(ctx, order.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.OrderPaid, got.Status)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_lot WHERE workspace_id=$1`, ws).Scan(&lots))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM quota_credit_entry WHERE workspace_id=$1`, ws).Scan(&entries))
	assert.Equal(t, 1, lots, "wallet granted exactly once")
	assert.Equal(t, 1, entries, "one grant ledger entry")
	bal, err = st.quotaSvc.CreditBalance(ctx, ws, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.Equal(t, int64(450), bal.Available)
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event WHERE channel='stripe' AND channel_event_id='evt_wire_fault_1'`).Scan(&proc))
	assert.Equal(t, "processed", proc)
}
