//go:build integration

// plans quota columns and seed values (LLD §4.2, CAT-D15, Commercial HLD §6.2, CD-16).
package postgres_test

import (
	"context"
	"testing"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanWindow_SeededToHLDValuesWithoutBumpingVersions(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	plans, err := pgadapter.NewPlanRepository(pool).List(context.Background())
	require.NoError(t, err)

	want := map[domain.TenantPlan]int{domain.PlanStarter: 365, domain.PlanPro: 1095, domain.PlanEnterprise: 2555}
	require.Len(t, plans, 3)
	for _, p := range plans {
		assert.Equal(t, want[p.Code], p.AuditQueryWindowDays, "HLD §6.6 value for %s", p.Code)
		assert.EqualValues(t, 1, p.RecordVersion, "seed INSERT sets record_version=1 (DEFAULT); no operator edit yet for %s", p.Code)
	}
}

func TestPlanWindow_PatchAndAuditEntry(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	days := 1825
	p, err := pgadapter.NewPlanRepository(pool).Update(operatorCtx(), domain.PlanPro,
		&domain.PlanPatch{AuditQueryWindowDays: &days, RecordVersion: 1})
	require.NoError(t, err)
	assert.Equal(t, 1825, p.AuditQueryWindowDays)
	assert.EqualValues(t, 2, p.RecordVersion)

	rows := pendingRows(t, raw)
	require.Len(t, rows, 1)
	assert.Equal(t, map[string]any{"audit_query_window_days": map[string]any{"from": float64(1095), "to": float64(1825)}},
		rows[0].Entry["metadata"].(map[string]any)["changes"])
}

func TestPlanWindow_CheckRejectsNonPositive(t *testing.T) {
	t.Parallel()
	_, raw := setupTestDB(t)
	_, err := raw.Exec(context.Background(), `UPDATE plans SET audit_query_window_days = 0 WHERE code = 'starter'`)
	require.ErrorContains(t, err, "plans_audit_query_window_days_positive")
	_, err = raw.Exec(context.Background(), `UPDATE plans SET audit_query_window_days = NULL WHERE code = 'starter'`)
	require.Error(t, err, "NOT NULL: there is no unlimited query window")
}

func TestPlanQuotas_SeededToHLDValuesWithoutBumpingVersions(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	plans, err := pgadapter.NewPlanRepository(pool).List(context.Background())
	require.NoError(t, err)

	wantLLM := map[domain.TenantPlan]int64{domain.PlanStarter: 500000, domain.PlanPro: 5000000, domain.PlanEnterprise: 25000000}
	wantAPI := map[domain.TenantPlan]int64{domain.PlanStarter: 250000, domain.PlanPro: 2500000, domain.PlanEnterprise: 25000000}
	wantRPS := map[domain.TenantPlan]int{domain.PlanStarter: 10, domain.PlanPro: 50, domain.PlanEnterprise: 200}
	wantTender := map[domain.TenantPlan]int{domain.PlanStarter: 25, domain.PlanPro: 250}
	for _, p := range plans {
		assert.Equal(t, wantLLM[p.Code], *p.LLMTokenQuotaMonthly, "HLD §6.2 llm quota for %s", p.Code)
		assert.Equal(t, wantAPI[p.Code], *p.APIRequestBudgetMonthly, "HLD §6.2 api budget for %s", p.Code)
		assert.Equal(t, wantRPS[p.Code], p.APIRateLimitRPS, "HLD §6.2 rps for %s", p.Code)
		if _, ok := wantTender[p.Code]; ok {
			assert.Equal(t, wantTender[p.Code], *p.TenderLimit, "HLD §6.2 tender limit for %s", p.Code)
		}
		assert.EqualValues(t, 1, p.RecordVersion, "migration must not bump record_version for %s", p.Code)
	}
}

func TestPlanQuotas_SeedCorrections_StarterTrialAndProSSO(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	plans, err := pgadapter.NewPlanRepository(pool).List(context.Background())
	require.NoError(t, err)

	for _, p := range plans {
		switch p.Code {
		case domain.PlanStarter:
			assert.Equal(t, 14, p.TrialDurationDays, "starter trial_duration_days must be 14 (CD-16c)")
		case domain.PlanPro:
			assert.True(t, p.SSOEnabled, "pro sso_enabled must be true (CD-16c)")
		}
	}
}

// CD-16: llm_token_quota_monthly and api_request_budget_monthly are bigint.
// Patch with a value above INT32_MAX (2,147,483,647) and verify the round-trip
// survives through Postgres, the repository scan, and the CAT-I2 JSON type.
func TestPlanQuotas_BigintRoundTrip(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := pgadapter.NewPlanRepository(pool)

	bigVal := int64(5_000_000_000) // > 2^31-1, fits in bigint
	bvp := &bigVal
	p, err := repo.Update(operatorCtx(), domain.PlanEnterprise, &domain.PlanPatch{
		LLMTokenQuotaMonthly: &bvp, RecordVersion: 1,
	})
	require.NoError(t, err)
	require.NotNil(t, p.LLMTokenQuotaMonthly)
	assert.Equal(t, bigVal, *p.LLMTokenQuotaMonthly, "bigint value must survive Postgres round-trip")
}

// CD-16: api_rate_limit_rps is int NOT NULL. A direct SQL attempt to insert
// NULL must be rejected by the DB constraint (plans_api_rps_positive and NOT NULL).
func TestPlanQuotas_RPSConstraints(t *testing.T) {
	t.Parallel()
	_, raw := setupTestDB(t)

	_, err := raw.Exec(context.Background(), `UPDATE plans SET api_rate_limit_rps = 0 WHERE code = 'starter'`)
	require.ErrorContains(t, err, "plans_api_rps_positive", "zero rps must be rejected by DB CHECK")

	_, err = raw.Exec(context.Background(), `UPDATE plans SET api_rate_limit_rps = NULL WHERE code = 'starter'`)
	require.Error(t, err, "NULL rps must be rejected by NOT NULL constraint")
}

// Canonical seed assertion: every plan row matches the Commercial HLD §6.2
// values exactly (record_version=1 since no operator edit has occurred).
func TestPlanSeeds_MatchHLD(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	plans, err := pgadapter.NewPlanRepository(pool).List(context.Background())
	require.NoError(t, err)
	require.Len(t, plans, 3)

	byCode := map[domain.TenantPlan]domain.Plan{}
	for _, p := range plans {
		byCode[p.Code] = p
	}

	// starter
	s := byCode[domain.PlanStarter]
	assert.EqualValues(t, 25, *s.TenderLimit)
	assert.Equal(t, 14, s.TrialDurationDays)
	assert.False(t, s.SSOEnabled)
	assert.EqualValues(t, 500_000, *s.LLMTokenQuotaMonthly)
	assert.EqualValues(t, 250_000, *s.APIRequestBudgetMonthly)
	assert.Equal(t, 10, s.APIRateLimitRPS)
	assert.EqualValues(t, 1, s.RecordVersion)

	// pro
	pr := byCode[domain.PlanPro]
	assert.EqualValues(t, 250, *pr.TenderLimit)
	assert.Equal(t, 30, pr.TrialDurationDays)
	assert.True(t, pr.SSOEnabled)
	assert.EqualValues(t, 5_000_000, *pr.LLMTokenQuotaMonthly)
	assert.EqualValues(t, 2_500_000, *pr.APIRequestBudgetMonthly)
	assert.Equal(t, 50, pr.APIRateLimitRPS)
	assert.EqualValues(t, 1, pr.RecordVersion)

	// enterprise
	e := byCode[domain.PlanEnterprise]
	assert.Nil(t, e.TenderLimit, "enterprise tender_limit is NULL (unlimited)")
	assert.EqualValues(t, 25_000_000, *e.LLMTokenQuotaMonthly)
	assert.EqualValues(t, 25_000_000, *e.APIRequestBudgetMonthly)
	assert.Equal(t, 200, e.APIRateLimitRPS)
	assert.EqualValues(t, 1, e.RecordVersion)
}
