# iam-catalog-admin

Catalog / Admin Config Service — the authoritative system of record for the platform's **three**
reference catalogs: `departments` (global, non-tenant-scoped), `plans` (global, non-tenant-scoped),
and `roles` (tenant-scoped, ADR-0009). Departments and plans were extracted from Org & Membership
(`iam-org-membership`) per ADR-0007 Wave 1; roles were added per ADR-0009 (implemented 2026-12-21).

**Repository:** `github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin`
**Module:** Go 1.27.5 · private module · deployed as a single binary from one image (`cmd/catalog-admin-config`)
**Design:** Refines ADR-0007 (departments/plans) and ADR-0009 (roles); LLD **v1.64** (`docs/lld/iam-lld-catalog-admin-config-service.md`). The Wave-1 rollout is complete — this repo is `iam-org-membership`'s sole system of record for all three catalogs.

---

## Mental model

Three catalogs. `departments` is the operator-managed list of departments a tenant may activate
(Engineering, Design, Procurement, Finance, Legal, Tender / BD, Contracts, Planning, HSE, QA / QC,
plus operator-added entries). `plans` is the per-tier baseline entitlement catalog
(`starter`/`pro`/`enterprise`) — this service owns the baseline only; Core Org & Membership owns
the per-tenant override delta (`tenants.feature_flags`) and performs the merge at its own I-8 read
time. `roles` (ADR-0009) is the tenant-scoped role catalog — platform-default roles (`tenant_owner`,
`tenant_admin`, `tender_admin`, `director`, `managing_director`, `member`) have `tenant_id IS NULL`;
tenant admins manage custom roles via CAT-R1/R3. This service never sees tenant PII and is not on
any hot path — writes are rare and operator/admin-driven; department and plan reads are cached.
Every successful write publishes a best-effort cache-invalidation event to `iam-catalog-events` (SNS):
`DepartmentCatalogChanged` (CAT-1/2), `PlanCatalogChanged` (CAT-5/5a), `RoleCatalogChanged`
(CAT-R1/R3), dropping worst-case downstream propagation from ~11 minutes to <1 second.
Every CAT-1/CAT-2/CAT-5/CAT-R1/CAT-R3 write is audited: the write's own transaction enqueues the
entry into `pending_audit_entries`, and `platform-audit`'s outbox Runner delivers it to Audit Log's
AL-5 direct-write ingest — never on the request path (CAT-D14, LLD §7.6.1).

| This service owns | It does NOT own |
|---|---|
| `departments` — the global department catalog, operator-managed lifecycle (create, rename, retire; never hard-deleted) | Credentials, MFA, JWT issuance (Keycloak) |
| `plans` — the three-tier baseline entitlement catalog (limits, SSO flag, branding level, `feature_set`) | The per-tenant feature-flag override delta (`tenants.feature_flags` — Core Org & Membership) |
| `roles` — the tenant-scoped role catalog (ADR-0009): 6 platform defaults + tenant custom roles | Role assignments (Org & Membership owns them) |
| `pending_audit_entries` — a transient delivery buffer for CAT-1/2/5/R1/R3 audit entries (deleted on delivery) | The audit trail itself (Audit Log Service — system of record for the entries) |
| — | Pricing / billing data (Billing Service) |
| — | Usage metering against the entitlement ceilings this service defines (Usage & Metering Service) |
| — | The I-8 hot-path entitlement merge itself (AuthZ Enrichment, via Core) |
| — | Tenant-facing department/plan *management* (`GET /api/v1/tenants/:id/departments` stays in Core) |

---

## Why this service exists

`iam-org-membership` originally owned both tables directly. ADR-0007 splits three low-risk,
tenant-independent concerns out of that service into their own leaf services; this is Wave 1, the
lowest-risk cut — neither table carries a `tenant_id`, neither is RLS-protected, and neither
participates in Org & Membership's I-8 hot-path SQL join. Centralizing both catalogs behind one
small service, independent of the tenant/membership core, means an operator-driven schema edit
(a new department, a plan-tier limit change) can never touch — or be blocked by — anything on the
platform's tightest read path.

This is enforced structurally: `internal/core/service` depends only on `internal/core/port`
interfaces, never on a vendor DB type directly, and `.go-arch-lint.yml` encodes the full
dependency-direction ruleset CI checks on every PR.

---

## API overview

**10 active API endpoints** (CAT-1 through CAT-I2) across three route prefixes, plus two unauthenticated infra routes (`GET /asyncapi` — interactive HTML viewer, `GET /asyncapi.yaml` — raw event contract) that are served independently of the Swagger docs gate. Source of truth: `internal/adapter/inbound/http/router.go`; the generated REST contract is `docs/swagger/swagger.yaml` (`make swag`), not hand-authored. This service's own `CAT-*` ID space has had no retirements yet — see [VERSIONING.md](VERSIONING.md) for what happens once one does.

**Middleware chain:** `ProtectedMiddlewares` (gateway identity headers) → `IdentityBridgeMiddleware` (identity parse) → a route-group role gate (`RequireOperatorRole` / `RequireTenantAdminOrOwnerRole` / `RequireSystemRole`, where applicable) → an in-handler defense-in-depth re-check before any business logic runs. The service trusts gateway-injected headers (`x-user-id`, `x-tenant-id`, `x-tenant-roles`) under mesh mTLS — no JWT parsing.

### Public routes (2) — `/api/v1/*`

| ID | Method & Path | Known callers | Purpose |
|---|---|---|---|
| CAT-6 | `GET /departments` | — | Global catalog listing, `active_only` filter applied in-memory after the cache read |
| CAT-7 | `GET /departments/:id` | `iam-delegation` (scope=department scope_id validation at grant time — DLG-2/DLG-5) | Single department read |

### Tenant routes (4) — `/api/v1/tenants/:id/roles`, `tenant_admin` or `tenant_owner` (ADR-0009)

JWT `x-tenant-id` **must match** the path `:id`. Service identities (`iam-system`, `commercial-system`) are rejected (403) even if they carry a tenant role.

| ID | Method & Path | Purpose |
|---|---|---|
| CAT-R1 | `POST /tenants/:id/roles` | Create a custom role for the tenant. `name` must be `^[a-z0-9_]{1,64}$`; `"member"` and any platform-default name are rejected (400/409) |
| CAT-R2 | `GET /tenants/:id/roles` | List platform defaults + this tenant's custom roles |
| CAT-R3 | `PATCH /tenants/:id/roles/:role_id` | Update `display_name`, `requires_mfa`, or `is_active`. Platform defaults: only `display_name` changeable (422 `platform_role_field_locked` for the others). No `record_version` — last-write-wins |
| CAT-R4 | `DELETE /tenants/:id/roles/:role_id` | Always `405` — retire via CAT-R3 `is_active=false` |

### Internal routes (5) — `/api/v1/internal/*`, mesh-mTLS + NetworkPolicy only

| ID | Method & Path | Caller | Purpose |
|---|---|---|---|
| CAT-I1 | `GET /internal/departments` | `iam-org-membership`, `iam-group-mapping` | Bulk read for consumer cache population (`om:departments`/`gm:departments`) |
| CAT-I2 | `GET /internal/plans` | `iam-org-membership`, Audit Log Service, **Entitlements** (`commercial-system`, CD-19) | Bulk read for consumer cache population (`om:plans`); Audit Log reads `audit_query_window_days` (CAT-D15); Entitlements reads quota columns (CD-16) |
| CAT-I2a | `GET /internal/plans/:code` | **Entitlements** (`commercial-system`, CD-19), `iam-org-membership` | Single-plan read on cache-miss; same `PlanResponse` shape as one item in the CAT-I2 bulk list |
| CAT-I3 | `GET /internal/roles` | `iam-org-membership`, `iam-group-mapping`, `iam-realm-provisioner` (`iam-system` only — `commercial-system` NOT admitted) | Bulk read; `?tenant_id=<uuid>` returns platform defaults + that tenant's custom roles |
| CAT-I3 | `GET /internal/roles/:role_id` | (same callers) | Single role by UUID |

