// Package http implements the inbound HTTP surface: Gin handlers, DTOs,
// and the middleware chain that binds gateway-injected identity into the
// request context. Unlike iam-org-membership, there is no RLS GUC to
// bridge here (LLD §10 — neither departments nor plans carries a
// tenant_id), so IdentityBridgeMiddleware only does the identity-parsing
// half of O&M's GUCBridgeMiddleware.
package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Logger is the minimal structured-logging capability this package needs —
// satisfied structurally by platform-gincommon/pkg/logger's port.Logger
// (an internal type, so this package declares its own duck-typed interface
// rather than importing it directly).
type Logger interface {
	Error(msg string, fields map[string]interface{})
}

// pkgLogger is nil until SetLogger is called (e.g. from main.go); nil means
// the unhandled-500 log line is silently dropped — all output must go
// through platform-gincommon, never stdlib log.
var pkgLogger Logger

// SetLogger installs the structured logger used by this package's own
// error logging (currently just HandleError's unhandled-500 fallback
// branch). Call once at startup, mirroring metrics.Register()'s idiom.
func SetLogger(l Logger) { pkgLogger = l }

// IdentityBridgeMiddleware runs after gincommon.ProtectedMiddlewares. It
// parses the gateway-injected identity into typed uuid.UUID values and
// stores a requestctx.RequestContext for handlers (role checks only — no
// RLS GUC to bridge in this service).
func IdentityBridgeMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		platformRc, ok := gincommon.RequestContext(c)
		if !ok {
			c.Next()
			return
		}
		var userID uuid.UUID
		if platformRc.UserID == "iam-system" {
			userID = uuid.Nil
		} else if id, err := uuid.Parse(platformRc.UserID); err == nil {
			userID = id
		} else {
			er := newErrorResponse(c, "missing_identity_headers", "x-user-id header is not a valid UUID")
			er.Status = http.StatusUnauthorized
			c.AbortWithStatusJSON(http.StatusUnauthorized, er)
			return
		}
		tenantID, err := uuid.Parse(platformRc.TenantID)
		if err != nil {
			er := newErrorResponse(c, "missing_identity_headers", "x-tenant-id header is not a valid UUID")
			er.Status = http.StatusUnauthorized
			c.AbortWithStatusJSON(http.StatusUnauthorized, er)
			return
		}
		rc := &requestctx.RequestContext{
			UserID: userID, TenantID: tenantID,
			Roles: platformRc.Roles, ClientIP: platformRc.ClientIP,
			UserAgent: c.Request.Header.Get("User-Agent"),
		}
		ctx := requestctx.WithContext(c.Request.Context(), rc)
		// The caller information a CAT-1/CAT-2/CAT-5 write's audit entry
		// records (LLD §7.6.1). Carried as a domain value through port's
		// context helper because the postgres adapter that enqueues the
		// entry may not import requestctx.
		ctx = port.WithAuditRequest(ctx, domain.AuditRequest{
			ActorID: userID, IPAddress: rc.ClientIP, UserAgent: rc.UserAgent,
			TraceID: gincommon.TraceIDFromContext(c),
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// RequireJSONContentType rejects POST/PUT/PATCH requests without
// application/json.
func RequireJSONContentType() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
		default:
			c.Next()
			return
		}
		if c.Request.ContentLength == 0 {
			c.Next()
			return
		}
		if c.ContentType() != "application/json" {
			er := newErrorResponse(c, "unsupported_media_type", "Content-Type must be application/json")
			er.Status = http.StatusUnsupportedMediaType
			c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, er)
			return
		}
		c.Next()
	}
}

// RequireSystemRole gates /api/v1/internal/* to the reserved iam-system
// principal (LLD §10 — CAT-I1/CAT-I2 are mesh-only). NetworkPolicy is the
// primary defence; this middleware is defense-in-depth.
func RequireSystemRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok || !rc.HasRole("iam-system") {
			er := newErrorResponse(c, "insufficient_role", "internal route requires iam-system role")
			er.Status = http.StatusForbidden
			c.AbortWithStatusJSON(http.StatusForbidden, er)
			return
		}
		c.Next()
	}
}

