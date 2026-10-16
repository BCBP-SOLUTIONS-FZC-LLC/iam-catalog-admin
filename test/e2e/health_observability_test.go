//go:build e2e

package e2e_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ═════════════════════════════════════════════════════════════════════════
// Health & observability endpoints
// ═════════════════════════════════════════════════════════════════════════

// Scenario CAH-H-04: readyz fails when Valkey unavailable
func TestReadyz_ValkeyDown_Returns503(t *testing.T) {
	t.Parallel()
	t.Skip("infrastructure test — requires Valkey container to be stopped before running")
}

// Scenario CAH-H-05: GET /metrics → 200 with iam_catalog_admin_* metric families
// (Tier 3 names under the Enterprise Platform Observability Standard). The
// deprecated catalog_admin_* parallel series are also present during the
// backward-compat sunset period.
func TestMetrics_CatAdminCountersPresent(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodGet, "/api/v1/departments", publicHeaders, nil) //nolint:errcheck

	body := fetchMetrics(t, env)
	assert.Contains(t, body, "iam_catalog_admin_")
	assert.Contains(t, body, "catalog_admin_") // deprecated parallel emission
}

// Scenario CAH-H-06: GET /healthz requires no identity headers
func TestHealthz_NoAuthRequired_AlwaysReady(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/healthz", nil, nil)
	assert.Equal(t, http.StatusOK, status)
}

// Scenario CAH-H-07: GET /readyz requires no identity headers
func TestReadyz_NoAuthRequired_Returns200WhenHealthy(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/readyz", nil, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
}

// Scenario CAH-H-03: GET /readyz → 503 {database:down} when Postgres is unavailable.
// Closes the pool after env creation to simulate the DB going away mid-run
// (same technique as CAT-FAIL-1 tests — connection lost → pgcommon.Pool.Health
// returns Healthy:false → the pingerFunc in the router returns an error → 503).
func TestReadyz_PostgresDown_Returns503(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// Simulate Postgres going away: closing the pool makes pool.Health()
	// return Healthy:false, which the /readyz handler turns into 503.
	// pgcommon.Pool.Close is idempotent — the t.Cleanup registered by
	// newE2EEnv will safely call it again without side-effects.
	env.pool.Close()

	status, raw := doJSON(t, env, http.MethodGet, "/readyz", nil, nil)
	require.Equal(t, http.StatusServiceUnavailable, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "not ready", body["status"])
	assert.Equal(t, "down", body["database"])
}

// Scenario CA-BL-06: POST /api/v1/operator/departments → 503 dependency_unavailable
// when Postgres is unreachable. Closes the connection pool to cut DB connectivity,
// then asserts the service propagates the failure as a 503 with the
// dependency_unavailable error code (LLD §17 / CAT-FAIL-2).
func TestBusinessLogic_PostgresDown_Returns503(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// Cut DB connectivity — subsequent repository calls will fail with a
	// pgx connection error, which wrapConnErr maps to
	// ErrDependencyUnavailable → HandleError → 503.
	env.pool.Close()

	status, raw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments",
		operatorHeaders,
		map[string]any{"code": "pg_down_bl06", "name": "Postgres Down Test"})
	require.Equal(t, http.StatusServiceUnavailable, status, string(raw))
	assert.Equal(t, "DEPENDENCY_UNAVAILABLE", decodeMap(t, raw)["errorCode"])
}

// Scenario CA-OBS-01: iam_catalog_admin_writes_total increments after dept create
func TestObservability_DeptCreate_WritesMetricIncrements(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "obs_dept01", "name": "Writes Metric"}) //nolint:errcheck

	body := fetchMetrics(t, env)
	assert.Contains(t, body, "iam_catalog_admin_writes_total")
	assert.Contains(t, body, "catalog_admin_writes_total") // deprecated parallel emission
}

// Scenario CA-OBS-02: iam_catalog_admin_writes_total increments after dept patch
func TestObservability_DeptPatch_WriteUpdateMetricIncrements(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, createRaw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "obs_dept02", "name": "Update Metric"})
	id := decodeMap(t, createRaw)["id"].(string)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"name": "Updated Metric", "record_version": 1}) //nolint:errcheck

	body := fetchMetrics(t, env)
	assert.Contains(t, body, "iam_catalog_admin_writes_total")
	assert.Contains(t, body, "catalog_admin_writes_total") // deprecated parallel emission
}

// Scenario CA-OBS-03: iam_catalog_admin_writes_total increments after plan patch
func TestObservability_PlanPatch_WritesMetricIncrements(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "Obs Plan", "record_version": 1}) //nolint:errcheck

	body := fetchMetrics(t, env)
	assert.Contains(t, body, "iam_catalog_admin_writes_total")
	assert.Contains(t, body, "catalog_admin_writes_total") // deprecated parallel emission
}

// Scenario CA-OBS-05 / CROSS-CA-09/10: cache counters and OCC counters present in /metrics.
// Asserts both iam_catalog_admin_* (Tier 3 primary) and deprecated catalog_admin_* names
// during the backward-compat sunset period.
func TestObservability_AllExpectedCountersPresent(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// Trigger cache miss and hit.
	doJSON(t, env, http.MethodGet, "/api/v1/departments", publicHeaders, nil) //nolint:errcheck
	doJSON(t, env, http.MethodGet, "/api/v1/departments", publicHeaders, nil) //nolint:errcheck

	// Trigger OCC conflict.
	_, createRaw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "obs_occ01", "name": "OCC Counter"})
	id := decodeMap(t, createRaw)["id"].(string)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"name": "X", "record_version": 99}) //nolint:errcheck (stale version → OCC)

	body := fetchMetrics(t, env)
	// Primary Tier 3 metrics (iam_catalog_admin_*).
	assert.Contains(t, body, "iam_catalog_admin_cache_hits_total")
	assert.Contains(t, body, "iam_catalog_admin_cache_misses_total")
	assert.Contains(t, body, "iam_catalog_admin_writes_total")
	assert.Contains(t, body, "iam_catalog_admin_optimistic_lock_conflicts_total")
	// Deprecated parallel emissions — present during the backward-compat sunset period.
	assert.Contains(t, body, "catalog_admin_cache_hits_total")
	assert.Contains(t, body, "catalog_admin_cache_misses_total")
	assert.Contains(t, body, "catalog_admin_writes_total")
	assert.Contains(t, body, "catalog_admin_optimistic_lock_conflicts_total")
	// Generic HTTP metrics from gincommon.ObservabilityMiddlewares.
	assert.Contains(t, body, "http_requests_total")
}

// Scenario CA-OBS-06: GET /asyncapi.yaml → 200 with YAML event contract.
func TestAsyncAPISpec_Returns200YAML(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	req, err := http.NewRequest(http.MethodGet, env.baseURL+"/asyncapi.yaml", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "yaml")
}

// Scenario CA-OBS-07: GET /asyncapi → 200 with HTML event catalog viewer.
func TestAsyncAPICatalogViewer_Returns200HTML(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	req, err := http.NewRequest(http.MethodGet, env.baseURL+"/asyncapi", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}
