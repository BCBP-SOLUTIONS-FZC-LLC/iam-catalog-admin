//go:build integration

// plans.audit_query_window_days (migration 000003, LLD §4.2, CAT-D15).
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
		assert.EqualValues(t, 1, p.RecordVersion, "the backfill is not an operator edit and must not bump %s", p.Code)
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
