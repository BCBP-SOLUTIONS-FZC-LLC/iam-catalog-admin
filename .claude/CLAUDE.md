# CLAUDE.md

This file provides guidance to Claude Code when working with the **Catalog / Admin Config
Service** (`iam-catalog-admin`), a Go microservice in the IAM subsystem.

## What This Repo Is

`iam-catalog-admin` is a **private Go service** (module:
`github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin`, Go 1.26.10) that is the authoritative system
of record for the platform's two **global, non-tenant-scoped** reference catalogs:

- **`departments`** — the operator-managed list of departments a tenant may activate (10 seeded
  system departments — Engineering, Design, Procurement, Finance, Legal, Tender / BD, Contracts,
  Planning, HSE, QA / QC — plus operator-added entries).
- **`plans`** — the three-tier (`starter`/`pro`/`enterprise`) baseline entitlement catalog every
  tenant's *effective* feature set is computed against. This service owns the baseline only; Core
  Org & Membership (`iam-org-membership`) owns the per-tenant override delta
  (`tenants.feature_flags`) and performs the merge at its own I-8 read time.

Extracted from `iam-org-membership` per ADR-0007 Wave 1 (the lowest-risk cut: neither table
carries a `tenant_id`, neither is RLS-protected, neither participates in Core's I-8 hot-path SQL
join). **The migration is complete** — this service is Core's sole system of record for both
tables; Core's local `departments`/`plans` tables and O-1/O-2/O-3/O-5/O-6 handlers have been
dropped entirely (LLD §12).

**This is a leaf service on the request path** (LLD §4): no request waits on a call to any other
IAM service, no transactional event outbox, no SQS consumer, no RLS/tenant-context GUC (neither table has a `tenant_id`),
no tenant PII (audit entries carry the acting operator's user ID/IP/user agent until delivered —
LLD §15.1). Writes are rare and operator-driven; reads are cached and always allowed to be briefly stale
(LLD §8, §11). A successful department write (CAT-1/CAT-2) publishes a `DepartmentCatalogChanged`
event best-effort to `iam-catalog-events` (SNS) via `platform-events.Publisher` (backed by
`SNSEventNotifier`). There's no outbox, but the payload is **Glue-framed like every IAM event**
(`ValidatingCodec(GlueCodec)`, version resolved by definition at startup from the
`iam-catalog-events` registry). When `CATALOG_SNS_TOPIC_ARN` is unset, `NoopEventNotifier` is
used; when it's set, `GLUE_REGISTRY_NAME` is required outside dev.

**Audit (CAT-Q7, resolved — LLD §7.6.1, CAT-D14):** every CAT-1/CAT-2/CAT-5 write enqueues an AL-5
audit entry into `pending_audit_entries` **in the same transaction** as the write (the department/
plan repositories do it; the operator identity arrives on the context via `port.WithAuditRequest`,
set by `IdentityBridgeMiddleware`). A background drainer (`cmd/catalog-admin-config/audit_delivery.go`)
POSTs rows to Audit Log's `POST /api/v1/internal/audit-entries` and deletes them. This is the
service's one outbound IAM call, and it never runs on a request path. Entries are platform-owned:
`tenant_id` is Audit Log's platform-scope tenant sentinel (`AUDIT_PLATFORM_TENANT_ID`), stamped at
delivery. Each row's id is its AL-5 `Idempotency-Key`, `domain.AuditKey` =
`uuidv5(table:id:record_version:updated_at)` (`updated_at` makes it restore-safe). The claim leases
rows for batch × `AUDIT_LOG_TIMEOUT` + 30 s (`WithClaimLease`); `MarkRetry` backs off
`min(2^attempts s, 5 min)`; only a fully delivered batch re-drains at once; undecodable rows are
parked `failed`; `capMetadata` keeps metadata under AL-5's 8 KiB. With `AUDIT_LOG_BASE_URL` unset,
delivery is off and entries accumulate durably (the backlog gauge is still reported and
`iam_catalog_admin_audit_delivery_enabled` is `0`).
`pending_audit_entries` is a delivery buffer, **not** an audit store; CAT-D10's rejection of a local
audit table still stands.

**Does NOT own:** the per-tenant feature-flag override delta (Core owns it), any tenant data, or
the audit trail itself (Audit Log is its system of record; this service only delivers entries).

**Source of truth for:** `GET /api/v1/internal/departments` (CAT-I1) and
`GET /api/v1/internal/plans` (CAT-I2) — consumed by Core Org & Membership (`om:departments`,
`om:plans`) and the Group Mapping Service (`gm:departments`) to populate their own local caches,
replacing the DB FKs each lost on the physical split (LLD §7). The Audit Log Service also reads
CAT-I2 for `plans.audit_query_window_days` (HLD §6.6 query window, CAT-D15).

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