### Operator routes (6) — `/api/v1/operator/*`, `platform_operator` only

| ID | Method & Path | Purpose |
|---|---|---|
| CAT-6a | `GET /operator/departments` | Operator-console department listing (retired included, `record_version` per item) |
| CAT-1 | `POST /operator/departments` | Create a department |
| CAT-2 | `PATCH /operator/departments/:id` | Rename / retire; optimistic-locked |
| CAT-3 | `DELETE /operator/departments/:id` | Always `405` — hard delete is blocked forever |
| CAT-4 | `GET /operator/plans[/:code]` | List or single-tier read (all quota columns) |
| CAT-5 | `PATCH /operator/plans/:code` | PATCH-only — no create/delete, tier set is fixed; all quota fields editable |

Internal routes are "mesh-only" by auth and NetworkPolicy — they still live under the shared `/api/v1` base path.

Every write endpoint re-checks the required role inside the handler (defense-in-depth). Full request/response shapes: `internal/adapter/inbound/http/dto.go` and the handler annotations (`make swag` regenerates `docs/swagger/`).

---

## Input validation

Domain-rule failures are raised as a `*domain.DomainError` wrapping one of the sentinel error
values in `internal/core/domain/errors.go`; `domainToProblem`
(`internal/adapter/inbound/http/errors.go`) maps each sentinel to a typed RFC 9457
`*problem.Error`, which `gincommon.AbortWithProblem` renders as `application/problem+json` (a
field-level `VALIDATION_ERROR` names the field in `validationErrors`). The repository layer
(`wrapConnErr`) classifies Postgres errors by SQLSTATE before they reach HTTP: class
`08`/`53`/`57`/`58` and `55P03` (lock timeout) via `pgstate.IsUnavailable` → `503 DB_UNAVAILABLE`;
class `22` (data exception, e.g. a NUL byte or an out-of-range value) → `400 VALIDATION_ERROR`; a
transport error with no SQLSTATE → `503 DEPENDENCY_UNAVAILABLE`. `domainToProblem` applies the
same SQLSTATE classes to a raw `*pgconn.PgError` that escapes untranslated. An expired request
deadline is left to gincommon's timeout middleware (`503 REQUEST_TIMEOUT`, counted on
`platform_http_request_timeouts_total`), and a client disconnect is recorded as `499`. Anything
else falls back to `500 internal-error` with the detail redacted from the client.

```json
{
  "type": "https://errors.company.com/iam-catalog/optimistic-lock-conflict",
  "title": "Version Conflict",
  "status": 409,
  "detail": "record version conflict (current record_version: 4)",
  "instance": "/api/v1/operator/departments/...",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "errorCode": "OPTIMISTIC_LOCK_CONFLICT",
  "timestamp": "2026-10-18T11:00:00Z"
}
```

All error responses carry `Content-Type: application/problem+json`. Field-level validation errors
(e.g. `field_immutable`) include a `validationErrors` array
(`[{"field": "code", "message": "is immutable"}]`). See LLD §17 for the complete error taxonomy.

### Notable validation rules

| Rule | Enforcement |
|---|---|
| Department `code` format (CAT-1) | Must match `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` — not trimmed, so `" OPS "` is rejected rather than stored as a look-alike of `OPS` (consumers key on `code`). `400 validation_error` with `"field":"code"` |
| Department `name` / plan `display_name` | Trimmed; non-empty, ≤ 200 characters, valid UTF-8, no control characters (`domain.NormalizeDisplayName`). `400 validation_error` with the `field` |
| Operator routes need a real user | The `iam-system` service identity (`x-user-id: iam-system`) gets `403 insufficient_role` on `/api/v1/operator/*` even with `platform_operator` — it is for the internal reads only, and its writes could not be attributed in the audit trail |
| `code`/`is_system` can never be changed via `PATCH` (CAT-2) | The handler pre-reads the raw JSON body and rejects either field with `422 field_immutable` *before* DTO binding would otherwise silently drop them |
| A system department (`is_system=true`) can never be retired or renamed | DB triggers (`prevent_system_department_name_change`, the `chk_system_department_active` CHECK) raise `422 system_name_immutable`/`422 system_department_cannot_be_retired` — a service-layer backstop for the same rule |
| A department is never hard-deletable | `DELETE` always returns `405 method_not_allowed`; the withheld `DELETE` grant and the `prevent_department_delete` trigger back this up even if the route check were ever bypassed |
| `feature_set` values must be scalar (string/bool/number/null) | A nested object/array returns `400 invalid_feature_value`, naming the offending `key` (PLAN-6(d)) |
| `audit_query_window_days` must be ≥ 1 (CAT-5) | `400 validation_error` at the service layer; the `plans_audit_query_window_days_positive` CHECK backs it up |
| `llm_token_quota_monthly` / `api_request_budget_monthly` / `api_rate_limit_rps` must be `null` (unlimited) or `>= 0` (CAT-5) | `400 validation_error` at the service layer; matching `CHECK` constraints back it up |
| Optimistic locking | Both tables carry `record_version` (`touch_row` DB trigger); a version mismatch returns `409 optimistic_lock_conflict` with the current version in the body |
| `plans`' tier set is fixed to the `tenant_plan` ENUM | No create/delete API — a new tier is an ENUM migration plus a seed row, never a plain API call (PLAN-4) |

---

## Architecture

Hexagonal / ports-and-adapters, same layering as `iam-org-membership` scaled down to two
aggregates and no tenant context.

```
iam-catalog-admin/
├── cmd/
│   └── catalog-admin-config/          # Composition root (main.go): pool wiring, migrations, router registration, graceful shutdown;
│                                      #   audit_delivery.go: platform-audit outbox wiring (Enqueuer + Runner)
├── internal/
│   ├── core/
│   │   ├── domain/                    # Department, Plan, BrandingLevel, TenantPlan, AuditEntry builders, DomainError catalogue — no external deps
│   │   ├── port/                      # DepartmentRepository, PlanRepository, Cache, EventNotifier, Logger, WithAuditRequest
│   │   └── service/                   # DepartmentService, PlanService — business logic + cat:* cache read-through (delayed double-delete invalidation)
│   └── adapter/
│       ├── inbound/
│       │   └── http/                  # Gin handlers (CAT-*), DTOs, middleware, router.go, Swagger UI
│       └── outbound/
│           ├── postgres/              # Repository impls (+ in-transaction audit enqueue via platform-audit, audit_outbox.go) + migrations 000001_init_schema (full schema + all plan columns + corrected seed values) (also the pending_audit_entries buffer and plan_trial_profiles with the ENT-D6 seed)
│           ├── valkey/                # Cache adapter (go-redis/v9) — advisory only
│           ├── events/                # SNSEventNotifier (three publishers: dept + plan + role) / NoopEventNotifier, GlueCodec + ValidatingCodec, embedded schemas (department_catalog_changed.json, plan_catalog_changed.json, role_catalog_changed.json)
│           └── metrics/               # iam_catalog_admin_* metrics, built with gincommon's Tier 3 constructors
├── pkg/requestctx/                    # Typed RequestContext{UserID, TenantID, Roles}
├── pkg/pgstate/                       # SQLSTATE class helpers shared by the HTTP and postgres adapters
├── docs/
│   ├── lld/                           # LLD v1.64 — §16 Decision Register + open-question register, §17 error taxonomy
│   ├── observability/                 # Observability Standard: identity/tiers/CI, generated metric inventory, renamed metrics, alert runbooks
│   ├── architecture/                  # Mermaid diagrams inlined in ARCHITECTURE.md
│   └── swagger/                       # Generated REST contract (make swag) — not hand-authored
├── api/                               # asyncapi.yaml (DepartmentCatalogChanged + PlanCatalogChanged event contracts) + embed.go
├── deploy/                            # Helm chart, monitoring alerts (each with a runbook link), SLO burn-rate rules, SNS/SQS infra reference
├── scripts/                           # validate_metrics.py, merge_coverage.py, init-floci.sh, patch-swagger-extensions.py
├── .github/                           # workflows/ + scripts/ (metricslint.sh, metrics-inventory.py, check-alert-runbooks.py, arch-lint, coverage gate, helm-check, …)
└── test/                              # test/unit (black-box), test/postgres (real Postgres), test/integration (floci), test/e2e, test/dbseed
```

