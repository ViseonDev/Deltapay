package money

import "github.com/ViseonDev/GoPaymentFramework/errs"

// Error codes returned by this package.
var (
	ErrUnknownCurrency  = errs.New("money.unknown_currency", "unknown currency")
	ErrCurrencyMismatch = errs.New("money.currency_mismatch", "currency mismatch")
	ErrOverflow         = errs.New("money.overflow", "amount overflow")
	ErrInvalidSplit     = errs.New("money.invalid_split", "invalid split or allocation")
	ErrInvalidFormat    = errs.New("money.invalid_format", "invalid amount format")
)
