package checkoutcom

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// Base URLs.
const (
	LiveURL    = "https://api.checkout.com"
	SandboxURL = "https://api.sandbox.checkout.com"
)

// Config configures Client.
type Config struct {
	SecretKey  string       // sk_... (sk_sbox_... in the sandbox)
	BaseURL    string       // default LiveURL
	HTTPClient *http.Client // default: 30s timeout
	// WebhookKeys verify Cko-Signature; several while rotating.
	WebhookKeys [][]byte
}

// Client is a psp.Provider and psp.WebhookParser for Checkout.com.
type Client struct {
	cfg Config
}

// New returns a Client.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = LiveURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{cfg: cfg}
}

// Name implements psp.Provider.
func (*Client) Name() string { return "checkoutcom" }

func (c *Client) do(ctx context.Context, method, path string, in any, idemKey string, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return errs.Wrap(psp.ErrInvalidRequest.Code, "cannot encode request", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, body)
	if err != nil {
		return errs.Wrap(psp.ErrInvalidRequest.Code, "cannot build request", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.SecretKey)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idemKey != "" {
		req.Header.Set("Cko-Idempotency-Key", idemKey)
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return errs.Wrap(psp.ErrTimeout.Code, "no response from Checkout.com; outcome unknown", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errs.Wrap(psp.ErrTimeout.Code, "reading Checkout.com response", err)
	}
	if resp.StatusCode >= 300 {
		return mapError(resp.StatusCode, resp.Header.Get("Cko-Request-Id"), raw)
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return errs.Wrap(psp.ErrUnknown.Code, "cannot decode Checkout.com response", err)
	}
	return nil
}
