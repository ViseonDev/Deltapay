# DeltaPay

Building blocks for payment and fintech backends in Go.

> Status: v1.0. The public API follows semantic versioning from here on.

deltapay is a toolkit, not a service: import only the packages you need. Everything that writes takes your transaction, so a ledger posting, its idempotency record, its outbox event and its audit record commit together or not at all.

| Package | Purpose |
|---|---|
| `money` | Exact amounts (int64 minor units), split, allocate, parse |
| `errs` | Typed errors with stable codes |
| `pg`, `migrations` | Postgres contract (`DBTX`), retrying transactions, embedded migrations |
| `idempotency` | Idempotency keys for write APIs, HTTP middleware |
| `outbox` | Transactional outbox, ordered at-least-once delivery |
| `ledger` | Double-entry ledger, wallets, reversals, invariant checker |
| `statemachine` | Payment lifecycle with amount rules |
| `webhooks` | Signed inbound verification and outbound delivery with SSRF guard |
| `psp` | Payment provider interface, fake provider, conformance suite |
| `adapters/stripe`, `adapters/checkoutcom` | Provider adapters, each its own module |
| `recon` | Reconciliation of settlement reports against your books |
| `audit` | Hash-chained, append-only audit log |
| `security/pan`, `security/envelope`, `security/tokenize` | Card number handling, envelope encryption, card vault |
| `observe` | Metrics and tracing hooks |

```go
price := money.New(10000, money.EUR)      // 100.00 EUR
parts, _ := price.Split(3)                // 33.34, 33.33, 33.33
```

Start with the package examples (`go doc`) and the runnable demo in [examples/wallet-api](examples/wallet-api).

Requirements: Go 1.26, PostgreSQL 15 or later (CI runs 17). Tests need Docker (or `DELTAPAY_TEST_DATABASE_URL`).

```bash
make vet race lint
```

License: Apache 2.0
