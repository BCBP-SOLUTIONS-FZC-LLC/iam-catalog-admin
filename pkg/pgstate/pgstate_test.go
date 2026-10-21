package pgstate_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/pkg/pgstate"
)

func TestIsOperatorOrSystemError(t *testing.T) {
	assert.True(t, pgstate.IsOperatorOrSystemError(&pgconn.PgError{Code: "57014"}), "cancel query — class 57")
	assert.True(t, pgstate.IsOperatorOrSystemError(&pgconn.PgError{Code: "57P01"}), "admin shutdown — class 57")
	assert.True(t, pgstate.IsOperatorOrSystemError(&pgconn.PgError{Code: "58030"}), "io error — class 58")
	assert.False(t, pgstate.IsOperatorOrSystemError(&pgconn.PgError{Code: "08006"}),
		"class 08 is covered by pgcommon.IsConnectionException, not this helper")
	assert.False(t, pgstate.IsOperatorOrSystemError(&pgconn.PgError{Code: "53300"}),
		"class 53 is covered by pgcommon.IsInsufficientResources, not this helper")
	assert.False(t, pgstate.IsOperatorOrSystemError(&pgconn.PgError{Code: "23505"}), "unique violation — unrelated")
	assert.False(t, pgstate.IsOperatorOrSystemError(nil), "nil is never a PgError")
}

func TestIsUnavailable(t *testing.T) {
	for _, code := range []string{"08006", "53300", "57014", "57P01", "58030", "55P03"} {
		assert.True(t, pgstate.IsUnavailable(&pgconn.PgError{Code: code}), code)
	}
	for _, code := range []string{"23505", "22021", "40P01"} {
		assert.False(t, pgstate.IsUnavailable(&pgconn.PgError{Code: code}), code)
	}
	assert.False(t, pgstate.IsUnavailable(nil))
}
