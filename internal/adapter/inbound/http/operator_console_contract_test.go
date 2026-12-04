package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
)

// Operator console contract (LLD v1.64): CAT-6a and the machine-readable 409.

func decodeItems(t *testing.T, body []byte) []DepartmentResponse {
	t.Helper()
	var resp struct {
		Items []DepartmentResponse `json:"items"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	return resp.Items
}

func seedOperatorDepts(t *testing.T, h *DepartmentHandler) (activeID, retiredID uuid.UUID) {
	t.Helper()
	for _, d := range []struct{ code, name string }{{"AAA", "Alpha"}, {"BBB", "Beta"}} {
		body, _ := json.Marshal(DepartmentCreateRequest{Code: d.code, Name: d.name})
		c, w := newTestContext(t, http.MethodPost, "/api/v1/operator/departments", body, []string{"platform_operator"})
		h.Create(c)
		require.Equal(t, http.StatusCreated, w.Code)
		var created DepartmentResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
		if d.code == "AAA" {
			activeID = created.ID
		} else {
			retiredID = created.ID
		}
	}
	patch, _ := json.Marshal(map[string]any{"is_active": false, "record_version": 1})
	c, w := newTestContext(t, http.MethodPatch, "/x", patch, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "id", Value: retiredID.String()}})
	h.Patch(c)
	require.Equal(t, http.StatusOK, w.Code)
	return activeID, retiredID
}

func TestDepartmentHandler_OperatorList_IncludesRetiredByDefault(t *testing.T) {
	h, _ := newDepartmentHandlerForTest()
	activeID, retiredID := seedOperatorDepts(t, h)

	c, w := newTestContext(t, http.MethodGet, "/api/v1/operator/departments", nil, []string{"platform_operator"})
	h.OperatorList(c)
	require.Equal(t, http.StatusOK, w.Code)
	items := decodeItems(t, w.Body.Bytes())
	ids := map[uuid.UUID]DepartmentResponse{}
	for _, it := range items {
		ids[it.ID] = it
	}
	require.Contains(t, ids, activeID)
	require.Contains(t, ids, retiredID)
	assert.False(t, ids[retiredID].IsActive)
	assert.EqualValues(t, 2, ids[retiredID].RecordVersion, "record_version is the CAT-2 token")
}

func TestDepartmentHandler_OperatorList_ActiveOnlyValues(t *testing.T) {
	h, _ := newDepartmentHandlerForTest()
	_, retiredID := seedOperatorDepts(t, h)

	for query, wantRetired := range map[string]bool{
		"":                      true,
		"?active_only=true":     false,
		"?active_only=false":    true,
		"?active_only=maybe":    true, // invalid value: not "true", so no filter, same as CAT-6
		"?active_only=TRUE":     true, // exact match only, same as CAT-6
		"?active_only=true&x=1": false,
	} {
		c, w := newTestContext(t, http.MethodGet, "/api/v1/operator/departments"+query, nil, []string{"platform_operator"})
		h.OperatorList(c)
		require.Equal(t, http.StatusOK, w.Code, query)
		found := false
		for _, it := range decodeItems(t, w.Body.Bytes()) {
			found = found || it.ID == retiredID
			if query == "?active_only=true" {
				assert.True(t, it.IsActive)
			}
		}
		assert.Equal(t, wantRetired, found, "query %q", query)
	}
}

func TestDepartmentHandler_OperatorList_EmptyCatalogIsEmptyArray(t *testing.T) {
	h, _ := newDepartmentHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/api/v1/operator/departments", nil, []string{"platform_operator"})
	h.OperatorList(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"items":[]}`, w.Body.String())
}

func TestDepartmentHandler_OperatorList_SameBodyAsCAT6(t *testing.T) {
	h, _ := newDepartmentHandlerForTest()
	seedOperatorDepts(t, h)
	c1, w1 := newTestContext(t, http.MethodGet, "/api/v1/operator/departments", nil, []string{"platform_operator"})
	h.OperatorList(c1)
	c2, w2 := newTestContext(t, http.MethodGet, "/api/v1/departments", nil, nil)
	h.List(c2)
	assert.ElementsMatch(t, decodeItems(t, w1.Body.Bytes()), decodeItems(t, w2.Body.Bytes()))
}

func TestDepartmentHandler_OperatorList_RoleGate(t *testing.T) {
	h, _ := newDepartmentHandlerForTest()
	for name, roles := range map[string][]string{
		"tenant_admin": {"tenant_admin"},
		"no roles":     nil,
	} {
		c, w := newTestContext(t, http.MethodGet, "/api/v1/operator/departments", nil, roles)
		h.OperatorList(c)
		assert.Equal(t, http.StatusForbidden, w.Code, name)
		assert.Contains(t, w.Body.String(), "INSUFFICIENT_ROLE", name)
	}
	// Service identities are refused even with the operator role.
	for name, id := range map[string]uuid.UUID{
		"iam-system":        uuid.Nil,
		"commercial-system": uuid.MustParse(domain.CommercialSystemActorID),
	} {
		c, w := newTestContext(t, http.MethodGet, "/api/v1/operator/departments", nil, []string{"platform_operator"})
		c.Request = c.Request.WithContext(requestctx.WithContext(c.Request.Context(),
			&requestctx.RequestContext{UserID: id, Roles: []string{"platform_operator", name}}))
		h.OperatorList(c)
		assert.Equal(t, http.StatusForbidden, w.Code, name)
	}
}

