package events

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	platevents "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// recordingCodec counts inner Encode calls so tests can prove a rejected
// payload never reaches the Glue codec.
type recordingCodec struct{ calls int }

func (r *recordingCodec) Encode(_ context.Context, _ string, p json.RawMessage) ([]byte, string, error) {
	r.calls++
	return p, "", nil
}

func (r *recordingCodec) Decode(_ context.Context, _ string, e []byte) (json.RawMessage, error) {
	return e, nil
}

func TestValidatingCodec_ValidPayloadReachesInner(t *testing.T) {
	inner := &recordingCodec{}
	c, err := NewValidatingCodec(inner)
	require.NoError(t, err)

	for _, ct := range []string{"created", "renamed", "retired", "reactivated"} {
		payload := json.RawMessage(`{"department_id":"` + uuid.NewString() + `","code":"ENGINEERING","change_type":"` + ct + `"}`)
		_, _, err := c.Encode(context.Background(), EventDepartmentCatalogChanged, payload)
		require.NoError(t, err, ct)
	}
	assert.Equal(t, 4, inner.calls)
}

// The schema is OPEN: an additive producer field must never be rejected.
func TestValidatingCodec_AdditionalFieldAllowed(t *testing.T) {
	c, err := NewValidatingCodec(&recordingCodec{})
	require.NoError(t, err)
	_, _, err = c.Encode(context.Background(), EventDepartmentCatalogChanged,
		json.RawMessage(`{"department_id":"`+uuid.NewString()+`","code":"X","change_type":"created","name":"Ops"}`))
	require.NoError(t, err)
}

func TestValidatingCodec_RejectsInvalidPayload(t *testing.T) {
	for name, payload := range map[string]string{
		"missing change_type": `{"department_id":"` + uuid.NewString() + `","code":"X"}`,
		"unknown change_type": `{"department_id":"` + uuid.NewString() + `","code":"X","change_type":"deleted"}`,
		"not JSON":            `nope`,
	} {
		inner := &recordingCodec{}
		c, err := NewValidatingCodec(inner)
		require.NoError(t, err)
		_, _, err = c.Encode(context.Background(), EventDepartmentCatalogChanged, json.RawMessage(payload))
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "validate DepartmentCatalogChanged", name)
		assert.Zero(t, inner.calls, name+": a rejected payload must not reach the inner codec")
	}
}

func TestValidatingCodec_UnknownEventTypeRejected(t *testing.T) {
	c, err := NewValidatingCodec(nil)
	require.NoError(t, err)
	_, _, err = c.Encode(context.Background(), "SomethingElse", json.RawMessage(`{}`))
	require.ErrorContains(t, err, "no embedded schema")
}

func TestValidatingCodec_NilInnerIsNoop(t *testing.T) {
	c, err := NewValidatingCodec(nil)
	require.NoError(t, err)
	payload := json.RawMessage(`{"department_id":"` + uuid.NewString() + `","code":"X","change_type":"created"}`)
	encoded, schemaID, err := c.Encode(context.Background(), EventDepartmentCatalogChanged, payload)
	require.NoError(t, err)
	assert.Empty(t, schemaID)
	assert.JSONEq(t, string(payload), string(encoded))
	decoded, err := c.Decode(context.Background(), "", encoded)
	require.NoError(t, err)
	assert.JSONEq(t, string(payload), string(decoded))
}

func TestNewValidatingCodec_BadSchemas(t *testing.T) {
	_, err := newValidatingCodec(platevents.NoopCodec{}, map[string][]byte{"X": []byte(`{`)})
	require.ErrorContains(t, err, "parse schema")
	_, err = newValidatingCodec(platevents.NoopCodec{}, map[string][]byte{"X": []byte(`{"type":"nope"}`)})
	require.ErrorContains(t, err, "compile schema")
}

func TestProducedSchemaNames(t *testing.T) {
	assert.ElementsMatch(t,
		[]string{EventDepartmentCatalogChanged, EventPlanCatalogChanged, EventRoleCatalogChanged},
		ProducedSchemaNames(),
	)
}
