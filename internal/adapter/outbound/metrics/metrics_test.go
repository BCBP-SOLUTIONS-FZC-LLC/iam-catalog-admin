package metrics

import (
	"os"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// TestMain fixes gincommon's metrics identity to production's before any
// test runs, as cmd/catalog-admin-config does before Register: gincommon's
// constructors derive the allowed iam_catalog_admin_ prefix from the service
// name, and the identity is process-wide, first call wins.
func TestMain(m *testing.M) {
	_ = gincommon.ObservabilityMiddlewares(gincommon.Config{
		ServiceName: "iam-catalog-admin",
		Domain:      "iam",
		Environment: "test",
	})
	Register(gincommon.MetricsRegisterer())
	os.Exit(m.Run())
}

func TestRegister_PreInitializesKnownLabels(t *testing.T) {
	require.NotNil(t, CacheHits)
	before := testutil.ToFloat64(CacheHits.WithLabelValues("cat:departments"))
	assert.GreaterOrEqual(t, testutil.CollectAndCount(OptimisticLockConflicts), 2, "departments and plans pre-initialised")
	for _, status := range []string{"pending", "failed"} {
		assert.InDelta(t, 0, testutil.ToFloat64(AuditEntries.WithLabelValues(status)), 0)
	}

	IncCacheHit("cat:departments")
	assert.InDelta(t, before+1, testutil.ToFloat64(CacheHits.WithLabelValues("cat:departments")), 0)
}

// TestRegister_Idempotent: a second Register (the e2e harness calls it per
// test) neither panics on duplicate registration nor replaces the collectors.
func TestRegister_Idempotent(t *testing.T) {
	hits := CacheHits
	assert.NotPanics(t, func() { Register(gincommon.MetricsRegisterer()) })
	assert.NotPanics(t, func() { Register(prometheus.NewRegistry()) })
	assert.Same(t, hits, CacheHits)
}

// TestHelpers_RecordOnCollectors covers every recording helper.
func TestHelpers_RecordOnCollectors(t *testing.T) {
	delta := func(c prometheus.Collector, f func()) float64 {
		before := testutil.ToFloat64(c)
		f()
		return testutil.ToFloat64(c) - before
	}
	assert.InDelta(t, 1, delta(CacheMisses.WithLabelValues("cat:plans"), func() { IncCacheMiss("cat:plans") }), 0)
	assert.InDelta(t, 1, delta(WritesTotal.WithLabelValues("plans", "update"), func() { IncWrite("plans", "update") }), 0)
	assert.InDelta(t, 1, delta(OptimisticLockConflicts.WithLabelValues("departments"), func() { IncOptimisticLockConflict("departments") }), 0)
	assert.InDelta(t, 1, delta(RequestsTotal.WithLabelValues("/helpers", "200"), func() { ObserveRequest("/helpers", "200", 0.01) }), 0)
	assert.InDelta(t, 3, delta(AuditDeliveryTotal.WithLabelValues(AuditOutcomeRetry), func() { AddAuditDelivery(AuditOutcomeRetry, 3) }), 0)

	SetPendingAuditEntries("failed", 4)
	assert.InDelta(t, 4, testutil.ToFloat64(AuditEntries.WithLabelValues("failed")), 0)
	SetPendingAuditEntries("failed", 0)
	SetAuditDeliveryEnabled(true)
	assert.InDelta(t, 1, testutil.ToFloat64(AuditDeliveryEnabled), 0)
	SetAuditDeliveryEnabled(false)
	assert.InDelta(t, 0, testutil.ToFloat64(AuditDeliveryEnabled), 0)
}

// TestHelpers_NilSafeBeforeRegister: before Register every collector is nil
// and the helpers record nothing instead of panicking (code paths and test
// binaries that never initialise gincommon's identity).
func TestHelpers_NilSafeBeforeRegister(t *testing.T) {
	saved := []any{CacheHits, CacheMisses, WritesTotal, OptimisticLockConflicts, RequestsTotal, RequestDuration, AuditDeliveryTotal, AuditEntries, AuditDeliveryEnabled}
	CacheHits, CacheMisses, WritesTotal, OptimisticLockConflicts, RequestsTotal = nil, nil, nil, nil, nil
	RequestDuration, AuditDeliveryTotal, AuditEntries, AuditDeliveryEnabled = nil, nil, nil, nil
	t.Cleanup(func() {
		CacheHits = saved[0].(*prometheus.CounterVec)
		CacheMisses = saved[1].(*prometheus.CounterVec)
		WritesTotal = saved[2].(*prometheus.CounterVec)
		OptimisticLockConflicts = saved[3].(*prometheus.CounterVec)
		RequestsTotal = saved[4].(*prometheus.CounterVec)
		RequestDuration = saved[5].(*prometheus.HistogramVec)
		AuditDeliveryTotal = saved[6].(*prometheus.CounterVec)
		AuditEntries = saved[7].(*prometheus.GaugeVec)
		AuditDeliveryEnabled = saved[8].(prometheus.Gauge)
	})
	assert.NotPanics(t, func() {
		IncCacheHit("cat:departments")
		IncCacheMiss("cat:plans")
		IncWrite("departments", "insert")
		IncOptimisticLockConflict("plans")
		ObserveRequest("/x", "200", 0.01)
		AddAuditDelivery(AuditOutcomeDelivered, 1)
		SetPendingAuditEntries("pending", 1)
		SetAuditDeliveryEnabled(true)
	})
}

// TestMust_PanicsOnError: a collector gincommon refuses (e.g. a name outside
// iam_catalog_admin_*) fails startup.
func TestMust_PanicsOnError(t *testing.T) {
	assert.Panics(t, func() {
		must(gincommon.NewCounterVec(prometheus.NewRegistry(), "iam_other_service_things_total", "x", "key"))
	})
}
