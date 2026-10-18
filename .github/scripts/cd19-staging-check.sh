#!/usr/bin/env bash
# CD-19 staging access verification.
#
# Confirms that commercial-system (Entitlements) is admitted ONLY on
# GET /api/v1/internal/plans (CAT-I2) and gets 403 on every other route.
# Also verifies that existing iam-system access is not broken (regression).
#
# Run after deploying to staging with commercialCallers.enabled=true.
# Requires kubectl configured against the target cluster.
#
# Usage:
#   ./cd19-staging-check.sh [NAMESPACE] [SERVICE_NAME]
#
# Defaults:
#   NAMESPACE    = iam
#   SERVICE_NAME = iam-catalog-admin
#
# Environment variables (override defaults):
#   CATALOG_HOST   Full host:port for the catalog service (skips the kubectl
#                  port-forward path — useful when running from inside the mesh).
#   KUBECTL        kubectl binary path (default: kubectl)
#   TIMEOUT        Per-request timeout in seconds (default: 10)

set -euo pipefail

NAMESPACE="${1:-iam}"
SERVICE_NAME="${2:-iam-catalog-admin}"
KUBECTL="${KUBECTL:-kubectl}"
TIMEOUT="${TIMEOUT:-10}"

PASS=0
FAIL=0
RESULTS=()

# ── helpers ──────────────────────────────────────────────────────────────────

log() { echo "  $*"; }

record() {
  local name="$1" expected="$2" actual="$3"
  if [ "$actual" = "$expected" ]; then
    PASS=$((PASS + 1))
    RESULTS+=("✅ PASS  $name (HTTP $actual)")
    log "✅ PASS  $name"
  else
    FAIL=$((FAIL + 1))
    RESULTS+=("❌ FAIL  $name (expected HTTP $expected, got $actual)")
    log "❌ FAIL  $name — expected HTTP $expected, got $actual"
  fi
}

# Execute a curl request from inside a temporary pod in the given namespace.
# Returns the HTTP status code.
exec_curl() {
  local ns="$1"; shift
  local url="$1"; shift
  local extra_args=("$@")

  "$KUBECTL" run cd19-check-$(date +%s%N) \
    --namespace="$ns" \
    --image=curlimages/curl:8.7.1 \
    --restart=Never \
    --rm \
    --quiet \
    --attach \
    --command -- \
    curl --silent --max-time "$TIMEOUT" --output /dev/null --write-out "%{http_code}" \
    "${extra_args[@]}" \
    "$url" 2>/dev/null || echo "000"
}

# ── resolve service address ───────────────────────────────────────────────────

if [ -n "${CATALOG_HOST:-}" ]; then
  BASE_URL="http://${CATALOG_HOST}"
  log "Using provided CATALOG_HOST: $BASE_URL"
else
  # Derive the ClusterIP service address from within the cluster.
  # We run test pods directly inside the cluster, so cluster DNS works.
  BASE_URL="http://${SERVICE_NAME}.${NAMESPACE}.svc.cluster.local:8081"
  log "Target: $BASE_URL (resolved via cluster DNS)"
fi

# ── identity header sets ─────────────────────────────────────────────────────
# These mirror the header sets the application layer reads (LLD §10, CD-19).

COMMERCIAL_ARGS=(
  -H "x-user-id: commercial-system"
  -H "x-tenant-id: 00000000-0000-0000-0000-000000000001"
  -H "x-tenant-roles: commercial-system"
)

IAM_SYSTEM_ARGS=(
  -H "x-user-id: iam-system"
  -H "x-tenant-id: 00000000-0000-0000-0000-000000000001"
  -H "x-tenant-roles: iam-system"
)

# Operator UUID is arbitrary; platform_operator role is what matters.
OPERATOR_ARGS=(
  -H "x-user-id: 11111111-1111-1111-1111-111111111111"
  -H "x-tenant-id: 22222222-2222-2222-2222-222222222222"
  -H "x-tenant-roles: platform_operator"
)

echo ""
echo "═══════════════════════════════════════════════════════"
echo "  CD-19 staging access check — namespace: $NAMESPACE"
echo "═══════════════════════════════════════════════════════"
echo ""

# ── commercial-system: allowed routes ────────────────────────────────────────

