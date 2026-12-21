# Runbooks: iam-catalog-admin alerts

Runbooks for every alert in [`deploy/monitoring/app-alerts.yml`](../../deploy/monitoring/app-alerts.yml) (mirrored by the Helm [`PrometheusRule`](../../deploy/helm/templates/prometheusrule.yaml)), [`deploy/monitoring/slo-rules.yml`](../../deploy/monitoring/slo-rules.yml) and [`deploy/monitoring/schema-registry-alerts.yml`](../../deploy/monitoring/schema-registry-alerts.yml). The heading is the alert name, and the alert's `runbook` annotation points to the same entry (`docs/observability/runbooks.md#<heading anchor>`, checked in CI by `.github/scripts/check-alert-runbooks.py`). A new alert needs a heading here first. Every service alert carries `domain="iam"`, `service="iam-catalog-admin"` and `environment`. Platform-level alerts on the libraries' own metrics are documented in platform-gincommon's `docs/observability/runbooks.md`. The longer operational procedures live in the LLD, §20 (Operational Considerations).

Common starting points:

- Rollouts: `count by (version) (platform_build_info{service="iam-catalog-admin",environment="$environment"})`
- Logs (Loki): `{service="iam-catalog-admin"} | json`, then follow `trace_id` into Tempo.
- Readiness: `GET /readyz` checks Postgres **and** Valkey independently (CAT-D11), so a Valkey-only outage also takes pods out of rotation.
- Consumers: Core Org & Membership (`om:departments`, `om:plans`, `om:roles`), Group Mapping (`gm:departments`, `gm:roles`), and Realm Provisioner (`rp:roles`) cache CAT-I1/CAT-I2/CAT-I3 and fall back to stale-if-error reads while this service is down. Their dashboards, not this service's, show whether they are degraded (LLD §20.2).

## Availability

### IAMCatalogAdminDown

**Meaning.** No pod has been scraped as healthy for 2 minutes. Public department reads and operator writes fail; Core and Group Mapping serve from their caches (stale-if-error, up to 24 h) and cannot see catalog changes.

**Triage.**
1. `kubectl get pods -l app.kubernetes.io/name=iam-catalog-admin` and `kubectl describe pod` for crash loops and probe failures.
2. Startup panics are deliberate for bad configuration, and the message names the variable: `VALKEY_URL` missing (or not `rediss://` in prod/staging); `MIGRATION_DATABASE_URL` missing with `PG_BOUNCER_MODE=true`; no Postgres DSN, or an insecure SSL mode in prod/staging; `GLUE_REGISTRY_NAME` missing with `CATALOG_SNS_TOPIC_ARN` outside dev; a malformed `AUDIT_*` value or an `AUDIT_SOURCE_SERVICE` other than `iam-catalog-admin` (platform-audit `config.FromLookup`); an app role without `INSERT` on `pending_audit_entries` (`CheckEnqueueAccess`); `AdoptAsBuilt` refusing the table (e.g. the migrator role is not its owner); an `APP_ENV` outside `local|dev|test|staging|prod`; a `DepartmentCatalogChanged` schema definition not registered in Glue.
3. Migrations run at startup with a 60 s timeout: look for `domain migrations:` (a stuck `pg_advisory_lock` from a crashed pod, or a dirty migration).
4. Pods running but not ready: `/readyz` fails on Postgres **or** Valkey. Check both (LLD §20.1).

**Mitigate.** Roll back the last deploy, fix the named configuration, or restore the failing dependency.

### IAMCatalogAdminReplicasMissing

**Meaning.** Fewer than 2 replicas are healthy (HPA `minReplicas: 2`). One more disruption takes the service down.

**Triage.** As for `IAMCatalogAdminDown`, per pod. Check node pressure and pending pods.

## HTTP errors and latency

### IAMCatalogAdminHighErrorRate / IAMCatalogAdminCriticalErrorRate

**Meaning.** More than 5% (warning) or 20% (critical) of requests returned 5xx over 5 minutes.

