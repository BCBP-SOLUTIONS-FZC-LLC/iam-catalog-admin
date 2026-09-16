package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// snsPublisher is the subset of *sns.Client used by SNSEventNotifier,
// extracted so tests can inject a stub without a real AWS connection.
type snsPublisher interface {
	Publish(ctx context.Context, params *sns.PublishInput, optFns ...func(*sns.Options)) (*sns.PublishOutput, error)
}

// SNSEventNotifier publishes DepartmentCatalogChanged events to the
// iam-catalog-events SNS topic after every successful CAT-1 or CAT-2 write.
//
// Downstream consumers subscribe to the topic via SQS:
//   - iam-org-membership  → catalog-orgm-q     → clears om:departments
//   - iam-group-mapping   → catalog-groupmap-q  → clears gm:departments
//
// This drops worst-case propagation from ~11 minutes (TTL chain) to <1 second
// (Gap-12 fix). The notifier is fail-open: errors are returned to the caller
// but DepartmentService.notify() always discards them — a missed notification
// self-heals within the cat:departments 60s TTL.
type SNSEventNotifier struct {
	client   snsPublisher
	topicARN string
}

var _ port.EventNotifier = (*SNSEventNotifier)(nil)

// NewSNSEventNotifier builds an SNSEventNotifier using the default AWS SDK
// credential/region resolution chain (env vars, shared credentials file,
// IRSA pod identity, EC2 instance profile). A bad topicARN is not detected
// here — it surfaces as an error on the first publish call.
func NewSNSEventNotifier(ctx context.Context, topicARN string) (*SNSEventNotifier, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("sns_notifier: load AWS config: %w", err)
	}
	return &SNSEventNotifier{
		client:   sns.NewFromConfig(cfg),
		topicARN: topicARN,
	}, nil
}

// newSNSEventNotifierWithClient injects a stub snsPublisher for unit tests.
func newSNSEventNotifierWithClient(client snsPublisher, topicARN string) *SNSEventNotifier {
	return &SNSEventNotifier{client: client, topicARN: topicARN}
}

// departmentCatalogChangedPayload is the CloudEvents 1.0 envelope published
// to iam-catalog-events. The "EventType" MessageAttribute matches the SQS
// filter policy on catalog-orgm-q / catalog-groupmap-q.
type departmentCatalogChangedPayload struct {
	ID              string                       `json:"id"`
	Type            string                       `json:"type"`
	Source          string                       `json:"source"`
	SpecVersion     string                       `json:"specversion"`
	DataContentType string                       `json:"datacontenttype"`
	Time            string                       `json:"time"`
	Subject         string                       `json:"subject"`
	Data            departmentCatalogChangedData `json:"data"`
}

type departmentCatalogChangedData struct {
	DepartmentID string `json:"department_id"`
	Code         string `json:"code"`
	ChangeType   string `json:"change_type"`
}

// NotifyDepartmentChanged publishes a DepartmentCatalogChanged CloudEvent to
// iam-catalog-events. Always best-effort — callers must not rely on delivery;
// the cache TTL is the correctness backstop (CAT-D7).
func (n *SNSEventNotifier) NotifyDepartmentChanged(ctx context.Context, departmentID, code string, changeType port.DepartmentChangeType) error {
	payload := departmentCatalogChangedPayload{
		ID:              uuid.New().String(),
		Type:            "DepartmentCatalogChanged",
		Source:          "iam-catalog-admin",
		SpecVersion:     "1.0",
		DataContentType: "application/json",
		Time:            time.Now().UTC().Format(time.RFC3339),
		Subject:         "departments",
		Data: departmentCatalogChangedData{
			DepartmentID: departmentID,
			Code:         code,
			ChangeType:   string(changeType),
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("sns_notifier: marshal payload: %w", err)
	}
	_, err = n.client.Publish(ctx, &sns.PublishInput{
		TopicArn: aws.String(n.topicARN),
		Message:  aws.String(string(body)),
		// MessageAttribute "EventType" is required by the SQS filter policy on
		// catalog-orgm-q and catalog-groupmap-q (deploy/messaging/sns_infrastructure.tf.example).
		MessageAttributes: map[string]snstypes.MessageAttributeValue{
			"EventType": {
				DataType:    aws.String("String"),
				StringValue: aws.String("DepartmentCatalogChanged"),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("sns_notifier: publish DepartmentCatalogChanged: %w", err)
	}
	return nil
}
