package port

import (
	"context"
	"errors"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/google/uuid"
)

// ErrAuditEntryRejected marks a permanent AL-5 rejection (a 4xx other than
// 429, e.g. 422 unknown_entry_type / metadata_too_large). Retrying the
// same body can never succeed, so the drainer parks the row as 'failed'.
// Every other AuditLogClient error is transient.
var ErrAuditEntryRejected = errors.New("audit entry rejected by audit log")

// AuditLogClient is this service's outbound dependency on Audit Log's AL-5
// direct-write ingest (POST /api/v1/internal/audit-entries, LLD §7.6.1).
type AuditLogClient interface {
	// WriteEntry POSTs entry under idempotencyKey. A replay of an
	// already-persisted key is success (AL-5 answers 200, not 409).
	WriteEntry(ctx context.Context, idempotencyKey string, entry domain.AuditEntry) error
}

// PendingAuditEntryRepository is the drain side of pending_audit_entries
// (LLD §4.2), the durable hand-off between a CAT-1/CAT-2/CAT-5 commit and
// AL-5 delivery. The enqueue side is not on this port: the department and
// plan repositories write the row inside their own write transaction.
type PendingAuditEntryRepository interface {
	// ClaimDue atomically claims up to limit due pending rows, incrementing
	// each one's attempts and leasing it (next_attempt_at pushed out by the
	// claim lease) so a concurrent replica's claim skips it while it is in
	// flight. The retry backoff is set separately, by MarkRetry.
	ClaimDue(ctx context.Context, limit int) ([]*domain.PendingAuditEntry, error)
	// MarkDelivered deletes a delivered row.
	MarkDelivered(ctx context.Context, id uuid.UUID) error
	// MarkRetry records lastErr on a row left pending and schedules its next
	// attempt after an exponential backoff, replacing the claim lease.
	MarkRetry(ctx context.Context, id uuid.UUID, lastErr string) error
	// MarkFailed parks a permanently rejected row as 'failed'.
	MarkFailed(ctx context.Context, id uuid.UUID, lastErr string) error
	// CountByStatus returns the number of rows per status
	// ('pending'/'failed'), for the backlog gauge.
	CountByStatus(ctx context.Context) (map[string]int, error)
}

type auditRequestKey struct{}

// WithAuditRequest returns ctx carrying req, the caller information the
// audit entry for a write made under ctx records.
func WithAuditRequest(ctx context.Context, req domain.AuditRequest) context.Context {
	return context.WithValue(ctx, auditRequestKey{}, req)
}

// AuditRequestFromContext returns the AuditRequest attached by
// WithAuditRequest, or the zero value (recorded as the iam-system actor)
// when none is attached.
func AuditRequestFromContext(ctx context.Context) domain.AuditRequest {
	req, _ := ctx.Value(auditRequestKey{}).(domain.AuditRequest)
	return req
}
