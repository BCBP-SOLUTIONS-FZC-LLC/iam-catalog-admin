# Renamed and removed metric names

iam-catalog-admin moved to the Enterprise Platform Observability Standard in the steps below. The service has never been deployed to any environment, so no dashboard, alert or stored series depended on the old names. Every old name was **renamed or removed outright, with no compatibility period**, and the alerts, recording rules, SLOs, release health gate and dashboards in this repo were rewritten in the same change. `metricslint refs` (in CI) rejects any removed library name that comes back in a rule, dashboard or Helm template, and `scripts/validate_metrics.py` rejects the removed `catalog_admin_*` prefix.

## 1. Three-tier naming (Tier 3 prefix)

Service metrics moved from the flat `catalog_admin_*` prefix to the Tier 3 `iam_catalog_admin_*` prefix (`<domain>_<service>_<metric>`). The two sets were emitted side by side for a while, and the `catalog_admin_*` twins were then removed (2026-10-02, with step 2). No shipped rule or dashboard used them.

| Removed name | Replacement | Notes |
|---|---|---|
| `catalog_admin_cache_hits_total` | `iam_catalog_admin_cache_hits_total` | |
| `catalog_admin_cache_misses_total` | `iam_catalog_admin_cache_misses_total` | |
| `catalog_admin_writes_total` | `iam_catalog_admin_writes_total` | |
| `catalog_admin_optimistic_lock_conflicts_total` | `iam_catalog_admin_optimistic_lock_conflicts_total` | |
| `catalog_admin_requests_total` | `iam_catalog_admin_requests_total` | |
| `catalog_admin_request_duration_seconds` | `iam_catalog_admin_request_duration_seconds` | A Histogram since CAT-D13 (was a Summary), so the SLO burn-rate rules can read `_bucket` |

The SLO recording rules keep their `catalog_admin:` rule-name prefix; that is a recording-rule namespace, not a metric name.

## 2. Platform library migration (2026-10-02)

The platform libraries dropped their pre-standard names (platform-gincommon v1.4.0, platform-events/v2, platform-pgcommon/v2). Every query in this repo was rewritten to the `platform_*` successor:

| Removed name | Replacement | Label changes |
|---|---|---|
| `http_requests_total` | `platform_http_requests_total` | + `domain`, `environment`; − `version` |
| `http_request_duration_seconds` | `platform_http_request_duration_seconds` | same; identical buckets |

The identity became mandatory at the same time: `domain="iam"` via `gincommon.Config.Domain` / `OBSERVABILITY_DOMAIN`; `APP_ENV` restricted to `local, dev, test, staging, prod` (`production` is rejected; the prod/staging-only checks that keyed on `"production"` now key on `"prod"`); and `APP_NAME`, the `service` label, changed from `catalog-admin-config` to `iam-catalog-admin`, because gincommon derives the Tier 3 prefix from it. platform-pgcommon's `pgcommon_*` and platform-events' `events_*` names were removed the same way; their replacements are in each library's `docs/observability/`.

Alert rules that query a `proposed` registry metric (`platform_http_*`) carry `metric_status: proposed`.

## 3. Label value corrections (LLD v1.54, 2026-10-04)

| Before | After | Why |
|---|---|---|
| `iam_catalog_admin_audit_delivery_total{outcome="delivered"\|"rejected"\|"retry"}` | `{outcome="success"\|"failure"\|"error"}` | `outcome` is a registry label with the fixed set `success, failure, error`; `metricslint check` rejected the old values. The meaning is unchanged: delivered, permanently rejected (row parked `failed`), transient (retried) |

No alert or dashboard queried the old values.

## 4. Service-side duplicates of library metrics removed (LLD v1.55, 2026-10-22)

Two collectors `main` had added at LLD v1.45 duplicated metrics platform-events owns, and are folded into the library's:

| Was | Now |
|---|---|
| `iam_catalog_admin_event_publish_total{event_type, outcome}` | `platform_messages_published_total{topic, event_type, outcome}` (platform-events' SNS publisher, same `success`/`error` values) |
| `platform_dependency_request_seconds{dependency="auditlog", result}` (`result` = `success`/`transient_error`/`rejected`/`error`), registered by the service with its own label set | the registry's `platform_dependency_request_seconds{dependency, operation, outcome}`, shared with platform-events: `dependency="auditlog"`, `operation="write_entry"`, `outcome` = `success` / `failure` (was `rejected`) / `error` (was `transient_error` or `error`) |

The second also fixes a real fault: the service registered the name first with a label set that disagreed with the registry, so platform-events' own SNS and codec series on it were disabled (a registration warning). `IAMCatalogAdminEventPublishErrors` and the dashboard panels were moved to the library metrics.

## 5. Legacy audit-delivery metrics retired (platform-audit release N+1, 2026-11-18)

The service's own audit-delivery metrics were fed from platform-audit's Runner (`Observer`) for the library's compatibility period. No environment ran this service in production, so they were removed with release N+1, together with their alerts:

| Was | Now |
|---|---|
| `iam_catalog_admin_audit_delivery_total{outcome}` | `platform_audit_deliveries_total{outcome, reason}` (`reason` distinguishes `retry`, `skew`, `not_admitted`, `rejected`, `invalid`) |
| `iam_catalog_admin_pending_audit_entries{status}` | `platform_audit_pending_entries`, `platform_audit_waiting_entries`, `platform_audit_failed_entries` |
| `iam_catalog_admin_audit_delivery_enabled` | `platform_audit_delivery_enabled` |
| alerts `IAMCatalogAdminAuditEntriesRejected` / `IAMCatalogAdminAuditDeliveryStalled` | platform-audit's `PlatformAuditEntriesParked` / `PlatformAuditDeliveryStalled` |

## Querying after the migration

```promql
# AL-5 delivery attempts by outcome (was iam_catalog_admin_audit_delivery_total)
sum by (environment, outcome, reason) (rate(platform_audit_deliveries_total{service="iam-catalog-admin"}[5m]))

# Deliveries that wait and retry (was iam_catalog_admin_audit_delivery_total{outcome="error"})
sum(rate(platform_audit_deliveries_total{service="iam-catalog-admin",outcome="error"}[5m]))

# 5xx ratio across every route (was http_requests_total)
sum by (environment) (rate(platform_http_requests_total{service="iam-catalog-admin",status_class="5xx"}[5m]))
  / sum by (environment) (rate(platform_http_requests_total{service="iam-catalog-admin"}[5m]))

# SNS publish failures by event type (was iam_catalog_admin_event_publish_total)
sum by (environment, event_type) (rate(platform_messages_published_total{service="iam-catalog-admin",outcome="error"}[5m]))

# AL-5 p99 latency (was dependency="auditlog" with a result label)
histogram_quantile(0.99, sum by (le) (rate(platform_dependency_request_seconds_bucket{service="iam-catalog-admin",dependency="auditlog",operation="write_entry"}[5m])))
```
