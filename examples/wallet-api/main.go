// Command wallet-api is a small wallet service built on gpf: wallets with
// one account per currency, deposits, transfers and reversals over HTTP.
//
// Every write runs in one Postgres transaction that holds the idempotency
// record, the ledger postings and the outbox event. An outbox worker in the
// same process logs events; swap the publisher for a real broker.
//
//	DATABASE_URL=postgres://localhost/wallet go run ./examples/wallet-api
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
	outboxpg "github.com/ViseonDev/GoPaymentFramework/outbox/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("wallet-api stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := migrations.Up(ctx, db); err != nil {
		return err
	}

	srv := NewServer(db, log)
	if err := srv.Setup(ctx); err != nil {
		return err
	}

	listener := outboxpg.NewListener(db, log)
	go func() { _ = listener.Run(ctx) }()
	worker := outbox.NewWorker(outboxpg.New(), db, outbox.PublisherFunc(func(ctx context.Context, e outbox.Event) error {
		log.InfoContext(ctx, "event", "id", e.ID, "topic", e.Topic, "aggregate_id", e.AggregateID)
		return nil
	}), outbox.WorkerConfig{Notifier: listener, Logger: log})
	go func() { _ = worker.Run(ctx) }()

	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	httpSrv := &http.Server{Addr: addr, Handler: srv.Routes(), ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Info("listening", "addr", addr)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
