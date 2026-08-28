package postgres

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/idempotency"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

var t0 = time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)

func record(key string, created time.Time) idempotency.Record {
	return idempotency.Record{
		Scope:       "merchant_1",
		Key:         key,
		Fingerprint: idempotency.Fingerprint("POST", "/x", []byte("{}")),
		Response: idempotency.Response{
			StatusCode: 201,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       []byte(`{"id":"t_1"}`),
		},
		CreatedAt: created,
		ExpiresAt: created.Add(24 * time.Hour),
	}
}

func TestSaveGet(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	rec := record("k1", t0)
	if err := s.Save(ctx, db, rec); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, db, rec.Scope, rec.Key, t0.Add(time.Hour))
	if err != nil || got == nil {
		t.Fatalf("Get = %v, %v", got, err)
	}
	if got.Response.StatusCode != 201 || !bytes.Equal(got.Response.Body, rec.Response.Body) ||
		got.Response.Header.Get("Content-Type") != "application/json" || !bytes.Equal(got.Fingerprint, rec.Fingerprint) {
		t.Fatalf("Get = %+v", got)
	}
	if other, _ := s.Get(ctx, db, "merchant_2", rec.Key, t0); other != nil {
		t.Fatal("keys must be scoped")
	}
	if expired, _ := s.Get(ctx, db, rec.Scope, rec.Key, rec.ExpiresAt); expired != nil {
		t.Fatal("expired record must not be returned")
	}
}

func TestSaveReplacesOnlyExpired(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	if err := s.Save(ctx, db, record("k1", t0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, db, record("k1", t0.Add(time.Hour))); !errors.Is(err, idempotency.ErrInProgress) {
		t.Fatalf("overwrite of live record: err = %v", err)
	}
	if err := s.Save(ctx, db, record("k1", t0.Add(25*time.Hour))); err != nil {
		t.Fatalf("overwrite of expired record: %v", err)
	}
}

func TestTryLock(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	tx1 := begin(t, db)
	tx2 := begin(t, db)

	if ok, err := s.TryLock(ctx, tx1, "m", "k"); !ok || err != nil {
		t.Fatalf("first lock = %v, %v", ok, err)
	}
	if ok, _ := s.TryLock(ctx, tx2, "m", "k"); ok {
		t.Fatal("second transaction must not get the lock")
	}
	if ok, _ := s.TryLock(ctx, tx2, "m", "other"); !ok {
		t.Fatal("other key must be free")
	}
	if err := tx1.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.TryLock(ctx, tx2, "m", "k"); !ok {
		t.Fatal("lock must be released with the transaction")
	}
}

func TestPurge(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	s := New()
	for i, k := range []string{"a", "b", "c"} {
		if err := s.Save(ctx, db, record(k, t0.Add(time.Duration(i)*time.Hour))); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.Purge(ctx, db, t0.Add(25*time.Hour), 10)
	if err != nil || n != 2 {
		t.Fatalf("Purge = %d, %v; want 2", n, err)
	}
	n, _ = s.Purge(ctx, db, t0.Add(48*time.Hour), 10)
	if n != 1 {
		t.Fatalf("second Purge = %d", n)
	}
}

func TestLockIDDependsOnScope(t *testing.T) {
	if lockID("a", "bc") == lockID("ab", "c") {
		t.Fatal("scope/key boundary must be part of the hash")
	}
}

func begin(t *testing.T, db *pgxpool.Pool) pgx.Tx {
	t.Helper()
	tx, err := db.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}
