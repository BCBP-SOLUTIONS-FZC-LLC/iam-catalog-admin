// Package http implements the inbound HTTP surface: Gin handlers, DTOs,
// and the middleware chain that binds gateway-injected identity into the
// request context. Unlike iam-org-membership, there is no RLS GUC to
// bridge here (LLD §10 — neither departments nor plans carries a
// tenant_id), so IdentityBridgeMiddleware only does the identity-parsing
// half of O&M's GUCBridgeMiddleware.
package http

import (
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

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
		switch platformRc.UserID {
		case "iam-system":
			// iam-system maps to uuid.Nil; audit entries record the SystemActorID
			// sentinel via the uuid.Nil branch in domain.newAuditEntry.
			userID = uuid.Nil
		case "commercial-system":
			// commercial-system maps to its own fixed UUID — NOT uuid.Nil — so
			// request logs and any future audit entries show a distinct principal
			// rather than the iam-system sentinel (CD-19, LLD §10).
			userID = commercialSystemUserID
		default:
			id, err := uuid.Parse(platformRc.UserID)
			if err != nil {
				gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("x-user-id header is not a valid UUID").WithCode("MISSING_IDENTITY_HEADERS"))
				return
			}
			userID = id
		}
		tenantID, err := uuid.Parse(platformRc.TenantID)
		if err != nil {
			gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("x-tenant-id header is not a valid UUID").WithCode("MISSING_IDENTITY_HEADERS"))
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
			gincommon.AbortWithProblem(c, problem.NewError(problem.TypeUnsupportedMediaType, "Content-Type must be application/json"))
			return
		}
		c.Next()
	}
}

// RequireSystemRole gates a route group to the reserved iam-system principal
// only. Kept for backward compatibility; prefer RequireInternalRole for the
// /api/v1/internal/* group, which must also admit commercial-system (CD-19).
func RequireSystemRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok || !rc.IsSystem() {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("internal route requires iam-system role").WithCode("INSUFFICIENT_ROLE"))
			return
		}
		c.Next()
	}
}

// commercialSystemPlanRoutes is the explicit allow-list of internal routes
// admitted to commercial-system (Entitlements, CD-19). RequireInternalRole
// uses c.FullPath() (matched route template, not raw path) so cardinality is
// bounded regardless of how many distinct codes are requested.
var commercialSystemPlanRoutes = map[string]bool{
	"/api/v1/internal/plans":       true, // CAT-I2  (bulk)
	"/api/v1/internal/plans/:code": true, // CAT-I2a (single — CD-19)
}

// RequireInternalRole is the group-level gate for /api/v1/internal/*.
//
//   - iam-system: admitted on every route in the group (Core, Group Mapping,
//     Audit Log — all existing callers). Handlers still re-check with
//     requireSystem / requireInternalCaller as a second layer.
//
//   - commercial-system: admitted ONLY on GET /api/v1/internal/plans (CAT-I2)
//     and GET /api/v1/internal/plans/:code (CAT-I2a, CD-19). Every other
//     route — including any route added in the future — returns 403 HERE at
//     the group level, before the handler is reached. This explicit allow-list
//     (method + matched route template) means a new internal route is
//     automatically off-limits to commercial-system until someone deliberately
//     widens the list.
//
//   - Any other principal: 403.
func RequireInternalRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("internal route requires iam-system or commercial-system role").WithCode("INSUFFICIENT_ROLE"))
			return
		}
		if rc.IsSystem() {
			c.Next()
			return
		}
		if rc.IsCommercialSystem() {
			if c.Request.Method == http.MethodGet && commercialSystemPlanRoutes[c.FullPath()] {
				c.Next()
				return
			}
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("commercial-system is only admitted on GET /api/v1/internal/plans and GET /api/v1/internal/plans/:code").WithCode("INSUFFICIENT_ROLE"))
			return
		}
		gincommon.AbortWithProblem(c, problem.NewForbiddenError("internal route requires iam-system or commercial-system role").WithCode("INSUFFICIENT_ROLE"))
	}
}

