package ledger

import (
	"context"
	"log/slog"
	"math/big"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/internal/id"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

// Store persists the ledger. Writes run in the caller's transaction.
// See the postgres subpackage.
type Store interface {
	InsertWallet(ctx context.Context, tx pg.DBTX, w Wallet) error
	InsertAccount(ctx context.Context, tx pg.DBTX, a Account) error
	// LockAccounts locks the accounts FOR UPDATE in ascending ID order.
	// Missing IDs are absent from the result.
	LockAccounts(ctx context.Context, tx pg.DBTX, ids []string) (map[string]Account, error)
	// SaveTransaction inserts t with its entries and stores the new account states.
	SaveTransaction(ctx context.Context, tx pg.DBTX, t Transaction, accounts []Account) error
	SetStatus(ctx context.Context, tx pg.DBTX, accountID string, s Status, now time.Time) error
	// LockTransaction locks a transaction row FOR UPDATE, then returns it read
	// after the lock was granted, so a concurrent reversal is visible.
	LockTransaction(ctx context.Context, tx pg.DBTX, id string) (Transaction, error)

	Wallet(ctx context.Context, db pg.DBTX, id string) (Wallet, error)
	Account(ctx context.Context, db pg.DBTX, id string) (Account, error)
	AccountByCode(ctx context.Context, db pg.DBTX, code string) (Account, error)
	WalletAccounts(ctx context.Context, db pg.DBTX, walletID string) ([]Account, error)
	Transaction(ctx context.Context, db pg.DBTX, id string) (Transaction, error)
	TransactionByExternalID(ctx context.Context, db pg.DBTX, externalID string) (Transaction, error)
	// Entries returns up to limit entries of the account with AccountVersion > after, oldest first.
	Entries(ctx context.Context, db pg.DBTX, accountID string, after int64, limit int) ([]Entry, error)
	// Check compares stored balances with entries and finds unbalanced transactions.
	Check(ctx context.Context, db pg.DBTX) (Report, error)
}

// Report lists ledger invariant violations. An empty report means the ledger is consistent.
type Report struct {
	Accounts     []AccountMismatch
	Transactions []string // IDs of transactions whose debits and credits differ
}

// OK reports whether no violation was found.
func (r Report) OK() bool { return len(r.Accounts) == 0 && len(r.Transactions) == 0 }

// AccountMismatch is an account whose stored state disagrees with its entries.
type AccountMismatch struct {
	AccountID  string
	Balance    int64
	EntriesSum *big.Int // signed by normal side
	Version    int64
	EntryCount int64
}

// Ledger posts balanced transactions.
type Ledger struct {
	store Store
	clock clock.Clock
	log   *slog.Logger
}

// Option configures a Ledger.
type Option func(*Ledger)

// WithClock sets the time source. Default: system clock (UTC).
func WithClock(c clock.Clock) Option { return func(l *Ledger) { l.clock = c } }

// WithLogger sets the logger. Default discards.
func WithLogger(lg *slog.Logger) Option { return func(l *Ledger) { l.log = lg } }

// New returns a Ledger backed by store.
func New(store Store, opts ...Option) *Ledger {
	l := &Ledger{store: store, clock: clock.System{}, log: slog.New(slog.DiscardHandler)}
	for _, o := range opts {
		o(l)
	}
	return l
}

// WalletInput describes a new wallet.
type WalletInput struct {
	OwnerID  string
	Metadata map[string]string
}

// CreateWallet creates a wallet.
func (l *Ledger) CreateWallet(ctx context.Context, tx pg.DBTX, in WalletInput) (Wallet, error) {
	if in.OwnerID == "" {
		return Wallet{}, ErrInvalidAccount.With("wallet owner ID is required")
	}
	now := l.clock.Now()
	w := Wallet{ID: id.New(now), OwnerID: in.OwnerID, Metadata: in.Metadata, CreatedAt: now}
	return w, l.store.InsertWallet(ctx, tx, w)
}

// AccountInput describes a new account.
type AccountInput struct {
	WalletID      string // optional; at most one account per currency per wallet
	Code          string // optional unique name
	Currency      money.Currency
	NormalSide    Side // default Credit
	AllowNegative bool // default false
	Metadata      map[string]string
}

// CreateAccount creates an active account with a zero balance.
func (l *Ledger) CreateAccount(ctx context.Context, tx pg.DBTX, in AccountInput) (Account, error) {
	if in.Currency.IsZero() {
		return Account{}, ErrInvalidAccount.With("account currency is required")
	}
	side := in.NormalSide
	if side == "" {
		side = Credit
	}
	if !side.Valid() {
		return Account{}, ErrInvalidAccount.With("invalid normal side " + string(side))
	}
	now := l.clock.Now()
	a := Account{
		ID:            id.New(now),
		WalletID:      in.WalletID,
		Code:          in.Code,
		NormalSide:    side,
		AllowNegative: in.AllowNegative,
		Status:        Active,
		Balance:       money.Zero(in.Currency),
		Metadata:      in.Metadata,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	return a, l.store.InsertAccount(ctx, tx, a)
}

// PostInput describes a transaction to post.
type PostInput struct {
	ExternalID  string // optional unique reference
	Description string
	Postings    []Posting
	Metadata    map[string]string
	EffectiveAt time.Time // default: posting time
}

// Post validates and records a balanced transaction, updating account balances.
func (l *Ledger) Post(ctx context.Context, tx pg.DBTX, in PostInput) (Transaction, error) {
	return l.post(ctx, tx, in, "")
}

func (l *Ledger) post(ctx context.Context, tx pg.DBTX, in PostInput, reversalOf string) (Transaction, error) {
	if err := ValidatePostings(in.Postings); err != nil {
		return Transaction{}, err
	}
	accounts, err := l.store.LockAccounts(ctx, tx, accountIDs(in.Postings))
	if err != nil {
		return Transaction{}, err
	}
	now := l.clock.Now()
	t := Transaction{
		ID:          id.New(now),
		ExternalID:  in.ExternalID,
		Description: in.Description,
		ReversalOf:  reversalOf,
		Metadata:    in.Metadata,
		EffectiveAt: in.EffectiveAt,
		PostedAt:    now,
	}
	if t.EffectiveAt.IsZero() {
		t.EffectiveAt = now
	}
	updated, entries, err := apply(accounts, in.Postings, t.ID, now)
	if err != nil {
		return Transaction{}, err
	}
	t.Entries = entries
	if err := l.store.SaveTransaction(ctx, tx, t, updated); err != nil {
		return Transaction{}, err
	}
	l.log.DebugContext(ctx, "ledger: posted", "transaction_id", t.ID, "postings", len(in.Postings))
	return t, nil
}

// ReverseInput describes a reversal.
type ReverseInput struct {
	ExternalID  string
	Description string // default "reversal of <id>"
	Metadata    map[string]string
}

// Reverse posts the mirror image of a transaction (sides swapped) referencing it.
// A transaction can be reversed once; a reversal cannot be reversed.
// Balance policies apply: reversing a deposit that was already spent fails with
// ledger.insufficient_funds.
func (l *Ledger) Reverse(ctx context.Context, tx pg.DBTX, transactionID string, in ReverseInput) (Transaction, error) {
	// lock the original first, otherwise concurrent reversals all pass the
	// check and the losers fail with insufficient_funds
	orig, err := l.store.LockTransaction(ctx, tx, transactionID)
	if err != nil {
		return Transaction{}, err
	}
	if orig.ReversalOf != "" {
		return Transaction{}, ErrCannotReverseReversal.With("transaction " + orig.ID + " is a reversal")
	}
	// nicer error than the unique index violation (which still catches races)
	if orig.ReversedBy != "" {
		return Transaction{}, ErrAlreadyReversed.With("transaction " + orig.ID + " was reversed by " + orig.ReversedBy)
	}
	ps := make([]Posting, len(orig.Entries))
	for i, e := range orig.Entries {
		ps[i] = Posting{AccountID: e.AccountID, Side: e.Side.Opposite(), Amount: e.Amount}
	}
	desc := in.Description
	if desc == "" {
		desc = "reversal of " + orig.ID
	}
	return l.post(ctx, tx, PostInput{
		ExternalID:  in.ExternalID,
		Description: desc,
		Postings:    ps,
		Metadata:    in.Metadata,
		EffectiveAt: orig.EffectiveAt,
	}, orig.ID)
}

// Freeze stops outgoing postings from the account.
func (l *Ledger) Freeze(ctx context.Context, tx pg.DBTX, accountID string) error {
	return l.setStatus(ctx, tx, accountID, Frozen)
}

// Unfreeze makes a frozen account active again.
func (l *Ledger) Unfreeze(ctx context.Context, tx pg.DBTX, accountID string) error {
	return l.setStatus(ctx, tx, accountID, Active)
}

// Close closes an account with a zero balance. Closing is final.
func (l *Ledger) Close(ctx context.Context, tx pg.DBTX, accountID string) error {
	return l.setStatus(ctx, tx, accountID, Closed)
}

func (l *Ledger) setStatus(ctx context.Context, tx pg.DBTX, accountID string, to Status) error {
	accs, err := l.store.LockAccounts(ctx, tx, []string{accountID})
	if err != nil {
		return err
	}
	a, ok := accs[accountID]
	if !ok {
		return ErrAccountNotFound.With("account " + accountID + " not found")
	}
	allowed := map[Status][]Status{
		Active: {Frozen, Closed},
		Frozen: {Active, Closed},
	}
	ok = false
	for _, s := range allowed[a.Status] {
		ok = ok || s == to
	}
	if !ok {
		return ErrInvalidStatus.With("cannot go from " + string(a.Status) + " to " + string(to))
	}
	if to == Closed && !a.Balance.IsZero() {
		return ErrAccountNotEmpty.With("account " + a.ID + " has balance " + a.Balance.String())
	}
	return l.store.SetStatus(ctx, tx, accountID, to, l.clock.Now())
}

// Wallet returns a wallet.
func (l *Ledger) Wallet(ctx context.Context, db pg.DBTX, id string) (Wallet, error) {
	return l.store.Wallet(ctx, db, id)
}

// Account returns an account with its current balance.
func (l *Ledger) Account(ctx context.Context, db pg.DBTX, id string) (Account, error) {
	return l.store.Account(ctx, db, id)
}

// AccountByCode returns the account with the given code.
func (l *Ledger) AccountByCode(ctx context.Context, db pg.DBTX, code string) (Account, error) {
	return l.store.AccountByCode(ctx, db, code)
}

// WalletAccounts returns a wallet's accounts, one per currency.
func (l *Ledger) WalletAccounts(ctx context.Context, db pg.DBTX, walletID string) ([]Account, error) {
	return l.store.WalletAccounts(ctx, db, walletID)
}

// Transaction returns a transaction with its entries.
func (l *Ledger) Transaction(ctx context.Context, db pg.DBTX, id string) (Transaction, error) {
	return l.store.Transaction(ctx, db, id)
}

// TransactionByExternalID returns the transaction with the given external ID.
func (l *Ledger) TransactionByExternalID(ctx context.Context, db pg.DBTX, externalID string) (Transaction, error) {
	return l.store.TransactionByExternalID(ctx, db, externalID)
}

// Entries pages through an account's entries, oldest first. Pass the last
// AccountVersion seen as after (0 to start).
func (l *Ledger) Entries(ctx context.Context, db pg.DBTX, accountID string, after int64, limit int) ([]Entry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	return l.store.Entries(ctx, db, accountID, after, limit)
}

// Check verifies stored balances against entries and that every transaction
// balances. Run it periodically and alert on a non-empty report.
func (l *Ledger) Check(ctx context.Context, db pg.DBTX) (Report, error) {
	return l.store.Check(ctx, db)
}
