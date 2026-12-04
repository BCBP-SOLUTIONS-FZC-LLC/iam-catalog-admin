//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ═════════════════════════════════════════════════════════════════════════
// CAT-4a — GET /api/v1/operator/plans
// ═════════════════════════════════════════════════════════════════════════

// Scenario CA4A-A-01: no identity headers → 401
func TestListPlans_NoIdentityHeaders_Returns401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status, string(raw))
}

// Scenario CA4A-A-03: tenant_admin role is insufficient → 403
func TestListPlans_TenantAdminRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", publicHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// Scenario CA4A-H-02: each plan contains all expected fields
func TestListPlans_AllExpectedFieldsPresent(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))

	var body struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Len(t, body.Items, 3)

	requiredKeys := []string{"code", "display_name", "trial_duration_days", "sso_enabled", "custom_branding", "audit_query_window_days", "record_version", "llm_token_quota_monthly", "api_request_budget_monthly", "api_rate_limit_rps"}
	for _, plan := range body.Items {
		for _, key := range requiredKeys {
			_, ok := plan[key]
			assert.True(t, ok, "plan %v missing required field %q", plan["code"], key)
		}
	}
}

// Scenario CA4A-BL-03: no DELETE route for plans (PLAN-4 fixed tier set)
func TestListPlans_NoDeleteRoute_Returns404Or405(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	req, err := http.NewRequest(http.MethodDelete, env.baseURL+"/api/v1/operator/plans/pro", nil)
	require.NoError(t, err)
	operatorHeaders(req)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, resp.StatusCode,
		"no DELETE route for plans (PLAN-4)")
}

// ═════════════════════════════════════════════════════════════════════════
// CAT-4b — GET /api/v1/operator/plans/:code
// ═════════════════════════════════════════════════════════════════════════

// Scenario CA4B-A-01: missing operator role → 403
func TestGetPlan_MissingOperatorRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/pro", publicHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// Scenario CA4B-H-01: GET starter plan → 200 with code=starter
func TestGetPlan_Starter_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/starter", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "starter", decodeMap(t, raw)["code"])
}

// Scenario CA4B-H-02: GET pro plan → 200 with code=pro
func TestGetPlan_Pro_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/pro", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "pro", decodeMap(t, raw)["code"])
}

// Scenario CA4B-H-03: GET enterprise plan → 200 with code=enterprise
func TestGetPlan_Enterprise_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/enterprise", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "enterprise", decodeMap(t, raw)["code"])
}

// Scenario CA4B-V-02: uppercase "STARTER" → 404 (case-sensitive code lookup)
func TestGetPlan_UppercaseCode_Returns404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/STARTER", operatorHeaders, nil)
	assert.Equal(t, http.StatusNotFound, status)
}

// Scenario CA4B-V-03: empty code path segment → 404
func TestGetPlan_EmptyCodePath_Returns404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/", operatorHeaders, nil)
	assert.Equal(t, http.StatusNotFound, status)
}

// ═════════════════════════════════════════════════════════════════════════
// CAT-5 — PATCH /api/v1/operator/plans/:code
// ═════════════════════════════════════════════════════════════════════════

// Scenario CA5-A-01: no identity headers → 401
func TestPatchPlan_NoIdentityHeaders_Returns401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", nil,
		map[string]any{"display_name": "X", "record_version": 1})
	assert.Equal(t, http.StatusUnauthorized, status, string(raw))
}

// Scenario CA5-A-02: identity present but no roles → 403
func TestPatchPlan_NoRoles_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", func(req *http.Request) {
		req.Header.Set("x-user-id", "11111111-1111-1111-1111-111111111111")
		req.Header.Set("x-tenant-id", "22222222-2222-2222-2222-222222222222")
	}, map[string]any{"display_name": "X", "record_version": 1})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// Scenario CA5-A-03: tenant_admin role → 403
func TestPatchPlan_TenantAdminRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", publicHeaders,
		map[string]any{"display_name": "X", "record_version": 1})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// Scenario CA5-H-02: update pro plan display_name → 200
func TestPatchPlan_ProDisplayName_Updated(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "Pro Plan Updated", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "Pro Plan Updated", decodeMap(t, raw)["display_name"])
}

