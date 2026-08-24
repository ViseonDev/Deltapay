package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ViseonDev/GOLedger/internal/backoff"
	"github.com/ViseonDev/GOLedger/internal/clock"
	"github.com/ViseonDev/GOLedger/internal/pgtest"
	"github.com/ViseonDev/GOLedger/outbox"
	"github.com/jackc/pgx/v5/pgxpool"
)

func status(t *testing.T, db *pgxpool.Pool, id string) (string, int) {
	t.Helper()
	var s string
	var attempts int
	if err := db.QueryRow(context.Background(), `SELECT status, attempts FROM gl_outbox WHERE id = $1`, id).Scan(&s, &attempts); err != nil {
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
	w := outbox.NewWorker(New(), db, pub, outbox.WorkerConfig{Clock: c, MaxAttempts: 3})

	for range 5 {
		if _, err := w.ProcessBatch(ctx); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Hour)
	}
	if s, attempts := status(t, db, in[0].ID); s != "dead" || attempts != 3 {
		t.Fatalf("status = %s after %d attempts", s, attempts)
	}
}
