package stripe

import (
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

func TestMapError(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   *errs.Error
	}{
		{402, `{"error":{"type":"card_error","code":"card_declined","decline_code":"generic_decline"}}`, psp.ErrCardDeclined},
		{402, `{"error":{"type":"card_error","code":"card_declined","decline_code":"insufficient_funds"}}`, psp.ErrInsufficientFunds},
		{402, `{"error":{"type":"card_error","code":"card_declined","decline_code":"fraudulent"}}`, psp.ErrFraudSuspected},
		{402, `{"error":{"type":"card_error","code":"expired_card"}}`, psp.ErrExpiredCard},
		{402, `{"error":{"type":"card_error","code":"incorrect_cvc"}}`, psp.ErrIncorrectCVC},
		{402, `{"error":{"type":"card_error","code":"authentication_required","decline_code":"authentication_required"}}`, psp.ErrAuthenticationNeeded},
		{400, `{"error":{"type":"invalid_request_error","code":"payment_intent_unexpected_state"}}`, psp.ErrInvalidState},
		{400, `{"error":{"type":"invalid_request_error","code":"charge_already_refunded"}}`, psp.ErrInvalidState},
		{404, `{"error":{"type":"invalid_request_error","code":"resource_missing"}}`, psp.ErrNotFound},
		{400, `{"error":{"type":"invalid_request_error","code":"amount_too_small"}}`, psp.ErrInvalidRequest},
		{400, `{"error":{"type":"idempotency_error"}}`, psp.ErrInvalidRequest},
		{401, `{"error":{"type":"invalid_request_error"}}`, psp.ErrAuthentication},
		{409, `{"error":{"type":"invalid_request_error","code":"lock_timeout"}}`, psp.ErrRateLimited},
		{429, `{"error":{"type":"invalid_request_error","code":"rate_limit"}}`, psp.ErrRateLimited},
		{502, `<html>bad gateway</html>`, psp.ErrUnavailable},
	}
	for _, c := range cases {
		err := mapError(c.status, "req_42", []byte(c.body))
		if !errors.Is(err, c.want) {
			t.Errorf("%d %s: got %v, want %s", c.status, c.body, err, c.want.Code)
		}
		if d := psp.DetailOf(err); d == nil || d.RequestID != "req_42" || d.HTTPStatus != c.status {
			t.Errorf("%d: detail %+v", c.status, d)
		}
	}
}
