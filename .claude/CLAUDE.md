# CLAUDE.md

This file provides guidance to Claude Code when working with the **Catalog / Admin Config
Service** (`iam-catalog-admin`), a Go microservice in the IAM subsystem.

## What This Repo Is

`iam-catalog-admin` is a **private Go service** (module:
`github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin`, Go 1.27.5) that is the authoritative system
of record for the platform's **three** reference catalogs:

- **`departments`** — the global, non-tenant-scoped operator-managed list of departments (10 seeded
  system departments — Engineering, Design, Procurement, Finance, Legal, Tender / BD, Contracts,
  Planning, HSE, QA / QC — plus operator-added entries).
- **`plans`** — the global, non-tenant-scoped three-tier (`starter`/`pro`/`enterprise`) baseline
  entitlement catalog. This service owns the baseline only; Core Org & Membership
  (`iam-org-membership`) owns the per-tenant override delta (`tenants.feature_flags`) and performs
  the merge at its own I-8 read time.
- **`roles`** — the tenant-scoped roles catalog (ADR-0009 Option C). Platform-default roles have
  `tenant_id IS NULL` (available to all tenants); tenant custom roles have a specific `tenant_id`.
  Six platform defaults are seeded: `tenant_owner`, `tenant_admin`, `tender_admin`, `director`,
  `managing_director`, `member` (non-assignable). Tenant admins/owners manage custom roles via
  CAT-R1/R2/R3/R4; in-mesh services read via CAT-I3.

