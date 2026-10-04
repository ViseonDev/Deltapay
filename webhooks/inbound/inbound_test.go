package inbound

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/webhooks"
)

func TestHMACVerifier(t *testing.T) {
	now := time.Unix(1_760_000_000, 0)
	body := []byte(`{"id":"evt_1","type":"x"}`)
	v := HMAC{Header: "Stripe-Signature", Secrets: [][]byte{[]byte("k")}, Clock: clock.NewFake(now)}
	h := http.Header{}
	h.Set("Stripe-Signature", webhooks.Sign([]byte("k"), now, body))
	if err := v.Verify(h, body); err != nil {
		t.Fatal(err)
	}
	h.Set("Stripe-Signature", webhooks.Sign([]byte("other"), now, body))
	if err := v.Verify(h, body); !errors.Is(err, webhooks.ErrInvalidSignature) {
		t.Fatalf("err = %v", err)
	}
	if err := (HMAC{Secrets: [][]byte{[]byte("k")}, Clock: clock.NewFake(now)}).Verify(http.Header{}, body); !errors.Is(err, webhooks.ErrMalformedSignature) {
		t.Fatalf("missing header: err = %v", err)
	}
}

func TestParseJSON(t *testing.T) {
	e, err := ParseJSON([]byte(`{"id":"evt_1","type":"payment.captured","data":{}}`))
	if err != nil || e.ID != "evt_1" || e.Type != "payment.captured" {
		t.Fatalf("ParseJSON = %+v, %v", e, err)
	}
	for _, bad := range []string{``, `[]`, `{"id":"x"}`, `{"type":"x"}`, `{"id":1,"type":"x"}`} {
		if _, err := ParseJSON([]byte(bad)); !errors.Is(err, ErrInvalidEvent) {
			t.Errorf("ParseJSON(%q) err = %v", bad, err)
		}
	}
}
