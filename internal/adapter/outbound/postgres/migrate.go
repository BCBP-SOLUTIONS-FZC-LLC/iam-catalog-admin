package postgres

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/domain"
	pgmigrate "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/migrate"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// MigrateSchema brings the database to this build's schema: the domain
// migrations, then platform-audit's adoption of pending_audit_entries
// (AdoptAuditOutbox). It is the single entry point for the server's startup
// migration and every test harness, so they cannot disagree on the schema.
func MigrateSchema(ctx context.Context, dsn string, logger domain.Logger) error {
	if err := RunMigrations(ctx, dsn, logger); err != nil {
		return fmt.Errorf("domain migrations: %w", err)
	}
	if err := AdoptAuditOutbox(ctx, dsn, logger); err != nil {
		return fmt.Errorf("platform-audit outbox: %w", err)
	}
	return nil
}

// RunMigrations applies this service's domain migrations (departments,
// plans, triggers, roles/grants). Uses the direct (non-PgBouncer) DSN
// because pg_advisory_lock is session-scoped. logger is optional — pass nil
// to run silently (as tests do); the composition root passes
// NewDomainLogger(log) so each applied migration step is logged through the
// service's own structured logger.
func RunMigrations(ctx context.Context, dsn string, logger domain.Logger) error {
	return runMigrationsFrom(ctx, migrationsFS, "migrations", dsn, logger)
}

func runMigrationsFrom(ctx context.Context, fsys fs.FS, subPath string, dsn string, logger domain.Logger) error {
	sub, err := fs.Sub(fsys, subPath)
	if err != nil {
		return err
	}
	return (&pgmigrate.Runner{FS: sub, DSN: dsn, Logger: logger}).Up(ctx)
}

// AdoptAuditOutbox converts the as-built pending_audit_entries table (created
// by 000002_pending_audit_entries) to platform-audit's outbox shape and
// applies the library's own migrations (platform-audit iam-adopters §5.2,
// release N, the expand). AdoptAsBuilt must come first: ApplySchema refuses
// an as-built table it has not expanded (auditoutbox.ErrAsBuiltNotAdopted).
// Both are idempotent, so every startup calls them; on a fresh database the
// conversion runs on the empty table 000002 just created.
//
// dsn must be the migrator role, which owns the table
// (auditoutbox.ErrNotTableOwner otherwise). The table has no row security,
// so BYPASSRLS is not needed. The compatibility trigger AdoptAsBuilt
// installs keeps an older pod's inserts (no tenant_id or idempotency_key)
// and parking valid during a rollout or rollback; ApplySchema holds at
// version 1 while it exists. Release N+1 runs auditoutbox.FinishAdoption to
// drop it, and drops the AdoptAsBuilt call too: once adopted it changes
// nothing, but still takes a brief ACCESS EXCLUSIVE lock on the table
// (bounded by lock_timeout) on every run.
func AdoptAuditOutbox(ctx context.Context, dsn string, logger domain.Logger) error {
	pool, err := pgcommon.NewPool(ctx, pgcommon.Config{DSN: dsn, MaxConns: 1, PoolName: "platform_audit_adopt"})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()
	if err := auditoutbox.AdoptAsBuilt(ctx, pool, auditoutbox.AsBuiltCatalogAdmin, auditoutbox.AdoptOptions{}); err != nil {
		return fmt.Errorf("adopt as-built pending_audit_entries: %w", err)
	}
	return auditoutbox.ApplySchema(ctx, &pgmigrate.Runner{DSN: dsn, Logger: logger})
}
