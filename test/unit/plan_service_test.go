// Unit tests for internal/core/service/plan_service.go.
// Black-box, package unit_test — see department_service_test.go's header
// for the shared convention (and fakeCache, defined there).
package unit_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var _ port.EventNotifier = (*fakeEventNotifier)(nil)

// fakePlanRepo is an in-memory port.PlanRepository.
type fakePlanRepo struct {
	rows map[domain.TenantPlan]domain.Plan
}

func newFakePlanRepo() *fakePlanRepo {
	limit := func(n int) *int { return &n }
	quota := func(n int64) *int64 { return &n }
	return &fakePlanRepo{rows: map[domain.TenantPlan]domain.Plan{
		domain.PlanStarter: {
			Code: domain.PlanStarter, DisplayName: "Starter",
			WorkflowTemplateLimit: limit(5), TenderLimit: limit(25),
			LLMTokenQuotaMonthly: quota(500_000), APIRequestBudgetMonthly: quota(250_000),
			APIRateLimitRPS:   10,
			TrialDurationDays: 14, CustomBranding: domain.BrandingNone,
			FeatureSet: map[string]any{}, ModelTier: "basic", RecordVersion: 1,
		},
		domain.PlanEnterprise: {
			Code: domain.PlanEnterprise, DisplayName: "Enterprise",
			WorkflowTemplateLimit: nil, TenderLimit: nil,
			LLMTokenQuotaMonthly: quota(25_000_000), APIRequestBudgetMonthly: quota(25_000_000),
			APIRateLimitRPS:   200,
			TrialDurationDays: 30, SSOEnabled: true, CustomBranding: domain.BrandingLogo,
			FeatureSet: map[string]any{"dedicated_workflow_queue": true}, ModelTier: "premium", RecordVersion: 1,
		},
	}}
}

func (f *fakePlanRepo) List(_ context.Context) ([]domain.Plan, error) {
	var out []domain.Plan
	for _, p := range f.rows {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakePlanRepo) FindByCode(_ context.Context, code domain.TenantPlan) (*domain.Plan, error) {
	p, ok := f.rows[code]
	if !ok {
		return nil, domain.NewError(domain.ErrPlanNotFound, "plan not found")
	}
	return &p, nil
}

func (f *fakePlanRepo) Update(_ context.Context, code domain.TenantPlan, patch *domain.PlanPatch) (*domain.Plan, error) {
	p, ok := f.rows[code]
	if !ok {
		return nil, domain.NewError(domain.ErrPlanNotFound, "plan not found")
	}
	if p.RecordVersion != patch.RecordVersion {
		return nil, domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict").
			WithDetails(map[string]any{"record_version": p.RecordVersion})
	}
	if patch.DisplayName != nil {
		p.DisplayName = *patch.DisplayName
	}
	if patch.WorkflowTemplateLimit != nil {
		p.WorkflowTemplateLimit = *patch.WorkflowTemplateLimit
	}
	if patch.TenderLimit != nil {
		p.TenderLimit = *patch.TenderLimit
	}
	if patch.LLMTokenQuotaMonthly != nil {
		p.LLMTokenQuotaMonthly = *patch.LLMTokenQuotaMonthly // **int64 → *int64
	}
	if patch.APIRequestBudgetMonthly != nil {
		p.APIRequestBudgetMonthly = *patch.APIRequestBudgetMonthly // **int64 → *int64
	}
	if patch.APIRateLimitRPS != nil {
		p.APIRateLimitRPS = *patch.APIRateLimitRPS // *int → int
	}
	if patch.TrialDurationDays != nil {
		p.TrialDurationDays = *patch.TrialDurationDays
	}
	if patch.SSOEnabled != nil {
		p.SSOEnabled = *patch.SSOEnabled
	}
	if patch.CustomBranding != nil {
		p.CustomBranding = *patch.CustomBranding
	}
	if patch.AuditQueryWindowDays != nil {
		p.AuditQueryWindowDays = *patch.AuditQueryWindowDays
	}
	if patch.FeatureSet != nil {
		p.FeatureSet = patch.FeatureSet
	}
	if patch.ModelTier != nil {
		p.ModelTier = *patch.ModelTier
	}
	p.RecordVersion++
	f.rows[code] = p
	out := p
	return &out, nil
}

func (f *fakePlanRepo) PatchTrialProfile(_ context.Context, code domain.TenantPlan, profile domain.TrialProfileName, patch *domain.TrialProfilePatch) (*domain.TrialProfile, error) {
	tp := domain.TrialProfile{PlanCode: code, Profile: profile, RecordVersion: 1}
	if patch.RecordVersion != tp.RecordVersion {
		return nil, domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict").
			WithDetails(map[string]any{"record_version": tp.RecordVersion})
	}
	if patch.WorkflowTemplateLimit != nil {
		tp.WorkflowTemplateLimit = *patch.WorkflowTemplateLimit
	}
	if patch.TenderLimit != nil {
		tp.TenderLimit = *patch.TenderLimit
	}
	if patch.LLMTokenQuotaMonthly != nil {
		tp.LLMTokenQuotaMonthly = *patch.LLMTokenQuotaMonthly
	}
	if patch.APIRequestBudgetMonthly != nil {
		tp.APIRequestBudgetMonthly = *patch.APIRequestBudgetMonthly
	}
	if patch.APIRateLimitRPS != nil {
		tp.APIRateLimitRPS = *patch.APIRateLimitRPS
	}
	tp.RecordVersion++
	return &tp, nil
}

var _ port.PlanRepository = (*fakePlanRepo)(nil)

func TestPlanService_GetByCode(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	p, err := svc.GetByCode(context.Background(), domain.PlanStarter)
	require.NoError(t, err)
	assert.Equal(t, "Starter", p.DisplayName)
}

func TestPlanService_GetByCode_UnknownCode(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	_, err := svc.GetByCode(context.Background(), domain.TenantPlan("bogus"))
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrPlanNotFound.Error(), de.Code)
}

