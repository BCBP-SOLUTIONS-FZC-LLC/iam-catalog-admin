package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegister_PreInitializesKnownLabels(t *testing.T) {
	// An isolated registry — Register rebuilds fresh collectors, so this
	// doesn't need (and must not use) prometheus.DefaultRegisterer, which
	// other tests/packages may already have registered catalog_admin_*
	// collectors against.
	Register(prometheus.NewRegistry(), nil)

	assert.InDelta(t, 0, testutil.ToFloat64(CacheHits.WithLabelValues("cat:departments")), 0)
	assert.InDelta(t, 0, testutil.ToFloat64(CacheMisses.WithLabelValues("cat:plans")), 0)

	CacheHits.WithLabelValues("cat:departments").Inc()
	assert.InDelta(t, 1, testutil.ToFloat64(CacheHits.WithLabelValues("cat:departments")), 0)
}

// TestLegacyConstLabels_StripsEnvironmentAndDomain exercises the loop inside
// legacyConstLabels that was previously only reachable with a nil/empty map
// (the nil branch is covered by TestRegister_PreInitializesKnownLabels).
// Verifies that "environment" and "domain" are stripped from the deprecated
// catalog_admin_* series while other keys (service, version) are preserved.
func TestLegacyConstLabels_StripsEnvironmentAndDomain(t *testing.T) {
	input := prometheus.Labels{
		"service":     "catalog-admin-config",
		"version":     "1.2.3",
		"environment": "production",
		"domain":      "iam",
	}

	result := legacyConstLabels(input)

	require.NotNil(t, result)
	assert.Equal(t, "catalog-admin-config", result["service"], "service must be preserved")
	assert.Equal(t, "1.2.3", result["version"], "version must be preserved")
	assert.NotContains(t, result, "environment", "environment must be stripped from legacy labels")
	assert.NotContains(t, result, "domain", "domain must be stripped from legacy labels")
	assert.Len(t, result, 2, "only service and version survive the strip")
}
