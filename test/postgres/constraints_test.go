//go:build integration

// DB-level constraint and trigger tests — require real Postgres.
// Uses the same setupTestDB harness as integration_test.go.
package postgres_test

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── CA2-BL-03: system department name is immutable (DB trigger) ───────

// Scenario CA2-BL-03
func TestDepartmentRepository_SystemDeptName_Immutable(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	ctx := context.Background()
	repo := newDeptRepo(pool)

	// IsActive must be true — chk_system_department_active blocks inactive system depts.
	d, err := repo.Insert(ctx, &domain.Department{Code: "sys-pg01", Name: "Original", IsSystem: true, IsActive: true})
	require.NoError(t, err)

	newName := "Renamed"
	_, err = repo.Update(ctx, d.ID, &newName, nil, d.RecordVersion)
	require.Error(t, err, "trg_system_department_name_immutable must reject renaming a system department")
}

// ── CA-BL-03: record_version is always ≥ 1 (DB CHECK record_version > 0) ──

// Scenario CA-BL-03
func TestDepartmentRepository_RecordVersion_AlwaysGT0(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	ctx := context.Background()
	repo := newDeptRepo(pool)

	d, err := repo.Insert(ctx, &domain.Department{Code: "rv-pg02", Name: "RV Check"})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, d.RecordVersion, int64(1))
}

// ── CA-DI-03: any data change bumps record_version (trigger WHEN DISTINCT FROM) ──

// Scenario CA-DI-03
// The trigger is WHEN (OLD.* IS DISTINCT FROM NEW.*) — it fires only when data
// actually changes. This test verifies the trigger fires when name differs.
func TestDepartmentRepository_DataChangePatch_VersionIncrements(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	ctx := context.Background()
	repo := newDeptRepo(pool)

	d, err := repo.Insert(ctx, &domain.Department{Code: "chng-pg03", Name: "Original Name", IsActive: true})
	require.NoError(t, err)
	require.Equal(t, int64(1), d.RecordVersion)

	newName := "Updated Name" // different from "Original Name" — trigger WILL fire
	updated, err := repo.Update(ctx, d.ID, &newName, nil, d.RecordVersion)
	require.NoError(t, err)
	assert.Equal(t, int64(2), updated.RecordVersion,
		"trg_touch_departments must bump record_version when data changes")
}

// ── CA3-BL-01: delete blocked by DB trigger ───────────────────────────

// Scenario CA3-BL-01 (DB-level defense-in-depth)
func TestDepartmentRepository_HardDelete_BlockedByTrigger(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	ctx := context.Background()
	repo := newDeptRepo(pool)

	d, err := repo.Insert(ctx, &domain.Department{Code: "del-pg04", Name: "Delete Blocked"})
	require.NoError(t, err)

	// Attempt raw DELETE — should be blocked by prevent_department_delete trigger
	_, err = rawPool.Exec(ctx, "DELETE FROM departments WHERE id = $1", d.ID)
	require.Error(t, err, "prevent_department_delete trigger must block hard deletes")
}

// ── CA1-CON-03: retired dept code still unique (constraint ignores is_active) ──

// Scenario CA1-CON-03 (DB-level)
func TestDepartmentRepository_RetiredCode_StillUniqueConstrained(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	ctx := context.Background()
	repo := newDeptRepo(pool)

	d, err := repo.Insert(ctx, &domain.Department{Code: "retired-pg05", Name: "First"})
	require.NoError(t, err)

	// Retire it
	f := false
	_, err = repo.Update(ctx, d.ID, nil, &f, d.RecordVersion)
	require.NoError(t, err)

	// Try to create with same code
	_, err = repo.Insert(ctx, &domain.Department{Code: "retired-pg05", Name: "Second"})
	require.Error(t, err, "retired code must still violate unique constraint")
}

// ── CA5-H-06: zero limit stored as 0, not NULL ────────────────────────

// Scenario CA5-H-06 (DB-level)
func TestPlanRepository_ZeroLimit_StoredAsZeroNotNull(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	ctx := context.Background()
	repo := newPlanRepo(pool)

	limit := 0
	limitPtr := &limit
	patch := &domain.PlanPatch{
		WorkflowTemplateLimit: &limitPtr,
		RecordVersion:         1,
	}
	_, err := repo.Update(ctx, domain.PlanStarter, patch)
	require.NoError(t, err)

	var stored *int
	err = rawPool.QueryRow(ctx,
		"SELECT workflow_template_limit FROM plans WHERE code = 'starter'").Scan(&stored)
	require.NoError(t, err)
	require.NotNil(t, stored, "zero limit must be stored as 0, not NULL")
	assert.Equal(t, 0, *stored)
}

// ── CA5-H-04/07: explicit null limit stored as NULL (unlimited, CAT-D6) ─