See `ARCHITECTURE.md` for the full layer diagram, package dependency graph, request/write flows,
cache strategy, and the explicit list of things this service deliberately does **not** have (RLS,
tenant context, transactional outbox, inbound SQS consumer) and why, plus the "Event and outbox
flow" section on `DepartmentCatalogChanged` best-effort SNS publishing.

### Dependency rules (enforced by `go-arch-lint` in CI)

| Component | May depend on |
|---|---|
| `domain` | Nothing internal |
| `port` | `domain` only |
| `service` | `domain`, `port` only |
| `requestctx` | Nothing internal |
| `observability` (`adapter/outbound/metrics`) | Nothing internal — a documented cross-cutting leaf, imported by the inbound HTTP adapter, the outbound Valkey/Postgres adapters and `cmd` |
| `adapters_inbound` (`http`) | `service`, `port`, `domain`, `requestctx`, `observability` |
| `adapters_outbound` (`postgres`, `valkey`, `events`) | `port`, `domain`, `observability`, `pgstate` |
| `docs_swagger` / `api_embed` | Nothing internal |
| `cmd` | Everything above |

`go-arch-lint check --project-path .` currently passes clean with **zero violations**, run in
`validate-test.yml` on every PR and locally by `make arch-lint` (part of `make ci`).

### Storage

PostgreSQL is the only store. Two AWS services are used, both optional and both for the event path: SNS
(`iam-catalog-events`, when `CATALOG_SNS_TOPIC_ARN` is set, for both `DepartmentCatalogChanged` and
`PlanCatalogChanged`) and the Glue Schema Registry (one startup `GetSchemaByDefinition` lookup per
produced schema, when `GLUE_REGISTRY_NAME` is set). No Row-Level Security: no table
has a `tenant_id` column, so there is nothing to isolate. A single `catalog_admin_app` DB role
with `SELECT`/`INSERT`/`UPDATE` on both catalog tables (no `DELETE` grant — hard delete is also
trigger-blocked, defense in depth), plus `SELECT`/`INSERT`/`UPDATE`/`DELETE` on the `pending_audit_entries` buffer
(created by `000001`, adopted by `platform-audit`), whose rows are removed once Audit Log accepts them. Advisory-only Valkey
cache (`cat:departments`/`cat:plans`, 60s TTL) fronts Postgres for the two public read routes.

### Shared library dependencies

| Library | Version | Purpose |
|---|---|---|
| `platform-gincommon/v2` | v2.12.0 | HTTP middleware (incl. the 30 s request timeout), Zap logging, OTel tracing (`InitTracingWithConfig`, `NewSpanTracer`), metrics (`MetricsHandler`, Tier 3 constructors, `NewSharedHistogramVec`), RFC 9457 Problem Details (`pkg/problem`, `gincommon.AbortWithProblem`), the observability registry and `metricslint` |
| `platform-pgcommon/v2` | v2.2.1 | pgx/v5 pool, migrations, statement/lock timeouts (`SET LOCAL` per transaction), structured error helpers (`IsConnectionException`/`IsInsufficientResources`/`IsOperatorIntervention`/`IsQueryCanceled`/`IsSystemError`/`IsLockNotAvailable`/`SQLState`), `platform_db_*` metrics — used **without** the `GUCProvider` option, since there is no RLS/tenant GUC to bridge |
| `platform-events/v2` | v2.6.0 | SNS publishing via `events.NewSNSPublisher` + `config.LoadSNS()`, with a `WithCodec` Glue codec (no outbox, no SQS consumer). Three publishers: one per event type (`DepartmentCatalogChanged` / `PlanCatalogChanged` / `RoleCatalogChanged`) so SQS filter policies can route each independently. Owns `platform_messages_published_total` and `platform_dependency_request_seconds` |
| `platform-audit` | v0.1.3 | AL-5 audit delivery in outbox mode: `auditoutbox.Enqueuer` (in-transaction enqueue), `auditoutbox.Runner` (leased claim, retry/backoff, parking), the `pending_audit_entries` schema adoption, `AUDIT_*` config (`config.FromLookup`), `platform_audit_*` metrics and the `audittypecheck` lint |

**Direct dependency: `platform-events/v2` v2.6.0** — SNS publishing goes through
`platform-events.Publisher` (`events.NewSNSPublisher`). There's no transactional outbox and no SQS
consumer. The payload is **Glue-framed like every IAM event**: `events.WithCodec(ValidatingCodec(GlueCodec))`
validates it against the embedded schema and prepends the Glue header, with the version resolved
once at startup by definition from the `iam-catalog-events` registry. The Glue client is
constructed inside the events adapter via `NewGlueCodecFromEnv`, which resolves region/endpoint
from `plateventsconfig.LoadSNS()`. Set `GLUE_REGISTRY_NAME=iam-catalog-events` with
`CATALOG_SNS_TOPIC_ARN` (required outside dev); `make docker-up` provisions both in floci.

---

## Integrating with other services

### 1. Prerequisites

Mesh mTLS reachability to this service; no auth beyond the gateway-header contract
(`x-user-id: iam-system`, `x-tenant-id: <any well-formed UUID>`, `x-tenant-roles: iam-system`) for
the two internal bulk endpoints. There is no JWT parsing in this service — the gateway/mesh has
already done it.

### 2. Core Org & Membership — the primary consumer

Core Org & Membership is the primary consumer, via an outbound client
(`internal/adapter/outbound/catalogadmin` in that repo) wrapped by a caching decorator
(`service.CatalogService`) that implements the read side with a 600s primary / 24h
stale-if-error two-tier cache. See `CACHE_DESIGN.md` for the TTL/invalidation rules a new
consumer should replicate.

- **Bulk read** — `GET /api/v1/internal/departments` / `GET /api/v1/internal/plans` (CAT-I1/CAT-I2).
  Cache the response for ~600s; on a live-call failure, fall back to your own longer-lived
  stale-if-error copy before ever failing an admin/JIT write path outright (LLD §9, CAT-FAIL-2).
- **Optimistic locking** — every write (CAT-2, CAT-5) takes `record_version` and returns `409
  optimistic_lock_conflict` with the current version on mismatch; re-fetch and retry.

### 3. Group Mapping Service

`iam-group-mapping` calls CAT-I1 (`GET /api/v1/internal/departments`) to populate its own
`gm:departments` cache with the same primary/stale-if-error pattern Core uses. `catalog-groupmap-q`
SQS (subscribed to `iam-catalog-events` with `EventType: DepartmentCatalogChanged` filter) lets
iam-group-mapping invalidate its cache immediately on department changes rather than waiting for the
600 s TTL. There is no separate endpoint to integrate against — CAT-I1 is the shared internal
bulk-read used by all three mesh consumers.

### 4. Handling errors

Every non-2xx response is an RFC 9457 `application/problem+json` body (see the example above). See
`docs/lld/iam-lld-catalog-admin-config-service.md` §17 for the complete error taxonomy. A `503
catalog_unavailable` a *consumer* returns means this service (or its own cache) had nothing to
serve at the time of the call — that code is emitted by the consumer, not by this service itself.

### 5. Rate limits

No generic per-caller/per-endpoint rate limiter exists in `internal/adapter/inbound/http/` —
inbound throttling, if any, is the gateway's concern. Writes are rare and operator-driven by
design, so there is no invite-style business-logic throttle the way `iam-org-membership` has for
P-6.

