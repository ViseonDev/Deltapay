package outbound

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/internal/backoff"
	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/observe"
	"github.com/ViseonDev/Deltapay/pg"
	"github.com/ViseonDev/Deltapay/webhooks"
)

// memStore records the sender's calls; only the methods it uses do anything.
type memStore struct {
	Store
	mu       sync.Mutex
	claim    []Delivery
	outcome  map[string]string
	next     map[string]time.Time
	inactive map[string]bool
}

func newMem(ds ...Delivery) *memStore {
	return &memStore{claim: ds, outcome: map[string]string{}, next: map[string]time.Time{}, inactive: map[string]bool{}}
}

func (m *memStore) Claim(context.Context, pg.DBTX, time.Time, time.Duration, int) ([]Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ds := m.claim
	m.claim = nil
	return ds, nil
}

func (m *memStore) set(id, s string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outcome[id] = s
	return nil
}

func (m *memStore) MarkDelivered(_ context.Context, _ pg.DBTX, id string, _ time.Time, _ int) error {
	return m.set(id, "delivered")
}

func (m *memStore) MarkFailed(_ context.Context, _ pg.DBTX, id string, next time.Time, _ int, _ string) error {
	m.mu.Lock()
	m.next[id] = next
	m.mu.Unlock()
	return m.set(id, "failed")
}

func (m *memStore) MarkDead(_ context.Context, _ pg.DBTX, id string, _ time.Time, _ int, _ string) error {
	return m.set(id, "dead")
}

func (m *memStore) SetActive(_ context.Context, _ pg.DBTX, id string, active bool, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inactive[id] = !active
	return nil
}

var t0 = time.Date(2026, 10, 13, 20, 0, 0, 0, time.UTC)

func testSender(store Store, m observe.Metrics) *Sender {
	return NewSender(store, nil, SenderConfig{
		Metrics:     m,
		Client:      &http.Client{Timeout: 5 * time.Second}, // loopback test servers
		Clock:       clock.NewFake(t0),
		MaxAttempts: 3,
		Backoff:     backoff.Policy{Base: time.Minute, Max: time.Hour, Rand: func() float64 { return 0 }},
	})
}

func TestSenderOutcomes(t *testing.T) {
	secret := []byte("s3cret")
	var got http.Header
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			mu.Lock()
			got = r.Header.Clone()
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	d := func(id, path string, attempts int) Delivery {
		return Delivery{ID: id, EndpointID: "ep_" + id, EventID: "ev_1", Topic: "payment.captured",
			Payload: []byte(`{"id":"ev_1"}`), Attempts: attempts, URL: srv.URL + path, Secret: secret}
	}
	m := newMem(d("ok", "/ok", 1), d("gone", "/gone", 1), d("retry", "/down", 1),
		d("last", "/down", 3), d("redirect", "/redirect", 1))
	rec := observe.NewRecorder()
	n, err := testSender(m, rec).ProcessBatch(context.Background())
	if err != nil || n != 5 {
		t.Fatalf("ProcessBatch = %d, %v", n, err)
	}
	want := map[string]string{"ok": "delivered", "gone": "dead", "retry": "failed", "last": "dead", "redirect": "failed"}
	for id, w := range want {
		if m.outcome[id] != w {
			t.Errorf("%s: %s, want %s", id, m.outcome[id], w)
		}
	}
	for outcome, n := range map[string]int64{"delivered": 1, "disabled": 1, "retry": 2, "dead": 1} {
		if got := rec.Count("webhook_delivery_total", observe.L("outcome", outcome)); got != n {
			t.Errorf("%s: %d", outcome, got)
		}
	}
	if !m.inactive["ep_gone"] || m.inactive["ep_retry"] {
		t.Errorf("410 must disable only its endpoint: %v", m.inactive)
	}
	if m.next["retry"] != t0.Add(30*time.Second) {
		t.Errorf("retry at %v", m.next["retry"])
	}
	if got.Get(HeaderEventID) != "ev_1" || got.Get(HeaderAttempt) != "1" || got.Get(HeaderDeliveryID) != "ok" {
		t.Errorf("headers %v", got)
	}
	if err := webhooks.Verify([][]byte{secret}, got.Get(webhooks.Header), []byte(`{"id":"ev_1"}`), t0, time.Minute); err != nil {
		t.Errorf("signature: %v", err)
	}
}

func TestSenderDefaultBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("request reached a loopback server")
	}))
	defer srv.Close()
	m := newMem(Delivery{ID: "x", URL: srv.URL, Attempts: 1})
	s := NewSender(m, nil, SenderConfig{Clock: clock.NewFake(t0)})
	if _, err := s.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.outcome["x"] != "failed" {
		t.Fatalf("outcome %q", m.outcome["x"])
	}
}