func TestPlanService_Patch_NoMutableField(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{RecordVersion: 1})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrNoMutableField.Error(), de.Code)
}

func TestPlanService_Patch_EmptyDisplayNameRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	empty := ""
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		DisplayName: &empty, RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
}

func TestPlanService_Patch_NegativeLimitRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	bad := -1
	badp := &bad
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		WorkflowTemplateLimit: &badp, RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
}

func TestPlanService_Patch_NullLimitMeansUnlimited(t *testing.T) {
	repo := newFakePlanRepo()
	svc := service.NewPlanService(repo, newFakeCache())
	var nilLimit *int
	p, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		WorkflowTemplateLimit: &nilLimit, RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Nil(t, p.WorkflowTemplateLimit)
}

func TestPlanService_Patch_InvalidBrandingRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	bogus := domain.BrandingLevel("full")
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		CustomBranding: &bogus, RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
}

func TestPlanService_Patch_NonScalarFeatureSetRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		FeatureSet:    map[string]any{"nested": map[string]any{"a": 1}},
		RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrInvalidFeatureValue.Error(), de.Code)
	assert.Equal(t, "nested", de.Details["key"])
}

func TestPlanService_Patch_OptimisticLockConflict(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	name := "Starter Plus"
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		DisplayName: &name, RecordVersion: 99,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrOptimisticLockConflict.Error(), de.Code)
}

func TestPlanService_Patch_UnknownPlanCode(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	name := "x"
	_, err := svc.Patch(context.Background(), domain.TenantPlan("bogus"), &domain.PlanPatch{
		DisplayName: &name, RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrPlanNotFound.Error(), de.Code)
}

func TestPlanService_Patch_NegativeTenderLimitRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	bad := -1
	badp := &bad
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		TenderLimit: &badp, RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
}

func TestPlanService_Patch_NegativeTrialDurationRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	bad := -1
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		TrialDurationDays: &bad, RecordVersion: 1,
	})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
}

func TestPlanService_List_CacheHitSkipsRepo(t *testing.T) {
	repo := newFakePlanRepo()
	cache := newFakeCache()
	svc := service.NewPlanService(repo, cache)

	cached := []domain.Plan{{Code: domain.PlanStarter, DisplayName: "Cached Starter"}}
	raw, err := json.Marshal(cached)
	require.NoError(t, err)
	require.NoError(t, cache.Set(context.Background(), "cat:plans", raw, time.Minute))

	all, err := svc.List(context.Background())
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "Cached Starter", all[0].DisplayName, "List must return the cached snapshot, not the repo's")
}

