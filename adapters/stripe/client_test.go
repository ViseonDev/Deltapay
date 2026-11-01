package stripe

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/psp"
)

func TestDoSendsHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk_test_x" || r.Header.Get("Stripe-Version") != APIVersion ||
			r.Header.Get("Idempotency-Key") != "k1" || r.FormValue("amount") != "100" {
			t.Errorf("request %v %v", r.Header, r.Form)
		}
		_, _ = w.Write([]byte(`{"id":"pi_1"}`))
	}))
	defer srv.Close()
	var out struct{ ID string }
	err := New(Config{APIKey: "sk_test_x", BaseURL: srv.URL + "/"}).do(context.Background(), http.MethodPost, "/v1/x", url.Values{"amount": {"100"}}, "k1", &out)
	if err != nil || out.ID != "pi_1" {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestDoErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Request-Id", "req_9")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"type":"card_error","code":"card_declined","decline_code":"insufficient_funds","message":"Your card has insufficient funds."}}`))
	}))
	c := New(Config{BaseURL: srv.URL})
	err := c.do(context.Background(), http.MethodGet, "/v1/x", nil, "", &struct{}{})
	if !errors.Is(err, psp.ErrInsufficientFunds) || psp.DetailOf(err).RequestID != "req_9" {
		t.Fatalf("got %v", err)
	}
	srv.Close()
	// Nothing listening: the outcome is unknown, which is retryable.
	err = c.do(context.Background(), http.MethodGet, "/v1/x", nil, "", &struct{}{})
	if !errors.Is(err, psp.ErrTimeout) || !psp.Retryable(err) {
		t.Fatalf("got %v", err)
	}
}
