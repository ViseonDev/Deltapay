package statemachine

import (
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

func eur(v int64) money.Amount { return money.New(v, money.EUR) }

func pay(t *testing.T, amount int64, events ...PaymentEvent) *Payment {
	t.Helper()
	p, err := NewPayment("pay_1", eur(amount))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if err := p.Apply(e); err != nil {
			t.Fatalf("apply %s: %v", e.Type, err)
		}
	}
	return p
}

func ev(t PaymentEventType) PaymentEvent { return PaymentEvent{Type: t} }
func evAmt(t PaymentEventType, v int64) PaymentEvent {
	return PaymentEvent{Type: t, Amount: eur(v)}
}

func TestHappyPath(t *testing.T) {
	p := pay(t, 10000, ev(EventRequireAction), ev(EventAuthorize), evAmt(EventCapture, 10000), evAmt(EventRefund, 2500))
	if p.State != PartiallyRefunded || p.Refundable() != eur(7500) || p.Version != 4 || len(p.History) != 4 {
		t.Fatalf("payment = %+v", p)
	}
	if err := p.Apply(evAmt(EventRefund, 7500)); err != nil || p.State != Refunded {
		t.Fatalf("full refund: %v, %s", err, p.State)
	}
}

func TestPartialCaptures(t *testing.T) {
	p := pay(t, 10000, ev(EventAuthorize), evAmt(EventCapture, 4000))
	if p.State != PartiallyCaptured || p.Remaining() != eur(6000) {
		t.Fatalf("after partial capture: %s, remaining %v", p.State, p.Remaining())
	}
	if err := p.Apply(evAmt(EventCapture, 6001)); !errors.Is(err, ErrAmountExceeded) {
		t.Fatalf("over-capture: err = %v", err)
	}
	if p.State != PartiallyCaptured || p.Captured != eur(4000) {
		t.Fatal("failed event must leave the payment unchanged")
	}
	if err := p.Apply(ev(EventVoid)); err != nil || p.State != Captured || p.Captured != eur(4000) {
		t.Fatalf("void remainder: %v, %s", err, p.State)
	}
	// Refunds are bounded by what was captured, not authorized.
	if err := p.Apply(evAmt(EventRefund, 4001)); !errors.Is(err, ErrAmountExceeded) {
		t.Fatalf("over-refund: err = %v", err)
	}
}

func TestDisputes(t *testing.T) {
	p := pay(t, 5000, ev(EventAuthorize), evAmt(EventCapture, 5000), evAmt(EventRefund, 1000))
	if err := p.Apply(evAmt(EventDispute, 4001)); !errors.Is(err, ErrAmountExceeded) {
		t.Fatalf("dispute above open amount: err = %v", err)
	}
	if err := p.Apply(evAmt(EventDispute, 4000)); err != nil || p.State != Disputed {
		t.Fatalf("dispute: %v", err)
	}
	if err := p.Apply(evAmt(EventRefund, 1)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("refund during dispute: err = %v", err)
	}
	if err := p.Apply(ev(EventWinDispute)); err != nil || p.State != PartiallyRefunded || !p.Disputed.IsZero() {
		t.Fatalf("won dispute: %v, %s", err, p.State)
	}
	if err := p.Apply(evAmt(EventDispute, 4000)); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(ev(EventLoseDispute)); err != nil || p.State != ChargedBack || !p.Remaining().IsZero() {
		t.Fatalf("lost dispute: %v, %s", err, p.State)
	}
}

func TestInvalidEvents(t *testing.T) {
	tests := []struct {
		name   string
		before []PaymentEvent
		e      PaymentEvent
		want   error
	}{
		{"capture before authorize", nil, evAmt(EventCapture, 1), ErrInvalidTransition},
		{"refund before capture", []PaymentEvent{ev(EventAuthorize)}, evAmt(EventRefund, 1), ErrInvalidTransition},
		{"void after capture", []PaymentEvent{ev(EventAuthorize), evAmt(EventCapture, 100)}, ev(EventVoid), ErrInvalidTransition},
		{"authorize twice", []PaymentEvent{ev(EventAuthorize)}, ev(EventAuthorize), ErrInvalidTransition},
		{"anything after failed", []PaymentEvent{ev(EventFail)}, ev(EventAuthorize), ErrInvalidTransition},
		{"zero capture", []PaymentEvent{ev(EventAuthorize)}, evAmt(EventCapture, 0), ErrInvalidAmount},
		{"wrong currency", []PaymentEvent{ev(EventAuthorize)}, PaymentEvent{Type: EventCapture, Amount: money.New(1, money.USD)}, ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := pay(t, 100, tt.before...)
			before := *p
			if err := p.Apply(tt.e); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if p.State != before.State || p.Version != before.Version {
				t.Fatal("payment changed on error")
			}
		})
	}
	if _, err := NewPayment("p", eur(0)); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("zero payment: err = %v", err)
	}
}

func TestTerminalStates(t *testing.T) {
	m := PaymentMachine()
	// Refunded is not terminal: a fully refunded payment can still be disputed.
	for _, s := range []PaymentState{Voided, Failed, Expired, ChargedBack} {
		if !m.Terminal(s) {
			t.Errorf("%s should be terminal", s)
		}
	}
}
