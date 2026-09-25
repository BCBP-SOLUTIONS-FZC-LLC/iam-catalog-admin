-- pending_audit_entries — durable hand-off from a CAT-1/CAT-2/CAT-5 commit
-- to Audit Log's AL-5 direct-write ingest (LLD §4.2, §7.6.1, CAT-D14).
-- Written in the same transaction as the departments/plans write it
-- records; the in-pod drainer delivers each row and deletes it. This is a
-- delivery buffer, not an audit store: Audit Log is the system of record
-- (CAT-D10's rejected stand-in was the latter).
--
-- id is the AL-5 Idempotency-Key, uuidv5(table:id:record_version:updated_at), so a
-- redelivery never double-records and a re-enqueue of the same change is a
-- no-op (ON CONFLICT (id) DO NOTHING). No tenant_id column and no RLS: every
-- entry is platform-owned, and the platform-scope tenant sentinel is
-- stamped at delivery time (AUDIT_PLATFORM_TENANT_ID).

CREATE TABLE public.pending_audit_entries (
    id              uuid        NOT NULL,
    entry           jsonb       NOT NULL,
    status          text        NOT NULL DEFAULT 'pending',
    attempts        int         NOT NULL DEFAULT 0,
    last_error      text,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pending_audit_entries_pkey         PRIMARY KEY (id),
    CONSTRAINT pending_audit_entries_status_valid CHECK (status IN ('pending', 'failed'))
);

CREATE INDEX idx_pending_audit_entries_due
    ON public.pending_audit_entries (next_attempt_at) WHERE status = 'pending';

-- DELETE is granted here, unlike departments: a delivered row is removed.
GRANT SELECT, INSERT, UPDATE, DELETE ON public.pending_audit_entries TO catalog_admin_app;
