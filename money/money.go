// Package money provides exact monetary amounts as int64 minor units.
//
// An [Amount] is a count of minor units plus a [Currency]; 1050 EUR is 10.50 EUR.
// There are no floats anywhere: arithmetic is checked and returns [ErrOverflow]
// instead of wrapping, and mixing currencies returns [ErrCurrencyMismatch].
//
// [Amount.Split] and [Amount.Allocate] never lose a minor unit: the parts always
// sum to the total, and any remainder is handed out one unit at a time from the
// first part.
//
// Parsing and formatting follow the ISO 4217 exponent of the currency. Extra
// precision is an error, never a silent rounding:
//
//	money.Parse("10.505", money.EUR) // money.invalid_format
package money

import "math"

// Amount is an exact monetary value: minor units + currency. 1050 EUR = 10.50 EUR.
type Amount struct {
	minor    int64
	currency Currency
}

// New returns an amount of minor units in currency c.
func New(minor int64, c Currency) Amount { return Amount{minor, c} }

// Zero returns a zero amount in currency c.
func Zero(c Currency) Amount { return Amount{0, c} }

// Minor returns the value in minor units.
func (a Amount) Minor() int64 { return a.minor }

// Currency returns the currency.
func (a Amount) Currency() Currency { return a.currency }

// IsZero reports whether the value is 0.
func (a Amount) IsZero() bool { return a.minor == 0 }

// IsNegative reports whether the value is < 0.
func (a Amount) IsNegative() bool { return a.minor < 0 }

// IsPositive reports whether the value is > 0.
func (a Amount) IsPositive() bool { return a.minor > 0 }

// SameCurrency reports whether a and b share a currency.
func (a Amount) SameCurrency(b Amount) bool { return a.currency == b.currency }

// Add returns a + b. Errors on currency mismatch or overflow.
func (a Amount) Add(b Amount) (Amount, error) {
	if err := a.check(b); err != nil {
		return Amount{}, err
	}
	s := a.minor + b.minor
	// overflow: same sign in, different sign out
	if (a.minor >= 0) == (b.minor >= 0) && (s >= 0) != (a.minor >= 0) {
		return Amount{}, ErrOverflow.With(a.String() + " + " + b.String() + " overflows")
	}
	return Amount{s, a.currency}, nil
}

// Sub returns a - b. Errors on currency mismatch or overflow.
func (a Amount) Sub(b Amount) (Amount, error) {
	if err := a.check(b); err != nil {
		return Amount{}, err
	}
	d := a.minor - b.minor
	// overflow: signs differ and result sign != a
	if (a.minor >= 0) != (b.minor >= 0) && (d >= 0) != (a.minor >= 0) {
		return Amount{}, ErrOverflow.With(a.String() + " - " + b.String() + " overflows")
	}
	return Amount{d, a.currency}, nil
}

// Neg returns -a. Errors on overflow (MinInt64).
func (a Amount) Neg() (Amount, error) {
	if a.minor == math.MinInt64 {
		return Amount{}, ErrOverflow.With("cannot negate " + a.String())
	}
	return Amount{-a.minor, a.currency}, nil
}

// Abs returns |a|. Errors on overflow (MinInt64).
func (a Amount) Abs() (Amount, error) {
	if a.minor < 0 {
		return a.Neg()
	}
	return a, nil
}

// Cmp returns -1, 0 or 1. Errors on currency mismatch.
func (a Amount) Cmp(b Amount) (int, error) {
	if err := a.check(b); err != nil {
		return 0, err
	}
	switch {
	case a.minor < b.minor:
		return -1, nil
	case a.minor > b.minor:
		return 1, nil
	}
	return 0, nil
}

// Sum adds amounts of one currency. An empty list returns Zero(c).
func Sum(c Currency, as ...Amount) (Amount, error) {
	total := Zero(c)
	for _, a := range as {
		var err error
		if total, err = total.Add(a); err != nil {
			return Amount{}, err
		}
	}
	return total, nil
}

func (a Amount) check(b Amount) error {
	if a.currency != b.currency {
		return ErrCurrencyMismatch.With(a.currency.code + " vs " + b.currency.code)
	}
	return nil
}
