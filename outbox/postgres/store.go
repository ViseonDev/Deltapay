// Package postgres implements outbox.Store on Postgres, plus a LISTEN/NOTIFY
// listener that wakes workers as soon as events commit.
//
// The schema is in github.com/ViseonDev/GoPaymentFramework/migrations (gpf_outbox).
package postgres

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/outbox"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// Channel is the NOTIFY channel signaled on insert.
const Channel = "gpf_outbox"

// Store is a Postgres outbox.Store.
type Store struct{}

var _ outbox.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// Insert writes events and signals Channel; the notification fires on commit.
func (Store) Insert(ctx context.Context, tx pg.DBTX, events []outbox.Event) error {
	for _, e := range events {
		headers := []byte("{}")
		if e.Headers != nil {
			var err error
			if headers, err = json.Marshal(e.Headers); err != nil {
				return err
			}
		}
		payload := e.Payload
		if payload == nil {
			payload = []byte{}
		}
		key := e.ID
		if e.AggregateID != "" {
			key = e.AggregateType + "\x1f" + e.AggregateID
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gpf_outbox (id, topic, aggregate_type, aggregate_id, ordering_key,
				payload, headers, available_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)`,
			e.ID, e.Topic, e.AggregateType, e.AggregateID, key, payload, headers, e.CreatedAt); err != nil {
			return pg.MapError(err)
		}
	}
	_, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, Channel)
	return pg.MapError(err)
}

// Claim leases deliverable events: pending and due, or in flight with an expired
// lease (a worker died). An event is skipped while an earlier event with the same
// ordering key is undelivered. Locked rows are skipped, so workers never block.
func (Store) Claim(ctx context.Context, db pg.DBTX, now time.Time, lease time.Duration, limit int) ([]outbox.Event, error) {
	rows, err := db.Query(ctx, `
		WITH claimable AS (
			SELECT o.id
			FROM gpf_outbox o
			WHERE ((o.status = 'pending' AND o.available_at <= $1)
			    OR (o.status = 'in_flight' AND o.locked_until <= $1))
			  AND NOT EXISTS (
				SELECT 1 FROM gpf_outbox p
				WHERE p.ordering_key = o.ordering_key
				  AND p.seq < o.seq
				  AND p.status IN ('pending', 'in_flight'))
			ORDER BY o.seq
			LIMIT $3
			FOR UPDATE SKIP LOCKED)
		UPDATE gpf_outbox o
		SET status = 'in_flight', locked_until = $2, attempts = o.attempts + 1
		FROM claimable c
		WHERE o.id = c.id
		RETURNING o.id::text, o.seq, o.topic, o.aggregate_type, o.aggregate_id,
			o.payload, o.headers, o.created_at, o.attempts`,
		now, now.Add(lease), limit)
	if err != nil {
		return nil, pg.MapError(err)
	}
	type claimed struct {
		outbox.Event
		seq int64
	}
	var out []claimed
	for rows.Next() {
		var c claimed
		var headers []byte
		if err := rows.Scan(&c.ID, &c.seq, &c.Topic, &c.AggregateType, &c.AggregateID,
			&c.Payload, &headers, &c.CreatedAt, &c.Attempts); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal(headers, &c.Headers); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, pg.MapError(err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	events := make([]outbox.Event, len(out))
	for i, c := range out {
		events[i] = c.Event
	}
	return events, nil
}

// MarkDelivered records successful delivery.
func (Store) MarkDelivered(ctx context.Context, db pg.DBTX, ids []string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := db.Exec(ctx, `
		UPDATE gpf_outbox SET status = 'delivered', delivered_at = $2, locked_until = NULL, last_error = NULL
		WHERE id = ANY($1::uuid[]) AND status = 'in_flight'`, ids, now)
	return pg.MapError(err)
}

// MarkFailed makes the event deliverable again at next.
func (Store) MarkFailed(ctx context.Context, db pg.DBTX, id string, next time.Time, lastErr string) error {
	_, err := db.Exec(ctx, `
		UPDATE gpf_outbox SET status = 'pending', available_at = $2, locked_until = NULL, last_error = $3
		WHERE id = $1 AND status = 'in_flight'`, id, next, truncate(lastErr))
	return pg.MapError(err)
}

// MarkDead stops delivery of the event.
func (Store) MarkDead(ctx context.Context, db pg.DBTX, id string, now time.Time, lastErr string) error {
	_, err := db.Exec(ctx, `
		UPDATE gpf_outbox SET status = 'dead', dead_at = $2, locked_until = NULL, last_error = $3
		WHERE id = $1 AND status = 'in_flight'`, id, now, truncate(lastErr))
	return pg.MapError(err)
}

// Purge deletes up to limit delivered events older than before.
func (Store) Purge(ctx context.Context, db pg.DBTX, before time.Time, limit int) (int64, error) {
	tag, err := db.Exec(ctx, `
		DELETE FROM gpf_outbox WHERE id IN (
			SELECT id FROM gpf_outbox
			WHERE status = 'delivered' AND delivered_at < $1
			ORDER BY delivered_at
			LIMIT $2)`, before, limit)
	if err != nil {
		return 0, pg.MapError(err)
	}
	return tag.RowsAffected(), nil
}

// truncate keeps stored error messages bounded.
func truncate(s string) string {
	const maxLen = 2000
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}
