-- Customer webhook endpoints and per-endpoint deliveries.
CREATE TABLE gpf_webhook_endpoints (
    id         uuid        PRIMARY KEY,
    owner_id   text        NOT NULL,
    url        text        NOT NULL,
    secret     bytea       NOT NULL,
    topics     text[]      NOT NULL,
    active     boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX gpf_webhook_endpoints_owner_idx ON gpf_webhook_endpoints (owner_id);

CREATE TABLE gpf_webhook_deliveries (
    id           uuid        PRIMARY KEY,
    endpoint_id  uuid        NOT NULL REFERENCES gpf_webhook_endpoints (id),
    event_id     uuid        NOT NULL,
    topic        text        NOT NULL,
    payload      bytea       NOT NULL,
    status       text        NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'in_flight', 'delivered', 'dead')),
    attempts     int         NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL,
    locked_until timestamptz,
    last_status  int,
    last_error   text,
    created_at   timestamptz NOT NULL,
    finished_at  timestamptz,
    CONSTRAINT gpf_webhook_deliveries_endpoint_event_key UNIQUE (endpoint_id, event_id)
);

CREATE INDEX gpf_webhook_deliveries_due_idx ON gpf_webhook_deliveries (available_at)
    WHERE status IN ('pending', 'in_flight');
