package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	platmock "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

func TestSNSEventNotifier_NotifyDepartmentChanged_Publish(t *testing.T) {
	pub := &platmock.Publisher{}
	n := newSNSEventNotifierWithPublisher(pub)

	err := n.NotifyDepartmentChanged(context.Background(), "dept-uuid-123", "ENGINEERING", port.DepartmentRetired)

	require.NoError(t, err)
	published := pub.Published()
	require.Len(t, published, 1)
	env := published[0]

	// Platform-events envelope fields.
	assert.Equal(t, "DepartmentCatalogChanged", env.Type)
	assert.Equal(t, "iam-catalog-admin", env.Source)
	assert.Equal(t, "1.0", env.SchemaVersion)
	assert.Equal(t, "departments", env.Subject)
	assert.NotEmpty(t, env.ID)
	assert.False(t, env.Timestamp.IsZero())
	// DepartmentCatalogChanged is a global event — tenant_id must be absent so
	// downstream consumers (iam-org-membership, iam-group-mapping) that expect
	// an empty TenantID are not broken.
	assert.Empty(t, env.TenantID)

	// Event-specific data payload embedded in the envelope.
	var data departmentCatalogChangedData
	require.NoError(t, json.Unmarshal(env.Payload, &data))
	assert.Equal(t, "dept-uuid-123", data.DepartmentID)
	assert.Equal(t, "ENGINEERING", data.Code)
	assert.Equal(t, "retired", data.ChangeType)
}

func TestSNSEventNotifier_NotifyDepartmentChanged_AllChangeTypes(t *testing.T) {
	cases := []struct {
		changeType     port.DepartmentChangeType
		wantChangeType string
	}{
		{port.DepartmentCreated, "created"},
		{port.DepartmentRenamed, "renamed"},
		{port.DepartmentRetired, "retired"},
		{port.DepartmentReactivated, "reactivated"},
	}
	for _, tc := range cases {
		t.Run(string(tc.changeType), func(t *testing.T) {
			pub := &platmock.Publisher{}
			n := newSNSEventNotifierWithPublisher(pub)

			require.NoError(t, n.NotifyDepartmentChanged(context.Background(), "id", "CODE", tc.changeType))

			published := pub.Published()
			require.Len(t, published, 1)
			var data departmentCatalogChangedData
			require.NoError(t, json.Unmarshal(published[0].Payload, &data))
			assert.Equal(t, tc.wantChangeType, data.ChangeType)
		})
	}
}

func TestSNSEventNotifier_NotifyDepartmentChanged_PublisherError(t *testing.T) {
	pub := &platmock.Publisher{}
	pub.SetError(errors.New("SNS unavailable"))
	n := newSNSEventNotifierWithPublisher(pub)

	err := n.NotifyDepartmentChanged(context.Background(), "id", "CODE", port.DepartmentCreated)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "publish DepartmentCatalogChanged")
	assert.Contains(t, err.Error(), "SNS unavailable")
}

func TestSNSEventNotifier_NotifyPlanChanged_Publish(t *testing.T) {
	deptPub := &platmock.Publisher{}
	planPub := &platmock.Publisher{}
	n := newSNSEventNotifierWithPublishers(deptPub, planPub)

	featureSet := map[string]any{"analytics": true, "rate_limit": float64(100)}
	err := n.NotifyPlanChanged(context.Background(), "starter", featureSet)

	require.NoError(t, err)
	// Department publisher must NOT have been called.
	assert.Empty(t, deptPub.Published())
	// Plan publisher must have received exactly one envelope.
	published := planPub.Published()
	require.Len(t, published, 1)
	env := published[0]

	assert.Equal(t, EventPlanCatalogChanged, env.Type)
	assert.Equal(t, "iam-catalog-admin", env.Source)
	assert.Equal(t, "1.0", env.SchemaVersion)
	assert.Equal(t, "plans", env.Subject)
	assert.NotEmpty(t, env.ID)
	assert.False(t, env.Timestamp.IsZero())
	assert.Empty(t, env.TenantID)

	var data planCatalogChangedData
	require.NoError(t, json.Unmarshal(env.Payload, &data))
	assert.Equal(t, "starter", data.Code)
	assert.Equal(t, "updated", data.ChangeType)
	assert.Equal(t, featureSet, data.FeatureSet)
}

func TestSNSEventNotifier_NotifyPlanChanged_AllTiers(t *testing.T) {
	for _, tier := range []string{"starter", "pro", "enterprise"} {
		t.Run(tier, func(t *testing.T) {
			planPub := &platmock.Publisher{}
			n := newSNSEventNotifierWithPublishers(&platmock.Publisher{}, planPub)

			require.NoError(t, n.NotifyPlanChanged(context.Background(), tier, nil))

			published := planPub.Published()
			require.Len(t, published, 1)
			var data planCatalogChangedData
			require.NoError(t, json.Unmarshal(published[0].Payload, &data))
			assert.Equal(t, tier, data.Code)
			assert.Equal(t, "updated", data.ChangeType)
			assert.Equal(t, map[string]any{}, data.FeatureSet, "nil featureSet must normalise to empty map")
		})
	}
}

func TestSNSEventNotifier_NotifyPlanChanged_PublisherError(t *testing.T) {
	planPub := &platmock.Publisher{}
	planPub.SetError(errors.New("SNS unavailable"))
	n := newSNSEventNotifierWithPublishers(&platmock.Publisher{}, planPub)

	err := n.NotifyPlanChanged(context.Background(), "pro", nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "publish PlanCatalogChanged")
	assert.Contains(t, err.Error(), "SNS unavailable")
}

func TestSNSEventNotifier_DeptPublishDoesNotAffectPlanPublisher(t *testing.T) {
	deptPub := &platmock.Publisher{}
	planPub := &platmock.Publisher{}
	n := newSNSEventNotifierWithPublishers(deptPub, planPub)

	require.NoError(t, n.NotifyDepartmentChanged(context.Background(), "id", "ENG", port.DepartmentCreated))

	assert.Len(t, deptPub.Published(), 1)
	assert.Empty(t, planPub.Published())
}

func TestSNSEventNotifier_ImplementsInterface(t *testing.T) {
	var _ port.EventNotifier = (*SNSEventNotifier)(nil)
}

func TestNewSNSEventNotifier_RequiresCodec(t *testing.T) {
	_, err := NewSNSEventNotifier("arn:aws:sns:ap-south-1:000000000000:iam-catalog-events", nil, nil)
	require.ErrorContains(t, err, "codec is required")
}
