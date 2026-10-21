# Changelog

All notable changes to `iam-catalog-admin` are documented here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

**This service has not yet been deployed to any environment** — `[Unreleased]` is pre-production
development history, not a release note for users of a running system. Kept brief; the full
rationale for any entry lives in `docs/lld/iam-lld-catalog-admin-config-service.md`'s revision
history (§ "Revision history").

---

## [Unreleased]

### Changed

- **Runtime CA bundle (DLA-4845-1)** — distroless static-debian12 (pinned digest already the latest
  upstream) ships ca-certificates 20250419~deb12u1; deb12u2 removes the distrusted Comodo "AAA
  Certificate Services" and "emSign ECC Root CA - G3" roots. A new digest-pinned
  `debian:bookworm-slim` `certs` stage installs deb12u2 and its bundle replaces distroless's
  `/etc/ssl/certs/ca-certificates.crt` (148 certs, both roots absent; the Alpine builder's bundle
  still carries emSign). `.trivyignore` gains `DLA-4845-1 exp:2026-11-21`; remove both once
  distroless ships deb12u2.

- **`platform-gincommon/v2` v2.0.0 → v2.1.0** — additive release (RFC 9457 extension members);
  no new dependencies and no code change, the new extension API is not adopted.

- **Go toolchain 1.26.9 → 1.26.10** — fixes GO-2026-6809 (CVE-2026-111943, HIGH) in `crypto/x509`,
  which failed the govulncheck CI step and Trivy's image scan. `go.mod` directive updated to
  `go 1.26.10`; Dockerfile builder re-pinned to
  `golang:1.26.10-alpine@sha256:9ce231b2…f7ca`. `govulncheck` reports 0 findings.

- **RFC 9457 Problem Details adoption (complete)** — all HTTP error responses now carry
  `Content-Type: application/problem+json` and the standard `{type, title, status, detail,
  errorCode, traceId, timestamp}` envelope, served through `platform-gincommon/v2`'s
  `gincommon.AbortWithProblem` and the `*problem.Error` type. Domain sentinel errors are
  mapped by `domainToProblem` (`internal/adapter/inbound/http/errors.go`); the global error
  boundary is `gincommon.ObservabilityMiddlewares`. The last legacy error path — `GET /asyncapi`'s
  parse-failure response — was migrated from a custom `{"code":"internal_error","message":"..."}`
  body to `problem.NewInternalError(err)`, completing end-to-end RFC 9457 coverage. No custom
  error DTOs, no duplicate serialization logic.

### Added

- **CAT-I1 response wire contract test** (`TestInternalHandler_Departments_CAT_I1_WireContract`, `internal/adapter/inbound/http/internal_handler_test.go`) — decodes the handler's JSON response via a consumer-shaped struct (not `InternalDepartmentsResponse`) to pin all JSON field names (`id`, `code`, `name`, `is_system`, `is_active`, `record_version`) and the RFC 3339 `as_of` top-level field. Any field rename in `DepartmentResponse` now fails this test. Closes GM-GAP-004.

- **TND-Q3: five additional system departments seeded** — `000001_init_schema` extended to seed `TENDER_BD` (Tender / BD), `CONTRACTS` (Contracts), `PLANNING` (Planning), `HSE` (HSE), and `QA_QC` (QA / QC) as `is_system = true` catalog entries, bringing the global system-department count from 5 to 10. All five share the same immutability and retirement-prevention invariants as the original five (D-11, `chk_system_department_active`). Per-tenant activation/deactivation remains a concern for `iam-org-membership`; no per-tenant adjustment is made here (TND-Q3 §2.2, status: resolved at catalog layer).

