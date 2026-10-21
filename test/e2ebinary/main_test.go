//go:build e2ebinary

// Package e2ebinary drives the real, compiled catalog-admin-config binary
// over the network against real infrastructure: Postgres, Valkey and floci
// (SNS + SQS + Glue), plus a fake Audit Log served from this process. It is
// the one tier that runs cmd/catalog-admin-config's main(): test/e2e boots
// the same router in-process (NewRouter behind httptest), so it cannot see
// a composition-root regression — an env var read under the wrong name, a
// dependency wired in the wrong order, the metrics server not started, the
// SNS notifier or audit drainer not wired, shutdown not draining. Modelled
// on iam-authz-enrichment's test/e2e tier.
//
// Requires (see the Makefile's test-e2e-binary target):
//   - the compiled binary at E2E_BINARY_PATH (default ../../bin/catalog-admin-config;
//     run `make build` first)
//   - `docker compose up -d --wait postgres valkey floci` (`make docker-up`):
//     Postgres on localhost:5535, Valkey on 6381, floci on 4568 with
//     init-floci.sh's topic, queues, Glue registry and schema
//
// Each run creates its own database (dropped afterwards) and uses Valkey
// database 9, so it never touches local development data.
package e2ebinary

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

const (
	operatorUserID = "11111111-1111-1111-1111-111111111111"
	tenantID       = "22222222-2222-2222-2222-222222222222"
	platformTenant = "00000000-0000-0000-0000-0000000000b1"
	awsRegion      = "ap-south-1"
	awsAccount     = "000000000000"
	buildVersion   = "e2e"
)

var (
	binaryPath  string
	adminDSN    string
	appDSN      string
	valkeyURL   string
	awsEndpoint string

	// The instance every test in this package talks to (started by TestMain).
	app *instance
	// The fake Audit Log the instance delivers to.
	auditLog *fakeAuditLog
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	bin, err := filepath.Abs(envOr("E2E_BINARY_PATH", "../../bin/catalog-admin-config"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2ebinary:", err)
		return 1
	}
	if _, err := os.Stat(bin); err != nil {
		fmt.Fprintf(os.Stderr, "e2ebinary: binary not found at %s — run `make build` first (or set E2E_BINARY_PATH): %v\n", bin, err)
		return 1
	}
	binaryPath = bin
	adminDSN = envOr("E2E_PG_ADMIN_URL", "postgres://catalog_admin_app:changeme@localhost:5535/catalog_admin?sslmode=disable")
	valkeyURL = envOr("E2E_VALKEY_URL", "redis://localhost:6381/9")
	awsEndpoint = envOr("E2E_AWS_ENDPOINT_URL", "http://localhost:4568")

	ctx := context.Background()
	dbName := "e2ebin_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	dsn, dropDB, err := createDatabase(ctx, adminDSN, dbName)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2ebinary: create database (is `make docker-up` running?):", err)
		return 1
	}
	defer dropDB()
	appDSN = dsn

	if err := flushValkey(ctx, valkeyURL); err != nil {
		fmt.Fprintln(os.Stderr, "e2ebinary: flush Valkey (is `make docker-up` running?):", err)
		return 1
	}

	auditLog = newFakeAuditLog()
	defer auditLog.Close()

	app, err = startInstance(nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2ebinary:", err)
		return 1
	}
	code := m.Run()
	if err := app.stop(15 * time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "e2ebinary: stop instance:", err)
	}
	if code != 0 {
		fmt.Fprintf(os.Stderr, "\n=== catalog-admin-config output ===\n%s\n", app.output())
	}
	return code
}

// createDatabase creates dbName (owned by the admin role, which the
// migrations then grant to catalog_admin_app) and returns its DSN plus a
// cleanup that drops it.
func createDatabase(ctx context.Context, admin, dbName string) (string, func(), error) {
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", nil, err
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize()); err != nil {
		return "", nil, err
	}
	cfg, err := pgx.ParseConfig(admin)
	if err != nil {
		return "", nil, err
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", cfg.User, cfg.Password, cfg.Host, cfg.Port, dbName)
	drop := func() {
		c, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)")
	}
	return dsn, drop, nil
}

func flushValkey(ctx context.Context, url string) error {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return err
	}
	c := redis.NewClient(opts)
	defer c.Close()
	return c.FlushDB(ctx).Err()
}

