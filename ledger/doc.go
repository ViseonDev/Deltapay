// Package ledger is a double-entry ledger: wallets, accounts, balanced
// multi-leg transactions and reversals.
//
// Rules:
//
//   - A transaction has two or more postings; per currency, debits equal credits.
//   - An account holds one currency; a wallet groups one owner's accounts.
//   - Balances are stored and updated under row locks taken in account ID order.
//   - Entries are never updated or deleted; mistakes are reversed.
//   - Accounts reject negative balances unless AllowNegative is set.
//   - Each account has a normal side that defines the sign of its balance.
//   - Frozen accounts can receive but not send; closed accounts do neither.
//
// Every write takes a pg.DBTX, so the caller can commit ledger postings together
// with idempotency records and outbox events.
package ledger
