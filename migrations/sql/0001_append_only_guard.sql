-- Trigger function shared by append-only tables (ledger entries, audit log).
-- Attach it as BEFORE UPDATE OR DELETE; it rejects the statement.
CREATE OR REPLACE FUNCTION gpf_reject_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'table % is append-only: % not allowed', TG_TABLE_NAME, TG_OP
        USING ERRCODE = 'restrict_violation';
END;
$$;
