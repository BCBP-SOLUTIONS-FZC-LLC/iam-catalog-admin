//go:build integration

package postgres_test

import (
	"context"
	"os"
	"testing"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// N-Q7: 000004 brings a database that already ran 000001 *without* the key
// (the upgrade path) to chat_integrations=true on all plans, keeping the
// other feature_set keys, and bumps record_version once.
func TestMigrate_000004_UpgradesExistingDatabase(t *testing.T) {
	t.Parallel()
	dsn := startPostgres(t)
	ctx := context.Background()
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))
	_, raw := openPools(t, dsn)

	// Simulate a pre-N-Q7 database: key absent, tracking table at 000001.
	_, err := raw.Exec(ctx, `UPDATE plans SET feature_set = feature_set - 'chat_integrations'`)
	require.NoError(t, err)
	_, err = raw.Exec(ctx, `UPDATE pgcommon_migrations SET version = 1, dirty = false`)
	require.NoError(t, err)
	versions := map[string]int64{}
	rows, err := raw.Query(ctx, `SELECT code::text, record_version FROM plans`)
	require.NoError(t, err)
	for rows.Next() {
		var code string
		var v int64
		require.NoError(t, rows.Scan(&code, &v))
		versions[code] = v
	}
	rows.Close()
	require.Len(t, versions, 3)

	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))

	for code, before := range versions {
		var has bool
		var v int64
		require.NoError(t, raw.QueryRow(ctx,
			`SELECT (feature_set->>'chat_integrations') = 'true', record_version FROM plans WHERE code = $1::tenant_plan`, code).
			Scan(&has, &v))
		assert.True(t, has, "plan %s must have chat_integrations=true", code)
		assert.Equal(t, before+1, v, "plan %s record_version must bump once", code)
	}
	// Existing keys survive the merge.
	var dwq, mfa bool
	require.NoError(t, raw.QueryRow(ctx,
		`SELECT (feature_set->>'dedicated_workflow_queue')::bool, (feature_set->>'require_mfa_all_users_allowed')::bool FROM plans WHERE code = 'enterprise'`).
		Scan(&dwq, &mfa))
	assert.True(t, dwq)
	assert.True(t, mfa)
}

// Fresh databases already have the key from the 000001 seed, so 000004 must be
// a no-op there: record_version stays 1 and a second run changes nothing.
func TestMigrate_000004_FreshDatabaseNoOpAndIdempotent(t *testing.T) {
	t.Parallel()
	dsn := startPostgres(t)
	ctx := context.Background()
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))
	_, raw := openPools(t, dsn)

	assertSeed := func() {
		var n int
		require.NoError(t, raw.QueryRow(ctx,
			`SELECT count(*) FROM plans WHERE record_version = 1 AND feature_set->>'chat_integrations' = 'true'`).Scan(&n))
		assert.Equal(t, 3, n, "all plans must be at record_version 1 with the key")
	}
	assertSeed()

	// Re-apply 000004 on top (tracking table rewound to 1).
	_, err := raw.Exec(ctx, `UPDATE pgcommon_migrations SET version = 1, dirty = false`)
	require.NoError(t, err)
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))
	assertSeed()
}

// The down migration removes only chat_integrations.
func TestMigrate_000004_DownRemovesOnlyChatIntegrations(t *testing.T) {
	t.Parallel()
	dsn := startPostgres(t)
	ctx := context.Background()
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))
	_, raw := openPools(t, dsn)

	down, err := os.ReadFile("../../internal/adapter/outbound/postgres/migrations/000004_chat_integrations.down.sql")
	require.NoError(t, err)
	_, err = raw.Exec(ctx, string(down))
	require.NoError(t, err)

	var n int
	require.NoError(t, raw.QueryRow(ctx, `SELECT count(*) FROM plans WHERE feature_set ? 'chat_integrations'`).Scan(&n))
	assert.Zero(t, n)
	var dwq bool
	require.NoError(t, raw.QueryRow(ctx,
		`SELECT (feature_set->>'dedicated_workflow_queue')::bool FROM plans WHERE code = 'enterprise'`).Scan(&dwq))
	assert.True(t, dwq, "other feature_set keys must survive the down migration")
}