// Scenarios CA5-H-04, CA5-H-07
func TestPlanRepository_NullLimit_StoredAsNull(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	ctx := context.Background()
	repo := newPlanRepo(pool)

	var nilPtr *int // nil = unlimited
	patch := &domain.PlanPatch{
		WorkflowTemplateLimit: &nilPtr,
		RecordVersion:         1,
	}
	_, err := repo.Update(ctx, domain.PlanStarter, patch)
	require.NoError(t, err)

	var stored *int
	err = rawPool.QueryRow(ctx,
		"SELECT workflow_template_limit FROM plans WHERE code = 'starter'").Scan(&stored)
	require.NoError(t, err)
	assert.Nil(t, stored, "explicit null must be stored as DB NULL (= unlimited per CAT-D6)")
}

// ── CA-BV-09/10: max int32 limits stored correctly ────────────────────

// Scenarios CA-BV-09, CA-BV-10
func TestPlanRepository_MaxIntLimit_Stored(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	ctx := context.Background()
	repo := newPlanRepo(pool)

	maxVal := 2147483647
	maxPtr := &maxVal
	patch := &domain.PlanPatch{
		WorkflowTemplateLimit: &maxPtr,
		TenderLimit:           &maxPtr,
		RecordVersion:         1,
	}
	p, err := repo.Update(ctx, domain.PlanEnterprise, patch)
	require.NoError(t, err)
	require.NotNil(t, p.WorkflowTemplateLimit)
	require.NotNil(t, p.TenderLimit)
	assert.Equal(t, maxVal, *p.WorkflowTemplateLimit)
	assert.Equal(t, maxVal, *p.TenderLimit)
}

// ── CA-BV-04: feature_set null value stored as JSONB null ────────────

// Scenario CA-BV-04
func TestPlanRepository_FeatureSetNullValue_AcceptedAsScalar(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	ctx := context.Background()
	repo := newPlanRepo(pool)

	fs := map[string]any{"nullable_flag": nil}
	patch := &domain.PlanPatch{
		FeatureSet:    fs,
		RecordVersion: 1,
	}
	p, err := repo.Update(ctx, domain.PlanStarter, patch)
	require.NoError(t, err)
	assert.Contains(t, p.FeatureSet, "nullable_flag")
}

// ── CA5a: plan_trial_profiles DB constraints and trigger ─────────────

// CA5a-DB-01: seeded rows present with ENT-D6 approved limit values (CD-51)
func TestPlanTrialProfileRepository_SeedRowsPresent_ENTd6ValuesPopulated(t *testing.T) {
	t.Parallel()
	_, rawPool := setupTestDB(t)
	ctx := context.Background()

	var count int
	err := rawPool.QueryRow(ctx, `SELECT COUNT(*) FROM plan_trial_profiles`).Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, 6, count, "migration must seed 6 rows (3 plans × 2 profiles)")

	// All limit fields must be populated with the ENT-D6 approved values (CD-51).
	var nullCount int
	err = rawPool.QueryRow(ctx, `SELECT COUNT(*) FROM plan_trial_profiles
		WHERE workflow_template_limit IS NULL
		   OR tender_limit IS NULL
		   OR llm_token_quota_monthly IS NULL
		   OR api_request_budget_monthly IS NULL
		   OR api_rate_limit_rps IS NULL`).Scan(&nullCount)
	require.NoError(t, err)
	assert.Equal(t, 0, nullCount, "all seeded trial profile limits must be populated (ENT-D6, CD-51)")

	// Spot-check starter/trial_specific to guard against seed drift.
	var llm int64
	var api int64
	var rps, wfl, tdr int
	err = rawPool.QueryRow(ctx, `
		SELECT llm_token_quota_monthly, api_request_budget_monthly,
		       api_rate_limit_rps, workflow_template_limit, tender_limit
		  FROM plan_trial_profiles
		 WHERE plan_code = 'starter' AND profile = 'trial_specific'`).
		Scan(&llm, &api, &rps, &wfl, &tdr)
	require.NoError(t, err)
	assert.Equal(t, int64(150000), llm)
	assert.Equal(t, int64(50000), api)
	assert.Equal(t, 5, rps)
	assert.Equal(t, 3, wfl)
	assert.Equal(t, 5, tdr)
}

// CA5a-DB-02: chk_trial_profile_name rejects invalid profile names at the DB level
func TestPlanTrialProfileRepository_InvalidProfileName_RejectedByDB(t *testing.T) {
	t.Parallel()
	_, rawPool := setupTestDB(t)
	ctx := context.Background()

	_, err := rawPool.Exec(ctx,
		`INSERT INTO plan_trial_profiles (plan_code, profile) VALUES ('starter', 'full_plan')`)
	require.Error(t, err, "chk_trial_profile_name must reject full_plan (not a stored profile)")

	_, err = rawPool.Exec(ctx,
		`INSERT INTO plan_trial_profiles (plan_code, profile) VALUES ('starter', 'custom')`)
	require.Error(t, err, "chk_trial_profile_name must reject custom profile")
}