**Test package groups** (mirrors `iam-org-membership`'s tiered layout). `test/integration` is the
floci Glue + SNS + SQS tier: it proves `DepartmentCatalogChanged` goes out Glue-framed with the
registered `dataschema`, a decode-only consumer gets the plain payload back, a schema violation
never reaches the queue, and an unregistered definition fails startup. **Every package with its
own `_test.go` files must be in the Makefile's `TEST_INTERNAL_PKGS`** (`cmd/...` and
`internal/adapter/outbound/events/...` were missing until v1.37, so their tests never ran in CI):
- `test/unit/` — fast unit tests (mocks, no Docker), plus **white-box tests** living directly
  alongside the production packages they exercise (`cmd/catalog-admin-config/*_test.go`,
  `internal/adapter/inbound/http/*_test.go`, `internal/adapter/outbound/postgres/*_test.go`,
  `internal/adapter/outbound/auditlog/*_test.go`, `internal/adapter/outbound/events/*_test.go`,
  `internal/adapter/outbound/valkey/*_test.go`, `internal/adapter/outbound/metrics/*_test.go`,
  `internal/core/domain/*_test.go`, `pkg/**/*_test.go`) — these reach package-private helpers
  (`pgstate.IsOperatorOrSystemError`, `requireOperator`, `withPool`, `envOr`, …) a black-box `test/unit`
  package can't reach.
- `test/postgres/` — Postgres + constraints/trigger integration (testcontainers), `-tags=integration`.
  Seed/assert SQL uses `test/dbseed` (`pgcommon.NewPool`/`WithConn`), not a raw `pgxpool`.
- `test/integration/` — floci Glue + SNS + SQS event tests (`glue_publish_test.go`),
  `-tags=integration`.
- `test/e2e/` — full-stack HTTP tests against real Postgres+Valkey, `-tags=e2e`. Same `test/dbseed`
  wrapper for direct-SQL assertions.
- `test/e2ebinary/` — the real compiled binary (`make build`) over HTTP against the docker-compose stack (Postgres, Valkey, floci SNS/SQS/Glue) and a fake Audit Log, `-tags=e2ebinary` — the one tier that runs `main()`: readiness, metrics port and identity, a department write end to end (Glue-framed event on `catalog-orgm-q`, audit entry delivered), the `iam-system` refusal, startup failure on missing env, graceful shutdown. Not in `test-ci`'s coverage; CI runs it as the parallel `e2e-binary` job (iam-authz-enrichment's pattern). Each run creates and drops its own database and uses
  Valkey DB 9; `E2E_PG_ADMIN_URL`/`E2E_VALKEY_URL`/`E2E_AWS_ENDPOINT_URL`/`E2E_BINARY_PATH`
  override the compose defaults.

Audit coverage: `test/unit/audit_delivery_service_test.go` (DrainOnce outcomes),
`test/postgres/audit_test.go` (same-transaction enqueue and rollback, drain lifecycle, claim lease then retry backoff),
`test/postgres/plan_window_test.go` (migration `000003` values/CHECK, no `record_version` bump),
`test/e2e/audit_test.go` (operator writes enqueue a `pending_audit_entries` row; rejected ones none), plus white-box
`cmd/catalog-admin-config/audit_delivery_test.go`, `internal/adapter/outbound/auditlog/client_test.go`,
`internal/adapter/outbound/postgres/audit_whitebox_test.go` and `internal/core/domain/audit_test.go`.

**Coverage note:** `make test-ci` runs all four tiers with `-coverpkg=./internal/...,./pkg/...`
into separate `.coverage/{unit,postgres,integration,e2e}.out` profiles, then `scripts/merge_coverage.py` merges
them (max-count strategy) into `coverage.out` — a Postgres-only file only shows real coverage once
`test/postgres`'s profile is merged with `test/unit`'s. CI's coverage gate is **≥ 98%** (this
service's own established baseline — a much smaller surface than `iam-user-profile`'s 95%, with no
outbox/RLS machinery to leave deliberately uncovered). Currently at **99.1%** (`make test-ci`,
2026-10-22, LLD v1.55). `cmd/` is outside the gate; its helpers are tested (`main_test.go`,
`main_codec_test.go` drives `buildEventCodec` against a fake Glue endpoint), only `main()` itself
is not. On a loaded machine the e2e tier can approach its 10-minute timeout; run it alone if so.

**Testcontainers note:** Postgres integration tests spin up a real container via
`testcontainers-go`; set `TESTCONTAINERS_RYUK_DISABLED=true` in CI to skip the reaper sidecar.

**Parallelism:** every test in `test/postgres`/`test/e2e` calls `t.Parallel()` — each one already
builds its own fully isolated Postgres container (and, for e2e, its own `miniredis` instance and
`httptest.Server`), so running them concurrently (bounded by `GOMAXPROCS`) is safe and turns the
per-test ~1s container-boot cost from a serial tax into a parallel one. Measured on a 10-CPU box:
`test/postgres` 31s → 8s, `test/e2e` 220s → 50s. A new test in either package should call
`t.Parallel()` too, right after `t.Helper()`/before any setup — omitting it silently falls back to
running that one test serially against the others, not a correctness bug but a quiet regression in
suite wall-time.

## Architecture

Hexagonal / ports-and-adapters, same layering as `iam-org-membership` scaled down to two
aggregates. Enforced in CI via `go-arch-lint` (`.go-arch-lint.yml`).

