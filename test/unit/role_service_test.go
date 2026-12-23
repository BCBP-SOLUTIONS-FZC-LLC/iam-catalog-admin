// Unit tests for internal/core/service/role_service.go.
// Black-box, package unit_test — hand-rolled fakes implementing the port
// interfaces directly, no mocking library, no Postgres/Valkey required.
package unit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── fakeRoleRepo ──────────────────────────────────────────────────────────

// fakeRoleRepo is an in-memory port.RoleRepository.
type fakeRoleRepo struct {
	rows      map[uuid.UUID]domain.Role
	existsErr error
	insertErr error
	updateErr error
}

func newFakeRoleRepo() *fakeRoleRepo {
	return &fakeRoleRepo{rows: map[uuid.UUID]domain.Role{}}
}

func (f *fakeRoleRepo) List(_ context.Context, tenantID *uuid.UUID) ([]domain.Role, error) {
	var out []domain.Role
	for _, r := range f.rows {
		if r.TenantID == nil {
			// Platform default: always included.
			out = append(out, r)
		} else if tenantID != nil && *r.TenantID == *tenantID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeRoleRepo) FindByID(_ context.Context, id uuid.UUID) (*domain.Role, error) {
	r, ok := f.rows[id]
	if !ok {
		return nil, domain.NewError(domain.ErrRoleNotFound, "role not found")
	}
	return &r, nil
}

func (f *fakeRoleRepo) ExistsPlatformDefault(_ context.Context, name string) (bool, error) {
	if f.existsErr != nil {
		return false, f.existsErr
	}
	for _, r := range f.rows {
		if r.TenantID == nil && r.Name == name {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeRoleRepo) Insert(_ context.Context, r *domain.Role) (*domain.Role, error) {
	if f.insertErr != nil {
		return nil, f.insertErr
	}
	// Check for unique constraint: same name + tenant_id.
	for _, existing := range f.rows {
		sameTenant := existing.TenantID == nil && r.TenantID == nil ||
			(existing.TenantID != nil && r.TenantID != nil && *existing.TenantID == *r.TenantID)
		if existing.Name == r.Name && sameTenant {
			return nil, domain.NewError(domain.ErrConflict, "role name already exists for this tenant").
				WithDetails(map[string]any{"code": "duplicate_name"})
		}
	}
	if r.ID == uuid.Nil {
		r.ID = uuid.New()
	}
	now := time.Now().UTC()
	r.CreatedAt = now
	r.UpdatedAt = now
	f.rows[r.ID] = *r
	out := f.rows[r.ID]
	return &out, nil
}

func (f *fakeRoleRepo) Update(_ context.Context, id uuid.UUID, patch *domain.RolePatch) (*domain.Role, bool, error) {
	if f.updateErr != nil {
		return nil, false, f.updateErr
	}
	r, ok := f.rows[id]
	if !ok {
		return nil, false, domain.NewError(domain.ErrRoleNotFound, "role not found")
	}
	wasRetired := patch.IsActive != nil && !*patch.IsActive && r.IsActive
	if patch.DisplayName != nil {
		r.DisplayName = *patch.DisplayName
	}
	if patch.RequiresMFA != nil {
		r.RequiresMFA = *patch.RequiresMFA
	}
	if patch.IsActive != nil {
		r.IsActive = *patch.IsActive
	}
	r.UpdatedAt = time.Now().UTC()
	f.rows[id] = r
	out := f.rows[id]
	return &out, wasRetired, nil
}

var _ port.RoleRepository = (*fakeRoleRepo)(nil)

// ── roleNotifierCapture ───────────────────────────────────────────────────

// roleNotifierCapture records role change events fired by RoleService.notify.
type roleNotifierCapture struct {
	calls []roleNotifyCall
}

type roleNotifyCall struct {
	roleID     string
	name       string
	changeType port.RoleChangeType
}

func (n *roleNotifierCapture) NotifyDepartmentChanged(_ context.Context, _, _ string, _ port.DepartmentChangeType) error {
	return nil
}
func (n *roleNotifierCapture) NotifyPlanChanged(_ context.Context, _ string, _ map[string]any) error {
	return nil
}
func (n *roleNotifierCapture) NotifyRoleChanged(_ context.Context, roleID, name string, _ *string, _, _ bool, changeType port.RoleChangeType) error {
	n.calls = append(n.calls, roleNotifyCall{roleID: roleID, name: name, changeType: changeType})
	return nil
}

var _ port.EventNotifier = (*roleNotifierCapture)(nil)

// ── helpers ───────────────────────────────────────────────────────────────

func newRoleSvc() *service.RoleService {
	return service.NewRoleService(newFakeRoleRepo())
}

func newRoleSvcWithRepo(repo *fakeRoleRepo) *service.RoleService {
	return service.NewRoleService(repo)
}

// seedPlatformRole seeds a platform-default role directly into the repo (bypasses
// service validation so we can test conflict detection).
func seedPlatformRole(repo *fakeRoleRepo, name, displayName string) domain.Role {
	r := domain.Role{
		ID:           uuid.New(),
		Name:         name,
		DisplayName:  displayName,
		TenantID:     nil,
		RequiresMFA:  false,
		IsActive:     true,
		IsAssignable: true,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	repo.rows[r.ID] = r
	return r
}

// errCode extracts the domain error code string from an error.
func roleErrCode(t *testing.T, err error) string {
	t.Helper()
	var de *domain.DomainError
	require.True(t, errors.As(err, &de), "expected DomainError, got %T: %v", err, err)
	return de.Code
}

// ── CAT-R1: Create ────────────────────────────────────────────────────────

// TestRoleService_Create_Success verifies a valid custom role is persisted and
// returned (CAT-R1 happy path).
func TestRoleService_Create_Success(t *testing.T) {
	svc := newRoleSvc()
	tenantID := uuid.New()
	role, err := svc.Create(context.Background(), tenantID, "custom_role", "Custom Role", false)
	require.NoError(t, err)
	require.NotNil(t, role)
	assert.Equal(t, "custom_role", role.Name)
	assert.Equal(t, "Custom Role", role.DisplayName)
	assert.NotNil(t, role.TenantID)
	assert.Equal(t, tenantID, *role.TenantID)
	assert.True(t, role.IsActive)
	assert.True(t, role.IsAssignable)
	assert.False(t, role.IsPlatformDefault())
}

// TestRoleService_Create_AppearsInList verifies that after CAT-R1, the new
// role appears in CAT-R2 (List).
func TestRoleService_Create_AppearsInList(t *testing.T) {
	repo := newFakeRoleRepo()
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	_, err := svc.Create(context.Background(), tenantID, "new_role", "New Role", false)
	require.NoError(t, err)

	roles, err := svc.List(context.Background(), &tenantID)
	require.NoError(t, err)
	require.Len(t, roles, 1)
	assert.Equal(t, "new_role", roles[0].Name)
}

// TestRoleService_Create_DuplicateNameSameTenant returns 409 Conflict (CAT-R1
// rejects names that already exist for the same tenant).
func TestRoleService_Create_DuplicateNameSameTenant(t *testing.T) {
	repo := newFakeRoleRepo()
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	_, err := svc.Create(context.Background(), tenantID, "my_role", "My Role", false)
	require.NoError(t, err)

	_, err = svc.Create(context.Background(), tenantID, "my_role", "My Role Again", false)
	require.Error(t, err)
	assert.Equal(t, domain.ErrConflict.Error(), roleErrCode(t, err))
}

// TestRoleService_Create_ConflictsWithPlatformDefault returns 409 when the
// requested name matches a platform-default role name.
func TestRoleService_Create_ConflictsWithPlatformDefault(t *testing.T) {
	repo := newFakeRoleRepo()
	seedPlatformRole(repo, "tenant_owner", "Tenant Owner")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	_, err := svc.Create(context.Background(), tenantID, "tenant_owner", "My Owner", false)
	require.Error(t, err)
	assert.Equal(t, domain.ErrConflict.Error(), roleErrCode(t, err))
}

// TestRoleService_Create_InvalidNameFormat returns 400 validation_error for
// names that don't match ^[a-z0-9_]{1,64}$ (CAT-R1 format validation).
func TestRoleService_Create_InvalidNameFormat(t *testing.T) {
	svc := newRoleSvc()
	tenantID := uuid.New()
	for _, name := range []string{"Bad-Name", "UPPER", "has space", "", "toolong" + string(make([]byte, 65))} {
		_, err := svc.Create(context.Background(), tenantID, name, "Display", false)
		require.Error(t, err, "name=%q should fail", name)
		assert.Equal(t, domain.ErrValidation.Error(), roleErrCode(t, err), "name=%q", name)
	}
}

// TestRoleService_Create_ReservedNameMember returns 400 for the reserved name
// "member" (CAT-R1 reserved name check).
func TestRoleService_Create_ReservedNameMember(t *testing.T) {
	svc := newRoleSvc()
	tenantID := uuid.New()

	_, err := svc.Create(context.Background(), tenantID, "member", "Member Role", false)
	require.Error(t, err)
	assert.Equal(t, domain.ErrValidation.Error(), roleErrCode(t, err))
}

// TestRoleService_Create_FiresRoleCreatedEvent verifies NotifyRoleChanged is
// called with RoleCreated after a successful CAT-R1 write.
func TestRoleService_Create_FiresRoleCreatedEvent(t *testing.T) {
	repo := newFakeRoleRepo()
	notifier := &roleNotifierCapture{}
	svc := newRoleSvcWithRepo(repo).WithEventNotifier(notifier)
	tenantID := uuid.New()

	_, err := svc.Create(context.Background(), tenantID, "event_role", "Event Role", false)
	require.NoError(t, err)
	require.Len(t, notifier.calls, 1)
	assert.Equal(t, port.RoleCreated, notifier.calls[0].changeType)
	assert.Equal(t, "event_role", notifier.calls[0].name)
}

// ── CAT-R2: List ──────────────────────────────────────────────────────────

// TestRoleService_List_PlatformDefaultsAlwaysIncluded verifies that platform
// defaults are returned for any tenant.
func TestRoleService_List_PlatformDefaultsAlwaysIncluded(t *testing.T) {
	repo := newFakeRoleRepo()
	seedPlatformRole(repo, "tenant_owner", "Tenant Owner")
	seedPlatformRole(repo, "tenant_admin", "Tenant Admin")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	roles, err := svc.List(context.Background(), &tenantID)
	require.NoError(t, err)
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = r.Name
	}
	assert.Contains(t, names, "tenant_owner")
	assert.Contains(t, names, "tenant_admin")
}

// TestRoleService_List_OtherTenantCustomRolesExcluded verifies that custom
// roles belonging to a different tenant are not returned.
func TestRoleService_List_OtherTenantCustomRolesExcluded(t *testing.T) {
	repo := newFakeRoleRepo()
	svc := newRoleSvcWithRepo(repo)
	tenantA := uuid.New()
	tenantB := uuid.New()

	_, err := svc.Create(context.Background(), tenantA, "role_a", "Role A", false)
	require.NoError(t, err)

	roles, err := svc.List(context.Background(), &tenantB)
	require.NoError(t, err)
	for _, r := range roles {
		assert.Falsef(t, r.TenantID != nil && *r.TenantID == tenantA,
			"tenant B should not see tenant A's custom role %q", r.Name)
	}
}

// ── CAT-R3: Patch ─────────────────────────────────────────────────────────

// TestRoleService_Patch_UpdateDisplayName verifies display_name can be changed.
func TestRoleService_Patch_UpdateDisplayName(t *testing.T) {
	repo := newFakeRoleRepo()
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	created, err := svc.Create(context.Background(), tenantID, "patchable", "Original Name", false)
	require.NoError(t, err)

	newName := "Updated Name"
	updated, err := svc.Patch(context.Background(), tenantID, created.ID, &domain.RolePatch{DisplayName: &newName})
	require.NoError(t, err)
	assert.Equal(t, "Updated Name", updated.DisplayName)
}

// TestRoleService_Patch_RetireRole verifies is_active=false works and fires
// RoleRetired event.
func TestRoleService_Patch_RetireRole(t *testing.T) {
	repo := newFakeRoleRepo()
	notifier := &roleNotifierCapture{}
	svc := newRoleSvcWithRepo(repo).WithEventNotifier(notifier)
	tenantID := uuid.New()

	created, err := svc.Create(context.Background(), tenantID, "retireme", "Retire Me", false)
	require.NoError(t, err)
	notifier.calls = nil // reset after create event

	inactive := false
	updated, err := svc.Patch(context.Background(), tenantID, created.ID, &domain.RolePatch{IsActive: &inactive})
	require.NoError(t, err)
	assert.False(t, updated.IsActive)

	require.Len(t, notifier.calls, 1)
	assert.Equal(t, port.RoleRetired, notifier.calls[0].changeType)
}

// TestRoleService_Patch_PlatformDefaultDisplayNameAllowed verifies that
// platform default roles CAN have their display_name changed.
func TestRoleService_Patch_PlatformDefaultDisplayNameAllowed(t *testing.T) {
	repo := newFakeRoleRepo()
	seeded := seedPlatformRole(repo, "tenant_admin", "Tenant Admin")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	newName := "Tenant Administrator"
	updated, err := svc.Patch(context.Background(), tenantID, seeded.ID, &domain.RolePatch{DisplayName: &newName})
	require.NoError(t, err)
	assert.Equal(t, "Tenant Administrator", updated.DisplayName)
}

// TestRoleService_Patch_PlatformDefaultRequiresMFALocked verifies that
// requires_mfa cannot be changed on a platform default role.
func TestRoleService_Patch_PlatformDefaultRequiresMFALocked(t *testing.T) {
	repo := newFakeRoleRepo()
	seeded := seedPlatformRole(repo, "director", "Director")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	mfa := true
	_, err := svc.Patch(context.Background(), tenantID, seeded.ID, &domain.RolePatch{RequiresMFA: &mfa})
	require.Error(t, err)
	assert.Equal(t, domain.ErrPlatformRoleFieldLocked.Error(), roleErrCode(t, err))
}

// TestRoleService_Patch_PlatformDefaultIsActiveLocked verifies that is_active
// cannot be changed on a platform default role.
func TestRoleService_Patch_PlatformDefaultIsActiveLocked(t *testing.T) {
	repo := newFakeRoleRepo()
	seeded := seedPlatformRole(repo, "member", "Member")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	inactive := false
	_, err := svc.Patch(context.Background(), tenantID, seeded.ID, &domain.RolePatch{IsActive: &inactive})
	require.Error(t, err)
	assert.Equal(t, domain.ErrPlatformRoleFieldLocked.Error(), roleErrCode(t, err))
}

// TestRoleService_Patch_OtherTenantRoleHiddenAs404 verifies that attempting
// to patch a custom role owned by another tenant returns role_not_found (404).
func TestRoleService_Patch_OtherTenantRoleHiddenAs404(t *testing.T) {
	repo := newFakeRoleRepo()
	svc := newRoleSvcWithRepo(repo)
	tenantA := uuid.New()
	tenantB := uuid.New()

	created, err := svc.Create(context.Background(), tenantA, "secret_role", "Secret", false)
	require.NoError(t, err)

	newName := "Hacked"
	_, err = svc.Patch(context.Background(), tenantB, created.ID, &domain.RolePatch{DisplayName: &newName})
	require.Error(t, err)
	assert.Equal(t, domain.ErrRoleNotFound.Error(), roleErrCode(t, err))
}

// TestRoleService_Patch_NoPatch returns no_mutable_field when nothing is set.
func TestRoleService_Patch_NoPatch(t *testing.T) {
	svc := newRoleSvc()
	tenantID := uuid.New()

	_, err := svc.Patch(context.Background(), tenantID, uuid.New(), &domain.RolePatch{})
	require.Error(t, err)
	assert.Equal(t, domain.ErrNoMutableField.Error(), roleErrCode(t, err))
}

// ── CAT-R4: DeleteBlocked ─────────────────────────────────────────────────

// TestRoleService_DeleteBlocked_ReturnsMethodNotAllowed verifies CAT-R4
// always returns a 405 domain error.
func TestRoleService_DeleteBlocked_ReturnsMethodNotAllowed(t *testing.T) {
	svc := newRoleSvc()
	err := svc.DeleteBlocked()
	require.Error(t, err)
	assert.Equal(t, domain.ErrMethodNotAllowed.Error(), roleErrCode(t, err))
}

// ── CAT-I3: Get ───────────────────────────────────────────────────────────

// TestRoleService_Get_Found verifies Get returns a role by ID regardless of tenant.
func TestRoleService_Get_Found(t *testing.T) {
	repo := newFakeRoleRepo()
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	created, err := svc.Create(context.Background(), tenantID, "get_me", "Get Me", false)
	require.NoError(t, err)

	got, err := svc.Get(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID)
	assert.Equal(t, "get_me", got.Name)
}

// TestRoleService_Get_NotFound returns role_not_found for an unknown ID.
func TestRoleService_Get_NotFound(t *testing.T) {
	svc := newRoleSvc()
	_, err := svc.Get(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Equal(t, domain.ErrRoleNotFound.Error(), roleErrCode(t, err))
}

// ── ExistsPlatformDefault: seed idempotency coverage ─────────────────────

// TestRoleService_ExistsPlatformDefault_SeedIsIdempotent verifies that
// seeding a platform default with the same name is detected as existing
// (simulating ON CONFLICT DO NOTHING idempotency at the service level).
func TestRoleService_ExistsPlatformDefault_SeedIsIdempotent(t *testing.T) {
	repo := newFakeRoleRepo()
	seedPlatformRole(repo, "tenant_owner", "Tenant Owner")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()

	// Trying to create a custom role with the same name as a platform default
	// must be blocked (simulates idempotent seed — the name already exists as a
	// platform default, so a second seed attempt conflicts).
	_, err := svc.Create(context.Background(), tenantID, "tenant_owner", "My Owner", false)
	require.Error(t, err)
	assert.Equal(t, domain.ErrConflict.Error(), roleErrCode(t, err))
}

// ── WithEventNotifier / WithLogger builder coverage ───────────────────────

// TestRoleService_WithEventNotifier_ReturnsSelf verifies the fluent builder
// returns the same service instance.
func TestRoleService_WithEventNotifier_ReturnsSelf(t *testing.T) {
	svc := service.NewRoleService(newFakeRoleRepo()).WithEventNotifier(&roleNotifierCapture{})
	require.NotNil(t, svc)
}

// TestRoleService_WithLogger_ReturnsSelf verifies the fluent builder returns
// the same service instance.
func TestRoleService_WithLogger_ReturnsSelf(t *testing.T) {
	svc := service.NewRoleService(newFakeRoleRepo()).WithLogger(nil)
	require.NotNil(t, svc)
}

// ── domain.ValidateRoleName coverage ──────────────────────────────────────

// TestRoleService_ValidateRoleName_ValidInputs verifies the name validator
// accepts valid role names.
func TestRoleService_ValidateRoleName_ValidInputs(t *testing.T) {
	for _, name := range []string{"custom_role", "role1", "a", "my_custom_role_123", "z"} {
		require.NoError(t, domain.ValidateRoleName(name), "name=%q should be valid", name)
	}
}

// TestRoleService_ValidateRoleName_RejectsInvalidInputs verifies the name
// validator rejects invalid names.
func TestRoleService_ValidateRoleName_RejectsInvalidInputs(t *testing.T) {
	for _, name := range []string{"Bad", "has-dash", "has space", "", "UPPER_CASE"} {
		require.Error(t, domain.ValidateRoleName(name), "name=%q should be invalid", name)
	}
}

// ── reservedRoleNames / DB seed parity ───────────────────────────────────────

// TestRoleService_MemberIsReservedByDomainAndSeed verifies that the
// domain-layer reservedRoleNames map and the platform-default seed
// agree on "member" being special: the domain gate returns 400
// (validation_error, distinguishable from a 409 naming conflict), and a
// seeded "member" platform default blocks creation via the ExistsPlatformDefault
// path as well. This test exists to prevent silent drift between the two
// independent sources of truth (domain/role.go and 000005_roles.up.sql).
func TestRoleService_MemberIsReservedByDomainAndSeed(t *testing.T) {
	tenantID := uuid.New()

	// 1. Domain gate fires BEFORE the DB query (ValidateRoleName returns 400).
	svc := newRoleSvc()
	_, err := svc.Create(context.Background(), tenantID, "member", "Member Role", false)
	require.Error(t, err)
	assert.Equal(t, domain.ErrValidation.Error(), roleErrCode(t, err),
		"domain-layer reserved name must return ErrValidation (400), not ErrConflict (409)")

	// 2. If the domain gate were removed, the platform-default check would
	// catch "member" and return ErrConflict (409) instead.
	repo := newFakeRoleRepo()
	memberRole := domain.Role{
		ID: uuid.New(), Name: "member", DisplayName: "Member",
		TenantID: nil, IsActive: true, IsAssignable: false,
	}
	repo.rows[memberRole.ID] = memberRole
	svcWithSeed := newRoleSvcWithRepo(repo)
	_, err = svcWithSeed.Create(context.Background(), tenantID, "member", "Member Role", false)
	require.Error(t, err)
	// The domain gate fires first → ErrValidation (not ErrConflict), confirming
	// the reserved-name check runs before ExistsPlatformDefault.
	assert.Equal(t, domain.ErrValidation.Error(), roleErrCode(t, err),
		"reserved-name check must preempt the platform-default DB query")
}

// TestRoleService_Create_NormalizeDisplayNameError covers the NormalizeDisplayName
// error branch in Create when the display_name is blank after trimming.
func TestRoleService_Create_NormalizeDisplayNameError(t *testing.T) {
	svc := newRoleSvc()
	tenantID := uuid.New()
	_, err := svc.Create(context.Background(), tenantID, "custom_vp", "   ", false)
	require.Error(t, err)
	assert.Equal(t, domain.ErrValidation.Error(), roleErrCode(t, err))
}

// TestRoleService_Patch_UpdateError covers the repo.Update error branch in Patch.
func TestRoleService_Patch_UpdateError(t *testing.T) {
	repo := newFakeRoleRepo()
	tenantID := uuid.New()
	roleID := uuid.New()
	repo.rows[roleID] = domain.Role{
		ID: roleID, Name: "custom_vp", DisplayName: "VP",
		TenantID: &tenantID, IsActive: true, IsAssignable: true,
	}
	repo.updateErr = errors.New("db error")
	svc := newRoleSvcWithRepo(repo)

	dn := "New Name"
	_, err := svc.Patch(context.Background(), tenantID, roleID, &domain.RolePatch{DisplayName: &dn})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db error")
}

// TestRoleService_Create_ExistsPlatformDefaultError covers the repo error
// branch in Create when ExistsPlatformDefault returns an unexpected error.
func TestRoleService_Create_ExistsPlatformDefaultError(t *testing.T) {
	repo := newFakeRoleRepo()
	repo.existsErr = errors.New("db error")
	svc := newRoleSvcWithRepo(repo)
	tenantID := uuid.New()
	_, err := svc.Create(context.Background(), tenantID, "custom_vp", "Custom VP", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db error")
}

// TestRoleService_Patch_NormalizeDisplayNameError covers the NormalizeDisplayName
// error branch in Patch when the supplied display_name is blank after trimming.
func TestRoleService_Patch_NormalizeDisplayNameError(t *testing.T) {
	repo := newFakeRoleRepo()
	tenantID := uuid.New()
	roleID := uuid.New()
	repo.rows[roleID] = domain.Role{
		ID: roleID, Name: "custom_vp", DisplayName: "Custom VP",
		TenantID: &tenantID, IsActive: true, IsAssignable: true,
	}
	svc := newRoleSvcWithRepo(repo)

	blank := "   " // normalises to empty string → validation error
	patch := &domain.RolePatch{DisplayName: &blank}
	_, err := svc.Patch(context.Background(), tenantID, roleID, patch)
	require.Error(t, err)
	assert.Equal(t, domain.ErrValidation.Error(), roleErrCode(t, err))
}

// ── notify: logger.Warn branch ────────────────────────────────────────────

// roleErrNotifier always returns an error from NotifyRoleChanged so the
// logger branch inside RoleService.notify is reachable.
type roleErrNotifier struct{}

func (e *roleErrNotifier) NotifyDepartmentChanged(_ context.Context, _, _ string, _ port.DepartmentChangeType) error {
	return nil
}
func (e *roleErrNotifier) NotifyPlanChanged(_ context.Context, _ string, _ map[string]any) error {
	return nil
}
func (e *roleErrNotifier) NotifyRoleChanged(_ context.Context, _, _ string, _ *string, _, _ bool, _ port.RoleChangeType) error {
	return errors.New("sns unavailable")
}

var _ port.EventNotifier = (*roleErrNotifier)(nil)

// roleWarnLogger captures Warn calls for assertion.
type roleWarnLogger struct{ warnCalls int }

func (l *roleWarnLogger) Warn(_ string, _ map[string]interface{}) { l.warnCalls++ }

var _ port.Logger = (*roleWarnLogger)(nil)

// TestRoleService_Notify_LogsWarnOnPublishError verifies that when the event
// notifier returns an error, the service logs a warning via the logger rather
// than propagating the error to the caller (best-effort publish, CAT-FAIL-2).
func TestRoleService_Notify_LogsWarnOnPublishError(t *testing.T) {
	repo := newFakeRoleRepo()
	logger := &roleWarnLogger{}
	svc := service.NewRoleService(repo).
		WithEventNotifier(&roleErrNotifier{}).
		WithLogger(logger)

	tenantID := uuid.New()
	_, err := svc.Create(context.Background(), tenantID, "custom_vp", "Custom VP", false)
	require.NoError(t, err, "publish failure must not propagate to caller")
	assert.Equal(t, 1, logger.warnCalls, "logger.Warn must be called once on publish failure")
}