---

## Local development

### Prerequisites

- Go 1.27.5+ (must match `go.mod`)
- Docker (for Postgres + Valkey — `make docker-up`, and for the testcontainers-backed
  `test-postgres`/`test-e2e` tiers)
- `GOPRIVATE=github.com/BCBP-SOLUTIONS-FZC-LLC/*` for the private `platform-*` modules

### Setup

```sh
git clone https://github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin
cd iam-catalog-admin
make setup       # copy .env-example → .env; install .githooks/pre-commit (run once before anything else)
make docker-up   # start Postgres + Valkey + Floci (SNS/SQS/Glue emulator)
make run         # start the server on :8081 (metrics on :9090; kills the port first)
```

Local ports are offset from `iam-org-membership`'s own local stack (which uses `5534`/`6380`) so
both services can run side by side: Postgres on `5535`, Valkey on `6381`.

### Common commands

Run `make help` for the full list.

| Command | Description |
|---|---|
| `make setup` | Copy `.env-example` → `.env`; install `.githooks/pre-commit` |
| `make tidy` / `make fmt` / `make fmt-check` / `make vet` | Go basics; `fmt-check` mirrors CI, does not modify files |
| `make lint` | Alias for `make vet` — no `golangci-lint` config yet |
| `make arch-lint` | `go-arch-lint` against `.go-arch-lint.yml` (the same script CI runs) |
| `make audit-typecheck` | platform-audit's `audittypecheck`: emitted audit entry types vs Audit Log's taxonomy (warnings; CI step) |
| `make validate-metrics` | Check metric names/suffixes against the observability standard (and that every collector uses a gincommon constructor) |
| `make metrics-lint` | platform-gincommon's `metricslint` on the production scrape, rule/dashboard references, metric-inventory drift, and every alert's runbook link |
| `make metrics-inventory` | Regenerate `docs/observability/metric-registry.md` |
| `make mod-verify` | `go mod verify` |
| `make vuln-check` | `govulncheck ./internal/... ./pkg/...` |
| `make test-unit` | Black-box `test/unit` + white-box adapter tests — no Docker |
| `make test-postgres` | Real Postgres via testcontainers — migrations + repositories + triggers |
| `make test-integration` | Glue + SNS + SQS event tests against floci (requires Docker) |
| `make test-e2e` | Full HTTP stack (real router + middleware) against real Postgres + Valkey |
| `make test-e2e-binary` | The real compiled binary against the docker-compose stack + a fake Audit Log (`make build` and `make docker-up` first) |
| `make test-ci` | unit + postgres + integration + e2e with `-race` + merged coverage, as CI runs it |
| `make race` | Unit + white-box tests with `-race` |
| `make run` | Run the server locally (kills `APP_PORT` first) |
| `make build` | Compile to `bin/catalog-admin-config` |
| `make cover` / `make cover-func` | Merged unit+postgres+integration+e2e coverage report (requires Docker) |
| `make ci` | `tidy` + `fmt-check` + `vet` + `lint` + `arch-lint` + `validate-metrics` + `metrics-lint` + `test-ci` + `build` |
| `make docker-up` / `make docker-down` | Start/stop Postgres + Valkey + Floci |
| `make extract-schemas` / `schema-check` / `schema-validate` / `schema-register` / `schema-verify` / `schema-prune` | `DepartmentCatalogChanged` schema governance (schema-gov + Glue) |
| `make swag` / `make swag-check` | Regenerate / verify freshness of the Swagger REST contract |
| `make install-hooks` | Install `.githooks/pre-commit`; also run by `make setup` |
| `make clean` | Remove `bin/`, `.coverage/`, coverage files |

### Running a single test

```sh
go test ./test/unit/... -run TestDepartmentService_Patch_OptimisticLockConflict -v
go test ./test/postgres/... -tags=integration -run TestPlanRepository_SeededTiersAndPatch -v
go test ./test/e2e/... -tags=e2e -run TestE2E023_PatchDepartment_SystemDeptCannotBeRetired -v
```

### Calling the API locally

```sh
BASE=http://localhost:8081
OP='-H "x-user-id: 11111111-1111-1111-1111-111111111111" -H "x-tenant-id: 22222222-2222-2222-2222-222222222222" -H "x-tenant-roles: platform_operator"'

curl -s $OP -X POST $BASE/api/v1/operator/departments \
  -H "Content-Type: application/json" -d '{"code":"LEGAL_OPS","name":"Legal Ops"}'

curl -s -H "x-user-id: 1" -H "x-tenant-id: 22222222-2222-2222-2222-222222222222" -H "x-tenant-roles: tenant_admin" \
  $BASE/api/v1/departments
```

### Developer tools

Interactive Swagger UI (custom BCBP theme) is served at `/swagger/*any`.

```bash
open http://localhost:8081/swagger/index.html
```

`DOCS_ENABLED`/`DOCS_AUTH_TOKEN` gate the Swagger UI (`/swagger/*any`) in production. The
`/asyncapi` (interactive HTML viewer) and `/asyncapi.yaml` (raw YAML) routes are **not** gated —
they are served unauthenticated at all times, like `/healthz` and `/readyz`.

```bash
open http://localhost:8081/asyncapi        # interactive event catalog
open http://localhost:8081/asyncapi.yaml   # raw AsyncAPI 3.0 YAML
```

---

## Testing domain events locally

`make docker-up` starts Floci (`floci/floci:2.6.0-compat`) alongside Postgres and Valkey.
`scripts/init-floci.sh` provisions the `iam-catalog-events` SNS topic and the
`catalog-orgm-q`/`catalog-groupmap-q` SQS queues automatically on container start.

To activate `SNSEventNotifier` locally, uncomment the AWS vars in `.env-example` (or copy them to
`.env`):
```bash
CATALOG_SNS_TOPIC_ARN=arn:aws:sns:ap-south-1:000000000000:iam-catalog-events
AWS_REGION=ap-south-1
AWS_ACCESS_KEY_ID=test
AWS_SECRET_ACCESS_KEY=test
AWS_ENDPOINT_URL=http://localhost:4568
```

Then `make run` and create/patch a department (CAT-1/CAT-2). Inspect messages in the queue:
```bash
aws --endpoint-url http://localhost:4568 --region ap-south-1 \
  sqs receive-message \
  --queue-url http://localhost:4568/000000000000/catalog-orgm-q
```

Browse the full SNS/SQS topology visually at **http://localhost:4501** (Floci-UI).

Without `CATALOG_SNS_TOPIC_ARN` set, `NoopEventNotifier` is used — writes still succeed; consumers
propagate via the TTL chain instead (see `CACHE_DESIGN.md`).

---

## Testing

Tiered like `iam-org-membership`'s layout (scaled down — no inbound SQS consumer or outbox to
cross-service-test; outbound SNS publishing is unit-tested via `mock.Publisher`, and the floci
`test/integration` tier covers Glue framing end to end):

- **`test/unit/`** (package `unit_test`) — hand-rolled fakes implementing `port.DepartmentRepository`
  / `port.PlanRepository` / `port.Cache` directly, no mocking library, no DB;
  `audit_types_test.go` checks every emitted entry type against Audit Log's taxonomy
  (`audittest`, with `config.plan.trial_profile.updated` declared pending).
- **`internal/**/*_test.go`** (white-box) — handler, adapter, domain, and helper tests that need
  package-private access (`pgstate.IsOperatorOrSystemError`, `requireOperator`, `withPool`, `envOr`, ...).
- **`test/postgres/`** (package `postgres_test`, tag `integration`) — real Postgres via
  testcontainers; doubles as the migration test (applies every migration from scratch every run).
- **`test/e2e/`** (package `e2e_test`, tag `e2e`) — boots the actual production router (same
  middleware chain, same route table as `main.go`) behind an `httptest.Server`, against a real
  Postgres + a real Valkey-protocol server (miniredis), and drives it with plain `net/http` calls
  carrying gateway-style headers.
