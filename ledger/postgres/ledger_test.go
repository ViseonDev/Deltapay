package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/ledger"
	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

var t0 = time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)

func eur(v int64) money.Amount { return money.New(v, money.EUR) }

// setup returns a ledger on a fresh database and checks ledger invariants when the test ends.
func setup(t *testing.T) (*ledger.Ledger, *pgxpool.Pool) {
	t.Helper()
	db := pgtest.New(t)
	l := ledger.New(New(), ledger.WithClock(clock.NewFake(t0)))
	t.Cleanup(func() {
		r, err := l.Check(context.Background(), db)
		if err != nil {
			t.Errorf("check: %v", err)
			return
		}
		if !r.OK() {
			t.Errorf("ledger invariants violated: %+v", r)
		}
	})
	return l, db
}

func account(t *testing.T, l *ledger.Ledger, db pg.DBTX, in ledger.AccountInput) ledger.Account {
	t.Helper()
	if in.Currency.IsZero() {
		in.Currency = money.EUR
	}
	a, err := l.CreateAccount(context.Background(), db, in)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func balance(t *testing.T, l *ledger.Ledger, db pg.DBTX, id string) int64 {
	t.Helper()
	a, err := l.Account(context.Background(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	return a.Balance.Minor()
}

func transfer(from, to string, v int64) ledger.PostInput {
	return ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(from, eur(v)), ledger.CreditOf(to, eur(v))}}
}

func TestWalletAndAccounts(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	w, err := l.CreateWallet(ctx, db, ledger.WalletInput{OwnerID: "hotel_x", Metadata: map[string]string{"tier": "gold"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Wallet(ctx, db, w.ID)
	if err != nil || got.OwnerID != "hotel_x" || got.Metadata["tier"] != "gold" {
		t.Fatalf("Wallet = %+v, %v", got, err)
	}
	account(t, l, db, ledger.AccountInput{WalletID: w.ID, Currency: money.EUR})
	account(t, l, db, ledger.AccountInput{WalletID: w.ID, Currency: money.USD})
	if _, err := l.CreateAccount(ctx, db, ledger.AccountInput{WalletID: w.ID, Currency: money.EUR}); !errors.Is(err, ledger.ErrDuplicateAccount) {
		t.Fatalf("second EUR account in wallet: err = %v", err)
	}
	if _, err := l.CreateAccount(ctx, db, ledger.AccountInput{WalletID: "0198c1a2-7f3e-7b21-9c4d-5e6f70819a2b", Currency: money.EUR}); !errors.Is(err, ledger.ErrWalletNotFound) {
		t.Fatalf("unknown wallet: err = %v", err)
	}
	accs, err := l.WalletAccounts(ctx, db, w.ID)
	if err != nil || len(accs) != 2 || accs[0].Currency() != money.EUR || accs[1].Currency() != money.USD {
		t.Fatalf("WalletAccounts = %+v, %v", accs, err)
	}
	if _, err := l.Account(ctx, db, "garbage"); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Fatalf("malformed id: err = %v", err)
	}
}

func TestPostCardPayment(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	psp := account(t, l, db, ledger.AccountInput{Code: "psp_receivable:EUR", NormalSide: ledger.Debit, AllowNegative: true})
	merchant := account(t, l, db, ledger.AccountInput{})
	fees := account(t, l, db, ledger.AccountInput{Code: "fee_revenue:EUR"})
	vat := account(t, l, db, ledger.AccountInput{Code: "vat_payable:EUR"})

	tx, err := l.Post(ctx, db, ledger.PostInput{
		ExternalID:  "pi_123",
		Description: "card payment",
		Metadata:    map[string]string{"order": "o_9"},
		Postings: []ledger.Posting{
			ledger.DebitOf(psp.ID, eur(10000)),
			ledger.CreditOf(merchant.ID, eur(9700)),
			ledger.CreditOf(fees.ID, eur(250)),
			ledger.CreditOf(vat.ID, eur(50)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{psp.ID: 10000, merchant.ID: 9700, fees.ID: 250, vat.ID: 50} {
		if got := balance(t, l, db, id); got != want {
			t.Errorf("balance %s = %d, want %d", id, got, want)
		}
	}
	got, err := l.TransactionByExternalID(ctx, db, "pi_123")
	if err != nil || got.ID != tx.ID || len(got.Entries) != 4 || got.Metadata["order"] != "o_9" || !got.PostedAt.Equal(t0) {
		t.Fatalf("TransactionByExternalID = %+v, %v", got, err)
	}
	if byCode, err := l.AccountByCode(ctx, db, "fee_revenue:EUR"); err != nil || byCode.ID != fees.ID {
		t.Fatalf("AccountByCode = %v, %v", byCode.ID, err)
	}
}

func TestPostRejections(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	alice := account(t, l, db, ledger.AccountInput{})
	bob := account(t, l, db, ledger.AccountInput{})
	usd := account(t, l, db, ledger.AccountInput{Currency: money.USD})
	if _, err := l.Post(ctx, db, ledger.PostInput{ExternalID: "dep_1", Postings: []ledger.Posting{
		ledger.DebitOf(bank.ID, eur(1000)), ledger.CreditOf(alice.ID, eur(1000)),
	}}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		in   ledger.PostInput
		want error
	}{
		{"overdraft", transfer(alice.ID, bob.ID, 1001), ledger.ErrInsufficientFunds},
		{"unbalanced", ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(alice.ID, eur(10)), ledger.CreditOf(bob.ID, eur(9))}}, ledger.ErrUnbalanced},
		{"currency mismatch", transfer(alice.ID, usd.ID, 10), ledger.ErrCurrencyMismatch},
		{"unknown account", transfer(alice.ID, "0198c1a2-7f3e-7b21-9c4d-5e6f70819a2b", 10), ledger.ErrAccountNotFound},
		{"duplicate external id", ledger.PostInput{ExternalID: "dep_1", Postings: transfer(alice.ID, bob.ID, 1).Postings}, ledger.ErrDuplicateExternalID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Each attempt in its own transaction, as an application would do.
			err := pg.WithTx(ctx, db, func(tx pgx.Tx) error {
				_, err := l.Post(ctx, tx, tt.in)
				return err
			})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
	if balance(t, l, db, alice.ID) != 1000 || balance(t, l, db, bob.ID) != 0 {
		t.Fatal("rejected postings must not change balances")
	}
}

func TestReverse(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	cust := account(t, l, db, ledger.AccountInput{})
	merchant := account(t, l, db, ledger.AccountInput{})
	if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{
		ledger.DebitOf(bank.ID, eur(5000)), ledger.CreditOf(cust.ID, eur(5000)),
	}}); err != nil {
		t.Fatal(err)
	}

	// Example: mistake, reversal, correct transaction.
	mistake, err := l.Post(ctx, db, transfer(cust.ID, merchant.ID, 50))
	if err != nil {
		t.Fatal(err)
	}
	rev, err := l.Reverse(ctx, db, mistake.ID, ledger.ReverseInput{})
	if err != nil {
		t.Fatal(err)
	}
	if rev.ReversalOf != mistake.ID || rev.Description != "reversal of "+mistake.ID {
		t.Fatalf("reversal = %+v", rev)
	}
	if _, err := l.Post(ctx, db, transfer(cust.ID, merchant.ID, 30)); err != nil {
		t.Fatal(err)
	}
	if balance(t, l, db, cust.ID) != 4970 || balance(t, l, db, merchant.ID) != 30 {
		t.Fatalf("balances = %d, %d", balance(t, l, db, cust.ID), balance(t, l, db, merchant.ID))
	}

	if _, err := l.Reverse(ctx, db, mistake.ID, ledger.ReverseInput{}); !errors.Is(err, ledger.ErrAlreadyReversed) {
		t.Fatalf("second reversal: err = %v", err)
	}
	if _, err := l.Reverse(ctx, db, rev.ID, ledger.ReverseInput{}); !errors.Is(err, ledger.ErrCannotReverseReversal) {
		t.Fatalf("reversal of reversal: err = %v", err)
	}
	if _, err := l.Reverse(ctx, db, "0198c1a2-7f3e-7b21-9c4d-5e6f70819a2b", ledger.ReverseInput{}); !errors.Is(err, ledger.ErrTransactionNotFound) {
		t.Fatalf("unknown: err = %v", err)
	}
}

// Reversing money that was already spent is refused rather than overdrawing.
func TestReverseRespectsBalancePolicy(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	cust := account(t, l, db, ledger.AccountInput{})
	shop := account(t, l, db, ledger.AccountInput{})
	dep, _ := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(bank.ID, eur(100)), ledger.CreditOf(cust.ID, eur(100))}})
	if _, err := l.Post(ctx, db, transfer(cust.ID, shop.ID, 80)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Reverse(ctx, db, dep.ID, ledger.ReverseInput{}); !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}
}

func TestAccountStatus(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	a := account(t, l, db, ledger.AccountInput{})
	if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(bank.ID, eur(100)), ledger.CreditOf(a.ID, eur(100))}}); err != nil {
		t.Fatal(err)
	}

	if err := l.Freeze(ctx, db, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Post(ctx, db, transfer(a.ID, bank.ID, 10)); !errors.Is(err, ledger.ErrAccountFrozen) {
		t.Fatalf("send while frozen: err = %v", err)
	}
	if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(bank.ID, eur(5)), ledger.CreditOf(a.ID, eur(5))}}); err != nil {
		t.Fatalf("receive while frozen: %v", err)
	}
	if err := l.Freeze(ctx, db, a.ID); !errors.Is(err, ledger.ErrInvalidStatus) {
		t.Fatalf("freeze twice: err = %v", err)
	}
	if err := l.Close(ctx, db, a.ID); !errors.Is(err, ledger.ErrAccountNotEmpty) {
		t.Fatalf("close non-empty: err = %v", err)
	}
	if err := l.Unfreeze(ctx, db, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Post(ctx, db, transfer(a.ID, bank.ID, 105)); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(ctx, db, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(bank.ID, eur(5)), ledger.CreditOf(a.ID, eur(5))}}); !errors.Is(err, ledger.ErrAccountClosed) {
		t.Fatalf("post to closed: err = %v", err)
	}
	if err := l.Unfreeze(ctx, db, a.ID); !errors.Is(err, ledger.ErrInvalidStatus) {
		t.Fatalf("reopen closed: err = %v", err)
	}
}

