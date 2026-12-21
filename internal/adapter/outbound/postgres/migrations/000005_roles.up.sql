-- roles catalog (ADR-0009 Option C — Company Defined Roles).
-- Platform default roles have tenant_id = NULL and are available to all tenants.
-- Tenant custom roles have tenant_id = <tenant uuid> and are visible to that tenant only.
-- name is immutable after creation (enforced by trigger below).
-- Platform default roles cannot be deactivated or have requires_mfa changed
-- (enforced at the service layer, not here).

CREATE TABLE public.roles (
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
CREATE UNIQUE INDEX uq_roles_name_platform_default
    ON public.roles (name) WHERE tenant_id IS NULL;

CREATE INDEX idx_roles_tenant_id ON public.roles (tenant_id);
CREATE INDEX idx_roles_is_active ON public.roles (is_active);

CREATE TRIGGER trg_touch_roles
    BEFORE UPDATE ON public.roles
    FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*)
    EXECUTE FUNCTION public.touch_row();

CREATE OR REPLACE FUNCTION public.prevent_role_name_change() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.name <> NEW.name THEN
        RAISE EXCEPTION 'role name is immutable (old: %, attempted: %)', OLD.name, NEW.name;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER trg_role_name_immutable
    BEFORE UPDATE OF name ON public.roles
    FOR EACH ROW EXECUTE FUNCTION public.prevent_role_name_change();

GRANT SELECT, INSERT, UPDATE ON public.roles TO catalog_admin_app;

-- Seed platform default roles (idempotent).
INSERT INTO public.roles (name, display_name, tenant_id, requires_mfa, is_assignable) VALUES
    ('tenant_owner',      'Tenant Owner',      NULL, true,  true),
    ('tenant_admin',      'Tenant Admin',      NULL, true,  true),
    ('tender_admin',      'Tender Admin',      NULL, false, true),
    ('director',          'Director',          NULL, true,  true),
    ('managing_director', 'Managing Director', NULL, true,  true),
    ('member',            'Member',            NULL, false, false)
ON CONFLICT (name) WHERE tenant_id IS NULL DO NOTHING;
