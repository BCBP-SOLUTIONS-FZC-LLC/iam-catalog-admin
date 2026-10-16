package http

import (
	"encoding/json"
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
)

type PlanHandler struct {
	svc *service.PlanService
}

func NewPlanHandler(svc *service.PlanService) *PlanHandler {
	return &PlanHandler{svc: svc}
}

func planToResponse(p *domain.Plan) PlanResponse {
	return PlanResponse{
		Code: string(p.Code), DisplayName: p.DisplayName,
		WorkflowTemplateLimit: p.WorkflowTemplateLimit, TenderLimit: p.TenderLimit,
		LLMTokenQuotaMonthly: p.LLMTokenQuotaMonthly, APIRequestBudgetMonthly: p.APIRequestBudgetMonthly,
		APIRateLimitRPS:   p.APIRateLimitRPS,
		TrialDurationDays: p.TrialDurationDays, SSOEnabled: p.SSOEnabled,
		CustomBranding: string(p.CustomBranding), AuditQueryWindowDays: p.AuditQueryWindowDays,
		FeatureSet: p.FeatureSet, ModelTier: p.ModelTier, RecordVersion: p.RecordVersion,
	}
}

// ── CAT-4 GET /api/v1/operator/plans ───────────────────────────────────

// List is CAT-4 — list plan entitlement catalog.
//
// @Summary      CAT-4 — List plan entitlement catalog
// @Tags         operator
// @Produce      json
// @Success      200  {object}  PlansListResponse
// @Failure      401  "Unauthorized"
// @Failure      403  "Forbidden"
// @Router       /operator/plans [get]
func (h *PlanHandler) List(c *gin.Context) {
	if err := requireOperator(c); err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	plans, err := h.svc.List(c.Request.Context())
	if err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	items := make([]PlanResponse, len(plans))
	for i := range plans {
		items[i] = planToResponse(&plans[i])
	}
	c.JSON(http.StatusOK, PlansListResponse{Items: items})
}

// ── CAT-4 GET /api/v1/operator/plans/:code ─────────────────────────────

// Get is CAT-4 — single plan read by code.
//
// @Summary      CAT-4 — Single plan read by code
// @Tags         operator
// @Produce      json
// @Param        code  path      string  true  "Plan code"  Enums(starter, pro, enterprise)
// @Success      200   {object}  PlanResponse
// @Failure      401   "Unauthorized"
// @Failure      403   "Forbidden"
// @Failure      404   "Not Found"
// @Router       /operator/plans/{code} [get]
func (h *PlanHandler) Get(c *gin.Context) {
	if err := requireOperator(c); err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	code := domain.TenantPlan(c.Param("code"))
	p, err := h.svc.GetByCode(c.Request.Context(), code)
	if err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	c.JSON(http.StatusOK, planToResponse(p))
}

// ── CAT-5 PATCH /api/v1/operator/plans/:code ───────────────────────────

