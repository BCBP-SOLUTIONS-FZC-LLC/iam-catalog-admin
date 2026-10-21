package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
)

type recLogger struct {
	mu          sync.Mutex
	infos, warn []string
}

func (l *recLogger) Info(msg string, _ map[string]interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.infos = append(l.infos, msg)
}

func (l *recLogger) Warn(msg string, _ map[string]interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warn = append(l.warn, msg)
}

// scriptedDrainer replays one DrainOnce result per call, then cancels the
// loop once the script is exhausted. With cancelOnBacklog it cancels at the
// first backlog refresh instead, i.e. the moment the loop stops draining and
// is about to wait for a tick.
type scriptedDrainer struct {
	results         []service.DrainResult
	errs            []error
	calls           int
	backlogs        int
	cancelOnBacklog bool
	cancel          context.CancelFunc
}

func (d *scriptedDrainer) DrainOnce(context.Context, int) (service.DrainResult, error) {
	i := d.calls
	d.calls++
	if i >= len(d.results) {
		d.cancel()
		return service.DrainResult{}, nil
	}
	return d.results[i], d.errs[i]
}

func (d *scriptedDrainer) Backlog(context.Context) (map[string]int, error) {
	d.backlogs++
	if d.cancelOnBacklog {
		d.cancel()
	}
	return map[string]int{"pending": 7, "failed": 2}, nil
}

// TestRunAuditDelivery_OnlyAFullyDeliveredBatchDrainsAgainAtOnce: a full,
// fully delivered batch is followed straight away by another drain; a batch
// with a failure stops and waits for the tick (here: an hour, so reaching
// the backlog refresh proves the loop stopped draining).
func TestRunAuditDelivery_OnlyAFullyDeliveredBatchDrainsAgainAtOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		second    service.DrainResult
		wantCalls int
	}{
		"full batch delivered, then a partial one": {service.DrainResult{Delivered: 1}, 2},
		"full batch with a retry stops at once":    {service.DrainResult{Delivered: 1, Retried: 1}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			d := &scriptedDrainer{
				results:         []service.DrainResult{{Delivered: 2}, tc.second, {Delivered: 2}},
				errs:            []error{nil, nil, nil},
				cancelOnBacklog: true,
				cancel:          cancel,
			}
			runAuditDelivery(ctx, d, time.Hour, 2, &recLogger{})
			if d.calls != tc.wantCalls {
				t.Fatalf("DrainOnce calls = %d, want %d", d.calls, tc.wantCalls)
			}
		})
	}
}

func TestRunAuditBacklog_ReportsUntilCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &scriptedDrainer{cancelOnBacklog: true, cancel: cancel}
	runAuditBacklog(ctx, d, time.Hour)
	if d.backlogs != 1 {
		t.Fatalf("backlog refreshed %d times, want 1", d.backlogs)
	}
	if got := testutil.ToFloat64(catmetrics.AuditEntries.WithLabelValues("pending")); got != 7 {
		t.Fatalf("pending gauge = %v, want 7", got)
	}
	runAuditBacklog(ctx, d, time.Hour) // already canceled: returns before refreshing
	if d.backlogs != 1 {
		t.Fatal("a canceled reporter must not refresh")
	}
}

type failingBacklog struct{}

func (failingBacklog) Backlog(context.Context) (map[string]int, error) {
	return nil, errors.New("db down")
}

func TestRefreshBacklog_ErrorLeavesGaugeUnchanged(t *testing.T) {
	catmetrics.AuditEntries.WithLabelValues("failed").Set(3)
	refreshBacklog(context.Background(), failingBacklog{})
	if got := testutil.ToFloat64(catmetrics.AuditEntries.WithLabelValues("failed")); got != 3 {
		t.Fatalf("failed gauge = %v, want it untouched at 3", got)
	}
}

