package stripe

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// stub is a small stateful imitation of the Stripe API: enough of
// PaymentIntents and Refunds for the conformance suite. Its error bodies
// mirror responses recorded from the Stripe test mode.
type stub struct {
	mu       sync.Mutex
	seq      int
	intents  map[string]map[string]any
	refunded map[string]int64
	replays  map[string]stubReply
}

type stubReply struct {
	params string
	status int
	body   []byte
}

func newStub(t *testing.T) *httptest.Server {
	s := &stub{intents: map[string]map[string]any{}, refunded: map[string]int64{}, replays: map[string]stubReply{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := r.Header.Get("Idempotency-Key")
	params := r.URL.Path + "?" + r.PostForm.Encode()
	if rep, ok := s.replays[key]; ok && key != "" {
		if rep.params != params {
			rep = stubReply{status: 400, body: []byte(`{"error":{"type":"idempotency_error","message":"Keys for idempotent requests can only be used with the same parameters they were first used with."}}`)}
		}
		w.WriteHeader(rep.status)
		_, _ = w.Write(rep.body)
		return
	}
	status, body := s.handle(r)
	raw, _ := json.Marshal(body)
	if key != "" && r.Method == http.MethodPost {
		s.replays[key] = stubReply{params: params, status: status, body: raw}
	}
	w.Header().Set("Request-Id", fmt.Sprintf("req_stub_%d", s.seq))
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func stubError(status int, typ, code, msg string) (int, any) {
	return status, map[string]any{"error": map[string]any{"type": typ, "code": code, "message": msg}}
}

func (s *stub) handle(r *http.Request) (int, any) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // v1 payment_intents {id} {action}
	f := r.PostForm
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/payment_intents":
		return s.create(f)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/refunds":
		return s.refund(f)
	case len(parts) >= 3 && parts[1] == "payment_intents":
		pi, ok := s.intents[parts[2]]
		if !ok {
			return stubError(404, "invalid_request_error", "resource_missing", "No such payment_intent: '"+parts[2]+"'")
		}
		if len(parts) == 3 && r.Method == http.MethodGet {
			return 200, s.view(pi)
		}
		if len(parts) == 4 && r.Method == http.MethodPost {
			return s.action(pi, parts[3], f)
		}
	}
	return stubError(404, "invalid_request_error", "", "Unrecognized request URL")
}

func (s *stub) create(f map[string][]string) (int, any) {
	get := func(k string) string {
		if v := f[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	amount, _ := strconv.ParseInt(get("amount"), 10, 64)
	s.seq++
	pi := map[string]any{
		"id": fmt.Sprintf("pi_stub_%d", s.seq), "object": "payment_intent", "amount": amount,
		"currency": get("currency"), "created": 1761900000, "amount_received": int64(0),
		"metadata": map[string]string{"reference": get("metadata[reference]")},
	}
	s.intents[pi["id"].(string)] = pi
	switch get("payment_method") {
	case "pm_card_chargeDeclined":
		pi["status"] = "requires_payment_method"
		return 402, map[string]any{"error": map[string]any{"type": "card_error", "code": "card_declined",
			"decline_code": "generic_decline", "message": "Your card was declined.", "payment_intent": pi}}
	case "pm_card_authenticationRequired":
		pi["status"] = "requires_action"
		pi["next_action"] = map[string]any{"type": "redirect_to_url", "redirect_to_url": map[string]string{"url": "https://hooks.stripe.com/3d_secure_2/x"}}
	default:
		pi["status"] = "requires_capture"
		if get("capture_method") == "automatic" {
			pi["status"], pi["amount_received"] = "succeeded", amount
		}
	}
	return 200, s.view(pi)
}

func (s *stub) action(pi map[string]any, action string, f map[string][]string) (int, any) {
	unexpected := func() (int, any) {
		return stubError(400, "invalid_request_error", "payment_intent_unexpected_state",
			fmt.Sprintf("This PaymentIntent's status is %s.", pi["status"]))
	}
	switch action {
	case "capture":
		if pi["status"] != "requires_capture" {
			return unexpected()
		}
		amt := pi["amount"].(int64)
		if v := f["amount_to_capture"]; len(v) > 0 {
			amt, _ = strconv.ParseInt(v[0], 10, 64)
		}
		pi["status"], pi["amount_received"] = "succeeded", amt
	case "cancel":
		if pi["status"] != "requires_capture" && pi["status"] != "requires_action" {
			return unexpected()
		}
		pi["status"] = "canceled"
	default:
		return stubError(404, "invalid_request_error", "", "Unrecognized request URL")
	}
	return 200, s.view(pi)
}

func (s *stub) refund(f map[string][]string) (int, any) {
	id := ""
	if v := f["payment_intent"]; len(v) > 0 {
		id = v[0]
	}
	pi, ok := s.intents[id]
	if !ok {
		return stubError(404, "invalid_request_error", "resource_missing", "No such payment_intent: '"+id+"'")
	}
	received := pi["amount_received"].(int64)
	left := received - s.refunded[id]
	if pi["status"] != "succeeded" || left == 0 {
		return stubError(400, "invalid_request_error", "charge_already_refunded", "Charge has already been refunded.")
	}
	amt := left
	if v := f["amount"]; len(v) > 0 {
		amt, _ = strconv.ParseInt(v[0], 10, 64)
	}
	if amt > left {
		return stubError(400, "invalid_request_error", "", fmt.Sprintf("Refund amount (%d) is greater than unrefunded amount on charge (%d)", amt, left))
	}
	s.refunded[id] += amt
	s.seq++
	return 200, map[string]any{"id": fmt.Sprintf("re_stub_%d", s.seq), "object": "refund", "amount": amt,
		"currency": pi["currency"], "payment_intent": id, "status": "succeeded", "created": 1761900100}
}

func (s *stub) view(pi map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range pi {
		out[k] = v
	}
	out["latest_charge"] = map[string]any{"amount_refunded": s.refunded[pi["id"].(string)]}
	return out
}
