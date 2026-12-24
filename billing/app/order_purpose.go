package app

import (
	"context"
	"fmt"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

// ErrCreditPackFulfillmentUnsupported is returned by payment/redemption paths
// that would fulfill a credit_pack order while no transactional OnOrderPaidTx /
// OnOrderRefundedTx wallet hook is wired. In the full profile the composition
// layer wires those hooks to the quota credit wallet (app/wallet_wiring.go), so
// credit_pack orders grant wallet credits on payment and revoke unspent credits
// on refund. Returning this error before any mutation keeps the order state and
// the workspace plan/subscription untouched (no silent paid-without-entitlement).
// It is a webx.Error so HTTP surfaces answer a stable, observable 503 instead
// of an opaque 500 when a product mounts billing without wallet fulfillment.
var ErrCreditPackFulfillmentUnsupported = webx.NewError(503, "E_NOT_CONFIGURED", "billing: credit_pack fulfillment is not configured")

// checkoutPurpose maps a checkout interval to the persisted order purpose.
// Subscription intervals are subscription orders; a one-time offer is a credit
// pack (metered overage never goes through CreateCheckout; InsertOverageOrder
// writes metered_overage explicitly).
func checkoutPurpose(interval domain.BillingInterval) (domain.OrderPurpose, error) {
	switch interval {
	case domain.IntervalMonthly, domain.IntervalYearly:
		return domain.OrderPurposeSubscription, nil
	case domain.IntervalOneTime:
		return domain.OrderPurposeCreditPack, nil
	default:
		return "", webx.NewValidation(fmt.Sprintf("unsupported billing interval: %s", interval))
	}
}

func validateOrderPurpose(order domain.Order) error {
	if !order.Purpose.Valid() {
		return fmt.Errorf("%w: %q", domain.ErrInvalidOrderPurpose, order.Purpose)
	}
	return nil
}

func isSubscriptionInterval(interval domain.BillingInterval) bool {
	return interval == domain.IntervalMonthly || interval == domain.IntervalYearly
}

func orderMetadataString(order domain.Order, key string) string {
	if order.Metadata == nil {
		return ""
	}
	if v, ok := order.Metadata[key].(string); ok {
		return v
	}
	return ""
}

// orderRefundReader is the read surface subscriptionRefundMatches needs. Both
// the normal Repo and the transaction-scoped OrderTxRepo implement it, so the
// refund match check runs on the same transaction as the order CAS.
type orderRefundReader interface {
	GetWorkspaceSubscription(ctx context.Context, workspaceID string) (ref string, ok bool, err error)
	GetWorkspacePlan(ctx context.Context, workspaceID string) (string, error)
	ListOrdersByWorkspace(ctx context.Context, workspaceID string, limit int) ([]domain.Order, error)
}

// subscriptionRefundMatches decides (best effort) whether the workspace's
// current subscription still belongs to the refunded order before a refund
// downgrades the plan to free. A refund of an old subscription must never
// cancel a newer subscription the workspace has since moved to.
//
// Evidence order: explicit event subscription ref; order metadata
// subscription_ref (when present); order channel_ref (equal to the stable
// subscription ref for channels like PayPal); latest paid subscription order;
// and finally the workspace plan code matching the order plan (legacy rows
// without a recorded subscription reference).
func (s *BillingService) subscriptionRefundMatches(ctx context.Context, reader orderRefundReader, order domain.Order, event domain.PaymentEvent) (matched bool, currentSub string, err error) {
	curSub, ok, err := reader.GetWorkspaceSubscription(ctx, order.WorkspaceID)
	if err != nil {
		return false, "", err
	}
	if !ok {
		curSub = ""
	}

	if curSub == "" {
		plan, err := reader.GetWorkspacePlan(ctx, order.WorkspaceID)
		if err != nil {
			return false, "", err
		}
		return plan == order.PlanCode, "", nil
	}
	// A refund of an old order must not downgrade a workspace that has since
	// moved to a different (typically higher) plan, even when the channel
	// reuses the same subscription reference for the upgrade.
	plan, err := reader.GetWorkspacePlan(ctx, order.WorkspaceID)
	if err != nil {
		return false, "", err
	}
	planMatches := plan == order.PlanCode
	if event.SubscriptionRef != "" {
		return event.SubscriptionRef == curSub && planMatches, curSub, nil
	}
	if metaSub := orderMetadataString(order, "subscription_ref"); metaSub != "" {
		return metaSub == curSub && planMatches, curSub, nil
	}
	if order.ChannelRef != "" && order.ChannelRef == curSub {
		return planMatches, curSub, nil
	}
	orders, lerr := reader.ListOrdersByWorkspace(ctx, order.WorkspaceID, 20)
	if lerr != nil {
		return false, "", lerr
	}
	for _, o := range orders {
		if o.Status == domain.OrderPaid && o.Purpose == domain.OrderPurposeSubscription {
			return o.ID == order.ID && planMatches, curSub, nil
		}
	}
	return planMatches, curSub, nil
}
