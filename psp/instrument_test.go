package psp_test

import (
	"context"
	"testing"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/observe"
	"github.com/ViseonDev/Deltapay/psp"
	"github.com/ViseonDev/Deltapay/psp/psptest"
)

func TestInstrument(t *testing.T) {
	ctx := context.Background()
	rec := observe.NewRecorder()
	p := psp.Instrument(psptest.New(nil), rec, nil)
	req := psp.AuthorizeRequest{IdempotencyKey: "k1", Amount: money.MustParse("1.00", money.EUR), Source: psptest.SourceOK}
	_, _ = p.Authorize(ctx, req)
	req.IdempotencyKey, req.Source = "k2", psptest.SourceDeclined
	_, _ = p.Authorize(ctx, req)
	base := []observe.Label{observe.L("provider", "fake"), observe.L("op", "authorize")}
	if rec.Count("psp_request_total", append(base, observe.L("outcome", "ok"))...) != 1 ||
		rec.Count("psp_request_total", append(base, observe.L("outcome", "psp.card_declined"))...) != 1 {
		t.Fatal("counts missing")
	}
	if len(rec.Values("psp_request_seconds", base...)) != 2 {
		t.Fatal("durations missing")
	}
}
