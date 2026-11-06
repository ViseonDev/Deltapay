package stripe

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/psp"
	"github.com/ViseonDev/GoPaymentFramework/webhooks"
)

var whsec = []byte("whsec_test_secret")

func signed(t *testing.T, body string, at time.Time) http.Header {
	t.Helper()
	h := http.Header{}
	h.Set(SignatureHeader, webhooks.Sign(whsec, at, []byte(body)))
	return h
}

func TestParseWebhook(t *testing.T) {
	c := New(Config{WebhookSecrets: [][]byte{whsec}})
	now := time.Unix(1762300000, 0)
	cases := []struct {
		body   string
		typ    psp.EventType
		pay    string
		amount int64
	}{
		{`{"id":"evt_1","type":"payment_intent.succeeded","created":1762300000,"data":{"object":{"id":"pi_1","amount":2000,"amount_received":1500,"currency":"eur"}}}`,
			psp.EventPaymentCaptured, "pi_1", 1500},
		{`{"id":"evt_2","type":"payment_intent.amount_capturable_updated","created":1,"data":{"object":{"id":"pi_2","amount":2000,"currency":"usd"}}}`,
			psp.EventPaymentAuthorized, "pi_2", 2000},
		{`{"id":"evt_3","type":"refund.updated","created":1,"data":{"object":{"id":"re_1","amount":500,"currency":"eur","payment_intent":"pi_1","status":"succeeded"}}}`,
			psp.EventRefundSucceeded, "pi_1", 500},
		{`{"id":"evt_4","type":"charge.dispute.closed","created":1,"data":{"object":{"id":"gpf_1","amount":2000,"currency":"eur","payment_intent":"pi_1","status":"lost"}}}`,
			psp.EventDisputeLost, "pi_1", 2000},
		{`{"id":"evt_5","type":"payment_intent.amount_capturable_updated","created":1,"data":{"object":{"id":"pi_3","amount":1500,"currency":"isk"}}}`,
			psp.EventPaymentAuthorized, "pi_3", 15},
	}
	for _, tc := range cases {
		ev, err := c.ParseWebhook(signed(t, tc.body, now), []byte(tc.body), now)
		if err != nil || ev.Type != tc.typ || ev.PaymentID != tc.pay || ev.Amount.Minor() != tc.amount {
			t.Errorf("%s: %+v, %v", tc.body[:20], ev, err)
		}
	}
}

func TestParseWebhookRejects(t *testing.T) {
	c := New(Config{WebhookSecrets: [][]byte{whsec}})
	now := time.Unix(1762300000, 0)
	body := `{"id":"evt_1","type":"customer.created","created":1,"data":{"object":{"id":"cus_1"}}}`
	if _, err := c.ParseWebhook(signed(t, body, now), []byte(body), now); !errors.Is(err, psp.ErrUnhandledEvent) {
		t.Errorf("unhandled type: %v", err)
	}
	if _, err := c.ParseWebhook(signed(t, body, now), []byte(body+" "), now); !errors.Is(err, webhooks.ErrInvalidSignature) {
		t.Errorf("tampered body: %v", err)
	}
	if _, err := c.ParseWebhook(signed(t, body, now.Add(-time.Hour)), []byte(body), now); !errors.Is(err, webhooks.ErrTimestamp) {
		t.Errorf("old timestamp: %v", err)
	}
}
