package envelope

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func kms(t *testing.T) *LocalKMS {
	t.Helper()
	k, err := NewLocalKMS(map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32), "k2": bytes.Repeat([]byte{2}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	ctx := context.Background()
	s := NewSealer(kms(t), "k1")
	secret := []byte("4242424242424242")
	a, err := s.Seal(ctx, secret, []byte("tok_1"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Seal(ctx, secret, []byte("tok_1"))
	if bytes.Equal(a, b) || bytes.Contains(a, secret) {
		t.Fatal("ciphertexts must be randomized and opaque")
	}
	got, err := s.Open(ctx, a, []byte("tok_1"))
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("%s, %v", got, err)
	}
	if id, _ := KeyID(a); id != "k1" {
		t.Fatalf("key id %q", id)
	}
}

func TestOpenRejects(t *testing.T) {
	ctx := context.Background()
	k := kms(t)
	s := NewSealer(k, "k1")
	sealed, _ := s.Seal(ctx, []byte("secret"), []byte("a"))
	if _, err := s.Open(ctx, sealed, []byte("b")); !errors.Is(err, ErrDecryptFailed) {
		t.Errorf("wrong aad: %v", err)
	}
	for i := range sealed {
		c := bytes.Clone(sealed)
		c[i] ^= 1
		if _, err := s.Open(ctx, c, []byte("a")); err == nil {
			t.Fatalf("flipped byte %d accepted", i)
		}
	}
	for _, bad := range [][]byte{nil, []byte("dpe1"), []byte("xxxx\x00\x01k"), sealed[:20]} {
		if _, err := s.Open(ctx, bad, nil); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := NewSealer(k, "nope").Seal(ctx, []byte("x"), nil); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("unknown key: %v", err)
	}
}

func TestRotation(t *testing.T) {
	ctx := context.Background()
	k := kms(t)
	old, _ := NewSealer(k, "k1").Seal(ctx, []byte("v"), nil)
	// After rotating to k2, values sealed under k1 still open.
	got, err := NewSealer(k, "k2").Open(ctx, old, nil)
	if err != nil || string(got) != "v" {
		t.Fatalf("%s %v", got, err)
	}
}

func TestLocalKMSKeySize(t *testing.T) {
	if _, err := NewLocalKMS(map[string][]byte{"short": []byte("x")}); err == nil {
		t.Fatal("short master key accepted")
	}
}

func FuzzOpen(f *testing.F) {
	k, _ := NewLocalKMS(map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32)})
	s := NewSealer(k, "k1")
	sealed, _ := s.Seal(context.Background(), []byte("x"), nil)
	f.Add(sealed)
	f.Add([]byte("dpe1\x00\x02k1\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = s.Open(context.Background(), b, nil) // must not panic
	})
}
