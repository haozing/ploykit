package stripe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	stripeapi "github.com/stripe/stripe-go/v87"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
)

func TestParseWebhook_InvoicePaymentFailed(t *testing.T) {
	body := eventBody("invoice.payment_failed",
		`{"id":"in_pf","billing_reason":"subscription_cycle","amount_due":9900,"currency":"usd","parent":{"type":"subscription","subscription_details":{"subscription":{"id":"sub_rf","object":"subscription"},"metadata":{"order_id":"ord_rf"}}}}`)
	ch := New("sk_test_x", testSigningKey)
	ev, err := ch.ParseWebhook(context.Background(), signedReq(t, body))
	require.NoError(t, err)
	assert.Equal(t, domain.EventSubscriptionPaymentFailed, ev.Type)
	assert.Equal(t, "sub_rf", ev.SubscriptionRef)
	assert.Equal(t, "ord_rf", ev.OrderID)
	assert.Equal(t, 9900, ev.AmountCents)
	assert.Equal(t, "usd", ev.Currency)
}

func TestParseWebhook_LivemodeMismatchRejected(t *testing.T) {
	liveEvent := fmt.Sprintf(`{"id":"evt_1","object":"event","api_version":%q,"livemode":true,"type":"checkout.session.completed","data":{"object":{"id":"cs_1","amount_total":9900,"metadata":{"order_id":"ord_1"}}}}`, stripeapi.APIVersion)
	testEvent := fmt.Sprintf(`{"id":"evt_2","object":"event","api_version":%q,"livemode":false,"type":"checkout.session.completed","data":{"object":{"id":"cs_2","amount_total":9900,"metadata":{"order_id":"ord_2"}}}}`, stripeapi.APIVersion)

	// sk_test_ derives mode=test: a livemode=true event must be rejected.
	chTest := New("sk_test_x", testSigningKey)
	_, err := chTest.ParseWebhook(context.Background(), signedReq(t, liveEvent))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "livemode")

	// Explicit prod mode rejects a test-mode event.
	chProd := NewWithMode("sk_test_x", testSigningKey, "prod")
	_, err = chProd.ParseWebhook(context.Background(), signedReq(t, testEvent))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "livemode")

	// sk_live_ derives prod: a livemode=false event is rejected.
	chLive := New("sk_live_key", testSigningKey)
	_, err = chLive.ParseWebhook(context.Background(), signedReq(t, testEvent))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "livemode")

	// Matching mode passes.
	ev, err := chTest.ParseWebhook(context.Background(), signedReq(t, testEvent))
	require.NoError(t, err)
	assert.Equal(t, domain.EventCheckoutCompleted, ev.Type)
}

func TestParseWebhook_MissingSigningKey(t *testing.T) {
	body := eventBody("checkout.session.completed", `{"id":"cs_1","amount_total":9900,"metadata":{"order_id":"ord_1"}}`)
	ch := New("sk_test_x", "")
	_, err := ch.ParseWebhook(context.Background(), signedReq(t, body))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "signing key")
}

func TestStripeLocaleMapping(t *testing.T) {
	cases := map[string]string{
		"zh-CN": "zh", "zh-Hans": "zh", "zh": "zh",
		"zh-TW": "zh-TW", "zh-Hant": "zh-TW", "zh-HK": "zh-HK",
		"pt-BR": "pt-BR", "pt-br": "pt-BR", "pt": "pt",
		"en-GB": "en-GB", "en_GB": "en-GB", "en-US": "en", "en": "en",
		"fr-CA": "fr-CA", "es-419": "es-419",
		"xx-unknown": "", "": "",
	}
	for in, want := range cases {
		assert.Equal(t, want, stripeLocale(in), "locale %q", in)
	}
}

func TestCreateCheckoutLocaleEnum(t *testing.T) {
	cases := []struct {
		locale     string
		wantBody   string
		wantAbsent bool
	}{
		{"pt-BR", "locale=pt-BR", false},
		{"en-GB", "locale=en-GB", false},
		{"zh-CN", "locale=zh", false},
		{"xx-unknown", "locale=", true},
	}
	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			var gotBody string
			backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				gotBody = string(b)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"cs_test_1","object":"checkout.session",` +
					`"url":"https://checkout.stripe.com/c/pay/cs_test_1","expires_at":1790000000}`))
			})
			ch := New("sk_test_key", testSigningKey)
			ch.setBackends(backends)
			_, err := ch.CreateCheckout(context.Background(), app.CheckoutRequest{
				Order: domain.Order{
					ID: "ord_loc", PlanCode: "pro", Interval: domain.IntervalOneTime,
					AmountCents: 9900, Currency: "usd",
				},
				SuccessURL: "https://app.example/s",
				CancelURL:  "https://app.example/c",
				Locale:     tc.locale,
			})
			require.NoError(t, err)
			if tc.wantAbsent {
				assert.NotContains(t, gotBody, tc.wantBody)
			} else {
				assert.Contains(t, gotBody, tc.wantBody)
			}
		})
	}
}

func TestCancelSubscriptionIdempotentOnAlreadyCanceled(t *testing.T) {
	t.Run("DELETE 错误但 GET 确认 canceled → 幂等成功", func(t *testing.T) {
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.Method {
			case http.MethodDelete:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such subscription"}}`))
			case http.MethodGet:
				_, _ = w.Write([]byte(`{"id":"sub_done","object":"subscription","status":"canceled"}`))
			}
		})
		ch := New("sk_test_key", testSigningKey)
		ch.setBackends(backends)
		require.NoError(t, ch.CancelSubscription(context.Background(), "sub_done"))
	})

	t.Run("DELETE 错误且订阅仍 active → 保持错误", func(t *testing.T) {
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.Method {
			case http.MethodDelete:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such subscription"}}`))
			case http.MethodGet:
				_, _ = w.Write([]byte(`{"id":"sub_active","object":"subscription","status":"active"}`))
			}
		})
		ch := New("sk_test_key", testSigningKey)
		ch.setBackends(backends)
		err := ch.CancelSubscription(context.Background(), "sub_active")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stripe: cancel subscription")
	})

	t.Run("DELETE 网络/5xx（非 4xx 目标态）→ 不吞错", func(t *testing.T) {
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"boom"}}`))
		})
		ch := New("sk_test_key", testSigningKey)
		ch.setBackends(backends)
		require.Error(t, ch.CancelSubscription(context.Background(), "sub_x"))
	})
}

func TestChannelConfig_RequiresWebhookSigningKey(t *testing.T) {
	c := New("sk_test_x", "")
	info := c.ChannelConfig()
	assert.False(t, info.Configured, "a key-only stripe channel cannot fulfill webhooks and must not be offered at checkout")
	assert.False(t, info.WebhookConfigured)

	var required bool
	for _, f := range Schema() {
		if f.Key == "webhook_signing_key" {
			required = f.Required
		}
	}
	assert.True(t, required, "webhook_signing_key must be a required schema field")
}
