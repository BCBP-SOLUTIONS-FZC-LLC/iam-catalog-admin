# Renamed and removed metric names

iam-catalog-admin moved to the Enterprise Platform Observability Standard in three steps. The service has never been deployed to any environment, so no dashboard, alert or stored series depended on the old names. Every old name was **renamed or removed outright, with no compatibility period**, and the alerts, recording rules, SLOs, release health gate and dashboards in this repo were rewritten in the same change. `metricslint refs` (in CI) rejects any removed library name that comes back in a rule, dashboard or Helm template, and `scripts/validate_metrics.py` rejects the removed `catalog_admin_*` prefix.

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

## 3. Label value corrections (LLD v1.46, 2026-10-04)

| Before | After | Why |
|---|---|---|
| `iam_catalog_admin_audit_delivery_total{outcome="delivered"\|"rejected"\|"retry"}` | `{outcome="success"\|"failure"\|"error"}` | `outcome` is a registry label with the fixed set `success, failure, error`; `metricslint check` rejected the old values. The meaning is unchanged: delivered, permanently rejected (row parked `failed`), transient (retried) |

No alert or dashboard queried the old values.

## Querying after the migration

```promql
# AL-5 delivery attempts by outcome (was outcome="delivered|rejected|retry")
sum by (environment, outcome) (rate(iam_catalog_admin_audit_delivery_total{service="iam-catalog-admin"}[5m]))

# Transient delivery failures (was outcome="retry")
sum(rate(iam_catalog_admin_audit_delivery_total{service="iam-catalog-admin",outcome="error"}[5m]))

# 5xx ratio across every route (was http_requests_total)
sum by (environment) (rate(platform_http_requests_total{service="iam-catalog-admin",status_class="5xx"}[5m]))
  / sum by (environment) (rate(platform_http_requests_total{service="iam-catalog-admin"}[5m]))
```
