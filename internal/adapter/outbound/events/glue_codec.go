package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/google/uuid"

	plateventsconfig "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/config"
	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
)

const (
	glueHeaderVersion byte = 0x03 // AWS Glue Schema Registry wire-format magic byte
	glueNoCompression byte = 0x00
	glueHeaderSize         = 18 // 1 (version) + 1 (compression) + 16 (schema version UUID)
)

// GlueSchemaClient is the one Glue call GlueCodec makes (*glue.Client
// satisfies it).
type GlueSchemaClient interface {
	GetSchemaByDefinition(ctx context.Context, in *glue.GetSchemaByDefinitionInput, optFns ...func(*glue.Options)) (*glue.GetSchemaByDefinitionOutput, error)
}

// GlueCodec frames each payload in the AWS Glue Schema Registry wire format
// against the iam-catalog-events registry, like every other IAM producer.
//
// Versions are resolved by content, not recency: each schema's version UUID
// is looked up once, at construction, with GetSchemaByDefinition using this
// binary's own embedded schema. Every event is therefore stamped with the
// version this binary actually produces, never the registry's latest (which
// runs ahead of the code when a schema is registered before deploy or after a
// rollback). There is no background refresh and no per-event Glue call.
type GlueCodec struct {
	versions map[string]string // schema name -> schema version UUID
}

var _ platevents.Codec = (*GlueCodec)(nil)

// NewGlueCodec resolves, for every produced schema, the version in
// registryName whose definition matches the embedded one and is AVAILABLE.
// Failure is fatal at startup: a definition not registered yet (a deploy
// that outran schema-registry.yml) self-heals on the first restart after
// registration; starting anyway would stamp events with a version that
// doesn't describe them.
func NewGlueCodec(ctx context.Context, client GlueSchemaClient, registryName string) (*GlueCodec, error) {
	defs, err := ProducedSchemas()
	if err != nil {
		return nil, err
	}
	return newGlueCodec(ctx, client, registryName, defs)
}

func newGlueCodec(ctx context.Context, client GlueSchemaClient, registryName string, defs map[string][]byte) (*GlueCodec, error) {
	c := &GlueCodec{versions: make(map[string]string, len(defs))}
	for name, raw := range defs {
		id, err := resolveVersion(ctx, client, registryName, name, raw)
		if err != nil {
			return nil, fmt.Errorf("resolve glue schema %q in registry %q by definition: %w — this binary's schema version isn't registered yet: wait for schema-registry.yml to register it, or run `make schema-verify`", name, registryName, err)
		}
		c.versions[name] = id
	}
	return c, nil
}

func resolveVersion(ctx context.Context, client GlueSchemaClient, registryName, name string, raw []byte) (string, error) {
	definition, err := registeredDefinition(raw)
	if err != nil {
		return "", err
	}
	out, err := client.GetSchemaByDefinition(ctx, &glue.GetSchemaByDefinitionInput{
		SchemaId:         &gluetypes.SchemaId{SchemaName: &name, RegistryName: &registryName},
		SchemaDefinition: &definition,
	})
	if err != nil {
		return "", err
	}
	if out.SchemaVersionId == nil {
		return "", fmt.Errorf("nil SchemaVersionId")
	}
	if out.Status != gluetypes.SchemaVersionStatusAvailable {
		return "", fmt.Errorf("version %s is %s, not AVAILABLE", *out.SchemaVersionId, out.Status)
	}
	return *out.SchemaVersionId, nil
}

// Encode prepends the 18-byte Glue header carrying schemaName's resolved
// version UUID.
func (g *GlueCodec) Encode(_ context.Context, schemaName string, payload json.RawMessage) ([]byte, string, error) {
	versionID, ok := g.versions[schemaName]
	if !ok {
		return nil, "", fmt.Errorf("glue codec: schema %q was not resolved at startup", schemaName)
	}
	out, err := prependGlueHeader(versionID, payload)
	if err != nil {
		return nil, "", err
	}
	return out, versionID, nil
}

