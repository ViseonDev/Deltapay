package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/idempotency"
	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
	"github.com/ViseonDev/GoPaymentFramework/ledger"
	ledgerpg "github.com/ViseonDev/GoPaymentFramework/ledger/postgres"
	"github.com/ViseonDev/GoPaymentFramework/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

type api struct {
	t   *testing.T
	url string
	db  *pgxpool.Pool
	key int
}

func newAPI(t *testing.T) *api {
	t.Helper()
	db := pgtest.New(t)
	s := NewServer(db, slog.New(slog.DiscardHandler))
	if err := s.Setup(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Routes())
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		r, err := ledger.New(ledgerpg.New()).Check(context.Background(), db)
		if err != nil || !r.OK() {
			t.Errorf("ledger check: %+v, %v", r, err)
		}
	})
	return &api{t: t, url: srv.URL, db: db}
}

// do sends a request as client; for POSTs a fresh Idempotency-Key is used unless key is given.
func (a *api) do(method, path, client string, body any, key ...string) (int, map[string]any, http.Header) {
	a.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, a.url+path, r)
	req.Header.Set(ClientHeader, client)
	if method == http.MethodPost {
		k := fmt.Sprintf("key-%d", a.key)
		a.key++
		if len(key) > 0 {
			k = key[0]
		}
		req.Header.Set(idempotency.HeaderKey, k)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out, resp.Header
}

func (a *api) wallet(client, currency string) (walletID, accountID string) {
	a.t.Helper()
	st, w, _ := a.do("POST", "/v1/wallets", client, map[string]any{})
	if st != 201 {
		a.t.Fatalf("create wallet: %d %v", st, w)
	}
	walletID = w["id"].(string)
	st, acc, _ := a.do("POST", "/v1/wallets/"+walletID+"/accounts", client, map[string]any{"currency": currency})
	if st != 201 {
		a.t.Fatalf("create account: %d %v", st, acc)
	}
	return walletID, acc["id"].(string)
}

func amount(v int64, c string) map[string]any { return map[string]any{"value": v, "currency": c} }

func balanceOf(t *testing.T, a *api, client, accountID string) float64 {
	t.Helper()
	st, acc, _ := a.do("GET", "/v1/accounts/"+accountID, client, nil)
	if st != 200 {
		t.Fatalf("get account: %d %v", st, acc)
	}
	return acc["balance"].(map[string]any)["value"].(float64)
}

