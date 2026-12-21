// Package http's router.go is the single source of truth for this
// service's HTTP surface: every path, method, middleware, and route group.
// It mirrors iam-org-membership's own router.go — main.go's job is to
// construct dependencies and call NewRouter, not to encode routing
// decisions itself. Before this file existed, main.go's inline route
// table had already drifted from test/e2e/harness_test.go's hand-copied
// duplicate (missing /metrics and the docs surface) — a single NewRouter
// used by both main.go and the e2e harness makes that drift impossible.
//
// Unlike iam-org-membership, this service is a pure leaf (LLD §3): no
// RLS/tenant-context GUC (LLD §10), no outbox/SQS consumer (LLD §7), so
// there is no GUCBridge middleware, no tenant/membership gates, and no
// Outbox pinger — IdentityBridgeMiddleware only does identity parsing.
// The /asyncapi.yaml infra route serves the embedded event contract.
package http

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
)

// Pinger is satisfied by any dependency /readyz must check. pgcommon.Pool
// and valkey.Cache are each wrapped/used to implement it by the
// composition root (cmd/catalog-admin-config/main.go) — this package
// never imports those concrete outbound types directly.
type Pinger interface {
	Health(ctx context.Context) error
}

// DocsConfig controls whether — and how — the interactive Swagger UI is
// exposed. Outside prod (APP_ENV=prod) it's always on; in prod it's opt-in
// via Enabled and, if AuthToken is set, gated behind a bearer token so the
// API surface isn't exposed to the open internet by default. Mirrors
// iam-org-membership's DocsConfig exactly (minus the AsyncAPI surface,
// which this service has no events for).
type DocsConfig struct {
	Environment string
	Enabled     bool
	AuthToken   string
}

func (d DocsConfig) active() bool {
	return d.Environment != "prod" || d.Enabled
}

// RouterConfig bundles every dependency NewRouter needs: the already-built
// handlers (composition root's job to construct), the two readiness
// pingers, the shared gincommon/docs configuration, and the embedded
// AsyncAPI spec bytes (passed in by the composition root so this package
// does not need to import the api/ embed package directly).
type RouterConfig struct {
	GinConfig gincommon.Config
	Docs      DocsConfig

	DepartmentHandler *DepartmentHandler
	PlanHandler       *PlanHandler
	InternalHandler   *InternalHandler
	RoleHandler       *RoleHandler

	Postgres     Pinger
	Cache        Pinger
	AsyncAPISpec []byte
	// AuditRunner is platform-audit's Runner.Alive (optional): /healthz
	// fails when the delivery loop itself has stalled, never when Audit Log
	// is down. It is deliberately not part of /readyz (iam-adopters §4.5).
	AuditRunner Pinger
}

// DefaultRequestTimeout is the per-request deadline when RouterConfig's
// GinConfig leaves RequestTimeout unset.
const DefaultRequestTimeout = 30 * time.Second

// Router owns the Gin engine for this service.
type Router struct {
	engine *gin.Engine
}

// Handler returns the http.Handler to serve.
func (r *Router) Handler() http.Handler { return r.engine }

