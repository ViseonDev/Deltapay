package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// TxOptions configures WithTxOpts.
type TxOptions struct {
	pgx.TxOptions
	// MaxAttempts bounds retries of serialization failures and deadlocks. Default 3.
	MaxAttempts int
	// RetryDelay is the pause before the second attempt, doubled each time. Default 5ms.
	RetryDelay time.Duration
}

// WithTx runs fn in a read committed transaction, committing if fn returns nil.
// Serialization failures and deadlocks are retried; fn must be safe to rerun.
func WithTx(ctx context.Context, db TxBeginner, fn func(pgx.Tx) error) error {
	return WithTxOpts(ctx, db, TxOptions{}, fn)
}

// WithTxOpts is WithTx with explicit isolation level and retry settings.
func WithTxOpts(ctx context.Context, db TxBeginner, opts TxOptions, fn func(pgx.Tx) error) error {
	attempts := opts.MaxAttempts
	if attempts <= 0 {
		attempts = 3
	}
	delay := opts.RetryDelay
	if delay <= 0 {
		delay = 5 * time.Millisecond
	}
	var err error
	for i := range attempts {
		if i > 0 {
			if werr := sleep(ctx, delay); werr != nil {
				return errors.Join(err, werr)
			}
			delay *= 2
		}
		err = runTx(ctx, db, opts.TxOptions, fn)
		if err == nil || !IsRetryable(err) {
			return err
		}
	}
	return err
}

func runTx(ctx context.Context, db TxBeginner, opts pgx.TxOptions, fn func(pgx.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return MapError(err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return MapError(tx.Commit(ctx))
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
