// Package pgstate provides SQLSTATE class helpers that both the outbound
// postgres adapter and the inbound HTTP error mapping need, without either
// layer importing from the other (which arch-lint prohibits).
//
// It is a thin composition of platform-pgcommon/v2's structured SQLSTATE
// helpers (which read *pgconn.PgError's Code field, never the formatted
// error text), so neither caller has to import pgconn.
package pgstate

import (
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// IsOperatorOrSystemError reports whether err is a Postgres error in SQLSTATE
// class 57 (operator_intervention, including 57014 query_canceled — a
// statement_timeout) or 58 (system_error). These map to
// domain.ErrDBUnavailable (503) in wrapConnErr and serve as the fallback in
// the HTTP error mapping for any that leak through.
func IsOperatorOrSystemError(err error) bool {
	return pgcommon.IsOperatorIntervention(err) || pgcommon.IsQueryCanceled(err) || pgcommon.IsSystemError(err)
}

// IsUnavailable reports whether err is any Postgres error this service treats
// as an availability failure (503 db_unavailable): class 08 (connection
// exception), 53 (insufficient resources), 57/58 (IsOperatorOrSystemError) or
// 55P03 lock_not_available (PG_LOCK_TIMEOUT expired).
func IsUnavailable(err error) bool {
	return pgcommon.IsConnectionException(err) || pgcommon.IsInsufficientResources(err) ||
		IsOperatorOrSystemError(err) || pgcommon.IsLockNotAvailable(err)
}
