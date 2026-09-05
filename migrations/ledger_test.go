package migrations

import (
	"context"
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/jackc/pgx/v5/pgconn"
)

// The ledger tables reject UPDATE, DELETE and TRUNCATE at the database level.
func TestLedgerEntriesAreAppendOnly(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	if err := Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(ctx, `
		INSERT INTO gpf_ledger_accounts (id, currency, normal_side, allow_negative, created_at, updated_at)
		VALUES ('00000000-0000-7000-8000-000000000001', 'EUR', 'credit', true, now(), now());
		INSERT INTO gpf_ledger_transactions (id, effective_at, posted_at)
		VALUES ('00000000-0000-7000-8000-0000000000aa', now(), now());
		INSERT INTO gpf_ledger_entries (transaction_id, account_id, side, amount, currency, balance_after, account_version, posted_at)
		VALUES ('00000000-0000-7000-8000-0000000000aa', '00000000-0000-7000-8000-000000000001', 'credit', 100, 'EUR', 100, 1, now());`)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`UPDATE gpf_ledger_entries SET amount = 1`,
		`DELETE FROM gpf_ledger_entries`,
		`TRUNCATE gpf_ledger_entries CASCADE`,
		`UPDATE gpf_ledger_transactions SET description = 'x'`,
		`DELETE FROM gpf_ledger_transactions`,
	} {
		_, err := db.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23001" {
			t.Errorf("%s: err = %v, want restrict_violation", sql, err)
		}
	}
}
