package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/ledger"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
	"pgregory.net/rapid"
)

// Property: random sequences of posts and reversals, each in its own
// transaction, keep every invariant the checker knows about, and the stored
// balances match a model computed in memory.
func TestPropRandomOperations(t *testing.T) {
	db := pgtest.New(t)
	ctx := context.Background()
	rapid.Check(t, func(rt *rapid.T) {
		if _, err := db.Exec(ctx, `SET session_replication_role = replica;
			TRUNCATE gpf_ledger_entries, gpf_ledger_transactions, gpf_ledger_accounts, gpf_ledger_wallets;
			SET session_replication_role = origin`); err != nil {
			rt.Fatal(err)
		}
		l := ledger.New(New())
		type acc struct {
			id   string
			side ledger.Side
			neg  bool
		}
		n := rapid.IntRange(2, 5).Draw(rt, "accounts")
		accs := make([]acc, n)
		model := map[string]int64{}
		for i := range accs {
			side := rapid.SampledFrom([]ledger.Side{ledger.Debit, ledger.Credit}).Draw(rt, "side")
			neg := rapid.Bool().Draw(rt, "allowNegative")
			a, err := l.CreateAccount(ctx, db, ledger.AccountInput{Currency: money.EUR, NormalSide: side, AllowNegative: neg})
			if err != nil {
				rt.Fatal(err)
			}
			accs[i] = acc{a.ID, side, neg}
		}
		delta := func(a acc, s ledger.Side, v int64) int64 {
			if s == a.side {
				return v
			}
			return -v
		}
		var posted []ledger.Transaction
		reversed := map[string]bool{}
		for range rapid.IntRange(1, 15).Draw(rt, "ops") {
			if len(posted) > 0 && rapid.IntRange(0, 4).Draw(rt, "op") == 0 {
				orig := posted[rapid.IntRange(0, len(posted)-1).Draw(rt, "which")]
				err := pg.WithTx(ctx, db, func(tx pgx.Tx) error {
					_, err := l.Reverse(ctx, tx, orig.ID, ledger.ReverseInput{})
					return err
				})
				switch {
				case err == nil:
					if reversed[orig.ID] {
						rt.Fatal("reversed twice")
					}
					reversed[orig.ID] = true
					for _, e := range orig.Entries {
						for _, a := range accs {
							if a.id == e.AccountID {
								model[a.id] -= delta(a, e.Side, e.Amount.Minor())
							}
						}
					}
				case errors.Is(err, ledger.ErrAlreadyReversed), errors.Is(err, ledger.ErrInsufficientFunds):
				default:
					rt.Fatalf("reverse: %v", err)
				}
				continue
			}
			from := accs[rapid.IntRange(0, n-1).Draw(rt, "from")]
			to := accs[rapid.IntRange(0, n-1).Draw(rt, "to")]
			v := rapid.Int64Range(1, 10_000).Draw(rt, "amount")
			var tx ledger.Transaction
			err := pg.WithTx(ctx, db, func(dbtx pgx.Tx) error {
				var err error
				tx, err = l.Post(ctx, dbtx, ledger.PostInput{Postings: []ledger.Posting{
					ledger.DebitOf(from.id, eur(v)), ledger.CreditOf(to.id, eur(v)),
				}})
				return err
			})
			if errors.Is(err, ledger.ErrInsufficientFunds) {
				continue
			}
			if err != nil {
				rt.Fatalf("post: %v", err)
			}
			posted = append(posted, tx)
			model[from.id] += delta(from, ledger.Debit, v)
			model[to.id] += delta(to, ledger.Credit, v)
		}

		r, err := l.Check(ctx, db)
		if err != nil || !r.OK() {
			rt.Fatalf("check = %+v, %v", r, err)
		}
		for _, a := range accs {
			got, err := l.Account(ctx, db, a.id)
			if err != nil {
				rt.Fatal(err)
			}
			if got.Balance.Minor() != model[a.id] {
				rt.Fatalf("%s balance %d, model %d", a.id, got.Balance.Minor(), model[a.id])
			}
			if !a.neg && got.Balance.IsNegative() {
				rt.Fatalf("%s negative without permission", a.id)
			}
		}
	})
}
