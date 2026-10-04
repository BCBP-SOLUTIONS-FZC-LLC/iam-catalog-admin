package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGlue answers Glue's JSON 1.1 GetSchemaByDefinition with status and
// body, and counts the calls it received for that operation.
func fakeGlue(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".GetSchemaByDefinition") {
			calls.Add(1)
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// pointAWSAt routes the AWS SDK at endpoint with static test credentials, so
// buildEventCodec never reaches real AWS or the instance metadata service.
func pointAWSAt(t *testing.T, endpoint string) {
	t.Helper()
	t.Setenv("AWS_ENDPOINT_URL", endpoint)
	t.Setenv("AWS_REGION", "ap-south-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
}

// The production path: the embedded DepartmentCatalogChanged definition is
// resolved in the registry once at startup, and the codec then Glue-frames
// payloads and stamps the resolved version as the schema id.
func TestBuildEventCodec_RegisteredDefinitionGlueFrames(t *testing.T) {
	const versionID = "0d2a5b3e-6f4c-4a8e-9b1d-2c3e4f5a6b7c"
	srv, calls := fakeGlue(t, http.StatusOK, `{"SchemaVersionId":"`+versionID+`","Status":"AVAILABLE"}`)
	pointAWSAt(t, srv.URL)

	codec, err := buildEventCodec(context.Background(), "iam-catalog-events")
	if err != nil {
		t.Fatalf("buildEventCodec: %v", err)
	}
	if calls.Load() == 0 {
		t.Fatal("the schema version must be resolved from Glue at startup")
	}
	payload := json.RawMessage(`{"department_id":"d1e2f3a4-b5c6-7890-abcd-ef1234567890","code":"X","change_type":"created"}`)
	encoded, schemaID, err := codec.Encode(context.Background(), "DepartmentCatalogChanged", payload)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if schemaID != versionID {
		t.Fatalf("schema id = %q, want the resolved version %q", schemaID, versionID)
	}
	if string(encoded) == string(payload) {
		t.Fatal("payload must be Glue-framed, not passed through")
	}
	if _, _, err := codec.Encode(context.Background(), "DepartmentCatalogChanged", json.RawMessage(`{"code":"X"}`)); err == nil {
		t.Fatal("an invalid payload must still be rejected before framing")
	}
}

// A registered but not yet AVAILABLE version must fail startup: publishing
// under it would mislabel every event.
func TestBuildEventCodec_VersionNotAvailableFails(t *testing.T) {
	srv, _ := fakeGlue(t, http.StatusOK, `{"SchemaVersionId":"0d2a5b3e-6f4c-4a8e-9b1d-2c3e4f5a6b7c","Status":"PENDING"}`)
	pointAWSAt(t, srv.URL)

	_, err := buildEventCodec(context.Background(), "iam-catalog-events")
	if err == nil || !strings.Contains(err.Error(), "not AVAILABLE") {
		t.Fatalf("err = %v, want a not-AVAILABLE error", err)
	}
}

// An unregistered definition (Glue EntityNotFoundException) fails startup
// with the operator hint to run make schema-verify.
func TestBuildEventCodec_UnregisteredDefinitionFails(t *testing.T) {
	srv, _ := fakeGlue(t, http.StatusBadRequest, `{"__type":"EntityNotFoundException","Message":"Schema version is not found."}`)
	pointAWSAt(t, srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := buildEventCodec(ctx, "iam-catalog-events")
	if err == nil {
		t.Fatal("an unregistered schema definition must fail startup")
	}
	if !strings.Contains(err.Error(), "schema-verify") {
		t.Fatalf("err = %v, want the make schema-verify hint", err)
	}
}

func TestEnvOr(t *testing.T) {
	t.Setenv("CATALOG_TEST_ENV_OR", "")
	if got := envOr("CATALOG_TEST_ENV_OR", "fallback"); got != "fallback" {
		t.Fatalf("unset: got %q, want fallback", got)
	}
	t.Setenv("CATALOG_TEST_ENV_OR", "set")
	if got := envOr("CATALOG_TEST_ENV_OR", "fallback"); got != "set" {
		t.Fatalf("set: got %q, want set", got)
	}
}

// pingerFunc adapts the Postgres pool's health check to /readyz's Pinger.
func TestPingerFunc_Health(t *testing.T) {
	down := errors.New("database not healthy")
	if err := pingerFunc(func(context.Context) error { return down }).Health(context.Background()); !errors.Is(err, down) {
		t.Fatalf("got %v, want %v", err, down)
	}
	if err := pingerFunc(func(context.Context) error { return nil }).Health(context.Background()); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}