// NewRouter builds and wires every route this service exposes: public
// /api/v1/*, operator /api/v1/operator/*, internal /api/v1/internal/*,
// the unauthenticated infra probes, and (when enabled) the docs surface.
func NewRouter(cfg RouterConfig) *Router {
	r := gin.New()
	// Return 405 Method Not Allowed (with Allow header) when a path exists
	// but the HTTP method is not registered, instead of the default 404.
	r.HandleMethodNotAllowed = true
	// Disable Gin's default 301-redirect-on-trailing-slash (e.g.
	// GET /operator/plans/ -> /operator/plans): an httptest.Server request
	// with a redirect-following client would silently land on the parent
	// route's handler (CA4B-V-03 expects a plain 404 for an empty :code/:id
	// path segment, not the list handler's 200).
	r.RedirectTrailingSlash = false
	// Gin's built-in 405 handler returns an empty body. Override it so every
	// 405 carries the same RFC 9457 problem envelope as all other error
	// responses (LLD §17). The Allow header is preserved — Gin sets it before
	// this handler fires.
	r.NoMethod(func(c *gin.Context) {
		gincommon.AbortWithProblem(c, problem.NewError(problem.TypeMethodNotAllowed, c.Request.Method+" is not allowed on this endpoint"))
	})

	registerDocsRoutes(r, cfg)

	// 1 MB body cap. Content-Length pre-check returns 413 immediately for
	// clients that send the header (covers curl, most HTTP clients, and all
	// SDK callers). MaxBytesReader is kept as a second line of defence for
	// chunked requests that omit Content-Length — domainToProblem detects the
	// resulting *http.MaxBytesError and also returns 413 (LLD §17,
	// request_entity_too_large row).
	r.Use(func(c *gin.Context) {
		if c.Request.ContentLength > 1<<20 {
			gincommon.AbortWithProblem(c, problem.NewError(problem.TypePayloadTooLarge, "Request body must not exceed 1 MB."))
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		c.Next()
	})
	// Panic recovery, request-ID, tracing, correlation, metrics, logging —
	// and, innermost, the request deadline (GinConfig.RequestTimeout,
	// defaulted to DefaultRequestTimeout). Inside observability, a timeout is
	// recorded as the 503 the client gets; registered outside it (the old
	// r.Use(TimeoutMiddleware) first), metrics and logs recorded 200.
	// ObservabilityMiddlewares' global error handler renders *problem.Error
	// values (written via gincommon.AbortWithProblem or c.Error) as
	// application/problem+json — no NormalizeAuthErrors adapter needed.
	// Matches iam-org-membership's router.
	ginCfg := cfg.GinConfig
	if ginCfg.RequestTimeout <= 0 {
		ginCfg.RequestTimeout = DefaultRequestTimeout
	}
	r.Use(gincommon.ObservabilityMiddlewares(ginCfg)...)

	registerInfraRoutes(r, cfg)
	registerAPIRoutes(r, cfg)

	return &Router{engine: r}
}

// ── Infra routes (unauthenticated) ──────────────────────────────────────

type healthHandlers struct {
	postgres    Pinger
	cache       Pinger
	auditRunner Pinger
}

func registerInfraRoutes(r *gin.Engine, cfg RouterConfig) {
	h := &healthHandlers{postgres: cfg.Postgres, cache: cfg.Cache, auditRunner: cfg.AuditRunner}
	r.GET("/healthz", h.healthz)
	r.GET("/readyz", h.readyz)
	// /asyncapi.yaml and /asyncapi serve the embedded event contract.
	// Both are unauthenticated — the spec contains no sensitive data.
	// Spec bytes are injected via RouterConfig.AsyncAPISpec so this
	// package does not need to import the api/ embed package directly.
	if len(cfg.AsyncAPISpec) > 0 {
		spec := cfg.AsyncAPISpec
		r.GET("/asyncapi.yaml", func(c *gin.Context) {
			c.Data(http.StatusOK, "application/yaml; charset=utf-8", spec)
		})
		catalog := newAsyncAPICatalogHandler(spec, cfg.Docs.Environment)
		r.GET("/asyncapi", catalog.handle)
	}
	// /metrics is served on its own dedicated port (METRICS_PORT, see
	// cmd/catalog-admin-config/main.go's metricsServer) — not on this
	// router — so scraping never shares a listener with tenant-facing/
	// gateway traffic. Mirrors iam-org-membership's/iam-tender-acl's/
	// iam-user-profile's identical split.
}

// healthz is the liveness check. It never inspects a dependency: with no
// AuditRunner it is gincommon.HealthHandler() itself; the one in-process
// check is platform-audit's Runner heartbeat, which fails only when the
// delivery loop has stalled, not when Audit Log is unreachable (an outage
// must never restart the pod).
func (h *healthHandlers) healthz(c *gin.Context) {
	if h.auditRunner != nil {
		if err := h.auditRunner.Health(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy", "audit_runner": "stalled"})
			return
		}
	}
	gincommon.HealthHandler()(c)
}

// readyz checks Postgres and Valkey, and reports 503 if either is not
// ready. Cache is advisory (CAT-FAIL-1) everywhere else, but /readyz
// still fails while Valkey is down so the pod is removed from rotation —
// otherwise every cache miss silently amplifies DB load.
func (h *healthHandlers) readyz(c *gin.Context) {
	ctx := c.Request.Context()
	if err := h.postgres.Health(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not ready", "database": "down"})
		return
	}
	if err := h.cache.Health(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not ready", "cache": "down"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready"})
}

