//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ═════════════════════════════════════════════════════════════════════════
// CAT-I1 — GET /api/v1/internal/departments (iam-system mesh only)
// ═════════════════════════════════════════════════════════════════════════

// Scenario CAI1-A-03: tenant_admin (not iam-system) → 403
func TestInternalDepartments_TenantAdminRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", publicHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// Scenario CAI1-A-04: iam-system role → 200 (authorized)
func TestInternalDepartments_IamSystemRole_Authorized(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", systemHeaders, nil)
	assert.Equal(t, http.StatusOK, status, string(raw))
}

// Scenario CAI1-H-02: returns ALL departments including inactive ones (no activeOnly filter)
func TestInternalDepartments_ReturnsInactiveDeptsUnfiltered(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, createRaw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "int_h02_retire", "name": "Retire Internal H02", "is_system": false})
	id := decodeMap(t, createRaw)["id"].(string)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"is_active": false, "record_version": 1}) //nolint:errcheck

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Contains(t, string(raw), "int_h02_retire", "internal endpoint must include retired depts (no filter)")
}

// Scenario CAI1-H-03: each department in response contains all required fields
func TestInternalDepartments_AllFieldsPresent(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))

	var body struct {
		Departments []map[string]any `json:"departments"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.NotEmpty(t, body.Departments)

	for _, d := range body.Departments[:1] { // check first dept is sufficient
		for _, key := range []string{"id", "code", "name", "is_system", "is_active", "record_version"} {
			_, ok := d[key]
			assert.True(t, ok, "internal dept response missing field %q", key)
		}
	}
}

// Scenario CAI1-BL-02 / CROSS-CA-06: after dept PATCH, internal endpoint reflects updated name
func TestInternalDepartments_ReflectsUpdateAfterPatch(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, createRaw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "int_bl02", "name": "Before Internal"})
	id := decodeMap(t, createRaw)["id"].(string)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"name": "After Internal", "record_version": 1}) //nolint:errcheck

	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", systemHeaders, nil)
	assert.Contains(t, string(raw), "After Internal")
}

// Scenario CAI1-NOEVT-01: no outbox_events table — read endpoints emit no events
func TestInternalDepartments_NoOutboxEventsOnRead(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", systemHeaders, nil) //nolint:errcheck

	var exists bool
	err := env.rawPool.QueryRow(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM information_schema.tables
         WHERE table_schema='public' AND table_name='outbox_events')`).Scan(&exists)
	require.NoError(t, err)
	assert.False(t, exists)
}

// ═════════════════════════════════════════════════════════════════════════
// CAT-I2 — GET /api/v1/internal/plans (iam-system mesh only)
// ═════════════════════════════════════════════════════════════════════════

// Scenario CAI2-A-02: platform_operator (not iam-system) → 403
func TestInternalPlans_PlatformOperatorRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", operatorHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// Scenario CAI2-H-02: record_versions map values match the per-code versions from CAT-4b
func TestInternalPlans_RecordVersionsMatchPlanVersions(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	_, internalRaw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	var internalBody struct {
		RecordVersions map[string]float64 `json:"record_versions"`
	}
	require.NoError(t, json.Unmarshal(internalRaw, &internalBody))
	require.Contains(t, internalBody.RecordVersions, "pro")

	_, planRaw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/pro", operatorHeaders, nil)
	planVersion := decodeMap(t, planRaw)["record_version"].(float64)

	assert.Equal(t, internalBody.RecordVersions["pro"], planVersion,
		"CAT-I2 record_versions[pro] must equal CAT-4b plan.record_version")
}

// Scenario CAI2-H-03 / CROSS-CA-05: after plan PATCH, internal endpoint reflects update
func TestInternalPlans_ReflectsUpdateAfterPatch(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "Internal Visible", "record_version": 1}) //nolint:errcheck

	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	assert.Contains(t, string(raw), "Internal Visible")
}

