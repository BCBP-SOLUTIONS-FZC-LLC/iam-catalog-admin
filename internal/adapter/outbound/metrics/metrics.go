// Package metrics registers this service's own business metrics, following the
// Enterprise Platform Observability Standard (Tier 3 service-specific metrics):
// primary names use the iam_catalog_admin_* prefix (<domain>_<service>_<metric>),
// distinct from the generic HTTP request metrics platform-gincommon's
// ObservabilityMiddlewares already registers automatically (http_requests_total/
// http_request_duration_seconds — shared, service-agnostic names/labels across
// the whole IAM fleet). RequestsTotal/RequestDuration are this service's own
// LLD §11.2 metrics — exact status code and a real bucketed histogram, not
// status_class/generic le buckets.
//
// Required labels (domain, service, environment) are injected as ConstLabels via
// Register so instrumentation code cannot omit or misspell them. The domain label
// ("iam") enables cross-domain PromQL filtering even for Tier 3 metrics whose
// domain is also encoded in the metric name prefix.
//
// Backward compatibility: the deprecated catalog_admin_* series are emitted in
// parallel during the sunset period. Remove the Deprecated* vars and their
// registration once all dashboards, alerts, and SLO rules have migrated to the
// iam_catalog_admin_* names (deploy/monitoring/ files in this repo are already
// migrated — only external consumers need a sunset window).
package metrics

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	// ── Tier 1: platform_* — platform-shared metrics ───────────────────────
	//
	// DependencyRequestSeconds tracks outbound HTTP call duration for every
	// external dependency this service calls (currently: Audit Log AL-5).
	// Tier 1 — platform_dependency_request_seconds is ratified across the
	// IAM fleet (same metric emitted by iam-org-membership's catalogadmin
	// client and others). Required labels (domain, service, environment) are
	// ConstLabels; variable labels are dependency and result.
	//
	// result values:
	//   success         — 200/201 from dependency
	//   transient_error — 429/5xx or transport timeout (retryable)
	//   rejected        — permanent 4xx (non-retryable)
	//   error           — client-side build/transport failure
	DependencyRequestSeconds *prometheus.HistogramVec

	// ── Tier 3: iam_catalog_admin_* — service-specific metrics ────────────
	//
	// CacheHits counts cat:departments/cat:plans cache hits, labelled by key.
	// LLD §11.2: "cat:departments/cat:plans cache hit ratio" is derived from
	// this and CacheMisses via PromQL
	// (rate(iam_catalog_admin_cache_hits_total)/(rate(hits)+rate(misses))).
	CacheHits *prometheus.CounterVec
	// CacheMisses counts cat:departments/cat:plans cache misses (including
	// Valkey being down — CAT-FAIL-1 treats both as a fall-through to
	// Postgres, not an error).
	CacheMisses *prometheus.CounterVec
	// WritesTotal counts departments/plans inserts and updates, labelled by
	// table and op (LLD §11.2's iam_catalog_admin_writes_total{table,op}).
	WritesTotal *prometheus.CounterVec
	// OptimisticLockConflicts counts CAT-2/CAT-5's 409 optimistic_lock_conflict
	// rate, labelled by table. A sustained nonzero rate feeds the §11.5 alert
	// ("sustained > 0 for > 15 minutes") — writes are rare enough that any
	// sustained rate is itself diagnostic of a caller retry-storm or tooling bug.
	OptimisticLockConflicts *prometheus.CounterVec
	// RequestsTotal is LLD §11.2's iam_catalog_admin_requests_total{route,status}
	// — every CAT-1 through CAT-I2 call's terminal outcome, labelled by the
	// matched route template and the exact HTTP status code.
	RequestsTotal *prometheus.CounterVec
	// RequestDuration is LLD §11.2's
	// iam_catalog_admin_request_duration_seconds{route} — feeds the §11.1 SLOs
	// directly. A Histogram (not a Summary, CAT-D13): Summary quantiles can't be
	// aggregated across pods and expose no per-request good/bad ratio; the _bucket
	// series a Histogram provides is what slo-rules.yml's burn-rate alerts need.
	// Bucket boundaries land exactly on §11.1's SLO thresholds (15ms/30ms/40ms/
	// 100ms) so burn-rate `le` selectors are exact, not interpolated.
	RequestDuration *prometheus.HistogramVec
	// EventPublishTotal counts SNS publish attempts for DepartmentCatalogChanged
	// and PlanCatalogChanged, labelled by event_type and outcome (success|error).
	// Enables dashboards and alerts on cache-invalidation event delivery health
	// without relying on SNS-side CloudWatch metrics.
	EventPublishTotal *prometheus.CounterVec
	// AuditDeliveryTotal counts AL-5 delivery attempts by outcome
	// (delivered|rejected|retry), LLD §7.6.1/§11.2. No deprecated twin: it
	// is new, so there is no legacy series to sunset.
	AuditDeliveryTotal *prometheus.CounterVec
	// AuditEntries is the pending_audit_entries row count by status
	// (pending|failed), refreshed by the drainer every tick. A growing
	// pending count means Audit Log is unreachable; any failed row means
	// AL-5 permanently rejected an entry (AUDIT-CALLER-1's producer-side
	// alarm, deploy/monitoring/app-alerts.yml).
	AuditEntries *prometheus.GaugeVec
	// AuditDeliveryEnabled is 1 when AUDIT_LOG_BASE_URL is set and the
	// drainer is running, 0 when delivery is off (entries accumulate).
	// AuditEntries is reported either way, so a forgotten URL in production
	// still shows up as a growing pending count.
	AuditDeliveryEnabled prometheus.Gauge

	// ── Deprecated legacy metrics — backward-compat sunset period ──────────
	//
	// These catalog_admin_* series are emitted in parallel with the
	// iam_catalog_admin_* primaries above per the Enterprise Platform
	// Observability Standard's backward-compatibility requirement. They carry
	// identical values. Remove after the approved sunset date.
	DeprecatedCacheHits               *prometheus.CounterVec
	DeprecatedCacheMisses             *prometheus.CounterVec
	DeprecatedWritesTotal             *prometheus.CounterVec
	DeprecatedOptimisticLockConflicts *prometheus.CounterVec
	DeprecatedRequestsTotal           *prometheus.CounterVec
	DeprecatedRequestDuration         *prometheus.HistogramVec
)

