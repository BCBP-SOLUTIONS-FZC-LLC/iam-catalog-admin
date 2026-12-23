package service

import (
	"context"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/google/uuid"
)

// RoleService implements CAT-R1, CAT-R2, CAT-R3, CAT-R4, and CAT-I3.
// Roles are not cached at this service — this service IS the source of truth
// (hand-off §Cache). Downstream services cache CAT-I3 results themselves.
type RoleService struct {
	repo     port.RoleRepository
	notifier port.EventNotifier
	logger   port.Logger
}

func NewRoleService(repo port.RoleRepository) *RoleService {
	return &RoleService{repo: repo}
}

func (s *RoleService) WithEventNotifier(n port.EventNotifier) *RoleService {
	if n != nil {
		s.notifier = n
	}
	return s
}

func (s *RoleService) WithLogger(l port.Logger) *RoleService {
	s.logger = l
	return s
}

// List serves CAT-R2 (tenantID non-nil) and CAT-I3 list (tenantID may be nil).
// Returns platform defaults + tenant custom roles when tenantID is set;
// only platform defaults when tenantID is nil.
func (s *RoleService) List(ctx context.Context, tenantID *uuid.UUID) ([]domain.Role, error) {
	return s.repo.List(ctx, tenantID)
}

// Get serves CAT-I3 single (internal by ID, no tenant-scoping check).
func (s *RoleService) Get(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	return s.repo.FindByID(ctx, id)
}

// Create is CAT-R1 — add a custom role for the given tenant.
func (s *RoleService) Create(ctx context.Context, tenantID uuid.UUID, name, displayName string, requiresMFA bool) (*domain.Role, error) {
	if err := domain.ValidateRoleName(name); err != nil {
		return nil, err
	}
	dn, err := domain.NormalizeDisplayName("display_name", displayName)
	if err != nil {
		return nil, err
	}
	// Reject names that duplicate any platform default role name (409, not 400).
	exists, err := s.repo.ExistsPlatformDefault(ctx, name)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.NewError(domain.ErrConflict, "role name conflicts with a platform default role").
			WithDetails(map[string]any{"code": "duplicate_name"})
	}
	r := &domain.Role{
		Name:         name,
		DisplayName:  dn,
		TenantID:     &tenantID,
		RequiresMFA:  requiresMFA,
		IsActive:     true,
		IsAssignable: true,
	}
	created, err := s.repo.Insert(ctx, r)
	if err != nil {
		return nil, err
	}
	s.notify(ctx, created, port.RoleCreated)
	return created, nil
}

// Patch is CAT-R3 — update display_name, requires_mfa, or is_active.
// callerTenantID scopes the update: the role must be a platform default or
// owned by this tenant; other tenants' custom roles are hidden (returned as 404).
// Platform default roles: only display_name can be changed.
func (s *RoleService) Patch(ctx context.Context, callerTenantID uuid.UUID, id uuid.UUID, patch *domain.RolePatch) (*domain.Role, error) {
	if patch.DisplayName == nil && patch.RequiresMFA == nil && patch.IsActive == nil {
		return nil, domain.NewError(domain.ErrNoMutableField, "at least one of display_name, requires_mfa, or is_active must be provided").
			WithDetails(map[string]any{"code": "no_mutable_field"})
	}
	if patch.DisplayName != nil {
		dn, err := domain.NormalizeDisplayName("display_name", *patch.DisplayName)
		if err != nil {
			return nil, err
		}
		patch.DisplayName = &dn
	}

	role, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// Tenant scoping: custom roles of other tenants are hidden.
	if role.TenantID != nil && *role.TenantID != callerTenantID {
		return nil, domain.NewError(domain.ErrRoleNotFound, "role not found")
	}
	// Platform default roles: only display_name may be changed.
	if role.IsPlatformDefault() && (patch.RequiresMFA != nil || patch.IsActive != nil) {
		return nil, domain.NewError(domain.ErrPlatformRoleFieldLocked,
			"platform default roles: only display_name can be changed").
			WithDetails(map[string]any{"code": "platform_role_field_locked"})
	}

	// wasRetired is returned by the repo based on the row-locked pre-image,
	// not recomputed here from the stale FindByID snapshot. This ensures the
	// SNS event type always matches the audit entry written inside the same
	// transaction, even under concurrent updates to the same role.
	updated, wasRetired, err := s.repo.Update(ctx, id, patch)
	if err != nil {
		return nil, err
	}
	if wasRetired {
		s.notify(ctx, updated, port.RoleRetired)
	} else {
		s.notify(ctx, updated, port.RoleUpdated)
	}
	return updated, nil
}

// DeleteBlocked is CAT-R4 — always returns 405 (soft-delete via CAT-R3 is_active=false).
func (s *RoleService) DeleteBlocked() error {
	return domain.NewError(domain.ErrMethodNotAllowed, "roles cannot be deleted; retire via is_active=false")
}

const roleEventPublishTimeout = 3 * time.Second

func (s *RoleService) notify(ctx context.Context, r *domain.Role, changeType port.RoleChangeType) {
	if s.notifier == nil {
		return
	}
	var tenantIDStr *string
	if r.TenantID != nil {
		tid := r.TenantID.String()
		tenantIDStr = &tid
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), roleEventPublishTimeout)
	defer cancel()
	if err := s.notifier.NotifyRoleChanged(pubCtx, r.ID.String(), r.Name, tenantIDStr, r.RequiresMFA, r.IsActive, changeType); err != nil && s.logger != nil {
		s.logger.Warn("RoleCatalogChanged publish failed",
			map[string]interface{}{"role_id": r.ID.String(), "name": r.Name, "change_type": string(changeType), "error": err.Error()})
	}
}
