package postgres

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/ledger"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
)

// Many goroutines move money between a few shared accounts in both directions.
// Locks taken in ID order mean no deadlock; balances never go negative; the
// total is conserved; the checker finds nothing (run by setup's cleanup).
func TestConcurrentTransfers(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	const nAccounts, initial = 5, 10_000
	accs := make([]string, nAccounts)
	for i := range accs {
		accs[i] = account(t, l, db, ledger.AccountInput{}).ID
		if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{
			ledger.DebitOf(bank.ID, eur(initial)), ledger.CreditOf(accs[i], eur(initial)),
		}}); err != nil {
			t.Fatal(err)
		}
	}

	const workers, perWorker = 16, 40
	var ok, insufficient atomic.Int64
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(w), 42))
			for range perWorker {
				from, to := accs[r.IntN(nAccounts)], accs[r.IntN(nAccounts)]
				if from == to {
					continue
				}
				// Multi-leg: also touches a third account, to exercise lock ordering on 3 rows.
				third := accs[r.IntN(nAccounts)]
				amt := int64(r.IntN(3000) + 1)
				ps := []ledger.Posting{ledger.DebitOf(from, eur(amt)), ledger.CreditOf(to, eur(amt))}
				if third != from && third != to {
					ps = append(ps, ledger.DebitOf(third, eur(1)), ledger.CreditOf(to, eur(1)))
				}
				err := pg.WithTx(ctx, db, func(tx pgx.Tx) error {
					_, err := l.Post(ctx, tx, ledger.PostInput{Postings: ps})
					return err
				})
				switch {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, ledger.ErrInsufficientFunds):
					insufficient.Add(1)
				default:
					t.Errorf("transfer: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	var total int64
	for _, id := range accs {
		b := balance(t, l, db, id)
		if b < 0 {
			t.Fatalf("account %s negative: %d", id, b)
		}
		total += b
	}
	if total != nAccounts*initial {
		t.Fatalf("total = %d, want %d", total, nAccounts*initial)
	}
	t.Logf("%d transfers, %d rejected for insufficient funds", ok.Load(), insufficient.Load())
}

// Two concurrent reversals of one transaction: exactly one wins.
func TestConcurrentReversals(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	a := account(t, l, db, ledger.AccountInput{})
	orig, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(bank.ID, eur(100)), ledger.CreditOf(a.ID, eur(100))}})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wins, already atomic.Int64
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := pg.WithTx(ctx, db, func(tx pgx.Tx) error {
				_, err := l.Reverse(ctx, tx, orig.ID, ledger.ReverseInput{})
				return err
			})
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ledger.ErrAlreadyReversed):
				already.Add(1)
			default:
				t.Errorf("reverse: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || already.Load() != n-1 {
		t.Fatalf("wins = %d, already reversed = %d", wins.Load(), already.Load())
	}
	if balance(t, l, db, a.ID) != 0 {
		t.Fatal("reversal applied more than once")
	}
}