- **`PlanCatalogChanged` SNS event** — CAT-5 plan patches now publish a `PlanCatalogChanged` event to `iam-catalog-events` after every successful write, so downstream consumers can immediately clear their `om:plans` caches instead of waiting for the 600 s TTL. Closes the `om:plans` cache-invalidation gap (no consumer exists yet for `catalog-orgm-plans-q`; publisher side is complete and infra-gated by `CATALOG_SNS_TOPIC_ARN`).
  - `port.EventNotifier` interface extended with `NotifyPlanChanged(ctx, code)`.
  - `SNSEventNotifier` now owns two publishers (one per `EventType` MessageAttribute: `DepartmentCatalogChanged` and `PlanCatalogChanged`) so SQS filter policies can route each to its own queue.
  - `PlanService.WithEventNotifier` injects the notifier; `notify()` calls it after every successful `Patch` and logs a `Warn` on error.
  - Schema: `internal/adapter/outbound/events/schemas/plan_catalog_changed.json` (payload: `code`, `change_type: "updated"`); CI drift-gated by `make schema-check`.
  - `api/asyncapi.yaml` updated with `PlanCatalogChanged` channel, operation, message, and payload schema.
  - Integration test: `TestNotifier_PlanChanged_PublishesGlueFramedPayload` and `TestNotifier_PlanChanged_ConsumerDecodesPayload` cover the full publish + Glue-decode round-trip against floci.

- **`DepartmentReactivated` change type** — `PATCH /operator/departments/:id` with `{"is_active": true}` now publishes `change_type: "reactivated"` instead of the previously incorrect `"renamed"`. `asyncapi.yaml` and `department_catalog_changed.json` schema updated to include the new enum value.

- **`pkg/pgstate` package** — Shared `IsOperatorOrSystemError(err)` helper (SQLSTATE class 57/58) extracted from both `internal/adapter/outbound/postgres/db.go` and `internal/adapter/inbound/http/middleware.go` into `pkg/pgstate/pgstate.go`. Arch-lint updated to declare `pgstate` as a component both adapter layers may depend on, eliminating the silent-divergence risk.

- **Tier 1 `platform_dependency_request_seconds` metric** — Outbound AL-5 calls are now observed on the platform-shared histogram (`dependency="auditlog"`, `result=success|transient_error|rejected|error`). `ObserveDependencyCall(dependency, result, duration)` helper in the metrics package; wired in `auditlog/client.go`.

- **`iam_catalog_admin_event_publish_total` metric** — Tier 3 counter tracking SNS publish attempts per event type and outcome (`success|error`). `RecordEventPublish(eventType, outcome)` helper; wired in `SNSEventNotifier.NotifyDepartmentChanged` and `NotifyPlanChanged`.

- **AL-5 distributed tracing restored** — `auditlog/client.go` creates a child span (`auditlog.WriteEntry`) via `gincommon.NewTracer` so background drainer calls are visible in Jaeger/Tempo. Span errors are recorded on transport failures, 429/5xx, and permanent rejections. Replaces the previously removed `otelhttp.NewTransport` client span.

- **`notify()` error logging** — Both `DepartmentService.notify()` and `PlanService.notify()` now log a structured `Warn` line when a publish fails (previously silently discarded), using the already-wired `s.logger`. Noop path (unset `CATALOG_SNS_TOPIC_ARN`) remains silent.

### Changed

- **Go toolchain 1.26.6 → 1.26.9** — fixes 12 stdlib vulnerabilities (GO-2026-6613, GO-2026-6612, GO-2026-6611, GO-2026-6610, GO-2026-6609, GO-2026-6608, GO-2026-6607, GO-2026-6605, GO-2026-6603, GO-2026-6600, GO-2026-6599; in `net/http`, `crypto/tls`, `html/template`, `net/textproto`). `go.mod` directive updated to `go 1.26.9`.

