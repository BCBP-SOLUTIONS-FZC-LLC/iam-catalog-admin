package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// stubSNSPublisher records the last Publish call for assertion.
type stubSNSPublisher struct {
	publishedInput *sns.PublishInput
	err            error
}

func (s *stubSNSPublisher) Publish(_ context.Context, params *sns.PublishInput, _ ...func(*sns.Options)) (*sns.PublishOutput, error) {
	s.publishedInput = params
	return &sns.PublishOutput{}, s.err
}

func TestSNSEventNotifier_NotifyDepartmentChanged_Publish(t *testing.T) {
	stub := &stubSNSPublisher{}
	n := newSNSEventNotifierWithClient(stub, "arn:aws:sns:us-east-1:123456789:iam-catalog-events")

	err := n.NotifyDepartmentChanged(context.Background(), "dept-uuid-123", "ENGINEERING", port.DepartmentRetired)

	require.NoError(t, err)
	require.NotNil(t, stub.publishedInput)

	// topic ARN forwarded
	assert.Equal(t, "arn:aws:sns:us-east-1:123456789:iam-catalog-events", *stub.publishedInput.TopicArn)

	// MessageAttribute required by SQS filter policy
	attr, ok := stub.publishedInput.MessageAttributes["EventType"]
	require.True(t, ok, "EventType MessageAttribute must be set")
	assert.Equal(t, "String", *attr.DataType)
	assert.Equal(t, "DepartmentCatalogChanged", *attr.StringValue)

	// CloudEvents envelope
	var payload departmentCatalogChangedPayload
	require.NoError(t, json.Unmarshal([]byte(*stub.publishedInput.Message), &payload))
	assert.Equal(t, "DepartmentCatalogChanged", payload.Type)
	assert.Equal(t, "iam-catalog-admin", payload.Source)
	assert.Equal(t, "1.0", payload.SpecVersion)
	assert.Equal(t, "application/json", payload.DataContentType)
	assert.Equal(t, "departments", payload.Subject)
	assert.NotEmpty(t, payload.ID)
	assert.NotEmpty(t, payload.Time)

	// data payload
	assert.Equal(t, "dept-uuid-123", payload.Data.DepartmentID)
	assert.Equal(t, "ENGINEERING", payload.Data.Code)
	assert.Equal(t, "retired", payload.Data.ChangeType)
}

func TestSNSEventNotifier_NotifyDepartmentChanged_AllChangeTypes(t *testing.T) {
	cases := []struct {
		changeType     port.DepartmentChangeType
		wantChangeType string
	}{
		{port.DepartmentCreated, "created"},
		{port.DepartmentRenamed, "renamed"},
		{port.DepartmentRetired, "retired"},
	}
	for _, tc := range cases {
		t.Run(string(tc.changeType), func(t *testing.T) {
			stub := &stubSNSPublisher{}
			n := newSNSEventNotifierWithClient(stub, "arn:aws:sns:us-east-1:123:topic")

			require.NoError(t, n.NotifyDepartmentChanged(context.Background(), "id", "CODE", tc.changeType))

			var payload departmentCatalogChangedPayload
			require.NoError(t, json.Unmarshal([]byte(*stub.publishedInput.Message), &payload))
			assert.Equal(t, tc.wantChangeType, payload.Data.ChangeType)
		})
	}
}

func TestSNSEventNotifier_NotifyDepartmentChanged_SNSError(t *testing.T) {
	stub := &stubSNSPublisher{err: errors.New("SNS unavailable")}
	n := newSNSEventNotifierWithClient(stub, "arn:aws:sns:us-east-1:123:topic")

	err := n.NotifyDepartmentChanged(context.Background(), "id", "CODE", port.DepartmentCreated)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "publish DepartmentCatalogChanged")
	assert.Contains(t, err.Error(), "SNS unavailable")
}

func TestSNSEventNotifier_ImplementsInterface(t *testing.T) {
	var _ port.EventNotifier = (*SNSEventNotifier)(nil)
}