**Triage.**
1. Which routes and codes: `sum by (route, error_class) (rate(platform_http_requests_total{service="iam-catalog-admin",status_class="5xx"}[5m]))`, or the exact status with `sum by (route, status) (rate(iam_catalog_admin_requests_total{status=~"5.."}[5m]))`.
2. The error body's `code` tells the cause:
   - `db_unavailable`: Postgres or PgBouncer (SQLSTATE class 08/53/57/58). Check `platform_db_pool_connections`, `platform_db_pool_empty_acquires_total`, `platform_db_pool_acquires_total{outcome="error"}`, and the RDS and PgBouncer health.
   - `dependency_unavailable`: a transport error reaching Postgres that never got a SQLSTATE (DNS, network policy, TLS).
   - body `{"error":"request timeout"}`: the 30 s request deadline expired; counted on `platform_http_request_timeouts_total`. Check `platform_db_slow_queries_total` and the slow-query logs.
   - `internal_error`: an unhandled error, logged as `unhandled 500 error` with `error_type`, `trace_id` and `request_id`.
3. A Valkey outage is not a 5xx cause: the cache is advisory (CAT-FAIL-1) and reads fall through to Postgres. It shows up as a falling hit ratio and higher latency instead.

**Mitigate.** Roll back a bad version, or restore the failing dependency.

### IAMCatalogAdminInternalErrorRate

**Meaning.** More than 10% of CAT-I1 (`GET /api/v1/internal/departments`), CAT-I2 (`GET /api/v1/internal/plans`), or CAT-I3 (`GET /api/v1/internal/roles`, `GET /api/v1/internal/roles/:role_id`) calls returned 5xx over 5 minutes (LLD §11.5, SEV-2). Every consumer's cache-population path (Core, Group Mapping, Realm Provisioner, and Audit Log reading `audit_query_window_days`) is degraded at once.

**Triage.** As for `IAMCatalogAdminHighErrorRate`, restricted to `route=~"/api/v1/internal/.*"`. CAT-I1/CAT-I2 require `iam-system`; CAT-I3 also requires `iam-system` only (commercial-system is not admitted on roles). A 401/403 storm from a misconfigured caller does not fire this alert (it counts 5xx only). Then check the consumers' own stale-if-error fallback counters.

**Mitigate.** Restore the dependency or roll back. Consumers keep serving cached catalogs, so the impact is staleness, not outage, for up to their stale-if-error ceiling.

### IAMCatalogAdminHighLatency / IAMCatalogAdminCriticalLatency

**Meaning.** p99 across all routes is above 250 ms (warning) or 1 s (critical). The LLD §11.1 targets are 40 ms for reads and 100 ms for operator writes, so this is far outside them.

**Triage.** `histogram_quantile(0.99, sum by (le, route) (rate(platform_http_request_duration_seconds_bucket{service="iam-catalog-admin"}[5m])))` to find the route. Then check:
- the cache hit ratio: `sum by (key) (rate(iam_catalog_admin_cache_hits_total[5m])) / (sum by (key) (rate(iam_catalog_admin_cache_hits_total[5m])) + sum by (key) (rate(iam_catalog_admin_cache_misses_total[5m])))`. Valkey timeouts are 50 ms read/write and 100 ms dial, so a slow Valkey degrades to misses;
- slow queries (`platform_db_slow_queries_total`, `PG_SLOW_QUERY_THRESHOLD` warnings) and pool waits (`platform_db_pool_acquire_duration_seconds`);
- SNS publish latency on CAT-1/CAT-2 (dept) and CAT-R1/CAT-R3 (roles): `histogram_quantile(0.99, sum by (le, operation) (rate(platform_dependency_request_seconds_bucket{service="iam-catalog-admin",dependency="sns"}[5m])))`. The publish runs inside the request, bounded at 3 s; a failure is logged as `DepartmentCatalogChanged publish failed`, `PlanCatalogChanged publish failed`, or `RoleCatalogChanged publish failed`, and the write still succeeds.

## Writes

### IAMCatalogAdminOptimisticLockConflicts

**Meaning.** CAT-2, CAT-5, or CAT-5a writes to `$table` (`departments`, `plans`, or `plan_trial_profiles`) have returned `409 optimistic_lock_conflict` continuously for 15 minutes. Operator writes are rare by design, so a sustained rate means a caller retry storm or a tooling bug, not contention (LLD §20.4).