```
iam-catalog-admin/
├── cmd/
│   └── catalog-admin-config/
│       ├── main.go                    # composition root — no GUCProvider (no RLS/tenant GUC),
│       │                              #   no outbox/SQS drain step in shutdown (LLD §10)
│       ├── audit_delivery.go          # startAuditDelivery/runAuditDelivery — the AL-5 drainer goroutine
│       ├── audit_delivery_test.go     # drain loop, re-drain, backlog-when-disabled, env parsing
│       ├── main_test.go               # TestValidatePostgresConfig_*, TestValidateRequiredEnv_*
│       ├── main_codec_test.go         # buildEventCodec vs a fake Glue endpoint, envOr, pingerFunc
│       ├── main_metrics_test.go       # TestMain: production metrics identity + catmetrics.Register
│       └── swagger_info.go            # swaggo @title/@version metadata
├── internal/
│   ├── core/
│   │   ├── domain/                    # entities, value objects, domain errors (no external deps)
│   │   │   ├── department.go          # Department (LLD §5.1); ValidateDepartmentCode, NormalizeDisplayName
│   │   │   ├── plan.go                # TenantPlan/BrandingLevel enums, Plan, PlanPatch (LLD §5.2)
│   │   │   ├── audit.go               # AL-5 AuditEntry, AuditKey (uuidv5), before/after diff builders
│   │   │   └── errors.go              # sentinel errors, DomainError, NewError, WithDetails
│   │   ├── port/                      # interfaces required by the core
│   │   │   ├── department_repository.go
│   │   │   ├── plan_repository.go
│   │   │   ├── cache.go               # Cache — advisory-only (CAT-FAIL-1); nil is a valid config
│   │   │   ├── event_notifier.go      # EventNotifier — DepartmentChangeType (Gap-12)
│   │   │   ├── audit.go               # AuditLogClient, PendingAuditEntryRepository, WithAuditRequest
│   │   │   └── logger.go              # Logger interface for service-layer advisory WARN logging
│   │   └── service/                   # use cases
│   │       ├── department_service.go  # CAT-1/2/3/6/7 + CAT-I1's listing half; cat:departments cache
│   │       ├── plan_service.go        # CAT-4/5 + CAT-I2's listing half; cat:plans cache
│   │       ├── cache_invalidation.go  # invalidateCatalogKey — delayed double delete of cat:* keys
│   │       └── audit_delivery_service.go # DrainOnce/Backlog — pending_audit_entries → AL-5
│   └── adapter/
│       ├── inbound/
│       │   └── http/                  # Gin handlers, DTOs, middleware
│       │       ├── department_handler.go  # CAT-1/2/3/6/7
│       │       ├── plan_handler.go        # CAT-4/5
│       │       ├── internal_handler.go    # CAT-I1/I2 — mesh-only bulk reads
│       │       ├── asyncapi_handler.go    # GET /asyncapi — BCBP-themed HTML event catalog viewer
│       │       ├── router.go              # single source of truth for routes/middleware (LLD-aligned)
│       │       ├── middleware.go          # IdentityBridgeMiddleware, RequireOperatorRole,
│       │       │                          #   RequireSystemRole, RequireInternalRole,
│       │       │                          #   RequireJSONContentType
│       │       ├── dto.go                 # request/response DTOs (no error types)
│       │       ├── errors.go              # domainToProblem — maps DomainError → *problem.Error
│       │       ├── swagger_initializer.go # /swagger/*any handler + swaggo entrypoint
│       │       └── swagger_theme.go       # custom Swagger UI CSS
│       └── outbound/
│           ├── postgres/              # repository impls + migrations/
│           │   ├── department_repository.go
│           │   ├── plan_repository.go
│           │   ├── db.go              # MigrationDSNFromEnv, withPool, wrapConnErr
│           │   ├── logger.go          # NewDomainLogger — bridges pgcommon's slow-query logger
│           │   ├── migrate.go         # RunMigrations (embed.FS, bypasses PgBouncer)
│           │   ├── pending_audit_entry_repository.go # enqueueAuditFromTx + drain side (ClaimDue/Mark*)
│           │   └── migrations/        # 000001_init_schema, 000002_pending_audit_entries,
│           │                          #   000003_plans_audit_query_window_days
│           ├── valkey/                # cache impl (go-redis/v9)
│           │   └── cache.go           # DepartmentsKey/PlansKey constants, hit/miss metrics
│           ├── metrics/               # iam_catalog_admin_* counters/histogram/gauges via gincommon's
│           │                          #   Tier 3 constructors; nil-safe helpers; standard_test.go = scrape
│           │   └── metrics.go
│           ├── auditlog/              # AL-5 client — Audit Log direct-write ingest (CAT-D14)
│           │   └── client.go          # 201/200 ok; 429/5xx transient; other 4xx ErrAuditEntryRejected
│           └── events/                # SNS event publishing (Gap-12)
│               ├── noop_notifier.go   # NoopEventNotifier — default when CATALOG_SNS_TOPIC_ARN unset
│               ├── sns_notifier.go    # SNSEventNotifier — two publishers (one per EventType attribute):
│               │                      #   deptPublisher → DepartmentCatalogChanged
│               │                      #   planPublisher → PlanCatalogChanged
│               │                      #   via platform-events/v2 Publisher + WithCodec
│               ├── glue_codec.go      # GlueCodec — Glue header; version by definition, once, at startup
│               │                      #   NewGlueCodecFromEnv — factory using plateventsconfig.LoadSNS()
│               ├── validating_codec.go # ValidatingCodec — embedded-schema check before publish
│               ├── schemas.go         # //go:embed schemas/*.json; ProducedSchemas();
│               │                      #   EventDepartmentCatalogChanged, EventPlanCatalogChanged constants
│               └── schemas/           # schema-gov extract output (CI drift-gated)
│                   ├── department_catalog_changed.json
│                   └── plan_catalog_changed.json
├── pkg/
│   ├── requestctx/
│   │   └── context.go                 # RequestContext{UserID, TenantID, Roles, ClientIP, UserAgent},
│   │                                   #   HasRole, IsOperator, IsSystem
│   └── pgstate/
│       └── pgstate.go                 # IsOperatorOrSystemError(err) — SQLSTATE class 57/58 helper
│                                       #   shared by adapters_outbound (db.go) and adapters_inbound
│                                       #   (middleware.go); neither can import the other directly
├── docs/
│   ├── swagger/                       # generated by `make swag` — checked in to repo
│   ├── observability/                 # Observability Standard: README (identity/tiers/CI/SLOs),
│   │                                  #   metric-registry.md (generated, CI drift-checked),
│   │                                  #   migration.md (renamed metrics), runbooks.md (every alert)
│   ├── architecture/
│   │   ├── README.md                  # index of mermaid diagrams
│   │   └── mermaid/                   # layer-model, package-dependencies, request-flow, write-flow,
│   │                                  #   cache-strategy (.mmd; inlined in ARCHITECTURE.md)
│   └── lld/
│       └── iam-lld-catalog-admin-config-service.md  # the authoritative LLD (currently v1.55)
├── api/
│   ├── asyncapi.yaml                  # DepartmentCatalogChanged + PlanCatalogChanged event contracts
│   └── embed.go                       # embeds asyncapi.yaml; served at GET /asyncapi.yaml (raw YAML)
│                                      #   and GET /asyncapi (HTML viewer via asyncapi_handler.go)
├── scripts/                           # local dev + build tooling only
│   ├── init-floci.sh                  # Floci ready-hook — provisions iam-catalog-events SNS topic,
│   │                                  #   catalog-orgm-q / catalog-groupmap-q SQS queues + DLQs
│   ├── merge_coverage.py              # merges per-suite coverage profiles for the CI gate
│   ├── patch-swagger-extensions.py    # post-processes docs/swagger during `make swag`
│   └── validate_metrics.py            # `make validate-metrics` — metric naming + gincommon-constructor check
│                                      #   (.github/scripts/ adds metricslint.sh, metrics-inventory.py,
│                                      #   check-alert-runbooks.py — `make metrics-lint`)
├── deploy/
│   ├── helm/                          # Helm chart + values.yaml (2 replicas, no reconciler CronJob)
│   ├── messaging/                     # SNS/SQS infra reference (Gap-12)
│   │   ├── README.md                  # Floci local dev guide + infra provisioning steps
│   │   └── sns_infrastructure.tf.example  # illustrative Terraform for iam-catalog-events + queues
│   └── monitoring/
│       ├── app-alerts.yml             # PrometheusRule — IAMCatalogAdminDown, audit-delivery alerts, etc.
│       ├── slo-rules.yml              # SLO recording + multi-window burn-rate rules
│       ├── schema-registry-alerts.yml # Glue Schema Registry CI-pipeline alerts
│       └── dashboards/
│           └── catalog-admin-requests-writes.json  # the one Grafana dashboard this repo ships
├── test/
│   ├── unit/                          # fast unit tests (mocks, no Docker)
│   ├── postgres/                      # constraints/trigger integration (testcontainers)
│   ├── integration/                   # floci Glue + SNS + SQS event tests
│   ├── e2e/                           # full-stack HTTP tests
│   ├── dbseed/                        # pgcommon-backed Exec/QueryRow for seed/assert SQL
│   └── fixtures/                      # shared test helpers
├── Dockerfile  docker-compose.yml  Makefile  go.mod  .go-arch-lint.yml
├── ARCHITECTURE.md                    # detailed architecture documentation
├── CACHE_DESIGN.md                    # cat:* cache design + consumer-side cache reference (LLD §8)
├── CHANGELOG.md                       # Keep a Changelog format; read [Unreleased] for latest fixes
└── README.md                          # onboarding + quick-start
```