// Patch is CAT-5 — edit plan entitlements (PATCH-only, PLAN-4).
//
// @Summary      CAT-5 — Edit plan entitlements (PATCH-only)
// @Description  No create/delete API — the tier set is fixed to the tenant_plan ENUM. Optimistic-locked on record_version.
// @Tags         operator
// @Accept       json
// @Produce      json
// @Param        code     path      string             true  "Plan code"  Enums(starter, pro, enterprise)
// @Param        request  body      PlanPatchRequest   true  "Plan patch"
// @Success      200      {object}  PlanResponse
// @Failure      400      "Bad Request — no_mutable_field | invalid_feature_value | validation_error"
// @Failure      401      "Unauthorized"
// @Failure      403      "Forbidden"
// @Failure      404      "Not Found"
// @Failure      409      "Conflict — optimistic_lock_conflict"
// @Router       /operator/plans/{code} [patch]
func (h *PlanHandler) Patch(c *gin.Context) {
	if err := requireOperator(c); err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	code := domain.TenantPlan(c.Param("code"))
	var body struct {
		DisplayName             *string         `json:"display_name,omitempty"`
		WorkflowTemplateLimit   json.RawMessage `json:"workflow_template_limit"`
		TenderLimit             json.RawMessage `json:"tender_limit"`
		LLMTokenQuotaMonthly    json.RawMessage `json:"llm_token_quota_monthly"`
		APIRequestBudgetMonthly json.RawMessage `json:"api_request_budget_monthly"`
		APIRateLimitRPS         json.RawMessage `json:"api_rate_limit_rps"`
		ModelTier               json.RawMessage `json:"model_tier"`
		TrialDurationDays       *int            `json:"trial_duration_days,omitempty"`
		SSOEnabled              *bool           `json:"sso_enabled,omitempty"`
		CustomBranding          *string         `json:"custom_branding,omitempty"`
		AuditQueryWindowDays    *int            `json:"audit_query_window_days,omitempty"`
		FeatureSet              map[string]any  `json:"feature_set,omitempty"`
		RecordVersion           int64           `json:"record_version"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(domain.NewError(domain.ErrValidation, "invalid request body")))
		return
	}
	// parseLimit distinguishes absent / explicit-null / value for *int fields
	// (WorkflowTemplateLimit, TenderLimit) using the **int double-pointer
	// pattern (LLD §4.2/CAT-D6):
	//   nil **int        = field absent → no SET clause
	//   **int → nil *int = explicit null → NULL in DB (unlimited)
	//   **int → *int → n = explicit integer → cap
	parseLimit := func(raw json.RawMessage, field string) (**int, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		if string(raw) == "null" {
			return new(*int), nil
		}
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, domain.NewError(domain.ErrValidation, field+" must be an integer or null")
		}
		vp := &v
		return &vp, nil
	}
	// parseLimitInt64 is the same pattern for bigint columns (llm / api budget).
	parseLimitInt64 := func(raw json.RawMessage, field string) (**int64, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		if string(raw) == "null" {
			return new(*int64), nil
		}
		var v int64
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, domain.NewError(domain.ErrValidation, field+" must be an integer or null")
		}
		vp := &v
		return &vp, nil
	}
	// parseRequiredInt is for fields that cannot be null (api_rate_limit_rps):
	//   absent (empty RawMessage) → nil *int = no SET clause
	//   explicit null             → 400 validation_error
	//   integer                   → *int = new value
	parseRequiredInt := func(raw json.RawMessage, field string) (*int, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		if string(raw) == "null" {
			return nil, domain.NewError(domain.ErrValidation, field+" cannot be null")
		}
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, domain.NewError(domain.ErrValidation, field+" must be a positive integer")
		}
		return &v, nil
	}
	// parseRequiredString is for non-nullable string enum fields (model_tier):
	//   absent (empty RawMessage) → nil *string = no SET clause
	//   explicit null             → 400 validation_error
	//   string                    → *string = new value (enum validation happens in service)
	parseRequiredString := func(raw json.RawMessage, field string) (*string, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		if string(raw) == "null" {
			return nil, domain.NewError(domain.ErrValidation, field+" cannot be null")
		}
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, domain.NewError(domain.ErrValidation, field+" must be a string")
		}
		return &v, nil
	}
	patch := &domain.PlanPatch{
		DisplayName:          body.DisplayName,
		TrialDurationDays:    body.TrialDurationDays,
		SSOEnabled:           body.SSOEnabled,
		AuditQueryWindowDays: body.AuditQueryWindowDays,
		FeatureSet:           body.FeatureSet,
		RecordVersion:        body.RecordVersion,
	}
	var parseErr error
	patch.WorkflowTemplateLimit, parseErr = parseLimit(body.WorkflowTemplateLimit, "workflow_template_limit")
	if parseErr != nil {
		gincommon.AbortWithProblem(c, domainToProblem(parseErr))
		return
	}
	patch.TenderLimit, parseErr = parseLimit(body.TenderLimit, "tender_limit")
	if parseErr != nil {
		gincommon.AbortWithProblem(c, domainToProblem(parseErr))
		return
	}
	patch.LLMTokenQuotaMonthly, parseErr = parseLimitInt64(body.LLMTokenQuotaMonthly, "llm_token_quota_monthly")
	if parseErr != nil {
		gincommon.AbortWithProblem(c, domainToProblem(parseErr))
		return
	}
	patch.APIRequestBudgetMonthly, parseErr = parseLimitInt64(body.APIRequestBudgetMonthly, "api_request_budget_monthly")
	if parseErr != nil {
		gincommon.AbortWithProblem(c, domainToProblem(parseErr))
		return
	}
	patch.APIRateLimitRPS, parseErr = parseRequiredInt(body.APIRateLimitRPS, "api_rate_limit_rps")
	if parseErr != nil {
		gincommon.AbortWithProblem(c, domainToProblem(parseErr))
		return
	}
	patch.ModelTier, parseErr = parseRequiredString(body.ModelTier, "model_tier")
	if parseErr != nil {
		gincommon.AbortWithProblem(c, domainToProblem(parseErr))
		return
	}
	if body.CustomBranding != nil {
		v := domain.BrandingLevel(*body.CustomBranding)
		patch.CustomBranding = &v
	}
	p, err := h.svc.Patch(c.Request.Context(), code, patch)
	if err != nil {
		gincommon.AbortWithProblem(c, domainToProblem(err))
		return
	}
	c.JSON(http.StatusOK, planToResponse(p))
}
