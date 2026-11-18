# Security

## No RLS, no tenant isolation to enforce

Neither `departments` nor `plans` (nor the `pending_audit_entries` buffer) carries a `tenant_id` —
there is no row-level security policy, no GUC to inject, and no cross-tenant leakage risk to
reason about for these tables. This is
the single biggest structural difference from every RLS-scoped sibling service.

## Trust boundary

- Trusts `x-user-id`/`x-tenant-id`/`x-tenant-roles` headers because mTLS guarantees they
  originate from Envoy after JWT validation (or from the mesh directly for `iam-system` calls).
  No JWT parsing in this service.
- `x-tenant-id` is required and 401-enforced on every route even though it's never read again
  after parsing (CAT-D12) — platform-wide header-contract uniformity, not a functional need here.
- Because the headers are trusted, the network is the boundary: the Helm NetworkPolicy admits the
  API port only from the gateway namespace and `networkPolicy.internalCallers` (org-membership,
  `group-mapping`, audit-log, delegation by `app.kubernetes.io/name`), not every pod in the namespace. A new
  in-cluster caller must be added there.
- Internal routes (`/api/v1/internal/*`) are gated by that NetworkPolicy —
  `RequireSystemRole` (the `iam-system` role check) is defense-in-depth on top of that, not the
  primary boundary. Operator routes refuse the `iam-system` service identity (403), so it can
  only read, and no write is audited without an actor.
- **CD-19 access matrix is asserted in CI** (`.github/scripts/cd19-access-matrix.sh` + `.py`, run
  at the end of `helm-check.sh`): the chart is rendered with base, dev, staging and prod values and
  the parsed policies must allow exactly this — Istio AuthorizationPolicy: Entitlements
  (`<trustDomain>/ns/commercial/sa/commercial-entitlements`) and each `planReaders` principal get
  exactly `GET /api/v1/internal/plans` (CAT-I2), the one namespace rule is
  `[iam, gateway, observability]`, no other principal, and Billing (`billing` /
  `commercial-billing`) nowhere; NetworkPolicy: `commercial` only with pod label
  `commercial-entitlements`, `workflow-app` only with its `planReaders` pod selector, no
  namespace-only peer for `commercial`/`billing`/`bff`, Billing not admitted at all. Staging and
  prod fail if the AuthorizationPolicy does not render; base/dev (mesh off) print that explicitly.
  A new caller means updating the matrix in `cd19-access-matrix.py` as well as the values. The
  live-cluster counterpart is `cd19-staging-check.sh`.
- **Outbound, the one edge is Audit Log AL-5** (`platform-audit`'s background Runner only, never a
  request path). The library client calls it as the `iam-system` principal (`x-user-id: …0000a1`,
  `x-tenant-roles: iam-system`, `x-tenant-id` = Audit Log's platform tenant `…00b1`, plus
  `Idempotency-Key`) over the same mesh mTLS. Audit Log admits the caller by its mesh principal, so
  the Helm `serviceAccount.name` is set explicitly to `iam-catalog-admin` — a name derived from a
  `fullnameOverride` would get `403` (`not_admitted`) on every call.
  The Helm NetworkPolicy opens egress to it (`networkPolicy.auditLogEgress`, port 8080) only when
  `env.AUDIT_LOG_BASE_URL` is set (the chart default, `http://iam-audit-log.iam.svc.cluster.local:8080`);
  Audit Log shares this namespace, so the peer has no `namespaceSelector` (same namespace only) and an empty `podSelector` until Audit Log's pod labels are published.

## Write authorization is a service-layer check, not a DB mechanism

