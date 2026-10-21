package http

// coverage_gaps_test.go — targeted tests for branches that the existing test
// suites leave uncovered: plan handler parse-error paths, asyncapi routes,
// and the commercial-system paths in RequireInternalRole/requireInternalCaller.

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// ── Plan handler Patch parse-error paths ─────────────────────────────────────

func TestPlanHandler_Patch_InvalidWorkflowLimitType_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"workflow_template_limit":"not-a-number","record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_InvalidTenderLimitType_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"tender_limit":"not-a-number","record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_InvalidLLMQuotaType_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"llm_token_quota_monthly":"not-a-number","record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_InvalidAPIBudgetType_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"api_request_budget_monthly":"not-a-number","record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_NullAPIRateLimitRPS_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"api_rate_limit_rps":null,"record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_InvalidAPIRateLimitType_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"api_rate_limit_rps":"not-a-number","record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_NullModelTier_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"model_tier":null,"record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlanHandler_Patch_InvalidModelTierType_Returns400(t *testing.T) {
	h := NewPlanHandler(newTestPlanService())
	body := []byte(`{"model_tier":42,"record_version":1}`)
	c, w := newTestContext(t, http.MethodPatch, "/api/v1/operator/plans/starter", body, []string{"platform_operator"})
	setParams(c, gin.Params{{Key: "code", Value: "starter"}})
	h.Patch(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// ── registerInfraRoutes — asyncapi branches ───────────────────────────────────

func newTestRouterWithSpec(spec []byte) *Router {
	deptSvc := newTestDepartmentService()
	planSvc := newTestPlanService()
	return NewRouter(RouterConfig{
		GinConfig:         gincommon.Config{ServiceName: "iam-catalog-admin", Domain: "iam", Environment: "test"},
		Docs:              DocsConfig{Environment: "dev"},
		DepartmentHandler: NewDepartmentHandler(deptSvc),
		PlanHandler:       NewPlanHandler(planSvc),
		InternalHandler:   NewInternalHandler(deptSvc, planSvc),
		Postgres:          &okPinger{},
		Cache:             &okPinger{},
		AsyncAPISpec:      spec,
	})
}

func TestAsyncAPIYAMLRoute_ServesSpec(t *testing.T) {
	spec := []byte("asyncapi: '2.6.0'\ninfo:\n  title: test\n  version: '1.0.0'\n")
	router := newTestRouterWithSpec(spec)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/asyncapi.yaml", nil)
	router.Handler().ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "yaml")
}

func TestAsyncAPIRoute_ServesHTML(t *testing.T) {
	spec := []byte("asyncapi: '2.6.0'\ninfo:\n  title: test\n  version: '1.0.0'\nchannels: {}\n")
	router := newTestRouterWithSpec(spec)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/asyncapi", nil)
	router.Handler().ServeHTTP(w, req)
	// Route must be registered — any response other than 404 confirms that.
	assert.NotEqual(t, http.StatusNotFound, w.Code)
}

func TestAsyncAPIRoute_EmptySpec_Returns404(t *testing.T) {
	router := newTestRouter() // no AsyncAPISpec
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/asyncapi.yaml", nil)
	router.Handler().ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// ── requireInternalCaller — commercial-system admitted ────────────────────────

func TestRequireInternalCaller_CommercialSystem_Admitted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rc := &requestctx.RequestContext{Roles: []string{"commercial-system"}}
	req = req.WithContext(requestctx.WithContext(req.Context(), rc))
	c.Request = req

	err := requireInternalCaller(c)
	assert.NoError(t, err)
}
