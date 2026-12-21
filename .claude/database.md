# Database Schema

**Database:** `catalog_admin` on PostgreSQL (local dev: `postgres:19-alpine` via
`docker-compose.yml`, port 5535). Production runs behind PgBouncer in transaction-pooling mode
(`PG_BOUNCER_MODE=true` in `deploy/helm/values.yaml`).

**No RLS, no tenant context.** Neither `departments` nor `plans` carries a `tenant_id` column
(`pending_audit_entries` gained one on `platform-audit` adoption, but every row holds Audit Log's
fixed platform tenant, and it has no RLS either) — this service has no row-level security policy on any table, matching their treatment in the
source `iam-org-membership` LLD (which already listed both as "tables without RLS"). There is no
GUC to inject, no `GUCProvider` on `pgcommon.NewPool` in `main.go`.

**Pool configuration:**
```go
pgCfg, pgWarnings := pgcommon.ConfigFromEnv()   // validates and warns instead of silently defaulting
pgCfg.Logger = pgadapter.NewDomainLogger(log)   // routes pgcommon's slow-query WARN logs through this service's own structured logger
```
`pgcommon.ConfigFromEnv()` is used instead of a hand-rolled `PG_*` env parse — the hand-rolled
version had a real bug where a typo'd `PG_MAX_CONNS` silently became `0` connections
(`strconv.Atoi`'s error was discarded). `ConfigFromEnv` returns `[]pgcommon.ConfigWarning` instead;
every warning is logged unconditionally, and `validatePostgresConfig` escalates `PG_SSLMODE`/
`DATABASE_URL` insecure-config warnings to a startup panic only in `production`/`staging`.

The DSN is `pgcommon.ConfigFromEnv`'s own (`DATABASE_URL` verbatim, else assembled from `PG_*`).
`PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` are **not** put in the DSN: pgcommon carries them as
`Config.StatementTimeout` / `LockTimeout` and applies them with `SET LOCAL` on every transaction,
which works behind PgBouncer transaction pooling. A statement (57014) or lock (55P03) timeout is
remapped to `503 db_unavailable` by `wrapConnErr`. The service's own `ApplyStatementTimeout` /
`DSNFromEnv` helpers were removed (they double-applied the timeout and capped migrations at it),
matching `iam-org-membership`.

`PG_MAX_CONNS` is sized for a "read-heavy, write-rare workload" (LLD §15) — production default
`10`. `PG_MIN_CONNS` is left unset: pgcommon defaults it to 2, or 0 with `PG_BOUNCER_MODE=true`.

**Migration DSN routing:** migrations **must bypass PgBouncer** because the migration runner uses
`pg_advisory_lock`, session-scoped and broken under transaction pooling. `MigrationDSNFromEnv()`
is `pgcommon.MigrationDSNFromEnv()`: `MIGRATION_DATABASE_URL` verbatim (no statement timeout, so a
long DDL step is not cut off), else the application DSN. `main.go`
panics at startup if `PG_BOUNCER_MODE=true` and neither `MIGRATION_DATABASE_URL` nor
`DATABASE_URL` is set.

**Tables (4 total — the entire schema):**

| Table | Purpose | Tenant-scoped | RLS | Deletable |
|-------|---------|----------------|-----|-----------|
| `departments` | Global operator-managed department catalog (LLD §5.1) | No | No | Never — hard delete is trigger-blocked (D-4/OP-3); retire via `is_active=false` |
| `plans` | Global three-tier entitlement catalog (LLD §5.2), PK is `code` | No | No | Never — no create/delete API at all (PLAN-4); tier set is fixed to the `tenant_plan` ENUM |
| `roles` | Roles catalog: 6 seeded platform-default roles (tenant_id IS NULL) + tenant custom roles (tenant_id = UUID) | Application-level (tenant_id column, no RLS) | No | Never — retire via `is_active=false`; platform defaults cannot be deactivated at all |
| `pending_audit_entries` | Delivery buffer for CAT-1/CAT-2/CAT-5/CAT-R1/CAT-R3 audit entries bound for Audit Log AL-5 (LLD §4.2, §7.6.1, CAT-D14) | No | No | Yes — `platform-audit`'s Runner deletes each row once Audit Log accepts it |

There is **no `processed_events` table** (no SQS consumer to dedup for) and **no outbox table**
(SNS publishing is fire-and-forget via AWS SDK, not via the platform-events transactional-outbox
pattern) — see [api-and-events.md](api-and-events.md#events). `pending_audit_entries` is not an
event outbox either: it buffers audit entries only, for `platform-audit`'s delivery Runner below.

## `departments`

```sql
CREATE TABLE public.departments (
    id             uuid        NOT NULL DEFAULT gen_random_uuid(),
    code           text        NOT NULL,                        -- immutable (D-10)
    name           text        NOT NULL,
    is_system      boolean     NOT NULL DEFAULT false,           -- immutable (D-2)
    is_active      boolean     NOT NULL DEFAULT true,
    record_version bigint      NOT NULL DEFAULT 1,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT departments_pkey                    PRIMARY KEY (id),
    CONSTRAINT uq_departments_code                 UNIQUE (code),
    CONSTRAINT departments_code_not_empty          CHECK (code <> ''),
    CONSTRAINT departments_name_not_empty          CHECK (name <> ''),
    CONSTRAINT chk_system_department_active        CHECK (NOT (is_system = true AND is_active = false)),
    CONSTRAINT departments_record_version_positive CHECK (record_version > 0)
);
CREATE INDEX idx_departments_active ON public.departments (is_active) WHERE is_active = true;
```

Seeded with 10 system departments (`ENGINEERING`, `DESIGN`, `PROCUREMENT`, `FINANCE`, `LEGAL`,
`TENDER_BD`, `CONTRACTS`, `PLANNING`, `HSE`, `QA_QC`, all `is_system=true`) via
`ON CONFLICT (code) DO NOTHING` in `000001_init_schema`. The original 5 match the source O&M
LLD's own departments table; the additional 5 (`TENDER_BD`–`QA_QC`) were added to address TND-Q3.

**Lifecycle invariants (D-1..D-11, ported unchanged from the source LLD, enforced by triggers —
see below):**
- `code` is immutable after creation (D-10) — an `UPDATE ... SET code = ...` raises a trigger
  exception, not a silent no-op.
- `is_system` is immutable after creation (D-2) — enforced at the **handler** layer
  (`department_handler.go`'s `Patch` rejects the field in the request body with `422
  field_immutable` before it ever reaches the DB), not by a DB trigger.
- A system department (`is_system=true`) can never be retired (`is_active=false`) — `chk_system_department_active` CHECK constraint (D-7/D-9).
- A system department's `name` is immutable — enforced by trigger, not CHECK (D-11) — see the
  triggers section below.
- Hard delete is unconditionally blocked regardless of `is_system` (D-4/OP-3) — a `BEFORE DELETE`
  trigger `RAISE EXCEPTION`s on every attempt.

## `plans`

```sql
CREATE TYPE public.tenant_plan AS ENUM ('starter', 'pro', 'enterprise');
CREATE TYPE public.branding_level AS ENUM ('none', 'logo');

CREATE TABLE public.plans (
    code                    public.tenant_plan     NOT NULL,
    display_name            text                   NOT NULL,
    workflow_template_limit int,                                 -- NULL = unlimited (CAT-D6)
    tender_limit            int,                                 -- NULL = unlimited (CAT-D6)
    trial_duration_days     int                    NOT NULL,
    sso_enabled             boolean                NOT NULL DEFAULT false,
    custom_branding         public.branding_level  NOT NULL DEFAULT 'none',
    audit_query_window_days int                    NOT NULL,      -- 000001; CHECK > 0 (CAT-D15)
    feature_set             jsonb                  NOT NULL DEFAULT '{}'::jsonb,
    record_version          bigint                 NOT NULL DEFAULT 1,
    created_at              timestamptz            NOT NULL DEFAULT now(),
    updated_at              timestamptz            NOT NULL DEFAULT now(),
    CONSTRAINT plans_pkey                    PRIMARY KEY (code),
    CONSTRAINT plans_display_name_not_empty  CHECK (display_name <> ''),
    CONSTRAINT plans_wf_limit_nonneg         CHECK (workflow_template_limit IS NULL OR workflow_template_limit >= 0),
    CONSTRAINT plans_tender_limit_nonneg     CHECK (tender_limit IS NULL OR tender_limit >= 0),
    CONSTRAINT plans_trial_days_nonneg       CHECK (trial_duration_days >= 0),
    CONSTRAINT plans_record_version_positive CHECK (record_version > 0),
    CONSTRAINT plans_audit_query_window_days_positive CHECK (audit_query_window_days > 0)
);
```

Seeded with the three fixed tiers in `000001_init_schema` (`audit_query_window_days`
included):

| `code` | `workflow_template_limit` | `tender_limit` | `trial_duration_days` | `sso_enabled` | `custom_branding` | `audit_query_window_days` | `feature_set` |
|---|---|---|---|---|---|---|---|
| `starter` | 5 | 10 | 30 | false | `none` | 365 | `{}` |
| `pro` | 50 | 100 | 30 | false | `logo` | 1095 | `{}` |
| `enterprise` | `NULL` (unlimited) | `NULL` (unlimited) | 30 | true | `logo` | 2555 | `{"require_mfa_all_users_allowed": true}` |

`audit_query_window_days` (CAT-D15) is HLD §6.6's audit log query window (1 y / 3 y / 7 y). The Audit
Log Service reads it from CAT-I2. It gates how far back a tenant admin may query, never retention,
and is never `NULL` (there is no unlimited window). CAT-5 rejects a value `< 1` with `400
validation_error` at the service layer, before the CHECK is reached.

`NULL` on `workflow_template_limit`/`tender_limit` means **unlimited** (CAT-D6) — the shipped
representation is a nullable column, not a `-1` sentinel, per the source LLD's own recommendation.
`feature_set` is the **baseline** entitlement only; the effective per-tenant value
(`FeatureSet ⊕ tenants.feature_flags` override delta) is computed exclusively in Core at I-8 read
time (PLAN-6) — this service never reads or writes that delta.

## `roles`

```sql
CREATE TABLE public.roles (
    id              uuid        NOT NULL DEFAULT gen_random_uuid(),
    name            text        NOT NULL,                        -- immutable after creation (DB trigger)
    display_name    text        NOT NULL,
    tenant_id       uuid,                                        -- NULL = platform default; non-NULL = tenant custom
    requires_mfa    boolean     NOT NULL DEFAULT false,
    is_active       boolean     NOT NULL DEFAULT true,
    is_assignable   boolean     NOT NULL DEFAULT true,           -- false for the special "member" role
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT roles_pkey                     PRIMARY KEY (id),
    CONSTRAINT uq_role_name_tenant            UNIQUE (name, tenant_id),
    CONSTRAINT roles_name_not_empty           CHECK (name <> ''),
    CONSTRAINT roles_display_name_not_empty   CHECK (display_name <> ''),
    CONSTRAINT roles_name_format              CHECK (name ~ '^[a-z0-9_]{1,64}$')
);

-- Platform-default role name uniqueness (UNIQUE(name,tenant_id) treats NULL!=NULL in Postgres):
CREATE UNIQUE INDEX uq_roles_name_platform_default ON public.roles (name) WHERE tenant_id IS NULL;

CREATE INDEX idx_roles_tenant_id ON public.roles (tenant_id);
CREATE INDEX idx_roles_is_active ON public.roles (is_active);

GRANT SELECT, INSERT, UPDATE ON public.roles TO catalog_admin_app;  -- No DELETE grant (retire via is_active=false)
```

**Key invariants:**
- `name` is **immutable** after creation (`trg_role_name_immutable` trigger blocks UPDATE of `name`)
- `tenant_id = NULL` → platform-default role, available to all tenants globally
- `tenant_id = <uuid>` → custom role, visible only to that tenant
- `is_assignable = false` only for the seeded `member` role (derived at read time, cannot be assigned)
- No `record_version` — roles use last-write-wins (no optimistic locking), unlike `departments`/`plans`
- The `touch_row()` trigger bumps `updated_at` on every change

**6 seeded platform-default roles** (migration `000005_roles.up.sql`, idempotent `ON CONFLICT DO NOTHING`):

| `name` | `display_name` | `requires_mfa` | `is_assignable` |
|---|---|---|---|
| `tenant_owner` | Tenant Owner | true | true |
| `tenant_admin` | Tenant Admin | true | true |
| `tender_admin` | Tender Admin | false | true |
| `director` | Director | true | true |
| `managing_director` | Managing Director | true | true |
| `member` | Member | false | **false** |

## `pending_audit_entries` (migration `000001`, adopted by `platform-audit`)

As created by `000001_init_schema` (the as-built shape, before adoption; formerly `000002`):

```sql
CREATE TABLE public.pending_audit_entries (
    id              uuid        NOT NULL,                        -- PK; AL-5 Idempotency-Key, uuidv5(table:id:record_version:updated_at)
    entry           jsonb       NOT NULL,                        -- AL-5 body minus tenant_id (stamped at delivery)
    status          text        NOT NULL DEFAULT 'pending',      -- CHECK IN ('pending', 'failed')
    attempts        int         NOT NULL DEFAULT 0,
    last_error      text,                                        -- capped at 1024 chars
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now()
);
-- idx_pending_audit_entries_due ON (next_attempt_at) WHERE status = 'pending'
```

At startup `AdoptAuditOutbox` (`migrate.go`, after the domain migrations, on the migrator DSN —
the table owner) runs `auditoutbox.AdoptAsBuilt(AsBuiltCatalogAdmin)`, converting this table to
`platform-audit`'s shape (`tenant_id`, `idempotency_key` backfilled from `id`, `last_outcome`,
`status` `pending`/`failed`/`disposed` with disposal columns, a claim lease column), then
`auditoutbox.ApplySchema` applies the library's own migrations, tracked in
`platform_audit_schema_migrations`. Both are idempotent. This release is the expand: a
compatibility trigger keeps an older pod's inserts (no `tenant_id`/`idempotency_key`) valid during
rollout or rollback, and the library schema holds at version 1 while it exists; the next release
runs `auditoutbox.FinishAdoption` to drop it. The table still has no RLS, and `catalog_admin_app`
keeps `SELECT`/`INSERT`/`UPDATE`/`DELETE`.

A **delivery buffer, not an audit store** — the distinction that separates it from the local
`audit_log` table CAT-D10 rejected. `DepartmentRepository.Insert`/`Update` and
`PlanRepository.Update` insert a row (`enqueueAudit` → `auditoutbox.Enqueuer`; a duplicate key is a
no-op) in the same `withPool` transaction as the write it records, so a committed write always has
its entry and a rolled-back one never does. `tenant_id` is Audit Log's platform tenant
(`audit.PlatformTenantID`), written at enqueue, and `EnqueueConfig.IDFromKey` keeps `id` =
`idempotency_key` = `domain.AuditKey`. A no-op PATCH (no `record_version` bump) enqueues nothing.
`platform-audit`'s Runner claims due rows under a lease (`AUDIT_DELIVERY_CLAIM_LEASE`) so no other
replica re-claims one mid-batch; transient failures back off up to `AUDIT_DELIVERY_BACKOFF_MAX` and
park `failed` after `AUDIT_DELIVERY_MAX_ATTEMPTS`; `skew`/`not_admitted` rows wait without
parking; delivered rows are deleted; permanently rejected rows are parked `status = 'failed'`.
Replay a parked row with `catalog-admin-config audit-admin requeue` (or close it with `discard`/`resolve`, which
scrub it as `disposed`) — its key is unchanged, so Audit Log deduplicates. The key includes the
row's `updated_at`, so a database restore to an older backup can't make a later edit reuse a key
Audit Log already holds.

## Triggers (in `000001_init_schema`, ported verbatim from the O&M LLD)

- **`touch_row()`** — `BEFORE UPDATE` on both tables, guarded by
  `WHEN (OLD.* IS DISTINCT FROM NEW.*)` (no spurious version bump on a no-op `UPDATE`). Bumps
  `record_version := OLD.record_version + 1` and `updated_at := now()`. This is the mechanism
  behind optimistic locking — see [flows-and-concurrency.md](flows-and-concurrency.md).
- **`prevent_department_delete()`** — `BEFORE DELETE` on `departments`. Unconditionally
  `RAISE EXCEPTION`s (D-4/OP-3) — there is no code path, `is_system` value, or role that can hard-
  delete a department row. Backs CAT-3's `405 method_not_allowed` at the service layer.
- **`prevent_department_code_change()`** — `BEFORE UPDATE OF code`. Raises if
  `OLD.code <> NEW.code` (D-10).
- **`prevent_system_department_name_change()`** — `BEFORE UPDATE OF name`. Raises if
  `OLD.is_system AND OLD.name <> NEW.name` (D-11), with a structured SQLSTATE + constraint name
  (`ERRCODE = 'check_violation'`, `CONSTRAINT = 'chk_system_department_name_immutable'`), not just
  a message string, so the Go side can match it via `pgcommon.IsCheckViolation`/`ConstraintName`
  exactly like the real `chk_system_department_active` CHECK constraint. Can't be a real CHECK
  constraint: the rule compares `OLD.name` to `NEW.name`, which CHECK has no way to express (CHECK
  only sees the new row).

## Migrations

One migration, `000001_init_schema`:

- `tenant_plan`/`branding_level` ENUMs, `departments`/`plans` tables + seed data, all four
  lifecycle triggers above, and the `catalog_admin_app` role/grants.
- The `pending_audit_entries` buffer, its due-row partial index, and `catalog_admin_app`'s grant on it.
- (CD-51) the `plan_trial_profiles` table (PK `(plan_code, profile)`,
  `chk_trial_profile_name` = `trial_specific`|`reduced_plan`; nullable limits where NULL means
  "inherit the parent plan's value", not unlimited), the `touch_plan_trial_profiles` trigger,
  `catalog_admin_app`'s `SELECT, UPDATE` grant, and six seed rows (3 plans × 2 profiles) with the
  approved ENT-D6 values (`ON CONFLICT DO NOTHING`), edited afterwards via CAT-5a.

The earlier history was consolidated into this one file while the service was pre-production.
PR #36 folded the former `000002_pending_audit_entries` and `000003_plan_trial_profiles` in. A
database that applied them records version 2 or 3 in `pgcommon_migrations`; the source no longer
has that version, so startup fails with `ErrVersionNotInSource`
(`TestMigrateSchema_PreConsolidationVersionFailsStartup`). Recreate such a database from `000001`.

Applied via `platform-pgcommon`'s `pkg/migrate.Runner` against an embedded
`//go:embed migrations/*.sql` filesystem (`internal/adapter/outbound/postgres/migrate.go`).
`MigrateSchema` (the one entry point for `main` and every test harness) runs them, then
`AdoptAuditOutbox` — `platform-audit`'s `AdoptAsBuilt` + `ApplySchema` (see
[`pending_audit_entries`](#pending_audit_entries-migration-000001-adopted-by-platform-audit)). No
down-migration is ever run in production; the `.down.sql` files exist for local dev rollback only.

## Roles (LLD §9)

**Single runtime role — no migrator/app split**, unlike every RLS-scoped sibling service:
`catalog_admin_app` is used for both migrations and app traffic. `000001_init_schema`'s own
comment states the reasoning directly: "no migrator/admin_readonly split is needed — no
cross-tenant data exists to read around."

- `catalog_admin_app` — `LOGIN NOBYPASSRLS`. `SELECT`/`INSERT`/`UPDATE` on `departments`;
  `SELECT`/`UPDATE` on `plans`, and `SELECT`/`INSERT`/`UPDATE` on `roles` (no `DELETE` — retire via `is_active=false`). No `DELETE` grant on `departments`, `plans`, or `roles` (defense-in-depth on top of the
  trigger block). `SELECT`/`INSERT`/`UPDATE`/`DELETE` on `pending_audit_entries` — the
  one table it may delete from, because delivered rows are removed. `SELECT` is
  broad/mesh-readable; write is gated at the **service layer** (`platform_operator` role check),
  not by a DB grant split.

**CI verifies `NOBYPASSRLS` directly against a real Postgres**:
`TestRoles_AppRoleHasNoBYPASSRLS` (`test/e2e/roles_test.go`) queries `pg_roles.rolbypassrls` and
fails the build if it's ever `true` — mirrors `iam-org-membership`'s own
`TestRLS_Case1b_AppRoleHasNoBYPASSRLS`. This assertion previously existed only as a documentation
claim with no test behind it; added when a reconciliation pass found the gap (LLD §9).

## Optimistic locking (`record_version`)

Every write repository method (`DepartmentRepository.Update`, `PlanRepository.Update`) issues:
```sql
UPDATE <table> SET ... WHERE <pk> = $1 AND record_version = $2 RETURNING <cols>
```
Zero rows returned (`pgx.ErrNoRows`) is ambiguous between "row doesn't exist" and "version
mismatch" — both repositories disambiguate with a follow-up probe query
(`SELECT record_version FROM <table> WHERE <pk> = $1`) inside the **same transaction**: no row on
the probe → `404 <table>_not_found`; a row with a different version → `409
optimistic_lock_conflict` carrying the row's actual current `record_version` in the error body, so
the client can retry without a second round-trip.

That `UPDATE` is now preceded, in the same transaction, by a `SELECT ... FOR UPDATE` of the row's
pre-image (`deptLockByIDFromTx`/`planLockByCodeFromTx`) — the "before" half of the audit entry's
diff, locked so no other write can land in between. A missing row therefore `404`s at the lock
read; the probe still resolves a version mismatch to `409`.

**Roles do not use optimistic locking.** The `roles` table has no `record_version` column; `RoleRepository.Update` uses only `WHERE id = $1` (last-write-wins). Concurrent writes to the same role are serialized by the `SELECT … FOR UPDATE` pre-image lock within the transaction; the locked pre-image is used by the repo to determine the audit entry type and `wasRetired` return value, so the SNS notification type always matches the audit entry even under concurrency.
