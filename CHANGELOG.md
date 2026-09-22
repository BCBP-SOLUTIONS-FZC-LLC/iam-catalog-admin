# Changelog

All notable changes to `iam-catalog-admin` are documented here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

**This service has not yet been deployed to any environment** — `[Unreleased]` is pre-production
development history, not a release note for users of a running system. Kept brief; the full
rationale for any entry lives in `docs/lld/iam-lld-catalog-admin-config-service.md`'s revision
history (§ "Revision history").

---

## [Unreleased]

### Added

- **`GET /asyncapi.yaml` infra route**: The embedded `api/asyncapi.yaml` event contract is now
  served unauthenticated at `GET /asyncapi.yaml` alongside `/healthz` and `/readyz`. Spec bytes
  are passed through `RouterConfig.AsyncAPISpec` so `adapters_inbound` does not import the
  `api/` embed package directly. `api_embed` registered as a component in `.go-arch-lint.yml`.

- **`platform-events` v1.4.0 direct dependency**: `SNSEventNotifier` now publishes via
  `platform-events.Publisher` (`events.NewSNSPublisher` + `config.LoadSNS()`). `aws-sdk-go-v2`
  and sub-packages are now indirect (transitive through platform-events). Publisher-level
  Prometheus counters registered via `events.InitWithRegisterer`. `EventType` MessageAttribute
  configured at publisher construction via `events.WithAttributes`. `tenant_id` is explicitly
  absent from the envelope (global non-tenant-scoped event); `assert.Empty(t, env.TenantID)`
  locks this contract in the test suite.

- **`port.Logger` interface** (`internal/core/port/logger.go`): minimal duck-typed `Warn`
  interface; `DepartmentService.WithLogger()` and `PlanService.WithLogger()` inject the service-
  layer logger. Cache `Set` failures are now surfaced at WARN level instead of silently discarded.

- **`GET /asyncapi` interactive viewer**: The `asyncAPICatalogHandler` now serves a browsable
  BCBP-themed HTML event catalog at `GET /asyncapi` (parsed from the embedded `api/asyncapi.yaml`
  via `go.yaml.in/yaml/v3`). Raw YAML remains at `GET /asyncapi.yaml`. Both are unauthenticated
  infra routes alongside `/healthz` and `/readyz`.

- **Floci local dev emulator** (`floci/floci:2.1.0-compat`): replaces the previous LocalStack
  reference in `.env-example` comments. `docker-compose.yml` now includes `floci` (host port 4568)
  and `floci-ui` (host port 4501) services; `scripts/init-floci.sh` provisions the
  `iam-catalog-events` SNS topic, `catalog-orgm-q`/`catalog-groupmap-q` SQS queues + DLQs, and
  both SNS→SQS subscriptions on container start. No Glue Schema Registry needed — this service
  publishes plain CloudEvents JSON (no Glue wire format). Set the AWS vars in `.env-example` to
  activate `SNSEventNotifier` against Floci during local dev.

- **Gap-12 fix — `DepartmentCatalogChanged` event publishing:** `port.EventNotifier` interface
  (`internal/core/port/event_notifier.go`); `NoopEventNotifier` default
  (`internal/adapter/outbound/events/noop_notifier.go`); `SNSEventNotifier` real implementation
  publishing to `iam-catalog-events` SNS topic with `EventType` MessageAttribute for SQS filter
  policies (`internal/adapter/outbound/events/sns_notifier.go`). `DepartmentService.notify()`
  called after every successful CAT-1 and CAT-2 write (best-effort, fail-open). `main.go`
  auto-selects `SNSEventNotifier` when `CATALOG_SNS_TOPIC_ARN` is set, else falls back to noop with a
  warning log. Downstream consumers (`iam-org-membership` via `catalog-orgm-q`,
  `iam-group-mapping` via `catalog-groupmap-q`) drop worst-case propagation from ~11 minutes to
  <1 second once infra provisions the topic and queues. See `deploy/messaging/README.md`.

- Initial extraction of the Catalog / Admin Config Service from `iam-org-membership`
  (ADR-0007) — global `departments` and `plans` reference tables, with no `tenant_id`
  and no RLS (LLD §10).
- CAT-1/CAT-2 department create/patch, CAT-3 delete-blocked, CAT-6/CAT-7 department
  read; CAT-4/CAT-5 plan list/get/patch; CAT-I1/CAT-I2 mesh-only bulk reads for
  `iam-org-membership`'s read-cutover.
- Two-tier `cat:departments`/`cat:plans` Valkey cache (60s TTL), advisory-only
  (CAT-FAIL-1 — every miss/timeout falls through to Postgres).
- `iam-org-membership` read-cutover: `CatalogReader`/`CatalogAdminClient` ports, a
  stale-if-error two-tier cache (`om:departments`/`om:plans` + 24h `:stale` fallback),
  and rewired `DepartmentService`/`DeptMembershipService`/`ProvisioningService`/
  `AuthZService` consumers.
- Helm chart (`deploy/helm/`) and CI/CD pipeline (`.github/workflows/`), both ported
  from `iam-user-profile`'s conventions and scaled to this service's shape (no
  outbox/SNS/SQS/S3/Glue, no RLS/GUC, single binary).
- Test coverage uplift to 98.9% (242 scenarios).
- `TestRoles_AppRoleHasNoBYPASSRLS` — verifies `catalog_admin_app` has no `BYPASSRLS`.
- `IAMCatalogAdminInternalErrorRate` and `IAMCatalogAdminOptimisticLockConflicts` alerts.
- `CATALOG_TTL_SECONDS` env var for the `cat:departments`/`cat:plans` cache TTL.
- `deploy/monitoring/slo-rules.yml` — multi-window burn-rate SLO alerts for the three §11.1
  route-class latency targets, mirroring `iam-org-membership`'s own SLO-rules pattern.