func TestDepartmentHandler_OperatorList_NoIdentityContext_Returns401(t *testing.T) {
	h, _ := newDepartmentHandlerForTest()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/operator/departments", nil)
	h.OperatorList(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestDepartmentHandler_OperatorList_ServiceError(t *testing.T) {
	repo := newFakeDepartmentRepo()
	repo.listErr = domain.NewError(domain.ErrDBUnavailable, "db down")
	h := NewDepartmentHandler(newTestDepartmentServiceWithRepo(repo))
	c, w := newTestContext(t, http.MethodGet, "/api/v1/operator/departments", nil, []string{"platform_operator"})
	h.OperatorList(c)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

// CAT-6a through the real router and identity middleware.
func TestRouter_OperatorDepartments_Authz(t *testing.T) {
	r := newTestRouter().Handler()
	do := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/operator/departments", nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const user, tenant = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	assert.Equal(t, http.StatusOK, do(map[string]string{"x-user-id": user, "x-tenant-id": tenant, "x-tenant-roles": "platform_operator"}).Code)
	assert.Equal(t, http.StatusForbidden, do(map[string]string{"x-user-id": user, "x-tenant-id": tenant, "x-tenant-roles": "tenant_admin"}).Code, "tenant user")
	assert.Equal(t, http.StatusForbidden, do(map[string]string{"x-user-id": "iam-system", "x-tenant-id": tenant, "x-tenant-roles": "iam-system"}).Code, "iam-system")
	assert.Equal(t, http.StatusForbidden, do(map[string]string{"x-user-id": "commercial-system", "x-tenant-id": tenant, "x-tenant-roles": "commercial-system"}).Code, "commercial-system")
	assert.Equal(t, http.StatusForbidden, do(map[string]string{"x-user-id": "iam-system", "x-tenant-id": tenant, "x-tenant-roles": "platform_operator,iam-system"}).Code, "service identity with operator role")
	assert.Equal(t, http.StatusUnauthorized, do(nil).Code, "missing identity")
	assert.Equal(t, http.StatusUnauthorized, do(map[string]string{"x-tenant-id": tenant, "x-tenant-roles": "platform_operator"}).Code, "missing user id")
}

// A route that must not exist: there is no single-department operator read.
// The path exists for PATCH/DELETE, so GET is 405 (never 200), and unknown
// operator paths stay 404. This replaces the old "no operator list route" guard.
func TestRouter_OperatorDepartments_NoUnintendedRoutes(t *testing.T) {
	r := newTestRouter().Handler()
	id := uuid.NewString()
	for path, want := range map[string]int{
		"/api/v1/operator/departments/" + id: http.StatusMethodNotAllowed,
		"/api/v1/operator/tenants":           http.StatusNotFound,
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("x-user-id", "11111111-1111-1111-1111-111111111111")
		req.Header.Set("x-tenant-id", "22222222-2222-2222-2222-222222222222")
		req.Header.Set("x-tenant-roles", "platform_operator")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, want, w.Code, path)
	}
}

// ── 409 problem body ─────────────────────────────────────────────────────

func TestDomainToProblem_OptimisticLockConflict_RecordVersionMember(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict").
		WithDetails(map[string]any{"record_version": int64(5)}))
	assert.Equal(t, http.StatusConflict, pe.Status())
	assert.Equal(t, "OPTIMISTIC_LOCK_CONFLICT", pe.ErrorCode())
	assert.EqualValues(t, 5, pe.Extensions["record_version"])
	assert.Equal(t, "record version conflict (current record_version: 5)", pe.Detail, "detail text unchanged")
}

func TestDomainToProblem_OptimisticLockConflict_NoVersionNoMember(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict"))
	assert.Equal(t, "record version conflict", pe.Detail)
	assert.NotContains(t, pe.Extensions, "record_version")
}

// Full wire body for CAT-2, CAT-5 and CAT-5a through the router.
func TestRouter_409_BodyCarriesRecordVersion(t *testing.T) {
	r := newTestRouter().Handler()
	send := func(method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-user-id", "11111111-1111-1111-1111-111111111111")
		req.Header.Set("x-tenant-id", "22222222-2222-2222-2222-222222222222")
		req.Header.Set("x-tenant-roles", "platform_operator")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	_, created := send(http.MethodPost, "/api/v1/operator/departments", `{"code":"OCC1","name":"Occ"}`)
	id := created["id"].(string)

	for name, tc := range map[string]struct{ method, path, body string }{
		"CAT-2":  {http.MethodPatch, "/api/v1/operator/departments/" + id, `{"name":"X","record_version":99}`},
		"CAT-5":  {http.MethodPatch, "/api/v1/operator/plans/starter", `{"display_name":"X","record_version":99}`},
		"CAT-5a": {http.MethodPatch, "/api/v1/operator/plans/starter/trial-profiles/trial_specific", `{"workflow_template_limit":5,"record_version":99}`},
	} {
		status, body := send(tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusConflict, status, name)
		assert.Equal(t, "OPTIMISTIC_LOCK_CONFLICT", body["errorCode"], name)
		assert.EqualValues(t, 1, body["record_version"], name)
		assert.Contains(t, body["detail"], "(current record_version: 1)", name)
	}
}
