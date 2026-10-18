package http

// NormalizeAuthErrors was removed in the RFC 9457 migration — gincommon v2's
// ObservabilityMiddlewares global error handler now renders 401s natively as
// application/problem+json. Tests for that behavior live in
// test/e2e/auth_test.go where the full gincommon middleware stack is exercised.
