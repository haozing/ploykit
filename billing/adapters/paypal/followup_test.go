package paypal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

func TestCreateCheckoutRejectsTrialDays(t *testing.T) {
	f := newFakePaypal(t, nil)
	ch := testChannel(t, f.srv.URL)
	_, err := ch.CreateCheckout(context.Background(), app.CheckoutRequest{
		Order: domain.Order{
			ID: "ord_t", PlanCode: "pro", Interval: domain.IntervalMonthly,
			AmountCents: 1900, Currency: "USD", TrialDays: 14,
		},
		SuccessURL:       "https://app.example/s",
		CancelURL:        "https://app.example/c",
		ChannelProductID: "P-1",
	})
	if err == nil || !strings.Contains(err.Error(), "trial_days") {
		t.Fatalf("trial days must be rejected explicitly, got %v", err)
	}
}

func TestPlanPriceRequiresCurrencyAndRejectsTrial(t *testing.T) {
	noCurrency := domain.Plan{Code: "pro", Limits: map[string]int{"price_monthly_cents": 1900}}
	if _, err := planPrice(noCurrency, domain.IntervalMonthly); err == nil || !strings.Contains(err.Error(), "currency") {
		t.Fatalf("empty plan currency must be a validation error, got %v", err)
	}
	trial := domain.Plan{Code: "pro", Currency: "USD", Limits: map[string]int{"price_monthly_cents": 1900, "trial_days": 7}}
	if _, err := planPrice(trial, domain.IntervalMonthly); err == nil || !strings.Contains(err.Error(), "trial_days") {
		t.Fatalf("paypal plan with trial_days must be rejected, got %v", err)
	}
}

func TestParseWebhookVerifyUnavailableIs503(t *testing.T) {
	f := newFakePaypal(t, nil)
	f.verifyHTTPStatus = http.StatusInternalServerError
	body := webhookEvent(t, "BILLING.SUBSCRIPTION.ACTIVATED", "subscription", map[string]any{"id": "SUB-1"})
	_, err := testChannel(t, f.srv.URL).ParseWebhook(context.Background(), app.WebhookRequest{Header: paypalHeaders(), Body: body})
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != webx.CodeUnavailable || we.Status != http.StatusServiceUnavailable {
		t.Fatalf("verification dependency failure must be 503 E_UNAVAILABLE, got %v", err)
	}
}

func TestClientRefreshesTokenOn401Once(t *testing.T) {
	var tokenCalls, apiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/oauth2/token":
			n := tokenCalls.Add(1)
			fmt.Fprintf(w, `{"access_token":"tok-%d","expires_in":32400}`, n)
		case "/v1/x":
			n := apiCalls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"name":"AUTHENTICATION_FAILURE"}`)
				return
			}
			if r.Header.Get("Authorization") != "Bearer tok-2" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"ok":true}`)
		}
	}))
	defer srv.Close()
	cl := &Client{ClientID: "c", ClientSecret: "s", BaseURL: srv.URL, HTTP: srv.Client()}
	var out map[string]any
	if err := cl.do(context.Background(), http.MethodGet, "/v1/x", nil, &out); err != nil {
		t.Fatalf("401 must refresh the token and retry once: %v", err)
	}
	if tokenCalls.Load() != 2 || apiCalls.Load() != 2 {
		t.Fatalf("token/api calls = %d/%d, want 2/2", tokenCalls.Load(), apiCalls.Load())
	}
}

func TestRegisterProductDeterministicRequestIDs(t *testing.T) {
	var mu sync.Mutex
	var productIDs, planIDs []string
	f := newFakePaypal(t, func(mux *http.ServeMux, _ *fakePaypal) {
		mux.HandleFunc("/v1/catalogs/products", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				fmt.Fprint(w, `{"products":[],"total_pages":0}`)
				return
			}
			mu.Lock()
			productIDs = append(productIDs, r.Header.Get("PayPal-Request-Id"))
			mu.Unlock()
			fmt.Fprint(w, `{"id":"PROD-9"}`)
		})
		mux.HandleFunc("/v1/billing/plans", func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			planIDs = append(planIDs, r.Header.Get("PayPal-Request-Id"))
			mu.Unlock()
			fmt.Fprint(w, `{"id":"P-9"}`)
		})
	})
	ch := testChannel(t, f.srv.URL)
	for i := 0; i < 2; i++ {
		if _, err := ch.RegisterProduct(context.Background(), plan99(), domain.IntervalMonthly); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(productIDs) != 2 || len(planIDs) != 2 {
		t.Fatalf("got product ids %v / plan ids %v", productIDs, planIDs)
	}
	if productIDs[0] == "" || productIDs[0] != productIDs[1] {
		t.Fatalf("product PayPal-Request-Id must be deterministic, got %v", productIDs)
	}
	if planIDs[0] == "" || planIDs[0] != planIDs[1] {
		t.Fatalf("plan PayPal-Request-Id must be deterministic, got %v", planIDs)
	}
	if productIDs[0] == planIDs[0] {
		t.Fatalf("product and plan request ids must be distinct namespaces, both %q", productIDs[0])
	}
}
