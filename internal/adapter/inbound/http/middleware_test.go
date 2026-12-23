package http

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runMiddleware(mw gin.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	mw(c)
	return w
}

func TestRequireOperatorRole(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	reqWithRole := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{UserID: uuid.New(), Roles: []string{"platform_operator"}}))
	w := runMiddleware(RequireOperatorRole(), reqWithRole)
	assert.NotEqual(t, http.StatusForbidden, w.Code)

	reqNoRole := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{UserID: uuid.New(), Roles: []string{"tenant_admin"}}))
	w = runMiddleware(RequireOperatorRole(), reqNoRole)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// TestRequireOperator_RejectsServiceIdentity: the mesh service identities
// (x-user-id: iam-system → uuid.Nil; commercial-system → its fixed UUID) are
// refused on operator routes even with the platform_operator role, at both
// the route gate and the in-handler re-check, so no write can be made — or
// audited — without a real actor.
func TestRequireOperator_RejectsServiceIdentity(t *testing.T) {
	for name, id := range map[string]uuid.UUID{
		"iam-system":        uuid.Nil,
		"commercial-system": uuid.MustParse(domain.CommercialSystemActorID),
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			sys := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{
				UserID: id, Roles: []string{"platform_operator", name},
			}))
			w := runMiddleware(RequireOperatorRole(), sys)
			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.Contains(t, w.Body.String(), "service identities are for internal reads only")
			assert.Contains(t, w.Body.String(), "INSUFFICIENT_ROLE")

			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = sys
			err := requireOperator(c)
			require.Error(t, err)
			assert.ErrorIs(t, err, domain.ErrInsufficientRole)
		})
	}
}

func TestRequireSystemRole(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	reqWithRole := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{Roles: []string{"iam-system"}}))
	w := runMiddleware(RequireSystemRole(), reqWithRole)
	assert.NotEqual(t, http.StatusForbidden, w.Code)

	reqNoRole := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{Roles: []string{}}))
	w = runMiddleware(RequireSystemRole(), reqNoRole)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRequireJSONContentType(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "text/plain")
	w := runMiddleware(RequireJSONContentType(), req)
	assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)

	req2 := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(`{}`)))
	req2.Header.Set("Content-Type", "application/json")
	w2 := runMiddleware(RequireJSONContentType(), req2)
	assert.NotEqual(t, http.StatusUnsupportedMediaType, w2.Code)

	// GET requests are never gated.
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	w3 := runMiddleware(RequireJSONContentType(), req3)
	assert.NotEqual(t, http.StatusUnsupportedMediaType, w3.Code)

	// A POST/PUT/PATCH with no body at all (ContentLength == 0) is never
	// gated either — nothing to type-check.
	req4 := httptest.NewRequest(http.MethodPost, "/", nil)
	w4 := runMiddleware(RequireJSONContentType(), req4)
	assert.NotEqual(t, http.StatusUnsupportedMediaType, w4.Code)
}

func TestParseUUIDParam(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "not-a-uuid"}}
	_, err := parseUUIDParam(c, "id")
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrValidation.Error(), de.Code)

	c.Params = gin.Params{{Key: "id", Value: ""}}
	_, err = parseUUIDParam(c, "id")
	require.Error(t, err)
}

func TestRequireInternalRole_NoContext_Returns403(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/departments", nil)
	w := runMiddleware(RequireInternalRole(), req)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "INSUFFICIENT_ROLE")
}

func TestRequireInternalRole_CommercialSystemOnNonPlanRoute_Returns403(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/departments", nil)
	req = req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{
		UserID:   uuid.MustParse(domain.CommercialSystemActorID),
		TenantID: uuid.New(),
		Roles:    []string{"commercial-system"},
	}))
	req.RequestURI = "/api/v1/internal/departments"
	w := runMiddleware(RequireInternalRole(), req)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "INSUFFICIENT_ROLE")
}

func TestRequireInternalCaller_NoContext_ReturnsMissingIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	err := requireInternalCaller(c)
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrMissingIdentity.Error(), de.Code)
}

func TestWrapBindErr_NilReturnsNil(t *testing.T) {
	assert.Nil(t, wrapBindErr(nil))
}

func TestRequireTenantAdminOrOwner_NoContext_ReturnsMissingIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	err := requireTenantAdminOrOwner(c, uuid.New())
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrMissingIdentity.Error(), de.Code)
}

func TestRequireOperator_NoIdentityContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	err := requireOperator(c)
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrMissingIdentity.Error(), de.Code)
}

func TestRequireSystem_NoIdentityContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	err := requireSystem(c)
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrMissingIdentity.Error(), de.Code)
}

// TestRequireTenantAdminOrOwner_RejectsServiceIdentity mirrors the operator
// route test: service identities (iam-system → uuid.Nil, commercial-system →
// its fixed UUID) must be refused even when they carry tenant_admin/tenant_owner
// roles, so no role write can be made without an attributable human actor.
func TestRequireTenantAdminOrOwner_RejectsServiceIdentity(t *testing.T) {
	tenantID := uuid.New()
	for name, id := range map[string]uuid.UUID{
		"iam-system":        uuid.Nil,
		"commercial-system": uuid.MustParse(domain.CommercialSystemActorID),
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			sys := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{
				UserID:   id,
				TenantID: tenantID,
				Roles:    []string{"tenant_admin", name},
			}))

			// Group-level gate.
			w := runMiddleware(RequireTenantAdminOrOwnerRole(), sys)
			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.Contains(t, w.Body.String(), "service identities are for internal reads only")
			assert.Contains(t, w.Body.String(), "INSUFFICIENT_ROLE")

			// In-handler defense-in-depth re-check.
			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = sys
			err := requireTenantAdminOrOwner(c, tenantID)
			require.Error(t, err)
			assert.ErrorIs(t, err, domain.ErrInsufficientRole)
		})
	}
}
