//go:build integration

package postgres_test

import (
	"context"
	"testing"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	pgmigrate "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/migrate"
	"github.com/stretchr/testify/require"
)

// TestMigrateSchema_PreConsolidationVersionFailsStartup pins what happens to a
// database that applied the old 000002/000003 before PR #36 folded them into
// 000001 (Entitlements hand-off CAT-3): its tracking table records version 2
// or 3, which this build's source no longer has, so MigrateSchema — and hence
// startup — fails with ErrVersionNotInSource. It never treats the database as
// up to date with stale plan_trial_profiles rows.
func TestMigrateSchema_PreConsolidationVersionFailsStartup(t *testing.T) {
	t.Parallel()
	for _, v := range []int{2, 3} {
		dsn := startPostgres(t)
		ctx := context.Background()
		require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))
		_, raw := openPools(t, dsn)
		_, err := raw.Exec(ctx, `UPDATE pgcommon_migrations SET version = $1, dirty = false`, v)
		require.NoError(t, err)

		err = pgadapter.MigrateSchema(ctx, dsn, nil)
		require.ErrorIs(t, err, pgmigrate.ErrVersionNotInSource, "recorded version %d", v)
	}
}
