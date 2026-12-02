// Package postgres implements tokenize.Store on Postgres (dp_card_vault).
package postgres

import (
	"context"
	"errors"

	"github.com/ViseonDev/Deltapay/pg"
	"github.com/ViseonDev/Deltapay/security/pan"
	"github.com/ViseonDev/Deltapay/security/tokenize"
	"github.com/jackc/pgx/v5"
)

// Store is a Postgres tokenize.Store.
type Store struct{}

var _ tokenize.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// Insert implements tokenize.Store. Concurrent inserts of the same card
// agree on one token through the unique fingerprint.
func (Store) Insert(ctx context.Context, db pg.DBTX, r tokenize.Record) (tokenize.Record, error) {
	if _, err := db.Exec(ctx, `
		INSERT INTO dp_card_vault (token, fingerprint, sealed, bin, last4, brand, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (fingerprint) DO NOTHING`,
		r.Token, r.Fingerprint, r.Sealed, r.BIN, r.Last4, string(r.Brand), r.CreatedAt); err != nil {
		return tokenize.Record{}, pg.MapError(err)
	}
	return scan(db.QueryRow(ctx, `SELECT `+columns+` FROM dp_card_vault WHERE fingerprint = $1`, r.Fingerprint))
}

const columns = `token, fingerprint, sealed, bin, last4, brand, created_at`

func scan(row pgx.Row) (tokenize.Record, error) {
	var r tokenize.Record
	var brand string
	err := row.Scan(&r.Token, &r.Fingerprint, &r.Sealed, &r.BIN, &r.Last4, &brand, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, tokenize.ErrNotFound
	}
	r.Brand = pan.Brand(brand)
	return r, pg.MapError(err)
}

// ByToken implements tokenize.Store.
func (Store) ByToken(ctx context.Context, db pg.DBTX, token string) (tokenize.Record, error) {
	return scan(db.QueryRow(ctx, `SELECT `+columns+` FROM dp_card_vault WHERE token = $1`, token))
}

// Delete implements tokenize.Store.
func (Store) Delete(ctx context.Context, db pg.DBTX, token string) error {
	tag, err := db.Exec(ctx, `DELETE FROM dp_card_vault WHERE token = $1`, token)
	if err != nil {
		return pg.MapError(err)
	}
	if tag.RowsAffected() == 0 {
		return tokenize.ErrNotFound
	}
	return nil
}
