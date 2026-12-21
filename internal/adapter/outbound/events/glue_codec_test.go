package events

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGlue answers GetSchemaByDefinition for the definitions it knows,
// recording each call so tests can assert the exact lookup sent.
type fakeGlue struct {
	versions map[string]string // registered definition -> version UUID
	status   gluetypes.SchemaVersionStatus
	err      error
	calls    []*glue.GetSchemaByDefinitionInput
}

func (f *fakeGlue) GetSchemaByDefinition(_ context.Context, in *glue.GetSchemaByDefinitionInput, _ ...func(*glue.Options)) (*glue.GetSchemaByDefinitionOutput, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	id, ok := f.versions[*in.SchemaDefinition]
	if !ok {
		return nil, &gluetypes.EntityNotFoundException{Message: new(string)}
	}
	status := f.status
	if status == "" {
		status = gluetypes.SchemaVersionStatusAvailable
	}
	return &glue.GetSchemaByDefinitionOutput{SchemaVersionId: &id, Status: status}, nil
}

// registeredFake returns a fakeGlue pre-seeded with all produced schemas and
// a map from schema name → generated version UUID.
func registeredFake(t *testing.T) (*fakeGlue, map[string]string) {
	t.Helper()
	defs, err := ProducedSchemas()
	require.NoError(t, err)
	versions := map[string]string{} // registered definition string → version UUID
	ids := map[string]string{}      // schema name → version UUID
	for name, raw := range defs {
		def, err := registeredDefinition(raw)
		require.NoError(t, err)
		id := uuid.NewString()
		versions[def] = id
		ids[name] = id
	}
	return &fakeGlue{versions: versions}, ids
}

func TestPrependGlueHeader_ExactByteLayout(t *testing.T) {
	versionID := "b6f8f6d0-4b1a-4b1a-8b1a-1234567890ab"
	payload := []byte(`{"code":"X"}`)

	out, err := prependGlueHeader(versionID, payload)
	require.NoError(t, err)
	require.Len(t, out, glueHeaderSize+len(payload))
	assert.Equal(t, byte(0x03), out[0], "version magic byte")
	assert.Equal(t, byte(0x00), out[1], "no-compression marker")
	want := uuid.MustParse(versionID)
	assert.Equal(t, want[:], out[2:18], "raw 16-byte schema version UUID")
	assert.Equal(t, payload, out[18:], "payload unchanged")
}

func TestPrependGlueHeader_InvalidUUID(t *testing.T) {
	_, err := prependGlueHeader("not-a-uuid", []byte(`{}`))
	require.ErrorContains(t, err, "parse schema version UUID")
}

func TestStripGlueHeader(t *testing.T) {
	encoded, err := prependGlueHeader(uuid.NewString(), []byte(`{"a":1}`))
	require.NoError(t, err)
	got, err := stripGlueHeader(encoded)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(got))

	_, err = stripGlueHeader([]byte{0x03, 0x00})
	require.ErrorContains(t, err, "shorter than")

	encoded[0] = 0x99
	_, err = stripGlueHeader(encoded)
	require.ErrorContains(t, err, "unexpected header version byte")
}

// NewGlueCodec looks each version up by this binary's own definition, in
// exactly schema-gov's registered form, and stamps it on every Encode.
func TestNewGlueCodec_ResolvesByDefinition(t *testing.T) {
	fake, ids := registeredFake(t)

	c, err := NewGlueCodec(context.Background(), fake, "iam-catalog-events")
	require.NoError(t, err)
	// One Glue call per produced schema at startup — order is non-deterministic.
	require.Len(t, fake.calls, 3)
	calledNames := make([]string, 0, 3)
	for _, call := range fake.calls {
		assert.Equal(t, "iam-catalog-events", *call.SchemaId.RegistryName)
		calledNames = append(calledNames, *call.SchemaId.SchemaName)
	}
	assert.ElementsMatch(t, []string{EventDepartmentCatalogChanged, EventPlanCatalogChanged, EventRoleCatalogChanged}, calledNames)

	// Encoding departments still stamps the resolved version UUID.
	payload := json.RawMessage(`{"department_id":"` + uuid.NewString() + `","code":"ENGINEERING","change_type":"retired"}`)
	encoded, gotID, err := c.Encode(context.Background(), EventDepartmentCatalogChanged, payload)
	require.NoError(t, err)
	assert.Equal(t, ids[EventDepartmentCatalogChanged], gotID)
	decoded, err := c.Decode(context.Background(), gotID, encoded)
	require.NoError(t, err)
	assert.JSONEq(t, string(payload), string(decoded))
	assert.Len(t, fake.calls, 3, "no per-event Glue call after startup")
}

