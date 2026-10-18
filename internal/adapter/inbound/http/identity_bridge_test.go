package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildIdentityRouter wires the real gincommon.ProtectedMiddlewares chain
// (the same one main.go uses) followed by IdentityBridgeMiddleware, so
// this test exercises the actual gateway-header parsing path rather than
// a hand-built stand-in.
func buildIdentityRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	cfg := gincommon.Config{ServiceName: "catalog-admin-config-test", Domain: "iam", Environment: "test"}
	r.Use(gincommon.ProtectedMiddlewares(cfg)...)
	r.Use(IdentityBridgeMiddleware())
	r.GET("/", func(c *gin.Context) {
		rc, ok := requestctx.FromContext(c.Request.Context())
		if !ok {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "no requestctx"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"user_id": rc.UserID.String(), "roles": rc.Roles})
	})
	return r
}

func TestIdentityBridgeMiddleware_ValidHeaders(t *testing.T) {
	r := buildIdentityRouter()
	userID := uuid.New()
	tenantID := uuid.New()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", userID.String())
	req.Header.Set("x-tenant-id", tenantID.String())
	req.Header.Set("x-tenant-roles", "platform_operator")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), userID.String())
	assert.Contains(t, w.Body.String(), "platform_operator")
}

func TestIdentityBridgeMiddleware_InvalidUserIDHeader(t *testing.T) {
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", "not-a-uuid")
	req.Header.Set("x-tenant-id", uuid.New().String())

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "MISSING_IDENTITY_HEADERS")
}

func TestIdentityBridgeMiddleware_InvalidTenantIDHeader(t *testing.T) {
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", uuid.New().String())
	req.Header.Set("x-tenant-id", "not-a-uuid")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "MISSING_IDENTITY_HEADERS")
}

func TestIdentityBridgeMiddleware_SystemPrincipal(t *testing.T) {
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", "iam-system")
	req.Header.Set("x-tenant-id", uuid.New().String())
	req.Header.Set("x-tenant-roles", "iam-system")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "00000000-0000-0000-0000-000000000000")
}

func TestIdentityBridgeMiddleware_NoUpstreamRequestContext_PassesThrough(t *testing.T) {
	// Calling the middleware directly (bypassing gincommon.ProtectedMiddlewares)
	// exercises the !ok branch: no platform RequestContext was ever stored,
	// so it must c.Next() through rather than reject.
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	IdentityBridgeMiddleware()(c)

	assert.False(t, c.IsAborted())
	_, ok := requestctx.FromContext(c.Request.Context())
	assert.False(t, ok, "no requestctx.RequestContext should have been installed")
}

func TestIdentityBridgeMiddleware_MissingHeaders_HandledUpstream(t *testing.T) {
	// ProtectedMiddlewares' own RequireAuth() rejects a request with no
	// identity headers at all before IdentityBridgeMiddleware ever runs.
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// TestIdentityBridgeMiddleware_CommercialSystem_MappedToUUID pins CD-19:
// the literal "commercial-system" x-user-id must be mapped to its fixed UUID
// (00000000-0000-0000-0000-0000000000c1) — NOT uuid.Nil — so request logs
// and audit entries show a distinct, identifiable principal.
func TestIdentityBridgeMiddleware_CommercialSystem_MappedToUUID(t *testing.T) {
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", "commercial-system")
	req.Header.Set("x-tenant-id", "22222222-2222-2222-2222-222222222222")
	req.Header.Set("x-tenant-roles", "commercial-system")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	// user_id in the response must be the commercial-system UUID, not uuid.Nil.
	var body map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&body))
	assert.Equal(t, "00000000-0000-0000-0000-0000000000c1", body["user_id"],
		"commercial-system literal must map to CommercialSystemActorID UUID, not uuid.Nil")
}

// TestIdentityBridgeMiddleware_NilTenantID_Accepted pins Gap-11:
// iam-org-membership, iam-group-mapping, and iam-audit-log all send
// uuid.Nil ("00000000-0000-0000-0000-000000000000") as x-tenant-id on
// CAT-I1/CAT-I2 calls because there is no real tenant to scope these
// global reads to. IdentityBridgeMiddleware must continue to accept it —
// uuid.Nil is a syntactically valid UUID and this service never reads the
// parsed value for tenant-scoping (neither table has a tenant_id column).
//
// If this test ever starts failing it means a gincommon upgrade added
// stricter uuid.Nil validation, which would break ALL three consumers
// simultaneously in production. Fix by landing the platform-level escape
// hatch in platform-gincommon before upgrading.
func TestIdentityBridgeMiddleware_NilTenantID_Accepted(t *testing.T) {
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", "iam-system")
	req.Header.Set("x-tenant-id", uuid.Nil.String()) // 00000000-0000-0000-0000-000000000000
	req.Header.Set("x-tenant-roles", "iam-system")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// uuid.Nil must be accepted — a 401 here means a gincommon upgrade
	// broke Gap-11 and all three internal consumers (iam-org-membership,
	// iam-group-mapping, iam-audit-log) will fail their CAT-I1/CAT-I2 calls.
	assert.Equal(t, http.StatusOK, w.Code, "uuid.Nil x-tenant-id must be accepted (Gap-11 pin)")
}

