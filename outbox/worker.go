package outbox

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ViseonDev/Deltapay/internal/backoff"
	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/observe"
	"github.com/ViseonDev/Deltapay/pg"
)

// Notifier wakes a worker when new events may be available.
type Notifier interface {
	C() <-chan struct{}
}

// WorkerConfig configures a Worker. Zero fields take the defaults shown.
type WorkerConfig struct {
	BatchSize    int           // events claimed per round, default 100
	PollInterval time.Duration // wake-up when idle without notification, default 1s
	Lease        time.Duration // time a claim is held before another worker may take it, default 30s
	MaxAttempts  int           // attempts before an event goes dead, default 10
	Backoff      backoff.Policy
	Clock        clock.Clock
	Logger       *slog.Logger
	Notifier     Notifier // optional, e.g. postgres.Listener
	// Metrics receives outbox_publish_total{topic,outcome} with outcome
	// delivered, retry or dead. Default observe.Nop.
	Metrics observe.Metrics
}

// Worker claims events and publishes them.
type Worker struct {
	store Store
	db    pg.DBTX
	pub   Publisher
	cfg   WorkerConfig
}

// NewWorker returns a Worker that claims from db (usually a *pgxpool.Pool).
func NewWorker(store Store, db pg.DBTX, pub Publisher, cfg WorkerConfig) *Worker {
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 30 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 10
	}
	if cfg.Backoff.Base <= 0 {
		cfg.Backoff.Base = time.Second
	}
	if cfg.Backoff.Max <= 0 {
		cfg.Backoff.Max = 15 * time.Minute
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.System{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Metrics == nil {
		cfg.Metrics = observe.Nop{}
	}
	return &Worker{store: store, db: db, pub: pub, cfg: cfg}
}

// Run processes events until ctx is cancelled, then returns nil.
func (w *Worker) Run(ctx context.Context) error {
	var notify <-chan struct{}
	if w.cfg.Notifier != nil {
		notify = w.cfg.Notifier.C()
	}
	timer := time.NewTimer(w.cfg.PollInterval)
	defer timer.Stop()
	for {
		n, err := w.ProcessBatch(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			w.cfg.Logger.ErrorContext(ctx, "outbox: batch failed", "err", err)
		}
		if err == nil && n == w.cfg.BatchSize {
			continue // more work is likely waiting
		}
		timer.Reset(w.cfg.PollInterval)
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		case <-notify:
			timer.Stop() // Go 1.23+ timers: no stale value to drain
		}
	}
}

// ProcessBatch claims one batch, publishes it and records the outcomes.
// It returns how many events were claimed.
func (w *Worker) ProcessBatch(ctx context.Context) (int, error) {
	events, err := w.store.Claim(ctx, w.db, w.cfg.Clock.Now(), w.cfg.Lease, w.cfg.BatchSize)
	if err != nil {
		return 0, err
	}
	var delivered []string
	var errs []error
	for _, e := range events {
		if ctx.Err() != nil {
			break // unpublished events keep their lease and are reclaimed later
		}
		perr := w.pub.Publish(ctx, e)
		if perr == nil {
			delivered = append(delivered, e.ID)
			w.cfg.Metrics.Add("outbox_publish_total", 1, observe.L("topic", e.Topic), observe.L("outcome", "delivered"))
			continue
		}
		if err := w.fail(ctx, e, perr); err != nil {
			errs = append(errs, err)
		}
	}
	if err := w.store.MarkDelivered(ctx, w.db, delivered, w.cfg.Clock.Now()); err != nil {
		errs = append(errs, err)
	}
	return len(events), errors.Join(errs...)
}

func (w *Worker) fail(ctx context.Context, e Event, perr error) error {
	log := w.cfg.Logger.With("event_id", e.ID, "topic", e.Topic, "attempt", e.Attempts)
	now := w.cfg.Clock.Now()
	if e.Attempts >= w.cfg.MaxAttempts {
		w.cfg.Metrics.Add("outbox_publish_total", 1, observe.L("topic", e.Topic), observe.L("outcome", "dead"))
		log.ErrorContext(ctx, "outbox: event dead", "err", perr)
		return w.store.MarkDead(ctx, w.db, e.ID, now, perr.Error())
	}
	next := now.Add(w.cfg.Backoff.Delay(e.Attempts))
	w.cfg.Metrics.Add("outbox_publish_total", 1, observe.L("topic", e.Topic), observe.L("outcome", "retry"))
	log.WarnContext(ctx, "outbox: publish failed, will retry", "err", perr, "next", next)
	return w.store.MarkFailed(ctx, w.db, e.ID, next, perr.Error())
}
