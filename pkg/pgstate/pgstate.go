// Package pgstate provides SQLSTATE class helpers that both the outbound
// postgres adapter and the inbound HTTP middleware need, without either layer
// importing from the other (which arch-lint prohibits).
//
// pgcommon v1.3.0 covers class 08 (IsConnectionException) and class 53
// (IsInsufficientResources) but has no helpers for class 57
// (operator_intervention) or class 58 (system_error). This package fills that
// gap using pgcommon.IsPgError as the gate and the SQLSTATE suffix that
// pgconn's Error() always appends — no direct pgconn import required.
package pgstate

import (
	"strings"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// IsOperatorOrSystemError reports whether err is a Postgres error in SQLSTATE
// class 57 (operator_intervention) or 58 (system_error). These map to
// domain.ErrDBUnavailable (503) in wrapConnErr and serve as the fallback in
// the HTTP middleware's HandleError for any that leak through.
func IsOperatorOrSystemError(err error) bool {
	if !pgcommon.IsPgError(err) {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLSTATE 57") || strings.Contains(msg, "SQLSTATE 58")
}
