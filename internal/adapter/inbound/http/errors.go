package http

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/pgstate"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
	"github.com/gin-gonic/gin"
	"net/http"
)

// Domain-specific problem types registered once at startup. Lower-kebab name,
// human title, correct HTTP status, UPPER_SNAKE_CASE code — per RFC 9457 and
// the IAM error registry (LLD §17).
var (
	ptDeptNotFound            = problem.MustType("iam-catalog", "department-not-found", "Department Not Found", 404, "DEPARTMENT_NOT_FOUND")
	ptPlanNotFound            = problem.MustType("iam-catalog", "plan-not-found", "Plan Not Found", 404, "PLAN_NOT_FOUND")
	ptRoleNotFound            = problem.MustType("iam-catalog", "role-not-found", "Role Not Found", 404, "ROLE_NOT_FOUND")
	ptVersionConflict         = problem.MustType("iam-catalog", "optimistic-lock-conflict", "Version Conflict", 409, "OPTIMISTIC_LOCK_CONFLICT")
	ptFieldImmutable          = problem.MustType("iam-catalog", "field-immutable", "Field Immutable", 422, "FIELD_IMMUTABLE")
	ptSysNameImmutable        = problem.MustType("iam-catalog", "system-name-immutable", "System Name Immutable", 422, "SYSTEM_NAME_IMMUTABLE")
	ptSysDeptRetired          = problem.MustType("iam-catalog", "system-department-retired", "System Department Cannot Be Retired", 422, "SYSTEM_DEPARTMENT_CANNOT_BE_RETIRED")
	ptPlatformRoleFieldLocked = problem.MustType("iam-catalog", "platform-role-field-locked", "Platform Role Field Locked", 422, "PLATFORM_ROLE_FIELD_LOCKED")
	ptDeleteNotAllowed        = problem.MustType("iam-catalog", "delete-not-allowed", "Delete Not Allowed", 405, "METHOD_NOT_ALLOWED")
)

