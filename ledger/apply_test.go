package ledger

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"pgregory.net/rapid"
)

var now = time.Date(2026, 9, 3, 20, 0, 0, 0, time.UTC)

func acct(id string, side Side, balance int64, allowNeg bool) Account {
	return Account{ID: id, NormalSide: side, Status: Active, AllowNegative: allowNeg, Balance: eur(balance)}
}

func byID(accs ...Account) map[string]Account {
	m := map[string]Account{}
	for _, a := range accs {
		m[a.ID] = a
	}
	return m
}

func TestApplyCardPayment(t *testing.T) {
	accs := byID(
		acct("psp", Debit, 0, true),
		acct("merchant", Credit, 0, false),
		acct("fees", Credit, 0, false),
		acct("vat", Credit, 0, false),
	)
	ps := []Posting{
		DebitOf("psp", eur(10000)),
		CreditOf("merchant", eur(9700)), CreditOf("fees", eur(250)), CreditOf("vat", eur(50)),
	}
	out, entries, err := apply(accs, ps, "tx1", now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"psp": 10000, "merchant": 9700, "fees": 250, "vat": 50}
	for _, a := range out {
		if a.Balance.Minor() != want[a.ID] || a.Version != 1 {
			t.Errorf("%s: balance %v version %d", a.ID, a.Balance, a.Version)
		}
	}
	if len(entries) != 4 || entries[0].BalanceAfter.Minor() != 10000 || entries[0].TransactionID != "tx1" {
		t.Fatalf("entries = %+v", entries)
	}
	for i := 1; i < len(out); i++ {
		if out[i-1].ID >= out[i].ID {
			t.Fatal("accounts must be sorted by ID")
		}
	}
}

