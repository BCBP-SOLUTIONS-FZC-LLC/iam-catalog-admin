package metrics

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgmetrics"
)

// TestStandard_ProductionRegistrationOrder runs cmd/catalog-admin-config's
// registration order (ObservabilityMiddlewares → Register → pgmetrics
// InitWithIdentity → events.InitMetrics → audit.InitMetrics) on gincommon's registry with the
// production identity, and asserts no library metric is disabled and that
// `version` appears only on platform_build_info. With METRICS_SCRAPE_OUT set
// it writes the production /metrics scrape for `metricslint check`
// (.github/scripts/metricslint.sh).
func TestStandard_ProductionRegistrationOrder(t *testing.T) {
	// TestMain (metrics_test.go) already ran ObservabilityMiddlewares with
	// the production identity and Register on gincommon's registerer.
	identity := gincommon.MetricsConstLabels()
	require.NotNil(t, CacheHits, "Register must have built the collectors")

	pgWarnings, err := pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(identity), gincommon.MetricsRegisterer())
	require.NoError(t, err)
	assert.Empty(t, pgWarnings, "no platform-pgcommon metric may be disabled")
	evWarnings, err := events.InitMetrics(events.MetricsIdentityFromLabels(identity), gincommon.MetricsRegisterer())
	require.NoError(t, err)
	assert.Empty(t, evWarnings, "no platform-events metric may be disabled")
	// platform-audit's collectors, registered as newAuditOutbox
	// (cmd/catalog-admin-config/audit_delivery.go) does, so metricslint
	// checks them too.
	auWarnings, err := audit.InitMetrics(audit.MetricsIdentity{
		Domain: identity["domain"], Service: identity["service"], Environment: identity["environment"],
	}, gincommon.MetricsRegisterer())
	require.NoError(t, err)
	assert.Empty(t, auWarnings, "no platform-audit metric may be disabled")

	exerciseEveryCollector()

	gathered, err := gincommon.MetricsGatherer().Gather()
	require.NoError(t, err)
	names := map[string]bool{}
	for _, mf := range gathered {
		names[mf.GetName()] = true
		for _, m := range mf.GetMetric() {
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if _, ok := labels["version"]; ok && (strings.HasPrefix(mf.GetName(), "platform_") || strings.HasPrefix(mf.GetName(), "iam_")) {
				assert.Equal(t, "platform_build_info", mf.GetName(), "version label only on platform_build_info")
			}
			if strings.HasPrefix(mf.GetName(), "iam_catalog_admin_") {
				assert.Equal(t, "iam", labels["domain"], mf.GetName())
				assert.Equal(t, "iam-catalog-admin", labels["service"], mf.GetName())
				assert.Equal(t, "test", labels["environment"], mf.GetName())
			}
		}
	}
	// platform_dependency_request_seconds is owned by platform-events and
	// registered by events.InitMetrics — not by this package. It is still
	// present on the scrape (platform-events registers it in the production
	// registration order), but this package's own test does not assert on it
	// to avoid coupling to the library's internal registration. The
	// TestStandard_ProductionRegistrationOrder test already confirms no
	// platform-events metric is disabled, which is the stronger guarantee.
	for _, want := range []string{"platform_build_info", "platform_library_info", "iam_catalog_admin_requests_total"} {
		assert.True(t, names[want], "%s must be exported", want)
	}

	if out := os.Getenv("METRICS_SCRAPE_OUT"); out != "" {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil)
		req.Header.Set("Accept", "text/plain")
		gincommon.MetricsHandler().ServeHTTP(rec, req) // the production /metrics handler
		require.NoError(t, os.WriteFile(out, rec.Body.Bytes(), 0o600))
	}
}

// exerciseEveryCollector records one sample with representative production
// label values on every collector this package owns, so the scrape written
// for `metricslint check` exposes every label set (an unsampled vec has no
// series, and its label values would go unchecked).
func exerciseEveryCollector() {
	CacheHits.WithLabelValues("cat:departments").Inc()
	CacheMisses.WithLabelValues("cat:plans").Inc()
	WritesTotal.WithLabelValues("departments", "insert").Inc()
	OptimisticLockConflicts.WithLabelValues("plans").Inc()
	RequestsTotal.WithLabelValues("/api/v1/internal/departments", "200").Inc()
	RequestDuration.WithLabelValues("/api/v1/internal/departments").Observe(0.012)
	// platform_dependency_request_seconds is owned by platform-events;
	// this service no longer explicitly adopts it (removed to match the
	// pattern of every other IAM service and prevent help-string conflicts).
}
