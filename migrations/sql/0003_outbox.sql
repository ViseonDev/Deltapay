-- Transactional outbox.
CREATE TABLE gpf_outbox (
    id             uuid        PRIMARY KEY,
    seq            bigint      GENERATED ALWAYS AS IDENTITY UNIQUE,
    topic          text        NOT NULL,
    aggregate_type text        NOT NULL DEFAULT '',
    aggregate_id   text        NOT NULL DEFAULT '',
    -- events with the same ordering_key are delivered strictly in seq order
    ordering_key   text        NOT NULL,
    payload        bytea       NOT NULL,
    headers        jsonb       NOT NULL DEFAULT '{}',
    status         text        NOT NULL DEFAULT 'pending'
                   CHECK (status IN ('pending', 'in_flight', 'delivered', 'dead')),
    attempts       int         NOT NULL DEFAULT 0,
    available_at   timestamptz NOT NULL,
    locked_until   timestamptz,
    last_error     text,
    created_at     timestamptz NOT NULL,
    delivered_at   timestamptz,
    dead_at        timestamptz
);

-- Claim scan: undelivered events in sequence order.
CREATE INDEX gpf_outbox_undelivered_idx ON gpf_outbox (seq)
    WHERE status IN ('pending', 'in_flight');

-- Ordering check: earlier undelivered events of the same aggregate.
CREATE INDEX gpf_outbox_ordering_idx ON gpf_outbox (ordering_key, seq)
    WHERE status IN ('pending', 'in_flight');

CREATE INDEX gpf_outbox_delivered_idx ON gpf_outbox (delivered_at)
    WHERE status = 'delivered';