func TestRunAuditDelivery_FullBatchDrainsAgainAndMetricsRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &scriptedDrainer{
		results: []service.DrainResult{{Delivered: 1, Retried: 1}, {Rejected: 1}},
		errs:    []error{nil, nil},
		cancel:  cancel,
	}
	before := testutil.ToFloat64(catmetrics.AuditDeliveryTotal.WithLabelValues(catmetrics.AuditOutcomeDelivered))
	runAuditDelivery(ctx, d, time.Millisecond, 2, &recLogger{})

	if d.calls < 3 {
		t.Fatalf("expected the loop to run until the script was exhausted, got %d calls", d.calls)
	}
	if got := testutil.ToFloat64(catmetrics.AuditDeliveryTotal.WithLabelValues(catmetrics.AuditOutcomeDelivered)) - before; got != 1 {
		t.Fatalf("delivered counter rose by %v, want 1", got)
	}
	if d.backlogs == 0 {
		t.Fatal("backlog gauge was never refreshed")
	}
	if got := testutil.ToFloat64(catmetrics.AuditEntries.WithLabelValues("failed")); got != 2 {
		t.Fatalf("failed gauge = %v, want 2", got)
	}
}

func TestRunAuditDelivery_DrainErrorIsLoggedAndRetriedNextTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &scriptedDrainer{
		results: []service.DrainResult{{}},
		errs:    []error{errors.New("db down")},
		cancel:  cancel,
	}
	log := &recLogger{}
	runAuditDelivery(ctx, d, time.Millisecond, 10, log)
	if len(log.warn) != 1 || log.warn[0] != "audit-entry drain failed" {
		t.Fatalf("warnings = %v", log.warn)
	}
}

func TestStartAuditDelivery_DisabledWithoutBaseURL(t *testing.T) {
	t.Setenv("AUDIT_LOG_BASE_URL", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the backlog reporter exits before it touches the (nil) pool
	log := &recLogger{}
	if startAuditDelivery(ctx, nil, log) {
		t.Fatal("delivery must stay off without AUDIT_LOG_BASE_URL")
	}
	if len(log.warn) != 1 {
		t.Fatalf("expected one warning, got %v", log.warn)
	}
	if got := testutil.ToFloat64(catmetrics.AuditDeliveryEnabled); got != 0 {
		t.Fatalf("enabled gauge = %v, want 0", got)
	}
}

func TestStartAuditDelivery_EnabledWithBaseURL(t *testing.T) {
	t.Setenv("AUDIT_LOG_BASE_URL", "http://audit-log:8080")
	t.Setenv("AUDIT_PLATFORM_TENANT_ID", "00000000-0000-0000-0000-0000000000b1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the goroutine exits before it touches the (nil) pool
	log := &recLogger{}
	if !startAuditDelivery(ctx, nil, log) {
		t.Fatal("delivery must start when AUDIT_LOG_BASE_URL is set")
	}
	if len(log.infos) != 1 {
		t.Fatalf("expected the wired log line, got %v", log.infos)
	}
	if got := testutil.ToFloat64(catmetrics.AuditDeliveryEnabled); got != 1 {
		t.Fatalf("enabled gauge = %v, want 1", got)
	}
}

func TestValidateRequiredEnv_AuditBaseURLRequiresPlatformTenant(t *testing.T) {
	t.Setenv("VALKEY_URL", "localhost:6379")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin?sslmode=disable")
	t.Setenv("AUDIT_LOG_BASE_URL", "http://audit-log:8080")
	for _, bad := range []string{"", "not-a-uuid", "00000000-0000-0000-0000-000000000000"} {
		t.Setenv("AUDIT_PLATFORM_TENANT_ID", bad)
		mustPanic(t, func() { validateRequiredEnv("dev") })
	}
	t.Setenv("AUDIT_PLATFORM_TENANT_ID", "00000000-0000-0000-0000-0000000000b1")
	mustNotPanic(t, func() { validateRequiredEnv("dev") })
}

func TestEnvDurationAndInt(t *testing.T) {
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
	t.Setenv("X_INT", "")
	if got := envInt(log, "X_INT", 50); got != 50 {
		t.Fatalf("unset: %v", got)
	}
	t.Setenv("X_INT", "10")
	if got := envInt(log, "X_INT", 50); got != 10 {
		t.Fatalf("valid: %v", got)
	}
	for _, bad := range []string{"many", "0"} {
		t.Setenv("X_INT", bad)
		if got := envInt(log, "X_INT", 50); got != 50 {
			t.Fatalf("%q: %v", bad, got)
		}
	}
	if len(log.warn) != 4 {
		t.Fatalf("each malformed value must warn, got %v", log.warn)
	}
}
