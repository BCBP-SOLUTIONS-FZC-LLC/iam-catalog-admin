//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// CAT-6a / Q12 (LLD v1.64) against real Postgres.

func TestDepartmentRepository_List_OrderedByCodeRetiredIncluded(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newDeptRepo(pool)
	ctx := operatorCtx()

	z, err := repo.Insert(ctx, &domain.Department{Code: "ZZZ_LAST", Name: "Z", IsActive: true})
	require.NoError(t, err)
	_, err = repo.Insert(ctx, &domain.Department{Code: "AAA_FIRST", Name: "A", IsActive: true})
	require.NoError(t, err)
	off := false
	_, err = repo.Update(ctx, z.ID, nil, &off, z.RecordVersion)
	require.NoError(t, err)

	all, err := repo.List(ctx, false)
	require.NoError(t, err)
	codes := make([]string, len(all))
	for i, d := range all {
		codes[i] = d.Code
	}
	assert.True(t, sort.StringsAreSorted(codes), "stable ORDER BY code: %v", codes)
	assert.Equal(t, "AAA_FIRST", codes[0])
	assert.Equal(t, "ZZZ_LAST", codes[len(codes)-1])
	for _, d := range all {
		if d.Code == "ZZZ_LAST" {
			assert.False(t, d.IsActive, "retired is listed")
			assert.EqualValues(t, 2, d.RecordVersion)
		}
	}

	active, err := repo.List(ctx, true)
	require.NoError(t, err)
	for _, d := range active {
		assert.True(t, d.IsActive)
		assert.NotEqual(t, "ZZZ_LAST", d.Code)
	}
}

// Q12: retiring touches only that departments row. This service owns no
// tenant_departments or dept_memberships (Core does), so there is nothing to
// cascade to, and no other department changes.
func TestDepartmentRepository_Retire_IsNonCascading(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	repo := newDeptRepo(pool)
	ctx := operatorCtx()

	var n int
	require.NoError(t, raw.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables
		 WHERE table_schema = 'public' AND table_name IN ('tenant_departments','dept_memberships','group_dept_mappings')`).Scan(&n))
	assert.Zero(t, n, "tenant-side tables are not part of this service's schema")

	before, err := repo.List(ctx, false)
	require.NoError(t, err)
	target := before[0]
	off := false
	got, err := repo.Update(ctx, target.ID, nil, &off, target.RecordVersion)
	if target.IsSystem {
		require.Error(t, err, "seeded departments are system departments")
		assert.True(t, errors.Is(err, domain.ErrSystemDepartmentCannotBeRetired))
		cust, ierr := repo.Insert(ctx, &domain.Department{Code: "RETIRE_ME", Name: "R", IsActive: true})
		require.NoError(t, ierr)
		got, err = repo.Update(ctx, cust.ID, nil, &off, cust.RecordVersion)
		target = *cust
	}
	require.NoError(t, err)
	assert.False(t, got.IsActive)

	after, err := repo.List(ctx, false)
	require.NoError(t, err)
	byID := map[string]domain.Department{}
	for _, d := range before {
		byID[d.ID.String()] = d
	}
	for _, d := range after {
		if d.ID == target.ID {
			continue
		}
		prev, existed := byID[d.ID.String()]
		if existed {
			assert.Equal(t, prev.RecordVersion, d.RecordVersion, "other department %s untouched", d.Code)
			assert.Equal(t, prev.IsActive, d.IsActive)
		}
	}
}

// CAT-5a writes its own row: it must not bump the plan's record_version, and
// its 409 reports the trial-profile row's version, not the plan's.
func TestPlanRepository_TrialProfilePatch_DoesNotBumpPlanVersion(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newPlanRepo(pool)
	ctx := operatorCtx()

	before, err := repo.FindByCode(ctx, domain.PlanPro)
	require.NoError(t, err)

	v := 9
	vp := &v
	tp, err := repo.PatchTrialProfile(ctx, domain.PlanPro, domain.TrialProfileTrialSpecific,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 2, tp.RecordVersion)

	after, err := repo.FindByCode(ctx, domain.PlanPro)
	require.NoError(t, err)
	assert.Equal(t, before.RecordVersion, after.RecordVersion, "plan record_version unchanged by CAT-5a")
	assert.EqualValues(t, 2, after.TrialProfiles[domain.TrialProfileTrialSpecific].RecordVersion)
	assert.EqualValues(t, 1, after.TrialProfiles[domain.TrialProfileReducedPlan].RecordVersion, "sibling profile untouched")
}

func TestOptimisticLock_409CarriesTheConflictingRowsVersion(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	deptRepo, planRepo := newDeptRepo(pool), newPlanRepo(pool)
	ctx := operatorCtx()

	versionOf := func(err error) any {
		var de *domain.DomainError
		require.ErrorAs(t, err, &de)
		require.True(t, errors.Is(de.Cause, domain.ErrOptimisticLockConflict), "%v", err)
		return de.Details["record_version"]
	}

	// Bump the plan to version 2 so the plan and its profile differ.
	name := "Pro plan"
	_, err := planRepo.Update(ctx, domain.PlanPro, &domain.PlanPatch{DisplayName: &name, RecordVersion: 1})
	require.NoError(t, err)

	v := 3
	vp := &v
	_, err = planRepo.PatchTrialProfile(ctx, domain.PlanPro, domain.TrialProfileTrialSpecific,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &vp, RecordVersion: 99})
	assert.EqualValues(t, 1, versionOf(err), "CAT-5a: the profile row's version (1), not the plan's (2)")

	_, err = planRepo.Update(ctx, domain.PlanPro, &domain.PlanPatch{DisplayName: &name, RecordVersion: 99})
	assert.EqualValues(t, 2, versionOf(err), "CAT-5: the plan's version")

	d, err := deptRepo.Insert(ctx, &domain.Department{Code: "OCC_PG", Name: "Occ", IsActive: true})
	require.NoError(t, err)
	_, err = deptRepo.Update(ctx, d.ID, &name, nil, 99)
	assert.EqualValues(t, 1, versionOf(err), "CAT-2: the department's version")
}
