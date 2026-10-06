-- Received webhook events, for deduplication.
CREATE TABLE gpf_webhook_inbound (
    source      text        NOT NULL,
    event_id    text        NOT NULL,
    event_type  text        NOT NULL,
    received_at timestamptz NOT NULL,
    PRIMARY KEY (source, event_id)
);

CREATE INDEX gpf_webhook_inbound_received_at_idx ON gpf_webhook_inbound (received_at);
