package ledger_test

import (
	"context"
	"fmt"
	"os"

	"github.com/ViseonDev/GoPaymentFramework/ledger"
	ledgerpg "github.com/ViseonDev/GoPaymentFramework/ledger/postgres"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A card payment split between merchant, platform fee and VAT.
func Example() {
	ctx := context.Background()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		panic(err)
	}
	l := ledger.New(ledgerpg.New())

	err = pg.WithTx(ctx, db, func(tx pgx.Tx) error {
		psp, err := l.CreateAccount(ctx, tx, ledger.AccountInput{
			Code: "psp_receivable:EUR", Currency: money.EUR,
			NormalSide: ledger.Debit, AllowNegative: true, // the PSP owes us; may go negative on refunds
		})
		if err != nil {
			return err
		}
		merchant, _ := l.CreateAccount(ctx, tx, ledger.AccountInput{Currency: money.EUR})
		fees, _ := l.CreateAccount(ctx, tx, ledger.AccountInput{Code: "fee_revenue:EUR", Currency: money.EUR})
		vat, _ := l.CreateAccount(ctx, tx, ledger.AccountInput{Code: "vat_payable:EUR", Currency: money.EUR})

		total := money.MustParse("100.00", money.EUR)
		parts, _ := total.Allocate(9700, 250, 50)
		_, err = l.Post(ctx, tx, ledger.PostInput{
			ExternalID:  "pi_3Q0abc",
			Description: "order 1042",
			Postings: []ledger.Posting{
				ledger.DebitOf(psp.ID, total),
				ledger.CreditOf(merchant.ID, parts[0]),
				ledger.CreditOf(fees.ID, parts[1]),
				ledger.CreditOf(vat.ID, parts[2]),
			},
		})
		return err
	})
	if err != nil {
		panic(err)
	}

	report, _ := l.Check(ctx, db)
	fmt.Println("consistent:", report.OK())
}
