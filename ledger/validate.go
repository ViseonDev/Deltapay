package ledger

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
)

// MaxPostings bounds the legs of one transaction.
const MaxPostings = 100

// ValidatePostings checks the posting rules: at least two legs, positive amounts, valid
// sides, and per currency the debits equal the credits. Account existence and
// currencies are checked when posting.
func ValidatePostings(ps []Posting) error {
	if len(ps) < 2 {
		return ErrInvalidTransaction.With("a transaction needs at least 2 postings")
	}
	if len(ps) > MaxPostings {
		return ErrInvalidTransaction.With(fmt.Sprintf("at most %d postings", MaxPostings))
	}
	// big.Int, many large legs can overflow int64 before we compare
	net := map[string]*big.Int{}
	for i, p := range ps {
		if p.AccountID == "" {
			return ErrInvalidTransaction.With(fmt.Sprintf("posting %d: account ID is required", i))
		}
		if !p.Side.Valid() {
			return ErrInvalidTransaction.With(fmt.Sprintf("posting %d: invalid side %q", i, p.Side))
		}
		if p.Amount.Currency().IsZero() {
			return ErrInvalidTransaction.With(fmt.Sprintf("posting %d: currency is required", i))
		}
		if !p.Amount.IsPositive() {
			return ErrInvalidTransaction.With(fmt.Sprintf("posting %d: amount must be positive, got %s", i, p.Amount))
		}
		code := p.Amount.Currency().Code()
		if net[code] == nil {
			net[code] = new(big.Int)
		}
		v := big.NewInt(p.Amount.Minor())
		if p.Side == Debit {
			net[code].Add(net[code], v)
		} else {
			net[code].Sub(net[code], v)
		}
	}
	var off []string
	for code, n := range net {
		if n.Sign() != 0 {
			off = append(off, fmt.Sprintf("%s off by %s minor units", code, n))
		}
	}
	if len(off) > 0 {
		sort.Strings(off)
		return ErrUnbalanced.With("debits and credits differ: " + strings.Join(off, ", "))
	}
	return nil
}
