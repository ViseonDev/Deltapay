// Package outbox implements the transactional outbox.
//
// Events are written with [Outbox.Enqueue] in the same transaction as the
// business change, so an event exists if and only if the change committed.
// A [Worker] then delivers them to a [Publisher]:
//
//   - at least once: consumers deduplicate on Event.ID
//   - in order per aggregate: events sharing AggregateType and AggregateID are
//     published one after the other, never in parallel or out of sequence
//   - many workers can run at once: claims use FOR UPDATE SKIP LOCKED
//   - failures retry with exponential backoff and jitter, then go dead
package outbox

import (
	"context"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/id"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// Error codes returned by this package.
var (
	ErrInvalidEvent = errs.New("outbox.invalid_event", "invalid outbox event")
)

// Event is a message to deliver after the enclosing transaction commits.
type Event struct {
	ID            string // UUID; set by Enqueue when empty
	Topic         string // routing key, e.g. "transfer.completed"
	AggregateType string // e.g. "account"; with AggregateID defines ordering
	AggregateID   string // empty: no ordering constraint
	Payload       []byte // usually JSON
	Headers       map[string]string
	CreatedAt     time.Time // set by Enqueue
	Attempts      int       // delivery attempts so far, including the current one
}

// Store persists events. See the postgres subpackage.
type Store interface {
	// Insert writes events in the caller's transaction.
	Insert(ctx context.Context, tx pg.DBTX, events []Event) error
	// Claim leases up to limit deliverable events until now+lease, oldest first,
	// at most one per aggregate.
	Claim(ctx context.Context, db pg.DBTX, now time.Time, lease time.Duration, limit int) ([]Event, error)
	// MarkDelivered records successful delivery.
	MarkDelivered(ctx context.Context, db pg.DBTX, ids []string, now time.Time) error
	// MarkFailed makes the event deliverable again at next.
	MarkFailed(ctx context.Context, db pg.DBTX, id string, next time.Time, lastErr string) error
	// MarkDead stops delivery of the event.
	MarkDead(ctx context.Context, db pg.DBTX, id string, now time.Time, lastErr string) error
	// Purge deletes up to limit delivered events older than before.
	Purge(ctx context.Context, db pg.DBTX, before time.Time, limit int) (int64, error)
}

// Publisher delivers one event. Returning an error schedules a retry.
type Publisher interface {
	Publish(ctx context.Context, e Event) error
}

// PublisherFunc adapts a function to Publisher.
type PublisherFunc func(ctx context.Context, e Event) error

// Publish calls f.
func (f PublisherFunc) Publish(ctx context.Context, e Event) error { return f(ctx, e) }

// Outbox writes events.
type Outbox struct {
	store Store
	clock clock.Clock
}

// New returns an Outbox. c may be nil for the system clock.
func New(store Store, c clock.Clock) *Outbox {
	if c == nil {
		c = clock.System{}
	}
	return &Outbox{store: store, clock: c}
}

// Enqueue validates events, fills ID and CreatedAt, and inserts them in tx.
// The slice is modified in place so callers can read the assigned IDs.
func (o *Outbox) Enqueue(ctx context.Context, tx pg.DBTX, events ...Event) error {
	if len(events) == 0 {
		return nil
	}
	now := o.clock.Now()
	for i := range events {
		e := &events[i]
		if e.Topic == "" {
			return ErrInvalidEvent.With("event topic is required")
		}
		if (e.AggregateType == "") != (e.AggregateID == "") {
			return ErrInvalidEvent.With("aggregate type and id must be set together")
		}
		if e.ID == "" {
			e.ID = id.New(now)
		} else if !id.Valid(e.ID) {
			return ErrInvalidEvent.With("event id must be a lowercase UUID")
		}
		e.CreatedAt = now
	}
	return o.store.Insert(ctx, tx, events)
}