// freePort returns a TCP port that was free a moment ago.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// baseEnv is the production-shaped environment for one instance: real
// Postgres/Valkey/floci, Glue-framed SNS publishing, audit delivery to the
// fake Audit Log. Only PATH and HOME are inherited, so a developer's own
// shell or .env cannot change what is tested.
func baseEnv(apiPort, metricsPort int) map[string]string {
	return map[string]string{
		"PATH":                      os.Getenv("PATH"),
		"HOME":                      os.Getenv("HOME"),
		"APP_ENV":                   "test",
		"APP_NAME":                  "iam-catalog-admin",
		"OBSERVABILITY_DOMAIN":      "iam",
		"BUILD_VERSION":             buildVersion,
		"APP_PORT":                  fmt.Sprint(apiPort),
		"METRICS_PORT":              fmt.Sprint(metricsPort),
		"SHUTDOWN_DELAY":            "200ms",
		"DATABASE_URL":              appDSN,
		"PG_BOUNCER_MODE":           "false",
		"PG_STATEMENT_TIMEOUT":      "5s",
		"PG_LOCK_TIMEOUT":           "2s",
		"VALKEY_URL":                valkeyURL,
		"CATALOG_TTL_SECONDS":       "60",
		"CATALOG_SNS_TOPIC_ARN":     fmt.Sprintf("arn:aws:sns:%s:%s:iam-catalog-events", awsRegion, awsAccount),
		"GLUE_REGISTRY_NAME":        "iam-catalog-events",
		"AWS_REGION":                awsRegion,
		"AWS_ENDPOINT_URL":          awsEndpoint,
		"AWS_ACCESS_KEY_ID":         "test",
		"AWS_SECRET_ACCESS_KEY":     "test",
		"AWS_EC2_METADATA_DISABLED": "true",
		"AUDIT_LOG_BASE_URL":        auditLog.URL(),
		"AUDIT_PLATFORM_TENANT_ID":  platformTenant,
		"AUDIT_DELIVERY_INTERVAL":   "200ms",
		"AUDIT_LOG_TIMEOUT":         "2s",
		"OTEL_TRACES_EXPORTER":      "none",
		"LOG_LEVEL":                 "info",
	}
}

// instance is one running catalog-admin-config process.
type instance struct {
	cmd        *exec.Cmd
	apiURL     string
	metricsURL string
	out        *syncBuffer
	exited     chan struct{}
	exitErr    error
	stopOnce   sync.Once
	stopErr    error
}

// startInstance starts the binary with baseEnv plus overrides (an empty
// value unsets the key) and waits until /readyz answers 200.
func startInstance(overrides map[string]string) (*instance, error) {
	apiPort, err := freePort()
	if err != nil {
		return nil, err
	}
	metricsPort, err := freePort()
	if err != nil {
		return nil, err
	}
	inst, err := spawn(apiPort, metricsPort, overrides)
	if err != nil {
		return nil, err
	}
	if err := inst.waitReady(90 * time.Second); err != nil {
		_ = inst.stop(5 * time.Second)
		return nil, fmt.Errorf("%w\n=== catalog-admin-config output ===\n%s", err, inst.output())
	}
	return inst, nil
}

func spawn(apiPort, metricsPort int, overrides map[string]string) (*instance, error) {
	env := baseEnv(apiPort, metricsPort)
	for k, v := range overrides {
		if v == "" {
			delete(env, k)
			continue
		}
		env[k] = v
	}
	cmd := exec.Command(binaryPath)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", binaryPath, err)
	}
	inst := &instance{
		cmd:        cmd,
		apiURL:     fmt.Sprintf("http://127.0.0.1:%d", apiPort),
		metricsURL: fmt.Sprintf("http://127.0.0.1:%d", metricsPort),
		out:        out,
		exited:     make(chan struct{}),
	}
	go func() {
		inst.exitErr = cmd.Wait()
		close(inst.exited)
	}()
	return inst, nil
}

func (i *instance) output() string { return i.out.String() }

func (i *instance) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-i.exited:
			return fmt.Errorf("catalog-admin-config exited before becoming ready: %v", i.exitErr)
		default:
		}
		resp, err := http.Get(i.apiURL + "/readyz")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("catalog-admin-config not ready within %s", timeout)
}

// stop sends SIGTERM and waits up to timeout for a clean exit, killing the
// process if it does not exit in time. Idempotent.
func (i *instance) stop(timeout time.Duration) error {
	i.stopOnce.Do(func() {
		select {
		case <-i.exited:
			return
		default:
		}
		_ = i.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-i.exited:
			i.stopErr = i.exitErr
		case <-time.After(timeout):
			_ = i.cmd.Process.Kill()
			<-i.exited
			i.stopErr = fmt.Errorf("did not exit within %s of SIGTERM", timeout)
		}
	})
	return i.stopErr
}

// syncBuffer is a goroutine-safe bytes.Buffer for the process's output.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeAuditLog stands in for Audit Log's AL-5 ingest
// (POST /api/v1/internal/audit-entries) and records what it receives.
type fakeAuditLog struct {
	srv     *httptest.Server
	mu      sync.Mutex
	entries []receivedAuditEntry
}

type receivedAuditEntry struct {
	IdempotencyKey string
	UserID         string
	TenantID       string
	Roles          string
	Body           map[string]any
}

func newFakeAuditLog() *fakeAuditLog {
	f := &fakeAuditLog{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/internal/audit-entries" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.entries = append(f.entries, receivedAuditEntry{
			IdempotencyKey: r.Header.Get("Idempotency-Key"),
			UserID:         r.Header.Get("x-user-id"),
			TenantID:       r.Header.Get("x-tenant-id"),
			Roles:          r.Header.Get("x-tenant-roles"),
			Body:           body,
		})
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	return f
}

func (f *fakeAuditLog) URL() string { return f.srv.URL }
func (f *fakeAuditLog) Close()      { f.srv.Close() }

func (f *fakeAuditLog) find(match func(receivedAuditEntry) bool) (receivedAuditEntry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.entries {
		if match(e) {
			return e, true
		}
	}
	return receivedAuditEntry{}, false
}
