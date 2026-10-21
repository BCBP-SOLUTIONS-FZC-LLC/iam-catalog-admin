package postgres

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

func withEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestAppDSN_DATABASE_URL_TakesPrecedence(t *testing.T) {
	const rawDSN = "postgres://user:pass@host:5432/db"
	withEnv(t, map[string]string{
		"DATABASE_URL":         rawDSN,
		"PG_STATEMENT_TIMEOUT": "10s",
	})

	cfg, _ := pgcommon.ConfigFromEnv()
	assert.Equal(t, rawDSN, cfg.DSN, "DATABASE_URL must be used verbatim")
}

// TestAppDSN_PGParts_NoTimeoutInDSN: a PG_*-assembled DSN carries no
// statement_timeout startup option; pgcommon applies PG_STATEMENT_TIMEOUT /
// PG_LOCK_TIMEOUT per transaction from the Config instead (SET LOCAL, which
// PgBouncer transaction pooling allows and a startup option does not).
func TestAppDSN_PGParts_NoTimeoutInDSN(t *testing.T) {
	_ = os.Unsetenv("DATABASE_URL")
	withEnv(t, map[string]string{
		"PG_USER":              "app",
		"PG_DBNAME":            "catalog_admin",
		"PG_HOST":              "db.example",
		"PG_STATEMENT_TIMEOUT": "5s",
		"PG_LOCK_TIMEOUT":      "2s",
	})

	cfg, _ := pgcommon.ConfigFromEnv()
	assert.Contains(t, cfg.DSN, "db.example")
	assert.Contains(t, cfg.DSN, "sslmode=require")
	assert.NotContains(t, cfg.DSN, "statement_timeout")
	assert.Equal(t, 5*time.Second, cfg.StatementTimeout)
	assert.Equal(t, 2*time.Second, cfg.LockTimeout)
}

func TestMigrationDSNFromEnv_UsesMigrationVarVerbatim(t *testing.T) {
	const migrationDSN = "postgres://m:x@migrations.example:5432/catalog_admin?sslmode=disable"
	t.Setenv("MIGRATION_DATABASE_URL", migrationDSN)
	t.Setenv("PG_STATEMENT_TIMEOUT", "5s")
	assert.Equal(t, migrationDSN, MigrationDSNFromEnv(),
		"no statement timeout on the migration DSN: a long DDL step must not be cut off")
}

func TestMigrationDSNFromEnv_FallsBackToAppDSN(t *testing.T) {
	_ = os.Unsetenv("MIGRATION_DATABASE_URL")
	t.Setenv("DATABASE_URL", "postgres://a:b@app.example:5432/catalog_admin")
	assert.Equal(t, "postgres://a:b@app.example:5432/catalog_admin", MigrationDSNFromEnv(),
		"unset MIGRATION_DATABASE_URL falls through to the app DSN")
}
