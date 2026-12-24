#!/usr/bin/env bash
# seed-master.sh — Manual-testing seed for iam-catalog-admin.
#
# Seeds:
#   • 2 test departments (operator API — CAT-1)
#   • Custom roles for 4 test tenants (tenant API — CAT-R1):
#       Tenant A (aaaa0001): vp_sales, junior_analyst, bid_manager
#       Tenant B (aaaa0002): seed_reviewer  (cross-tenant isolation tests)
#       Tenant C (aaaa0003): role_to_update, role_to_retire (mutation tests)
#       Tenant D (aaaa0004): (no custom roles — platform defaults only)
#
# Idempotent: re-running is safe. If a role already exists the script
# reports it and continues.
#
# Usage:
#   ./scripts/seed-master.sh                     # uses BASE_URL from .env or default
#   BASE_URL=http://localhost:8081 ./scripts/seed-master.sh
#
# After seeding, verify roles via:
#   curl -s http://localhost:8081/api/v1/tenants/aaaa0001-0001-0001-0001-000000000001/roles \
#     -H "x-user-id: 11111111-1111-1111-1111-111111111111" \
#     -H "x-tenant-id: aaaa0001-0001-0001-0001-000000000001" \
#     -H "x-tenant-roles: tenant_admin" | jq .

set -euo pipefail

# ── Config ────────────────────────────────────────────────────────────────────
if [[ -f "$(dirname "$0")/../.env" ]]; then
  set -a && source "$(dirname "$0")/../.env" && set +a
fi

BASE_URL="${BASE_URL:-http://localhost:8081}"

echo "========================================"
echo " iam-catalog-admin seed-master.sh"
echo "========================================"
echo " BASE_URL: $BASE_URL"
echo ""

# ── Fixed identities ──────────────────────────────────────────────────────────
# Operator
OPERATOR_USER_ID="11111111-1111-1111-1111-111111111111"
OPERATOR_TENANT_ID="22222222-2222-2222-2222-222222222222"

# Tenants — aaaa00NN pattern (read/list scenario tenants)
TENANT_A="aaaa0001-0001-0001-0001-000000000001"   # list + update + retire tests
TENANT_B="aaaa0002-0001-0001-0001-000000000002"   # cross-tenant isolation tests
TENANT_C="aaaa0003-0001-0001-0001-000000000003"   # mutation tests (update + retire)
TENANT_D="aaaa0004-0001-0001-0001-000000000004"   # platform defaults only (no custom roles)

# Tenant admin user (same user ID, tenant ID changes per request)
TENANT_USER_ID="33333333-3333-3333-3333-333333333333"

# ── Helpers ───────────────────────────────────────────────────────────────────

# operator_post <path> <json-body>
operator_post() {
  curl -sf -X POST "${BASE_URL}${1}" \
    -H "Content-Type: application/json" \
    -H "x-user-id: ${OPERATOR_USER_ID}" \
    -H "x-tenant-id: ${OPERATOR_TENANT_ID}" \
    -H "x-tenant-roles: platform_operator" \
    -d "${2}"
}

# tenant_post <tenant-id> <path> <json-body>
tenant_post() {
  local tid="$1" path="$2" body="$3"
  curl -sf -X POST "${BASE_URL}${path}" \
    -H "Content-Type: application/json" \
    -H "x-user-id: ${TENANT_USER_ID}" \
    -H "x-tenant-id: ${tid}" \
    -H "x-tenant-roles: tenant_admin" \
    -d "${body}"
}

