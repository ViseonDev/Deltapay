package recon

import (
	"context"
	"time"

	"github.com/ViseonDev/Deltapay/errs"
	"github.com/ViseonDev/Deltapay/pg"
)

// ErrRunNotFound is returned for an unknown run ID.
var ErrRunNotFound = errs.New("recon.run_not_found", "reconciliation run not found")

// Run is a stored reconciliation.
type Run struct {
	ID          string
	Source      string // e.g. "stripe-balance", "bank-camt053"
	PeriodStart time.Time
	PeriodEnd   time.Time
	CreatedAt   time.Time
	Counts      map[Status]int // filled by the store from the items
}

// StoredItem is an Item read back from a store, with its position in the run.
type StoredItem struct {
	Seq int
	Item
}

// Store keeps runs and their items. Both are append-only: a new report means
// a new run. See the postgres subpackage.
type Store interface {
	// SaveRun writes run and every item of res in tx.
	SaveRun(ctx context.Context, tx pg.DBTX, run Run, res Result) error
	Run(ctx context.Context, db pg.DBTX, id string) (Run, error)
	// Items returns up to limit items with Seq > after; status "" means all.
	Items(ctx context.Context, db pg.DBTX, runID string, status Status, after, limit int) ([]StoredItem, error)
}
