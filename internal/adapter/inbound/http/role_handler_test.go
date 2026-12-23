package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newRoleHandlerForTest builds a RoleHandler backed by an in-memory fake repo.
func newRoleHandlerForTest() (*RoleHandler, *fakeRoleRepo) {
	repo := newFakeRoleRepo()
	svc := newTestRoleServiceWithRepo(repo)
	return NewRoleHandler(svc), repo
}

// ── CAT-R1 POST /api/v1/tenants/:id/roles ────────────────────────────────────

func TestRoleHandler_Create_NoRoles_Returns403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RoleCreateRequest{Name: "vp_hr", DisplayName: "VP HR"})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/api/v1/tenants/"+tenantID.String()+"/roles", body, []string{}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_Create_OperatorRoleForbidden_403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RoleCreateRequest{Name: "vp_hr", DisplayName: "VP HR"})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"platform_operator"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_Create_TenantIDMismatch_403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	jwtTenant := uuid.New()
	pathTenant := uuid.New() // different UUID in path
	body, _ := json.Marshal(RoleCreateRequest{Name: "vp_hr", DisplayName: "VP HR"})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"tenant_admin"}, jwtTenant)
	setParams(c, gin.Params{{Key: "id", Value: pathTenant.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_Create_InvalidTenantUUID_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	body, _ := json.Marshal(RoleCreateRequest{Name: "vp_hr", DisplayName: "VP HR"})
	c, w := newTestContext(t, http.MethodPost, "/", body, []string{"tenant_admin"})
	setParams(c, gin.Params{{Key: "id", Value: "not-a-uuid"}})
	h.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_Create_MissingRequiredFields_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body := []byte(`{}`) // name and display_name required
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_Create_MalformedJSON_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", []byte(`{bad json`), []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_Create_InvalidNameFormat_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RoleCreateRequest{Name: "INVALID-NAME", DisplayName: "D"})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "VALIDATION_ERROR", decodeErrorCode(t, w.Body.Bytes()))
}

func TestRoleHandler_Create_ReservedNameMember_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RoleCreateRequest{Name: "member", DisplayName: "Member"})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_Create_Valid_201(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RoleCreateRequest{Name: "vp_finance", DisplayName: "VP Finance", RequiresMFA: true})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	require.Equal(t, http.StatusCreated, w.Code)
	var resp RoleResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "vp_finance", resp.Name)
	assert.Equal(t, "VP Finance", resp.DisplayName)
	assert.True(t, resp.RequiresMFA)
	assert.True(t, resp.IsActive)
	assert.True(t, resp.IsAssignable)
	assert.False(t, resp.IsPlatformDefault)
	assert.NotNil(t, resp.TenantID)
	assert.Equal(t, tenantID, *resp.TenantID)
}

