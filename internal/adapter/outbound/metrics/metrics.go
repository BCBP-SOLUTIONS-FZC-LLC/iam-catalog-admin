// Package metrics registers this service's own business metrics, following the
// Enterprise Platform Observability Standard (Tier 3 service-specific metrics):
// primary names use the iam_catalog_admin_* prefix (<domain>_<service>_<metric>),
// distinct from the generic Tier 1 HTTP request metrics platform-gincommon's
// ObservabilityMiddlewares already registers automatically
// (platform_http_requests_total/platform_http_request_duration_seconds — shared,
// service-agnostic names/labels across the whole platform). RequestsTotal/RequestDuration are this service's own
// LLD §11.2 metrics — exact status code and a real bucketed histogram, not
// status_class/generic le buckets.
//
// Every collector is built with platform-gincommon's Tier 3 constructors
// (NewCounterVec / NewGaugeVec / NewGauge / NewHistogramVec), as in
// iam-org-membership: the required labels (domain, service, environment) are
// injected as ConstLabels by gincommon, so instrumentation code cannot omit or
// misspell them, and naming/label rules are enforced at startup. The domain label
// ("iam") enables cross-domain PromQL filtering even for Tier 3 metrics whose
// domain is also encoded in the metric name prefix.
//
// The pre-standard catalog_admin_* twins are removed, with no compatibility
// period: like the platform libraries' legacy names, they were never deployed
// to dev or production, so no dashboard, alert or stored series depends on them.
package metrics

