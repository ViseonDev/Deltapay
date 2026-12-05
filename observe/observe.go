// Package observe defines the metrics and tracing hooks deltapay components
// call. The core depends on these two small interfaces only; plug
// in Prometheus, OpenTelemetry or anything else by implementing them.
//
// Every component defaults to [Nop]. Label values are IDs-free by design
// (topics, outcomes, provider names) to keep metric cardinality bounded.
package observe

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ViseonDev/Deltapay/internal/clock"
)

// Label is a metric or span attribute.
type Label struct{ Key, Value string }

// L returns a Label.
func L(key, value string) Label { return Label{key, value} }

// Metrics records counters and distributions.
type Metrics interface {
	// Add increments counter name by n.
	Add(name string, n int64, labels ...Label)
	// Observe records a value, e.g. a duration in seconds, in distribution name.
	Observe(name string, v float64, labels ...Label)
}

// Tracer starts spans.
type Tracer interface {
	Start(ctx context.Context, name string, attrs ...Label) (context.Context, Span)
}

// Span is an operation in progress.
type Span interface {
	// End finishes the span; a non-nil err marks it failed.
	End(err error)
}

// Nop discards everything.
type Nop struct{}

// Add implements Metrics.
func (Nop) Add(string, int64, ...Label) {}

// Observe implements Metrics.
func (Nop) Observe(string, float64, ...Label) {}

// Start implements Tracer.
func (Nop) Start(ctx context.Context, _ string, _ ...Label) (context.Context, Span) {
	return ctx, nopSpan{}
}

type nopSpan struct{}

func (nopSpan) End(error) {}

// Timer measures one operation: it starts a span and, on Done, records the
// duration in "<name>_seconds" and a count in "<name>_total" with an
// "outcome" label.
type Timer struct {
	m     Metrics
	span  Span
	name  string
	start time.Time
	lbl   []Label
	now   func() time.Time
}

// Start begins timing name. m and t may be nil.
func Start(ctx context.Context, m Metrics, t Tracer, name string, labels ...Label) (context.Context, *Timer) {
	if m == nil {
		m = Nop{}
	}
	if t == nil {
		t = Nop{}
	}
	ctx, span := t.Start(ctx, name, labels...)
	now := clock.System{}.Now
	return ctx, &Timer{m: m, span: span, name: name, start: now(), lbl: labels, now: now}
}

// Done records the outcome: "ok" when err is nil, else the given outcome
// (typically an error code).
func (t *Timer) Done(err error, outcome string) {
	if err == nil {
		outcome = "ok"
	}
	lbl := append(append([]Label(nil), t.lbl...), L("outcome", outcome))
	t.m.Add(t.name+"_total", 1, lbl...)
	t.m.Observe(t.name+"_seconds", t.now().Sub(t.start).Seconds(), t.lbl...)
	t.span.End(err)
}

// Recorder is an in-memory Metrics for tests.
type Recorder struct {
	mu     sync.Mutex
	counts map[string]int64
	values map[string][]float64
}

// NewRecorder returns an empty Recorder.
func NewRecorder() *Recorder {
	return &Recorder{counts: map[string]int64{}, values: map[string][]float64{}}
}

// Add implements Metrics.
func (r *Recorder) Add(name string, n int64, labels ...Label) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counts[key(name, labels)] += n
}

// Observe implements Metrics.
func (r *Recorder) Observe(name string, v float64, labels ...Label) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := key(name, labels)
	r.values[k] = append(r.values[k], v)
}

// Count returns a counter, e.g. Count("outbox_publish_total", L("outcome", "ok")).
func (r *Recorder) Count(name string, labels ...Label) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts[key(name, labels)]
}

// Values returns the observations of a distribution.
func (r *Recorder) Values(name string, labels ...Label) []float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]float64(nil), r.values[key(name, labels)]...)
}

// key renders name{k="v",...} with labels sorted, so order does not matter.
func key(name string, labels []Label) string {
	ls := append([]Label(nil), labels...)
	sort.Slice(ls, func(i, j int) bool { return ls[i].Key < ls[j].Key })
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('{')
	for i, l := range ls {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(l.Key + `="` + l.Value + `"`)
	}
	b.WriteByte('}')
	return b.String()
}
