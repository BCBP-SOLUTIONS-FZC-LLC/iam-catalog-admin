package http

import (
	"net/http"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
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
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	// Record query start time before hitting the service so as_of reflects
	// when the catalog data was fetched (not when the response was assembled).
	fetchedAt := time.Now().UTC()
	depts, err := h.depts.List(c.Request.Context(), false)
	if err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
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
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	plans, err := h.plans.List(c.Request.Context())
	if err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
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
