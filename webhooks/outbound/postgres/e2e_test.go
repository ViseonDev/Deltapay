package postgres

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/id"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
	outboxpg "github.com/ViseonDev/GoPaymentFramework/outbox/postgres"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/inbound"
	inboundpg "github.com/ViseonDev/GoPaymentFramework/webhooks/inbound/postgres"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/outbound"
	"github.com/jackc/pgx/v5"
)

// TestEndToEnd sends an event from the outbox, through the dispatcher and the
// sender, to an inbound handler verifying the signature, with a retry on the way.
func TestEndToEnd(t *testing.T) {
	ctx, db := context.Background(), pgtest.New(t)
	c := clock.NewFake(now)

	secret := outbound.NewSecret()
	var processed, failures atomic.Int64
	failures.Store(1) // the receiver is down for the first attempt
	recv := inbound.Handler(inbound.Config{
		Source:   "gpf",
		Verifier: inbound.HMAC{Secrets: [][]byte{secret}, Clock: c},
		DB:       db,
		Store:    inboundpg.New(),
		Clock:    c,
		Process: func(context.Context, pgx.Tx, inbound.Event) error {
			processed.Add(1)
			return nil
		},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failures.Add(-1) >= 0 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		recv.ServeHTTP(w, r)
	}))
	defer srv.Close()

	store := New()
	ep := outbound.Endpoint{ID: id.New(now), OwnerID: "m1", URL: srv.URL, Secret: secret,
		Topics: []string{"payment.*"}, Active: true, CreatedAt: now}
	if err := store.CreateEndpoint(ctx, db, ep); err != nil {
		t.Fatal(err)
	}

	// 1. The business transaction writes the event.
	evID := id.New(now)
	body, _ := json.Marshal(map[string]string{"id": evID, "type": "payment.captured"})
	ob := outbox.New(outboxpg.New(), c)
	if err := ob.Enqueue(ctx, db, outbox.Event{ID: evID, Topic: "payment.captured", Payload: body}); err != nil {
		t.Fatal(err)
	}
	// 2. The outbox worker hands it to the dispatcher.
	w := outbox.NewWorker(outboxpg.New(), db, &outbound.Dispatcher{Store: store, DB: db, Clock: c}, outbox.WorkerConfig{Clock: c})
	if n, err := w.ProcessBatch(ctx); err != nil || n != 1 {
		t.Fatalf("outbox batch = %d, %v", n, err)
	}
	// 3. The sender fails once, then delivers after the backoff.
	s := outbound.NewSender(store, db, outbound.SenderConfig{Client: &http.Client{Timeout: 5 * time.Second}, Clock: c})
	if n, err := s.ProcessBatch(ctx); err != nil || n != 1 {
		t.Fatalf("first send = %d, %v", n, err)
	}
	if processed.Load() != 0 {
		t.Fatal("processed while receiver down")
	}
	c.Advance(time.Hour)
	if n, err := s.ProcessBatch(ctx); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if processed.Load() != 1 {
		t.Fatalf("processed %d times", processed.Load())
	}
	var status string
	var attempts int
	if err := db.QueryRow(ctx, `SELECT status, attempts FROM gpf_webhook_deliveries`).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "delivered" || attempts != 2 {
		t.Fatalf("delivery %s after %d attempts", status, attempts)
	}
}
