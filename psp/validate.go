package psp

// Validate checks the fields every provider needs. Adapters call it before
// sending anything.
func (r AuthorizeRequest) Validate() error {
	if err := checkKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.Amount.Currency().IsZero() || !r.Amount.IsPositive() {
		return ErrInvalidRequest.With("amount must be positive")
	}
	if r.Source == "" {
		return ErrInvalidRequest.With("source is required")
	}
	if looksLikePAN(r.Source) {
		return ErrInvalidRequest.With("source must be a provider token, not a card number")
	}
	return nil
}

// Validate checks the request.
func (r CaptureRequest) Validate() error {
	return checkOp(r.IdempotencyKey, r.PaymentID, r.Amount.IsNegative())
}

// Validate checks the request.
func (r VoidRequest) Validate() error { return checkOp(r.IdempotencyKey, r.PaymentID, false) }

// Validate checks the request.
func (r RefundRequest) Validate() error {
	return checkOp(r.IdempotencyKey, r.PaymentID, r.Amount.IsNegative())
}

func checkOp(key, paymentID string, negative bool) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if paymentID == "" {
		return ErrInvalidRequest.With("payment ID is required")
	}
	if negative {
		return ErrInvalidRequest.With("amount must not be negative")
	}
	return nil
}

func checkKey(k string) error {
	if k == "" || len(k) > 255 {
		return ErrInvalidRequest.With("idempotency key must be 1 to 255 characters")
	}
	return nil
}

// looksLikePAN catches the mistake of passing a raw card number as a source:
// 13 to 19 digits, spaces and dashes allowed.
func looksLikePAN(s string) bool {
	digits := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == ' ' || r == '-':
		default:
			return false
		}
	}
	return digits >= 13 && digits <= 19
}
