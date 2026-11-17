package main

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	auditconfig "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/config"
	"github.com/prometheus/client_golang/prometheus/testutil"

	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

type recLogger struct {
	mu   sync.Mutex
	warn []string
}

func (l *recLogger) Warn(msg string, _ map[string]interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warn = append(l.warn, msg)
}

func TestAuditEnvLookup_DefaultsSourceServiceOnly(t *testing.T) {
	t.Setenv(auditconfig.EnvSourceService, "")
	if v, ok := auditEnvLookup(auditconfig.EnvSourceService); !ok || v != domain.AuditSourceService {
		t.Fatalf("unset AUDIT_SOURCE_SERVICE = %q, %v", v, ok)
	}
	t.Setenv(auditconfig.EnvSourceService, "other-service")
	if v, _ := auditEnvLookup(auditconfig.EnvSourceService); v != "other-service" {
		t.Fatalf("a set value must pass through, got %q", v)
	}
	t.Setenv(auditconfig.EnvBaseURL, "")
	if v, _ := auditEnvLookup(auditconfig.EnvBaseURL); v != "" {
		t.Fatalf("other variables get no default, got %q", v)
	}
}

func TestLoadAuditConfig(t *testing.T) {
	t.Setenv(auditconfig.EnvSourceService, "")
	t.Setenv(auditconfig.EnvBaseURL, "")
	cfg, err := loadAuditConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourceService != domain.AuditSourceService || cfg.DeliveryEnabled() {
		t.Fatalf("defaults: %+v", cfg)
	}

	t.Setenv(auditconfig.EnvSourceService, "iam-org-membership")
	if _, err := loadAuditConfig(); !errors.Is(err, audit.ErrConfig) {
		t.Fatalf("a foreign AUDIT_SOURCE_SERVICE must be refused, got %v", err)
	}
	t.Setenv(auditconfig.EnvSourceService, "")
	t.Setenv(auditconfig.EnvTimeout, "forever")
	if _, err := loadAuditConfig(); !errors.Is(err, audit.ErrConfig) {
		t.Fatalf("a malformed AUDIT_LOG_TIMEOUT must be refused, got %v", err)
	}
}

func TestValidateRequiredEnv_MalformedAuditConfigPanics(t *testing.T) {
	t.Setenv("VALKEY_URL", "localhost:6379")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin?sslmode=disable")
	t.Setenv(auditconfig.EnvBaseURL, "http://audit-log:8080/with/path")
	mustPanic(t, func() { validateRequiredEnv("dev") })
	t.Setenv(auditconfig.EnvBaseURL, "http://audit-log:8080")
	mustNotPanic(t, func() { validateRequiredEnv("dev") })
}

func TestLegacyAuditMetrics(t *testing.T) {
	m := legacyAuditMetrics{}
	for _, tc := range []struct {
		reason audit.Outcome
		want   string
	}{
		{audit.OutcomeDelivered, catmetrics.AuditOutcomeDelivered},
		{audit.OutcomeRejected, catmetrics.AuditOutcomeRejected},
		{audit.OutcomeInvalid, catmetrics.AuditOutcomeRejected},
		{audit.OutcomeRetry, catmetrics.AuditOutcomeRetry},
		{audit.OutcomeSkew, catmetrics.AuditOutcomeRetry},
		{audit.OutcomeNotAdmitted, catmetrics.AuditOutcomeRetry},
	} {
		c := catmetrics.AuditDeliveryTotal.WithLabelValues(tc.want)
		before := testutil.ToFloat64(c)
		m.Delivered(domain.AuditEntryDepartmentCreated, tc.reason)
		if got := testutil.ToFloat64(c) - before; got != 1 {
			t.Fatalf("%s → %s: delta %v", tc.reason, tc.want, got)
		}
	}

	m.Backlog(7, 2, time.Minute)
	if got := testutil.ToFloat64(catmetrics.AuditEntries.WithLabelValues("pending")); got != 7 {
		t.Fatalf("pending gauge = %v", got)
	}
	if got := testutil.ToFloat64(catmetrics.AuditEntries.WithLabelValues("failed")); got != 2 {
		t.Fatalf("failed gauge = %v", got)
	}
}

func TestEnvDuration(t *testing.T) {
	log := &recLogger{}
	t.Setenv("X_DUR", "")
	if got := envDuration(log, "X_DUR", time.Second); got != time.Second {
		t.Fatalf("unset: %v", got)
	}
	t.Setenv("X_DUR", "250ms")
	if got := envDuration(log, "X_DUR", time.Second); got != 250*time.Millisecond {
		t.Fatalf("valid: %v", got)
	}
	for _, bad := range []string{"soon", "-1s"} {
		t.Setenv("X_DUR", bad)
		if got := envDuration(log, "X_DUR", time.Second); got != time.Second {
			t.Fatalf("%q: %v", bad, got)
		}
	}
	if len(log.warn) != 2 {
		t.Fatalf("each malformed value must warn, got %v", log.warn)
	}
}

func TestAuditStopTimeoutFor(t *testing.T) {
	for _, tc := range []struct{ in, want time.Duration }{
		{0, 10 * time.Second},
		{5 * time.Second, 10 * time.Second},
		{8 * time.Second, 13 * time.Second},
		{25 * time.Second, 15 * time.Second},
	} {
		if got := auditStopTimeoutFor(tc.in); got != tc.want {
			t.Errorf("auditStopTimeoutFor(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}
}