Every write route (CAT-1, CAT-2, CAT-5) re-checks `rc.Roles` for `platform_operator` **inside the
handler** in addition to the `RequireOperatorRole` route-group middleware — mirrors the source
LLD's OP-1/OP-6/OP-7 enforcement pattern. The DB grants `SELECT` broadly (mesh-readable) and
restricts `INSERT`/`UPDATE` to the single `catalog_admin_app` role (no migrator/app split — see
[database.md](database.md#roles-lld-9)). No role is granted `DELETE` at all on either table —
hard-delete is trigger-blocked regardless (D-4/OP-3), and the grant is withheld too, in defense in
depth. The one exception is `pending_audit_entries` (`SELECT`/`INSERT`/`UPDATE`/`DELETE`), since
`platform-audit`'s Runner deletes each row once Audit Log accepts it.
`auditoutbox.CheckEnqueueAccess` fails
startup if the app role can't insert.

**Audit trail (CAT-D14, CAT-Q7 resolved):** every CAT-1/CAT-2/CAT-5 write is recorded in the Audit
Log Service via AL-5, enqueued in the write's own transaction and delivered in the background —
see [flows-and-concurrency.md](flows-and-concurrency.md#audit-delivery-background-lld-761-cat-d14).
Structured request logging is no longer the only record.

**CI verifies `NOBYPASSRLS` directly against a real Postgres** —
`TestRoles_AppRoleHasNoBYPASSRLS` (`test/e2e/roles_test.go`).

## No tenant PII

Neither catalog table has ever held personal data. The one exception is transient:
`pending_audit_entries` rows carry the acting operator's user ID, IP address and user agent (the
AL-5 `actor`/`ip_address`/`user_agent` fields) until the Runner delivers and deletes them (a row
disposed of with `auditoutbox.Discard`/`Resolve` is scrubbed at once) — Audit
Log is the system of record for that data from then on. See LLD §15 (§15.1 corrected in v1.42,
which previously said no PII passes through).

# Observability

## SLOs (LLD §13.1)

| Endpoint | Target |
|---|---|
| `GET /departments[/:id]` (CAT-6/7), cache hit | 15 ms p99 |
| `GET /departments[/:id]` (CAT-6/7), cache miss | 40 ms p99 |
| `GET /internal/departments` (CAT-I1) | ≤30 ms p99 |
| `GET /internal/plans` (CAT-I2) | ≤30 ms p99 |
| `POST /operator/departments` (CAT-1) / `PATCH .../:id` (CAT-2) | 100 ms p99 |
| `GET`/`PATCH /operator/plans[/:code]` (CAT-4/5) | 100 ms p99 |
| Availability | 99.9% monthly |

These figures are this LLD's own proposal (no direct precedent in the source LLD for the
operator-facing endpoints) and are tracked as an open confirmation item (CAT-Q5, LLD §19) rather
than a fully agreed contract.

## Metrics

All `iam_catalog_admin_*` collectors are built with gincommon's Tier 3 constructors on
`gincommon.MetricsRegisterer()`, carrying `gincommon.MetricsConstLabels()` — `{domain, service,
environment}`, the same identity as `platform_http_requests_total` — via `metrics.Register`
(`internal/adapter/outbound/metrics/metrics.go`, idempotent; a no-op until the identity is set).
See `docs/observability/` for tiers, the generated inventory and the alert runbooks. The pre-standard `catalog_admin_*` twins were removed with no
compatibility period (never deployed), like the platform libraries' own legacy names.

- `iam_catalog_admin_requests_total{route, status}` — every CAT-1 through CAT-I2 call's terminal
  outcome, recorded by `requestMetricsMiddleware` (`router.go`) scoped to the `/api/v1` group.
  `route` is `c.FullPath()` (the matched route template), never a raw path, so cardinality stays
  bounded regardless of how many UUIDs are requested.
- `iam_catalog_admin_request_duration_seconds{route}` — a **Histogram** (buckets at 5/10/15/20/30/40/
  50/75/100/250/500/1000/2500ms, landing exactly on the LLD's own SLO thresholds), not a Summary
  (reversed from the original design — CAT-D13, LLD §16): a Summary's client-side quantiles can't
  answer "what fraction of requests were under 40ms" or be aggregated across routes/pods, which
  `deploy/monitoring/slo-rules.yml`'s multi-window burn-rate alerts need. Feeds the SLOs above and
  that file directly.
- `iam_catalog_admin_writes_total{table, op}` — `departments`/`plans` inserts and updates,
  incremented once per write, only inside the repository's `withPool` callback
  (`DepartmentRepository.Insert`/`Update`, `PlanRepository.Update`) after the write and its audit
  enqueue succeed; no handler increments it (see
  [flows-and-concurrency.md](flows-and-concurrency.md)). The earlier handler-plus-repository
  double-count is gone. The increment runs just before commit, so a rare commit failure is still
  counted.
- `iam_catalog_admin_cache_hits_total{key}` / `iam_catalog_admin_cache_misses_total{key}` — this
  service's own `cat:departments`/`cat:plans` cache, instrumented at the Valkey adapter layer (not
  the core service layer, to keep the hexagonal boundary intact). Shipped as two counters, not a
  ratio gauge — derive hit ratio via
  `sum(rate(iam_catalog_admin_cache_hits_total[5m])) / (sum(rate(iam_catalog_admin_cache_hits_total[5m])) + sum(rate(iam_catalog_admin_cache_misses_total[5m])))`.
  A real Valkey error (not a plain miss) is excluded from this metric — `/readyz`'s cache check is
  the signal for Valkey actually being down.
- `iam_catalog_admin_optimistic_lock_conflicts_total{table}` — CAT-2/CAT-5's `409` rate. A sustained
  nonzero rate is itself diagnostic of a caller retry-storm or tooling bug — writes are rare
  enough in steady state that any sustained rate is unexpected.
- Tier 1 HTTP metrics from `gincommon.ObservabilityMiddlewares` (`platform_http_requests_total`,
  `platform_http_request_duration_seconds`, `platform_build_info{version}`, ...) — shared shape
  across the whole platform, `{domain, service, environment}` labelled, distinct from (and
  in addition to) the `iam_catalog_admin_*` metrics above.
- `iam_catalog_admin_audit_delivery_total{outcome}` — AL-5 delivery attempts: `success`
  (delivered), `failure` (rejected or invalid, row parked `failed`), `error` (retry, `skew`,
  `not_admitted` — the row waits) — the registry's fixed `outcome` vocabulary. Fed from
  `platform-audit`'s Runner through its `Observer` (`legacyAuditMetrics` in
  `cmd/catalog-admin-config/audit_delivery.go`) for the library's compatibility period.
