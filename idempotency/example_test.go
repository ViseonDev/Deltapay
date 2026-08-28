package idempotency_test

import (
	"context"
	"net/http"

	"github.com/ViseonDev/GoPaymentFramework/idempotency"
	idempg "github.com/ViseonDev/GoPaymentFramework/idempotency/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func ExampleGuard_Middleware() {
	ctx := context.Background()
	db, err := pgxpool.New(ctx, "postgres://localhost/app")
	if err != nil {
		panic(err)
	}
	guard := idempotency.New(idempg.New())

	createTransfer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tx, _ := idempotency.TxFrom(r.Context())
		// Business writes go through tx: they commit with the stored response.
		_, _ = tx.Exec(r.Context(), `INSERT INTO transfers ...`)
		w.WriteHeader(http.StatusCreated)
	})

	merchant := func(r *http.Request) (string, error) { return r.Header.Get("X-Merchant-Id"), nil }
	mux := http.NewServeMux()
	mux.Handle("POST /transfers", guard.Middleware(db, merchant, idempotency.RequireKey())(createTransfer))
	_ = http.ListenAndServe(":8080", mux)
}
