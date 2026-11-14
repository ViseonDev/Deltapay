# github.com/ViseonDev/Deltapay/adapters/checkoutcom

Checkout.com adapter for [deltapay](../../README.md): `psp.Provider` on the unified Payments API and `psp.WebhookParser`. Standard library only.

```go
p := checkoutcom.New(checkoutcom.Config{
	SecretKey:   os.Getenv("CKO_SECRET_KEY"),
	BaseURL:     checkoutcom.SandboxURL,
	WebhookKeys: [][]byte{[]byte(os.Getenv("CKO_WEBHOOK_KEY"))},
})
```

Notes:
- A declined authorization comes back as 201 with `approved=false`; the adapter returns a normalized decline (`psp.Declined(err)` is true) with the response code in `psp.DetailOf(err).DeclineCode`.
- Captures are sent with `capture_type: Final`, matching the single-capture model of `psp`.
- Refunds are asynchronous: `Refund` returns `psp.RefundPending`; the `payment_refunded` webhook confirms it.
- `Cko-Signature` has no timestamp: deduplicate on the event ID (`webhooks/inbound` does).

Sandbox conformance run:

```bash
DELTAPAY_CKO_SANDBOX_KEY=sk_sbox_... DELTAPAY_CKO_TOKEN_OK=tok_... DELTAPAY_CKO_TOKEN_DECLINED=tok_... go test -run Sandbox ./...
```
