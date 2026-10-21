package events

import (
	"context"
	"strings"
	"testing"

	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
)

// A malformed CATALOG_SNS_TOPIC_ARN fails construction (before any AWS
// call), so main.go falls back to NoopEventNotifier with a warning instead of
// publishing to a topic that cannot exist.
func TestNewSNSEventNotifier_InvalidTopicARN(t *testing.T) {
	n, err := NewSNSEventNotifier("iam-catalog-events", platevents.NoopCodec{}, nil)
	if err == nil {
		t.Fatal("a topic that is not an SNS ARN must be rejected")
	}
	if n != nil {
		t.Fatal("no notifier on error")
	}
	if !strings.Contains(err.Error(), "create department SNS publisher") {
		t.Fatalf("err = %v, want the wrapped publisher error", err)
	}
}

// A schema the JSON Schema compiler cannot register fails startup rather
// than leaving that event type unvalidated.
func TestNewValidatingCodec_UnregistrableSchemaFails(t *testing.T) {
	_, err := newValidatingCodec(platevents.NoopCodec{}, map[string][]byte{
		"%zz": []byte(`{"type":"object"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "add schema") {
		t.Fatalf("err = %v, want an add-schema error", err)
	}
}

// An event registered in schemaFiles without its embedded schema file (a new
// produced event added without `schema-gov extract`) fails startup on both
// paths that load the schemas: the validating codec and the Glue codec.
// Not parallel: it mutates the package-level schemaFiles map.
func TestProducedSchemas_MissingFileFailsStartup(t *testing.T) {
	schemaFiles["NotYetExtracted"] = "schemas/not_yet_extracted.json"
	t.Cleanup(func() { delete(schemaFiles, "NotYetExtracted") })

	if _, err := ProducedSchemas(); err == nil || !strings.Contains(err.Error(), "not_yet_extracted.json") {
		t.Fatalf("ProducedSchemas err = %v, want the missing file named", err)
	}
	if _, err := NewValidatingCodec(nil); err == nil {
		t.Fatal("NewValidatingCodec must fail when a produced schema is missing")
	}
	if _, err := NewGlueCodec(context.Background(), nil, "iam-catalog-events"); err == nil {
		t.Fatal("NewGlueCodec must fail before calling Glue when a produced schema is missing")
	}
}
