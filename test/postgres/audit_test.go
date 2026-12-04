//go:build integration

// Postgres-backed tests for CAT-Q7's audit delivery (LLD §7.6.1, CAT-D14),
// on platform-audit's outbox (iam-adopters §5.2): each CAT-1/CAT-2/CAT-5
// write enqueues its AL-5 entry in the same transaction, the as-built
// pending_audit_entries is converted in place, and the library's Runner
// delivers rows under the pre-library keys.
package postgres_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audittest"
	pgmigrate "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/migrate"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/test/dbseed"
)

var testOperator = uuid.MustParse("22222222-2222-2222-2222-222222222222")

func operatorCtx() context.Context {
	return port.WithAuditRequest(context.Background(), domain.AuditRequest{
		ActorID: testOperator, IPAddress: "203.0.113.9", UserAgent: "ops-cli", TraceID: "trace-1",
	})
}

// pendingRow is one pending_audit_entries row, decoded.
type pendingRow struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	Key      string
	Status   string
	Entry    map[string]any
}

func pendingRows(t *testing.T, raw *dbseed.Pool) []pendingRow {
	t.Helper()
	rows, err := raw.Query(context.Background(), `SELECT id, tenant_id, idempotency_key, status, entry FROM pending_audit_entries ORDER BY created_at, id`)
	require.NoError(t, err)
	defer rows.Close()
	var out []pendingRow
	for rows.Next() {
		var r pendingRow
		var body []byte
		require.NoError(t, rows.Scan(&r.ID, &r.TenantID, &r.Key, &r.Status, &body))
		require.NoError(t, json.Unmarshal(body, &r.Entry))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestAudit_DepartmentCreateAndPatchEnqueueEntries(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	repo := newDeptRepo(pool)
	ctx := operatorCtx()

	created, err := repo.Insert(ctx, &domain.Department{Code: "AUD_OPS", Name: "Ops", IsActive: true})
	require.NoError(t, err)

	rows := pendingRows(t, raw)
	require.Len(t, rows, 1)
	assert.Equal(t, domain.AuditKey("departments", created.ID.String(), 1, created.UpdatedAt), rows[0].ID, "row id is the AL-5 Idempotency-Key")
	assert.Equal(t, rows[0].ID.String(), rows[0].Key, "IDFromKey: id and idempotency_key agree")
	assert.Equal(t, audit.PlatformTenantID, rows[0].TenantID, "platform-owned entry")
	assert.Equal(t, "pending", rows[0].Status)
	e := rows[0].Entry
	assert.Equal(t, domain.AuditEntryDepartmentCreated, e["entry_type"])
	assert.Equal(t, domain.AuditSourceDepartmentCreated, e["source_event_type"])
	assert.Equal(t, map[string]any{"type": "user", "id": testOperator.String()}, e["actor"])
	assert.Equal(t, map[string]any{"type": "department", "id": created.ID.String()}, e["target"])
	assert.Equal(t, "203.0.113.9", e["ip_address"])
	assert.Equal(t, "trace-1", e["trace_id"])
	assert.Equal(t, audit.PlatformTenantID.String(), e["tenant_id"], "the platform tenant is written at enqueue")
	assert.Equal(t, domain.AuditSourceService, e["source_service"])

	name, retire := "Operations", false
	updated, err := repo.Update(ctx, created.ID, &name, &retire, created.RecordVersion)
	require.NoError(t, err)
	rows = pendingRows(t, raw)
	require.Len(t, rows, 2)
	assert.Equal(t, domain.AuditKey("departments", created.ID.String(), updated.RecordVersion, updated.UpdatedAt), rows[1].ID)
	e = rows[1].Entry
	assert.Equal(t, domain.AuditEntryDepartmentUpdated, e["entry_type"])
	meta := e["metadata"].(map[string]any)
	assert.Equal(t, map[string]any{
		"name":      map[string]any{"from": "Ops", "to": "Operations"},
		"is_active": map[string]any{"from": true, "to": false},
	}, meta["changes"])
	assert.EqualValues(t, updated.RecordVersion, meta["record_version"])
}

func TestAudit_NoOpPatchAndConflictEnqueueNothing(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	repo := newDeptRepo(pool)
	ctx := operatorCtx()
	eng := findDeptByCode(t, ctx, repo, "ENGINEERING")

	// Re-sending the current value commits nothing: touch_row doesn't fire,
	// record_version stays put, and no entry is recorded.
	same := eng.Name
	got, err := repo.Update(ctx, eng.ID, &same, nil, eng.RecordVersion)
	require.NoError(t, err)
	assert.Equal(t, eng.RecordVersion, got.RecordVersion)
	assert.Empty(t, pendingRows(t, raw))

	// A stale record_version rolls the whole transaction back.
	name := "Eng"
	_, err = repo.Update(ctx, eng.ID, &name, nil, eng.RecordVersion+7)
	require.ErrorIs(t, err, domain.ErrOptimisticLockConflict)
	assert.Empty(t, pendingRows(t, raw))
}

func TestAudit_PlanPatchEnqueuesEntryWithoutOperatorAsIAMSystem(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	repo := newPlanRepo(pool)

	// pro is seeded with sso_enabled=true (CD-16c); patch to false so the diff
	// records an actual change (trigger requires OLD.* IS DISTINCT FROM NEW.*).
	sso := false
	updated, err := repo.Update(context.Background(), domain.PlanPro, &domain.PlanPatch{
		SSOEnabled: &sso, FeatureSet: map[string]any{"beta": true, "chat_integrations": true}, RecordVersion: 1,
	})
	require.NoError(t, err)

	rows := pendingRows(t, raw)
	require.Len(t, rows, 1)
	assert.Equal(t, domain.AuditKey("plans", "pro", updated.RecordVersion, updated.UpdatedAt), rows[0].ID)
	e := rows[0].Entry
	assert.Equal(t, domain.AuditEntryPlanUpdated, e["entry_type"])
	assert.Equal(t, map[string]any{"type": "plan", "id": "pro"}, e["target"])
	assert.Equal(t, map[string]any{"type": "iam_system", "id": domain.SystemActorID}, e["actor"])
	assert.Equal(t, map[string]any{
		"sso_enabled":      map[string]any{"from": true, "to": false},
		"feature_set.beta": map[string]any{"from": nil, "to": true},
	}, e["metadata"].(map[string]any)["changes"])
}

// CAT-5a (CD-51): a trial-profile patch enqueues one
// config.plan.trial_profile.updated entry in its own transaction, keyed and
// timed from the written row; a stale record_version enqueues nothing.
func TestAudit_TrialProfilePatchEnqueuesEntry(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	repo := newPlanRepo(pool)

	wfl := 7
	wflp := &wfl
	updated, err := repo.PatchTrialProfile(operatorCtx(), domain.PlanStarter, domain.TrialProfileTrialSpecific,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &wflp, RecordVersion: 1})
	require.NoError(t, err)

	rows := pendingRows(t, raw)
	require.Len(t, rows, 1)
	assert.Equal(t, domain.AuditKey("plan_trial_profiles", "starter:trial_specific", updated.RecordVersion, updated.UpdatedAt), rows[0].ID)
	e := rows[0].Entry
	assert.Equal(t, domain.AuditEntryTrialProfileUpdated, e["entry_type"])
	assert.Equal(t, map[string]any{"type": "plan_trial_profile", "id": "starter:trial_specific"}, e["target"])
	assert.Equal(t, map[string]any{"type": "user", "id": testOperator.String()}, e["actor"])
	md := e["metadata"].(map[string]any)
	assert.Equal(t, "starter", md["plan_code"])
	assert.Equal(t, "trial_specific", md["profile"])
	assert.Contains(t, md["changes"], "workflow_template_limit")

	// A stale record_version conflicts and rolls back: no second entry.
	_, err = repo.PatchTrialProfile(operatorCtx(), domain.PlanStarter, domain.TrialProfileTrialSpecific,
		&domain.TrialProfilePatch{WorkflowTemplateLimit: &wflp, RecordVersion: 1})
	require.Error(t, err)
	assert.Len(t, pendingRows(t, raw), 1)
}

func TestAudit_EnqueueFailureRollsBackTheWrite(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	ctx := context.Background()
	deptRepo := newDeptRepo(pool)
	planRepo := newPlanRepo(pool)
	// Non-system, so the rename below reaches the enqueue instead of being
	// stopped earlier by the system-department name trigger.
	ops, err := deptRepo.Insert(ctx, &domain.Department{Code: "AUD_ROLLBACK", Name: "Ops", IsActive: true})
	require.NoError(t, err)

	_, err = raw.Exec(ctx, `DROP TABLE pending_audit_entries`)
	require.NoError(t, err)

	_, err = deptRepo.Insert(ctx, &domain.Department{Code: "AUD_GONE", Name: "Gone", IsActive: true})
	require.Error(t, err)
	name := "Operations"
	_, err = deptRepo.Update(ctx, ops.ID, &name, nil, ops.RecordVersion)
	require.ErrorContains(t, err, "pending_audit_entries", "the failure must come from the enqueue")
	sso := true
	_, err = planRepo.Update(ctx, domain.PlanStarter, &domain.PlanPatch{SSOEnabled: &sso, RecordVersion: 1})
	require.ErrorContains(t, err, "pending_audit_entries")

	all, err := deptRepo.List(ctx, false)
	require.NoError(t, err)
	for _, d := range all {
		assert.NotEqual(t, "AUD_GONE", d.Code, "the department insert must roll back with its audit entry")
	}
	after, err := deptRepo.FindByID(ctx, ops.ID)
	require.NoError(t, err)
	assert.Equal(t, "Ops", after.Name, "the rename must roll back with its audit entry")
	starter, err := planRepo.FindByCode(ctx, domain.PlanStarter)
	require.NoError(t, err)
	assert.False(t, starter.SSOEnabled)
}

// The library schema is in place, held at version 1 while the as-built
// compatibility trigger exists (release N, iam-adopters §5.2).
func TestAudit_AdoptedSchema(t *testing.T) {
	t.Parallel()
	_, raw := setupTestDB(t)
	ctx := context.Background()
	var version int64
	var dirty bool
	require.NoError(t, raw.QueryRow(ctx, `SELECT version, dirty FROM platform_audit_schema_migrations`).Scan(&version, &dirty))
	assert.Equal(t, int64(1), version)
	assert.False(t, dirty)
	var trig int
	require.NoError(t, raw.QueryRow(ctx, `SELECT count(*) FROM pg_trigger WHERE tgname = 'platform_audit_compat'`).Scan(&trig))
	assert.Equal(t, 0, trig, "release N+1 drops the compatibility trigger (FinishAdoption)")
}

func TestAudit_AppRoleGrants(t *testing.T) {
	t.Parallel()
	_, raw := setupTestDB(t)
	// The app pool is the runner pool (the table has no row security), so it
	// needs the runner's privileges, not only the enqueuer's SELECT, INSERT.
	for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		var ok bool
		require.NoError(t, raw.QueryRow(context.Background(),
			`SELECT has_table_privilege('catalog_admin_app', 'public.pending_audit_entries', $1)`, priv).Scan(&ok))
		assert.True(t, ok, "catalog_admin_app needs %s on pending_audit_entries", priv)
	}
}

