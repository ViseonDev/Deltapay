package envelope

import (
	"context"
	"crypto/rand"
)

// LocalKMS keeps master keys in memory. For tests and local development
// only: in production the master key must live in a KMS or HSM.
type LocalKMS struct {
	keys map[string]*Sealer
}

// NewLocalKMS returns a LocalKMS with the given 32-byte master keys by ID.
func NewLocalKMS(keys map[string][]byte) (*LocalKMS, error) {
	k := &LocalKMS{keys: map[string]*Sealer{}}
	for id, master := range keys {
		if _, err := newGCM(master); err != nil {
			return nil, err
		}
		k.keys[id] = NewSealer(fixedKey(append([]byte(nil), master...)), id)
	}
	return k, nil
}

// GenerateDataKey implements KMS.
func (k *LocalKMS) GenerateDataKey(ctx context.Context, keyID string) ([]byte, []byte, error) {
	s, ok := k.keys[keyID]
	if !ok {
		return nil, nil, ErrUnknownKey.With("unknown key " + keyID)
	}
	dk := make([]byte, 32)
	if _, err := rand.Read(dk); err != nil {
		return nil, nil, err
	}
	wrapped, err := s.Seal(ctx, dk, []byte("dp-local-kms"))
	if err != nil {
		return nil, nil, err
	}
	return dk, wrapped, nil
}

// Decrypt implements KMS.
func (k *LocalKMS) Decrypt(ctx context.Context, keyID string, wrapped []byte) ([]byte, error) {
	s, ok := k.keys[keyID]
	if !ok {
		return nil, ErrUnknownKey.With("unknown key " + keyID)
	}
	return s.Open(ctx, wrapped, []byte("dp-local-kms"))
}

// fixedKey is a KMS that "wraps" by returning the master key itself and an
// empty wrapped key: the master key directly encrypts the data key.
type fixedKey []byte

func (f fixedKey) GenerateDataKey(context.Context, string) ([]byte, []byte, error) {
	return append([]byte(nil), f...), nil, nil
}

func (f fixedKey) Decrypt(context.Context, string, []byte) ([]byte, error) {
	return append([]byte(nil), f...), nil
}
