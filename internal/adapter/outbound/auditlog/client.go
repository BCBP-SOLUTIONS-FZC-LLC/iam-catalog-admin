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
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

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
		// otelhttp injects the traceparent and records a client span, so a
		// delivery joins the trace the drainer's context carries.
		http: &http.Client{Timeout: timeout, Transport: otelhttp.NewTransport(http.DefaultTransport)},
	}
}

// request is AL-5's body: the stored entry plus the platform tenant.
type request struct {
	TenantID string `json:"tenant_id"`
	domain.AuditEntry
}

// WriteEntry calls AL-5. 201 (created) and 200 (idempotent replay of
// idempotencyKey) are success; 429 and 5xx are transient; any other
// non-2xx is a permanent rejection wrapping port.ErrAuditEntryRejected.
func (c *Client) WriteEntry(ctx context.Context, idempotencyKey string, entry domain.AuditEntry) error {
	body, err := json.Marshal(request{TenantID: c.platformTenant.String(), AuditEntry: entry})
	if err != nil {
		return fmt.Errorf("%w: encode entry: %v", port.ErrAuditEntryRejected, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/internal/audit-entries", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: build request: %v", port.ErrAuditEntryRejected, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)
	// This service calls AL-5 as the reserved iam-system principal (Audit
	// LLD §10.2); mTLS peer identity is the mesh's job.
	req.Header.Set("x-user-id", domain.SystemActorID)
	req.Header.Set("x-tenant-id", c.platformTenant.String())
	req.Header.Set("x-tenant-roles", "iam-system")

	resp, err := c.http.Do(req)
	if err != nil {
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
		return nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fmt.Errorf("auditlog: AL-5 unavailable (status %d)", resp.StatusCode)
	default:
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return fmt.Errorf("%w: AL-5 status %d: %s", port.ErrAuditEntryRejected, resp.StatusCode, bytes.TrimSpace(snippet))
	}
}
