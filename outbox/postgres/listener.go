package postgres

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Listener holds one pool connection in LISTEN on Channel and signals C on
// every notification, so workers pick up new events without waiting for a poll.
// It implements outbox.Notifier.
type Listener struct {
	pool *pgxpool.Pool
	ch   chan struct{}
	log  *slog.Logger
}

// NewListener returns a Listener on pool. log may be nil.
func NewListener(pool *pgxpool.Pool, log *slog.Logger) *Listener {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Listener{pool: pool, ch: make(chan struct{}, 1), log: log}
}

// C is signaled after events are committed. Signals coalesce.
func (l *Listener) C() <-chan struct{} { return l.ch }

// Run listens until ctx is cancelled, reconnecting after errors. It returns nil on cancellation.
func (l *Listener) Run(ctx context.Context) error {
	for {
		err := l.listen(ctx)
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		l.log.WarnContext(ctx, "outbox: listener disconnected, retrying", "err", err)
		t := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

func (l *Listener) listen(ctx context.Context) error {
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	// we may have missed notifications while disconnected
	l.signal()
	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			// don't put a broken conn back in the pool
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
			return err
		}
		l.signal()
	}
}

func (l *Listener) signal() {
	select {
	case l.ch <- struct{}{}:
	default:
	}
}
