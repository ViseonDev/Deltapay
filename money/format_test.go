package money

import (
	"errors"
	"math"
	"testing"
)

func TestString(t *testing.T) {
	tests := []struct {
		a    Amount
		want string
	}{
		{New(1050, EUR), "10.50 EUR"},
		{New(5, EUR), "0.05 EUR"},
		{New(-5, EUR), "-0.05 EUR"},
		{New(1000, JPY), "1000 JPY"},
		{New(1234, KWD), "1.234 KWD"},
		{New(math.MinInt64, EUR), "-92233720368547758.08 EUR"},
	}
	for _, tt := range tests {
		if got := tt.a.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		in      string
		c       Currency
		want    int64
		wantErr error
	}{
		{"10.50", EUR, 1050, nil},
		{"10.5", EUR, 1050, nil},
		{"10", EUR, 1000, nil},
		{"-0.05", EUR, -5, nil},
		{"+1.00", EUR, 100, nil},
		{"1000", JPY, 1000, nil},
		{"1.234", KWD, 1234, nil},
		{"10.505", EUR, 0, ErrInvalidFormat},
		{"1.5", JPY, 0, ErrInvalidFormat},
		{"", EUR, 0, ErrInvalidFormat},
		{"abc", EUR, 0, ErrInvalidFormat},
		{"1.", EUR, 0, ErrInvalidFormat},
		{".5", EUR, 0, ErrInvalidFormat},
		{"1,50", EUR, 0, ErrInvalidFormat},
		{"92233720368547758.08", EUR, 0, ErrOverflow},
		{"-92233720368547758.08", EUR, math.MinInt64, nil},
	}
	for _, tt := range tests {
		got, err := Parse(tt.in, tt.c)
		if tt.wantErr != nil {
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Parse(%q) err = %v, want %v", tt.in, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got.Minor() != tt.want || got.Currency() != tt.c {
			t.Errorf("Parse(%q) = %v, %v; want %d", tt.in, got, err, tt.want)
		}
	}
}
