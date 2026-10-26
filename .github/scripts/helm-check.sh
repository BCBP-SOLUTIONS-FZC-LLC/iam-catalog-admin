#!/usr/bin/env bash
# Lint and template the Helm chart for every environment values file.
# Fails if helm lint reports any errors or if helm template cannot render any
# of the combinations. Secret values are stubbed so the secret.yaml template
# does not fail — these are never real credentials. Ends with the CD-19
# access-matrix assertion (cd19-access-matrix.sh).
#
# Mirrors iam-org-membership's .github/scripts/helm-check.sh.
set -euo pipefail

CHART_DIR="deploy/helm"
# Stub values for required secrets — never real credentials.
SECRET_FLAGS=(
  "--set" "secretValues.DATABASE_URL=placeholder"
  "--set" "secretValues.MIGRATION_DATABASE_URL=placeholder"
  "--set" "secretValues.VALKEY_URL=placeholder"
)

echo "::group::Helm lint — base values"
helm lint "${CHART_DIR}" "${SECRET_FLAGS[@]}"
echo "::endgroup::"

for env in dev staging prod; do
  VALUES_FILE="${CHART_DIR}/values-${env}.yaml"
  if [ ! -f "${VALUES_FILE}" ]; then
    echo "::warning file=${VALUES_FILE}::values-${env}.yaml not found — skipping"
    continue
  fi

  echo "::group::Helm lint — ${env}"
  helm lint "${CHART_DIR}" -f "${VALUES_FILE}" "${SECRET_FLAGS[@]}"
  echo "::endgroup::"

  echo "::group::Helm template — ${env}"
  helm template iam-catalog-admin "${CHART_DIR}" \
    -f "${VALUES_FILE}" \
    "${SECRET_FLAGS[@]}" \
    --debug \
    > /dev/null
  echo "  ✔  helm template rendered cleanly for ${env}"
  echo "::endgroup::"
done

# CD-19: assert what the rendered Istio AuthorizationPolicy / NetworkPolicy
# allow, not just that they render.
bash .github/scripts/cd19-access-matrix.sh

echo "  ✔  helm-check passed for all environments"
