package pan

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	p, err := Parse("4242 4242-4242 4242")
	if err != nil || p.Digits() != "4242424242424242" {
		t.Fatalf("%v %v", p.Digits(), err)
	}
	for _, bad := range []string{"4242424242424241", "42424242", "4242a24242424242", "", "12345678901234567890"} {
		if _, err := Parse(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestLuhn(t *testing.T) {
	for s, want := range map[string]bool{"79927398713": true, "79927398710": false, "0": true, "": false, "12a": false} {
		if Luhn(s) != want {
			t.Errorf("Luhn(%q) = %v", s, !want)
		}
	}
}

func TestMaskingNeverLeaks(t *testing.T) {
	p, _ := Parse("5555555555554444")
	const masked = "555555******4444"
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("charge", "card", p)
	js, _ := json.Marshal(map[string]any{"card": p})
	outputs := []string{p.String(), fmt.Sprint(p), fmt.Sprintf("%v %+v %#v %s %q %d", p, p, p, p, p, p), string(js), logged.String()}
	for _, out := range outputs {
		if strings.Contains(out, p.Digits()) || strings.Contains(out, "55555555") {
			t.Errorf("leak: %s", out)
		}
		if !strings.Contains(out, masked) {
			t.Errorf("no mask in %s", out)
		}
	}
	if p.Last4() != "4444" || p.BIN() != "55555555" {
		t.Errorf("last4 %s bin %s", p.Last4(), p.BIN())
	}
	amex, _ := Parse("378282246310005")
	if amex.Masked() != "378282*****0005" || amex.BIN() != "378282" {
		t.Errorf("amex %s %s", amex.Masked(), amex.BIN())
	}
}

func TestBrandOf(t *testing.T) {
	for num, want := range map[string]Brand{
		"4242424242424242": Visa, "5555555555554444": Mastercard, "2223003122003222": Mastercard,
		"378282246310005": Amex, "6011111111111117": Discover, "3566002020360505": JCB,
		"30569309025904": Diners, "6200000000000005": UnionPay, "6759649826438453": Maestro,
		"9000000000000001": Unknown,
	} {
		p, err := Parse(num)
		if err != nil {
			t.Fatalf("%s: %v", num, err)
		}
		if got := p.BrandOf(); got != want {
			t.Errorf("%s: %s, want %s", num, got, want)
		}
	}
}
