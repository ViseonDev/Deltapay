package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

var t0 = time.Date(2026, 8, 12, 20, 0, 0, 0, time.UTC)

func enqueue(t *testing.T, db *pgxpool.Pool, events ...outbox.Event) []outbox.Event {
	t.Helper()
	o := outbox.New(New(), clock.NewFake(t0))
	if err := o.Enqueue(context.Background(), db, events...); err != nil {
		t.Fatal(err)
	}
	return events
}

func ev(topic, aggType, aggID string) outbox.Event {
	return outbox.Event{Topic: topic, AggregateType: aggType, AggregateID: aggID, Payload: []byte(`{}`)}
}

func TestClaimRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	in := enqueue(t, db, outbox.Event{
		Topic: "transfer.completed", AggregateType: "transfer", AggregateID: "t_1",
		Payload: []byte(`{"amount":{"value":100,"currency":"EUR"}}`), Headers: map[string]string{"trace": "abc"},
	})
	got, err := s.Claim(ctx, db, t0, time.Minute, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("Claim = %v, %v", got, err)
	}
	e := got[0]
	if e.ID != in[0].ID || e.Topic != "transfer.completed" || string(e.Payload) != string(in[0].Payload) ||
		e.Headers["trace"] != "abc" || e.Attempts != 1 || !e.CreatedAt.Equal(t0) {
		t.Fatalf("claimed %+v", e)
	}
	if again, _ := s.Claim(ctx, db, t0, time.Minute, 10); len(again) != 0 {
		t.Fatal("leased event must not be claimed twice")
	}
}

// Only the head of each aggregate's queue is claimable.
func TestClaimOrderingPerAggregate(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	in := enqueue(t, db,
		ev("a.1", "account", "A"), ev("a.2", "account", "A"),
		ev("b.1", "account", "B"),
		ev("free.1", "", ""), ev("free.2", "", ""),
	)
	got, err := s.Claim(ctx, db, t0, time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	var topics []string
	for _, e := range got {
		topics = append(topics, e.Topic)
	}
	want := []string{"a.1", "b.1", "free.1", "free.2"}
	if len(topics) != len(want) {
		t.Fatalf("claimed %v, want %v", topics, want)
	}
	for i := range want {
		if topics[i] != want[i] {
			t.Fatalf("claimed %v, want %v", topics, want)
		}
	}
	if err := s.MarkDelivered(ctx, db, []string{in[0].ID}, t0); err != nil {
		t.Fatal(err)
	}
	next, _ := s.Claim(ctx, db, t0, time.Minute, 10)
	if len(next) != 1 || next[0].Topic != "a.2" {
		t.Fatalf("after delivering a.1 claimed %v", next)
	}
}

// A failed event waiting for its retry still blocks later events of its aggregate.
func TestClaimFailedBlocksAggregate(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	in := enqueue(t, db, ev("a.1", "account", "A"), ev("a.2", "account", "A"))
	if _, err := s.Claim(ctx, db, t0, time.Minute, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFailed(ctx, db, in[0].ID, t0.Add(time.Minute), "timeout"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Claim(ctx, db, t0.Add(30*time.Second), time.Minute, 10); len(got) != 0 {
		t.Fatalf("claimed %v before retry time", got)
	}
	got, _ := s.Claim(ctx, db, t0.Add(time.Minute), time.Minute, 10)
	if len(got) != 1 || got[0].ID != in[0].ID || got[0].Attempts != 2 {
		t.Fatalf("retry claimed %+v", got)
	}
}

// A dead event no longer blocks its aggregate.
func TestDeadUnblocksAggregate(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	in := enqueue(t, db, ev("a.1", "account", "A"), ev("a.2", "account", "A"))
	_, _ = s.Claim(ctx, db, t0, time.Minute, 10)
	if err := s.MarkDead(ctx, db, in[0].ID, t0, "rejected"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Claim(ctx, db, t0, time.Minute, 10)
	if len(got) != 1 || got[0].Topic != "a.2" {
		t.Fatalf("claimed %v", got)
	}
}

// A worker that dies mid-delivery loses its lease; the event is claimed again.
func TestClaimExpiredLease(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	enqueue(t, db, ev("x", "", ""))
	_, _ = s.Claim(ctx, db, t0, time.Minute, 10)
	if got, _ := s.Claim(ctx, db, t0.Add(59*time.Second), time.Minute, 10); len(got) != 0 {
		t.Fatal("lease still valid")
	}
	got, _ := s.Claim(ctx, db, t0.Add(time.Minute), time.Minute, 10)
	if len(got) != 1 || got[0].Attempts != 2 {
		t.Fatalf("reclaimed %+v", got)
	}
}

// Concurrent claimers never get the same event.
func TestConcurrentClaimsAreDisjoint(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	const n = 200
	events := make([]outbox.Event, n)
	for i := range events {
		events[i] = ev("x", "", "")
	}
	enqueue(t, db, events...)

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				got, err := s.Claim(ctx, db, t0, time.Minute, 7)
				if err != nil {
					t.Error(err)
					return
				}
				if len(got) == 0 {
					return
				}
				mu.Lock()
				for _, e := range got {
					seen[e.ID]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("claimed %d distinct events, want %d", len(seen), n)
	}
	for id, c := range seen {
		if c != 1 {
			t.Fatalf("event %s claimed %d times", id, c)
		}
	}
}

func TestPurge(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	in := enqueue(t, db, ev("x", "", ""), ev("y", "", ""))
	_, _ = s.Claim(ctx, db, t0, time.Minute, 10)
	_ = s.MarkDelivered(ctx, db, []string{in[0].ID}, t0)
	n, err := s.Purge(ctx, db, t0.Add(time.Hour), 100)
	if err != nil || n != 1 {
		t.Fatalf("Purge = %d, %v; only the delivered event goes", n, err)
	}
}
