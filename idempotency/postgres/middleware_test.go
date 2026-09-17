package postgres

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/idempotency"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// app records a transfer row in the request transaction, like a real handler would.
type app struct {
	calls  atomic.Int64
	delay  time.Duration
	fail   bool
	reject bool // write, then answer 422
	broken bool // run an invalid statement, then answer 409
}

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.calls.Add(1)
	tx, ok := idempotency.TxFrom(r.Context())
	if !ok {
		http.Error(w, "no tx", 500)
		return
	}
	body, _ := io.ReadAll(r.Body)
	if _, err := tx.Exec(r.Context(), `INSERT INTO gpf_test_transfers (body) VALUES ($1)`, string(body)); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	time.Sleep(a.delay)
	if a.broken {
		_, err := tx.Exec(r.Context(), `INSERT INTO gpf_test_transfers (id) VALUES ('not a number')`)
		if err == nil {
			http.Error(w, "expected an error", 500)
			return
		}
		http.Error(w, "conflict", http.StatusConflict)
		return
	}
	if a.reject {
		http.Error(w, "insufficient funds", http.StatusUnprocessableEntity)
		return
	}
	if a.fail {
		http.Error(w, "downstream unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, `{"id":"t_1"}`)
}

func setup(t *testing.T, a *app, opts ...idempotency.MiddlewareOption) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	db := pgtest.New(t)
	if _, err := db.Exec(context.Background(), `CREATE TABLE gpf_test_transfers (id serial PRIMARY KEY, body text)`); err != nil {
		t.Fatal(err)
	}
	g := idempotency.New(New())
	scope := func(r *http.Request) (string, error) { return r.Header.Get("X-Merchant"), nil }
	srv := httptest.NewServer(g.Middleware(db, scope, opts...)(a))
	t.Cleanup(srv.Close)
	return srv, db
}

func post(t *testing.T, url, key, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url+"/transfers", strings.NewReader(body))
	req.Header.Set("X-Merchant", "m_1")
	if key != "" {
		req.Header.Set(idempotency.HeaderKey, key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func transfers(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM gpf_test_transfers`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func errorCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body.Error.Code
}

func TestMiddlewareReplay(t *testing.T) {
	a := &app{}
	srv, db := setup(t, a)

	first := post(t, srv.URL, "k1", `{"amount":100}`)
	second := post(t, srv.URL, "k1", `{"amount":100}`)
	if first.StatusCode != 201 || second.StatusCode != 201 {
		t.Fatalf("status = %d, %d", first.StatusCode, second.StatusCode)
	}
	if second.Header.Get(idempotency.HeaderReplayed) != "true" || first.Header.Get(idempotency.HeaderReplayed) != "" {
		t.Fatal("only the retry is marked replayed")
	}
	b, _ := io.ReadAll(second.Body)
	if string(b) != `{"id":"t_1"}` {
		t.Fatalf("replayed body = %s", b)
	}
	if a.calls.Load() != 1 || transfers(t, db) != 1 {
		t.Fatalf("calls = %d, rows = %d", a.calls.Load(), transfers(t, db))
	}
}

func TestMiddlewarePayloadMismatch(t *testing.T) {
	srv, _ := setup(t, &app{})
	post(t, srv.URL, "k1", `{"amount":100}`)
	resp := post(t, srv.URL, "k1", `{"amount":999}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || errorCode(t, resp) != "idempotency.payload_mismatch" {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// A 5xx rolls back the business write and stores nothing: the retry runs again.
func TestMiddlewareServerErrorRollsBack(t *testing.T) {
	a := &app{fail: true}
	srv, db := setup(t, a)
	if resp := post(t, srv.URL, "k1", `{}`); resp.StatusCode != 503 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if n := transfers(t, db); n != 0 {
		t.Fatalf("rows = %d, want 0 after rollback", n)
	}
	a.fail = false
	if resp := post(t, srv.URL, "k1", `{}`); resp.StatusCode != 201 {
		t.Fatalf("retry status = %d", resp.StatusCode)
	}
	if a.calls.Load() != 2 || transfers(t, db) != 1 {
		t.Fatalf("calls = %d, rows = %d", a.calls.Load(), transfers(t, db))
	}
}

func TestMiddlewareWithoutKey(t *testing.T) {
	a := &app{}
	srv, _ := setup(t, a)
	if resp := post(t, srv.URL, "", `{}`); resp.StatusCode != 500 {
		t.Fatalf("pass-through has no tx: status = %d", resp.StatusCode)
	}

	srv2, _ := setup(t, &app{}, idempotency.RequireKey())
	resp := post(t, srv2.URL, "", `{}`)
	if resp.StatusCode != 400 || errorCode(t, resp) != "idempotency.missing_key" {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestMiddlewareBodyLimit(t *testing.T) {
	srv, _ := setup(t, &app{}, idempotency.MaxBody(8))
	resp := post(t, srv.URL, "k", `{"amount":100}`)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// Many concurrent retries of one request: the handler runs once; the rest
// either replay the stored response or get 409 while the first is running.
func TestMiddlewareConcurrentRetries(t *testing.T) {
	a := &app{delay: 50 * time.Millisecond}
	srv, db := setup(t, a)
	const n = 20
	var wg sync.WaitGroup
	statuses := make(chan int, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, srv.URL+"/transfers", strings.NewReader(`{"amount":1}`))
			req.Header.Set("X-Merchant", "m_1")
			req.Header.Set(idempotency.HeaderKey, "same")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			statuses <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for s := range statuses {
		counts[s]++
	}
	if counts[201] < 1 || counts[201]+counts[409] != n {
		t.Fatalf("statuses = %v", counts)
	}
	if a.calls.Load() != 1 || transfers(t, db) != 1 {
		t.Fatalf("handler ran %d times, rows = %d", a.calls.Load(), transfers(t, db))
	}
}

// A 4xx response is stored and replayed, but the handler's writes are discarded.
func TestMiddlewareClientErrorDiscardsWrites(t *testing.T) {
	a := &app{reject: true}
	srv, db := setup(t, a)
	if resp := post(t, srv.URL, "k1", `{}`); resp.StatusCode != 422 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if n := transfers(t, db); n != 0 {
		t.Fatalf("rows = %d, want 0", n)
	}
	resp := post(t, srv.URL, "k1", `{}`)
	if resp.StatusCode != 422 || resp.Header.Get(idempotency.HeaderReplayed) != "true" {
		t.Fatalf("retry status = %d, replayed = %q", resp.StatusCode, resp.Header.Get(idempotency.HeaderReplayed))
	}
	if a.calls.Load() != 1 {
		t.Fatalf("calls = %d", a.calls.Load())
	}
}

// A failed statement aborts only the handler's savepoint: the 4xx is still stored.
func TestMiddlewareFailedStatementStillStores(t *testing.T) {
	a := &app{broken: true}
	srv, db := setup(t, a)
	if resp := post(t, srv.URL, "k1", `{}`); resp.StatusCode != 409 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if resp := post(t, srv.URL, "k1", `{}`); resp.Header.Get(idempotency.HeaderReplayed) != "true" {
		t.Fatalf("retry was not replayed: %d", resp.StatusCode)
	}
	if transfers(t, db) != 0 {
		t.Fatal("handler writes must be discarded")
	}
}
