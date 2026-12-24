package pgrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
)

func scanOrderForUpdate(row pgx.Row) (domain.Order, string, error) {
	var o domain.Order
	var channelRef *string
	var metaRaw []byte
	var canceledBy *string
	err := row.Scan(&o.ID, &o.WorkspaceID, &o.UserID, &o.PlanCode, &o.Interval, &o.Purpose,
		&o.AmountCents, &o.Currency, &o.Channel, &o.Status, &channelRef,
		&o.PaidAt, &o.CanceledAt, &o.RefundedAt, &o.CreatedAt, &metaRaw, &canceledBy)
	if channelRef != nil {
		o.ChannelRef = *channelRef
	}
	if canceledBy != nil {
		// returned separately below
	}
	if err == nil && len(metaRaw) > 0 {
		_ = json.Unmarshal(metaRaw, &o.Metadata)
	}
	cb := ""
	if canceledBy != nil {
		cb = *canceledBy
	}
	return o, cb, err
}

func lockOrderForUpdate(ctx context.Context, tx pgx.Tx, orderID string) (domain.Order, string, error) {
	o, canceledBy, err := scanOrderForUpdate(tx.QueryRow(ctx, `
		SELECT `+orderCols+`, canceled_by FROM "order" WHERE id = $1 FOR UPDATE`, orderID))
	if isNoRows(err) {
		return domain.Order{}, "", fmt.Errorf("order not found: %s", orderID)
	}
	if err != nil {
		return domain.Order{}, "", mapErr(err)
	}
	return o, canceledBy, nil
}

func markEventProcessedTx(ctx context.Context, tx pgx.Tx, e *domain.PaymentEvent) error {
	if e == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `
		UPDATE payment_event SET process_status = 'processed', process_error = NULL, processed_at = now()
		WHERE channel = $1 AND channel_event_id = $2`, e.Channel, e.ChannelEventID)
	return mapErr(err)
}

