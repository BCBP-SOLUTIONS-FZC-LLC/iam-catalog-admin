//go:build integration

// End-to-end framing of DepartmentCatalogChanged against a real (floci)
// Glue Schema Registry + SNS + SQS: the notifier's codec resolves the
// registered version by definition, Glue-frames data, stamps dataschema, and
// a platform-events consumer with a decode-only codec (what
// iam-org-membership's catalog-orgm-q runs) gets the plain payload back.
package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

	eventsadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/events"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

const region = "ap-south-1"

var (
	flociOnce     sync.Once
	flociEndpoint string
	flociErr      error
)

func startFloci(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping floci integration test in short mode")
	}
	flociOnce.Do(func() {
		ctx := context.Background()
		c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        "floci/floci:2.1.0",
				ExposedPorts: []string{"4566/tcp"},
				Env:          map[string]string{"FLOCI_DEFAULT_REGION": region, "FLOCI_DEFAULT_ACCOUNT_ID": "000000000000"},
				WaitingFor:   wait.ForLog("Ready.").WithStartupTimeout(60 * time.Second),
			},
			Started: true,
		})
		if err != nil {
			flociErr = err
			return
		}
		host, err := c.Host(ctx)
		if err != nil {
			flociErr = err
			return
		}
		p, err := c.MappedPort(ctx, "4566/tcp")
		if err != nil {
			flociErr = err
			return
		}
		flociEndpoint = fmt.Sprintf("http://%s:%s", host, p.Port())
	})
	if flociErr != nil {
		t.Skipf("skipping — floci unavailable (%v)", flociErr)
	}
	// NewSNSEventNotifier resolves region/endpoint/credentials from the
	// platform-standard env vars, exactly as in production.
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_REGION", region)
	t.Setenv("AWS_ENDPOINT_URL", flociEndpoint)
	return flociEndpoint
}

func awsCfg(endpoint string) aws.Config {
	return aws.Config{
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint: aws.String(endpoint),
	}
}

func suffix() string { return strings.ReplaceAll(uuid.NewString(), "-", "")[:10] }

// registerSchema creates a registry holding ALL produced schemas exactly as
// schema-gov register uploads them (compact; ASCII-only). Returns the registry
// name and a map of event-type → schema-version UUID.
func registerSchema(t *testing.T, cli *glue.Client) (registry string, versionIDs map[string]string) {
	t.Helper()
	ctx := context.Background()
	registry = "it-" + suffix()
	_, err := cli.CreateRegistry(ctx, &glue.CreateRegistryInput{RegistryName: &registry})
	require.NoError(t, err)
	defs, err := eventsadapter.ProducedSchemas()
	require.NoError(t, err)
	versionIDs = make(map[string]string, len(defs))
	for eventType, raw := range defs {
		var compact bytes.Buffer
		require.NoError(t, json.Compact(&compact, raw))
		name := eventType
		out, err := cli.CreateSchema(ctx, &glue.CreateSchemaInput{
			RegistryId:       &gluetypes.RegistryId{RegistryName: &registry},
			SchemaName:       aws.String(name),
			DataFormat:       gluetypes.DataFormatJson,
			Compatibility:    gluetypes.CompatibilityBackward,
			SchemaDefinition: aws.String(compact.String()),
		})
		require.NoError(t, err)
		versionIDs[eventType] = aws.ToString(out.SchemaVersionId)
	}
	return registry, versionIDs
}

// topicWithQueue creates a topic and a raw-delivery SQS subscription with
// the production EventType filter policy.
func topicWithQueue(t *testing.T, cfg aws.Config) (topicARN, queueURL string) {
	t.Helper()
	ctx := context.Background()
	snsCli, sqsCli := sns.NewFromConfig(cfg), sqs.NewFromConfig(cfg)
	s := suffix()
	topic, err := snsCli.CreateTopic(ctx, &sns.CreateTopicInput{Name: aws.String("iam-catalog-events-" + s)})
	require.NoError(t, err)
	q, err := sqsCli.CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: aws.String("catalog-orgm-q-" + s)})
	require.NoError(t, err)
	attrs, err := sqsCli.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: q.QueueUrl, AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameQueueArn}})
	require.NoError(t, err)
	_, err = snsCli.Subscribe(ctx, &sns.SubscribeInput{
		TopicArn: topic.TopicArn, Protocol: aws.String("sqs"), Endpoint: aws.String(attrs.Attributes["QueueArn"]),
		Attributes: map[string]string{"RawMessageDelivery": "true", "FilterPolicy": `{"EventType":["DepartmentCatalogChanged"]}`},
	})
	require.NoError(t, err)
	return aws.ToString(topic.TopicArn), aws.ToString(q.QueueUrl)
}

