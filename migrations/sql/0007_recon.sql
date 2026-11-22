-- Reconciliation runs and their items. Append-only: re-running a report creates a new run.
CREATE TABLE dp_recon_runs (
    id           uuid        PRIMARY KEY,
    source       text        NOT NULL,
    period_start timestamptz NOT NULL,
    period_end   timestamptz NOT NULL,
    created_at   timestamptz NOT NULL,
    matched      int         NOT NULL,
    mismatched   int         NOT NULL,
    missing      int         NOT NULL,
    unexpected   int         NOT NULL,
    duplicate    int         NOT NULL,
    CHECK (period_end >= period_start)
);

CREATE INDEX dp_recon_runs_source_idx ON dp_recon_runs (source, period_start);

CREATE TABLE dp_recon_items (
    run_id       uuid    NOT NULL REFERENCES dp_recon_runs (id),
    seq          int     NOT NULL,
    status       text    NOT NULL
                 CHECK (status IN ('matched', 'mismatched', 'missing', 'unexpected', 'duplicate')),
    exp_key      text,
    exp_minor    bigint,
    exp_currency text,
    exp_date     timestamptz,
    exp_type     text,
    exp_source   text,
    rep_key      text,
    rep_minor    bigint,
    rep_currency text,
    rep_date     timestamptz,
    rep_type     text,
    rep_source   text,
    detail       text    NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, seq),
    CHECK (exp_key IS NOT NULL OR rep_key IS NOT NULL)
);

CREATE INDEX dp_recon_items_status_idx ON dp_recon_items (run_id, status, seq);

CREATE TRIGGER dp_recon_runs_append_only BEFORE UPDATE OR DELETE ON dp_recon_runs
    FOR EACH ROW EXECUTE FUNCTION dp_reject_mutation();
CREATE TRIGGER dp_recon_runs_no_truncate BEFORE TRUNCATE ON dp_recon_runs
    FOR EACH STATEMENT EXECUTE FUNCTION dp_reject_mutation();
CREATE TRIGGER dp_recon_items_append_only BEFORE UPDATE OR DELETE ON dp_recon_items
    FOR EACH ROW EXECUTE FUNCTION dp_reject_mutation();
CREATE TRIGGER dp_recon_items_no_truncate BEFORE TRUNCATE ON dp_recon_items
    FOR EACH STATEMENT EXECUTE FUNCTION dp_reject_mutation();
