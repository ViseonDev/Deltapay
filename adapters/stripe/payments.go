package stripe

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// paymentIntent is the subset of a Stripe PaymentIntent the adapter reads.
type paymentIntent struct {
	ID             string            `json:"id"`
	Status         string            `json:"status"`
	Amount         int64             `json:"amount"`
	AmountReceived int64             `json:"amount_received"`
	Currency       string            `json:"currency"`
	Created        int64             `json:"created"`
	Metadata       map[string]string `json:"metadata"`
	NextAction     *struct {
		RedirectToURL *struct {
			URL string `json:"url"`
		} `json:"redirect_to_url"`
	} `json:"next_action"`
	LastPaymentError *apiError `json:"last_payment_error"`
	LatestCharge     *struct {
		AmountRefunded int64 `json:"amount_refunded"`
	} `json:"latest_charge"` // expanded
}

const expandCharge = "expand[]=latest_charge"

// Authorize implements psp.Provider.
func (c *Client) Authorize(ctx context.Context, req psp.AuthorizeRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	amount, cur, err := toStripe(req.Amount)
	if err != nil {
		return psp.Payment{}, err
	}
	f := url.Values{
		"amount":                 {strconv.FormatInt(amount, 10)},
		"currency":               {cur},
		"payment_method":         {req.Source},
		"payment_method_types[]": {"card"},
		"confirm":                {"true"},
		"capture_method":         {"manual"},
		"expand[]":               {"latest_charge"},
	}
	if req.Capture {
		f.Set("capture_method", "automatic")
	}
	if req.ReturnURL != "" {
		f.Set("return_url", req.ReturnURL)
	}
	if req.Description != "" {
		f.Set("description", req.Description)
	}
	for k, v := range req.Metadata {
		f.Set("metadata["+k+"]", v)
	}
	if req.Reference != "" {
		f.Set("metadata[reference]", req.Reference)
	}
	var pi paymentIntent
	if err := c.do(ctx, http.MethodPost, "/v1/payment_intents", f, req.IdempotencyKey, &pi); err != nil {
		return psp.Payment{}, err
	}
	p, err := c.toPayment(pi)
	if err != nil {
		return p, err
	}
	// stripe returns 200 + requires_payment_method for some declines
	if p.Status == psp.StatusFailed {
		return p, p.Failure
	}
	return p, nil
}

// Capture implements psp.Provider.
func (c *Client) Capture(ctx context.Context, req psp.CaptureRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	f := url.Values{"expand[]": {"latest_charge"}}
	if !req.Amount.IsZero() {
		amount, _, err := toStripe(req.Amount)
		if err != nil {
			return psp.Payment{}, err
		}
		f.Set("amount_to_capture", strconv.FormatInt(amount, 10))
	}
	return c.post(ctx, "/v1/payment_intents/"+url.PathEscape(req.PaymentID)+"/capture", f, req.IdempotencyKey)
}

// Void implements psp.Provider.
func (c *Client) Void(ctx context.Context, req psp.VoidRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	f := url.Values{"expand[]": {"latest_charge"}}
	return c.post(ctx, "/v1/payment_intents/"+url.PathEscape(req.PaymentID)+"/cancel", f, req.IdempotencyKey)
}

// Payment implements psp.Provider.
func (c *Client) Payment(ctx context.Context, id string) (psp.Payment, error) {
	if id == "" {
		return psp.Payment{}, psp.ErrInvalidRequest.With("payment ID is required")
	}
	var pi paymentIntent
	if err := c.do(ctx, http.MethodGet, "/v1/payment_intents/"+url.PathEscape(id)+"?"+expandCharge, nil, "", &pi); err != nil {
		return psp.Payment{}, err
	}
	return c.toPayment(pi)
}

func (c *Client) post(ctx context.Context, path string, f url.Values, key string) (psp.Payment, error) {
	var pi paymentIntent
	if err := c.do(ctx, http.MethodPost, path, f, key, &pi); err != nil {
		return psp.Payment{}, err
	}
	return c.toPayment(pi)
}

func (c *Client) toPayment(pi paymentIntent) (psp.Payment, error) {
	amount, err := fromStripe(pi.Amount, pi.Currency)
	if err != nil {
		return psp.Payment{}, psp.ErrUnknown.With("Stripe returned currency " + pi.Currency)
	}
	captured, _ := fromStripe(pi.AmountReceived, pi.Currency)
	refunded := money.Zero(amount.Currency())
	if pi.LatestCharge != nil {
		refunded, _ = fromStripe(pi.LatestCharge.AmountRefunded, pi.Currency)
	}
	p := psp.Payment{
		ID: pi.ID, Provider: "stripe", Amount: amount, Captured: captured, Refunded: refunded,
		Reference: pi.Metadata["reference"], CreatedAt: time.Unix(pi.Created, 0).UTC(),
	}
	switch pi.Status {
	case "requires_action", "requires_confirmation":
		p.Status = psp.StatusRequiresAction
		// TODO: only redirect_to_url is surfaced, use_stripe_sdk isn't
		if pi.NextAction != nil && pi.NextAction.RedirectToURL != nil {
			p.Action = &psp.Action{Type: "redirect", URL: pi.NextAction.RedirectToURL.URL}
		}
	case "processing":
		p.Status = psp.StatusPending
	case "requires_capture":
		p.Status = psp.StatusAuthorized
	case "succeeded":
		p.Status = psp.StatusCaptured
		if refunded.IsPositive() {
			p.Status = psp.StatusPartiallyRefunded
			if refunded == captured {
				p.Status = psp.StatusRefunded
			}
		}
	case "canceled":
		p.Status = psp.StatusVoided
	default: // requires_payment_method: the last attempt failed
		p.Status = psp.StatusFailed
		e := apiError{Type: "card_error", Code: "card_declined"}
		if pi.LastPaymentError != nil {
			e = *pi.LastPaymentError
		}
		p.Failure = psp.NewError(classify(http.StatusPaymentRequired, e), &psp.ProviderError{
			Provider: "stripe", Code: e.Code, DeclineCode: e.DeclineCode, Message: e.Message})
	}
	return p, nil
}
