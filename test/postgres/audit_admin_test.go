//go:build integration

package postgres_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audittest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// TestAudit_AdminTool runs the real binary's `audit-admin` on an adopted
// table (release N: the compatibility trigger exists): a CAT-5 entry Audit
// Log rejected is parked; `list` shows it; `requeue` replays it and writes
// its own config.audit_delivery.requeued entry; `discard -waiting` is
// refused while the compatibility trigger exists (ErrAdoptionPending).
func TestAudit_AdminTool(t *testing.T) { //nolint:paralleltest // one Runner per process
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), "catalog-admin-config")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/catalog-admin-config").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	dsn := startPostgres(t)
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))
	pool, raw := openPools(t, dsn)

	sso := false
	_, err := newPlanRepo(pool).Update(operatorCtx(), domain.PlanPro, &domain.PlanPatch{SSOEnabled: &sso, RecordVersion: 1})
	require.NoError(t, err)
	fake := audittest.NewServer(t)
	fake.RespondFor(domain.AuditEntryPlanUpdated, audittest.Response{Status: 422, Code: "INVALID_ENTRY"})
	_, err = newTestRunner(t, pool, fake).DrainOnce(ctx)
	require.NoError(t, err)
	var parkedID string
	require.NoError(t, raw.QueryRow(ctx, `SELECT id::text FROM pending_audit_entries WHERE status = 'failed'`).Scan(&parkedID))

	run := func(wantOK bool, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"audit-admin"}, args...)...)
		// PgBouncer mode, as production runs it (platform-audit v0.1.1 encodes
		// the operator helpers' uuid arrays on the simple protocol).
		cmd.Env = append(os.Environ(), "DATABASE_URL="+dsn, "PG_BOUNCER_MODE=true")
		out, runErr := cmd.CombinedOutput()
		if wantOK && runErr != nil {
			t.Fatalf("audit-admin %v: %v\n%s", args, runErr, out)
		}
		if !wantOK && runErr == nil {
			t.Fatalf("audit-admin %v succeeded, want an error:\n%s", args, out)
		}
		return string(out)
	}

	out := run(true, "list", "-id", parkedID)
	assert.Contains(t, out, parkedID)
	assert.Contains(t, out, "1 row(s)")

	operator := uuid.NewString()
	out = run(true, "requeue", "-id", parkedID, "-operator", operator, "-reason", "fixed upstream")
	assert.Contains(t, out, "requeue: 1 row(s)")
	var status string
	require.NoError(t, raw.QueryRow(ctx, `SELECT status FROM pending_audit_entries WHERE id = $1`, parkedID).Scan(&status))
	assert.Equal(t, "pending", status)
	var requeued int
	require.NoError(t, raw.QueryRow(ctx, `SELECT count(*) FROM pending_audit_entries WHERE entry->>'entry_type' = 'config.audit_delivery.requeued'`).Scan(&requeued))
	assert.Equal(t, 1, requeued, "requeue writes its own audit entry")

	out = run(false, "discard", "-waiting", "-entry-type", domain.AuditEntryTrialProfileUpdated, "-operator", operator, "-reason", "test")
	assert.True(t, strings.Contains(out, "adoption") || strings.Contains(out, "FinishAdoption") || strings.Contains(out, "compat"),
		"discard -waiting is refused during release N: %s", out)
}