echo ":: CD19-A-01: commercial-system → GET /api/v1/internal/plans (CAT-I2) → 200"
status=$(exec_curl "commercial" "$BASE_URL/api/v1/internal/plans" \
  "${COMMERCIAL_ARGS[@]}")
record "CD19-A-01: commercial-system CAT-I2 GET" "200" "$status"

# ── commercial-system: forbidden routes ──────────────────────────────────────

echo ":: CD19-A-02: commercial-system → GET /api/v1/internal/departments (CAT-I1) → 403"
status=$(exec_curl "commercial" "$BASE_URL/api/v1/internal/departments" \
  "${COMMERCIAL_ARGS[@]}")
record "CD19-A-02: commercial-system CAT-I1 GET (must be 403)" "403" "$status"

echo ":: CD19-A-03: commercial-system → GET /api/v1/operator/plans (CAT-4) → 403"
status=$(exec_curl "commercial" "$BASE_URL/api/v1/operator/plans" \
  "${COMMERCIAL_ARGS[@]}")
record "CD19-A-03: commercial-system CAT-4 GET (must be 403)" "403" "$status"

echo ":: CD19-A-04: commercial-system → PATCH /api/v1/operator/plans/:code (CAT-5) → 403"
status=$(exec_curl "commercial" "$BASE_URL/api/v1/operator/plans/pro" \
  -X PATCH -H "Content-Type: application/json" \
  -d '{"display_name":"injected","record_version":1}' \
  "${COMMERCIAL_ARGS[@]}")
record "CD19-A-04: commercial-system CAT-5 PATCH (must be 403)" "403" "$status"

echo ":: CD19-A-05: commercial-system → POST /api/v1/operator/departments (CAT-1) → 403"
status=$(exec_curl "commercial" "$BASE_URL/api/v1/operator/departments" \
  -X POST -H "Content-Type: application/json" \
  -d '{"code":"CD19_INJECT","name":"Should Not Create"}' \
  "${COMMERCIAL_ARGS[@]}")
record "CD19-A-05: commercial-system CAT-1 POST (must be 403)" "403" "$status"

# ── regression: iam-system must still be admitted ────────────────────────────

echo ":: CD19-REG-01: iam-system → GET /api/v1/internal/plans (CAT-I2) → 200 (no regression)"
status=$(exec_curl "$NAMESPACE" "$BASE_URL/api/v1/internal/plans" \
  "${IAM_SYSTEM_ARGS[@]}")
record "CD19-REG-01: iam-system CAT-I2 regression" "200" "$status"

echo ":: CD19-REG-02: iam-system → GET /api/v1/internal/departments (CAT-I1) → 200 (no regression)"
status=$(exec_curl "$NAMESPACE" "$BASE_URL/api/v1/internal/departments" \
  "${IAM_SYSTEM_ARGS[@]}")
record "CD19-REG-02: iam-system CAT-I1 regression" "200" "$status"

echo ":: CD19-REG-03: platform_operator → GET /api/v1/operator/plans (CAT-4) → 200 (no regression)"
status=$(exec_curl "$NAMESPACE" "$BASE_URL/api/v1/operator/plans" \
  "${OPERATOR_ARGS[@]}")
record "CD19-REG-03: platform_operator CAT-4 regression" "200" "$status"

# ── healthz (basic liveness regression) ──────────────────────────────────────

echo ":: CD19-REG-04: /healthz accessible (basic liveness)"
status=$(exec_curl "$NAMESPACE" "$BASE_URL/healthz")
record "CD19-REG-04: /healthz liveness" "200" "$status"

# ── summary ──────────────────────────────────────────────────────────────────

echo ""
echo "═══════════════════════════════════════════════════════"
echo "  Results: $PASS passed, $FAIL failed"
echo "═══════════════════════════════════════════════════════"
echo ""
for r in "${RESULTS[@]}"; do
  echo "  $r"
done
echo ""

if [ "$FAIL" -gt 0 ]; then
  echo "❌ CD-19 staging check FAILED — do NOT mark CD-19 fully done."
  echo "   Verify that commercialCallers.enabled=true is set in the staging"
  echo "   values file and that the Entitlements workload is deployed in the"
  echo "   'commercial' namespace with SA 'commercial-entitlements'."
  exit 1
fi

echo "✅ CD-19 staging check PASSED — commercial-system admitted on CAT-I2"
echo "   only; all other routes correctly return 403; existing callers unaffected."
exit 0
