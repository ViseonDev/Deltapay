// Package postgres implements audit.Store on Postgres (dp_audit_log).
package postgres

import (
	"context"
	"errors"

	"github.com/ViseonDev/Deltapay/audit"
	"github.com/ViseonDev/Deltapay/pg"
	"github.com/jackc/pgx/v5"
)

// lockKey is the advisory lock that serializes appends ("dp_audit" in ASCII).
const lockKey int64 = 0x64705f6175646974

// Store is a Postgres audit.Store.
type Store struct{}

var _ audit.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// Head implements audit.Store. The transaction-scoped advisory lock is held
// until tx ends, so two appends never read the same head.
func (Store) Head(ctx context.Context, tx pg.DBTX) (int64, []byte, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockKey); err != nil {
		return 0, nil, pg.MapError(err)
	}
	var seq int64
	var hash []byte
	err := tx.QueryRow(ctx, `SELECT seq, hash FROM dp_audit_log ORDER BY seq DESC LIMIT 1`).Scan(&seq, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, audit.Genesis, nil
	}
	return seq, hash, pg.MapError(err)
}

// Insert implements audit.Store.
func (Store) Insert(ctx context.Context, tx pg.DBTX, r audit.Record) error {
	data := r.Data
	if data == nil {
		data = []byte{}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO dp_audit_log (seq, id, at, actor, action, subject, data, prev_hash, hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		r.Seq, r.ID, r.At, r.Actor, r.Action, r.Subject, data, r.PrevHash, r.Hash)
	return pg.MapError(err)
}

// Range implements audit.Store.
func (Store) Range(ctx context.Context, db pg.DBTX, after int64, limit int) ([]audit.Record, error) {
	rows, err := db.Query(ctx, `
		SELECT seq, id::text, at, actor, action, subject, data, prev_hash, hash
		FROM dp_audit_log WHERE seq > $1 ORDER BY seq LIMIT $2`, after, limit)
	if err != nil {
		return nil, pg.MapError(err)
	}
	defer rows.Close()
	var out []audit.Record
	for rows.Next() {
		var r audit.Record
		if err := rows.Scan(&r.Seq, &r.ID, &r.At, &r.Actor, &r.Action, &r.Subject, &r.Data, &r.PrevHash, &r.Hash); err != nil {
			return nil, err
		}
		r.At = r.At.UTC()
		out = append(out, r)
	}
	return out, pg.MapError(rows.Err())
}
