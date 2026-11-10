package checkoutcom

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/psp"
	"github.com/ViseonDev/Deltapay/webhooks"
)

func sign(key []byte, body string) http.Header {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(body))
	h := http.Header{}
	h.Set(SignatureHeader, hex.EncodeToString(m.Sum(nil)))
	return h
}

func TestParseWebhook(t *testing.T) {
	old, cur := []byte("old-key"), []byte("new-key")
	c := New(Config{WebhookKeys: [][]byte{cur, old}})
	body := `{"id":"evt_1","type":"payment_captured","created_on":"2026-11-10T19:00:00Z","data":{"id":"pay_1","amount":1500,"currency":"EUR"}}`
	for _, k := range [][]byte{cur, old} { // rotation: both keys accepted
		ev, err := c.ParseWebhook(sign(k, body), []byte(body), time.Time{})
		if err != nil || ev.Type != psp.EventPaymentCaptured || ev.PaymentID != "pay_1" || ev.Amount.Minor() != 1500 {
			t.Fatalf("%+v, %v", ev, err)
		}
	}
	dispute := `{"id":"evt_2","type":"dispute_lost","created_on":"2026-11-10T19:00:00Z","data":{"id":"dsp_1","payment_id":"pay_1","amount":1500,"currency":"EUR"}}`
	if ev, err := c.ParseWebhook(sign(cur, dispute), []byte(dispute), time.Time{}); err != nil || ev.PaymentID != "pay_1" || ev.Type != psp.EventDisputeLost {
		t.Fatalf("dispute: %+v, %v", ev, err)
	}
}

func TestParseWebhookRejects(t *testing.T) {
	key := []byte("k")
	c := New(Config{WebhookKeys: [][]byte{key}})
	body := `{"id":"evt_1","type":"card_verified","data":{}}`
	if _, err := c.ParseWebhook(sign(key, body), []byte(body), time.Time{}); !errors.Is(err, psp.ErrUnhandledEvent) {
		t.Errorf("unhandled: %v", err)
	}
	for _, h := range []http.Header{sign([]byte("other"), body), {}, {SignatureHeader: {"zz"}}} {
		if _, err := c.ParseWebhook(h, []byte(body), time.Time{}); !errors.Is(err, webhooks.ErrInvalidSignature) {
			t.Errorf("bad signature %v: %v", h, err)
		}
	}
}
