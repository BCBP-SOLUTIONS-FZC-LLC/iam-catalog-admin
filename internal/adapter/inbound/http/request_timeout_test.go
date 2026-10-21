package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// TestAbortWithError_RequestDeadline_LeavesResponseToTimeoutMiddleware: an
// expired request deadline must not be written as a 500 internal_error —
// abortWithError aborts without writing so gincommon's TimeoutMiddleware
// writes (and counts) its 503.
func TestAbortWithError_RequestDeadline_LeavesResponseToTimeoutMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)

	abortWithError(c, fmt.Errorf("list departments: %w", context.DeadlineExceeded))

	assert.True(t, c.IsAborted())
	assert.False(t, c.Writer.Written(), "deadline must be left to gincommon's timeout middleware")
	assert.Equal(t, http.StatusOK, c.Writer.Status(), "no status may be set, or the timeout middleware skips its 503")
}

// TestAbortWithError_ClientCanceled_Records499: a client that went away is
// recorded as 499, not a misleading 5xx.
func TestAbortWithError_ClientCanceled_Records499(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)

	abortWithError(c, context.Canceled)

	assert.True(t, c.IsAborted())
	assert.Equal(t, clientClosedRequest, c.Writer.Status())
	assert.Zero(t, w.Body.Len())
}

// TestAbortWithError_ContextErrorWithLiveRequest_StillHandled: a context error
// that does not belong to the request (its context is still live), or a
// request context ending for an unrelated error, keeps the normal path.
func TestAbortWithError_ContextErrorWithLiveRequest_StillHandled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	abortWithError(c, context.DeadlineExceeded)
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	abortWithError(c, errors.New("boom"))
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	assert.False(t, leaveToRequestContext(c, context.Canceled), "nil request is not a request-context ending")
}

// TestNewRouter_RequestTimeout_Returns503: end to end through NewRouter, a
// handler that overruns GinConfig.RequestTimeout and reports the deadline
// via abortWithError produces gincommon's 503, not a 500.
func TestNewRouter_RequestTimeout_Returns503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	deptSvc := newTestDepartmentService()
	planSvc := newTestPlanService()
	router := NewRouter(RouterConfig{
		GinConfig: gincommon.Config{
			ServiceName:    "iam-catalog-admin",
			Domain:         "iam",
			Environment:    "test",
			RequestTimeout: 20 * time.Millisecond,
		},
		Docs:              DocsConfig{Environment: "dev"},
		DepartmentHandler: NewDepartmentHandler(deptSvc),
		PlanHandler:       NewPlanHandler(planSvc),
		InternalHandler:   NewInternalHandler(deptSvc, planSvc),
		Postgres:          &okPinger{},
		Cache:             &okPinger{},
	})
	router.engine.GET("/slow", func(c *gin.Context) {
		<-c.Request.Context().Done()
		abortWithError(c, c.Request.Context().Err())
	})

	w := httptest.NewRecorder()
	router.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/slow", nil))

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.NotContains(t, w.Body.String(), "internal-error")
	assert.Contains(t, w.Body.String(), "REQUEST_TIMEOUT")
}
