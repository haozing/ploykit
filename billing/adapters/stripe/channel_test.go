package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	stripeapi "github.com/stripe/stripe-go/v87"
)

const testSigningKey = "whsec_test_signing_key"

func sign(t0 int64, body, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.%s", t0, body)))
	return fmt.Sprintf("t=%d,v1=%s", t0, hex.EncodeToString(mac.Sum(nil)))
}

func eventBody(evtType, object string) string {
	return eventBodyVersion(stripeapi.APIVersion, evtType, object)
}

func eventBodyVersion(apiVersion, evtType, object string) string {
	return fmt.Sprintf(
		`{"id":"evt_1","object":"event","api_version":%q,"type":%q,"data":{"object":%s}}`,
		apiVersion, evtType, object)
}

func signedReq(t *testing.T, body string) app.WebhookRequest {
	t.Helper()
	h := http.Header{}
	h.Set("Stripe-Signature", sign(time.Now().Unix(), body, testSigningKey))
	return app.WebhookRequest{Header: h, Body: []byte(body)}
}

func TestParseWebhook(t *testing.T) {
	checkoutCompleted := eventBody("checkout.session.completed",
		`{"id":"cs_1","amount_total":9900,"metadata":{"order_id":"ord_1"}}`)

	tests := []struct {
		name    string
		req     app.WebhookRequest
		want    domain.PaymentEvent
		wantErr string
	}{
		{
			name: "合法签名 checkout.session.completed → EventCheckoutCompleted + OrderID",
			req:  signedReq(t, checkoutCompleted),
			want: domain.PaymentEvent{
				Channel:        "stripe",
				ChannelEventID: "evt_1",
				Type:           domain.EventCheckoutCompleted,
				OrderID:        "ord_1",
				ChannelRef:     "cs_1",
				AmountCents:    9900,
				Payload: map[string]any{
					"id":           "cs_1",
					"amount_total": float64(9900),
					"metadata":     map[string]any{"order_id": "ord_1"},
				},
			},
		},
		{
			name: "签名错误 → E_VALIDATION",
			req: func() app.WebhookRequest {
				r := signedReq(t, checkoutCompleted)

				http.Header(r.Header).Set("Stripe-Signature", sign(time.Now().Unix(), "tampered", testSigningKey))
				return r
			}(),
			wantErr: webx.CodeValidation,
		},
		{
			name:    "缺 Stripe-Signature 头 → E_VALIDATION",
			req:     app.WebhookRequest{Body: []byte(checkoutCompleted)},
			wantErr: webx.CodeValidation,
		},
		{
			name: "未知事件类型 → Type=ignored 无错误",
			req:  signedReq(t, eventBody("customer.created", `{"id":"cus_1"}`)),
			want: domain.PaymentEvent{
				Channel:        "stripe",
				ChannelEventID: "evt_1",
				Type:           "ignored",
				Payload:        map[string]any{"id": "cus_1"},
			},
		},
		{
			name: "payment_intent.payment_failed → ignored（单次扣款失败可在同会话换卡重试，不得判死订单）",
			req:  signedReq(t, eventBody("payment_intent.payment_failed", `{"id":"pi_1","metadata":{}}`)),
			want: domain.PaymentEvent{
				Channel:        "stripe",
				ChannelEventID: "evt_1",
				Type:           "ignored",
				Payload:        map[string]any{"id": "pi_1", "metadata": map[string]any{}},
			},
		},
		{
			name: "charge.refunded（refunded=true 全额退款） → EventRefundCreated（ChannelRef=PaymentIntent.ID，P1-3 双锚）",
			req:  signedReq(t, eventBody("charge.refunded", `{"id":"ch_1","payment_intent":"pi_9","refunded":true}`)),
			want: domain.PaymentEvent{
				Channel:          "stripe",
				ChannelEventID:   "evt_1",
				Type:             domain.EventRefundCreated,
				ChannelRef:       "pi_9",
				PaymentIntentRef: "pi_9",
				Payload:          map[string]any{"id": "ch_1", "payment_intent": "pi_9", "refunded": true},
			},
		},
		{
			name: "charge.refunded（refunded=false 部分退款） → ignored（不得按整单退款撤权）",
			req:  signedReq(t, eventBody("charge.refunded", `{"id":"ch_1","payment_intent":"pi_9","refunded":false,"amount_refunded":100}`)),
			want: domain.PaymentEvent{
				Channel:        "stripe",
				ChannelEventID: "evt_1",
				Type:           "ignored",
				Payload:        map[string]any{"id": "ch_1", "payment_intent": "pi_9", "refunded": false, "amount_refunded": float64(100)},
			},
		},
		{

			name: "checkout.session.completed unpaid（异步支付未到账） → Type=ignored",
			req:  signedReq(t, eventBody("checkout.session.completed", `{"id":"cs_u","payment_status":"unpaid","amount_total":9900,"metadata":{"order_id":"ord_u"}}`)),
			want: domain.PaymentEvent{
				Channel:        "stripe",
				ChannelEventID: "evt_1",
				Type:           "ignored",
				Payload: map[string]any{
					"id": "cs_u", "payment_status": "unpaid", "amount_total": float64(9900),
					"metadata": map[string]any{"order_id": "ord_u"},
				},
			},
		},
		{

			name: "checkout.session.async_payment_succeeded → EventCheckoutCompleted + PI 锚",
			req: signedReq(t, eventBody("checkout.session.async_payment_succeeded",
				`{"id":"cs_a","payment_status":"paid","amount_total":9900,"currency":"cny","metadata":{"order_id":"ord_a"},"payment_intent":"pi_a"}`)),
			want: domain.PaymentEvent{
				Channel:          "stripe",
				ChannelEventID:   "evt_1",
				Type:             domain.EventCheckoutCompleted,
				OrderID:          "ord_a",
				ChannelRef:       "cs_a",
				PaymentIntentRef: "pi_a",
				AmountCents:      9900,
				Currency:         "cny",
				Payload: map[string]any{
					"id": "cs_a", "payment_status": "paid", "amount_total": float64(9900),
					"currency": "cny", "metadata": map[string]any{"order_id": "ord_a"},
					"payment_intent": "pi_a",
				},
			},
		},
		{

			name: "checkout.session.async_payment_failed → EventPaymentFailed",
			req: signedReq(t, eventBody("checkout.session.async_payment_failed",
				`{"id":"cs_f","payment_status":"unpaid","metadata":{"order_id":"ord_f"},"payment_intent":"pi_f"}`)),
			want: domain.PaymentEvent{
				Channel:          "stripe",
				ChannelEventID:   "evt_1",
				Type:             domain.EventPaymentFailed,
				OrderID:          "ord_f",
				ChannelRef:       "cs_f",
				PaymentIntentRef: "pi_f",
				Payload: map[string]any{
					"id": "cs_f", "payment_status": "unpaid",
					"metadata": map[string]any{"order_id": "ord_f"}, "payment_intent": "pi_f",
				},
			},
		},
		{

			name: "checkout.session.completed payment 模式 → PaymentIntentRef 锚",
			req: signedReq(t, eventBody("checkout.session.completed",
				`{"id":"cs_p","payment_status":"paid","amount_total":500,"currency":"usd","metadata":{"order_id":"ord_p"},"payment_intent":"pi_p"}`)),
			want: domain.PaymentEvent{
				Channel:          "stripe",
				ChannelEventID:   "evt_1",
				Type:             domain.EventCheckoutCompleted,
				OrderID:          "ord_p",
				ChannelRef:       "cs_p",
				PaymentIntentRef: "pi_p",
				AmountCents:      500,
				Currency:         "usd",
				Payload: map[string]any{
					"id": "cs_p", "payment_status": "paid", "amount_total": float64(500),
					"currency": "usd", "metadata": map[string]any{"order_id": "ord_p"},
					"payment_intent": "pi_p",
				},
			},
		},
		{

			name: "checkout.session.completed 订阅模式 → SubscriptionRef=sub ID",
			req: signedReq(t, eventBody("checkout.session.completed",
				`{"id":"cs_2","amount_total":9900,"metadata":{"order_id":"ord_2"},"subscription":"sub_2"}`)),
			want: domain.PaymentEvent{
				Channel:         "stripe",
				ChannelEventID:  "evt_1",
				Type:            domain.EventCheckoutCompleted,
				OrderID:         "ord_2",
				ChannelRef:      "cs_2",
				SubscriptionRef: "sub_2",
				AmountCents:     9900,
				Payload: map[string]any{
					"id": "cs_2", "amount_total": float64(9900),
					"metadata":     map[string]any{"order_id": "ord_2"},
					"subscription": "sub_2",
				},
			},
		},
		{
			name: "checkout.session.completed 订阅展开对象形态 → SubscriptionRef 仍取得到",
			req: signedReq(t, eventBody("checkout.session.completed",
				`{"id":"cs_3","metadata":{"order_id":"ord_3"},"subscription":{"id":"sub_3","object":"subscription"}}`)),
			want: domain.PaymentEvent{
				Channel:         "stripe",
				ChannelEventID:  "evt_1",
				Type:            domain.EventCheckoutCompleted,
				OrderID:         "ord_3",
				ChannelRef:      "cs_3",
				SubscriptionRef: "sub_3",
				Payload: map[string]any{
					"id": "cs_3", "metadata": map[string]any{"order_id": "ord_3"},
					"subscription": map[string]any{"id": "sub_3", "object": "subscription"},
				},
			},
		},
		{
			name: "invoice.paid（v87 形态，subscription_cycle） → EventSubscriptionRenewed",
			req: signedReq(t, eventBody("invoice.paid",
				`{"id":"in_1","billing_reason":"subscription_cycle","parent":{"type":"subscription","subscription_details":{"subscription":{"id":"sub_r1","object":"subscription"}}},"lines":{"data":[{"metadata":{"order_id":"ord_r1"}}]}}`)),
			want: domain.PaymentEvent{
				Channel:         "stripe",
				ChannelEventID:  "evt_1",
				Type:            domain.EventSubscriptionRenewed,
				SubscriptionRef: "sub_r1",
				OrderID:         "ord_r1",
				Payload: map[string]any{
					"id":             "in_1",
					"billing_reason": "subscription_cycle",
					"parent": map[string]any{
						"type": "subscription",
						"subscription_details": map[string]any{
							"subscription": map[string]any{"id": "sub_r1", "object": "subscription"},
						},
					},
					"lines": map[string]any{
						"data": []any{map[string]any{"metadata": map[string]any{"order_id": "ord_r1"}}},
					},
				},
			},
		},
		{
			name: "invoice.paid（billing_reason=subscription_create 首期/试用发票） → ignored（不得再次延期）",
			req: signedReq(t, eventBody("invoice.paid",
				`{"id":"in_2","billing_reason":"subscription_create","amount_paid":0,"parent":{"type":"subscription","subscription_details":{"subscription":{"id":"sub_r2","object":"subscription"}}},"lines":{"data":[{"metadata":{"order_id":"ord_r2"}}]}}`)),
			want: domain.PaymentEvent{
				Channel:        "stripe",
				ChannelEventID: "evt_1",
				Type:           "ignored",
				Payload: map[string]any{
					"id": "in_2", "billing_reason": "subscription_create", "amount_paid": float64(0),
					"parent": map[string]any{
						"type": "subscription",
						"subscription_details": map[string]any{
							"subscription": map[string]any{"id": "sub_r2", "object": "subscription"},
						},
					},
					"lines": map[string]any{
						"data": []any{map[string]any{"metadata": map[string]any{"order_id": "ord_r2"}}},
					},
				},
			},
		},
		{
			name: "invoice.paid（subscription_cycle，parent metadata 回带 order_id + payments 列表带 PI） → renewed 且锚 PI",
			req: signedReq(t, eventBody("invoice.paid",
				`{"id":"in_3","billing_reason":"subscription_cycle","amount_paid":9900,"currency":"usd","parent":{"type":"subscription","subscription_details":{"subscription":{"id":"sub_r3","object":"subscription"},"metadata":{"order_id":"ord_r3"}}},"lines":{"data":[]},"payments":{"object":"list","data":[{"id":"inpay_1","payment":{"type":"payment_intent","payment_intent":{"id":"pi_refundable","object":"payment_intent"}}}]}}`)),
			want: domain.PaymentEvent{
				Channel:          "stripe",
				ChannelEventID:   "evt_1",
				Type:             domain.EventSubscriptionRenewed,
				SubscriptionRef:  "sub_r3",
				OrderID:          "ord_r3",
				PaymentIntentRef: "pi_refundable",
				AmountCents:      9900,
				Currency:         "usd",
				Payload: map[string]any{
					"id": "in_3", "billing_reason": "subscription_cycle",
					"amount_paid": float64(9900), "currency": "usd",
					"parent": map[string]any{
						"type": "subscription",
						"subscription_details": map[string]any{
							"subscription": map[string]any{"id": "sub_r3", "object": "subscription"},
							"metadata":     map[string]any{"order_id": "ord_r3"},
						},
					},
					"lines": map[string]any{"data": []any{}},
					"payments": map[string]any{
						"object": "list",
						"data": []any{map[string]any{
							"id": "inpay_1",
							"payment": map[string]any{
								"type":           "payment_intent",
								"payment_intent": map[string]any{"id": "pi_refundable", "object": "payment_intent"},
							},
						}},
					},
				},
			},
		},
		{
			name: "customer.subscription.deleted → EventSubscriptionCanceled（SubscriptionRef=对象 ID）",
			req: signedReq(t, eventBody("customer.subscription.deleted",
				`{"id":"sub_c1","object":"subscription"}`)),
			want: domain.PaymentEvent{
				Channel:         "stripe",
				ChannelEventID:  "evt_1",
				Type:            domain.EventSubscriptionCanceled,
				SubscriptionRef: "sub_c1",
				Payload:         map[string]any{"id": "sub_c1", "object": "subscription"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New("sk_test_x", testSigningKey)
			ev, err := c.ParseWebhook(context.Background(), tt.req)
			if tt.wantErr != "" {
				var we *webx.Error
				require.ErrorAs(t, err, &we)
				assert.Equal(t, tt.wantErr, we.Code)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, ev)
		})
	}
}

func TestInvoiceSubscriptionID(t *testing.T) {
	v87Obj := &stripeapi.Invoice{Parent: &stripeapi.InvoiceParent{
		SubscriptionDetails: &stripeapi.InvoiceParentSubscriptionDetails{
			Subscription: &stripeapi.Subscription{ID: "sub_parent"},
		},
	}}
	if got := invoiceSubscriptionID([]byte(`{}`), v87Obj); got != "sub_parent" {
		t.Fatalf("v87 parent shape: got %q", got)
	}
	legacyRaw := []byte(`{"subscription":"sub_legacy"}`)
	if got := invoiceSubscriptionID(legacyRaw, &stripeapi.Invoice{}); got != "sub_legacy" {
		t.Fatalf("legacy top-level shape: got %q", got)
	}
	if got := invoiceSubscriptionID([]byte(`{}`), &stripeapi.Invoice{}); got != "" {
		t.Fatalf("missing subscription: got %q", got)
	}
}

func TestParseWebhookAPIVersionMismatch(t *testing.T) {
	// A Dashboard webhook endpoint created with an older API version sends an
	// event whose release train is not stripe.APIVersion's (endive). The
	// signature is valid, but the SDK's release-train guard rejects it unless
	// the operator opts in via IgnoreAPIVersionMismatch.
	body := eventBodyVersion("2024-06-20.acacia", "checkout.session.completed",
		`{"id":"cs_old","amount_total":9900,"metadata":{"order_id":"ord_old"}}`)
	ch := New("sk_test_x", testSigningKey)
	_, err := ch.ParseWebhook(context.Background(), signedReq(t, body))
	require.Error(t, err)
	var we *webx.Error
	assert.False(t, errors.As(err, &we), "version mismatch is a contract error, not a signature (webx) error")

	ch.IgnoreAPIVersionMismatch = true
	ev, err := ch.ParseWebhook(context.Background(), signedReq(t, body))
	require.NoError(t, err)
	assert.Equal(t, domain.EventCheckoutCompleted, ev.Type)
	assert.Equal(t, "ord_old", ev.OrderID)
}

func fakeStripe(t *testing.T, handler http.HandlerFunc) *stripeapi.Backends {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return stripeapi.NewBackendsWithConfig(&stripeapi.BackendConfig{
		URL:               stripeapi.String(srv.URL),
		MaxNetworkRetries: stripeapi.Int64(0),
	})
}

func TestCreateCheckout(t *testing.T) {
	var (
		gotPath string
		gotBody string
		gotAuth string
		called  bool
	)
	backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cs_test_1","object":"checkout.session",` +
			`"url":"https://checkout.stripe.com/c/pay/cs_test_1","expires_at":1790000000}`))
	})

	ch := New("sk_test_key", testSigningKey)
	ch.setBackends(backends)

	order := domain.Order{
		ID: "ord_1", WorkspaceID: "ws_1", PlanCode: "pro",
		Interval: domain.IntervalOneTime, AmountCents: 9900, Currency: "usd",
	}
	sess, err := ch.CreateCheckout(context.Background(), app.CheckoutRequest{
		Order:      order,
		SuccessURL: "https://app.example.com/billing/success",
		CancelURL:  "https://app.example.com/billing/cancel",
		BuyerEmail: "buyer@example.com",
		Locale:     "zh",
	})
	require.NoError(t, err)
	require.True(t, called, "应请求假 Stripe API")

	assert.Equal(t, "/v1/checkout/sessions", gotPath)
	assert.Equal(t, "Bearer sk_test_key", gotAuth)

	assert.Contains(t, gotBody, "mode=payment")
	assert.Contains(t, gotBody, "metadata[order_id]=ord_1")
	assert.Contains(t, gotBody, "line_items[0][price_data][unit_amount]=9900")
	assert.Contains(t, gotBody, "line_items[0][price_data][currency]=usd")
	assert.Contains(t, gotBody, "line_items[0][price_data][product_data][name]=pro+%28one_time%29")
	assert.Contains(t, gotBody, "success_url=https%3A%2F%2Fapp.example.com%2Fbilling%2Fsuccess")
	assert.Contains(t, gotBody, "cancel_url=https%3A%2F%2Fapp.example.com%2Fbilling%2Fcancel")
	assert.Contains(t, gotBody, "customer_email=buyer%40example.com", "F2：买家邮箱预填")
	assert.Contains(t, gotBody, "locale=zh", "F19：站点语言透传收银台")

	m := regexp.MustCompile(`expires_at=(\d+)`).FindStringSubmatch(gotBody)
	require.NotNil(t, m, "请求体应含 expires_at")
	exp, err := strconv.ParseInt(m[1], 10, 64)
	require.NoError(t, err)
	assert.InDelta(t, time.Now().Add(24*time.Hour).Unix(), exp, 60)

	assert.Equal(t, domain.CheckoutSession{
		OrderID:    "ord_1",
		Channel:    "stripe",
		ActionURL:  "https://checkout.stripe.com/c/pay/cs_test_1",
		SessionRef: "cs_test_1",
		ExpiresAt:  time.Unix(1790000000, 0).UTC(),
	}, sess)
}

