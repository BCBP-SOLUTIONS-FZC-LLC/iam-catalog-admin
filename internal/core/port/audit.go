package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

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
