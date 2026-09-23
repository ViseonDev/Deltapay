// Package postgres implements ledger.Store on Postgres.
//
// The schema is in github.com/ViseonDev/GoPaymentFramework/migrations (gpf_ledger_*). Entries and
// transactions are protected by triggers that reject UPDATE and DELETE.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/ledger"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
)

// Store is a Postgres ledger.Store.
type Store struct{}

var _ ledger.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

// InsertWallet inserts w.
func (Store) InsertWallet(ctx context.Context, tx pg.DBTX, w ledger.Wallet) error {
	meta, err := metadata(w.Metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO gpf_ledger_wallets (id, owner_id, metadata, created_at) VALUES ($1, $2, $3, $4)`,
		w.ID, w.OwnerID, meta, w.CreatedAt)
	return mapError(err)
}

// InsertAccount inserts a.
func (Store) InsertAccount(ctx context.Context, tx pg.DBTX, a ledger.Account) error {
	meta, err := metadata(a.Metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO gpf_ledger_accounts
			(id, wallet_id, code, currency, normal_side, allow_negative, status, balance, version, metadata, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		a.ID, nullable(a.WalletID), nullable(a.Code), a.Currency().Code(), string(a.NormalSide), a.AllowNegative,
		string(a.Status), a.Balance.Minor(), a.Version, meta, a.CreatedAt, a.UpdatedAt)
	return mapError(err)
}

const accountColumns = `id::text, COALESCE(wallet_id::text, ''), COALESCE(code, ''), currency, normal_side,
	allow_negative, status, balance, version, metadata, created_at, updated_at`

// LockAccounts locks accounts FOR UPDATE in ascending ID order.
func (Store) LockAccounts(ctx context.Context, tx pg.DBTX, ids []string) (map[string]ledger.Account, error) {
	rows, err := tx.Query(ctx, `SELECT `+accountColumns+`
		FROM gpf_ledger_accounts WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, validUUIDs(ids))
	if err != nil {
		return nil, mapError(err)
	}
	accs, err := collectAccounts(rows)
	if err != nil {
		return nil, err
	}
	m := make(map[string]ledger.Account, len(accs))
	for _, a := range accs {
		m[a.ID] = a
	}
	return m, nil
}

