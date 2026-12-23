//go:build integration

package postgres_test

import (
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/postgres"
)

// strictEnqueuer is the service's Enqueuer configuration with Strict set:
// an entry platform-audit would reject (actor, target, metadata …) fails
// the test instead of being skipped and counted (platform-audit iam-adopters
// §6, Tests).
var strictEnqueuer = func() *auditoutbox.Enqueuer {
	enq, err := auditoutbox.NewEnqueuer(pgadapter.AuditEnqueueConfig(auditoutbox.EnqueueConfig{Strict: true}))
	if err != nil {
		panic(err)
	}
	return enq
}()

// newDeptRepo and newPlanRepo are the repositories every test uses, on the
// strict Enqueuer.
func newDeptRepo(pool *pgcommon.Pool) *pgadapter.DepartmentRepository {
	return pgadapter.NewDepartmentRepository(pool).WithAuditEnqueuer(strictEnqueuer)
}

func newPlanRepo(pool *pgcommon.Pool) *pgadapter.PlanRepository {
	return pgadapter.NewPlanRepository(pool).WithAuditEnqueuer(strictEnqueuer)
}

func newRoleRepo(pool *pgcommon.Pool) *pgadapter.RoleRepository {
	return pgadapter.NewRoleRepository(pool).WithAuditEnqueuer(strictEnqueuer)
}
