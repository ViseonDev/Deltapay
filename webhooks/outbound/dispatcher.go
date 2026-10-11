package outbound

import (
	"context"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/id"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
)

// Dispatcher is an outbox.Publisher that turns each event into one delivery
// per active endpoint subscribed to its topic. Enqueueing is idempotent per
// (endpoint, event), so an outbox retry never sends twice.
type Dispatcher struct {
	Store Store
	DB    pg.TxBeginner
	Clock clock.Clock // default system clock
}

var _ outbox.Publisher = (*Dispatcher)(nil)

// Publish implements outbox.Publisher.
func (d *Dispatcher) Publish(ctx context.Context, e outbox.Event) error {
	c := d.Clock
	if c == nil {
		c = clock.System{}
	}
	return pg.WithTx(ctx, d.DB, func(tx pgx.Tx) error {
		endpoints, err := d.Store.ActiveEndpoints(ctx, tx)
		if err != nil {
			return err
		}
		now := c.Now()
		var ds []Delivery
		for _, ep := range endpoints {
			if !ep.Wants(e.Topic) {
				continue
			}
			ds = append(ds, Delivery{
				ID: id.New(now), EndpointID: ep.ID, EventID: e.ID,
				Topic: e.Topic, Payload: e.Payload, CreatedAt: now,
			})
		}
		if len(ds) == 0 {
			return nil
		}
		return d.Store.Enqueue(ctx, tx, ds)
	})
}