// Scenario CA5-H-03: update enterprise plan display_name → 200
func TestPatchPlan_EnterpriseDisplayName_Updated(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/enterprise", operatorHeaders,
		map[string]any{"display_name": "Enterprise Updated", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "Enterprise Updated", decodeMap(t, raw)["display_name"])
}

// Scenario CA5-H-05: set positive workflow_template_limit → 200
func TestPatchPlan_SetPositiveWorkflowLimit_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"workflow_template_limit": 50, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 50, decodeMap(t, raw)["workflow_template_limit"])
}

// Scenario CA5-H-06: workflow_template_limit=0 is a hard cap, NOT unlimited (distinct from null)
func TestPatchPlan_ZeroWorkflowLimit_StoredAsZeroNotNull(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"workflow_template_limit": 0, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.NotNil(t, body["workflow_template_limit"], "0 must be stored as 0, not as null (unlimited)")
	assert.EqualValues(t, 0, body["workflow_template_limit"])
}

// Scenario CA5-H-07: tender_limit=null → 200 (unlimited, CAT-D6)
func TestPatchPlan_TenderLimitNull_MeansUnlimited(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"tender_limit": nil, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Nil(t, decodeMap(t, raw)["tender_limit"])
}

// Scenario CA5-H-08: tender_limit=0 → 200 (hard cap of zero, distinct from null)
func TestPatchPlan_TenderLimitZero_StoredAsZeroNotNull(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"tender_limit": 0, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.NotNil(t, body["tender_limit"])
	assert.EqualValues(t, 0, body["tender_limit"])
}

// Scenario CA5-H-10: disable sso_enabled → 200
func TestPatchPlan_DisableSSO_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/enterprise", operatorHeaders,
		map[string]any{"sso_enabled": false, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, false, decodeMap(t, raw)["sso_enabled"])
}

// Scenario CA5-H-11: custom_branding=logo → 200
func TestPatchPlan_CustomBrandingLogo_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/enterprise", operatorHeaders,
		map[string]any{"custom_branding": "logo", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "logo", decodeMap(t, raw)["custom_branding"])
}

// Scenario CA5-H-12: custom_branding=none → 200
func TestPatchPlan_CustomBrandingNone_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/enterprise", operatorHeaders,
		map[string]any{"custom_branding": "none", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "none", decodeMap(t, raw)["custom_branding"])
}

// Scenario CA5-H-13: feature_set with scalar values (string, bool, number) → 200
func TestPatchPlan_FeatureSetScalarValues_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{
			"feature_set":    map[string]any{"rate_limit": 1000, "analytics": true, "tier": "gold"},
			"record_version": 1,
		})
	require.Equal(t, http.StatusOK, status, string(raw))
}

// Scenario CA5-H-14: trial_duration_days=0 is valid (means no trial)
func TestPatchPlan_TrialDurationDaysZero_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"trial_duration_days": 0, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 0, decodeMap(t, raw)["trial_duration_days"])
}

// Scenario CA5-H-15: multiple fields updated atomically in one request
func TestPatchPlan_MultipleFields_AllUpdated(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{
			"display_name":   "Multi Plan",
			"sso_enabled":    true,
			"tender_limit":   100,
			"record_version": 1,
		})
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "Multi Plan", body["display_name"])
	assert.Equal(t, true, body["sso_enabled"])
	assert.EqualValues(t, 100, body["tender_limit"])
}

// Scenario CA5-H-16: Unicode display_name stored and returned correctly
func TestPatchPlan_UnicodeDisplayName_StoredCorrectly(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	name := "خطة المؤسسة"
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/enterprise", operatorHeaders,
		map[string]any{"display_name": name, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, name, decodeMap(t, raw)["display_name"])
}

// Scenario CA5-H-18 / CROSS-CA-07 / CA-DI-04: two consecutive PATCHes with bumped versions → both 200
func TestPatchPlan_TwoConsecutivePatches_BothSucceed_VersionMonotonic(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, raw1 := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"display_name": "First Patch", "record_version": 1})
	require.EqualValues(t, 2, decodeMap(t, raw1)["record_version"])

	_, raw2 := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"display_name": "Second Patch", "record_version": 2})
	require.EqualValues(t, 3, decodeMap(t, raw2)["record_version"])
}

// Scenario CA5-H-19: code in PATCH body is silently ignored (code is path param only)
func TestPatchPlan_CodeInBody_Ignored(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"code": "starter", "display_name": "Code Ignored", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "pro", decodeMap(t, raw)["code"], "code in body must be ignored — path code wins")
}