// build (re)creates every collector above with constLabels applied and assigns
// them to the package vars. Called at package init with no labels (so code and
// tests that reference these vars work before Register runs) and again from
// Register with the production {service, version, environment} labels — the
// second build wins because Register always runs before the metrics are scraped
// or incremented in the real binary.
func build(constLabels prometheus.Labels) {
	// ── Tier 1: platform_dependency_request_seconds ────────────────────────
	DependencyRequestSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:        "platform_dependency_request_seconds",
			Help:        "Outbound HTTP dependency call duration in seconds, labelled by dependency and result. Tier 1 — platform-shared metric ratified across the IAM fleet.",
			Buckets:     []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
			ConstLabels: constLabels,
		},
		[]string{"dependency", "result"},
	)

	// ── Tier 3: iam_catalog_admin_* ────────────────────────────────────────
	CacheHits = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_cache_hits_total",
			Help:        "Cache hits against this service's own cat:* keys, labelled by key.",
			ConstLabels: constLabels,
		},
		[]string{"key"},
	)
	CacheMisses = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_cache_misses_total",
			Help:        "Cache misses against this service's own cat:* keys, labelled by key.",
			ConstLabels: constLabels,
		},
		[]string{"key"},
	)
	WritesTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_writes_total",
			Help:        "Departments/plans inserts and updates, labelled by table and op.",
			ConstLabels: constLabels,
		},
		[]string{"table", "op"},
	)
	OptimisticLockConflicts = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_optimistic_lock_conflicts_total",
			Help:        "CAT-2/CAT-5 409 optimistic_lock_conflict occurrences, labelled by table.",
			ConstLabels: constLabels,
		},
		[]string{"table"},
	)
	RequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_requests_total",
			Help:        "CAT-1 through CAT-I2 terminal outcomes, labelled by route and exact HTTP status code.",
			ConstLabels: constLabels,
		},
		[]string{"route", "status"},
	)
	RequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:        "iam_catalog_admin_request_duration_seconds",
			Help:        "CAT-1 through CAT-I2 request latency in seconds, labelled by route. Feeds the §11.1 SLOs.",
			Buckets:     []float64{0.005, 0.01, 0.015, 0.02, 0.03, 0.04, 0.05, 0.075, 0.1, 0.25, 0.5, 1, 2.5},
			ConstLabels: constLabels,
		},
		[]string{"route"},
	)

	EventPublishTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_event_publish_total",
			Help:        "SNS publish attempts for DepartmentCatalogChanged and PlanCatalogChanged, labelled by event_type and outcome (success|error).",
			ConstLabels: constLabels,
		},
		[]string{"event_type", "outcome"},
	)

	AuditDeliveryTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "iam_catalog_admin_audit_delivery_total",
			Help:        "AL-5 audit-entry delivery attempts, labelled by outcome (delivered|rejected|retry).",
			ConstLabels: constLabels,
		},
		[]string{"outcome"},
	)
	AuditEntries = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name:        "iam_catalog_admin_pending_audit_entries",
			Help:        "pending_audit_entries rows awaiting AL-5 delivery, labelled by status (pending|failed).",
			ConstLabels: constLabels,
		},
		[]string{"status"},
	)

	AuditDeliveryEnabled = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name:        "iam_catalog_admin_audit_delivery_enabled",
			Help:        "1 when AL-5 audit delivery is configured (AUDIT_LOG_BASE_URL set), 0 when entries only accumulate.",
			ConstLabels: constLabels,
		},
	)

	// Deprecated legacy series — catalog_admin_* without the environment label
	// (matching their original label set so existing Prometheus rules that don't
	// select on environment continue to work unmodified during the sunset window).
	legacyLabels := legacyConstLabels(constLabels)
	DeprecatedCacheHits = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "catalog_admin_cache_hits_total",
			Help:        "DEPRECATED: use iam_catalog_admin_cache_hits_total. Emitted in parallel during the backward-compat sunset period.",
			ConstLabels: legacyLabels,
		},
		[]string{"key"},
	)
	DeprecatedCacheMisses = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "catalog_admin_cache_misses_total",
			Help:        "DEPRECATED: use iam_catalog_admin_cache_misses_total.",
			ConstLabels: legacyLabels,
		},
		[]string{"key"},
	)
	DeprecatedWritesTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "catalog_admin_writes_total",
			Help:        "DEPRECATED: use iam_catalog_admin_writes_total.",
			ConstLabels: legacyLabels,
		},
		[]string{"table", "op"},
	)
	DeprecatedOptimisticLockConflicts = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "catalog_admin_optimistic_lock_conflicts_total",
			Help:        "DEPRECATED: use iam_catalog_admin_optimistic_lock_conflicts_total.",
			ConstLabels: legacyLabels,
		},
		[]string{"table"},
	)
	DeprecatedRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "catalog_admin_requests_total",
			Help:        "DEPRECATED: use iam_catalog_admin_requests_total.",
			ConstLabels: legacyLabels,
		},
		[]string{"route", "status"},
	)
	DeprecatedRequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:        "catalog_admin_request_duration_seconds",
			Help:        "DEPRECATED: use iam_catalog_admin_request_duration_seconds.",
			Buckets:     []float64{0.005, 0.01, 0.015, 0.02, 0.03, 0.04, 0.05, 0.075, 0.1, 0.25, 0.5, 1, 2.5},
			ConstLabels: legacyLabels,
		},
		[]string{"route"},
	)
}

