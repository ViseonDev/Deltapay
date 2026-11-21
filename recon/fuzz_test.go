package recon

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
)

var fuzzCfg = CSVConfig{KeyColumn: "id", AmountColumn: "amount", CurrencyColumn: "currency", DateColumn: "date"}

// FuzzParseCSV: the parser never panics, and what it accepts survives a
// write and re-read unchanged.
func FuzzParseCSV(f *testing.F) {
	f.Add("id,amount,currency,date\na,1.00,EUR,2026-11-21\nb,\"(2,000.5)\",usd,2026-11-22\n")
	f.Add("\ufeffid,amount,currency,date\nx,-0,JPY,2026-01-01\n\n")
	f.Add("id,amount,currency,date\na,1.001,KWD,2026-11-21\n")
	f.Add("id,amount\n\"unterminated\n")
	f.Fuzz(func(t *testing.T, in string) {
		lines, err := ParseCSV(strings.NewReader(in), fuzzCfg)
		if err != nil {
			return
		}
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"id", "amount", "currency", "date"})
		for _, l := range lines {
			if l.Key == "" || l.Amount.Currency().IsZero() {
				t.Fatalf("accepted bad line %+v", l)
			}
			_ = w.Write([]string{l.Key, l.Amount.Decimal(), l.Amount.Currency().Code(), l.Date.Format("2006-01-02")})
		}
		w.Flush()
		again, err := ParseCSV(&buf, fuzzCfg)
		if err != nil {
			t.Fatalf("re-read: %v\n%s", err, buf.String())
		}
		if len(again) != len(lines) {
			t.Fatalf("%d lines, re-read %d", len(lines), len(again))
		}
		for i := range lines {
			a, b := lines[i], again[i]
			if a.Key != b.Key || a.Amount != b.Amount || !a.Date.Equal(b.Date) {
				t.Fatalf("line %d: %+v became %+v", i, a, b)
			}
		}
	})
}
