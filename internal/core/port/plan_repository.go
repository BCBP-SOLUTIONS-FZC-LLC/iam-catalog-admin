package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// PlanRepository owns the global plans catalog (LLD §4.2). Reads are
// unauthenticated at the DB layer; writes are gated to platform_operator
// via CAT-5, PATCH-only (PLAN-4 — no create/delete, the tier set is fixed
// to the tenant_plan ENUM).
type PlanRepository interface {
	List(ctx context.Context) ([]domain.Plan, error)
	FindByCode(ctx context.Context, code domain.TenantPlan) (*domain.Plan, error)
	Update(ctx context.Context, code domain.TenantPlan, patch *domain.PlanPatch) (*domain.Plan, error)
	// PatchTrialProfile is CAT-5a (CD-51) — edit one trial profile row.
	// Optimistic-locked on record_version; enqueues an AL-5 audit entry in
	// the same transaction as the UPDATE.
	PatchTrialProfile(ctx context.Context, code domain.TenantPlan, profile domain.TrialProfileName, patch *domain.TrialProfilePatch) (*domain.TrialProfile, error)
}
