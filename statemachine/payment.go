package statemachine

import (
	"fmt"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/money"
)

// Payment error codes.
var (
	ErrAmountExceeded = errs.New("statemachine.amount_exceeded", "amount exceeds what is available")
	ErrInvalidAmount  = errs.New("statemachine.invalid_amount", "invalid amount")
)

// PaymentState is where a card-style payment is in its lifecycle.
type PaymentState string

// Payment states.
const (
	Created           PaymentState = "created"
	RequiresAction    PaymentState = "requires_action" // e.g. 3-D Secure challenge
	Authorized        PaymentState = "authorized"
	PartiallyCaptured PaymentState = "partially_captured"
	Captured          PaymentState = "captured"
	PartiallyRefunded PaymentState = "partially_refunded"
	Refunded          PaymentState = "refunded"
	Voided            PaymentState = "voided"
	Failed            PaymentState = "failed"
	Expired           PaymentState = "expired"
	Disputed          PaymentState = "disputed"
	ChargedBack       PaymentState = "charged_back"
)

// PaymentEventType is something that happens to a payment.
type PaymentEventType string

// Payment events.
const (
	EventRequireAction PaymentEventType = "require_action"
	EventAuthorize     PaymentEventType = "authorize"
	EventCapture       PaymentEventType = "capture" // Amount: captured now
	EventVoid          PaymentEventType = "void"    // releases the uncaptured remainder
	EventRefund        PaymentEventType = "refund"  // Amount: refunded now
	EventFail          PaymentEventType = "fail"
	EventExpire        PaymentEventType = "expire"
	EventDispute       PaymentEventType = "dispute" // Amount: disputed
	EventWinDispute    PaymentEventType = "win_dispute"
	EventLoseDispute   PaymentEventType = "lose_dispute"
)

// paymentGraph lists which events each state accepts. Amount rules decide
// between partial and full targets; see Payment.Apply.
var paymentGraph = MustNew(
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Created}, Event: EventRequireAction, To: RequiresAction},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Created, RequiresAction}, Event: EventAuthorize, To: Authorized},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Created, RequiresAction, Authorized}, Event: EventFail, To: Failed},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{RequiresAction, Authorized}, Event: EventExpire, To: Expired},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Authorized, PartiallyCaptured}, Event: EventCapture, To: Captured},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Authorized, PartiallyCaptured}, Event: EventVoid, To: Voided},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{PartiallyCaptured, Captured, PartiallyRefunded}, Event: EventRefund, To: Refunded},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Captured, PartiallyRefunded, Refunded}, Event: EventDispute, To: Disputed},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Disputed}, Event: EventWinDispute, To: Captured},
	Transition[PaymentState, PaymentEventType]{From: []PaymentState{Disputed}, Event: EventLoseDispute, To: ChargedBack},
)

// PaymentMachine returns the transition table of the payment lifecycle.
func PaymentMachine() *Machine[PaymentState, PaymentEventType] { return paymentGraph }

// PaymentEvent is an event with its amount, when the event carries one.
type PaymentEvent struct {
	Type   PaymentEventType
	Amount money.Amount // capture, refund, dispute
	At     time.Time
	Reason string
}

// Change is one applied event.
type Change struct {
	Event PaymentEvent
	From  PaymentState
	To    PaymentState
}

// Payment tracks a payment's state and amounts. It is a value object: persist
// it however you like, and use Version for optimistic concurrency.
type Payment struct {
	ID         string
	State      PaymentState
	Amount     money.Amount // requested / authorized
	Captured   money.Amount
	Refunded   money.Amount
	Disputed   money.Amount
	Version    int64
	History    []Change
	preDispute PaymentState
}

// NewPayment returns a payment in state Created.
func NewPayment(id string, amount money.Amount) (*Payment, error) {
	if !amount.IsPositive() {
		return nil, ErrInvalidAmount.With("payment amount must be positive")
	}
	z := money.Zero(amount.Currency())
	return &Payment{ID: id, State: Created, Amount: amount, Captured: z, Refunded: z, Disputed: z}, nil
}

// Apply moves the payment with e, or returns an error and leaves it unchanged.
//
//   - capture: amount <= authorized - captured; a partial capture leads to
//     partially_captured, the last one to captured
//   - void: from authorized → voided; from partially_captured the remainder is
//     released and the payment becomes captured
//   - refund: amount <= captured - refunded; partially_refunded until fully refunded
//   - dispute: amount <= captured - refunded; winning restores the prior state
func (p *Payment) Apply(e PaymentEvent) error {
	to, err := paymentGraph.Next(p.State, e.Type)
	if err != nil {
		return err
	}
	next := *p
	switch e.Type {
	case EventCapture:
		if err := p.checkAmount(e.Amount); err != nil {
			return err
		}
		if next.Captured, err = add(p.Captured, e.Amount, p.Amount, "capture"); err != nil {
			return err
		}
		if next.Captured != p.Amount {
			to = PartiallyCaptured
		}
	case EventVoid:
		if p.State == PartiallyCaptured {
			to = Captured
		}
	case EventRefund:
		if err := p.checkAmount(e.Amount); err != nil {
			return err
		}
		if next.Refunded, err = add(p.Refunded, e.Amount, p.Captured, "refund"); err != nil {
			return err
		}
		if next.Refunded != p.Captured {
			to = PartiallyRefunded
		}
	case EventDispute:
		if err := p.checkAmount(e.Amount); err != nil {
			return err
		}
		open, _ := p.Captured.Sub(p.Refunded)
		if c, _ := e.Amount.Cmp(open); c > 0 {
			return ErrAmountExceeded.With(fmt.Sprintf("dispute of %s exceeds %s captured and not refunded", e.Amount, open))
		}
		next.Disputed = e.Amount
		next.preDispute = p.State
	case EventWinDispute:
		to = p.preDispute
		next.Disputed = money.Zero(p.Amount.Currency())
	}
	next.State = to
	next.Version++
	next.History = append(append([]Change(nil), p.History...), Change{Event: e, From: p.State, To: to})
	*p = next
	return nil
}

// Remaining returns the authorized amount not yet captured.
func (p *Payment) Remaining() money.Amount {
	r, _ := p.Amount.Sub(p.Captured)
	return r
}

// Refundable returns the captured amount not yet refunded.
func (p *Payment) Refundable() money.Amount {
	r, _ := p.Captured.Sub(p.Refunded)
	return r
}

func (p *Payment) checkAmount(a money.Amount) error {
	if a.Currency() != p.Amount.Currency() {
		return ErrInvalidAmount.With("amount currency " + a.Currency().Code() + " differs from payment currency " + p.Amount.Currency().Code())
	}
	if !a.IsPositive() {
		return ErrInvalidAmount.With("amount must be positive")
	}
	return nil
}

// add returns sum+a if it stays within limit.
func add(sum, a, limit money.Amount, what string) (money.Amount, error) {
	n, err := sum.Add(a)
	if err != nil {
		return sum, err
	}
	if c, _ := n.Cmp(limit); c > 0 {
		avail, _ := limit.Sub(sum)
		return sum, ErrAmountExceeded.With(fmt.Sprintf("%s of %s exceeds available %s", what, a, avail))
	}
	return n, nil
}
