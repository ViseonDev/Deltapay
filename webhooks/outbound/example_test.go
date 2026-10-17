package outbound_test

import (
	"context"
	"log/slog"

	"github.com/ViseonDev/GoPaymentFramework/outbox"
	outboxpg "github.com/ViseonDev/GoPaymentFramework/outbox/postgres"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/outbound"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/outbound/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Example wires outbound webhooks into an application: the outbox worker
// fans events out to subscribed endpoints and the sender delivers them.
func Example() {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, "postgres://localhost/app")
	if err != nil {
		panic(err)
	}
	store := postgres.New()

	// Register a customer endpoint.
	_ = outbound.ValidateURL("https://hooks.example.com/gpf", false)
	_ = store.CreateEndpoint(ctx, pool, outbound.Endpoint{
		ID: "0192f0c4-7a3e-7c1a-9d3b-5f2e8a1b4c6d", OwnerID: "merchant_42",
		URL: "https://hooks.example.com/gpf", Secret: outbound.NewSecret(),
		Topics: []string{"payment.*"}, Active: true,
	})

	dispatcher := &outbound.Dispatcher{Store: store, DB: pool}
	worker := outbox.NewWorker(outboxpg.New(), pool, dispatcher, outbox.WorkerConfig{})
	sender := outbound.NewSender(store, pool, outbound.SenderConfig{Logger: slog.Default()})

	go func() { _ = worker.Run(ctx) }()
	_ = sender.Run(ctx)
}
