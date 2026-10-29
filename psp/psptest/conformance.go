package psptest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// Harness describes a provider under test.
type Harness struct {
	Provider psp.Provider
	Amount   money.Amount // a small amount the provider accepts, e.g. 10.00 EUR
	OK       string       // source that authorizes without customer action
	Declined string       // source the provider declines
}

// Conformance checks that a Provider follows the psp contract. Run it
// against the Fake, against an adapter's stub server and, when credentials
// are available, against the provider's sandbox:
//
//	func TestConformance(t *testing.T) {
//		psptest.Conformance(t, psptest.Harness{Provider: p, Amount: money.New(1000, eur), OK: "pm_card_visa", Declined: "pm_card_chargeDeclined"})
//	}
func Conformance(t *testing.T, h Harness) {
	t.Helper()
	ctx := context.Background()
	p := h.Provider
	cur := h.Amount.Currency()
	part := func(n, d int64) money.Amount { return money.New(h.Amount.Minor()*n/d, cur) }

	authorize := func(t *testing.T, capture bool) psp.Payment {
		t.Helper()
		pay, err := p.Authorize(ctx, psp.AuthorizeRequest{IdempotencyKey: Key(), Amount: h.Amount, Source: h.OK, Capture: capture, Reference: "conformance"})
		if err != nil {
			t.Fatalf("authorize: %v", err)
		}
		want := psp.StatusAuthorized
		if capture {
			want = psp.StatusCaptured
		}
		if pay.ID == "" || pay.Status != want || pay.Amount != h.Amount {
			t.Fatalf("authorize: got %+v, want status %s", pay, want)
		}
		return pay
	}

	t.Run("authorize then capture in full", func(t *testing.T) {
		pay := authorize(t, false)
		got, err := p.Capture(ctx, psp.CaptureRequest{IdempotencyKey: Key(), PaymentID: pay.ID})
		if err != nil || got.Status != psp.StatusCaptured || got.Captured != h.Amount {
			t.Fatalf("capture: %+v, %v", got, err)
		}
	})

	t.Run("partial capture", func(t *testing.T) {
		pay := authorize(t, false)
		half := part(1, 2)
		got, err := p.Capture(ctx, psp.CaptureRequest{IdempotencyKey: Key(), PaymentID: pay.ID, Amount: half})
		if err != nil || got.Status != psp.StatusCaptured || got.Captured != half {
			t.Fatalf("capture: %+v, %v", got, err)
		}
	})

	t.Run("sale", func(t *testing.T) { authorize(t, true) })

	t.Run("void then capture fails", func(t *testing.T) {
		pay := authorize(t, false)
		got, err := p.Void(ctx, psp.VoidRequest{IdempotencyKey: Key(), PaymentID: pay.ID})
		if err != nil || got.Status != psp.StatusVoided {
			t.Fatalf("void: %+v, %v", got, err)
		}
		if _, err := p.Capture(ctx, psp.CaptureRequest{IdempotencyKey: Key(), PaymentID: pay.ID}); !errors.Is(err, psp.ErrInvalidState) {
			t.Fatalf("capture after void: %v", err)
		}
	})

	t.Run("partial then full refund", func(t *testing.T) {
		pay := authorize(t, true)
		quarter := part(1, 4)
		r, err := p.Refund(ctx, psp.RefundRequest{IdempotencyKey: Key(), PaymentID: pay.ID, Amount: quarter})
		if err != nil || r.Amount != quarter || r.Status == psp.RefundFailed {
			t.Fatalf("refund: %+v, %v", r, err)
		}
		if _, err := p.Refund(ctx, psp.RefundRequest{IdempotencyKey: Key(), PaymentID: pay.ID, Amount: h.Amount}); !errors.Is(err, psp.ErrInvalidRequest) {
			t.Fatalf("over-refund: %v", err)
		}
		r, err = p.Refund(ctx, psp.RefundRequest{IdempotencyKey: Key(), PaymentID: pay.ID})
		if err != nil || r.Amount != part(3, 4) {
			t.Fatalf("refund rest: %+v, %v", r, err)
		}
		got, err := p.Payment(ctx, pay.ID)
		if err != nil || got.Status != psp.StatusRefunded || got.Refunded != h.Amount {
			t.Fatalf("payment after refunds: %+v, %v", got, err)
		}
	})

	t.Run("decline", func(t *testing.T) {
		_, err := p.Authorize(ctx, psp.AuthorizeRequest{IdempotencyKey: Key(), Amount: h.Amount, Source: h.Declined})
		if !psp.Declined(err) {
			t.Fatalf("got %v, want a decline", err)
		}
	})

	t.Run("idempotent authorize", func(t *testing.T) {
		req := psp.AuthorizeRequest{IdempotencyKey: Key(), Amount: h.Amount, Source: h.OK}
		a, err1 := p.Authorize(ctx, req)
		b, err2 := p.Authorize(ctx, req)
		if err1 != nil || err2 != nil || a.ID != b.ID {
			t.Fatalf("replay: %s/%v then %s/%v", a.ID, err1, b.ID, err2)
		}
	})

	t.Run("unknown payment", func(t *testing.T) {
		if _, err := p.Payment(ctx, "does_not_exist_"+Key()); !errors.Is(err, psp.ErrNotFound) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid request is rejected locally", func(t *testing.T) {
		_, err := p.Authorize(ctx, psp.AuthorizeRequest{IdempotencyKey: Key(), Amount: h.Amount, Source: "4242424242424242"})
		if !errors.Is(err, psp.ErrInvalidRequest) {
			t.Fatalf("raw PAN accepted: %v", err)
		}
	})
}

// Key returns a random idempotency key.
func Key() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "gpf_" + hex.EncodeToString(b)
}