// RequireOperatorRole gates /api/v1/operator/* (LLD §10). Every operator
// route re-checks this in-handler too (requireOperator), mirroring O&M's
// AUTH-6 defense-in-depth pattern.
func RequireOperatorRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok || !rc.IsOperator() {
			er := newErrorResponse(c, "insufficient_role", "operator route requires platform_operator role")
			er.Status = http.StatusForbidden
			c.AbortWithStatusJSON(http.StatusForbidden, er)
			return
		}
		if rc.UserID == uuid.Nil {
			er := newErrorResponse(c, "insufficient_role", serviceIdentityOnOperatorRoute)
			er.Status = http.StatusForbidden
			c.AbortWithStatusJSON(http.StatusForbidden, er)
			return
		}
		c.Next()
	}
}

// NormalizeAuthErrors intercepts 401 responses from platform-gincommon's
// auth middleware and rewrites them to match this service's standard
// error envelope. Ported unchanged from iam-org-membership's middleware.go.
func NormalizeAuthErrors() gin.HandlerFunc {
	return func(c *gin.Context) {
		buf := &bufferedWriter{ResponseWriter: c.Writer, buf: &bytes.Buffer{}}
		c.Writer = buf
		// Hand the real writer back to the outer middlewares (observability,
		// gincommon's TimeoutMiddleware, panic recovery) however the chain
		// exits — a panicking handler unwinds past the code after c.Next().
		// Previously c.Writer stayed on the buffer and an empty Write always
		// flushed a 200, so the timeout middleware's 503 was never sent.
		defer func() { c.Writer = buf.ResponseWriter }()
		c.Next()
		if buf.status == 0 {
			return // passed through (or nothing written)
		}
		c.Writer = buf.ResponseWriter
		body := buf.buf.Bytes()
		var raw map[string]any
		if err := json.Unmarshal(body, &raw); err == nil {
			if _, hasCode := raw["code"]; !hasCode {
				raw["code"] = "missing_identity_headers"
				raw["error"] = "missing_identity_headers"
				body, _ = json.Marshal(raw)
				buf.ResponseWriter.Header().Set("Content-Type", "application/json; charset=utf-8")
			}
		}
		buf.ResponseWriter.WriteHeader(buf.status)
		if len(body) > 0 {
			_, _ = buf.ResponseWriter.Write(body)
		}
	}
}

// bufferedWriter holds back a 401 so NormalizeAuthErrors can rewrite it;
// every other status is written through to the embedded writer as it comes.
// Same semantics as iam-org-membership's bufferedWriter.
type bufferedWriter struct {
	gin.ResponseWriter
	buf         *bytes.Buffer
	status      int  // buffered status (401 only)
	passthrough bool // another status was set: write straight through
}

