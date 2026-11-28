-- Hash-chained audit log (package audit). Append-only.
CREATE TABLE dp_audit_log (
    seq       bigint      PRIMARY KEY CHECK (seq > 0),
    id        uuid        NOT NULL UNIQUE,
    at        timestamptz NOT NULL,
    actor     text        NOT NULL,
    action    text        NOT NULL,
    subject   text        NOT NULL,
    data      bytea       NOT NULL,
    prev_hash bytea       NOT NULL CHECK (length(prev_hash) = 32),
    hash      bytea       NOT NULL CHECK (length(hash) = 32)
);

CREATE INDEX dp_audit_log_subject_idx ON dp_audit_log (subject, seq);

CREATE TRIGGER dp_audit_log_append_only BEFORE UPDATE OR DELETE ON dp_audit_log
    FOR EACH ROW EXECUTE FUNCTION dp_reject_mutation();
CREATE TRIGGER dp_audit_log_no_truncate BEFORE TRUNCATE ON dp_audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION dp_reject_mutation();
