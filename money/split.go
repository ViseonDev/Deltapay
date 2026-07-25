package money

import (
	"math/big"
	"strconv"
)

// Split divides a into n parts; the remainder goes one unit at a time from the first part.
// The parts always sum to a and differ by at most one minor unit.
func (a Amount) Split(n int) ([]Amount, error) {
	if n <= 0 {
		return nil, ErrInvalidSplit.With("split into " + strconv.Itoa(n) + " parts")
	}
	q, r := a.minor/int64(n), a.minor%int64(n) // r has the sign of a
	unit := int64(1)
	if r < 0 {
		unit, r = -1, -r
	}
	parts := make([]Amount, n)
	for i := range parts {
		v := q
		if int64(i) < r {
			v += unit
		}
		parts[i] = Amount{v, a.currency}
	}
	return parts, nil
}

// Allocate divides a by ratios; the leftover goes one unit at a time from the first part.
// A part with ratio 0 gets 0. Ratios must be >= 0 with a positive sum.
func (a Amount) Allocate(ratios ...int64) ([]Amount, error) {
	if len(ratios) == 0 {
		return nil, ErrInvalidSplit.With("no ratios")
	}
	sum := new(big.Int)
	for _, r := range ratios {
		if r < 0 {
			return nil, ErrInvalidSplit.With("negative ratio " + strconv.FormatInt(r, 10))
		}
		sum.Add(sum, big.NewInt(r))
	}
	if sum.Sign() == 0 {
		return nil, ErrInvalidSplit.With("ratios sum to zero")
	}

	total := big.NewInt(a.minor)
	parts := make([]Amount, len(ratios))
	allocated := new(big.Int)
	p := new(big.Int)
	for i, r := range ratios {
		// truncated division so -100/3 behaves like 100/3
		p.Mul(total, big.NewInt(r))
		p.Quo(p, sum)
		allocated.Add(allocated, p)
		parts[i] = Amount{p.Int64(), a.currency}
	}

	// |leftover| < number of non-zero ratios, so it fits in int64.
	left := new(big.Int).Sub(total, allocated).Int64()
	unit := int64(1)
	if left < 0 {
		unit, left = -1, -left
	}
	for i := 0; left > 0; i++ {
		if ratios[i] == 0 {
			continue
		}
		parts[i].minor += unit
		left--
	}
	return parts, nil
}
