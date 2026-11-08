package checkoutcom

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/psp"
)

var _ psp.Provider = (*Client)(nil)

type links struct {
	Redirect *struct {
		Href string `json:"href"`
	} `json:"redirect"`
}

// payment covers both the POST /payments response and GET /payments/{id}.
type payment struct {
	ID              string            `json:"id"`
	Status          string            `json:"status"`
	Approved        *bool             `json:"approved"`
	Amount          int64             `json:"amount"`
	Currency        string            `json:"currency"`
	Reference       string            `json:"reference"`
	ResponseCode    string            `json:"response_code"`
	ResponseSummary string            `json:"response_summary"`
	ProcessedOn     time.Time         `json:"processed_on"`
	RequestedOn     time.Time         `json:"requested_on"`
	Metadata        map[string]string `json:"metadata"`
	Balances        *struct {
		TotalCaptured int64 `json:"total_captured"`
		TotalRefunded int64 `json:"total_refunded"`
	} `json:"balances"`
	Links links `json:"_links"`
}

type source struct {
	Type  string `json:"type"`
	Token string `json:"token,omitempty"`
	ID    string `json:"id,omitempty"`
}

type paymentRequest struct {
	Source      source            `json:"source"`
	Amount      int64             `json:"amount"`
	Currency    string            `json:"currency"`
	Capture     bool              `json:"capture"`
	Reference   string            `json:"reference,omitempty"`
	Description string            `json:"description,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	SuccessURL  string            `json:"success_url,omitempty"`
	FailureURL  string            `json:"failure_url,omitempty"`
	ThreeDS     *struct {
		Enabled bool `json:"enabled"`
	} `json:"3ds,omitempty"`
}

var threeDecimal = map[string]bool{"BHD": true, "IQD": true, "JOD": true, "KWD": true, "LYD": true, "OMR": true, "TND": true}

func toMinor(a money.Amount) (int64, error) {
	if threeDecimal[a.Currency().Code()] && a.Minor()%10 != 0 {
		return 0, psp.ErrInvalidRequest.With(fmt.Sprintf("Checkout.com requires %s amounts to end in 0; got %s", a.Currency(), a))
	}
	return a.Minor(), nil
}

// Authorize implements psp.Provider.
func (c *Client) Authorize(ctx context.Context, req psp.AuthorizeRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	amount, err := toMinor(req.Amount)
	if err != nil {
		return psp.Payment{}, err
	}
	src := source{Type: "token", Token: req.Source}
	if strings.HasPrefix(req.Source, "src_") { // a stored payment instrument
		src = source{Type: "id", ID: req.Source}
	}
	body := paymentRequest{Source: src, Amount: amount, Currency: req.Amount.Currency().Code(), Capture: req.Capture,
		Reference: req.Reference, Description: req.Description, Metadata: req.Metadata}
	if req.ReturnURL != "" {
		body.SuccessURL, body.FailureURL = req.ReturnURL, req.ReturnURL
		body.ThreeDS = &struct {
			Enabled bool `json:"enabled"`
		}{true}
	}
	var p payment
	if err := c.do(ctx, http.MethodPost, "/payments", body, req.IdempotencyKey, &p); err != nil {
		return psp.Payment{}, err
	}
	out, err := toPayment(p, req.Capture)
	if err != nil {
		return out, err
	}
	if out.Status == psp.StatusFailed {
		return out, out.Failure
	}
	return out, nil
}

// Capture implements psp.Provider. The capture is final: an uncaptured
// remainder is released.
func (c *Client) Capture(ctx context.Context, req psp.CaptureRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	body := map[string]any{"capture_type": "Final"}
	if !req.Amount.IsZero() {
		amount, err := toMinor(req.Amount)
		if err != nil {
			return psp.Payment{}, err
		}
		body["amount"] = amount
	}
	if err := c.do(ctx, http.MethodPost, "/payments/"+url.PathEscape(req.PaymentID)+"/captures", body, req.IdempotencyKey, nil); err != nil {
		return psp.Payment{}, err
	}
	return c.Payment(ctx, req.PaymentID)
}

// Void implements psp.Provider.
func (c *Client) Void(ctx context.Context, req psp.VoidRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	if err := c.do(ctx, http.MethodPost, "/payments/"+url.PathEscape(req.PaymentID)+"/voids", map[string]any{}, req.IdempotencyKey, nil); err != nil {
		return psp.Payment{}, err
	}
	return c.Payment(ctx, req.PaymentID)
}

// Payment implements psp.Provider.
func (c *Client) Payment(ctx context.Context, id string) (psp.Payment, error) {
	if id == "" {
		return psp.Payment{}, psp.ErrInvalidRequest.With("payment ID is required")
	}
	var p payment
	if err := c.do(ctx, http.MethodGet, "/payments/"+url.PathEscape(id), nil, "", &p); err != nil {
		return psp.Payment{}, err
	}
	return toPayment(p, false)
}

// toPayment normalizes a payment. sale tells a POST response for a sale apart,
// since it carries no balances.
func toPayment(p payment, sale bool) (psp.Payment, error) {
	cur, err := money.ParseCurrency(p.Currency)
	if err != nil {
		return psp.Payment{}, psp.ErrUnknown.With("Checkout.com returned currency " + p.Currency)
	}
	created := p.RequestedOn
	if created.IsZero() {
		created = p.ProcessedOn
	}
	out := psp.Payment{ID: p.ID, Provider: "checkoutcom", Amount: money.New(p.Amount, cur),
		Captured: money.Zero(cur), Refunded: money.Zero(cur), Reference: p.Reference, CreatedAt: created.UTC()}
	if p.Balances != nil {
		out.Captured = money.New(p.Balances.TotalCaptured, cur)
		out.Refunded = money.New(p.Balances.TotalRefunded, cur)
	}
	switch p.Status {
	case "Authorized", "Card Verified":
		out.Status = psp.StatusAuthorized
	case "Captured", "Partially Captured", "Paid":
		out.Status = psp.StatusCaptured
		if p.Balances == nil && sale {
			out.Captured = out.Amount
		}
	case "Partially Refunded":
		out.Status = psp.StatusPartiallyRefunded
	case "Refunded":
		out.Status = psp.StatusRefunded
	case "Voided", "Canceled":
		out.Status = psp.StatusVoided
	case "Pending":
		out.Status = psp.StatusPending
		if p.Links.Redirect != nil {
			out.Status = psp.StatusRequiresAction
			out.Action = &psp.Action{Type: "redirect", URL: p.Links.Redirect.Href}
		}
	default: // Declined, Expired
		out.Status = psp.StatusFailed
		out.Failure = declineError(p.ResponseCode, p.ResponseSummary)
	}
	if p.Approved != nil && !*p.Approved {
		out.Status = psp.StatusFailed
		out.Failure = declineError(p.ResponseCode, p.ResponseSummary)
	}
	return out, nil
}
