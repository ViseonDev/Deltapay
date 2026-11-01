package stripe

import (
	"encoding/json"
	"net/http"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

type apiError struct {
	Type        string `json:"type"`
	Code        string `json:"code"`
	DeclineCode string `json:"decline_code"`
	Message     string `json:"message"`
}

// mapError turns a Stripe error response into a normalized psp error.
// https://docs.stripe.com/error-codes and https://docs.stripe.com/declines/codes
func mapError(status int, requestID string, body []byte) error {
	var env struct {
		Error apiError `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	e := env.Error
	pe := &psp.ProviderError{Provider: "stripe", HTTPStatus: status, Code: e.Code,
		DeclineCode: e.DeclineCode, Message: e.Message, RequestID: requestID}
	return psp.NewError(classify(status, e), pe)
}

func classify(status int, e apiError) *errs.Error {
	switch {
	case e.Type == "card_error":
		return cardError(e)
	case e.Type == "idempotency_error":
		return psp.ErrInvalidRequest
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return psp.ErrAuthentication
	case status == http.StatusTooManyRequests, status == http.StatusConflict:
		// 409 = same idempotency key still in flight
		return psp.ErrRateLimited
	case status >= 500:
		return psp.ErrUnavailable
	case e.Code == "resource_missing" || status == http.StatusNotFound:
		return psp.ErrNotFound
	case e.Code == "payment_intent_unexpected_state", e.Code == "charge_already_refunded",
		e.Code == "charge_already_captured", e.Code == "charge_expired_for_capture":
		return psp.ErrInvalidState
	case e.Code == "authentication_required":
		return psp.ErrAuthenticationNeeded
	case status >= 400 && status < 500:
		return psp.ErrInvalidRequest
	}
	return psp.ErrUnknown
}

func cardError(e apiError) *errs.Error {
	switch e.DeclineCode {
	case "insufficient_funds":
		return psp.ErrInsufficientFunds
	case "fraudulent", "stolen_card", "lost_card", "merchant_blacklist":
		return psp.ErrFraudSuspected
	case "authentication_required":
		return psp.ErrAuthenticationNeeded
	case "expired_card":
		return psp.ErrExpiredCard
	case "incorrect_cvc":
		return psp.ErrIncorrectCVC
	}
	switch e.Code {
	case "expired_card":
		return psp.ErrExpiredCard
	case "incorrect_cvc":
		return psp.ErrIncorrectCVC
	case "authentication_required":
		return psp.ErrAuthenticationNeeded
	}
	return psp.ErrCardDeclined
}
