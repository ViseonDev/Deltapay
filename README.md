# GOLedger

Building blocks for payment and fintech backends in Go.

> Status: early development (pre v0.1). APIs will change.

goledger is a toolkit, not a service: import only the packages you need.

| Package | Purpose | Status |
|---|---|---|
| `money` | Exact amounts (int64 minor units), split, allocate | in progress |
| `errs` | Typed errors with stable codes | done |
| `idempotency` | Idempotency keys for write APIs | planned |
| `outbox` | Transactional outbox, at-least-once delivery | planned |
| `ledger` | Double-entry ledger, wallets, reversals | planned |
| `webhooks` | Inbound verification, outbound delivery | planned |
| `psp` | Payment provider interface + adapters | planned |
| `recon` | Reconciliation | planned |

```go
price := money.New(10000, money.EUR)      // 100.00 EUR
parts, _ := price.Split(3)                // 33.34, 33.33, 33.33
```

License: Apache 2.0
