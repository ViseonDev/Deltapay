package checkoutcom

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/psp"
	"github.com/ViseonDev/Deltapay/psp/psptest"
)

func TestConformanceStub(t *testing.T) {
	psptest.Conformance(t, psptest.Harness{
		Provider: New(Config{SecretKey: "sk_sbox_stub", BaseURL: newStub(t).URL}),
		Amount:   money.MustParse("10.00", money.EUR),
		OK:       "tok_ok", Declined: "tok_declined",
	})
}

// TestConformanceSandbox runs against the Checkout.com sandbox when
// DELTAPAY_CKO_SANDBOX_KEY is set. The tokens must be fresh card tokens
// (DELTAPAY_CKO_TOKEN_OK, DELTAPAY_CKO_TOKEN_DECLINED).
func TestConformanceSandbox(t *testing.T) {
	key := os.Getenv("DELTAPAY_CKO_SANDBOX_KEY")
	if key == "" {
		t.Skip("DELTAPAY_CKO_SANDBOX_KEY not set")
	}
	if !strings.HasPrefix(key, "sk_sbox_") {
		t.Fatal("DELTAPAY_CKO_SANDBOX_KEY must be a sandbox key")
	}
	psptest.Conformance(t, psptest.Harness{
		Provider: New(Config{SecretKey: key, BaseURL: SandboxURL}),
		Amount:   money.MustParse("10.00", money.EUR),
		OK:       os.Getenv("DELTAPAY_CKO_TOKEN_OK"), Declined: os.Getenv("DELTAPAY_CKO_TOKEN_DECLINED"),
	})
}

func TestInsufficientFunds(t *testing.T) {
	c := New(Config{BaseURL: newStub(t).URL})
	p, err := c.Authorize(context.Background(), psp.AuthorizeRequest{IdempotencyKey: "k", Amount: money.MustParse("5.00", money.GBP), Source: "tok_insufficient"})
	if !errors.Is(err, psp.ErrInsufficientFunds) || p.Status != psp.StatusFailed {
		t.Fatalf("%+v, %v", p, err)
	}
}

func TestToPayment3DS(t *testing.T) {
	var p payment
	p.ID, p.Status, p.Currency, p.Amount = "pay_1", "Pending", "EUR", 100
	p.Links.Redirect = &struct {
		Href string `json:"href"`
	}{"https://3ds.checkout.com/x"}
	got, err := toPayment(p, false)
	if err != nil || got.Status != psp.StatusRequiresAction || got.Action.URL != "https://3ds.checkout.com/x" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestThreeDecimalAmounts(t *testing.T) {
	c := New(Config{BaseURL: newStub(t).URL})
	_, err := c.Authorize(context.Background(), psp.AuthorizeRequest{IdempotencyKey: "k", Amount: money.MustParse("1.234", money.KWD), Source: "tok_ok"})
	if !errors.Is(err, psp.ErrInvalidRequest) {
		t.Fatal(err)
	}
}
