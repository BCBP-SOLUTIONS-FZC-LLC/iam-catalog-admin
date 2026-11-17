package postgres

import (
	"context"
	"fmt"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// AuditEnqueueConfig returns base with the settings this service's
// pending_audit_entries requires (platform-audit iam-adopters §5.2):
// IDFromKey, so a row's id equals its AL-5 Idempotency-Key exactly as the
// pre-library code wrote it (old and new pods agree on both during the
// rollout), and SourceService defaulted to this service's name.
func AuditEnqueueConfig(base auditoutbox.EnqueueConfig) auditoutbox.EnqueueConfig {
	base.IDFromKey = true
	if base.SourceService == "" {
		base.SourceService = domain.AuditSourceService
	}
	return base
}

// defaultAuditEnqueuer is the Enqueuer a repository uses until the
// composition root injects the configured one (WithAuditEnqueuer). It has
// no logger, so an entry the library rejects is only counted
// (platform_audit_invalid_entries_total); main always injects its own.
var defaultAuditEnqueuer = func() *auditoutbox.Enqueuer {
	enq, err := auditoutbox.NewEnqueuer(AuditEnqueueConfig(auditoutbox.EnqueueConfig{}))
	if err != nil {
		panic(fmt.Sprintf("platform-audit default enqueuer: %v", err)) // fixed, valid config
	}
	return enq
}()

// enqueueAudit writes entry into pending_audit_entries inside tx, the same
// transaction as the departments/plans write it records (LLD §7.6.1). A nil
// entry (nothing changed) writes nothing.
//
// key is domain.AuditKey's uuidv5(table:id:record_version:updated_at), sent
// verbatim: the pre-library code used it as the row id and Idempotency-Key,
// so a change enqueued by an old pod and resent by a new one carries the
// same key (iam-adopters §5.2 step 3). Every entry is platform-owned, so
// tenant_id is audit.PlatformTenantID, written at enqueue.
//
// platform-audit's Enqueue never fails the write for a bad entry: an entry
// it rejects is logged, counted and skipped (PA-INV-1), and a duplicate key
// is a no-op. Any other database error (the table missing, the connection
// lost) is returned and rolls the write back.
func enqueueAudit(ctx context.Context, tx pgx.Tx, enq *auditoutbox.Enqueuer, key uuid.UUID, entry *domain.AuditEntry) error {
	if entry == nil {
		return nil
	}
	return enq.Enqueue(ctx, tx, toLibraryEntry(entry), key.String())
}

// toLibraryEntry maps the domain entry onto platform-audit's AL-5 body; the
// two share the wire shape field for field.
func toLibraryEntry(e *domain.AuditEntry) audit.Entry {
	out := audit.Entry{
		TenantID:        audit.PlatformTenantID,
		EntryType:       e.EntryType,
		Action:          e.Action,
		Actor:           audit.Actor{Type: audit.ActorType(e.Actor.Type), ID: e.Actor.ID},
		OccurredAt:      e.OccurredAt,
		SourceService:   e.SourceService,
		SourceEventType: e.SourceEventType,
		IPAddress:       e.IPAddress,
		UserAgent:       e.UserAgent,
		TraceID:         e.TraceID,
		Metadata:        e.Metadata,
	}
	if e.Target != nil {
		out.Target = &audit.Target{Type: e.Target.Type, ID: e.Target.ID}
	}
	return out
}
