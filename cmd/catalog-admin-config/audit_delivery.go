// Audit Log AL-5 delivery through platform-audit's outbox (LLD §7.6.1,
// CAT-D14; platform-audit iam-adopters §5.2). The department and plan
// repositories enqueue each CAT-1/CAT-2/CAT-5/CAT-5a entry into
// pending_audit_entries in the same transaction as the write it records;
// the library's Runner delivers them from every server pod. Concurrent
// replicas are safe: the Runner claims rows with a lease. pending_audit_entries
// has no row security, so the app pool sees every row and is the runner pool.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	auditconfig "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/config"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// auditStopTimeoutFor bounds the Runner's in-flight batch at shutdown: one
// AL-5 call (AUDIT_LOG_TIMEOUT, 5s by default) plus 5s of bookkeeping, at
// least 10s and at most 15s. It runs alongside the metrics server's 10s
// shutdown: SHUTDOWN_DELAY 5s + API 30s + 15s + 5s flush = 55s, the grace
// period. An AUDIT_LOG_TIMEOUT above 10s can be cut off; that delivery is
// retried later under the same key.
func auditStopTimeoutFor(auditLogTimeout time.Duration) time.Duration {
	return min(max(auditLogTimeout+5*time.Second, 10*time.Second), 15*time.Second)
}

// auditLogger is the logging surface the wiring and the library need; the
// service's logger.Logger satisfies it.
type auditLogger = audit.Logger

// auditOutbox is the platform-audit wiring main owns: one Enqueuer for the
// repositories and one Runner for delivery.
type auditOutbox struct {
	enq    *auditoutbox.Enqueuer
	runner *auditoutbox.Runner
}

// auditEnvLookup reads the AUDIT_* environment, defaulting
// AUDIT_SOURCE_SERVICE to this service's name so an unset variable does not
// fail startup.
func auditEnvLookup(name string) (string, bool) {
	v, ok := os.LookupEnv(name)
	if name == auditconfig.EnvSourceService && v == "" {
		return domain.AuditSourceService, true
	}
	return v, ok
}

// loadAuditConfig resolves the AUDIT_* configuration. AUDIT_SOURCE_SERVICE
// must be this service's name: it is the source_service every entry carries.
func loadAuditConfig() (auditconfig.Config, error) {
	cfg, err := auditconfig.FromLookup("", auditEnvLookup)
	if err != nil {
		return cfg, err
	}
	if cfg.SourceService != domain.AuditSourceService {
		return cfg, fmt.Errorf("%w: AUDIT_SOURCE_SERVICE must be %q, got %q", audit.ErrConfig, domain.AuditSourceService, cfg.SourceService)
	}
	return cfg, nil
}

// newAuditOutbox builds the Enqueuer and Runner. Every failure is fatal for
// the caller: a malformed AUDIT_* value, an app role that cannot INSERT into
// pending_audit_entries (Enqueue would otherwise swallow SQLSTATE 42501 and
// lose every entry), or a runner pool that cannot see every row. An unset
// AUDIT_LOG_BASE_URL is not fatal: delivery is disabled, entries queue
// durably and the backlog gauges report them.
func newAuditOutbox(ctx context.Context, pool *pgcommon.Pool, log auditLogger) (*auditOutbox, error) {
	cfg, err := loadAuditConfig()
	if err != nil {
		return nil, err
	}
	labels := gincommon.MetricsConstLabels()
	warnings, err := audit.InitMetrics(audit.MetricsIdentity{
		Domain: labels["domain"], Service: labels["service"], Environment: labels["environment"],
	}, gincommon.MetricsRegisterer())
	if err != nil {
		return nil, fmt.Errorf("init platform-audit metrics: %w", err)
	}
	for _, w := range warnings {
		log.Warn("platform-audit metric registration warning", map[string]interface{}{"metric": w.Metric, "error": w.Error()})
	}
	if err := auditoutbox.CheckEnqueueAccess(ctx, pool); err != nil {
		return nil, err
	}
	enq, err := auditoutbox.NewEnqueuer(pgadapter.AuditEnqueueConfig(cfg.EnqueueConfig(log)))
	if err != nil {
		return nil, err
	}
	client, err := cfg.NewClient(log)
	if err != nil {
		return nil, err
	}
	catmetrics.SetAuditDeliveryEnabled(client != nil)
	if client == nil {
		log.Warn("audit-entry delivery disabled: AUDIT_LOG_BASE_URL unset; CAT-1/CAT-2/CAT-5 audit entries accumulate in pending_audit_entries until it is set", nil)
	}
	rc := cfg.RunnerConfig(pool, client, enq, log)
	rc.Observer = legacyAuditMetrics{}
	runner, err := auditoutbox.NewRunner(rc)
	if err != nil {
		return nil, err
	}
	log.Info("platform-audit outbox wired", map[string]interface{}{
		"delivery_enabled": client != nil, "audit_log_base_url": cfg.BaseURL, "claim_lease": cfg.ClaimLease.String(),
	})
	return &auditOutbox{enq: enq, runner: runner}, nil
}

// start runs the Runner until ctx is canceled or stop is called.
func (a *auditOutbox) start(ctx context.Context, log auditLogger) {
	go func() {
		if err := a.runner.Start(ctx); err != nil {
			log.Error("platform-audit runner stopped with error", map[string]interface{}{"error": err.Error()})
		}
	}()
}

// stop waits for the in-flight batch, bounded by timeout. An interrupted
// delivery is retried later under the same idempotency key.
func (a *auditOutbox) stop(timeout time.Duration, log auditLogger) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := a.runner.Stop(ctx); err != nil {
		log.Error("platform-audit runner stop error", map[string]interface{}{"error": err.Error()})
	}
}

// legacyAuditMetrics feeds this service's pre-library audit metrics from the
// Runner during platform-audit's compatibility period (platform-audit LLD §19.5), so the
// IAMCatalogAdminAuditEntriesRejected / …DeliveryStalled alerts and the
// dashboard keep working. New monitoring uses platform_audit_*.
type legacyAuditMetrics struct{}

// Delivered maps the library outcome onto the registry's fixed outcome set:
// delivered → success; a permanent rejection or an invalid stored row →
// failure; everything that waits and retries (retry, skew, not_admitted) →
// error.
func (legacyAuditMetrics) Delivered(_ string, reason audit.Outcome) {
	outcome := catmetrics.AuditOutcomeRetry
	switch reason {
	case audit.OutcomeDelivered:
		outcome = catmetrics.AuditOutcomeDelivered
	case audit.OutcomeRejected, audit.OutcomeInvalid:
		outcome = catmetrics.AuditOutcomeRejected
	}
	catmetrics.AddAuditDelivery(outcome, 1)
}

// Backlog sets iam_catalog_admin_pending_audit_entries{status} from the
// Runner's sample.
func (legacyAuditMetrics) Backlog(pending, failed int, _ time.Duration) {
	catmetrics.SetPendingAuditEntries("pending", int64(pending))
	catmetrics.SetPendingAuditEntries("failed", int64(failed))
}
