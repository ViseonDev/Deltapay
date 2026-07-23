package money

import (
	"math"
	"strconv"
	"strings"
)

// String formats as "10.50 EUR".
func (a Amount) String() string {
	return a.Decimal() + " " + a.currency.code
}

// Decimal formats the value without currency, e.g. "10.50" or "-0.05".
func (a Amount) Decimal() string {
	neg := a.minor < 0
	// unsigned so MinInt64 doesn't blow up
	u := uint64(a.minor)
	if neg {
		u = -u
	}
	digits := strconv.FormatUint(u, 10)
	exp := int(a.currency.exponent)
	if exp > 0 {
		if len(digits) <= exp {
			digits = strings.Repeat("0", exp-len(digits)+1) + digits
		}
		digits = digits[:len(digits)-exp] + "." + digits[len(digits)-exp:]
	}
	if neg {
		return "-" + digits
	}
	return digits
}

// Parse reads a decimal string like "10.50" in currency c. Extra precision is an error.
// Accepted: optional sign, digits, optional "." followed by 1..exponent digits.
func Parse(s string, c Currency) (Amount, error) {
	bad := func() (Amount, error) {
		return Amount{}, ErrInvalidFormat.With("cannot parse " + strconv.Quote(s) + " as " + c.code)
	}
	if c.IsZero() {
		return Amount{}, ErrUnknownCurrency.With("zero currency")
	}
	str := s
	neg := false
	if str != "" && (str[0] == '-' || str[0] == '+') {
		neg = str[0] == '-'
		str = str[1:]
	}
	intPart, frac, hasDot := strings.Cut(str, ".")
	exp := int(c.exponent)
	if intPart == "" || !allDigits(intPart) || (hasDot && (frac == "" || !allDigits(frac))) {
		return bad()
	}
	if len(frac) > exp {
		return bad()
	}
	digits := intPart + frac + strings.Repeat("0", exp-len(frac))

	// Accumulate as uint64 magnitude; MinInt64 magnitude is MaxInt64+1.
	limit := uint64(math.MaxInt64)
	if neg {
		limit++
	}
	var u uint64
	for i := 0; i < len(digits); i++ {
		d := uint64(digits[i] - '0')
		if u > (limit-d)/10 {
			return Amount{}, ErrOverflow.With(strconv.Quote(s) + " overflows " + c.code)
		}
		u = u*10 + d
	}
	v := int64(u)
	if neg {
		v = -v // wraps correctly for MinInt64
	}
	return Amount{v, c}, nil
}

// MustParse is Parse that panics on error. For constants and tests only.
func MustParse(s string, c Currency) Amount {
	a, err := Parse(s, c)
	if err != nil {
		panic(err)
	}
	return a
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
