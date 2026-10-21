package main

import (
	"os"
	"testing"

	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// TestMain fixes gincommon's metrics identity to production's and registers
// the iam_catalog_admin_* collectors before any test runs, the order
// cmd/catalog-admin-config uses: gincommon's constructors derive the allowed
// iam_catalog_admin_ prefix from the service name, and the identity is
// process-wide, first call wins.
func TestMain(m *testing.M) {
	_ = gincommon.ObservabilityMiddlewares(gincommon.Config{
		ServiceName: "iam-catalog-admin",
		Domain:      "iam",
		Environment: "test",
	})
	catmetrics.Register(gincommon.MetricsRegisterer())
	os.Exit(m.Run())
}