import (
	"errors"
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

var (
	// ── Tier 1: platform_* — registry-owned, platform-shared ─────────────
	//
	// DependencyRequestSeconds is the registry's
	// platform_dependency_request_seconds{dependency, operation, outcome}:
	// client-observed wall time of one outbound call. platform-events owns
	// the collector (it records its SNS publish and Glue codec calls on it);
	// this service adds its AL-5 deliveries (dependency="auditlog",
	// operation="write_entry") on the same collector — built from the
	// registry entry via gincommon.NewSharedHistogramVec, or adopted when
	// platform-events registered it first — so name, help, labels and
	// buckets match the rest of the fleet.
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
	// WritesTotal counts departments/plans/trial-profile inserts and updates,
	// labelled by table and op (LLD §11.2's iam_catalog_admin_writes_total{table,op}).
	WritesTotal *prometheus.CounterVec
	// OptimisticLockConflicts counts CAT-2/CAT-5/CAT-5a 409 optimistic_lock_conflict
	// occurrences, labelled by table (departments, plans, plan_trial_profiles). A
	// sustained nonzero rate feeds the §11.5 alert ("sustained > 0 for > 15 minutes")
	// — writes are rare enough that any sustained rate is diagnostic of a caller retry-storm or tooling bug.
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
	// AuditDeliveryTotal counts AL-5 delivery attempts by outcome, LLD
	// §7.6.1/§11.2. outcome is a registry-controlled label, so its values are
	// the registry's fixed set: AuditOutcomeDelivered (success),
	// AuditOutcomeRejected (failure) and AuditOutcomeRetry (error).
	AuditDeliveryTotal *prometheus.CounterVec
	// AuditEntries is the pending_audit_entries row count by status
	// (pending|failed), set from platform-audit's Runner Backlog sample
	// (legacyAuditMetrics in cmd). A growing
	// pending count means Audit Log is unreachable; any failed row means
	// AL-5 permanently rejected an entry (AUDIT-CALLER-1's producer-side
	// alarm, deploy/monitoring/app-alerts.yml).
	AuditEntries *prometheus.GaugeVec
	// AuditDeliveryEnabled is 1 when AUDIT_LOG_BASE_URL is set and the
	// Runner has a client, 0 when delivery is off (entries accumulate).
	// AuditEntries is reported either way, so a forgotten URL in production
	// still shows up as a growing pending count.
	AuditDeliveryEnabled prometheus.Gauge
)

// AuditDeliveryTotal outcome values, from the observability registry's
// fixed `outcome` vocabulary (success | failure | error).
const (
	// AuditOutcomeDelivered: AL-5 accepted the entry (201/200); row deleted.
	AuditOutcomeDelivered = "success"
	// AuditOutcomeRejected: AL-5 rejected it with a non-retryable 4xx; row
	// parked failed.
	AuditOutcomeRejected = "failure"
	// AuditOutcomeRetry: transport error, 429 or 5xx; row retried with backoff.
	AuditOutcomeRetry = "error"
)

// build creates every collector above on reg with gincommon's Tier 3
// constructors and assigns them to the package vars. gincommon injects
// MetricsConstLabels() ({domain, service, environment}) itself and rejects at
// construction any name outside iam_catalog_admin_*, a wrong suffix (_total /
// _seconds), a prohibited label or a centrally injected one, so the identity
// must already be set (gincommon.ObservabilityMiddlewares). Until Register
// runs the vars are nil and the recording helpers below are no-ops.
func build(reg prometheus.Registerer) {
	DependencyRequestSeconds = mustShared(gincommon.NewSharedHistogramVec(reg, "platform_dependency_request_seconds"))

	CacheHits = must(gincommon.NewCounterVec(reg, "iam_catalog_admin_cache_hits_total",
		"Cache hits against this service's own cat:* keys, labelled by key.",
		"key"))
	CacheMisses = must(gincommon.NewCounterVec(reg, "iam_catalog_admin_cache_misses_total",
		"Cache misses against this service's own cat:* keys, labelled by key.",
		"key"))
	WritesTotal = must(gincommon.NewCounterVec(reg, "iam_catalog_admin_writes_total",
		"Departments/plans inserts and updates, labelled by table and op.",
		"table", "op"))
	OptimisticLockConflicts = must(gincommon.NewCounterVec(reg, "iam_catalog_admin_optimistic_lock_conflicts_total",
		"CAT-2/CAT-5 409 optimistic_lock_conflict occurrences, labelled by table.",
		"table"))
	RequestsTotal = must(gincommon.NewCounterVec(reg, "iam_catalog_admin_requests_total",
		"CAT-1 through CAT-I2 terminal outcomes, labelled by route and exact HTTP status code.",
		"route", "status"))
	RequestDuration = must(gincommon.NewHistogramVec(reg, "iam_catalog_admin_request_duration_seconds",
		"CAT-1 through CAT-I2 request latency in seconds, labelled by route. Feeds the §11.1 SLOs.",
		[]float64{0.005, 0.01, 0.015, 0.02, 0.03, 0.04, 0.05, 0.075, 0.1, 0.25, 0.5, 1, 2.5},
		"route"))
	AuditDeliveryTotal = must(gincommon.NewCounterVec(reg, "iam_catalog_admin_audit_delivery_total",
		"AL-5 audit-entry delivery attempts by outcome: success (delivered), failure (rejected by Audit Log, parked failed), error (transient, retried).",
		"outcome"))
	AuditEntries = must(gincommon.NewGaugeVec(reg, "iam_catalog_admin_pending_audit_entries",
		"pending_audit_entries rows awaiting AL-5 delivery, labelled by status (pending|failed).",
		"status"))
	AuditDeliveryEnabled = must(gincommon.NewGauge(reg, "iam_catalog_admin_audit_delivery_enabled",
		"1 when AL-5 audit delivery is configured (AUDIT_LOG_BASE_URL set), 0 when entries only accumulate."))
}

// must returns c, or panics like MustRegister: a construction or
// registration error is a programming error caught at startup.
func must[C any](c C, err error) C {
	if err != nil {
		panic("metrics: register service collector: " + err.Error())
	}
	return c
}

// mustShared returns the registry collector gincommon built, or — when an
// identical collector is already registered (platform-events registered it
// first) — the existing one. Any other error panics, like MustRegister.
func mustShared[C prometheus.Collector](c C, err error) C {
	if err == nil {
		return c
	}
	var are prometheus.AlreadyRegisteredError
	if errors.As(err, &are) {
		if existing, ok := are.ExistingCollector.(C); ok {
			return existing
		}
	}
	panic("metrics: register shared platform collector: " + err.Error())
}

var (
	registerMu   sync.Mutex
	registerDone bool
)

// Register builds this package's collectors on reg with gincommon's
// constructors, which carry gincommon.MetricsConstLabels() ({domain, service,
// environment}, the Tier 3 required labels), so these iam_catalog_admin_*
// collectors carry the same identity as gincommon's own platform_http_*
// series. Call after gincommon.ObservabilityMiddlewares (which fixes the
// identity) with gincommon.MetricsRegisterer(); before that it is a no-op,
// so a later call still registers.
//
// Idempotent: the first successful call wins. Needed because the e2e test
// suite builds a fresh RouterConfig per test via the same composition-root call
// path — without this, the second test's call would panic with "duplicate
// metrics collector registration attempted".
func Register(reg prometheus.Registerer) {
	registerMu.Lock()
	defer registerMu.Unlock()
	if registerDone || len(gincommon.MetricsConstLabels()) == 0 {
		return
	}
	registerOnto(reg)
	registerDone = true
}

func registerOnto(reg prometheus.Registerer) {
	build(reg)
	// Pre-initialise known label values so dashboards show 0 rather than
	// "no data" before the first request.
	for _, key := range []string{"cat:departments", "cat:plans"} {
		CacheHits.WithLabelValues(key)
		CacheMisses.WithLabelValues(key)
	}
	for _, table := range []string{"departments", "plans", "plan_trial_profiles"} {
		OptimisticLockConflicts.WithLabelValues(table)
	}
	for _, outcome := range []string{AuditOutcomeDelivered, AuditOutcomeRejected, AuditOutcomeRetry} {
		AuditDeliveryTotal.WithLabelValues(outcome)
	}
	for _, status := range []string{"pending", "failed"} {
		AuditEntries.WithLabelValues(status)
	}
	WritesTotal.WithLabelValues("departments", "insert")
	WritesTotal.WithLabelValues("departments", "update")
	WritesTotal.WithLabelValues("plans", "update")
	WritesTotal.WithLabelValues("plan_trial_profiles", "update")
}

// ── Recording helpers — nil-safe, so code paths and tests that run before
// Register (or without it) record nothing instead of panicking. ──────────

// IncCacheHit counts a cat:* cache hit.
func IncCacheHit(key string) {
	if CacheHits != nil {
		CacheHits.WithLabelValues(key).Inc()
	}
}

// IncCacheMiss counts a cat:* cache miss (including Valkey being down).
func IncCacheMiss(key string) {
	if CacheMisses != nil {
		CacheMisses.WithLabelValues(key).Inc()
	}
}

// IncWrite counts a departments/plans insert or update.
func IncWrite(table, op string) {
	if WritesTotal != nil {
		WritesTotal.WithLabelValues(table, op).Inc()
	}
}

// IncOptimisticLockConflict counts a CAT-2/CAT-5/CAT-5a 409 optimistic_lock_conflict.
func IncOptimisticLockConflict(table string) {
	if OptimisticLockConflicts != nil {
		OptimisticLockConflicts.WithLabelValues(table).Inc()
	}
}

// ObserveRequest records one /api/v1 request's terminal status and latency.
func ObserveRequest(route, status string, seconds float64) {
	if RequestsTotal != nil {
		RequestsTotal.WithLabelValues(route, status).Inc()
	}
	if RequestDuration != nil {
		RequestDuration.WithLabelValues(route).Observe(seconds)
	}
}

// AddAuditDelivery adds n AL-5 delivery attempts with outcome
// (AuditOutcomeDelivered / AuditOutcomeRejected / AuditOutcomeRetry).
func AddAuditDelivery(outcome string, n int) {
	if AuditDeliveryTotal != nil {
		AuditDeliveryTotal.WithLabelValues(outcome).Add(float64(n))
	}
}

// SetPendingAuditEntries sets the pending_audit_entries row count for status.
func SetPendingAuditEntries(status string, n int64) {
	if AuditEntries != nil {
		AuditEntries.WithLabelValues(status).Set(float64(n))
	}
}

// Dependency call outcomes on platform_dependency_request_seconds, from the
// registry's fixed `outcome` vocabulary.
const (
	// DependencyOutcomeSuccess: the dependency did what was asked.
	DependencyOutcomeSuccess = "success"
	// DependencyOutcomeFailure: the dependency rejected the request for a
	// business reason (a non-retryable 4xx).
	DependencyOutcomeFailure = "failure"
	// DependencyOutcomeError: transport fault, 429 or 5xx (retryable).
	DependencyOutcomeError = "error"
)

// ObserveDependencyCall records one outbound call on
// platform_dependency_request_seconds. dependency is the logical service name
// (e.g. "auditlog"), operation the call (e.g. "write_entry") and outcome one
// of the DependencyOutcome* values.
func ObserveDependencyCall(dependency, operation, outcome string, seconds float64) {
	if DependencyRequestSeconds != nil {
		DependencyRequestSeconds.WithLabelValues(dependency, operation, outcome).Observe(seconds)
	}
}

// SetAuditDeliveryEnabled reports whether AL-5 delivery is configured.
func SetAuditDeliveryEnabled(enabled bool) {
	if AuditDeliveryEnabled == nil {
		return
	}
	if enabled {
		AuditDeliveryEnabled.Set(1)
		return
	}
	AuditDeliveryEnabled.Set(0)
}
