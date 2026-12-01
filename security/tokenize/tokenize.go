// Package tokenize is a card vault: it swaps a card number for a token that
// the rest of the system can store, log and pass around freely, and keeps the
// number encrypted (package envelope) for the few places that need it back.
//
// The same card always gets the same token, found through an HMAC
// fingerprint, so customers can be recognized without decrypting anything.
// Keep the vault in its own database or schema with tight access: it is the
// part of the system in PCI DSS scope.
package tokenize

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/ViseonDev/Deltapay/errs"
	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/pg"
	"github.com/ViseonDev/Deltapay/security/envelope"
	"github.com/ViseonDev/Deltapay/security/pan"
)

// Error codes returned by this package.
var (
	ErrNotFound     = errs.New("tokenize.not_found", "token not found")
	ErrInvalidToken = errs.New("tokenize.invalid_token", "malformed token")
)

// Prefix starts every token, so tokens are easy to tell from card numbers.
const Prefix = "tok_"

// Card is the non-sensitive view of a vaulted card.
type Card struct {
	Token string
	BIN   string
	Last4 string
	Brand pan.Brand
}

// Record is what the store keeps.
type Record struct {
	Card
	Fingerprint []byte // HMAC-SHA256(fingerprint key, PAN)
	Sealed      []byte // envelope ciphertext of the PAN, bound to the token
	CreatedAt   time.Time
}

// Store persists vault records. See the postgres subpackage.
type Store interface {
	// Insert stores r unless its fingerprint exists; it returns the stored record either way.
	Insert(ctx context.Context, db pg.DBTX, r Record) (Record, error)
	ByToken(ctx context.Context, db pg.DBTX, token string) (Record, error)
	Delete(ctx context.Context, db pg.DBTX, token string) error
}

// Vault tokenizes and detokenizes card numbers.
type Vault struct {
	store  Store
	sealer *envelope.Sealer
	fpKey  []byte
	clock  clock.Clock
}

// New returns a Vault. fingerprintKey is a secret of at least 32 bytes kept
// apart from the data (an attacker with the table and the key could test
// guesses); it must never change, or every card gets a new token.
func New(store Store, sealer *envelope.Sealer, fingerprintKey []byte, c clock.Clock) (*Vault, error) {
	if len(fingerprintKey) < 32 {
		return nil, errs.New("tokenize.invalid_config", "fingerprint key must be at least 32 bytes")
	}
	if c == nil {
		c = clock.System{}
	}
	return &Vault{store: store, sealer: sealer, fpKey: append([]byte(nil), fingerprintKey...), clock: c}, nil
}

// Tokenize vaults p and returns its token; a card already vaulted keeps its token.
func (v *Vault) Tokenize(ctx context.Context, db pg.DBTX, p pan.PAN) (Card, error) {
	if p.IsZero() {
		return Card{}, pan.ErrInvalid.With("empty card number")
	}
	token, err := newToken()
	if err != nil {
		return Card{}, err
	}
	sealed, err := v.sealer.Seal(ctx, []byte(p.Digits()), []byte(token))
	if err != nil {
		return Card{}, err
	}
	r, err := v.store.Insert(ctx, db, Record{
		Card:        Card{Token: token, BIN: p.BIN(), Last4: p.Last4(), Brand: p.BrandOf()},
		Fingerprint: v.fingerprint(p),
		Sealed:      sealed,
		CreatedAt:   v.clock.Now(),
	})
	return r.Card, err
}

// Card returns the non-sensitive details of a token.
func (v *Vault) Card(ctx context.Context, db pg.DBTX, token string) (Card, error) {
	if err := checkToken(token); err != nil {
		return Card{}, err
	}
	r, err := v.store.ByToken(ctx, db, token)
	return r.Card, err
}

// Detokenize returns the card number for token. Call it only where the
// number must leave the vault, typically to send it to a provider.
func (v *Vault) Detokenize(ctx context.Context, db pg.DBTX, token string) (pan.PAN, error) {
	if err := checkToken(token); err != nil {
		return pan.PAN{}, err
	}
	r, err := v.store.ByToken(ctx, db, token)
	if err != nil {
		return pan.PAN{}, err
	}
	digits, err := v.sealer.Open(ctx, r.Sealed, []byte(token))
	if err != nil {
		return pan.PAN{}, err
	}
	defer clear(digits)
	return pan.Parse(string(digits))
}

// Delete removes a card, for example at the end of its retention period.
func (v *Vault) Delete(ctx context.Context, db pg.DBTX, token string) error {
	if err := checkToken(token); err != nil {
		return err
	}
	return v.store.Delete(ctx, db, token)
}

func (v *Vault) fingerprint(p pan.PAN) []byte {
	m := hmac.New(sha256.New, v.fpKey)
	m.Write([]byte(p.Digits()))
	return m.Sum(nil)
}

func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return Prefix + hex.EncodeToString(b), nil
}

func checkToken(t string) error {
	if !strings.HasPrefix(t, Prefix) || len(t) != len(Prefix)+32 {
		return ErrInvalidToken
	}
	if _, err := hex.DecodeString(t[len(Prefix):]); err != nil {
		return ErrInvalidToken
	}
	return nil
}
