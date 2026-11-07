package checkoutcom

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
		{401, ``, psp.ErrAuthentication},
		{404, ``, psp.ErrNotFound},
		{422, `{"request_id":"r1","error_type":"request_invalid","error_codes":["amount_invalid"]}`, psp.ErrInvalidRequest},
		{422, `{"request_id":"r1","error_type":"request_invalid","error_codes":["refund_amount_exceeds_balance"]}`, psp.ErrInvalidRequest},
		{403, `{"request_id":"r1","error_type":"action_not_allowed"}`, psp.ErrInvalidState},
		{422, `{"request_id":"r1","error_type":"processing_error","error_codes":["payment_not_capturable"]}`, psp.ErrInvalidState},
		{429, ``, psp.ErrRateLimited},
		{503, ``, psp.ErrUnavailable},
	}
	for _, c := range cases {
		err := mapError(c.status, "", []byte(c.body))
		if !errors.Is(err, c.want) {
			t.Errorf("%d %s: %v", c.status, c.body, err)
		}
	}
	if d := psp.DetailOf(mapError(422, "", []byte(`{"request_id":"r9"}`))); d.RequestID != "r9" {
		t.Errorf("request id from body: %+v", d)
	}
}

func TestDeclineKind(t *testing.T) {
	for code, want := range map[string]*errs.Error{
		"20005": psp.ErrCardDeclined, "20051": psp.ErrInsufficientFunds, "30054": psp.ErrExpiredCard,
		"20087": psp.ErrIncorrectCVC, "20059": psp.ErrFraudSuspected, "20154": psp.ErrAuthenticationNeeded,
	} {
		err := declineError(code, "x")
		if !errors.Is(err, want) || !psp.Declined(err) || psp.DetailOf(err).DeclineCode != code {
			t.Errorf("%s: %v", code, err)
		}
	}
}
