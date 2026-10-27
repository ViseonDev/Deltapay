// Package psptest provides an in-memory payment provider for tests and a
// conformance suite every adapter runs.
package psptest

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// Test sources understood by Fake, in the spirit of provider test cards.
const (
	SourceOK                = "tok_ok"
	SourceDeclined          = "tok_declined"
	SourceInsufficientFunds = "tok_insufficient_funds"
	SourceExpired           = "tok_expired"
	Source3DS               = "tok_3ds" // requires action; see Fake.CompleteAction
)

// Fake is an in-memory psp.Provider. It is safe for concurrent use.
type Fake struct {
	clock clock.Clock

	mu       sync.Mutex
	seq      int
	payments map[string]*psp.Payment
	seen     map[string]replay // idempotency key → first request and response
	failNext []error
	calls    []string
}

type replay struct {
	req  any
	resp any
	err  error
}

// New returns a Fake. c may be nil for the system clock.
func New(c clock.Clock) *Fake {
	if c == nil {
		c = clock.System{}
	}
	return &Fake{clock: c, payments: map[string]*psp.Payment{}, seen: map[string]replay{}}
}

var _ psp.Provider = (*Fake)(nil)

// Name implements psp.Provider.
func (*Fake) Name() string { return "fake" }

// FailNext makes the next calls fail with errs, in order, before any processing,
// like a provider that is down. The idempotency key is not consumed.
func (f *Fake) FailNext(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNext = append(f.failNext, errs...)
}

// Calls returns the operations received so far, e.g. "authorize", "capture".
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// CompleteAction finishes the customer step of a 3-D Secure payment: the
// payment becomes authorized (or captured for a sale), or failed.
func (f *Fake) CompleteAction(id string, ok bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, found := f.payments[id]
	if !found {
		return psp.ErrNotFound
	}
	if p.Status != psp.StatusRequiresAction {
		return psp.ErrInvalidState.With("payment does not require action")
	}
	p.Action = nil
	switch {
	case !ok:
		p.Status = psp.StatusFailed
		p.Failure = decline(psp.ErrAuthenticationNeeded, "authentication_failed")
	case p.Captured.IsPositive():
		p.Status = psp.StatusCaptured
	default:
		p.Status = psp.StatusAuthorized
	}
	return nil
}

// begin records the call, applies injected failures and idempotent replays.
// done is false when the caller must process the request and then call save.
func (f *Fake) begin(op, key string, req any) (resp any, err error, done bool) {
	f.calls = append(f.calls, op)
	if len(f.failNext) > 0 {
		err = f.failNext[0]
		f.failNext = f.failNext[1:]
		return nil, err, true
	}
	if key == "" {
		return nil, nil, false
	}
	if r, ok := f.seen[op+"\x00"+key]; ok {
		if !reflect.DeepEqual(r.req, req) {
			return nil, psp.ErrInvalidRequest.With("idempotency key reused with different parameters"), true
		}
		return r.resp, r.err, true
	}
	return nil, nil, false
}

func (f *Fake) save(op, key string, req, resp any, err error) {
	f.seen[op+"\x00"+key] = replay{req: req, resp: resp, err: err}
}

// Authorize implements psp.Provider.
func (f *Fake) Authorize(_ context.Context, req psp.AuthorizeRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, err, done := f.begin("authorize", req.IdempotencyKey, req); done {
		p, _ := r.(psp.Payment)
		return p, err
	}
	f.seq++
	z := money.Zero(req.Amount.Currency())
	p := &psp.Payment{
		ID: fmt.Sprintf("fake_pay_%d", f.seq), Provider: "fake", Amount: req.Amount,
		Captured: z, Refunded: z, Reference: req.Reference, CreatedAt: f.clock.Now(),
	}
	var err error
	switch req.Source {
	case SourceDeclined:
		err = decline(psp.ErrCardDeclined, "generic_decline")
	case SourceInsufficientFunds:
		err = decline(psp.ErrInsufficientFunds, "insufficient_funds")
	case SourceExpired:
		err = decline(psp.ErrExpiredCard, "expired_card")
	case Source3DS:
		p.Status = psp.StatusRequiresAction
		p.Action = &psp.Action{Type: "redirect", URL: "https://fake.test/3ds/" + p.ID}
	default:
		p.Status = psp.StatusAuthorized
	}
	if req.Capture {
		p.Captured = req.Amount
		if p.Status == psp.StatusAuthorized {
			p.Status = psp.StatusCaptured
		}
	}
	if err != nil {
		p.Status, p.Failure, p.Captured = psp.StatusFailed, err, z
	}
	f.payments[p.ID] = p
	out := *p
	f.save("authorize", req.IdempotencyKey, req, out, err)
	return out, err
}

