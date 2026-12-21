package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/google/uuid"
)

// RoleRepository owns the global roles catalog (ADR-0009). Platform default
// roles have tenant_id = NULL; tenant custom roles have tenant_id set.
// No RLS — the roles table has application-level tenant scoping only.
type RoleRepository interface {
	// List returns platform default roles + tenant custom roles when tenantID is
	// non-nil. When tenantID is nil, only platform defaults are returned.
	List(ctx context.Context, tenantID *uuid.UUID) ([]domain.Role, error)

	// FindByID returns any role by ID regardless of tenant (used for internal
	// reads and before-patch lookups). Service layer enforces tenant visibility.
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Role, error)

	// ExistsPlatformDefault reports whether a platform default role with the
	// given name exists. Used by Create to reject names that conflict with
	// platform defaults.
	ExistsPlatformDefault(ctx context.Context, name string) (bool, error)

	// Insert creates a new tenant custom role.
	Insert(ctx context.Context, r *domain.Role) (*domain.Role, error)

	// Update applies patch to the role and returns the updated row plus a bool
	// indicating whether this specific update transitioned is_active true→false
	// (a retire). The bool is derived from the row-locked pre-image inside the
	// same transaction as the write, so it is authoritative; the service must
	// use it for SNS notification instead of its own pre-lock snapshot to avoid
	// SNS event type diverging from the audit entry under concurrent updates.
	Update(ctx context.Context, id uuid.UUID, patch *domain.RolePatch) (*domain.Role, bool /* wasRetired */, error)
}
