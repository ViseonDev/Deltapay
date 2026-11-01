package stripe

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// APIVersion is the Stripe API version this adapter is written against.
// It is sent with every request so account defaults cannot change behaviour.
const APIVersion = "2024-06-20"

// Config configures Client.
type Config struct {
	APIKey     string       // secret key, sk_live_... or sk_test_...
	BaseURL    string       // default https://api.stripe.com
	HTTPClient *http.Client // default: 30s timeout
	// WebhookSecrets verify Stripe-Signature (whsec_...); several while rotating.
	WebhookSecrets   [][]byte
	WebhookTolerance time.Duration // default 5 minutes
}

// Client is a psp.Provider and psp.WebhookParser for Stripe.
type Client struct {
	cfg Config
}

// New returns a Client.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.stripe.com"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.WebhookTolerance <= 0 {
		cfg.WebhookTolerance = 5 * time.Minute
	}
	return &Client{cfg: cfg}
}

// Name implements psp.Provider.
func (*Client) Name() string { return "stripe" }

// do sends a request and decodes a 2xx body into out, or returns a psp error.
func (c *Client) do(ctx context.Context, method, path string, form url.Values, idemKey string, out any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, body)
	if err != nil {
		return errs.Wrap(psp.ErrInvalidRequest.Code, "cannot build request", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Stripe-Version", APIVersion)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		// might have reached stripe, might not. caller has to look it up
		return errs.Wrap(psp.ErrTimeout.Code, "no response from Stripe; outcome unknown", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errs.Wrap(psp.ErrTimeout.Code, "reading Stripe response", err)
	}
	if resp.StatusCode >= 300 {
		return mapError(resp.StatusCode, resp.Header.Get("Request-Id"), raw)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return errs.Wrap(psp.ErrUnknown.Code, "cannot decode Stripe response", err)
	}
	return nil
}
