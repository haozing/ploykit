package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
	stripeapi "github.com/stripe/stripe-go/v87"
	stripeclient "github.com/stripe/stripe-go/v87/client"
	stripewebhook "github.com/stripe/stripe-go/v87/webhook"
)

type Channel struct {
	SecretKey         string
	WebhookSigningKey string

	// IgnoreAPIVersionMismatch disables the stripe-go release-train check
	// (event api_version must match stripe.APIVersion's train, e.g. endive).
	// Default false: a Webhook endpoint created with an older Dashboard API
	// version is rejected until the endpoint's API version is pinned to
	// stripeapi.APIVersion or the operator explicitly opts out here.
	IgnoreAPIVersionMismatch bool

	// Mode is the configured environment mode ("test"/"prod"). When set,
	// ParseWebhook rejects events whose livemode does not match (five-law 5
	// cross-environment isolation). When empty it is derived from the secret
	// key prefix (sk_live_/rk_live_ => prod, sk_test_/rk_test_ => test).
	Mode string

	backends *stripeapi.Backends
	api      *stripeclient.API
}

func New(secretKey, webhookSigningKey string) *Channel {
	c := &Channel{SecretKey: secretKey, WebhookSigningKey: webhookSigningKey}
	c.initAPI()
	return c
}

// NewWithMode is New with an explicit environment mode (ConfigSchema "mode").
func NewWithMode(secretKey, webhookSigningKey, mode string) *Channel {
	c := New(secretKey, webhookSigningKey)
	c.Mode = mode
	return c
}

// effectiveMode normalizes the configured/derived environment mode.
func (c *Channel) effectiveMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case "test", "sandbox":
		return "test"
	case "prod", "production", "live":
		return "prod"
	}
	switch {
	case strings.HasPrefix(c.SecretKey, "sk_live_"), strings.HasPrefix(c.SecretKey, "rk_live_"):
		return "prod"
	case strings.HasPrefix(c.SecretKey, "sk_test_"), strings.HasPrefix(c.SecretKey, "rk_test_"):
		return "test"
	}
	return ""
}

func (c *Channel) initAPI() {
	sc := &stripeclient.API{}
	sc.Init(c.SecretKey, c.backends)
	c.api = sc
}

func (c *Channel) setBackends(b *stripeapi.Backends) {
	c.backends = b
	c.initAPI()
}

func (c *Channel) Name() string { return "stripe" }

func (c *Channel) CreateCheckout(ctx context.Context, req app.CheckoutRequest) (domain.CheckoutSession, error) {
	order := req.Order
	params := &stripeapi.CheckoutSessionParams{
		Params: stripeapi.Params{Context: ctx},
		Mode:   stripeapi.String(string(stripeapi.CheckoutSessionModePayment)),
		LineItems: []*stripeapi.CheckoutSessionLineItemParams{{
			Quantity: stripeapi.Int64(1),
			PriceData: &stripeapi.CheckoutSessionLineItemPriceDataParams{

				Currency:   stripeapi.String(strings.ToLower(order.Currency)),
				UnitAmount: stripeapi.Int64(int64(order.AmountCents)),
				ProductData: &stripeapi.CheckoutSessionLineItemPriceDataProductDataParams{
					Name: stripeapi.String(order.PlanCode + " (" + string(order.Interval) + ")"),
				},
			},
		}},
		Metadata:   map[string]string{"order_id": order.ID},
		SuccessURL: stripeapi.String(req.SuccessURL),
		CancelURL:  stripeapi.String(req.CancelURL),
		ExpiresAt:  stripeapi.Int64(time.Now().Add(24 * time.Hour).Unix()),
	}

	if req.BuyerEmail != "" {
		params.CustomerEmail = stripeapi.String(req.BuyerEmail)
	}
	if req.Locale != "" {
		if loc := stripeLocale(req.Locale); loc != "" {
			params.Locale = stripeapi.String(loc)
		}
	}

	if order.Interval == domain.IntervalOneTime {
		params.PaymentIntentData = &stripeapi.CheckoutSessionPaymentIntentDataParams{
			Metadata: map[string]string{"order_id": order.ID},
		}
	}

	if order.Interval != domain.IntervalOneTime {
		params.Mode = stripeapi.String(string(stripeapi.CheckoutSessionModeSubscription))
		params.LineItems[0].PriceData.Recurring = &stripeapi.CheckoutSessionLineItemPriceDataRecurringParams{
			Interval: stripeapi.String(stripeRecurringInterval(order.Interval)),
		}
		params.SubscriptionData = &stripeapi.CheckoutSessionSubscriptionDataParams{
			Metadata: map[string]string{"order_id": order.ID},
		}
		if order.TrialDays > 0 {
			// trial_period_days (not trial_end): trial_end requires >= 48h,
			// so a legal 1-day trial would be rejected by Stripe.
			params.SubscriptionData.TrialPeriodDays = stripeapi.Int64(int64(order.TrialDays))
		}
	}
	s, err := c.api.CheckoutSessions.New(params)
	if err != nil {
		return domain.CheckoutSession{}, fmt.Errorf("stripe: create checkout session: %w", err)
	}
	return domain.CheckoutSession{
		OrderID:    order.ID,
		Channel:    c.Name(),
		ActionURL:  s.URL,
		SessionRef: s.ID,
		ExpiresAt:  time.Unix(s.ExpiresAt, 0).UTC(),
	}, nil
}

