package money

import (
	"errors"
	"math"
	"testing"
)

func TestAddSub(t *testing.T) {
	a, b := New(1050, EUR), New(250, EUR)
	sum, err := a.Add(b)
	if err != nil || sum.Minor() != 1300 {
		t.Fatalf("Add = %v, %v", sum, err)
	}
	diff, err := a.Sub(b)
	if err != nil || diff.Minor() != 800 {
		t.Fatalf("Sub = %v, %v", diff, err)
	}
	if _, err := a.Add(New(1, USD)); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Add mismatch err = %v", err)
	}
	if _, err := a.Sub(New(1, USD)); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Sub mismatch err = %v", err)
	}
}

func TestOverflow(t *testing.T) {
	max, min := New(math.MaxInt64, EUR), New(math.MinInt64, EUR)
	one := New(1, EUR)
	if _, err := max.Add(one); !errors.Is(err, ErrOverflow) {
		t.Errorf("max+1 err = %v", err)
	}
	if _, err := min.Sub(one); !errors.Is(err, ErrOverflow) {
		t.Errorf("min-1 err = %v", err)
	}
	if _, err := min.Neg(); !errors.Is(err, ErrOverflow) {
		t.Errorf("-min err = %v", err)
	}
	if _, err := max.Sub(New(-1, EUR)); !errors.Is(err, ErrOverflow) {
		t.Errorf("max-(-1) err = %v", err)
	}
	if got, err := max.Add(New(-1, EUR)); err != nil || got.Minor() != math.MaxInt64-1 {
		t.Errorf("max+(-1) = %v, %v", got, err)
	}
}

func TestCmpAndSign(t *testing.T) {
	c, err := New(1, EUR).Cmp(New(2, EUR))
	if err != nil || c != -1 {
		t.Fatalf("Cmp = %d, %v", c, err)
	}
	if _, err := New(1, EUR).Cmp(New(1, GBP)); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Cmp mismatch err = %v", err)
	}
	if !Zero(EUR).IsZero() || !New(-1, EUR).IsNegative() || !New(1, EUR).IsPositive() {
		t.Fatal("sign helpers wrong")
	}
}
