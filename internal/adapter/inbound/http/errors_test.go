package http

import (
	"net/http"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDomainToProblem_ValidationError(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrValidation, "name is required"))
	require.NotNil(t, pe)
	assert.Equal(t, http.StatusBadRequest, pe.Status())
	assert.Equal(t, "VALIDATION_ERROR", pe.ErrorCode())
}

func TestDomainToProblem_NoMutableField(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrNoMutableField, "no fields to update"))
	assert.Equal(t, http.StatusBadRequest, pe.Status())
	assert.Equal(t, "NO_MUTABLE_FIELD", pe.ErrorCode())
}

func TestDomainToProblem_InvalidFeatureValue(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrInvalidFeatureValue, "nested object not allowed"))
	assert.Equal(t, http.StatusBadRequest, pe.Status())
	assert.Equal(t, "INVALID_FEATURE_VALUE", pe.ErrorCode())
}

func TestDomainToProblem_MissingIdentity(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrMissingIdentity, "missing identity"))
	assert.Equal(t, http.StatusUnauthorized, pe.Status())
	assert.Equal(t, "MISSING_IDENTITY_HEADERS", pe.ErrorCode())
}

func TestDomainToProblem_InsufficientRole(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrInsufficientRole, "operator required"))
	assert.Equal(t, http.StatusForbidden, pe.Status())
	assert.Equal(t, "INSUFFICIENT_ROLE", pe.ErrorCode())
}

func TestDomainToProblem_DepartmentNotFound(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrDepartmentNotFound, "department not found"))
	assert.Equal(t, http.StatusNotFound, pe.Status())
	assert.Equal(t, "DEPARTMENT_NOT_FOUND", pe.ErrorCode())
}

func TestDomainToProblem_PlanNotFound(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrPlanNotFound, "plan not found"))
	assert.Equal(t, http.StatusNotFound, pe.Status())
	assert.Equal(t, "PLAN_NOT_FOUND", pe.ErrorCode())
}

func TestDomainToProblem_OptimisticLockConflict(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrOptimisticLockConflict, "version mismatch"))
	assert.Equal(t, http.StatusConflict, pe.Status())
	assert.Equal(t, "OPTIMISTIC_LOCK_CONFLICT", pe.ErrorCode())
}

func TestDomainToProblem_OptimisticLockConflict_IncludesRecordVersion(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrOptimisticLockConflict, "version mismatch").
		WithDetails(map[string]any{"record_version": int64(5)}))
	assert.Equal(t, http.StatusConflict, pe.Status())
	assert.Contains(t, pe.Detail, "record_version")
}

func TestDomainToProblem_FieldImmutable_WithFieldName(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrFieldImmutable, "code is immutable").
		WithDetails(map[string]any{"field": "code"}))
	assert.Equal(t, http.StatusUnprocessableEntity, pe.Status())
	assert.Equal(t, "FIELD_IMMUTABLE", pe.ErrorCode())
	require.Len(t, pe.ValidationErrors, 1)
	assert.Equal(t, "code", pe.ValidationErrors[0].Field)
	assert.Equal(t, "is immutable", pe.ValidationErrors[0].Message)
}

func TestDomainToProblem_SystemNameImmutable(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrSystemNameImmutable, "system name immutable"))
	assert.Equal(t, http.StatusUnprocessableEntity, pe.Status())
	assert.Equal(t, "SYSTEM_NAME_IMMUTABLE", pe.ErrorCode())
}

func TestDomainToProblem_SystemDepartmentRetired(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrSystemDepartmentCannotBeRetired, "cannot retire system dept"))
	assert.Equal(t, http.StatusUnprocessableEntity, pe.Status())
	assert.Equal(t, "SYSTEM_DEPARTMENT_CANNOT_BE_RETIRED", pe.ErrorCode())
}

func TestDomainToProblem_MethodNotAllowed(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrMethodNotAllowed, "delete not allowed"))
	assert.Equal(t, http.StatusMethodNotAllowed, pe.Status())
	assert.Equal(t, "METHOD_NOT_ALLOWED", pe.ErrorCode())
}

func TestDomainToProblem_DBUnavailable(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrDBUnavailable, "database unavailable"))
	assert.Equal(t, http.StatusServiceUnavailable, pe.Status())
	assert.Equal(t, "DB_UNAVAILABLE", pe.ErrorCode())
}

func TestDomainToProblem_DependencyUnavailable(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrDependencyUnavailable, "dependency unavailable"))
	assert.Equal(t, http.StatusServiceUnavailable, pe.Status())
	assert.Equal(t, "DEPENDENCY_UNAVAILABLE", pe.ErrorCode())
}

func TestDomainToProblem_MaxBytesError(t *testing.T) {
	pe := domainToProblem(&http.MaxBytesError{Limit: 1 << 20})
	assert.Equal(t, http.StatusRequestEntityTooLarge, pe.Status())
}

func TestDomainToProblem_PgErrorUnavailableSQLState(t *testing.T) {
	for _, code := range []string{"08006", "53300", "57014", "57P01", "58030", "55P03"} {
		t.Run(code, func(t *testing.T) {
			pe := domainToProblem(&pgconn.PgError{Code: code, Message: "unavailable"})
			assert.Equal(t, http.StatusServiceUnavailable, pe.Status())
			assert.Equal(t, "DB_UNAVAILABLE", pe.ErrorCode())
		})
	}
}

func TestDomainToProblem_PgErrorNonUnavailableSQLState(t *testing.T) {
	pe := domainToProblem(&pgconn.PgError{Code: "23505", Message: "duplicate key"})
	assert.Equal(t, http.StatusInternalServerError, pe.Status())
}

func TestDomainToProblem_UnknownError_Returns500(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrConflict, "conflict"))
	assert.Equal(t, http.StatusConflict, pe.Status())
}

func TestDomainToProblem_ValidationError_WithFieldName(t *testing.T) {
	pe := domainToProblem(domain.NewError(domain.ErrValidation, "code must be 1-64 characters").
		WithDetails(map[string]any{"field": "code"}))
	require.Equal(t, http.StatusBadRequest, pe.Status())
	assert.Equal(t, "VALIDATION_ERROR", pe.ErrorCode())
	require.Len(t, pe.ValidationErrors, 1)
	assert.Equal(t, "code", pe.ValidationErrors[0].Field)
}