- `iam_catalog_admin_pending_audit_entries{status}` — gauge of `pending_audit_entries` rows by
  `status` (`pending`/`failed`), set from the Runner's backlog sample — also when delivery is
  disabled, so a forgotten `AUDIT_LOG_BASE_URL` still shows a growing backlog. Every replica
  reports the same count, so alerts use `max()`, not `sum()`.
- `iam_catalog_admin_audit_delivery_enabled` — gauge, `1` when `AUDIT_LOG_BASE_URL` is set (the
  Runner has a client), `0` when entries only accumulate.
- `platform_audit_*` — platform-audit's own metrics (`audit.InitMetrics`, same identity and
  registerer): deliveries by outcome, pending entries and oldest pending age, invalid entries
  skipped at enqueue, runner up/last tick, delivery enabled. New monitoring uses these; the three
  `iam_catalog_admin_audit_*` metrics above go when the compatibility period ends.
- `platform_db_*` pool/query/retry instruments from `pgmetrics.InitWithIdentity` (called before
  `pgcommon.NewPool`, so the pool gauges `platform_db_pool_connections{state}` /
  `platform_db_pool_max_connections` are registered), and platform-events' `platform_*` metrics
  from `events.InitMetrics` — both with the identity taken from `gincommon.MetricsConstLabels()`,
  on the same `gincommon.MetricsRegisterer()` as HTTP and `iam_catalog_admin_*` collectors.
