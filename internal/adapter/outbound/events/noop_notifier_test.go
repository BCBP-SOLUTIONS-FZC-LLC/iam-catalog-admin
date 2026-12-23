package events

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// The dev/pre-infra default never fails the CAT-1/CAT-2 write it follows.
func TestNoopEventNotifier_DepartmentNeverErrors(t *testing.T) {
	var n port.EventNotifier = NewNoopEventNotifier()
	for _, ct := range []port.DepartmentChangeType{port.DepartmentCreated, port.DepartmentRenamed, port.DepartmentRetired} {
		assert.NoError(t, n.NotifyDepartmentChanged(context.Background(), "id", "CODE", ct))
	}
}

// The dev/pre-infra default never fails the CAT-5 write it follows.
func TestNoopEventNotifier_PlanNeverErrors(t *testing.T) {
	var n port.EventNotifier = NewNoopEventNotifier()
	for _, tier := range []string{"starter", "pro", "enterprise"} {
		assert.NoError(t, n.NotifyPlanChanged(context.Background(), tier, nil))
	}
}

// The dev/pre-infra default never fails the CAT-R1/R3 write it follows.
func TestNoopEventNotifier_RoleNeverErrors(t *testing.T) {
	var n port.EventNotifier = NewNoopEventNotifier()
	for _, ct := range []port.RoleChangeType{port.RoleCreated, port.RoleUpdated, port.RoleRetired} {
		assert.NoError(t, n.NotifyRoleChanged(context.Background(), "id", "role_name", nil, false, true, ct))
	}
}