func errCode(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func outboxCount(t *testing.T, db *pgxpool.Pool, topic string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM gpf_outbox WHERE topic = $1`, topic).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDepositTransferReverse(t *testing.T) {
	a := newAPI(t)
	aliceW, alice := a.wallet("alice", "EUR")
	_, bob := a.wallet("bob", "EUR")

	if st, body, _ := a.do("POST", "/v1/deposits", "alice", map[string]any{
		"account_id": alice, "amount": amount(10000, "EUR"), "reference": "psp_dep_1",
	}); st != 201 {
		t.Fatalf("deposit: %d %v", st, body)
	}
	st, tr, _ := a.do("POST", "/v1/transfers", "alice", map[string]any{
		"from_account_id": alice, "to_account_id": bob, "amount": amount(2550, "EUR"), "description": "dinner",
	})
	if st != 201 {
		t.Fatalf("transfer: %d %v", st, tr)
	}
	if balanceOf(t, a, "alice", alice) != 7450 || balanceOf(t, a, "bob", bob) != 2550 {
		t.Fatal("wrong balances after transfer")
	}
	if st, body, _ := a.do("POST", "/v1/transactions/"+tr["id"].(string)+"/reverse", "alice", map[string]any{"reason": "duplicate"}); st != 201 {
		t.Fatalf("reverse: %d %v", st, body)
	}
	if balanceOf(t, a, "alice", alice) != 10000 || balanceOf(t, a, "bob", bob) != 0 {
		t.Fatal("wrong balances after reversal")
	}

	st, w, _ := a.do("GET", "/v1/wallets/"+aliceW, "alice", nil)
	if st != 200 || len(w["accounts"].([]any)) != 1 {
		t.Fatalf("wallet: %d %v", st, w)
	}
	st, entries, _ := a.do("GET", "/v1/accounts/"+alice+"/entries?limit=2", "alice", nil)
	if st != 200 || len(entries["entries"].([]any)) != 2 {
		t.Fatalf("entries: %d %v", st, entries)
	}
	for topic, want := range map[string]int{"deposit.completed": 1, "transfer.completed": 1, "transaction.reversed": 1} {
		if got := outboxCount(t, a.db, topic); got != want {
			t.Errorf("outbox %s = %d, want %d", topic, got, want)
		}
	}
}

// A retried transfer moves money once; the retry gets the original response.
func TestTransferIsIdempotent(t *testing.T) {
	a := newAPI(t)
	_, alice := a.wallet("alice", "EUR")
	_, bob := a.wallet("bob", "EUR")
	a.do("POST", "/v1/deposits", "alice", map[string]any{"account_id": alice, "amount": amount(1000, "EUR")})

	body := map[string]any{"from_account_id": alice, "to_account_id": bob, "amount": amount(300, "EUR")}
	st1, first, _ := a.do("POST", "/v1/transfers", "alice", body, "transfer-1")
	st2, second, h := a.do("POST", "/v1/transfers", "alice", body, "transfer-1")
	if st1 != 201 || st2 != 201 || first["id"] != second["id"] || h.Get(idempotency.HeaderReplayed) != "true" {
		t.Fatalf("first %d %v, retry %d %v", st1, first["id"], st2, second["id"])
	}
	if balanceOf(t, a, "alice", alice) != 700 || outboxCount(t, a.db, "transfer.completed") != 1 {
		t.Fatal("transfer applied twice")
	}
	body["amount"] = amount(301, "EUR")
	if st, resp, _ := a.do("POST", "/v1/transfers", "alice", body, "transfer-1"); st != 422 || errCode(resp) != "idempotency.payload_mismatch" {
		t.Fatalf("reused key: %d %v", st, resp)
	}
}

func TestRejections(t *testing.T) {
	a := newAPI(t)
	_, alice := a.wallet("alice", "EUR")
	_, bob := a.wallet("bob", "EUR")
	_, aliceUSD := a.wallet("alice", "USD")
	a.do("POST", "/v1/deposits", "alice", map[string]any{"account_id": alice, "amount": amount(100, "EUR"), "reference": "r1"})

	tests := []struct {
		name, path, client string
		body               map[string]any
		status             int
		code               string
	}{
		{"overdraft", "/v1/transfers", "alice", map[string]any{"from_account_id": alice, "to_account_id": bob, "amount": amount(101, "EUR")}, 422, "ledger.insufficient_funds"},
		{"not my account", "/v1/transfers", "mallory", map[string]any{"from_account_id": alice, "to_account_id": bob, "amount": amount(1, "EUR")}, 403, "api.forbidden"},
		{"currency mismatch", "/v1/transfers", "alice", map[string]any{"from_account_id": alice, "to_account_id": aliceUSD, "amount": amount(1, "EUR")}, 422, "ledger.currency_mismatch"},
		{"unsupported currency", "/v1/deposits", "alice", map[string]any{"account_id": alice, "amount": amount(1, "JPY")}, 422, "api.unsupported_currency"},
		{"duplicate reference", "/v1/deposits", "alice", map[string]any{"account_id": alice, "amount": amount(1, "EUR"), "reference": "r1"}, 409, "ledger.duplicate_external_id"},
		{"unknown field", "/v1/transfers", "alice", map[string]any{"from": alice}, 400, "api.bad_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, body, _ := a.do("POST", tt.path, tt.client, tt.body)
			if st != tt.status || errCode(body) != tt.code {
				t.Fatalf("got %d %v, want %d %s", st, body, tt.status, tt.code)
			}
		})
	}
	if balanceOf(t, a, "alice", alice) != 100 {
		t.Fatal("rejected requests changed a balance")
	}
	if st, _, _ := a.do("GET", "/v1/accounts/"+alice, "bob", nil); st != 403 {
		t.Fatalf("bob reading alice's account: %d", st)
	}
	if st, _, _ := a.do("GET", "/v1/accounts/"+alice, "", nil); st != 403 {
		t.Fatalf("anonymous read: %d", st)
	}
}