- **`test/integration/`** (tag `integration`) — floci Glue + SNS + SQS: `DepartmentCatalogChanged`
  goes out Glue-framed with the registered `dataschema`, and an unregistered definition fails
  startup.
- **`test/e2ebinary/`** (tag `e2ebinary`) — the real compiled binary (`make build`) over HTTP against the docker-compose stack (Postgres, Valkey, floci SNS/SQS/Glue) and a fake Audit Log, `-tags=e2ebinary` — the one tier that runs `main()`: readiness, metrics port and identity, a department write end to end (Glue-framed event on `catalog-orgm-q`, audit entry delivered), the `iam-system` refusal, startup failure on missing env, graceful shutdown. Not in `test-ci`'s coverage; CI runs it as the parallel `e2e-binary` job (iam-authz-enrichment's pattern). Run locally with `make build &&
  make docker-up && make test-e2e-binary`.

Every test in `test/postgres`/`test/e2e` calls `t.Parallel()` (except the three platform-audit Runner
tests, `TestAudit_DeliveryEndToEnd`/`TestAudit_AsBuiltAdoption`/`TestAudit_AdminTool`: one Runner per
process) — each spins up its own fully
isolated Postgres container (e2e also gets its own `miniredis` + `httptest.Server`), so they run
concurrently rather than paying the ~1s container-boot cost one test at a time. `test/postgres`
runs in ~8s and `test/e2e` in ~50s on a 10-CPU machine (down from ~31s/~220s before
parallelization). The e2e tier's Go timeout is 7 minutes; on a machine where other suites are
loading Docker it can take longer, so run it alone with a bigger `-timeout` there.

### Canonical tests (do not break)

- **`test/e2e/roles_test.go`'s `TestRoles_AppRoleHasNoBYPASSRLS`** — queries `pg_roles.rolbypassrls`
  against a real Postgres and fails the build if `catalog_admin_app` ever holds it, closing the one
  privilege-escalation path a role-grant regression could open.
- **`internal/adapter/outbound/postgres/repo_whitebox_test.go`'s `TestDeptUpdateFromTx_OCCConflict`
  / `TestPlanUpdateFromTx_OCCConflict`** — exercise the exact optimistic-lock probe path `Update()`
  runs in production (both functions are called directly by `Update()`, not duplicated inline), so
  a regression here is a regression in the shipped code path, not just a copy of it.

### Coverage

`.github/scripts/coverage-gate.sh` reads `go tool cover -func=coverage.out`'s total and fails below
`COVERAGE_THRESHOLD` (pinned to **98%** in `validate-test.yml` — this service's own established
baseline). Coverage is measured over `./internal/...` and `./pkg/...`, merged across the
unit/postgres/integration/e2e suites (`.coverage/{unit,postgres,integration,e2e}.out`) via
`scripts/merge_coverage.py` (max-count strategy). The merged total was last measured at
**99.9%** (2026-10-04); the one uncovered statement is an unreachable `json.Marshal` error branch.
`cmd/` is outside the gate: its helpers are unit-tested (including `buildEventCodec` against a fake
Glue endpoint), and `main()`'s router wiring is the same `NewRouter` the e2e tier boots.

---

## Environment variables

The service will not start without the variables marked **required**
(`cmd/catalog-admin-config/main.go::validateRequiredEnv`).

| Variable | Example | Default | Purpose |
|---|---|---|---|
| `APP_ENV` | `prod` | `dev` | One of `local`/`dev`/`test`/`staging`/`prod` (anything else, e.g. `production`, fails startup); `prod`/`staging` enforce TLS checks (e.g. `rediss://`) |
| `APP_NAME` | `iam-catalog-admin` | `iam-catalog-admin` | `service` metric label (must match the `iam_catalog_admin_` metric prefix), OTel service name |
| `OBSERVABILITY_DOMAIN` | `iam` | `iam` | `domain` metric label (Enterprise Platform Observability Standard) |
| `APP_PORT` | `8081` | `8081` | HTTP listen port (API) |
| `METRICS_PORT` | `9090` | `9090` | `/metrics` listen port — a separate `http.Server` from `APP_PORT`, so a NetworkPolicy can grant Prometheus scrape access without also granting API access |
| `BUILD_VERSION` | `v1.0.0-abc123` | `dev` | CI-injected build tag |
| `SHUTDOWN_DELAY` | `5s` | `5s` | Serve this long after SIGTERM before draining, so endpoint removal propagates first |
| `GOMEMLIMIT` | `230MiB` | — | Go GC soft memory limit (Helm sets ~90% of the 256Mi limit) |
| `CATALOG_TTL_SECONDS` | `60` | `60` | `cat:departments`/`cat:plans` cache TTL (LLD §6/§12) |
| `DATABASE_URL` | `postgres://...` | — | Full DSN; overrides individual `PG_*` vars. **Required** unless `PG_HOST`+`PG_USER`+`PG_PASSWORD` are all set |
| `PG_HOST`/`PG_PORT`/`PG_USER`/`PG_PASSWORD`/`PG_DBNAME`/`PG_SSLMODE` | — | `localhost`/`5432`/—/—/`catalog_admin`/`require` | DSN parts, used only when `DATABASE_URL` is unset (local dev); with `DATABASE_URL`, put `sslmode` in the URL |
| `PG_MAX_CONNS`/`PG_MIN_CONNS` | `10`/— | `10`/pgcommon default (2, or 0 with `PG_BOUNCER_MODE=true`) | Pool sizing |
| `PG_STATEMENT_TIMEOUT`/`PG_LOCK_TIMEOUT` | `5s`/`2s` | unset (server setting) | Applied by pgcommon with `SET LOCAL` per transaction (PgBouncer-safe), not to migrations; a timeout answers `503 db_unavailable` |
| `PG_SLOW_QUERY_THRESHOLD` | `200ms` | `200ms` | Slow-query WARN log and `platform_db_slow_queries_total` |
| `PG_BOUNCER_MODE` | `true` | `false` | Set when fronted by PgBouncer transaction pooling |
| `MIGRATION_DATABASE_URL` | ... | — | **Required if** `PG_BOUNCER_MODE=true` (and `DATABASE_URL` is unset) — migrations must bypass PgBouncer (session-scoped advisory lock) |
| `VALKEY_URL` | `rediss://...` | — | **Required.** Cache endpoint; must be `rediss://` in `production`/`staging` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `otel-collector.observability.svc.cluster.local:4317` | `localhost:4317` | OTLP gRPC collector. The TracerProvider is always installed, with `APP_NAME` as `service.name` |
| `OTEL_TRACES_EXPORTER` | `none` | — | `none` turns trace export off (local dev without a collector) |
| `OTEL_EXPORTER_OTLP_INSECURE`/`OTEL_TRACES_SAMPLER_RATIO`/`OTEL_PROPAGATOR_BAGGAGE`/`OTEL_TRACES_IGNORE_REMOTE_PARENT_SAMPLED` | `false`/`0.1`/`false`/`false` | dev/local: `true`/`1.0`; otherwise `false`/`0.1`; `false`; `false` | platform-gincommon tracing options |
| `LOG_LEVEL`/`LOG_SAMPLING` | `info`/`false` | `debug` in dev/local, else `info`/`false` | platform-gincommon logger |
| `DOCS_ENABLED` | `true` | `false` | Toggles the Swagger UI at `/swagger/*any` (`make swag` regenerates `docs/swagger/` from handler annotations). Active by default outside `production`; in `production` it takes `DOCS_ENABLED=true` and is bearer-token-gated by `DOCS_AUTH_TOKEN` (a warning is logged if enabled there without one) |
| `DOCS_AUTH_TOKEN` | `s3cr3t` | — | Bearer token required to reach `/swagger/*any` when `DOCS_ENABLED=true` in `production` |
| `AUDIT_LOG_BASE_URL` | `http://localhost:8088` | `http://iam-audit-log.iam.svc.cluster.local:8080` (Helm) | **Required outside dev** (`validateRequiredEnv`). Audit Log's internal API base URL (LLD §7.6.1). Unset (dev/local/test only) = audit delivery off; CAT-1/2/5 entries accumulate durably in `pending_audit_entries` until it is set |
| `AUDIT_SOURCE_SERVICE` | `iam-catalog-admin` | `iam-catalog-admin` | `source_service` on every entry; must equal `iam-catalog-admin` or startup fails. Entries carry Audit Log's platform tenant (`…00b1`), written at enqueue — there is no tenant variable |
| `AUDIT_DELIVERY_INTERVAL`/`AUDIT_DELIVERY_BATCH_SIZE`/`AUDIT_LOG_TIMEOUT` | `5s`/`50`/`5s` | `5s`/`50`/`5s` | Runner tick (1s–1m), rows claimed per tick, per-request AL-5 timeout (1s–25s). Other `AUDIT_*` knobs (`AUDIT_DELIVERY_CLAIM_LEASE`, default max(1m, timeout + 35s); `AUDIT_DELIVERY_BACKOFF_MAX`, 5m; `AUDIT_DELIVERY_MAX_ATTEMPTS`, 50) are platform-audit's. Every value is validated by `config.FromLookup`: a malformed one fails startup |
| `CATALOG_SNS_TOPIC_ARN` | `arn:aws:sns:...:iam-catalog-events` | — | Enables `SNSEventNotifier` (`DepartmentCatalogChanged`); unset = `NoopEventNotifier`. Needs `AWS_REGION` (+ `AWS_ENDPOINT_URL` for Floci) |
| `GLUE_REGISTRY_NAME` | `iam-catalog-events` | — | Glue-frames the event; **required with** `CATALOG_SNS_TOPIC_ARN` outside dev |