// newTestRunner builds a Runner on pool against the fake Audit Log. One
// Runner per process: tests that build one must not run in parallel with
// each other (auditoutbox.ErrAlreadyRunning), so they don't call t.Parallel.
func newTestRunner(t *testing.T, pool *pgcommon.Pool, fake *audittest.Server) *auditoutbox.Runner {
	t.Helper()
	enq, err := auditoutbox.NewEnqueuer(pgadapter.AuditEnqueueConfig(auditoutbox.EnqueueConfig{}))
	require.NoError(t, err)
	r, err := auditoutbox.NewRunner(auditoutbox.Config{
		Pool: pool, Client: fake.Client(domain.AuditSourceService), Enqueuer: enq, SystemActor: audit.SystemActor(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Stop(context.Background()) })
	return r
}

// TestAudit_DeliveryEndToEnd drains real rows through the library Runner
// against platform-audit's fake Audit Log: the key sent is the pre-library
// domain.AuditKey, the tenant the platform tenant, and a delivered row is
// deleted.
func TestAudit_DeliveryEndToEnd(t *testing.T) { //nolint:paralleltest // one Runner per process
	pool, raw := setupTestDB(t)
	ctx := operatorCtx()
	fake := audittest.NewServer(t)

	created, err := newDeptRepo(pool).Insert(ctx, &domain.Department{Code: "AUD_E2E", Name: "E2E", IsActive: true})
	require.NoError(t, err)
	sso := false
	plan, err := newPlanRepo(pool).Update(ctx, domain.PlanPro, &domain.PlanPatch{SSOEnabled: &sso, RecordVersion: 1})
	require.NoError(t, err)

	res, err := newTestRunner(t, pool, fake).DrainOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, res.Delivered)
	assert.Empty(t, pendingRows(t, raw), "a delivered row is deleted")

	got := fake.Entries()
	require.Len(t, got, 2)
	keys := map[string]audit.Entry{}
	for _, r := range got {
		keys[r.IdempotencyKey] = r.Entry
		assert.Equal(t, audit.PlatformTenantID, r.Entry.TenantID)
		assert.Equal(t, domain.AuditSourceService, r.Entry.SourceService)
	}
	dept, ok := keys[domain.AuditKey("departments", created.ID.String(), 1, created.UpdatedAt).String()]
	require.True(t, ok, "department entry sent under its pre-library key")
	assert.Equal(t, domain.AuditEntryDepartmentCreated, dept.EntryType)
	assert.Equal(t, audit.UserActor(testOperator), dept.Actor)
	pl, ok := keys[domain.AuditKey("plans", "pro", plan.RecordVersion, plan.UpdatedAt).String()]
	require.True(t, ok, "plan entry sent under its pre-library key")
	assert.Equal(t, domain.AuditEntryPlanUpdated, pl.EntryType)
	fake.AssertNoDuplicates(t)
}

