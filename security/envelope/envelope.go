// Package envelope encrypts small secrets (card numbers, API keys) with
// envelope encryption: each value gets its own AES-256-GCM data key, and only
// that data key is encrypted by a key management service. The master key
// never leaves the KMS, and rotating it means re-wrapping data keys, not
// re-encrypting data.
//
// Implement [KMS] with your provider (AWS KMS, GCP KMS, Vault transit).
// [LocalKMS] is for tests and local development only.
package envelope

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"

	"github.com/ViseonDev/Deltapay/errs"
)

// Error codes returned by this package.
var (
	ErrMalformed     = errs.New("envelope.malformed", "malformed ciphertext")
	ErrDecryptFailed = errs.New("envelope.decrypt_failed", "decryption failed")
	ErrUnknownKey    = errs.New("envelope.unknown_key", "unknown key")
)

// KMS wraps and unwraps data keys under a named master key.
type KMS interface {
	// GenerateDataKey returns a new 32-byte key and that key encrypted under keyID.
	GenerateDataKey(ctx context.Context, keyID string) (plaintext, wrapped []byte, err error)
	// Decrypt unwraps a data key produced by GenerateDataKey.
	Decrypt(ctx context.Context, keyID string, wrapped []byte) ([]byte, error)
}

// Sealer encrypts with the current master key and decrypts with whichever
// key a ciphertext names, so old values stay readable after a rotation.
type Sealer struct {
	kms   KMS
	keyID string
}

// NewSealer returns a Sealer that encrypts under keyID.
func NewSealer(kms KMS, keyID string) *Sealer { return &Sealer{kms: kms, keyID: keyID} }

const magic = "dpe1"

// Seal encrypts plaintext. aad (associated data) is authenticated but not
// stored: pass the same value to Open, e.g. the record ID, so a ciphertext
// copied to another record fails to decrypt.
func (s *Sealer) Seal(ctx context.Context, plaintext, aad []byte) ([]byte, error) {
	key, wrapped, err := s.kms.GenerateDataKey(ctx, s.keyID)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(s.keyID) > 0xffff || len(wrapped) > 0xffff {
		return nil, ErrMalformed.With("key ID or wrapped key too long")
	}
	out := make([]byte, 0, len(magic)+4+len(s.keyID)+len(wrapped)+gcm.NonceSize()+len(plaintext)+gcm.Overhead())
	out = append(out, magic...)
	out = binary.BigEndian.AppendUint16(out, uint16(len(s.keyID)))
	out = append(out, s.keyID...)
	out = binary.BigEndian.AppendUint16(out, uint16(len(wrapped)))
	out = append(out, wrapped...)
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out = append(out, nonce...)
	// The header (key ID, wrapped key) is bound to the ciphertext through the AAD.
	return gcm.Seal(out, nonce, plaintext, append(append([]byte(nil), out...), aad...)), nil
}

// Open decrypts a value produced by Seal with the same aad.
func (s *Sealer) Open(ctx context.Context, sealed, aad []byte) ([]byte, error) {
	keyID, wrapped, rest, err := parseHeader(sealed)
	if err != nil {
		return nil, err
	}
	key, err := s.kms.Decrypt(ctx, keyID, wrapped)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(rest) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrMalformed.With("ciphertext too short")
	}
	header := sealed[:len(sealed)-len(rest)+gcm.NonceSize()]
	nonce, ct := rest[:gcm.NonceSize()], rest[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ct, append(append([]byte(nil), header...), aad...))
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return pt, nil
}

// KeyID returns the master key a sealed value was encrypted under, e.g. to
// find values to re-encrypt after a rotation.
func KeyID(sealed []byte) (string, error) {
	id, _, _, err := parseHeader(sealed)
	return id, err
}

func parseHeader(b []byte) (keyID string, wrapped, rest []byte, err error) {
	bad := ErrMalformed.With("not an envelope ciphertext")
	if len(b) < len(magic)+2 || string(b[:len(magic)]) != magic {
		return "", nil, nil, bad
	}
	b = b[len(magic):]
	read := func() ([]byte, bool) {
		if len(b) < 2 {
			return nil, false
		}
		n := int(binary.BigEndian.Uint16(b))
		if len(b) < 2+n {
			return nil, false
		}
		v := b[2 : 2+n]
		b = b[2+n:]
		return v, true
	}
	id, ok1 := read()
	w, ok2 := read()
	if !ok1 || !ok2 {
		return "", nil, nil, bad
	}
	return string(id), w, b, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("envelope: data key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
