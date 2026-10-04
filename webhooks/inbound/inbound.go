// Package inbound receives webhooks from payment providers: it verifies the
// signature, drops duplicates and runs your processing in a database
// transaction, so an event is handled exactly once from the database's point
// of view even though providers deliver at least once.
//
// Flow for each request:
//
//	read body (bounded) → verify signature (401) → parse (400)
//	BEGIN
//	  record (source, event ID)   -- already there: 200, duplicate, nothing runs
//	  Process(ctx, tx, event)     -- error: ROLLBACK, 500, the provider retries
//	COMMIT → 200
package inbound

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/ViseonDev/GoPaymentFramework/webhooks"
	"github.com/jackc/pgx/v5"
)

// Error codes returned by this package.
var (
	ErrInvalidEvent = errs.New("webhooks.invalid_event", "webhook body is not a valid event")
	ErrBodyTooLarge = errs.New("webhooks.body_too_large", "webhook body too large")
	// ErrSkip, returned by Process, acknowledges an event without acting on it
	// (unknown type, stale update). The event is recorded and not retried.
	ErrSkip = errs.New("webhooks.skip", "event skipped")
)

// Event is a received webhook.
type Event struct {
	ID      string // provider event ID, the deduplication key
	Type    string
	Payload []byte // raw body
}

// Verifier authenticates a request.
type Verifier interface {
	Verify(h http.Header, body []byte) error
}

// HMAC verifies the t=,v1= scheme of package webhooks in header Header
// ("Gpf-Signature" by default; "Stripe-Signature" for Stripe).
type HMAC struct {
	Header    string
	Secrets   [][]byte // several while rotating
	Tolerance time.Duration
	Clock     clock.Clock
}

// Verify implements Verifier.
func (v HMAC) Verify(h http.Header, body []byte) error {
	name := v.Header
	if name == "" {
		name = webhooks.Header
	}
	c := v.Clock
	if c == nil {
		c = clock.System{}
	}
	return webhooks.Verify(v.Secrets, h.Get(name), body, c.Now(), v.Tolerance)
}

// Store records processed events.
type Store interface {
	// Record inserts (source, e.ID) in tx; false means it was already recorded.
	Record(ctx context.Context, tx pg.DBTX, source string, e Event, now time.Time) (bool, error)
	// Purge deletes up to limit records received before before.
	Purge(ctx context.Context, db pg.DBTX, before time.Time, limit int) (int64, error)
}

// Config configures Handler.
type Config struct {
	Source   string // e.g. "stripe"; events are deduplicated per source
	Verifier Verifier
	// Parse extracts the event. Default: JSON object with "id" and "type".
	Parse   func(body []byte) (Event, error)
	Process func(ctx context.Context, tx pgx.Tx, e Event) error
	DB      pg.TxBeginner
	Store   Store
	MaxBody int64 // default 1 MiB
	Clock   clock.Clock
	Logger  *slog.Logger
}

// Handler returns the webhook endpoint.
func Handler(cfg Config) http.Handler {
	if cfg.Parse == nil {
		cfg.Parse = ParseJSON
	}
	if cfg.MaxBody <= 0 {
		cfg.MaxBody = 1 << 20
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.System{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &handler{cfg}
}

type handler struct{ cfg Config }

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		reply(w, http.StatusMethodNotAllowed, nil)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, h.cfg.MaxBody+1))
	if err != nil {
		reply(w, http.StatusBadRequest, ErrInvalidEvent)
		return
	}
	if int64(len(body)) > h.cfg.MaxBody {
		reply(w, http.StatusRequestEntityTooLarge, ErrBodyTooLarge)
		return
	}
	log := h.cfg.Logger.With("source", h.cfg.Source)
	if err := h.cfg.Verifier.Verify(r.Header, body); err != nil {
		// don't say why, no need to help someone forging requests
		log.WarnContext(r.Context(), "webhook: rejected signature", "code", errs.CodeOf(err))
		reply(w, http.StatusUnauthorized, webhooks.ErrInvalidSignature)
		return
	}
	ev, err := h.cfg.Parse(body)
	if err != nil {
		reply(w, http.StatusBadRequest, err)
		return
	}
	ev.Payload = body
	log = log.With("event_id", ev.ID, "type", ev.Type)

	duplicate := false
	err = pg.WithTx(r.Context(), h.cfg.DB, func(tx pgx.Tx) error {
		isNew, err := h.cfg.Store.Record(r.Context(), tx, h.cfg.Source, ev, h.cfg.Clock.Now())
		if err != nil {
			return err
		}
		if !isNew {
			duplicate = true
			return nil
		}
		// savepoint, so a skipped event still gets recorded even if Process
		// left the tx aborted
		sp, err := tx.Begin(r.Context())
		if err != nil {
			return err
		}
		if err := h.cfg.Process(r.Context(), sp, ev); err != nil {
			_ = sp.Rollback(r.Context())
			if errors.Is(err, ErrSkip) {
				log.InfoContext(r.Context(), "webhook: skipped", "reason", err.Error())
				return nil
			}
			return err
		}
		return sp.Commit(r.Context())
	})
	if err != nil {
		log.ErrorContext(r.Context(), "webhook: processing failed", "err", err)
		reply(w, http.StatusInternalServerError, nil)
		return
	}
	if duplicate {
		log.InfoContext(r.Context(), "webhook: duplicate ignored")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]bool{"received": true, "duplicate": duplicate})
}

// ParseJSON reads {"id": "...", "type": "..."}.
func ParseJSON(body []byte) (Event, error) {
	var v struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return Event{}, errs.Wrap(ErrInvalidEvent.Code, ErrInvalidEvent.Message, err)
	}
	if v.ID == "" || len(v.ID) > 255 || v.Type == "" {
		return Event{}, ErrInvalidEvent.With("event id and type are required")
	}
	return Event{ID: v.ID, Type: v.Type}, nil
}

func reply(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	code, msg := "internal", http.StatusText(status)
	var e *errs.Error
	if errors.As(err, &e) {
		code, msg = string(e.Code), e.Message
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
}
