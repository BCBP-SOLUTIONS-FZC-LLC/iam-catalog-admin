package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockTxWithExec overrides Exec to return a fixed error.
type mockTxWithExec struct {
	panicTx
	err error
}

func (m *mockTxWithExec) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, m.err
}

func TestEnqueueAuditFromTx_NilEntryWritesNothing(t *testing.T) {
	// panicTx panics on any call, so reaching the database would fail the test.
	require.NoError(t, enqueueAuditFromTx(context.Background(), panicTx{}, uuid.New(), nil))
}

func TestEnqueueAuditFromTx_UnencodableEntry(t *testing.T) {
	err := enqueueAuditFromTx(context.Background(), panicTx{}, uuid.New(),
		&domain.AuditEntry{Metadata: json.RawMessage("not valid json")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encode entry")
}

func TestEnqueueAuditFromTx_ExecError(t *testing.T) {
	boom := errors.New("insert failed")
	err := enqueueAuditFromTx(context.Background(), &mockTxWithExec{err: boom}, uuid.New(), &domain.AuditEntry{})
	assert.Equal(t, boom, err)
}

func TestClaimDueFromTx_QueryError(t *testing.T) {
	_, err := claimDueFromTx(context.Background(), &mockTxWithQuery{err: errScan}, 10, time.Minute)
	assert.Equal(t, errScan, err)
}

func TestClaimDueFromTx_ScanError(t *testing.T) {
	_, err := claimDueFromTx(context.Background(), &mockTxWithScanErrRows{scanErr: errScan}, 10, time.Minute)
	assert.Equal(t, errScan, err)
}

func TestCountByStatusFromTx_QueryError(t *testing.T) {
	_, err := countByStatusFromTx(context.Background(), &mockTxWithQuery{err: errScan})
	assert.Equal(t, errScan, err)
}

func TestCountByStatusFromTx_ScanError(t *testing.T) {
	_, err := countByStatusFromTx(context.Background(), &mockTxWithScanErrRows{scanErr: errScan})
	assert.Equal(t, errScan, err)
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

func TestTruncate(t *testing.T) {
	assert.Equal(t, "short", truncate("short", maxAuditErrorLen))
	assert.Len(t, truncate(strings.Repeat("x", maxAuditErrorLen+50), maxAuditErrorLen), maxAuditErrorLen)
}

// claimRows yields one pending row whose entry body is fixed, then reports
// iterErr from Err.
type claimRows struct {
	mockRows
	body    []byte
	iterErr error
}

func (r *claimRows) Err() error { return r.iterErr }
func (r *claimRows) Scan(dest ...any) error {
	*dest[0].(*uuid.UUID) = uuid.New()
	*dest[1].(*[]byte) = r.body
	*dest[2].(*int) = 1
	return nil
}

// claimTx returns rows from Query and err from Exec.
type claimTx struct {
	panicTx
	rows    pgx.Rows
	execErr error
}

func (m *claimTx) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) { return m.rows, nil }
func (m *claimTx) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, m.execErr
}

func TestClaimDueFromTx_RowsErr(t *testing.T) {
	_, err := claimDueFromTx(context.Background(), &claimTx{rows: &claimRows{body: []byte(`{}`), iterErr: errScan}}, 10, time.Minute)
	assert.Equal(t, errScan, err)
}

func TestClaimDueFromTx_ParkingUndecodableRowFails(t *testing.T) {
	boom := errors.New("update failed")
	_, err := claimDueFromTx(context.Background(), &claimTx{rows: &claimRows{body: []byte(`[]`)}, execErr: boom}, 10, time.Minute)
	assert.Equal(t, boom, err)
}

func TestWithClaimLease(t *testing.T) {
	r := NewPendingAuditEntryRepository(nil)
	assert.Equal(t, defaultClaimLease, r.lease)
	assert.Equal(t, 90*time.Second, r.WithClaimLease(90*time.Second).lease)
	assert.Equal(t, 90*time.Second, r.WithClaimLease(0).lease, "non-positive is ignored")
}