func setPaymentIntentTx(ctx context.Context, tx pgx.Tx, orderID, paymentIntentRef string) error {
	_, err := tx.Exec(ctx, `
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

func setSubscriptionRefTx(ctx context.Context, tx pgx.Tx, orderID, subscriptionRef string) error {
	_, err := tx.Exec(ctx, `
		UPDATE "order"
		SET metadata = jsonb_set(COALESCE(metadata, '{}'::jsonb), '{subscription_ref}', to_jsonb($2::text), true),
		    updated_at = now()
		WHERE id = $1`, orderID, subscriptionRef)
	return mapErr(err)
}

// PayOrderTx implements the ADR 0020 §3 order transaction contract: lock order
// FOR UPDATE, pending/expiry-canceled -> paid CAS, fulfillment callback, and
// payment_event processed marker all commit or roll back together.
func (r *Repo) PayOrderTx(ctx context.Context, orderID string, now time.Time, opts app.OrderTxOpts, fulfill app.OrderFulfillFunc) (app.OrderTxResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return app.OrderTxResult{}, err
	}
	defer tx.Rollback(ctx)

	o, canceledBy, err := lockOrderForUpdate(ctx, tx, orderID)
	if err != nil {
		return app.OrderTxResult{}, err
	}
	res := app.OrderTxResult{}
	applied := false
	switch o.Status {
	case domain.OrderPending:
		tag, err := tx.Exec(ctx, `
			UPDATE "order" SET status = 'paid', paid_at = $2, updated_at = $2
			WHERE id = $1 AND status = 'pending'`, o.ID, now)
		if err != nil {
			return app.OrderTxResult{}, mapErr(err)
		}
		if tag.RowsAffected() == 1 {
			applied = true
			o.Status = domain.OrderPaid
			t := now
			o.PaidAt = &t
		} else {
			res.Ignored = true
		}
	case domain.OrderPaid:
		res.AlreadyPaid = true
	case domain.OrderCanceled:
		if canceledBy == "expiry" {
			tag, err := tx.Exec(ctx, `
				UPDATE "order"
				SET status = 'paid', paid_at = $2, canceled_by = NULL, updated_at = $2
				WHERE id = $1 AND status = 'canceled' AND canceled_by = 'expiry'`, o.ID, now)
			if err != nil {
				return app.OrderTxResult{}, mapErr(err)
			}
			if tag.RowsAffected() == 1 {
				applied = true
				res.Revived = true
				o.Status = domain.OrderPaid
				t := now
				o.PaidAt = &t
			} else {
				res.Ignored = true
			}
		} else {
			res.Ignored = true
		}
	case domain.OrderFailed:
		// The money is real even if an earlier failure was recorded (e.g. a
		// retryable Stripe payment attempt that later succeeded on the same
		// checkout session). Honor the late payment instead of silently
		// dropping it.
		tag, err := tx.Exec(ctx, `
			UPDATE "order" SET status = 'paid', paid_at = $2, updated_at = $2
			WHERE id = $1 AND status = 'failed'`, o.ID, now)
		if err != nil {
			return app.OrderTxResult{}, mapErr(err)
		}
		if tag.RowsAffected() == 1 {
			applied = true
			res.RevivedFromFailed = true
			o.Status = domain.OrderPaid
			t := now
			o.PaidAt = &t
		} else {
			res.Ignored = true
		}
	default:
		res.Ignored = true
	}

	if applied {
		if opts.PaymentIntentRef != "" {
			if err := setPaymentIntentTx(ctx, tx, o.ID, opts.PaymentIntentRef); err != nil {
				return app.OrderTxResult{}, err
			}
			if o.Metadata == nil {
				o.Metadata = map[string]any{}
			}
			o.Metadata["payment_intent"] = opts.PaymentIntentRef
		}
		if opts.SubscriptionRef != "" {
			if err := setSubscriptionRefTx(ctx, tx, o.ID, opts.SubscriptionRef); err != nil {
				return app.OrderTxResult{}, err
			}
			if o.Metadata == nil {
				o.Metadata = map[string]any{}
			}
			o.Metadata["subscription_ref"] = opts.SubscriptionRef
		}
		if fulfill != nil {
			if err := fulfill(tx, &txOrderRepo{tx: tx}, o); err != nil {
				return app.OrderTxResult{}, err
			}
		}
		res.Applied = true
	}
	if err := markEventProcessedTx(ctx, tx, opts.Event); err != nil {
		return app.OrderTxResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OrderTxResult{}, err
	}
	res.Order = o
	return res, nil
}

// RefundOrderTx implements the refund half of the ADR 0020 §3 transaction
// contract: paid -> refunded CAS + refund fulfillment + event processed in ONE
// transaction; duplicate refunds only mark the event processed.
func (r *Repo) RefundOrderTx(ctx context.Context, orderID string, now time.Time, opts app.OrderTxOpts, fulfill app.OrderFulfillFunc) (app.OrderTxResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return app.OrderTxResult{}, err
	}
	defer tx.Rollback(ctx)

	o, _, err := lockOrderForUpdate(ctx, tx, orderID)
	if err != nil {
		return app.OrderTxResult{}, err
	}
	res := app.OrderTxResult{}
	applied := false
	switch o.Status {
	case domain.OrderPending:
		// A refund overtook the payment event (out-of-order webhook delivery
		// or a retrying payment event). Consuming the refund now would mark it
		// processed while the pending order later turns paid and grants
		// entitlement that was already refunded. Abort without marking the
		// event so the channel's retry redelivers it once payment is applied.
		return app.OrderTxResult{}, app.ErrRefundBeforePayment
	case domain.OrderPaid:
		tag, err := tx.Exec(ctx, `
			UPDATE "order" SET status = 'refunded', refunded_at = $2, updated_at = $2
			WHERE id = $1 AND status = 'paid'`, o.ID, now)
		if err != nil {
			return app.OrderTxResult{}, mapErr(err)
		}
		if tag.RowsAffected() == 1 {
			applied = true
			o.Status = domain.OrderRefunded
			t := now
			o.RefundedAt = &t
		} else {
			res.Ignored = true
		}
	case domain.OrderRefunded:
		res.AlreadyRefunded = true
	default:
		res.Ignored = true
	}

	if applied {
		if fulfill != nil {
			if err := fulfill(tx, &txOrderRepo{tx: tx}, o); err != nil {
				return app.OrderTxResult{}, err
			}
		}
		res.Applied = true
	}
	if err := markEventProcessedTx(ctx, tx, opts.Event); err != nil {
		return app.OrderTxResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OrderTxResult{}, err
	}
	res.Order = o
	return res, nil
}

// txOrderRepo adapts pgx.Tx to the transaction-scoped repository surface used
// by order fulfillment callbacks. Every method runs on the transaction that
// already locked the order row.
type txOrderRepo struct {
	tx pgx.Tx
}

var _ app.OrderTxRepo = (*txOrderRepo)(nil)

func (t *txOrderRepo) GetWorkspacePlan(ctx context.Context, workspaceID string) (string, error) {
	var plan string
	err := t.tx.QueryRow(ctx, `SELECT plan_code FROM workspace WHERE id = $1`, workspaceID).Scan(&plan)
	if isNoRows(err) {
		return "free", nil
	}
	if err != nil {
		return "", mapErr(err)
	}
	return plan, nil
}

func (t *txOrderRepo) ChangeWorkspacePlan(ctx context.Context, workspaceID, toPlan, actor, reason string, now time.Time) (string, error) {
	var from string
	if err := t.tx.QueryRow(ctx,
		`SELECT plan_code FROM workspace WHERE id = $1 FOR UPDATE`, workspaceID).Scan(&from); err != nil {
		return "", err
	}
	if _, err := t.tx.Exec(ctx, `UPDATE workspace SET plan_code = $2, updated_at = $3 WHERE id = $1`,
		workspaceID, toPlan, now); err != nil {
		return "", err
	}
	if _, err := t.tx.Exec(ctx, `
		INSERT INTO subscription_event (workspace_id, from_plan, to_plan, reason, actor)
		VALUES ($1, $2, $3, $4, $5)`, workspaceID, from, toPlan, reason, actor); err != nil {
		return "", err
	}
	return from, nil
}

func (t *txOrderRepo) GetWorkspaceSubscription(ctx context.Context, workspaceID string) (string, bool, error) {
	var ref *string
	err := t.tx.QueryRow(ctx, `SELECT subscription_ref FROM workspace WHERE id = $1`, workspaceID).Scan(&ref)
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

func (t *txOrderRepo) SetWorkspaceSubscription(ctx context.Context, workspaceID, subscriptionRef string, expiresAt, now time.Time) error {
	var exp any
	if subscriptionRef != "" {
		exp = expiresAt
	}
	tag, err := t.tx.Exec(ctx, `
		UPDATE workspace
		SET subscription_ref = NULLIF($2, ''), plan_expires_at = $3, updated_at = $4
		WHERE id = $1`, workspaceID, subscriptionRef, exp, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("set workspace subscription: workspace not found: %s", workspaceID)
	}
	return nil
}

func (t *txOrderRepo) ClearWorkspaceCancelRequested(ctx context.Context, workspaceID string) error {
	_, err := t.tx.Exec(ctx, `UPDATE workspace SET cancel_requested_at = NULL WHERE id = $1`, workspaceID)
	return mapErr(err)
}

func (t *txOrderRepo) ListOrdersByWorkspace(ctx context.Context, workspaceID string, limit int) ([]domain.Order, error) {
	rows, err := t.tx.Query(ctx, `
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