### Shared library dependencies

```go
require (
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2  v2.1.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2   v2.0.2
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2     v2.1.0
)
```

- `platform-gincommon/v2` v2.1.0 — HTTP middleware, logging, tracing (OTel OTLP),
  `ObservabilityMiddlewares`, `ProtectedMiddlewares`, `HealthHandler`, `InitTracingWithConfig`,
  `MetricsRegisterer`, `MetricsHandler`, `NewSpanTracer` (pgcommon pool tracer),
  `InjectTraceContext` (outbound HTTP), `NewSharedHistogramVec` (registry-owned Tier 1 collectors), `Config.RequestTimeout`. Owns RFC 9457 Problem Details (`pkg/problem`):
  `gincommon.AbortWithProblem`, `ClassifyError`, `ShouldBindJSON`, `BindingError`.
  `Config.Domain` and `Config.Environment` are required fields.
- `platform-pgcommon/v2` v2.0.2 — PostgreSQL pool (`pgx/v5`) via `pgcommon.ConfigFromEnv()`, migrations
  (`pkg/migrate.Runner`), `RunInTx`, `IsUniqueViolation`/`IsCheckViolation`/`ConstraintName`/
  `IsConnectionException`/`IsInsufficientResources`/`IsPgError` helpers,
  `pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(constLabels), reg)` (v2 replaced
  `InitWithRegisterer` with an `Identity{Domain, Service, Environment}` model). `pgcommon.Config.Tracer`
  is wired via `gincommon.NewSpanTracer` (previously via the now-deleted `internal/adapter/outbound/postgres/otel_tracer.go`).

