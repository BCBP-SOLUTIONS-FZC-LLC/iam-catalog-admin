package domain

import (
	"regexp"
	"time"

	"github.com/google/uuid"
)

// Role is a named permission level in the platform. Platform default roles
// have TenantID = nil and are available to all tenants; tenant custom roles
// have TenantID set and are visible only to that tenant.
type Role struct {
	ID           uuid.UUID
	Name         string // immutable after creation
	DisplayName  string
	TenantID     *uuid.UUID // nil = platform default
	RequiresMFA  bool
	IsActive     bool
	IsAssignable bool // false for the special "member" role
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// IsPlatformDefault reports whether this role is a platform-managed default
// (available to all tenants) as opposed to a tenant custom role.
func (r *Role) IsPlatformDefault() bool { return r.TenantID == nil }

// RolePatch is the partial-update payload for CAT-R3.
// nil pointer = field absent (no change).
type RolePatch struct {
	DisplayName *string
	RequiresMFA *bool
	IsActive    *bool
}

// roleNamePattern validates the role name format: lowercase alphanumeric and
// underscores only, 1–64 characters. Enforced redundantly by DB CHECK constraint.
var roleNamePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// reservedRoleNames are names that cannot be used for tenant custom roles.
// "member" is a platform-managed derived role that cannot be assigned; returning
// it as a 400 (not 409) distinguishes the reservation from a naming conflict.
var reservedRoleNames = map[string]bool{
	"member": true,
}

// ValidateRoleName returns a validation error unless name matches the allowed
// format and is not a reserved name.
func ValidateRoleName(name string) error {
	if !roleNamePattern.MatchString(name) {
		return NewError(ErrValidation, "role name must be 1–64 characters of lowercase letters, digits, or underscores").
			WithDetails(map[string]any{"field": "name"})
	}
	if reservedRoleNames[name] {
		return NewError(ErrValidation, "member is a reserved role name and cannot be used for custom roles").
			WithDetails(map[string]any{"field": "name"})
	}
	return nil
}
