// Package postgres implements idempotency.Store on Postgres.
//
// The schema is in github.com/ViseonDev/GoPaymentFramework/migrations (gpf_idempotency_keys).
package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/idempotency"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
)

// Store is a Postgres idempotency.Store.
type Store struct{}

var _ idempotency.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// TryLock takes pg_try_advisory_xact_lock on a 64-bit hash of (scope, key).
func (Store) TryLock(ctx context.Context, tx pg.DBTX, scope, key string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, lockID(scope, key)).Scan(&ok)
	return ok, pg.MapError(err)
}

// Get returns the record unexpired at now, or nil.
func (Store) Get(ctx context.Context, tx pg.DBTX, scope, key string, now time.Time) (*idempotency.Record, error) {
	rec := idempotency.Record{Scope: scope, Key: key}
	var headers []byte
	err := tx.QueryRow(ctx, `
		SELECT fingerprint, status_code, headers, body, created_at, expires_at
		FROM gpf_idempotency_keys
		WHERE scope = $1 AND key = $2 AND expires_at > $3`, scope, key, now).
		Scan(&rec.Fingerprint, &rec.Response.StatusCode, &headers, &rec.Response.Body, &rec.CreatedAt, &rec.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, pg.MapError(err)
	}
	if err := json.Unmarshal(headers, &rec.Response.Header); err != nil {
		return nil, err
	}
	return &rec, nil
}

// Save inserts rec. An existing record is replaced only if it expired before rec.CreatedAt.
func (Store) Save(ctx context.Context, tx pg.DBTX, rec idempotency.Record) error {
	h := rec.Response.Header
	if h == nil {
		h = http.Header{}
	}
	headers, err := json.Marshal(h)
	if err != nil {
		return err
	}
	body := rec.Response.Body
	if body == nil {
		body = []byte{}
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO gpf_idempotency_keys
			(scope, key, fingerprint, status_code, headers, body, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (scope, key) DO UPDATE SET
			fingerprint = EXCLUDED.fingerprint,
			status_code = EXCLUDED.status_code,
			headers     = EXCLUDED.headers,
			body        = EXCLUDED.body,
			created_at  = EXCLUDED.created_at,
			expires_at  = EXCLUDED.expires_at
		WHERE gpf_idempotency_keys.expires_at <= EXCLUDED.created_at`,
		rec.Scope, rec.Key, rec.Fingerprint, rec.Response.StatusCode, headers, body, rec.CreatedAt, rec.ExpiresAt)
	if err != nil {
		return pg.MapError(err)
	}
	if tag.RowsAffected() == 0 {
		return idempotency.ErrInProgress.With("unexpired record already exists for this key")
	}
	return nil
}

// Purge deletes up to limit records expired at now.
func (Store) Purge(ctx context.Context, db pg.DBTX, now time.Time, limit int) (int64, error) {
	tag, err := db.Exec(ctx, `
		DELETE FROM gpf_idempotency_keys
		WHERE (scope, key) IN (
			SELECT scope, key FROM gpf_idempotency_keys
			WHERE expires_at <= $1
			ORDER BY expires_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED)`, now, limit)
	if err != nil {
		return 0, pg.MapError(err)
	}
	return tag.RowsAffected(), nil
}

// lockID is the first 8 bytes of SHA-256(scope, 0x00, key).
func lockID(scope, key string) int64 {
	h := sha256.New()
	h.Write([]byte(scope))
	h.Write([]byte{0})
	h.Write([]byte(key))
	return int64(binary.BigEndian.Uint64(h.Sum(nil)[:8]))
}
