package postgres

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/ViseonDev/Deltapay/internal/pgtest"
	"github.com/ViseonDev/Deltapay/migrations"
	"github.com/ViseonDev/Deltapay/security/envelope"
	"github.com/ViseonDev/Deltapay/security/pan"
	"github.com/ViseonDev/Deltapay/security/tokenize"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

func vault(t *testing.T) *tokenize.Vault {
	t.Helper()
	kms, _ := envelope.NewLocalKMS(map[string][]byte{"k1": bytes.Repeat([]byte{7}, 32)})
	v, err := tokenize.New(New(), envelope.NewSealer(kms, "k1"), bytes.Repeat([]byte{9}, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVaultOnPostgres(t *testing.T) {
	ctx, db, v := context.Background(), pgtest.New(t), vault(t)
	p, _ := pan.Parse("378282246310005")
	card, err := v.Tokenize(ctx, db, p)
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	_ = db.QueryRow(ctx, `SELECT sealed FROM dp_card_vault`).Scan(&stored)
	if bytes.Contains(stored, []byte(p.Digits())) {
		t.Fatal("PAN in clear")
	}
	if c, err := v.Card(ctx, db, card.Token); err != nil || c.Brand != pan.Amex || c.BIN != "378282" {
		t.Fatalf("%+v, %v", c, err)
	}
	got, err := v.Detokenize(ctx, db, card.Token)
	if err != nil || got.Digits() != p.Digits() {
		t.Fatal(err)
	}
	if err := v.Delete(ctx, db, card.Token); err != nil {
		t.Fatal(err)
	}
	if err := v.Delete(ctx, db, card.Token); !errors.Is(err, tokenize.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestConcurrentTokenizeAgrees(t *testing.T) {
	ctx, db, v := context.Background(), pgtest.New(t), vault(t)
	p, _ := pan.Parse("4000056655665556")
	tokens := make([]string, 16)
	var wg sync.WaitGroup
	for i := range tokens {
		wg.Go(func() {
			c, err := v.Tokenize(ctx, db, p)
			if err != nil {
				t.Error(err)
			}
			tokens[i] = c.Token
		})
	}
	wg.Wait()
	for _, tok := range tokens {
		if tok != tokens[0] {
			t.Fatalf("tokens differ: %v", tokens)
		}
	}
}
