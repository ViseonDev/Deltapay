// Package recon reconciles what you expected to happen (your ledger or
// payment records) against what a provider or bank reports.
//
// [Match] puts every line of both sides into exactly one [Item]:
//
//	matched      same key, same amount
//	mismatched   same key, different amount, currency or date
//	missing      expected but absent from the report
//	unexpected   reported but never expected
//	duplicate    a key seen again on the same side
//
// Reports are read with [ParseCSV]; results are stored by recon/postgres.
package recon

import (
	"fmt"
	"time"

	"github.com/ViseonDev/Deltapay/money"
)

// Line is one movement on either side.
type Line struct {
	Key    string // what the two sides share: usually your payment reference or the provider's ID
	Amount money.Amount
	Date   time.Time
	Type   string // optional, e.g. "payment", "refund", "fee"
	Source string // where the line came from, e.g. "stripe-2026-11.csv:42"
}

// Status classifies an Item.
type Status string

// Statuses.
const (
	Matched    Status = "matched"
	Mismatched Status = "mismatched"
	Missing    Status = "missing"
	Unexpected Status = "unexpected"
	Duplicate  Status = "duplicate"
)

// Item is one outcome. Expected, Reported or both are set depending on Status.
type Item struct {
	Status   Status
	Expected *Line
	Reported *Line
	Detail   string // why a pair is mismatched
}

// Options tunes Match.
type Options struct {
	// MaxDateSkew, when positive, makes a pair whose dates differ by more a
	// mismatch. Settlement reports often trail by a day or two.
	MaxDateSkew time.Duration
}

// Result is the outcome of Match.
type Result struct {
	Items []Item
}

// Count returns the number of items with status s.
func (r Result) Count(s Status) int {
	n := 0
	for _, it := range r.Items {
		if it.Status == s {
			n++
		}
	}
	return n
}

// Clean reports whether every line matched.
func (r Result) Clean() bool { return r.Count(Matched) == len(r.Items) }

// Match reconciles expected against reported. Items come out in a stable
// order: expected lines in input order, then unpaired reported lines.
func Match(expected, reported []Line, opt Options) Result {
	byKey := map[string][]int{}
	for i, l := range reported {
		byKey[l.Key] = append(byKey[l.Key], i)
	}
	used := make([]bool, len(reported))
	seen := map[string]bool{}
	var items []Item

	for i := range expected {
		e := &expected[i]
		if seen[e.Key] {
			items = append(items, Item{Status: Duplicate, Expected: e, Detail: "key repeated in expected lines"})
			continue
		}
		seen[e.Key] = true
		cands := byKey[e.Key]
		if len(cands) == 0 {
			items = append(items, Item{Status: Missing, Expected: e})
			continue
		}
		// several lines with the same key: take the exact one if there is one
		pick := cands[0]
		for _, j := range cands {
			if diff(*e, reported[j], opt) == "" {
				pick = j
				break
			}
		}
		used[pick] = true
		r := &reported[pick]
		if d := diff(*e, *r, opt); d != "" {
			items = append(items, Item{Status: Mismatched, Expected: e, Reported: r, Detail: d})
		} else {
			items = append(items, Item{Status: Matched, Expected: e, Reported: r})
		}
		for _, j := range cands {
			if j != pick {
				used[j] = true
				items = append(items, Item{Status: Duplicate, Reported: &reported[j], Detail: "key repeated in report"})
			}
		}
	}
	for j := range reported {
		if !used[j] {
			used[j] = true
			r := &reported[j]
			if seen[r.Key] {
				items = append(items, Item{Status: Duplicate, Reported: r, Detail: "key repeated in report"})
				continue
			}
			seen[r.Key] = true
			items = append(items, Item{Status: Unexpected, Reported: r})
		}
	}
	return Result{Items: items}
}

func diff(e, r Line, opt Options) string {
	if !e.Amount.SameCurrency(r.Amount) {
		return fmt.Sprintf("currency %s, reported %s", e.Amount.Currency(), r.Amount.Currency())
	}
	if e.Amount != r.Amount {
		return fmt.Sprintf("amount %s, reported %s", e.Amount, r.Amount)
	}
	if opt.MaxDateSkew > 0 && !e.Date.IsZero() && !r.Date.IsZero() {
		skew := e.Date.Sub(r.Date)
		if skew < 0 {
			skew = -skew
		}
		if skew > opt.MaxDateSkew {
			return fmt.Sprintf("date %s, reported %s", e.Date.Format(time.DateOnly), r.Date.Format(time.DateOnly))
		}
	}
	return ""
}
