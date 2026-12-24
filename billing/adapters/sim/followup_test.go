package sim

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
)

func parseSimEvent(t *testing.T, ch app.PaymentChannel, body []byte) domain.PaymentEvent {
	t.Helper()
	header := map[string][]string{SignatureHeader: {SignBody(ch.(Signer).SigningSecret(), body)}}
	ev, err := ch.ParseWebhook(context.Background(), app.WebhookRequest{Header: header, Body: body})
	require.NoError(t, err)
	return ev
}

func TestSimStripe_RefundSharesPaymentIntentWithCheckout(t *testing.T) {
	ch := NewStripe(coreConfig{})
	checkout := buildStripeEvent(eventInput{
		eventType: "checkout.session.completed", orderID: "ord_abc", channelRef: "cs_sim_1",
		eventID: "e1", amount: "19.00", currency: "USD",
	})
	ev1 := parseSimEvent(t, ch, checkout)
	require.Equal(t, domain.EventCheckoutCompleted, ev1.Type)
	require.NotEmpty(t, ev1.PaymentIntentRef)

	refund := buildStripeEvent(eventInput{
		eventType: "charge.refunded", orderID: "ord_abc", channelRef: "cs_sim_1",
		eventID: "e2", amount: "19.00", currency: "USD",
	})
	ev2 := parseSimEvent(t, ch, refund)
	require.Equal(t, domain.EventRefundCreated, ev2.Type)
	assert.Equal(t, ev1.PaymentIntentRef, ev2.PaymentIntentRef,
		"refund and checkout must carry the same payment_intent so FindOrderByPaymentIntent matches")
	assert.Equal(t, "ord_abc", ev2.OrderID, "charge metadata order_id is the double-insurance lookup")
}

func TestSimStripe_InvoiceParentAndFailureEvents(t *testing.T) {
	ch := NewStripe(coreConfig{})
	invoice := buildStripeEvent(eventInput{
		eventType: "invoice.paid", orderID: "ord_x", channelRef: "cs_sim_1",
		eventID: "e3", amount: "19.00", currency: "USD", billingReason: "subscription_cycle",
	})
	ev := parseSimEvent(t, ch, invoice)
	assert.Equal(t, domain.EventSubscriptionRenewed, ev.Type)
	assert.Equal(t, "sub_sim_1", ev.SubscriptionRef)
	assert.Equal(t, "ord_x", ev.OrderID)

	// New Basil shape with only parent.subscription_details metadata (empty lines).
	parentOnly := `{"id":"evt_9","type":"invoice.paid","data":{"object":{"id":"in_9","object":"invoice","billing_reason":"subscription_cycle","amount_paid":1900,"currency":"usd","parent":{"subscription_details":{"subscription":{"id":"sub_9"},"metadata":{"order_id":"ord_9"}}},"lines":{"data":[]}}}}`
	evParent := parseSimEvent(t, ch, []byte(parentOnly))
	assert.Equal(t, "sub_9", evParent.SubscriptionRef)
	assert.Equal(t, "ord_9", evParent.OrderID)

	failed := buildStripeEvent(eventInput{
		eventType: "invoice.payment_failed", orderID: "ord_x", channelRef: "cs_sim_1",
		eventID: "e4", amount: "19.00", currency: "USD",
	})
	evFailed := parseSimEvent(t, ch, failed)
	assert.Equal(t, domain.EventSubscriptionPaymentFailed, evFailed.Type)
	assert.Equal(t, "sub_sim_1", evFailed.SubscriptionRef)
	assert.Equal(t, "ord_x", evFailed.OrderID)

	asyncFailed := buildStripeEvent(eventInput{
		eventType: "checkout.session.async_payment_failed", orderID: "ord_x", channelRef: "cs_sim_1",
		eventID: "e5", amount: "19.00", currency: "USD",
	})
	evAsync := parseSimEvent(t, ch, asyncFailed)
	assert.Equal(t, domain.EventPaymentFailed, evAsync.Type)
	assert.Equal(t, "ord_x", evAsync.OrderID)
}

func TestSimWaffo_IdentifiersAndFallbacks(t *testing.T) {
	ch := NewWaffo(coreConfig{})
	body := buildWaffoEvent(eventInput{
		eventType: "subscription.activated", orderID: "ord_1", channelRef: "sess_sim_7",
		eventID: "e1", amount: "19.00", currency: "USD",
	})
	ev := parseSimEvent(t, ch, body)
	assert.Equal(t, domain.EventCheckoutCompleted, ev.Type)
	assert.Equal(t, "ORD-SIM-7", ev.SubscriptionRef, "stable waffo subscription order id")
	assert.Equal(t, "ORD-SIM-7", ev.ChannelRef)
	assert.Equal(t, "ord_1", ev.OrderID)
	assert.Equal(t, "PAY-SIM-ACT-ORD-SIM-7", ev.PaymentIntentRef)

	// Real-waffo fallbacks: orderMerchantExternalId and deprecated amount field.
	legacy := `{"id":"ORD-z","eventId":"E-z","eventType":"subscription.activated","mode":"test","data":{"orderId":"ORD-z","amount":"9.90","currency":"USD","orderMerchantExternalId":"ord_legacy"}}`
	evLegacy := parseSimEvent(t, ch, []byte(legacy))
	assert.Equal(t, "ord_legacy", evLegacy.OrderID)
	assert.Equal(t, 990, evLegacy.AmountCents, "deprecated amount field fallback must reconcile")

	// Degenerate eventType/id must be rejected instead of sharing "eventType:" keys.
	_, err := ch.ParseWebhook(context.Background(), app.WebhookRequest{
		Header: map[string][]string{SignatureHeader: {SignBody(ch.SigningSecret(), []byte(`{"eventType":"","data":{}}`))}},
		Body:   []byte(`{"eventType":"","data":{}}`),
	})
	require.Error(t, err)
}

func TestSimPaypal_RefundResourceIDAndMoneyTrim(t *testing.T) {
	ch := NewPaypal(coreConfig{})
	refund := buildPaypalEvent(eventInput{
		eventType: "PAYMENT.SALE.REFUNDED", orderID: "ord_1", channelRef: "SUB-SIM-1",
		saleID: "SALE-SIM-1", eventID: "e9", amount: "9.90", currency: "USD",
	})
	var raw map[string]any
	require.NoError(t, json.Unmarshal(refund, &raw))
	res := raw["resource"].(map[string]any)
	assert.Equal(t, "RE-SIM-e9", res["id"], "refund resource.id must be the refund id, not the sale id")
	assert.Equal(t, "SALE-SIM-1", res["sale_id"])

	ev := parseSimEvent(t, ch, refund)
	assert.Equal(t, domain.EventRefundCreated, ev.Type)
	assert.Equal(t, "SALE-SIM-1", ev.PaymentIntentRef)
	assert.Equal(t, "SUB-SIM-1", ev.ChannelRef)
	assert.Equal(t, "SUB-SIM-1", ev.SubscriptionRef)

	m := &flexMoney{Value: "   ", Total: "9.90"}
	assert.Equal(t, "9.90", m.amount(), "whitespace value must fall back to total like the real adapter")
}
