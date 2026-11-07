// Package checkoutcom is the Checkout.com adapter for deltapay: a
// psp.Provider on the unified Payments API and a psp.WebhookParser.
//
// It uses net/http only. Mapping:
//
//	psp.Authorize  POST /payments (capture=false, or true for a sale)
//	psp.Capture    POST /payments/{id}/captures, then GET /payments/{id}
//	psp.Void       POST /payments/{id}/voids, then GET /payments/{id}
//	psp.Refund     POST /payments/{id}/refunds (asynchronous: the refund is pending
//	               until the payment_refunded webhook)
//	psp.Payment    GET  /payments/{id}
//
// Checkout.com answers a declined authorization with 201 and approved=false;
// the adapter turns that into a normalized decline error using the response code.
package checkoutcom