// Capture implements psp.Provider.
func (f *Fake) Capture(_ context.Context, req psp.CaptureRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, err, done := f.begin("capture", req.IdempotencyKey, req); done {
		p, _ := r.(psp.Payment)
		return p, err
	}
	out, err := f.capture(req)
	f.save("capture", req.IdempotencyKey, req, out, err)
	return out, err
}

func (f *Fake) capture(req psp.CaptureRequest) (psp.Payment, error) {
	p, ok := f.payments[req.PaymentID]
	if !ok {
		return psp.Payment{}, psp.ErrNotFound.With("payment " + req.PaymentID + " not found")
	}
	if p.Status != psp.StatusAuthorized {
		return psp.Payment{}, psp.ErrInvalidState.With("cannot capture a " + string(p.Status) + " payment")
	}
	amt := req.Amount
	if amt.IsZero() {
		amt = p.Amount
	}
	if err := within(amt, p.Amount, "capture"); err != nil {
		return psp.Payment{}, err
	}
	p.Captured, p.Status = amt, psp.StatusCaptured
	return *p, nil
}

// Void implements psp.Provider.
func (f *Fake) Void(_ context.Context, req psp.VoidRequest) (psp.Payment, error) {
	if err := req.Validate(); err != nil {
		return psp.Payment{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, err, done := f.begin("void", req.IdempotencyKey, req); done {
		p, _ := r.(psp.Payment)
		return p, err
	}
	var out psp.Payment
	var err error
	p, ok := f.payments[req.PaymentID]
	switch {
	case !ok:
		err = psp.ErrNotFound.With("payment " + req.PaymentID + " not found")
	case p.Status != psp.StatusAuthorized && p.Status != psp.StatusRequiresAction:
		err = psp.ErrInvalidState.With("cannot void a " + string(p.Status) + " payment")
	default:
		p.Status, p.Action = psp.StatusVoided, nil
		out = *p
	}
	f.save("void", req.IdempotencyKey, req, out, err)
	return out, err
}

// Refund implements psp.Provider.
func (f *Fake) Refund(_ context.Context, req psp.RefundRequest) (psp.Refund, error) {
	if err := req.Validate(); err != nil {
		return psp.Refund{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, err, done := f.begin("refund", req.IdempotencyKey, req); done {
		rf, _ := r.(psp.Refund)
		return rf, err
	}
	out, err := f.refund(req)
	f.save("refund", req.IdempotencyKey, req, out, err)
	return out, err
}

func (f *Fake) refund(req psp.RefundRequest) (psp.Refund, error) {
	p, ok := f.payments[req.PaymentID]
	if !ok {
		return psp.Refund{}, psp.ErrNotFound.With("payment " + req.PaymentID + " not found")
	}
	if p.Status != psp.StatusCaptured && p.Status != psp.StatusPartiallyRefunded {
		return psp.Refund{}, psp.ErrInvalidState.With("cannot refund a " + string(p.Status) + " payment")
	}
	left, _ := p.Captured.Sub(p.Refunded)
	amt := req.Amount
	if amt.IsZero() {
		amt = left
	}
	if err := within(amt, left, "refund"); err != nil {
		return psp.Refund{}, err
	}
	p.Refunded, _ = p.Refunded.Add(amt)
	p.Status = psp.StatusPartiallyRefunded
	if p.Refunded == p.Captured {
		p.Status = psp.StatusRefunded
	}
	f.seq++
	return psp.Refund{ID: fmt.Sprintf("fake_re_%d", f.seq), PaymentID: p.ID, Amount: amt,
		Status: psp.RefundSucceeded, CreatedAt: f.clock.Now()}, nil
}

// Payment implements psp.Provider.
func (f *Fake) Payment(_ context.Context, id string) (psp.Payment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err, done := f.begin("payment", "", nil); done {
		return psp.Payment{}, err
	}
	p, ok := f.payments[id]
	if !ok {
		return psp.Payment{}, psp.ErrNotFound.With("payment " + id + " not found")
	}
	return *p, nil
}

func within(amt, limit money.Amount, what string) error {
	c, err := amt.Cmp(limit)
	if err != nil {
		return psp.ErrInvalidRequest.With(what + " currency differs from the payment's")
	}
	if !amt.IsPositive() || c > 0 {
		return psp.ErrInvalidRequest.With(fmt.Sprintf("%s of %s exceeds available %s", what, amt, limit))
	}
	return nil
}

func decline(kind *errs.Error, code string) error {
	return psp.NewError(kind, &psp.ProviderError{Provider: "fake", HTTPStatus: 402, Code: "card_declined", DeclineCode: code})
}
