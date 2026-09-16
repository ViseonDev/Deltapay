package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/idempotency"
	idempg "github.com/ViseonDev/GoPaymentFramework/idempotency/postgres"
	"github.com/ViseonDev/GoPaymentFramework/ledger"
	ledgerpg "github.com/ViseonDev/GoPaymentFramework/ledger/postgres"
	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/outbox"
	outboxpg "github.com/ViseonDev/GoPaymentFramework/outbox/postgres"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Currencies accepted for deposits. Each gets a system funding account.
var currencies = []money.Currency{money.EUR, money.USD, money.GBP}

// ClientHeader identifies the API client.
// TODO: take this from auth instead of trusting a header.
const ClientHeader = "X-Client-Id"

// Server is the wallet HTTP API.
type Server struct {
	db     *pgxpool.Pool
	ledger *ledger.Ledger
	outbox *outbox.Outbox
	guard  *idempotency.Guard
	log    *slog.Logger
}

// NewServer wires the API on db.
func NewServer(db *pgxpool.Pool, log *slog.Logger) *Server {
	return &Server{
		db:     db,
		ledger: ledger.New(ledgerpg.New(), ledger.WithLogger(log)),
		outbox: outbox.New(outboxpg.New(), nil),
		guard:  idempotency.New(idempg.New(), idempotency.WithLogger(log)),
		log:    log,
	}
}

// Setup creates the system funding accounts if missing.
func (s *Server) Setup(ctx context.Context) error {
	return pg.WithTx(ctx, s.db, func(tx pgx.Tx) error {
		for _, c := range currencies {
			_, err := s.ledger.AccountByCode(ctx, tx, fundingCode(c))
			if errors.Is(err, ledger.ErrAccountNotFound) {
				_, err = s.ledger.CreateAccount(ctx, tx, ledger.AccountInput{
					Code: fundingCode(c), Currency: c, NormalSide: ledger.Debit, AllowNegative: true,
				})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func fundingCode(c money.Currency) string { return "funding:" + c.Code() }

// Routes returns the HTTP handler. Writes require an Idempotency-Key.
func (s *Server) Routes() http.Handler {
	idem := s.guard.Middleware(s.db, clientID, idempotency.RequireKey())
	mux := http.NewServeMux()
	mux.Handle("POST /v1/wallets", idem(http.HandlerFunc(s.createWallet)))
	mux.Handle("POST /v1/wallets/{id}/accounts", idem(http.HandlerFunc(s.createAccount)))
	mux.Handle("POST /v1/deposits", idem(http.HandlerFunc(s.deposit)))
	mux.Handle("POST /v1/transfers", idem(http.HandlerFunc(s.transfer)))
	mux.Handle("POST /v1/transactions/{id}/reverse", idem(http.HandlerFunc(s.reverse)))
	mux.HandleFunc("GET /v1/wallets/{id}", s.getWallet)
	mux.HandleFunc("GET /v1/accounts/{id}", s.getAccount)
	mux.HandleFunc("GET /v1/accounts/{id}/entries", s.listEntries)
	mux.HandleFunc("GET /v1/transactions/{id}", s.getTransaction)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.db.Ping(r.Context()); err != nil {
			writeError(w, s.log, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func clientID(r *http.Request) (string, error) {
	if id := r.Header.Get(ClientHeader); id != "" {
		return id, nil
	}
	return "", errUnauthenticated
}

var (
	errUnauthenticated = errs.New("api.unauthenticated", "missing "+ClientHeader+" header")
	errForbidden       = errs.New("api.forbidden", "the account does not belong to this client")
	errBadRequest      = errs.New("api.bad_request", "invalid request body")
	errUnsupported     = errs.New("api.unsupported_currency", "currency not supported")
)

// tx returns the request transaction opened by the idempotency middleware.
func tx(r *http.Request) pgx.Tx {
	t, ok := idempotency.TxFrom(r.Context())
	if !ok {
		panic("wallet-api: write handler mounted without idempotency middleware")
	}
	return t
}

func (s *Server) createWallet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Metadata map[string]string `json:"metadata"`
	}
	if !decode(w, r, s.log, &req) {
		return
	}
	owner, _ := clientID(r)
	wallet, err := s.ledger.CreateWallet(r.Context(), tx(r), ledger.WalletInput{OwnerID: owner, Metadata: req.Metadata})
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, walletJSON(wallet, nil))
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Currency string `json:"currency"`
	}
	if !decode(w, r, s.log, &req) {
		return
	}
	ctx, t := r.Context(), tx(r)
	wallet, err := s.ownedWallet(r, t, r.PathValue("id"))
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	c, err := money.ParseCurrency(req.Currency)
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	acc, err := s.ledger.CreateAccount(ctx, t, ledger.AccountInput{WalletID: wallet.ID, Currency: c})
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, accountJSON(acc))
}

type moneyJSON = money.Amount

func (s *Server) deposit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID string    `json:"account_id"`
		Amount    moneyJSON `json:"amount"`
		Reference string    `json:"reference"`
	}
	if !decode(w, r, s.log, &req) {
		return
	}
	ctx, t := r.Context(), tx(r)
	funding, err := s.ledger.AccountByCode(ctx, t, fundingCode(req.Amount.Currency()))
	if errors.Is(err, ledger.ErrAccountNotFound) {
		err = errUnsupported.With(req.Amount.Currency().Code() + " deposits are not supported")
	}
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	if _, err := s.ownedAccount(r, t, req.AccountID); err != nil {
		writeError(w, s.log, err)
		return
	}
	txn, err := s.ledger.Post(ctx, t, ledger.PostInput{
		ExternalID:  req.Reference,
		Description: "deposit",
		Postings: []ledger.Posting{
			ledger.DebitOf(funding.ID, req.Amount),
			ledger.CreditOf(req.AccountID, req.Amount),
		},
	})
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	if err := s.emit(ctx, t, "deposit.completed", txn); err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, transactionJSON(txn))
}

