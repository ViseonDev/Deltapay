package webhooks

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	now    = time.Unix(1_760_000_000, 0)
	secret = []byte("whsec_test_secret")
	body   = []byte(`{"id":"evt_1","type":"payment.captured"}`)
)

func TestSignVerify(t *testing.T) {
	h := Sign(secret, now, body)
	if !strings.HasPrefix(h, "t=1760000000,v1=") {
		t.Fatalf("header = %s", h)
	}
	if err := Verify([][]byte{secret}, h, body, now.Add(time.Minute), 0); err != nil {
		t.Fatal(err)
	}
}

// Fixed vector (computed with openssl) so other implementations can check compatibility.
func TestKnownVector(t *testing.T) {
	want := "t=1,v1=1122767b193110cfec322b6f199b599edbf608ed087f2d27afb0b97d99523908"
	if got := Sign([]byte("secret"), time.Unix(1, 0), []byte("{}")); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}

func TestVerifyRejects(t *testing.T) {
	good := Sign(secret, now, body)
	tests := []struct {
		name   string
		header string
		body   []byte
		at     time.Time
		want   error
	}{
		{"tampered body", good, []byte(`{"id":"evt_1","type":"payment.refunded"}`), now, ErrInvalidSignature},
		{"wrong secret", Sign([]byte("other"), now, body), body, now, ErrInvalidSignature},
		{"too old", good, body, now.Add(6 * time.Minute), ErrTimestamp},
		{"from the future", good, body, now.Add(-6 * time.Minute), ErrTimestamp},
		{"empty", "", body, now, ErrMalformedSignature},
		{"no v1", "t=1760000000", body, now, ErrMalformedSignature},
		{"no t", "v1=" + strings.Repeat("ab", 32), body, now, ErrMalformedSignature},
		{"short v1", "t=1760000000,v1=abcd", body, now, ErrMalformedSignature},
		{"repeated t", "t=1,t=2,v1=" + strings.Repeat("ab", 32), body, now, ErrMalformedSignature},
		{"garbage", "hello", body, now, ErrMalformedSignature},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Verify([][]byte{secret}, tt.header, tt.body, tt.at, 0); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

// During rotation the sender signs with old and new secrets; either verifies.
func TestRotation(t *testing.T) {
	oldS, newS := []byte("old"), []byte("new")
	h := Sign(oldS, now, body) + ",v1=" + strings.TrimPrefix(strings.Split(Sign(newS, now, body), ",")[1], "v1=")
	for _, s := range [][]byte{oldS, newS} {
		if err := Verify([][]byte{s}, h, body, now, 0); err != nil {
			t.Fatalf("secret %s: %v", s, err)
		}
	}
	if err := Verify([][]byte{[]byte("x"), newS}, Sign(newS, now, body), body, now, 0); err != nil {
		t.Fatalf("verifier with two secrets: %v", err)
	}
}

func TestParseIgnoresUnknownSchemes(t *testing.T) {
	h := Sign(secret, now, body) + ",v0=deadbeef"
	if err := Verify([][]byte{secret}, h, body, now, 0); err != nil {
		t.Fatal(err)
	}
}