---

## Security

| Topic | Guidance |
|---|---|
| **No RLS, no tenant context anywhere** | Neither table has a `tenant_id`; there is nothing to isolate. `IdentityBridgeMiddleware` parses the gateway-injected identity for role checks only — it does not bridge into any Postgres GUC (contrast with `iam-org-membership`, which does) |
| **Write authorization is a service-layer role check, not a DB mechanism** | `RequireOperatorRole`/`RequireSystemRole` middleware plus an in-handler re-check on every write and every internal route (defense-in-depth). Operator routes refuse the `iam-system` service identity |
| **Identity headers are trusted, so the network is the boundary** | Roles arrive as gateway-injected headers. The NetworkPolicy admits the API port only from the gateway namespace and `networkPolicy.internalCallers` (org-membership, group-mapping, audit-log, delegation by `app.kubernetes.io/name`; Entitlements via `commercialCallers`), not the whole namespace — add any new in-cluster caller there |
| **Cache poisoning surface is bounded** | Valkey is advisory-only (CAT-FAIL-1) — even a compromised `cat:departments`/`cat:plans` entry propagates no further than any other stale-data scenario every consumer already tolerates |
| **Audit trail lives in Audit Log, not here** | CAT-1/2/5 entries are delivered to AL-5 as the `iam-system` principal under the platform-scope tenant sentinel. Audit Log admits the caller by its mesh principal, so the Helm `serviceAccount.name` is set explicitly to `iam-catalog-admin` (a derived name would get `403` on every call). The Helm NetworkPolicy opens egress to Audit Log (`networkPolicy.auditLogEgress`) only when `AUDIT_LOG_BASE_URL` is set |
| **No Keycloak credential of any kind** | This service never calls the Keycloak Admin API — it has no admin-API dependency of any kind |
| **No tenant PII** | Neither catalog table has ever held personal data. Undelivered `pending_audit_entries` rows carry the acting operator's user ID, IP and user agent until Audit Log accepts them (LLD §15.1) |


---

## Observability

### SLOs (published contract)

| Route | Method | p99 Latency | Notes |
|-------|--------|------------|-------|
| `/api/v1/internal/departments` (CAT-I1) | GET | **≤ 30 ms** | Cache-backed; consumers (iam-group-mapping, iam-org-membership) should alert on p99 > 500 ms at their dependency metric |
| `/api/v1/internal/plans` (CAT-I2) | GET | **≤ 30 ms** | Cache-backed; iam-audit-log polls this on a configurable interval with a stale-if-error fallback |
| `/api/v1/internal/plans/:code` (CAT-I2a) | GET | **≤ 30 ms** | Direct Postgres read (no whole-catalog cache); called by Entitlements on individual plan cache-miss |
| `/api/v1/operator/departments` CAT-6/7 (public reads) | GET | **≤ 15 ms** cache hit / **≤ 40 ms** cache miss | |
| CAT-1/CAT-2/CAT-4/CAT-5 (writes) | POST/PATCH | **≤ 100 ms** | Optimistic-lock retry on conflict counted separately |

**Consumer alerting guidance for CAT-I1:** consumers that record a `platform_dependency_request_seconds{dependency=catalog,method=GET,path=/api/v1/internal/departments}` histogram should fire a warning alert when p99 > 500 ms — this indicates Valkey cache pressure or a slow DB query on the catalog side, not a normal cache-miss cost.

### Metrics