func TestEntriesPagination(t *testing.T) {
	ctx := context.Background()
	l, db := setup(t)
	bank := account(t, l, db, ledger.AccountInput{NormalSide: ledger.Debit, AllowNegative: true})
	a := account(t, l, db, ledger.AccountInput{})
	for i := range 7 {
		if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{
			ledger.DebitOf(bank.ID, eur(int64(i+1))), ledger.CreditOf(a.ID, eur(int64(i+1))),
		}}); err != nil {
			t.Fatal(err)
		}
	}
	var all []ledger.Entry
	after := int64(0)
	for {
		page, err := l.Entries(ctx, db, a.ID, after, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		after = page[len(page)-1].AccountVersion
	}
	if len(all) != 7 {
		t.Fatalf("got %d entries", len(all))
	}
	running := int64(0)
	for i, e := range all {
		running += int64(i + 1)
		if e.AccountVersion != int64(i+1) || e.BalanceAfter.Minor() != running || e.Side != ledger.Credit {
			t.Fatalf("entry %d = %+v", i, e)
		}
	}
}

// The checker catches a balance changed behind the ledger's back.
func TestCheckDetectsTampering(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	l := ledger.New(New())
	bank, _ := l.CreateAccount(ctx, db, ledger.AccountInput{Currency: money.EUR, NormalSide: ledger.Debit, AllowNegative: true})
	a, _ := l.CreateAccount(ctx, db, ledger.AccountInput{Currency: money.EUR})
	if _, err := l.Post(ctx, db, ledger.PostInput{Postings: []ledger.Posting{ledger.DebitOf(bank.ID, eur(100)), ledger.CreditOf(a.ID, eur(100))}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE gpf_ledger_accounts SET balance = 1000000 WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	r, err := l.Check(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Accounts) != 1 || r.Accounts[0].AccountID != a.ID || r.Accounts[0].EntriesSum.Int64() != 100 {
		t.Fatalf("report = %+v", r)
	}
}