func (s *Server) transfer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From        string    `json:"from_account_id"`
		To          string    `json:"to_account_id"`
		Amount      moneyJSON `json:"amount"`
		Description string    `json:"description"`
	}
	if !decode(w, r, s.log, &req) {
		return
	}
	ctx, t := r.Context(), tx(r)
	if _, err := s.ownedAccount(r, t, req.From); err != nil {
		writeError(w, s.log, err)
		return
	}
	// all three commit together or nothing does
	txn, err := s.ledger.Post(ctx, t, ledger.PostInput{
		Description: req.Description,
		Postings:    []ledger.Posting{ledger.DebitOf(req.From, req.Amount), ledger.CreditOf(req.To, req.Amount)},
	})
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	if err := s.emit(ctx, t, "transfer.completed", txn); err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, transactionJSON(txn))
}

func (s *Server) reverse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, s.log, &req) {
		return
	}
	ctx, t := r.Context(), tx(r)
	orig, err := s.ledger.Transaction(ctx, t, r.PathValue("id"))
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	// only allow moving money out of your own account
	for _, e := range orig.Entries {
		if e.Side == ledger.Debit {
			if _, err := s.ownedAccount(r, t, e.AccountID); err != nil {
				writeError(w, s.log, err)
				return
			}
		}
	}
	rev, err := s.ledger.Reverse(ctx, t, orig.ID, ledger.ReverseInput{Description: req.Reason})
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	if err := s.emit(ctx, t, "transaction.reversed", rev); err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, transactionJSON(rev))
}

func (s *Server) getWallet(w http.ResponseWriter, r *http.Request) {
	wallet, err := s.ownedWallet(r, s.db, r.PathValue("id"))
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	accs, err := s.ledger.WalletAccounts(r.Context(), s.db, wallet.ID)
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, walletJSON(wallet, accs))
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	acc, err := s.ownedAccount(r, s.db, r.PathValue("id"))
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	writeJSON(w, http.StatusOK, accountJSON(acc))
}

