package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

func TestEnqueueAudit_NilEntryWritesNothing(t *testing.T) {
	// panicTx panics on any call, so reaching the database would fail the test.
	require.NoError(t, enqueueAudit(context.Background(), panicTx{}, defaultAuditEnqueuer, uuid.New(), nil))
}

func TestAuditEnqueueConfig(t *testing.T) {
	cfg := AuditEnqueueConfig(auditoutbox.EnqueueConfig{})
	assert.True(t, cfg.IDFromKey, "id must equal the key, as the as-built table wrote it")
	assert.Equal(t, domain.AuditSourceService, cfg.SourceService)
	assert.Equal(t, "x-svc", AuditEnqueueConfig(auditoutbox.EnqueueConfig{SourceService: "x-svc"}).SourceService)
	assert.True(t, defaultAuditEnqueuer.IDFromKey())
	assert.Equal(t, domain.AuditSourceService, defaultAuditEnqueuer.SourceService())
}

func TestWithAuditEnqueuer(t *testing.T) {
	enq, err := auditoutbox.NewEnqueuer(AuditEnqueueConfig(auditoutbox.EnqueueConfig{}))
	require.NoError(t, err)
	d := NewDepartmentRepository(nil)
	assert.Same(t, defaultAuditEnqueuer, d.audit)
	assert.Same(t, enq, d.WithAuditEnqueuer(enq).audit)
	assert.Same(t, enq, d.WithAuditEnqueuer(nil).audit, "nil is ignored")
	p := NewPlanRepository(nil)
	assert.Same(t, defaultAuditEnqueuer, p.audit)
	assert.Same(t, enq, p.WithAuditEnqueuer(enq).audit)
	assert.Same(t, enq, p.WithAuditEnqueuer(nil).audit, "nil is ignored")
}

func TestToLibraryEntry(t *testing.T) {
	at := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	e := toLibraryEntry(&domain.AuditEntry{
		EntryType: domain.AuditEntryDepartmentUpdated, Action: domain.AuditActionUpdate,
		Actor:  domain.AuditActor{Type: domain.AuditActorUser, ID: "22222222-2222-2222-2222-222222222222"},
		Target: &domain.AuditTarget{Type: "department", ID: "d-1"}, OccurredAt: at,
		SourceService: domain.AuditSourceService, SourceEventType: domain.AuditSourceDepartmentUpdated,
		IPAddress: "203.0.113.9", UserAgent: "ops-cli", TraceID: "t-1", Metadata: json.RawMessage(`{"a":1}`),
	})
	assert.Equal(t, audit.PlatformTenantID, e.TenantID, "every entry is platform-owned")
	assert.Equal(t, audit.ActorUser, e.Actor.Type)
	assert.Equal(t, &audit.Target{Type: "department", ID: "d-1"}, e.Target)
	assert.Equal(t, at, e.OccurredAt)
	assert.Equal(t, "203.0.113.9", e.IPAddress)
	assert.JSONEq(t, `{"a":1}`, string(e.Metadata))
	require.NoError(t, audit.Validate(e, uuid.New().String(), 0))

	sys := toLibraryEntry(&domain.AuditEntry{Actor: domain.AuditActor{Type: domain.AuditActorIAMSystem, ID: domain.SystemActorID}})
	assert.Equal(t, audit.SystemActor(), sys.Actor)
	assert.Nil(t, sys.Target)
}

func TestDeptLockByIDFromTx_Errors(t *testing.T) {
	_, err := deptLockByIDFromTx(context.Background(), &mockTxWithQueryRow{rows: []pgx.Row{mockRow{err: pgx.ErrNoRows}}}, uuid.New())
	assert.ErrorIs(t, err, domain.ErrDepartmentNotFound)
	_, err = deptLockByIDFromTx(context.Background(), &mockTxWithQueryRow{rows: []pgx.Row{mockRow{err: errScan}}}, uuid.New())
	assert.Equal(t, errScan, err)
}

func TestPlanLockByCodeFromTx_Errors(t *testing.T) {
	_, err := planLockByCodeFromTx(context.Background(), &mockTxWithQueryRow{rows: []pgx.Row{mockRow{err: pgx.ErrNoRows}}}, domain.PlanPro)
	assert.ErrorIs(t, err, domain.ErrPlanNotFound)
	_, err = planLockByCodeFromTx(context.Background(), &mockTxWithQueryRow{rows: []pgx.Row{mockRow{err: errScan}}}, domain.PlanPro)
	assert.Equal(t, errScan, err)
}
