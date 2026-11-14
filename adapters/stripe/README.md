# github.com/ViseonDev/Deltapay/adapters/stripe

Stripe adapter for [deltapay](../../README.md): `psp.Provider` on the PaymentIntents API and `psp.WebhookParser` for Stripe events. Standard library only, no stripe-go.

```go
p := stripe.New(stripe.Config{
	APIKey:         os.Getenv("STRIPE_SECRET_KEY"),
	WebhookSecrets: [][]byte{[]byte(os.Getenv("STRIPE_WEBHOOK_SECRET"))},
})
pay, err := p.Authorize(ctx, psp.AuthorizeRequest{
	IdempotencyKey: paymentID + "-auth",
	Amount:         money.MustParse("49.90", money.EUR),
	Source:         paymentMethodID, // pm_... from Stripe.js
})
```

Notes:
- Requests pin `Stripe-Version: 2024-06-20`.
- Amounts follow Stripe's units: ISK and UGX are sent as two-decimal, MGA as zero-decimal, three-decimal currencies must end in 0.
- Webhooks use the same `t=,v1=` scheme as `github.com/ViseonDev/Deltapay/webhooks`; unmapped event types return `psp.ErrUnhandledEvent`.

Tests run against a local stub. To run the conformance suite against Stripe test mode:

```bash
DELTAPAY_STRIPE_TEST_KEY=sk_test_... go test -run Sandbox ./...
```
