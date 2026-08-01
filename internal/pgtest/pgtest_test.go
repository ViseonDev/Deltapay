package pgtest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) {
	Main(m, func(ctx context.Context, db *pgxpool.Pool) error {
		_, err := db.Exec(ctx, `CREATE TABLE gl_probe (id int PRIMARY KEY)`)
		return err
	})
}

func TestTemplateIsCloned(t *testing.T) {
	db := New(t)
	if _, err := db.Exec(context.Background(), `INSERT INTO gl_probe VALUES (1)`); err != nil {
		t.Fatal(err)
	}
}

func TestDatabasesAreIsolated(t *testing.T) {
	ctx := context.Background()
	a, b := New(t), New(t)
	if _, err := a.Exec(ctx, `INSERT INTO gl_probe VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.QueryRow(ctx, `SELECT count(*) FROM gl_probe`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("second database sees %d rows from the first", n)
	}
}

func TestParallel(t *testing.T) {
	for range 8 {
		t.Run("db", func(t *testing.T) {
			t.Parallel()
			db := New(t)
			if err := db.Ping(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