// Scenario CA5-V-01: no mutable fields → 400 no_mutable_field
func TestPatchPlan_NoMutableFields_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "NO_MUTABLE_FIELD", decodeMap(t, raw)["errorCode"])
}

// Scenario CA5-V-04: trial_duration_days < 0 → 400
func TestPatchPlan_NegativeTrialDays_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"trial_duration_days": -1, "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// Scenario CA5-V-05: invalid custom_branding value → 400
func TestPatchPlan_InvalidBranding_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"custom_branding": "premium", "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// Scenario CA5-V-09: display_name="" or whitespace-only → 400 validation_error
func TestPatchPlan_EmptyDisplayName_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "   ", "record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// Scenario CA5-V-08: body is JSON array → 400
func TestPatchPlan_BodyIsArray_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	req, err := http.NewRequest(http.MethodPatch, env.baseURL+"/api/v1/operator/plans/pro",
		bytes.NewBufferString(`[]`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	operatorHeaders(req)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	raw, _ := io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, string(raw))
}

// Scenario CA5-NF-02: uppercase "STARTER" → 404 (case-sensitive)
func TestPatchPlan_UppercaseCode_Returns404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/STARTER", operatorHeaders,
		map[string]any{"display_name": "X", "record_version": 1})
	assert.Equal(t, http.StatusNotFound, status)
}

// Scenario CA5-OL-02: record_version=0 when seeded version is ≥1 → 409
func TestPatchPlan_VersionZero_Returns400Validation(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	// record_version=0 means the client omitted it; service returns 400
	// validation_error, not 409 optimistic_lock_conflict.
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "X", "record_version": 0})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// Scenario CA5-OL-03: correct record_version → 200 with version incremented
func TestPatchPlan_CorrectVersion_Returns200_VersionIncremented(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"display_name": "Correct Version", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 2, decodeMap(t, raw)["record_version"])
}

// Scenario CA5-M-01: malformed JSON → 400
func TestPatchPlan_MalformedJSON_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	req, err := http.NewRequest(http.MethodPatch, env.baseURL+"/api/v1/operator/plans/pro",
		bytes.NewBufferString(`{bad json`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	operatorHeaders(req)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	raw, _ := io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, string(raw))
}

// Scenario CA5-M-02: empty body → 400 no_mutable_field
func TestPatchPlan_EmptyBody_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "NO_MUTABLE_FIELD", decodeMap(t, raw)["errorCode"])
}

// Scenario CA5-CT-01: Content-Type: text/plain → 415
func TestPatchPlan_WrongContentType_Returns415(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	req, err := http.NewRequest(http.MethodPatch, env.baseURL+"/api/v1/operator/plans/pro",
		bytes.NewBufferString(`{"display_name":"X","record_version":1}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "text/plain")
	operatorHeaders(req)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	raw, _ := io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusUnsupportedMediaType, resp.StatusCode, string(raw))
}

// Scenario CA5-NOEVT-01: no outbox_events table after plan patch
func TestPatchPlan_NoOutboxEventsEmitted(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "No Events Plan", "record_version": 1}) //nolint:errcheck

	var exists bool
	err := env.rawPool.QueryRow(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM information_schema.tables
         WHERE table_schema='public' AND table_name='outbox_events')`).Scan(&exists)
	require.NoError(t, err)
	assert.False(t, exists, "outbox_events must not exist — catalog-admin has no outbox (LLD §7)")
}

// Scenario CA5-BL-02 / CROSS-CA-04: after PATCH, GET /operator/plans reflects updated value
func TestPatchPlan_CacheInvalidated_ListReflectsUpdate(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"display_name": "Cache Busted", "record_version": 1}) //nolint:errcheck

	_, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", operatorHeaders, nil)
	assert.Contains(t, string(raw), "Cache Busted", "updated plan must be visible in subsequent list")
}

// Scenario CA5-CON-01: concurrent PATCHes with same version → one 200, one 409
func TestPatchPlan_ConcurrentSameVersion_ExactlyOneWins(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	results := make([]int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			status, _ := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
				map[string]any{"display_name": "Concurrent", "record_version": 1})
			results[idx] = status
		}(i)
	}
	wg.Wait()

	okCount, conflictCount := 0, 0
	for _, s := range results {
		switch s {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		}
	}
	assert.Equal(t, 1, okCount, "exactly one goroutine must win the optimistic lock")
	assert.Equal(t, 1, conflictCount, "exactly one goroutine must receive 409 optimistic_lock_conflict")
}

