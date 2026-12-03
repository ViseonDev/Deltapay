package observe

import (
	"context"
	"errors"
	"testing"
	"time"
)

type spans struct{ ended []error }

func (s *spans) Start(ctx context.Context, _ string, _ ...Label) (context.Context, Span) {
	return ctx, s
}
func (s *spans) End(err error) { s.ended = append(s.ended, err) }

func TestTimer(t *testing.T) {
	r, tr := NewRecorder(), &spans{}
	_, tm := Start(context.Background(), r, tr, "psp_request", L("op", "capture"))
	tm.now = func() time.Time { return tm.start.Add(250 * time.Millisecond) }
	tm.Done(nil, "")
	_, tm = Start(context.Background(), r, tr, "psp_request", L("op", "capture"))
	boom := errors.New("boom")
	tm.Done(boom, "psp.unavailable")

	if r.Count("psp_request_total", L("outcome", "ok"), L("op", "capture")) != 1 ||
		r.Count("psp_request_total", L("op", "capture"), L("outcome", "psp.unavailable")) != 1 {
		t.Fatalf("counts: %v", r.counts)
	}
	if v := r.Values("psp_request_seconds", L("op", "capture")); len(v) != 2 || v[0] != 0.25 {
		t.Fatalf("values: %v", v)
	}
	if len(tr.ended) != 2 || !errors.Is(tr.ended[1], boom) {
		t.Fatalf("spans: %v", tr.ended)
	}
}

func TestNilHooks(t *testing.T) {
	_, tm := Start(context.Background(), nil, nil, "x")
	tm.Done(nil, "") // must not panic
}
