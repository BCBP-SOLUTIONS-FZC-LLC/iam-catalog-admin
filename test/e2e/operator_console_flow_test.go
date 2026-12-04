//go:build e2e

package e2e_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listOperatorDepartments(t *testing.T, env *e2eEnv, query string) map[string]map[string]any {
	t.Helper()
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/departments"+query, operatorHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	out := map[string]map[string]any{}
	for _, it := range body.Items {
		out[it["code"].(string)] = it
	}
	return out
}

// The operator console's department flow end to end (O1): list, create, patch
// with the version, stale version 409, retire, list again, delete refused.
func TestOperatorConsole_DepartmentFlow(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	before := listOperatorDepartments(t, env, "")
	require.NotContains(t, before, "console_flow")

	status, raw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "console_flow", "name": "Console Flow"})
	require.Equal(t, http.StatusCreated, status, string(raw))
	id := decodeMap(t, raw)["id"].(string)

	// CAT-1 invalidated the shared cache: CAT-6a sees the row at once.
	listed := listOperatorDepartments(t, env, "")
	require.Contains(t, listed, "console_flow")
	assert.EqualValues(t, 1, listed["console_flow"]["record_version"])

	// Patch with the listed version.
	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"name": "Console Flow 2", "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 2, decodeMap(t, raw)["record_version"])
	assert.Equal(t, "Console Flow 2", listOperatorDepartments(t, env, "")["console_flow"]["name"])

	// Stale version: 409 with the current version as a top-level member.
	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"name": "Stale", "record_version": 1})
	require.Equal(t, http.StatusConflict, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "OPTIMISTIC_LOCK_CONFLICT", body["errorCode"])
	assert.EqualValues(t, 2, body["record_version"])
	assert.Equal(t, "record version conflict (current record_version: 2)", body["detail"])

	// Retire: still listed by CAT-6a (inactive), hidden by active_only, and
	// CAT-6 agrees on the same cache entry.
	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"is_active": false, "record_version": 2})
	require.Equal(t, http.StatusOK, status, string(raw))
	listed = listOperatorDepartments(t, env, "")
	require.Contains(t, listed, "console_flow")
	assert.Equal(t, false, listed["console_flow"]["is_active"])
	assert.EqualValues(t, 3, listed["console_flow"]["record_version"])
	assert.NotContains(t, listOperatorDepartments(t, env, "?active_only=true"), "console_flow")
	status, raw = doJSON(t, env, http.MethodGet, "/api/v1/departments", publicHeaders, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, string(raw), "console_flow")

	// Delete stays refused.
	status, raw = doJSON(t, env, http.MethodDelete, "/api/v1/operator/departments/"+id, operatorHeaders, nil)
	assert.Equal(t, http.StatusMethodNotAllowed, status, string(raw))
	assert.Equal(t, "METHOD_NOT_ALLOWED", decodeMap(t, raw)["errorCode"])
}

// Q12: the seeded system departments cannot be retired or renamed, and the
// operator-role check precedes the 405 on delete.
func TestOperatorConsole_SystemDepartmentRules(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	var sys map[string]any
	for _, d := range listOperatorDepartments(t, env, "") {
		if d["is_system"] == true {
			sys = d
			break
		}
	}
	require.NotNil(t, sys, "seeded system departments exist")
	id := sys["id"].(string)
	v := sys["record_version"]

	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"is_active": false, "record_version": v})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "SYSTEM_DEPARTMENT_CANNOT_BE_RETIRED", decodeMap(t, raw)["errorCode"])

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"name": "Renamed", "record_version": v})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "SYSTEM_NAME_IMMUTABLE", decodeMap(t, raw)["errorCode"])

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+id, operatorHeaders,
		map[string]any{"code": "X", "record_version": v})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "FIELD_IMMUTABLE", decodeMap(t, raw)["errorCode"])

	status, _ = doJSON(t, env, http.MethodDelete, "/api/v1/operator/departments/"+id, publicHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status, "role check runs before the 405")
	status, _ = doJSON(t, env, http.MethodDelete, "/api/v1/operator/departments/"+id, operatorHeaders, nil)
	assert.Equal(t, http.StatusMethodNotAllowed, status)
}

// CAT-5a does not bump the plan's own record_version, and its 409 reports the
// profile row's version while CAT-5's reports the plan's.
func TestOperatorConsole_TrialProfileVersionsAreIndependentOfPlan(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	planVersion := func() float64 {
		status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/plans/pro", operatorHeaders, nil)
		require.Equal(t, http.StatusOK, status, string(raw))
		return decodeMap(t, raw)["record_version"].(float64)
	}
	v0 := planVersion()

	status, raw := doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 11, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.EqualValues(t, 2, decodeMap(t, raw)["record_version"])
	assert.Equal(t, v0, planVersion(), "CAT-5a leaves the plan's record_version alone")

	// Bump the plan only: plan v0+1, profile still 2.
	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "Pro X", "record_version": v0})
	require.Equal(t, http.StatusOK, status, string(raw))

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro/trial-profiles/trial_specific", operatorHeaders,
		map[string]any{"workflow_template_limit": 12, "record_version": 99})
	require.Equal(t, http.StatusConflict, status, string(raw))
	assert.EqualValues(t, 2, decodeMap(t, raw)["record_version"], "profile row's version")

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"display_name": "Pro Y", "record_version": 99})
	require.Equal(t, http.StatusConflict, status, string(raw))
	assert.EqualValues(t, v0+1, decodeMap(t, raw)["record_version"], "plan row's version")
}

// A route that must not exist: no single-department operator read, no
// operator tenant routes (those are Core's).
func TestOperatorConsole_RoutesThatMustNotExist(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/operator/departments/11111111-1111-1111-1111-111111111111", operatorHeaders, nil)
	assert.Equal(t, http.StatusMethodNotAllowed, status)
	status, _ = doJSON(t, env, http.MethodGet, "/api/v1/operator/tenants", operatorHeaders, nil)
	assert.Equal(t, http.StatusNotFound, status)
}

// CAT-6a authorization through the full stack.
func TestOperatorConsole_ListDepartments_Authz(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	for name, h := range map[string]func(*http.Request){"tenant user": publicHeaders, "iam-system": systemHeaders, "commercial-system": commercialSystemHeaders} {
		status, raw := doJSON(t, env, http.MethodGet, "/api/v1/operator/departments", h, nil)
		require.Equal(t, http.StatusForbidden, status, "%s: %s", name, string(raw))
		assert.Equal(t, "INSUFFICIENT_ROLE", decodeMap(t, raw)["errorCode"], name)
	}
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/operator/departments", func(*http.Request) {}, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}
