package service

import (
	"context"
	"errors"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// DrainResult counts one DrainOnce pass's outcomes. The composition root
// turns them into iam_catalog_admin_audit_delivery_total (this layer may
// not import the metrics package).
type DrainResult struct {
	Delivered int
	Rejected  int
	Retried   int
}

// Claimed is the number of rows the pass claimed.
func (r DrainResult) Claimed() int { return r.Delivered + r.Rejected + r.Retried }

// AuditDeliveryService drains pending_audit_entries to Audit Log's AL-5
// direct-write ingest (LLD §7.6.1, CAT-D14): the delivery half of the
// hand-off the department and plan repositories enqueue in the same
// transaction as each CAT-1/CAT-2/CAT-5 write. Delivery is at-least-once;
// each row's id is its AL-5 Idempotency-Key, so a retry after a lost
// response never double-records.
type AuditDeliveryService struct {
	entries port.PendingAuditEntryRepository
	client  port.AuditLogClient
	logger  port.Logger
}

func NewAuditDeliveryService(entries port.PendingAuditEntryRepository, client port.AuditLogClient) *AuditDeliveryService {
	return &AuditDeliveryService{entries: entries, client: client}
}

// WithLogger injects the logger for delivery failures. Safe to call with
// nil (no-op).
func (s *AuditDeliveryService) WithLogger(l port.Logger) *AuditDeliveryService {
	s.logger = l
	return s
}

// DrainOnce claims up to limit due rows and delivers each. Success deletes
// the row; a permanent rejection (port.ErrAuditEntryRejected) parks it as
// 'failed'; anything else leaves it pending for its already-scheduled
// backoff retry. Returns an error only when the claim itself fails.
func (s *AuditDeliveryService) DrainOnce(ctx context.Context, limit int) (DrainResult, error) {
	var res DrainResult
	due, err := s.entries.ClaimDue(ctx, limit)
	if err != nil {
		return res, err
	}
	for _, p := range due {
		werr := s.client.WriteEntry(ctx, p.ID.String(), p.Entry)
		switch {
		case werr == nil:
			res.Delivered++
			if err := s.entries.MarkDelivered(ctx, p.ID); err != nil {
				// Harmless: the row is redelivered after its backoff and
				// AL-5 answers the replayed key with 200.
				s.warn("audit delivery: mark delivered failed", p.ID.String(), err)
			}
		case errors.Is(werr, port.ErrAuditEntryRejected):
			res.Rejected++
			s.warn("audit delivery: entry permanently rejected by audit log", p.ID.String(), werr)
			if err := s.entries.MarkFailed(ctx, p.ID, werr.Error()); err != nil {
				s.warn("audit delivery: mark failed did not persist", p.ID.String(), err)
			}
		default:
			res.Retried++
			s.warn("audit delivery: delivery failed, will retry", p.ID.String(), werr)
			if err := s.entries.MarkRetry(ctx, p.ID, werr.Error()); err != nil {
				s.warn("audit delivery: mark retry did not persist", p.ID.String(), err)
			}
		}
	}
	return res, nil
}

// Backlog returns the pending_audit_entries row count per status.
func (s *AuditDeliveryService) Backlog(ctx context.Context) (map[string]int, error) {
	return s.entries.CountByStatus(ctx)
}

func (s *AuditDeliveryService) warn(msg, id string, err error) {
	if s.logger != nil {
		s.logger.Warn(msg, map[string]interface{}{"entry_id": id, "error": err.Error()})
	}
}
