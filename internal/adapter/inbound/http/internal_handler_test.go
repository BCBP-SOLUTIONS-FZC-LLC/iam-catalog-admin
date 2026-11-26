package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInternalHandler_Departments_RequiresSystemRole(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/departments", nil, []string{"platform_operator"})
	h.Departments(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestInternalHandler_Departments_CAT_I1(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/departments", nil, []string{"iam-system"})
	h.Departments(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp InternalDepartmentsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.NotEmpty(t, resp.AsOf)
}

func TestInternalHandler_Plans_CAT_I2(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans", nil, []string{"iam-system"})
	h.Plans(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp InternalPlansResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.Plans, 1)
	assert.Equal(t, int64(1), resp.RecordVersions["starter"])
}

func TestInternalHandler_Plans_RequiresSystemRole(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans", nil, []string{"platform_operator"})
	h.Plans(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestInternalHandler_Departments_RepoError(t *testing.T) {
	repo := newFakeDepartmentRepo()
	repo.listErr = errors.New("boom")
	h := NewInternalHandler(newTestDepartmentServiceWithRepo(repo), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/departments", nil, []string{"iam-system"})
	h.Departments(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestInternalHandler_Plans_RepoError(t *testing.T) {
	repo := newFakePlanRepo()
	repo.listErr = errors.New("boom")
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanServiceWithRepo(repo))
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans", nil, []string{"iam-system"})
	h.Plans(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// TestInternalHandler_Departments_WithItems exercises the for-range loop body
// (lines 44-46) by pre-populating the repo with one department.
func TestInternalHandler_Departments_WithItems(t *testing.T) {
	repo := newFakeDepartmentRepo()
	id := uuid.New()
	repo.rows[id] = domain.Department{
		ID: id, Code: "GLOBAL", Name: "Global",
		IsSystem: true, IsActive: true, RecordVersion: 1,
	}
	h := NewInternalHandler(newTestDepartmentServiceWithRepo(repo), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/departments", nil, []string{"iam-system"})
	h.Departments(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp InternalDepartmentsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.Departments, 1)
	assert.Equal(t, "GLOBAL", resp.Departments[0].Code)
}

// ── CAT-I2a — PlanByCode ─────────────────────────────────────────────────────

func TestInternalHandler_PlanByCode_CAT_I2a_IamSystem(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans/starter", nil, []string{"iam-system"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.PlanByCode(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp PlanResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "starter", resp.Code)
}

func TestInternalHandler_PlanByCode_CAT_I2a_CommercialSystem(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans/starter", nil, []string{"commercial-system"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.PlanByCode(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestInternalHandler_PlanByCode_RequiresInternalCaller(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans/starter", nil, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.PlanByCode(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestInternalHandler_PlanByCode_UnknownCode(t *testing.T) {
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans/bogus", nil, []string{"iam-system"})
	setParams(c, gin.Params{{Key: "code", Value: "bogus"}})
	h.PlanByCode(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestInternalHandler_PlanByCode_RepoError(t *testing.T) {
	// Remove the starter row so FindByCode returns ErrPlanNotFound from the repo
	// (the service-layer enum guard passes for "starter", so the error comes from the repo).
	repo := newFakePlanRepo()
	delete(repo.rows, domain.PlanStarter)
	h := NewInternalHandler(newTestDepartmentService(), newTestPlanServiceWithRepo(repo))
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/plans/starter", nil, []string{"iam-system"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.PlanByCode(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// TestInternalHandler_Departments_CAT_I1_WireContract pins the exact JSON wire
// format of the CAT-I1 response against the struct shape that downstream
// consumers (iam-group-mapping, iam-org-membership) decode into (GM-GAP-004).
// It decodes via a consumer-side struct — not InternalDepartmentsResponse — so
// a rename or removal of any consumer-visible JSON field fails this test.
func TestInternalHandler_Departments_CAT_I1_WireContract(t *testing.T) {
	// consumerDept mirrors the struct iam-group-mapping uses to decode CAT-I1
	// department items. Any JSON field rename in DepartmentResponse breaks it.
	type consumerDept struct {
		ID            string `json:"id"`
		Code          string `json:"code"`
		Name          string `json:"name"`
		IsSystem      bool   `json:"is_system"`
		IsActive      bool   `json:"is_active"`
		RecordVersion int64  `json:"record_version"`
	}
	type consumerResponse struct {
		Departments []consumerDept `json:"departments"`
		AsOf        string         `json:"as_of"`
	}

	repo := newFakeDepartmentRepo()
	fixedID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	repo.rows[fixedID] = domain.Department{
		ID: fixedID, Code: "contract-dept", Name: "Contract Department",
		IsSystem: false, IsActive: true, RecordVersion: 3,
	}

	h := NewInternalHandler(newTestDepartmentServiceWithRepo(repo), newTestPlanService())
	c, w := newTestContext(t, http.MethodGet, "/api/v1/internal/departments", nil, []string{"iam-system"})
	h.Departments(c)

	require.Equal(t, http.StatusOK, w.Code)

	var got consumerResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "CAT-I1 response must unmarshal into consumer struct")

	// Top-level envelope
	require.Len(t, got.Departments, 1, "departments array must be present")
	_, err := time.Parse(time.RFC3339, got.AsOf)
	assert.NoError(t, err, "as_of must be a valid RFC3339 timestamp")

	d := got.Departments[0]
	assert.Equal(t, fixedID.String(), d.ID, "id must be a UUID string")
	assert.Equal(t, "contract-dept", d.Code)
	assert.Equal(t, "Contract Department", d.Name)
	assert.False(t, d.IsSystem)
	assert.True(t, d.IsActive)
	assert.Equal(t, int64(3), d.RecordVersion)
}
