package recon_test

import (
	"fmt"
	"strings"
	"time"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/recon"
)

func Example() {
	// What the ledger says should have settled, keyed by provider charge ID.
	expected := []recon.Line{
		{Key: "ch_1", Amount: money.MustParse("49.90", money.EUR)},
		{Key: "ch_2", Amount: money.MustParse("12.00", money.EUR)},
		{Key: "ch_3", Amount: money.MustParse("5.00", money.EUR)},
	}
	report := `charge_id;gross;currency;settled
ch_1;49,90;EUR;23.11.2026
ch_2;11,50;EUR;23.11.2026
ch_9;1,00;EUR;24.11.2026
`
	reported, err := recon.ParseCSV(strings.NewReader(report), recon.CSVConfig{
		Name: "settlement.csv", Comma: ';', DecimalComma: true, DateLayout: "02.01.2006",
		KeyColumn: "charge_id", AmountColumn: "gross", CurrencyColumn: "currency", DateColumn: "settled",
	})
	if err != nil {
		panic(err)
	}
	res := recon.Match(expected, reported, recon.Options{MaxDateSkew: 72 * time.Hour})
	for _, it := range res.Items {
		key := ""
		if it.Expected != nil {
			key = it.Expected.Key
		} else {
			key = it.Reported.Key
		}
		fmt.Println(strings.TrimSpace(fmt.Sprint(key, " ", it.Status, " ", it.Detail)))
	}
	// Output:
	// ch_1 matched
	// ch_2 mismatched amount 12.00 EUR, reported 11.50 EUR
	// ch_3 missing
	// ch_9 unexpected
}
