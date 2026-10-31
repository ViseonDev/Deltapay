package stripe

import (
	"fmt"
	"strings"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

// stripeExponent lists currencies where Stripe's amount unit differs from
// ISO 4217. https://docs.stripe.com/currencies#special-cases
var stripeExponent = map[string]uint8{
	"ISK": 2, // zero-decimal, but sent as two-decimal for backwards compatibility
	"UGX": 2, // same
	"MGA": 0, // ISO has two decimals, Stripe treats it as zero-decimal
}

var threeDecimal = map[string]bool{"BHD": true, "JOD": true, "KWD": true, "OMR": true, "TND": true}

func exponent(c money.Currency) uint8 {
	if e, ok := stripeExponent[c.Code()]; ok {
		return e
	}
	return c.Exponent()
}

// toStripe converts an amount to Stripe's integer amount and lowercase currency.
func toStripe(a money.Amount) (int64, string, error) {
	c := a.Currency()
	minor := a.Minor()
	iso, se := c.Exponent(), exponent(c)
	switch {
	case se > iso:
		for range se - iso {
			minor *= 10
		}
	case se < iso:
		for range iso - se {
			if minor%10 != 0 {
				return 0, "", psp.ErrInvalidRequest.With(fmt.Sprintf("Stripe charges %s in whole units; %s has a fractional part", c, a))
			}
			minor /= 10
		}
	}
	if threeDecimal[c.Code()] && minor%10 != 0 {
		return 0, "", psp.ErrInvalidRequest.With(fmt.Sprintf("Stripe requires %s amounts to end in 0; got %s", c, a))
	}
	return minor, strings.ToLower(c.Code()), nil
}

// fromStripe converts a Stripe amount back.
func fromStripe(amount int64, currency string) (money.Amount, error) {
	c, err := money.ParseCurrency(currency)
	if err != nil {
		return money.Amount{}, err
	}
	iso, se := c.Exponent(), exponent(c)
	switch {
	case iso > se:
		for range iso - se {
			amount *= 10
		}
	case iso < se:
		for range se - iso {
			amount /= 10
		}
	}
	return money.New(amount, c), nil
}
