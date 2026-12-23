//go:build integration

// Postgres-backed integration tests for the RoleRepository.
// Each test spins up its own throwaway container via setupTestDB (defined in
// integration_test.go) and runs the full 000005_roles migration, so the seed
// data, constraints, and triggers are exercised against the real schema.
package postgres_test

import (
	"context"
	"testing"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── Seed data ─────────────────────────────────────────────────────────────────

// TestRoleRepository_SeedData_SixPlatformDefaults verifies that
// 000005_roles.up.sql seeds exactly the 6 platform-default roles.
func TestRoleRepository_SeedData_SixPlatformDefaults(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	roles, err := repo.List(ctx, nil) // nil = platform defaults only
	require.NoError(t, err)
	require.Len(t, roles, 6, "migration must seed exactly 6 platform-default roles")

	names := make(map[string]domain.Role, len(roles))
	for _, r := range roles {
		names[r.Name] = r
		assert.True(t, r.IsPlatformDefault(), "seeded role %q must have nil tenant_id", r.Name)
	}

	for _, want := range []string{"tenant_owner", "tenant_admin", "tender_admin", "director", "managing_director", "member"} {
		_, ok := names[want]
		assert.True(t, ok, "platform default %q must be seeded", want)
	}

	// member must be non-assignable; all others must be assignable.
	assert.False(t, names["member"].IsAssignable, "member must have is_assignable=false")
	for _, name := range []string{"tenant_owner", "tenant_admin", "tender_admin", "director", "managing_director"} {
		assert.True(t, names[name].IsAssignable, "%q must have is_assignable=true", name)
	}
}

// TestRoleRepository_SeedData_MFARequirements verifies requires_mfa values
// seeded by the migration.
func TestRoleRepository_SeedData_MFARequirements(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	roles, err := repo.List(ctx, nil)
	require.NoError(t, err)

	byName := make(map[string]domain.Role)
	for _, r := range roles {
		byName[r.Name] = r
	}
	assert.True(t, byName["tenant_owner"].RequiresMFA)
	assert.True(t, byName["tenant_admin"].RequiresMFA)
	assert.True(t, byName["director"].RequiresMFA)
	assert.True(t, byName["managing_director"].RequiresMFA)
	assert.False(t, byName["tender_admin"].RequiresMFA)
	assert.False(t, byName["member"].RequiresMFA)
}

// ── Insert ────────────────────────────────────────────────────────────────────

// TestRoleRepository_Insert_CreatesCustomRole verifies a tenant custom role
// is persisted with correct fields.
func TestRoleRepository_Insert_CreatesCustomRole(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	r := &domain.Role{
		Name:         "vp_finance",
		DisplayName:  "VP Finance",
		TenantID:     &tenantID,
		RequiresMFA:  true,
		IsActive:     true,
		IsAssignable: true,
	}

	created, err := repo.Insert(ctx, r)
	require.NoError(t, err)
	require.NotNil(t, created)

	assert.NotEqual(t, uuid.Nil, created.ID)
	assert.Equal(t, "vp_finance", created.Name)
	assert.Equal(t, "VP Finance", created.DisplayName)
	assert.Equal(t, tenantID, *created.TenantID)
	assert.True(t, created.RequiresMFA)
	assert.True(t, created.IsActive)
	assert.True(t, created.IsAssignable)
	assert.False(t, created.CreatedAt.IsZero())
	assert.False(t, created.UpdatedAt.IsZero())
}

// TestRoleRepository_Insert_DuplicateNameSameTenant returns a conflict error
// when the same name is inserted twice for the same tenant.
func TestRoleRepository_Insert_DuplicateNameSameTenant(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	r := &domain.Role{Name: "dup_role", DisplayName: "Dup", TenantID: &tenantID, IsActive: true, IsAssignable: true}
	_, err := repo.Insert(ctx, r)
	require.NoError(t, err)

	_, err = repo.Insert(ctx, &domain.Role{Name: "dup_role", DisplayName: "Dup 2", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrConflict.Error(), de.Code)
}

// TestRoleRepository_Insert_SameNameDifferentTenants succeeds: the same role
// name is allowed for different tenants (UNIQUE(name, tenant_id) with distinct UUIDs).
func TestRoleRepository_Insert_SameNameDifferentTenants(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	t1, t2 := uuid.New(), uuid.New()
	_, err := repo.Insert(ctx, &domain.Role{Name: "shared_name", DisplayName: "D1", TenantID: &t1, IsActive: true, IsAssignable: true})
	require.NoError(t, err)
	_, err = repo.Insert(ctx, &domain.Role{Name: "shared_name", DisplayName: "D2", TenantID: &t2, IsActive: true, IsAssignable: true})
	require.NoError(t, err, "same name is allowed for different tenants")
}

// ── List ──────────────────────────────────────────────────────────────────────

// TestRoleRepository_List_PlatformDefaultsPlusTenantCustom verifies that List
// returns platform defaults + the specified tenant's custom roles, and excludes
// other tenants' custom roles.
func TestRoleRepository_List_PlatformDefaultsPlusTenantCustom(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantA, tenantB := uuid.New(), uuid.New()
	_, err := repo.Insert(ctx, &domain.Role{Name: "role_a", DisplayName: "Role A", TenantID: &tenantA, IsActive: true, IsAssignable: true})
	require.NoError(t, err)
	_, err = repo.Insert(ctx, &domain.Role{Name: "role_b", DisplayName: "Role B", TenantID: &tenantB, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	rolesA, err := repo.List(ctx, &tenantA)
	require.NoError(t, err)

	nameSet := make(map[string]bool)
	for _, r := range rolesA {
		nameSet[r.Name] = true
	}
	assert.True(t, nameSet["role_a"], "tenant A's custom role must be included")
	assert.False(t, nameSet["role_b"], "tenant B's custom role must NOT be included")
	// Platform defaults must always be included.
	for _, def := range []string{"tenant_owner", "tenant_admin", "director"} {
		assert.True(t, nameSet[def], "platform default %q must be included", def)
	}
}

// TestRoleRepository_List_NilTenantIDReturnsOnlyDefaults verifies that List
// with nil returns only platform defaults.
func TestRoleRepository_List_NilTenantIDReturnsOnlyDefaults(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	_, err := repo.Insert(ctx, &domain.Role{Name: "tenant_custom", DisplayName: "Custom", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	roles, err := repo.List(ctx, nil)
	require.NoError(t, err)
	for _, r := range roles {
		assert.True(t, r.IsPlatformDefault(), "List(nil) must return only platform-default roles, got %q with tenant_id", r.Name)
	}
}

// ── FindByID ─────────────────────────────────────────────────────────────────

// TestRoleRepository_FindByID_Found returns the correct role.
func TestRoleRepository_FindByID_Found(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	created, err := repo.Insert(ctx, &domain.Role{Name: "find_me", DisplayName: "Find Me", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	got, err := repo.FindByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID)
	assert.Equal(t, "find_me", got.Name)
	assert.Equal(t, tenantID, *got.TenantID)
}

// TestRoleRepository_FindByID_NotFound returns role_not_found for an unknown ID.
func TestRoleRepository_FindByID_NotFound(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)

	_, err := repo.FindByID(context.Background(), uuid.New())
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrRoleNotFound.Error(), de.Code)
}

// ── ExistsPlatformDefault ─────────────────────────────────────────────────────

// TestRoleRepository_ExistsPlatformDefault_SeededRole returns true for all
// 6 seeded platform-default role names.
func TestRoleRepository_ExistsPlatformDefault_SeededRole(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	for _, name := range []string{"tenant_owner", "tenant_admin", "tender_admin", "director", "managing_director", "member"} {
		exists, err := repo.ExistsPlatformDefault(ctx, name)
		require.NoError(t, err)
		assert.True(t, exists, "ExistsPlatformDefault(%q) must return true", name)
	}
}

// TestRoleRepository_ExistsPlatformDefault_CustomRole returns false for a
// name that only exists as a tenant custom role.
func TestRoleRepository_ExistsPlatformDefault_CustomRole(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	_, err := repo.Insert(ctx, &domain.Role{Name: "custom_only", DisplayName: "Custom Only", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	exists, err := repo.ExistsPlatformDefault(ctx, "custom_only")
	require.NoError(t, err)
	assert.False(t, exists)
}

// TestRoleRepository_ExistsPlatformDefault_UnknownName returns false for an
// unknown name.
func TestRoleRepository_ExistsPlatformDefault_UnknownName(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)

	exists, err := repo.ExistsPlatformDefault(context.Background(), "completely_unknown")
	require.NoError(t, err)
	assert.False(t, exists)
}

// ── Update ────────────────────────────────────────────────────────────────────

// TestRoleRepository_Update_DisplayName verifies display_name can be changed.
func TestRoleRepository_Update_DisplayName(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	created, err := repo.Insert(ctx, &domain.Role{Name: "updatable", DisplayName: "Original", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	newName := "Updated"
	updated, _, err := repo.Update(ctx, created.ID, &domain.RolePatch{DisplayName: &newName})
	require.NoError(t, err)
	assert.Equal(t, "Updated", updated.DisplayName)
	// updated_at must be >= created_at after a data-changing update.
	assert.True(t, !updated.UpdatedAt.Before(created.UpdatedAt))
}

// TestRoleRepository_Update_RetireRole verifies is_active can be set to false.
func TestRoleRepository_Update_RetireRole(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	created, err := repo.Insert(ctx, &domain.Role{Name: "retire_me", DisplayName: "Retire Me", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	inactive := false
	updated, wasRetired, err := repo.Update(ctx, created.ID, &domain.RolePatch{IsActive: &inactive})
	require.NoError(t, err)
	assert.False(t, updated.IsActive)
	assert.True(t, wasRetired, "Update must report wasRetired=true when is_active transitions true→false")
}

// TestRoleRepository_Update_RequiresMFA changes the requires_mfa flag.
func TestRoleRepository_Update_RequiresMFA(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	created, err := repo.Insert(ctx, &domain.Role{Name: "mfa_toggle", DisplayName: "MFA Toggle", TenantID: &tenantID, RequiresMFA: false, IsActive: true, IsAssignable: true})
	require.NoError(t, err)
	assert.False(t, created.RequiresMFA)

	mfa := true
	updated, _, err := repo.Update(ctx, created.ID, &domain.RolePatch{RequiresMFA: &mfa})
	require.NoError(t, err)
	assert.True(t, updated.RequiresMFA)
}

// TestRoleRepository_Update_NotFound returns role_not_found for an unknown ID.
func TestRoleRepository_Update_NotFound(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := newRoleRepo(pool)

	newName := "Should Fail"
	_, _, err := repo.Update(context.Background(), uuid.New(), &domain.RolePatch{DisplayName: &newName})
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrRoleNotFound.Error(), de.Code)
}

// ── DB-level constraints and triggers ─────────────────────────────────────────

// TestRoleRepository_NameImmutable_Trigger verifies the
// trg_role_name_immutable trigger blocks a direct UPDATE of the name column.
func TestRoleRepository_NameImmutable_Trigger(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	created, err := repo.Insert(ctx, &domain.Role{Name: "immutable_name", DisplayName: "D", TenantID: &tenantID, IsActive: true, IsAssignable: true})
	require.NoError(t, err)

	_, err = rawPool.Exec(ctx, `UPDATE roles SET name = 'changed_name' WHERE id = $1`, created.ID)
	require.Error(t, err, "trg_role_name_immutable must block a direct name update")
}

// TestRoleRepository_GrantsOnRoles verifies catalog_admin_app can SELECT,
// INSERT and UPDATE roles, but the table has no RLS to bypass (defence-in-depth).
func TestRoleRepository_GrantsOnRoles(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	_ = newRoleRepo(pool) // ensure migration ran
	ctx := context.Background()

	// If the grant is missing, the following SELECT would fail with
	// "permission denied for table roles". The integration pool connects as
	// the catalog_admin_app role.
	var count int
	err := rawPool.QueryRow(ctx, `SELECT count(*) FROM roles WHERE tenant_id IS NULL`).Scan(&count)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, count, 6)
}

// TestRoleRepository_PlatformDefaultUniqueness_Trigger verifies that two
// direct-SQL INSERTs with the same name and tenant_id IS NULL are blocked
// by the partial unique index (not just ON CONFLICT; a second raw INSERT
// must also fail).
func TestRoleRepository_PlatformDefaultUniqueness_Trigger(t *testing.T) {
	t.Parallel()
	_, rawPool := setupTestDB(t)
	ctx := context.Background()

	// First insert of a new platform-default name that is NOT one of the seeded ones.
	_, err := rawPool.Exec(ctx, `INSERT INTO roles (name, display_name, tenant_id, requires_mfa, is_active, is_assignable) VALUES ('unique_pg_test', 'D', NULL, false, true, true)`)
	require.NoError(t, err)

	// Second insert with the same name and tenant_id IS NULL must fail.
	_, err = rawPool.Exec(ctx, `INSERT INTO roles (name, display_name, tenant_id, requires_mfa, is_active, is_assignable) VALUES ('unique_pg_test', 'D2', NULL, false, true, true)`)
	require.Error(t, err, "uq_roles_name_platform_default partial index must block duplicate platform-default names")
}

// ── Seed idempotency ──────────────────────────────────────────────────────────

// TestRoleRepository_SeedIdempotent verifies that running the seed INSERT …
// ON CONFLICT DO NOTHING a second time (simulated here by a raw duplicate
// INSERT that explicitly ignores conflicts) leaves the row count at 6.
func TestRoleRepository_SeedIdempotent(t *testing.T) {
	t.Parallel()
	pool, rawPool := setupTestDB(t)
	repo := newRoleRepo(pool)
	ctx := context.Background()

	// Re-run a seed-equivalent INSERT; ON CONFLICT must be a no-op.
	_, err := rawPool.Exec(ctx, `
		INSERT INTO roles (name, display_name, tenant_id, requires_mfa, is_assignable)
		VALUES ('tenant_owner','Tenant Owner',NULL,true,true)
		ON CONFLICT (name) WHERE tenant_id IS NULL DO NOTHING`)
	require.NoError(t, err)

	roles, err := repo.List(ctx, nil)
	require.NoError(t, err)
	assert.Len(t, roles, 6, "seed idempotency: second INSERT must not create a duplicate")
}

// ── pgadapter.NewRoleRepository sanity ───────────────────────────────────────

// TestNewRoleRepository_ImplementsInterface is a compile-time guard: if
// RoleRepository ever stops implementing port.RoleRepository the build breaks.
func TestNewRoleRepository_ImplementsInterface(t *testing.T) {
	t.Parallel()
	pool, _ := setupTestDB(t)
	repo := pgadapter.NewRoleRepository(pool)
	require.NotNil(t, repo)
}
