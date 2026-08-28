// Package idempotency makes write APIs safe to retry.
//
// A client sends an Idempotency-Key with a write. The first request runs and
// its response is stored in the same database transaction as the business
// writes. A retry with the same key and payload gets the stored response
// replayed, without running the handler again:
//
//   - same key, same payload, finished: replay
//   - same key, same payload, still running: idempotency.in_progress (409)
//   - same key, different payload: idempotency.payload_mismatch (422)
//   - 5xx responses are not stored, so the client can retry
//
// Keys are scoped (per client or merchant) and expire after a TTL, 24 hours
// by default.
package idempotency

import (
	"context"
	"crypto/sha256"
	"net/http"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// MaxKeyLen is the longest accepted idempotency key, in bytes.
const MaxKeyLen = 255

// Error codes returned by this package.
var (
	ErrInProgress      = errs.New("idempotency.in_progress", "a request with this idempotency key is in progress")
	ErrPayloadMismatch = errs.New("idempotency.payload_mismatch", "idempotency key reused with a different request")
	ErrMissingKey      = errs.New("idempotency.missing_key", "Idempotency-Key header is required")
	ErrInvalidKey      = errs.New("idempotency.invalid_key", "invalid idempotency key")
	ErrBodyTooLarge    = errs.New("idempotency.body_too_large", "request body too large")
)

// Request identifies one idempotent operation.
type Request struct {
	Scope       string // client or merchant ID; keys never collide across scopes
	Key         string // client-provided key, 1..MaxKeyLen bytes
	Fingerprint []byte // see Fingerprint
}

// Response is what gets stored and replayed.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Record is a stored response for (Scope, Key).
type Record struct {
	Scope       string
	Key         string
	Fingerprint []byte
	Response    Response
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// Store persists records. Methods taking a DBTX run inside the caller's transaction.
type Store interface {
	// TryLock takes a transaction-scoped lock on (scope, key); false if another transaction holds it.
	TryLock(ctx context.Context, tx pg.DBTX, scope, key string) (bool, error)
	// Get returns the record unexpired at now, or nil.
	Get(ctx context.Context, tx pg.DBTX, scope, key string, now time.Time) (*Record, error)
	// Save inserts rec, replacing an expired record with the same key.
	Save(ctx context.Context, tx pg.DBTX, rec Record) error
	// Purge deletes up to limit records expired at now and returns how many.
	Purge(ctx context.Context, db pg.DBTX, now time.Time, limit int) (int64, error)
}

// Fingerprint identifies a request payload: SHA-256(method, path, SHA-256(body)).
func Fingerprint(method, path string, body []byte) []byte {
	bodySum := sha256.Sum256(body)
	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte{0})
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(bodySum[:])
	return h.Sum(nil)
}

// ValidateKey checks that key is 1..MaxKeyLen bytes of printable ASCII.
func ValidateKey(key string) error {
	if key == "" {
		return ErrMissingKey
	}
	if len(key) > MaxKeyLen {
		return ErrInvalidKey.With("idempotency key longer than 255 bytes")
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] > 0x7e {
			return ErrInvalidKey.With("idempotency key must be printable ASCII")
		}
	}
	return nil
}
