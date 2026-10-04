package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/requestctx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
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

// TestRequireOperator_RejectsServiceIdentity: the iam-system service identity
// (x-user-id: iam-system → uuid.Nil) is refused on operator routes even with
// the platform_operator role, at both the route gate and the in-handler
// re-check, so no write can be made — or audited — without a real actor.
func TestRequireOperator_RejectsServiceIdentity(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	sys := req.WithContext(requestctx.WithContext(req.Context(), &requestctx.RequestContext{
		UserID: uuid.Nil, Roles: []string{"platform_operator", "iam-system"},
	}))
	w := runMiddleware(RequireOperatorRole(), sys)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "iam-system service identity")

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = sys
	err := requireOperator(c)
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrInsufficientRole)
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

// TestHandleError_MaxBytesError verifies the chunked-request body-size path
// (CA-SEC-01): a *http.MaxBytesError from MaxBytesReader must produce 413,
// not fall through to the generic 500.
func TestHandleError_MaxBytesError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	HandleError(c, &http.MaxBytesError{Limit: 1 << 20})
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
}

func TestHandleError_GenericFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	HandleError(c, errors.New("boom"))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// fakeLogger captures Error() calls so tests can assert on structured
// logging without depending on platform-gincommon's concrete Zap logger.
type fakeLogger struct {
	msg    string
	fields map[string]interface{}
}

func (f *fakeLogger) Error(msg string, fields map[string]interface{}) {
	f.msg = msg
	f.fields = fields
}

// TestHandleError_GenericFallback_UsesStructuredLoggerWhenSet verifies the
// unhandled-500 branch routes through SetLogger's structured logger
// (carrying request_id/trace_id) rather than the stdlib log.Printf
// fallback, once a logger has been installed — production-readiness fix:
// this path previously always used log.Printf, unstructured and without
// trace correlation.
func TestHandleError_GenericFallback_UsesStructuredLoggerWhenSet(t *testing.T) {
	fl := &fakeLogger{}
	SetLogger(fl)
	t.Cleanup(func() { SetLogger(nil) })

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	HandleError(c, errors.New("boom"))

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "unhandled 500 error", fl.msg)
	assert.Equal(t, "boom", fl.fields["error"])
	assert.Contains(t, fl.fields["error_type"], "errors.errorString")
}

func TestHandleError_DomainErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	HandleError(c, domain.NewError(domain.ErrDepartmentNotFound, "not found"))
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// TestHandleError_SubCodeOverride_SyncsErrorField verifies LLD §17's
// documented invariant ("error and code must agree, like every other
// error this service returns") holds even when a handler attaches a more
// specific sub-code via WithDetails on top of a generic sentinel — e.g.
// duplicate_code on domain.ErrConflict, invalid_uuid on
// domain.ErrValidation. Regression test for the CAT-Q6 mismatch, where
// "error" previously stayed on the generic sentinel after "code" was
// overridden.
func TestHandleError_SubCodeOverride_SyncsErrorField(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name string
		err  error
		code string
	}{
		{
			name: "duplicate_code sub-code over conflict sentinel",
			err: domain.NewError(domain.ErrConflict, "department code already exists").
				WithDetails(map[string]any{"code": "duplicate_code"}),
			code: "duplicate_code",
		},
		{
			name: "invalid_uuid sub-code over validation_error sentinel",
			err: domain.NewError(domain.ErrValidation, "id is not a valid UUID").
				WithDetails(map[string]any{"code": "invalid_uuid"}),
			code: "invalid_uuid",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

			HandleError(c, tc.err)

			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.code, body["code"])
			assert.Equal(t, tc.code, body["error"])
		})
	}
}

func TestHandleError_DependencyUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	HandleError(c, domain.NewError(domain.ErrDependencyUnavailable, "database unavailable"))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestHandleError_MissingIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	HandleError(c, domain.NewError(domain.ErrMissingIdentity, "missing identity"))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestHandleError_PgErrorUnavailableSQLState(t *testing.T) {
	// wrapConnErr maps 08/53/57/58 to ErrDBUnavailable in production;
	// HandleError still classifies a leaked PgError the same way via
	// pgcommon.IsConnectionException / IsInsufficientResources /
	// isOperatorOrSystemErrorSQLState — without importing pgconn in
	// production middleware.go (tests construct *pgconn.PgError).
	for _, code := range []string{"08006", "53300", "57014", "57P01", "58030", "55P03"} {
		t.Run(code, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

			HandleError(c, &pgconn.PgError{Code: code, Message: "unavailable"})
			assert.Equal(t, http.StatusServiceUnavailable, w.Code)
			assert.Contains(t, w.Body.String(), "db_unavailable")
		})
	}
}

