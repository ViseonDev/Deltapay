// Package audit is a tamper-evident, append-only log of who did what.
//
// Each record stores a SHA-256 over its content and the previous record's
// hash, so editing, deleting or reordering records breaks the chain and
// [Verify] tells you where. The table also rejects UPDATE and DELETE.
//
// Records are written with [Log.Append] in the caller's transaction, next to
// the change they describe. Never put card numbers, secrets or full request
// bodies in Data.
package audit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/ViseonDev/Deltapay/errs"
	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/internal/id"
	"github.com/ViseonDev/Deltapay/pg"
)

// Error codes returned by this package.
var (
	ErrInvalidEntry = errs.New("audit.invalid_entry", "invalid audit entry")
	ErrChainBroken  = errs.New("audit.chain_broken", "audit chain does not verify")
)

// Entry is what the caller records.
type Entry struct {
	Actor   string // who: "user:42", "service:payouts"
	Action  string // what: "ledger.reverse", "endpoint.disable"
	Subject string // on what: "transaction:0192..."
	Data    []byte // optional details, usually JSON; stored and hashed byte for byte
}

// Record is a stored entry.
type Record struct {
	Seq int64 // 1, 2, 3...
	ID  string
	At  time.Time
	Entry
	PrevHash []byte // Hash of record Seq-1; 32 zero bytes for the first
	Hash     []byte
}

// Genesis is the PrevHash of the first record.
var Genesis = make([]byte, sha256.Size)

// Store persists records. See the postgres subpackage.
type Store interface {
	// Head locks the log for this transaction and returns the last record's
	// Seq and Hash (0 and Genesis when empty). Appends are serialized by it.
	Head(ctx context.Context, tx pg.DBTX) (int64, []byte, error)
	Insert(ctx context.Context, tx pg.DBTX, r Record) error
	// Range returns up to limit records with Seq > after, in order.
	Range(ctx context.Context, db pg.DBTX, after int64, limit int) ([]Record, error)
}

// Log appends and verifies records.
type Log struct {
	store Store
	clock clock.Clock
}

// New returns a Log. c may be nil for the system clock.
func New(store Store, c clock.Clock) *Log {
	if c == nil {
		c = clock.System{}
	}
	return &Log{store: store, clock: c}
}

// Append records e in tx. Appends from concurrent transactions are
// serialized until tx ends, so keep audited transactions short.
func (l *Log) Append(ctx context.Context, tx pg.DBTX, e Entry) (Record, error) {
	if e.Actor == "" || e.Action == "" {
		return Record{}, ErrInvalidEntry.With("actor and action are required")
	}
	seq, prev, err := l.store.Head(ctx, tx)
	if err != nil {
		return Record{}, err
	}
	now := l.clock.Now().Truncate(time.Microsecond) // Postgres precision
	r := Record{Seq: seq + 1, ID: id.New(now), At: now, Entry: e, PrevHash: prev}
	r.Hash = HashOf(r)
	if err := l.store.Insert(ctx, tx, r); err != nil {
		return Record{}, err
	}
	return r, nil
}

// HashOf computes a record's hash from its content and PrevHash. Fields are
// length-prefixed so no two different records encode the same way.
func HashOf(r Record) []byte {
	h := sha256.New()
	var n [8]byte
	field := func(b []byte) {
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	binary.BigEndian.PutUint64(n[:], uint64(r.Seq))
	h.Write([]byte("dp-audit-v1"))
	h.Write(n[:])
	field([]byte(r.ID))
	binary.BigEndian.PutUint64(n[:], uint64(r.At.UnixMicro()))
	h.Write(n[:])
	field([]byte(r.Actor))
	field([]byte(r.Action))
	field([]byte(r.Subject))
	field(r.Data)
	field(r.PrevHash)
	return h.Sum(nil)
}

// Verify checks that records form an unbroken chain that starts after a
// record with Seq after and hash prev (0 and Genesis for the whole log).
func Verify(records []Record, after int64, prev []byte) error {
	_, _, err := verify(records, after, prev)
	return err
}

// verify returns the Seq and Hash of the last record that verified.
func verify(records []Record, after int64, prev []byte) (int64, []byte, error) {
	for _, r := range records {
		switch {
		case r.Seq != after+1:
			return after, prev, ErrChainBroken.With(fmt.Sprintf("record %d follows %d: records missing or reordered", r.Seq, after))
		case !bytes.Equal(r.PrevHash, prev):
			return after, prev, ErrChainBroken.With(fmt.Sprintf("record %d: previous hash does not match record %d", r.Seq, after))
		case !bytes.Equal(r.Hash, HashOf(r)):
			return after, prev, ErrChainBroken.With(fmt.Sprintf("record %d: content does not match its hash", r.Seq))
		}
		after, prev = r.Seq, r.Hash
	}
	return after, prev, nil
}

// Report is the result of Log.Verify.
type Report struct {
	Records int64  // records verified; on failure, the break is right after them
	Head    string // hex hash of the last verified record: publish it to anchor the log
}

// Verify walks the whole log in pages of 1000 and checks the chain.
func (l *Log) Verify(ctx context.Context, db pg.DBTX) (Report, error) {
	var after int64
	prev := Genesis
	for {
		page, err := l.store.Range(ctx, db, after, 1000)
		if err != nil {
			return Report{}, err
		}
		seq, hash, err := verify(page, after, prev)
		if err != nil {
			return Report{Records: seq, Head: hex.EncodeToString(hash)}, err
		}
		if len(page) == 0 {
			return Report{Records: after, Head: hex.EncodeToString(prev)}, nil
		}
		last := page[len(page)-1]
		after, prev = last.Seq, last.Hash
	}
}