// Decode strips the Glue header. Kept so GlueCodec satisfies events.Codec;
// this service never consumes events.
func (g *GlueCodec) Decode(_ context.Context, _ string, encoded []byte) (json.RawMessage, error) {
	return stripGlueHeader(encoded)
}

// registeredDefinition returns raw exactly as schema-gov register uploads
// it: Python's json.dumps(schema, separators=(",", ":")), which is compact,
// keeps key order and escapes non-ASCII as \uXXXX (ensure_ascii). Sending
// the byte-identical string makes GetSchemaByDefinition match whether or
// not Glue normalises definitions. TestRegisteredDefinition_MatchesSchemaGov
// pins this against real Python.
func registeredDefinition(raw []byte) (string, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return "", fmt.Errorf("compact schema: %w", err)
	}
	return asciiEscape(compact.Bytes()), nil
}

// asciiEscape rewrites every non-ASCII rune as a JSON \uXXXX escape (UTF-16
// surrogate pairs above U+FFFF), matching Python's ensure_ascii. Non-ASCII
// can only appear inside JSON strings, so this is always safe.
func asciiEscape(b []byte) string {
	var out strings.Builder
	out.Grow(len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		switch {
		case r < utf8.RuneSelf:
			out.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&out, "\\u%04x\\u%04x", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&out, "\\u%04x", r)
		}
	}
	return out.String()
}

func prependGlueHeader(schemaVersionID string, payload []byte) ([]byte, error) {
	id, err := uuid.Parse(schemaVersionID)
	if err != nil {
		return nil, fmt.Errorf("parse schema version UUID %q: %w", schemaVersionID, err)
	}
	out := make([]byte, glueHeaderSize+len(payload))
	out[0] = glueHeaderVersion
	out[1] = glueNoCompression
	copy(out[2:18], id[:])
	copy(out[glueHeaderSize:], payload)
	return out, nil
}

func stripGlueHeader(encoded []byte) (json.RawMessage, error) {
	if len(encoded) < glueHeaderSize {
		return nil, fmt.Errorf("glue codec: encoded payload is %d bytes — shorter than the %d-byte Glue header", len(encoded), glueHeaderSize)
	}
	if encoded[0] != glueHeaderVersion {
		return nil, fmt.Errorf("glue codec: unexpected header version byte 0x%02x — want 0x%02x", encoded[0], glueHeaderVersion)
	}
	return json.RawMessage(encoded[glueHeaderSize:]), nil
}

// NewGlueCodecFromEnv builds a GlueCodec by resolving AWS region and endpoint
// through platform-events' own config chain (plateventsconfig.LoadSNS) so all
// AWS wiring for both the SNS publisher and the Glue registry client uses the
// same environment variables (AWS_REGION, AWS_ENDPOINT_URL). The Glue client
// is created inside the events adapter — the composition root (main.go) never
// needs to import the raw AWS SDK.
//
// This is the correct pattern per the platform-events v2 codec guide:
// "platform-events ships no concrete Glue implementation — implement Codec
// against your own registry client." The events adapter owns the Glue client;
// main.go only calls this factory with the registry name.
func NewGlueCodecFromEnv(ctx context.Context, registryName string) (*GlueCodec, error) {
	// plateventsconfig.LoadSNS resolves AWS_REGION / AWS_ENDPOINT_URL via the
	// same chain the SNS publisher uses — single source of truth for AWS settings.
	snsEnv := plateventsconfig.LoadSNS()

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(snsEnv.Region),
	)
	if err != nil {
		return nil, fmt.Errorf("glue codec: load AWS config: %w", err)
	}

	ep := snsEnv.EndpointURL
	client := glue.NewFromConfig(awsCfg, func(o *glue.Options) {
		if ep != "" {
			o.BaseEndpoint = &ep
		}
	})

	return NewGlueCodec(ctx, client, registryName)
}