- `platform_dependency_request_seconds{dependency, operation, outcome}` — the registry's shared
  histogram, owned by platform-events (SNS publish, Glue codec); `platform-audit`'s client records
  AL-5 deliveries on the same series as before, `dependency="auditlog"`, `operation="write_entry"`.
  SNS publish outcomes are platform-events' `platform_messages_published_total{topic, event_type,
  outcome}` — there is no service-side publish counter.

**Not emitted by this service, but relevant to full observability:** `om:departments`/`om:plans`/
`gm:departments` cache-miss rate and stale-if-error activation count are Core's and Group Mapping
Service's own metrics — don't look for them on this service's `/metrics`.

`/metrics` is served on a **dedicated port** (`METRICS_PORT`, default `9090`), separate from the
API port (`APP_PORT`, default `8081`) — so a NetworkPolicy can grant the monitoring namespace
scrape access without also granting API access.

## Tracing and logging

OTel Go SDK, W3C Trace Context (`gincommon.InitTracingWithConfig`, always installed with the metrics identity —
in-process spans get valid trace IDs even without a collector; OTLP export is a no-op until
`OTEL_EXPORTER_OTLP_ENDPOINT` is set). `pgcommon.Config.Tracer` is wired via
`gincommon.NewSpanTracer(cfg.ServiceName)` so every query emits a `db.query` span on the same
TracerProvider. `platform-audit` emits a `platform_audit.enqueue` span per enqueue and, through
its `otelhttp` transport, a client span per AL-5 call (propagating W3C `traceparent`). A typical trace: `inbound.http → core.service → outbound.postgres → outbound.valkey` —
no other IAM service on the request path. Structured JSON logs carry
`trace_id`, `request_id`, `tenant_id`
(logged on **every** request line, not just writes — the header is required but its parsed value
is never used again, CAT-D12/LLD §13.3), and the `platform_operator` principal's `sub` for every
CAT-1/CAT-2/CAT-5 write.

## Dashboards

A "Catalog / Admin Config" Grafana folder:

- **Requests & Writes** — the only dashboard this repo actually ships:
  `deploy/monitoring/dashboards/catalog-admin-requests-writes.json`. Request rate/latency for
  CAT-1 through CAT-I2 by route, cache hit ratio, optimistic-lock-conflict rate.
- **Consumer Health** (cross-service, sourced from Core's and Group Mapping's own metrics — not
  built here) — `om:*`/`gm:*` cache-miss rate and stale-if-error activation count; the signal that
  this service is degraded from a consumer's perspective even when every panel above looks
  healthy.
- **Platform Audit** — `deploy/monitoring/dashboards/platform-audit.json`, platform-audit's own
  dashboard over `platform_audit_*`, vendored from the library.
- **Migration Soak** (Wave-1 only) — retired; the Contract step has completed and the `410 Gone`
  routes it would have watched no longer exist in Core at all.

## Alerts (`deploy/monitoring/app-alerts.yml` / `prometheusrule.yaml`)

Every alert (these, the SLO burn-rate alerts and the schema-registry alerts) carries a `runbook`
annotation pointing at its entry in `docs/observability/runbooks.md`;
`.github/scripts/check-alert-runbooks.py` (in `make metrics-lint`) fails CI otherwise. That
directory also holds the Observability Standard implementation notes, the generated metric
inventory (`make metrics-inventory`) and the renamed metric names.

| Condition | Severity | Alert name |
|---|---|---|
| `/readyz` failing (via scrape-absence, `absent(up==1)` for 2m) | critical (SEV-2) | `IAMCatalogAdminDown` |
| Optimistic-lock-conflict rate sustained > 0 for > 15 min | warning (SEV-3) | `IAMCatalogAdminOptimisticLockConflicts` |
| CAT-I1/CAT-I2 error rate > 10% over 5 min | critical (SEV-2) | `IAMCatalogAdminInternalErrorRate` |
| Generic 5%/20% error rate on all routes | warning/critical | `IAMCatalogAdminHighErrorRate` / `CriticalErrorRate` |
| p99 latency over 250 ms / 1 s on all routes | warning/critical | `IAMCatalogAdminHighLatency` / `CriticalLatency` |
| Fewer than 2 pods reporting `up` for 5 min | warning | `IAMCatalogAdminReplicasMissing` |
| Any `pending_audit_entries` row parked `failed` for 5 min (a CAT-1/2/5 change missing from the audit trail) | warning (SEV-3) | `IAMCatalogAdminAuditEntriesRejected` |
| `pending_audit_entries` rows still pending for 15 min (Audit Log unreachable, or delivery not configured — `iam_catalog_admin_audit_delivery_enabled == 0`; nothing lost) | warning (SEV-3) | `IAMCatalogAdminAuditDeliveryStalled` |
| platform-audit's own rules over `platform_audit_*` (SLO burn-rate included), vendored as `deploy/helm/files/platform-audit.rules.yml`, rendered by `templates/prometheusrule-platform-audit.yaml` (raw twin `deploy/monitoring/platform-audit-rules.yml`) | per the library | the library's alert names |
| `platform_messages_published_total{outcome="error"}` (platform-events) rate > 0 sustained for 10 min (SNS publish failures; cache consumers self-heal on TTL) | warning (SEV-3) | `IAMCatalogAdminEventPublishErrors` |

`IAMCatalogAdminDown` uses scrape-absence, not a literal `/readyz` HTTP check — the same proxy
every sibling service in this platform uses (no blackbox-exporter probe anywhere in this stack). A
pod failing readiness is removed from Service endpoints and, if sustained, stops being scraped as
`up`, which this catches. The two `IAMCatalogAdminAudit*` alerts stay for platform-audit's
compatibility period alongside the library's rules. A parked (`failed`) audit row is replayed with
`catalog-admin-config audit-admin requeue` once the cause is fixed (or closed with `discard`/`resolve`) — its
idempotency key is unchanged, so Audit Log deduplicates any replay. **Deliberately no `prometheus-adapter` custom-metrics HPA rule** — this
service scales on CPU/memory only (`deploy/helm/templates/hpa.yaml`); at MVP scale, request-rate
growth is a manual "add replicas" decision, not an automated scale target.

# Configuration

**Key env vars** (`.env-example` is the authoritative local-dev list):

| Variable | Default | Notes |
|---|---|---|
| `APP_ENV` | `dev` | `local`/`dev`/`test`/`staging`/`prod` only (the platform libraries reject `production`) — non-`dev` sets `gin.ReleaseMode`; `prod`/`staging` escalate certain config warnings to startup panics |
| `APP_NAME` | `iam-catalog-admin` | Service name: logs and the `service` metric label (must match the `iam_catalog_admin_` prefix) |
| `OBSERVABILITY_DOMAIN` | `iam` | `domain` metric label |
| `APP_PORT` | `8081` | API HTTP listen port |
| `METRICS_PORT` | `9090` | **Separate** listener for `/metrics` — never shares a port with the API |
| `BUILD_VERSION` | `dev` | Injected via `-ldflags` at build time |
| `DOCS_ENABLED` | `false` | Gates Swagger UI in production (always on outside production) |
| `DOCS_AUTH_TOKEN` | — | If set alongside `DOCS_ENABLED=true` in production, gates `/swagger/*` behind `Authorization: Bearer <token>` |
| `SHUTDOWN_DELAY` | `5s` (Helm) / `1s` (local) | Keep serving this long after SIGTERM before draining (endpoint-removal lag); plus the 30 s API drain, the 10–15 s metrics/audit-Runner stop and the 5 s flush must fit `terminationGracePeriodSeconds` (55) |
| `GOMEMLIMIT` | `230MiB` (Helm) | Go GC soft limit, ~90% of the memory limit; change it with `resources.limits.memory` |
| `CATALOG_TTL_SECONDS` | `60` | `cat:departments`/`cat:plans` cache TTL. Malformed value logs a warning and falls back to 60s (not silently discarded — see CHANGELOG) |
| `DATABASE_URL` | — | Full DSN; takes precedence over `PG_*` vars |
| `PG_HOST` / `PG_PORT` / `PG_USER` / `PG_PASSWORD` / `PG_DBNAME` / `PG_SSLMODE` | — | DSN parts, used only if `DATABASE_URL` is unset (local dev). Helm uses the `DATABASE_URL` secret, so sslmode goes in that URL; an insecure one panics at startup in prod/staging |
| `PG_MAX_CONNS` | `10` | Sized for read-heavy, write-rare workload |
| `PG_MIN_CONNS` | *(unset)* | pgcommon default: 2, or 0 with `PG_BOUNCER_MODE=true` |
| `PG_BOUNCER_MODE` | `true` (prod) / `false` (local) | If `true`, `MIGRATION_DATABASE_URL` (or `DATABASE_URL`) is **required** — checked at startup |
| `MIGRATION_DATABASE_URL` | — | Direct (non-PgBouncer) DSN for migrations — `pg_advisory_lock` is session-scoped |
| `PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` | `5s` / `2s` (Helm) | Applied by pgcommon with `SET LOCAL` on every transaction (PgBouncer-safe), never to the migration connection; a statement or lock timeout answers `503 db_unavailable` |
| `PG_SLOW_QUERY_THRESHOLD` | `200ms` | Slow-query log threshold |
| `VALKEY_URL` | `localhost:6381` (local) | Redis connection string; **must** use `rediss://` in production/staging (checked at startup) |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | collector (Helm) | OTLP gRPC collector; unset means `localhost:4317`. Trace `service.name` is `APP_NAME` (`InitTracingWithConfig`), not `OTEL_SERVICE_NAME` |
| `OTEL_TRACES_EXPORTER` | — | `none` turns export off (local dev without a collector) |
| `OTEL_EXPORTER_OTLP_INSECURE` / `OTEL_TRACES_SAMPLER_RATIO` / `OTEL_PROPAGATOR_BAGGAGE` / `OTEL_TRACES_IGNORE_REMOTE_PARENT_SAMPLED` | `false` / `0.1` / `false` / `false` (Helm) | platform-gincommon tracing options; insecure and ratio 1.0 are the defaults in dev/local |
| `LOG_LEVEL` / `LOG_SAMPLING` | `info` / `false` (Helm) | platform-gincommon logger; default `debug` in dev/local |

No RLS/GUC vars exist — no tenant context (LLD §9).

**SNS vars** (Gap-12 fix — conditional, see events section above):

| Variable | Default | Notes |
|---|---|---|
| `CATALOG_SNS_TOPIC_ARN` | — | When set, switches from `NoopEventNotifier` to `SNSEventNotifier` (AWS SDK v2). In Kubernetes the pod must have an IRSA role with `sns:Publish`. For local dev use Floci (see `.env-example`). |
| `AWS_REGION` | — | Required when `CATALOG_SNS_TOPIC_ARN` is set |
| `AWS_ENDPOINT_URL` | — | Override for local dev with Floci (`http://localhost:4568`); unset in staging/production |
| `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` | — | Dummy values (`test`) for local dev with Floci; IRSA-provided in Kubernetes |

**Audit Log delivery vars** (CAT-D14, LLD §7.6.1 — `AUDIT_LOG_BASE_URL` is required outside dev, the rest optional; plain `env` in Helm values;
read and validated by `platform-audit`'s `config.FromLookup`):

| Variable | Default | Notes |
|---|---|---|
| `AUDIT_LOG_BASE_URL` | `http://iam-audit-log.iam.svc.cluster.local:8080` (Helm) | Audit Log's internal API base URL. Unset = delivery off (dev/local/test only — outside dev an unset value fails startup) (one startup warning, `iam_catalog_admin_audit_delivery_enabled` = 0, backlog gauges still reported); entries accumulate durably in `pending_audit_entries` until it is set. Also opens the Helm NetworkPolicy egress (`networkPolicy.auditLogEgress`) |
| `AUDIT_SOURCE_SERVICE` | `iam-catalog-admin` | `source_service` on every entry; must equal `iam-catalog-admin` or startup fails. There is no tenant variable: entries carry Audit Log's platform tenant (`audit.PlatformTenantID`, `…00b1`), written at enqueue |
| `AUDIT_DELIVERY_INTERVAL` | `5s` | Runner tick, 1s–1m |
| `AUDIT_DELIVERY_BATCH_SIZE` | `50` | Rows claimed per tick |
| `AUDIT_LOG_TIMEOUT` | `5s` | Per-request AL-5 timeout, 1s–25s |
| `AUDIT_DELIVERY_CLAIM_LEASE` | max(1m, timeout + 35s) | How long a claimed row is held before another replica may re-claim it |
| `AUDIT_DELIVERY_BACKOFF_MAX` / `AUDIT_DELIVERY_MAX_ATTEMPTS` | `5m` / `50` | Retry backoff cap; retry budget before a row is parked `failed` (skew and not_admitted waits don't park) |

Any malformed `AUDIT_*` value fails startup: `validateRequiredEnv` runs `loadAuditConfig` before
connecting, so it is reported with the other env errors. The library's remaining `AUDIT_*` knobs
(e.g. `AUDIT_DISPOSED_RETENTION`) keep their library defaults.

**Secrets** (`deploy/helm/values.yaml`'s `envFromSecret`): `DATABASE_URL`,
`MIGRATION_DATABASE_URL`, `VALKEY_URL` — three connection-string secrets, managed via the
platform's External Secrets Operator convention (or the chart's own `Secret` template as a
fallback). `CATALOG_SNS_TOPIC_ARN` is also a secret value in staging/production (set via Helm
values alongside the IRSA annotation on the `ServiceAccount`).

Startup validation fails fast (panics) rather than starting in a partially-configured state — see
`validateRequiredEnv`/`validatePostgresConfig` in `cmd/catalog-admin-config/main.go`.

# Deployment and Scaling

- **Topology:** `iam` namespace, 2 replicas by default (`replicaCount: 2`,
  `autoscaling.minReplicas: 2`/`maxReplicas: 4`), behind a PodDisruptionBudget
  (`minAvailable: 1`). No public ingress by default (`ingress.enabled: false`) — every route is
  either `platform_operator`-gated operator tooling or mesh-internal `iam-system`-gated; CAT-6/7
  (public department reads) can be exposed via HTTPRoute if/when needed.
- **IRSA role required when `CATALOG_SNS_TOPIC_ARN` is set** — the service uses AWS SDK v2 for
  SNS publishing (Gap-12); in Kubernetes, IRSA provides the pod identity for `sns:Publish`. For
  local dev, Floci (`AWS_ENDPOINT_URL=http://localhost:4568`) is used instead.
- **Termination:** `terminationGracePeriodSeconds: 55` — 5 s `SHUTDOWN_DELAY` (keep serving while
  the endpoint removal propagates; the distroless image has no `sleep` for a `preStop` hook) + 30 s
  API drain + up to 15 s for the metrics server's shutdown (10 s) and the audit Runner's `Stop`
  (`AUDIT_LOG_TIMEOUT` + 5 s, 10–15 s), run in parallel after the API drain + 5 s flush. The metrics server
  `ReadHeaderTimeout` is 5 s so it drains in seconds. `GOMEMLIMIT: 230MiB` (~90% of the 256Mi
  limit; change both together). No outbox/SQS-consumer drain step — there is no outbox and no
  in-process SQS consumer; SNS publishing is fire-and-forget (capped at 3 s) and completes inside
  the HTTP request lifetime.
  The audit Runner's `Stop` (`auditStopTimeoutFor`, `AUDIT_LOG_TIMEOUT` + 5 s, clamped to 10–15 s) waits for its in-flight batch; a row it
  cuts off stays durable and is retried once its claim lease lapses (idempotency key makes the
  redelivery harmless). `cancelBackground` runs after it.
- **Scaling triggers** (LLD §16.3): CPU > 70% or memory > 75% (the shipped HPA targets); a
  sustained `cat:*` cache-hit-ratio drop should prompt investigating Valkey health *before* adding
  replicas (a cache-layer problem, not a compute one, given the small, highly-cacheable payload
  shape). No per-tenant state to shard or rebalance — this service has no concept of "tenant" at
  all, so its scaling story is the simplest in the IAM stack.
- **Probes:** `startupProbe`/`livenessProbe` hit `/healthz` (liveness only — `200` while the
  process is up, `503` only if `platform-audit`'s Runner reports its delivery loop stalled
  (`runner.Alive()`), never on an Audit Log outage); `readinessProbe` hits `/readyz` (checks both Postgres and Valkey — see
  [api-and-events.md](api-and-events.md#caching) for why Valkey health gates readiness even
  though the cache is "advisory" per-request).

# CI/CD

GitHub Actions (`.github/workflows/`). Trimmed from `iam-user-profile`'s pipeline but otherwise
aligned. Swagger staleness check (`check-swagger-stale.sh`) is wired into `validate-test.yml`.
`api/asyncapi.yaml` documents the `DepartmentCatalogChanged` event contract; `validate-test.yml`'s
`schema-gov extract --check` step fails CI when the embedded
`internal/adapter/outbound/events/schemas/*.json` has drifted from it.

1. **`ci.yml`** (push/PR) — parallel: `validate-test` + `validate-quality` + `validate-helm`
   (`validate-helm.yml` → `helm-check.sh`: lint + template every values file, then the CD-19
   access-matrix assertion; gates `push`, and `build` in `release.yml`) + `build-image`
   (Hadolint + `.dockerignore` check as its first steps, fail-fast before the expensive build) →
   `trivy` (CVE scan; fails on CRITICAL/HIGH/UNKNOWN fixed findings, minus `.trivyignore`'s
   reasoned, expiring entries — the SARIF upload stays unfiltered) + `smoke` (image smoke tests) → `pr-summary` (PR only) / `push` (push to
   `main`/`master` only, builds + pushes to GHCR, Cosign keyless-signs and self-verifies).
   `paths-ignore: ['**.md', 'docs/architecture/**']` skips the whole pipeline for docs-only
   commits.
2. **`validate-test.yml`** (reusable) — `make test-ci` (race + coverage across unit/postgres/
   integration/e2e,
   `TESTCONTAINERS_RYUK_DISABLED=true`; e2e Go timeout 7 min) → coverage gate **≥ 98%** (last
   measured 99.9%)
   (`.github/scripts/coverage-gate.sh`) → `go-arch-lint` architecture check
   (`.github/scripts/arch-lint.sh`, enforcing `.go-arch-lint.yml`'s hexagonal rules) →
   `make audit-typecheck` (platform-audit's `audittypecheck`, entry types vs Audit Log's taxonomy;
   warnings only, `config.plan.trial_profile.updated` passed as pending). A parallel
   **`e2e-binary`** job (iam-authz-enrichment's pattern) brings up the docker-compose stack, builds the
   binary and runs `make test-e2e-binary` against it — the only CI step that runs `main()`. Both jobs
   gate `ci.yml`'s and `release.yml`'s downstream jobs.
3. **`validate-quality.yml`** (reusable) — `gofmt` check, `go mod tidy` drift check, `go vet`,
   `make lint` (currently just an alias for `vet` — no golangci-lint config yet), `govulncheck`,
   metric naming (`validate_metrics.py`, incl. "gincommon constructors only"), `metricslint`
   (production scrape, rule/dashboard references, inventory drift), alert runbook links,
   Dockerfile base-image digest-pin check (rejects a floating `FROM golang:...` tag without
   `@sha256:...`).
4. **`release.yml`** (tag push `v*`) — validate → build (cross-compiles all target platforms,
   **blocks on a missing `CHANGELOG.md` entry** for the tag) → `docker` (build + push + Trivy
   CRITICAL/HIGH scan that **fails the release** on a hit + CycloneDX SBOM + SLSA provenance +
   Cosign sign/verify) → **`deploy-gate`** (Helm upgrade to the `iam` namespace, verifies the
   deployed image digest matches what was signed, waits for rollout, then a 2-minute Prometheus
   5xx-rate check — auto-`helm rollback` on failure) → `publish` (GitHub Release; only runs if
   `deploy-gate` succeeded — a skipped gate means the release was never actually deployed).
5. **`changelog-check.yml`** (PR-only, paths `internal/**`/`deploy/**`/`cmd/**`) — fails the PR
   outright if it doesn't also modify `CHANGELOG.md`, catching a missing entry earlier than
   `release.yml`'s own tag-time check above.
6. **Schema governance** — `schema-registry.yml` (validate + diff on PR; register in the
   single-producer `iam-catalog-events` Glue registry on push to `main`/release, via OIDC),
   `schema-prune.yml` (orphaned-schema prune, dry-run by default), `schema-health-quarterly.yml`
   (read-only review summary) and `freeze-watchdog.yml` (daily `SCHEMA_FREEZE` age check).

**Architecture lint** (`go-arch-lint`, `.go-arch-lint.yml`) is a **blocking** CI gate — a
cross-layer import fails the build. Ten components: `domain`, `port`, `service`, `requestctx`,
`observability`, `pgstate` (new — SQLSTATE class 57/58 helper shared by `adapters_inbound` and
`adapters_outbound`), `adapters_inbound`, `adapters_outbound`, `docs_swagger`, `api_embed`, `cmd`.
See [CLAUDE.md](CLAUDE.md#dependency-rules-enforced-in-ci-via-go-arch-lint) for the actual rules.
