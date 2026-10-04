// Package postgres implements the outbound repository ports backed by
// PostgreSQL through platform-pgcommon. Unlike iam-org-membership, this
// service has no RLS GUC to bridge (LLD §10 — neither departments nor plans
// carries a tenant_id) and no TxRunner/event-injection seam: withPool wraps
// each repository call in its own transaction via pgcommon.RunInTx. The one
// multi-statement case (CAT-FAIL-3, amended by CAT-D14) stays inside a
// single repository call: a CAT-1/CAT-2/CAT-5 write row-locks its pre-image,
// writes the row, and enqueues its pending_audit_entries row, all in that
// call's own transaction.
package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/jackc/pgx/v5"
)

// MigrationDSNFromEnv returns the DSN for schema migrations:
// MIGRATION_DATABASE_URL when set, otherwise the application DSN from
// pgcommon.ConfigFromEnv (which main.go uses directly for the pool; statement
// and lock timeouts are applied per transaction by pgcommon, never via the
// DSN). Migrations MUST
// bypass PgBouncer because the migration runner uses pg_advisory_lock, which
// is session-scoped and breaks under transaction pooling, so
// MIGRATION_DATABASE_URL must be set whenever PG_BOUNCER_MODE=true. No
// statement timeout is applied to it, so a long DDL step is not cut off.
func MigrationDSNFromEnv() string {
	return pgcommon.MigrationDSNFromEnv()
}

// withPool runs fn inside one transaction. There is no
// higher-level RunInTx seam in this service (see package doc) — every
// repository method owns its own transaction boundary.
func withPool(ctx context.Context, pool *pgcommon.Pool, fn func(pgx.Tx) error) error {
	return wrapConnErr(pgcommon.RunInTx(ctx, pool, pgx.TxOptions{}, func(ctx context.Context, tx pgx.Tx) error {
		return fn(tx)
	}))
}

// wrapConnErr converts non-protocol database errors into
// ErrDependencyUnavailable. SQL-protocol errors that are not
// connectivity/resource classes pass through so the service layer can
// distinguish an integrity violation from a network outage.
//
// SQLSTATE class 08 (connection exception), 53 (insufficient resources),
// 57 (operator intervention, including 57014 statement_timeout), 58 (system
// error) and 55P03 (lock_not_available, PG_LOCK_TIMEOUT) are remapped to
// domain.ErrDBUnavailable here so HTTP HandleError never needs to inspect
// a raw *pgconn.PgError — those classes are availability failures (503).
func wrapConnErr(err error) error {
	if err == nil {
		return nil
	}
	var de *domain.DomainError
	if errors.As(err, &de) {
		return err
	}
	if pgcommon.IsConnectionException(err) || pgcommon.IsInsufficientResources(err) || isOperatorOrSystemErrorSQLState(err) ||
		pgcommon.IsLockNotAvailable(err) {
		return domain.NewError(domain.ErrDBUnavailable, "database unavailable")
	}
	if strings.HasPrefix(pgcommon.SQLState(err), "22") {
		// Data exception (e.g. 22021 a NUL byte in text, 22001 value too
		// long, 22003 out of range): the input was unacceptable, so a 400,
		// not an unhandled 500. Service-layer validation should catch these
		// first; this is the backstop.
		return domain.NewError(domain.ErrValidation, "a value is not acceptable to the database")
	}
	if pgcommon.IsPgError(err) {
		return err // server responded with a SQL error — not a connectivity failure
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return domain.NewError(domain.ErrDependencyUnavailable, "database unavailable")
}

// isOperatorOrSystemErrorSQLState reports whether err is a Postgres error
// in SQLSTATE class 57 (operator_intervention, including 57014
// query_canceled) or 58 (system_error), via pgcommon's structured helpers.
func isOperatorOrSystemErrorSQLState(err error) bool {
	return pgcommon.IsOperatorIntervention(err) || pgcommon.IsQueryCanceled(err) || pgcommon.IsSystemError(err)
}
