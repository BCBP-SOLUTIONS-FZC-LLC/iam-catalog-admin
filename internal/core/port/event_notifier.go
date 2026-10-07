package port

import "context"

// DepartmentChangeType describes what kind of write triggered the notification.
type DepartmentChangeType string

const (
	DepartmentCreated     DepartmentChangeType = "created"
	DepartmentRenamed     DepartmentChangeType = "renamed"
	DepartmentRetired     DepartmentChangeType = "retired"
	DepartmentReactivated DepartmentChangeType = "reactivated"
)

// EventNotifier is the outbound port for notifying downstream consumers that
// the department or plan catalog has changed. Implementations publish
// DepartmentCatalogChanged / PlanCatalogChanged events so consumers
// (iam-org-membership, iam-group-mapping) can immediately clear their
// om:departments/om:plans/gm:departments caches instead of waiting up to
// 10 minutes for TTL expiry (Gap-12 fix; om:plans gap closed).
//
// The interface is intentionally narrow — callers only need to fire-and-forget
// a lightweight notification after a successful write. The event carries enough
// for a consumer to know *something* changed; consumers always re-fetch the
// full catalog from CAT-I1/CAT-I2 on a cache miss.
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

	// NotifyPlanChanged fires a PlanCatalogChanged event after a successful
	// CAT-5 write. code is the tier ("starter", "pro", "enterprise").
	// Always best-effort — a notification failure must never fail the
	// caller's response (cache TTL self-heals within 60s).
	NotifyPlanChanged(ctx context.Context, code string) error
}
