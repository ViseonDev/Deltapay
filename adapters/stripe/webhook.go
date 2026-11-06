package stripe

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/psp"
	"github.com/ViseonDev/GoPaymentFramework/webhooks"
)

var _ psp.WebhookParser = (*Client)(nil)

// SignatureHeader carries Stripe's webhook signature, in the scheme of package webhooks.
const SignatureHeader = "Stripe-Signature"

type event struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Created int64  `json:"created"`
	Data    struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// object holds the fields used across PaymentIntent, Refund and Dispute objects.
type object struct {
	ID             string `json:"id"`
	Amount         int64  `json:"amount"`
	AmountReceived int64  `json:"amount_received"`
	Currency       string `json:"currency"`
	PaymentIntent  string `json:"payment_intent"`
	Status         string `json:"status"`
}

// ParseWebhook implements psp.WebhookParser. It verifies Stripe-Signature
// against Config.WebhookSecrets and maps the event; types it does not map
// return psp.ErrUnhandledEvent.
func (c *Client) ParseWebhook(h http.Header, body []byte, now time.Time) (psp.Event, error) {
	if err := webhooks.Verify(c.cfg.WebhookSecrets, h.Get(SignatureHeader), body, now, c.cfg.WebhookTolerance); err != nil {
		return psp.Event{}, err
	}
	var e event
	if err := json.Unmarshal(body, &e); err != nil || e.ID == "" {
		return psp.Event{}, psp.ErrInvalidRequest.With("malformed Stripe event")
	}
	var o object
	if err := json.Unmarshal(e.Data.Object, &o); err != nil {
		return psp.Event{}, psp.ErrInvalidRequest.With("malformed Stripe event object")
	}
	out := psp.Event{ID: e.ID, OccurredAt: time.Unix(e.Created, 0).UTC(), PaymentID: o.PaymentIntent}
	amount := o.Amount
	switch e.Type {
	case "payment_intent.amount_capturable_updated":
		out.Type, out.PaymentID = psp.EventPaymentAuthorized, o.ID
	case "payment_intent.succeeded":
		out.Type, out.PaymentID, amount = psp.EventPaymentCaptured, o.ID, o.AmountReceived
	case "payment_intent.payment_failed":
		out.Type, out.PaymentID = psp.EventPaymentFailed, o.ID
	case "payment_intent.canceled":
		out.Type, out.PaymentID = psp.EventPaymentVoided, o.ID
	case "refund.updated", "charge.refund.updated", "refund.created":
		switch o.Status {
		case "succeeded":
			out.Type = psp.EventRefundSucceeded
		case "failed", "canceled":
			out.Type = psp.EventRefundFailed
		default:
			return out, unhandled(e.Type + " with status " + o.Status)
		}
	case "charge.dispute.created":
		out.Type = psp.EventDisputeOpened
	case "charge.dispute.closed":
		switch o.Status {
		case "won":
			out.Type = psp.EventDisputeWon
		case "lost":
			out.Type = psp.EventDisputeLost
		default: // warning_closed: an inquiry that never became a dispute
			return out, unhandled(e.Type + " with status " + o.Status)
		}
	default:
		return out, unhandled(e.Type)
	}
	if o.Currency != "" {
		a, err := fromStripe(amount, o.Currency)
		if err != nil {
			return psp.Event{}, psp.ErrInvalidRequest.With("unknown currency " + o.Currency)
		}
		out.Amount = a
	}
	return out, nil
}

func unhandled(what string) *errs.Error {
	return psp.ErrUnhandledEvent.With("Stripe event " + what + " not handled")
}
