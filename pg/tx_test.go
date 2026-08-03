package pg_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ViseonDev/GOLedger/internal/pgtest"
	"github.com/ViseonDev/GOLedger/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) {
	pgtest.Main(m, func(ctx context.Context, db *pgxpool.Pool) error {
		_, err := db.Exec(ctx, `CREATE TABLE gl_counter (id int PRIMARY KEY, n int NOT NULL);
			INSERT INTO gl_counter VALUES (1, 0)`)
		return err
	})
}

func TestWithTxCommitsAndRollsBack(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)

	if err := pg.WithTx(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gl_counter SET n = 5`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := pg.WithTx(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE gl_counter SET n = 99`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n := counter(t, db); n != 5 {
		t.Fatalf("n = %d, want 5 (rolled back)", n)
	}
}

// Serializable read-modify-write from many goroutines conflicts; WithTx retries until each lands once.
func TestWithTxRetriesSerializationFailures(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	const workers = 8
	var calls atomic.Int64
	opts := pg.TxOptions{TxOptions: pgx.TxOptions{IsoLevel: pgx.Serializable}, MaxAttempts: 50}

	var wg sync.WaitGroup
	errc := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errc <- pg.WithTxOpts(ctx, db, opts, func(tx pgx.Tx) error {
				calls.Add(1)
				var n int
				if err := tx.QueryRow(ctx, `SELECT n FROM gl_counter WHERE id = 1`).Scan(&n); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `UPDATE gl_counter SET n = $1 WHERE id = 1`, n+1)
				return err
			})
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := counter(t, db); n != workers {
		t.Fatalf("n = %d, want %d", n, workers)
	}
	t.Logf("%d attempts for %d transactions", calls.Load(), workers)
}

func TestWithTxGivesUp(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	var calls int
	err := pg.WithTxOpts(ctx, db, pg.TxOptions{MaxAttempts: 2}, func(pgx.Tx) error {
		calls++
		return pg.ErrDeadlock
	})
	if !errors.Is(err, pg.ErrDeadlock) || calls != 2 {
		t.Fatalf("err = %v after %d calls", err, calls)
	}
}

func counter(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), `SELECT n FROM gl_counter WHERE id = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