**Direct dependency: `platform-events/v2` v2.1.0** — SNS publishing goes through
`platform-events.Publisher` (`events.NewSNSPublisher` + `events.WithCodec`); no transactional
outbox, no SQS consumer. Two publishers are built per notifier — one with `EventType:
DepartmentCatalogChanged`, one with `EventType: PlanCatalogChanged` — so SQS filter policies can
route each to its own queue. `aws-sdk-go-v2/service/glue` is a direct dependency of the events
adapter (Glue `GetSchemaByDefinition` startup lookup via `NewGlueCodecFromEnv`); `main.go` no longer
imports raw AWS SDK packages for event wiring. `santhosh-tekuri/jsonschema/v6` validates both
schemas before publish. `service/sns`/`service/sqs` used directly only by `test/integration`.
`iam-keycloakclient` is not a dependency.

### Dependency rules (enforced in CI via `go-arch-lint`, see `.go-arch-lint.yml`)

- `domain` — no internal imports at all; pure value types only.
- `port` — may depend on `domain` only.
- `service` — may depend on `domain` + `port` only.
- `requestctx` — no internal deps.
- `observability` (`internal/adapter/outbound/metrics`) — no internal deps; imported by the
  inbound HTTP adapter, the outbound valkey/postgres adapters and `cmd` (cross-cutting).
- `adapters_inbound` (`http`) — may depend on `service`/`port`/`domain`/`requestctx`/
  `observability`.
- `adapters_inbound` (`http`) — may depend on `service`/`port`/`domain`/`requestctx`/
  `observability`/`pgstate`.
- `adapters_outbound` (`postgres`, `valkey`, `events`, `auditlog`) — may depend on `port`/`domain`/
  `observability`/`pgstate` only (not `service` or `requestctx`, which is why the operator identity
  reaches the postgres adapter as a `domain.AuditRequest` via `port.WithAuditRequest`). Nothing in
  `core/` ever imports `adapter/`.
- `cmd` — the composition root; may depend on everything.

`deepScan: false` is deliberate (`.go-arch-lint.yml` comment): a deep scan would follow method
calls through the composition root and flag every DI wire in `main.go` as a cross-layer
dependency, which is how Clean Architecture is *supposed* to work there — import-level checks only.

## Key Files to Know

- **`cmd/catalog-admin-config/main.go`** — composition root. No `GUCProvider` on
  `pgcommon.NewPool` (no RLS/tenant GUC to bridge). Uses `pgcommon.ConfigFromEnv()` (not a
  hand-rolled DSN parse — closes a real bug where a typo'd `PG_MAX_CONNS` used to silently become
  `0` connections). `validateRequiredEnv` (Valkey/migration-DSN routing) runs before Postgres
  connects; `validatePostgresConfig` (DSN presence + prod/staging SSL-mode escalation) runs after
  `ConfigFromEnv` resolves. `validateRequiredEnv` also requires `AUDIT_PLATFORM_TENANT_ID` to be a
  non-nil UUID whenever `AUDIT_LOG_BASE_URL` is set. `CATALOG_TTL_SECONDS` parse failure logs a warning and falls back to
  60s rather than silently discarding the error (fixed — see CHANGELOG `[Unreleased]`). Metrics
  served on a **separate port** (`METRICS_PORT`, default 9090) from the API port (`APP_PORT`,
  default 8081) so NetworkPolicy can grant scrape access without also granting API access.
  Observability matches `iam-org-membership`/`iam-realm-provisioner`: `gincommon.InitTracingWithConfig`
  always (same identity as metrics), `ObservabilityMiddlewares` (with `Domain: "iam"`, else `OBSERVABILITY_DOMAIN`) primed
  before `catmetrics.Register` / `pgmetrics.InitWithIdentity` / `events.InitMetrics` (all
  before `pgcommon.NewPool`, identity from `gincommon.MetricsConstLabels()`), `pgCfg.Tracer = gincommon.NewSpanTracer`, `/metrics` via `gincommon.MetricsHandler()`,
  `Config.RequestTimeout` = `httpadapter.DefaultRequestTimeout` (30 s). EventNotifier wiring:
  `SNSEventNotifier` when `CATALOG_SNS_TOPIC_ARN` is set — two publishers, one per `EventType`
  attribute (`DepartmentCatalogChanged` / `PlanCatalogChanged`), both `platform-events/v2
  NewSNSPublisher` with the service logger, codec from `eventsadapter.NewGlueCodecFromEnv` (AWS
  region/endpoint from `plateventsconfig.LoadSNS()` — `AWS_ENDPOINT_URL` routes to Floci in local dev);
  else `NoopEventNotifier`; init failures fall back to noop with a warning log. Shutdown order: `SHUTDOWN_DELAY` (5 s, keep serving while the endpoint removal propagates) → HTTP `Shutdown` (30 s) → metrics server `Shutdown` (10 s) →
  `cancelBackground` (stops the audit drainer; an interrupted delivery is retried later under the
  same idempotency key) → `shutdownTracing` → `gincommon.Shutdown` — no outbox/SQS-consumer drain
  step (no event outbox, no in-process SQS consumer; SNS publish completes inside the HTTP request).
- **`deploy/helm/templates/networkpolicy.yaml`** — the API port admits only the gateway namespace,
  `networkPolicy.internalCallers` (org-membership, group-mapping, audit-log, delegation by
  `app.kubernetes.io/name`) and, when `commercialCallers.enabled`, Entitlements; roles are trusted
  gateway headers, so a namespace-wide rule would let any pod act as `platform_operator`. A new
  in-cluster caller must be added there.