func receiveOne(t *testing.T, cfg aws.Config, queueURL string) string {
	t.Helper()
	sqsCli := sqs.NewFromConfig(cfg)
	var body string
	require.Eventually(t, func() bool {
		out, err := sqsCli.ReceiveMessage(context.Background(), &sqs.ReceiveMessageInput{QueueUrl: &queueURL, MaxNumberOfMessages: 1, WaitTimeSeconds: 1})
		if err != nil || len(out.Messages) == 0 {
			return false
		}
		body = aws.ToString(out.Messages[0].Body)
		return true
	}, 30*time.Second, 200*time.Millisecond, "no message reached the queue")
	return body
}

func TestNotifier_PublishesGlueFramedPayload(t *testing.T) {
	endpoint := startFloci(t)
	cfg := awsCfg(endpoint)
	registry, versionIDs := registerSchema(t, glue.NewFromConfig(cfg))
	topicARN, queueURL := topicWithQueue(t, cfg)

	glueCodec, err := eventsadapter.NewGlueCodec(context.Background(), glue.NewFromConfig(cfg), registry)
	require.NoError(t, err)
	codec, err := eventsadapter.NewValidatingCodec(glueCodec)
	require.NoError(t, err)
	notifier, err := eventsadapter.NewSNSEventNotifier(topicARN, codec, nil)
	require.NoError(t, err)

	deptID := uuid.NewString()
	require.NoError(t, notifier.NotifyDepartmentChanged(context.Background(), deptID, "ENGINEERING", port.DepartmentRetired))

	versionID := versionIDs[eventsadapter.EventDepartmentCatalogChanged]
	var env struct {
		Type       string `json:"type"`
		DataSchema string `json:"dataschema"`
		Data       []byte `json:"data"` // base64 in the envelope
	}
	require.NoError(t, json.Unmarshal([]byte(receiveOne(t, cfg, queueURL)), &env))
	assert.Equal(t, "DepartmentCatalogChanged", env.Type)
	assert.Equal(t, versionID, env.DataSchema, "dataschema must be the registered version")
	require.Greater(t, len(env.Data), 18)
	assert.Equal(t, byte(0x03), env.Data[0], "Glue version magic byte")
	assert.Equal(t, byte(0x00), env.Data[1], "no compression")
	want := uuid.MustParse(versionID)
	assert.Equal(t, want[:], env.Data[2:18], "header carries the schema version UUID")
	assert.JSONEq(t, `{"department_id":"`+deptID+`","code":"ENGINEERING","change_type":"retired"}`, string(env.Data[18:]))
}

// A platform-events consumer with a decode-only Glue codec — what
// iam-org-membership runs on catalog-orgm-q — receives the plain payload.
func TestNotifier_ConsumerDecodesGlueFramedPayload(t *testing.T) {
	endpoint := startFloci(t)
	cfg := awsCfg(endpoint)
	registry, _ := registerSchema(t, glue.NewFromConfig(cfg))
	topicARN, queueURL := topicWithQueue(t, cfg)

	glueCodec, err := eventsadapter.NewGlueCodec(context.Background(), glue.NewFromConfig(cfg), registry)
	require.NoError(t, err)
	codec, err := eventsadapter.NewValidatingCodec(glueCodec)
	require.NoError(t, err)
	notifier, err := eventsadapter.NewSNSEventNotifier(topicARN, codec, nil)
	require.NoError(t, err)

	got := make(chan platevents.Envelope[json.RawMessage], 1)
	cons, err := platevents.NewSQSConsumer(
		platevents.SQSConfig{QueueURL: queueURL, Region: region, EndpointURL: endpoint, MaxMessages: 1, WaitSeconds: 1},
		func(_ context.Context, env platevents.Envelope[json.RawMessage]) error { got <- env; return nil },
		platevents.WithConsumerCodec(&eventsadapter.GlueCodec{}), // Decode only strips the header
	)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cons.Start(ctx) }()
	defer func() { _ = cons.Stop() }()

	deptID := uuid.NewString()
	require.NoError(t, notifier.NotifyDepartmentChanged(context.Background(), deptID, "DESIGN", port.DepartmentCreated))
	select {
	case env := <-got:
		assert.Equal(t, "DepartmentCatalogChanged", env.Type)
		assert.JSONEq(t, `{"department_id":"`+deptID+`","code":"DESIGN","change_type":"created"}`, string(env.Payload))
	case <-time.After(30 * time.Second):
		t.Fatal("consumer never received the Glue-framed message")
	}
}

