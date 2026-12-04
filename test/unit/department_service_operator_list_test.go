// CAT-6a (LLD v1.64): the operator-console list is CAT-6's service read, so
// these pin the shared cat:departments cache behaviour both routes rely on.
package unit_test

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingDeptRepo counts List calls and returns a fixed, ordered slice.
type countingDeptRepo struct {
	*fakeDepartmentRepo
	lists int
	fixed []domain.Department
}

func (c *countingDeptRepo) List(ctx context.Context, activeOnly bool) ([]domain.Department, error) {
	c.lists++
	if c.fixed != nil {
		return append([]domain.Department(nil), c.fixed...), nil
	}
	return c.fakeDepartmentRepo.List(ctx, activeOnly)
}

func TestDepartmentService_List_RetiredIncludedUnlessActiveOnly(t *testing.T) {
	repo := newFakeDepartmentRepo()
	svc := service.NewDepartmentService(repo, newFakeCache())
	d, err := svc.Create(context.Background(), "OPS", "Ops", false)
	require.NoError(t, err)
	off := false
	_, err = svc.Patch(context.Background(), d.ID, nil, &off, d.RecordVersion)
	require.NoError(t, err)

	all, err := svc.List(context.Background(), false)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.False(t, all[0].IsActive)
	assert.EqualValues(t, 2, all[0].RecordVersion)

	active, err := svc.List(context.Background(), true)
	require.NoError(t, err)
	assert.Empty(t, active)
}

func TestDepartmentService_List_EmptyCatalog(t *testing.T) {
	svc := service.NewDepartmentService(newFakeDepartmentRepo(), newFakeCache())
	all, err := svc.List(context.Background(), false)
	require.NoError(t, err)
	assert.Empty(t, all)
}

func TestDepartmentService_List_CacheMissThenHit(t *testing.T) {
	repo := &countingDeptRepo{fakeDepartmentRepo: newFakeDepartmentRepo()}
	cache := newFakeCache()
	svc := service.NewDepartmentService(repo, cache)

	_, err := svc.List(context.Background(), false)
	require.NoError(t, err)
	assert.Equal(t, 1, repo.lists, "miss reads Postgres")
	require.NotEmpty(t, cache.values["cat:departments"])

	_, err = svc.List(context.Background(), false)
	require.NoError(t, err)
	_, err = svc.List(context.Background(), true)
	require.NoError(t, err)
	assert.Equal(t, 1, repo.lists, "hits (active_only true and false) share one cache entry; no second query")
	assert.Len(t, cache.values, 1, "only the cat:departments key exists, shared by CAT-6, CAT-6a and CAT-I1")
}

func TestDepartmentService_List_InvalidatedByCAT1AndCAT2(t *testing.T) {
	repo := &countingDeptRepo{fakeDepartmentRepo: newFakeDepartmentRepo()}
	cache := newFakeCache()
	svc := service.NewDepartmentService(repo, cache)
	ctx := context.Background()

	d, err := svc.Create(ctx, "INV", "Inv", false) // CAT-1
	require.NoError(t, err)
	_, _ = svc.List(ctx, false)
	require.NotEmpty(t, cache.values["cat:departments"])

	name := "Renamed"
	_, err = svc.Patch(ctx, d.ID, &name, nil, d.RecordVersion) // CAT-2
	require.NoError(t, err)
	assert.Empty(t, cache.values["cat:departments"], "CAT-2 invalidates")

	got, err := svc.List(ctx, false)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "Renamed", got[0].Name, "next read sees the write, with its bumped version")
	assert.EqualValues(t, 2, got[0].RecordVersion)
}

func TestDepartmentService_List_PreservesRepositoryOrder(t *testing.T) {
	mk := func(code string) domain.Department {
		return domain.Department{ID: uuid.New(), Code: code, Name: code, IsActive: code != "B", RecordVersion: 1}
	}
	repo := &countingDeptRepo{fakeDepartmentRepo: newFakeDepartmentRepo(), fixed: []domain.Department{mk("A"), mk("B"), mk("C")}}
	svc := service.NewDepartmentService(repo, newFakeCache())
	for i := 0; i < 2; i++ { // miss, then cache hit: same order
		got, err := svc.List(context.Background(), false)
		require.NoError(t, err)
		require.Len(t, got, 3)
		assert.Equal(t, []string{"A", "B", "C"}, []string{got[0].Code, got[1].Code, got[2].Code})
	}
}

func TestDepartmentService_Retire_DoesNotTouchOtherDepartments(t *testing.T) {
	repo := newFakeDepartmentRepo()
	svc := service.NewDepartmentService(repo, newFakeCache())
	ctx := context.Background()
	a, _ := svc.Create(ctx, "KEEP", "Keep", false)
	b, _ := svc.Create(ctx, "GONE", "Gone", false)
	off := false
	_, err := svc.Patch(ctx, b.ID, nil, &off, b.RecordVersion)
	require.NoError(t, err)
	kept, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	assert.True(t, kept.IsActive)
	assert.Equal(t, a.RecordVersion, kept.RecordVersion)
}
