package stripe

import (
	"errors"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp"
)

func TestAmountConversion(t *testing.T) {
	cases := []struct {
		amount money.Amount
		stripe int64
		cur    string
	}{
		{money.MustParse("10.50", money.EUR), 1050, "eur"},
		{money.MustParse("1500", money.JPY), 1500, "jpy"},
		{money.MustParse("1500", money.MustCurrency("ISK")), 150000, "isk"},
		{money.MustParse("2000", money.MustCurrency("UGX")), 200000, "ugx"},
		{money.MustParse("300", money.MustCurrency("MGA")), 300, "mga"},
		{money.MustParse("1.230", money.KWD), 1230, "kwd"},
	}
	for _, c := range cases {
		n, cur, err := toStripe(c.amount)
		if err != nil || n != c.stripe || cur != c.cur {
			t.Errorf("toStripe(%s) = %d %s %v", c.amount, n, cur, err)
			continue
		}
		back, err := fromStripe(n, cur)
		if err != nil || back != c.amount {
			t.Errorf("fromStripe(%d, %s) = %s, %v", n, cur, back, err)
		}
	}
}

func TestAmountRejected(t *testing.T) {
	for _, a := range []money.Amount{
		money.MustParse("1.231", money.KWD),                  // three-decimal must end in 0
		money.MustParse("300.50", money.MustCurrency("MGA")), // zero-decimal at Stripe
	} {
		if _, _, err := toStripe(a); !errors.Is(err, psp.ErrInvalidRequest) {
			t.Errorf("%s: %v", a, err)
		}
	}
	if _, err := fromStripe(100, "xyz"); err == nil {
		t.Error("unknown currency accepted")
	}
}
