package psptest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

var eur = money.MustCurrency("EUR")

func auth(source string, capture bool) psp.AuthorizeRequest {
	return psp.AuthorizeRequest{IdempotencyKey: "auth-" + source, Amount: money.New(1000, eur), Source: source, Capture: capture}
}

func TestFakeLifecycle(t *testing.T) {
	ctx := context.Background()
	f := New(clock.NewFake(time.Date(2026, 10, 27, 20, 0, 0, 0, time.UTC)))
	p, err := f.Authorize(ctx, auth(SourceOK, false))
	if err != nil || p.Status != psp.StatusAuthorized {
		t.Fatalf("authorize: %+v, %v", p, err)
	}
	p, err = f.Capture(ctx, psp.CaptureRequest{IdempotencyKey: "c1", PaymentID: p.ID, Amount: money.New(600, eur)})
	if err != nil || p.Status != psp.StatusCaptured || p.Captured.Minor() != 600 {
		t.Fatalf("capture: %+v, %v", p, err)
	}
	if _, err := f.Capture(ctx, psp.CaptureRequest{IdempotencyKey: "c2", PaymentID: p.ID}); !errors.Is(err, psp.ErrInvalidState) {
		t.Fatalf("second capture: %v", err)
	}
	r, err := f.Refund(ctx, psp.RefundRequest{IdempotencyKey: "r1", PaymentID: p.ID, Amount: money.New(100, eur)})
	if err != nil || r.Amount.Minor() != 100 {
		t.Fatalf("refund: %+v, %v", r, err)
	}
	if _, err := f.Refund(ctx, psp.RefundRequest{IdempotencyKey: "r2", PaymentID: p.ID, Amount: money.New(501, eur)}); !errors.Is(err, psp.ErrInvalidRequest) {
		t.Fatalf("over-refund: %v", err)
	}
	if r, _ := f.Refund(ctx, psp.RefundRequest{IdempotencyKey: "r3", PaymentID: p.ID}); r.Amount.Minor() != 500 {
		t.Fatalf("refund rest: %+v", r)
	}
	if p, _ = f.Payment(ctx, p.ID); p.Status != psp.StatusRefunded {
		t.Fatalf("status %s", p.Status)
	}
}

func TestFakeDeclines(t *testing.T) {
	ctx := context.Background()
	f := New(nil)
	for src, want := range map[string]error{
		SourceDeclined: psp.ErrCardDeclined, SourceInsufficientFunds: psp.ErrInsufficientFunds, SourceExpired: psp.ErrExpiredCard,
	} {
		p, err := f.Authorize(ctx, auth(src, true))
		if !errors.Is(err, want) || !psp.Declined(err) || p.Status != psp.StatusFailed || p.Captured.IsPositive() {
			t.Errorf("%s: %+v, %v", src, p, err)
		}
		if psp.DetailOf(err) == nil {
			t.Errorf("%s: no provider detail", src)
		}
	}
}

func TestFake3DS(t *testing.T) {
	ctx := context.Background()
	f := New(nil)
	p, _ := f.Authorize(ctx, auth(Source3DS, true))
	if p.Status != psp.StatusRequiresAction || p.Action == nil || p.Action.URL == "" {
		t.Fatalf("%+v", p)
	}
	if err := f.CompleteAction(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if p, _ = f.Payment(ctx, p.ID); p.Status != psp.StatusCaptured {
		t.Fatalf("after action: %s", p.Status)
	}
	if err := f.CompleteAction(p.ID, true); !errors.Is(err, psp.ErrInvalidState) {
		t.Fatalf("complete twice: %v", err)
	}
}

func TestFakeIdempotency(t *testing.T) {
	ctx := context.Background()
	f := New(nil)
	a, _ := f.Authorize(ctx, auth(SourceOK, false))
	b, _ := f.Authorize(ctx, auth(SourceOK, false))
	if a.ID != b.ID {
		t.Fatal("replay created a second payment")
	}
	// A replayed decline is the same decline.
	_, e1 := f.Authorize(ctx, auth(SourceDeclined, false))
	_, e2 := f.Authorize(ctx, auth(SourceDeclined, false))
	if !errors.Is(e2, psp.ErrCardDeclined) || e1.Error() != e2.Error() {
		t.Fatalf("decline replay: %v / %v", e1, e2)
	}
	other := auth(SourceOK, false)
	other.Amount = money.New(999, eur)
	if _, err := f.Authorize(ctx, other); !errors.Is(err, psp.ErrInvalidRequest) {
		t.Fatalf("key reuse with new params: %v", err)
	}
}

func TestFakeFailNext(t *testing.T) {
	ctx := context.Background()
	f := New(nil)
	f.FailNext(psp.ErrUnavailable)
	if _, err := f.Authorize(ctx, auth(SourceOK, false)); !errors.Is(err, psp.ErrUnavailable) {
		t.Fatal(err)
	}
	// The key was not consumed: the retry is processed.
	p, err := psp.WithRetry(f, psp.RetryPolicy{}).Authorize(ctx, auth(SourceOK, false))
	if err != nil || p.Status != psp.StatusAuthorized {
		t.Fatalf("%+v, %v", p, err)
	}
	if got := f.Calls(); len(got) != 2 {
		t.Fatalf("calls %v", got)
	}
}
