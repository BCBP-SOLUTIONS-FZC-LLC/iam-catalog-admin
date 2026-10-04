package events

import (
	"context"
	"encoding/json"
	"fmt"

	plateventsconfig "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/config"
	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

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
//
// Publishing goes through platform-events' SNS publisher, which handles AWS
// credential resolution (env vars, IRSA, EC2 instance profile) and sets the
// EventType MessageAttribute required by the SQS filter policies on downstream
// queues. Its codec (ValidatingCodec over GlueCodec) validates the payload and
// Glue-frames it, setting the envelope's dataschema, like every other IAM
// producer.
type SNSEventNotifier struct {
	publisher platevents.Publisher
}

var _ port.EventNotifier = (*SNSEventNotifier)(nil)

// NewSNSEventNotifier builds an SNSEventNotifier backed by platform-events'
// SNS publisher. Region and endpoint are resolved via the platform-standard
// env vars (AWS_REGION, AWS_ENDPOINT_URL). topicARN is supplied directly from
// CATALOG_SNS_TOPIC_ARN (this service's own env var) by the caller.
//
// The EventType MessageAttribute is configured at publisher construction — all
// messages from this notifier are DepartmentCatalogChanged, so no per-publish
// attribute injection is needed. codec is applied to every payload before
// publish (NewValidatingCodec over a GlueCodec; over NoopCodec only when no
// Glue registry is configured, dev/test).
// Logger is the structured logger platform-events' SNS publisher reports
// publish failures and retries through (the gincommon Zap logger satisfies it).
type Logger interface {
	Debug(msg string, fields map[string]interface{})
	Info(msg string, fields map[string]interface{})
	Warn(msg string, fields map[string]interface{})
	Error(msg string, fields map[string]interface{})
}

func NewSNSEventNotifier(topicARN string, codec platevents.Codec, logger Logger) (*SNSEventNotifier, error) {
	if codec == nil {
		return nil, fmt.Errorf("sns_notifier: codec is required")
	}
	snsEnv := plateventsconfig.LoadSNS()
	snsEnv.TopicARN = topicARN
	pub, err := platevents.NewSNSPublisher(
		plateventsconfig.SNSConfigFromEnv(snsEnv, logger),
		platevents.WithAttributes(map[string]string{
			"EventType": EventDepartmentCatalogChanged,
		}),
		platevents.WithCodec(codec),
	)
	if err != nil {
		return nil, fmt.Errorf("sns_notifier: create SNS publisher: %w", err)
	}
	return &SNSEventNotifier{publisher: pub}, nil
}

// newSNSEventNotifierWithPublisher injects a stub publisher for unit tests.
func newSNSEventNotifierWithPublisher(pub platevents.Publisher) *SNSEventNotifier {
	return &SNSEventNotifier{publisher: pub}
}

// departmentCatalogChangedData is the event-specific payload embedded in the
// platform-events envelope's data field.
type departmentCatalogChangedData struct {
	DepartmentID string `json:"department_id"`
	Code         string `json:"code"`
	ChangeType   string `json:"change_type"`
}

// NotifyDepartmentChanged publishes a DepartmentCatalogChanged event to
// iam-catalog-events via platform-events. Always best-effort — callers must
// not rely on delivery; the cache TTL is the correctness backstop (CAT-D7).
func (n *SNSEventNotifier) NotifyDepartmentChanged(ctx context.Context, departmentID, code string, changeType port.DepartmentChangeType) error {
	// departmentCatalogChangedData contains only string fields — json.Marshal
	// cannot return an error for this struct. The error branch is kept for
	// defensive completeness and to satisfy the compiler; it is unreachable
	// in practice and therefore not covered by unit tests.
	dataJSON, err := json.Marshal(departmentCatalogChangedData{
		DepartmentID: departmentID,
		Code:         code,
		ChangeType:   string(changeType),
	})
	if err != nil {
		return fmt.Errorf("sns_notifier: marshal payload: %w", err)
	}
	// No WithSystemTenant() — DepartmentCatalogChanged is a global, non-tenant-
	// scoped event. Downstream consumers (iam-org-membership, iam-group-mapping)
	// document and expect an absent tenant_id (omitempty on empty string).
	env := platevents.NewEnvelope(
		EventDepartmentCatalogChanged,
		"iam-catalog-admin",
		json.RawMessage(dataJSON),
		platevents.WithSubject("departments"),
		platevents.WithSchemaVersion("1.0"),
	)
	if err := n.publisher.Publish(ctx, env); err != nil {
		return fmt.Errorf("sns_notifier: publish DepartmentCatalogChanged: %w", err)
	}
	return nil
}
