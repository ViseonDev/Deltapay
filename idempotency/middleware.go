package idempotency

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
)

// Header names used by the middleware.
const (
	HeaderKey      = "Idempotency-Key"
	HeaderReplayed = "Idempotent-Replayed"
)

type txKey struct{}

// TxFrom returns the transaction the middleware opened for this request.
// Handlers must use it for every write that belongs with the response.
// Writes are committed only for responses below 400.
func TxFrom(ctx context.Context) (pgx.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	return tx, ok
}

type middlewareConfig struct {
	requireKey bool
	maxBody    int64
	txOptions  pgx.TxOptions
}

// MiddlewareOption configures Middleware.
type MiddlewareOption func(*middlewareConfig)

// RequireKey rejects requests without Idempotency-Key (400 idempotency.missing_key).
// By default such requests pass through without a transaction.
func RequireKey() MiddlewareOption { return func(c *middlewareConfig) { c.requireKey = true } }

// MaxBody limits the request body read for fingerprinting. Default 1 MiB.
func MaxBody(n int64) MiddlewareOption { return func(c *middlewareConfig) { c.maxBody = n } }

// TxOptions sets the transaction options. Default read committed.
func TxOptions(o pgx.TxOptions) MiddlewareOption {
	return func(c *middlewareConfig) { c.txOptions = o }
}

// Middleware makes the wrapped handler idempotent. For requests carrying an
// Idempotency-Key it begins a transaction, passes it to the handler through
// TxFrom, stores the response and commits. Responses are buffered until commit.
//
// scope returns the client or merchant ID for the request; an error is sent
// as a 401 response.
func (g *Guard) Middleware(db pg.TxBeginner, scope func(*http.Request) (string, error), opts ...MiddlewareOption) func(http.Handler) http.Handler {
	cfg := middlewareConfig{maxBody: 1 << 20}
	for _, o := range opts {
		o(&cfg)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(HeaderKey)
			if key == "" && !cfg.requireKey {
				next.ServeHTTP(w, r)
				return
			}
			if err := ValidateKey(key); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			sc, err := scope(r)
			if err != nil {
				writeError(w, http.StatusUnauthorized, err)
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, cfg.maxBody+1))
			if err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			if int64(len(body)) > cfg.maxBody {
				writeError(w, http.StatusRequestEntityTooLarge, ErrBodyTooLarge)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			g.serve(w, r, next, db, cfg, Request{
				Scope:       sc,
				Key:         key,
				Fingerprint: Fingerprint(r.Method, r.URL.Path, body),
			})
		})
	}
}

func (g *Guard) serve(w http.ResponseWriter, r *http.Request, next http.Handler, db pg.TxBeginner, cfg middlewareConfig, req Request) {
	ctx := r.Context()
	tx, err := db.BeginTx(ctx, cfg.txOptions)
	if err != nil {
		g.log.ErrorContext(ctx, "idempotency: begin", "err", err)
		writeError(w, http.StatusInternalServerError, nil)
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	resp, replayed, err := g.Do(ctx, tx, req, func(ctx context.Context) (Response, error) {
		// run the handler in a savepoint. on 4xx we keep the stored record but
		// drop the handler's writes (savepoint may already be aborted anyway)
		sp, err := tx.Begin(ctx)
		if err != nil {
			return Response{}, err
		}
		rec := newRecorder()
		next.ServeHTTP(rec, r.WithContext(context.WithValue(ctx, txKey{}, sp)))
		resp := rec.response()
		if resp.StatusCode >= 400 {
			return resp, sp.Rollback(ctx)
		}
		return resp, sp.Commit(ctx)
	})
	switch {
	case errors.Is(err, ErrInProgress):
		writeError(w, http.StatusConflict, err)
		return
	case errors.Is(err, ErrPayloadMismatch):
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	case errors.Is(err, ErrInvalidKey), errors.Is(err, ErrMissingKey):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		g.log.ErrorContext(ctx, "idempotency: store", "err", err)
		writeError(w, http.StatusInternalServerError, nil)
		return
	}

	if !replayed && resp.StatusCode < 500 {
		if err := tx.Commit(ctx); err != nil {
			g.log.ErrorContext(ctx, "idempotency: commit", "err", err)
			writeError(w, http.StatusInternalServerError, nil)
			return
		}
		committed = true
	}
	if replayed {
		w.Header().Set(HeaderReplayed, "true")
	}
	writeResponse(w, resp)
}

func writeResponse(w http.ResponseWriter, resp Response) {
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(resp.Body)))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(resp.Body)
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// writeError sends {"error":{"code":...,"message":...}}. Internal errors are not exposed.
func writeError(w http.ResponseWriter, status int, err error) {
	var body errorBody
	var e *errs.Error
	if err != nil && errors.As(err, &e) {
		body.Error.Code, body.Error.Message = string(e.Code), e.Message
	} else {
		body.Error.Code, body.Error.Message = "internal", http.StatusText(status)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// recorder buffers a handler's response until the transaction commits.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newRecorder() *recorder { return &recorder{header: http.Header{}} }

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

func (r *recorder) response() Response {
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	return Response{StatusCode: status, Header: r.header, Body: r.body.Bytes()}
}
