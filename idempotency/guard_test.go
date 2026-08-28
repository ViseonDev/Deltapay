package idempotency

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// memStore is an in-memory Store for Guard logic tests. Locks are held until unlock.
type memStore struct {
	locked  map[string]bool
	records map[string]Record
}

func newMemStore() *memStore {
	return &memStore{locked: map[string]bool{}, records: map[string]Record{}}
}

func (m *memStore) TryLock(_ context.Context, _ pg.DBTX, scope, key string) (bool, error) {
	k := scope + "\x00" + key
	if m.locked[k] {
		return false, nil
	}
	m.locked[k] = true
	return true, nil
}

func (m *memStore) unlockAll() { m.locked = map[string]bool{} }

func (m *memStore) Get(_ context.Context, _ pg.DBTX, scope, key string, now time.Time) (*Record, error) {
	r, ok := m.records[scope+"\x00"+key]
	if !ok || !r.ExpiresAt.After(now) {
		return nil, nil
	}
	return &r, nil
}

func (m *memStore) Save(_ context.Context, _ pg.DBTX, rec Record) error {
	m.records[rec.Scope+"\x00"+rec.Key] = rec
	return nil
}

func (m *memStore) Purge(context.Context, pg.DBTX, time.Time, int) (int64, error) { return 0, nil }

var t0 = time.Date(2026, 8, 8, 10, 0, 0, 0, time.UTC)

func req(key, body string) Request {
	return Request{Scope: "m_1", Key: key, Fingerprint: Fingerprint("POST", "/transfers", []byte(body))}
}

func handler(calls *int, status int) func(context.Context) (Response, error) {
	return func(context.Context) (Response, error) {
		*calls++
		return Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"r1"}},
			Body:       []byte(`{"ok":true}`),
		}, nil
	}
}

func TestDoReplays(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	g := New(store, WithClock(clock.NewFake(t0)))
	var calls int

	resp, replayed, err := g.Do(ctx, nil, req("k", "a"), handler(&calls, 201))
	if err != nil || replayed || resp.StatusCode != 201 {
		t.Fatalf("first = %v, %v, %v", resp.StatusCode, replayed, err)
	}
	store.unlockAll()
	resp, replayed, err = g.Do(ctx, nil, req("k", "a"), handler(&calls, 201))
	if err != nil || !replayed || resp.StatusCode != 201 || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("replay = %v, %v, %v", resp, replayed, err)
	}
	if calls != 1 {
		t.Fatalf("handler ran %d times", calls)
	}
	if resp.Header.Get("X-Request-Id") != "" || resp.Header.Get("Content-Type") == "" {
		t.Fatalf("stored headers = %v; want allow-list only", resp.Header)
	}
}

func TestDoPayloadMismatch(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	g := New(store)
	var calls int
	if _, _, err := g.Do(ctx, nil, req("k", "a"), handler(&calls, 200)); err != nil {
		t.Fatal(err)
	}
	store.unlockAll()
	if _, _, err := g.Do(ctx, nil, req("k", "b"), handler(&calls, 200)); !errors.Is(err, ErrPayloadMismatch) {
		t.Fatalf("err = %v", err)
	}
}

func TestDoInProgress(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	g := New(store)
	store.locked["m_1\x00k"] = true
	var calls int
	if _, _, err := g.Do(ctx, nil, req("k", "a"), handler(&calls, 200)); !errors.Is(err, ErrInProgress) {
		t.Fatalf("err = %v", err)
	}
	if calls != 0 {
		t.Fatal("handler must not run")
	}
}

func TestDoDoesNotStoreServerErrors(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	g := New(store)
	var calls int
	resp, _, err := g.Do(ctx, nil, req("k", "a"), handler(&calls, 503))
	if err != nil || resp.StatusCode != 503 {
		t.Fatalf("got %v, %v", resp.StatusCode, err)
	}
	if len(store.records) != 0 {
		t.Fatal("5xx must not be stored")
	}
}

func TestDoExpiry(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	c := clock.NewFake(t0)
	g := New(store, WithClock(c), WithTTL(time.Hour))
	var calls int
	_, _, _ = g.Do(ctx, nil, req("k", "a"), handler(&calls, 200))
	store.unlockAll()
	c.Advance(time.Hour)
	_, replayed, err := g.Do(ctx, nil, req("k", "b"), handler(&calls, 200))
	if err != nil || replayed || calls != 2 {
		t.Fatalf("after TTL: replayed=%v err=%v calls=%d", replayed, err, calls)
	}
}

func TestDoHandlerError(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	g := New(store)
	boom := errors.New("boom")
	_, _, err := g.Do(ctx, nil, req("k", "a"), func(context.Context) (Response, error) { return Response{}, boom })
	if !errors.Is(err, boom) || len(store.records) != 0 {
		t.Fatalf("err = %v, records = %d", err, len(store.records))
	}
}

func TestDoValidatesKey(t *testing.T) {
	g := New(newMemStore())
	var calls int
	if _, _, err := g.Do(context.Background(), nil, req("", "a"), handler(&calls, 200)); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("err = %v", err)
	}
}