func TestApplyPolicies(t *testing.T) {
	frozen := acct("frozen", Credit, 500, false)
	frozen.Status = Frozen
	closed := acct("closed", Credit, 0, false)
	closed.Status = Closed
	usdAcc := Account{ID: "usd", NormalSide: Credit, Status: Active, Balance: usd(0)}
	accs := byID(acct("cust", Credit, 100, false), acct("src", Credit, 1000, false),
		acct("recv", Debit, 0, true), frozen, closed, usdAcc,
		acct("max", Credit, math.MaxInt64, false))

	tests := []struct {
		name string
		ps   []Posting
		want error
	}{
		{"spend more than balance", []Posting{DebitOf("cust", eur(101)), CreditOf("src", eur(101))}, ErrInsufficientFunds},
		{"spend exact balance", []Posting{DebitOf("cust", eur(100)), CreditOf("src", eur(100))}, nil},
		{"receivable may go negative", []Posting{CreditOf("recv", eur(50)), DebitOf("cust", eur(50))}, nil},
		{"frozen can receive", []Posting{DebitOf("src", eur(10)), CreditOf("frozen", eur(10))}, nil},
		{"frozen cannot send", []Posting{DebitOf("frozen", eur(10)), CreditOf("src", eur(10))}, ErrAccountFrozen},
		{"closed cannot receive", []Posting{DebitOf("src", eur(10)), CreditOf("closed", eur(10))}, ErrAccountClosed},
		{"wrong currency", []Posting{DebitOf("recv", eur(10)), CreditOf("usd", eur(10))}, ErrCurrencyMismatch},
		{"unknown account", []Posting{DebitOf("recv", eur(10)), CreditOf("nope", eur(10))}, ErrAccountNotFound},
		{"overflow", []Posting{DebitOf("recv", eur(1)), CreditOf("max", eur(1))}, ErrInvalidTransaction},
		{"net within transaction", []Posting{
			DebitOf("cust", eur(150)), CreditOf("cust", eur(60)), CreditOf("src", eur(90)),
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := apply(accs, tt.ps, "tx", now)
			if (tt.want == nil) != (err == nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestApplySameAccountTwice(t *testing.T) {
	accs := byID(acct("a", Credit, 100, false), acct("b", Credit, 0, false))
	out, entries, err := apply(accs, []Posting{
		DebitOf("a", eur(30)), DebitOf("a", eur(20)), CreditOf("b", eur(50)),
	}, "tx", now)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Balance.Minor() != 50 || out[0].Version != 2 {
		t.Fatalf("a = %v v%d", out[0].Balance, out[0].Version)
	}
	if entries[0].AccountVersion != 1 || entries[1].AccountVersion != 2 || entries[1].BalanceAfter.Minor() != 50 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestAccountIDsSortedUnique(t *testing.T) {
	got := accountIDs([]Posting{DebitOf("c", eur(1)), CreditOf("a", eur(1)), DebitOf("c", eur(1)), CreditOf("b", eur(1))})
	if fmt.Sprint(got) != "[a b c]" {
		t.Fatalf("got %v", got)
	}
}

// Property: for any sequence of valid balanced transactions accepted by apply,
// debit-normal balances sum to credit-normal balances, per currency, and each
// account's balance equals the sum of its entries.
func TestPropApplyConservesMoney(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 6).Draw(t, "accounts")
		accs := map[string]Account{}
		for i := range n {
			side := rapid.SampledFrom([]Side{Debit, Credit}).Draw(t, "side")
			cur := rapid.SampledFrom([]money.Currency{money.EUR, money.JPY}).Draw(t, "currency")
			id := fmt.Sprintf("acc%d", i)
			accs[id] = Account{ID: id, NormalSide: side, Status: Active,
				AllowNegative: rapid.Bool().Draw(t, "neg"), Balance: money.Zero(cur)}
		}
		fromEntries := map[string]*big.Int{}
		steps := rapid.IntRange(1, 30).Draw(t, "steps")
		for range steps {
			from := rapid.SampledFrom(keys(accs)).Draw(t, "from")
			to := rapid.SampledFrom(keys(accs)).Draw(t, "to")
			if accs[from].Currency() != accs[to].Currency() {
				continue
			}
			amt := money.New(rapid.Int64Range(1, 1_000_000).Draw(t, "amount"), accs[from].Currency())
			out, entries, err := apply(accs, []Posting{DebitOf(from, amt), CreditOf(to, amt)}, "tx", now)
			if err != nil {
				if !errors.Is(err, ErrInsufficientFunds) {
					t.Fatalf("unexpected error: %v", err)
				}
				continue
			}
			for _, a := range out {
				accs[a.ID] = a
			}
			for _, e := range entries {
				if fromEntries[e.AccountID] == nil {
					fromEntries[e.AccountID] = new(big.Int)
				}
				v := big.NewInt(e.Amount.Minor())
				if e.Side != accs[e.AccountID].NormalSide {
					v.Neg(v)
				}
				fromEntries[e.AccountID].Add(fromEntries[e.AccountID], v)
			}
		}
		totals := map[money.Currency]*big.Int{}
		for _, a := range accs {
			if totals[a.Currency()] == nil {
				totals[a.Currency()] = new(big.Int)
			}
			v := big.NewInt(a.Balance.Minor())
			if a.NormalSide == Credit {
				v.Neg(v)
			}
			totals[a.Currency()].Add(totals[a.Currency()], v)
			if !a.AllowNegative && a.Balance.IsNegative() {
				t.Fatalf("%s negative without permission: %v", a.ID, a.Balance)
			}
			sum := fromEntries[a.ID]
			if sum == nil {
				sum = new(big.Int)
			}
			if sum.Cmp(big.NewInt(a.Balance.Minor())) != 0 {
				t.Fatalf("%s balance %v, entries sum %s", a.ID, a.Balance, sum)
			}
		}
		for c, v := range totals {
			if v.Sign() != 0 {
				t.Fatalf("%s: debit-normal minus credit-normal = %s", c, v)
			}
		}
	})
}

func keys(m map[string]Account) []string { return slices.Sorted(maps.Keys(m)) }