- `.github/workflows/validate-test.yml`'s Swagger staleness check (`check-swagger-stale.sh`
  existed but was never wired into CI).
- Helm chart: `imagePullSecrets`, a writable `/tmp` `emptyDir` (required by
  `readOnlyRootFilesystem: true`), `podAnnotations`/`podLabels`/`nodeSelector`/`tolerations`
  pass-through, `serviceAccount.name` override — parity with `iam-org-membership`'s chart.

### Changed

- `catalog_admin_request_duration_seconds` is now a Histogram, not a Summary (CAT-D13) — a
  Summary's client-side quantiles can't feed a burn-rate SLO's error-budget ratio.
- All third-party Go dependencies bumped to latest (`go get -u ./...` + `go mod tidy`): `pgx/v5`
  v5.10.0→v5.11.0, `go-redis/v9` v9.8.0→v9.22.0, `testify` v1.11.1→v1.12.1, `swaggo/swag`
  v1.8.12→v1.16.6, `go.opentelemetry.io/otel` v1.45.0→v1.46.0, plus indirect transitive bumps.
  `docs/swagger/*` regenerated (`make swag`) and diffed — no OpenAPI-surface change.

- Logs, metrics, and traces now follow `iam-org-membership`/`iam-realm-provisioner`:
  `gincommon.InitTracingFromEnv()` always (OTLP export still no-op until a collector is set),
  `ObservabilityMiddlewares` primed before collector registration, `pgmetrics.InitWithRegisterer`
  on gincommon's registerer, and `pgCfg.Tracer = NewOTelTracer` for `db.query` spans.
- Database connection, config, and error classification now follow the same siblings:
  `platform-pgcommon` bumped to v1.3.0; `wrapConnErr` remaps SQLSTATE 08/53/57/58 via
  `IsConnectionException`/`IsInsufficientResources`/`IsPgError`; inbound HTTP no longer
  imports `pgconn`; `MigrationDSNFromEnv()` takes no `appDSN` argument; test seed/assert
  SQL goes through `test/dbseed` (`pgcommon.NewPool`/`WithConn`) instead of a raw `pgxpool`.
- `test/postgres`/`test/e2e` parallelized (`t.Parallel()`) — `make test-ci` ~3x faster.
- Postgres config resolved via `pgcommon.ConfigFromEnv()`; error matching via
  `pgcommon.IsUniqueViolation`/`IsCheckViolation`/`ConstraintName`.
- `/healthz` now serves `gincommon.HealthHandler()` directly.
- Metrics unified under the `catalog_admin_` prefix; `/metrics` moved to a dedicated
  `METRICS_PORT`.
- `cache.go`/`middleware.go` log through the structured logger instead of stdlib fallbacks; server
  goroutines `recover()` and log-then-exit on panic.
- Postgres migrations consolidated into a single `000001_init_schema` file.

### Fixed

- **`record_version: 0` (or omitted) now returns `400 validation_error`** instead of a
  misleading `409 optimistic_lock_conflict` in `DepartmentService.Patch` and
  `PlanService.Patch`. `record_version` starts at 1 in the DB; a zero value means the client
  omitted the field entirely.

- **`io.ReadAll` error handled in `DepartmentHandler.Patch`**: previously discarded with `_`,
  leaving the body reset to partial bytes. Now returns `400 validation_error` immediately.

- **`as_of` timestamp in CAT-I1 response** captured before the service call instead of after
  response assembly, so it accurately reflects when the catalog snapshot was fetched.

- **`isOperatorOrSystemErrorSQLState` in `db.go`** now uses `errors.As(err, &pgErr)` to read
  `pgErr.Code` directly instead of `strings.Contains(err.Error(), "SQLSTATE 57")` string
  matching. Requires `pgconn` import in the outbound postgres adapter (correct layer).

- **Metrics double-counting resolved**: `WritesTotal` and `OptimisticLockConflicts` were
  incremented in both the HTTP handler layer and the Postgres repository layer. Handler-layer
  calls removed; sole recording point is the repository (inside `withPool` callback).

- **`domain` ConstLabel added to all `iam_catalog_admin_*` primary metrics** per the Enterprise
  Platform Observability Standard Tier 3 requirement. `legacyConstLabels` strips both
  `domain` and `environment` from the deprecated `catalog_admin_*` series.

- **`stdlib log.Printf` fallback removed** from `middleware.go` and `valkey/cache.go`; all
  output now routes exclusively through `platform-gincommon`'s structured logger.

- `errors.go` now sources `trace_id` via `gincommon.TraceIDFromContext`, matching `middleware.go`,
  instead of the raw OTel SDK API.
- `main.go`'s Postgres DSN assembly (`postgres.DSNFromEnv`) no longer corrupts `DATABASE_URL` when
  combined with `PG_STATEMENT_TIMEOUT`.
- Flaky metrics-assertion tests now assert before/after deltas instead of absolute counter values.
- Two hand-rolled test-only `pgx.Rows` mocks (`test/dbseed/pool.go`'s `bufferedRows`,
  `repo_whitebox_test.go`'s `mockRows`) updated for pgx v5.11.0's new `TypeMap()` interface method —
  no production code implements `pgx.Rows` directly, so no production behavior changed.
- `postgres.DSNFromEnv`'s no-`DATABASE_URL` branch (the `PG_*`-vars path, always applying
  `ApplyStatementTimeout`) had no direct test — closed the gap with
  `TestDSNFromEnv_NoDatabaseURL_AppliesStatementTimeout`, taking merged coverage to 100%.

### Removed

- Reverted a local `audit_log` table — no Audit Log Service ingest contract exists yet.
- Superseded rollout/gap-analysis docs; content is now in the LLD's own decision register.
