package http

import (
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// RoleHandler serves CAT-R1/R2/R3/R4 (tenant-facing) and CAT-I3 (internal).
type RoleHandler struct {
	svc *service.RoleService
}

func NewRoleHandler(svc *service.RoleService) *RoleHandler {
	return &RoleHandler{svc: svc}
}

func roleToResponse(r *domain.Role) RoleResponse {
	return RoleResponse{
		ID:                r.ID,
		Name:              r.Name,
		DisplayName:       r.DisplayName,
		TenantID:          r.TenantID,
		RequiresMFA:       r.RequiresMFA,
		IsActive:          r.IsActive,
		IsAssignable:      r.IsAssignable,
		IsPlatformDefault: r.IsPlatformDefault(),
	}
}

func internalRoleToResponse(r *domain.Role) InternalRoleResponse {
	return InternalRoleResponse{
		ID:           r.ID,
		Name:         r.Name,
		DisplayName:  r.DisplayName,
		TenantID:     r.TenantID,
		RequiresMFA:  r.RequiresMFA,
		IsActive:     r.IsActive,
		IsAssignable: r.IsAssignable,
	}
}

// ── CAT-R1 POST /api/v1/tenants/:id/roles ────────────────────────────────

// Create is CAT-R1 — add a custom role for a tenant.
//
// @Summary      CAT-R1 — Create custom tenant role
// @Tags         tenants
// @Accept       json
// @Produce      json
// @Param        id    path      string              true  "Tenant UUID (must match JWT x-tenant-id)"
// @Param        body  body      RoleCreateRequest   true  "Role to create"
// @Success      201   {object}  RoleResponse
// @Failure      400   "Validation error (invalid name format, reserved name)"
// @Failure      401   "Unauthorized"
// @Failure      403   "Forbidden (wrong role, tenant mismatch, or service identity)"
// @Failure      409   "Conflict (name already used by this tenant or a platform default)"
// @Failure      415   "Unsupported Media Type"
// @Router       /tenants/{id}/roles [post]
func (h *RoleHandler) Create(c *gin.Context) {
	tenantID, err := parseUUIDParam(c, "id")
	if err != nil {
		abortWithError(c, err)
		return
	}
	if err := requireTenantAdminOrOwner(c, tenantID); err != nil {
		abortWithError(c, err)
		return
	}
	var req RoleCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, wrapBindErr(err))
		return
	}
	role, err := h.svc.Create(c.Request.Context(), tenantID, req.Name, req.DisplayName, req.RequiresMFA)
	if err != nil {
		abortWithError(c, err)
		return
	}
	c.JSON(http.StatusCreated, roleToResponse(role))
}

// ── CAT-R2 GET /api/v1/tenants/:id/roles ─────────────────────────────────

// List is CAT-R2 — list platform defaults + this tenant's custom roles.
//
// @Summary      CAT-R2 — List roles for a tenant
// @Tags         tenants
// @Produce      json
// @Param        id  path      string  true  "Tenant UUID (must match JWT x-tenant-id)"
// @Success      200 {object}  RoleListResponse
// @Failure      400 "Invalid tenant UUID"
// @Failure      401 "Unauthorized"
// @Failure      403 "Forbidden (wrong role or tenant mismatch)"
// @Router       /tenants/{id}/roles [get]
func (h *RoleHandler) List(c *gin.Context) {
	tenantID, err := parseUUIDParam(c, "id")
	if err != nil {
		abortWithError(c, err)
		return
	}
	if err := requireTenantAdminOrOwner(c, tenantID); err != nil {
		abortWithError(c, err)
		return
	}
	roles, err := h.svc.List(c.Request.Context(), &tenantID)
	if err != nil {
		abortWithError(c, err)
		return
	}
	items := make([]RoleResponse, len(roles))
	for i := range roles {
		items[i] = roleToResponse(&roles[i])
	}
	c.JSON(http.StatusOK, RoleListResponse{Roles: items})
}

// ── CAT-R3 PATCH /api/v1/tenants/:id/roles/:role_id ──────────────────────

