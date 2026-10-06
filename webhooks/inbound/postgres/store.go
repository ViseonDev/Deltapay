// Package postgres implements inbound.Store on Postgres (gpf_webhook_inbound).
package postgres

import (
	"context"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/inbound"
)

// Store is a Postgres inbound.Store.
type Store struct{}

var _ inbound.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// Record inserts the event key. A concurrent duplicate waits for the first
// transaction, then sees the row and reports false.
func (Store) Record(ctx context.Context, tx pg.DBTX, source string, e inbound.Event, now time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO gpf_webhook_inbound (source, event_id, event_type, received_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (source, event_id) DO NOTHING`, source, e.ID, e.Type, now)
	if err != nil {
		return false, pg.MapError(err)
	}
	return tag.RowsAffected() == 1, nil
}

// Purge deletes up to limit records received before before.
func (Store) Purge(ctx context.Context, db pg.DBTX, before time.Time, limit int) (int64, error) {
	tag, err := db.Exec(ctx, `
		DELETE FROM gpf_webhook_inbound WHERE (source, event_id) IN (
			SELECT source, event_id FROM gpf_webhook_inbound WHERE received_at < $1 LIMIT $2)`, before, limit)
	if err != nil {
		return 0, pg.MapError(err)
	}
	return tag.RowsAffected(), nil
}
