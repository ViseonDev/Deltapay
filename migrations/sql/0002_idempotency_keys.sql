-- Stored responses for idempotent requests.
CREATE TABLE gpf_idempotency_keys (
    scope       text        NOT NULL,
    key         text        NOT NULL CHECK (length(key) BETWEEN 1 AND 255),
    fingerprint bytea       NOT NULL,
    status_code int         NOT NULL CHECK (status_code BETWEEN 100 AND 499),
    headers     jsonb       NOT NULL DEFAULT '{}',
    body        bytea       NOT NULL,
    created_at  timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL,
    PRIMARY KEY (scope, key)
);

CREATE INDEX gpf_idempotency_keys_expires_at_idx ON gpf_idempotency_keys (expires_at);