func TestPlanService_List_CachesFullCatalogAndInvalidatesOnPatch(t *testing.T) {
	repo := newFakePlanRepo()
	cache := newFakeCache()
	svc := service.NewPlanService(repo, cache)

	all, err := svc.List(context.Background())
	require.NoError(t, err)
	assert.Len(t, all, 2)
	assert.NotEmpty(t, cache.values["cat:plans"])

	name := "Starter Plus"
	_, err = svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		DisplayName: &name, RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, cache.values["cat:plans"], "Patch must invalidate the cache")
}

// CD-16: llm_token_quota_monthly and api_request_budget_monthly are bigint
// and reject 0 (as well as negatives). NULL (unlimited) is accepted.
func TestPlanService_Patch_MonthlyQuotas_ZeroAndNegativeRejected(t *testing.T) {
	for _, field := range []string{"llm", "api_budget"} {
		svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
		for _, bad := range []int64{0, -1, -1_000_000} {
			bp := &bad
			var patch *domain.PlanPatch
			if field == "llm" {
				patch = &domain.PlanPatch{LLMTokenQuotaMonthly: &bp, RecordVersion: 1}
			} else {
				patch = &domain.PlanPatch{APIRequestBudgetMonthly: &bp, RecordVersion: 1}
			}
			_, err := svc.Patch(context.Background(), domain.PlanStarter, patch)
			var de *domain.DomainError
			require.ErrorAs(t, err, &de, "field=%s bad=%d", field, bad)
			assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		}
		// NULL (unlimited) must be accepted
		var nilQuota *int64
		var patch *domain.PlanPatch
		if field == "llm" {
			patch = &domain.PlanPatch{LLMTokenQuotaMonthly: &nilQuota, RecordVersion: 1}
		} else {
			patch = &domain.PlanPatch{APIRequestBudgetMonthly: &nilQuota, RecordVersion: 1}
		}
		_, err := svc.Patch(context.Background(), domain.PlanStarter, patch)
		assert.NoError(t, err, "NULL (unlimited) must be accepted for %s", field)
	}
}

// CD-16: api_rate_limit_rps is always a finite positive value (NOT NULL in DB).
// CAT-5 rejects 0, negatives, and values above the ceiling.
func TestPlanService_Patch_RPS_Validation(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).WithRPSCeiling(500)

	for _, bad := range []int{0, -1, -100} {
		v := bad
		_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
			APIRateLimitRPS: &v, RecordVersion: 1,
		})
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, "bad rps=%d", bad)
		assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		assert.Contains(t, de.Message, "api_rate_limit_rps")
	}

	// above ceiling
	aboveCeiling := 501
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		APIRateLimitRPS: &aboveCeiling, RecordVersion: 1,
	})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
	assert.Contains(t, de.Message, "<= 500")

	// valid value
	ok := 100
	p, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		APIRateLimitRPS: &ok, RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, 100, p.APIRateLimitRPS)
}

// CAT-D15: audit_query_window_days alone is a valid CAT-5 patch, and must
// be at least one day (the DB CHECK is > 0; mirrored here as a 400).
func TestPlanService_Patch_AuditQueryWindowDays(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	days := 730
	p, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{AuditQueryWindowDays: &days, RecordVersion: 1})
	require.NoError(t, err)
	assert.Equal(t, 730, p.AuditQueryWindowDays)

	for _, bad := range []int{0, -30} {
		_, err := svc.Patch(context.Background(), domain.PlanEnterprise, &domain.PlanPatch{AuditQueryWindowDays: &bad, RecordVersion: 1})
		var de *domain.DomainError
		require.ErrorAs(t, err, &de)
		assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		assert.Contains(t, de.Message, "audit_query_window_days")
	}
}

// CD-41: model_tier accepts basic/standard/premium; rejects any other value.
func TestPlanService_Patch_ModelTier_ValidValues(t *testing.T) {
	for _, tier := range []string{"basic", "standard", "premium"} {
		svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
		v := tier
		p, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
			ModelTier: &v, RecordVersion: 1,
		})
		require.NoError(t, err, "tier=%s", tier)
		assert.Equal(t, tier, p.ModelTier)
	}
}

