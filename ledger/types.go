package ledger

import (
	"time"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

// Side is the side of a posting or the normal side of an account.
type Side string

// Posting sides.
const (
	Debit  Side = "debit"
	Credit Side = "credit"
)

// Valid reports whether s is Debit or Credit.
func (s Side) Valid() bool { return s == Debit || s == Credit }

// Opposite returns the other side.
func (s Side) Opposite() Side {
	if s == Debit {
		return Credit
	}
	return Debit
}

// Status is an account's lifecycle state.
type Status string

// Account statuses.
const (
	Active Status = "active"
	Frozen Status = "frozen" // may receive, may not send
	Closed Status = "closed" // final, no postings
)

// Wallet groups one owner's accounts, at most one per currency.
type Wallet struct {
	ID        string
	OwnerID   string
	Metadata  map[string]string
	CreatedAt time.Time
}

// Account holds a balance in exactly one currency.
type Account struct {
	ID            string
	WalletID      string // empty for system accounts (fees, receivables, ...)
	Code          string // optional unique name, e.g. "fee_revenue:EUR"
	NormalSide    Side
	AllowNegative bool
	Status        Status
	Balance       money.Amount // in NormalSide terms: positive means the account holds value
	Version       int64        // number of entries posted to the account
	Metadata      map[string]string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Currency returns the account's currency.
func (a Account) Currency() money.Currency { return a.Balance.Currency() }

// Posting is one leg of a transaction.
type Posting struct {
	AccountID string
	Side      Side
	Amount    money.Amount // strictly positive
}

// DebitOf returns a debit posting.
func DebitOf(accountID string, a money.Amount) Posting {
	return Posting{AccountID: accountID, Side: Debit, Amount: a}
}

// CreditOf returns a credit posting.
func CreditOf(accountID string, a money.Amount) Posting {
	return Posting{AccountID: accountID, Side: Credit, Amount: a}
}

// Transaction is a balanced, immutable set of entries.
type Transaction struct {
	ID          string
	ExternalID  string // optional unique reference, e.g. a PSP payment ID
	Description string
	ReversalOf  string // ID of the reversed transaction, if this is a reversal
	ReversedBy  string // ID of the reversal, if this transaction was reversed
	Metadata    map[string]string
	Entries     []Entry
	EffectiveAt time.Time // business date; defaults to PostedAt
	PostedAt    time.Time
}

// Entry is a posting as recorded against an account.
type Entry struct {
	ID             int64
	TransactionID  string
	AccountID      string
	Side           Side
	Amount         money.Amount
	BalanceAfter   money.Amount
	AccountVersion int64 // version of the account after this entry, starting at 1
	PostedAt       time.Time
}
