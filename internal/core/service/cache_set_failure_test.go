package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// setFailingCache misses every Get and fails every Set, like a Valkey that
// is reachable for reads but rejects writes (e.g. OOM with noeviction).
type setFailingCache struct{ recordingCache }

func (c *setFailingCache) Set(context.Context, string, []byte, time.Duration) error {
	return errors.New("OOM command not allowed")
}

type listDeptRepo struct{ depts []domain.Department }

func (r listDeptRepo) List(context.Context, bool) ([]domain.Department, error) { return r.depts, nil }
func (r listDeptRepo) FindByID(context.Context, uuid.UUID) (*domain.Department, error) {
	return nil, nil
}
func (r listDeptRepo) Insert(context.Context, *domain.Department) (*domain.Department, error) {
	return nil, nil
}
func (r listDeptRepo) Update(context.Context, uuid.UUID, *string, *bool, int64) (*domain.Department, error) {
	return nil, nil
}

type listPlanRepo struct{ plans []domain.Plan }

func (r listPlanRepo) List(context.Context) ([]domain.Plan, error) { return r.plans, nil }
func (r listPlanRepo) FindByCode(context.Context, domain.TenantPlan) (*domain.Plan, error) {
	return nil, nil
}
func (r listPlanRepo) Update(context.Context, domain.TenantPlan, *domain.PlanPatch) (*domain.Plan, error) {
	return nil, nil
}
func (r listPlanRepo) PatchTrialProfile(context.Context, domain.TenantPlan, domain.TrialProfileName, *domain.TrialProfilePatch) (*domain.TrialProfile, error) {
	return nil, nil
}

// A cache Set failure is advisory (CAT-FAIL-1): the read still succeeds from
// Postgres, and the failure is logged so a degraded Valkey is visible.
func TestDepartmentList_CacheSetFailureLoggedAndServedFromDB(t *testing.T) {
	log := &recordingLogger{}
	repo := listDeptRepo{depts: []domain.Department{{ID: uuid.New(), Code: "OPS", Name: "Ops", IsActive: true}}}
	s := NewDepartmentService(repo, &setFailingCache{}).WithLogger(log)

	got, err := s.List(context.Background(), true)
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, 1, log.count())

	// Without a logger the failure is still tolerated.
	got, err = NewDepartmentService(repo, &setFailingCache{}).List(context.Background(), false)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

func TestPlanList_CacheSetFailureLoggedAndServedFromDB(t *testing.T) {
	log := &recordingLogger{}
	repo := listPlanRepo{plans: []domain.Plan{{Code: domain.PlanStarter, DisplayName: "Starter"}}}
	s := NewPlanService(repo, &setFailingCache{}).WithLogger(log)

	got, err := s.List(context.Background())
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, 1, log.count())
}
