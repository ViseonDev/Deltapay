package stripe

import (
	"context"
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

func TestAuthorizeAndCapture(t *testing.T) {
	ctx := context.Background()
	c := New(Config{APIKey: "sk_test", BaseURL: newStub(t).URL})
	p, err := c.Authorize(ctx, psp.AuthorizeRequest{IdempotencyKey: "a1", Amount: money.MustParse("12.30", money.EUR),
		Source: "pm_card_visa", Reference: "order_7"})
	if err != nil || p.Status != psp.StatusAuthorized || p.Reference != "order_7" || p.Amount.Minor() != 1230 {
		t.Fatalf("authorize: %+v, %v", p, err)
	}
	p, err = c.Capture(ctx, psp.CaptureRequest{IdempotencyKey: "c1", PaymentID: p.ID, Amount: money.MustParse("10.00", money.EUR)})
	if err != nil || p.Status != psp.StatusCaptured || p.Captured.Minor() != 1000 {
		t.Fatalf("capture: %+v, %v", p, err)
	}
	if _, err := c.Void(ctx, psp.VoidRequest{IdempotencyKey: "v1", PaymentID: p.ID}); !errors.Is(err, psp.ErrInvalidState) {
		t.Fatalf("void after capture: %v", err)
	}
}

func TestAuthorizeDeclined(t *testing.T) {
	c := New(Config{BaseURL: newStub(t).URL})
	_, err := c.Authorize(context.Background(), psp.AuthorizeRequest{IdempotencyKey: "a1", Amount: money.MustParse("5.00", money.USD), Source: "pm_card_chargeDeclined"})
	if !errors.Is(err, psp.ErrCardDeclined) || psp.DetailOf(err).DeclineCode != "generic_decline" {
		t.Fatalf("got %v", err)
	}
}

func TestAuthorizeRequiresAction(t *testing.T) {
	c := New(Config{BaseURL: newStub(t).URL})
	p, err := c.Authorize(context.Background(), psp.AuthorizeRequest{IdempotencyKey: "a1", Amount: money.MustParse("5.00", money.USD),
		Source: "pm_card_authenticationRequired", ReturnURL: "https://shop.example/return"})
	if err != nil || p.Status != psp.StatusRequiresAction || p.Action == nil || p.Action.URL == "" {
		t.Fatalf("%+v, %v", p, err)
	}
}

func TestToPaymentFailedIntent(t *testing.T) {
	p, err := New(Config{}).toPayment(paymentIntent{ID: "pi_1", Status: "requires_payment_method", Amount: 100, Currency: "eur",
		LastPaymentError: &apiError{Type: "card_error", Code: "card_declined", DeclineCode: "insufficient_funds"}})
	if err != nil || p.Status != psp.StatusFailed || !errors.Is(p.Failure, psp.ErrInsufficientFunds) {
		t.Fatalf("%+v, %v", p, err)
	}
}