func (c *Channel) ParseWebhook(ctx context.Context, req app.WebhookRequest) (domain.PaymentEvent, error) {
	if strings.TrimSpace(c.WebhookSigningKey) == "" {
		return domain.PaymentEvent{}, errors.New("stripe: webhook signing key not configured (STRIPE_WEBHOOK_SIGNING_KEY)")
	}
	sig := http.Header(req.Header).Get("Stripe-Signature")
	if sig == "" {
		return domain.PaymentEvent{}, webx.NewValidation("missing Stripe-Signature header")
	}
	evt, err := stripewebhook.ConstructEventWithOptions(req.Body, sig, c.WebhookSigningKey,
		stripewebhook.ConstructEventOptions{IgnoreAPIVersionMismatch: c.IgnoreAPIVersionMismatch})
	if err != nil {
		if isStripeSignatureError(err) {
			// Signature / authenticity failure -> 401 at the HTTP layer.
			return domain.PaymentEvent{}, webx.NewValidation("stripe webhook verification failed: " + err.Error())
		}
		// Payload / API-version / contract failure -> 400 and logged upstream;
		// never disguised as a signature failure.
		return domain.PaymentEvent{}, fmt.Errorf("stripe: webhook event rejected: %w", err)
	}
	if evt.Data == nil {
		return domain.PaymentEvent{}, webx.NewValidation("stripe webhook event missing data")
	}
	// Five-law 5: when a mode is configured (or derivable from the key
	// prefix), reject cross-environment events (a livemode=false event must
	// never grant entitlement in a production channel).
	if mode := c.effectiveMode(); mode != "" {
		if wantLive := mode == "prod"; evt.Livemode != wantLive {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: webhook livemode=%t does not match channel mode %q; cross-environment event rejected", evt.Livemode, mode)
		}
	}

	ev := domain.PaymentEvent{
		Channel:        c.Name(),
		ChannelEventID: evt.ID,
		Payload:        evt.Data.Object,
	}
	switch evt.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		var obj stripeapi.CheckoutSession
		if err := json.Unmarshal(evt.Data.Raw, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: decode checkout session: %w", err)
		}

		if obj.PaymentStatus != "" &&
			obj.PaymentStatus != stripeapi.CheckoutSessionPaymentStatusPaid &&
			obj.PaymentStatus != stripeapi.CheckoutSessionPaymentStatusNoPaymentRequired {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventCheckoutCompleted
		ev.OrderID = obj.Metadata["order_id"]
		ev.ChannelRef = obj.ID
		ev.AmountCents = int(obj.AmountTotal)
		ev.Currency = string(obj.Currency)
		if obj.PaymentIntent != nil {

			ev.PaymentIntentRef = obj.PaymentIntent.ID
		}
		if obj.Subscription != nil {
			ev.SubscriptionRef = obj.Subscription.ID
		}
	case "checkout.session.async_payment_failed":
		var obj stripeapi.CheckoutSession
		if err := json.Unmarshal(evt.Data.Raw, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: decode checkout session: %w", err)
		}

		ev.Type = domain.EventPaymentFailed
		ev.OrderID = obj.Metadata["order_id"]
		ev.ChannelRef = obj.ID
		if obj.PaymentIntent != nil {
			ev.PaymentIntentRef = obj.PaymentIntent.ID
		}
	case "invoice.paid":
		var obj stripeapi.Invoice
		if err := json.Unmarshal(evt.Data.Raw, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: decode invoice: %w", err)
		}
		// Only recurring-cycle invoices renew the subscription. The first
		// invoice (subscription_create — including a $0 trial-start invoice)
		// and proration/update invoices must not extend the paid period:
		// checkout.session.completed already granted the initial period/trial.
		if obj.BillingReason != stripeapi.InvoiceBillingReasonSubscriptionCycle {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventSubscriptionRenewed
		ev.SubscriptionRef = invoiceSubscriptionID(evt.Data.Raw, &obj)
		ev.AmountCents = int(obj.AmountPaid)
		ev.Currency = string(obj.Currency)
		ev.OrderID = invoiceOrderID(&obj)
		if pi := invoicePaymentIntent(&obj); pi != "" {
			ev.PaymentIntentRef = pi
		}
	case "customer.subscription.deleted":
		var obj stripeapi.Subscription
		if err := json.Unmarshal(evt.Data.Raw, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: decode subscription: %w", err)
		}
		ev.Type = domain.EventSubscriptionCanceled
		ev.SubscriptionRef = obj.ID
	case "invoice.payment_failed", "invoice.payment_action_required":
		// Renewal charge failure / 3DS action required. This is a renewal
		// event (the order is already paid from the first cycle): the kernel
		// fires the payment-failed notification hook without trying to flip
		// the historical order status.
		var obj stripeapi.Invoice
		if err := json.Unmarshal(evt.Data.Raw, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: decode invoice: %w", err)
		}
		ev.Type = domain.EventSubscriptionPaymentFailed
		ev.OrderID = invoiceOrderID(&obj)
		ev.SubscriptionRef = invoiceSubscriptionID(evt.Data.Raw, &obj)
		ev.AmountCents = int(obj.AmountDue)
		ev.Currency = string(obj.Currency)
		if pi := invoicePaymentIntent(&obj); pi != "" {
			ev.PaymentIntentRef = pi
		}
	case "payment_intent.payment_failed":
		// A failed payment attempt inside Checkout is retryable: the buyer can
		// change the card and complete in the same session, which then emits
		// checkout.session.completed with the same order_id. Mapping this
		// attempt-level event to a terminal order failure would make that
		// later successful payment a no-op. Terminal async failures arrive as
		// checkout.session.async_payment_failed.
		ev.Type = "ignored"
	case "charge.refunded":
		var obj stripeapi.Charge
		if err := json.Unmarshal(evt.Data.Raw, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("stripe: decode charge: %w", err)
		}
		// Stripe emits charge.refunded for partial refunds too (refunded=false).
		// Only a full refund is a terminal order refund; a partial refund must
		// not revoke the whole entitlement.
		if !obj.Refunded {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventRefundCreated

		if obj.Metadata["order_id"] != "" {
			ev.OrderID = obj.Metadata["order_id"]
		}
		if obj.PaymentIntent != nil {
			ev.ChannelRef = obj.PaymentIntent.ID
			ev.PaymentIntentRef = obj.PaymentIntent.ID
		}
		if len(obj.Currency) > 0 {
			ev.Currency = string(obj.Currency)
			ev.AmountCents = int(obj.AmountRefunded)
		}
	default:
		ev.Type = "ignored"
	}
	return ev, nil
}

// isStripeSignatureError reports whether a ConstructEvent error is an
// authenticity failure (bad/missing signature, stale timestamp, empty
// secret) as opposed to a payload/API-version contract failure.
func isStripeSignatureError(err error) bool {
	for _, sentinel := range []error{
		stripewebhook.ErrInvalidHeader,
		stripewebhook.ErrNoValidSignature,
		stripewebhook.ErrNotSigned,
		stripewebhook.ErrTooOld,
		stripewebhook.ErrEmptySecret,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

// invoiceOrderID extracts the ploykit order id from an invoice: line item
// metadata first, then the subscription metadata snapshot (Checkout sets
// subscription_data.metadata.order_id at creation, which invoices carry in
// parent.subscription_details.metadata).
func invoiceOrderID(obj *stripeapi.Invoice) string {
	if obj.Lines != nil {
		for _, li := range obj.Lines.Data {
			if li != nil && li.Metadata["order_id"] != "" {
				return li.Metadata["order_id"]
			}
		}
	}
	if obj.Parent != nil && obj.Parent.SubscriptionDetails != nil {
		return obj.Parent.SubscriptionDetails.Metadata["order_id"]
	}
	return ""
}

// invoicePaymentIntent extracts the PaymentIntent of an invoice's payment when
// the payload includes the payments list (expanded/embedded). Empty when the
// payload only carries the list URL.
func invoicePaymentIntent(obj *stripeapi.Invoice) string {
	if obj.Payments == nil {
		return ""
	}
	for _, p := range obj.Payments.Data {
		if p == nil || p.Payment == nil {
			continue
		}
		if p.Payment.PaymentIntent != nil && p.Payment.PaymentIntent.ID != "" {
			return p.Payment.PaymentIntent.ID
		}
	}
	return ""
}

func stripeRecurringInterval(i domain.BillingInterval) string {
	if i == domain.IntervalYearly {
		return "year"
	}
	return "month"
}

// stripeLocales is the canonical Stripe Checkout `locale` enum (mixed-case
// region subtags are significant: Stripe validates the value exactly).
var stripeLocales = map[string]string{
	"bg": "bg", "cs": "cs", "da": "da", "de": "de", "el": "el",
	"en": "en", "en-gb": "en-GB",
	"es": "es", "es-419": "es-419",
	"et": "et", "fi": "fi", "fil": "fil", "fr": "fr", "fr-ca": "fr-CA",
	"hr": "hr", "hu": "hu", "id": "id", "it": "it", "ja": "ja", "ko": "ko",
	"lt": "lt", "lv": "lv", "ms": "ms", "mt": "mt", "nb": "nb", "nl": "nl",
	"pl": "pl", "pt": "pt", "pt-br": "pt-BR",
	"ro": "ro", "ru": "ru", "sk": "sk", "sl": "sl", "sv": "sv",
	"th": "th", "tr": "tr", "vi": "vi",
	"zh": "zh", "zh-hk": "zh-HK", "zh-tw": "zh-TW",
}

// stripeLocaleAliases maps common site locale tags onto Stripe's enum.
var stripeLocaleAliases = map[string]string{
	"zh-cn": "zh", "zh-hans": "zh", "zh-sg": "zh", "zh-hans-cn": "zh",
	"zh-hant": "zh-TW", "zh-hant-tw": "zh-TW",
	"en-us": "en", "en_us": "en", "en-au": "en", "en-ca": "en", "en-in": "en",
	"pt-pt": "pt", "es-es": "es", "es-mx": "es", "fr-fr": "fr", "de-de": "de",
	"ja-jp": "ja", "ko-kr": "ko", "it-it": "it", "nl-nl": "nl",
}

// stripeLocale returns the canonical Stripe Checkout locale for a site
// locale tag, or "" when it is unknown (leaving the parameter unset so Stripe
// falls back to browser detection instead of rejecting an invalid enum).
func stripeLocale(locale string) string {
	key := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	if key == "" {
		return ""
	}
	if v, ok := stripeLocales[key]; ok {
		return v
	}
	if v, ok := stripeLocaleAliases[key]; ok {
		return v
	}
	return ""
}

// Caps is the package-level capability single source: the instance method and
// the DisabledChannel stub (Disabled) share it, so an unconfigured stripe's
// admin card keeps its priority slot (200, between waffo 100 and paypal 300).
//
// CancelTiming=immediate (LC-4, 2026-10-26 audit correction): CancelSubscription
// calls Subscriptions.Cancel — DELETE /v1/subscriptions/{id} — which cancels
// the subscription immediately. Evidence from the vendored stripe-go v87
// (subscription.go): SubscriptionCancelParams carries InvoiceNow/Prorate, the
// final-invoice / unused-time-credit flags that only make sense for an
// immediate cancel; the period-end variant is cancel_at_period_end=true on the
// subscription UPDATE path (SubscriptionParams.CancelAtPeriodEnd), a call this
// adapter never makes. So the local plan may flip to free right away.
func Caps() app.ChannelCaps {
	return app.ChannelCaps{CatalogBased: false, SupportsCancelURL: true, DisplayOrder: 200, CancelTiming: app.CancelTimingImmediate}
}

func (c *Channel) Capabilities() app.ChannelCaps {
	return Caps()
}

func (c *Channel) ChannelConfig() app.ChannelConfigInfo {
	return app.ChannelConfigInfo{
		// Configured requires the webhook signing key too: a stripe channel
		// that can take money but rejects every callback would leave orders
		// pending and the buyers charged (webhooks are its only fulfillment
		// path).
		Configured:        c.SecretKey != "" && c.WebhookSigningKey != "",
		KeyMasked:         maskKey(c.SecretKey),
		WebhookConfigured: c.WebhookSigningKey != "",
	}
}

// Schema is the package-level ConfigSchema single source (BC-6): the admin
// channel card, the billing_channel.stripe.* settings keys and the product
// factory's field lookups all read one descriptor — the instance method
// delegates here, and Disabled() carries the same schema so the card renders
// the paste-credentials form before any key exists.
func Schema() []app.FieldSpec {
	return []app.FieldSpec{
		{Key: "secret_key", Label: "Secret key", Type: app.FieldTypeSecret, Required: true,
			Help: "sk_test_…/sk_live_…;测试/生产各一把,分环境各自保存"},
		{Key: "webhook_signing_key", Label: "Webhook 签名密钥", Type: app.FieldTypeSecret, Required: true,
			Help: "Stripe Dashboard → Developers → Webhooks → Signing secret(whsec_…)。Webhook 端点的 API version 必须固定为 SDK 版本（" + stripeapi.APIVersion + "），否则验签通过后仍会被 release train 校验拒绝；确认端点版本后再配置" + "（显式放行需设置 Channel.IgnoreAPIVersionMismatch=true）"},
		{Key: "mode", Label: "环境模式", Type: app.FieldTypeSelect,
			Help: "test/prod;配置后按事件 livemode 校验并拒收跨环境回调；留空则按 secret_key 前缀(sk_test_/sk_live_)自动派生",
			Options: []app.FieldOption{
				{Value: "test", Label: "test(测试)"},
				{Value: "prod", Label: "prod(生产)"},
			}},
	}
}

func (c *Channel) ConfigSchema() []app.FieldSpec { return Schema() }

// Disabled returns the stripe placeholder for the "no secret key" branch of a
// product's channel factory: registered into the ChannelSet so the admin
// billing-channels page shows stripe's card (schema renders, credentials can
// be pasted and saved — the BC-5 chicken-and-egg fix), while OrderedNames
// filters it out of the active checkout set. Returning the stub instead of
// nil also removes the typed-nil trap from factory wiring.
func Disabled() app.PaymentChannel {
	return app.NewDisabledChannel("stripe", Schema(), Caps())
}

// stripeEnvByField maps ConfigSchema keys to the env vars their env-fallback
// reads (same vars the example wiring passes to New — keep in sync with the
// product's main.go factory).
var stripeEnvByField = []struct{ field, env string }{
	{"secret_key", "STRIPE_SECRET_KEY"},
	{"webhook_signing_key", "STRIPE_WEBHOOK_SIGNING_KEY"},
}

// EnvProvidedKeys implements app.ChannelEnvViewer (billing fix #6): it lists
// the schema keys whose env var is currently set, so the admin API can allow
// clearing a required field ("empty DB row = fall back to env") and the card
// can surface the env fallback to the frontend.
func (c *Channel) EnvProvidedKeys() []string {
	keys := make([]string, 0, len(stripeEnvByField))
	for _, m := range stripeEnvByField {
		if os.Getenv(m.env) != "" {
			keys = append(keys, m.field)
		}
	}
	return keys
}

func maskKey(k string) string {
	if k == "" {
		return ""
	}
	if len(k) <= 12 {
		return "***"
	}
	return k[:8] + "***" + k[len(k)-4:]
}

func (c *Channel) TestConnection(ctx context.Context) error {
	if c.SecretKey == "" {
		return errNotConfigured()
	}
	if _, err := c.api.Balance.Get(&stripeapi.BalanceParams{
		Params: stripeapi.Params{Context: ctx},
	}); err != nil {
		return fmt.Errorf("stripe: test connection: %w", err)
	}
	return nil
}

func (c *Channel) CancelCheckout(ctx context.Context, sessionRef string) error {
	if c.SecretKey == "" {
		return errNotConfigured()
	}
	if _, err := c.api.CheckoutSessions.Expire(sessionRef, &stripeapi.CheckoutSessionExpireParams{
		Params: stripeapi.Params{Context: ctx},
	}); err != nil {
		return fmt.Errorf("stripe: expire checkout session: %w", err)
	}
	return nil
}

// 2026-10-26 audit correction (LC-4): stripe DOES implement
// SubscriptionCanceller — this CancelSubscription — and has since v0.15.0.
// Earlier design notes claiming "stripe lacks a canceller" were wrong; the
// operator-queue branch in the user-cancel flow is for third-party channels
// without one, not for stripe.
var _ app.SubscriptionCanceller = (*Channel)(nil)

func (c *Channel) CancelSubscription(ctx context.Context, providerSubID string) error {
	if c.SecretKey == "" {
		return errNotConfigured()
	}
	// Subscriptions.Cancel = DELETE /v1/subscriptions/{id}: cancels
	// IMMEDIATELY (see Caps for the full timing rationale — Caps().CancelTiming
	// must stay in sync with this call).
	if _, err := c.api.Subscriptions.Cancel(providerSubID, &stripeapi.SubscriptionCancelParams{
		Params: stripeapi.Params{Context: ctx},
	}); err != nil {
		// Already-canceled (or deleted after cancel) is the target state: a
		// retry after a local-write failure must converge instead of failing
		// forever. Confirm the subscription status before treating it as
		// success so permission/network errors stay errors.
		var se *stripeapi.Error
		if errors.As(err, &se) &&
			(se.Code == stripeapi.ErrorCodeResourceMissing || se.HTTPStatusCode == http.StatusBadRequest || se.HTTPStatusCode == http.StatusNotFound) {
			sub, gerr := c.api.Subscriptions.Get(providerSubID, &stripeapi.SubscriptionParams{
				Params: stripeapi.Params{Context: ctx},
			})
			if gerr == nil && sub != nil && sub.Status == stripeapi.SubscriptionStatusCanceled {
				return nil
			}
		}
		return fmt.Errorf("stripe: cancel subscription: %w", err)
	}
	return nil
}

func errNotConfigured() error {
	return webx.NewError(400, app.CodeChannelNotConfigured, "渠道未配置密钥")
}

func invoiceSubscriptionID(raw []byte, obj *stripeapi.Invoice) string {
	if obj.Parent != nil && obj.Parent.SubscriptionDetails != nil && obj.Parent.SubscriptionDetails.Subscription != nil {
		return obj.Parent.SubscriptionDetails.Subscription.ID
	}
	var legacy struct {
		Subscription string `json:"subscription"`
	}
	if json.Unmarshal(raw, &legacy) == nil {
		return legacy.Subscription
	}
	return ""
}
