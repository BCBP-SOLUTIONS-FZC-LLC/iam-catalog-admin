package port

import "context"

// DepartmentChangeType describes what kind of write triggered the notification.
type DepartmentChangeType string

const (
	DepartmentCreated DepartmentChangeType = "created"
	DepartmentRenamed DepartmentChangeType = "renamed"
	DepartmentRetired DepartmentChangeType = "retired"
)

// EventNotifier is the outbound port for notifying downstream consumers that
// the department catalog has changed. Implementations publish a
// DepartmentCatalogChanged event so consumers (iam-org-membership,
// iam-group-mapping) can immediately clear their om:departments/gm:departments
// caches instead of waiting up to 10 minutes for TTL expiry (Gap-12 fix).
//
// The interface is intentionally narrow — callers only need to fire-and-forget
// a lightweight notification after a successful CAT-1 or CAT-2 write. The
// event carries enough for a consumer to know *something* changed; consumers
// always re-fetch the full catalog from CAT-I1 on a cache miss.
//
// A nil implementation (NoopEventNotifier) is valid and used by default.
// Swap in the SNS implementation (internal/adapter/outbound/events) once the
// iam-catalog-events SNS topic and downstream queues are provisioned.
type EventNotifier interface {
	// NotifyDepartmentChanged fires a DepartmentCatalogChanged event.
	// Implementations must be safe to call after the DB write has committed.
	// Errors are best-effort — a notification failure must never fail the
	// caller's response (cache TTL self-heals within 60s).
	NotifyDepartmentChanged(ctx context.Context, departmentID, code string, changeType DepartmentChangeType) error
}