// TestAudit_AsBuiltAdoption converts a pre-library table holding rows the
// old code wrote (a pending row and a parked one), then checks that an old
// pod's INSERT still works through the compatibility trigger and that the
// Runner sends every pending row under its old id as the key.
func TestAudit_AsBuiltAdoption(t *testing.T) { //nolint:paralleltest // one Runner per process
	dsn := startPostgres(t)
	ctx := context.Background()
	require.NoError(t, pgadapter.RunMigrations(ctx, dsn, nil), "pre-library schema only")
	pool, raw := openPools(t, dsn)

	oldEntry := func(code string) []byte {
		b, err := json.Marshal(domain.DepartmentCreatedAudit(&domain.Department{
			ID: uuid.New(), Code: code, Name: code, IsActive: true, RecordVersion: 1, CreatedAt: time.Now().UTC(),
		}, domain.AuditRequest{ActorID: testOperator}))
		require.NoError(t, err)
		return b
	}
	pendingID, parkedID, lateID := uuid.New(), uuid.New(), uuid.New()
	_, err := raw.Exec(ctx, `INSERT INTO pending_audit_entries (id, entry, attempts) VALUES ($1, $2, 3)`, pendingID, oldEntry("OLD_PENDING"))
	require.NoError(t, err)
	_, err = raw.Exec(ctx, `INSERT INTO pending_audit_entries (id, entry, status, last_error) VALUES ($1, $2, 'failed', 'audit entry rejected by audit log: 422')`, parkedID, oldEntry("OLD_PARKED"))
	require.NoError(t, err)

	// Release N (the expand) as it ran: AdoptAsBuilt then ApplySchema, which
	// leaves the compatibility trigger for old pods.
	require.NoError(t, auditoutbox.AdoptAsBuilt(ctx, pool, auditoutbox.AsBuiltCatalogAdmin, auditoutbox.AdoptOptions{}))
	require.NoError(t, auditoutbox.AdoptAsBuilt(ctx, pool, auditoutbox.AsBuiltCatalogAdmin, auditoutbox.AdoptOptions{}), "idempotent")
	require.NoError(t, auditoutbox.ApplySchema(ctx, &pgmigrate.Runner{DSN: dsn}))

	// An old pod, still running during the rollout, inserts the old way.
	_, err = raw.Exec(ctx, `INSERT INTO pending_audit_entries (id, entry) VALUES ($1, $2)`, lateID, oldEntry("OLD_LATE"))
	require.NoError(t, err)

	rows := pendingRows(t, raw)
	require.Len(t, rows, 3)
	for _, r := range rows {
		assert.Equal(t, r.ID.String(), r.Key, "idempotency_key backfilled / filled from id")
		assert.Equal(t, audit.PlatformTenantID, r.TenantID)
	}
	var parkedStatus, parkedOutcome string
	require.NoError(t, raw.QueryRow(ctx, `SELECT status, last_outcome FROM pending_audit_entries WHERE id = $1`, parkedID).Scan(&parkedStatus, &parkedOutcome))
	assert.Equal(t, "failed", parkedStatus)
	assert.Equal(t, "rejected", parkedOutcome)

	fake := audittest.NewServer(t)
	res, err := newTestRunner(t, pool, fake).DrainOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Delivered, "both pending rows; the parked one stays parked")
	sent := map[string]bool{}
	for _, r := range fake.Entries() {
		sent[r.IdempotencyKey] = true
		assert.Equal(t, audit.PlatformTenantID, r.Entry.TenantID)
	}
	assert.Equal(t, map[string]bool{pendingID.String(): true, lateID.String(): true}, sent)
	fake.AssertNoDuplicates(t)

	// Release N+1 (this code): AdoptAuditOutbox finishes the adoption, so an
	// old-style insert is refused; ReinstallCompat (the rollback path to
	// pre-library code) restores the trigger, and the next run drops it.
	require.NoError(t, pgadapter.AdoptAuditOutbox(ctx, dsn, nil))
	_, err = raw.Exec(ctx, `INSERT INTO pending_audit_entries (id, entry) VALUES ($1, $2)`, uuid.New(), oldEntry("OLD_AFTER_FINISH"))
	require.Error(t, err, "no compatibility trigger after FinishAdoption")
	require.NoError(t, auditoutbox.ReinstallCompat(ctx, pool, auditoutbox.AsBuiltCatalogAdmin))
	_, err = raw.Exec(ctx, `INSERT INTO pending_audit_entries (id, entry) VALUES ($1, $2)`, uuid.New(), oldEntry("OLD_AFTER_ROLLBACK"))
	require.NoError(t, err, "ReinstallCompat accepts pre-library inserts again")
	require.NoError(t, pgadapter.AdoptAuditOutbox(ctx, dsn, nil))
	var trig int
	require.NoError(t, raw.QueryRow(ctx, `SELECT count(*) FROM pg_trigger WHERE tgname = 'platform_audit_compat'`).Scan(&trig))
	assert.Equal(t, 0, trig, "the next migrate run drops it again")
}