// CD-41: model_tier rejects any value outside the three allowed tiers.
func TestPlanService_Patch_ModelTier_InvalidRejected(t *testing.T) {
	for _, bad := range []string{"gold", "silver", "enterprise", "", "BASIC"} {
		svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
		v := bad
		_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
			ModelTier: &v, RecordVersion: 1,
		})
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, "bad=%q", bad)
		assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		assert.Contains(t, de.Message, "model_tier")
	}
}

// CD-41: model_tier absent (nil) does not count as a mutable field change —
// model_tier alone being unset does not trigger the no_mutable_field guard.
func TestPlanService_Patch_ModelTierAbsent_WithOtherField_OK(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	name := "Starter+"
	p, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		DisplayName: &name, RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "basic", p.ModelTier, "model_tier must be unchanged when absent from patch")
}

// CD-28: enterprise feature_set contains dedicated_workflow_queue=true in seed;
// starter does not contain it.
func TestPlanService_Seed_DedicatedWorkflowQueue(t *testing.T) {
	repo := newFakePlanRepo()
	enterprise, ok := repo.rows[domain.PlanEnterprise]
	require.True(t, ok)
	v, exists := enterprise.FeatureSet["dedicated_workflow_queue"]
	assert.True(t, exists, "enterprise feature_set must contain dedicated_workflow_queue")
	assert.Equal(t, true, v)

	starter := repo.rows[domain.PlanStarter]
	_, starterHas := starter.FeatureSet["dedicated_workflow_queue"]
	assert.False(t, starterHas, "starter must not contain dedicated_workflow_queue")
}

// CD-45: feature_set keys containing "." are rollout-style names and must be rejected.
func TestPlanService_Patch_FeatureSetDottedKeyRejected(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		FeatureSet:    map[string]any{"llm.refiner.enabled": true},
		RecordVersion: 1,
	})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrInvalidFeatureValue.Error(), de.Code)
	assert.Equal(t, "llm.refiner.enabled", de.Details["key"])
}

// CD-41: PlanCatalogChanged is published after a successful model_tier patch.
func TestPlanService_Patch_ModelTier_PublishesEvent(t *testing.T) {
	var notified []string
	notifier := &fakeEventNotifier{onPlanChanged: func(code string) { notified = append(notified, code) }}
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).WithEventNotifier(notifier)
	v := "standard"
	_, err := svc.Patch(context.Background(), domain.PlanStarter, &domain.PlanPatch{
		ModelTier: &v, RecordVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"starter"}, notified, "PlanCatalogChanged must fire exactly once on model_tier patch")
}

// fakeEventNotifier is a test double for port.EventNotifier.
type fakeEventNotifier struct {
	onPlanChanged func(code string)
}

func (f *fakeEventNotifier) NotifyDepartmentChanged(_ context.Context, _ string, _ string, _ port.DepartmentChangeType) error {
	return nil
}
func (f *fakeEventNotifier) NotifyPlanChanged(_ context.Context, code string, _ map[string]any) error {
	if f.onPlanChanged != nil {
		f.onPlanChanged(code)
	}
	return nil
}

func (f *fakeEventNotifier) NotifyRoleChanged(_ context.Context, _, _ string, _ *string, _, _ bool, _ port.RoleChangeType) error {
	return nil
}

// ── CAT-5a — PatchTrialProfile service-layer validation ───────────────────

func TestPlanService_PatchTrialProfile_UnknownPlan_Returns404(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	v := 5
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.TenantPlan("bogus"),
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrPlanNotFound.Error(), de.Code)
}

func TestPlanService_PatchTrialProfile_FullPlan_Returns404(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	v := 5
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileFullPlan, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrPlanNotFound.Error(), de.Code)
}

func TestPlanService_PatchTrialProfile_UnknownProfile_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	v := 5
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileName("custom"), &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
}

func TestPlanService_PatchTrialProfile_NoMutableField_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrNoMutableField.Error(), de.Code)
}

func TestPlanService_PatchTrialProfile_NegativeWorkflowLimit_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	bad := -1
	badp := &bad
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &badp, RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
	assert.Contains(t, de.Message, "workflow_template_limit")
}

func TestPlanService_PatchTrialProfile_NegativeTenderLimit_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	bad := -1
	badp := &bad
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileReducedPlan, &domain.TrialProfilePatch{TenderLimit: &badp, RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
	assert.Contains(t, de.Message, "tender_limit")
}