func (s *Server) listEntries(w http.ResponseWriter, r *http.Request) {
	acc, err := s.ownedAccount(r, s.db, r.PathValue("id"))
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	entries, err := s.ledger.Entries(r.Context(), s.db, acc.ID, after, limit)
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	out := make([]any, len(entries))
	for i, e := range entries {
		out[i] = entryJSON(e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}

func (s *Server) getTransaction(w http.ResponseWriter, r *http.Request) {
	txn, err := s.ledger.Transaction(r.Context(), s.db, r.PathValue("id"))
	if err != nil {
		writeError(w, s.log, err)
		return
	}
	for _, e := range txn.Entries {
		if _, err := s.ownedAccount(r, s.db, e.AccountID); err == nil {
			writeJSON(w, http.StatusOK, transactionJSON(txn))
			return
		}
	}
	writeError(w, s.log, ledger.ErrTransactionNotFound)
}

// ownedWallet returns the wallet if the client owns it. Others' wallets look not found.
func (s *Server) ownedWallet(r *http.Request, db pg.DBTX, id string) (ledger.Wallet, error) {
	wallet, err := s.ledger.Wallet(r.Context(), db, id)
	if err != nil {
		return wallet, err
	}
	if client, _ := clientID(r); wallet.OwnerID != client {
		return ledger.Wallet{}, ledger.ErrWalletNotFound
	}
	return wallet, nil
}

// ownedAccount returns the account if it sits in a wallet the client owns.
func (s *Server) ownedAccount(r *http.Request, db pg.DBTX, id string) (ledger.Account, error) {
	acc, err := s.ledger.Account(r.Context(), db, id)
	if err != nil {
		return acc, err
	}
	if acc.WalletID == "" {
		return ledger.Account{}, errForbidden
	}
	if _, err := s.ownedWallet(r, db, acc.WalletID); err != nil {
		return ledger.Account{}, errForbidden
	}
	return acc, nil
}

func (s *Server) emit(ctx context.Context, t pgx.Tx, topic string, txn ledger.Transaction) error {
	payload, err := json.Marshal(transactionJSON(txn))
	if err != nil {
		return err
	}
	return s.outbox.Enqueue(ctx, t, outbox.Event{
		Topic: topic, AggregateType: "transaction", AggregateID: txn.ID, Payload: payload,
	})
}

func walletJSON(w ledger.Wallet, accs []ledger.Account) map[string]any {
	out := make([]any, len(accs))
	for i, a := range accs {
		out[i] = accountJSON(a)
	}
	return map[string]any{"id": w.ID, "owner_id": w.OwnerID, "metadata": w.Metadata, "accounts": out, "created_at": w.CreatedAt}
}

func accountJSON(a ledger.Account) map[string]any {
	return map[string]any{
		"id": a.ID, "wallet_id": a.WalletID, "currency": a.Currency().Code(),
		"balance": a.Balance, "status": a.Status, "version": a.Version,
	}
}

func entryJSON(e ledger.Entry) map[string]any {
	return map[string]any{
		"transaction_id": e.TransactionID, "account_id": e.AccountID, "side": e.Side,
		"amount": e.Amount, "balance_after": e.BalanceAfter, "version": e.AccountVersion, "posted_at": e.PostedAt,
	}
}

func transactionJSON(t ledger.Transaction) map[string]any {
	entries := make([]any, len(t.Entries))
	for i, e := range t.Entries {
		entries[i] = entryJSON(e)
	}
	return map[string]any{
		"id": t.ID, "external_id": t.ExternalID, "description": t.Description,
		"reversal_of": t.ReversalOf, "entries": entries, "posted_at": t.PostedAt.Format(time.RFC3339Nano),
	}
}

func decode(w http.ResponseWriter, r *http.Request, log *slog.Logger, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, log, errs.Wrap(errBadRequest.Code, errBadRequest.Message, err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// statusFor maps error codes to HTTP statuses.
func statusFor(code errs.Code) int {
	switch code {
	case errBadRequest.Code, money.ErrInvalidFormat.Code, money.ErrUnknownCurrency.Code,
		ledger.ErrInvalidTransaction.Code, ledger.ErrUnbalanced.Code:
		return http.StatusBadRequest
	case errUnauthenticated.Code:
		return http.StatusUnauthorized
	case errForbidden.Code:
		return http.StatusForbidden
	case ledger.ErrAccountNotFound.Code, ledger.ErrWalletNotFound.Code, ledger.ErrTransactionNotFound.Code:
		return http.StatusNotFound
	case ledger.ErrDuplicateAccount.Code, ledger.ErrDuplicateExternalID.Code, ledger.ErrAlreadyReversed.Code:
		return http.StatusConflict
	case ledger.ErrInsufficientFunds.Code, ledger.ErrCurrencyMismatch.Code, ledger.ErrAccountFrozen.Code,
		ledger.ErrAccountClosed.Code, ledger.ErrCannotReverseReversal.Code, errUnsupported.Code:
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

func writeError(w http.ResponseWriter, log *slog.Logger, err error) {
	code := errs.CodeOf(err)
	status := statusFor(code)
	msg := "internal error"
	var e *errs.Error
	if status != http.StatusInternalServerError && errors.As(err, &e) {
		msg = e.Message
	} else {
		code = "internal"
		log.Error("request failed", "err", err)
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": string(code), "message": msg}})
}
