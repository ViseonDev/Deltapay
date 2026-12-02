package tokenize

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ViseonDev/Deltapay/pg"
	"github.com/ViseonDev/Deltapay/security/envelope"
	"github.com/ViseonDev/Deltapay/security/pan"
)

type memStore struct {
	mu   sync.Mutex
	recs map[string]Record
}

func (m *memStore) Insert(_ context.Context, _ pg.DBTX, r Record) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.recs {
		if bytes.Equal(x.Fingerprint, r.Fingerprint) {
			return x, nil
		}
	}
	m.recs[r.Token] = r
	return r, nil
}

func (m *memStore) ByToken(_ context.Context, _ pg.DBTX, token string) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[token]
	if !ok {
		return r, ErrNotFound
	}
	return r, nil
}

func (m *memStore) Delete(_ context.Context, _ pg.DBTX, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, token)
	return nil
}

// newTestVault returns a vault over store with throwaway keys.
func newTestVault(t testing.TB, store Store) *Vault {
	t.Helper()
	kms, err := envelope.NewLocalKMS(map[string][]byte{"k1": bytes.Repeat([]byte{7}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	v, err := New(store, envelope.NewSealer(kms, "k1"), bytes.Repeat([]byte{9}, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVault(t *testing.T) {
	ctx := context.Background()
	store := &memStore{recs: map[string]Record{}}
	v := newTestVault(t, store)
	p, _ := pan.Parse("4242424242424242")
	card, err := v.Tokenize(ctx, nil, p)
	if err != nil || !strings.HasPrefix(card.Token, Prefix) || card.Last4 != "4242" || card.Brand != pan.Visa {
		t.Fatalf("%+v, %v", card, err)
	}
	for _, r := range store.recs {
		if bytes.Contains(r.Sealed, []byte(p.Digits())) {
			t.Fatal("PAN stored in clear")
		}
	}
	again, _ := v.Tokenize(ctx, nil, p)
	if again.Token != card.Token {
		t.Fatal("same card got a new token")
	}
	got, err := v.Detokenize(ctx, nil, card.Token)
	if err != nil || got.Digits() != p.Digits() {
		t.Fatalf("detokenize: %v", err)
	}
	if err := v.Delete(ctx, nil, card.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Detokenize(ctx, nil, card.Token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestSwappedCiphertextFails(t *testing.T) {
	ctx := context.Background()
	store := &memStore{recs: map[string]Record{}}
	v := newTestVault(t, store)
	a, _ := pan.Parse("4242424242424242")
	b, _ := pan.Parse("5555555555554444")
	ca, _ := v.Tokenize(ctx, nil, a)
	cb, _ := v.Tokenize(ctx, nil, b)
	// Someone with write access copies card B's ciphertext onto token A.
	ra := store.recs[ca.Token]
	ra.Sealed = store.recs[cb.Token].Sealed
	store.recs[ca.Token] = ra
	if _, err := v.Detokenize(ctx, nil, ca.Token); !errors.Is(err, envelope.ErrDecryptFailed) {
		t.Fatalf("got %v", err)
	}
}

func TestTokenValidation(t *testing.T) {
	v := newTestVault(t, &memStore{recs: map[string]Record{}})
	for _, tok := range []string{"", "4242424242424242", "tok_xyz", "tok_" + strings.Repeat("g", 32)} {
		if _, err := v.Detokenize(context.Background(), nil, tok); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%q: %v", tok, err)
		}
	}
	if _, err := New(nil, nil, []byte("short"), nil); err == nil {
		t.Error("short fingerprint key accepted")
	}
}
