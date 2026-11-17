package recon

import (
	"testing"

	"github.com/ViseonDev/Deltapay/money"
	"pgregory.net/rapid"
)

func genLines(t *rapid.T, label string) []Line {
	n := rapid.IntRange(0, 30).Draw(t, label+"_n")
	out := make([]Line, n)
	for i := range out {
		// Few keys and amounts so collisions, duplicates and mismatches are common.
		out[i] = Line{
			Key:    rapid.SampledFrom([]string{"a", "b", "c", "d", "e", "f"}).Draw(t, label+"_key"),
			Amount: money.New(rapid.Int64Range(1, 3).Draw(t, label+"_amt"), rapid.SampledFrom([]money.Currency{money.EUR, money.USD}).Draw(t, label+"_cur")),
		}
	}
	return out
}

// TestMatchPartition: every line of both sides ends up in exactly one item,
// and each status has the shape it promises.
func TestMatchPartition(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		expected, reported := genLines(t, "exp"), genLines(t, "rep")
		res := Match(expected, reported, Options{})

		seenE := make([]int, len(expected))
		seenR := make([]int, len(reported))
		index := func(ls []Line, l *Line) int {
			for i := range ls {
				if &ls[i] == l {
					return i
				}
			}
			t.Fatalf("item points outside the input")
			return -1
		}
		for _, it := range res.Items {
			if it.Expected != nil {
				seenE[index(expected, it.Expected)]++
			}
			if it.Reported != nil {
				seenR[index(reported, it.Reported)]++
			}
			switch it.Status {
			case Matched:
				if it.Expected == nil || it.Reported == nil || it.Expected.Key != it.Reported.Key || it.Expected.Amount != it.Reported.Amount {
					t.Fatalf("bad match %+v", it)
				}
			case Mismatched:
				if it.Expected == nil || it.Reported == nil || it.Expected.Key != it.Reported.Key || it.Expected.Amount == it.Reported.Amount {
					t.Fatalf("bad mismatch %+v", it)
				}
			case Missing:
				if it.Reported != nil {
					t.Fatalf("missing with report %+v", it)
				}
				for _, r := range reported {
					if r.Key == it.Expected.Key {
						t.Fatalf("missing %q but reported", r.Key)
					}
				}
			case Unexpected:
				if it.Expected != nil {
					t.Fatalf("unexpected with expected %+v", it)
				}
				for _, e := range expected {
					if e.Key == it.Reported.Key {
						t.Fatalf("unexpected %q but expected", e.Key)
					}
				}
			case Duplicate:
				if (it.Expected == nil) == (it.Reported == nil) {
					t.Fatalf("duplicate must hold one side %+v", it)
				}
			}
		}
		for i, n := range seenE {
			if n != 1 {
				t.Fatalf("expected[%d] in %d items", i, n)
			}
		}
		for i, n := range seenR {
			if n != 1 {
				t.Fatalf("reported[%d] in %d items", i, n)
			}
		}
	})
}

// TestMatchSelfIsClean: a report identical to the expectations (unique keys) matches fully.
func TestMatchSelfIsClean(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		keys := rapid.SliceOfDistinct(rapid.StringMatching(`[a-z0-9]{1,8}`), rapid.ID).Draw(t, "keys")
		lines := make([]Line, len(keys))
		for i, k := range keys {
			lines[i] = Line{Key: k, Amount: money.New(rapid.Int64Range(-1e6, 1e6).Draw(t, "amt"), money.EUR)}
		}
		shuffled := rapid.Permutation(lines).Draw(t, "perm")
		if res := Match(lines, shuffled, Options{}); !res.Clean() || len(res.Items) != len(lines) {
			t.Fatalf("not clean: %+v", res.Items)
		}
	})
}