// legacyConstLabels returns a copy of constLabels with "environment" and "domain"
// stripped. The deprecated catalog_admin_* series preserve their original label set
// ({service, version}) so existing Prometheus queries without environment/domain
// selectors continue to work during the sunset window without a cardinality change.
func legacyConstLabels(constLabels prometheus.Labels) prometheus.Labels {
	if len(constLabels) == 0 {
		return constLabels
	}
	out := make(prometheus.Labels, len(constLabels))
	for k, v := range constLabels {
		if k != "environment" && k != "domain" {
			out[k] = v
		}
	}
	return out
}

func init() {
	build(nil)
}

var registerOnce sync.Once

// Register (re)builds this package's collectors with constLabels and installs
// them on reg. constLabels must include at minimum "domain", "service", and
// "environment" (Enterprise Platform Observability Standard Tier 3 required
// labels) so that these iam_catalog_admin_* collectors carry the same base
// labels as gincommon's own http_requests_total/etc. Pass
// gincommon.MetricsRegisterer() and a merged map of
// gincommon.MetricsConstLabels() + {"domain": "iam", "environment": appEnv}.
//
// Idempotent via sync.Once: the first caller wins. Needed because the e2e test
// suite builds a fresh RouterConfig per test via the same composition-root call
// path — without this, the second test's call would panic with "duplicate
// metrics collector registration attempted".
func Register(reg prometheus.Registerer, constLabels prometheus.Labels) {
	registerOnce.Do(func() {
		registerOnto(reg, constLabels)
	})
}

