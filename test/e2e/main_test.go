//go:build e2e

package e2e_test

import (
	"os"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/pkg/gincommon"
)

// TestMain initialises the OTel TracerProvider once for the entire e2e suite
// and shuts it down after all tests complete. Without this,
// ObservabilityMiddlewares (called per-test in newE2EEnv) installs the global
// provider but never tears it down — leaving the OTLP gRPC exporter's
// addrConn.resetTransportAndUnlock goroutine running and causing the suite to
// accumulate goroutines until it times out at 300 s.
//
// InitTracingFromEnv is idempotent (sync.Once internally) so subsequent calls
// from ObservabilityMiddlewares in each test are no-ops. The shutdown function
// flushes any pending spans and closes the gRPC connection cleanly.
func TestMain(m *testing.M) {
	shutdownTracing := gincommon.InitTracingFromEnv()
	code := m.Run()
	shutdownTracing()
	os.Exit(code)
}
