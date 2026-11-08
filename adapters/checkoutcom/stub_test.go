package checkoutcom

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// stub imitates the parts of the Checkout.com Payments API the adapter uses.
type stub struct {
	mu       sync.Mutex
	seq      int
	payments map[string]*stubPayment
	replays  map[string]stubReply
}

type stubPayment struct {
	ID, Status, Currency, Reference string
	Amount, Captured, Refunded      int64
}

type stubReply struct {
	params []byte
	status int
	body   []byte
}

func newStub(t *testing.T) *httptest.Server {
	s := &stub{payments: map[string]*stubPayment{}, replays: map[string]stubReply{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := r.Header.Get("Cko-Idempotency-Key")
	params := append([]byte(r.URL.Path+" "), raw...)
	if rep, ok := s.replays[key]; ok && key != "" {
		if !bytes.Equal(rep.params, params) {
			rep = stubReply{status: 409, body: []byte(`{"error_type":"idempotency_key_reused"}`)}
		}
		w.WriteHeader(rep.status)
		_, _ = w.Write(rep.body)
		return
	}
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	status, body := s.handle(r, in)
	out, _ := json.Marshal(body)
	if key != "" {
		s.replays[key] = stubReply{params: params, status: status, body: out}
	}
	w.Header().Set("Cko-Request-Id", fmt.Sprintf("req_%d", s.seq))
	w.WriteHeader(status)
	_, _ = w.Write(out)
}

func (s *stub) handle(r *http.Request, in map[string]any) (int, any) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // payments {id} {action}
	num := func(k string) (int64, bool) {
		v, ok := in[k].(float64)
		return int64(v), ok
	}
	if r.Method == http.MethodPost && len(parts) == 1 && parts[0] == "payments" {
		amount, _ := num("amount")
		s.seq++
		p := &stubPayment{ID: fmt.Sprintf("pay_stub%d", s.seq), Amount: amount, Currency: in["currency"].(string)}
		if ref, ok := in["reference"].(string); ok {
			p.Reference = ref
		}
		s.payments[p.ID] = p
		src, _ := in["source"].(map[string]any)
		code, approved := "10000", true
		switch src["token"] {
		case "tok_declined":
			code, approved = "20005", false
		case "tok_insufficient":
			code, approved = "20051", false
		}
		switch {
		case !approved:
			p.Status = "Declined"
		case in["capture"] == true:
			p.Status, p.Captured = "Captured", amount
		default:
			p.Status = "Authorized"
		}
		return 201, map[string]any{"id": p.ID, "action_id": "act_" + p.ID, "amount": amount, "currency": p.Currency,
			"approved": approved, "status": p.Status, "response_code": code, "reference": p.Reference,
			"processed_on": "2026-11-08T12:00:00Z"}
	}
	if len(parts) < 2 || parts[0] != "payments" {
		return 404, nil
	}
	p, ok := s.payments[parts[1]]
	if !ok {
		return 404, nil
	}
	if r.Method == http.MethodGet && len(parts) == 2 {
		return 200, map[string]any{"id": p.ID, "status": p.Status, "amount": p.Amount, "currency": p.Currency,
			"reference": p.Reference, "requested_on": "2026-11-08T12:00:00Z", "approved": p.Status != "Declined",
			"balances": map[string]int64{"total_authorized": p.Amount, "total_captured": p.Captured, "total_refunded": p.Refunded}}
	}
	if r.Method != http.MethodPost || len(parts) != 3 {
		return 404, nil
	}
	forbidden := map[string]any{"request_id": "r", "error_type": "action_not_allowed"}
	amount, given := num("amount")
	switch parts[2] {
	case "captures":
		if p.Status != "Authorized" {
			return 403, forbidden
		}
		if !given {
			amount = p.Amount
		}
		p.Status, p.Captured = "Captured", amount
	case "voids":
		if p.Status != "Authorized" {
			return 403, forbidden
		}
		p.Status = "Voided"
	case "refunds":
		if p.Status != "Captured" && p.Status != "Partially Refunded" {
			return 403, forbidden
		}
		if amount > p.Captured-p.Refunded {
			return 422, map[string]any{"request_id": "r", "error_type": "request_invalid", "error_codes": []string{"refund_amount_exceeds_balance"}}
		}
		p.Refunded += amount
		p.Status = "Partially Refunded"
		if p.Refunded == p.Captured {
			p.Status = "Refunded"
		}
	default:
		return 404, nil
	}
	s.seq++
	return 202, map[string]any{"action_id": fmt.Sprintf("act_stub%d", s.seq)}
}