func TestNewGlueCodec_UnregisteredDefinitionFailsStartup(t *testing.T) {
	_, err := NewGlueCodec(context.Background(), &fakeGlue{versions: map[string]string{}}, "iam-catalog-events")
	require.ErrorContains(t, err, "isn't registered yet")
}

func TestNewGlueCodec_NotAvailableFailsStartup(t *testing.T) {
	fake, _ := registeredFake(t)
	fake.status = gluetypes.SchemaVersionStatusPending // all versions return PENDING
	_, err := NewGlueCodec(context.Background(), fake, "iam-catalog-events")
	require.ErrorContains(t, err, "not AVAILABLE")
}

func TestNewGlueCodec_GlueErrorFailsStartup(t *testing.T) {
	_, err := NewGlueCodec(context.Background(), &fakeGlue{err: errors.New("throttled")}, "iam-catalog-events")
	require.ErrorContains(t, err, "throttled")
}

func TestNewGlueCodec_NilVersionFailsStartup(t *testing.T) {
	_, err := newGlueCodec(context.Background(), nilVersionGlue{}, "r", map[string][]byte{"X": []byte(`{}`)})
	require.ErrorContains(t, err, "nil SchemaVersionId")
}

type nilVersionGlue struct{}

func (nilVersionGlue) GetSchemaByDefinition(context.Context, *glue.GetSchemaByDefinitionInput, ...func(*glue.Options)) (*glue.GetSchemaByDefinitionOutput, error) {
	return &glue.GetSchemaByDefinitionOutput{Status: gluetypes.SchemaVersionStatusAvailable}, nil
}

func TestNewGlueCodec_MalformedDefinitionFailsStartup(t *testing.T) {
	_, err := newGlueCodec(context.Background(), &fakeGlue{}, "r", map[string][]byte{"X": []byte(`{`)})
	require.ErrorContains(t, err, "compact schema")
}

func TestGlueCodec_Encode_UnresolvedSchema(t *testing.T) {
	_, _, err := (&GlueCodec{versions: map[string]string{}}).Encode(context.Background(), "Other", json.RawMessage(`{}`))
	require.ErrorContains(t, err, "not resolved at startup")
}

func TestGlueCodec_Encode_CorruptVersionID(t *testing.T) {
	_, _, err := (&GlueCodec{versions: map[string]string{"X": "bad"}}).Encode(context.Background(), "X", json.RawMessage(`{}`))
	require.ErrorContains(t, err, "parse schema version UUID")
}

func TestAsciiEscape(t *testing.T) {
	assert.Equal(t, `{"a":"caf\u00e9 \ud83d\ude00"}`, asciiEscape([]byte("{\"a\":\"caf\u00e9 \U0001F600\"}")))
}

// TestRegisteredDefinition_MatchesSchemaGov pins registeredDefinition to
// what schema-gov register actually uploads (Python json.dumps with compact
// separators) for every embedded schema. A mismatch would make
// GetSchemaByDefinition miss and fail startup.
func TestRegisteredDefinition_MatchesSchemaGov(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	defs, err := ProducedSchemas()
	require.NoError(t, err)
	for name, raw := range defs {
		cmd := exec.Command(py, "-c", `import json,sys; sys.stdout.write(json.dumps(json.load(sys.stdin), separators=(",", ":")))`)
		cmd.Stdin = bytesReader(raw)
		want, err := cmd.Output()
		require.NoError(t, err, name)
		got, err := registeredDefinition(raw)
		require.NoError(t, err, name)
		assert.Equal(t, string(want), got, name)
	}
}