// ── RequireInternalRole allow-list tests ─────────────────────────────────

// buildInternalRouter creates a minimal test router with RequireInternalRole
// on the /api/v1/internal group plus two routes: the real CAT-I2 path and a
// simulated "future" route to assert the group-level allow-list catches it.
func buildInternalRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	cfg := gincommon.Config{ServiceName: "catalog-admin-config-test", Domain: "iam", Environment: "test"}
	r.Use(gincommon.ProtectedMiddlewares(cfg)...)
	r.Use(IdentityBridgeMiddleware())

	internal := r.Group("/api/v1/internal", RequireInternalRole())
	internal.GET("/plans", func(c *gin.Context) { c.Status(http.StatusOK) })
	// Simulates any future internal route that must NOT be accessible by
	// commercial-system until the allow-list is explicitly widened.
	internal.GET("/tenants/:id/entitlements", func(c *gin.Context) { c.Status(http.StatusOK) })
	return r
}

func doInternalRequest(r *gin.Engine, method, path, userID, role string) int {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("x-user-id", userID)
	req.Header.Set("x-tenant-id", "22222222-2222-2222-2222-222222222222")
	req.Header.Set("x-tenant-roles", role)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

// TestRequireInternalRole_CommercialSystem_PlansAllowed: group-level gate
// passes commercial-system through to GET /api/v1/internal/plans (CAT-I2).
func TestRequireInternalRole_CommercialSystem_PlansAllowed(t *testing.T) {
	r := buildInternalRouter()
	assert.Equal(t, http.StatusOK,
		doInternalRequest(r, http.MethodGet, "/api/v1/internal/plans", "commercial-system", "commercial-system"),
		"commercial-system must be admitted on GET /api/v1/internal/plans")
}

// TestRequireInternalRole_CommercialSystem_FutureRouteBlocked: the group-level
// allow-list must return 403 for commercial-system on any registered route
// that is NOT GET /api/v1/internal/plans. This is the key property that
// prevents accidental over-admission as the /internal/* surface grows — a new
// route is automatically off-limits to commercial-system until the allow-list
// is deliberately widened.
//
// Only registered routes are tested here: Gin resolves the route template
// (and therefore populates c.FullPath()) before running group middleware, so
// the allow-list check requires a matched route. Unregistered paths return
// 404 from Gin's own handler before our middleware runs — that is correct
// Gin behaviour, not a gap in our allow-list.
func TestRequireInternalRole_CommercialSystem_FutureRouteBlocked(t *testing.T) {
	r := buildInternalRouter()
	// GET /api/v1/internal/tenants/:id/entitlements is registered in the test
	// router and simulates any future internal route. commercial-system must be
	// blocked by the group-level allow-list (c.FullPath() != commercialSystemPlanRoute).
	code := doInternalRequest(r, http.MethodGet,
		"/api/v1/internal/tenants/00000000-0000-0000-0000-000000000001/entitlements",
		"commercial-system", "commercial-system")
	assert.Equal(t, http.StatusForbidden, code,
		"commercial-system must be blocked at group level for GET /internal/tenants/:id/entitlements")
}

// TestRequireInternalRole_IamSystem_AllRoutesAllowed: iam-system must pass
// the group-level gate on every registered internal route (no regression).
func TestRequireInternalRole_IamSystem_AllRoutesAllowed(t *testing.T) {
	r := buildInternalRouter()
	for _, path := range []string{
		"/api/v1/internal/plans",
		"/api/v1/internal/tenants/00000000-0000-0000-0000-000000000001/entitlements",
	} {
		code := doInternalRequest(r, http.MethodGet, path, "iam-system", "iam-system")
		assert.Equal(t, http.StatusOK, code,
			"iam-system must be admitted on all internal routes: %s", path)
	}
}

// TestRequireInternalRole_UnknownPrincipal_Blocked: a principal that is
// neither iam-system nor commercial-system must be blocked at the group level.
func TestRequireInternalRole_UnknownPrincipal_Blocked(t *testing.T) {
	r := buildInternalRouter()
	code := doInternalRequest(r, http.MethodGet, "/api/v1/internal/plans",
		"11111111-1111-1111-1111-111111111111", "tenant_admin")
	assert.Equal(t, http.StatusForbidden, code,
		"tenant_admin must be blocked by RequireInternalRole")
}