// domainToProblem classifies any handler-layer error into an RFC 9457
// *problem.Error suitable for gincommon.AbortWithProblem. It replaces the
// old HandleError + newErrorResponse pair — the caller passes the result
// directly to gincommon.AbortWithProblem(c, domainToProblem(err)).
//
// Mapping:
//   - *http.MaxBytesError                → 413 PAYLOAD_TOO_LARGE
//   - *domain.DomainError                → per-code mapping (see switch)
//   - PgError SQLSTATE 08/53/57/58/55P03 → 503 DB_UNAVAILABLE
//   - anything else                      → 500 internal-error (detail redacted)
func domainToProblem(err error) *problem.Error {
	// Chunked-request body oversize (MaxBytesReader path).
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return problem.NewError(problem.TypePayloadTooLarge, "The request body must not exceed 1 MB.")
	}

	var de *domain.DomainError
	if errors.As(err, &de) {
		switch {
		case errors.Is(de.Cause, domain.ErrValidation):
			pe := problem.NewBadRequestError(de.Message).WithCode("VALIDATION_ERROR")
			// Field-level validation (department code/name, plan display_name)
			// names the offending field as a validationErrors entry.
			if field, ok := de.Details["field"].(string); ok && field != "" {
				pe = pe.WithFields(problem.FieldError{Field: field, Message: de.Message})
			}
			return pe
		case errors.Is(de.Cause, domain.ErrNoMutableField):
			return problem.NewBadRequestError(de.Message).WithCode("NO_MUTABLE_FIELD")
		case errors.Is(de.Cause, domain.ErrInvalidFeatureValue):
			return problem.NewBadRequestError(de.Message).WithCode("INVALID_FEATURE_VALUE")
		case errors.Is(de.Cause, domain.ErrMissingIdentity):
			return problem.NewUnauthorizedError(de.Message).WithCode("MISSING_IDENTITY_HEADERS")
		case errors.Is(de.Cause, domain.ErrInsufficientRole):
			return problem.NewForbiddenError(de.Message).WithCode("INSUFFICIENT_ROLE")
		case errors.Is(de.Cause, domain.ErrDepartmentNotFound):
			return problem.NewError(ptDeptNotFound, de.Message)
		case errors.Is(de.Cause, domain.ErrPlanNotFound):
			return problem.NewError(ptPlanNotFound, de.Message)
		case errors.Is(de.Cause, domain.ErrRoleNotFound):
			return problem.NewError(ptRoleNotFound, de.Message)
		case errors.Is(de.Cause, domain.ErrPlatformRoleFieldLocked):
			return problem.NewError(ptPlatformRoleFieldLocked, de.Message)
		case errors.Is(de.Cause, domain.ErrOptimisticLockConflict):
			v, ok := de.Details["record_version"]
			if !ok {
				return problem.NewError(ptVersionConflict, de.Message)
			}
			// The row's current version, machine-readable as a top-level
			// extension (operator console conflict dialog, OP-FE-Q10) and
			// kept in the detail text for existing readers.
			return problem.NewError(ptVersionConflict, fmt.Sprintf("%s (current record_version: %v)", de.Message, v)).
				WithExtension("record_version", v)
		case errors.Is(de.Cause, domain.ErrConflict):
			return problem.NewConflictError(de.Message)
		case errors.Is(de.Cause, domain.ErrFieldImmutable):
			pe := problem.NewError(ptFieldImmutable, de.Message)
			if field, ok := de.Details["field"].(string); ok && field != "" {
				pe = pe.WithFields(problem.FieldError{Field: field, Message: "is immutable"})
			}
			return pe
		case errors.Is(de.Cause, domain.ErrSystemNameImmutable):
			return problem.NewError(ptSysNameImmutable, de.Message)
		case errors.Is(de.Cause, domain.ErrSystemDepartmentCannotBeRetired):
			return problem.NewError(ptSysDeptRetired, de.Message)
		case errors.Is(de.Cause, domain.ErrMethodNotAllowed):
			return problem.NewError(ptDeleteNotAllowed, de.Message)
		case errors.Is(de.Cause, domain.ErrDBUnavailable),
			errors.Is(de.Cause, domain.ErrCacheUnavailable),
			errors.Is(de.Cause, domain.ErrDependencyUnavailable):
			return problem.NewServiceUnavailableError(de.Message).WithCode(strings.ToUpper(de.Code))
		}
	}

	// Raw PgError that leaked past wrapConnErr (e.g. in tests or a missed
	// translation). Map SQLSTATE classes 08/53/57/58 and 55P03
	// lock_not_available to 503 without importing pgconn — same fallback
	// logic as wrapConnErr.
	if pgstate.IsUnavailable(err) {
		return problem.NewServiceUnavailableError("The database is unavailable.").WithCode("DB_UNAVAILABLE")
	}

	return problem.NewInternalError(err)
}

// wrapBindErr converts a gin/JSON binding error (from c.ShouldBindJSON) into a
// domain validation error so domainToProblem maps it to 400. Binding errors are
// never domain.DomainError, so without this wrapper they fall through to 500.
// A fixed message is used (not err.Error()) to prevent raw Go internal strings
// such as "EOF" (empty body) or long json.Unmarshal traces from leaking into
// RFC 9457 response bodies — matching the department/plan handler pattern.
func wrapBindErr(err error) error {
	if err == nil {
		return nil
	}
	return domain.NewError(domain.ErrValidation, "request body is missing or contains invalid JSON").
		WithDetails(map[string]any{"field": "body"})
}

// abortWithError is the one way a handler fails a request: it renders err as
// RFC 9457 Problem Details via gincommon.AbortWithProblem(domainToProblem(err)),
// except when the error is the request's own context ending
// (leaveToRequestContext).
func abortWithError(c *gin.Context, err error) {
	if leaveToRequestContext(c, err) {
		return
	}
	gincommon.AbortWithProblem(c, domainToProblem(err))
}

// clientClosedRequest is the de-facto status (nginx's 499) recorded when the
// client went away before a response; nothing reads the body.
const clientClosedRequest = 499

// leaveToRequestContext handles errors caused by the request's own context
// ending, which this handler must not report as its own failure:
//
//   - The request deadline expired (gincommon's Config.RequestTimeout): abort
//     without writing, so gincommon's timeout middleware writes its 503
//     problem and counts it on platform_http_request_timeouts_total. Writing
//     a response here (a 500 internal-error) would mark it started and the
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