func registerOnto(reg prometheus.Registerer, constLabels prometheus.Labels) {
	build(constLabels)
	reg.MustRegister(
		// Tier 1
		DependencyRequestSeconds,
		// Tier 3 primary
		CacheHits, CacheMisses, WritesTotal, OptimisticLockConflicts,
		RequestsTotal, RequestDuration, EventPublishTotal,
		AuditDeliveryTotal, AuditEntries, AuditDeliveryEnabled,
		// Tier 3 deprecated twins
		DeprecatedCacheHits, DeprecatedCacheMisses, DeprecatedWritesTotal,
		DeprecatedOptimisticLockConflicts, DeprecatedRequestsTotal, DeprecatedRequestDuration,
	)
	// Pre-initialise known label values so dashboards show 0 rather than
	// "no data" before the first request or delivery tick.
	for _, key := range []string{"cat:departments", "cat:plans"} {
		CacheHits.WithLabelValues(key)
		CacheMisses.WithLabelValues(key)
		DeprecatedCacheHits.WithLabelValues(key)
		DeprecatedCacheMisses.WithLabelValues(key)
	}
	for _, table := range []string{"departments", "plans"} {
		OptimisticLockConflicts.WithLabelValues(table)
		DeprecatedOptimisticLockConflicts.WithLabelValues(table)
	}
	for _, outcome := range []string{"delivered", "rejected", "retry"} {
		AuditDeliveryTotal.WithLabelValues(outcome)
	}
	for _, status := range []string{"pending", "failed"} {
		AuditEntries.WithLabelValues(status)
	}
	for _, et := range []string{"DepartmentCatalogChanged", "PlanCatalogChanged"} {
		for _, oc := range []string{"success", "error"} {
			EventPublishTotal.WithLabelValues(et, oc)
		}
	}
	WritesTotal.WithLabelValues("departments", "insert")
	WritesTotal.WithLabelValues("departments", "update")
	WritesTotal.WithLabelValues("plans", "update")
	DeprecatedWritesTotal.WithLabelValues("departments", "insert")
	DeprecatedWritesTotal.WithLabelValues("departments", "update")
	DeprecatedWritesTotal.WithLabelValues("plans", "update")
	// DependencyRequestSeconds is a histogram — do not pre-observe 0-second
	// values as that would pollute the latency distribution with artificial
	// measurements before any real call is made.
}

// ObserveDependencyCall records a single outbound HTTP call on the Tier 1
// platform_dependency_request_seconds histogram.
//
// dependency is the name of the external service (e.g. "auditlog").
// result must be one of: "success", "transient_error", "rejected", "error".
// durationSeconds is time.Since(start).Seconds() measured at the call site.
func ObserveDependencyCall(dependency, result string, durationSeconds float64) {
	DependencyRequestSeconds.WithLabelValues(dependency, result).Observe(durationSeconds)
}

// RecordEventPublish increments iam_catalog_admin_event_publish_total.
//
// eventType is the CloudEvents type string (e.g. "DepartmentCatalogChanged").
// outcome is "success" when the SNS publish succeeded, "error" otherwise.
func RecordEventPublish(eventType, outcome string) {
	EventPublishTotal.WithLabelValues(eventType, outcome).Inc()
}
