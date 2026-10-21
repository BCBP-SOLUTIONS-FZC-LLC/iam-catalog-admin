//go:build integration

// Postgres-backed tests for CAT-Q7's audit delivery (LLD §7.6.1, CAT-D14):
// each CAT-1/CAT-2/CAT-5 write enqueues its AL-5 entry in the same
// transaction, and the drain side claims, retries, parks and deletes rows.
package postgres_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	auditlogclient "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/auditlog"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/test/dbseed"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testOperator = uuid.MustParse("22222222-2222-2222-2222-222222222222")

func operatorCtx() context.Context {
	return port.WithAuditRequest(context.Background(), domain.AuditRequest{
		ActorID: testOperator, IPAddress: "203.0.113.9", UserAgent: "ops-cli", TraceID: "trace-1",
	})
}

// pendingRow is one pending_audit_entries row, decoded.
type pendingRow struct {
	ID     uuid.UUID
	Status string
	Entry  map[string]any
}

func pendingRows(t *testing.T, raw *dbseed.Pool) []pendingRow {
	t.Helper()
	rows, err := raw.Query(context.Background(), `SELECT id, status, entry FROM pending_audit_entries ORDER BY created_at, id`)
	require.NoError(t, err)
	defer rows.Close()
	var out []pendingRow
	for rows.Next() {
		var r pendingRow
		var body []byte
		require.NoError(t, rows.Scan(&r.ID, &r.Status, &body))
		require.NoError(t, json.Unmarshal(body, &r.Entry))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestAudit_DepartmentCreateAndPatchEnqueueEntries(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	repo := pgadapter.NewDepartmentRepository(pool)
	ctx := operatorCtx()

	created, err := repo.Insert(ctx, &domain.Department{Code: "AUD_OPS", Name: "Ops", IsActive: true})
	require.NoError(t, err)

	rows := pendingRows(t, raw)
	require.Len(t, rows, 1)
	assert.Equal(t, domain.AuditKey("departments", created.ID.String(), 1, created.UpdatedAt), rows[0].ID, "row id is the AL-5 Idempotency-Key")
	assert.Equal(t, "pending", rows[0].Status)
	e := rows[0].Entry
	assert.Equal(t, domain.AuditEntryDepartmentCreated, e["entry_type"])
	assert.Equal(t, domain.AuditSourceDepartmentCreated, e["source_event_type"])
	assert.Equal(t, map[string]any{"type": "user", "id": testOperator.String()}, e["actor"])
	assert.Equal(t, map[string]any{"type": "department", "id": created.ID.String()}, e["target"])
	assert.Equal(t, "203.0.113.9", e["ip_address"])
	assert.Equal(t, "trace-1", e["trace_id"])
	assert.NotContains(t, e, "tenant_id", "the platform tenant is stamped at delivery, not stored")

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
	repo := pgadapter.NewDepartmentRepository(pool)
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
	repo := pgadapter.NewPlanRepository(pool)

	// pro is seeded with sso_enabled=true (CD-16c); patch to false so the diff
	// records an actual change (trigger requires OLD.* IS DISTINCT FROM NEW.*).
	sso := false
	updated, err := repo.Update(context.Background(), domain.PlanPro, &domain.PlanPatch{
		SSOEnabled: &sso, FeatureSet: map[string]any{"beta": true}, RecordVersion: 1,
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

func TestAudit_EnqueueFailureRollsBackTheWrite(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	ctx := context.Background()
	deptRepo := pgadapter.NewDepartmentRepository(pool)
	planRepo := pgadapter.NewPlanRepository(pool)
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

func TestAudit_DrainRepositoryLifecycle(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	ctx := operatorCtx()
	deptRepo := pgadapter.NewDepartmentRepository(pool)
	pending := pgadapter.NewPendingAuditEntryRepository(pool)

	for _, code := range []string{"AUD_A", "AUD_B", "AUD_C"} {
		_, err := deptRepo.Insert(ctx, &domain.Department{Code: code, Name: code, IsActive: true})
		require.NoError(t, err)
	}
	counts, err := pending.CountByStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"pending": 3, "failed": 0}, counts)

	claimed, err := pending.ClaimDue(ctx, 2)
	require.NoError(t, err)
	require.Len(t, claimed, 2)
	assert.Equal(t, 1, claimed[0].Attempts)
	assert.Equal(t, domain.AuditEntryDepartmentCreated, claimed[0].Entry.EntryType)

	// The claim pushed both rows' next_attempt_at out, so only the third is due.
	again, err := pending.ClaimDue(ctx, 10)
	require.NoError(t, err)
	require.Len(t, again, 1)

	require.NoError(t, pending.MarkDelivered(ctx, claimed[0].ID))
	require.NoError(t, pending.MarkFailed(ctx, claimed[1].ID, "AL-5 status 422"))
	require.NoError(t, pending.MarkRetry(ctx, again[0].ID, strings.Repeat("x", 2000)))

	counts, err = pending.CountByStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"pending": 1, "failed": 1}, counts)

	var lastErrLen int
	require.NoError(t, raw.QueryRow(ctx, `SELECT length(last_error) FROM pending_audit_entries WHERE id = $1`, again[0].ID).Scan(&lastErrLen))
	assert.Equal(t, 1024, lastErrLen, "last_error is capped")

	// Make the retried row due again: it is re-claimed; the failed row never is.
	_, err = raw.Exec(ctx, `UPDATE pending_audit_entries SET next_attempt_at = now() - interval '1 second'`)
	require.NoError(t, err)
	due, err := pending.ClaimDue(ctx, 10)
	require.NoError(t, err)
	require.Len(t, due, 1)
	assert.Equal(t, again[0].ID, due[0].ID)
	assert.Equal(t, 2, due[0].Attempts)
}

func TestAudit_DrainRepositoryErrors(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	ctx := context.Background()
	pending := pgadapter.NewPendingAuditEntryRepository(pool)

	// A row whose entry is not an object can never be delivered: the claim
	// parks it as 'failed' and still returns the good rows.
	bad := uuid.New()
	_, err := raw.Exec(ctx, `INSERT INTO pending_audit_entries (id, entry) VALUES ($1, '[]')`, bad)
	require.NoError(t, err)
	_, err = pgadapter.NewDepartmentRepository(pool).Insert(ctx, &domain.Department{Code: "AUD_OK", Name: "OK", IsActive: true})
	require.NoError(t, err)
	claimed, err := pending.ClaimDue(ctx, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	assert.NotEqual(t, bad, claimed[0].ID)
	var status, lastErr string
	require.NoError(t, raw.QueryRow(ctx, `SELECT status, last_error FROM pending_audit_entries WHERE id = $1`, bad).Scan(&status, &lastErr))
	assert.Equal(t, "failed", status)
	assert.Contains(t, lastErr, "decode entry")

	pool.Close()
	_, err = pending.ClaimDue(ctx, 10)
	require.Error(t, err)
	_, err = pending.CountByStatus(ctx)
	require.Error(t, err)
}

func TestAudit_AppRoleCanDeleteDeliveredRows(t *testing.T) {
	t.Parallel()
	_, raw := setupTestDB(t)
	for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		var ok bool
		require.NoError(t, raw.QueryRow(context.Background(),
			`SELECT has_table_privilege('catalog_admin_app', 'public.pending_audit_entries', $1)`, priv).Scan(&ok))
		assert.True(t, ok, "catalog_admin_app needs %s on pending_audit_entries", priv)
	}
}

// TestAudit_DeliveryEndToEnd drains real rows through the real AL-5 client
// against a fake Audit Log.
func TestAudit_DeliveryEndToEnd(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	ctx := operatorCtx()
	tenant := uuid.MustParse("00000000-0000-0000-0000-0000000000b1")

	var mu sync.Mutex
	var keys []string
	var bodies []map[string]any
	calls := 0
	al := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable) // first attempt: transient
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		bodies = append(bodies, m)
		w.WriteHeader(http.StatusCreated)
	}))
	defer al.Close()

	created, err := pgadapter.NewDepartmentRepository(pool).Insert(ctx, &domain.Department{Code: "AUD_E2E", Name: "E2E", IsActive: true})
	require.NoError(t, err)

	svc := service.NewAuditDeliveryService(
		pgadapter.NewPendingAuditEntryRepository(pool),
		auditlogclient.New(al.URL, tenant, time.Second))

	res, err := svc.DrainOnce(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, service.DrainResult{Retried: 1}, res)
	require.Len(t, pendingRows(t, raw), 1, "a transient failure leaves the row pending")

	_, err = raw.Exec(ctx, `UPDATE pending_audit_entries SET next_attempt_at = now() - interval '1 second'`)
	require.NoError(t, err)
	res, err = svc.DrainOnce(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, service.DrainResult{Delivered: 1}, res)
	assert.Empty(t, pendingRows(t, raw), "a delivered row is deleted")

	require.Len(t, bodies, 1)
	assert.Equal(t, domain.AuditKey("departments", created.ID.String(), 1, created.UpdatedAt).String(), keys[0])
	assert.Equal(t, tenant.String(), bodies[0]["tenant_id"])
	assert.Equal(t, domain.AuditEntryDepartmentCreated, bodies[0]["entry_type"])

	counts, err := svc.Backlog(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"pending": 0, "failed": 0}, counts)
}

