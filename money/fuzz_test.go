package money

import (
	"math/big"
	"strings"
	"testing"
)

// Invariant: parts always sum to the total, never lose or create money.
func FuzzAllocateSumsToTotal(f *testing.F) {
	f.Add(int64(100), int64(1), int64(1), int64(1))
	f.Add(int64(-101), int64(70), int64(30), int64(0))
	f.Add(int64(9223372036854775807), int64(3), int64(2), int64(1))
	f.Fuzz(func(t *testing.T, total, r1, r2, r3 int64) {
		if r1 < 0 || r2 < 0 || r3 < 0 || r1|r2|r3 == 0 {
			t.Skip()
		}
		parts, err := New(total, EUR).Allocate(r1, r2, r3)
		if err != nil {
			t.Fatal(err)
		}
		sum := new(big.Int)
		for _, p := range parts {
			sum.Add(sum, big.NewInt(p.Minor()))
		}
		if sum.Cmp(big.NewInt(total)) != 0 {
			t.Fatalf("sum %s != total %d (parts %v)", sum, total, parts)
		}
	})
}

// Invariant: Split parts differ by at most one minor unit.
func FuzzSplitIsFair(f *testing.F) {
	f.Add(int64(100), uint8(3))
	f.Fuzz(func(t *testing.T, total int64, n uint8) {
		if n == 0 {
			t.Skip()
		}
		parts, err := New(total, EUR).Split(int(n))
		if err != nil {
			t.Fatal(err)
		}
		lo, hi := parts[0].Minor(), parts[0].Minor()
		for _, p := range parts {
			lo, hi = min(lo, p.Minor()), max(hi, p.Minor())
		}
		if hi-lo > 1 {
			t.Fatalf("unfair split %v", parts)
		}
	})
}

// Invariant: Parse(String()) round-trips.
func FuzzParseRoundTrip(f *testing.F) {
	f.Add(int64(1050))
	f.Add(int64(-5))
	f.Fuzz(func(t *testing.T, v int64) {
		for _, c := range []Currency{EUR, JPY, KWD} {
			a := New(v, c)
			got, err := Parse(strings.Fields(a.String())[0], c)
			if err != nil || got != a {
				t.Fatalf("round trip %v -> %v, %v", a, got, err)
			}
		}
	})
}
