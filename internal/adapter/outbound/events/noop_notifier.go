// Package events provides EventNotifier implementations for the catalog-admin
// service. Two implementations exist:
//
//   - NoopEventNotifier — default; does nothing. Used when SNS_TOPIC_ARN is
//     unset (local dev, environments without the iam-catalog-events topic).
//     No external dependencies; safe to use before infra provisions the SNS
//     topic.
//
//   - SNSEventNotifier (to be added once iam-catalog-events SNS topic and
//     catalog-orgm-q SQS queue are provisioned by infra) — publishes a
//     DepartmentCatalogChanged message so iam-org-membership and
//     iam-group-mapping can immediately clear their om:departments /
//     gm:departments caches instead of waiting ~10 minutes for TTL expiry
//     (Gap-12 fix).
//
// Wire the right implementation in cmd/catalog-admin-config/main.go based on
// whether SNS_TOPIC_ARN is set.
package events

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// NoopEventNotifier satisfies port.EventNotifier without publishing anything.
// Used as the default when SNS_TOPIC_ARN is not configured.
type NoopEventNotifier struct{}

var _ port.EventNotifier = (*NoopEventNotifier)(nil)

// NewNoopEventNotifier builds a NoopEventNotifier.
func NewNoopEventNotifier() *NoopEventNotifier { return &NoopEventNotifier{} }

// NotifyDepartmentChanged does nothing and always returns nil.
func (n *NoopEventNotifier) NotifyDepartmentChanged(_ context.Context, _, _ string, _ port.DepartmentChangeType) error {
	return nil
}