// Scenario CA-BL-02: record_version missing from plan PATCH body → decoded as 0 → 409 (not 400)
func TestPatchPlan_MissingRecordVersion_Returns400Validation(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	// Omitting record_version → 0 from JSON binding → 400 validation_error.
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "No Version"}) // record_version absent → 0
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// CAT-D15: audit_query_window_days is readable on CAT-I2 (Audit Log's read
// path), editable through CAT-5, and must be >= 1.
func TestPlans_AuditQueryWindowDays_ReadOnInternalAndPatchable(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var internal struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &internal))
	got := map[string]float64{}
	for _, p := range internal.Plans {
		got[p["code"].(string)] = p["audit_query_window_days"].(float64)
	}
	assert.Equal(t, map[string]float64{"starter": 365, "pro": 1095, "enterprise": 2555}, got)

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"audit_query_window_days": 1825, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, float64(1825), decodeMap(t, raw)["audit_query_window_days"])

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"audit_query_window_days": 0, "record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// ═════════════════════════════════════════════════════════════════════════
// CD-41 — model_tier catalog grant
// ═════════════════════════════════════════════════════════════════════════

// CD-41: CAT-I2 returns model_tier for all three plans with seeded values.
func TestPlans_ModelTier_SeededValuesOnInternalRead(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	tiers := map[string]string{}
	for _, p := range body.Plans {
		tiers[p["code"].(string)] = p["model_tier"].(string)
	}
	assert.Equal(t, map[string]string{
		"starter":    "basic",
		"pro":        "standard",
		"enterprise": "premium",
	}, tiers, "CD-41 seed values: starter→basic, pro→standard, enterprise→premium (pending Product confirmation)")
}

// CD-41: CAT-5 accepts valid model_tier values and publishes PlanCatalogChanged.
func TestPatchPlan_ModelTier_ValidValues_Returns200(t *testing.T) {
	for _, tier := range []string{"basic", "standard", "premium"} {
		tier := tier
		t.Run(tier, func(t *testing.T) {
			t.Parallel()
			env := newE2EEnv(t)
			status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
				map[string]any{"model_tier": tier, "record_version": 1})
			require.Equal(t, http.StatusOK, status, string(raw))
			assert.Equal(t, tier, decodeMap(t, raw)["model_tier"])
		})
	}
}

// CD-41: CAT-5 rejects an invalid model_tier value with 400 validation_error.
func TestPatchPlan_ModelTier_InvalidValue_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"model_tier": "gold", "record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// CD-41: CAT-5 rejects null model_tier with 400 validation_error (column is NOT NULL).
func TestPatchPlan_ModelTier_Null_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"model_tier": nil, "record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// CD-41: CAT-4 GET /operator/plans returns model_tier for each plan.
func TestListPlans_ModelTierPresentOnOperatorRead(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	for _, p := range body.Items {
		tier, ok := p["model_tier"]
		assert.True(t, ok, "plan %v missing model_tier field", p["code"])
		assert.NotEmpty(t, tier)
	}
}

// ═════════════════════════════════════════════════════════════════════════
// CD-28 — dedicated_workflow_queue feature_set grant (Enterprise only)
// ═════════════════════════════════════════════════════════════════════════

// CD-28: CAT-I2 shows dedicated_workflow_queue=true in enterprise feature_set;
// starter and pro must not contain the key.
func TestPlans_DedicatedWorkflowQueue_EnterpriseOnly(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))

	featureSets := map[string]map[string]any{}
	for _, p := range body.Plans {
		code := p["code"].(string)
		fs, _ := p["feature_set"].(map[string]any)
		featureSets[code] = fs
	}

	assert.Equal(t, true, featureSets["enterprise"]["dedicated_workflow_queue"],
		"enterprise must have dedicated_workflow_queue=true (CD-28)")
	_, starterHas := featureSets["starter"]["dedicated_workflow_queue"]
	assert.False(t, starterHas, "starter must not have dedicated_workflow_queue (CD-28)")
	_, proHas := featureSets["pro"]["dedicated_workflow_queue"]
	assert.False(t, proHas, "pro must not have dedicated_workflow_queue (CD-28)")
}