// CA5a-DB-03: CHECK constraints on limit columns enforce non-negative / positive values
func TestPlanTrialProfileRepository_NegativeLimits_RejectedByDB(t *testing.T) {
	t.Parallel()
	_, rawPool := setupTestDB(t)
	ctx := context.Background()

	_, err := rawPool.Exec(ctx,
		`UPDATE plan_trial_profiles SET workflow_template_limit = -1
		  WHERE plan_code = 'starter' AND profile = 'trial_specific'`)
	require.Error(t, err, "CHECK must reject negative workflow_template_limit")

	_, err = rawPool.Exec(ctx,
		`UPDATE plan_trial_profiles SET llm_token_quota_monthly = 0
		  WHERE plan_code = 'starter' AND profile = 'trial_specific'`)
	require.Error(t, err, "CHECK must reject llm_token_quota_monthly = 0 (must be > 0 when set)")

	_, err = rawPool.Exec(ctx,
		`UPDATE plan_trial_profiles SET api_rate_limit_rps = -1
		  WHERE plan_code = 'starter' AND profile = 'trial_specific'`)
	require.Error(t, err, "CHECK must reject negative api_rate_limit_rps")
}

// CA5a-DB-04: touch_plan_trial_profiles trigger bumps record_version and updated_at on UPDATE
func TestPlanTrialProfileRepository_TouchTrigger_BumpsVersionAndTimestamp(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	ctx := context.Background()
	repo := newPlanRepo(pool)

	var beforeVersion int64
	var beforeUpdatedAt string
	err := rawPool.QueryRow(ctx,
		`SELECT record_version, updated_at::text FROM plan_trial_profiles
		  WHERE plan_code = 'starter' AND profile = 'trial_specific'`).
		Scan(&beforeVersion, &beforeUpdatedAt)
	require.NoError(t, err)
	assert.Equal(t, int64(1), beforeVersion)

	wfl := 5
	wflp := &wfl
	_, err = repo.PatchTrialProfile(ctx, domain.PlanStarter, domain.TrialProfileTrialSpecific,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &wflp, RecordVersion: 1})
	require.NoError(t, err)

	var afterVersion int64
	var afterUpdatedAt string
	err = rawPool.QueryRow(ctx,
		`SELECT record_version, updated_at::text FROM plan_trial_profiles
		  WHERE plan_code = 'starter' AND profile = 'trial_specific'`).
		Scan(&afterVersion, &afterUpdatedAt)
	require.NoError(t, err)
	assert.Equal(t, int64(2), afterVersion, "touch_plan_trial_profiles must bump record_version on UPDATE")
	assert.NotEqual(t, beforeUpdatedAt, afterUpdatedAt, "touch_plan_trial_profiles must update updated_at")
}

// CA5a-DB-05: null limit values stored correctly (inherit semantics)
func TestPlanTrialProfileRepository_NullLimit_StoredAsNull(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	ctx := context.Background()
	repo := newPlanRepo(pool)

	wfl := 10
	wflp := &wfl
	_, err := repo.PatchTrialProfile(ctx, domain.PlanPro, domain.TrialProfileReducedPlan,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &wflp, RecordVersion: 1})
	require.NoError(t, err)

	var nilWfl *int
	_, err = repo.PatchTrialProfile(ctx, domain.PlanPro, domain.TrialProfileReducedPlan,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &nilWfl, RecordVersion: 2})
	require.NoError(t, err)

	var stored *int
	err = rawPool.QueryRow(ctx,
		`SELECT workflow_template_limit FROM plan_trial_profiles
		  WHERE plan_code = 'pro' AND profile = 'reduced_plan'`).Scan(&stored)
	require.NoError(t, err)
	assert.Nil(t, stored, "null workflow_template_limit must be stored as DB NULL (= inherit plan value)")
}

// CA-NOEVT-01/05: no outbox_events table, no RLS GUC ───────────────

// Scenarios CA-NOEVT-01, CA-NOEVT-05
func TestDatabase_NoOutboxTable_NoRLSGUC(t *testing.T) {
	t.Parallel()
	_, rawPool := setupTestDB(t)
	ctx := context.Background()

	var exists bool
	err := rawPool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM information_schema.tables
         WHERE table_schema='public' AND table_name='outbox_events')`).Scan(&exists)
	require.NoError(t, err)
	assert.False(t, exists, "catalog-admin must have no outbox_events table (LLD §7)")

	var guc string
	err = rawPool.QueryRow(ctx,
		"SELECT COALESCE(current_setting('app.tenant_id', true), '')").Scan(&guc)
	require.NoError(t, err)
	assert.Empty(t, guc, "catalog-admin never sets app.tenant_id GUC — no RLS (LLD §7)")
}
