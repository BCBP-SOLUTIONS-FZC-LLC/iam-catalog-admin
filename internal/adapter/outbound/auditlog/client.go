// Package auditlog implements port.AuditLogClient: this service's one
// outbound HTTP dependency, on Audit Log's AL-5 direct-write ingest
// (POST /api/v1/internal/audit-entries, LLD §7.6.1, CAT-D14). It is called
// only by the background drainer, never on a request path, so an Audit Log
// outage never fails or slows a CAT-1/CAT-2/CAT-5 write.
package auditlog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// maxErrorBody bounds how much of a rejection body is read into the error.
const maxErrorBody = 512

// maxDrainBody bounds how much of a response body is discarded so the
// connection can be reused; a larger body just closes the connection.
const maxDrainBody = 64 << 10

// Client implements port.AuditLogClient.
type Client struct {
	baseURL        string
	platformTenant uuid.UUID
	http           *http.Client
}

var _ port.AuditLogClient = (*Client)(nil)

// New constructs a Client calling Audit Log's internal API at baseURL.
// platformTenant is Audit Log's platform-scope tenant sentinel: every entry
// this service writes is a global catalog change, recorded as a
// platform-owned entry that tenant-facing AL-1 queries never return.
func New(baseURL string, platformTenant uuid.UUID, timeout time.Duration) *Client {
	return &Client{
		baseURL:        strings.TrimRight(baseURL, "/"),
		platformTenant: platformTenant,
		// W3C traceparent is injected per-request by gincommon.InjectTraceContext
		// in WriteEntry so every AL-5 delivery joins the drainer's trace context
		// without importing otelhttp directly (traces via platform-gincommon only).
		http: &http.Client{Timeout: timeout},
	}
}

// request is AL-5's body: the stored entry plus the platform tenant.
type request struct {
	TenantID string `json:"tenant_id"`
	domain.AuditEntry
}

// auditTracer records one client span per AL-5 call so the background drainer
// is visible in distributed traces. Uses gincommon's global TracerProvider
// (installed by InitTracingFromEnv) so no direct OTel import is needed beyond
// the codes package for span status.
var auditTracer = gincommon.NewTracer("iam-catalog-admin/auditlog")

// WriteEntry calls AL-5. 201 (created) and 200 (idempotent replay of
// idempotencyKey) are success; 429 and 5xx are transient; any other
// non-2xx is a permanent rejection wrapping port.ErrAuditEntryRejected.
func (c *Client) WriteEntry(ctx context.Context, idempotencyKey string, entry domain.AuditEntry) error {
	ctx, span := auditTracer.Start(ctx, "auditlog.WriteEntry")
	defer span.End()
	body, err := json.Marshal(request{TenantID: c.platformTenant.String(), AuditEntry: entry})
	if err != nil {
		return fmt.Errorf("%w: encode entry: %v", port.ErrAuditEntryRejected, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/internal/audit-entries", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: build request: %v", port.ErrAuditEntryRejected, err)
	}
	// Propagate W3C trace context through platform-gincommon so the AL-5
	// delivery joins this service's active trace — no direct OTel import needed.
	gincommon.InjectTraceContext(ctx, req.Header)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)
	// This service calls AL-5 as the reserved iam-system principal (Audit
	// LLD §10.2); mTLS peer identity is the mesh's job.
	req.Header.Set("x-user-id", domain.SystemActorID)
	req.Header.Set("x-tenant-id", c.platformTenant.String())
	req.Header.Set("x-tenant-roles", "iam-system")

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		metrics.ObserveDependencyCall("auditlog", "write_entry", metrics.DependencyOutcomeError, time.Since(start).Seconds())
		span.RecordError(err)
		span.SetStatus(codes.Error, "transport error")
		return fmt.Errorf("auditlog: AL-5 request: %w", err)
	}
	defer func() {
		// Drain (bounded) before closing so the keep-alive connection is
		// reused; an unread body makes net/http drop the connection.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBody))
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
		metrics.ObserveDependencyCall("auditlog", "write_entry", metrics.DependencyOutcomeSuccess, time.Since(start).Seconds())
		return nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		metrics.ObserveDependencyCall("auditlog", "write_entry", metrics.DependencyOutcomeError, time.Since(start).Seconds())
		span.SetStatus(codes.Error, fmt.Sprintf("AL-5 status %d", resp.StatusCode))
		return fmt.Errorf("auditlog: AL-5 unavailable (status %d)", resp.StatusCode)
	default:
		metrics.ObserveDependencyCall("auditlog", "write_entry", metrics.DependencyOutcomeFailure, time.Since(start).Seconds())
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		wrappedErr := fmt.Errorf("%w: AL-5 status %d: %s", port.ErrAuditEntryRejected, resp.StatusCode, bytes.TrimSpace(snippet))
		span.RecordError(wrappedErr)
		span.SetStatus(codes.Error, "AL-5 rejected")
		return wrappedErr
	}
}
