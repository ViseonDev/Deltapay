-- Card vault (package security/tokenize). Holds encrypted card numbers only;
-- keep this table in a schema with restricted access.
CREATE TABLE dp_card_vault (
    token       text        PRIMARY KEY,
    fingerprint bytea       NOT NULL CHECK (length(fingerprint) = 32),
    sealed      bytea       NOT NULL,
    bin         text        NOT NULL,
    last4       text        NOT NULL CHECK (length(last4) = 4),
    brand       text        NOT NULL,
    created_at  timestamptz NOT NULL,
    CONSTRAINT dp_card_vault_fingerprint_key UNIQUE (fingerprint)
);
