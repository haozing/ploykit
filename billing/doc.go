// Package billing is the billing domain: plans, orders, subscriptions, and
// the channel-agnostic payment-event pipeline (event idempotency, amount
// reconciliation, order state machine, entitlement hooks) shared by every
// payment channel adapter under billing/adapters.
//
// # Adapter contract: the five laws
//
// Acceptance checklist for new channels, derived from the waffo post-mortem
// of the first non-Stripe channel integration,
// docs/plan-billing-channel-framework-2026-10-23.md §BC-4:
//
//  1. One money event per cycle: each billing cycle of the renewal lifecycle
//     produces only one EventSubscriptionRenewed, taken from the "money
//     arrived" event (waffo=payment_succeeded, stripe=invoice.paid,
//     paypal=PAYMENT.SALE.COMPLETED); cycle-roll notice events (such as
//     waffo subscription.renewed) must map to ignored.
//  2. First-period dedup: when the first payment triggers both an activation
//     and a payment event, only the activation event maps to
//     EventCheckoutCompleted (waffo detects this via periodNumber=1).
//  3. Stable subscription reference: SubscriptionRef = a channel-side
//     identifier that stays constant across cycles (stripe=subscription id,
//     waffo=orderId); the checkout session metadata must carry order_id and
//     the channel must echo it back (waffo passes orderMetadata through on
//     every event).
//  4. ChannelEventID is globally unique: the table idempotency key is the
//     (channel, channel_event_id) composite column with no event-type
//     dimension; when the channel-side idempotency key is a (type, id) pair
//     (waffo), both must be folded into the single ChannelEventID field
//     ("type:id").
//  5. Environment marker: events carrying mode: test|prod record it in
//     Payload and audit it; when the channel configures a mode, cross-
//     environment events are rejected outright (test callbacks never land on
//     production entitlements).
//
// Five-law contract amendments (2026-10-24 billing kernel fix #3, two
// renewal-path laws):
//
//  6. Renewal events anchor the PI: when a renewal event (EventSubscriptionRenewed)
//     carries an OrderID and a PaymentIntentRef, the kernel persists the PI
//     into order metadata (SetOrderPaymentIntentRef). Previously the
//     repository only stored a PI on checkout.completed, so renewal invoices
//     missed the anchor and later refund/failure events carrying only a PI
//     could not resolve the order. Channel adapters must therefore include a
//     PI on renewal events whenever possible.
//  7. Renewal amount reconciliation: when a renewal event carries an OrderID
//     and amount > 0, the kernel compares the charged amount/currency against
//     two baselines — the order snapshot and the current catalog price: a
//     match against either is a normal renewal (a price change synced to the
//     channel or a legacy-price renewal are both valid); when neither
//     matches, log.Error + audit billing.amount_mismatch; drift between the
//     catalog price and the order snapshot is audited separately as
//     billing.plan_price_drift to prompt the admin to SyncPrice. Both only
//     warn and never block an already-paid renewal (the money was charged,
//     entitlement follows the actual payment). Renewals with an empty OrderID
//     are unaffected.
package billing