// CD-28: CAT-5 can add/remove dedicated_workflow_queue like other feature_set entries.
func TestPatchPlan_DedicatedWorkflowQueue_AddAndRemove(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// Add to starter (absent by default)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"feature_set": map[string]any{"dedicated_workflow_queue": true}, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	fs, _ := decodeMap(t, raw)["feature_set"].(map[string]any)
	assert.Equal(t, true, fs["dedicated_workflow_queue"])

	// Remove it by setting feature_set without the key
	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"feature_set": map[string]any{}, "record_version": 2})
	require.Equal(t, http.StatusOK, status, string(raw))
	fs2, _ := decodeMap(t, raw)["feature_set"].(map[string]any)
	_, stillHas := fs2["dedicated_workflow_queue"]
	assert.False(t, stillHas, "dedicated_workflow_queue must be absent after removal")
}

// CD-45: feature_set keys containing "." (dotted rollout-style names) are rejected.
func TestPatchPlan_FeatureSetDottedKey_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"feature_set": map[string]any{"llm.refiner.enabled": true}, "record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "INVALID_FEATURE_VALUE", decodeMap(t, raw)["errorCode"])
}

// ═════════════════════════════════════════════════════════════════════════
// CAT-5a — PATCH /api/v1/operator/plans/:code/trial-profiles/:profile
// ═════════════════════════════════════════════════════════════════════════

// CA5a-A-01: no identity headers → 401
func TestPatchTrialProfile_NoIdentityHeaders_Returns401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", nil,
		map[string]any{"workflow_template_limit": 5, "record_version": 1})
	assert.Equal(t, http.StatusUnauthorized, status, string(raw))
}

// CA5a-A-02: tenant_admin role → 403
func TestPatchTrialProfile_TenantAdminRole_Returns403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", publicHeaders,
		map[string]any{"workflow_template_limit": 5, "record_version": 1})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

// CA5a-H-01: set workflow_template_limit → 200 with updated value and bumped record_version
func TestPatchTrialProfile_SetWorkflowLimit_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	// Send 7, which differs from the ENT-D6 seed value of 3, so the touch
	// trigger fires and record_version increments to 2.
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 7, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.EqualValues(t, 7, body["workflow_template_limit"])
	assert.EqualValues(t, 2, body["record_version"])
}

// CA5a-H-02: null limit means "inherit plan value", not unlimited (different from plans table)
func TestPatchTrialProfile_NullLimit_MeansInherit(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	// Set a value first, then revert to null (inherit).
	status, _ := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"workflow_template_limit": 10, "record_version": 1})
	require.Equal(t, http.StatusOK, status)

	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"workflow_template_limit": nil, "record_version": 2})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Nil(t, decodeMap(t, raw)["workflow_template_limit"],
		"null means inherit plan value — not unlimited")
}

// CA5a-H-03: null api_rate_limit_rps is valid (inherit plan RPS)
func TestPatchTrialProfile_NullRPS_InheritsPlanValue(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/enterprise/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"api_rate_limit_rps": nil, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Nil(t, decodeMap(t, raw)["api_rate_limit_rps"],
		"null api_rate_limit_rps is accepted and means inherit plan value")
}

// CA5a-H-04: all five limit fields patched together → 200
func TestPatchTrialProfile_AllFields_Returns200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{
			"workflow_template_limit":    2,
			"tender_limit":               5,
			"llm_token_quota_monthly":    100_000,
			"api_request_budget_monthly": 50_000,
			"api_rate_limit_rps":         20,
			"record_version":             1,
		})
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.EqualValues(t, 2, body["workflow_template_limit"])
	assert.EqualValues(t, 5, body["tender_limit"])
	assert.EqualValues(t, 100_000, body["llm_token_quota_monthly"])
	assert.EqualValues(t, 50_000, body["api_request_budget_monthly"])
	assert.EqualValues(t, 20, body["api_rate_limit_rps"])
}

