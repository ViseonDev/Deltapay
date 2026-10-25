package psp

import (
	"context"
	"errors"
	"testing"
	"time"
)

// flaky fails Authorize with errs in order, then succeeds.
type flaky struct {
	Provider
	errs  []error
	calls int
	keys  []string
}

func (f *flaky) Authorize(_ context.Context, req AuthorizeRequest) (Payment, error) {
	f.calls++
	f.keys = append(f.keys, req.IdempotencyKey)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return Payment{}, err
	}
	return Payment{ID: "pay_1"}, nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func TestWithRetry(t *testing.T) {
	ctx := context.Background()
	f := &flaky{errs: []error{ErrUnavailable, ErrTimeout}}
	p, err := WithRetry(f, RetryPolicy{Sleep: noSleep}).Authorize(ctx, AuthorizeRequest{IdempotencyKey: "k1"})
	if err != nil || p.ID != "pay_1" || f.calls != 3 {
		t.Fatalf("got %v, %v after %d calls", p, err, f.calls)
	}
	for _, k := range f.keys {
		if k != "k1" {
			t.Fatal("retry changed the idempotency key")
		}
	}

	f = &flaky{errs: []error{ErrCardDeclined}}
	if _, err := WithRetry(f, RetryPolicy{Sleep: noSleep}).Authorize(ctx, AuthorizeRequest{}); !errors.Is(err, ErrCardDeclined) || f.calls != 1 {
		t.Fatalf("decline retried: %v, %d calls", err, f.calls)
	}

	f = &flaky{errs: []error{ErrRateLimited, ErrRateLimited, ErrRateLimited, ErrRateLimited}}
	if _, err := WithRetry(f, RetryPolicy{Sleep: noSleep}).Authorize(ctx, AuthorizeRequest{}); !errors.Is(err, ErrRateLimited) || f.calls != 3 {
		t.Fatalf("max attempts: %v, %d calls", err, f.calls)
	}
}

func TestWithRetryStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &flaky{errs: []error{ErrUnavailable, ErrUnavailable}}
	_, err := WithRetry(f, RetryPolicy{}).Authorize(ctx, AuthorizeRequest{})
	if !errors.Is(err, ErrUnavailable) || f.calls != 1 {
		t.Fatalf("%v after %d calls", err, f.calls)
	}
}