// ── Docs surface ─────────────────────────────────────────────────────────

// registerDocsRoutes is registered BEFORE any middleware so the timeout
// and observability wrappers don't interfere with Swagger UI's streaming
// response writers.
func registerDocsRoutes(r *gin.Engine, cfg RouterConfig) {
	if !cfg.Docs.active() {
		return
	}

	// Defense-in-depth security headers for the docs surface. Swagger UI
	// requires 'unsafe-inline' and 'unsafe-eval' for its bundled JS.
	secHeaders := func(c *gin.Context) {
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; "+
				"style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'")
		c.Next()
	}

	var authMiddleware gin.HandlerFunc = func(c *gin.Context) { c.Next() }
	if cfg.Docs.Environment == "prod" {
		if cfg.Docs.AuthToken != "" {
			wantAuth := []byte("Bearer " + cfg.Docs.AuthToken)
			authMiddleware = func(c *gin.Context) {
				got := []byte(c.GetHeader("Authorization"))
				// subtle.ConstantTimeCompare already returns 0 safely on a
				// length mismatch (it never panics) — the length check
				// here is purely a cheap early filter, same pattern as the
				// stdlib's own hmac.Equal. Either way, only the token's
				// length leaks via timing, never its content, which is the
				// standard trade-off this comparison guards against (a
				// plain != leaks content byte-by-byte via early-exit).
				match := len(got) == len(wantAuth) && subtle.ConstantTimeCompare(got, wantAuth) == 1
				if !match {
					gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("Docs require Authorization: Bearer <DOCS_AUTH_TOKEN>"))
					return
				}
				c.Next()
			}
		} else if cfg.GinConfig.Logger != nil {
			cfg.GinConfig.Logger.Warn("DOCS_ENABLED in production without DOCS_AUTH_TOKEN — API surface is unauthenticated", nil)
		}
	}

	stdSwagger := ginSwagger.WrapHandler(swaggerFiles.Handler)
	r.GET("/swagger/*any", secHeaders, authMiddleware, func(c *gin.Context) {
		switch {
		case strings.HasSuffix(c.Request.URL.Path, "/index.css"):
			SwaggerThemeHandler(c)
		case strings.HasSuffix(c.Request.URL.Path, "/swagger-initializer.js"):
			SwaggerInitializerHandler(c)
		default:
			stdSwagger(c)
		}
	})
}

// requestMetricsMiddleware records LLD §11.2's
// iam_catalog_admin_requests_total{route,status} and
// iam_catalog_admin_request_duration_seconds{route} (a Histogram, CAT-D13) for every request
// through the /api/v1 group — this service's own business-level rollup,
// distinct from (and in addition to) gincommon's generic Tier 1
// platform_http_requests_total/platform_http_request_duration_seconds
// (method/status_class/error_class labels,
// le buckets, shared across the fleet). c.FullPath() is the matched route
// template (e.g. "/api/v1/departments/:id"), not the raw request path, so
// cardinality stays bounded regardless of how many distinct UUIDs are requested.
func requestMetricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = c.Request.URL.Path
		}
		status := strconv.Itoa(c.Writer.Status())
		catmetrics.ObserveRequest(route, status, time.Since(start).Seconds())
	}
}