// CA5a-H-05: CAT-4 list includes trial_profiles in plan response after a patch
func TestListPlans_TrialProfilesIncludedInResponse(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 7, "record_version": 1})
	require.Equal(t, http.StatusOK, status)

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	var starterTrialProfiles map[string]any
	for _, p := range body.Items {
		if p["code"] == "starter" {
			starterTrialProfiles, _ = p["trial_profiles"].(map[string]any)
			break
		}
	}
	require.NotNil(t, starterTrialProfiles, "starter plan must include trial_profiles in list response")
	ts, _ := starterTrialProfiles["trial_specific"].(map[string]any)
	require.NotNil(t, ts, "trial_specific profile must be present in trial_profiles map")
	assert.EqualValues(t, 7, ts["workflow_template_limit"])
}

// CA5a-H-06: CAT-4 single-plan GET includes trial_profiles, matching the list
// item (Entitlements hand-off CAT-1).
func TestGetPlan_TrialProfilesIncludedInResponse(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/starter", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	tps, ok := decodeMap(t, raw)["trial_profiles"].(map[string]any)
	require.True(t, ok, "CAT-4 GET must include trial_profiles: %s", raw)
	ts, ok := tps["trial_specific"].(map[string]any)
	require.True(t, ok, string(raw))
	assert.EqualValues(t, 150_000, ts["llm_token_quota_monthly"])
	assert.EqualValues(t, 3, ts["workflow_template_limit"])
	assert.EqualValues(t, 1, ts["record_version"])
	_, ok = tps["reduced_plan"].(map[string]any)
	assert.True(t, ok, "reduced_plan must be present")
}

// CA5a-NF-01: unknown plan code → 404
func TestPatchTrialProfile_UnknownPlanCode_Returns404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/BOGUS/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 5, "record_version": 1})
	assert.Equal(t, http.StatusNotFound, status)
}

// CA5a-NF-02: full_plan profile → 404 (Entitlements reads plans directly, CD-51)
func TestPatchTrialProfile_FullPlan_Returns404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/full_plan", operatorHeaders,
		map[string]any{"workflow_template_limit": 5, "record_version": 1})
	assert.Equal(t, http.StatusNotFound, status, string(raw))
}

// CA5a-V-01: unknown profile name → 400 validation_error
func TestPatchTrialProfile_UnknownProfile_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/custom", operatorHeaders,
		map[string]any{"workflow_template_limit": 5, "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// CA5a-V-02: no mutable fields → 400 no_mutable_field
func TestPatchTrialProfile_NoMutableFields_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"record_version": 1})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "NO_MUTABLE_FIELD", decodeMap(t, raw)["errorCode"])
}

// CA5a-V-03: workflow_template_limit < 0 → 400
func TestPatchTrialProfile_NegativeWorkflowLimit_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": -1, "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// CA5a-V-04: llm_token_quota_monthly=0 → 400 (must be > 0 when set)
func TestPatchTrialProfile_ZeroLLMQuota_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"llm_token_quota_monthly": 0, "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// CA5a-V-05: api_request_budget_monthly < 0 → 400
func TestPatchTrialProfile_NegativeAPIBudget_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/enterprise/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"api_request_budget_monthly": -1, "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// CA5a-V-06: api_rate_limit_rps=0 → 400 (zero is not a valid cap when present)
func TestPatchTrialProfile_ZeroRPS_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"api_rate_limit_rps": 0, "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// CA5a-OL-01: record_version=0 → 400 validation_error
func TestPatchTrialProfile_VersionZero_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 5, "record_version": 0})
	require.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

// CA5a-OL-02: stale record_version → 409 optimistic_lock_conflict
func TestPatchTrialProfile_StaleVersion_Returns409(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 5, "record_version": 99})
	assert.Equal(t, http.StatusConflict, status, string(raw))
	// The profile row's own current version, top-level (OP-FE-Q10).
	assert.EqualValues(t, 1, decodeMap(t, raw)["record_version"], string(raw))
}

// CAT-5: the 409 carries the plan row's current record_version (OP-FE-Q10).
func TestPatchPlan_StaleVersion_409CarriesCurrentRecordVersion(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "X", "record_version": 99})
	require.Equal(t, http.StatusConflict, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "OPTIMISTIC_LOCK_CONFLICT", body["errorCode"])
	assert.EqualValues(t, 1, body["record_version"], string(raw))
}