// RequireOperatorRole gates /api/v1/operator/* (LLD §10). Every operator
// route re-checks this in-handler too (requireOperator), mirroring O&M's
// AUTH-6 defense-in-depth pattern.
func RequireOperatorRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok || !rc.IsOperator() {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("operator route requires platform_operator role").WithCode("INSUFFICIENT_ROLE"))
			return
		}
		if isServiceIdentity(rc) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError(serviceIdentityOnOperatorRoute).WithCode("INSUFFICIENT_ROLE"))
			return
		}
		c.Next()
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
	if isServiceIdentity(rc) {
		return domain.NewError(domain.ErrInsufficientRole, serviceIdentityOnOperatorRoute)
	}
	return nil
}

// serviceIdentityOnOperatorRoute rejects the mesh service identities on
// operator routes: iam-system (x-user-id: iam-system, mapped to uuid.Nil by
// IdentityBridgeMiddleware) and commercial-system (mapped to
// domain.CommercialSystemActorID). They exist for the mesh-internal
// CAT-I1/CAT-I2 reads only; on a write they would also leave an audit entry
// with no attributable human actor.
const serviceIdentityOnOperatorRoute = "operator routes require a user identity; service identities are for internal reads only"

// commercialSystemUserID is the fixed UUID IdentityBridgeMiddleware maps
// x-user-id: commercial-system to (CD-19).
var commercialSystemUserID = uuid.MustParse(domain.CommercialSystemActorID)

// isServiceIdentity reports whether the caller's user ID is one of the
// mesh service identities rather than a human operator, whatever roles the
// gateway forwarded with it.
func isServiceIdentity(rc *requestctx.RequestContext) bool {
	return rc.UserID == uuid.Nil || rc.UserID == commercialSystemUserID
}

// requireSystem is the defense-in-depth gate re-checked inside CAT-I1.
// Accepts iam-system only — commercial-system is not admitted on CAT-I1.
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

// requireInternalCaller is the defense-in-depth gate re-checked inside
// CAT-I2. Admits both iam-system and commercial-system (CD-19) — the only
// two trusted mesh principals allowed on GET /api/v1/internal/plans.
func requireInternalCaller(c *gin.Context) error {
	rc, ok := requestctx.FromContext(c.Request.Context())
	if !ok {
		return domain.NewError(domain.ErrMissingIdentity, "missing identity")
	}
	if !rc.IsSystem() && !rc.IsCommercialSystem() {
		return domain.NewError(domain.ErrInsufficientRole, "iam-system or commercial-system required")
	}
	return nil
}

// RequireTenantAdminOrOwnerRole gates /api/v1/tenants/* to callers with the
// tenant_admin or tenant_owner role. Service identities (iam-system,
// commercial-system) are explicitly rejected — mirroring RequireOperatorRole's
// pattern — so a misconfigured gateway cannot produce an unattributable write.
// Each handler also re-checks with requireTenantAdminOrOwner (defense-in-depth).
func RequireTenantAdminOrOwnerRole() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok || (!rc.HasRole("tenant_admin") && !rc.HasRole("tenant_owner")) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("tenant routes require tenant_admin or tenant_owner role").WithCode("INSUFFICIENT_ROLE"))
			return
		}
		if isServiceIdentity(rc) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError(serviceIdentityOnOperatorRoute).WithCode("INSUFFICIENT_ROLE"))
			return
		}
		c.Next()
	}
}

// requireTenantAdminOrOwner is the defense-in-depth gate re-checked inside
// CAT-R1/R2/R3 handlers. It validates the role, rejects service identities,
// and verifies the caller's JWT tenant matches the path :id.
func requireTenantAdminOrOwner(c *gin.Context, tenantID uuid.UUID) error {
	rc, ok := requestctx.FromContext(c.Request.Context())
	if !ok {
		return domain.NewError(domain.ErrMissingIdentity, "missing identity")
	}
	if !rc.HasRole("tenant_admin") && !rc.HasRole("tenant_owner") {
		return domain.NewError(domain.ErrInsufficientRole, "tenant_admin or tenant_owner required")
	}
	if isServiceIdentity(rc) {
		return domain.NewError(domain.ErrInsufficientRole, serviceIdentityOnOperatorRoute)
	}
	if rc.TenantID != tenantID {
		return domain.NewError(domain.ErrInsufficientRole, "tenant_id in JWT does not match the path parameter")
	}
	return nil
}
