// AL-5 audit-entry drainer (LLD §7.6.1, CAT-D14). The department and plan
// repositories enqueue each CAT-1/CAT-2/CAT-5 audit entry into
// pending_audit_entries in the same transaction as the write it records;
// this goroutine delivers them to Audit Log's direct-write ingest. It runs
// in every server pod; concurrent replicas are safe because ClaimDue leases
// rows with FOR UPDATE SKIP LOCKED.
package main

import (
	"context"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"

	auditlogclient "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/auditlog"
	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// claimLeaseHeadroom is added to batch × timeout for the claim lease, so a
// batch that uses every second of its timeouts still finishes inside it.
const claimLeaseHeadroom = 30 * time.Second

// backlogReporter is the surface the backlog gauge needs.
type backlogReporter interface {
	Backlog(ctx context.Context) (map[string]int, error)
}

// auditDrainer is the AuditDeliveryService surface the delivery loop needs.
type auditDrainer interface {
	backlogReporter
	DrainOnce(ctx context.Context, limit int) (service.DrainResult, error)
}

// drainLogger is the logging surface the loop needs.
type drainLogger interface {
	Info(msg string, fields map[string]interface{})
	Warn(msg string, fields map[string]interface{})
}

// startAuditDelivery starts the drainer when AUDIT_LOG_BASE_URL is set
// (AUDIT_PLATFORM_TENANT_ID is already validated by validateRequiredEnv).
// When it is unset, delivery is off and loses nothing: entries stay durably
// in pending_audit_entries and are delivered once the URL is configured.
// The backlog gauge is reported either way, so a production deploy that
// forgot the URL still raises IAMCatalogAdminAuditDeliveryStalled.
func startAuditDelivery(ctx context.Context, pool *pgcommon.Pool, log drainLogger) bool {
	interval := envDuration(log, "AUDIT_DELIVERY_INTERVAL", 5*time.Second)
	baseURL := os.Getenv("AUDIT_LOG_BASE_URL")
	if baseURL == "" {
		catmetrics.AuditDeliveryEnabled.Set(0)
		log.Warn("audit-entry delivery disabled: AUDIT_LOG_BASE_URL unset; CAT-1/CAT-2/CAT-5 audit entries accumulate in pending_audit_entries until it is set", nil)
		go runAuditBacklog(ctx, service.NewAuditDeliveryService(pgadapter.NewPendingAuditEntryRepository(pool), nil), interval)
		return false
	}
	tenant := uuid.MustParse(os.Getenv("AUDIT_PLATFORM_TENANT_ID"))
	batch := envInt(log, "AUDIT_DELIVERY_BATCH_SIZE", 50)
	timeout := envDuration(log, "AUDIT_LOG_TIMEOUT", 5*time.Second)
	// Rows in a claimed batch are delivered one after another, so the lease
	// must cover the whole batch, not one request.
	lease := time.Duration(batch)*timeout + claimLeaseHeadroom
	svc := service.NewAuditDeliveryService(
		pgadapter.NewPendingAuditEntryRepository(pool).WithClaimLease(lease),
		auditlogclient.New(baseURL, tenant, timeout),
	).WithLogger(log)
	catmetrics.AuditDeliveryEnabled.Set(1)
	go runAuditDelivery(ctx, svc, interval, batch, log)
	log.Info("audit-entry delivery wired", map[string]interface{}{
		"audit_log_base_url": baseURL, "platform_tenant_id": tenant.String(), "claim_lease": lease.String(),
	})
	return true
}

// runAuditDelivery drains on every interval tick until ctx is canceled. A
// batch that was delivered in full is followed immediately by another
// drain, so a backlog clears without waiting a tick per batch. A batch with
// any failure waits for the next tick instead, so an Audit Log outage is not
// hammered with the whole backlog back to back.
func runAuditDelivery(ctx context.Context, d auditDrainer, interval time.Duration, batch int, log drainLogger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil {
			res, err := d.DrainOnce(ctx, batch)
			if err != nil {
				log.Warn("audit-entry drain failed", map[string]interface{}{"error": err.Error()})
				break
			}
			catmetrics.AuditDeliveryTotal.WithLabelValues("delivered").Add(float64(res.Delivered))
			catmetrics.AuditDeliveryTotal.WithLabelValues("rejected").Add(float64(res.Rejected))
			catmetrics.AuditDeliveryTotal.WithLabelValues("retry").Add(float64(res.Retried))
			if res.Delivered < batch {
				break
			}
		}
		if ctx.Err() != nil {
			return
		}
		refreshBacklog(ctx, d)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// runAuditBacklog only reports the backlog gauge, for when delivery is off.
func runAuditBacklog(ctx context.Context, d backlogReporter, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		refreshBacklog(ctx, d)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func refreshBacklog(ctx context.Context, d backlogReporter) {
	counts, err := d.Backlog(ctx)
	if err != nil {
		return
	}
	for status, n := range counts {
		catmetrics.AuditEntries.WithLabelValues(status).Set(float64(n))
	}
}

// envDuration parses a Go duration env var, falling back to def (with a
// warning, not silently) on a malformed or non-positive value.
func envDuration(log drainLogger, key string, def time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		log.Warn("invalid duration env var, using default", map[string]interface{}{"key": key, "value": raw, "default": def.String()})
		return def
	}
	return d
}

// envInt parses a positive integer env var, falling back to def (with a
// warning) on a malformed or non-positive value.
func envInt(log drainLogger, key string, def int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		log.Warn("invalid integer env var, using default", map[string]interface{}{"key": key, "value": raw, "default": def})
		return def
	}
	return n
}
