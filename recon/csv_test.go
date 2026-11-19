package recon

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/money"
)

func TestParseCSV(t *testing.T) {
	in := "\ufeffid,type,amount,currency,created,extra\n" +
		"txn_1,charge,\"1,234.50\",eur,2026-11-18,x\n" +
		"\n" +
		"txn_2,refund,(10.00),EUR,2026-11-19,y\n" +
		"po_1,payout,-1224.50,EUR,2026-11-20,z\n" +
		"txn_3,charge,1500,JPY,2026-11-20,\n"
	lines, err := ParseCSV(strings.NewReader(in), CSVConfig{
		Name: "stripe.csv", KeyColumn: "id", AmountColumn: "amount", CurrencyColumn: "currency",
		DateColumn: "created", TypeColumn: "type",
		Skip: func(row map[string]string) bool { return row["type"] == "payout" },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Line{
		{Key: "txn_1", Type: "charge", Amount: money.MustParse("1234.50", money.EUR), Date: time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC), Source: "stripe.csv:2"},
		{Key: "txn_2", Type: "refund", Amount: money.MustParse("-10.00", money.EUR), Date: time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC), Source: "stripe.csv:4"},
		{Key: "txn_3", Type: "charge", Amount: money.MustParse("1500", money.JPY), Date: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Source: "stripe.csv:6"},
	}
	if len(lines) != len(want) {
		t.Fatalf("%d lines: %+v", len(lines), lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d: %+v, want %+v", i, lines[i], want[i])
		}
	}
}

func TestParseCSVEuropean(t *testing.T) {
	in := "Referenz;Betrag;Datum\nR-1;1.234,56;18.11.2026 23:30\n"
	berlin, _ := time.LoadLocation("Europe/Berlin")
	lines, err := ParseCSV(strings.NewReader(in), CSVConfig{Comma: ';', KeyColumn: "Referenz", AmountColumn: "Betrag",
		DateColumn: "Datum", Currency: money.EUR, DecimalComma: true, DateLayout: "02.01.2006 15:04", Location: berlin})
	if err != nil {
		t.Fatal(err)
	}
	if lines[0].Amount != money.MustParse("1234.56", money.EUR) || !lines[0].Date.Equal(time.Date(2026, 11, 18, 22, 30, 0, 0, time.UTC)) {
		t.Fatalf("%+v", lines[0])
	}
}

func TestParseCSVMinorUnits(t *testing.T) {
	lines, err := ParseCSV(strings.NewReader("ref,amount_minor\na,1050\n"), CSVConfig{KeyColumn: "ref", AmountColumn: "amount_minor", Currency: money.EUR, AmountMinor: true})
	if err != nil || lines[0].Amount != money.MustParse("10.50", money.EUR) {
		t.Fatalf("%+v %v", lines, err)
	}
}

func TestParseCSVErrors(t *testing.T) {
	base := CSVConfig{Name: "r.csv", KeyColumn: "id", AmountColumn: "amount", Currency: money.EUR}
	cases := map[string]string{
		"id,amount\n,1.00\n":            "r.csv:2: empty key",
		"id,amount\na,1.001\n":          `r.csv:2: amount "1.001" is not a EUR amount`,
		"id,amount\na,ten\n":            `r.csv:2: amount "ten" is not a EUR amount`,
		"id\na\n":                       `r.csv: missing column "amount"`,
		"":                              "r.csv:1: cannot read CSV",
		"id,amount\na,\"1.00\nb,2.00\n": "cannot read CSV",
	}
	for in, want := range cases {
		_, err := ParseCSV(strings.NewReader(in), base)
		if !errors.Is(err, ErrInvalidReport) || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
	if _, err := ParseCSV(strings.NewReader("id,amount\n"), CSVConfig{KeyColumn: "id", AmountColumn: "amount"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("no currency: %v", err)
	}
	cfg := base
	cfg.MaxLines = 1
	if _, err := ParseCSV(strings.NewReader("id,amount\na,1\nb,2\n"), cfg); !errors.Is(err, ErrInvalidReport) {
		t.Errorf("max lines: %v", err)
	}
}