// SaveTransaction inserts the transaction and its entries, then updates the accounts.
func (Store) SaveTransaction(ctx context.Context, tx pg.DBTX, t ledger.Transaction, accounts []ledger.Account) error {
	meta, err := metadata(t.Metadata)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO gpf_ledger_transactions (id, external_id, description, reversal_of, metadata, effective_at, posted_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		t.ID, nullable(t.ExternalID), t.Description, nullable(t.ReversalOf), meta, t.EffectiveAt, t.PostedAt); err != nil {
		return mapError(err)
	}

	n := len(t.Entries)
	accountIDs, sides, currencies := make([]string, n), make([]string, n), make([]string, n)
	amounts, balances, versions := make([]int64, n), make([]int64, n), make([]int64, n)
	for i, e := range t.Entries {
		accountIDs[i], sides[i], currencies[i] = e.AccountID, string(e.Side), e.Amount.Currency().Code()
		amounts[i], balances[i], versions[i] = e.Amount.Minor(), e.BalanceAfter.Minor(), e.AccountVersion
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO gpf_ledger_entries
			(transaction_id, account_id, side, amount, currency, balance_after, account_version, posted_at)
		SELECT $1, a, s, amt, c, b, v, $2
		FROM unnest($3::uuid[], $4::text[], $5::bigint[], $6::text[], $7::bigint[], $8::bigint[])
			WITH ORDINALITY AS u(a, s, amt, c, b, v, ord)
		ORDER BY ord`,
		t.ID, t.PostedAt, accountIDs, sides, amounts, currencies, balances, versions); err != nil {
		return mapError(err)
	}

	for _, a := range accounts {
		entries := int64(0)
		for _, e := range t.Entries {
			if e.AccountID == a.ID {
				entries++
			}
		}
		tag, err := tx.Exec(ctx, `
			UPDATE gpf_ledger_accounts SET balance = $2, version = $3, updated_at = $4
			WHERE id = $1 AND version = $5`,
			a.ID, a.Balance.Minor(), a.Version, a.UpdatedAt, a.Version-entries)
		if err != nil {
			return mapError(err)
		}
		if tag.RowsAffected() != 1 {
			// version mismatch -> account wasn't locked in this tx (caller bug)
			return errs.New("ledger.concurrent_update", "account "+a.ID+" changed concurrently; lock accounts in the same transaction")
		}
	}
	return nil
}

// SetStatus updates an account's status.
func (Store) SetStatus(ctx context.Context, tx pg.DBTX, accountID string, s ledger.Status, now time.Time) error {
	tag, err := tx.Exec(ctx, `UPDATE gpf_ledger_accounts SET status = $2, updated_at = $3 WHERE id = $1`,
		accountID, string(s), now)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return ledger.ErrAccountNotFound.With("account " + accountID + " not found")
	}
	return nil
}

// LockTransaction locks the transaction row, then reads it in a new statement:
// under read committed the second statement sees reversals committed while waiting.
func (s Store) LockTransaction(ctx context.Context, tx pg.DBTX, id string) (ledger.Transaction, error) {
	var locked string
	err := tx.QueryRow(ctx, `SELECT id::text FROM gpf_ledger_transactions WHERE id = $1 FOR UPDATE`, validUUID(id)).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ledger.Transaction{}, ledger.ErrTransactionNotFound.With("transaction " + id + " not found")
	}
	if err != nil {
		return ledger.Transaction{}, mapError(err)
	}
	return s.Transaction(ctx, tx, locked)
}

// Wallet returns a wallet.
func (Store) Wallet(ctx context.Context, db pg.DBTX, id string) (ledger.Wallet, error) {
	var w ledger.Wallet
	var meta []byte
	err := db.QueryRow(ctx, `SELECT id::text, owner_id, metadata, created_at FROM gpf_ledger_wallets WHERE id = $1`,
		validUUID(id)).Scan(&w.ID, &w.OwnerID, &meta, &w.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, ledger.ErrWalletNotFound.With("wallet " + id + " not found")
	}
	if err != nil {
		return w, mapError(err)
	}
	w.Metadata, err = parseMetadata(meta)
	return w, err
}

// Account returns an account.
func (s Store) Account(ctx context.Context, db pg.DBTX, id string) (ledger.Account, error) {
	return s.oneAccount(ctx, db, `id = $1`, validUUID(id), id)
}

// AccountByCode returns the account with the code.
func (s Store) AccountByCode(ctx context.Context, db pg.DBTX, code string) (ledger.Account, error) {
	return s.oneAccount(ctx, db, `code = $1`, code, code)
}

func (Store) oneAccount(ctx context.Context, db pg.DBTX, where string, arg any, label string) (ledger.Account, error) {
	rows, err := db.Query(ctx, `SELECT `+accountColumns+` FROM gpf_ledger_accounts WHERE `+where, arg)
	if err != nil {
		return ledger.Account{}, mapError(err)
	}
	accs, err := collectAccounts(rows)
	if err != nil {
		return ledger.Account{}, err
	}
	if len(accs) == 0 {
		return ledger.Account{}, ledger.ErrAccountNotFound.With("account " + label + " not found")
	}
	return accs[0], nil
}

// WalletAccounts returns the wallet's accounts ordered by currency.
func (Store) WalletAccounts(ctx context.Context, db pg.DBTX, walletID string) ([]ledger.Account, error) {
	rows, err := db.Query(ctx, `SELECT `+accountColumns+` FROM gpf_ledger_accounts WHERE wallet_id = $1 ORDER BY currency`,
		validUUID(walletID))
	if err != nil {
		return nil, mapError(err)
	}
	return collectAccounts(rows)
}

// Transaction returns a transaction with its entries.
func (s Store) Transaction(ctx context.Context, db pg.DBTX, id string) (ledger.Transaction, error) {
	return s.oneTransaction(ctx, db, `id = $1`, validUUID(id), id)
}

// TransactionByExternalID returns the transaction with the external ID.
func (s Store) TransactionByExternalID(ctx context.Context, db pg.DBTX, externalID string) (ledger.Transaction, error) {
	return s.oneTransaction(ctx, db, `external_id = $1`, externalID, externalID)
}

func (Store) oneTransaction(ctx context.Context, db pg.DBTX, where string, arg any, label string) (ledger.Transaction, error) {
	var t ledger.Transaction
	var meta []byte
	err := db.QueryRow(ctx, `
		SELECT t.id::text, COALESCE(t.external_id, ''), t.description, COALESCE(t.reversal_of::text, ''),
			COALESCE((SELECT r.id::text FROM gpf_ledger_transactions r WHERE r.reversal_of = t.id), ''),
			t.metadata, t.effective_at, t.posted_at
		FROM gpf_ledger_transactions t WHERE t.`+where, arg).
		Scan(&t.ID, &t.ExternalID, &t.Description, &t.ReversalOf, &t.ReversedBy, &meta, &t.EffectiveAt, &t.PostedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ledger.ErrTransactionNotFound.With("transaction " + label + " not found")
	}
	if err != nil {
		return t, mapError(err)
	}
	if t.Metadata, err = parseMetadata(meta); err != nil {
		return t, err
	}
	rows, err := db.Query(ctx, `SELECT `+entryColumns+` FROM gpf_ledger_entries WHERE transaction_id = $1 ORDER BY id`, t.ID)
	if err != nil {
		return t, mapError(err)
	}
	t.Entries, err = collectEntries(rows)
	return t, err
}

const entryColumns = `id, transaction_id::text, account_id::text, side, amount, currency, balance_after, account_version, posted_at`

// Entries returns entries of an account after a version, oldest first.
func (Store) Entries(ctx context.Context, db pg.DBTX, accountID string, after int64, limit int) ([]ledger.Entry, error) {
	rows, err := db.Query(ctx, `SELECT `+entryColumns+` FROM gpf_ledger_entries
		WHERE account_id = $1 AND account_version > $2 ORDER BY account_version LIMIT $3`,
		validUUID(accountID), after, limit)
	if err != nil {
		return nil, mapError(err)
	}
	return collectEntries(rows)
}

// Check compares balances and versions with entries, and finds unbalanced transactions.
func (Store) Check(ctx context.Context, db pg.DBTX) (ledger.Report, error) {
	var r ledger.Report
	rows, err := db.Query(ctx, `
		SELECT a.id::text, a.balance, a.version,
			COALESCE(SUM(CASE WHEN e.side = a.normal_side THEN e.amount ELSE -e.amount END), 0)::text,
			count(e.id)
		FROM gpf_ledger_accounts a
		LEFT JOIN gpf_ledger_entries e ON e.account_id = a.id
		GROUP BY a.id
		HAVING a.balance <> COALESCE(SUM(CASE WHEN e.side = a.normal_side THEN e.amount ELSE -e.amount END), 0)
		    OR a.version <> count(e.id)
		ORDER BY a.id`)
	if err != nil {
		return r, mapError(err)
	}
	for rows.Next() {
		var m ledger.AccountMismatch
		var sum string
		if err := rows.Scan(&m.AccountID, &m.Balance, &m.Version, &sum, &m.EntryCount); err != nil {
			rows.Close()
			return r, err
		}
		m.EntriesSum, _ = new(big.Int).SetString(sum, 10)
		r.Accounts = append(r.Accounts, m)
	}
	if err := rows.Err(); err != nil {
		return r, mapError(err)
	}

	rows, err = db.Query(ctx, `
		SELECT transaction_id::text FROM gpf_ledger_entries
		GROUP BY transaction_id, currency
		HAVING SUM(CASE WHEN side = 'debit' THEN amount::numeric ELSE -amount::numeric END) <> 0
		UNION
		SELECT t.id::text FROM gpf_ledger_transactions t
		WHERE (SELECT count(*) FROM gpf_ledger_entries e WHERE e.transaction_id = t.id) < 2
		ORDER BY 1`)
	if err != nil {
		return r, mapError(err)
	}
	r.Transactions, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return r, mapError(err)
}

func collectAccounts(rows pgx.Rows) ([]ledger.Account, error) {
	defer rows.Close()
	var out []ledger.Account
	for rows.Next() {
		var a ledger.Account
		var currency, side, status string
		var balance int64
		var meta []byte
		if err := rows.Scan(&a.ID, &a.WalletID, &a.Code, &currency, &side, &a.AllowNegative, &status,
			&balance, &a.Version, &meta, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		c, err := money.ParseCurrency(currency)
		if err != nil {
			return nil, err
		}
		a.Balance = money.New(balance, c)
		a.NormalSide, a.Status = ledger.Side(side), ledger.Status(status)
		if a.Metadata, err = parseMetadata(meta); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, mapError(rows.Err())
}

func collectEntries(rows pgx.Rows) ([]ledger.Entry, error) {
	defer rows.Close()
	var out []ledger.Entry
	for rows.Next() {
		var e ledger.Entry
		var side, currency string
		var amount, balance int64
		if err := rows.Scan(&e.ID, &e.TransactionID, &e.AccountID, &side, &amount, &currency, &balance,
			&e.AccountVersion, &e.PostedAt); err != nil {
			return nil, err
		}
		c, err := money.ParseCurrency(currency)
		if err != nil {
			return nil, err
		}
		e.Side, e.Amount, e.BalanceAfter = ledger.Side(side), money.New(amount, c), money.New(balance, c)
		out = append(out, e)
	}
	return out, mapError(rows.Err())
}

// mapError translates constraint violations to ledger codes.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	err = pg.MapError(err)
	switch pg.Constraint(err) {
	case "gpf_ledger_accounts_code_key", "gpf_ledger_accounts_wallet_currency_key", "gpf_ledger_accounts_pkey":
		return errs.Wrap(ledger.ErrDuplicateAccount.Code, ledger.ErrDuplicateAccount.Message, err)
	case "gpf_ledger_accounts_wallet_id_fkey":
		return errs.Wrap(ledger.ErrWalletNotFound.Code, ledger.ErrWalletNotFound.Message, err)
	case "gpf_ledger_transactions_external_id_key":
		return errs.Wrap(ledger.ErrDuplicateExternalID.Code, ledger.ErrDuplicateExternalID.Message, err)
	case "gpf_ledger_transactions_reversal_of_key":
		return errs.Wrap(ledger.ErrAlreadyReversed.Code, ledger.ErrAlreadyReversed.Message, err)
	case "gpf_ledger_accounts_negative_check":
		return errs.Wrap(ledger.ErrInsufficientFunds.Code, ledger.ErrInsufficientFunds.Message, err)
	}
	return err
}

func metadata(m map[string]string) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

func parseMetadata(b []byte) (map[string]string, error) {
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, nil
	}
	return m, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// validUUID maps malformed IDs to the nil UUID so lookups return "not found"
// instead of a cast error.
func validUUID(s string) string {
	if len(s) != 36 {
		return "00000000-0000-0000-0000-000000000000"
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return "00000000-0000-0000-0000-000000000000"
			}
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
		default:
			return "00000000-0000-0000-0000-000000000000"
		}
	}
	return s
}

func validUUIDs(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = validUUID(id)
	}
	return out
}
