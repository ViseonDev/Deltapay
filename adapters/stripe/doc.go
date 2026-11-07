// Package stripe is the Stripe adapter for deltapay: a psp.Provider on the
// PaymentIntents API and a psp.WebhookParser for Stripe events.
//
// Plain net/http, no stripe-go.
//
// Mapping:
//
//	psp.Authorize  POST /v1/payment_intents (confirm=true, capture_method=manual|automatic)
//	psp.Capture    POST /v1/payment_intents/{id}/capture
//	psp.Void       POST /v1/payment_intents/{id}/cancel
//	psp.Refund     POST /v1/refunds
//	psp.Payment    GET  /v1/payment_intents/{id}
package stripe
