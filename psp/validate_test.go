package psp

import (
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

func TestAuthorizeValidate(t *testing.T) {
	eur := money.MustCurrency("EUR")
	ok := AuthorizeRequest{IdempotencyKey: "k1", Amount: money.New(1000, eur), Source: "pm_card_visa"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(r *AuthorizeRequest){
		"no key":      func(r *AuthorizeRequest) { r.IdempotencyKey = "" },
		"zero amount": func(r *AuthorizeRequest) { r.Amount = money.Zero(eur) },
		"no currency": func(r *AuthorizeRequest) { r.Amount = money.Amount{} },
		"no source":   func(r *AuthorizeRequest) { r.Source = "" },
		"raw PAN":     func(r *AuthorizeRequest) { r.Source = "4242 4242 4242 4242" },
		"dashed PAN":  func(r *AuthorizeRequest) { r.Source = "4000-0566-5566-5556" },
	}
	for name, mutate := range bad {
		r := ok
		mutate(&r)
		if err := r.Validate(); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOperationValidate(t *testing.T) {
	eur := money.MustCurrency("EUR")
	if err := (CaptureRequest{IdempotencyKey: "k", PaymentID: "pi_1"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		CaptureRequest{PaymentID: "pi_1"}.Validate(),
		CaptureRequest{IdempotencyKey: "k"}.Validate(),
		CaptureRequest{IdempotencyKey: "k", PaymentID: "pi_1", Amount: money.New(-1, eur)}.Validate(),
		VoidRequest{IdempotencyKey: "k"}.Validate(),
		RefundRequest{PaymentID: "pi_1"}.Validate(),
	} {
		if !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("got %v", err)
		}
	}
}

func TestLooksLikePAN(t *testing.T) {
	for s, want := range map[string]bool{
		"4242424242424242": true, "4242 4242 4242 4242": true, "378282246310005": true,
		"pm_123": false, "12345": false, "tok_4242424242424242": false, "12345678901234567890": false,
	} {
		if looksLikePAN(s) != want {
			t.Errorf("looksLikePAN(%q) = %v", s, !want)
		}
	}
}
