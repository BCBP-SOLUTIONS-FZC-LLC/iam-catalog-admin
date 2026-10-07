package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"

	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
)

// ValidatingCodec validates each payload against its embedded schema before
// handing it to inner (GlueCodec, or events.NoopCodec when no Glue registry is
// configured). There is no outbox here, so this is the one pre-publish check:
// a payload that doesn't match the registered schema is never published
// under that schema's version.
type ValidatingCodec struct {
	inner   platevents.Codec
	schemas map[string]*jsonschema.Schema
}

var _ platevents.Codec = (*ValidatingCodec)(nil)

// NewValidatingCodec compiles every produced schema. A compile failure is a
// build-time bug, so the caller fails startup. A nil inner becomes NoopCodec.
func NewValidatingCodec(inner platevents.Codec) (*ValidatingCodec, error) {
	if inner == nil {
		inner = platevents.NoopCodec{}
	}
	defs, err := ProducedSchemas()
	if err != nil {
		return nil, err
	}
	return newValidatingCodec(inner, defs)
}

func newValidatingCodec(inner platevents.Codec, defs map[string][]byte) (*ValidatingCodec, error) {
	c := &ValidatingCodec{inner: inner, schemas: make(map[string]*jsonschema.Schema, len(defs))}
	compiler := jsonschema.NewCompiler()
	for name, raw := range defs {
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("events: parse schema %s: %w", name, err)
		}
		if err := compiler.AddResource(name, doc); err != nil {
			return nil, fmt.Errorf("events: add schema %s: %w", name, err)
		}
		sch, err := compiler.Compile(name)
		if err != nil {
			return nil, fmt.Errorf("events: compile schema %s: %w", name, err)
		}
		c.schemas[name] = sch
	}
	return c, nil
}

// Encode validates payload against eventType's schema, then delegates to
// inner. An event type with no schema is rejected: every event this service
// publishes has one, so a miss is a programming error, not a pass-through.
func (c *ValidatingCodec) Encode(ctx context.Context, eventType string, payload json.RawMessage) ([]byte, string, error) {
	sch, ok := c.schemas[eventType]
	if !ok {
		return nil, "", fmt.Errorf("validate %s: no embedded schema for this event type", eventType)
	}
	var doc any
	if err := json.Unmarshal(payload, &doc); err != nil {
		return nil, "", fmt.Errorf("validate %s: payload is not JSON: %w", eventType, err)
	}
	if err := sch.Validate(doc); err != nil {
		return nil, "", fmt.Errorf("validate %s: %w", eventType, err)
	}
	return c.inner.Encode(ctx, eventType, payload)
}

// Decode delegates to inner; this service never consumes events.
func (c *ValidatingCodec) Decode(ctx context.Context, schemaID string, encoded []byte) (json.RawMessage, error) {
	return c.inner.Decode(ctx, schemaID, encoded)
}
