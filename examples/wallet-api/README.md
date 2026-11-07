# wallet-api

A small wallet service on deltapay: wallets with one account per currency,
deposits, transfers and reversals. About 400 lines, no framework.

What it shows:

- **One transaction per write.** The idempotency record, the ledger postings and
  the outbox event commit together, or not at all.
- **Safe retries.** Every `POST` needs an `Idempotency-Key`. A retry replays the
  first response (`Idempotent-Replayed: true`) and never moves money twice.
- **Events after commit.** An outbox worker in the same process logs
  `deposit.completed`, `transfer.completed` and `transaction.reversed`.

## Run

```bash
docker compose -f examples/wallet-api/compose.yaml up -d
DATABASE_URL=postgres://wallet:wallet@localhost:5432/wallet go run ./examples/wallet-api
```

## Try it

The client is identified by `X-Client-Id`. A real service takes it from authentication.

```bash
# wallet + EUR account for alice
curl -s localhost:8080/v1/wallets -H 'X-Client-Id: alice' -H 'Idempotency-Key: w1' -d '{}'
curl -s localhost:8080/v1/wallets/$WALLET/accounts -H 'X-Client-Id: alice' -H 'Idempotency-Key: a1' \
  -d '{"currency":"EUR"}'

# deposit 100.00 EUR
curl -s localhost:8080/v1/deposits -H 'X-Client-Id: alice' -H 'Idempotency-Key: d1' \
  -d '{"account_id":"'$ACCOUNT'","amount":{"value":10000,"currency":"EUR"},"reference":"psp_123"}'

# transfer 25.50 EUR to bob; run it twice: the second call is replayed
curl -si localhost:8080/v1/transfers -H 'X-Client-Id: alice' -H 'Idempotency-Key: t1' \
  -d '{"from_account_id":"'$ACCOUNT'","to_account_id":"'$BOB'","amount":{"value":2550,"currency":"EUR"}}'
```

## Endpoints

| Method | Path | |
|---|---|---|
| POST | `/v1/wallets` | create a wallet owned by the client |
| POST | `/v1/wallets/{id}/accounts` | add an account in a currency |
| POST | `/v1/deposits` | fund an account from the system funding account |
| POST | `/v1/transfers` | move money between accounts |
| POST | `/v1/transactions/{id}/reverse` | reverse a transaction once |
| GET | `/v1/wallets/{id}` | wallet with balances |
| GET | `/v1/accounts/{id}` | account |
| GET | `/v1/accounts/{id}/entries?after=&limit=` | statement, oldest first |
| GET | `/v1/transactions/{id}` | transaction with entries |

Errors use stable codes: `{"error":{"code":"ledger.insufficient_funds","message":"..."}}`.
