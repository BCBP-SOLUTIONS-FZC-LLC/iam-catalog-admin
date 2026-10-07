package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/pkg/gincommon"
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
	assert.Contains(t, w.Body.String(), "missing_identity_headers")
}

func TestIdentityBridgeMiddleware_InvalidTenantIDHeader(t *testing.T) {
	r := buildIdentityRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("x-user-id", uuid.New().String())
	req.Header.Set("x-tenant-id", "not-a-uuid")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "missing_identity_headers")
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