// The claim leases a row for the configured lease (covering a whole slow
// batch); the retry backoff is set only once an attempt has failed.
func TestAudit_ClaimLeaseThenRetryBackoff(t *testing.T) {
	t.Parallel()
	pool, raw := setupTestDB(t)
	ctx := operatorCtx()
	_, err := pgadapter.NewDepartmentRepository(pool).Insert(ctx, &domain.Department{Code: "AUD_LEASE", Name: "Lease", IsActive: true})
	require.NoError(t, err)
	pending := pgadapter.NewPendingAuditEntryRepository(pool).WithClaimLease(10 * time.Minute)

	secondsUntilDue := func(id uuid.UUID) float64 {
		var s float64
		require.NoError(t, raw.QueryRow(ctx, `SELECT extract(epoch FROM next_attempt_at - now()) FROM pending_audit_entries WHERE id = $1`, id).Scan(&s))
		return s
	}

	claimed, err := pending.ClaimDue(ctx, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	assert.InDelta(t, 600, secondsUntilDue(claimed[0].ID), 5, "leased for the configured 10 minutes")

	require.NoError(t, pending.MarkRetry(ctx, claimed[0].ID, "AL-5 unavailable (status 503)"))
	assert.InDelta(t, 2, secondsUntilDue(claimed[0].ID), 1, "first retry backs off 2^1 s, replacing the lease")

	_, err = raw.Exec(ctx, `UPDATE pending_audit_entries SET attempts = 20`)
	require.NoError(t, err)
	require.NoError(t, pending.MarkRetry(ctx, claimed[0].ID, "still down"))
	assert.InDelta(t, 300, secondsUntilDue(claimed[0].ID), 2, "backoff is capped at 5 minutes")
}
