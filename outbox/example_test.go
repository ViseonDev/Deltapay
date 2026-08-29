package outbox_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"

	"github.com/ViseonDev/GoPaymentFramework/outbox"
	outboxpg "github.com/ViseonDev/GoPaymentFramework/outbox/postgres"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Example() {
	ctx := context.Background()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		panic(err)
	}
	store := outboxpg.New()
	ob := outbox.New(store, nil)

	// Write side: the event commits with the business change, or not at all.
	err = pg.WithTx(ctx, db, func(tx pgx.Tx) error {
		// ... insert the transfer with tx ...
		payload, _ := json.Marshal(map[string]string{"transfer_id": "t_42"})
		return ob.Enqueue(ctx, tx, outbox.Event{
			Topic:         "transfer.completed",
			AggregateType: "transfer",
			AggregateID:   "t_42",
			Payload:       payload,
		})
	})
	if err != nil {
		panic(err)
	}

	// Delivery side: run as many workers as needed, in any process.
	listener := outboxpg.NewListener(db, nil)
	go func() { _ = listener.Run(ctx) }()
	worker := outbox.NewWorker(store, db, outbox.PublisherFunc(func(ctx context.Context, e outbox.Event) error {
		slog.Info("publish", "id", e.ID, "topic", e.Topic) // send to Kafka, SNS, a webhook...
		return nil
	}), outbox.WorkerConfig{Notifier: listener})
	_ = worker.Run(ctx)
}