// CA5a-OL-03: two sequential PATCHes with bumped record_version → both 200
func TestPatchTrialProfile_TwoConsecutivePatches_BothSucceed(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"workflow_template_limit": 2, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 2, decodeMap(t, raw)["record_version"])

	// Send 15, not 10 — seed has tender_limit=10 for starter/reduced_plan; sending
	// the same value would be a no-op and the touch trigger would not fire.
	status, raw = doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"tender_limit": 15, "record_version": 2})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 3, decodeMap(t, raw)["record_version"])
}

// CA5a-CON-01: concurrent PATCHes with same version → one 200, one 409
func TestPatchTrialProfile_ConcurrentSameVersion_ExactlyOneWins(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	results := make([]int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			status, _ := doJSON(t, env, http.MethodPatch,
				"/api/v1/operator/plans/enterprise/trial-profiles/trial_specific", operatorHeaders,
				map[string]any{"workflow_template_limit": 5, "record_version": 1})
			results[idx] = status
		}(i)
	}
	wg.Wait()

	okCount, conflictCount := 0, 0
	for _, s := range results {
		switch s {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		}
	}
	assert.Equal(t, 1, okCount, "exactly one goroutine must win the optimistic lock")
	assert.Equal(t, 1, conflictCount, "exactly one goroutine must receive 409")
}

// CA5a-BL-01: after PATCH, GET /operator/plans list reflects the updated trial profile
func TestPatchTrialProfile_CacheInvalidated_ListReflectsUpdate(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"tender_limit": 15, "record_version": 1})
	require.Equal(t, http.StatusOK, status)

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans", operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	var proTrialProfiles map[string]any
	for _, p := range body.Items {
		if p["code"] == "pro" {
			proTrialProfiles, _ = p["trial_profiles"].(map[string]any)
			break
		}
	}
	ts, _ := proTrialProfiles["trial_specific"].(map[string]any)
	require.NotNil(t, ts)
	assert.EqualValues(t, 15, ts["tender_limit"],
		"updated trial profile must be visible in list after cache invalidation")
}

// CA5a-AUDIT-01: trial profile patch enqueues an audit entry with the correct entry_type
func TestPatchTrialProfile_AuditEntryEnqueued(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 4, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))

	entries := auditEntries(t, env)
	require.Len(t, entries, 1)
	assert.Equal(t, "config.plan.trial_profile.updated", entries[0]["entry_type"])
	assert.Equal(t, "iam-catalog-admin", entries[0]["source_service"])
	meta, _ := entries[0]["metadata"].(map[string]any)
	require.NotNil(t, meta)
	assert.Equal(t, "starter", meta["plan_code"])
	assert.Equal(t, "trial_specific", meta["profile"])
	changes, _ := meta["changes"].(map[string]any)
	require.NotNil(t, changes)
	wfl, _ := changes["workflow_template_limit"].(map[string]any)
	assert.EqualValues(t, 3, wfl["from"], "workflow_template_limit was 3 (ENT-D6 seed) before patch")
	assert.EqualValues(t, 4, wfl["to"])
}

// CA5a-V-07 through V-11: each limit field uses parseNullableLimit or
// parseNullableLimitInt64 — sending a non-integer non-null value exercises the
// handler-layer parse-error branch for each field independently, since each
// `if parseErr != nil` block is a distinct coverage point.

func TestPatchTrialProfile_NonIntegerWorkflowLimit_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": "not-a-number", "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

func TestPatchTrialProfile_NonIntegerTenderLimit_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"tender_limit": "not-a-number", "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

func TestPatchTrialProfile_NonIntegerLLMQuota_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/pro/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"llm_token_quota_monthly": "not-a-number", "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

func TestPatchTrialProfile_NonIntegerAPIBudget_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/enterprise/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"api_request_budget_monthly": "not-a-number", "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

func TestPatchTrialProfile_NonIntegerRPS_Returns400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		"/api/v1/operator/plans/starter/trial-profiles/reduced_plan", operatorHeaders,
		map[string]any{"api_rate_limit_rps": "not-a-number", "record_version": 1})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// N-Q7 (C-CAT-2): migration 000004 seeds chat_integrations=true on every paid plan.
func TestPlans_ChatIntegrations_AllPlans(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/plans", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Plans []map[string]any `json:"plans"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Len(t, body.Plans, 3)
	for _, p := range body.Plans {
		fs, _ := p["feature_set"].(map[string]any)
		assert.Equal(t, true, fs["chat_integrations"], "plan %v must have chat_integrations=true", p["code"])
	}
}
