-- roles catalog (ADR-0009 Option C — Company Defined Roles).
-- Platform default roles have tenant_id = NULL and are available to all tenants.
-- Tenant custom roles have tenant_id = <tenant uuid> and are visible to that tenant only.
-- name is immutable after creation (enforced by trigger below).
-- Platform default roles cannot be deactivated or have requires_mfa changed
-- (enforced at the service layer, not here).

CREATE TABLE IF NOT EXISTS public.roles (
    id              uuid        NOT NULL DEFAULT gen_random_uuid(),
    name            text        NOT NULL,
    display_name    text        NOT NULL,
    tenant_id       uuid,
    requires_mfa    boolean     NOT NULL DEFAULT false,
    is_active       boolean     NOT NULL DEFAULT true,
    is_assignable   boolean     NOT NULL DEFAULT true,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT roles_pkey                     PRIMARY KEY (id),
    CONSTRAINT uq_role_name_tenant            UNIQUE (name, tenant_id),
    CONSTRAINT roles_name_not_empty           CHECK (name <> ''),
    CONSTRAINT roles_display_name_not_empty   CHECK (display_name <> ''),
    CONSTRAINT roles_name_format              CHECK (name ~ '^[a-z0-9_]{1,64}$')
);

-- Ensures platform-default role names (tenant_id IS NULL) are globally unique,
-- because UNIQUE(name, tenant_id) treats NULL != NULL in Postgres.
CREATE UNIQUE INDEX IF NOT EXISTS uq_roles_name_platform_default
    ON public.roles (name) WHERE tenant_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_roles_tenant_id ON public.roles (tenant_id);
CREATE INDEX IF NOT EXISTS idx_roles_is_active ON public.roles (is_active);

-- Roles have no record_version (last-write-wins, ADR-0009); use a dedicated
-- trigger function that only advances updated_at, not touch_row().
CREATE OR REPLACE FUNCTION public.touch_role_updated_at() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := NOW();
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS trg_touch_roles ON public.roles;
CREATE TRIGGER trg_touch_roles
    BEFORE UPDATE ON public.roles
    FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
    EXECUTE FUNCTION public.touch_role_updated_at();

CREATE OR REPLACE FUNCTION public.prevent_role_name_change() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.name <> NEW.name THEN
        RAISE EXCEPTION 'role name is immutable (old: %, attempted: %)', OLD.name, NEW.name;
    END IF;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS trg_role_name_immutable ON public.roles;
CREATE TRIGGER trg_role_name_immutable
    BEFORE UPDATE OF name ON public.roles
    FOR EACH ROW EXECUTE FUNCTION public.prevent_role_name_change();

GRANT SELECT, INSERT, UPDATE ON public.roles TO catalog_admin_app;

-- Seed platform default roles (idempotent).
-- Fixed UUIDs (00000001-0001-0001-0001-00000000000N) are stable across
-- every environment so downstream services can reference them without a
-- runtime lookup. Consumer-side local dev seeds (e.g. group-mapping's
-- deploy/local/postgres-init/04-catalog-roles.sh) use the same scheme.
INSERT INTO public.roles (id, name, display_name, tenant_id, requires_mfa, is_assignable) VALUES
    ('00000001-0001-0001-0001-000000000001', 'tenant_owner',      'Tenant Owner',      NULL, true,  true),
    ('00000001-0001-0001-0001-000000000002', 'tenant_admin',      'Tenant Admin',      NULL, true,  true),
    ('00000001-0001-0001-0001-000000000003', 'tender_admin',      'Tender Admin',      NULL, false, true),
    ('00000001-0001-0001-0001-000000000004', 'director',          'Director',          NULL, true,  true),
    ('00000001-0001-0001-0001-000000000005', 'managing_director', 'Managing Director', NULL, true,  true),
    ('00000001-0001-0001-0001-000000000006', 'member',            'Member',            NULL, false, false)
ON CONFLICT (name) WHERE tenant_id IS NULL DO NOTHING;