- **`platform-pgcommon` v1.3.0 → `/v2` v2.0.1** (CAT-GAP-011 — fleet alignment with `iam-audit-log`'s v2.0.1). All 17 Go source files updated: import paths changed from `platform-pgcommon/…` to `platform-pgcommon/v2/…`. `main.go`: `pgmetrics.InitWithRegisterer(name, version, reg)` replaced by `pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(constLabels), reg)` — the v2 API adopts the platform Observability Standard's `{domain, service, environment}` identity model instead of `{service, version}`.

- **Security and dependency updates** — `golang.org/x/net` v0.59.0 → v0.61.0 (GO-2026-6617: HTTP/2 HPACK encoder race); `prometheus/client_golang` v1.24.1 → v1.25.0; `redis/go-redis/v9` v9.22.0 → v9.23.0; `alicebob/miniredis/v2` v2.39.0 → v2.40.0; `aws-sdk-go-v2` core v1.47.1 → v1.47.3 (+ config v1.33.9, credentials v1.20.9, glue v1.171.0, sns v1.47.5, sqs v1.52.4, and all sub-module patch bumps); `x/crypto` v0.58.0, `x/sys` v0.49.0, `x/text` v0.43.0, `x/sync` v0.24.0. `govulncheck` reports 0 findings after all updates.

- **Swagger regenerated** — `docs/swagger/` now correctly includes `api_rate_limit_rps`, `api_request_budget_monthly`, `llm_token_quota_monthly`, `model_tier` in both `PlanPatchRequest` and `PlanResponse` definitions (fields existed in `dto.go` but were absent from the previously committed swagger artifacts).

- **CAT-I1 SLO published in README** — `### SLOs (published contract)` table added to the Observability section, documenting ≤30 ms p99 for CAT-I1/CAT-I2 with consumer alerting guidance (p99 > 500 ms threshold on `platform_dependency_request_seconds{dependency=catalog}`). Closes GM-GAP-005.

- **iam-group-mapping now an active CAT-I1 consumer** — `catalog-groupmap-q` SQS queue is provisioned and live; removed "(future)" qualifier from all README/ARCHITECTURE references to the Group Mapping Service as a CAT-I1 caller.

- **`platform-events` upgraded v1.4.0 → v2.1.0** — Import paths updated throughout (`/v2/pkg/...`). `events.InitWithRegisterer` replaced with `events.InitMetrics(MetricsIdentity{Domain, Service}, registerer)` in `main.go`. All 13 test packages pass with v2. Glue frame wire format is now identical between this service (publisher) and `iam-org-membership`/`iam-group-mapping` (consumers), closing CAT-GAP-001 and CAT-GAP-007.

- **`platform-gincommon` upgraded v1.3.0 → v1.6.0** — `Config` now requires `Domain` and `Environment` fields; all `gincommon.Config{}` literals in production and test code updated. `gincommon.MetricsHandler()` replaces `promhttp.Handler()` in `main.go`; `gincommon.NewSpanTracer` replaces the deleted `otel_tracer.go`. Gap-11 pin test (`TestIdentityBridgeMiddleware_NilTenantID_Accepted`) added.

- **`NewGlueCodecFromEnv` factory** — AWS region/endpoint resolved through `plateventsconfig.LoadSNS()` (same chain as the SNS publisher) so all AWS event-infrastructure settings share a single source. `main.go` no longer imports raw `aws-sdk-go-v2/config` or `aws-sdk-go-v2/service/glue`.

- **DB CHECK violation translation moved to the repository** — `pgcommon.IsCheckViolation`/`pgcommon.ConstraintName` calls removed from `department_service.go` (core layer, architectural violation). Translation now lives in `deptUpdateFromTx` inside `department_repository.go` (the correct outbound-adapter layer). `platform-pgcommon` import removed from the service layer.

- **`isOperatorOrSystemErrorSQLState` de-duplicated** — Previously private and identical in both `postgres/db.go` and `http/middleware.go`. Replaced by `pgstate.IsOperatorOrSystemError` from the new shared `pkg/pgstate` package.

- **All observability routed through platform libraries** — Direct `otelhttp`, `promhttp`, and `prometheus` imports removed from `main.go` and outbound adapters. Tracing: `gincommon.NewSpanTracer` (pgcommon pool), `gincommon.NewTracer` + `gincommon.InjectTraceContext` (AL-5 client). Metrics: `gincommon.MetricsHandler()`, `gincommon.MetricsRegisterer()`. No direct OTel TracerProvider management outside platform-gincommon.

- **Integration test `registerSchema` covers all produced schemas** — Previously registered only `DepartmentCatalogChanged`. Now iterates `eventsadapter.ProducedSchemas()` and registers every schema (currently `DepartmentCatalogChanged` + `PlanCatalogChanged`) in the same test registry.

- **Dependency updates** (minor/patch within same major): `platform-gincommon` v1.6.0, `platform-events/v2` v2.1.0, `aws-sdk-go-v2/service/glue` v1.168.0, `go.opentelemetry.io/otel` v1.47.0, `redis/go-redis/v9` v9.23.0, and several AWS SDK patch bumps.

### Fixed

- **`DepartmentReactivated` semantic correctness** — Re-activating a retired department (`PATCH` with `is_active: true`) previously published `change_type: "renamed"`. Now correctly publishes `"reactivated"`.
- **`notify()` observability** — SNS publish failures were silently discarded with `_ =`. Now logged at `Warn` level.
- **Duplicate SQLSTATE helper** — Two identical private functions were a silent divergence risk; removed in favour of `pkg/pgstate.IsOperatorOrSystemError`.
- **`plan_catalog_changed.json` tracking** — Schema file was created but not `git add`-ed; added to the index.

### Added

- **`plans.audit_query_window_days`** (LLD v1.41, CAT-D15), the HLD §6.6 audit log query window, read by the Audit Log Service from CAT-I2. This closes the last open item of Audit LLD AL-Q13.
  - Schema: migration `000003` adds `int NOT NULL CHECK (> 0)`, seeded Starter 365 / Pro 1095 / Enterprise 2555. The backfill runs with `trg_touch_plans` disabled, so no `record_version` moves.
  - API: returned by CAT-4/CAT-5/CAT-I2 and editable through CAT-5 (`>= 1`, else `400 validation_error`). CAT-5's audit entry diffs it.
- **CAT-1/CAT-2/CAT-5 writes are audited in the Audit Log Service (CAT-Q7 resolved, LLD v1.40 §7.6.1, CAT-D14).**
  - Write path: each write's repository transaction also inserts the AL-5 entry into the new `pending_audit_entries` table (migration `000002`), so a committed write always has its entry and a rolled-back one never does. Update paths `FOR UPDATE`-lock the pre-image for the before/after diff.
  - Delivery: a background drainer in every pod (`cmd/catalog-admin-config/audit_delivery.go`) POSTs rows to `POST /api/v1/internal/audit-entries` and deletes them on `201`/`200`. It retries `429`/`5xx`/transport errors with backoff and parks other `4xx` as `failed`. It never runs on a request path.
  - Mapping: `config.department.created`/`config.department.updated`/`config.plan.updated`, with source names `DepartmentCreated`/`DepartmentUpdated`/`PlanUpdated`. These are AL-5 provenance labels, not SNS events.
  - Idempotency key: `uuidv5(table:id:record_version:updated_at)`. `updated_at` keeps keys unique after a database restore rolls `record_version` back.
  - Tenant: every entry is platform-owned and carries Audit Log's platform-scope tenant sentinel.
  - Config: `AUDIT_LOG_BASE_URL` (unset = delivery off, entries accumulate) and `AUDIT_PLATFORM_TENANT_ID` (required with the URL; startup fails otherwise), plus `AUDIT_DELIVERY_INTERVAL`/`AUDIT_DELIVERY_BATCH_SIZE`/`AUDIT_LOG_TIMEOUT`. The Helm chart has the env vars and opens NetworkPolicy egress to Audit Log only when the URL is set.
  - Monitoring: metrics `iam_catalog_admin_audit_delivery_total{outcome}` and `iam_catalog_admin_pending_audit_entries{status}`; alerts `IAMCatalogAdminAuditEntriesRejected` and `IAMCatalogAdminAuditDeliveryStalled`.
- **`DepartmentCatalogChanged` is Glue-framed and schema-governed, like every IAM event** (LLD v1.37).
  - Codec: the SNS publisher's `events.WithCodec(ValidatingCodec(GlueCodec))` validates the payload against the embedded schema, then prepends the Glue header and sets `dataschema`.
  - Version resolution: the Glue version is looked up once at startup by definition (`GetSchemaByDefinition`) and must be `AVAILABLE`; an unregistered definition fails startup.
  - Schema: `api/asyncapi.yaml`'s payload is now the `data` object (OPEN), and `schema-gov extract` derives `internal/adapter/outbound/events/schemas/department_catalog_changed.json` from it with a CI drift gate.
  - Workflows: `schema-registry`/`schema-prune`/`freeze-watchdog`/`schema-health-quarterly`.
  - Makefile: `extract-schemas`/`schema-check`/`schema-validate`/`schema-register`/`schema-verify`/`schema-prune`.
  - Monitoring: `deploy/monitoring/schema-registry-alerts.yml`.
  - Config: `GLUE_REGISTRY_NAME` is required with `CATALOG_SNS_TOPIC_ARN` outside dev.
  - Local dev: floci provisions the registry and schema.
  - Tests: a new `test/integration` floci tier, part of `make test-ci` and the coverage merge.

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

- **Audit delivery is on by default in-cluster** (LLD v1.44). Helm `AUDIT_LOG_BASE_URL` = `http://iam-audit-log.iam.svc.cluster.local:8080` (Audit LLD rev 0.17, AL-Q17). The audit egress rule is narrowed from any namespace to this release's own namespace, where Audit Log is deployed. The peer is `podSelector`-only, so no namespace name is hardcoded. Set the URL to `""` to turn delivery off.
- **`AUDIT_PLATFORM_TENANT_ID` now defaults to Audit Log's published `platform_tenant` sentinel `00000000-0000-0000-0000-0000000000b1`** in the Helm chart and `.env-example` (Audit LLD rev 0.15, AL-D14; LLD v1.43). Delivery still waits on `AUDIT_LOG_BASE_URL`: Audit Log's own mesh address is its open AL-Q17.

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

- **Audit delivery hardening** (LLD v1.42, found in a production-readiness review of v1.40):
  - Idempotency key now includes `updated_at`. Without it, a restore to an older backup would make the next edit reuse a key Audit Log already held, and the change would be dropped as a replay.
  - Claims lease rows for batch × timeout + 30 s, and `MarkRetry` sets the backoff. The 2 s backoff-as-lease let other replicas re-claim and re-send rows still waiting in a slow batch.
  - Only a fully delivered batch re-drains at once, so an Audit Log outage isn't hit with the whole backlog back to back.
  - The backlog gauge is reported with delivery off, and there is a new `iam_catalog_admin_audit_delivery_enabled` gauge, so a forgotten `AUDIT_LOG_BASE_URL` raises `IAMCatalogAdminAuditDeliveryStalled`.
  - Metadata over AL-5's 8 KiB limit is capped to the changed field names instead of being permanently rejected.
  - LLD §15.1 now states that audit entries carry operator user ID/IP/user agent until delivered.
- **CAT-Q7 addressed against Audit Log's AL-5 direct-write contract** (LLD v1.39, §7.6.1, CAT-D14). The contract now exists (Audit LLD rev 0.13), so the LLD specifies Catalog's side: the entry-type mapping for CAT-1/CAT-2/CAT-5, actor/target/metadata, the idempotency key, and durable same-transaction delivery following `iam-realm-provisioner`. One blocker goes back to Audit Log: AL-5 requires `tenant_id`, and Catalog writes are global. Audit Log has since resolved that with a platform-scope tenant sentinel, and v1.40 implements the design (see **Added**).
- **The LLD contradicted itself about whether this service publishes events** (LLD v1.38). §3.3.3, the §7 intro, §7.5, §7.6 and the dependency-edge note still said it publishes no events and doesn't depend on `platform-events`. §7.2 and the code have published `DepartmentCatalogChanged` through `platform-events.Publisher` since v1.36. The stale passages, the §3.1 `require` block and the §3 package tree are corrected. §7.2 now states that creates, renames and retires are one event type (told apart by `change_type`) and that plan writes (CAT-5) publish no event. Docs only.
- **Terraform example subscribed both catalog queues with `raw_message_delivery = false`.** The platform-events SQS consumer doesn't unwrap SNS notifications, so every message would have failed downstream. It's now `true`, matching floci and iam-delegation.
- **The Helm chart couldn't enable the notifier.** It had no `CATALOG_SNS_TOPIC_ARN` env var and no 443 egress (SNS/Glue/STS). The chart now has env vars, NetworkPolicy egress gated on the topic, and an IRSA note.
- **`cmd/` and `internal/adapter/outbound/events` tests never ran in CI.** Neither package was in `TEST_INTERNAL_PKGS`; both are now.
- **`deploy/messaging/README.md` marked the `iam-group-mapping` catalog consumer as done.** No such consumer exists (Gap-14); the README now says so.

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
