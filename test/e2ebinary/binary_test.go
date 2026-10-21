//go:build e2ebinary

package e2ebinary

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func operator(h http.Header) {
	h.Set("x-user-id", operatorUserID)
	h.Set("x-tenant-id", tenantID)
	h.Set("x-tenant-roles", "platform_operator")
}

// iamSystem is how Core, Group Mapping and Audit Log call CAT-I1/CAT-I2.
func iamSystem(h http.Header) {
	h.Set("x-user-id", "iam-system")
	h.Set("x-tenant-id", uuid.Nil.String())
	h.Set("x-tenant-roles", "iam-system")
}

func do(t *testing.T, method, url string, headers func(http.Header), body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rdr)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if headers != nil {
		headers(req.Header)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, raw
}

func uniqueCode(prefix string) string {
	return prefix + "_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:10])
}

// Liveness and readiness answer on the API port; readiness checks the real
// Postgres and Valkey.
func TestBinary_HealthAndReadiness(t *testing.T) {
	status, _ := do(t, http.MethodGet, app.apiURL+"/healthz", nil, nil)
	assert.Equal(t, http.StatusOK, status)
	status, body := do(t, http.MethodGet, app.apiURL+"/readyz", nil, nil)
	assert.Equal(t, http.StatusOK, status, string(body))
}

// /metrics is served only on METRICS_PORT, by gincommon's MetricsHandler,
// with the production identity on every series.
func TestBinary_MetricsOnSeparatePortWithIdentity(t *testing.T) {
	status, raw := do(t, http.MethodGet, app.metricsURL+"/metrics", nil, nil)
	require.Equal(t, http.StatusOK, status)
	metrics := string(raw)
	for _, want := range []string{
		`platform_build_info{`,
		`domain="iam"`,
		`environment="test"`,
		`service="iam-catalog-admin"`,
		`version="` + buildVersion + `"`,
		`iam_catalog_admin_audit_delivery_enabled{`,
		`platform_db_pool_max_connections{`,
	} {
		assert.Contains(t, metrics, want)
	}

	status, _ = do(t, http.MethodGet, app.apiURL+"/metrics", nil, nil)
	assert.Equal(t, http.StatusNotFound, status, "the API port must not expose /metrics")
}

// A department write through the real composition root: stored in
// Postgres, visible on CAT-I1, published to SNS Glue-framed (received on the
// queue Core consumes), and delivered to Audit Log by the background
// drainer — every outward edge main() wires.
func TestBinary_DepartmentCreate_PublishesEventAndDeliversAudit(t *testing.T) {
	code := uniqueCode("E2EBIN")
	status, raw := do(t, http.MethodPost, app.apiURL+"/api/v1/operator/departments", operator,
		map[string]any{"code": code, "name": "  Binary E2E  "})
	require.Equal(t, http.StatusCreated, status, string(raw))
	var created struct {
		ID   string `json:"id"`
		Code string `json:"code"`
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(raw, &created))
	assert.Equal(t, "Binary E2E", created.Name, "name is stored trimmed")

	t.Run("visible on CAT-I1", func(t *testing.T) {
		status, raw := do(t, http.MethodGet, app.apiURL+"/api/v1/internal/departments", iamSystem, nil)
		require.Equal(t, http.StatusOK, status, string(raw))
		assert.Contains(t, string(raw), `"code":"`+code+`"`)
	})

	t.Run("DepartmentCatalogChanged reaches catalog-orgm-q Glue-framed", func(t *testing.T) {
		env := receiveEvent(t, code)
		assert.Equal(t, "DepartmentCatalogChanged", env.Type)
		assert.NotEmpty(t, env.DataSchema, "dataschema carries the registered Glue version")
		require.Greater(t, len(env.Data), 18)
		assert.Equal(t, byte(0x03), env.Data[0], "Glue version magic byte")
		assert.Equal(t, uuid.MustParse(env.DataSchema).String(), uuid.UUID(env.Data[2:18]).String(), "header carries the schema version")
		assert.JSONEq(t, fmt.Sprintf(`{"department_id":%q,"code":%q,"change_type":"created"}`, created.ID, code), string(env.Data[18:]))
	})

	t.Run("audit entry delivered to Audit Log", func(t *testing.T) {
		var got receivedAuditEntry
		require.Eventually(t, func() bool {
			var ok bool
			got, ok = auditLog.find(func(e receivedAuditEntry) bool {
				target, _ := e.Body["target"].(map[string]any)
				return e.Body["entry_type"] == "config.department.created" && target["id"] == created.ID
			})
			return ok
		}, 20*time.Second, 100*time.Millisecond, "the drainer must deliver the CAT-1 audit entry")
		assert.NotEmpty(t, got.IdempotencyKey)
		assert.Equal(t, "iam-system", got.Roles)
		assert.Equal(t, platformTenant, got.Body["tenant_id"])
		actor, _ := got.Body["actor"].(map[string]any)
		assert.Equal(t, operatorUserID, actor["id"], "the acting operator, not the service identity")
	})

	t.Run("request recorded in iam_catalog_admin_requests_total", func(t *testing.T) {
		_, raw := do(t, http.MethodGet, app.metricsURL+"/metrics", nil, nil)
		assert.Contains(t, string(raw), `route="/api/v1/operator/departments",service="iam-catalog-admin",status="201"`)
	})
}

