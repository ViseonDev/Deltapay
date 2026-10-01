# GoPaymentFramework

Building blocks for payment and fintech backends in Go.

> Status: v0.1. APIs may still change before v1.0.

gpf is a toolkit, not a service: import only the packages you need.

| Package | Purpose | Status |
|---|---|---|
| `money` | Exact amounts (int64 minor units), split, allocate | done |
| `errs` | Typed errors with stable codes | done |
| `idempotency` | Idempotency keys for write APIs | done |
| `outbox` | Transactional outbox, at-least-once delivery | done |
| `ledger` | Double-entry ledger, wallets, reversals | done |
| `statemachine` | Payment lifecycle with amount rules | done |
| `webhooks` | Inbound verification, outbound delivery | planned |
| `psp` | Payment provider interface + adapters | planned |
| `recon` | Reconciliation | planned |

```go
price := money.New(10000, money.EUR)      // 100.00 EUR
parts, _ := price.Split(3)                // 33.34, 33.33, 33.33
```

License: Apache 2.0