func TestPlanService_PatchTrialProfile_ZeroOrNegativeLLMQuota_Returns400(t *testing.T) {
	for _, bad := range []int64{0, -1, -1_000_000} {
		svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
		bp := &bad
		_, err := svc.PatchTrialProfile(context.Background(), domain.PlanPro,
			domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{LLMTokenQuotaMonthly: &bp, RecordVersion: 1})
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, "bad=%d", bad)
		assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		assert.Contains(t, de.Message, "llm_token_quota_monthly")
	}
}

func TestPlanService_PatchTrialProfile_ZeroOrNegativeAPIBudget_Returns400(t *testing.T) {
	for _, bad := range []int64{0, -1} {
		svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
		bp := &bad
		_, err := svc.PatchTrialProfile(context.Background(), domain.PlanPro,
			domain.TrialProfileReducedPlan, &domain.TrialProfilePatch{APIRequestBudgetMonthly: &bp, RecordVersion: 1})
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, "bad=%d", bad)
		assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		assert.Contains(t, de.Message, "api_request_budget_monthly")
	}
}

func TestPlanService_PatchTrialProfile_RPSValidation_ZeroAndNegative_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).WithRPSCeiling(500)
	for _, bad := range []int{0, -1, -50} {
		vp := &bad
		_, err := svc.PatchTrialProfile(context.Background(), domain.PlanEnterprise,
			domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{APIRateLimitRPS: &vp, RecordVersion: 1})
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, "bad rps=%d", bad)
		assert.Equal(t, domain.ErrValidation.Error(), de.Code)
		assert.Contains(t, de.Message, "api_rate_limit_rps")
	}
}

func TestPlanService_PatchTrialProfile_RPSAboveCeiling_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).WithRPSCeiling(500)
	v := 501
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanEnterprise,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{APIRateLimitRPS: &vp, RecordVersion: 1})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
	assert.Contains(t, de.Message, "<= 500")
}

func TestPlanService_PatchTrialProfile_NullRPS_InheritsPlanValue(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	var nilRPS *int
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{APIRateLimitRPS: &nilRPS, RecordVersion: 1})
	assert.NoError(t, err, "null api_rate_limit_rps means inherit and must be accepted")
}

func TestPlanService_PatchTrialProfile_RecordVersionZero_Returns400(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	v := 5
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 0})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)
	assert.Contains(t, de.Message, "record_version")
}

func TestPlanService_PatchTrialProfile_OptimisticLockConflict(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	v := 5
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 99})
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrOptimisticLockConflict.Error(), de.Code)
}

func TestPlanService_PatchTrialProfile_CacheInvalidated(t *testing.T) {
	repo := newFakePlanRepo()
	cache := newFakeCache()
	svc := service.NewPlanService(repo, cache)

	all, err := svc.List(context.Background())
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.NotEmpty(t, cache.values["cat:plans"])

	v := 5
	vp := &v
	_, err = svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	require.NoError(t, err)
	assert.Empty(t, cache.values["cat:plans"], "PatchTrialProfile must invalidate cat:plans cache")
}

func TestPlanService_PatchTrialProfile_EventPublished(t *testing.T) {
	var notified []string
	notifier := &fakeEventNotifier{onPlanChanged: func(code string) { notified = append(notified, code) }}
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache()).WithEventNotifier(notifier)
	v := 10
	vp := &v
	_, err := svc.PatchTrialProfile(context.Background(), domain.PlanPro,
		domain.TrialProfileReducedPlan, &domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"pro"}, notified, "PlanCatalogChanged must fire exactly once after PatchTrialProfile")
}

func TestPlanService_PatchTrialProfile_HappyPath(t *testing.T) {
	svc := service.NewPlanService(newFakePlanRepo(), newFakeCache())
	wfl := 3
	wflp := &wfl
	tp, err := svc.PatchTrialProfile(context.Background(), domain.PlanStarter,
		domain.TrialProfileTrialSpecific, &domain.TrialProfilePatch{WorkflowTemplateLimit: &wflp, RecordVersion: 1})
	require.NoError(t, err)
	require.NotNil(t, tp)
	require.NotNil(t, tp.WorkflowTemplateLimit)
	assert.Equal(t, 3, *tp.WorkflowTemplateLimit)
	assert.Equal(t, domain.PlanStarter, tp.PlanCode)
	assert.Equal(t, domain.TrialProfileTrialSpecific, tp.Profile)
}
