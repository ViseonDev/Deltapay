package checkoutcom

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/psp"
	"github.com/ViseonDev/Deltapay/webhooks"
)

var _ psp.WebhookParser = (*Client)(nil)

// SignatureHeader carries hex(HMAC-SHA256(key, body)).
const SignatureHeader = "Cko-Signature"

type event struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	CreatedOn time.Time `json:"created_on"`
	Data      struct {
		ID        string `json:"id"`
		PaymentID string `json:"payment_id"` // dispute events
		Amount    int64  `json:"amount"`
		Currency  string `json:"currency"`
	} `json:"data"`
}

var eventTypes = map[string]psp.EventType{
	"payment_approved":        psp.EventPaymentAuthorized,
	"payment_captured":        psp.EventPaymentCaptured,
	"payment_declined":        psp.EventPaymentFailed,
	"payment_expired":         psp.EventPaymentFailed,
	"payment_voided":          psp.EventPaymentVoided,
	"payment_refunded":        psp.EventRefundSucceeded,
	"payment_refund_declined": psp.EventRefundFailed,
	"dispute_received":        psp.EventDisputeOpened,
	"dispute_won":             psp.EventDisputeWon,
	"dispute_lost":            psp.EventDisputeLost,
}

// ParseWebhook implements psp.WebhookParser.
//
// Checkout.com signs the body without a timestamp, so replays are stopped
// only by deduplicating on the event ID (webhooks/inbound does that); now is unused.
func (c *Client) ParseWebhook(h http.Header, body []byte, _ time.Time) (psp.Event, error) {
	if !c.verify(h.Get(SignatureHeader), body) {
		return psp.Event{}, webhooks.ErrInvalidSignature
	}
	var e event
	if err := json.Unmarshal(body, &e); err != nil || e.ID == "" {
		return psp.Event{}, psp.ErrInvalidRequest.With("malformed Checkout.com event")
	}
	typ, ok := eventTypes[e.Type]
	if !ok {
		return psp.Event{}, psp.ErrUnhandledEvent.With("Checkout.com event " + e.Type + " not handled")
	}
	out := psp.Event{ID: e.ID, Type: typ, PaymentID: e.Data.ID, OccurredAt: e.CreatedOn.UTC()}
	if e.Data.PaymentID != "" {
		out.PaymentID = e.Data.PaymentID
	}
	if e.Data.Currency != "" {
		cur, err := money.ParseCurrency(e.Data.Currency)
		if err != nil {
			return psp.Event{}, psp.ErrInvalidRequest.With("unknown currency " + e.Data.Currency)
		}
		out.Amount = money.New(e.Data.Amount, cur)
	}
	return out, nil
}

func (c *Client) verify(header string, body []byte) bool {
	got, err := hex.DecodeString(header)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	for _, k := range c.cfg.WebhookKeys {
		m := hmac.New(sha256.New, k)
		m.Write(body)
		if hmac.Equal(got, m.Sum(nil)) {
			return true
		}
	}
	return false
}
