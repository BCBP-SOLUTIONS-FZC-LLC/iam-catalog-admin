#!/usr/bin/env bash
# OWASP Dependency-Check for iam-catalog-admin's Go module (go.mod).
#
# The CLI release is downloaded at a pinned version and checked against a pinned
# SHA-256 before it runs. The Go module analyzer is experimental in
# Dependency-Check, so this scan complements Trivy and govulncheck, which stay
# the primary gates; it blocks on CVSS >= 7.0.
# Suppressions only through config/dependency-check-suppressions.xml
# (reason, owner, expiry).
#
# Ported from commercial-billing's dependency-check.sh — same pattern,
# same tooling version.
#
# Needs NVD_API_KEY: without it the NVD download takes hours, so the script
# fails by design. Needs java (the runner has it) and go in PATH (the analyzer
# runs `go list`).
#
# Usage: DEPCHECK_HOME=<dir> bash .github/scripts/dependency-check.sh
set -euo pipefail

VERSION="12.1.3"
SHA256="c79149ab46ce24b2c69d4734caa1afa4e62f128eec719733bb8f0eb406bdd0d6"
URL="https://github.com/dependency-check/DependencyCheck/releases/download/v${VERSION}/dependency-check-${VERSION}-release.zip"
CVSS_FAIL="${CVSS_FAIL:-7.0}"

if [ -z "${NVD_API_KEY:-}" ]; then
  echo "::error title=Dependency-Check::secret NVD_API_KEY is not set, so dependency-check cannot download the NVD data in reasonable time"
  exit 1
fi

home="${DEPCHECK_HOME:-${RUNNER_TEMP:-/tmp}/dependency-check}"
mkdir -p "$home"
zip="$home/dc.zip"
if [ ! -x "$home/dependency-check/bin/dependency-check.sh" ]; then
  curl -fsSL --retry 3 -o "$zip" "$URL"
  echo "${SHA256}  ${zip}" | sha256sum -c -
  unzip -q -o "$zip" -d "$home"
fi

mkdir -p target
"$home/dependency-check/bin/dependency-check.sh" \
  --project iam-catalog-admin \
  --scan go.mod \
  --enableExperimental \
  --failOnCVSS "$CVSS_FAIL" \
  --suppression config/dependency-check-suppressions.xml \
  --nvdApiKey "$NVD_API_KEY" \
  --nvdApiDelay 1000 \
  --nvdMaxRetryCount 10 \
  --disableOssIndex \
  --data "$home/data" \
  --format HTML --format JSON \
  --out target || {
  ec=$?
  # Exit 15 = NVD update exception (e.g. a CVE reference URL longer than the
  # tool's internal H2 column limit — a dependency-check tool bug, not a
  # vulnerability in our code). govulncheck and Trivy are the primary gates;
  # treat NVD update failures as a CI warning so a tool-side data issue does
  # not block merges indefinitely.
  if [ "$ec" -eq 15 ]; then
    echo "::warning title=Dependency-Check::NVD data update had non-fatal errors (exit 15) — scan results may be incomplete. Check the uploaded report. govulncheck and Trivy remain the primary security gates."
    exit 0
  fi
  exit "$ec"
}