func TestRoleHandler_Create_TenantOwnerAdmitted_201(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RoleCreateRequest{Name: "owner_role", DisplayName: "Owner Role"})
	c, w := newTestContextWithTenantID(t, http.MethodPost, "/", body, []string{"tenant_owner"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.Create(c)
	assert.Equal(t, http.StatusCreated, w.Code)
}

// ── CAT-R2 GET /api/v1/tenants/:id/roles ─────────────────────────────────────

func TestRoleHandler_List_NoRoles_Returns403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	c, w := newTestContextWithTenantID(t, http.MethodGet, "/", nil, []string{}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.List(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_List_InvalidTenantUUID_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"tenant_admin"})
	setParams(c, gin.Params{{Key: "id", Value: "not-a-uuid"}})
	h.List(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_List_ReturnsRolesArray_200(t *testing.T) {
	repo := newFakeRoleRepo()
	// Seed a platform-default role directly into the repo.
	platformID := uuid.New()
	repo.rows[platformID] = domain.Role{
		ID: platformID, Name: "tenant_owner", DisplayName: "Tenant Owner",
		TenantID: nil, IsActive: true, IsAssignable: true,
	}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	tenantID := uuid.New()
	c, w := newTestContextWithTenantID(t, http.MethodGet, "/", nil, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.List(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp RoleListResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Roles, 1)
	assert.Equal(t, "tenant_owner", resp.Roles[0].Name)
	assert.True(t, resp.Roles[0].IsPlatformDefault)
}

func TestRoleHandler_List_ServiceError_500(t *testing.T) {
	repo := newFakeRoleRepo()
	repo.listErr = errors.New("db unavailable")
	h := NewRoleHandler(newTestRoleServiceWithRepo(repo))

	tenantID := uuid.New()
	c, w := newTestContextWithTenantID(t, http.MethodGet, "/", nil, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}})
	h.List(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// ── CAT-R3 PATCH /api/v1/tenants/:id/roles/:role_id ──────────────────────────

func TestRoleHandler_Patch_NoRoles_Returns403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RolePatchRequest{DisplayName: strPtr("X")})
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", body, []string{}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: uuid.New().String()}})
	h.Patch(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_Patch_InvalidRoleUUID_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RolePatchRequest{DisplayName: strPtr("X")})
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: "not-a-uuid"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_Patch_ValidDisplayName_200(t *testing.T) {
	repo := newFakeRoleRepo()
	tenantID := uuid.New()
	roleID := uuid.New()
	repo.rows[roleID] = domain.Role{
		ID: roleID, Name: "patchable", DisplayName: "Original",
		TenantID: &tenantID, IsActive: true, IsAssignable: true,
	}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	body, _ := json.Marshal(RolePatchRequest{DisplayName: strPtr("Updated")})
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: roleID.String()}})
	h.Patch(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp RoleResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "Updated", resp.DisplayName)
}

func TestRoleHandler_Patch_EmptyBody_Returns400(t *testing.T) {
	repo := newFakeRoleRepo()
	tenantID := uuid.New()
	roleID := uuid.New()
	repo.rows[roleID] = domain.Role{
		ID: roleID, Name: "empty_patch", DisplayName: "D",
		TenantID: &tenantID, IsActive: true, IsAssignable: true,
	}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", []byte(`{}`), []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: roleID.String()}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "NO_MUTABLE_FIELD", decodeErrorCode(t, w.Body.Bytes()))
}

func TestRoleHandler_Patch_PlatformDefaultFieldLocked_422(t *testing.T) {
	repo := newFakeRoleRepo()
	roleID := uuid.New()
	repo.rows[roleID] = domain.Role{
		ID: roleID, Name: "director", DisplayName: "Director",
		TenantID: nil, RequiresMFA: true, IsActive: true, IsAssignable: true,
	}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	tenantID := uuid.New()
	mfa := false
	body, _ := json.Marshal(RolePatchRequest{RequiresMFA: &mfa})
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: roleID.String()}})
	h.Patch(c)
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
	assert.Equal(t, "PLATFORM_ROLE_FIELD_LOCKED", decodeErrorCode(t, w.Body.Bytes()))
}

func TestRoleHandler_Patch_RoleNotFound_404(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RolePatchRequest{DisplayName: strPtr("X")})
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: uuid.New().String()}})
	h.Patch(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "ROLE_NOT_FOUND", decodeErrorCode(t, w.Body.Bytes()))
}

func TestRoleHandler_Patch_MalformedJSON_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", []byte(`{bad json`), []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: uuid.New().String()}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_Patch_InvalidTenantUUID_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	body, _ := json.Marshal(RolePatchRequest{DisplayName: strPtr("New Name")})
	c, w := newTestContextWithTenantID(t, http.MethodPatch, "/", body, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: "not-a-uuid"}, {Key: "role_id", Value: uuid.New().String()}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// ── CAT-R4 DELETE /api/v1/tenants/:id/roles/:role_id ─────────────────────────

func TestRoleHandler_DeleteBlocked_Always405(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	tenantID := uuid.New()
	// Even with valid auth, DELETE always returns 405.
	c, w := newTestContextWithTenantID(t, http.MethodDelete, "/", nil, []string{"tenant_admin"}, tenantID)
	setParams(c, gin.Params{{Key: "id", Value: tenantID.String()}, {Key: "role_id", Value: uuid.New().String()}})
	h.DeleteBlocked(c)
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	assert.Equal(t, "METHOD_NOT_ALLOWED", decodeErrorCode(t, w.Body.Bytes()))
}

