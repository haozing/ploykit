package domain

import "errors"

// OrderPurpose is the persisted commercial purpose of an order. It is the
// dispatch key for fulfillment/refund/manual-redemption paths; BillingInterval
// (monthly / yearly / one_time) describes the payment cadence only and must
// never be used to infer purpose (metered overage orders are one_time too).
type OrderPurpose string

const (
	// OrderPurposeSubscription is a recurring plan purchase/renewal driven by
	// ChangeWorkspacePlan and workspace subscription expiry.
	OrderPurposeSubscription OrderPurpose = "subscription"
	// OrderPurposeCreditPack is a one-time credit-pack purchase. It never
	// changes the workspace plan or subscription fields.
	OrderPurposeCreditPack OrderPurpose = "credit_pack"
	// OrderPurposeMeteredOverage is a metered-usage overage invoice; paying or
	// refunding it only moves order/event state.
	OrderPurposeMeteredOverage OrderPurpose = "metered_overage"
)

// Valid reports whether p is one of the three persisted purpose values.
func (p OrderPurpose) Valid() bool {
	switch p {
	case OrderPurposeSubscription, OrderPurposeCreditPack, OrderPurposeMeteredOverage:
		return true
	default:
		return false
	}
}

// ErrInvalidOrderPurpose is returned when an order is created or processed
// with an empty or unknown purpose. Creation paths must write the purpose
// explicitly; paths that receive legacy/malformed rows fail instead of guessing.
var ErrInvalidOrderPurpose = errors.New("invalid order purpose")
