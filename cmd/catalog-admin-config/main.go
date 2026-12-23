// Package main is the composition root for the Catalog / Admin Config
// Service (LLD §3). This service is a leaf: no outbound synchronous call to
// any other IAM service on a request path, no transactional outbox, no SQS
// consumer (LLD §7, CAT-EVT-1/2), and no RLS/tenant-context GUC (LLD §10 —
// departments and plans carry no tenant_id; the roles table carries tenant_id
// for application-level scoping only, not for a GUC-based RLS policy). The
// startup sequence otherwise mirrors iam-org-membership's cmd/server/main.go
// so the two services share on-call ergonomics (same health/readyz/metrics
// shape, same middleware stack, same shutdown order).
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	apispec "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/api"
	_ "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/docs/swagger"
	httpadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/inbound/http"
	eventsadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/events"
	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	valkeyadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/valkey"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/service"
	"github.com/gin-gonic/gin"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/logger"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgmetrics"
)

// buildVersion is injected by -ldflags at build time (see Dockerfile / Makefile).
var buildVersion = "dev"

// defaultShutdownDelay is how long the server keeps serving after SIGTERM
// before draining (SHUTDOWN_DELAY). It plus the 30 s HTTP drain, the 10–15 s
// metrics/audit-Runner stop and the 5 s flush must stay under the pod's
// terminationGracePeriodSeconds (55).
const defaultShutdownDelay = 5 * time.Second

