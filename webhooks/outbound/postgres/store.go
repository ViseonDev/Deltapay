// Package postgres implements outbound.Store on Postgres
// (gpf_webhook_endpoints, gpf_webhook_deliveries).
package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/ViseonDev/GoPaymentFramework/webhooks/outbound"
	"github.com/jackc/pgx/v5"
)

// Store is a Postgres outbound.Store.
type Store struct{}

var _ outbound.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// CreateEndpoint inserts e.
func (Store) CreateEndpoint(ctx context.Context, db pg.DBTX, e outbound.Endpoint) error {
	_, err := db.Exec(ctx, `
		INSERT INTO gpf_webhook_endpoints (id, owner_id, url, secret, topics, active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
		e.ID, e.OwnerID, e.URL, e.Secret, e.Topics, e.Active, e.CreatedAt)
	return pg.MapError(err)
}

const endpointColumns = `id::text, owner_id, url, secret, topics, active, created_at`

func scanEndpoint(row pgx.Row) (outbound.Endpoint, error) {
	var e outbound.Endpoint
	err := row.Scan(&e.ID, &e.OwnerID, &e.URL, &e.Secret, &e.Topics, &e.Active, &e.CreatedAt)
	return e, err
}

// Endpoint returns an endpoint.
func (Store) Endpoint(ctx context.Context, db pg.DBTX, id string) (outbound.Endpoint, error) {
	e, err := scanEndpoint(db.QueryRow(ctx, `SELECT `+endpointColumns+` FROM gpf_webhook_endpoints WHERE id::text = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return e, outbound.ErrEndpointNotFound.With("endpoint " + id + " not found")
	}
	return e, pg.MapError(err)
}

// ActiveEndpoints returns every active endpoint.
func (Store) ActiveEndpoints(ctx context.Context, db pg.DBTX) ([]outbound.Endpoint, error) {
	rows, err := db.Query(ctx, `SELECT `+endpointColumns+` FROM gpf_webhook_endpoints WHERE active ORDER BY created_at`)
	if err != nil {
		return nil, pg.MapError(err)
	}
	defer rows.Close()
	var out []outbound.Endpoint
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, pg.MapError(rows.Err())
}

// SetActive enables or disables an endpoint.
func (Store) SetActive(ctx context.Context, db pg.DBTX, id string, active bool, now time.Time) error {
	tag, err := db.Exec(ctx, `UPDATE gpf_webhook_endpoints SET active = $2, updated_at = $3 WHERE id::text = $1`, id, active, now)
	if err != nil {
		return pg.MapError(err)
	}
	if tag.RowsAffected() == 0 {
		return outbound.ErrEndpointNotFound.With("endpoint " + id + " not found")
	}
	return nil
}

// Enqueue inserts deliveries; an (endpoint, event) pair already present is skipped,
// so an outbox redelivery does not send twice.
func (Store) Enqueue(ctx context.Context, tx pg.DBTX, ds []outbound.Delivery) error {
	for _, d := range ds {
		if _, err := tx.Exec(ctx, `
			INSERT INTO gpf_webhook_deliveries (id, endpoint_id, event_id, topic, payload, available_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $6)
			ON CONFLICT (endpoint_id, event_id) DO NOTHING`,
			d.ID, d.EndpointID, d.EventID, d.Topic, d.Payload, d.CreatedAt); err != nil {
			return pg.MapError(err)
		}
	}
	return nil
}

// Claim leases due deliveries of active endpoints.
func (Store) Claim(ctx context.Context, db pg.DBTX, now time.Time, lease time.Duration, limit int) ([]outbound.Delivery, error) {
	rows, err := db.Query(ctx, `
		WITH due AS (
			SELECT d.id FROM gpf_webhook_deliveries d
			JOIN gpf_webhook_endpoints e ON e.id = d.endpoint_id AND e.active
			WHERE (d.status = 'pending' AND d.available_at <= $1)
			   OR (d.status = 'in_flight' AND d.locked_until <= $1)
			ORDER BY d.available_at
			LIMIT $3
			FOR UPDATE OF d SKIP LOCKED)
		UPDATE gpf_webhook_deliveries d
		SET status = 'in_flight', locked_until = $2, attempts = d.attempts + 1
		FROM due, gpf_webhook_endpoints e
		WHERE d.id = due.id AND e.id = d.endpoint_id
		RETURNING d.id::text, d.endpoint_id::text, d.event_id::text, d.topic, d.payload, d.attempts, d.created_at, e.url, e.secret`,
		now, now.Add(lease), limit)
	if err != nil {
		return nil, pg.MapError(err)
	}
	defer rows.Close()
	var out []outbound.Delivery
	for rows.Next() {
		var d outbound.Delivery
		if err := rows.Scan(&d.ID, &d.EndpointID, &d.EventID, &d.Topic, &d.Payload, &d.Attempts, &d.CreatedAt, &d.URL, &d.Secret); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, pg.MapError(rows.Err())
}

// MarkDelivered records a 2xx response.
func (Store) MarkDelivered(ctx context.Context, db pg.DBTX, id string, now time.Time, status int) error {
	_, err := db.Exec(ctx, `
		UPDATE gpf_webhook_deliveries SET status = 'delivered', finished_at = $2, last_status = $3,
			locked_until = NULL, last_error = NULL
		WHERE id = $1 AND status = 'in_flight'`, id, now, status)
	return pg.MapError(err)
}

// MarkFailed schedules a retry at next.
func (Store) MarkFailed(ctx context.Context, db pg.DBTX, id string, next time.Time, status int, lastErr string) error {
	_, err := db.Exec(ctx, `
		UPDATE gpf_webhook_deliveries SET status = 'pending', available_at = $2, last_status = NULLIF($3, 0),
			last_error = left($4, 1000), locked_until = NULL
		WHERE id = $1 AND status = 'in_flight'`, id, next, status, lastErr)
	return pg.MapError(err)
}

// MarkDead stops retrying.
func (Store) MarkDead(ctx context.Context, db pg.DBTX, id string, now time.Time, status int, lastErr string) error {
	_, err := db.Exec(ctx, `
		UPDATE gpf_webhook_deliveries SET status = 'dead', finished_at = $2, last_status = NULLIF($3, 0),
			last_error = left($4, 1000), locked_until = NULL
		WHERE id = $1 AND status = 'in_flight'`, id, now, status, lastErr)
	return pg.MapError(err)
}
