package psp

import (
	"errors"
	"fmt"

	"github.com/ViseonDev/GoPaymentFramework/errs"
)

// Normalized error codes. Adapters map every provider error to one of these
// and keep the provider's own details in a [ProviderError] in the chain.
var (
	// Card or payment method refused. Not retryable with the same method.
	ErrCardDeclined         = errs.New("psp.card_declined", "payment method declined")
	ErrInsufficientFunds    = errs.New("psp.insufficient_funds", "insufficient funds")
	ErrExpiredCard          = errs.New("psp.expired_card", "card expired")
	ErrIncorrectCVC         = errs.New("psp.incorrect_cvc", "incorrect security code")
	ErrFraudSuspected       = errs.New("psp.fraud_suspected", "payment blocked as suspected fraud")
	ErrAuthenticationNeeded = errs.New("psp.authentication_required", "customer authentication required")

	// The request cannot succeed as sent.
	ErrInvalidRequest = errs.New("psp.invalid_request", "invalid request")
	ErrInvalidState   = errs.New("psp.invalid_state", "operation not allowed in the payment's current state")
	ErrNotFound       = errs.New("psp.not_found", "payment not found")
	ErrUnsupported    = errs.New("psp.unsupported", "operation not supported by this provider")
	ErrAuthentication = errs.New("psp.auth_failed", "provider rejected the API credentials")

	// Transient: retry with the same idempotency key.
	ErrRateLimited = errs.New("psp.rate_limited", "provider rate limit hit")
	ErrUnavailable = errs.New("psp.unavailable", "provider unavailable")
	// ErrTimeout means the outcome is unknown: the request may have been
	// processed. Retry with the same idempotency key, or look the payment up.
	ErrTimeout = errs.New("psp.timeout", "provider did not answer in time")

	ErrUnknown = errs.New("psp.unknown", "unexpected provider error")

	// ErrUnhandledEvent is returned by WebhookParser for a verified event of a
	// type the adapter does not map. Acknowledge it and move on (inbound.ErrSkip).
	ErrUnhandledEvent = errs.New("psp.unhandled_event", "webhook event type not handled")
)

// ProviderError carries the provider's own description of a failure.
// It never contains card data.
type ProviderError struct {
	Provider    string // e.g. "stripe"
	HTTPStatus  int
	Code        string // provider error code, e.g. "card_declined"
	DeclineCode string // issuer reason when the provider exposes it
	Message     string
	RequestID   string // for support tickets
}

func (e *ProviderError) Error() string {
	s := e.Provider
	if e.HTTPStatus != 0 {
		s += fmt.Sprintf(" %d", e.HTTPStatus)
	}
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.DeclineCode != "" {
		s += "/" + e.DeclineCode
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.RequestID != "" {
		s += " (request " + e.RequestID + ")"
	}
	return s
}

// NewError wraps pe with a normalized code.
func NewError(kind *errs.Error, pe *ProviderError) error {
	return errs.Wrap(kind.Code, kind.Message, pe)
}

// Retryable reports whether err is transient, so the same request may be
// sent again with the same idempotency key.
func Retryable(err error) bool {
	return errors.Is(err, ErrRateLimited) || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrTimeout)
}

// Declined reports whether err is a refusal of the payment method, the
// kind of error to show the customer and let them try another method.
func Declined(err error) bool {
	for _, e := range []*errs.Error{ErrCardDeclined, ErrInsufficientFunds, ErrExpiredCard,
		ErrIncorrectCVC, ErrFraudSuspected, ErrAuthenticationNeeded} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// DetailOf returns the ProviderError in err's chain, or nil.
func DetailOf(err error) *ProviderError {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe
	}
	return nil
}