func main() {
	// `catalog-admin-config audit-admin …`: the operator tool for parked
	// audit entries (auditadmin.go); it never starts the service.
	if len(os.Args) > 1 && os.Args[1] == "audit-admin" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runAuditAdmin(ctx, os.Args[2:], os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	// Trimmed and lowercased exactly as platform-gincommon / -pgcommon /
	// -events normalise it, so this service's own environment checks agree
	// with the environment label the libraries emit. The vocabulary is
	// local|dev|test|staging|prod (no aliases: "production" panics in
	// gincommon.ObservabilityMiddlewares).
	appEnv := strings.ToLower(strings.TrimSpace(envOr("APP_ENV", "dev")))
	if appEnv != "dev" {
		gin.SetMode(gin.ReleaseMode)
	}

	validateRequiredEnv(appEnv)

	// ── 1. Logger ─────────────────────────────────────────────────────────
	log, err := logger.NewLogger(appEnv)
	if err != nil {
		panic("init logger: " + err.Error())
	}

	valkeyadapter.SetLogger(log)

	cfg := gincommon.Config{
		Logger:       log,
		ServiceName:  envOr("APP_NAME", "iam-catalog-admin"),
		BuildVersion: envOr("BUILD_VERSION", buildVersion),
		// Enterprise Platform Observability Standard identity: required by
		// gincommon (startup panics without a domain). OBSERVABILITY_DOMAIN
		// is also set in the Helm values / compose / .env-example.
		Domain:      envOr("OBSERVABILITY_DOMAIN", "iam"),
		Environment: appEnv,
		// RequestTimeout appends gincommon's TimeoutMiddleware as the
		// innermost observability handler, so metrics, the access log and
		// the server span record the same 503 the client receives (NewRouter
		// also defaults it). Matches iam-org-membership.
		RequestTimeout: httpadapter.DefaultRequestTimeout,
	}

	// ── 2. Tracing — always install gincommon's TracerProvider so in-process
	// spans get valid trace IDs even when OTEL_EXPORTER_OTLP_ENDPOINT is unset
	// (dev), with the SAME identity as metrics (service, version, domain,
	// environment) — InitTracingFromEnv read domain/environment from the
	// environment on its own, so traces could disagree with metrics.
	// ObservabilityMiddlewares' EnsureInitTelemetry is then a no-op. Matches
	// iam-org-membership's cmd/server/main.go.
	//
	// Gap-13 verified CLOSED: iam-org-membership's catalogadmin HTTP client
	// uses httpx.NewClient which wraps otelhttp.NewTransport — the W3C
	// traceparent header is injected automatically on every outbound call.
	// This service receives it here via gincommon.ObservabilityMiddlewares
	// (which includes the OTel server-side trace extraction middleware),
	// so the full org_membership → catalog-admin trace chain is intact.
	shutdownTracing, err := gincommon.InitTracingWithConfig(gincommon.TracingConfig{
		ServiceName:  cfg.ServiceName,
		BuildVersion: cfg.BuildVersion,
		Domain:       cfg.Domain,
		Environment:  cfg.Environment,
		Logger:       log,
	})
	if err != nil {
		panic("init tracing: " + err.Error())
	}

	// ObservabilityMiddlewares is gincommon's public metrics-init API. Call
	// it here (before any collector registration) so iam_catalog_admin_* /
	// platform_db_* / platform-events metrics land on
	// gincommon.MetricsRegisterer with matching {domain, service,
	// environment} const labels. NewRouter applies the same middleware slice
	// to the Gin engine; gincommon's metrics init is first-call-wins.
	_ = gincommon.ObservabilityMiddlewares(cfg)

	// Built with gincommon's Tier 3 constructors, which carry
	// gincommon.MetricsConstLabels() ({domain, service, environment}) — exactly
	// the identity gincommon's platform_http_* series do — and reject a name
	// or label that breaks the standard at startup.
	catmetrics.Register(gincommon.MetricsRegisterer())
	constLabels := gincommon.MetricsConstLabels()

	// pgcommon and platform-events inject the same identity themselves, so
	// they get the plain MetricsRegisterer (never gincommon.LabeledRegisterer).
	// pgmetrics must be initialised before pgcommon.NewPool below: NewPool
	// registers the platform_db_pool_* gauges only after InitWithIdentity.
	pgWarn, err := pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(constLabels), gincommon.MetricsRegisterer())
	if err != nil {
		panic("init pgcommon metrics: " + err.Error())
	}
	for _, w := range pgWarn {
		log.Warn("pgcommon metric registration warning", map[string]interface{}{"warning": w.Error()})
	}
	evWarn, err := events.InitMetrics(events.MetricsIdentityFromLabels(constLabels), gincommon.MetricsRegisterer())
	if err != nil {
		panic("init platform-events metrics: " + err.Error())
	}
	for _, w := range evWarn {
		log.Warn("platform-events metric registration warning", map[string]interface{}{"warning": w.Error()})
	}

	// ── 3. Database ───────────────────────────────────────────────────────
	// No GUCProvider — this service has no RLS/tenant-context GUC to bridge
	// (LLD §10); pgcommon.NewPool is still used for pooling, slow-query
	// logging, and OTel tracing, which are RLS-independent.
	//
	// pgcommon.ConfigFromEnv() (not a hand-rolled DSN/MaxConns/MinConns/
	// SlowQueryThreshold parse) — closes a real bug the hand-rolled version
	// had: a typo'd PG_MAX_CONNS used to silently become 0 connections
	// (strconv.Atoi's error was discarded); ConfigFromEnv validates and
	// warns instead. Warnings are logged, not silently applied — see
	// validatePostgresConfig, which also escalates specific warnings to a
	// hard failure in prod/staging, since this service's own policy (like
	// the VALKEY_URL check below) is to fail fast on insecure config there,
	// not just warn.
	pgCfg, pgWarnings := pgcommon.ConfigFromEnv()
	for _, w := range pgWarnings {
		log.Warn("postgres config warning", map[string]interface{}{"key": w.Key, "reason": w.Reason})
	}
	// pgCfg carries PG_STATEMENT_TIMEOUT / PG_LOCK_TIMEOUT as
	// StatementTimeout / LockTimeout: pgcommon applies them with SET LOCAL on
	// every transaction (PgBouncer-safe), so nothing is appended to the DSN.
	validatePostgresConfig(appEnv, pgCfg.DSN, pgWarnings)

	// pgcommon.Config.Logger (pgcommon v1.2.0+, pkg/domain.Logger) routes the
	// slow-query tracer's WARN-level logs through this service's own
	// structured logger instead of being silently dropped — Config.Logger
	// was previously typed against pgcommon's unexported port.Logger and so
	// could not be implemented from outside the module at all.
	pgCfg.Logger = pgadapter.NewDomainLogger(log)
	// db.query spans export through the TracerProvider
	// gincommon.InitTracingWithConfig installed above — same OTLP pipeline as
	// HTTP spans from ObservabilityMiddlewares. Matches iam-org-membership.
	pgCfg.Tracer = gincommon.NewSpanTracer(cfg.ServiceName)

	migrationDSN := pgadapter.MigrationDSNFromEnv()

	pool, err := pgcommon.NewPool(context.Background(), pgCfg)
	if err != nil {
		panic(fmt.Sprintf("connect to postgres: %v", err))
	}
	defer pool.Close()

	ctx, cancelBackground := context.WithCancel(context.Background())
	defer cancelBackground()

	// A bounded, not just cancellable, context: pg_advisory_lock is
	// session-scoped, so a prior pod that crashed mid-migration (or a
	// wedged connection) can hold the lock indefinitely with no signal of
	// its own. Without this timeout, RunMigrations would simply hang until
	// Kubernetes' startupProbe budget (120s, deploy/helm/values.yaml)
	// eventually kills the pod — an opaque failure with no "migration
	// timed out" log line to diagnose from. 60s leaves headroom under that
	// budget for the rest of startup (pool connect, cache dial) to still
	// run and log before the probe would act anyway.
	migrationCtx, cancelMigration := context.WithTimeout(ctx, 60*time.Second)
	defer cancelMigration()
	// Domain migrations, then platform-audit's as-built adoption of
	// pending_audit_entries (AdoptAsBuilt + ApplySchema, iam-adopters §5.2).
	if err := pgadapter.MigrateSchema(migrationCtx, migrationDSN, pgadapter.NewDomainLogger(log)); err != nil {
		panic(fmt.Sprintf("migrations: %v", err))
	}

	// ── 4. Cache ──────────────────────────────────────────────────────────
	cache := valkeyadapter.New(envOr("VALKEY_URL", "localhost:6379"))
	defer func() {
		if cerr := cache.Close(); cerr != nil {
			log.Error("valkey close error", map[string]interface{}{"error": cerr.Error()})
		}
	}()

	// ── 5. Repositories, services, handlers ───────────────────────────────
	// platform-audit outbox (CAT-D14): the Enqueuer writes each audit entry
	// in the business transaction; the Runner delivers from the same pool
	// (pending_audit_entries has no row security). Fatal on misconfiguration.
	auditOB, err := newAuditOutbox(ctx, pool, log)
	if err != nil {
		panic(fmt.Sprintf("platform-audit outbox: %v", err))
	}
	deptRepo := pgadapter.NewDepartmentRepository(pool).WithAuditEnqueuer(auditOB.enq)
	planRepo := pgadapter.NewPlanRepository(pool).WithAuditEnqueuer(auditOB.enq)
	roleRepo := pgadapter.NewRoleRepository(pool).WithAuditEnqueuer(auditOB.enq)

	// CATALOG_TTL_SECONDS externalizes the cat:departments/cat:plans cache
	// TTL (LLD §12) — previously a compiled constant in both services. A
	// malformed value falls back to the 60s default (WithCacheTTL ignores
	// d <= 0) rather than crashing — cache TTL is low-stakes enough not to
	// warrant validatePostgresConfig's startup-panic treatment — but the
	// parse error is still logged, not silently discarded.
	catalogTTLRaw := envOr("CATALOG_TTL_SECONDS", "60")
	catalogTTLSeconds, err := strconv.Atoi(catalogTTLRaw)
	if err != nil {
		log.Warn("invalid CATALOG_TTL_SECONDS, falling back to 60s default", map[string]interface{}{"value": catalogTTLRaw, "error": err.Error()})
		catalogTTLSeconds = 60
	}
	catalogTTL := time.Duration(catalogTTLSeconds) * time.Second

	// Gap-12 fix: wire EventNotifier so DepartmentService can publish
	// DepartmentCatalogChanged after every CAT-1 / CAT-2 write.
	// SNSEventNotifier is used when CATALOG_SNS_TOPIC_ARN is set (staging/production
	// after infra provisions iam-catalog-events + catalog-orgm-q).
	// NoopEventNotifier is the safe default for local dev and pre-infra envs —
	// a missed notification self-heals within the cat:departments 60s TTL.
	var notifier port.EventNotifier = eventsadapter.NewNoopEventNotifier()
	if topicARN := os.Getenv("CATALOG_SNS_TOPIC_ARN"); topicARN != "" {
		// Glue-framed like every other IAM producer. A Glue failure is fatal
		// (unlike the SNS client below): publishing under an unresolved or
		// wrong schema version would mislabel every event, while a missing
		// notifier only delays cache propagation to the 60s TTL.
		codec, codecErr := buildEventCodec(context.Background(), os.Getenv("GLUE_REGISTRY_NAME"))
		if codecErr != nil {
			panic(fmt.Sprintf("event codec: %v", codecErr))
		}
		snsNotifier, snsErr := eventsadapter.NewSNSEventNotifier(topicARN, codec, log)
		if snsErr != nil {
			log.Warn("SNS event notifier init failed, falling back to noop", map[string]interface{}{
				"error":     snsErr.Error(),
				"topic_arn": topicARN,
			})
		} else {
			notifier = snsNotifier
			log.Info("SNS event notifier configured", map[string]interface{}{"topic_arn": topicARN})
		}
	}

	deptSvc := service.NewDepartmentService(deptRepo, cache).
		WithCacheTTL(catalogTTL).
		WithEventNotifier(notifier).
		WithLogger(log)
	planSvc := service.NewPlanService(planRepo, cache).
		WithCacheTTL(catalogTTL).
		WithEventNotifier(notifier).
		WithLogger(log)
	roleSvc := service.NewRoleService(roleRepo).
		WithEventNotifier(notifier).
		WithLogger(log)

	// CAT-Q7/CAT-D14: deliver the audit entries the repositories enqueue
	// to Audit Log's AL-5 ingest. Background only; stopped at shutdown.
	auditOB.start(ctx, log)

	deptH := httpadapter.NewDepartmentHandler(deptSvc)
	planH := httpadapter.NewPlanHandler(planSvc)
	internalH := httpadapter.NewInternalHandler(deptSvc, planSvc)
	roleH := httpadapter.NewRoleHandler(roleSvc)

	// ── 6. Router — all routing/middleware wiring lives in the inbound
	// HTTP adapter (internal/adapter/inbound/http/router.go), not here.
	// main.go's job is to construct dependencies and hand them to
	// NewRouter (mirrors iam-org-membership's composition root).
	router := httpadapter.NewRouter(httpadapter.RouterConfig{
		GinConfig: cfg,
		Docs: httpadapter.DocsConfig{
			Environment: appEnv,
			Enabled:     os.Getenv("DOCS_ENABLED") == "true",
			AuthToken:   os.Getenv("DOCS_AUTH_TOKEN"),
		},

		DepartmentHandler: deptH,
		PlanHandler:       planH,
		InternalHandler:   internalH,
		RoleHandler:       roleH,

		Postgres: pingerFunc(func(ctx context.Context) error {
			if hs := pool.Health(ctx); !hs.Healthy {
				return fmt.Errorf("database not healthy")
			}
			return nil
		}),
		Cache:        cache,
		AsyncAPISpec: apispec.AsyncAPISpec,
		AuditRunner:  pingerFunc(func(context.Context) error { return auditOB.runner.Alive() }),
	})

	// ── 7. Graceful shutdown ───────────────────────────────────────────────
	srv := &http.Server{
		Addr:         ":" + envOr("APP_PORT", "8081"),
		Handler:      router.Handler(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 35 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Metrics on a dedicated port/listener, separate from the API server
	// above — so a NetworkPolicy can grant the monitoring namespace scrape
	// access without also granting it access to the tenant-facing/gateway
	// API surface. Mirrors iam-org-membership's/iam-tender-acl's/
	// iam-user-profile's identical split.
	// gincommon.MetricsHandler() serves every collector on MetricsRegisterer —
	// gincommon's own HTTP metrics plus catmetrics, pgmetrics, and events metrics —
	// with ContinueOnError so a broken collector never blanks the scrape page.
	metricsMux := http.NewServeMux()
	// gincommon.MetricsHandler serves exactly MetricsRegisterer's registry
	// (HTTP + iam_catalog_admin_* + platform_db_* + platform-events), and a
	// collector failing mid-scrape does not blank the page.
	metricsMux.Handle("/metrics", gincommon.MetricsHandler())
	metricsServer := &http.Server{
		Addr:              ":" + envOr("METRICS_PORT", "9090"),
		Handler:           metricsMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	log.Info("service starting", map[string]interface{}{
		"service": cfg.ServiceName,
		"version": cfg.BuildVersion,
		"env":     appEnv,
		"addr":    srv.Addr,
	})
	// recoverAndExit is defense-in-depth: ListenAndServe itself essentially
	// never panics, but without this a panic in either goroutine (now or
	// from future code added here) would otherwise be silently swallowed
	// by the Go runtime's default top-level goroutine handling — which
	// actually crashes the whole process anyway, just without a
	// structured log line first. Logging then exiting explicitly gives
	// the same "let Kubernetes restart the pod" outcome, deliberately,
	// with a diagnosable log line instead of a bare stack trace on stderr.
	recoverAndExit := func(name string) {
		if r := recover(); r != nil {
			log.Error("panic in server goroutine", map[string]interface{}{"goroutine": name, "panic": fmt.Sprintf("%v", r)})
			os.Exit(1)
		}
	}
	go func() {
		defer recoverAndExit("api")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server error", map[string]interface{}{"error": err.Error()})
		}
	}()
	go func() {
		defer recoverAndExit("metrics")
		log.Info("metrics server starting", map[string]interface{}{"addr": metricsServer.Addr})
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("metrics server error", map[string]interface{}{"error": err.Error()})
		}
	}()

	<-quit
	// Keep serving for SHUTDOWN_DELAY (default 5s) before closing the
	// listener: Kubernetes removes a terminating pod from its Endpoints at
	// the same time as it sends SIGTERM, and kube-proxy / the gateway take a
	// moment to stop routing to it. Closing at once would reset requests
	// still arriving in that window. Done here rather than as a preStop
	// sleep because the distroless image has no sleep binary.
	delay := envDuration(log, "SHUTDOWN_DELAY", defaultShutdownDelay)
	log.Info("shutdown signal received — waiting for endpoint removal, then draining", map[string]interface{}{"delay": delay.String()})
	time.Sleep(delay)

	// Order: (1) HTTP Shutdown — stop accepting new requests, drain
	// in-flight; (2) metrics server Shutdown, in parallel with the
	// platform-audit Runner's Stop (auditStopTimeoutFor, 10–15s: its in-flight AL-5
	// batch — HTTP has stopped, so no new rows arrive); (3) cancelBackground;
	// (4) shutdownTracing; (5) logger flush. No event outbox/SQS-consumer
	// drain step — this service has neither (LLD §7, CAT-EVT-1/2). A delivery
	// the Runner's Stop cuts off is retried later under the same key.
	//
	// Each step gets its own independent budget (API 30s, metrics and audit
	// runner 10–15s) rather than sharing one context sequentially — a slow API
	// drain (in-flight requests finishing) would otherwise eat into, or
	// exhaust, the time left for the rest. SHUTDOWN_DELAY + 30s + 15s + 5s
	// flush must stay within terminationGracePeriodSeconds (55).
	apiShutdownCtx, cancelAPI := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelAPI()
	if err := srv.Shutdown(apiShutdownCtx); err != nil {
		log.Error("HTTP server shutdown error", map[string]interface{}{"error": err.Error()})
	}
	// Metrics server only serves /metrics — scrapes complete in milliseconds
	// and ReadHeaderTimeout is 5s, so 10s is more than sufficient. The API
	// server gets the full 30s because it may have operator writes in flight.
	auditStopped := make(chan struct{})
	go func() {
		defer close(auditStopped)
		stopTimeout := auditStopTimeoutFor(0)
		if auditCfg, cfgErr := loadAuditConfig(); cfgErr == nil { // validated at startup
			stopTimeout = auditStopTimeoutFor(auditCfg.Timeout)
		}
		auditOB.stop(stopTimeout, log)
	}()
	metricsShutdownCtx, cancelMetrics := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelMetrics()
	if err := metricsServer.Shutdown(metricsShutdownCtx); err != nil {
		log.Error("metrics server shutdown error", map[string]interface{}{"error": err.Error()})
	}
	<-auditStopped
	cancelBackground()
	shutdownTracing()
	if err := gincommon.Shutdown(log); err != nil {
		log.Error("logger/tracer flush error", map[string]interface{}{"error": err.Error()})
	}
}

// ── helpers ────────────────────────────────────────────────────────────

// pingerFunc adapts a plain func to httpadapter.Pinger so /readyz's
// Postgres check (pool.Health returns a struct, not an error) fits the
// same interface as valkeyadapter.Cache's Health method.
type pingerFunc func(ctx context.Context) error

func (f pingerFunc) Health(ctx context.Context) error { return f(ctx) }

// envDuration parses a Go duration env var, falling back to def (with a
// warning, not silently) on a malformed or non-positive value.
func envDuration(log interface {
	Warn(msg string, fields map[string]interface{})
}, key string, def time.Duration) time.Duration {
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

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// buildEventCodec returns the publish codec: a ValidatingCodec over a
// GlueCodec resolved once by definition against registryName, or over
// NoopCodec (plain JSON) when registryName is empty (dev only, per
// validateRequiredEnv). All AWS wiring — region, endpoint, credentials —
// is resolved inside the events adapter via platform-events' own config
// chain so main.go carries no raw AWS SDK imports for event infrastructure.
func buildEventCodec(ctx context.Context, registryName string) (events.Codec, error) {
	var inner events.Codec = events.NoopCodec{}
	if registryName != "" {
		gc, err := eventsadapter.NewGlueCodecFromEnv(ctx, registryName)
		if err != nil {
			return nil, err
		}
		inner = gc
	}
	return eventsadapter.NewValidatingCodec(inner)
}

// validateRequiredEnv panics with a descriptive message if any environment
// variable required for correct operation is absent or misconfigured.
// VALKEY_URL is required in ALL environments — the service has no in-process
// fallback and a missing cache URL would cause every request to fail health
// checks. The TLS check (rediss://) is enforced in production/staging only.
// Postgres-specific validation lives in validatePostgresConfig instead,
// called later once pgcommon.ConfigFromEnv has resolved a DSN and its own
// warnings — this function only covers what ConfigFromEnv has no concept of
// (Valkey, migration DSN routing).
func validateRequiredEnv(appEnv string) {
	var missing []string
	if os.Getenv("VALKEY_URL") == "" {
		missing = append(missing, "VALKEY_URL: Valkey address is required for caching")
	}
	if os.Getenv("MIGRATION_DATABASE_URL") == "" && os.Getenv("PG_BOUNCER_MODE") == "true" &&
		os.Getenv("DATABASE_URL") == "" {
		missing = append(missing, "MIGRATION_DATABASE_URL: required when PG_BOUNCER_MODE=true — migrations must bypass PgBouncer")
	}
	isProd := appEnv == "prod" || appEnv == "staging"
	if isProd {
		if v := os.Getenv("VALKEY_URL"); v != "" && !strings.HasPrefix(v, "rediss://") {
			missing = append(missing, "VALKEY_URL: must use rediss:// in production/staging")
		}
	}
	// Every IAM producer Glue-frames its events outside dev; without a
	// registry the notifier would silently publish plain JSON. Keyed on "not
	// dev" rather than isProd, so every non-dev environment is covered.
	if !isDevEnv(appEnv) && os.Getenv("CATALOG_SNS_TOPIC_ARN") != "" && os.Getenv("GLUE_REGISTRY_NAME") == "" {
		missing = append(missing, "GLUE_REGISTRY_NAME: required with CATALOG_SNS_TOPIC_ARN outside dev (Glue registry iam-catalog-events)")
	}
	// Without AUDIT_LOG_BASE_URL the Runner starts with delivery disabled:
	// every CAT-1/CAT-2/CAT-5/CAT-5a entry queues and nothing reaches Audit
	// Log. Allowed in dev/local/test only (where delivery-disabled behaviour
	// is exercised), as in the other IAM adopters.
	if !isDevEnv(appEnv) && strings.TrimSpace(os.Getenv("AUDIT_LOG_BASE_URL")) == "" {
		missing = append(missing, "AUDIT_LOG_BASE_URL: required outside dev (iam-audit-log AL-5 base URL, e.g. http://iam-audit-log.iam.svc.cluster.local:8080)")
	}
	// AUDIT_* values are validated by platform-audit's config.FromLookup
	// (loadAuditConfig), which reports every malformed one; this check only
	// runs it early, before any connection is made, so a bad value fails
	// startup with the other env errors.
	if _, err := loadAuditConfig(); err != nil {
		missing = append(missing, err.Error())
	}
	if len(missing) > 0 {
		msg := "startup aborted — required env vars missing or misconfigured:\n"
		for _, m := range missing {
			msg += "  • " + m + "\n"
		}
		panic(msg)
	}
}

// isDevEnv reports whether appEnv is a local/dev/test environment, where
// plain-JSON events (no Glue registry) are allowed.
func isDevEnv(appEnv string) bool {
	switch appEnv {
	case "dev", "local", "test":
		return true
	}
	return false
}

// validatePostgresConfig panics if pgcommon.ConfigFromEnv couldn't build a
// usable DSN at all (dsn == ""), or — in production/staging only — if any
// of its warnings flag an insecure SSL mode (PG_SSLMODE/DATABASE_URL
// negotiating plaintext: disable/allow/prefer). ConfigFromEnv itself only
// warns and falls back to a safe default for these; this service's own
// policy, like the VALKEY_URL check in validateRequiredEnv, is to fail
// fast on insecure config in production rather than silently proceed.
func validatePostgresConfig(appEnv, dsn string, warnings []pgcommon.ConfigWarning) {
	var missing []string
	if dsn == "" {
		missing = append(missing, "DATABASE_URL (or PG_USER + PG_DBNAME): PostgreSQL connection required — no DSN could be built")
	}
	isProd := appEnv == "prod" || appEnv == "staging"
	if isProd {
		for _, w := range warnings {
			if w.Key == "PG_SSLMODE" || w.Key == "DATABASE_URL" {
				missing = append(missing, fmt.Sprintf("%s: %s (insecure in production/staging)", w.Key, w.Reason))
			}
		}
	}
	if len(missing) > 0 {
		msg := "startup aborted — required env vars missing or misconfigured:\n"
		for _, m := range missing {
			msg += "  • " + m + "\n"
		}
		panic(msg)
	}
}