Role writes (CAT-R1/CAT-R3) use last-write-wins and have no `record_version` column; they never produce a 409 optimistic_lock_conflict and are excluded from this metric and alert.

**Triage.** `sum by (route, status) (rate(iam_catalog_admin_requests_total{route=~"/api/v1/operator/.*",status="409"}[5m]))`, then find the caller in the access logs (`user_id`, `path`, `trace_id`). A tool that retries with the same stale `record_version` never succeeds; it must re-read before retrying.

**Mitigate.** Stop or fix the calling tool.

## Audit delivery

Delivery runs on platform-audit's outbox Runner (`cmd/catalog-admin-config/audit_delivery.go`). It is alarmed only by the library's governed `PlatformAudit*` alerts on `platform_audit_*` (`deploy/monitoring/platform-audit-rules.yml`, Helm `prometheusrule-platform-audit.yaml`), whose runbooks are [platform-audit's](https://github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/blob/v0.1.2/docs/observability/runbook.md). This service's legacy `IAMCatalogAdminAudit*` alerts and `iam_catalog_admin_audit_delivery_*` / `iam_catalog_admin_pending_audit_entries` metrics were retired with release N+1 (no environment ran release N in production). The service-specific steps follow.

### PlatformAuditEntriesParked (this service)

**Meaning.** `pending_audit_entries` holds rows parked `failed`: Audit Log's AL-5 permanently rejected them (a non-429 4xx other than 401/403), the stored entry was invalid, or the retry budget (`AUDIT_DELIVERY_MAX_ATTEMPTS`, about 4 h of an outage) was spent. Those CAT-1/CAT-2/CAT-5/CAT-5a/CAT-R1/CAT-R3 changes are missing from the audit trail. A 422 `UNKNOWN_ENTRY_TYPE` (skew) and 401/403 (not admitted) are **not** parked, they wait and retry. Role audit entry types (`config.role.created`, `config.role.updated`, `config.role.retired`) appear as `UNKNOWN_ENTRY_TYPE` on Audit Log versions older than the taxonomy that includes them — they will stay in `waiting` status until Audit Log is updated.

**Triage and mitigate.** LLD §20.6, *Replaying `failed` entries*:
1. `SELECT id, attempts, last_outcome, last_error, failed_at FROM pending_audit_entries WHERE status = 'failed';` — `last_outcome` is `rejected`, `invalid` or `retry` (budget spent).
2. Fix the cause on whichever side it lies (an entry Audit Log refuses, an outage that outlasted the budget). Rows parked by the pre-library drainer were converted by `AdoptAsBuilt`: `decode entry:` rows became `invalid`, all others `rejected`.
3. Requeue with the binary's operator tool, run from a pod (it uses the pod's `DATABASE_URL` and `PG_BOUNCER_MODE`); every change writes its own `config.audit_delivery.*` audit entry, attributed to `-operator`:

   ```
   catalog-admin-config audit-admin list
   catalog-admin-config audit-admin list-waiting
   catalog-admin-config audit-admin requeue -id <row-id> -operator <your-user-uuid> -reason "<why, no personal data>"
   catalog-admin-config audit-admin discard|resolve -id <row-id> -operator … -reason …   # rows that must not be resent
   catalog-admin-config audit-admin discard|resolve -waiting …                         # rows waiting on skew or not_admitted
   ```

   Each row keeps its `idempotency_key`, so a replay Audit Log already holds is answered `200` and not duplicated.
   - `-waiting` is refused with `ErrAdoptionPending` only while the compatibility trigger exists (after a `ReinstallCompat` rollback); parked (`failed`) rows can always be handled.
   - A hand-written `UPDATE … SET status = 'pending'` must also clear `failed_at` (CHECK `pending_audit_entries_failed_at`) and is not audited; use it only if the tool is unavailable.

