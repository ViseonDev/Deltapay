package stripe

import (
	"os"
	"strings"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/psp/psptest"
)

func TestConformanceStub(t *testing.T) {
	psptest.Conformance(t, psptest.Harness{
		Provider: New(Config{APIKey: "sk_test_stub", BaseURL: newStub(t).URL}),
		Amount:   money.MustParse("10.00", money.EUR),
		OK:       "pm_card_visa", Declined: "pm_card_chargeDeclined",
	})
}

// TestConformanceSandbox runs against Stripe test mode when
// GPF_STRIPE_TEST_KEY holds a sk_test_ key.
func TestConformanceSandbox(t *testing.T) {
	key := os.Getenv("GPF_STRIPE_TEST_KEY")
	if key == "" {
		t.Skip("GPF_STRIPE_TEST_KEY not set")
	}
	if !strings.HasPrefix(key, "sk_test_") {
		t.Fatal("GPF_STRIPE_TEST_KEY must be a test-mode key")
	}
	psptest.Conformance(t, psptest.Harness{
		Provider: New(Config{APIKey: key}),
		Amount:   money.MustParse("10.00", money.EUR),
		OK:       "pm_card_visa", Declined: "pm_card_chargeDeclined",
	})
}