// ── Business API routes ──────────────────────────────────────────────────

func registerAPIRoutes(r *gin.Engine, cfg RouterConfig) {
	deptH := cfg.DepartmentHandler
	planH := cfg.PlanHandler
	internalH := cfg.InternalHandler

	// Protected API group. requestMetricsMiddleware runs first so it
	// records every terminal outcome (LLD §11.2's
	// iam_catalog_admin_requests_total/_request_duration_seconds), including
	// requests rejected by auth below it in the chain — not just ones that
	// reach a handler. No GUCBridge here (see package doc) — just identity
	// parsing (IdentityBridgeMiddleware) for role checks.
	protected := append(
		[]gin.HandlerFunc{requestMetricsMiddleware()},
		gincommon.ProtectedMiddlewares(cfg.GinConfig)...,
	)
	protected = append(protected, IdentityBridgeMiddleware(), RequireJSONContentType())
	v1 := r.Group("/api/v1", protected...)

	// CAT-6/CAT-7 — public, any authenticated caller (LLD §5.3).
	v1.GET("/departments", deptH.List)
	v1.GET("/departments/:id", deptH.Get)

	// Operator routes — CAT-1/CAT-2/CAT-3/CAT-4/CAT-5 (LLD §5.3, §10).
	op := v1.Group("/operator", RequireOperatorRole())
	op.GET("/departments", deptH.OperatorList)                                // CAT-6a
	op.POST("/departments", deptH.Create)                                     // CAT-1
	op.PATCH("/departments/:id", deptH.Patch)                                 // CAT-2
	op.DELETE("/departments/:id", deptH.DeleteBlocked)                        // CAT-3
	op.GET("/plans", planH.List)                                              // CAT-4
	op.GET("/plans/:code", planH.Get)                                         // CAT-4
	op.PATCH("/plans/:code", planH.Patch)                                     // CAT-5
	op.PATCH("/plans/:code/trial-profiles/:profile", planH.PatchTrialProfile) // CAT-5a (CD-51)

	// Internal routes — CAT-I1/CAT-I2/CAT-I2a, mesh-only (LLD §5.3, §10, CD-19).
	// RequireInternalRole admits iam-system (all internal callers) and
	// commercial-system (Entitlements → CAT-I2/CAT-I2a only). Each handler
	// defense-in-depth re-checks: CAT-I1 uses requireSystem (iam-system
	// only); CAT-I2/CAT-I2a uses requireInternalCaller (both).
	internal := v1.Group("/internal", RequireInternalRole())
	internal.GET("/departments", internalH.Departments) // CAT-I1
	internal.GET("/plans", internalH.Plans)             // CAT-I2  (bulk)
	internal.GET("/plans/:code", internalH.PlanByCode)  // CAT-I2a (single — CD-19)

	// Tenant admin routes — CAT-R1/R2/R3/R4 (ADR-0009 Option C, hand-off §3).
	// RequireTenantAdminOrOwnerRole gates the group; each handler also re-checks
	// and validates the path tenant_id matches the JWT tenant (defense-in-depth).
	if cfg.RoleHandler != nil {
		roleH := cfg.RoleHandler
		tenants := v1.Group("/tenants", RequireTenantAdminOrOwnerRole())
		tenantRoles := tenants.Group("/:id/roles")
		tenantRoles.POST("", roleH.Create)                   // CAT-R1
		tenantRoles.GET("", roleH.List)                      // CAT-R2
		tenantRoles.PATCH("/:role_id", roleH.Patch)          // CAT-R3
		tenantRoles.DELETE("/:role_id", roleH.DeleteBlocked) // CAT-R4

		// CAT-I3 internal roles (iam-system only, re-checked in handler).
		internal.GET("/roles", roleH.InternalList)         // CAT-I3 list
		internal.GET("/roles/:role_id", roleH.InternalGet) // CAT-I3 single
	}
}
