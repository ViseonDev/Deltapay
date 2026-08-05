package idempotency

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestFingerprint(t *testing.T) {
	base := Fingerprint("POST", "/transfers", []byte(`{"amount":100}`))
	if len(base) != 32 {
		t.Fatalf("len = %d", len(base))
	}
	if !bytes.Equal(base, Fingerprint("POST", "/transfers", []byte(`{"amount":100}`))) {
		t.Fatal("fingerprint must be deterministic")
	}
	others := [][]byte{
		Fingerprint("PUT", "/transfers", []byte(`{"amount":100}`)),
		Fingerprint("POST", "/transfer", []byte(`{"amount":100}`)),
		Fingerprint("POST", "/transfers", []byte(`{"amount":101}`)),
		// field boundaries must not be ambiguous
		Fingerprint("POST/", "transfers", []byte(`{"amount":100}`)),
	}
	for i, o := range others {
		if bytes.Equal(base, o) {
			t.Errorf("case %d collides", i)
		}
	}
}

func TestValidateKey(t *testing.T) {
	tests := []struct {
		key  string
		want error
	}{
		{"a", nil},
		{"7f8a2c1e-4b6d-4e1a-9c3f-0d2b5a6e8f10", nil},
		{strings.Repeat("k", MaxKeyLen), nil},
		{"", ErrMissingKey},
		{strings.Repeat("k", MaxKeyLen+1), ErrInvalidKey},
		{"tab\tkey", ErrInvalidKey},
		{"clé", ErrInvalidKey},
	}
	for _, tt := range tests {
		err := ValidateKey(tt.key)
		if (tt.want == nil) != (err == nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
			t.Errorf("ValidateKey(%.20q) = %v, want %v", tt.key, err, tt.want)
		}
	}
}
