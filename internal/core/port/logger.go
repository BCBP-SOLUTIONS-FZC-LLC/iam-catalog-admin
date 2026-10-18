package port

// Logger is the minimal structured-logging capability the service layer needs.
// Satisfied structurally by platform-gincommon/v2/pkg/logger's port.Logger
// (an internal type, so this package declares its own duck-typed interface
// rather than importing it directly — same pattern as the inbound HTTP and
// outbound valkey adapters' own Logger interfaces).
type Logger interface {
	Warn(msg string, fields map[string]interface{})
}