The `departments` and `plans` catalogs were extracted from `iam-org-membership` per ADR-0007 Wave 1
(migration complete — Core's local copies dropped, LLD §12). The `roles` catalog was added per
ADR-0009 (implemented 2026-12-21).

**This is a leaf service on the request path** (LLD §4): no request waits on a call to any other
IAM service, no transactional event outbox, no SQS consumer, no RLS/tenant-context GUC (the roles
table has `tenant_id` for application-level scoping only, not for a GUC policy), no tenant PII.
Department/plan writes are rare and operator-driven; role writes are tenant admin-driven. Reads are
cached (departments/plans) or served direct from Postgres (roles — no cache at this layer).
Successful writes publish best-effort events to `iam-catalog-events` (SNS) via `SNSEventNotifier`
with `ValidatingCodec(GlueCodec)`: `DepartmentCatalogChanged` (CAT-1/2), `PlanCatalogChanged`
(CAT-5/5a), `RoleCatalogChanged` (CAT-R1/R3). When `CATALOG_SNS_TOPIC_ARN` is unset,
`NoopEventNotifier` is used; when set, `GLUE_REGISTRY_NAME` is required outside dev.

**Audit (CAT-Q7, resolved — LLD §7.6.1, CAT-D14):** on **`platform-audit` v0.1.4**, outbox mode
(as-built adopter, `iam-adopters.md` §5.2). Every CAT-1/CAT-2/CAT-5/CAT-5a/CAT-R1/CAT-R3 write
enqueues an AL-5 entry through `auditoutbox.Enqueuer` into `pending_audit_entries` **in the same
transaction** as the write; `auditoutbox.Runner` (one per pod, on the app pool — the table has no
RLS) delivers to Audit Log's `POST /api/v1/internal/audit-entries` — the service's one outbound
IAM call, never on a request path. Key = `domain.AuditKey` = `uuidv5(table:id:record_version:updated_at)`
for departments/plans; for roles (which have no `record_version`) the key uses `1` as a fixed
version — the `FOR UPDATE` lock serializes updates so `updated_at` alone provides uniqueness.
`tenant_id` = `audit.PlatformTenantID`, written at enqueue. With `AUDIT_LOG_BASE_URL` unset,
delivery is off and entries accumulate durably. `pending_audit_entries` is a delivery buffer,
**not** an audit store. All seven entry types — including `config.role.created/updated/retired`
(CAT-R1/R3, ADR-0009) — are in Audit Log's taxonomy (iam-audit-log v0.2.0, platform-audit v0.1.4).

**Does NOT own:** the per-tenant feature-flag override delta (Core owns it), role assignments
(Org & Membership owns them), or the audit trail itself (Audit Log is the system of record).

**Source of truth for:** `GET /api/v1/internal/departments` (CAT-I1),
`GET /api/v1/internal/plans` (CAT-I2 — bulk), `GET /api/v1/internal/plans/:code` (CAT-I2a —
single, CD-19), and `GET /api/v1/internal/roles[/:role_id]` (CAT-I3 — bulk or single, ADR-0009).
Consumed by Core Org & Membership, Group Mapping Service, Realm Provisioner, and Entitlements
(`commercial-system` for plans only). The Audit Log Service also reads CAT-I2 for
`plans.audit_query_window_days` (CAT-D15).

## Common Commands

```bash
make setup           # Copy .env-example → .env; install .githooks/pre-commit
make tidy            # go mod tidy
make fmt             # gofmt -w .
make fmt-check       # Verify gofmt formatting without modifying files (mirrors CI)
make vet             # go vet ./...
make lint            # Alias for vet — no golangci-lint config yet
make arch-lint       # go-arch-lint against .go-arch-lint.yml (same script CI runs)
make validate-metrics # scripts/validate_metrics.py — metric names vs the observability standard
make metrics-lint    # metricslint (real scrape, rule/dashboard refs, inventory drift) + alert runbook links
make metrics-inventory # regenerate docs/observability/metric-registry.md
make mod-verify      # go mod verify
make vuln-check      # govulncheck ./internal/... ./pkg/...
make test            # Unit tests only (no Docker required)
make test-unit       # Unit tests only (no Docker required)
make test-postgres   # Postgres-backed repository/migration tests (requires Docker, -tags=integration)
make test-e2e        # Full-stack HTTP tests against real Postgres+Valkey (requires Docker, -tags=e2e)
make test-e2e-binary # Real compiled binary vs the compose stack (make build + make docker-up, -tags=e2ebinary)
make test-integration # Glue + SNS + SQS event tests against floci (requires Docker, -tags=integration)
make test-ci         # unit + postgres + integration + e2e with merged coverage (used in CI; gate 98%)
make schema-check    # schema-gov extract --check: embedded schema vs api/asyncapi.yaml (CI gate)
make schema-validate # schema-gov validate (8 passes, no AWS)
make schema-register # register DepartmentCatalogChanged in GLUE_REGISTRY_NAME (AWS or floci)
make schema-verify   # pre-deploy: this checkout's definition is registered + AVAILABLE
make race            # Unit + white-box tests with -race
make run             # Run the server locally (go run; kills APP_PORT first)
make build           # Compile to bin/catalog-admin-config
make cover           # Merged coverage HTML report across unit+postgres+integration+e2e (requires Docker)
make cover-func      # Merged coverage summary by function (terminal)
make ci              # tidy + fmt-check + vet + lint + arch-lint + validate-metrics + metrics-lint + test-ci + build
make swag            # Regenerate docs/swagger/ from handler annotations
make swag-check      # Fail if Swagger regeneration would change docs/swagger/ (CI drift gate)
make docker-up       # Start local Postgres (port 5535) + Valkey (port 6381) + Floci (port 4568)
make docker-down     # Stop local containers
make install-hooks   # Install local git hooks (.githooks -> .git/hooks); also run by make setup
make clean           # Remove bin/, .coverage/, coverage.out, coverage.html
```

To run a single test:
```bash
go test ./test/unit/... -run TestDepartmentService_Patch -v
go test ./test/postgres/... -tags=integration -run TestRoles_AppRoleHasNoBYPASSRLS -v
go test ./test/e2e/... -tags=e2e -run TestDepartmentCreate -v
go test ./test/e2ebinary/... -tags=e2ebinary -run TestBinary_GracefulShutdown -v   # after make build + make docker-up
```

**Test package groups:**
- `test/unit/` — fast unit tests (mocks, no Docker), plus **white-box tests** living alongside the
  production packages they exercise (reaching package-private helpers a black-box package can't).
- `test/postgres/` — Postgres + constraints/trigger integration (testcontainers), `-tags=integration`.
  Seed/assert SQL uses `test/dbseed` (`pgcommon.NewPool`/`WithConn`), not a raw `pgxpool`.
- `test/integration/` — floci Glue + SNS + SQS event tests, `-tags=integration`.
- `test/e2e/` — full-stack HTTP tests against real Postgres+Valkey, `-tags=e2e`.
- `test/e2ebinary/` — the real compiled binary over HTTP against the docker-compose stack,
  `-tags=e2ebinary`. Not in `test-ci`'s coverage; CI runs it as the parallel `e2e-binary` job.

**Coverage:** CI gate is **≥ 98%** (currently 99.1%, `make test-ci`, 2026-10-22, LLD v1.55).
`scripts/merge_coverage.py` merges per-suite profiles (max-count strategy) into `coverage.out`.
`cmd/` is outside the gate; only `main()` itself is untested. Every test in `test/postgres`/`test/e2e`
calls `t.Parallel()` — each builds its own isolated container, so parallelism is safe and fast —
except the three platform-audit Runner tests (`TestAudit_DeliveryEndToEnd`,
`TestAudit_AsBuiltAdoption`, `TestAudit_AdminTool`): one Runner per process.
**Every package with its own `_test.go` files must be in the Makefile's `TEST_INTERNAL_PKGS`.**

## Architecture

Hexagonal / ports-and-adapters, same layering as `iam-org-membership` scaled down to three
aggregates (departments, plans, roles). Enforced in CI via `go-arch-lint` (`.go-arch-lint.yml`).

```
iam-catalog-admin/
├── cmd/
│   └── catalog-admin-config/
│       ├── main.go                    # composition root — no GUCProvider, no outbox/SQS drain
│       ├── audit_delivery.go          # newAuditOutbox — platform-audit Enqueuer + Runner; legacy metrics Observer
│       ├── audit_delivery_test.go
│       ├── main_test.go  main_codec_test.go  main_metrics_test.go
│       └── swagger_info.go
├── internal/
│   ├── core/
│   │   ├── domain/                    # entities, value objects, domain errors (no external deps)
│   │   │   ├── department.go          # Department; ValidateDepartmentCode, NormalizeDisplayName
│   │   │   ├── plan.go                # TenantPlan/BrandingLevel enums, Plan, PlanPatch
│   │   │   ├── role.go                # Role, RolePatch, ValidateRoleName, reservedRoleNames (ADR-0009)
│   │   │   ├── audit.go               # AL-5 AuditEntry, AuditKey (uuidv5), before/after diff builders
│   │   │   └── errors.go              # sentinel errors, DomainError, NewError, WithDetails
│   │   ├── port/                      # interfaces required by the core
│   │   │   ├── department_repository.go  plan_repository.go  role_repository.go
│   │   │   ├── cache.go               # Cache — advisory-only (CAT-FAIL-1); nil is a valid config
│   │   │   ├── event_notifier.go      audit.go  logger.go
│   │   └── service/
│   │       ├── department_service.go  # CAT-1/2/3/6/7 + CAT-I1; cat:departments cache
│   │       ├── plan_service.go        # CAT-4/5 + CAT-I2; cat:plans cache
│   │       ├── role_service.go        # CAT-R1/R2/R3/R4 + CAT-I3; no cache (ADR-0009)
│   │       └── cache_invalidation.go  # invalidateCatalogKey — delayed double delete
│   └── adapter/
│       ├── inbound/http/              # Gin handlers, DTOs, middleware
│       │   ├── department_handler.go  plan_handler.go  internal_handler.go
│       │   ├── role_handler.go        # CAT-R1/R2/R3/R4 + CAT-I3 (ADR-0009)
│       │   ├── asyncapi_handler.go    router.go  middleware.go
│       │   ├── dto.go  errors.go  swagger_initializer.go  swagger_theme.go
│       └── outbound/
│           ├── postgres/              # repository impls + migrations/
│           │   ├── department_repository.go  plan_repository.go
│           │   ├── role_repository.go # RoleRepository — List/FindByID/ExistsPlatformDefault/Insert/Update (ADR-0009)
│           │   ├── db.go              # MigrationDSNFromEnv, withPool, wrapConnErr
│           │   ├── logger.go
│           │   ├── migrate.go         # MigrateSchema = RunMigrations + AdoptAuditOutbox (AdoptAsBuilt, ApplySchema)
│           │   ├── audit_outbox.go    # enqueueAudit → auditoutbox.Enqueuer; AuditEnqueueConfig (IDFromKey)
│           │   └── migrations/        # 000001_init_schema (consolidated: schema, audit outbox,
│           │                          #   trial profiles, triggers, grants, seed)
│           │                          # 000005_roles.up.sql (roles table, 6 platform defaults, ADR-0009)
│           ├── valkey/cache.go        # DepartmentsKey/PlansKey; hit/miss metrics; tight timeouts
│           ├── metrics/metrics.go     # iam_catalog_admin_* Tier 3 constructors; nil-safe helpers
│           └── events/
│               ├── noop_notifier.go  sns_notifier.go  glue_codec.go
│               ├── validating_codec.go  schemas.go
│               └── schemas/           # department_catalog_changed.json  plan_catalog_changed.json
│                                      # role_catalog_changed.json  (ADR-0009)
├── pkg/
│   ├── requestctx/context.go          # RequestContext; HasRole, IsOperator, IsSystem
│   └── pgstate/pgstate.go             # IsOperatorOrSystemError — SQLSTATE class 57/58 helper
├── docs/swagger/  docs/observability/  docs/architecture/
│   └── docs/lld/iam-lld-catalog-admin-config-service.md  # authoritative LLD (v1.64)
├── api/asyncapi.yaml  api/embed.go
├── scripts/  deploy/helm/  deploy/messaging/  deploy/monitoring/
├── test/unit/  test/postgres/  test/integration/  test/e2e/  test/e2ebinary/
├── test/dbseed/  test/fixtures/
├── Dockerfile  docker-compose.yml  Makefile  go.mod  .go-arch-lint.yml
├── ARCHITECTURE.md  CACHE_DESIGN.md  CHANGELOG.md  README.md
```

### Shared library dependencies

```go
require (
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2  v2.13.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2   v2.2.1
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2     v2.7.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit         v0.1.4
)
```

- **`platform-gincommon/v2` v2.13.0** — HTTP middleware, logging, tracing (OTel OTLP),
  `ObservabilityMiddlewares`, `ProtectedMiddlewares`, `HealthHandler`, `MetricsRegisterer`,
  `MetricsHandler`, `NewSpanTracer`, `InjectTraceContext`, `Config.RequestTimeout`.
  Owns RFC 9457 Problem Details (`pkg/problem`): `AbortWithProblem`, `ClassifyError`,
  `ShouldBindJSON`. `Config.Domain` and `Config.Environment` are required fields.
- **`platform-pgcommon/v2` v2.2.1** — PostgreSQL pool (`pgx/v5`) via `pgcommon.ConfigFromEnv()`,
  migrations (`pkg/migrate.Runner`), `RunInTx`, constraint helpers (`IsUniqueViolation`, etc.),
  `pgmetrics.InitWithIdentity`. `pgcommon.Config.Tracer` wired via `gincommon.NewSpanTracer`.
- **`platform-events/v2` v2.7.0** — SNS publishing via `events.NewSNSPublisher` + `events.WithCodec`.
  Three publishers per notifier (one per `EventType` attribute — dept, plan, role) so SQS filter
  policies can route each to its own queue. `aws-sdk-go-v2/service/glue` for startup schema lookup.
  No transactional outbox, no SQS consumer. `iam-keycloakclient` is not a dependency.
- **`platform-audit` v0.1.4** — AL-5 delivery: `auditoutbox` (Enqueuer, Runner, `AdoptAsBuilt`,
  `ApplySchema`, `CheckEnqueueAccess`, `Requeue`/`Discard`/`Resolve`), `config.FromLookup` for
  every `AUDIT_*` variable (malformed → startup fails), `audit.InitMetrics` (`platform_audit_*`),
  `audittest` in tests. `audittypecheck` is a `go.mod` tool (`make audit-typecheck`).

### Dependency rules (enforced in CI via `go-arch-lint`)

- `domain` — no internal imports; pure value types only.
- `port` — may depend on `domain` only.
- `service` — may depend on `domain` + `port` only.
- `requestctx` — no internal deps.
- `observability` (`internal/adapter/outbound/metrics`) — no internal deps; cross-cutting.
- `adapters_inbound` (`http`) — may depend on `service`/`port`/`domain`/`requestctx`/`observability`/`pgstate`.
- `adapters_outbound` (`postgres`, `valkey`, `events`) — may depend on `port`/`domain`/`observability`/`pgstate` only. Nothing in `core/` ever imports `adapter/`.
- `cmd` — composition root; may depend on everything.

`deepScan: false` is deliberate: a deep scan would flag every DI wire in `main.go` as a cross-layer
dependency, which is how Clean Architecture is supposed to work at the composition root.

## Key Non-Obvious Invariants

> Full file-level detail is in the `.claude/` supplementary docs. The points below are design
> decisions that aren't obvious from code alone.

- **`cmd/main.go`**: Metrics served on a **separate port** (`METRICS_PORT` 9090) so NetworkPolicy
  can gate scrape without granting API access. Shutdown order: `SHUTDOWN_DELAY` → HTTP `Shutdown`
  (30 s) → metrics `Shutdown` (10 s) ∥ audit Runner `Stop` (10–15 s) → `cancelBackground` →
  `shutdownTracing` → `gincommon.Shutdown`. `CATALOG_TTL_SECONDS` parse failure logs a warning and
  falls back to 60 s (not silently zero). `validateRequiredEnv` runs `loadAuditConfig` early, so a
  malformed `AUDIT_*` value (or `AUDIT_SOURCE_SERVICE` ≠ `iam-catalog-admin`) fails startup.
  `/healthz` includes `Runner.Alive()` (never `/readyz`). Audit delivery is observed only through
  platform-audit's `platform_audit_*` (the legacy `iam_catalog_admin_audit_*` were retired in release N+1).

- **`internal/adapter/inbound/http/router.go`**: Both `main.go` and `test/e2e` call the same
  `NewRouter` — route drift between prod and tests is structurally impossible. `RedirectTrailingSlash`
  disabled (empty `:code`/`:id` must 404, not redirect). 1 MB body cap enforced twice:
  `Content-Length` pre-check (immediate 413) + `http.MaxBytesReader` (chunked requests).

- **`internal/adapter/inbound/http/plan_handler.go`**: `parseLimit` uses `json.RawMessage` to
  distinguish absent field (no SET clause), explicit `null` (NULL = unlimited), and integer — this
  is why `domain.PlanPatch` uses a **double pointer** for `workflow_template_limit`/`tender_limit`
  (CAT-D6).

- **`internal/adapter/inbound/http/department_handler.go`**: `Patch` pre-reads the raw JSON body to
  reject `code`/`is_system` with `422 field_immutable` *before* binding to the DTO struct (which
  would otherwise silently drop them).

- **`internal/adapter/inbound/http/middleware.go`**: Defense-in-depth — role gates are enforced at
  route-group level *and* re-checked inside each handler. All operator **and tenant** gates reject
  the `iam-system` and `commercial-system` service identities (those are for CAT-I1/CAT-I2/CAT-I2a/
  CAT-I3 internal reads only, so no write is audited without a human actor).
  `RequireInternalRole` uses an explicit allowlist (`commercialSystemPlanRoutes` map) to admit
  `commercial-system` on exactly `GET /api/v1/internal/plans` (CAT-I2) and
  `GET /api/v1/internal/plans/:code` (CAT-I2a) — any other internal route (including CAT-I3 roles)
  returns `403` for `commercial-system`, even future routes added later.
  `RequireTenantAdminOrOwnerRole` additionally validates that the JWT's `x-tenant-id` matches the
  path `:id` parameter (enforced at middleware AND handler levels).

- **`internal/core/service/role_service.go`**: Roles use **last-write-wins** (no `record_version`).
  `Patch()` calls `s.repo.FindByID()` for the tenant-scoping and platform-default field-locking
  checks, then `s.repo.Update()`. The repo's `Update()` returns `(role, wasRetired, err)` where
  `wasRetired` is computed from the locked pre-image inside the transaction — the service uses this
  value for the SNS notification type, so event type always matches the audit entry even under
  concurrent updates to the same role.

- **`internal/adapter/inbound/http/errors.go`**: `wrapBindErr()` converts all `c.ShouldBindJSON`
  errors to `domain.ErrValidation` with a fixed message — not `err.Error()`. This prevents raw
  Go internal strings like `"EOF"` (empty body) from leaking into RFC 9457 response bodies.

- **`internal/core/service/cache_invalidation.go`**: `invalidateCatalogKey` deletes the `cat:*`
  key immediately and again 2 s later on a detached context (delayed double delete), so a racing
  read can't re-cache the old catalog for a full TTL.

- **`internal/core/service/plan_service.go`**: Mirrors every DB-level CHECK constraint at the
  service layer so violations surface as `400 validation_error`, not raw constraint errors.
  `feature_set` values must be scalars — a nested object/array returns `400 invalid_feature_value`.
  Never reads or writes `tenants.feature_flags` (Core owns that merge at I-8 read time).

- **`internal/adapter/outbound/postgres/db.go`**: `withPool` uses `pgcommon.RunInTx` per call —
  no higher-level `TxRunner` seam (unlike `iam-user-profile`). CAT-1/2/5 writes lock the pre-image
  `FOR UPDATE` and call `enqueueAudit` inside the **same transaction** (CAT-FAIL-3/CAT-D14). The
  library skips (logs + counts) an entry it rejects without failing the write (PA-INV-1); any other
  DB error rolls the write back.

- **`internal/adapter/outbound/postgres/migrate.go`**: Uses the **direct** DSN via
  `MigrationDSNFromEnv()`, bypassing PgBouncer — `pg_advisory_lock` is session-scoped and breaks
  under transaction pooling. `MigrateSchema` is the one entry point (main and every test harness):
  domain migrations, then `AdoptAsBuilt` (needs the table owner) then `ApplySchema` — in that
  order, since `ApplySchema` refuses an unconverted table.

- **`deploy/helm/templates/networkpolicy.yaml`**: API port admits only the gateway namespace +
  named `internalCallers`. Roles are trusted gateway headers, so a namespace-wide rule would let any
  pod act as `platform_operator`. New in-cluster callers must be explicitly added here.

- **`docs/lld/iam-lld-catalog-admin-config-service.md`** (v1.64): Authoritative LLD. Read before
  any contract-level change — carries decision register CAT-D1–CAT-D15 (§16) and error taxonomy
  (§17) that must stay in sync with the code.

## See Also

Detailed reference docs in `.claude/`:
- [Database Schema](database.md) — tables, roles/grants, migrations, triggers
- [API, Caching & Events](api-and-events.md) — endpoints (dept/plan/role), cache keys, `DepartmentCatalogChanged`/`PlanCatalogChanged`/`RoleCatalogChanged` SNS event contracts
- [Request Flows & Concurrency](flows-and-concurrency.md) — write flows, optimistic locking, the Wave-1 migration history
- [Operations](operations.md) — security, observability, configuration, CI/CD
- [Development Guide](development-guide.md) — design decisions, extending, workflow, troubleshooting, error codes

Supplementary docs in the repo root:
- **`README.md`** — onboarding, prerequisites, quick-start, local dev setup
- **`ARCHITECTURE.md`** — detailed architecture narrative
- **`CACHE_DESIGN.md`** — `cat:*` cache design + the consumer-side (`om:*`/`gm:*`) cache reference
- **`CHANGELOG.md`** — Keep a Changelog format; check `[Unreleased]` first for the latest fixes/audits
