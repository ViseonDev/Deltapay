package postgres

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
)

func TestListenerWakesWorker(t *testing.T) {
	db := pgtest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	l := NewListener(db, nil)
	go func() { _ = l.Run(ctx) }()
	<-l.C() // initial signal once LISTEN is active

	var published atomic.Int64
	done := make(chan struct{}, 1)
	pub := outbox.PublisherFunc(func(context.Context, outbox.Event) error {
		published.Add(1)
		done <- struct{}{}
		return nil
	})
	// Poll interval far beyond the test timeout: only the notification can wake the worker.
	w := outbox.NewWorker(New(), db, pub, outbox.WorkerConfig{PollInterval: time.Hour, Notifier: l})
	go func() { _ = w.Run(ctx) }()

	time.Sleep(50 * time.Millisecond) // worker finished its first, empty round
	if err := outbox.New(New(), nil).Enqueue(ctx, db, ev("x", "", "")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker was not woken by NOTIFY")
	}
}

func TestNotifyFiresOnlyOnCommit(t *testing.T) {
	db := pgtest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := NewListener(db, nil)
	go func() { _ = l.Run(ctx) }()
	<-l.C()

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.New(New(), nil).Enqueue(ctx, tx, ev("x", "", "")); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.C():
		t.Fatal("rolled back insert must not notify")
	case <-time.After(300 * time.Millisecond):
	}
}
