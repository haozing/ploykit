package pgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/pg"
)

type Repo struct {
	pool *pgxpool.Pool
}

var _ app.Repo = (*Repo)(nil)

var (
	_ app.PaymentEventClaimer        = (*Repo)(nil)
	_ app.OrderBySubscriptionFinder  = (*Repo)(nil)
	_ app.OrderSubscriptionRefSetter = (*Repo)(nil)
	_ app.SubscriptionTxRepo         = (*Repo)(nil)
)

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

func mapErr(err error) error {
	return pg.AsDuplicate(err, app.ErrDuplicate)
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

const orderCols = `id, workspace_id, user_id, plan_code, interval, purpose, amount_cents, currency,
	channel, status, channel_ref, paid_at, canceled_at, refunded_at, created_at, metadata`

func scanOrder(row pgx.Row) (domain.Order, error) {
	var o domain.Order
	var channelRef *string
	var metaRaw []byte
	err := row.Scan(&o.ID, &o.WorkspaceID, &o.UserID, &o.PlanCode, &o.Interval, &o.Purpose,
		&o.AmountCents, &o.Currency, &o.Channel, &o.Status, &channelRef,
		&o.PaidAt, &o.CanceledAt, &o.RefundedAt, &o.CreatedAt, &metaRaw)
	if channelRef != nil {
		o.ChannelRef = *channelRef
	}
	if err == nil && len(metaRaw) > 0 {
		_ = json.Unmarshal(metaRaw, &o.Metadata)
	}
	return o, err
}

func requireOrderPurpose(p domain.OrderPurpose) error {
	if !p.Valid() {
		return fmt.Errorf("%w: %q", domain.ErrInvalidOrderPurpose, p)
	}
	return nil
}

func (r *Repo) CreateOrder(ctx context.Context, o domain.Order) (domain.Order, error) {
	if err := requireOrderPurpose(o.Purpose); err != nil {
		return domain.Order{}, err
	}
	created, err := scanOrder(r.pool.QueryRow(ctx, `
		INSERT INTO "order" (workspace_id, user_id, plan_code, interval, purpose, amount_cents, currency, channel, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+orderCols,
		o.WorkspaceID, o.UserID, o.PlanCode, o.Interval, o.Purpose, o.AmountCents, o.Currency, o.Channel, o.Status))
	return created, mapErr(err)
}

func (r *Repo) GetOrder(ctx context.Context, id string) (domain.Order, bool, error) {
	o, err := scanOrder(r.pool.QueryRow(ctx, `SELECT `+orderCols+` FROM "order" WHERE id = $1`, id))
	if isNoRows(err) {
		return domain.Order{}, false, nil
	}
	if err != nil {
		return domain.Order{}, false, mapErr(err)
	}
	return o, true, nil
}

func (r *Repo) ListOrdersByWorkspace(ctx context.Context, workspaceID string, limit int) ([]domain.Order, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+orderCols+` FROM "order"
		WHERE workspace_id = $1 ORDER BY created_at DESC LIMIT $2`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (r *Repo) UpdateOrderStatus(ctx context.Context, id string, from, to domain.OrderStatus, now time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE "order" SET status = $3, updated_at = $4,
			paid_at = CASE WHEN $3 = 'paid' THEN $4 ELSE paid_at END,
			canceled_at = CASE WHEN $3 = 'canceled' THEN $4 ELSE canceled_at END,
			refunded_at = CASE WHEN $3 = 'refunded' THEN $4 ELSE refunded_at END
		WHERE id = $1 AND status = $2`,
		id, from, to, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrStatusConflict
	}
	return nil
}

// CancelOrder is the cancel-flavored UpdateOrderStatus that also stamps
// canceled_by (migration 051): 'user' / 'admin' for the human cancel paths,
// 'expiry' for the abandoned-checkout sweep. canceled_by drives the revival
// rule — only 'expiry' rows may be revived by a late paid event
// (ReviveOrderAfterExpiry); NULL (pre-051 rows), 'user' and 'admin' are
// terminal. ErrStatusConflict when the from-status does not match.
func (r *Repo) CancelOrder(ctx context.Context, id string, from domain.OrderStatus, canceledBy string, now time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE "order" SET status = 'canceled', canceled_at = $4, canceled_by = $3, updated_at = $4
		WHERE id = $1 AND status = $2`,
		id, from, canceledBy, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrStatusConflict
	}
	return nil
}

// ReviveOrderAfterExpiry performs the single sanctioned exit from canceled:
// canceled → paid, and only when canceled_by = 'expiry' (the abandoned-checkout
// sweep). A payment that actually arrived must beat the sweeper's guess — the
// money is real even if the webhook was late. canceled_by in ('user','admin')
// or NULL (pre-051 rows: provenance unknown) leaves the row untouched; the
// caller then keeps the "ignore paid event on canceled order" behavior.
// Returns false when no row was revived.
func (r *Repo) ReviveOrderAfterExpiry(ctx context.Context, id string, now time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE "order"
		SET status = 'paid', paid_at = $2, canceled_by = NULL, updated_at = $2
		WHERE id = $1 AND status = 'canceled' AND canceled_by = 'expiry'`,
		id, now)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *Repo) SetOrderChannelRefAndExpiry(ctx context.Context, id, channelRef string, expiresAt time.Time) error {
	var exp any
	if !expiresAt.IsZero() {
		exp = expiresAt
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE "order" SET channel_ref = $2, expires_at = $3, updated_at = now() WHERE id = $1`,
		id, channelRef, exp)
	return mapErr(err)
}

func (r *Repo) FailOrder(ctx context.Context, o domain.Order, e domain.PaymentEvent, emit func(pgx.Tx) error, now time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE "order" SET status = 'failed', updated_at = $3
		WHERE id = $1 AND status = $2`,
		o.ID, domain.OrderPending, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrStatusConflict
	}
	if emit != nil {
		if err := emit(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payment_event SET process_status = 'processed', process_error = NULL, processed_at = now()
		WHERE channel = $1 AND channel_event_id = $2`, e.Channel, e.ChannelEventID); err != nil {
		return mapErr(err)
	}
	return tx.Commit(ctx)
}

func (r *Repo) PayOrder(ctx context.Context, id string, emit func(pgx.Tx) error, now time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE "order" SET status = 'paid', updated_at = $3, paid_at = $3
		WHERE id = $1 AND status = $2`,
		id, domain.OrderPending, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrStatusConflict
	}
	if emit != nil {
		if err := emit(tx); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *Repo) FindOrderByChannelRef(ctx context.Context, channel, channelRef string) (domain.Order, bool, error) {
	o, err := scanOrder(r.pool.QueryRow(ctx, `
		SELECT `+orderCols+` FROM "order" WHERE channel = $1 AND channel_ref = $2`, channel, channelRef))
	if isNoRows(err) {
		return domain.Order{}, false, nil
	}
	if err != nil {
		return domain.Order{}, false, mapErr(err)
	}
	return o, true, nil
}

func (r *Repo) SetOrderPaymentIntentRef(ctx context.Context, orderID, paymentIntentRef string) error {
	// Keep the scalar payment_intent for readers of the latest anchor AND
	// append to payment_intents so earlier renewal sale/PI ids stay
	// resolvable (refunds of an older renewal period must still find the
	// order instead of being lost when a newer renewal overwrites the slot).
	_, err := r.pool.Exec(ctx, `
		UPDATE "order"
		SET metadata = jsonb_set(
		        jsonb_set(COALESCE(metadata, '{}'::jsonb), '{payment_intent}', to_jsonb($2::text), true),
		        '{payment_intents}',
		        CASE WHEN COALESCE(metadata->'payment_intents', '[]'::jsonb) @> to_jsonb($2::text)
		             THEN COALESCE(metadata->'payment_intents', '[]'::jsonb)
		             ELSE COALESCE(metadata->'payment_intents', '[]'::jsonb) || to_jsonb($2::text)
		        END,
		        true),
		    updated_at = now()
		WHERE id = $1`, orderID, paymentIntentRef)
	return mapErr(err)
}

func (r *Repo) FindOrderByPaymentIntent(ctx context.Context, paymentIntentRef string) (domain.Order, bool, error) {
	o, err := scanOrder(r.pool.QueryRow(ctx, `
		SELECT `+orderCols+` FROM "order"
		WHERE metadata->>'payment_intent' = $1
		   OR metadata->'payment_intents' @> to_jsonb($1::text)
		ORDER BY created_at DESC
		LIMIT 1`, paymentIntentRef))
	if isNoRows(err) {
		return domain.Order{}, false, nil
	}
	if err != nil {
		return domain.Order{}, false, mapErr(err)
	}
	return o, true, nil
}

func (r *Repo) SetOrderSubscriptionRef(ctx context.Context, orderID, subscriptionRef string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE "order"
		SET metadata = jsonb_set(COALESCE(metadata, '{}'::jsonb), '{subscription_ref}', to_jsonb($2::text), true),
		    updated_at = now()
		WHERE id = $1`, orderID, subscriptionRef)
	return mapErr(err)
}

func (r *Repo) FindOrderBySubscriptionRef(ctx context.Context, subscriptionRef string) (domain.Order, bool, error) {
	o, err := scanOrder(r.pool.QueryRow(ctx, `
		SELECT `+orderCols+` FROM "order"
		WHERE metadata->>'subscription_ref' = $1
		ORDER BY created_at DESC
		LIMIT 1`, subscriptionRef))
	if isNoRows(err) {
		return domain.Order{}, false, nil
	}
	if err != nil {
		return domain.Order{}, false, mapErr(err)
	}
	return o, true, nil
}

func (r *Repo) InsertPaymentEvent(ctx context.Context, e domain.PaymentEvent) (bool, error) {
	state, err := r.ClaimPaymentEvent(ctx, e)
	if err != nil {
		return false, err
	}
	return state == app.PaymentEventClaimed, nil
}

// ClaimPaymentEvent implements the atomic payment-event claim: a row is
// claimable when it is new, when its previous processing failed ('error'), or
// when an earlier process died mid-processing and left it in 'received' past
// the stale window. 'processed' rows and fresh 'received' rows (a concurrent
// in-flight delivery) are not claimable; the caller distinguishes duplicate
// (ack 200) from in-flight (retry). Reviving a row refreshes created_at so it
// also serves as the claim timestamp — two racing retries cannot both claim
// the same stale row.
func (r *Repo) ClaimPaymentEvent(ctx context.Context, e domain.PaymentEvent) (app.PaymentEventClaimState, error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO payment_event (channel, channel_event_id, event_type, order_id, payload)
		VALUES ($1, $2, $3, NULLIF($4, '')::uuid, COALESCE($5, '{}'::jsonb))
		ON CONFLICT (channel, channel_event_id)
		DO UPDATE SET process_status = 'received', process_error = NULL, processed_at = NULL, created_at = now()
		WHERE payment_event.process_status = 'error'
		   OR (payment_event.process_status = 'received'
		       AND payment_event.created_at < now() - interval '5 minutes')`,
		e.Channel, e.ChannelEventID, e.Type, e.OrderID, e.Payload)
	if err != nil {
		return 0, mapErr(err)
	}
	if tag.RowsAffected() > 0 {
		return app.PaymentEventClaimed, nil
	}
	var status string
	err = r.pool.QueryRow(ctx, `
		SELECT process_status FROM payment_event
		WHERE channel = $1 AND channel_event_id = $2`, e.Channel, e.ChannelEventID).Scan(&status)
	if isNoRows(err) {
		// Row vanished between the upsert and the read; ask for a retry.
		return app.PaymentEventInFlight, nil
	}
	if err != nil {
		return 0, mapErr(err)
	}
	if status == "received" {
		return app.PaymentEventInFlight, nil
	}
	return app.PaymentEventDuplicate, nil
}

func (r *Repo) MarkEventProcessed(ctx context.Context, channel, channelEventID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE payment_event SET process_status = 'processed', process_error = NULL, processed_at = now()
		WHERE channel = $1 AND channel_event_id = $2`, channel, channelEventID)
	return mapErr(err)
}

func (r *Repo) MarkEventError(ctx context.Context, channel, channelEventID, processErr string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE payment_event SET process_status = 'error', process_error = $3, processed_at = NULL
		WHERE channel = $1 AND channel_event_id = $2`, channel, channelEventID, processErr)
	return mapErr(err)
}

func (r *Repo) ListPlans(ctx context.Context) ([]domain.Plan, error) {
	rows, err := r.pool.Query(ctx, `SELECT code, name, limits, sort_no, currency FROM plan ORDER BY sort_no`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Plan{}
	for rows.Next() {
		var p domain.Plan
		var limitsRaw []byte
		if err := rows.Scan(&p.Code, &p.Name, &limitsRaw, &p.SortNo, &p.Currency); err != nil {
			return nil, err
		}
		p.Limits = make(map[string]int)
		parsed, perr := app.ParsePlanLimits(limitsRaw)
		if perr != nil {
			return nil, perr
		}
		p.Limits = parsed
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repo) GetPlan(ctx context.Context, code string) (domain.Plan, bool, error) {
	var p domain.Plan
	var limitsRaw []byte
	err := r.pool.QueryRow(ctx, `SELECT code, name, limits, sort_no, currency FROM plan WHERE code = $1`, code).
		Scan(&p.Code, &p.Name, &limitsRaw, &p.SortNo, &p.Currency)
	if isNoRows(err) {
		return domain.Plan{}, false, nil
	}
	if err != nil {
		return domain.Plan{}, false, mapErr(err)
	}
	p.Limits, err = app.ParsePlanLimits(limitsRaw)
	if err != nil {
		return domain.Plan{}, false, err
	}
	return p, true, nil
}

func (r *Repo) ChangeWorkspacePlan(ctx context.Context, workspaceID, toPlan, actor, reason string, now time.Time, inTx func(pgx.Tx, string) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var from string
	if err := tx.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id = $1 FOR UPDATE`, workspaceID).Scan(&from); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE workspace SET plan_code = $2, updated_at = $3 WHERE id = $1`,
		workspaceID, toPlan, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO subscription_event (workspace_id, from_plan, to_plan, reason, actor)
		VALUES ($1, $2, $3, $4, $5)`, workspaceID, from, toPlan, reason, actor); err != nil {
		return err
	}
	if inTx != nil {
		if err := inTx(tx, from); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *Repo) AdminChangeWorkspacePlan(ctx context.Context, workspaceID, toPlan, actor, reason string, now time.Time, inTx func(pgx.Tx, string) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var from string
	if err := tx.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id = $1 FOR UPDATE`, workspaceID).Scan(&from); err != nil {
		return err
	}
	// Manual admin override: the granted plan is perpetual and detached from
	// any prior channel subscription/cancel bookkeeping so the expiry worker
	// cannot later downgrade it to free.
	if _, err := tx.Exec(ctx, `
		UPDATE workspace
		SET plan_code = $2, plan_expires_at = NULL, subscription_ref = NULL,
		    cancel_requested_at = NULL, updated_at = $3
		WHERE id = $1`, workspaceID, toPlan, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO subscription_event (workspace_id, from_plan, to_plan, reason, actor)
		VALUES ($1, $2, $3, $4, $5)`, workspaceID, from, toPlan, reason, actor); err != nil {
		return err
	}
	if inTx != nil {
		if err := inTx(tx, from); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ApplySubscriptionTx implements app.SubscriptionTxRepo: one transaction locks
// the workspace row FOR UPDATE and applies the plan change (with
// subscription_event + the transactional OnPlanChangedTx callback), the
// subscription ref / expiry update, the cancel-flag clear and the payment_event
// processed marker together. Any error rolls everything back so a redelivery
// re-runs the whole transition instead of accumulating half-applied state.
func (r *Repo) ApplySubscriptionTx(ctx context.Context, workspaceID string, now time.Time, opts app.SubscriptionTxOpts, onPlanChangedTx func(tx pgx.Tx, fromPlan, toPlan string) error) (app.SubscriptionTxResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return app.SubscriptionTxResult{}, err
	}
	defer tx.Rollback(ctx)

	var from string
	if err := tx.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id = $1 FOR UPDATE`, workspaceID).Scan(&from); err != nil {
		if isNoRows(err) {
			return app.SubscriptionTxResult{}, fmt.Errorf("apply subscription: workspace not found: %s", workspaceID)
		}
		return app.SubscriptionTxResult{}, mapErr(err)
	}
	to := opts.TargetPlan
	if to == "" && opts.UpgradeFromOrderID != "" && from == "free" {
		var orderPlan string
		err := tx.QueryRow(ctx, `SELECT plan_code FROM "order" WHERE id = $1`, opts.UpgradeFromOrderID).Scan(&orderPlan)
		if err != nil && !isNoRows(err) {
			return app.SubscriptionTxResult{}, mapErr(err)
		}
		if err == nil && orderPlan != "" && orderPlan != from {
			to = orderPlan
		}
	}
	if to == "" {
		to = from
	}
	res := app.SubscriptionTxResult{FromPlan: from, ToPlan: to, Changed: to != from}
	if res.Changed {
		if _, err := tx.Exec(ctx, `UPDATE workspace SET plan_code = $2, updated_at = $3 WHERE id = $1`,
			workspaceID, to, now); err != nil {
			return app.SubscriptionTxResult{}, mapErr(err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO subscription_event (workspace_id, from_plan, to_plan, reason, actor)
			VALUES ($1, $2, $3, $4, $5)`, workspaceID, from, to, opts.Reason, opts.Actor); err != nil {
			return app.SubscriptionTxResult{}, mapErr(err)
		}
		if onPlanChangedTx != nil {
			if err := onPlanChangedTx(tx, from, to); err != nil {
				return app.SubscriptionTxResult{}, err
			}
		}
	}

	var exp any
	if opts.SubscriptionRef != "" {
		exp = opts.ExpiresAt
	}
	tag, err := tx.Exec(ctx, `
		UPDATE workspace
		SET subscription_ref = NULLIF($2, ''), plan_expires_at = $3, updated_at = $4
		WHERE id = $1`, workspaceID, opts.SubscriptionRef, exp, now)
	if err != nil {
		return app.SubscriptionTxResult{}, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return app.SubscriptionTxResult{}, fmt.Errorf("apply subscription: workspace not found: %s", workspaceID)
	}
	if opts.ClearCancelRequested {
		if _, err := tx.Exec(ctx, `UPDATE workspace SET cancel_requested_at = NULL WHERE id = $1`, workspaceID); err != nil {
			return app.SubscriptionTxResult{}, mapErr(err)
		}
	}
	if err := markEventProcessedTx(ctx, tx, opts.Event); err != nil {
		return app.SubscriptionTxResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.SubscriptionTxResult{}, err
	}
	return res, nil
}

func (r *Repo) GetWorkspacePlan(ctx context.Context, workspaceID string) (string, error) {
	var plan string
	err := r.pool.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id = $1`, workspaceID).Scan(&plan)
	if isNoRows(err) {
		return "free", nil
	}
	if err != nil {

		return "", mapErr(err)
	}
	return plan, nil
}

func (r *Repo) SetWorkspaceSubscription(ctx context.Context, workspaceID, subscriptionRef string, expiresAt, now time.Time) error {
	var exp any
	if subscriptionRef != "" {
		exp = expiresAt
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE workspace
		SET subscription_ref = NULLIF($2, ''), plan_expires_at = $3, updated_at = $4
		WHERE id = $1`,
		workspaceID, subscriptionRef, exp, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("set workspace subscription: workspace not found: %s", workspaceID)
	}
	return nil
}

func (r *Repo) GetWorkspaceSubscription(ctx context.Context, workspaceID string) (string, bool, error) {
	var ref *string
	err := r.pool.QueryRow(ctx,
		`SELECT subscription_ref FROM workspace WHERE id = $1`, workspaceID).Scan(&ref)
	if isNoRows(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, mapErr(err)
	}
	if ref == nil {
		return "", true, nil
	}
	return *ref, true, nil
}

func (r *Repo) FindWorkspaceBySubscription(ctx context.Context, subscriptionRef string) (string, string, bool, error) {
	var wsID, planCode string
	err := r.pool.QueryRow(ctx,
		`SELECT id, plan_code FROM workspace WHERE subscription_ref = $1`, subscriptionRef).Scan(&wsID, &planCode)
	if isNoRows(err) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, mapErr(err)
	}
	return wsID, planCode, true, nil
}

// ---- LC-4 self-serve cancel bookkeeping (migration 053) ----

func (r *Repo) SetWorkspaceCancelRequested(ctx context.Context, workspaceID string, now time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE workspace SET cancel_requested_at = $2, updated_at = $3 WHERE id = $1`,
		workspaceID, now, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("set workspace cancel requested: workspace not found: %s", workspaceID)
	}
	return nil
}

func (r *Repo) GetWorkspaceCancelRequested(ctx context.Context, workspaceID string) (time.Time, bool, error) {
	var at *time.Time
	err := r.pool.QueryRow(ctx,
		`SELECT cancel_requested_at FROM workspace WHERE id = $1`, workspaceID).Scan(&at)
	if isNoRows(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, mapErr(err)
	}
	if at == nil {
		return time.Time{}, false, nil
	}
	return *at, true, nil
}

// GetWorkspacePlanExpiry reads workspace.plan_expires_at (R5): the end of the
// currently paid period — the renews_at field of the subscription view. NULL
// (perpetual/manual plan) answers ok=false.
func (r *Repo) GetWorkspacePlanExpiry(ctx context.Context, workspaceID string) (time.Time, bool, error) {
	var at *time.Time
	err := r.pool.QueryRow(ctx,
		`SELECT plan_expires_at FROM workspace WHERE id = $1`, workspaceID).Scan(&at)
	if isNoRows(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, mapErr(err)
	}
	if at == nil {
		return time.Time{}, false, nil
	}
	return *at, true, nil
}

func (r *Repo) ClearWorkspaceCancelRequested(ctx context.Context, workspaceID string) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE workspace SET cancel_requested_at = NULL WHERE id = $1`, workspaceID)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

func (r *Repo) ListCancelRequestedWorkspaces(ctx context.Context, limit int) ([]app.CancelRequestView, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, cancel_requested_at, plan_code, COALESCE(subscription_ref, '')
		FROM workspace
		WHERE cancel_requested_at IS NOT NULL
		ORDER BY cancel_requested_at
		LIMIT $1`, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []app.CancelRequestView{}
	for rows.Next() {
		var v app.CancelRequestView
		if err := rows.Scan(&v.WorkspaceID, &v.RequestedAt, &v.PlanCode, &v.SubscriptionRef); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *Repo) LatestPaidOrderInterval(ctx context.Context, workspaceID string) (string, bool, error) {
	var interval string
	err := r.pool.QueryRow(ctx, `
		SELECT interval FROM "order"
		WHERE workspace_id = $1 AND status = 'paid' AND interval <> 'one_time'
		ORDER BY paid_at DESC NULLS LAST, created_at DESC
		LIMIT 1`, workspaceID).Scan(&interval)
	if isNoRows(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, mapErr(err)
	}
	return interval, true, nil
}

func (r *Repo) ExpireDueWorkspaces(ctx context.Context, now time.Time, limit int) ([]app.ExpiredWorkspace, error) {
	return r.ExpireDueWorkspacesWithHook(ctx, now, limit, nil)
}

// ExpireDueWorkspacesWithHook is ExpireDueWorkspaces with a transactional
// callback run per expired workspace before the batch commits (used to fire
// OnPlanChangedTx inside the same transaction as the downgrade).
func (r *Repo) ExpireDueWorkspacesWithHook(ctx context.Context, now time.Time, limit int, inTx func(tx pgx.Tx, workspaceID, from string) error) ([]app.ExpiredWorkspace, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT id, plan_code FROM workspace
		WHERE plan_expires_at IS NOT NULL AND plan_expires_at <= $1
		ORDER BY plan_expires_at
		LIMIT $2
		FOR UPDATE SKIP LOCKED`, now, limit)
	if err != nil {
		return nil, err
	}
	out := []app.ExpiredWorkspace{}
	for rows.Next() {
		var e app.ExpiredWorkspace
		if err := rows.Scan(&e.WorkspaceID, &e.FromPlan); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, e := range out {

		// LC-4: a period-end cancel request whose period ran out without a
		// renewal is resolved by this very sweep — clear the mark so the
		// admin cancel-requests queue only shows work still pending.
		if _, err := tx.Exec(ctx, `
			UPDATE workspace
			SET plan_code = 'free', plan_expires_at = NULL, cancel_requested_at = NULL, updated_at = $2
			WHERE id = $1`, e.WorkspaceID, now); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO subscription_event (workspace_id, from_plan, to_plan, reason, actor)
			VALUES ($1, $2, 'free', 'plan_expired', 'system:expiry_worker')`,
			e.WorkspaceID, e.FromPlan); err != nil {
			return nil, err
		}
		if inTx != nil {
			if err := inTx(tx, e.WorkspaceID, e.FromPlan); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// ExpireStaleOrders flips pending orders whose checkout session expired to
// canceled (F15 abandoned-checkout sweep), stamping canceled_by = 'expiry' so
// a late paid event can revive them (migration 051). The status literals
// 'pending'/'canceled' are same-source with domain.OrderPending /
// domain.OrderCanceled (an OrderStatus value cannot be interpolated into a SET
// clause without losing the natural-expression scan style used below). Single
// UPDATE with a locking subquery — atomic without an explicit tx; SKIP LOCKED
// keeps concurrent sweepers from fighting over rows. The caller chooses the
// cutoff (repo semantics stay `expires_at <= $1`); the worker passes
// now-orderSweepGrace so in-flight webhook retries get a grace window.
func (r *Repo) ExpireStaleOrders(ctx context.Context, now time.Time, limit int) ([]app.ExpiredOrder, error) {
	rows, err := r.pool.Query(ctx, `
		UPDATE "order" SET status = 'canceled', canceled_at = $1, canceled_by = 'expiry', updated_at = now()
		WHERE id IN (
			SELECT id FROM "order"
			WHERE status = 'pending' AND expires_at IS NOT NULL AND expires_at <= $1
			ORDER BY expires_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, workspace_id`, now, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []app.ExpiredOrder{}
	for rows.Next() {
		var e app.ExpiredOrder
		if err := rows.Scan(&e.ID, &e.WorkspaceID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *Repo) InsertOverageOrder(ctx context.Context, o domain.Order) (domain.Order, bool, error) {
	if o.Purpose != domain.OrderPurposeMeteredOverage {
		return domain.Order{}, false, fmt.Errorf("%w: overage order requires purpose %q, got %q",
			domain.ErrInvalidOrderPurpose, domain.OrderPurposeMeteredOverage, o.Purpose)
	}
	meta := o.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	created, err := scanOrder(r.pool.QueryRow(ctx, `
		INSERT INTO "order" (workspace_id, user_id, plan_code, interval, purpose, amount_cents, currency, channel, status, metadata)
		VALUES ($1,
		        (SELECT created_by FROM workspace WHERE id = $1),
		        (SELECT plan_code FROM workspace WHERE id = $1),
		        $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (workspace_id, (metadata->>'overage_period'))
		  WHERE metadata->>'overage_period' IS NOT NULL
		DO NOTHING
		RETURNING `+orderCols,
		o.WorkspaceID, o.Interval, o.Purpose, o.AmountCents, o.Currency, o.Channel, o.Status, meta))
	if isNoRows(err) {
		return domain.Order{}, false, nil
	}
	if err != nil {
		return domain.Order{}, false, mapErr(err)
	}
	return created, true, nil
}

func (r *Repo) ListMeteredWorkspaces(ctx context.Context, period, afterID string, limit int) ([]app.MeteredWorkspace, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT w.id, w.plan_code, p.limits, w.plan_expires_at
		FROM workspace w JOIN plan p ON p.code = w.plan_code
		WHERE w.plan_code <> 'free'
		  AND EXISTS (SELECT 1 FROM jsonb_object_keys(p.limits) AS k
		              WHERE k LIKE 'metered\_%\_unit\_cents')
		  AND (NULLIF($1, '')::uuid IS NULL OR w.id > NULLIF($1, '')::uuid)
		  AND NOT EXISTS (
		      SELECT 1 FROM "order" o
		      WHERE o.workspace_id = w.id
		        AND o.purpose = 'metered_overage'
		        AND o.metadata->>'overage_period' = $2)
		ORDER BY w.id
		LIMIT $3`, afterID, period, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []app.MeteredWorkspace{}
	for rows.Next() {
		var m app.MeteredWorkspace
		var limitsRaw []byte
		if err := rows.Scan(&m.WorkspaceID, &m.PlanCode, &limitsRaw, &m.PlanExpiresAt); err != nil {
			return nil, err
		}
		m.Limits, err = app.ParsePlanLimits(limitsRaw)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