func TestHandleError_PgErrorNonUnavailableSQLState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	HandleError(c, &pgconn.PgError{Code: "23505", Message: "duplicate key"})
	assert.Equal(t, http.StatusInternalServerError, w.Code)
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

// TestHandleError_WithLoggerAndRequestID verifies the request_id field is
// included in the structured log when gincommon's "request_id" key is set in
// the gin context (lines 228-230 in HandleError's unhandled-500 branch).
func TestHandleError_WithLoggerAndRequestID(t *testing.T) {
	fl := &fakeLogger{}
	SetLogger(fl)
	t.Cleanup(func() { SetLogger(nil) })

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set("request_id", "req-abc-123")

	HandleError(c, errors.New("boom"))

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "req-abc-123", fl.fields["request_id"])
}

// TestHandleError_WithLoggerAndTraceID verifies the trace_id field is
// included in the structured log when gincommon's "trace_id" key is set
// (lines 231-233 in HandleError's unhandled-500 branch).
func TestHandleError_WithLoggerAndTraceID(t *testing.T) {
	fl := &fakeLogger{}
	SetLogger(fl)
	t.Cleanup(func() { SetLogger(nil) })

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set("trace_id", "trace-xyz-456")

	HandleError(c, errors.New("boom"))

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "trace-xyz-456", fl.fields["trace_id"])
}

// TestErrorResponseWithDetails_TraceIDAndRequestIDIncluded verifies the
// optional trace_id/request_id fields are written into the merged map when
// set (lines 263-268 in errorResponseWithDetails).
func TestErrorResponseWithDetails_TraceIDAndRequestIDIncluded(t *testing.T) {
	er := ErrorResponse{
		Error:     "some_error",
		Code:      "some_error",
		Status:    400,
		Message:   "msg",
		TraceID:   "trace-from-span",
		RequestID: "req-from-middleware",
	}
	out := errorResponseWithDetails(er, nil)
	assert.Equal(t, "trace-from-span", out["trace_id"])
	assert.Equal(t, "req-from-middleware", out["request_id"])
}

func TestBufferedWriter_DirectMethods(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Write without a status is an implicit 200, never a 401: it passes
	// straight through to the real writer instead of being buffered.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	buf := &bufferedWriter{ResponseWriter: c.Writer, buf: &bytes.Buffer{}}
	assert.False(t, buf.Written())
	assert.Equal(t, c.Writer.Status(), buf.Status(), "unset status delegates to the real writer")
	n, err := buf.Write([]byte("hi"))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	n2, err := buf.WriteString("more")
	require.NoError(t, err)
	assert.Equal(t, 4, n2)
	assert.True(t, buf.passthrough)
	assert.True(t, buf.Written())
	assert.Equal(t, http.StatusOK, buf.Status())
	assert.Zero(t, buf.buf.Len())
	assert.Equal(t, "himore", w.Body.String())

	// A non-401 status is written through as it comes.
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	buf = &bufferedWriter{ResponseWriter: c.Writer, buf: &bytes.Buffer{}}
	buf.WriteHeader(http.StatusServiceUnavailable)
	buf.WriteHeader(http.StatusServiceUnavailable) // second call after passthrough
	_, _ = buf.Write([]byte("x"))
	assert.Equal(t, http.StatusServiceUnavailable, buf.Status())
	assert.True(t, buf.Written())
	assert.Equal(t, "x", w.Body.String())

	// A 401 is held back for NormalizeAuthErrors to rewrite.
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	buf = &bufferedWriter{ResponseWriter: c.Writer, buf: &bytes.Buffer{}}
	buf.WriteHeader(http.StatusUnauthorized)
	assert.True(t, buf.Written())
	assert.Equal(t, http.StatusUnauthorized, buf.Status())
	_, _ = buf.Write([]byte(`{"error":"x"}`))
	assert.Equal(t, `{"error":"x"}`, buf.buf.String())
	assert.Zero(t, w.Body.Len())
}

// TestNormalizeAuthErrors_NoWriteLeavesResponseUnstarted: a handler that
// aborts without writing must not have a 200 flushed on its behalf, and the
// outer middlewares must get the real writer back.
func TestNormalizeAuthErrors_NoWriteLeavesResponseUnstarted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, engine := gin.CreateTestContext(w)
	var outer gin.ResponseWriter
	engine.Use(func(c *gin.Context) {
		outer = c.Writer
		c.Next()
		assert.Same(t, outer, c.Writer, "real writer handed back")
		assert.False(t, c.Writer.Written())
	})
	engine.Use(NormalizeAuthErrors())
	engine.GET("/", func(c *gin.Context) { c.Abort() })
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	engine.HandleContext(c)
	require.NotNil(t, outer)
}
