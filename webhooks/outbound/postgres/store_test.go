package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/id"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/outbound"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

var now = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

func endpoint(t *testing.T, db *pgxpool.Pool, topics ...string) outbound.Endpoint {
	t.Helper()
	e := outbound.Endpoint{
		ID: id.New(now), OwnerID: "merchant_1", URL: "https://hooks.example.com/x",
		Secret: outbound.NewSecret(), Topics: topics, Active: true, CreatedAt: now,
	}
	if err := New().CreateEndpoint(context.Background(), db, e); err != nil {
		t.Fatal(err)
	}
	return e
}

func delivery(e outbound.Endpoint, eventID string) outbound.Delivery {
	return outbound.Delivery{ID: id.New(now), EndpointID: e.ID, EventID: eventID, Topic: "payment.captured",
		Payload: []byte(`{"id":"` + eventID + `"}`), CreatedAt: now}
}

func TestEndpoints(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	e := endpoint(t, db, "payment.*")
	got, err := s.Endpoint(ctx, db, e.ID)
	if err != nil || got.URL != e.URL || string(got.Secret) != string(e.Secret) || got.Topics[0] != "payment.*" {
		t.Fatalf("Endpoint = %+v, %v", got, err)
	}
	if _, err := s.Endpoint(ctx, db, id.New(now)); !errors.Is(err, outbound.ErrEndpointNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := s.SetActive(ctx, db, e.ID, false, now); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ActiveEndpoints(ctx, db); len(list) != 0 {
		t.Fatalf("inactive endpoint listed: %v", list)
	}
	if err := s.SetActive(ctx, db, id.New(now), true, now); !errors.Is(err, outbound.ErrEndpointNotFound) {
		t.Fatalf("SetActive missing: %v", err)
	}
}

func TestEnqueueIsIdempotent(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	e := endpoint(t, db, "*")
	ev := id.New(now)
	for range 2 {
		if err := s.Enqueue(ctx, db, []outbound.Delivery{delivery(e, ev)}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM gpf_webhook_deliveries`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d deliveries, want 1", n)
	}
}

func TestClaimLifecycle(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	e := endpoint(t, db, "*")
	d := delivery(e, id.New(now))
	if err := s.Enqueue(ctx, db, []outbound.Delivery{d}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Claim(ctx, db, now, time.Minute, 10)
	if err != nil || len(got) != 1 || got[0].Attempts != 1 || got[0].URL != e.URL || len(got[0].Secret) != 32 {
		t.Fatalf("Claim = %+v, %v", got, err)
	}
	// Leased: not claimable again until the lease expires.
	if again, _ := s.Claim(ctx, db, now.Add(30*time.Second), time.Minute, 10); len(again) != 0 {
		t.Fatal("claimed twice within lease")
	}
	if err := s.MarkFailed(ctx, db, d.ID, now.Add(time.Hour), 503, "unavailable"); err != nil {
		t.Fatal(err)
	}
	if early, _ := s.Claim(ctx, db, now.Add(59*time.Minute), time.Minute, 10); len(early) != 0 {
		t.Fatal("claimed before retry time")
	}
	got, _ = s.Claim(ctx, db, now.Add(time.Hour), time.Minute, 10)
	if len(got) != 1 || got[0].Attempts != 2 {
		t.Fatalf("retry claim = %+v", got)
	}
	if err := s.MarkDelivered(ctx, db, d.ID, now.Add(time.Hour), 204); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = db.QueryRow(ctx, `SELECT status FROM gpf_webhook_deliveries WHERE id = $1`, d.ID).Scan(&status)
	if status != "delivered" {
		t.Fatalf("status %q", status)
	}
	if more, _ := s.Claim(ctx, db, now.Add(48*time.Hour), time.Minute, 10); len(more) != 0 {
		t.Fatal("delivered claimed again")
	}
}

func TestExpiredLeaseIsReclaimed(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	e := endpoint(t, db, "*")
	_ = s.Enqueue(ctx, db, []outbound.Delivery{delivery(e, id.New(now))})
	if got, _ := s.Claim(ctx, db, now, time.Minute, 10); len(got) != 1 {
		t.Fatal("first claim")
	}
	got, _ := s.Claim(ctx, db, now.Add(2*time.Minute), time.Minute, 10)
	if len(got) != 1 || got[0].Attempts != 2 {
		t.Fatalf("reclaim = %+v", got)
	}
}

func TestInactiveEndpointIsNotClaimed(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	e := endpoint(t, db, "*")
	_ = s.Enqueue(ctx, db, []outbound.Delivery{delivery(e, id.New(now))})
	_ = s.SetActive(ctx, db, e.ID, false, now)
	if got, _ := s.Claim(ctx, db, now, time.Minute, 10); len(got) != 0 {
		t.Fatal("claimed for disabled endpoint")
	}
	_ = s.SetActive(ctx, db, e.ID, true, now)
	if got, _ := s.Claim(ctx, db, now, time.Minute, 10); len(got) != 1 {
		t.Fatal("re-enabled endpoint not claimed")
	}
}

func TestMarkDead(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	e := endpoint(t, db, "*")
	d := delivery(e, id.New(now))
	_ = s.Enqueue(ctx, db, []outbound.Delivery{d})
	_, _ = s.Claim(ctx, db, now, time.Minute, 10)
	if err := s.MarkDead(ctx, db, d.ID, now, 0, "dial: connection refused"); err != nil {
		t.Fatal(err)
	}
	var status string
	var last *int
	_ = db.QueryRow(ctx, `SELECT status, last_status FROM gpf_webhook_deliveries WHERE id = $1`, d.ID).Scan(&status, &last)
	if status != "dead" || last != nil {
		t.Fatalf("status %q last %v", status, last)
	}
}
