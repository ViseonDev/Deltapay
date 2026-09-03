package ledger

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/money"
)

// apply computes the effect of postings on locked accounts. It returns the
// touched accounts with new balances and versions (sorted by ID) and one entry
// per posting. Policies are checked on the final balance of each account.
func apply(accounts map[string]Account, ps []Posting, txID string, now time.Time) ([]Account, []Entry, error) {
	touched := map[string]Account{}
	entries := make([]Entry, 0, len(ps))
	for _, p := range ps {
		acc, ok := touched[p.AccountID]
		if !ok {
			if acc, ok = accounts[p.AccountID]; !ok {
				return nil, nil, ErrAccountNotFound.With("account " + p.AccountID + " not found")
			}
		}
		if acc.Currency() != p.Amount.Currency() {
			return nil, nil, ErrCurrencyMismatch.With(fmt.Sprintf("account %s is %s, posting is %s",
				acc.ID, acc.Currency(), p.Amount.Currency()))
		}
		increases := p.Side == acc.NormalSide
		switch {
		case acc.Status == Closed:
			return nil, nil, ErrAccountClosed.With("account " + acc.ID + " is closed")
		case acc.Status == Frozen && !increases:
			return nil, nil, ErrAccountFrozen.With("account " + acc.ID + " is frozen")
		}

		var err error
		if increases {
			acc.Balance, err = acc.Balance.Add(p.Amount)
		} else {
			acc.Balance, err = acc.Balance.Sub(p.Amount)
		}
		if err != nil {
			if errors.Is(err, money.ErrOverflow) {
				return nil, nil, errs.Wrap(ErrInvalidTransaction.Code, "balance of account "+acc.ID+" overflows", err)
			}
			return nil, nil, err
		}
		acc.Version++
		acc.UpdatedAt = now
		touched[acc.ID] = acc
		entries = append(entries, Entry{
			TransactionID:  txID,
			AccountID:      acc.ID,
			Side:           p.Side,
			Amount:         p.Amount,
			BalanceAfter:   acc.Balance,
			AccountVersion: acc.Version,
			PostedAt:       now,
		})
	}

	out := make([]Account, 0, len(touched))
	for _, acc := range touched {
		if !acc.AllowNegative && acc.Balance.IsNegative() {
			return nil, nil, ErrInsufficientFunds.With(fmt.Sprintf("account %s would have balance %s", acc.ID, acc.Balance))
		}
		out = append(out, acc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, entries, nil
}

// accountIDs returns the distinct account IDs of ps in ascending order: the lock order.
func accountIDs(ps []Posting) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		if !seen[p.AccountID] {
			seen[p.AccountID] = true
			ids = append(ids, p.AccountID)
		}
	}
	sort.Strings(ids)
	return ids
}