func TestCreateCheckoutSubscription(t *testing.T) {
	tests := []struct {
		name       string
		order      domain.Order
		wantBody   []string
		noWant     string
		checkTrial bool
		trialDays  int
	}{
		{
			name: "monthly → mode=subscription + recurring month",
			order: domain.Order{
				ID: "ord_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
				AmountCents: 9900, Currency: "usd",
			},
			wantBody: []string{
				"mode=subscription",
				"line_items[0][price_data][recurring][interval]=month",
				"subscription_data[metadata][order_id]=ord_1",
			},
			noWant: "subscription_data[trial_end]",
		},
		{
			name: "yearly → recurring year",
			order: domain.Order{
				ID: "ord_2", PlanCode: "pro", Interval: domain.IntervalYearly,
				AmountCents: 99000, Currency: "usd",
			},
			wantBody: []string{
				"mode=subscription",
				"line_items[0][price_data][recurring][interval]=year",
				"subscription_data[metadata][order_id]=ord_2",
			},
			noWant: "subscription_data[trial_end]",
		},
		{
			name: "monthly + 14 天试用期 → subscription_data[trial_period_days]=14",
			order: domain.Order{
				ID: "ord_3", PlanCode: "pro", Interval: domain.IntervalMonthly,
				AmountCents: 9900, Currency: "usd", TrialDays: 14,
			},
			wantBody:   []string{"mode=subscription", "subscription_data[metadata][order_id]=ord_3", "subscription_data[trial_period_days]=14"},
			checkTrial: true,
			trialDays:  14,
		},
		{
			name: "monthly + 1 天试用期（合法边界）→ trial_period_days=1 而非 trial_end",
			order: domain.Order{
				ID: "ord_3b", PlanCode: "pro", Interval: domain.IntervalMonthly,
				AmountCents: 9900, Currency: "usd", TrialDays: 1,
			},
			wantBody:   []string{"subscription_data[trial_period_days]=1", "subscription_data[metadata][order_id]=ord_3b"},
			checkTrial: true,
			trialDays:  1,
			noWant:     "subscription_data[trial_end]",
		},
		{
			name: "one_time → 维持 mode=payment，无 recurring/subscription_data",
			order: domain.Order{
				ID: "ord_4", PlanCode: "pro", Interval: domain.IntervalOneTime,
				AmountCents: 29900, Currency: "usd",
			},
			wantBody: []string{"mode=payment", "metadata[order_id]=ord_4"},
			noWant:   "price_data][recurring]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
				Order:      tt.order,
				SuccessURL: "https://app.example.com/s",
				CancelURL:  "https://app.example.com/c",
			})
			require.NoError(t, err)
			assert.NotContains(t, gotBody, "customer_email=", "空 BuyerEmail 不预填")
			assert.NotContains(t, gotBody, "locale=", "空 Locale 用渠道默认")
			for _, want := range tt.wantBody {
				assert.Contains(t, gotBody, want)
			}
			if tt.noWant != "" {
				assert.NotContains(t, gotBody, tt.noWant)
			}
			if tt.checkTrial {
				m := regexp.MustCompile(`subscription_data\[trial_period_days\]=(\d+)`).FindStringSubmatch(gotBody)
				require.NotNil(t, m, "请求体应含 subscription_data[trial_period_days]")
				assert.Equal(t, strconv.Itoa(tt.trialDays), m[1])
				assert.NotContains(t, gotBody, "subscription_data[trial_end]")
			}
		})
	}
}