- **`internal/adapter/inbound/http/router.go`** — single source of truth for every route,
  method, and middleware (`NewRouter`); both `main.go` and `test/e2e`'s harness call this same
  function, so route drift between them is structurally impossible. Disables
  `RedirectTrailingSlash` (an empty `:code`/`:id` path segment must 404, not silently redirect to
  the parent list route). Overrides Gin's default empty-body 405 with the standard JSON error
  envelope. 1 MB body cap enforced twice: `Content-Length` pre-check (immediate 413) +
  `http.MaxBytesReader` (catches chunked requests with no declared length). The 30 s request
  deadline is `GinConfig.RequestTimeout` (defaulted to `DefaultRequestTimeout`), so gincommon runs
  `TimeoutMiddleware` innermost in `ObservabilityMiddlewares` and metrics/logs/spans record the
  same 503 the client gets (it used to be an outer `r.Use`, which recorded 200).
- **`internal/core/domain/errors.go`** — sentinel errors (`ErrValidation`, `ErrDepartmentNotFound`,
  `ErrOptimisticLockConflict`, `ErrFieldImmutable`, `ErrSystemNameImmutable`,
  `ErrSystemDepartmentCannotBeRetired`, `ErrMethodNotAllowed`, `ErrNoMutableField`,
  `ErrInvalidFeatureValue`, `ErrDBUnavailable`, `ErrDependencyUnavailable`, …), `DomainError`,
  `NewError`, `WithDetails` — mirrors `iam-org-membership`'s pattern, trimmed to this service's
  two-aggregate error catalogue.
- **`internal/core/service/cache_invalidation.go`** — `invalidateCatalogKey`: deletes a `cat:*` key
  right after a write and again `cacheRedeleteDelay` (2 s) later, on a context detached from the
  request, logging failures — so a read racing the write cannot re-cache the old catalog for the TTL.
- **`internal/core/service/department_service.go`** — `List` serves both CAT-6 (public,
  `active_only` filtering applied **in-memory after** the cache read) and CAT-I1 (internal bulk,
  `activeOnly=false`) off the **same** `cat:departments` cache entry. `Create`/`Patch` validate `code` (`domain.ValidateDepartmentCode`,
  `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`) and trim/limit `name` (`domain.NormalizeDisplayName`, ≤ 200
  chars, no control characters). `Patch` validates
  `record_version >= 1` (zero → `400 validation_error`). CHECK violation translation
  (`chk_system_department_active` → `system_department_cannot_be_retired`,
  `chk_system_department_name_immutable` → `system_name_immutable`) now lives in
  `department_repository.go`'s `deptUpdateFromTx` (not the service layer — `pgcommon` must not be
  imported in `core/`). `notify()` publishes `DepartmentCatalogChanged` with the correct
  `change_type`: `created` (CAT-1), `renamed` (CAT-2 name-only), `retired` (CAT-2 `is_active=false`),
  `reactivated` (CAT-2 `is_active=true`) — detached from request cancellation, bounded by
  `eventPublishTimeout` (3 s) and logged on failure (`PlanService.notify` does the same for
  `PlanCatalogChanged`). `cat:*` invalidation is `invalidateCatalogKey` (`cache_invalidation.go`):
  delete now and again 2 s later (delayed double delete), each failure logged.
  `DeleteBlocked` unconditionally returns `405 method_not_allowed` (CAT-3). `WithLogger(port.Logger)`
  injects the service-layer logger for WARN-level cache `Set` and notify-failure surfacing.
- **`internal/core/service/plan_service.go`** — `Patch` validates `record_version >= 1` (zero →
  `400 validation_error`); mirrors every DB-level `CHECK` constraint at the service layer
  (non-negative limits, `audit_query_window_days >= 1` (CAT-D15), `custom_branding` enum) so
  violations surface as `400 validation_error` rather than a raw constraint error. `feature_set`
  values must be scalars (string/bool/number/nil) — a nested object/array returns
  `400 invalid_feature_value` with the offending `key`. Never reads or writes `tenants.feature_flags`
  — per-tenant override merge happens exclusively in Core at I-8 read time (PLAN-6). `notify()`
  publishes `PlanCatalogChanged` (code, `change_type: "updated"`) after every successful `Patch`;
  publish errors are logged via `s.logger`. `WithEventNotifier`/`WithLogger` inject the notifier
  and service-layer logger.
- **`internal/adapter/inbound/http/plan_handler.go`** — `Patch`'s `parseLimit` distinguishes three
  JSON states for `workflow_template_limit`/`tender_limit` via `json.RawMessage`: field absent (no
  `**int` at all → no `SET` clause), explicit `null` (`**int` → `nil *int` → `NULL` in DB =
  unlimited), explicit integer (`**int` → `*int` → value = capped). This is why `domain.PlanPatch`
  uses a **double pointer** for these two fields (CAT-D6).
- **`internal/adapter/inbound/http/department_handler.go`** — `Patch` pre-reads the raw JSON body
  to reject `code`/`is_system` in the request with `422 field_immutable` **before** binding to the
  DTO struct (which would otherwise silently drop them) — a request-shape check, distinct from the
  DB-trigger-enforced `system_name_immutable`/`system_department_cannot_be_retired` checks above.
