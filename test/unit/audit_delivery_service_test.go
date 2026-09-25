// Unit tests for internal/core/service/audit_delivery_service.go (LLD
// §7.6.1, CAT-D14) and port's audit-request context helpers.
package unit_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePendingAuditRepo records every call the drainer makes.
type fakePendingAuditRepo struct {
	due                         []*domain.PendingAuditEntry
	claimErr, markErr, countErr error
	claimLimit                  int
	delivered, retried, failed  []uuid.UUID
	lastErrs                    map[uuid.UUID]string
	counts                      map[string]int
}

func (f *fakePendingAuditRepo) ClaimDue(_ context.Context, limit int) ([]*domain.PendingAuditEntry, error) {
	f.claimLimit = limit
	return f.due, f.claimErr
}

func (f *fakePendingAuditRepo) MarkDelivered(_ context.Context, id uuid.UUID) error {
	f.delivered = append(f.delivered, id)
	return f.markErr
}

func (f *fakePendingAuditRepo) MarkRetry(_ context.Context, id uuid.UUID, lastErr string) error {
	f.retried = append(f.retried, id)
	f.lastErrs[id] = lastErr
	return f.markErr
}

func (f *fakePendingAuditRepo) MarkFailed(_ context.Context, id uuid.UUID, lastErr string) error {
	f.failed = append(f.failed, id)
	f.lastErrs[id] = lastErr
	return f.markErr
}

func (f *fakePendingAuditRepo) CountByStatus(context.Context) (map[string]int, error) {
	return f.counts, f.countErr
}

// fakeAuditClient answers each idempotency key with a scripted error.
type fakeAuditClient struct {
	errs map[string]error
	keys []string
}

func (f *fakeAuditClient) WriteEntry(_ context.Context, key string, _ domain.AuditEntry) error {
	f.keys = append(f.keys, key)
	return f.errs[key]
}

type recordingWarnLogger struct{ msgs []string }

func (l *recordingWarnLogger) Warn(msg string, _ map[string]interface{}) {
	l.msgs = append(l.msgs, msg)
}

func pendingEntry() *domain.PendingAuditEntry {
	return &domain.PendingAuditEntry{ID: uuid.New(), Entry: domain.AuditEntry{EntryType: domain.AuditEntryPlanUpdated}}
}

func TestAuditDelivery_DrainOnce_RoutesEachOutcome(t *testing.T) {
	ok, rejected, transient := pendingEntry(), pendingEntry(), pendingEntry()
	repo := &fakePendingAuditRepo{due: []*domain.PendingAuditEntry{ok, rejected, transient}, lastErrs: map[uuid.UUID]string{}}
	client := &fakeAuditClient{errs: map[string]error{
		rejected.ID.String():  fmt.Errorf("%w: AL-5 status 422", port.ErrAuditEntryRejected),
		transient.ID.String(): errors.New("AL-5 unavailable (status 503)"),
	}}
	log := &recordingWarnLogger{}
	svc := service.NewAuditDeliveryService(repo, client).WithLogger(log)

	res, err := svc.DrainOnce(context.Background(), 25)
	require.NoError(t, err)
	assert.Equal(t, service.DrainResult{Delivered: 1, Rejected: 1, Retried: 1}, res)
	assert.Equal(t, 3, res.Claimed())
	assert.Equal(t, 25, repo.claimLimit)
	assert.Equal(t, []string{ok.ID.String(), rejected.ID.String(), transient.ID.String()}, client.keys,
		"each row's id is its AL-5 Idempotency-Key")
	assert.Equal(t, []uuid.UUID{ok.ID}, repo.delivered)
	assert.Equal(t, []uuid.UUID{rejected.ID}, repo.failed)
	assert.Equal(t, []uuid.UUID{transient.ID}, repo.retried)
	assert.Contains(t, repo.lastErrs[rejected.ID], "422")
	assert.Contains(t, repo.lastErrs[transient.ID], "503")
	assert.Len(t, log.msgs, 2, "a rejection and a retry are each logged")
}

func TestAuditDelivery_DrainOnce_MarkFailuresAreLoggedNotReturned(t *testing.T) {
	ok, rejected, transient := pendingEntry(), pendingEntry(), pendingEntry()
	repo := &fakePendingAuditRepo{
		due:      []*domain.PendingAuditEntry{ok, rejected, transient},
		markErr:  errors.New("db down"),
		lastErrs: map[uuid.UUID]string{},
	}
	client := &fakeAuditClient{errs: map[string]error{
		rejected.ID.String():  port.ErrAuditEntryRejected,
		transient.ID.String(): errors.New("timeout"),
	}}
	log := &recordingWarnLogger{}
	res, err := service.NewAuditDeliveryService(repo, client).WithLogger(log).DrainOnce(context.Background(), 10)
	require.NoError(t, err)
	assert.Equal(t, 3, res.Claimed())
	assert.Len(t, log.msgs, 5, "three mark failures plus the rejection and retry warnings")
}

func TestAuditDelivery_DrainOnce_ClaimErrorIsReturned(t *testing.T) {
	repo := &fakePendingAuditRepo{claimErr: errors.New("db down")}
	res, err := service.NewAuditDeliveryService(repo, &fakeAuditClient{}).DrainOnce(context.Background(), 10)
	require.Error(t, err)
	assert.Zero(t, res.Claimed())
}

func TestAuditDelivery_DrainOnce_NilLoggerIsSafe(t *testing.T) {
	e := pendingEntry()
	repo := &fakePendingAuditRepo{due: []*domain.PendingAuditEntry{e}, lastErrs: map[uuid.UUID]string{}}
	client := &fakeAuditClient{errs: map[string]error{e.ID.String(): errors.New("timeout")}}
	res, err := service.NewAuditDeliveryService(repo, client).WithLogger(nil).DrainOnce(context.Background(), 10)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Retried)
}

func TestAuditDelivery_Backlog(t *testing.T) {
	repo := &fakePendingAuditRepo{counts: map[string]int{"pending": 3, "failed": 1}}
	counts, err := service.NewAuditDeliveryService(repo, &fakeAuditClient{}).Backlog(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"pending": 3, "failed": 1}, counts)
}

func TestAuditRequestContext_RoundTripAndZeroDefault(t *testing.T) {
	assert.Equal(t, domain.AuditRequest{}, port.AuditRequestFromContext(context.Background()))
	req := domain.AuditRequest{ActorID: uuid.New(), IPAddress: "198.51.100.1", UserAgent: "ua", TraceID: "t"}
	assert.Equal(t, req, port.AuditRequestFromContext(port.WithAuditRequest(context.Background(), req)))
}
