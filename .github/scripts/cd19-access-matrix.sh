#!/usr/bin/env bash
# CD-19 access-matrix assertion: renders the chart for base, dev, staging and
# prod values (same secret stubs as helm-check.sh) and asserts, by parsing the
# rendered YAML, what the Istio AuthorizationPolicy and NetworkPolicy allow
# (cd19-access-matrix.py). helm-check.sh only proves the chart renders; this
# proves who can reach which route. Run from helm-check.sh.
#
# Live-cluster counterpart: cd19-staging-check.sh (run after a deploy).
set -euo pipefail

CHART_DIR="deploy/helm"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# existingSecret=ci-lint-skip suppresses Secret resource generation entirely
# (the template's "{{- if not .Values.existingSecret }}" guard), consistent
# with how helm-check.sh stubs secrets. Never real credentials.
SECRET_FLAGS=(
  "--set" "existingSecret=ci-lint-skip"
)

rc=0
for env in base dev staging prod; do
  values=()
  if [ "${env}" != "base" ]; then
    VALUES_FILE="${CHART_DIR}/values-${env}.yaml"
    if [ ! -f "${VALUES_FILE}" ]; then
      echo "::error file=${VALUES_FILE}::values-${env}.yaml not found — CD-19 matrix cannot be checked"
      rc=1
      continue
    fi
    values=(-f "${VALUES_FILE}")
  fi

  echo "::group::CD-19 access matrix — ${env}"
  if ! helm template iam-catalog-admin "${CHART_DIR}" --namespace iam \
    ${values[@]+"${values[@]}"} "${SECRET_FLAGS[@]}" \
    | python3 "${SCRIPT_DIR}/cd19-access-matrix.py" --env "${env}"; then
    rc=1
  fi
  echo "::endgroup::"
done

if [ "${rc}" -ne 0 ]; then
  echo "  ✘  CD-19 access matrix check failed"
  exit "${rc}"
fi
echo "  ✔  CD-19 access matrix holds for all environments"
