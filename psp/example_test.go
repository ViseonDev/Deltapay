package psp_test

import (
	"context"
	"fmt"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/psp"
	"github.com/ViseonDev/Deltapay/psp/psptest"
)

func Example() {
	ctx := context.Background()
	// In production: stripe.New(...) or checkoutcom.New(...).
	var provider psp.Provider = psp.WithRetry(psptest.New(nil), psp.RetryPolicy{})

	pay, err := provider.Authorize(ctx, psp.AuthorizeRequest{
		IdempotencyKey: "order-1001-auth", // derive from your own payment ID
		Amount:         money.MustParse("49.90", money.EUR),
		Source:         psptest.SourceOK,
		Reference:      "order-1001",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(pay.Status)

	pay, _ = provider.Capture(ctx, psp.CaptureRequest{IdempotencyKey: "order-1001-capture", PaymentID: pay.ID})
	fmt.Println(pay.Status, pay.Captured)

	_, err = provider.Authorize(ctx, psp.AuthorizeRequest{
		IdempotencyKey: "order-1002-auth", Amount: money.MustParse("12.00", money.EUR), Source: psptest.SourceInsufficientFunds,
	})
	if psp.Declined(err) {
		fmt.Println("declined:", psp.DetailOf(err).DeclineCode)
	}
	// Output:
	// authorized
	// captured 49.90 EUR
	// declined: insufficient_funds
}
