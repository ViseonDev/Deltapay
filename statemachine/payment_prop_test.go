package statemachine

import (
	"testing"

	"pgregory.net/rapid"
)

// Property: whatever sequence of events is applied, amounts stay ordered:
// 0 <= refunded <= captured <= amount, and the state agrees with the amounts.
func TestPropPaymentInvariants(t *testing.T) {
	types := []PaymentEventType{EventRequireAction, EventAuthorize, EventCapture, EventVoid, EventRefund,
		EventFail, EventExpire, EventDispute, EventWinDispute, EventLoseDispute}
	rapid.Check(t, func(t *rapid.T) {
		total := rapid.Int64Range(1, 1_000_000).Draw(t, "amount")
		p, _ := NewPayment("p", eur(total))
		for range rapid.IntRange(0, 25).Draw(t, "events") {
			e := PaymentEvent{
				Type:   rapid.SampledFrom(types).Draw(t, "type"),
				Amount: eur(rapid.Int64Range(-5, total+5).Draw(t, "value")),
			}
			before := *p
			if err := p.Apply(e); err != nil && (p.State != before.State || p.Version != before.Version) {
				t.Fatalf("rejected %s changed the payment", e.Type)
			}
			c, r := p.Captured.Minor(), p.Refunded.Minor()
			if r < 0 || r > c || c > total {
				t.Fatalf("amounts out of order: captured %d refunded %d of %d", c, r, total)
			}
			switch p.State {
			case Captured:
				if r != 0 {
					t.Fatalf("captured with refunds %d", r)
				}
			case Refunded:
				if r != c || c == 0 {
					t.Fatalf("refunded state with refunded %d captured %d", r, c)
				}
			case PartiallyCaptured:
				if c == 0 || c >= total {
					t.Fatalf("partially captured with %d of %d", c, total)
				}
			}
		}
	})
}