// The service identity is for the internal reads only; on an operator
// route it is refused even with platform_operator.
func TestBinary_ServiceIdentityCannotWrite(t *testing.T) {
	status, raw := do(t, http.MethodPost, app.apiURL+"/api/v1/operator/departments",
		func(h http.Header) {
			iamSystem(h)
			h.Set("x-tenant-roles", "platform_operator,iam-system")
		},
		map[string]any{"code": uniqueCode("E2EBIN_SVC"), "name": "Service write"})
	assert.Equal(t, http.StatusForbidden, status, string(raw))
	assert.Contains(t, string(raw), `"errorCode":"INSUFFICIENT_ROLE"`)
}

func TestBinary_InvalidDepartmentCodeRejected(t *testing.T) {
	status, raw := do(t, http.MethodPost, app.apiURL+"/api/v1/operator/departments", operator,
		map[string]any{"code": "has spaces", "name": "Bad"})
	assert.Equal(t, http.StatusBadRequest, status, string(raw))
	assert.Contains(t, string(raw), `"field":"code"`)
}

// validateRequiredEnv runs before any dependency is touched: a missing
// VALKEY_URL stops the process with a non-zero exit naming the variable.
func TestBinary_StartupFailsOnMissingRequiredEnv(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath)
	cmd.Env = []string{"PATH=" + baseEnv(0, 0)["PATH"], "APP_ENV=test", "OTEL_TRACES_EXPORTER=none"}
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "startup must fail without VALKEY_URL")
	assert.NotEqual(t, context.DeadlineExceeded, ctx.Err(), "it must exit, not hang")
	assert.Contains(t, string(out), "VALKEY_URL")
}

// SIGTERM drains and exits cleanly: the process logs the shutdown, keeps
// serving for SHUTDOWN_DELAY, then exits 0.
func TestBinary_GracefulShutdown(t *testing.T) {
	inst, err := startInstance(map[string]string{"SHUTDOWN_DELAY": "1s"})
	require.NoError(t, err)

	start := time.Now()
	require.NoError(t, inst.cmd.Process.Signal(syscall.SIGTERM))
	// During SHUTDOWN_DELAY the server still answers.
	time.Sleep(300 * time.Millisecond)
	status, _ := do(t, http.MethodGet, inst.apiURL+"/healthz", nil, nil)
	assert.Equal(t, http.StatusOK, status, "still serving during SHUTDOWN_DELAY")

	select {
	case <-inst.exited:
	case <-time.After(20 * time.Second):
		_ = inst.cmd.Process.Kill()
		t.Fatalf("did not exit within 20s of SIGTERM\n%s", inst.output())
	}
	assert.NoError(t, inst.exitErr, "clean exit\n%s", inst.output())
	assert.GreaterOrEqual(t, time.Since(start), time.Second, "SHUTDOWN_DELAY honoured")
	assert.Contains(t, inst.output(), "shutdown signal received")
}

// catalogEvent is the platform-events envelope as SNS delivers it to SQS
// (RawMessageDelivery=true, init-floci.sh).
type catalogEvent struct {
	Type       string `json:"type"`
	DataSchema string `json:"dataschema"`
	Data       []byte `json:"data"`
}

// receiveEvent polls catalog-orgm-q for the DepartmentCatalogChanged whose
// payload names code, deleting it once found. Other messages are left alone.
func receiveEvent(t *testing.T, code string) catalogEvent {
	t.Helper()
	cfg := aws.Config{
		Region:       awsRegion,
		Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint: aws.String(awsEndpoint),
	}
	cli := sqs.NewFromConfig(cfg)
	queueURL := fmt.Sprintf("%s/%s/catalog-orgm-q", awsEndpoint, awsAccount)
	var found catalogEvent
	require.Eventually(t, func() bool {
		out, err := cli.ReceiveMessage(context.Background(), &sqs.ReceiveMessageInput{
			QueueUrl: aws.String(queueURL), MaxNumberOfMessages: 10, WaitTimeSeconds: 1, VisibilityTimeout: 1,
		})
		if err != nil {
			return false
		}
		for _, m := range out.Messages {
			var env catalogEvent
			if json.Unmarshal([]byte(aws.ToString(m.Body)), &env) != nil || !bytes.Contains(env.Data, []byte(code)) {
				continue
			}
			found = env
			_, _ = cli.DeleteMessage(context.Background(), &sqs.DeleteMessageInput{QueueUrl: aws.String(queueURL), ReceiptHandle: m.ReceiptHandle})
			return true
		}
		return false
	}, 30*time.Second, 200*time.Millisecond, "DepartmentCatalogChanged for %s never reached catalog-orgm-q", code)
	return found
}
