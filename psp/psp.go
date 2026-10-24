// Package psp defines how gpf talks to payment service providers.
//
// The core never imports a provider SDK. Each provider lives in
// its own module under adapters/ and implements [Provider]; this package
// holds the shared types and the normalized errors every adapter maps to,
// so application code handles a decline the same way whoever processed it.
package psp

import (
	"context"
	"net/http"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

// Provider is a payment service provider. Every mutating call carries an
// idempotency key, which adapters forward to the provider, so a call that
// timed out can be sent again safely.
//
// Captures follow the most common model: one capture per payment, for the
// full amount or less; any uncaptured remainder is released.
type Provider interface {
	// Name identifies the provider, e.g. "stripe".
	Name() string
	// Authorize reserves funds, or charges directly when req.Capture is set.
	Authorize(ctx context.Context, req AuthorizeRequest) (Payment, error)
	Capture(ctx context.Context, req CaptureRequest) (Payment, error)
	Void(ctx context.Context, req VoidRequest) (Payment, error)
	Refund(ctx context.Context, req RefundRequest) (Refund, error)
	// Payment fetches the current state, e.g. after a timeout.
	Payment(ctx context.Context, id string) (Payment, error)
}

// WebhookParser verifies and normalizes provider webhooks. Adapters that
// receive webhooks implement it; plug it into webhooks/inbound.
type WebhookParser interface {
	ParseWebhook(h http.Header, body []byte, now time.Time) (Event, error)
}

// Status is a normalized payment status.
type Status string

// Payment statuses.
const (
	StatusRequiresAction    Status = "requires_action" // customer must authenticate, see Payment.Action
	StatusPending           Status = "pending"         // the provider is still deciding
	StatusAuthorized        Status = "authorized"
	StatusCaptured          Status = "captured"
	StatusPartiallyRefunded Status = "partially_refunded"
	StatusRefunded          Status = "refunded"
	StatusVoided            Status = "voided"
	StatusFailed            Status = "failed"
)

// AuthorizeRequest starts a payment.
type AuthorizeRequest struct {
	IdempotencyKey string
	Amount         money.Amount
	// Source is the provider's token or payment method ID for the card or
	// wallet. Never a raw card number.
	Source      string
	Capture     bool   // capture immediately (a "sale")
	Reference   string // your payment or order ID, stored with the provider
	Description string
	ReturnURL   string // where the customer lands after a 3-D Secure challenge
	Metadata    map[string]string
}

// CaptureRequest captures an authorized payment.
type CaptureRequest struct {
	IdempotencyKey string
	PaymentID      string
	Amount         money.Amount // zero value: the full authorized amount
}

// VoidRequest cancels an authorization that was not captured.
type VoidRequest struct {
	IdempotencyKey string
	PaymentID      string
}

// RefundRequest returns captured funds.
type RefundRequest struct {
	IdempotencyKey string
	PaymentID      string
	Amount         money.Amount // zero value: everything captured and not yet refunded
	Reason         string
}

// Payment is a provider payment in normalized form.
type Payment struct {
	ID        string // provider payment ID
	Provider  string
	Status    Status
	Amount    money.Amount // authorized or requested
	Captured  money.Amount
	Refunded  money.Amount
	Reference string
	Action    *Action // set when Status is StatusRequiresAction
	// Failure explains StatusFailed: a normalized error with a ProviderError.
	Failure   error
	CreatedAt time.Time
}

// Action is something the customer must do to continue.
type Action struct {
	Type string // "redirect"
	URL  string
}

// RefundStatus is a normalized refund status.
type RefundStatus string

// Refund statuses.
const (
	RefundPending   RefundStatus = "pending"
	RefundSucceeded RefundStatus = "succeeded"
	RefundFailed    RefundStatus = "failed"
)

// Refund is a provider refund.
type Refund struct {
	ID        string
	PaymentID string
	Amount    money.Amount
	Status    RefundStatus
	CreatedAt time.Time
}

// EventType is a normalized webhook event type.
type EventType string

// Event types. Adapters map provider events to these and skip the rest.
const (
	EventPaymentAuthorized EventType = "payment.authorized"
	EventPaymentCaptured   EventType = "payment.captured"
	EventPaymentFailed     EventType = "payment.failed"
	EventPaymentVoided     EventType = "payment.voided"
	EventRefundSucceeded   EventType = "refund.succeeded"
	EventRefundFailed      EventType = "refund.failed"
	EventDisputeOpened     EventType = "dispute.opened"
	EventDisputeWon        EventType = "dispute.won"
	EventDisputeLost       EventType = "dispute.lost"
)

// Event is a verified provider webhook.
type Event struct {
	ID         string // provider event ID: deduplicate on it
	Type       EventType
	PaymentID  string
	Amount     money.Amount // amount the event is about, when it has one
	OccurredAt time.Time
}
