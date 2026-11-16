package events

import (
	"context"
	"encoding/json"
	"fmt"

	plateventsconfig "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/config"
	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// SNSEventNotifier publishes DepartmentCatalogChanged and PlanCatalogChanged
// events to the iam-catalog-events SNS topic after every successful write.
//
// Downstream consumers subscribe to the topic via SQS:
//   - iam-org-membership  → catalog-orgm-q      → clears om:departments (Gap-12 fix)
//   - iam-org-membership  → catalog-orgm-plans-q → clears om:plans (om:plans gap closed)
//   - iam-group-mapping   → catalog-groupmap-q   → clears gm:departments
//
// Two separate SNS publishers are used — one per event type — because the
// SQS filter policies route on the EventType MessageAttribute, which is
// configured at publisher construction time (not per-publish).
//
// Both publishers are fail-open: errors are returned to the caller but
// DepartmentService.notify() / PlanService.notify() always discard them —
// a missed notification self-heals within the 60s cat:* TTL.
type SNSEventNotifier struct {
	deptPublisher platevents.Publisher
	planPublisher platevents.Publisher
}

var _ port.EventNotifier = (*SNSEventNotifier)(nil)

// Logger is the structured logger platform-events' SNS publishers report
// publish failures and retries through (the gincommon Zap logger satisfies it).
type Logger interface {
	Debug(msg string, fields map[string]interface{})
	Info(msg string, fields map[string]interface{})
	Warn(msg string, fields map[string]interface{})
	Error(msg string, fields map[string]interface{})
}

// NewSNSEventNotifier builds an SNSEventNotifier backed by two platform-events
// SNS publishers — one for department events and one for plan events. Region
// and endpoint are resolved via AWS_REGION / AWS_ENDPOINT_URL. topicARN is
// from CATALOG_SNS_TOPIC_ARN. codec is shared between both publishers
// (ValidatingCodec over GlueCodec; over NoopCodec in dev/test). logger
// receives both publishers' failure and retry reports, which were silently
// dropped before (a nil logger).
func NewSNSEventNotifier(topicARN string, codec platevents.Codec, logger Logger) (*SNSEventNotifier, error) {
	if codec == nil {
		return nil, fmt.Errorf("sns_notifier: codec is required")
	}
	snsEnv := plateventsconfig.LoadSNS()
	snsEnv.TopicARN = topicARN
	snsCfg := plateventsconfig.SNSConfigFromEnv(snsEnv, logger)

	deptPub, err := platevents.NewSNSPublisher(
		snsCfg,
		platevents.WithAttributes(map[string]string{
			"EventType": EventDepartmentCatalogChanged,
		}),
		platevents.WithCodec(codec),
	)
	if err != nil {
		return nil, fmt.Errorf("sns_notifier: create department SNS publisher: %w", err)
	}

	planPub, err := platevents.NewSNSPublisher(
		snsCfg,
		platevents.WithAttributes(map[string]string{
			"EventType": EventPlanCatalogChanged,
		}),
		platevents.WithCodec(codec),
	)
	if err != nil {
		return nil, fmt.Errorf("sns_notifier: create plan SNS publisher: %w", err)
	}

	return &SNSEventNotifier{deptPublisher: deptPub, planPublisher: planPub}, nil
}

// newSNSEventNotifierWithPublisher injects a single stub publisher for unit
// tests that only exercise department events. Delegates to
// newSNSEventNotifierWithPublishers so any future SNSEventNotifier fields are
// initialised in one place.
func newSNSEventNotifierWithPublisher(pub platevents.Publisher) *SNSEventNotifier {
	return newSNSEventNotifierWithPublishers(pub, pub)
}

// newSNSEventNotifierWithPublishers injects separate stub publishers for unit
// tests that exercise both department and plan event paths independently.
func newSNSEventNotifierWithPublishers(deptPub, planPub platevents.Publisher) *SNSEventNotifier {
	return &SNSEventNotifier{deptPublisher: deptPub, planPublisher: planPub}
}

// departmentCatalogChangedData is the payload embedded in DepartmentCatalogChanged.
type departmentCatalogChangedData struct {
	DepartmentID string `json:"department_id"`
	Code         string `json:"code"`
	ChangeType   string `json:"change_type"`
}

// planCatalogChangedData is the payload embedded in PlanCatalogChanged.
type planCatalogChangedData struct {
	Code       string `json:"code"`
	ChangeType string `json:"change_type"`
	// FeatureSet is the plan tier's updated baseline feature set (CD-28).
	// Included so Core (iam-org-membership) can immediately recompute
	// affected tenants' effective feature_flags on receipt, without a
	// separate CAT-I2 call. Always present; normalised to {} when nil.
	FeatureSet map[string]any `json:"feature_set"`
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
	if err := n.deptPublisher.Publish(ctx, env); err != nil {
		return fmt.Errorf("sns_notifier: publish DepartmentCatalogChanged: %w", err)
	}
	return nil
}

// NotifyPlanChanged publishes a PlanCatalogChanged event to iam-catalog-events
// after every successful CAT-5 or CAT-5a write, so consumers (iam-org-membership,
// Entitlements) can immediately clear their om:plans cache instead of waiting for
// TTL expiry. featureSet is included in the payload (CD-28) so Core can recompute
// affected tenants' effective feature_flags without a separate CAT-I2 call; it is
// nil for CAT-5a (trial profile changes don't modify the plan's feature set) and
// normalised to {} before marshalling. Always best-effort — a missed notification
// self-heals within the 60s TTL.
func (n *SNSEventNotifier) NotifyPlanChanged(ctx context.Context, code string, featureSet map[string]any) error {
	if featureSet == nil {
		featureSet = map[string]any{}
	}
	dataJSON, err := json.Marshal(planCatalogChangedData{
		Code:       code,
		ChangeType: "updated",
		FeatureSet: featureSet,
	})
	if err != nil {
		return fmt.Errorf("sns_notifier: marshal plan payload: %w", err)
	}
	env := platevents.NewEnvelope(
		EventPlanCatalogChanged,
		"iam-catalog-admin",
		json.RawMessage(dataJSON),
		platevents.WithSubject("plans"),
		platevents.WithSchemaVersion("1.0"),
	)
	if err := n.planPublisher.Publish(ctx, env); err != nil {
		return fmt.Errorf("sns_notifier: publish PlanCatalogChanged: %w", err)
	}
	return nil
}
