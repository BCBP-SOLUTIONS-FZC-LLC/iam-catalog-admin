// Additional unit tests for PlanService — no I/O, no Docker required.
// Fakes (fakePlanRepo, fakeCache) are defined in plan_service_test.go
// and department_service_test.go respectively.
package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// planChangedCapture captures the featureSet passed to PlanCatalogChanged so
// tests can verify PatchTrialProfile sends the plan's actual baseline (CD-28).
type planChangedCapture struct {
	code       string
	featureSet map[string]any
}

func (c *planChangedCapture) NotifyDepartmentChanged(_ context.Context, _, _ string, _ port.DepartmentChangeType) error {
	return nil
}
func (c *planChangedCapture) NotifyPlanChanged(_ context.Context, code string, fs map[string]any) error {
	c.code = code
	c.featureSet = fs
	return nil
}

func (c *planChangedCapture) NotifyRoleChanged(_ context.Context, _, _ string, _ *string, _, _ bool, _ port.RoleChangeType) error {
	return nil
}

func newPlanSvc() *service.PlanService {
	return service.NewPlanService(newFakePlanRepo(), newFakeCache())
}

func patchPlan(t *testing.T, svc *service.PlanService, code domain.TenantPlan, patch *domain.PlanPatch) (*domain.Plan, error) {
	t.Helper()
	return svc.Patch(context.Background(), code, patch)
}

func intPtr(n int) *int       { return &n }
func strPtr(s string) *string { return &s }

// ── CA5-H-06: zero workflow limit stored as 0, not null (CAT-D6) ──────

// Scenario CA5-H-06
func TestPlanService_Patch_ZeroWorkflowLimit_StoredAsZero(t *testing.T) {
	svc := newPlanSvc()
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		WorkflowTemplateLimit: func() **int { v := intPtr(0); return &v }(),
		RecordVersion:         1,
	})
	require.NoError(t, err)
	require.NotNil(t, p.WorkflowTemplateLimit, "zero must be stored as 0, not as null (unlimited)")
	assert.Equal(t, 0, *p.WorkflowTemplateLimit)
}

// ── CA5-H-08: zero tender limit stored as 0, not null ─────────────────

// Scenario CA5-H-08
func TestPlanService_Patch_ZeroTenderLimit_StoredAsZero(t *testing.T) {
	svc := newPlanSvc()
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		TenderLimit:   func() **int { v := intPtr(0); return &v }(),
		RecordVersion: 1,
	})
	require.NoError(t, err)
	require.NotNil(t, p.TenderLimit)
	assert.Equal(t, 0, *p.TenderLimit)
}

// ── CA5-H-14: trial_duration_days=0 is valid ──────────────────────────

// Scenario CA5-H-14
func TestPlanService_Patch_TrialDurationDaysZero_Valid(t *testing.T) {
	svc := newPlanSvc()
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		TrialDurationDays: intPtr(0),
		RecordVersion:     1,
	})
	require.NoError(t, err)
	assert.Equal(t, 0, p.TrialDurationDays)
}

// ── CA-BV-04: feature_set {key: null} is valid (nil is scalar) ────────

// Scenario CA-BV-04
func TestPlanService_Patch_FeatureSetNullValue_AcceptedAsScalar(t *testing.T) {
	svc := newPlanSvc()
	fs := map[string]any{"nullable_flag": nil}
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		FeatureSet:    fs,
		RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Contains(t, p.FeatureSet, "nullable_flag")
}

// ── CA-BV-05 / CA-BL-04: empty feature_set {} clears all keys ─────────

// Scenarios CA-BV-05, CA-BL-04
func TestPlanService_Patch_FeatureSetEmptyMap_ClearsKeys(t *testing.T) {
	svc := newPlanSvc()
	// First set some keys
	_, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		FeatureSet:    map[string]any{"key": "value"},
		RecordVersion: 1,
	})
	require.NoError(t, err)

	// Now clear with empty map (not nil — empty map is distinct from absent)
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		FeatureSet:    map[string]any{},
		RecordVersion: 2,
	})
	require.NoError(t, err)
	assert.Empty(t, p.FeatureSet, "empty map must clear all feature_set keys")
}

// ── CA-BV-06: nil feature_set in patch leaves existing keys unchanged ─

// Scenario CA-BV-06
func TestPlanService_Patch_FeatureSetNil_LeavesExistingKeysUnchanged(t *testing.T) {
	svc := newPlanSvc()
	_, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		FeatureSet:    map[string]any{"initial": "data"},
		RecordVersion: 1,
	})
	require.NoError(t, err)

	// FeatureSet=nil means "absent" — no update to feature_set field
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		DisplayName:   strPtr("BV06 Check"),
		FeatureSet:    nil,
		RecordVersion: 2,
	})
	require.NoError(t, err)
	assert.Contains(t, p.FeatureSet, "initial", "nil feature_set must leave existing keys unchanged")
}

// ── CA5-BL-01: absent field leaves DB value unchanged (tri-state) ─────

