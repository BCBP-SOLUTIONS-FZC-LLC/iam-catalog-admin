package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

func mustNotPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()
	fn()
}

func mustPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic, got none")
		}
	}()
	fn()
}

func TestValidateRequiredEnv_DevRelaxed(t *testing.T) {
	t.Setenv("VALKEY_URL", "localhost:6379")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin?sslmode=disable")
	mustNotPanic(t, func() { validateRequiredEnv("dev") })
}

func TestValidateRequiredEnv_MissingValkeyURL(t *testing.T) {
	t.Setenv("VALKEY_URL", "")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin")
	mustPanic(t, func() { validateRequiredEnv("dev") })
}

func TestValidateRequiredEnv_ProdRequiresRedissURL(t *testing.T) {
	t.Setenv("VALKEY_URL", "redis://localhost:6379")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin")
	mustPanic(t, func() { validateRequiredEnv("prod") })
}

func TestValidateRequiredEnv_ProdAcceptsRedissURL(t *testing.T) {
	t.Setenv("VALKEY_URL", "rediss://localhost:6379")
	t.Setenv("AUDIT_LOG_BASE_URL", "http://iam-audit-log.iam.svc.cluster.local:8080")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin?sslmode=require")
	mustNotPanic(t, func() { validateRequiredEnv("prod") })
}

func TestValidateRequiredEnv_BouncerModeRequiresMigrationDSN(t *testing.T) {
	t.Setenv("VALKEY_URL", "localhost:6379")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("PG_HOST", "localhost")
	t.Setenv("PG_USER", "app")
	t.Setenv("PG_PASSWORD", "pw")
	t.Setenv("PG_BOUNCER_MODE", "true")
	t.Setenv("MIGRATION_DATABASE_URL", "")
	mustPanic(t, func() { validateRequiredEnv("dev") })
}

// ── validatePostgresConfig ───────────────────────────────────────────────
// Postgres-specific validation now lives here, run against
// pgcommon.ConfigFromEnv's resolved DSN/warnings, not validateRequiredEnv
// directly — see main.go's comment on why.

func TestValidatePostgresConfig_EmptyDSNPanics(t *testing.T) {
	mustPanic(t, func() { validatePostgresConfig("dev", "", nil) })
}

func TestValidatePostgresConfig_DevIgnoresInsecureSSLModeWarning(t *testing.T) {
	warnings := []pgcommon.ConfigWarning{{Key: "PG_SSLMODE", Reason: "sslmode=disable can negotiate plaintext connections"}}
	mustNotPanic(t, func() { validatePostgresConfig("dev", "postgres://x", warnings) })
}

// TestValidatePostgresConfig_ProdRejectsInsecureSSLModeWarning is a
// regression test for the PG_SSLMODE enforcement added alongside the
// VALKEY_URL rediss:// check — previously only Valkey's TLS requirement
// was code-enforced in prod/staging, leaving Postgres TLS as a
// Helm-default convention only. pgcommon.ConfigFromEnv itself only warns
// on an insecure sslmode (disable/allow/prefer); this service escalates
// that warning to a hard failure in production/staging.
func TestValidatePostgresConfig_ProdRejectsInsecureSSLModeWarning(t *testing.T) {
	warnings := []pgcommon.ConfigWarning{{Key: "PG_SSLMODE", Reason: "sslmode=disable can negotiate plaintext connections"}}
	mustPanic(t, func() { validatePostgresConfig("prod", "postgres://x", warnings) })
}

func TestValidatePostgresConfig_ProdRejectsInsecureDatabaseURLWarning(t *testing.T) {
	warnings := []pgcommon.ConfigWarning{{Key: "DATABASE_URL", Reason: "sslmode=disable can negotiate plaintext connections"}}
	mustPanic(t, func() { validatePostgresConfig("staging", "postgres://x?sslmode=disable", warnings) })
}

func TestValidatePostgresConfig_ProdAcceptsNoWarnings(t *testing.T) {
	mustNotPanic(t, func() { validatePostgresConfig("prod", "postgres://x?sslmode=require", nil) })
}

func TestValidatePostgresConfig_ProdIgnoresUnrelatedWarnings(t *testing.T) {
	warnings := []pgcommon.ConfigWarning{{Key: "PG_MAX_CONNS", Reason: "invalid integer \"abc\", using default 10"}}
	mustNotPanic(t, func() { validatePostgresConfig("prod", "postgres://x", warnings) })
}

// Outside dev, an enabled notifier without a Glue registry would publish
// plain JSON; startup refuses. The chart's APP_ENV=prod must be covered.
func TestValidateRequiredEnv_TopicWithoutGlueRegistry(t *testing.T) {
	t.Setenv("VALKEY_URL", "rediss://localhost:6379")
	t.Setenv("AUDIT_LOG_BASE_URL", "http://iam-audit-log.iam.svc.cluster.local:8080")
	t.Setenv("CATALOG_SNS_TOPIC_ARN", "arn:aws:sns:ap-south-1:000000000000:iam-catalog-events")
	t.Setenv("GLUE_REGISTRY_NAME", "")
	for _, env := range []string{"prod", "staging"} {
		mustPanic(t, func() { validateRequiredEnv(env) })
	}
	mustNotPanic(t, func() { validateRequiredEnv("dev") })

	t.Setenv("GLUE_REGISTRY_NAME", "iam-catalog-events")
	mustNotPanic(t, func() { validateRequiredEnv("prod") })

	t.Setenv("CATALOG_SNS_TOPIC_ARN", "")
	t.Setenv("GLUE_REGISTRY_NAME", "")
	mustNotPanic(t, func() { validateRequiredEnv("prod") })
}

func TestIsDevEnv(t *testing.T) {
	for _, env := range []string{"dev", "local", "test"} {
		if !isDevEnv(env) {
			t.Errorf("isDevEnv(%q) = false", env)
		}
	}
	for _, env := range []string{"prod", "staging", "production", "development", ""} {
		if isDevEnv(env) {
			t.Errorf("isDevEnv(%q) = true", env)
		}
	}
}

// With no registry the codec still validates (plain-JSON dev mode).
func TestBuildEventCodec_NoRegistryValidatesPlainJSON(t *testing.T) {
	codec, err := buildEventCodec(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{"department_id":"d1e2f3a4-b5c6-7890-abcd-ef1234567890","code":"X","change_type":"created"}`)
	encoded, schemaID, err := codec.Encode(context.Background(), "DepartmentCatalogChanged", payload)
	if err != nil || schemaID != "" || string(encoded) != string(payload) {
		t.Fatalf("got (%s, %q, %v), want the payload unchanged with no schema id", encoded, schemaID, err)
	}
	if _, _, err := codec.Encode(context.Background(), "DepartmentCatalogChanged", json.RawMessage(`{"code":"X"}`)); err == nil {
		t.Fatal("an invalid payload must be rejected even without a registry")
	}
}

// Outside dev an empty AUDIT_LOG_BASE_URL would start the Runner with
// delivery disabled; startup refuses. Dev keeps allowing it.
func TestValidateRequiredEnv_AuditLogURLRequiredOutsideDev(t *testing.T) {
	t.Setenv("VALKEY_URL", "rediss://localhost:6379")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog_admin?sslmode=require")
	t.Setenv("AUDIT_LOG_BASE_URL", " ")
	for _, env := range []string{"prod", "staging"} {
		mustPanic(t, func() { validateRequiredEnv(env) })
	}
	t.Setenv("AUDIT_LOG_BASE_URL", "")
	mustNotPanic(t, func() { validateRequiredEnv("dev") })
}