// MigrateSchema and AdoptAuditOutbox fail with the stage named: an
// unreachable database, a broken domain migration history, and a table the
// connecting role does not own (AdoptAsBuilt needs the owner).
func TestAudit_MigrateSchemaErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unreachable := "postgres://nobody:pw@127.0.0.1:1/none?sslmode=disable&connect_timeout=1"
	require.ErrorContains(t, pgadapter.MigrateSchema(ctx, unreachable, nil), "domain migrations")
	require.ErrorContains(t, pgadapter.AdoptAuditOutbox(ctx, "postgres://%zz", nil), "connect")

	dsn := startPostgres(t)
	require.NoError(t, pgadapter.RunMigrations(ctx, dsn, nil))
	_, raw := openPools(t, dsn)
	_, err := raw.Exec(ctx, `CREATE ROLE not_owner LOGIN PASSWORD 'pw'`)
	require.NoError(t, err)
	_, err = raw.Exec(ctx, `GRANT CONNECT ON DATABASE catalog_admin_test TO not_owner; GRANT USAGE, CREATE ON SCHEMA public TO not_owner`)
	require.NoError(t, err)
	notOwner := strings.Replace(dsn, "postgres:postgres@", "not_owner:pw@", 1)
	require.ErrorContains(t, pgadapter.AdoptAuditOutbox(ctx, notOwner, nil), "adopt as-built pending_audit_entries")
	// With the domain migrations readable, MigrateSchema gets past them and
	// fails in the adoption stage.
	_, err = raw.Exec(ctx, `GRANT SELECT, INSERT, UPDATE, DELETE ON pgcommon_migrations TO not_owner`)
	require.NoError(t, err)
	require.ErrorContains(t, pgadapter.MigrateSchema(ctx, notOwner, nil), "platform-audit outbox")
}
