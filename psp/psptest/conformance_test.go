package psptest

import (
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

func TestFakeConformance(t *testing.T) {
	Conformance(t, Harness{Provider: New(nil), Amount: money.New(1000, eur), OK: SourceOK, Declined: SourceDeclined})
}
