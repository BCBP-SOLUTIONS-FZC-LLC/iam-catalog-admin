//go:build e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// e2eTenantID matches the x-tenant-id that publicHeaders /
// tenantAdminHeadersForTenant set, so path/:id == JWT tenant.
const e2eTenantID = "22222222-2222-2222-2222-222222222222"

func roleBasePath(tenantID string) string {
	return fmt.Sprintf("/api/v1/tenants/%s/roles", tenantID)
}

func rolePath(tenantID, roleID string) string {
	return fmt.Sprintf("/api/v1/tenants/%s/roles/%s", tenantID, roleID)
}

// findRoleIDByName extracts a role UUID from a /roles list response body.
func findRoleIDByName(t *testing.T, raw []byte, name string) string {
	t.Helper()
	var resp struct {
		Roles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(raw, &resp))
	for _, r := range resp.Roles {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("role %q not found in response %s", name, string(raw))
	return ""
}

// ═══════════════════════════════════════════════════════════════════════════
// CAT-R1 — POST /api/v1/tenants/:id/roles
// ═══════════════════════════════════════════════════════════════════════════

func TestRoleCatalog_Create_NoHeaders_401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID), nil,
		map[string]any{"name": "vp_hr", "display_name": "VP HR"})
	assert.Equal(t, http.StatusUnauthorized, status)
}

func TestRoleCatalog_Create_OperatorRoleForbidden_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID), operatorHeaders,
		map[string]any{"name": "vp_hr", "display_name": "VP HR"})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

func TestRoleCatalog_Create_TenantIDMismatch_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	otherTenant := "33333333-3333-3333-3333-333333333333"
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(otherTenant),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "vp_hr", "display_name": "VP HR"})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
}

func TestRoleCatalog_Create_TenantOwnerAdmitted_201(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantOwnerHeadersForTenant(e2eTenantID),
		map[string]any{"name": "owner_created_role", "display_name": "Owner Created", "requires_mfa": false})
	assert.Equal(t, http.StatusCreated, status, string(raw))
}

func TestRoleCatalog_Create_MissingName_400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"display_name": "No Name"})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

func TestRoleCatalog_Create_InvalidNameFormat_400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	for _, badName := range []string{"Bad-Name", "UPPER", "has space", "has-dash"} {
		status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
			tenantAdminHeadersForTenant(e2eTenantID),
			map[string]any{"name": badName, "display_name": "Display"})
		assert.Equal(t, http.StatusBadRequest, status, "name=%q: %s", badName, string(raw))
	}
}

func TestRoleCatalog_Create_ReservedNameMember_400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "member", "display_name": "Member"})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

func TestRoleCatalog_Create_Valid_201(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "vp_finance", "display_name": "VP Finance", "requires_mfa": true})
	require.Equal(t, http.StatusCreated, status, string(raw))

	body := decodeMap(t, raw)
	assert.Equal(t, "vp_finance", body["name"])
	assert.Equal(t, "VP Finance", body["display_name"])
	assert.Equal(t, true, body["requires_mfa"])
	assert.Equal(t, true, body["is_active"])
	assert.Equal(t, true, body["is_assignable"])
	assert.Equal(t, false, body["is_platform_default"])
	assert.Equal(t, e2eTenantID, body["tenant_id"])
	assert.NotEmpty(t, body["id"])
}

func TestRoleCatalog_Create_RequiresMFADefaultsFalse(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "no_mfa_role", "display_name": "No MFA"})
	require.Equal(t, http.StatusCreated, status, string(raw))
	assert.Equal(t, false, decodeMap(t, raw)["requires_mfa"])
}

func TestRoleCatalog_Create_DuplicateNameSameTenant_409(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	body := map[string]any{"name": "dup_role_e2e", "display_name": "Dup"}
	status, _ := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID), tenantAdminHeadersForTenant(e2eTenantID), body)
	require.Equal(t, http.StatusCreated, status)

	status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID), tenantAdminHeadersForTenant(e2eTenantID), body)
	assert.Equal(t, http.StatusConflict, status, string(raw))
}

func TestRoleCatalog_Create_ConflictsWithPlatformDefault_409(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	for _, platformName := range []string{"tenant_owner", "tenant_admin", "director"} {
		status, raw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
			tenantAdminHeadersForTenant(e2eTenantID),
			map[string]any{"name": platformName, "display_name": "Conflict"})
		assert.Equal(t, http.StatusConflict, status, "platform name %q: %s", platformName, string(raw))
	}
}

func TestRoleCatalog_Create_InvalidTenantUUID_400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPost, "/api/v1/tenants/not-a-uuid/roles",
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "valid_name", "display_name": "D"})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
}

// ═══════════════════════════════════════════════════════════════════════════
// CAT-R2 — GET /api/v1/tenants/:id/roles
// ═══════════════════════════════════════════════════════════════════════════

