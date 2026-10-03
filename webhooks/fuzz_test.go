package webhooks

import (
	"testing"
	"time"
)

// Parse must never panic, and anything it accepts round-trips through Verify
// consistently (no signature verifies against a different body).
func FuzzParse(f *testing.F) {
	f.Add(Sign([]byte("k"), time.Unix(1_760_000_000, 0), []byte("{}")))
	f.Add("t=1,v1=00")
	f.Add("t=,v1=")
	f.Add(",,,")
	f.Fuzz(func(t *testing.T, header string) {
		sig, err := Parse(header)
		if err != nil {
			return
		}
		if sig.Timestamp <= 0 || len(sig.V1) == 0 {
			t.Fatalf("accepted incomplete signature %q", header)
		}
		at := time.Unix(sig.Timestamp, 0)
		if Verify([][]byte{[]byte("k")}, header, []byte("{}"), at, time.Minute) == nil &&
			Verify([][]byte{[]byte("k")}, header, []byte("{ }"), at, time.Minute) == nil {
			t.Fatalf("same signature valid for two bodies: %q", header)
		}
	})
}
