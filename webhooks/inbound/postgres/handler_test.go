package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/ViseonDev/GoPaymentFramework/webhooks"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/inbound"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

var (
	now    = time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	secret = []byte("whsec_123")
)

type fixture struct {
	srv       *httptest.Server
	db        *pgxpool.Pool
	processed atomic.Int64
	fail      atomic.Bool
}

func setup(t *testing.T, process func(ctx context.Context, tx pgx.Tx, e inbound.Event) error) *fixture {
	t.Helper()
	f := &fixture{db: pgtest.New(t)}
	if _, err := f.db.Exec(context.Background(), `CREATE TABLE gpf_test_effects (event_id text)`); err != nil {
		t.Fatal(err)
	}
	if process == nil {
		process = func(ctx context.Context, tx pgx.Tx, e inbound.Event) error {
			f.processed.Add(1)
			if _, err := tx.Exec(ctx, `INSERT INTO gpf_test_effects VALUES ($1)`, e.ID); err != nil {
				return err
			}
			if f.fail.Load() {
				return errors.New("downstream failure")
			}
			return nil
		}
	}
	c := clock.NewFake(now)
	f.srv = httptest.NewServer(inbound.Handler(inbound.Config{
		Source:   "acme",
		Verifier: inbound.HMAC{Secrets: [][]byte{secret}, Clock: c},
		Process:  process,
		DB:       f.db,
		Store:    New(),
		MaxBody:  1024,
		Clock:    c,
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) send(t *testing.T, body string, sign bool) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL, bytes.NewBufferString(body))
	if sign {
		req.Header.Set(webhooks.Header, webhooks.Sign(secret, now, []byte(body)))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (f *fixture) effects(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(context.Background(), `SELECT count(*) FROM gpf_test_effects`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const evt = `{"id":"evt_1","type":"payment.captured"}`

func TestProcessOnce(t *testing.T) {
	f := setup(t, nil)
	for range 3 {
		if st := f.send(t, evt, true); st != 200 {
			t.Fatalf("status = %d", st)
		}
	}
	if f.processed.Load() != 1 || f.effects(t) != 1 {
		t.Fatalf("processed %d times", f.processed.Load())
	}
}

func TestRejects(t *testing.T) {
	f := setup(t, nil)
	if st := f.send(t, evt, false); st != 401 {
		t.Fatalf("unsigned: %d", st)
	}
	if st := f.send(t, `{"id":"","type":"x"}`, true); st != 400 {
		t.Fatalf("no id: %d", st)
	}
	if st := f.send(t, `not json`, true); st != 400 {
		t.Fatalf("not json: %d", st)
	}
	big := fmt.Sprintf(`{"id":"evt_2","type":"x","pad":"%01100d"}`, 0)
	if st := f.send(t, big, true); st != 413 {
		t.Fatalf("too large: %d", st)
	}
	resp, _ := http.Get(f.srv.URL)
	resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("GET: %d", resp.StatusCode)
	}
	if f.processed.Load() != 0 {
		t.Fatal("nothing should be processed")
	}
}

// A failed Process rolls back its effects and the dedup record: the retry runs again.
func TestFailureAllowsRetry(t *testing.T) {
	f := setup(t, nil)
	f.fail.Store(true)
	if st := f.send(t, evt, true); st != 500 {
		t.Fatalf("status = %d", st)
	}
	if f.effects(t) != 0 {
		t.Fatal("effects must roll back")
	}
	f.fail.Store(false)
	if st := f.send(t, evt, true); st != 200 || f.processed.Load() != 2 || f.effects(t) != 1 {
		t.Fatalf("retry: %d, processed %d", st, f.processed.Load())
	}
}

func TestSkipIsRecorded(t *testing.T) {
	var calls atomic.Int64
	f := setup(t, func(ctx context.Context, tx pgx.Tx, e inbound.Event) error {
		calls.Add(1)
		_, _ = tx.Exec(ctx, `SELECT broken syntax`) // aborts the savepoint
		return inbound.ErrSkip.With("unknown type " + e.Type)
	})
	f.send(t, evt, true)
	f.send(t, evt, true)
	if calls.Load() != 1 {
		t.Fatalf("skipped event processed %d times", calls.Load())
	}
}

// Concurrent deliveries of one event: Process runs once, every request gets 200.
func TestConcurrentDuplicates(t *testing.T) {
	f := setup(t, nil)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st := f.send(t, evt, true); st != 200 {
				t.Errorf("status = %d", st)
			}
		}()
	}
	wg.Wait()
	if f.processed.Load() != 1 || f.effects(t) != 1 {
		t.Fatalf("processed %d times", f.processed.Load())
	}
}

func TestPurge(t *testing.T) {
	f := setup(t, nil)
	f.send(t, evt, true)
	n, err := New().Purge(context.Background(), f.db, now.Add(time.Hour), 100)
	if err != nil || n != 1 {
		t.Fatalf("Purge = %d, %v", n, err)
	}
}
