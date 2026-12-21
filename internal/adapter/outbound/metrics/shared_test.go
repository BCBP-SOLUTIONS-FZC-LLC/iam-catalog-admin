package metrics

// shared_test.go previously tested mustShared (the helper that adopted
// platform_dependency_request_seconds) and ObserveDependencyCall (a
// nil-safe wrapper around it). Both are removed: this service no longer
// explicitly registers the shared Tier 1 metric — platform-events owns
// the first registration and platform-audit adopts via AlreadyRegisteredError,
// matching every other IAM service's pattern (org-membership, group-mapping,
// user-profile, etc.). The corresponding production code (DependencyRequestSeconds,
// mustShared, ObserveDependencyCall, DependencyOutcome* constants) is gone.