func TestCreateCheckoutAPIError(t *testing.T) {
	backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"boom"}}`))
	})

	ch := New("sk_test_key", testSigningKey)
	ch.setBackends(backends)

	sess, err := ch.CreateCheckout(context.Background(), app.CheckoutRequest{
		Order: domain.Order{
			ID: "ord_1", PlanCode: "pro", Interval: domain.IntervalMonthly,
			AmountCents: 9900, Currency: "usd",
		},
		SuccessURL: "https://app.example.com/s",
		CancelURL:  "https://app.example.com/c",
	})
	require.Error(t, err)
	assert.Equal(t, domain.CheckoutSession{}, sess)
}

func TestCapabilities(t *testing.T) {
	var viewer app.ChannelCapabilityViewer = New("sk_test_key", testSigningKey)
	caps := viewer.Capabilities()
	assert.False(t, caps.CatalogBased, "stripe 走 price_data 临时定价，无需预注册商品")
	assert.True(t, caps.SupportsCancelURL)
	assert.Equal(t, 200, caps.DisplayOrder, "/config 排序：stripe 主渠道位")
	assert.Empty(t, caps.Currencies)
}

func TestChannelConfig_Mask(t *testing.T) {
	tests := []struct {
		name, key, wantMasked string
		wantConfigured        bool
	}{
		{"live key → 头8***尾4", "sk_live_abc123defghi9", "sk_live_***ghi9", true},
		{"test key → 同规则", "sk_test_0000111122", "sk_test_***1122", true},
		{"短密钥 → 只留 ***", "sk_abc", "***", true},
		{"空密钥 → 未配置（掩码空，由服务层渲染）", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New(tt.key, "whsec_x")
			info := c.ChannelConfig()
			assert.Equal(t, tt.wantConfigured, info.Configured)
			assert.Equal(t, tt.wantMasked, info.KeyMasked)
			assert.True(t, info.WebhookConfigured)
		})
	}
}

func TestTestConnection(t *testing.T) {
	t.Run("密钥有效 → GET /v1/balance 且透传 Bearer key", func(t *testing.T) {
		var gotPath, gotAuth string
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"balance","available":[]}`))
		})
		ch := New("sk_test_key", testSigningKey)
		ch.setBackends(backends)

		require.NoError(t, ch.TestConnection(context.Background()))
		assert.Equal(t, "/v1/balance", gotPath)
		assert.Equal(t, "Bearer sk_test_key", gotAuth)
	})

	t.Run("密钥无效 → Stripe 错误透传（带前缀）", func(t *testing.T) {
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"Invalid API Key provided"}}`))
		})
		ch := New("sk_bad", testSigningKey)
		ch.setBackends(backends)

		err := ch.TestConnection(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stripe: test connection")
	})

	t.Run("未配置密钥 → 400 E_CHANNEL_NOT_CONFIGURED（不打网络）", func(t *testing.T) {
		ch := New("", testSigningKey)
		err := ch.TestConnection(context.Background())
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, http.StatusBadRequest, we.Status)
		assert.Equal(t, app.CodeChannelNotConfigured, we.Code)
		assert.Equal(t, "渠道未配置密钥", we.Message)
	})
}

func TestCancelSubscription(t *testing.T) {
	t.Run("DELETE /v1/subscriptions/{id}，默认不补发票不按比例退", func(t *testing.T) {
		var gotPath, gotMethod string
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotMethod = r.Method
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"sub_1","object":"subscription","status":"canceled"}`))
		})
		ch := New("sk_test_key", testSigningKey)
		ch.setBackends(backends)

		require.NoError(t, ch.CancelSubscription(context.Background(), "sub_1"))
		assert.Equal(t, "/v1/subscriptions/sub_1", gotPath)
		assert.Equal(t, http.MethodDelete, gotMethod)
		// The wire evidence behind Caps().CancelTiming=immediate: the cancel
		// goes out as DELETE /v1/subscriptions/{id} — Stripe's cancel-now call
		// (its params carry InvoiceNow/Prorate final-invoice flags, not
		// cancel_at_period_end; the period-end variant is the subscription
		// UPDATE path, which this adapter never sends).
		assert.Equal(t, app.CancelTimingImmediate, Caps().CancelTiming,
			"Caps 必须与真实调用一致：DELETE /v1/subscriptions = 立即取消")
	})

	t.Run("渠道侧失败 → 错误透传", func(t *testing.T) {
		backends := fakeStripe(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"No such subscription: sub_x"}}`))
		})
		ch := New("sk_test_key", testSigningKey)
		ch.setBackends(backends)

		err := ch.CancelSubscription(context.Background(), "sub_x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stripe: cancel subscription")
	})

	t.Run("未配置密钥 → 400 E_CHANNEL_NOT_CONFIGURED", func(t *testing.T) {
		ch := New("", testSigningKey)
		err := ch.CancelSubscription(context.Background(), "sub_1")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, app.CodeChannelNotConfigured, we.Code)
	})
}

// TestEnvProvidedKeys_Fix6 covers billing fix #6: the channel exposes which
// schema keys the process env currently provides, so the admin API can allow
// "clear = fall back to env" for required fields.
func TestEnvProvidedKeys_Fix6(t *testing.T) {
	c := &Channel{}

	t.Run("env 全缺 → 空", func(t *testing.T) {
		t.Setenv("STRIPE_SECRET_KEY", "")
		t.Setenv("STRIPE_WEBHOOK_SIGNING_KEY", "")
		assert.Empty(t, c.EnvProvidedKeys())
	})

	t.Run("仅 secret_key 在供", func(t *testing.T) {
		t.Setenv("STRIPE_SECRET_KEY", "sk_test_x")
		t.Setenv("STRIPE_WEBHOOK_SIGNING_KEY", "")
		assert.Equal(t, []string{"secret_key"}, c.EnvProvidedKeys())
	})

	t.Run("双键在供 → 稳定序（schema 序）", func(t *testing.T) {
		t.Setenv("STRIPE_SECRET_KEY", "sk_test_x")
		t.Setenv("STRIPE_WEBHOOK_SIGNING_KEY", "whsec_y")
		assert.Equal(t, []string{"secret_key", "webhook_signing_key"}, c.EnvProvidedKeys())
	})
}

// ---- Disabled()/Schema()/Caps()（v0.14 disabled-stub 批） ----

// Disabled 是产品工厂「未配 key」分支的返回值：后台渠道页可见可贴密钥
// （鸡生蛋修复），活动渠道集过滤它。
func TestDisabledStub(t *testing.T) {
	stubCh := Disabled()
	stub, ok := stubCh.(*app.DisabledChannel)
	require.True(t, ok, "Disabled() must return *app.DisabledChannel, got %T", stubCh)
	assert.Equal(t, "stripe", stub.Name())
	cc := stub.ChannelConfig()
	assert.False(t, cc.Configured)
	assert.Empty(t, cc.KeyMasked)
	assert.False(t, cc.WebhookConfigured)

	_, err := stub.CreateCheckout(context.Background(), app.CheckoutRequest{})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusBadRequest, we.Status)
	assert.Contains(t, we.Message, "stripe")
	assert.Contains(t, we.Message, "not configured")

	_, err = stub.ParseWebhook(context.Background(), app.WebhookRequest{})
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusBadRequest, we.Status)
}

// 静态 Schema()/Caps() 与实例方法单一真源（防漂移断言）。
func TestSchemaCapsSingleSource(t *testing.T) {
	if !assert.Equal(t, Schema(), (&Channel{}).ConfigSchema()) {
		t.Fatal("static Schema() must equal the instance ConfigSchema()")
	}
	if !assert.Equal(t, Caps(), (&Channel{}).Capabilities()) {
		t.Fatal("static Caps() must equal the instance Capabilities()")
	}
	assert.Equal(t, 200, Caps().DisplayOrder)
	assert.False(t, Caps().CatalogBased)
	assert.True(t, Caps().SupportsCancelURL)
	// LC-4 (2026-10-26 audit correction): stripe.Channel implements
	// SubscriptionCanceller (CancelSubscription → DELETE /v1/subscriptions/{id})
	// and that call cancels IMMEDIATELY — the period-end variant would be the
	// UPDATE-path cancel_at_period_end=true, which this adapter never sends.
	// The timing declaration must stay in sync with the adapter's real call.
	assert.Equal(t, app.CancelTimingImmediate, Caps().CancelTiming)
}
