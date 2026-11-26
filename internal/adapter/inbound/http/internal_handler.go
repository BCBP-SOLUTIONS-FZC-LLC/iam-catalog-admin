package http

import (
	"net/http"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/gin-gonic/gin"
)

// InternalHandler serves CAT-I1/CAT-I2 — mesh-only bulk reads consumed by
// Core Org & Membership (om:departments/om:plans) and the Group Mapping
// Service (gm:departments) to populate their own local caches, replacing
// the DB FKs each loses on the physical split (LLD §18).
type InternalHandler struct {
	depts *service.DepartmentService
	plans *service.PlanService
}

func NewInternalHandler(depts *service.DepartmentService, plans *service.PlanService) *InternalHandler {
	return &InternalHandler{depts: depts, plans: plans}
}

// Departments is CAT-I1 — GET /internal/departments (LLD §5.4).
//
// @Summary      CAT-I1 — Bulk department catalog read (mesh-only)
// @Tags         internal
// @Produce      json
// @Success      200  {object}  InternalDepartmentsResponse
// @Failure      401  "Unauthorized"
// @Failure      403  "Forbidden"
// @Router       /internal/departments [get]
func (h *InternalHandler) Departments(c *gin.Context) {
	if err := requireSystem(c); err != nil {
		abortWithError(c, err)
		return
	}
	// Record query start time before hitting the service so as_of reflects
	// when the catalog data was fetched (not when the response was assembled).
	fetchedAt := time.Now().UTC()
	depts, err := h.depts.List(c.Request.Context(), false)
	if err != nil {
		abortWithError(c, err)
		return
	}
	items := make([]DepartmentResponse, len(depts))
	for i := range depts {
		items[i] = departmentToResponse(&depts[i])
	}
	c.JSON(http.StatusOK, InternalDepartmentsResponse{
		Departments: items,
		AsOf:        fetchedAt.Format(time.RFC3339),
	})
}

// Plans is CAT-I2 — GET /internal/plans (LLD §5.4).
// Admitted callers: iam-system (Core, Group Mapping, Audit Log) and
// commercial-system (Entitlements — CD-19). No other principal is accepted.
//
// @Summary      CAT-I2 — Bulk plan catalog read (mesh-only)
// @Tags         internal
// @Produce      json
// @Success      200  {object}  InternalPlansResponse
// @Failure      401  "Unauthorized"
// @Failure      403  "Forbidden"
// @Router       /internal/plans [get]
func (h *InternalHandler) Plans(c *gin.Context) {
	if err := requireInternalCaller(c); err != nil {
		abortWithError(c, err)
		return
	}
	plans, err := h.plans.List(c.Request.Context())
	if err != nil {
		abortWithError(c, err)
		return
	}
	items := make([]PlanResponse, len(plans))
	versions := make(map[string]int64, len(plans))
	for i := range plans {
		items[i] = planToResponse(&plans[i])
		versions[string(plans[i].Code)] = plans[i].RecordVersion
	}
	c.JSON(http.StatusOK, InternalPlansResponse{Plans: items, RecordVersions: versions})
}

// PlanByCode is CAT-I2a — GET /internal/plans/:code (single plan, mesh-only).
// Admitted callers: iam-system and commercial-system (Entitlements — CD-19).
// Called by Entitlements' CatalogService.RefreshPlan on individual cache-miss.
//
// @Summary      CAT-I2a — Single plan read (mesh-only)
// @Tags         internal
// @Produce      json
// @Param        code  path      string  true  "Plan code"  Enums(starter, pro, enterprise)
// @Success      200   {object}  PlanResponse
// @Failure      403   "Forbidden"
// @Failure      404   "Plan not found"
// @Router       /internal/plans/{code} [get]
func (h *InternalHandler) PlanByCode(c *gin.Context) {
	if err := requireInternalCaller(c); err != nil {
		abortWithError(c, err)
		return
	}
	plan, err := h.plans.GetByCode(c.Request.Context(), domain.TenantPlan(c.Param("code")))
	if err != nil {
		abortWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, planToResponse(plan))
}
