// Package pan handles primary account numbers (card numbers) safely:
// normalization, Luhn validation, brand detection and PCI DSS masking.
//
// A PAN is a [PAN] value whose String, GoString, Format and MarshalJSON
// all print the masked form, so a stray log line or JSON encoding never
// leaks the full number. Use Digits only where the full number is needed,
// typically right before encrypting or tokenizing it.
package pan

import (
	"fmt"
	"strings"

	"github.com/ViseonDev/Deltapay/errs"
)

// Error codes returned by this package.
var (
	ErrInvalid = errs.New("pan.invalid", "invalid card number")
)

// PAN is a validated card number.
type PAN struct{ digits string }

// Parse normalizes s (spaces and dashes removed), checks the length (12 to
// 19 digits) and the Luhn checksum.
func Parse(s string) (PAN, error) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-':
		default:
			return PAN{}, ErrInvalid.With("card number may only contain digits, spaces and dashes")
		}
	}
	d := b.String()
	if len(d) < 12 || len(d) > 19 {
		return PAN{}, ErrInvalid.With("card number must have 12 to 19 digits")
	}
	if !Luhn(d) {
		return PAN{}, ErrInvalid.With("card number checksum does not match")
	}
	return PAN{d}, nil
}

// Luhn reports whether the digit string passes the Luhn (mod 10) check.
func Luhn(digits string) bool {
	if digits == "" {
		return false
	}
	sum, double := 0, false
	for i := len(digits) - 1; i >= 0; i-- {
		c := digits[i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// Digits returns the full number. Handle the result as cardholder data.
func (p PAN) Digits() string { return p.digits }

// IsZero reports whether p is the zero value.
func (p PAN) IsZero() bool { return p.digits == "" }

// BIN returns the issuer identification number: the first 8 digits for
// 16-digit and longer PANs (ISO/IEC 7812 since 2017), else the first 6.
func (p PAN) BIN() string {
	if len(p.digits) >= 16 {
		return p.digits[:8]
	}
	return p.digits[:min(6, len(p.digits))]
}

// Last4 returns the last four digits.
func (p PAN) Last4() string {
	if len(p.digits) < 4 {
		return ""
	}
	return p.digits[len(p.digits)-4:]
}

// Masked shows at most the first six and last four digits, the most PCI DSS
// allows for display: 424242******4242.
func (p PAN) Masked() string {
	n := len(p.digits)
	if n == 0 {
		return ""
	}
	if n < 12 {
		return strings.Repeat("*", n)
	}
	return p.digits[:6] + strings.Repeat("*", n-10) + p.digits[n-4:]
}

// String returns the masked form.
func (p PAN) String() string { return p.Masked() }

// GoString returns the masked form, so %#v does not leak the number.
func (p PAN) GoString() string { return "pan.PAN(" + p.Masked() + ")" }

// Format prints the masked form for every verb.
func (p PAN) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(p.Masked())) }

// MarshalJSON encodes the masked form. To store the number, encrypt or
// tokenize Digits instead.
func (p PAN) MarshalJSON() ([]byte, error) { return []byte(`"` + p.Masked() + `"`), nil }

// MarshalText encodes the masked form (used by slog and encoding/xml).
func (p PAN) MarshalText() ([]byte, error) { return []byte(p.Masked()), nil }

// Brand is a card scheme.
type Brand string

// Brands detected by BrandOf.
const (
	Visa       Brand = "visa"
	Mastercard Brand = "mastercard"
	Amex       Brand = "amex"
	Discover   Brand = "discover"
	JCB        Brand = "jcb"
	Diners     Brand = "diners"
	UnionPay   Brand = "unionpay"
	Maestro    Brand = "maestro"
	Unknown    Brand = "unknown"
)

// BrandOf guesses the scheme from the leading digits. It is a hint for UI
// and routing; the issuer's BIN table is authoritative.
func (p PAN) BrandOf() Brand {
	d := p.digits
	prefix := func(lo, hi, n int) bool {
		if len(d) < n {
			return false
		}
		v := 0
		for _, c := range d[:n] {
			v = v*10 + int(c-'0')
		}
		return v >= lo && v <= hi
	}
	switch {
	case prefix(4, 4, 1):
		return Visa
	case prefix(51, 55, 2), prefix(2221, 2720, 4):
		return Mastercard
	case prefix(34, 34, 2), prefix(37, 37, 2):
		return Amex
	case prefix(6011, 6011, 4), prefix(644, 649, 3), prefix(65, 65, 2):
		return Discover
	case prefix(3528, 3589, 4):
		return JCB
	case prefix(300, 305, 3), prefix(36, 36, 2), prefix(38, 39, 2):
		return Diners
	case prefix(62, 62, 2):
		return UnionPay
	case prefix(50, 50, 2), prefix(56, 58, 2), prefix(6, 6, 1):
		return Maestro
	}
	return Unknown
}