func (w *bufferedWriter) WriteHeader(code int) {
	if w.passthrough {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if code == http.StatusUnauthorized {
		w.status = code
		return
	}
	w.passthrough = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *bufferedWriter) Write(b []byte) (int, error) {
	if w.passthrough {
		return w.ResponseWriter.Write(b)
	}
	if w.status == 0 {
		// Write without a status: an implicit 200, never a 401.
		w.passthrough = true
		return w.ResponseWriter.Write(b)
	}
	return w.buf.Write(b)
}

func (w *bufferedWriter) Status() int {
	if w.passthrough || w.status == 0 {
		return w.ResponseWriter.Status()
	}
	return w.status
}

func (w *bufferedWriter) Written() bool {
	if w.passthrough {
		return w.ResponseWriter.Written()
	}
	return w.buf.Len() > 0 || w.status != 0
}

func (w *bufferedWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// HandleError writes a JSON error response derived from err. Recognises
// *domain.DomainError and maps its Code to an HTTP status. Ported
// unchanged from iam-org-membership's middleware.go, trimmed to this
// service's smaller error catalogue.
func HandleError(c *gin.Context, err error) {
	if leaveToRequestContext(c, err) {
		return
	}
	// Detect oversized body from chunked requests that bypass the
	// Content-Length pre-check in the router middleware (LLD §17,
	// request_entity_too_large row).
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		er := newErrorResponse(c, "request_entity_too_large", "request body must not exceed 1 MB")
		er.Status = http.StatusRequestEntityTooLarge
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, er)
		return
	}
	var de *domain.DomainError
	if errors.As(err, &de) {
		status := domainErrorStatus(de)
		body := newErrorResponse(c, de.Code, de.Message)
		body.Status = status
		mergedBody := errorResponseWithDetails(body, de.Details)
		c.AbortWithStatusJSON(status, mergedBody)
		return
	}
	// Raw PgError that was not caught and translated by the service
	// layer. wrapConnErr maps classes 08/53/57/58 to ErrDBUnavailable, so
	// the DomainError branch above is the production path. This fallback
	// still classifies a leaked PgError (tests, future missed wrap) into
	// 503 db_unavailable per LLD §17 without importing pgconn: classes
	// 08/53 via pgcommon helpers, 57/58 via the SQLSTATE text pgconn
	// puts in Error().
	if pgcommon.IsConnectionException(err) || pgcommon.IsInsufficientResources(err) || isOperatorOrSystemErrorSQLState(err) ||
		pgcommon.IsLockNotAvailable(err) {
		er := newErrorResponse(c, domain.ErrDBUnavailable.Error(), "database unavailable")
		er.Status = http.StatusServiceUnavailable
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, er)
		return
	}
	if pkgLogger != nil {
		fields := map[string]interface{}{"error_type": fmt.Sprintf("%T", err), "error": err.Error()}
		if rid := gincommon.RequestIDFromContext(c); rid != "" {
			fields["request_id"] = rid
		}
		if tid := gincommon.TraceIDFromContext(c); tid != "" {
			fields["trace_id"] = tid
		}
		pkgLogger.Error("unhandled 500 error", fields)
	}
	er := newErrorResponse(c, "internal_error", "an unexpected error occurred")
	er.Status = http.StatusInternalServerError
	c.AbortWithStatusJSON(http.StatusInternalServerError, er)
}

// clientClosedRequest is the de-facto status (nginx's 499) recorded when the
// client went away before a response; nothing reads the body.
const clientClosedRequest = 499

// leaveToRequestContext handles errors caused by the request's own context
// ending, which this handler must not report as its own failure:
//
//   - The request deadline expired (gincommon's Config.RequestTimeout): abort
//     without writing, so gincommon's timeout middleware writes its 503 and
//     counts it on platform_http_request_timeouts_total. Writing a response
//     here (previously a 500 internal_error) would mark it started and the
//     library would skip both.
//   - The client disconnected: record 499 instead of a misleading 5xx.
//
// It only applies when the request context itself is done. Ported from
// iam-org-membership's middleware.go.
func leaveToRequestContext(c *gin.Context, err error) bool {
	if c.Request == nil {
		return false
	}
	switch ctxErr := c.Request.Context().Err(); {
	case ctxErr == nil:
		return false
	case errors.Is(ctxErr, context.DeadlineExceeded) && errors.Is(err, context.DeadlineExceeded):
		c.Abort()
		return true
	case errors.Is(ctxErr, context.Canceled) && errors.Is(err, context.Canceled):
		c.AbortWithStatus(clientClosedRequest)
		return true
	}
	return false
}

// isOperatorOrSystemErrorSQLState reports whether err is a Postgres error
// in SQLSTATE class 57 (operator_intervention, including 57014
// query_canceled) or 58 (system_error), via pgcommon's structured helpers —
// inbound HTTP never imports pgconn.
func isOperatorOrSystemErrorSQLState(err error) bool {
	return pgcommon.IsOperatorIntervention(err) || pgcommon.IsQueryCanceled(err) || pgcommon.IsSystemError(err)
}

