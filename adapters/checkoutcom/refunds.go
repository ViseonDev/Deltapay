package checkoutcom

import (
	"context"
	"net/http"
	"net/url"

	"github.com/ViseonDev/Deltapay/psp"
)

// Refund implements psp.Provider. Checkout.com processes refunds
// asynchronously: the result is pending until a payment_refunded or
// payment_refund_declined webhook arrives.
func (c *Client) Refund(ctx context.Context, req psp.RefundRequest) (psp.Refund, error) {
	if err := req.Validate(); err != nil {
		return psp.Refund{}, err
	}
	amount := req.Amount
	if amount.IsZero() {
		// always send the amount, otherwise we don't know what got refunded
		p, err := c.Payment(ctx, req.PaymentID)
		if err != nil {
			return psp.Refund{}, err
		}
		if amount, err = p.Captured.Sub(p.Refunded); err != nil || !amount.IsPositive() {
			return psp.Refund{}, psp.ErrInvalidState.With("nothing left to refund")
		}
	}
	minor, err := toMinor(amount)
	if err != nil {
		return psp.Refund{}, err
	}
	body := map[string]any{"amount": minor}
	if req.Reason != "" {
		body["reference"] = req.Reason
	}
	var resp struct {
		ActionID string `json:"action_id"`
	}
	if err := c.do(ctx, http.MethodPost, "/payments/"+url.PathEscape(req.PaymentID)+"/refunds", body, req.IdempotencyKey, &resp); err != nil {
		return psp.Refund{}, err
	}
	return psp.Refund{ID: resp.ActionID, PaymentID: req.PaymentID, Amount: amount, Status: psp.RefundPending}, nil
}
