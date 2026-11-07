package checkoutcom

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// mapError maps an HTTP error response.
// https://www.checkout.com/docs/developer-resources/codes/error-codes
func mapError(status int, requestID string, body []byte) error {
	var e struct {
		RequestID  string   `json:"request_id"`
		ErrorType  string   `json:"error_type"`
		ErrorCodes []string `json:"error_codes"`
	}
	_ = json.Unmarshal(body, &e)
	if requestID == "" {
		requestID = e.RequestID
	}
	pe := &psp.ProviderError{Provider: "checkoutcom", HTTPStatus: status, Code: e.ErrorType,
		Message: strings.Join(e.ErrorCodes, ", "), RequestID: requestID}
	return psp.NewError(classify(status, e.ErrorCodes), pe)
}

func classify(status int, codes []string) *errs.Error {
	has := func(c string) bool { return slices.Contains(codes, c) }
	switch {
	case status == http.StatusUnauthorized:
		return psp.ErrAuthentication
	case status == http.StatusNotFound:
		return psp.ErrNotFound
	case status == http.StatusTooManyRequests, status == http.StatusConflict:
		return psp.ErrRateLimited
	case status >= 500:
		return psp.ErrUnavailable
	case status == http.StatusForbidden, has("action_not_allowed"), has("payment_not_capturable"), has("payment_not_voidable"):
		return psp.ErrInvalidState
	case status >= 400:
		return psp.ErrInvalidRequest
	}
	return psp.ErrUnknown
}

// declineKind maps a payment response code (20xxx soft, 30xxx hard declines).
// https://www.checkout.com/docs/developer-resources/codes/api-response-codes
func declineKind(code string) *errs.Error {
	switch code {
	case "20051":
		return psp.ErrInsufficientFunds
	case "20054", "30054":
		return psp.ErrExpiredCard
	case "20082", "20087":
		return psp.ErrIncorrectCVC
	case "20059", "30004", "30007", "30041", "30043", "20183":
		return psp.ErrFraudSuspected
	case "20154", "20150", "20151", "20152", "20153":
		return psp.ErrAuthenticationNeeded
	}
	return psp.ErrCardDeclined
}

func declineError(code, summary string) error {
	return psp.NewError(declineKind(code), &psp.ProviderError{Provider: "checkoutcom", Code: "declined",
		DeclineCode: code, Message: summary})
}