- **`internal/adapter/inbound/http/middleware.go`** — `IdentityBridgeMiddleware` (role-check-only
  identity parsing — no RLS GUC to bridge, unlike `iam-org-membership`'s `GUCBridgeMiddleware`);
  `RequireOperatorRole`/`RequireSystemRole`/`RequireInternalRole` (route-group gates, each
  re-checked in-handler too via `requireOperator`/`requireSystem`/`requireInternalCaller` —
  defense-in-depth; both operator gates also reject the `iam-system` and `commercial-system`
  service identities, which are for CAT-I1/CAT-I2 only, so no write is audited without a human
  actor). All middleware errors use `gincommon.AbortWithProblem` with typed
  `*problem.Error` values. `NormalizeAuthErrors` was removed — `ObservabilityMiddlewares`' global
  error handler renders 401s natively as `application/problem+json`.
- **`internal/adapter/inbound/http/errors.go`** — `domainToProblem` maps every `*domain.DomainError`
  sentinel and infrastructure error (raw `*pgconn.PgError`, `*http.MaxBytesError`) to a typed
  `*problem.Error` from `platform-gincommon/v2/pkg/problem`; a field-level `VALIDATION_ERROR` names
  its field in `validationErrors`. Domain-specific problem types are
  registered once at startup via `problem.MustType`. Handlers fail through `abortWithError`, which
  first calls `leaveToRequestContext`: an expired request deadline aborts without writing so
  gincommon writes its `503 REQUEST_TIMEOUT` (and counts `platform_http_request_timeouts_total`);
  a client disconnect records 499. All trace IDs come only through `gincommon`.
  Direct OTel usage is limited to `go.opentelemetry.io/otel/codes` (span status enum) in
  `internal/adapter/outbound/auditlog/client.go`; the Tracer is created via
  `gincommon.NewTracer("iam-catalog-admin/auditlog")` (a package-level var) to record one client
  span per AL-5 delivery. `pgcommon.Config.Tracer` is wired via
  `gincommon.NewSpanTracer(cfg.ServiceName)` — the deleted `otel_tracer.go` is no longer needed.
- **`internal/adapter/outbound/postgres/db.go`** — `withPool` wraps every repository call in its
  own transaction via `pgcommon.RunInTx` — there is **no** higher-level `TxRunner`/event-injection
  seam here (unlike `iam-user-profile`). Each write changes one business row; the CAT-1/2/5 writes
  also `FOR UPDATE`-lock the pre-image and `enqueueAuditFromTx` their AL-5 entry, all inside that
  same repository call's transaction (CAT-FAIL-3 as amended by CAT-D14). `wrapConnErr` remaps SQLSTATE class
  `08`/`53`/`57`/`58` and `55P03` (lock timeout) to `ErrDBUnavailable` via
  `pgstate.IsUnavailable` (pgcommon v2's structured SQLSTATE helpers, shared with `errors.go`);
  other PgErrors, `DomainError`, `pgx.ErrNoRows`, and context cancellations pass through.
  Generic transport errors become `ErrDependencyUnavailable`. The app DSN is
  `pgcommon.ConfigFromEnv`'s own; `PG_STATEMENT_TIMEOUT`/`PG_LOCK_TIMEOUT` are applied by pgcommon
  with `SET LOCAL` per transaction, never put in a DSN (the old `DSNFromEnv`/`ApplyStatementTimeout`
  helpers were removed, as in `iam-org-membership`). `MigrationDSNFromEnv()` is
  `pgcommon.MigrationDSNFromEnv()`: `MIGRATION_DATABASE_URL` verbatim, else the app DSN.
- **`internal/adapter/outbound/postgres/migrate.go`** — `RunMigrations` uses the **direct**
  (non-PgBouncer) DSN via `MigrationDSNFromEnv`, because `pg_advisory_lock` is session-scoped and
  breaks under transaction pooling.
- **`internal/adapter/outbound/valkey/cache.go`** — `DepartmentsKey`/`PlansKey` constants
  (`cat:departments`/`cat:plans`). `Get` records a hit/miss metric per key; a real error (not
  `redis.Nil`) is excluded from the hit-ratio metric — `Health()` is the signal for Valkey being
  down. Tight default timeouts (50 ms read/write, 100 ms dial) so a slow Valkey degrades to a fast
  miss rather than stalling the request.
- **`internal/adapter/outbound/metrics/metrics.go`** — `iam_catalog_admin_*` business metrics,
  built with gincommon's Tier 3 constructors (`NewCounterVec`/`NewGaugeVec`/`NewGauge`/
  `NewHistogramVec`, as in `iam-org-membership`), which inject `MetricsConstLabels()` (`{domain,
  service, environment}`) and reject a bad name/suffix/label at startup; any `prometheus.New*` fails
  `validate_metrics.py`. The collectors are nil until `Register`, which is a no-op until
  `ObservabilityMiddlewares` has set the identity; call sites use nil-safe helpers (`IncCacheHit`,
  `IncWrite`, `IncOptimisticLockConflict`, `ObserveRequest`, `AddAuditDelivery`,
  `SetPendingAuditEntries`, `SetAuditDeliveryEnabled`). Test binaries that read metric values set
  the production identity (`service="iam-catalog-admin"`) in `TestMain` first. Includes the audit
  metrics `iam_catalog_admin_audit_delivery_total{outcome}` (`success`/`failure`/`error`),
  `iam_catalog_admin_pending_audit_entries{status}` and `iam_catalog_admin_audit_delivery_enabled`.
  `Register` is idempotent (first successful call wins) — needed because `test/e2e` builds a fresh
  `RouterConfig` per test via the same composition-root call path. Every alert's `runbook`
  annotation points at its entry in `docs/observability/runbooks.md`
  (`.github/scripts/check-alert-runbooks.py`, in `make metrics-lint`).
- **`internal/adapter/outbound/events/sns_notifier.go`** — `SNSEventNotifier` publishes a
  `DepartmentCatalogChanged` platform-events envelope to `iam-catalog-events` after every
  successful CAT-1/CAT-2 write. Uses `platform-events.Publisher` (`events.NewSNSPublisher`
  via `config.LoadSNS()`) with `events.WithCodec(codec)`. There's no outbox; `codec` is
  `ValidatingCodec(GlueCodec)` (`buildEventCodec` in `main.go`; over `NoopCodec` when
  `GLUE_REGISTRY_NAME` is unset in dev). `EventType` MessageAttribute (required by the
  SQS filter policy on both downstream queues) is set at publisher construction via
  `events.WithAttributes`. `publisher` (`events.Publisher`) is injected for unit tests via
  `newSNSEventNotifierWithPublisher` (uses `mock.Publisher`). AWS credentials resolved via
  platform-events' internal `awsconfig.LoadDefaultConfig` chain — `AWS_ENDPOINT_URL` routes
  to Floci in local dev; IRSA in Kubernetes.
- **`cmd/catalog-admin-config/audit_delivery.go`** — `startAuditDelivery` computes the claim lease
  (`AUDIT_DELIVERY_BATCH_SIZE` × `AUDIT_LOG_TIMEOUT` + `claimLeaseHeadroom` 30 s), sets
  `AuditDeliveryEnabled`, and starts `runAuditDelivery` (or, with `AUDIT_LOG_BASE_URL` unset, only
  `runAuditBacklog`). `runAuditDelivery` re-drains immediately only when `res.Delivered == batch`,
  records `AuditDeliveryTotal`, and refreshes the `AuditEntries` gauge before each tick.
- **`internal/adapter/outbound/postgres/pending_audit_entry_repository.go`** — `enqueueAuditFromTx`
  (called inside the department/plan repositories' write transactions, `ON CONFLICT (id) DO
  NOTHING`) and the drain side: `ClaimDue` (`FOR UPDATE SKIP LOCKED`, sets the lease, parks
  undecodable rows `failed`), `MarkRetry` (backoff), `MarkFailed`, `MarkDelivered` (delete),
  `CountByStatus` (always reports both `pending` and `failed`).
- **`internal/adapter/outbound/auditlog/client.go`** — AL-5 `WriteEntry`: stamps
  `AUDIT_PLATFORM_TENANT_ID` as `tenant_id`, sends `Idempotency-Key` and the `iam-system` identity
  headers; `201`/`200` success, `429`/`5xx` transient, other non-2xx wraps
  `port.ErrAuditEntryRejected`.
- **`internal/adapter/outbound/events/noop_notifier.go`** — `NoopEventNotifier` satisfies
  `port.EventNotifier` with a no-op. Default when `CATALOG_SNS_TOPIC_ARN` is unset — no AWS
  dependency exists at runtime; writes succeed and consumers propagate via TTL only.
- **`pkg/requestctx/context.go`** — `RequestContext{UserID, TenantID, Roles, ClientIP, UserAgent}`,
  `HasRole`, `IsOperator()` (`platform_operator` role), `IsSystem()` (`iam-system` role).
- **`docs/lld/iam-lld-catalog-admin-config-service.md`** — the authoritative LLD (currently v1.55).
  Read this before making any contract-level change; it carries a decision register (CAT-D1
  through CAT-D15, §16) and a full error taxonomy (§17) that must stay in sync with the code.

## See Also

Detailed reference docs in `.claude/`:
- [Database Schema](database.md) — tables, roles/grants, migrations, triggers
- [API, Caching & Events](api-and-events.md) — endpoints, cache keys, `DepartmentCatalogChanged` SNS event contract
- [Request Flows & Concurrency](flows-and-concurrency.md) — write flows, optimistic locking, the Wave-1 migration history
- [Operations](operations.md) — security, observability, configuration, CI/CD
- [Development Guide](development-guide.md) — design decisions, extending, workflow, troubleshooting, error codes

Supplementary docs in the repo root:
- **`README.md`** — onboarding, prerequisites, quick-start, local dev setup
- **`ARCHITECTURE.md`** — detailed architecture narrative
- **`CACHE_DESIGN.md`** — `cat:*` cache design + the consumer-side (`om:*`/`gm:*`) cache reference
- **`CHANGELOG.md`** — Keep a Changelog format; check `[Unreleased]` first for the latest fixes/audits

The Wave-1 extraction/rollout history, the O&M-side integration delta, the pre-implementation
LLD-vs-O&M gap analysis, and the no-events compatibility check (formerly `MIGRATION_RUNBOOK.md`,
`O_AND_M_DELTA.md`, `IMPLEMENTATION_GAP_ANALYSIS.md`, `EVENT_COMPATIBILITY_REPORT.md`) were removed
once superseded — the migration is complete and the O&M-side change already landed (CHANGELOG.md's
`[Unreleased]` "migration-status claim" entry), so the durable record now lives in the LLD's own
revision history and decision register (§12 Migration Plan, §14 Decision Register) instead.