func TestRoleCatalog_List_NoHeaders_401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID), nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}

func TestRoleCatalog_List_OperatorForbidden_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID), operatorHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status)
}

func TestRoleCatalog_List_TenantIDMismatch_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	otherTenant := "44444444-4444-4444-4444-444444444444"
	status, _ := doJSON(t, env, http.MethodGet, roleBasePath(otherTenant),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	assert.Equal(t, http.StatusForbidden, status)
}

func TestRoleCatalog_List_ReturnsPlatformDefaultsPlusCustom_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	status, _ := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "list_test_role", "display_name": "List Test Role"})
	require.Equal(t, http.StatusCreated, status)

	status, raw := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	require.Equal(t, http.StatusOK, status, string(raw))

	var resp struct {
		Roles []map[string]any `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(raw, &resp))
	assert.GreaterOrEqual(t, len(resp.Roles), 7)

	nameSet := make(map[string]bool)
	for _, r := range resp.Roles {
		nameSet[r["name"].(string)] = true
	}
	for _, def := range []string{"tenant_owner", "tenant_admin", "director", "member"} {
		assert.True(t, nameSet[def], "platform default %q must be present", def)
	}
	assert.True(t, nameSet["list_test_role"])
}

func TestRoleCatalog_List_MemberIsNotAssignable(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	require.Equal(t, http.StatusOK, status)

	var resp struct {
		Roles []map[string]any `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(raw, &resp))
	for _, r := range resp.Roles {
		if r["name"] == "member" {
			assert.Equal(t, false, r["is_assignable"])
			assert.Equal(t, true, r["is_platform_default"])
			return
		}
	}
	t.Fatal("member role not found in list")
}

// ═══════════════════════════════════════════════════════════════════════════
// CAT-R3 — PATCH /api/v1/tenants/:id/roles/:role_id
// ═══════════════════════════════════════════════════════════════════════════

func TestRoleCatalog_Patch_NoHeaders_401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, "11111111-1111-1111-1111-111111111111"), nil,
		map[string]any{"display_name": "X"})
	assert.Equal(t, http.StatusUnauthorized, status)
}

func TestRoleCatalog_Patch_TenantIDMismatch_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	otherTenant := "55555555-5555-5555-5555-555555555555"
	status, _ := doJSON(t, env, http.MethodPatch,
		rolePath(otherTenant, "11111111-1111-1111-1111-111111111111"),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"display_name": "X"})
	assert.Equal(t, http.StatusForbidden, status)
}

func TestRoleCatalog_Patch_UpdateDisplayName_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	createStatus, createRaw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "patchme", "display_name": "Original"})
	require.Equal(t, http.StatusCreated, createStatus)
	roleID := decodeMap(t, createRaw)["id"].(string)

	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, roleID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"display_name": "Updated Display"})
	require.Equal(t, http.StatusOK, status, string(raw))
	body := decodeMap(t, raw)
	assert.Equal(t, "Updated Display", body["display_name"])
	assert.Equal(t, "patchme", body["name"])
}

func TestRoleCatalog_Patch_RetireRole_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	createStatus, createRaw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "retire_role", "display_name": "Retire Role"})
	require.Equal(t, http.StatusCreated, createStatus)
	roleID := decodeMap(t, createRaw)["id"].(string)

	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, roleID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"is_active": false})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, false, decodeMap(t, raw)["is_active"])
}

func TestRoleCatalog_Patch_PlatformDefaultRequiresMFALocked_422(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, listRaw := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	directorID := findRoleIDByName(t, listRaw, "director")

	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, directorID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"requires_mfa": false})
	require.Equal(t, http.StatusUnprocessableEntity, status, string(raw))
	assert.Equal(t, "PLATFORM_ROLE_FIELD_LOCKED", decodeMap(t, raw)["errorCode"])
}

func TestRoleCatalog_Patch_PlatformDefaultIsActiveLocked_422(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, listRaw := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	tenantAdminID := findRoleIDByName(t, listRaw, "tenant_admin")

	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, tenantAdminID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"is_active": false})
	require.Equal(t, http.StatusUnprocessableEntity, status, string(raw))
	assert.Equal(t, "PLATFORM_ROLE_FIELD_LOCKED", decodeMap(t, raw)["errorCode"])
}

func TestRoleCatalog_Patch_PlatformDefaultDisplayNameAllowed_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, listRaw := doJSON(t, env, http.MethodGet, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	directorID := findRoleIDByName(t, listRaw, "director")

	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, directorID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"display_name": "Lead Director"})
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, "Lead Director", decodeMap(t, raw)["display_name"])
}

