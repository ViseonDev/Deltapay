package ledger

import (
	"errors"
	"math"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

func eur(v int64) money.Amount { return money.New(v, money.EUR) }
func usd(v int64) money.Amount { return money.New(v, money.USD) }

func TestValidatePostings(t *testing.T) {
	tests := []struct {
		name string
		ps   []Posting
		want error
	}{
		{"simple", []Posting{DebitOf("a", eur(100)), CreditOf("b", eur(100))}, nil},
		{"multi-leg card payment", []Posting{
			DebitOf("psp", eur(10000)),
			CreditOf("merchant", eur(9700)), CreditOf("fees", eur(250)), CreditOf("vat", eur(50)),
		}, nil},
		{"two currencies, each balanced", []Posting{
			DebitOf("a_eur", eur(100)), CreditOf("fx_eur", eur(100)),
			DebitOf("fx_usd", usd(108)), CreditOf("a_usd", usd(108)),
		}, nil},
		{"near max int64 legs", []Posting{
			DebitOf("a", eur(math.MaxInt64)), DebitOf("b", eur(math.MaxInt64)),
			CreditOf("c", eur(math.MaxInt64)), CreditOf("d", eur(math.MaxInt64)),
		}, nil},
		{"one posting", []Posting{DebitOf("a", eur(100))}, ErrInvalidTransaction},
		{"none", nil, ErrInvalidTransaction},
		{"unbalanced", []Posting{DebitOf("a", eur(100)), CreditOf("b", eur(99))}, ErrUnbalanced},
		{"balanced total but across currencies", []Posting{DebitOf("a", eur(100)), CreditOf("b", usd(100))}, ErrUnbalanced},
		{"zero amount", []Posting{DebitOf("a", eur(0)), CreditOf("b", eur(0))}, ErrInvalidTransaction},
		{"negative amount", []Posting{DebitOf("a", eur(-5)), CreditOf("b", eur(-5))}, ErrInvalidTransaction},
		{"missing account", []Posting{DebitOf("", eur(1)), CreditOf("b", eur(1))}, ErrInvalidTransaction},
		{"bad side", []Posting{{AccountID: "a", Side: "up", Amount: eur(1)}, CreditOf("b", eur(1))}, ErrInvalidTransaction},
		{"no currency", []Posting{DebitOf("a", money.Amount{}), CreditOf("b", money.Amount{})}, ErrInvalidTransaction},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePostings(tt.ps)
			if (tt.want == nil) != (err == nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateTooManyPostings(t *testing.T) {
	ps := make([]Posting, 0, MaxPostings+2)
	for range (MaxPostings + 2) / 2 {
		ps = append(ps, DebitOf("a", eur(1)), CreditOf("b", eur(1)))
	}
	if err := ValidatePostings(ps); !errors.Is(err, ErrInvalidTransaction) {
		t.Fatalf("err = %v", err)
	}
}
