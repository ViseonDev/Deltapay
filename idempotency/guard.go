package idempotency

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// DefaultTTL is how long a stored response is replayed.
const DefaultTTL = 24 * time.Hour

// Guard runs operations at most once per (scope, key).
type Guard struct {
	store   Store
	ttl     time.Duration
	clock   clock.Clock
	log     *slog.Logger
	headers []string
}

// Option configures a Guard.
type Option func(*Guard)

// WithTTL sets how long responses are kept. Default 24h.
func WithTTL(d time.Duration) Option { return func(g *Guard) { g.ttl = d } }

// WithClock sets the time source. Default: system clock (UTC).
func WithClock(c clock.Clock) Option { return func(g *Guard) { g.clock = c } }

// WithLogger sets the logger. Default discards.
func WithLogger(l *slog.Logger) Option { return func(g *Guard) { g.log = l } }

// WithStoredHeaders sets which response headers are stored and replayed.
// Default: Content-Type, Location.
func WithStoredHeaders(names ...string) Option {
	return func(g *Guard) { g.headers = append([]string(nil), names...) }
}

// New returns a Guard backed by store.
func New(store Store, opts ...Option) *Guard {
	g := &Guard{
		store:   store,
		ttl:     DefaultTTL,
		clock:   clock.System{},
		log:     slog.New(slog.DiscardHandler),
		headers: []string{"Content-Type", "Location"},
	}
	for _, o := range opts {
		o(g)
	}
	return g
}

// Do runs fn at most once per (req.Scope, req.Key) inside tx.
//
// If a response is already stored for the key, Do returns it with replayed=true
// and does not call fn. A response with status >= 500 is returned but not
// stored: the caller must roll back tx so the client can retry.
func (g *Guard) Do(ctx context.Context, tx pg.DBTX, req Request,
	fn func(ctx context.Context) (Response, error),
) (resp Response, replayed bool, err error) {
	if err := ValidateKey(req.Key); err != nil {
		return Response{}, false, err
	}
	ok, err := g.store.TryLock(ctx, tx, req.Scope, req.Key)
	if err != nil {
		return Response{}, false, err
	}
	if !ok {
		return Response{}, false, ErrInProgress
	}

	now := g.clock.Now()
	rec, err := g.store.Get(ctx, tx, req.Scope, req.Key, now)
	if err != nil {
		return Response{}, false, err
	}
	if rec != nil {
		if !bytes.Equal(rec.Fingerprint, req.Fingerprint) {
			return Response{}, false, ErrPayloadMismatch
		}
		g.log.DebugContext(ctx, "idempotency replay", "scope", req.Scope, "status", rec.Response.StatusCode)
		return rec.Response, true, nil
	}

	resp, err = fn(ctx)
	if err != nil {
		return Response{}, false, err
	}
	if resp.StatusCode >= 500 {
		return resp, false, nil
	}
	err = g.store.Save(ctx, tx, Record{
		Scope:       req.Scope,
		Key:         req.Key,
		Fingerprint: req.Fingerprint,
		Response:    Response{StatusCode: resp.StatusCode, Header: g.filter(resp.Header), Body: resp.Body},
		CreatedAt:   now,
		ExpiresAt:   now.Add(g.ttl),
	})
	if err != nil {
		return Response{}, false, err
	}
	return resp, false, nil
}

// Purge deletes up to limit expired records. Schedule it from the application.
func (g *Guard) Purge(ctx context.Context, db pg.DBTX, limit int) (int64, error) {
	return g.store.Purge(ctx, db, g.clock.Now(), limit)
}

func (g *Guard) filter(h http.Header) http.Header {
	out := http.Header{}
	for _, name := range g.headers {
		if v := h.Values(name); len(v) > 0 {
			out[http.CanonicalHeaderKey(name)] = append([]string(nil), v...)
		}
	}
	return out
}