# create_role <tenant-id> <name> <display-name> [requires_mfa=false]
# Returns the created role JSON or exits 0 if already exists (409).
create_role() {
  local tid="$1" name="$2" display="$3" mfa="${4:-false}"
  local body
  body=$(printf '{"name":"%s","display_name":"%s","requires_mfa":%s}' "$name" "$display" "$mfa")
  local resp
  resp=$(curl -s -o /tmp/seed_role_resp.json -w "%{http_code}" \
    -X POST "${BASE_URL}/api/v1/tenants/${tid}/roles" \
    -H "Content-Type: application/json" \
    -H "x-user-id: ${TENANT_USER_ID}" \
    -H "x-tenant-id: ${tid}" \
    -H "x-tenant-roles: tenant_admin" \
    -d "$body")
  if [[ "$resp" == "201" ]]; then
    local id
    id=$(cat /tmp/seed_role_resp.json | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")
    echo "  ✓  ${name} → ${id}"
    echo "$id"
  elif [[ "$resp" == "409" ]]; then
    echo "  ·  ${name} already exists (skipped)"
    # Try to fetch the existing role ID from the list
    curl -s "${BASE_URL}/api/v1/tenants/${tid}/roles" \
      -H "x-user-id: ${TENANT_USER_ID}" \
      -H "x-tenant-id: ${tid}" \
      -H "x-tenant-roles: tenant_admin" | \
      python3 -c "import sys,json; roles=json.load(sys.stdin)['roles']; print(next((r['id'] for r in roles if r['name']=='${name}'),''))"
  else
    echo "  ✗  ${name} failed — HTTP ${resp}" >&2
    cat /tmp/seed_role_resp.json >&2
    echo ""
  fi
}

# create_dept <code> <display-name>
create_dept() {
  local code="$1" display="$2"
  local body
  body=$(printf '{"code":"%s","display_name":"%s"}' "$code" "$display")
  local resp
  resp=$(curl -s -o /tmp/seed_dept_resp.json -w "%{http_code}" \
    -X POST "${BASE_URL}/api/v1/operator/departments" \
    -H "Content-Type: application/json" \
    -H "x-user-id: ${OPERATOR_USER_ID}" \
    -H "x-tenant-id: ${OPERATOR_TENANT_ID}" \
    -H "x-tenant-roles: platform_operator" \
    -d "$body")
  if [[ "$resp" == "201" ]]; then
    local id
    id=$(cat /tmp/seed_dept_resp.json | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")
    echo "  ✓  ${code} → ${id}"
  elif [[ "$resp" == "409" ]]; then
    echo "  ·  ${code} already exists (skipped)"
  else
    echo "  ✗  ${code} failed — HTTP ${resp}" >&2
    cat /tmp/seed_dept_resp.json >&2
  fi
}

# ── Health check ──────────────────────────────────────────────────────────────
echo "==> Checking service health..."
if ! curl -sf "${BASE_URL}/healthz" > /dev/null; then
  echo "ERROR: catalog-admin is not reachable at ${BASE_URL}" >&2
  echo "       Run: make run   OR   docker compose up catalog-admin" >&2
  exit 1
fi
echo "  ✓  catalog-admin is healthy"
echo ""

# ── 1. Departments (CAT-1) ────────────────────────────────────────────────────
# Seeds 2 test departments for regression + department list tests.
# The 10 system departments (ENGINEERING, DESIGN, etc.) are already seeded
# by migration 000001.
echo "==> 1. Seeding test departments (CAT-1 regression)"
create_dept "SEED_OPS"   "Seed Operations"
create_dept "SEED_LEGAL" "Seed Legal"
echo ""

# ── 2. Tenant A — list + update + retire roles (R-L / R-P tests) ─────────────
echo "==> 2. Seeding Tenant A roles (${TENANT_A})"
echo "     (list, update display_name, retire — R-L-03, R-P-09, R-P-12)"
VP_SALES_ID=$(create_role "$TENANT_A" "vp_sales"       "VP Sales"        false)
ANALYST_ID=$(create_role  "$TENANT_A" "junior_analyst"  "Junior Analyst"  false)
BID_MGR_ID=$(create_role  "$TENANT_A" "bid_manager"     "Bid Manager"     true)
echo ""

# ── 3. Tenant B — cross-tenant isolation (R-L-04, R-P-10) ────────────────────
echo "==> 3. Seeding Tenant B roles (${TENANT_B})"
echo "     (cross-tenant isolation — Tenant A must NOT see these)"
REVIEWER_ID=$(create_role "$TENANT_B" "seed_reviewer" "Seed Reviewer" false)
echo ""

# ── 4. Tenant C — mutation tests (R-P-11, R-P-12, R-P-13) ───────────────────
echo "==> 4. Seeding Tenant C roles (${TENANT_C})"
echo "     (mutation — update and retire these roles in manual tests)"
TO_UPDATE_ID=$(create_role "$TENANT_C" "role_to_update" "Role To Update" false)
TO_RETIRE_ID=$(create_role "$TENANT_C" "role_to_retire" "Role To Retire" false)
echo ""

# ── 5. Tenant D — platform defaults only (R-L-05) ────────────────────────────
echo "==> 5. Tenant D (${TENANT_D}) — no custom roles seeded"
echo "     (use this tenant to verify platform defaults always appear in list)"
echo ""

# ── 6. Verify platform defaults exist (R-S-01) ───────────────────────────────
echo "==> 6. Verifying platform default roles (CAT-I3)"
PLATFORM_ROLES=$(curl -s "${BASE_URL}/api/v1/internal/roles" \
  -H "x-user-id: iam-system" \
  -H "x-tenant-id: ${OPERATOR_TENANT_ID}" \
  -H "x-tenant-roles: iam-system" | \
  python3 -c "import sys,json; roles=json.load(sys.stdin)['roles']; [print('  ✓ ',r['name']) for r in roles]")
echo ""

# ── 7. Summary ────────────────────────────────────────────────────────────────
echo "========================================"
echo " Seed complete — test reference UUIDs"
echo "========================================"
echo ""
echo "  ┌─ Tenants ───────────────────────────────────────────────────"
echo "  │  Tenant A  : ${TENANT_A}"
echo "  │  Tenant B  : ${TENANT_B}"
echo "  │  Tenant C  : ${TENANT_C}"
echo "  │  Tenant D  : ${TENANT_D}  (platform defaults only)"
echo "  │"
echo "  ├─ Tenant A custom roles ──────────────────────────────────────"
echo "  │  vp_sales      : ${VP_SALES_ID:-<already existed>}"
echo "  │  junior_analyst: ${ANALYST_ID:-<already existed>}"
echo "  │  bid_manager   : ${BID_MGR_ID:-<already existed>}"
echo "  │"
echo "  ├─ Tenant B custom roles ──────────────────────────────────────"
echo "  │  seed_reviewer : ${REVIEWER_ID:-<already existed>}"
echo "  │"
echo "  ├─ Tenant C custom roles ──────────────────────────────────────"
echo "  │  role_to_update: ${TO_UPDATE_ID:-<already existed>}"
echo "  │  role_to_retire: ${TO_RETIRE_ID:-<already existed>}"
echo "  │"
echo "  └─ Identity headers for manual API calls ──────────────────────"
echo "     Operator  : x-user-id: ${OPERATOR_USER_ID}"
echo "                 x-tenant-id: ${OPERATOR_TENANT_ID}"
echo "                 x-tenant-roles: platform_operator"
echo ""
echo "     Tenant A  : x-user-id: ${TENANT_USER_ID}"
echo "                 x-tenant-id: ${TENANT_A}"
echo "                 x-tenant-roles: tenant_admin"
echo ""
echo "     iam-system: x-user-id: iam-system"
echo "                 x-tenant-id: ${OPERATOR_TENANT_ID}"
echo "                 x-tenant-roles: iam-system"
echo ""
echo "  Quick tests:"
echo "  # List Tenant A roles (expect 3 custom + 6 platform defaults = 9)"
echo "  curl -s ${BASE_URL}/api/v1/tenants/${TENANT_A}/roles \\"
echo "    -H 'x-user-id: ${TENANT_USER_ID}' \\"
echo "    -H 'x-tenant-id: ${TENANT_A}' \\"
echo "    -H 'x-tenant-roles: tenant_admin' | python3 -m json.tool"
echo ""
echo "  # Internal bulk roles (iam-system)"
echo "  curl -s '${BASE_URL}/api/v1/internal/roles?tenant_id=${TENANT_A}' \\"
echo "    -H 'x-user-id: iam-system' \\"
echo "    -H 'x-tenant-id: ${OPERATOR_TENANT_ID}' \\"
echo "    -H 'x-tenant-roles: iam-system' | python3 -m json.tool"
echo ""
echo "  # List departments"
echo "  curl -s ${BASE_URL}/api/v1/operator/departments \\"
echo "    -H 'x-user-id: ${OPERATOR_USER_ID}' \\"
echo "    -H 'x-tenant-id: ${OPERATOR_TENANT_ID}' \\"
echo "    -H 'x-tenant-roles: platform_operator' | python3 -m json.tool"
