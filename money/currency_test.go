package money

import (
	"errors"
	"testing"
)

func TestParseCurrency(t *testing.T) {
	tests := []struct {
		in      string
		code    string
		exp     uint8
		wantErr error
	}{
		{"EUR", "EUR", 2, nil},
		{"eur", "EUR", 2, nil},
		{" JPY ", "JPY", 0, nil},
		{"KWD", "KWD", 3, nil},
		{"CLF", "CLF", 4, nil},
		{"XXX1", "", 0, ErrUnknownCurrency},
		{"", "", 0, ErrUnknownCurrency},
	}
	for _, tt := range tests {
		c, err := ParseCurrency(tt.in)
		if !errors.Is(err, tt.wantErr) || (err == nil && tt.wantErr != nil) {
			t.Errorf("ParseCurrency(%q) err = %v, want %v", tt.in, err, tt.wantErr)
			continue
		}
		if tt.wantErr == nil && (c.Code() != tt.code || c.Exponent() != tt.exp) {
			t.Errorf("ParseCurrency(%q) = %s/%d", tt.in, c.Code(), c.Exponent())
		}
	}
}
