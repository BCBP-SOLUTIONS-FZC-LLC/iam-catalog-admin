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

// RunMigrations applies this service's domain migrations in version order
// (departments, plans, roles catalog, DB triggers and grants) via
// platform-pgcommon's migrate.Runner. Uses the direct (non-PgBouncer) DSN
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

// AdoptAuditOutbox brings pending_audit_entries to platform-audit's outbox
// shape and applies the library's own migrations (platform-audit iam-adopters
// §5.2, LLD §19.3). Release N+1, the contract:
//
//  1. AdoptAsBuilt converts the as-built table 000001_init_schema
//     creates. Still required: a fresh database (CI, dev, a new environment)
//     gets the as-built shape from 000001, and ApplySchema refuses it
//     (auditoutbox.ErrAsBuiltNotAdopted). On a converted table it is a no-op.
//  2. FinishAdoption drops release N's compatibility trigger: no pod running
//     the pre-library drainer remains once release N has run in production
//     without rollback. Idempotent. To roll back to pre-library code after
//     this, run auditoutbox.ReinstallCompat first.
//  3. ApplySchema applies the library's migrations, which no longer hold at
//     version 1.
//
// Every step is idempotent, so every startup calls them; each takes a brief
// ACCESS EXCLUSIVE lock on the table (bounded by lock_timeout).
//
// dsn must be the migrator role, which owns the table
// (auditoutbox.ErrNotTableOwner otherwise). The table has no row security,
// so BYPASSRLS is not needed.
func AdoptAuditOutbox(ctx context.Context, dsn string, logger domain.Logger) error {
	pool, err := pgcommon.NewPool(ctx, pgcommon.Config{DSN: dsn, MaxConns: 1, PoolName: "platform_audit_adopt"})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()
	if err := auditoutbox.AdoptAsBuilt(ctx, pool, auditoutbox.AsBuiltCatalogAdmin, auditoutbox.AdoptOptions{}); err != nil {
		return fmt.Errorf("adopt as-built pending_audit_entries: %w", err)
	}
	if err := auditoutbox.FinishAdoption(ctx, pool); err != nil {
		return fmt.Errorf("finish adoption of pending_audit_entries: %w", err)
	}
	return auditoutbox.ApplySchema(ctx, &pgmigrate.Runner{DSN: dsn, Logger: logger})
}
