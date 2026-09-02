package ledger

import "github.com/ViseonDev/GoPaymentFramework/errs"

// Error codes returned by this package.
var (
	ErrInvalidTransaction    = errs.New("ledger.invalid_transaction", "invalid transaction")
	ErrUnbalanced            = errs.New("ledger.unbalanced", "debits and credits differ")
	ErrInvalidAccount        = errs.New("ledger.invalid_account", "invalid account")
	ErrAccountNotFound       = errs.New("ledger.account_not_found", "account not found")
	ErrWalletNotFound        = errs.New("ledger.wallet_not_found", "wallet not found")
	ErrTransactionNotFound   = errs.New("ledger.transaction_not_found", "transaction not found")
	ErrCurrencyMismatch      = errs.New("ledger.currency_mismatch", "posting currency differs from account currency")
	ErrInsufficientFunds     = errs.New("ledger.insufficient_funds", "insufficient funds")
	ErrAccountFrozen         = errs.New("ledger.account_frozen", "account is frozen")
	ErrAccountClosed         = errs.New("ledger.account_closed", "account is closed")
	ErrAccountNotEmpty       = errs.New("ledger.account_not_empty", "account balance is not zero")
	ErrDuplicateAccount      = errs.New("ledger.duplicate_account", "account already exists")
	ErrDuplicateExternalID   = errs.New("ledger.duplicate_external_id", "transaction external ID already used")
	ErrAlreadyReversed       = errs.New("ledger.already_reversed", "transaction already reversed")
	ErrCannotReverseReversal = errs.New("ledger.cannot_reverse_reversal", "a reversal cannot be reversed")
	ErrInvalidStatus         = errs.New("ledger.invalid_status_change", "invalid account status change")
)