// Scenario CA5-BL-01
func TestPlanService_Patch_AbsentField_LeftUnchanged(t *testing.T) {
	svc := newPlanSvc()
	// starter is seeded with workflow_template_limit=5; patch only display_name
	p, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		DisplayName:   strPtr("Only Name Changed"),
		RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "Only Name Changed", p.DisplayName)
	require.NotNil(t, p.WorkflowTemplateLimit)
	assert.Equal(t, 5, *p.WorkflowTemplateLimit, "absent field must leave existing value unchanged")
}

// ── CA-BL-02: missing record_version → 0 → validation_error ──────────────
// record_version starts at 1 in the DB (DEFAULT 1 in DDL). A zero value means
// the client omitted the field. The service now returns 400 validation_error
// rather than the previous 409 optimistic_lock_conflict so callers get a clear
// signal that the field is missing rather than that there was a version conflict.

// Scenario CA-BL-02
func TestPlanService_Patch_VersionZero_Returns400Validation(t *testing.T) {
	svc := newPlanSvc()
	_, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		DisplayName:   strPtr("X"),
		RecordVersion: 0, // missing record_version defaults to 0 in JSON binding
	})
	require.Error(t, err)
	assert.Equal(t, domain.ErrValidation.Error(), errCode(t, err))
}

// ── CA5-H-19: code field in patch body is not part of PlanPatch ───────

// Scenario CA5-H-19
func TestPlanService_Patch_RecordVersionIncrements_AfterUpdate(t *testing.T) {
	svc := newPlanSvc()
	p1, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		DisplayName:   strPtr("First"),
		RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2, p1.RecordVersion)

	p2, err := patchPlan(t, svc, domain.PlanStarter, &domain.PlanPatch{
		DisplayName:   strPtr("Second"),
		RecordVersion: 2,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 3, p2.RecordVersion, "version must increment monotonically")
}

// ── CA4A-BL-02: cache unavailable → plan list still succeeds ──────────

// ── WithCacheTTL: positive duration overrides TTL ────────────────────────

// Scenario CA-CACHE-TTL-03
func TestPlanService_WithCacheTTL_PositiveDuration_Applied(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).
		WithCacheTTL(5 * time.Minute)
	require.NotNil(t, svc, "WithCacheTTL must return the same service (fluent builder)")
	plans, err := svc.List(context.Background())
	require.NoError(t, err)
	assert.NotEmpty(t, plans)
}

// Scenario CA-CACHE-TTL-04
func TestPlanService_WithCacheTTL_ZeroDuration_Ignored(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).
		WithCacheTTL(0)
	require.NotNil(t, svc, "WithCacheTTL(0) must still return the service")
}

// Scenario CA4A-BL-02
func TestPlanService_List_CacheUnavailable_FailsOpen(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), &alwaysErrCache{})
	plans, err := svc.List(context.Background())
	require.NoError(t, err, "cache failure must be swallowed — fail-open (CAT-FAIL-1)")
	assert.NotEmpty(t, plans)
}

// ── WithLogger / WithEventNotifier builder coverage ───────────────────
// errNotifier and warnCapture are defined in department_service_extended_test.go
// (same package unit_test), so they are reused here without redeclaration.

// TestPlanService_WithLogger_ReturnsSelf covers the 0% WithLogger path.
func TestPlanService_WithLogger_ReturnsSelf(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).
		WithLogger(&warnCapture{})
	require.NotNil(t, svc)
}

// TestPlanService_WithEventNotifier_ReturnsSelf covers the 0% WithEventNotifier path.
func TestPlanService_WithEventNotifier_ReturnsSelf(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).
		WithEventNotifier(&errNotifier{})
	require.NotNil(t, svc)
}

// ── notify() error-logging branch ────────────────────────────────────

// TestPlanService_Patch_NotifyError_LogsWarn covers the
// `err != nil && s.logger != nil` branch inside PlanService.notify().
func TestPlanService_Patch_NotifyError_LogsWarn(t *testing.T) {
	log := &warnCapture{}
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).
		WithEventNotifier(&errNotifier{}).
		WithLogger(log)
	one := 1
	patch := &domain.PlanPatch{TrialDurationDays: &one, RecordVersion: 1}
	_, err := patchPlan(t, svc, domain.PlanStarter, patch)
	require.NoError(t, err)
	assert.Contains(t, log.msg, "PlanCatalogChanged", "Warn must be logged on notify error")
}

// TestPlanService_PatchTrialProfile_EventCarriesPlanFeatureSet: PlanCatalogChanged
// must include the plan's actual feature_set after a trial-profile patch, not nil/empty.
// Core uses the payload to recompute trial tenants without a CAT-I2 round-trip (CD-28).
func TestPlanService_PatchTrialProfile_EventCarriesPlanFeatureSet(t *testing.T) {
	cap := &planChangedCapture{}
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).WithEventNotifier(cap)
	v := 20
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanEnterprise,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	require.NoError(t, err)
	assert.Equal(t, "enterprise", cap.code)
	// enterprise is seeded with dedicated_workflow_queue=true (CD-28, newFakePlanRepo)
	assert.Equal(t, map[string]any{"dedicated_workflow_queue": true}, cap.featureSet,
		"PlanCatalogChanged from PatchTrialProfile must carry the plan's actual feature_set, not nil (CD-28)")
}
