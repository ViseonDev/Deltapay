-- Double-entry ledger.

CREATE TABLE dp_ledger_wallets (
    id         uuid        PRIMARY KEY,
    owner_id   text        NOT NULL,
    metadata   jsonb       NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL
);

CREATE INDEX dp_ledger_wallets_owner_idx ON dp_ledger_wallets (owner_id);

CREATE TABLE dp_ledger_accounts (
    id             uuid        PRIMARY KEY,
    wallet_id      uuid        REFERENCES dp_ledger_wallets (id),
    code           text        UNIQUE,
    currency       text        NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    normal_side    text        NOT NULL CHECK (normal_side IN ('debit', 'credit')),
    allow_negative boolean     NOT NULL DEFAULT false,
    status         text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'frozen', 'closed')),
    balance        bigint      NOT NULL DEFAULT 0,
    version        bigint      NOT NULL DEFAULT 0 CHECK (version >= 0),
    metadata       jsonb       NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    -- one account per currency per wallet
    CONSTRAINT dp_ledger_accounts_wallet_currency_key UNIQUE (wallet_id, currency),
    -- last line of defense against negative balances; the library checks first
    CONSTRAINT dp_ledger_accounts_negative_check CHECK (allow_negative OR balance >= 0)
);

CREATE TABLE dp_ledger_transactions (
    id           uuid        PRIMARY KEY,
    external_id  text        UNIQUE,
    description  text        NOT NULL DEFAULT '',
    reversal_of  uuid        UNIQUE REFERENCES dp_ledger_transactions (id),
    metadata     jsonb       NOT NULL DEFAULT '{}',
    effective_at timestamptz NOT NULL,
    posted_at    timestamptz NOT NULL
);

CREATE TABLE dp_ledger_entries (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transaction_id  uuid        NOT NULL REFERENCES dp_ledger_transactions (id),
    account_id      uuid        NOT NULL REFERENCES dp_ledger_accounts (id),
    side            text        NOT NULL CHECK (side IN ('debit', 'credit')),
    amount          bigint      NOT NULL CHECK (amount > 0),
    currency        text        NOT NULL,
    balance_after   bigint      NOT NULL,
    account_version bigint      NOT NULL CHECK (account_version > 0),
    posted_at       timestamptz NOT NULL,
    CONSTRAINT dp_ledger_entries_account_version_key UNIQUE (account_id, account_version)
);

CREATE INDEX dp_ledger_entries_transaction_idx ON dp_ledger_entries (transaction_id);

-- Entries and transactions are append-only.
CREATE TRIGGER dp_ledger_entries_append_only
    BEFORE UPDATE OR DELETE ON dp_ledger_entries
    FOR EACH ROW EXECUTE FUNCTION dp_reject_mutation();

CREATE TRIGGER dp_ledger_entries_no_truncate
    BEFORE TRUNCATE ON dp_ledger_entries
    FOR EACH STATEMENT EXECUTE FUNCTION dp_reject_mutation();

CREATE TRIGGER dp_ledger_transactions_append_only
    BEFORE UPDATE OR DELETE ON dp_ledger_transactions
    FOR EACH ROW EXECUTE FUNCTION dp_reject_mutation();

CREATE TRIGGER dp_ledger_transactions_no_truncate
    BEFORE TRUNCATE ON dp_ledger_transactions
    FOR EACH STATEMENT EXECUTE FUNCTION dp_reject_mutation();
