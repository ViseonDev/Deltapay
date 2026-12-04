package psp

import (
	"context"

	"github.com/ViseonDev/Deltapay/errs"
	"github.com/ViseonDev/Deltapay/observe"
)

// Instrument returns a Provider that records, for every call, a span and
// the metrics psp_request_total{provider,op,outcome} and
// psp_request_seconds{provider,op}. outcome is "ok" or the normalized error code.
func Instrument(p Provider, m observe.Metrics, t observe.Tracer) Provider {
	return &instrumented{p: p, m: m, t: t}
}

type instrumented struct {
	p Provider
	m observe.Metrics
	t observe.Tracer
}

func call[T any](ctx context.Context, in *instrumented, op string, f func(context.Context) (T, error)) (T, error) {
	ctx, tm := observe.Start(ctx, in.m, in.t, "psp_request", observe.L("provider", in.p.Name()), observe.L("op", op))
	v, err := f(ctx)
	code := string(errs.CodeOf(err))
	if code == "" {
		code = "error"
	}
	tm.Done(err, code)
	return v, err
}

func (in *instrumented) Name() string { return in.p.Name() }

func (in *instrumented) Authorize(ctx context.Context, req AuthorizeRequest) (Payment, error) {
	return call(ctx, in, "authorize", func(ctx context.Context) (Payment, error) { return in.p.Authorize(ctx, req) })
}

func (in *instrumented) Capture(ctx context.Context, req CaptureRequest) (Payment, error) {
	return call(ctx, in, "capture", func(ctx context.Context) (Payment, error) { return in.p.Capture(ctx, req) })
}

func (in *instrumented) Void(ctx context.Context, req VoidRequest) (Payment, error) {
	return call(ctx, in, "void", func(ctx context.Context) (Payment, error) { return in.p.Void(ctx, req) })
}

func (in *instrumented) Refund(ctx context.Context, req RefundRequest) (Refund, error) {
	return call(ctx, in, "refund", func(ctx context.Context) (Refund, error) { return in.p.Refund(ctx, req) })
}

func (in *instrumented) Payment(ctx context.Context, id string) (Payment, error) {
	return call(ctx, in, "payment", func(ctx context.Context) (Payment, error) { return in.p.Payment(ctx, id) })
}