func TestRoleCatalog_Patch_RoleNotFound_404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"display_name": "X"})
	assert.Equal(t, http.StatusNotFound, status, string(raw))
	assert.Equal(t, "ROLE_NOT_FOUND", decodeMap(t, raw)["errorCode"])
}

func TestRoleCatalog_Patch_NoMutableField_400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	createStatus, createRaw := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "empty_patch_role", "display_name": "Empty Patch"})
	require.Equal(t, http.StatusCreated, createStatus)
	roleID := decodeMap(t, createRaw)["id"].(string)

	status, raw := doJSON(t, env, http.MethodPatch,
		rolePath(e2eTenantID, roleID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "NO_MUTABLE_FIELD", decodeMap(t, raw)["errorCode"])
}

// ═══════════════════════════════════════════════════════════════════════════
// CAT-R4 — DELETE /api/v1/tenants/:id/roles/:role_id
// ═══════════════════════════════════════════════════════════════════════════

func TestRoleCatalog_Delete_Always405(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodDelete,
		rolePath(e2eTenantID, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"),
		tenantAdminHeadersForTenant(e2eTenantID), nil)
	assert.Equal(t, http.StatusMethodNotAllowed, status, string(raw))
	assert.Equal(t, "METHOD_NOT_ALLOWED", decodeMap(t, raw)["errorCode"])
}

// ═══════════════════════════════════════════════════════════════════════════
// CAT-I3 — GET /api/v1/internal/roles  &  GET /api/v1/internal/roles/:role_id
// ═══════════════════════════════════════════════════════════════════════════

func TestRoleCatalog_InternalList_NoHeaders_401(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/internal/roles", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}

func TestRoleCatalog_InternalList_TenantAdminForbidden_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/internal/roles", publicHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status)
}

func TestRoleCatalog_InternalList_CommercialSystemForbidden_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet, "/api/v1/internal/roles", commercialSystemHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status)
}

func TestRoleCatalog_InternalList_SystemCallerAllDefaults_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet, "/api/v1/internal/roles", systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))

	var resp struct {
		Roles []map[string]any `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(raw, &resp))
	assert.GreaterOrEqual(t, len(resp.Roles), 6)
}

func TestRoleCatalog_InternalList_WithTenantID_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	createStatus, _ := doJSON(t, env, http.MethodPost, roleBasePath(e2eTenantID),
		tenantAdminHeadersForTenant(e2eTenantID),
		map[string]any{"name": "internal_list_role", "display_name": "Internal List Role"})
	require.Equal(t, http.StatusCreated, createStatus)

	status, raw := doJSON(t, env, http.MethodGet,
		"/api/v1/internal/roles?tenant_id="+e2eTenantID, systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))

	var resp struct {
		Roles []map[string]any `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(raw, &resp))
	nameSet := make(map[string]bool)
	for _, r := range resp.Roles {
		nameSet[r["name"].(string)] = true
	}
	assert.True(t, nameSet["internal_list_role"])
	assert.True(t, nameSet["tenant_owner"])
}

func TestRoleCatalog_InternalList_InvalidTenantIDParam_400(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet,
		"/api/v1/internal/roles?tenant_id=not-a-uuid", systemHeaders, nil)
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Equal(t, "VALIDATION_ERROR", decodeMap(t, raw)["errorCode"])
}

func TestRoleCatalog_InternalGet_Found_200(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, listRaw := doJSON(t, env, http.MethodGet, "/api/v1/internal/roles", systemHeaders, nil)
	roleID := findRoleIDByName(t, listRaw, "director")

	status, raw := doJSON(t, env, http.MethodGet,
		"/api/v1/internal/roles/"+roleID, systemHeaders, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	assert.Equal(t, roleID, decodeMap(t, raw)["id"])
	assert.Equal(t, "director", decodeMap(t, raw)["name"])
}

func TestRoleCatalog_InternalGet_NotFound_404(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, raw := doJSON(t, env, http.MethodGet,
		"/api/v1/internal/roles/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", systemHeaders, nil)
	assert.Equal(t, http.StatusNotFound, status, string(raw))
	assert.Equal(t, "ROLE_NOT_FOUND", decodeMap(t, raw)["errorCode"])
}

func TestRoleCatalog_InternalGet_MemberIsNotAssignable(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, listRaw := doJSON(t, env, http.MethodGet, "/api/v1/internal/roles", systemHeaders, nil)
	memberID := findRoleIDByName(t, listRaw, "member")

	status, raw := doJSON(t, env, http.MethodGet,
		"/api/v1/internal/roles/"+memberID, systemHeaders, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, false, decodeMap(t, raw)["is_assignable"])
}

func TestRoleCatalog_InternalGet_TenantAdminForbidden_403(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	status, _ := doJSON(t, env, http.MethodGet,
		"/api/v1/internal/roles/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", publicHeaders, nil)
	assert.Equal(t, http.StatusForbidden, status)
}
