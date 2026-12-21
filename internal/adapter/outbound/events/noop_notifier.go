// Package events provides EventNotifier implementations for the catalog-admin
// service. Two implementations exist:
//
//   - NoopEventNotifier — default; does nothing. Used when CATALOG_SNS_TOPIC_ARN is
//     unset (local dev, pre-infra environments). No external dependencies.
//
//   - SNSEventNotifier — publishes a DepartmentCatalogChanged CloudEvent to
//     the iam-catalog-events SNS topic so downstream consumers
//     (iam-org-membership via catalog-orgm-q, iam-group-mapping via
//     catalog-groupmap-q) can immediately clear their om:departments /
//     gm:departments caches instead of waiting up to 10 minutes for TTL
//     expiry (Gap-12 fix). Active when CATALOG_SNS_TOPIC_ARN is set.
//
// main.go selects the implementation automatically based on CATALOG_SNS_TOPIC_ARN —
// no code change needed once infra provisions the topic and queues.
package events

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// NoopEventNotifier satisfies port.EventNotifier without publishing anything.
// Used as the default when CATALOG_SNS_TOPIC_ARN is not configured.
type NoopEventNotifier struct{}

var _ port.EventNotifier = (*NoopEventNotifier)(nil)

// NewNoopEventNotifier builds a NoopEventNotifier.
func NewNoopEventNotifier() *NoopEventNotifier { return &NoopEventNotifier{} }

// NotifyDepartmentChanged does nothing and always returns nil.
func (n *NoopEventNotifier) NotifyDepartmentChanged(_ context.Context, _, _ string, _ port.DepartmentChangeType) error {
	return nil
}

// NotifyPlanChanged does nothing and always returns nil.
func (n *NoopEventNotifier) NotifyPlanChanged(_ context.Context, _ string, _ map[string]any) error {
	return nil
}

// NotifyRoleChanged does nothing and always returns nil.
func (n *NoopEventNotifier) NotifyRoleChanged(_ context.Context, _, _ string, _ *string, _, _ bool, _ port.RoleChangeType) error {
	return nil
}
