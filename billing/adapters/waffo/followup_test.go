package waffo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/platform/webx"
)

func TestAPIError_ExportedAndSnippetNotInMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"upstream-internal-detail"}`)
	}))
	defer srv.Close()
	ch := testChannel(t, srv.URL)
	err := ch.CancelSubscription(context.Background(), "ORD_x")
	if err == nil {
		t.Fatal("want cancel error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected exported *APIError, got %T", err)
	}
	if apiErr.Status != http.StatusBadRequest || apiErr.StatusCode() != http.StatusBadRequest {
		t.Fatalf("status = %d/%d", apiErr.Status, apiErr.StatusCode())
	}
	if strings.Contains(err.Error(), "upstream-internal-detail") {
		t.Fatalf("Error() must not embed the upstream body snippet: %v", err)
	}
	if !strings.Contains(apiErr.Snippet, "upstream-internal-detail") {
		t.Fatalf("Snippet should retain the truncated body for structured logging, got %q", apiErr.Snippet)
	}
}

func TestCancelSubscription_RejectsUnexpectedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":{"orderId":"ORD_x","status":"active"}}`)
	}))
	defer srv.Close()
	ch := testChannel(t, srv.URL)
	if err := ch.CancelSubscription(context.Background(), "ORD_x"); err == nil {
		t.Fatal("200 with status=active must not be treated as cancelled")
	}
}

func TestParseWebhook_PaymentIDAnchorAndMalformedEnvelope(t *testing.T) {
	ch := testChannel(t, "https://unused.invalid")
	body := webhookBody("subscription.payment_succeeded", map[string]any{
		"orderId": "ORD_root", "currency": "USD", "chargedAmount": "19.00", "paymentId": "PAY-123",
		"periodNumber": 2, "orderMetadata": map[string]any{"order_id": "ord_123"},
	})
	ev, err := ch.ParseWebhook(context.Background(), app.WebhookRequest{
		Header: map[string][]string{"X-Waffo-Signature": {signWebhook(t, testRSA(t), body, time.Now())}},
		Body:   body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.PaymentIntentRef != "PAY-123" {
		t.Fatalf("paymentId must map to PaymentIntentRef (five-law 6), got %q", ev.PaymentIntentRef)
	}

	malformed := envelopeWithID("", "", "", map[string]any{})
	_, err = ch.ParseWebhook(context.Background(), app.WebhookRequest{
		Header: map[string][]string{"X-Waffo-Signature": {signWebhook(t, testRSA(t), malformed, time.Now())}},
		Body:   malformed,
	})
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != webx.CodeValidation {
		t.Fatalf("missing eventType/id must be rejected as validation, got %v", err)
	}
}
