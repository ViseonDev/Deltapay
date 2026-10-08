// Package outbound delivers webhooks to your customers' endpoints.
//
// It plugs into the outbox: a [Dispatcher] is an outbox.Publisher that fans an
// event out into one delivery per subscribed endpoint, and a [Sender] posts
// deliveries with a signature (package webhooks), retrying each endpoint on
// its own schedule. A slow or broken endpoint never delays the others.
//
// Delivery is at least once and unordered; receivers deduplicate on the
// Gpf-Event-Id header. A 410 Gone response disables the endpoint.
package outbound

import (
	"context"
	"crypto/rand"
	"net/url"
	"strings"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// Error codes returned by this package.
var (
	ErrInvalidEndpoint  = errs.New("webhooks.invalid_endpoint", "invalid webhook endpoint")
	ErrEndpointNotFound = errs.New("webhooks.endpoint_not_found", "webhook endpoint not found")
	ErrBlockedAddress   = errs.New("webhooks.blocked_address", "endpoint resolves to a blocked address")
)

// Endpoint is a customer URL subscribed to topics.
type Endpoint struct {
	ID        string
	OwnerID   string
	URL       string
	Secret    []byte   // signing secret, see NewSecret
	Topics    []string // exact topics, "prefix.*" or "*"
	Active    bool
	CreatedAt time.Time
}

// Wants reports whether the endpoint subscribes to topic.
func (e Endpoint) Wants(topic string) bool {
	for _, t := range e.Topics {
		switch {
		case t == "*", t == topic:
			return true
		case strings.HasSuffix(t, ".*") && strings.HasPrefix(topic, strings.TrimSuffix(t, "*")):
			return true
		}
	}
	return false
}

// Delivery is one event to send to one endpoint.
type Delivery struct {
	ID         string
	EndpointID string
	EventID    string
	Topic      string
	Payload    []byte
	Attempts   int // including the current one
	CreatedAt  time.Time
	// Set on claimed deliveries.
	URL    string
	Secret []byte
}

// Store persists endpoints and deliveries. See the postgres subpackage.
type Store interface {
	CreateEndpoint(ctx context.Context, db pg.DBTX, e Endpoint) error
	Endpoint(ctx context.Context, db pg.DBTX, id string) (Endpoint, error)
	ActiveEndpoints(ctx context.Context, db pg.DBTX) ([]Endpoint, error)
	SetActive(ctx context.Context, db pg.DBTX, id string, active bool, now time.Time) error

	// Enqueue inserts deliveries, ignoring ones already present for (endpoint, event).
	Enqueue(ctx context.Context, tx pg.DBTX, ds []Delivery) error
	// Claim leases due deliveries of active endpoints until now+lease.
	Claim(ctx context.Context, db pg.DBTX, now time.Time, lease time.Duration, limit int) ([]Delivery, error)
	MarkDelivered(ctx context.Context, db pg.DBTX, id string, now time.Time, status int) error
	MarkFailed(ctx context.Context, db pg.DBTX, id string, next time.Time, status int, lastErr string) error
	MarkDead(ctx context.Context, db pg.DBTX, id string, now time.Time, status int, lastErr string) error
}

// NewSecret returns 32 random bytes for signing.
func NewSecret() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms
	return b
}

// ValidateURL accepts absolute https URLs without credentials. allowHTTP permits
// plain http, for development only.
func ValidateURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return ErrInvalidEndpoint.With("endpoint URL must be absolute")
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && allowHTTP:
	default:
		return ErrInvalidEndpoint.With("endpoint URL must use https")
	}
	if u.User != nil {
		return ErrInvalidEndpoint.With("endpoint URL must not contain credentials")
	}
	if u.Fragment != "" {
		return ErrInvalidEndpoint.With("endpoint URL must not contain a fragment")
	}
	if len(raw) > 2048 {
		return ErrInvalidEndpoint.With("endpoint URL too long")
	}
	return nil
}