// ── CAT-I3 GET /api/v1/internal/roles ────────────────────────────────────────

func TestRoleHandler_InternalList_NonSystemForbidden_403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"tenant_admin"})
	h.InternalList(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_InternalList_SystemReturnsRoles_200(t *testing.T) {
	repo := newFakeRoleRepo()
	platformID := uuid.New()
	repo.rows[platformID] = domain.Role{
		ID: platformID, Name: "tenant_owner", DisplayName: "Tenant Owner",
		TenantID: nil, IsActive: true, IsAssignable: true,
	}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"iam-system"})
	h.InternalList(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp InternalRolesResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Roles, 1)
	assert.Equal(t, "tenant_owner", resp.Roles[0].Name)
}

func TestRoleHandler_InternalList_InvalidTenantIDParam_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/?tenant_id=not-a-uuid", nil, []string{"iam-system"})
	h.InternalList(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRoleHandler_InternalList_WithTenantIDParam_200(t *testing.T) {
	repo := newFakeRoleRepo()
	tenantID := uuid.New()
	platformID := uuid.New()
	customID := uuid.New()
	repo.rows[platformID] = domain.Role{ID: platformID, Name: "tenant_owner", DisplayName: "D", TenantID: nil, IsActive: true, IsAssignable: true}
	repo.rows[customID] = domain.Role{ID: customID, Name: "custom_role", DisplayName: "D", TenantID: &tenantID, IsActive: true, IsAssignable: true}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	c, w := newTestContext(t, http.MethodGet, "/?tenant_id="+tenantID.String(), nil, []string{"iam-system"})
	h.InternalList(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp InternalRolesResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Roles, 2) // platform default + custom
}

func TestRoleHandler_InternalList_ServiceError_500(t *testing.T) {
	repo := newFakeRoleRepo()
	repo.listErr = errors.New("db unavailable")
	h := NewRoleHandler(newTestRoleServiceWithRepo(repo))

	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"iam-system"})
	h.InternalList(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// ── CAT-I3 GET /api/v1/internal/roles/:role_id ───────────────────────────────

func TestRoleHandler_InternalGet_NonSystemForbidden_403(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"tenant_admin"})
	setParams(c, gin.Params{{Key: "role_id", Value: uuid.New().String()}})
	h.InternalGet(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoleHandler_InternalGet_Found_200(t *testing.T) {
	repo := newFakeRoleRepo()
	roleID := uuid.New()
	repo.rows[roleID] = domain.Role{
		ID: roleID, Name: "director", DisplayName: "Director",
		TenantID: nil, RequiresMFA: true, IsActive: true, IsAssignable: true,
	}
	svc := newTestRoleServiceWithRepo(repo)
	h := NewRoleHandler(svc)

	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"iam-system"})
	setParams(c, gin.Params{{Key: "role_id", Value: roleID.String()}})
	h.InternalGet(c)
	require.Equal(t, http.StatusOK, w.Code)
	var resp InternalRoleResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, roleID, resp.ID)
	assert.Equal(t, "director", resp.Name)
}

func TestRoleHandler_InternalGet_NotFound_404(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"iam-system"})
	setParams(c, gin.Params{{Key: "role_id", Value: uuid.New().String()}})
	h.InternalGet(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "ROLE_NOT_FOUND", decodeErrorCode(t, w.Body.Bytes()))
}

func TestRoleHandler_InternalGet_InvalidRoleUUID_400(t *testing.T) {
	h, _ := newRoleHandlerForTest()
	c, w := newTestContext(t, http.MethodGet, "/", nil, []string{"iam-system"})
	setParams(c, gin.Params{{Key: "role_id", Value: "bad-uuid"}})
	h.InternalGet(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// ── helpers ───────────────────────────────────────────────────────────────────

func decodeErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	code, _ := m["errorCode"].(string)
	return code
}

func strPtr(s string) *string { return &s }