// A payload that violates the registered schema is rejected before
// publish, so nothing mislabeled ever reaches the topic.
func TestNotifier_SchemaViolationIsNotPublished(t *testing.T) {
	endpoint := startFloci(t)
	cfg := awsCfg(endpoint)
	registry, _ := registerSchema(t, glue.NewFromConfig(cfg))
	topicARN, queueURL := topicWithQueue(t, cfg)

	glueCodec, err := eventsadapter.NewGlueCodec(context.Background(), glue.NewFromConfig(cfg), registry)
	require.NoError(t, err)
	codec, err := eventsadapter.NewValidatingCodec(glueCodec)
	require.NoError(t, err)
	notifier, err := eventsadapter.NewSNSEventNotifier(topicARN, codec, nil)
	require.NoError(t, err)

	err = notifier.NotifyDepartmentChanged(context.Background(), uuid.NewString(), "X", port.DepartmentChangeType("deleted"))
	require.Error(t, err)

	out, err := sqs.NewFromConfig(cfg).ReceiveMessage(context.Background(), &sqs.ReceiveMessageInput{QueueUrl: &queueURL, WaitTimeSeconds: 2})
	require.NoError(t, err)
	assert.Empty(t, out.Messages)
}

// ── PlanCatalogChanged ────────────────────────────────────────────────────────

// topicWithPlanQueue creates a topic and a SQS subscription filtered to
// PlanCatalogChanged — the equivalent of catalog-orgm-plans-q.
func topicWithPlanQueue(t *testing.T, cfg aws.Config) (topicARN, queueURL string) {
	t.Helper()
	ctx := context.Background()
	snsCli, sqsCli := sns.NewFromConfig(cfg), sqs.NewFromConfig(cfg)
	s := suffix()
	topic, err := snsCli.CreateTopic(ctx, &sns.CreateTopicInput{Name: aws.String("iam-catalog-events-plan-" + s)})
	require.NoError(t, err)
	q, err := sqsCli.CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: aws.String("catalog-orgm-plans-q-" + s)})
	require.NoError(t, err)
	attrs, err := sqsCli.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: q.QueueUrl, AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameQueueArn}})
	require.NoError(t, err)
	_, err = snsCli.Subscribe(ctx, &sns.SubscribeInput{
		TopicArn: topic.TopicArn, Protocol: aws.String("sqs"), Endpoint: aws.String(attrs.Attributes["QueueArn"]),
		Attributes: map[string]string{"RawMessageDelivery": "true", "FilterPolicy": `{"EventType":["PlanCatalogChanged"]}`},
	})
	require.NoError(t, err)
	return aws.ToString(topic.TopicArn), aws.ToString(q.QueueUrl)
}