func errorResponseWithDetails(er ErrorResponse, details map[string]any) map[string]any {
	out := map[string]any{
		"error":   er.Error,
		"code":    er.Code,
		"status":  er.Status,
		"message": er.Message,
	}
	if er.TraceID != "" {
		out["trace_id"] = er.TraceID
	}
	if er.RequestID != "" {
		out["request_id"] = er.RequestID
	}
	for k, v := range details {
		out[k] = v
	}
	// A handler-level sub-code (e.g. duplicate_code, invalid_uuid) attached
	// via WithDetails({"code": ...}) overrides the generic sentinel in
	// "code" above — keep "error" in lockstep so the two fields never
	// disagree, matching every other error this service returns (LLD §17).
	if code, ok := out["code"]; ok {
		out["error"] = code
	}
	return out
}

// domainErrorStatus maps a DomainError to its HTTP status.
func domainErrorStatus(de *domain.DomainError) int {
	switch {
	case errors.Is(de.Cause, domain.ErrValidation),
		errors.Is(de.Cause, domain.ErrNoMutableField),
		errors.Is(de.Cause, domain.ErrInvalidFeatureValue):
		return http.StatusBadRequest
	case errors.Is(de.Cause, domain.ErrMissingIdentity):
		return http.StatusUnauthorized
	case errors.Is(de.Cause, domain.ErrInsufficientRole):
		return http.StatusForbidden
	case errors.Is(de.Cause, domain.ErrDepartmentNotFound),
		errors.Is(de.Cause, domain.ErrPlanNotFound):
		return http.StatusNotFound
	case errors.Is(de.Cause, domain.ErrOptimisticLockConflict),
		errors.Is(de.Cause, domain.ErrConflict):
		return http.StatusConflict
	case errors.Is(de.Cause, domain.ErrDBUnavailable),
		errors.Is(de.Cause, domain.ErrCacheUnavailable),
		errors.Is(de.Cause, domain.ErrDependencyUnavailable):
		return http.StatusServiceUnavailable
	case errors.Is(de.Cause, domain.ErrMethodNotAllowed):
		return http.StatusMethodNotAllowed
	default:
		// Remaining domain codes (field_immutable, system_name_immutable,
		// system_department_cannot_be_retired) are 422 domain-rule violations.
		return http.StatusUnprocessableEntity
	}
}

// parseUUIDParam parses a required path param as a UUID, returning a
// validation DomainError on failure.
func parseUUIDParam(c *gin.Context, name string) (uuid.UUID, error) {
	raw := c.Param(name)
	if raw == "" {
		return uuid.Nil, domain.NewError(domain.ErrValidation, name+" is required").
			WithDetails(map[string]any{"code": "invalid_uuid"})
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, domain.NewError(domain.ErrValidation, name+" is not a valid UUID").
			WithDetails(map[string]any{"code": "invalid_uuid"})
	}
	return id, nil
}

// requireOperator is the AUTH-6-equivalent gate for /operator/* routes.
// Re-checked here in addition to the RequireOperatorRole middleware
// (defense-in-depth), mirroring O&M's requireOperator.
func requireOperator(c *gin.Context) error {
	rc, ok := requestctx.FromContext(c.Request.Context())
	if !ok {
		return domain.NewError(domain.ErrMissingIdentity, "missing identity")
	}
	if !rc.IsOperator() {
		return domain.NewError(domain.ErrInsufficientRole, "platform_operator required")
	}
	if rc.UserID == uuid.Nil {
		return domain.NewError(domain.ErrInsufficientRole, serviceIdentityOnOperatorRoute)
	}
	return nil
}

// serviceIdentityOnOperatorRoute rejects the iam-system service identity
// (x-user-id: iam-system, mapped to uuid.Nil by IdentityBridgeMiddleware) on
// operator routes. It exists for the mesh-internal CAT-I1/CAT-I2 reads only;
// on a write it would also leave an audit entry with no attributable actor.
const serviceIdentityOnOperatorRoute = "operator routes require a user identity; the iam-system service identity is for internal reads only"

// requireSystem is the defense-in-depth gate re-checked inside every
// /internal/* handler, mirroring requireOperator's pattern.
func requireSystem(c *gin.Context) error {
	rc, ok := requestctx.FromContext(c.Request.Context())
	if !ok {
		return domain.NewError(domain.ErrMissingIdentity, "missing identity")
	}
	if !rc.IsSystem() {
		return domain.NewError(domain.ErrInsufficientRole, "iam-system required")
	}
	return nil
}