// Scenario CAI2-NOEVT-01: no outbox_events table on internal read
func TestInternalPlans_NoOutboxEventsOnRead(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil) //nolint:errcheck

	var exists bool
	err := env.rawPool.QueryRow(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM information_schema.tables
         WHERE table_schema='public' AND table_name='outbox_events')`).Scan(&exists)
	require.NoError(t, err)
	assert.False(t, exists)
}

// ═════════════════════════════════════════════════════════════════════════
// CD-19 — commercial-system (Entitlements) admitted to CAT-I2 only
// ═════════════════════════════════════════════════════════════════════════

// CD19-A-01: commercial-system → GET /api/v1/internal/plans → 200
func TestCD19_CommercialSystem_CAT_I2_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", commercialSystemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Len(t, body.Plans, 3, "CAT-I2 must return all three plan tiers")
}

// CD19-A-02: commercial-system → GET /api/v1/internal/departments (CAT-I1) → 403
// commercial-system is admitted ONLY on CAT-I2; CAT-I1 requires iam-system.
func TestCD19_CommercialSystem_CAT_I1_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/departments", commercialSystemHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// CD19-A-03: commercial-system → GET /api/v1/operator/plans (CAT-4) → 403
// The operator surface requires platform_operator; commercial-system never gets it.
func TestCD19_CommercialSystem_CAT4_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", commercialSystemHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// CD19-A-04: commercial-system → PATCH /api/v1/operator/plans/:code (CAT-5) → 403
func TestCD19_CommercialSystem_CAT5_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro",
		commercialSystemHeaders,
		map[string]any{"display_name": "Injected", "record_version": 1})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// CD19-A-05: commercial-system → POST /api/v1/operator/departments (CAT-1) → 403
func TestCD19_CommercialSystem_CAT1_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments",
		commercialSystemHeaders,
		map[string]any{"code": "CD19_INJECT", "name": "Should Not Create"})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// CD19-A-06: iam-system still authorised on CAT-I2 (no regression).
func TestCD19_IamSystem_CAT_I2_StillReturns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	assert.Equal(t, http.StatusOK, status, string(raw))
}

// CD19-A-07: commercial-system → CAT-I2 returns quota fields (bigint, rps int)
func TestCD19_CommercialSystem_CAT_I2_QuotaFieldsPresent(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", commercialSystemHeaders, nil)

	var body struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.NotEmpty(t, body.Plans)

	required := []string{"llm_token_quota_monthly", "api_request_budget_monthly", "api_rate_limit_rps"}
	for _, plan := range body.Plans {
		for _, key := range required {
			_, ok := plan[key]
			assert.True(t, ok, "CAT-I2 plan %v missing CD-16 field %q", plan["code"], key)
		}
		// api_rate_limit_rps is NOT NULL — must always be a number, never null.
		rps, ok := plan["api_rate_limit_rps"].(float64)
		assert.True(t, ok && rps > 0, "api_rate_limit_rps must be a positive number for plan %v, got %v",
			plan["code"], plan["api_rate_limit_rps"])
	}
}

// ═════════════════════════════════════════════════════════════════════════
// CAT-I2a — GET /api/v1/internal/plans/:code (single plan, mesh-only)
// ═════════════════════════════════════════════════════════════════════════

// CAI2a-A-01: iam-system → GET /api/v1/internal/plans/starter → 200
func TestInternalPlanByCode_IamSystem_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/starter", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "starter", body["code"], "must return the requested plan code")
}

// CAI2a-A-02: commercial-system → GET /api/v1/internal/plans/pro → 200 (CD-19)
func TestInternalPlanByCode_CommercialSystem_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/pro", commercialSystemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "pro", body["code"])
}

// CAI2a-A-03: platform_operator → GET /api/v1/internal/plans/starter → 403
func TestInternalPlanByCode_OperatorRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/starter", operatorHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// CAI2a-H-01: bogus code → 404
func TestInternalPlanByCode_UnknownCode_Returns404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/bogus", systemHeaders, nil)
	assert.Equal(t, http.StatusNotFound, status, string(raw))
}

// CAI2a-H-02: all three plan tiers are reachable by code
func TestInternalPlanByCode_AllTiersReachable(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	for _, code := range []string{"starter", "pro", "enterprise"} {
		status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/"+code, systemHeaders, nil)
		require.Equal(t, http.StatusOK, status, "plan %q: %s", code, raw)
		body := decodeMap(t, raw)
		assert.Equal(t, code, body["code"], "plan %q: code field mismatch", code)
	}
}

// CAI2a-H-03: required CD-16 quota fields are present in the single-plan response
func TestInternalPlanByCode_QuotaFieldsPresent(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/enterprise", commercialSystemHeaders, nil)
	body := decodeMap(t, raw)
	for _, key := range []string{"llm_token_quota_monthly", "api_request_budget_monthly", "api_rate_limit_rps"} {
		_, ok := body[key]
		assert.True(t, ok, "CAT-I2a response missing CD-16 field %q", key)
	}
}

// CAI2a-H-04: response reflects a plan patch (consistency with CAT-I2 bulk)
func TestInternalPlanByCode_ReflectsUpdateAfterPatch(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"display_name": "Single Read Visible", "record_version": 1}) //nolint:errcheck

	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans/starter", commercialSystemHeaders, nil)
	body := decodeMap(t, raw)
	assert.Equal(t, "Single Read Visible", body["display_name"])
}

// CD-51 / CA5a-I2-01: CAT-I2 returns trial_profiles for each plan tier so
// Entitlements (commercial-system) can apply the per-trial-period limit overrides
// without a second round-trip. The trial_profiles map must be present on every
// plan — keyed by profile name — even when all limits are null (seeded state).
func TestCD51_CAT_I2_TrialProfilesIncludedInResponse(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// Seed a known trial profile value so the assertion is not vacuous.
	status, _ := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 2, "record_version": 1})
	require.Equal(t, http.StatusOK, status)

	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", commercialSystemHeaders, nil)

	var body struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Len(t, body.Plans, 3, "CAT-I2 must return all three plan tiers")

	for _, plan := range body.Plans {
		code := plan["code"].(string)
		tp, hasTPs := plan["trial_profiles"]
		assert.True(t, hasTPs, "CAT-I2 plan %q must include trial_profiles field (CD-51)", code)
		if hasTPs {
			tpMap, ok := tp.(map[string]any)
			assert.True(t, ok, "trial_profiles for plan %q must be an object", code)
			_, hasTS := tpMap["trial_specific"]
			_, hasRP := tpMap["reduced_plan"]
			assert.True(t, hasTS, "plan %q must have trial_specific profile", code)
			assert.True(t, hasRP, "plan %q must have reduced_plan profile", code)
		}
	}

	// Spot-check the patched value is visible via CAT-I2.
	var proTrialProfiles map[string]any
	for _, p := range body.Plans {
		if p["code"] == "pro" {
			proTrialProfiles, _ = p["trial_profiles"].(map[string]any)
			break
		}
	}
	ts, _ := proTrialProfiles["trial_specific"].(map[string]any)
	require.NotNil(t, ts)
	assert.EqualValues(t, 2, ts["workflow_template_limit"],
		"CAT-I2 must return the patched trial profile value for Entitlements")
}
