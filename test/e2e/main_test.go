//go:build e2e

package e2e_test

import (
	"os"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// TestMain initialises the OTel TracerProvider once for the entire e2e suite
// and shuts it down after all tests complete.
//
// Two goroutine-leak / timeout hazards are addressed here:
//
//  1. OTLP gRPC endpoint — In CI, OTEL_EXPORTER_OTLP_ENDPOINT may be set to
//     a sidecar collector. InitTracingFromEnv then creates a gRPC connection
//     whose DNS resolver starts a long-running goroutine. More critically,
//     shutdownTracing() blocks trying to flush spans to that endpoint (~30 s)
//     after m.Run() returns, which — combined with the race-detector overhead
//     of the test suite — exhausts the 300 s timeout. Unsetting the env vars
//     before InitTracingFromEnv makes the SDK use a no-op exporter: no gRPC
//     connection, no goroutine, instant shutdown.
//
//  2. ObservabilityMiddlewares per test — called in newE2EEnv; it calls
//     ensureInitTelemetry internally. InitTracingFromEnv here is idempotent
//     (sync.Once), so subsequent calls from each test's newE2EEnv are no-ops.
func TestMain(m *testing.M) {
	// Prevent OTLP gRPC exporter creation (see point 1 above).
	_ = os.Unsetenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	_ = os.Unsetenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
	_ = os.Unsetenv("OTEL_EXPORTER_OTLP_GRPC_ENDPOINT")

	shutdownTracing := gincommon.InitTracingFromEnv()
	code := m.Run()
	shutdownTracing()
	os.Exit(code)
}