`iam_catalog_admin_`-prefixed (`internal/adapter/outbound/metrics/metrics.go`, the observability
standard's `<domain>_<service>_<metric>` naming, `{domain, service, environment}` labels; the older
`catalog_admin_*` names were removed):
`iam_catalog_admin_requests_total{route,status}` / `iam_catalog_admin_request_duration_seconds{route}`
(this service's own business-level request rollup, a **Histogram** — LLD §11.2, CAT-D13 §16 —
feeding both the §11.1 SLOs above and `deploy/monitoring/slo-rules.yml`'s burn-rate alerts),
`iam_catalog_admin_writes_total{table,op}`, `iam_catalog_admin_optimistic_lock_conflicts_total{table}`
(feeds the §11.5 alert), `iam_catalog_admin_cache_hits_total{key}` /
`iam_catalog_admin_cache_misses_total{key}`, plus the Tier 1 HTTP request metrics
(`platform_http_requests_total`/`platform_http_request_duration_seconds`) `platform-gincommon` registers
automatically for every route, and the `platform_db_*` pool/query instruments (platform-pgcommon). Audit delivery
is observed only through `platform-audit`'s own `platform_audit_*` metrics, its alert rules and its dashboard
(`deploy/monitoring/dashboards/platform-audit.json`); the legacy `iam_catalog_admin_audit_*` metrics and
`IAMCatalogAdminAudit*` alerts were retired with platform-audit release N+1.

The collectors are built with platform-gincommon's Tier 3 constructors, which inject the identity
and reject a non-standard name or label at startup. `docs/observability/` holds the full
implementation notes, the generated metric inventory (`make metrics-inventory`), the renamed
metric names and one runbook per alert — every alert's `runbook` annotation points there.

### Tracing and logs

`gincommon.InitTracingWithConfig` (always installed, same identity as metrics; OTLP export is a
no-op until `OTEL_EXPORTER_OTLP_ENDPOINT` is set, and `OTEL_TRACES_EXPORTER=none` turns it off),
plus a `db.query` span per query via `gincommon.NewSpanTracer` (wired into the pgcommon pool);
`platform-audit` adds a `platform_audit.enqueue` span per enqueue and an `otelhttp` client span per AL-5 call.
Structured logs (Zap) via `platform-gincommon/v2/pkg/logger`.

---

## Deployment

### Container image

Single binary (`bin/catalog-admin-config`), no second process — this service has nothing to
reconcile, unlike `iam-org-membership`'s `cmd/reconciler`. The audit delivery loop
(`platform-audit`'s `auditoutbox.Runner`) is a goroutine inside that same process, one per pod
(replicas never double-claim — the Runner claims rows under a lease).

```sh
make build   # bin/catalog-admin-config
```

Three-stage `Dockerfile`, every base image pinned to a SHA digest: a `golang:1.27.5-alpine`
builder; a `debian:bookworm-slim` `certs` stage, whose patched CA bundle (ca-certificates
deb12u2, DLA-4845-1) replaces distroless's until distroless ships it; and the
`gcr.io/distroless/static-debian12:nonroot` runtime (no shell, non-root UID 65532), into which
only the one compiled binary and that CA bundle are copied. `EXPOSE 8081 9090`.

### Helm chart

`deploy/helm/` renders one `Deployment` — no `CronJob`, unlike `iam-org-membership`'s seven. HPA:
`minReplicas: 2` / `maxReplicas: 4`, CPU 70% / memory 75%. PDB `minAvailable: 1`. Resources: CPU
`100m`/`500m`, Memory `128Mi`/`256Mi`. `terminationGracePeriodSeconds: 55` (5s `SHUTDOWN_DELAY` so the
endpoint removal propagates before the listener closes, then the 30s API drain, then the 10s metrics
drain in parallel with the audit Runner's `Stop` (10–15s), + 5s flush — no event outbox to drain). `GOMEMLIMIT: 230MiB` (~90% of the memory limit; keep the two in step). The
NetworkPolicy admits the API port from the gateway namespace and `networkPolicy.internalCallers`
only, and `DOCS_AUTH_TOKEN` is an optional secret (`optionalEnvFromSecret`). A writable `/tmp` `emptyDir` is mounted despite
`readOnlyRootFilesystem: true`, since anything in the process or its dependencies that assumes a
writable temp dir would otherwise fail at the syscall.

### Migration safety

Since this service had never been deployed, its original schema was consolidated into one
`000001_init_schema` migration (`internal/adapter/outbound/postgres/migrations/`), which now
contains the full schema including all plan columns (`audit_query_window_days`, the three
metered-quota columns `llm_token_quota_monthly`/`api_request_budget_monthly`/`api_rate_limit_rps`
added for CD-16, and corrected seed values per Commercial HLD §6.2), rather than an incremental
history with dead expand/contract steps to carry forward. PR #36 also folded the former
`000002_pending_audit_entries` (the audit delivery buffer) and `000003_plan_trial_profiles` (with the
six ENT-D6 seed rows) into it, so `000001` is the only migration. A database that applied the old
files records version 2 or 3 in `pgcommon_migrations`; the runner finds no such version in the
source and startup fails with `ErrVersionNotInSource` (it is never treated as up to date). Recreate
such a database from `000001`. Startup runs
`MigrateSchema`: the domain migrations, then `AdoptAuditOutbox` — `platform-audit`'s
`auditoutbox.AdoptAsBuilt(AsBuiltCatalogAdmin)` converts the as-built table to the library's shape
and `auditoutbox.ApplySchema` applies the library's own migrations (tracked in
`platform_audit_schema_migrations`). `auditoutbox.FinishAdoption` runs between the two (release N+1,
the contract): it drops the compatibility trigger release N installed, so the library schema moves
past version 1 and a pre-library pod's insert is refused. The whole step runs under its own 60s timeout so a wedged advisory lock from a prior
crashed pod fails fast with a diagnosable log line.

### platform-audit go-live and rollback (per environment)

Audit entries (CAT-1, CAT-2, CAT-5, CAT-5a) are delivered by platform-audit's outbox Runner (platform-audit `docs/guides/iam-adopters.md` §5.2, §6). This release is release N+1 of the as-built conversion (platform-audit LLD §19.3): no environment ran release N in production, so the contract followed without a wait.

Before go-live:
- [ ] **Audit Log admits this service:** `cluster.local/ns/iam/sa/iam-catalog-admin` and the `iam-catalog-admin` pod label are in iam-audit-log's chart values; verify they are deployed here.
- [ ] **Admission verified from a pod:** the Runner logs its `Client.Probe` result at start; it must be `ProbeAdmitted`. Otherwise every delivery waits as `not_admitted` and `PlatformAuditNotAdmitted` fires.
- [ ] **`AUDIT_LOG_BASE_URL`** points at Audit Log (Helm default `http://iam-audit-log.iam.svc.cluster.local:8080`; required outside dev).
- [ ] **Audit Log is at least v0.2.0** in this environment: `config.plan.trial_profile.updated` (CAT-5a) is in its taxonomy only from v0.2.0. On an older Audit Log, CAT-5a entries wait as `skew` (`PlatformAuditUnknownEntryType`) and deliver once it is upgraded.
- [ ] **The migrator owns `pending_audit_entries`** in this environment (`MIGRATION_DATABASE_URL`), so `AdoptAsBuilt` can convert it.
- [ ] **Monitoring:**
  - the chart's `<fullname>-platform-audit` `PrometheusRule` is loaded;
  - Alertmanager routes `alertname=~"PlatformAudit.*", service="iam-catalog-admin"` to the IAM platform team (the governed alerts carry no `team` label);
  - `deploy/monitoring/dashboards/platform-audit.json` is imported like the service dashboard (`deploy/monitoring/dashboards/README.md`).
- [ ] **Parked rows have an owner:** the IAM platform team, with `catalog-admin-config audit-admin` ([runbook](docs/observability/runbooks.md#platformauditentriesparked-this-service)).

Release N+1 (the contract), in this release:
1. `AdoptAuditOutbox` calls `auditoutbox.FinishAdoption` (drops the compatibility trigger) between `AdoptAsBuilt` and `auditoutbox.ApplySchema`. `AdoptAsBuilt` stays: a fresh database gets the as-built table from `000001`, and `ApplySchema` refuses it unconverted.
2. The legacy `iam_catalog_admin_audit_*` metrics and the two `IAMCatalogAdminAudit*` alerts are removed; `platform_audit_*` and the `PlatformAudit*` alerts are the only signal.

Rollback:
- **From release N to the pre-library build:** allowed; the compatibility trigger keeps the old drainer's inserts and parking valid on the converted table.
- **From N+1 to N or earlier:** run `auditoutbox.ReinstallCompat` first, so the older code's writes are valid again, then roll back.

---

## CI

Ten workflow files:

- **`ci.yml`** — orchestrator. Runs `validate-test.yml` and `validate-quality.yml` in parallel with
  a Docker build (Hadolint → Buildx cached build → Trivy CVE scan, failing on CRITICAL/HIGH/UNKNOWN
  fixed findings except `.trivyignore`'s reasoned entries, each with an `exp:` date). On push to `main`: builds+pushes
  to GHCR, signed keylessly via Cosign.
- **`validate-test.yml`** (reusable) — `make test-ci` (unit + postgres + integration + e2e,
  `-race`, merged coverage) → coverage threshold gate (**98%**, pinned explicitly) → event schema
  sync check (`schema-gov extract --check`) → `go-arch-lint` (currently clean) → Swagger staleness
  check (`check-swagger-stale.sh`). In parallel, the **`e2e-binary`** job starts the compose stack
  (`docker compose up -d --wait postgres valkey floci`), runs `make build` and `make test-e2e-binary`
  against the real binary, and dumps the dependency logs on failure.
- **`validate-quality.yml`** (reusable) — `go mod verify` → `gofmt` check → `go mod tidy` drift
  check → `go vet` → `govulncheck` → metric naming (`validate_metrics.py`) → `metricslint` (scrape,
  references, inventory drift) → alert runbook links (`check-alert-runbooks.py`) → Dockerfile
  digest pinning.
- **`validate-helm.yml`** (reusable, run by `ci.yml` and `release.yml`) — `helm-check.sh`: lints
  the chart and templates it for base, dev, staging and prod, then **asserts the CD-19 access
  matrix** on the rendered policies (`cd19-access-matrix.sh`/`.py`): Entitlements and the
  `planReaders` get exactly `GET /api/v1/internal/plans` in the Istio AuthorizationPolicy, its
  namespace rule is `[iam, gateway, observability]`, Billing appears nowhere, and the NetworkPolicy
  admits `commercial`/`workflow-app` only with their pod labels (no namespace-only rule for
  `commercial`, `billing` or `bff`). Staging and prod fail if the mesh policy does not render.
  Run locally with `make helm-check`. Note: the CD-19 matrix assertion checks that both `commercial-entitlements` and `planReaders` are limited to `GET /api/v1/internal/plans` and `GET /api/v1/internal/plans/*` (CAT-I2 + CAT-I2a).
- **`changelog-check.yml`** — fails a PR touching `internal/`, `deploy/`, or `cmd/` without a
  `CHANGELOG.md` update.
- **`release.yml`** — tag-triggered release pipeline: re-validate → build+cross-compile → Docker
  build/push/sign → **non-skippable** deploy-gate (live Helm deploy + 2-minute error-rate check) →
  GitHub Release publish. See [VERSIONING.md](VERSIONING.md) for the full maintainer process.
- **`schema-registry.yml`** / **`schema-prune.yml`** / **`schema-health-quarterly.yml`** /
  **`freeze-watchdog.yml`** — `DepartmentCatalogChanged` schema governance: validate + diff +
  register in the single-producer `iam-catalog-events` Glue registry, orphan pruning (dry-run by
  default), a read-only quarterly health summary, and a daily `SCHEMA_FREEZE` age check.

**Required GitHub Actions repository secret: `GO_PRIVATE_TOKEN`** — every workflow that runs
`go mod download` needs it to fetch the private `platform-gincommon`/`platform-pgcommon`/
`platform-events` modules (and the schema-gov install).

---

## Docker

### What the bundled `docker-compose.yml` starts

| Container | Image | Host port(s) | Purpose |
|---|---|---|---|
| `postgres` | `postgres:19-alpine` | `5535 → 5432` | Primary store |
| `valkey` | `valkey/valkey:9.2.1-alpine` | `6381 → 6379` | Advisory cache |
| `floci` | `floci/floci:2.6.0-compat` | `4568 → 4566` | SNS/SQS/Glue emulator — provisions `iam-catalog-events` topic + consumer queues and the `iam-catalog-events` Glue registry (`DepartmentCatalogChanged` registered) via `scripts/init-floci.sh` |
| `floci-ui` | `floci/floci-ui:0.10.0` | `4501 → 4500` | Web console for browsing SNS/SQS resources |

There is no `app` service — local dev runs the service itself via `make run`. Host ports are
deliberately offset from sibling services (`iam-org-membership` uses 5534/6380/4567, `iam-user-profile2`
uses 4566) so multiple stacks can run side by side.

### Building the service image

```bash
docker build -t iam-catalog-admin:local --secret id=go_private_token,src=<(echo "$GO_PRIVATE_TOKEN") .
```

### Health and readiness

| Endpoint | Returns | Checks |
|---|---|---|
| `GET /healthz` | `200 {"status":"ok"}`/`503` | Liveness — never inspects a dependency; the one in-process check is `platform-audit`'s `runner.Alive()`, which fails only when the delivery loop itself has stalled, never when Audit Log is down (deliberately not in `/readyz`) |
| `GET /readyz` | `200`/`503` | Postgres pool and Valkey, each via its own `Health(ctx)` — fails on a Valkey-only outage too (CAT-D11), pulling the pod from rotation before every cache miss compounds DB load |

### Minimum required environment variables

```bash
# PostgreSQL
PG_HOST=localhost
PG_USER=catalog_admin_app
PG_PASSWORD=<password>
PG_DBNAME=catalog_admin

# Valkey
VALKEY_URL=localhost:6381
```

---

## Cross-service dependencies

This service is a leaf on the request path — no request it serves waits on another IAM service.
Its one outbound call, Audit Log AL-5, is made only by the background audit Runner and never
blocks or fails a write (see the last row). Every other row below describes the posture **its
consumers** take on a call *to* this service, not a call this service makes.

| Operation | Caller | Posture | On failure |
|---|---|---|---|
| `GET /api/v1/internal/plans` (CAT-I2) | `iam-org-membership` (I-8 projection layer) | cache + last-known-good | Warm cache → zero impact; cold + this service down → Core serves `om:plans:stale`, never blocks I-8 |
| `GET /api/v1/internal/departments` (CAT-I1) | `iam-org-membership` (admin/JIT writes) | cache + last-known-good | Admin/JIT write path degrades; never on I-8 |
| `GET /api/v1/internal/departments` (CAT-I1) | `iam-group-mapping` | cache + last-known-good | Same posture as Core's own use |
| CAT-1..5 (operator writes) | Operator tooling | human-driven, low frequency | N/A — no downstream to degrade |
| `POST /api/v1/internal/audit-entries` (AL-5) | **This service** (`platform-audit` Runner) → Audit Log | durable buffer + leased claim + retry with backoff (capped at `AUDIT_DELIVERY_BACKOFF_MAX`, 5 min), parked after `AUDIT_DELIVERY_MAX_ATTEMPTS` | Writes unaffected; entries stay pending and are delivered on recovery (`IAMCatalogAdminAuditDeliveryStalled` after 15m) |

---

## Out of scope

| Concern | Where it lives |
|---|---|
| Credentials, password policy, MFA enforcement, JWT issuance | Keycloak |
| The per-tenant feature-flag override delta (`tenants.feature_flags`) and its merge with this service's baseline | Core Org & Membership |
| Pricing / currency | Billing Service |
| Usage metering against this service's own entitlement ceilings | Usage & Metering Service |
| I-8 hot-path entitlement resolution | AuthZ Enrichment, via Core |
| Tenant-facing department/plan *management* (`GET /api/v1/tenants/:id/departments`) | Core Org & Membership |
| Inbound SQS consumers of any kind | Nobody — this service consumes no events (CAT-EVT-2) |
| Transactional outbox / at-least-once SNS delivery | Cache TTL is the correctness backstop (CAT-D7) — best-effort fire-and-forget publish only |

---

## Contributing

Small enough that there's no separate `CONTRIBUTING.md` yet. The short version: add a migration
under `internal/adapter/outbound/postgres/migrations/` for schema changes, keep the
domain/port/service/adapter layering (no service importing an adapter package), and add tests in
the same tier the equivalent existing test lives in (see **Testing** above) before opening a PR.

| Document | Description |
|---|---|
| [`.claude/CLAUDE.md`](.claude/CLAUDE.md) | Top-level guidance for Claude Code working in this repo |
| [`.claude/database.md`](.claude/database.md) | Tables, roles/grants, migrations, triggers |
| [`.claude/api-and-events.md`](.claude/api-and-events.md) | Endpoints, cache keys, `DepartmentCatalogChanged` SNS event contract |
| [`.claude/flows-and-concurrency.md`](.claude/flows-and-concurrency.md) | Write flows, optimistic locking, the Wave-1 migration history |
| [`.claude/operations.md`](.claude/operations.md) | Security, observability, configuration, CI/CD |
| [`.claude/development-guide.md`](.claude/development-guide.md) | Design decisions, extending, workflow, troubleshooting, error codes |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | Layer model, request/write flows, cache strategy, threat model, key invariants |
| [`VERSIONING.md`](VERSIONING.md) | SemVer scope, release process, compatibility matrix |
| [`CACHE_DESIGN.md`](CACHE_DESIGN.md) | Cache keys, TTLs, invalidation |
| [`docs/observability/`](docs/observability/README.md) | Observability Standard implementation: identity, metric tiers, generated metric inventory, renamed metrics, alert runbooks |
| [`docs/lld/iam-lld-catalog-admin-config-service.md`](docs/lld/iam-lld-catalog-admin-config-service.md) | Full LLD v1.64 — §16 Decision Register + open-question register, §17 error taxonomy, §19 migration strategy |

---

## License / ownership

Internal BCBP Solutions FZC LLC service. Owned by the platform/billing-admin team (ADR-0007's
team-fit rationale — low pager load, operator-driven write volume).
