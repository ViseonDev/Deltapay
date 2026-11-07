package checkoutcom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/psp"
)

func TestDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.Header.Get("Authorization") != "Bearer sk_sbox_x" || r.Header.Get("Cko-Idempotency-Key") != "k1" || in["amount"] != 100.0 {
			t.Errorf("request %v %v", r.Header, in)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"pay_1"}`))
	}))
	defer srv.Close()
	var out struct{ ID string }
	c := New(Config{SecretKey: "sk_sbox_x", BaseURL: srv.URL})
	if err := c.do(context.Background(), http.MethodPost, "/payments", map[string]int{"amount": 100}, "k1", &out); err != nil || out.ID != "pay_1" {
		t.Fatalf("%v %+v", err, out)
	}
	srv.Close()
	if err := c.do(context.Background(), http.MethodGet, "/payments/x", nil, "", &out); !errors.Is(err, psp.ErrTimeout) {
		t.Fatalf("closed server: %v", err)
	}
}