// TestNotifier_PlanChanged_PublishesGlueFramedPayload mirrors
// TestNotifier_PublishesGlueFramedPayload for the PlanCatalogChanged event:
// the plan publisher Glue-frames the payload and stamps dataschema correctly.
func TestNotifier_PlanChanged_PublishesGlueFramedPayload(t *testing.T) {
	endpoint := startFloci(t)
	cfg := awsCfg(endpoint)
	registry, versionIDs := registerSchema(t, glue.NewFromConfig(cfg))
	topicARN, queueURL := topicWithPlanQueue(t, cfg)

	glueCodec, err := eventsadapter.NewGlueCodec(context.Background(), glue.NewFromConfig(cfg), registry)
	require.NoError(t, err)
	codec, err := eventsadapter.NewValidatingCodec(glueCodec)
	require.NoError(t, err)
	notifier, err := eventsadapter.NewSNSEventNotifier(topicARN, codec, nil)
	require.NoError(t, err)

	// Starter has an empty feature_set (no paid feature flags).
	require.NoError(t, notifier.NotifyPlanChanged(context.Background(), "starter", map[string]any{}))

	versionID := versionIDs[eventsadapter.EventPlanCatalogChanged]
	var env struct {
		Type       string `json:"type"`
		DataSchema string `json:"dataschema"`
		Data       []byte `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(receiveOne(t, cfg, queueURL)), &env))
	assert.Equal(t, "PlanCatalogChanged", env.Type)
	assert.Equal(t, versionID, env.DataSchema, "dataschema must be the registered PlanCatalogChanged version")
	require.Greater(t, len(env.Data), 18)
	assert.Equal(t, byte(0x03), env.Data[0], "Glue version magic byte")
	assert.Equal(t, byte(0x00), env.Data[1], "no compression")
	want := uuid.MustParse(versionID)
	assert.Equal(t, want[:], env.Data[2:18], "header carries the schema version UUID")
	assert.JSONEq(t, `{"code":"starter","change_type":"updated","feature_set":{}}`, string(env.Data[18:]))
}

// TestNotifier_PlanChanged_ConsumerDecodesPayload mirrors
// TestNotifier_ConsumerDecodesGlueFramedPayload: a decode-only-Glue-codec
// consumer receives the plain PlanCatalogChanged payload.
func TestNotifier_PlanChanged_ConsumerDecodesPayload(t *testing.T) {
	endpoint := startFloci(t)
	cfg := awsCfg(endpoint)
	registry, _ := registerSchema(t, glue.NewFromConfig(cfg))
	topicARN, queueURL := topicWithPlanQueue(t, cfg)

	glueCodec, err := eventsadapter.NewGlueCodec(context.Background(), glue.NewFromConfig(cfg), registry)
	require.NoError(t, err)
	codec, err := eventsadapter.NewValidatingCodec(glueCodec)
	require.NoError(t, err)
	notifier, err := eventsadapter.NewSNSEventNotifier(topicARN, codec, nil)
	require.NoError(t, err)

	got := make(chan platevents.Envelope[json.RawMessage], 1)
	cons, err := platevents.NewSQSConsumer(
		platevents.SQSConfig{QueueURL: queueURL, Region: region, EndpointURL: endpoint, MaxMessages: 1, WaitSeconds: 1},
		func(_ context.Context, env platevents.Envelope[json.RawMessage]) error { got <- env; return nil },
		platevents.WithConsumerCodec(&eventsadapter.GlueCodec{}),
	)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cons.Start(ctx) }()
	defer func() { _ = cons.Stop() }()

	// Enterprise feature_set mirrors the seeded catalog grants (CD-28).
	enterpriseFS := map[string]any{"require_mfa_all_users_allowed": true, "dedicated_workflow_queue": true, "chat_integrations": true}
	require.NoError(t, notifier.NotifyPlanChanged(context.Background(), "enterprise", enterpriseFS))
	select {
	case env := <-got:
		assert.Equal(t, "PlanCatalogChanged", env.Type)
		assert.JSONEq(t,
			`{"code":"enterprise","change_type":"updated","feature_set":{"require_mfa_all_users_allowed":true,"dedicated_workflow_queue":true,"chat_integrations":true}}`,
			string(env.Payload))
	case <-time.After(30 * time.Second):
		t.Fatal("consumer never received the PlanCatalogChanged message")
	}
}

// ── A deploy that outran schema registration fails startup ────────────────────

// NewGlueCodecFromEnv resolves region/endpoint from plateventsconfig.LoadSNS
// — exercise it against floci so the function body is covered.
func TestNewGlueCodecFromEnv_ResolvesViaPlatformConfig(t *testing.T) {
	startFloci(t) // sets AWS_REGION, AWS_ENDPOINT_URL, credentials via t.Setenv
	registry, versionIDs := registerSchema(t, glue.NewFromConfig(awsCfg(flociEndpoint)))

	// NewGlueCodecFromEnv reads the same env vars that startFloci sets, so it
	// must produce a codec that resolves the same schema version IDs as the
	// directly-constructed codec does.
	codec, err := eventsadapter.NewGlueCodecFromEnv(context.Background(), registry)
	require.NoError(t, err)

	defs, err := eventsadapter.ProducedSchemas()
	require.NoError(t, err)
	for name, versionID := range versionIDs {
		payload := defs[name] // raw schema JSON, used as a smoke payload
		encoded, gotID, encErr := codec.Encode(context.Background(), name, payload)
		require.NoError(t, encErr, "Encode(%s) must succeed", name)
		assert.Equal(t, versionID, gotID, "schema version must match the registered one for %s", name)
		assert.Greater(t, len(encoded), 18, "Glue-framed payload must be > 18 bytes")
	}
}

// A deploy that outran schema registration fails startup.
func TestGlueCodec_UnregisteredDefinitionFailsStartup(t *testing.T) {
	endpoint := startFloci(t)
	cli := glue.NewFromConfig(awsCfg(endpoint))
	registry := "it-" + suffix()
	_, err := cli.CreateRegistry(context.Background(), &glue.CreateRegistryInput{RegistryName: &registry})
	require.NoError(t, err)
	_, err = cli.CreateSchema(context.Background(), &glue.CreateSchemaInput{
		RegistryId: &gluetypes.RegistryId{RegistryName: &registry}, SchemaName: aws.String(eventsadapter.EventDepartmentCatalogChanged),
		DataFormat: gluetypes.DataFormatJson, Compatibility: gluetypes.CompatibilityBackward,
		SchemaDefinition: aws.String(`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","additionalProperties":true}`),
	})
	require.NoError(t, err)

	_, err = eventsadapter.NewGlueCodec(context.Background(), cli, registry)
	require.ErrorContains(t, err, "isn't registered yet")
}
