package stripe

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/psp"
)

var _ psp.Provider = (*Client)(nil)

type refund struct {
	ID            string `json:"id"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	PaymentIntent string `json:"payment_intent"`
	Status        string `json:"status"`
	Created       int64  `json:"created"`
}

// Stripe accepts only these reasons; anything else goes to metadata.
var refundReasons = map[string]bool{"duplicate": true, "fraudulent": true, "requested_by_customer": true}

// Refund implements psp.Provider.
func (c *Client) Refund(ctx context.Context, req psp.RefundRequest) (psp.Refund, error) {
	if err := req.Validate(); err != nil {
		return psp.Refund{}, err
	}
	f := url.Values{"payment_intent": {req.PaymentID}}
	if !req.Amount.IsZero() {
		amount, _, err := toStripe(req.Amount)
		if err != nil {
			return psp.Refund{}, err
		}
		f.Set("amount", strconv.FormatInt(amount, 10))
	}
	switch {
	case refundReasons[req.Reason]:
		f.Set("reason", req.Reason)
	case req.Reason != "":
		f.Set("metadata[reason]", req.Reason)
	}
	var r refund
	if err := c.do(ctx, http.MethodPost, "/v1/refunds", f, req.IdempotencyKey, &r); err != nil {
		return psp.Refund{}, err
	}
	return toRefund(r)
}

func toRefund(r refund) (psp.Refund, error) {
	amount, err := fromStripe(r.Amount, r.Currency)
	if err != nil {
		return psp.Refund{}, psp.ErrUnknown.With("Stripe returned currency " + r.Currency)
	}
	out := psp.Refund{ID: r.ID, PaymentID: r.PaymentIntent, Amount: amount, CreatedAt: time.Unix(r.Created, 0).UTC()}
	switch r.Status {
	case "succeeded":
		out.Status = psp.RefundSucceeded
	case "failed", "canceled":
		out.Status = psp.RefundFailed
	default: // pending, requires_action
		out.Status = psp.RefundPending
	}
	return out, nil
}
