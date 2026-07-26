package money

import (
	"errors"
	"math/big"
	"testing"

	"pgregory.net/rapid"
)

var currencies = []Currency{EUR, JPY, KWD, MustCurrency("CLF")}

func genAmount() *rapid.Generator[Amount] {
	return rapid.Custom(func(t *rapid.T) Amount {
		c := rapid.SampledFrom(currencies).Draw(t, "currency")
		return New(rapid.Int64().Draw(t, "minor"), c)
	})
}

// Add either matches exact big-integer addition or reports overflow.
func TestPropAddMatchesBigInt(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := genAmount().Draw(t, "a")
		b := New(rapid.Int64().Draw(t, "b"), a.Currency())
		exact := new(big.Int).Add(big.NewInt(a.Minor()), big.NewInt(b.Minor()))
		got, err := a.Add(b)
		if !exact.IsInt64() {
			if !errors.Is(err, ErrOverflow) {
				t.Fatalf("%v + %v: want overflow, got %v, %v", a, b, got, err)
			}
			return
		}
		if err != nil || got.Minor() != exact.Int64() {
			t.Fatalf("%v + %v = %v, %v; want %s", a, b, got, err, exact)
		}
	})
}

// Sub either matches exact big-integer subtraction or reports overflow.
func TestPropSubMatchesBigInt(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := genAmount().Draw(t, "a")
		b := New(rapid.Int64().Draw(t, "b"), a.Currency())
		exact := new(big.Int).Sub(big.NewInt(a.Minor()), big.NewInt(b.Minor()))
		got, err := a.Sub(b)
		if !exact.IsInt64() {
			if !errors.Is(err, ErrOverflow) {
				t.Fatalf("%v - %v: want overflow, got %v, %v", a, b, got, err)
			}
			return
		}
		if err != nil || got.Minor() != exact.Int64() {
			t.Fatalf("%v - %v = %v, %v; want %s", a, b, got, err, exact)
		}
	})
}

// Each allocated part is within one minor unit of its exact share.
func TestPropAllocateIsProportional(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := genAmount().Draw(t, "a")
		ratios := rapid.SliceOfN(rapid.Int64Range(0, 1<<40), 1, 12).Draw(t, "ratios")
		sum := new(big.Int)
		for _, r := range ratios {
			sum.Add(sum, big.NewInt(r))
		}
		if sum.Sign() == 0 {
			t.Skip("zero ratios")
		}
		parts, err := a.Allocate(ratios...)
		if err != nil {
			t.Fatal(err)
		}
		total := new(big.Int)
		for i, p := range parts {
			total.Add(total, big.NewInt(p.Minor()))
			exact := new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(a.Minor()), big.NewInt(ratios[i])), sum)
			diff := new(big.Rat).Sub(new(big.Rat).SetInt64(p.Minor()), exact)
			if diff.Abs(diff).Cmp(big.NewRat(1, 1)) >= 0 {
				t.Fatalf("part %d = %d, exact share %s", i, p.Minor(), exact.FloatString(4))
			}
			if ratios[i] == 0 && !p.IsZero() {
				t.Fatalf("zero ratio got %v", p)
			}
		}
		if total.Cmp(big.NewInt(a.Minor())) != 0 {
			t.Fatalf("parts sum %s, total %d", total, a.Minor())
		}
	})
}

// Formatting then parsing returns the same amount for every currency exponent.
func TestPropStringParseRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := genAmount().Draw(t, "a")
		got, err := Parse(a.Decimal(), a.Currency())
		if err != nil || got != a {
			t.Fatalf("round trip %v -> %v, %v", a, got, err)
		}
	})
}
