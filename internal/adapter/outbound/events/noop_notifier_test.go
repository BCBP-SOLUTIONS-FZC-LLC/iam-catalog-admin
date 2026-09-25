package events

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// The dev/pre-infra default never fails the CAT-1/CAT-2 write it follows.
func TestNoopEventNotifier_NeverErrors(t *testing.T) {
	var n port.EventNotifier = NewNoopEventNotifier()
	for _, ct := range []port.DepartmentChangeType{port.DepartmentCreated, port.DepartmentRenamed, port.DepartmentRetired} {
		assert.NoError(t, n.NotifyDepartmentChanged(context.Background(), "id", "CODE", ct))
	}
}
