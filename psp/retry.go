package psp

import (
	"context"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/backoff"
)

// RetryPolicy configures WithRetry. Zero fields take the defaults shown.
type RetryPolicy struct {
	MaxAttempts int // total attempts, default 3
	Backoff     backoff.Policy
	// Sleep waits between attempts; tests replace it. Default: a timer that
	// stops early when ctx is done.
	Sleep func(ctx context.Context, d time.Duration) error
}

// WithRetry returns a Provider that retries calls failing with a [Retryable]
// error. Requests keep their idempotency key, so a retry never charges twice.
func WithRetry(p Provider, policy RetryPolicy) Provider {
	if policy.MaxAttempts <= 0 {
		policy.MaxAttempts = 3
	}
	if policy.Backoff.Base <= 0 {
		policy.Backoff = backoff.Policy{Base: 200 * time.Millisecond, Max: 5 * time.Second, Rand: policy.Backoff.Rand}
	}
	if policy.Sleep == nil {
		policy.Sleep = sleep
	}
	return &retrying{p: p, policy: policy}
}

type retrying struct {
	p      Provider
	policy RetryPolicy
}

func retry[T any](ctx context.Context, pol RetryPolicy, call func() (T, error)) (T, error) {
	for attempt := 1; ; attempt++ {
		v, err := call()
		if err == nil || !Retryable(err) || attempt >= pol.MaxAttempts {
			return v, err
		}
		if serr := pol.Sleep(ctx, pol.Backoff.Delay(attempt)); serr != nil {
			return v, err // keep the provider error: it says more than "context canceled"
		}
	}
}

func (r *retrying) Name() string { return r.p.Name() }

func (r *retrying) Authorize(ctx context.Context, req AuthorizeRequest) (Payment, error) {
	return retry(ctx, r.policy, func() (Payment, error) { return r.p.Authorize(ctx, req) })
}

func (r *retrying) Capture(ctx context.Context, req CaptureRequest) (Payment, error) {
	return retry(ctx, r.policy, func() (Payment, error) { return r.p.Capture(ctx, req) })
}

func (r *retrying) Void(ctx context.Context, req VoidRequest) (Payment, error) {
	return retry(ctx, r.policy, func() (Payment, error) { return r.p.Void(ctx, req) })
}

func (r *retrying) Refund(ctx context.Context, req RefundRequest) (Refund, error) {
	return retry(ctx, r.policy, func() (Refund, error) { return r.p.Refund(ctx, req) })
}

func (r *retrying) Payment(ctx context.Context, id string) (Payment, error) {
	return retry(ctx, r.policy, func() (Payment, error) { return r.p.Payment(ctx, id) })
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