**Owner.** The IAM platform team owns parked rows; Alertmanager routes `alertname=~"PlatformAudit.*", service="iam-catalog-admin"` to it (the library's governed alerts carry no `team` label).

Never `DELETE` a `failed` row unless the change is recorded in Audit Log some other way.

### PlatformAuditDeliveryStalled / delivery disabled (this service)

**Meaning.** Audit entries have been pending too long. Nothing is lost: entries stay durable until delivered.

**Triage.** LLD §20.6, *Delivery disabled or stalled*:
1. `platform_audit_delivery_enabled{service="iam-catalog-admin"}`. At `0`, `AUDIT_LOG_BASE_URL` is unset (startup log `audit-entry delivery disabled`). Set it in the Helm values (which also opens the NetworkPolicy egress) and roll the pods.
2. At `1`: `sum by (reason) (rate(platform_audit_deliveries_total{service="iam-catalog-admin"}[5m]))`. `retry` → Audit Log is unreachable or answering 429/5xx, or egress is blocked; `not_admitted` → Audit Log answers 401/403: this service's principal (`serviceAccount.name: iam-catalog-admin`) is not in Audit Log's `internalCallerPrincipals`; `skew` → Audit Log does not know the entry type yet (`config.plan.trial_profile.updated` on an Audit Log older than v0.2.0). The AL-5 client span shows the status and latency of each attempt.

**Mitigate.** Restore Audit Log, the egress or the admission. Once it answers, the backlog clears without intervention.

## Event publishing

### IAMCatalogAdminEventPublishErrors

**Meaning.** `DepartmentCatalogChanged` (CAT-1/CAT-2), `PlanCatalogChanged` (CAT-5/CAT-5a), or `RoleCatalogChanged` (CAT-R1/CAT-R3) publishes to `iam-catalog-events` have been failing for 10 minutes (`platform_messages_published_total{outcome="error"}`, counted by platform-events; `event_type` says which). The write itself committed; only the notification is lost. There is no durable retry: consumers (`iam-org-membership`, `iam-group-mapping`, `iam-realm-provisioner`) pick the change up when their cache entry expires.

**Triage.** The service logs a WARN per failed publish:
- `DepartmentCatalogChanged publish failed — consumers refresh on cache TTL instead`
- `PlanCatalogChanged publish failed`
- `RoleCatalogChanged publish failed`

platform-events logs the SNS error too. Check, in order: SNS topic health and `CATALOG_SNS_TOPIC_ARN`; IRSA permissions (`sns:Publish`); the Glue schema registry (a codec failure is counted as an `error` outcome too, see `platform_dependency_request_seconds{dependency="codec"}`); egress on 443 (the NetworkPolicy opens it only when the topic ARN is set). Each publish is capped at 3 s, so a hung SNS call slows CAT-1/CAT-2/CAT-5/CAT-R1/CAT-R3 by at most that much.

## SLO burn rates

The SLIs come from `iam_catalog_admin_request_duration_seconds`, whose buckets sit exactly on the SLO thresholds. A fast burn (14.4× the 1% budget over 5 m and 1 h) needs attention now; a slow burn (6× over 1 h for 15 m) is a ticket.

### IAMCatalogAdminSLO1PublicReadLatencyFastBurn / IAMCatalogAdminSLO1PublicReadLatencySlowBurn

**Meaning.** More than the budgeted 1% of `/api/v1/departments*` requests (CAT-6/CAT-7) are slower than 40 ms.

**Triage.** Check the `cat:departments` hit ratio first: a cold or unreachable Valkey sends every read to Postgres. Then pool waits and slow queries, as for `IAMCatalogAdminHighLatency`.

### IAMCatalogAdminSLO2InternalLatencyFastBurn / IAMCatalogAdminSLO2InternalLatencySlowBurn

**Meaning.** More than 1% of `/api/v1/internal/*` requests (CAT-I1/CAT-I2/CAT-I3) are slower than 30 ms. Every consumer's catalog cache population is slower at once.

**Triage.** Hit ratio for `cat:departments` and `cat:plans` (roles are not cached at this service — the hit/miss counters do not apply to CAT-I3), then Postgres pool waits and slow queries. A consumer fleet restarting with cold caches raises the request rate here sharply; compare `sum(rate(iam_catalog_admin_requests_total{route=~"/api/v1/internal/.*"}[5m]))` with its baseline. For CAT-I3 (`/api/v1/internal/roles`), every request goes straight to Postgres with no cache layer — a cold consumer fleet hits the database directly.

### IAMCatalogAdminSLO4TenantRoleLatencyFastBurn / IAMCatalogAdminSLO4TenantRoleLatencySlowBurn

**Meaning.** More than 1% of `/api/v1/tenants/*` requests (CAT-R1/CAT-R2/CAT-R3) are slower than 100 ms. Role reads (CAT-R2) hit Postgres directly (roles are not cached at this service); role writes (CAT-R1/CAT-R3) lock the pre-image `FOR UPDATE`, write the row, enqueue an audit entry, and publish to SNS — all inside the request, bounded at 3 s for the SNS publish.

**Triage.**
1. Which route is slow: `histogram_quantile(0.99, sum by (le, route) (rate(iam_catalog_admin_request_duration_seconds_bucket{route=~"/api/v1/tenants/.*"}[5m])))`.
2. For reads (CAT-R2 `GET /api/v1/tenants/:id/roles`): check Postgres pool waits (`platform_db_pool_acquire_duration_seconds`) and slow queries (`platform_db_slow_queries_total`). No cache layer to check.
3. For writes (CAT-R1/CAT-R3): check lock waits (the `FOR UPDATE` pre-image read), audit enqueue latency (`platform_dependency_request_seconds{dependency="auditlog"}`), and SNS publish latency (`platform_dependency_request_seconds{dependency="sns"}`).

**Mitigate.** Restore Postgres, fix the pool configuration, or restore SNS.

### IAMCatalogAdminSLO3OperatorLatencyFastBurn / IAMCatalogAdminSLO3OperatorLatencySlowBurn

**Meaning.** More than 1% of `/api/v1/operator/*` requests (CAT-1/2/4/5/5a) are slower than 100 ms. Role writes (CAT-R1/CAT-R3) go through `/api/v1/tenants/:id/roles` (not `/api/v1/operator/*`) and are covered by the general high-latency alert, not this SLO.

**Triage.** Operator writes (departments/plans) lock the pre-image `FOR UPDATE`, insert the audit row in the same transaction, and (CAT-1/CAT-2/CAT-5) publish to SNS inside the request. Check, in order: a retry storm (`IAMCatalogAdminOptimisticLockConflicts` — departments/plans only, not roles), lock waits and slow queries, then SNS publish latency (`platform_dependency_request_seconds{dependency="sns"}`) and the Glue codec (`dependency="codec"`). Role writes (CAT-R1/CAT-R3) also lock `FOR UPDATE` and publish to SNS (bounded at 3 s); check the same signals if role-route latency is elevated.

## Schema registry (CI pipeline)

These come from `schema-gov metrics`, pushed by the schema-registry workflow (Pushgateway), not from the running service. This service registers three schemas in `iam-catalog-events`: `DepartmentCatalogChanged`, `PlanCatalogChanged`, and `RoleCatalogChanged`.

### SchemaBreakingChangeBlocked

**Meaning.** The CI diff check blocked an incompatible change to a registered schema.

**Mitigate.** Make the change backward-compatible, or introduce a versioned event type (e.g. `DepartmentCatalogChanged.v2`) per LLD §7.4 and `VERSIONING.md`. Consumers (Core, Group Mapping) must be ready for it first.

### SchemaOrphanCountHigh

**Meaning.** More than 5 schemas are registered in Glue with no file under `internal/adapter/outbound/events/schemas/`, usually from renamed or retired schemas.

**Mitigate.** `schema-gov prune --registry <registry> --env <env>` for a dry-run list, then the schema-prune workflow with `dry_run=false` (it archives to `docs/schema-archive/` before deleting).

### SchemaRegistrationSpike

**Meaning.** One registration run processed more than 10 schemas; this service produces three (`DepartmentCatalogChanged`, `PlanCatalogChanged`, `RoleCatalogChanged`). Points at a bulk import, a schema directory reset or a wrong `GLUE_REGISTRY_NAME`.

**Mitigate.** Verify the run's target registry and inputs before the next deploy; `make schema-verify` checks this checkout's definition is registered and `AVAILABLE`.

### SchemaVersionChurn

**Meaning.** A schema gained more than 3 versions in 7 days. Every incompatible version is migration work for each consumer.

**Mitigate.** Batch schema changes and stabilise the contract, or move to a versioned event type.
