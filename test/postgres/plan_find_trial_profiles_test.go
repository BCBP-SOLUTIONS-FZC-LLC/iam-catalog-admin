//go:build integration

package postgres_test

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entD6 is the approved ENT-D6 trial-profile seed (CD-51, 000001_init_schema):
// llm_token_quota_monthly, api_request_budget_monthly, api_rate_limit_rps,
// workflow_template_limit, tender_limit.
var entD6 = map[domain.TenantPlan]map[domain.TrialProfileName][5]int64{
	domain.PlanStarter: {
		domain.TrialProfileTrialSpecific: {150_000, 50_000, 5, 3, 5},
		domain.TrialProfileReducedPlan:   {250_000, 125_000, 10, 5, 10},
	},
	domain.PlanPro: {
		domain.TrialProfileTrialSpecific: {1_000_000, 500_000, 20, 10, 25},
		domain.TrialProfileReducedPlan:   {2_500_000, 1_250_000, 50, 25, 125},
	},
	domain.PlanEnterprise: {
		domain.TrialProfileTrialSpecific: {2_500_000, 2_500_000, 50, 20, 50},
		domain.TrialProfileReducedPlan:   {10_000_000, 10_000_000, 200, 100, 500},
	},
}

// TestPlanRepository_FindByCode_IncludesTrialProfiles — CAT-I2a / CAT-4 GET
// return the same trial_profiles as one item of the bulk read (Entitlements
// hand-off CAT-1): both profiles, the seeded ENT-D6 values, and equal to List.
func TestPlanRepository_FindByCode_IncludesTrialProfiles(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newPlanRepo(pool)
	ctx := context.Background()

	all, err := repo.List(ctx)
	require.NoError(t, err)
	listed := map[domain.TenantPlan]domain.Plan{}
	for _, p := range all {
		listed[p.Code] = p
	}

	for code, profiles := range entD6 {
		p, err := repo.FindByCode(ctx, code)
		require.NoError(t, err)
		require.Len(t, p.TrialProfiles, 2, "plan %s: trial_specific and reduced_plan", code)
		for name, want := range profiles {
			tp, ok := p.TrialProfiles[name]
			require.True(t, ok, "plan %s: missing profile %s", code, name)
			require.NotNil(t, tp.LLMTokenQuotaMonthly)
			require.NotNil(t, tp.APIRequestBudgetMonthly)
			require.NotNil(t, tp.APIRateLimitRPS)
			require.NotNil(t, tp.WorkflowTemplateLimit)
			require.NotNil(t, tp.TenderLimit)
			assert.EqualValues(t, want[0], *tp.LLMTokenQuotaMonthly, "%s/%s llm_token_quota_monthly", code, name)
			assert.EqualValues(t, want[1], *tp.APIRequestBudgetMonthly, "%s/%s api_request_budget_monthly", code, name)
			assert.EqualValues(t, want[2], *tp.APIRateLimitRPS, "%s/%s api_rate_limit_rps", code, name)
			assert.EqualValues(t, want[3], *tp.WorkflowTemplateLimit, "%s/%s workflow_template_limit", code, name)
			assert.EqualValues(t, want[4], *tp.TenderLimit, "%s/%s tender_limit", code, name)
		}
		assert.Equal(t, listed[code].TrialProfiles, p.TrialProfiles,
			"plan %s: single read must match the bulk read's trial_profiles", code)
	}
}

// TestPlanRepository_FindByCode_TrialProfileQueryError covers FindByCode's
// error return when the plan row reads but the trial-profile read fails.
func TestPlanRepository_FindByCode_TrialProfileQueryError(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	ctx := context.Background()

	_, err := rawPool.Exec(ctx, `ALTER TABLE plan_trial_profiles RENAME TO plan_trial_profiles_gone`)
	require.NoError(t, err)

	_, err = newPlanRepo(pool).FindByCode(ctx, domain.PlanStarter)
	require.Error(t, err)
}
