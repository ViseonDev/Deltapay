package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/internal/backoff"
	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/internal/pgtest"
	"github.com/ViseonDev/Deltapay/observe"
	"github.com/ViseonDev/Deltapay/outbox"
	"github.com/jackc/pgx/v5/pgxpool"
)

func status(t *testing.T, db *pgxpool.Pool, id string) (string, int) {
	t.Helper()
	var s string
	var attempts int
	if err := db.QueryRow(context.Background(), `SELECT status, attempts FROM dp_outbox WHERE id = $1`, id).Scan(&s, &attempts); err != nil {
		t.Fatal(err)
	}
	return s, attempts
}

func TestWorkerRetriesThenDelivers(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	c := clock.NewFake(t0)
	in := enqueue(t, db, ev("x", "", ""))

	failures := 2
	pub := outbox.PublisherFunc(func(context.Context, outbox.Event) error {
		if failures > 0 {
			failures--
			return errors.New("broker down")
		}
		return nil
	})
	w := outbox.NewWorker(New(), db, pub, outbox.WorkerConfig{
		Clock:   c,
		Backoff: backoff.Policy{Base: time.Second, Max: time.Minute, Rand: func() float64 { return 0.999 }},
	})

	for round := range 3 {
		if _, err := w.ProcessBatch(ctx); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Duration(1<<round) * time.Second)
	}
	if s, attempts := status(t, db, in[0].ID); s != "delivered" || attempts != 3 {
		t.Fatalf("status = %s after %d attempts", s, attempts)
	}
}

func TestWorkerDeadAfterMaxAttempts(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	c := clock.NewFake(t0)
	in := enqueue(t, db, ev("x", "", ""))
	pub := outbox.PublisherFunc(func(context.Context, outbox.Event) error { return errors.New("rejected") })
	rec := observe.NewRecorder()
	w := outbox.NewWorker(New(), db, pub, outbox.WorkerConfig{Clock: c, MaxAttempts: 3, Metrics: rec})

	for range 5 {
		if _, err := w.ProcessBatch(ctx); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Hour)
	}
	if s, attempts := status(t, db, in[0].ID); s != "dead" || attempts != 3 {
		t.Fatalf("status = %s after %d attempts", s, attempts)
	}
	topic := observe.L("topic", in[0].Topic)
	if rec.Count("outbox_publish_total", topic, observe.L("outcome", "retry")) != 2 ||
		rec.Count("outbox_publish_total", topic, observe.L("outcome", "dead")) != 1 {
		t.Fatal("metrics not recorded")
	}
}

// Several workers run concurrently over many aggregates. Every event is published,
// and each aggregate's events are published in the order they were enqueued.
func TestWorkersPreserveOrderPerAggregate(t *testing.T) {
	db := pgtest.New(t)
	const aggregates, perAggregate = 10, 15
	var events []outbox.Event
	for i := range perAggregate {
		for a := range aggregates {
			e := ev(fmt.Sprintf("seq.%d", i), "account", fmt.Sprintf("A%d", a))
			e.Payload = []byte(fmt.Sprint(i))
			events = append(events, e)
		}
	}
	enqueue(t, db, events...)

	var mu sync.Mutex
	got := map[string][]string{}
	var fail sync.Map // fail each event's first attempt once, to exercise retries mid-sequence
	pub := outbox.PublisherFunc(func(_ context.Context, e outbox.Event) error {
		if _, seen := fail.LoadOrStore(e.ID, true); !seen && len(e.Payload) == 1 && e.Payload[0]%3 == 0 {
			return errors.New("transient")
		}
		mu.Lock()
		got[e.AggregateID] = append(got[e.AggregateID], string(e.Payload))
		mu.Unlock()
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for range 4 {
		w := outbox.NewWorker(New(), db, pub, outbox.WorkerConfig{
			BatchSize:    5,
			PollInterval: 10 * time.Millisecond,
			Backoff:      backoff.Policy{Base: time.Millisecond, Max: 5 * time.Millisecond},
		})
		wg.Add(1)
		go func() { defer wg.Done(); _ = w.Run(ctx) }()
	}

	for ctx.Err() == nil {
		var pending int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM dp_outbox WHERE status <> 'delivered'`).Scan(&pending); err != nil {
			t.Fatal(err)
		}
		if pending == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	wg.Wait()

	if len(got) != aggregates {
		t.Fatalf("published for %d aggregates", len(got))
	}
	for agg, seq := range got {
		if len(seq) != perAggregate {
			t.Fatalf("%s: %d events published, want %d", agg, len(seq), perAggregate)
		}
		for i, p := range seq {
			if p != fmt.Sprint(i) {
				t.Fatalf("%s out of order: %v", agg, seq)
			}
		}
	}
}
