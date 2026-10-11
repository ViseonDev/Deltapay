package postgres

import (
	"context"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/id"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/outbound"
)

func TestDispatcherFansOut(t *testing.T) {
	ctx, db := context.Background(), pgtest.New(t)
	payments := endpoint(t, db, "payment.*")
	all := endpoint(t, db, "*")
	endpoint(t, db, "refund.created")
	off := endpoint(t, db, "*")
	if err := New().SetActive(ctx, db, off.ID, false, now); err != nil {
		t.Fatal(err)
	}
	d := &outbound.Dispatcher{Store: New(), DB: db, Clock: clock.NewFake(now)}
	ev := outbox.Event{ID: id.New(now), Topic: "payment.captured", Payload: []byte(`{}`)}
	for range 2 { // an outbox retry must not duplicate deliveries
		if err := d.Publish(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Query(ctx, `SELECT endpoint_id::text FROM gpf_webhook_deliveries ORDER BY endpoint_id`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		got[s] = true
	}
	rows.Close()
	if len(got) != 2 || !got[payments.ID] || !got[all.ID] {
		t.Fatalf("deliveries for %v, want %s and %s", got, payments.ID, all.ID)
	}
}