// Patch is CAT-R3 — update display_name, requires_mfa, or is_active.
// Platform default roles may only have display_name changed; requires_mfa
// and is_active are locked (422 platform_role_field_locked).
//
// @Summary      CAT-R3 — Update a role
// @Tags         tenants
// @Accept       json
// @Produce      json
// @Param        id       path      string            true  "Tenant UUID (must match JWT x-tenant-id)"
// @Param        role_id  path      string            true  "Role UUID"
// @Param        body     body      RolePatchRequest  true  "Fields to update (all optional)"
// @Success      200      {object}  RoleResponse
// @Failure      400      "No mutable field or validation error"
// @Failure      401      "Unauthorized"
// @Failure      403      "Forbidden (wrong role or tenant mismatch)"
// @Failure      404      "Role not found"
// @Failure      415      "Unsupported Media Type"
// @Failure      422      "Platform role field locked"
// @Router       /tenants/{id}/roles/{role_id} [patch]
func (h *RoleHandler) Patch(c *gin.Context) {
	tenantID, err := parseUUIDParam(c, "id")
	if err != nil {
		abortWithError(c, err)
		return
	}
	if err := requireTenantAdminOrOwner(c, tenantID); err != nil {
		abortWithError(c, err)
		return
	}
	roleID, err := parseUUIDParam(c, "role_id")
	if err != nil {
		abortWithError(c, err)
		return
	}
	var req RolePatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, wrapBindErr(err))
		return
	}
	patch := &domain.RolePatch{
		DisplayName: req.DisplayName,
		RequiresMFA: req.RequiresMFA,
		IsActive:    req.IsActive,
	}
	role, err := h.svc.Patch(c.Request.Context(), tenantID, roleID, patch)
	if err != nil {
		abortWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, roleToResponse(role))
}

// ── CAT-R4 DELETE /api/v1/tenants/:id/roles/:role_id ─────────────────────

// DeleteBlocked is CAT-R4 — always 405; retire roles via CAT-R3 is_active=false.
//
// @Summary      CAT-R4 — Delete role (always 405)
// @Tags         tenants
// @Param        id       path  string  true  "Tenant UUID"
// @Param        role_id  path  string  true  "Role UUID"
// @Failure      405      "Method Not Allowed — use PATCH is_active=false to retire"
// @Router       /tenants/{id}/roles/{role_id} [delete]
func (h *RoleHandler) DeleteBlocked(c *gin.Context) {
	abortWithError(c, h.svc.DeleteBlocked())
}

// ── CAT-I3 GET /api/v1/internal/roles ────────────────────────────────────

// InternalList is CAT-I3 list — mesh-only bulk roles read.
//
// @Summary      CAT-I3 — Bulk roles read (mesh-only)
// @Tags         internal
// @Produce      json
// @Param        tenant_id  query     string  false  "Tenant UUID — returns platform defaults + this tenant's custom roles; omit for platform defaults only"
// @Success      200        {object}  InternalRolesResponse
// @Failure      400        "Invalid tenant_id query parameter"
// @Failure      401        "Unauthorized"
// @Failure      403        "Forbidden — iam-system required"
// @Router       /internal/roles [get]
func (h *RoleHandler) InternalList(c *gin.Context) {
	if err := requireSystem(c); err != nil {
		abortWithError(c, err)
		return
	}
	var tenantID *uuid.UUID
	if tidStr := c.Query("tenant_id"); tidStr != "" {
		tid, err := uuid.Parse(tidStr)
		if err != nil {
			abortWithError(c, domain.NewError(domain.ErrValidation, "tenant_id query parameter is not a valid UUID").
				WithDetails(map[string]any{"field": "tenant_id"}))
			return
		}
		tenantID = &tid
	}
	roles, err := h.svc.List(c.Request.Context(), tenantID)
	if err != nil {
		abortWithError(c, err)
		return
	}
	items := make([]InternalRoleResponse, len(roles))
	for i := range roles {
		items[i] = internalRoleToResponse(&roles[i])
	}
	c.JSON(http.StatusOK, InternalRolesResponse{Roles: items})
}

// ── CAT-I3 GET /api/v1/internal/roles/:role_id ───────────────────────────

// InternalGet is CAT-I3 single — mesh-only single role read by UUID.
//
// @Summary      CAT-I3 — Single role read (mesh-only)
// @Tags         internal
// @Produce      json
// @Param        role_id  path      string  true  "Role UUID"
// @Success      200      {object}  InternalRoleResponse
// @Failure      400      "Invalid role UUID"
// @Failure      401      "Unauthorized"
// @Failure      403      "Forbidden — iam-system required"
// @Failure      404      "Role not found"
// @Router       /internal/roles/{role_id} [get]
func (h *RoleHandler) InternalGet(c *gin.Context) {
	if err := requireSystem(c); err != nil {
		abortWithError(c, err)
		return
	}
	roleID, err := parseUUIDParam(c, "role_id")
	if err != nil {
		abortWithError(c, err)
		return
	}
	role, err := h.svc.Get(c.Request.Context(), roleID)
	if err != nil {
		abortWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, internalRoleToResponse(role))
}
