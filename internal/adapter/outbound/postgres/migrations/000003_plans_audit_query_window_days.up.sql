-- plans.audit_query_window_days — the plan-gated audit log query window
-- (HLD §6.6 "Audit log query window (UI)": Starter 1 y / Pro 3 y /
-- Enterprise 7 y; HLD §7.3 DDL: int NOT NULL). LLD §4.2, CAT-D15.
--
-- Catalog owns the plan→days map; the Audit Log Service reads it from
-- CAT-I2 to enforce how far back a tenant admin may query (Audit LLD §4.2,
-- tenant_plan_window, AL-D6). It governs the query window only, never
-- retention: compliance records are kept 7 years on every plan (HLD §13.3).
--
-- Additive: the column arrives with the Starter value as its default so
-- the NOT NULL add succeeds, the two higher tiers are backfilled to their
-- HLD values, and the default is then dropped so the value is always
-- explicit. trg_touch_plans is disabled around the backfill: a migration is
-- not an operator edit, so it must not bump record_version (which would
-- turn every client's cached version into a spurious 409) or updated_at.

ALTER TABLE public.plans
    ADD COLUMN audit_query_window_days int NOT NULL DEFAULT 365,
    ADD CONSTRAINT plans_audit_query_window_days_positive CHECK (audit_query_window_days > 0);

ALTER TABLE public.plans DISABLE TRIGGER trg_touch_plans;
UPDATE public.plans SET audit_query_window_days = 1095 WHERE code = 'pro';
UPDATE public.plans SET audit_query_window_days = 2555 WHERE code = 'enterprise';
ALTER TABLE public.plans ENABLE TRIGGER trg_touch_plans;

ALTER TABLE public.plans ALTER COLUMN audit_query_window_days DROP DEFAULT;
