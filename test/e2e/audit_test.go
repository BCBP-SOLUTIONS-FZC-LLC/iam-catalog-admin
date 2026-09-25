//go:build e2e

package e2e_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CAT-Q7 / CAT-D14 (LLD §7.6.1): every CAT-1/CAT-2/CAT-5 write through the
// real route table leaves one AL-5 entry in pending_audit_entries, recording
// the operator from the gateway's x-user-id; a rejected write leaves none.

func auditEntries(t *testing.T, env *e2eEnv) []map[string]any {
	t.Helper()
	rows, err := env.rawPool.Query(env.ctx, `SELECT entry FROM pending_audit_entries ORDER BY created_at, id`)
	require.NoError(t, err)
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var body []byte
		require.NoError(t, rows.Scan(&body))
		var m map[string]any
		require.NoError(t, json.Unmarshal(body, &m))
		out = append(out, m)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestAudit_OperatorWritesEnqueueEntries(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	operatorActor := map[string]any{"type": "user", "id": "11111111-1111-1111-1111-111111111111"}

	status, raw := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", operatorHeaders,
		map[string]any{"code": "AUD_E2E", "name": "Audit"})
	require.Equal(t, http.StatusCreated, status, string(raw))
	dept := decodeMap(t, raw)

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/departments/"+dept["id"].(string), operatorHeaders,
		map[string]any{"is_active": false, "record_version": dept["record_version"]})
	require.Equal(t, http.StatusOK, status, string(raw))

	status, raw = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/starter", operatorHeaders,
		map[string]any{"trial_duration_days": 14, "record_version": 1})
	require.Equal(t, http.StatusOK, status, string(raw))

	entries := auditEntries(t, env)
	require.Len(t, entries, 3)
	assert.Equal(t, "config.department.created", entries[0]["entry_type"])
	assert.Equal(t, "config.department.updated", entries[1]["entry_type"])
	assert.Equal(t, "config.plan.updated", entries[2]["entry_type"])
	for _, e := range entries {
		assert.Equal(t, operatorActor, e["actor"])
		assert.Equal(t, "iam-catalog-admin", e["source_service"])
		assert.NotEmpty(t, e["trace_id"], "the request's trace id is recorded")
	}
	assert.Equal(t, map[string]any{"is_active": map[string]any{"from": true, "to": false}},
		entries[1]["metadata"].(map[string]any)["changes"])
	assert.Equal(t, map[string]any{"trial_duration_days": map[string]any{"from": float64(30), "to": float64(14)}},
		entries[2]["metadata"].(map[string]any)["changes"])
}

func TestAudit_RejectedWritesEnqueueNothing(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// 403: not an operator.
	status, _ := doJSON(t, env, http.MethodPost, "/api/v1/operator/departments", publicHeaders,
		map[string]any{"code": "AUD_NO", "name": "No"})
	require.Equal(t, http.StatusForbidden, status)
	// 409: stale record_version.
	status, _ = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"sso_enabled": true, "record_version": 99})
	require.Equal(t, http.StatusConflict, status)
	// 400: validation fails before any write.
	status, _ = doJSON(t, env, http.MethodPatch, "/api/v1/operator/plans/pro", operatorHeaders,
		map[string]any{"trial_duration_days": -1, "record_version": 1})
	require.Equal(t, http.StatusBadRequest, status)

	assert.Empty(t, auditEntries(t, env))
}
